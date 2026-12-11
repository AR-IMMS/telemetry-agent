//go:build windows

package tui

import "golang.org/x/sys/windows"

// IsElevated reports whether the current Windows process holds Administrator privileges.
func IsElevated() bool {
	token := windows.GetCurrentProcessToken()
	return token.IsElevated()
}

// ElevationHint returns the platform-specific instruction to re-run with elevated privileges.
func ElevationHint() string {
	return "Re-run this command in an elevated Administrator PowerShell."
}
