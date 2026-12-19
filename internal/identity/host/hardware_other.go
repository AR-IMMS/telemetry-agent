//go:build !windows && !linux

package identity

func collectSystemHardware() (vendor, serial string) {
	return "", ""
}
