package identity

import (
	"net"
	"slices"
	"testing"
)

func TestSanitizeHardwareFieldAndPlaceholders(t *testing.T) {
	for _, placeholder := range []string{
		"",
		"  ",
		"To Be Filled By O.E.M.",
		"Default string",
		"Not Specified",
		"None",
		"N/A",
		"System Serial Number",
		"00000000",
	} {
		if got := sanitizeHardwareField(placeholder, true); got != "" {
			t.Fatalf("expected placeholder %q to sanitize to empty, got %q", placeholder, got)
		}
	}

	if got := sanitizeHardwareField("  LENOVO\r\n\tCorp  ", true); got != "LENOVO Corp" {
		t.Fatalf("unexpected sanitized vendor: %q", got)
	}
	if got := sanitizeHardwareField("Ubuntu 24.04.1 LTS", false); got != "Ubuntu 24.04.1 LTS" {
		t.Fatalf("unexpected sanitized os version: %q", got)
	}
}

func TestCollectNonLoopbackIPs_FiltersOrdersAndCaps(t *testing.T) {
	orig := collectInterfaceAddrsFn
	t.Cleanup(func() { collectInterfaceAddrsFn = orig })

	collectInterfaceAddrsFn = func() ([]net.Addr, error) {
		return []net.Addr{
			&net.IPNet{IP: net.ParseIP("127.0.0.1"), Mask: net.CIDRMask(8, 32)},
			&net.IPNet{IP: net.ParseIP("::1"), Mask: net.CIDRMask(128, 128)},
			&net.IPNet{IP: net.ParseIP("169.254.10.2"), Mask: net.CIDRMask(16, 32)},
			&net.IPNet{IP: net.ParseIP("fe80::1"), Mask: net.CIDRMask(64, 128)},
			&net.IPNet{IP: net.ParseIP("2001:db8::10"), Mask: net.CIDRMask(64, 128)},
			&net.IPNet{IP: net.ParseIP("10.20.30.40"), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.ParseIP("10.20.30.40"), Mask: net.CIDRMask(24, 32)},
			&net.IPNet{IP: net.ParseIP("192.168.1.50"), Mask: net.CIDRMask(24, 32)},
		}, nil
	}

	got := collectNonLoopbackIPs()
	want := []string{"10.20.30.40", "192.168.1.50", "2001:db8::10"}
	if !slices.Equal(got, want) {
		t.Fatalf("got IPs %v, want %v", got, want)
	}
}
