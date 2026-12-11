//go:build !windows && !unix

package tui

// IsElevated conservatively reports true on unsupported platforms.
func IsElevated() bool { return true }

// ElevationHint returns a generic privilege escalation hint.
func ElevationHint() string {
	return "Re-run this command with Administrator/root privileges."
}
