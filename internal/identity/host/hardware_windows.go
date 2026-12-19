//go:build windows

package identity

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

const windowsHardwareQueryTimeout = 2 * time.Second

var (
	readWindowsBIOSRegistryFn = readWindowsBIOSRegistry
	queryWindowsCIMHardwareFn = queryWindowsCIMHardware
)

func collectSystemHardware() (vendor, serial string) {
	vendor, serial = readWindowsBIOSRegistryFn()
	if sanitizeHardwareField(vendor, true) != "" && sanitizeHardwareField(serial, true) != "" {
		return vendor, serial
	}
	cimVendor, cimSerial := queryWindowsCIMHardwareFn()
	if sanitizeHardwareField(vendor, true) == "" {
		vendor = cimVendor
	}
	if sanitizeHardwareField(serial, true) == "" {
		serial = cimSerial
	}
	return vendor, serial
}

func readWindowsBIOSRegistry() (vendor, serial string) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\BIOS`, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	defer key.Close()

	vendor, _, _ = key.GetStringValue("SystemManufacturer")
	if strings.TrimSpace(vendor) == "" {
		vendor, _, _ = key.GetStringValue("BaseBoardManufacturer")
	}
	serial, _, _ = key.GetStringValue("SystemSerialNumber")
	if strings.TrimSpace(serial) == "" {
		serial, _, _ = key.GetStringValue("BaseBoardSerialNumber")
	}
	return vendor, serial
}

func queryWindowsCIMHardware() (vendor, serial string) {
	ctx, cancel := context.WithTimeout(context.Background(), windowsHardwareQueryTimeout)
	defer cancel()

	script := `$cs = Get-CimInstance -ClassName Win32_ComputerSystem -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty Manufacturer; ` +
		`$bios = Get-CimInstance -ClassName Win32_BIOS -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty SerialNumber; ` +
		`[PSCustomObject]@{ vendor = "$cs"; serial = "$bios" } | ConvertTo-Json -Compress`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	out, err := cmd.Output()
	if err != nil {
		return "", ""
	}
	return parseWindowsCIMHardwareJSON(out)
}

func parseWindowsCIMHardwareJSON(raw []byte) (string, string) {
	var parsed struct {
		Vendor string `json:"vendor"`
		Serial string `json:"serial"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", ""
	}
	return parsed.Vendor, parsed.Serial
}
