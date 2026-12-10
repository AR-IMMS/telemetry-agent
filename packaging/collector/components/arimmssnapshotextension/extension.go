package arimmssnapshotextension

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/opampcustommessages"
	"go.opentelemetry.io/collector/component"
	"go.uber.org/zap"
)

const (
	// Capability is the reverse-FQDN OpAMP custom capability for bounded snapshot capture.
	Capability = "io.arimms.snapshot.v1"
	// RequestType identifies snapshot capture requests from Fleet Server.
	RequestType = "capture_request"
	// ResponseType identifies snapshot capture responses returned to Fleet Server.
	ResponseType = "capture_response"

	defaultMaxItems = 10
	maxAllowedItems = 20
	maxAllowedBytes = 128 * 1024
	defaultTimeout  = 5 * time.Second
	maxTimeout      = 10 * time.Second
	minTimeout      = 100 * time.Millisecond
)

// TapSink is discovered by arimms_snapshot processors via host.GetExtensions().
type TapSink interface {
	HasActiveSessions() bool
	OfferSample(pipeline, signal string, itemJSON []byte)
}

type captureRequestPayload struct {
	CorrelationID string `json:"correlation_id"`
	Pipeline      string `json:"pipeline"`
	MaxItems      int    `json:"max_items"`
	MaxBytes      int    `json:"max_bytes"`
	TimeoutMS     int    `json:"timeout_ms"`
}

type captureResponsePayload struct {
	CorrelationID string            `json:"correlation_id"`
	Signal        string            `json:"signal,omitempty"`
	Items         []json.RawMessage `json:"items"`
	Truncated     bool              `json:"truncated"`
	Error         string            `json:"error,omitempty"`
}

type sampleEnvelope struct {
	signal string
	data   []byte
}

type captureSession struct {
	correlationID string
	pipeline      string
	maxItems      int
	maxBytes      int
	ch            chan sampleEnvelope
	closed        atomic.Bool
}

type snapshotExtension struct {
	logger   *zap.Logger
	handler  opampcustommessages.CustomCapabilityHandler
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.RWMutex
	sessions map[string]*captureSession
	active   atomic.Int32
}

func newSnapshotExtension(logger *zap.Logger) *snapshotExtension {
	if logger == nil {
		logger = zap.NewNop()
	}
	return &snapshotExtension{
		logger:   logger,
		sessions: make(map[string]*captureSession),
	}
}

// Start registers io.arimms.snapshot.v1 with an available opampextension CustomCapabilityRegistry.
func (e *snapshotExtension) Start(ctx context.Context, host component.Host) error {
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
		e.logger.Info("no CustomCapabilityRegistry extension found; arimms_snapshot running passive")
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

// Shutdown cancels pending capture sessions and unregisters the OpAMP custom capability handler.
func (e *snapshotExtension) Shutdown(_ context.Context) error {
	if e.cancel != nil {
		e.cancel()
	}
	e.mu.Lock()
	for id, sess := range e.sessions {
		sess.closed.Store(true)
		delete(e.sessions, id)
	}
	e.active.Store(0)
	e.mu.Unlock()
	if e.handler != nil {
		e.handler.Unregister()
	}
	e.wg.Wait()
	return nil
}

// HasActiveSessions lets pipeline processors skip marshaling when no capture is active.
func (e *snapshotExtension) HasActiveSessions() bool {
	return e.active.Load() > 0
}

// OfferSample enqueues an OTLP JSON sample into matching sessions without ever blocking callers.
func (e *snapshotExtension) OfferSample(pipeline, signal string, itemJSON []byte) {
	if len(itemJSON) == 0 || !e.HasActiveSessions() {
		return
	}
	normPipeline := strings.TrimSpace(pipeline)
	normSignal := strings.TrimSpace(signal)

	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, sess := range e.sessions {
		if sess.closed.Load() {
			continue
		}
		if sess.pipeline != "" && sess.pipeline != normPipeline && sess.pipeline != normSignal {
			continue
		}
		copied := append([]byte(nil), itemJSON...)
		select {
		case sess.ch <- sampleEnvelope{signal: normSignal, data: copied}:
		default:
			// Never block or drop main pipeline telemetry.
		}
	}
}

func (e *snapshotExtension) consumeMessages(ctx context.Context) {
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

func (e *snapshotExtension) handleCustomMessage(ctx context.Context, msg *protobufs.CustomMessage) {
	if msg == nil || msg.GetType() != RequestType {
		return
	}
	var req captureRequestPayload
	if err := json.Unmarshal(msg.GetData(), &req); err != nil {
		return
	}
	if strings.TrimSpace(req.CorrelationID) == "" {
		return
	}
	maxItems := req.MaxItems
	if maxItems <= 0 {
		maxItems = defaultMaxItems
	} else if maxItems > maxAllowedItems {
		maxItems = maxAllowedItems
	}
	maxBytes := req.MaxBytes
	if maxBytes <= 0 || maxBytes > maxAllowedBytes {
		maxBytes = maxAllowedBytes
	}
	timeout := defaultTimeout
	if req.TimeoutMS > 0 {
		timeout = time.Duration(req.TimeoutMS) * time.Millisecond
		if timeout > maxTimeout {
			timeout = maxTimeout
		} else if timeout < minTimeout {
			timeout = minTimeout
		}
	}

	sess := &captureSession{
		correlationID: req.CorrelationID,
		pipeline:      strings.TrimSpace(req.Pipeline),
		maxItems:      maxItems,
		maxBytes:      maxBytes,
		ch:            make(chan sampleEnvelope, maxItems),
	}
	e.mu.Lock()
	e.sessions[sess.correlationID] = sess
	e.active.Add(1)
	e.mu.Unlock()

	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		resp := e.collectSession(ctx, sess, timeout)
		e.sendResponse(ctx, resp)
	}()
}

func (e *snapshotExtension) collectSession(ctx context.Context, sess *captureSession, timeout time.Duration) captureResponsePayload {
	defer func() {
		sess.closed.Store(true)
		e.mu.Lock()
		if _, exists := e.sessions[sess.correlationID]; exists {
			delete(e.sessions, sess.correlationID)
			e.active.Add(-1)
		}
		e.mu.Unlock()
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	items := make([]json.RawMessage, 0, sess.maxItems)
	totalBytes := 0
	truncated := false
	signal := ""

	for len(items) < sess.maxItems {
		select {
		case <-ctx.Done():
			return captureResponsePayload{
				CorrelationID: sess.correlationID,
				Signal:        signal,
				Items:         items,
				Truncated:     true,
				Error:         "collector shutting down",
			}
		case <-timer.C:
			return captureResponsePayload{
				CorrelationID: sess.correlationID,
				Signal:        signal,
				Items:         items,
				Truncated:     truncated,
			}
		case sample := <-sess.ch:
			if signal == "" {
				signal = sample.signal
			}
			if totalBytes+len(sample.data) > sess.maxBytes {
				truncated = true
				return captureResponsePayload{
					CorrelationID: sess.correlationID,
					Signal:        signal,
					Items:         items,
					Truncated:     true,
				}
			}
			totalBytes += len(sample.data)
			items = append(items, json.RawMessage(sample.data))
		}
	}
	return captureResponsePayload{
		CorrelationID: sess.correlationID,
		Signal:        signal,
		Items:         items,
		Truncated:     truncated,
	}
}

func (e *snapshotExtension) sendResponse(ctx context.Context, resp captureResponsePayload) {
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
			e.logger.Warn("failed to send snapshot response", zap.String("correlation_id", resp.CorrelationID), zap.Error(sendErr))
			return
		}
	}
}
