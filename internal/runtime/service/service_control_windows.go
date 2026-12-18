//go:build windows

package agentinstallation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// RestartInstalledService restarts the named Windows service if it is registered
// in the Service Control Manager. It returns (false, nil) when the service does
// not exist yet.
func RestartInstalledService(ctx context.Context, serviceName string) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("Windows service context is required")
	}
	trimmed := strings.TrimSpace(serviceName)
	if trimmed == "" {
		return false, nil
	}
	serviceManager, err := mgr.Connect()
	if err != nil {
		return false, fmt.Errorf("connect to Windows Service Control Manager: %w", err)
	}
	defer serviceManager.Disconnect()

	service, err := serviceManager.OpenService(trimmed)
	if errors.Is(err, windowsErrorServiceDoesNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open Windows service %q: %w", trimmed, err)
	}
	service.Close()

	if err := (windowsSCMServiceManager{}).Restart(ctx, trimmed); err != nil {
		return true, err
	}
	return true, nil
}

// IsServiceRunning reports whether the named Windows service exists and is
// currently running or starting.
func IsServiceRunning(ctx context.Context, serviceName string) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("Windows service context is required")
	}
	trimmed := strings.TrimSpace(serviceName)
	if trimmed == "" {
		return false, nil
	}
	serviceManager, err := mgr.Connect()
	if err != nil {
		return false, fmt.Errorf("connect to Windows Service Control Manager: %w", err)
	}
	defer serviceManager.Disconnect()

	service, err := serviceManager.OpenService(trimmed)
	if errors.Is(err, windowsErrorServiceDoesNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("open Windows service %q: %w", trimmed, err)
	}
	defer service.Close()

	status, err := service.Query()
	if err != nil {
		return false, fmt.Errorf("query Windows service %q: %w", trimmed, err)
	}
	return status.State == svc.Running || status.State == svc.StartPending, nil
}
