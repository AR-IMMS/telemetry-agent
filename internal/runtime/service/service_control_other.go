//go:build !windows && !linux

package agentinstallation

import "context"

// RestartInstalledService is unsupported outside Windows and Linux.
func RestartInstalledService(context.Context, string) (bool, error) {
	return false, nil
}

// IsServiceRunning is unsupported outside Windows and Linux.
func IsServiceRunning(context.Context, string) (bool, error) {
	return false, nil
}
