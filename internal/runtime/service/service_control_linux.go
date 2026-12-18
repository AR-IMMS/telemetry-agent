//go:build linux

package agentinstallation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// RestartInstalledService restarts the named systemd unit if its unit file is
// present on the host. It returns (false, nil) when the unit is not installed.
func RestartInstalledService(ctx context.Context, serviceName string) (bool, error) {
	unitName, installed, err := inspectSystemdUnit(serviceName)
	if err != nil || !installed {
		return false, err
	}
	if ctx == nil {
		return false, fmt.Errorf("systemd restart context is required")
	}
	if err := exec.CommandContext(ctx, "systemctl", "restart", unitName).Run(); err != nil {
		return true, fmt.Errorf("restart systemd service %q: %w", unitName, err)
	}
	return true, nil
}

// IsServiceRunning reports whether the named systemd unit exists and is active.
func IsServiceRunning(ctx context.Context, serviceName string) (bool, error) {
	unitName, installed, err := inspectSystemdUnit(serviceName)
	if err != nil || !installed {
		return false, err
	}
	if ctx == nil {
		return false, fmt.Errorf("systemd status context is required")
	}
	err = exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unitName).Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return false, nil
	}
	return false, fmt.Errorf("query systemd service %q: %w", unitName, err)
}

func inspectSystemdUnit(serviceName string) (string, bool, error) {
	trimmed := strings.TrimSpace(serviceName)
	if trimmed == "" {
		return "", false, nil
	}
	if filepath.Base(trimmed) != trimmed {
		return "", false, fmt.Errorf("systemd service name is invalid: %q", trimmed)
	}
	unitName := trimmed + ".service"
	if _, err := os.Stat(path.Join(systemdUnitDirectory, unitName)); os.IsNotExist(err) {
		return unitName, false, nil
	} else if err != nil {
		return "", false, fmt.Errorf("inspect systemd unit %q: %w", unitName, err)
	}
	return unitName, true, nil
}
