//go:build unix

package tui

import "os"

// IsElevated reports whether the current Unix process is running as root (euid 0).
func IsElevated() bool {
	return os.Geteuid() == 0
}

// ElevationHint returns the platform-specific instruction to re-run with elevated privileges.
func ElevationHint() string {
	return "Re-run this command with sudo (e.g. 'sudo agentctl ...')."
}
