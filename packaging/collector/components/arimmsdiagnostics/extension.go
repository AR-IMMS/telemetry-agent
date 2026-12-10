package arimmsdiagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/opampcustommessages"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/extension/extensioncapabilities"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"
)

const (
	// Capability is the reverse-FQDN OpAMP custom capability for bounded diagnostics.
	Capability = "io.arimms.diagnostics.v1"
	// RequestType identifies diagnostics queries from Fleet Server.
	RequestType = "diagnostics_request"
	// ResponseType identifies diagnostics replies sent back to Fleet Server.
	ResponseType = "diagnostics_response"

	maxTailReadBytes = 256 * 1024
)

var (
	compIDJSONPattern  = regexp.MustCompile(`"otelcol\.component\.id"\s*:\s*"([^"]+)"`)
	compKindJSONPat    = regexp.MustCompile(`"otelcol\.component\.kind"\s*:\s*"([^"]+)"`)
	compSlashPattern   = regexp.MustCompile(`\b(receiver|processor|exporter|extension|connector)/([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)?)\b`)
	errorLevelLogRegex = regexp.MustCompile(`(?i)("level"\s*:\s*"(?:error|fatal|panic|warn)"|\blevel=(?:error|fatal|panic|warn)\b|\t(?:error|fatal|warn)\t)`)
)

type diagnosticsRequestPayload struct {
	CorrelationID string `json:"correlation_id"`
	MaxLogLines   int    `json:"max_log_lines"`
	MaxBytes      int    `json:"max_bytes"`
}

// ComponentHealthItem captures a single component's latest observed health.
type ComponentHealthItem struct {
	ComponentID        string `json:"component_id"`
	Kind               string `json:"kind"`
	Pipeline           string `json:"pipeline,omitempty"`
	Status             string `json:"status"`
	Healthy            bool   `json:"healthy"`
	LastError          string `json:"last_error,omitempty"`
	StatusTimeUnixNano uint64 `json:"status_time_unix_nano,omitempty"`
}

type diagnosticsResponsePayload struct {
	CorrelationID     string                `json:"correlation_id"`
	OverallHealthy    bool                  `json:"overall_healthy"`
	StartTimeUnixNano uint64                `json:"start_time_unix_nano"`
	ComponentsHealth  []ComponentHealthItem `json:"components_health"`
	ErrorLogs         []string              `json:"error_logs"`
	Truncated         bool                  `json:"truncated"`
	Redacted          bool                  `json:"redacted"`
}

type diagnosticsExtension struct {
	logger    *zap.Logger
	cfg       Config
	startNano uint64

	handler opampcustommessages.CustomCapabilityHandler
	cancel  context.CancelFunc
	wg      sync.WaitGroup

	mu         sync.RWMutex
	components map[string]ComponentHealthItem
	ringLogs   []string
	ringTrunc  bool
}

var _ extensioncapabilities.ComponentStatusWatcher = (*diagnosticsExtension)(nil)

func newDiagnosticsExtension(logger *zap.Logger, cfg *Config) *diagnosticsExtension {
	if logger == nil {
		logger = zap.NewNop()
	}
	resolved := Config{MaxLogLines: defaultMaxLogLines, MaxBytes: defaultMaxBytes}
	if cfg != nil {
		resolved = *cfg
		_ = resolved.Validate()
	}
	return &diagnosticsExtension{
		logger:     logger,
		cfg:        resolved,
		startNano:  uint64(time.Now().UTC().UnixNano()),
		components: make(map[string]ComponentHealthItem),
	}
}

// Start registers io.arimms.diagnostics.v1 with an available opampextension CustomCapabilityRegistry.
func (e *diagnosticsExtension) Start(_ context.Context, host component.Host) error {
	var registry opampcustommessages.CustomCapabilityRegistry
	if host != nil {
		for _, ext := range host.GetExtensions() {
			if reg, ok := ext.(opampcustommessages.CustomCapabilityRegistry); ok {
				registry = reg
				break
			}
		}
	}
	if registry == nil {
		e.logger.Info("no CustomCapabilityRegistry extension found; arimms_diagnostics running passive")
		return nil
	}
	handler, err := registry.Register(Capability)
	if err != nil {
		return fmt.Errorf("register OpAMP custom capability %q: %w", Capability, err)
	}
	runCtx, cancel := context.WithCancel(context.Background())
	e.handler = handler
	e.cancel = cancel
	e.wg.Add(1)
	go e.consumeMessages(runCtx)
	return nil
}

// Shutdown stops message handling and unregisters the OpAMP custom capability handler.
func (e *diagnosticsExtension) Shutdown(_ context.Context) error {
	if e.cancel != nil {
		e.cancel()
	}
	if e.handler != nil {
		e.handler.Unregister()
	}
	e.wg.Wait()
	return nil
}

// Changed receives OTel Collector component status notifications concurrently.
func (e *diagnosticsExtension) Changed(source *componentstatus.InstanceID, event *componentstatus.Event) {
	if source == nil || event == nil {
		return
	}
	compID := source.ComponentID().String()
	kind := strings.ToLower(source.Kind().String())
	pipelineName := ""
	source.AllPipelineIDs(func(pid pipeline.ID) bool {
		pipelineName = pid.String()
		return false
	})

	statusStr, healthy := mapComponentStatus(event.Status())
	lastErr := ""
	if event.Err() != nil {
		lastErr = RedactSecretLine(event.Err().Error())
	}
	tsNano := uint64(event.Timestamp().UTC().UnixNano())
	if tsNano == 0 {
		tsNano = uint64(time.Now().UTC().UnixNano())
	}

	key := kind + ":" + compID + ":" + pipelineName
	item := ComponentHealthItem{
		ComponentID:        compID,
		Kind:               kind,
		Pipeline:           pipelineName,
		Status:             statusStr,
		Healthy:            healthy,
		LastError:          lastErr,
		StatusTimeUnixNano: tsNano,
	}

	e.mu.Lock()
	e.components[key] = item
	if !healthy || componentstatus.StatusIsError(event.Status()) {
		line := fmt.Sprintf("%s error %s/%s status=%s", time.Unix(0, int64(tsNano)).UTC().Format(time.RFC3339), kind, compID, statusStr)
		if lastErr != "" {
			line += " err=" + lastErr
		}
		e.appendRingLocked(line)
	}
	e.mu.Unlock()
}

// RecordLogLine allows direct bounded injection of redacted error log lines (also used by tests).
func (e *diagnosticsExtension) RecordLogLine(rawLine string) {
	redacted := RedactSecretLine(rawLine)
	if redacted == "" {
		return
	}
	e.mu.Lock()
	e.appendRingLocked(redacted)
	e.correlateLogLineLocked(redacted, uint64(time.Now().UTC().UnixNano()))
	e.mu.Unlock()
}

func (e *diagnosticsExtension) appendRingLocked(redactedLine string) {
	if redactedLine == "" {
		return
	}
	e.ringLogs = append(e.ringLogs, redactedLine)
	if len(e.ringLogs) > e.cfg.MaxLogLines {
		drop := len(e.ringLogs) - e.cfg.MaxLogLines
		e.ringLogs = append([]string(nil), e.ringLogs[drop:]...)
		e.ringTrunc = true
	}
}

func (e *diagnosticsExtension) correlateLogLineLocked(line string, tsNano uint64) {
	var compID, kind string
	if m := compIDJSONPattern.FindStringSubmatch(line); len(m) == 2 {
		compID = m[1]
	}
	if m := compKindJSONPat.FindStringSubmatch(line); len(m) == 2 {
		kind = strings.ToLower(m[1])
	}
	if compID == "" {
		if m := compSlashPattern.FindStringSubmatch(line); len(m) == 3 {
			kind = strings.ToLower(m[1])
			compID = m[2]
		}
	}
	if compID == "" {
		return
	}
	if !errorLevelLogRegex.MatchString(line) {
		return
	}
	for k, existing := range e.components {
		if existing.ComponentID == compID && (kind == "" || existing.Kind == kind) {
			if existing.Status == "HEALTHY" && existing.StatusTimeUnixNano > tsNano {
				return
			}
			existing.Status = "UNHEALTHY"
			existing.Healthy = false
			existing.LastError = RedactSecretLine(line)
			existing.StatusTimeUnixNano = tsNano
			e.components[k] = existing
			return
		}
	}
	if kind == "" {
		kind = "component"
	}
	key := kind + ":" + compID + ":"
	e.components[key] = ComponentHealthItem{
		ComponentID:        compID,
		Kind:               kind,
		Status:             "UNHEALTHY",
		Healthy:            false,
		LastError:          RedactSecretLine(line),
		StatusTimeUnixNano: tsNano,
	}
}

func (e *diagnosticsExtension) consumeMessages(ctx context.Context) {
	defer e.wg.Done()
	msgCh := e.handler.Message()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-msgCh:
			if !ok {
				return
			}
			e.handleCustomMessage(ctx, msg)
		}
	}
}

func (e *diagnosticsExtension) handleCustomMessage(ctx context.Context, msg *protobufs.CustomMessage) {
	if msg == nil || msg.GetType() != RequestType {
		return
	}
	var req diagnosticsRequestPayload
	if err := json.Unmarshal(msg.GetData(), &req); err != nil {
		return
	}
	if strings.TrimSpace(req.CorrelationID) == "" {
		return
	}
	resp := e.buildSnapshot(req)
	e.sendResponse(ctx, resp)
}

func (e *diagnosticsExtension) buildSnapshot(req diagnosticsRequestPayload) diagnosticsResponsePayload {
	maxLines := e.cfg.MaxLogLines
	if req.MaxLogLines > 0 && req.MaxLogLines < maxLines {
		maxLines = req.MaxLogLines
	}
	maxBytes := e.cfg.MaxBytes
	if req.MaxBytes > 0 && req.MaxBytes < maxBytes {
		maxBytes = req.MaxBytes
	}

	tailLines := e.readBoundedLogTail()

	e.mu.RLock()
	compsMap := make(map[string]ComponentHealthItem, len(e.components))
	for k, v := range e.components {
		compsMap[k] = v
	}
	combined := append([]string(nil), e.ringLogs...)
	truncated := e.ringTrunc
	e.mu.RUnlock()

	if len(tailLines) > 0 {
		nowNano := uint64(time.Now().UTC().UnixNano())
		seen := make(map[string]struct{}, len(combined))
		for _, l := range combined {
			seen[l] = struct{}{}
		}
		for _, tl := range tailLines {
			if _, ok := seen[tl]; !ok {
				combined = append(combined, tl)
				seen[tl] = struct{}{}
			}
			correlateIntoMap(compsMap, tl, nowNano)
		}
	}

	for i, l := range combined {
		combined[i] = RedactSecretLine(l)
	}
	if len(combined) > maxLines {
		combined = combined[len(combined)-maxLines:]
		truncated = true
	}

	items := make([]ComponentHealthItem, 0, len(compsMap))
	overallHealthy := true
	for _, c := range compsMap {
		if c.LastError != "" {
			c.LastError = RedactSecretLine(c.LastError)
		}
		if !c.Healthy {
			overallHealthy = false
		}
		items = append(items, c)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		if items[i].ComponentID != items[j].ComponentID {
			return items[i].ComponentID < items[j].ComponentID
		}
		return items[i].Pipeline < items[j].Pipeline
	})

	resp := diagnosticsResponsePayload{
		CorrelationID:     req.CorrelationID,
		OverallHealthy:    overallHealthy,
		StartTimeUnixNano: e.startNano,
		ComponentsHealth:  items,
		ErrorLogs:         combined,
		Truncated:         truncated,
		Redacted:          true,
	}
	// Enforce strict JSON payload size bound by dropping oldest logs first.
	for len(resp.ErrorLogs) > 0 {
		raw, err := json.Marshal(resp)
		if err == nil && len(raw) <= maxBytes {
			break
		}
		resp.ErrorLogs = resp.ErrorLogs[1:]
		resp.Truncated = true
	}
	return resp
}

func correlateIntoMap(comps map[string]ComponentHealthItem, line string, tsNano uint64) {
	if !errorLevelLogRegex.MatchString(line) {
		return
	}
	var compID, kind string
	if m := compIDJSONPattern.FindStringSubmatch(line); len(m) == 2 {
		compID = m[1]
	}
	if m := compKindJSONPat.FindStringSubmatch(line); len(m) == 2 {
		kind = strings.ToLower(m[1])
	}
	if compID == "" {
		if m := compSlashPattern.FindStringSubmatch(line); len(m) == 3 {
			kind = strings.ToLower(m[1])
			compID = m[2]
		}
	}
	if compID == "" {
		return
	}
	for k, existing := range comps {
		if existing.ComponentID == compID && (kind == "" || existing.Kind == kind) {
			existing.Status = "UNHEALTHY"
			existing.Healthy = false
			existing.LastError = RedactSecretLine(line)
			existing.StatusTimeUnixNano = tsNano
			comps[k] = existing
			return
		}
	}
	if kind == "" {
		kind = "component"
	}
	comps[kind+":"+compID+":"] = ComponentHealthItem{
		ComponentID:        compID,
		Kind:               kind,
		Status:             "UNHEALTHY",
		Healthy:            false,
		LastError:          RedactSecretLine(line),
		StatusTimeUnixNano: tsNano,
	}
}

func (e *diagnosticsExtension) readBoundedLogTail() []string {
	logPath := strings.TrimSpace(e.cfg.LogFile)
	if logPath == "" {
		logPath = strings.TrimSpace(os.Getenv("ARIMMS_DIAGNOSTICS_LOG_FILE"))
	}
	if logPath == "" {
		logPath = strings.TrimSpace(os.Getenv("FLEET_SUPERVISOR_TEST_CHILD_LOG_FILE"))
	}
	if logPath == "" {
		return nil
	}
	cleanPath := filepath.Clean(logPath)
	info, err := os.Lstat(cleanPath)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(cleanPath)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()

	size := info.Size()
	if size <= 0 {
		return nil
	}
	if size > maxTailReadBytes {
		if _, err := f.Seek(size-maxTailReadBytes, io.SeekStart); err != nil {
			return nil
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTailReadBytes))
	if err != nil {
		return nil
	}
	rawLines := strings.Split(string(data), "\n")
	var out []string
	for _, raw := range rawLines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || !errorLevelLogRegex.MatchString(trimmed) {
			continue
		}
		if redacted := RedactSecretLine(trimmed); redacted != "" {
			out = append(out, redacted)
		}
	}
	return out
}

func (e *diagnosticsExtension) sendResponse(ctx context.Context, resp diagnosticsResponsePayload) {
	if e.handler == nil {
		return
	}
	payload, err := json.Marshal(resp)
	if err != nil {
		return
	}
	for {
		sendingCh, sendErr := e.handler.SendMessage(ResponseType, payload)
		switch {
		case sendErr == nil:
			return
		case errors.Is(sendErr, types.ErrCustomMessagePending):
			select {
			case <-sendingCh:
				continue
			case <-ctx.Done():
				return
			}
		default:
			e.logger.Warn("failed to send diagnostics response", zap.String("correlation_id", resp.CorrelationID), zap.Error(sendErr))
			return
		}
	}
}

func mapComponentStatus(st componentstatus.Status) (string, bool) {
	switch st {
	case componentstatus.StatusOK:
		return "HEALTHY", true
	case componentstatus.StatusStarting:
		return "STARTING", true
	case componentstatus.StatusRecoverableError, componentstatus.StatusPermanentError, componentstatus.StatusFatalError:
		return "UNHEALTHY", false
	case componentstatus.StatusStopping, componentstatus.StatusStopped:
		return "STOPPED", false
	default:
		return "UNKNOWN", true
	}
}
