package opampsupervisorconfig

import (
	"fmt"
	"os"
	"path/filepath"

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
	if dir == "" {
		return "", "", fmt.Errorf("Supervisor state directory is required for minimal configs")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", fmt.Errorf("create minimal config directory: %w", err)
	}
	localPath = filepath.Join(dir, minimalLocalFilename)
	if err := writeAtomicFile(localPath, fleetconfig.MinimalLocalYAML, 0o600); err != nil {
		return "", "", fmt.Errorf("write minimal local config: %w", err)
	}
	fallbackPath = filepath.Join(dir, minimalFallbackFilename)
	if err := writeAtomicFile(fallbackPath, fleetconfig.FallbackYAML, 0o600); err != nil {
		return "", "", fmt.Errorf("write minimal fallback config: %w", err)
	}
	return localPath, fallbackPath, nil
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
