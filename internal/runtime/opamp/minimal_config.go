package opampsupervisorconfig

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	fleetconfig "github.com/ar-imms/telemetry-agent/configs/fleet"
)

const (
	minimalLocalFilename    = "otel-minimal.yaml"
	minimalFallbackFilename = "otel-fallback.yaml"
)

// EnsureMinimalConfigs atomically materializes the minimal local and fallback
// Collector configs into dir so opampsupervisor can merge $REMOTE_CONFIG cleanly
// while keeping health_check (127.0.0.1:13133) available for readiness checks.
func EnsureMinimalConfigs(dir string) (localPath string, fallbackPath string, err error) {
	return EnsureMinimalConfigsWithHealthEndpoint(dir, "")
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
	if hostPort := parseHealthHostPort(healthEndpoint); hostPort != "" && hostPort != "127.0.0.1:13133" {
		localYAML = bytes.ReplaceAll(localYAML, []byte("127.0.0.1:13133"), []byte(hostPort))
		fallbackYAML = bytes.ReplaceAll(fallbackYAML, []byte("127.0.0.1:13133"), []byte(hostPort))
		// Keep parallel E2E tests using ephemeral health ports from colliding on the fixed self-metrics port 13135.
		localYAML = disableSelfTelemetryMetrics(localYAML)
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
