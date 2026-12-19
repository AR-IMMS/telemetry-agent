//go:build linux

package identity

import "os"

var (
	linuxVendorPaths = []string{
		"/sys/class/dmi/id/sys_vendor",
		"/sys/class/dmi/id/board_vendor",
		"/sys/class/dmi/id/chassis_vendor",
	}
	linuxSerialPaths = []string{
		"/sys/class/dmi/id/product_serial",
		"/sys/class/dmi/id/board_serial",
		"/sys/class/dmi/id/chassis_serial",
	}
)

func collectSystemHardware() (vendor, serial string) {
	vendor = readFirstValidDMIValue(linuxVendorPaths)
	serial = readFirstValidDMIValue(linuxSerialPaths)
	return vendor, serial
}

func readFirstValidDMIValue(paths []string) string {
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if cleaned := sanitizeHardwareField(string(raw), true); cleaned != "" {
			return cleaned
		}
	}
	return ""
}
