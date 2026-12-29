package opampsupervisorconfig

import (
	"bytes"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	fleetconfig "github.com/ar-imms/telemetry-agent/configs/fleet"
)

const (
	minimalLocalFilename    = "otel-minimal.yaml"
	minimalFallbackFilename = "otel-fallback.yaml"
	defaultHealthHost       = "127.0.0.1"
	defaultHealthPort       = 13133
	defaultMetricsPort      = 13135
	defaultHealthHostPort   = "127.0.0.1:13133"
)

// EnsureMinimalConfigs atomically materializes the minimal local and fallback
// Collector configs into dir so opampsupervisor can merge $REMOTE_CONFIG cleanly
// while keeping health_check (127.0.0.1:13133) available for readiness checks.
func EnsureMinimalConfigs(dir string) (localPath string, fallbackPath string, err error) {
	return EnsureMinimalConfigsWithHealthEndpoint(dir, "")
}

// DeriveCollectorMetricsHostPort derives the loopback Prometheus self-metrics
// host and port corresponding to healthEndpoint (default 127.0.0.1:13135, or
// port+2 for custom health ports so parallel instances keep self-metrics active
// without colliding).
func DeriveCollectorMetricsHostPort(healthEndpoint string) (host string, port int, ok bool) {
	hostPort := parseHealthHostPort(healthEndpoint)
	if hostPort == "" || hostPort == defaultHealthHostPort {
		return defaultHealthHost, defaultMetricsPort, true
	}
	h, portStr, err := net.SplitHostPort(hostPort)
	if err != nil {
		return "", 0, false
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p+2 > 65535 {
		return "", 0, false
	}
	if strings.TrimSpace(h) == "" {
		h = defaultHealthHost
	}
	return h, p + 2, true
}

// DeriveCollectorMetricsEndpoint returns the http://host:port/metrics URL for
// the Collector self-telemetry endpoint derived from healthEndpoint.
func DeriveCollectorMetricsEndpoint(healthEndpoint string) string {
	host, port, ok := DeriveCollectorMetricsHostPort(healthEndpoint)
	if !ok {
		return ""
	}
	return fmt.Sprintf("http://%s/metrics", net.JoinHostPort(host, strconv.Itoa(port)))
}

// EnsureMinimalConfigsWithHealthEndpoint materializes minimal configs using the
// configured healthEndpoint host:port when provided, defaulting to 127.0.0.1:13133.
func EnsureMinimalConfigsWithHealthEndpoint(dir, healthEndpoint string) (localPath string, fallbackPath string, err error) {
	if dir == "" {
		return "", "", fmt.Errorf("Supervisor state directory is required for minimal configs")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create minimal config directory: %w", err)
	}
	localYAML := fleetconfig.MinimalLocalYAML
	fallbackYAML := fleetconfig.FallbackYAML
	if hostPort := parseHealthHostPort(healthEndpoint); hostPort != "" && hostPort != defaultHealthHostPort {
		localYAML = bytes.ReplaceAll(localYAML, []byte(defaultHealthHostPort), []byte(hostPort))
		fallbackYAML = bytes.ReplaceAll(fallbackYAML, []byte(defaultHealthHostPort), []byte(hostPort))
		if mHost, mPort, ok := DeriveCollectorMetricsHostPort(healthEndpoint); ok {
			localYAML = rewriteSelfTelemetryMetrics(localYAML, mHost, mPort)
		} else {
			localYAML = disableSelfTelemetryMetrics(localYAML)
		}
	}
	localPath = filepath.Join(dir, minimalLocalFilename)
	if err := writeAtomicFile(localPath, localYAML, 0o600); err != nil {
		return "", "", fmt.Errorf("write minimal local config: %w", err)
	}
	fallbackPath = filepath.Join(dir, minimalFallbackFilename)
	if err := writeAtomicFile(fallbackPath, fallbackYAML, 0o600); err != nil {
		return "", "", fmt.Errorf("write minimal fallback config: %w", err)
	}
	return localPath, fallbackPath, nil
}

func rewriteSelfTelemetryMetrics(raw []byte, host string, port int) []byte {
	const defaultBlock = "                host: 127.0.0.1\n                port: 13135"
	replacement := fmt.Sprintf("                host: %s\n                port: %d", host, port)
	normalized := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(normalized, []byte(defaultBlock), []byte(replacement))
}

func disableSelfTelemetryMetrics(raw []byte) []byte {
	const enabledBlock = "    metrics:\n      level: basic\n      readers:\n        - pull:\n            exporter:\n              prometheus:\n                host: 127.0.0.1\n                port: 13135"
	const disabledBlock = "    metrics:\n      level: none"
	normalized := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(normalized, []byte(enabledBlock), []byte(disabledBlock))
}

func parseHealthHostPort(healthEndpoint string) string {
	trimmed := strings.TrimSpace(healthEndpoint)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "http://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Host)
}

func writeAtomicFile(path string, content []byte, perm os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
