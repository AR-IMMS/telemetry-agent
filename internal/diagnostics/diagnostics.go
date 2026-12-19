package diagnostics

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

const defaultProbeTimeout = 3 * time.Second

// Config provides local paths and endpoints for Agent self-diagnostics.
type Config struct {
	AgentID              string
	Environment          string
	HostTags             map[string]string
	FleetEndpoint        string
	CertFile             string
	ServerCAFile         string
	GatewayEndpoint      string
	SupervisorEnabled    bool
	SupervisorBinaryPath string
	SupervisorConfigPath string
	CollectorBinaryPath  string
	CollectorHealthURL   string
	CollectorMetricsURL  string
	EnabledDependencies  []string
	NATSConfigured       bool
	SignatureEnforced    bool
	StateWarning         string
	Now                  func() time.Time
}

// ProbeResult captures a bounded network/TLS reachability check.
type ProbeResult struct {
	Endpoint  string `json:"endpoint,omitempty"`
	Reachable bool   `json:"reachable"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

// CertStatus summarizes X.509 certificate validity.
type CertStatus struct {
	Path          string `json:"path,omitempty"`
	Present       bool   `json:"present"`
	Subject       string `json:"subject,omitempty"`
	NotAfter      string `json:"not_after,omitempty"`
	DaysRemaining int    `json:"days_remaining"`
	Expired       bool   `json:"expired"`
	Error         string `json:"error,omitempty"`
}

// RuntimeStatus captures binary presence and runtime readiness.
type RuntimeStatus struct {
	Enabled       bool   `json:"enabled,omitempty"`
	BinaryPath    string `json:"binary_path,omitempty"`
	BinaryPresent bool   `json:"binary_present"`
	ConfigHash    string `json:"config_hash,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

// OperationsStatus summarizes NATS host-operations security posture.
type OperationsStatus struct {
	NATSConfigured    bool   `json:"nats_configured"`
	SignatureEnforced bool   `json:"signature_enforced"`
	Detail            string `json:"detail,omitempty"`
}

// Report is the structured self-diagnostic output for status/doctor/TUI.
type Report struct {
	CheckedAt    time.Time         `json:"checked_at"`
	AgentID      string            `json:"agent_id,omitempty"`
	Environment  string            `json:"environment,omitempty"`
	HostTags     map[string]string `json:"host_tags,omitempty"`
	Fleet        ProbeResult       `json:"fleet"`
	Certificate  CertStatus        `json:"certificate"`
	ServerCA     *CertStatus       `json:"server_ca,omitempty"`
	Gateway      ProbeResult       `json:"gateway"`
	Supervisor   RuntimeStatus     `json:"supervisor"`
	Collector    RuntimeStatus     `json:"collector"`
	Telemetry    TelemetryStatus   `json:"telemetry"`
	Dependencies DependencySummary `json:"dependencies"`
	Operations   OperationsStatus  `json:"operations"`
	StateWarning string            `json:"state_warning,omitempty"`
}

// Run executes bounded self-diagnostics without mutating Agent state.
func Run(ctx context.Context, cfg Config) Report {
	now := time.Now().UTC()
	if cfg.Now != nil {
		now = cfg.Now().UTC()
	}
	report := Report{
		CheckedAt:   now,
		AgentID:     strings.TrimSpace(cfg.AgentID),
		Environment: strings.TrimSpace(cfg.Environment),
		HostTags:    cfg.HostTags,
		Fleet:       probeEndpoint(ctx, cfg.FleetEndpoint),
		Certificate: InspectPEMCertificate(cfg.CertFile, now),
		Gateway:     probeEndpoint(ctx, cfg.GatewayEndpoint),
		Supervisor: RuntimeStatus{
			Enabled:       cfg.SupervisorEnabled,
			BinaryPath:    strings.TrimSpace(cfg.SupervisorBinaryPath),
			BinaryPresent: fileExists(cfg.SupervisorBinaryPath),
			ConfigHash:    fileSHA256Short(cfg.SupervisorConfigPath),
		},
		Collector: RuntimeStatus{
			BinaryPath:    strings.TrimSpace(cfg.CollectorBinaryPath),
			BinaryPresent: fileExists(cfg.CollectorBinaryPath),
			Detail:        strings.TrimSpace(cfg.CollectorHealthURL),
		},
		Telemetry: probeCollectorTelemetry(ctx, cfg.CollectorMetricsURL),
		Dependencies: DependencySummary{
			Enabled: sortedUniqueStrings(cfg.EnabledDependencies),
		},
		Operations: OperationsStatus{
			NATSConfigured:    cfg.NATSConfigured,
			SignatureEnforced: cfg.SignatureEnforced,
		},
		StateWarning: strings.TrimSpace(cfg.StateWarning),
	}
	if strings.TrimSpace(cfg.ServerCAFile) != "" {
		caStatus := InspectPEMCertificate(cfg.ServerCAFile, now)
		report.ServerCA = &caStatus
	}
	if !cfg.NATSConfigured {
		report.Operations.Detail = "NATS operations channel disabled; OpAMP Fleet channel active"
	} else if !cfg.SignatureEnforced {
		report.Operations.Detail = "NATS operations configured without signature secret"
	} else {
		report.Operations.Detail = "NATS operations active with HMAC-SHA256 signature verification"
	}
	return report
}

// InspectPEMCertificate parses the first X.509 certificate in a PEM file and reports expiry.
func InspectPEMCertificate(path string, now time.Time) CertStatus {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return CertStatus{Error: "certificate path not configured"}
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return CertStatus{Path: trimmed, Error: err.Error()}
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return CertStatus{Path: trimmed, Present: true, Error: "invalid PEM block"}
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return CertStatus{Path: trimmed, Present: true, Error: err.Error()}
	}
	remaining := int(cert.NotAfter.Sub(now).Hours() / 24)
	return CertStatus{
		Path:          trimmed,
		Present:       true,
		Subject:       cert.Subject.String(),
		NotAfter:      cert.NotAfter.UTC().Format(time.RFC3339),
		DaysRemaining: remaining,
		Expired:       now.After(cert.NotAfter),
	}
}

// WriteJSONReport serializes a Report as indented JSON.
func WriteJSONReport(w io.Writer, report Report) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(report)
}

func probeEndpoint(ctx context.Context, raw string) ProbeResult {
	endpoint := strings.TrimSpace(raw)
	if endpoint == "" {
		return ProbeResult{Error: "endpoint not configured"}
	}
	hostPort, useTLS := normalizeTargetHostPort(endpoint)
	if hostPort == "" {
		return ProbeResult{Endpoint: endpoint, Error: "invalid endpoint"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	start := time.Now()
	dialer := &net.Dialer{Timeout: defaultProbeTimeout}
	var conn net.Conn
	var err error
	if useTLS {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: &tls.Config{InsecureSkipVerify: true}}
		conn, err = tlsDialer.DialContext(probeCtx, "tcp", hostPort)
	} else {
		conn, err = dialer.DialContext(probeCtx, "tcp", hostPort)
	}
	latency := time.Since(start).Milliseconds()
	if err != nil {
		return ProbeResult{Endpoint: endpoint, LatencyMS: latency, Error: err.Error()}
	}
	_ = conn.Close()
	return ProbeResult{Endpoint: endpoint, Reachable: true, LatencyMS: latency}
}

func normalizeTargetHostPort(raw string) (string, bool) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "", false
		}
		port := u.Port()
		scheme := strings.ToLower(u.Scheme)
		useTLS := scheme == "https" || scheme == "wss"
		if port == "" {
			if useTLS {
				port = "443"
			} else {
				port = "80"
			}
		}
		return net.JoinHostPort(u.Hostname(), port), useTLS
	}
	if _, _, err := net.SplitHostPort(raw); err == nil {
		return raw, false
	}
	return "", false
}

func fileExists(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return false
	}
	info, err := os.Stat(trimmed)
	return err == nil && !info.IsDir()
}

func fileSHA256Short(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	raw, err := os.ReadFile(trimmed)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:12]
}

func sortedUniqueStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		trimmed := strings.TrimSpace(item)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	sort.Strings(out)
	return out
}

// FormatSummaryLine formats a concise one-line status summary.
func (r Report) FormatSummaryLine() string {
	return fmt.Sprintf("agent_id=%s fleet_reachable=%t gateway_reachable=%t cert_expired=%t",
		r.AgentID, r.Fleet.Reachable, r.Gateway.Reachable, r.Certificate.Expired)
}
