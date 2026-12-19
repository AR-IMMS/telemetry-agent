//go:build windows

package identity

import "testing"

func TestWindowsSystemHardwareFallsBackToCIM(t *testing.T) {
	origReg := readWindowsBIOSRegistryFn
	origCIM := queryWindowsCIMHardwareFn
	t.Cleanup(func() {
		readWindowsBIOSRegistryFn = origReg
		queryWindowsCIMHardwareFn = origCIM
	})

	readWindowsBIOSRegistryFn = func() (string, string) {
		return "LENOVO", "To Be Filled By O.E.M."
	}
	queryWindowsCIMHardwareFn = func() (string, string) {
		return "LENOVO", "PF3A9K21"
	}

	vendor, serial := collectSystemHardware()
	if vendor != "LENOVO" || serial != "PF3A9K21" {
		t.Fatalf("got vendor=%q serial=%q", vendor, serial)
	}
}

func TestParseWindowsCIMHardwareJSON(t *testing.T) {
	vendor, serial := parseWindowsCIMHardwareJSON([]byte(`{"vendor":"Dell Inc.","serial":"SN12345"}`))
	if vendor != "Dell Inc." || serial != "SN12345" {
		t.Fatalf("unexpected CIM JSON parse: vendor=%q serial=%q", vendor, serial)
	}
}
