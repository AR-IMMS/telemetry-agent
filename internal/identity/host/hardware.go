package identity

import (
	"net"
	"net/netip"
	"runtime"
	"strings"
)

const (
	maxHardwareFieldLength = 128
	maxHardwareIPs         = 8
)

// HardwareInfo captures bounded, non-authoritative host hardware metadata.
type HardwareInfo struct {
	SerialNumber string   `json:"serial_number,omitempty"`
	Vendor       string   `json:"vendor,omitempty"`
	CPUArch      string   `json:"cpu_arch,omitempty"`
	OS           string   `json:"os,omitempty"`
	OSVersion    string   `json:"os_version,omitempty"`
	PrimaryIP    string   `json:"primary_ip,omitempty"`
	IPAddresses  []string `json:"ip_addresses,omitempty"`
}

var collectInterfaceAddrsFn = net.InterfaceAddrs

// CollectHardwareInfo gathers host hardware and OS metadata on a best-effort basis.
// Missing or restricted fields remain empty so startup never fails.
func CollectHardwareInfo() HardwareInfo {
	info := HardwareInfo{
		OS:      runtime.GOOS,
		CPUArch: runtime.GOARCH,
	}

	if details, err := collectEnvironmentPlatformDetails(); err == nil {
		osDesc := strings.TrimSpace(details.Distribution)
		if v := strings.TrimSpace(details.Version); v != "" {
			if osDesc != "" && !strings.Contains(strings.ToLower(osDesc), strings.ToLower(v)) {
				osDesc = osDesc + " " + v
			} else if osDesc == "" {
				osDesc = v
			}
		}
		if osDesc == "" {
			osDesc = strings.TrimSpace(details.Release)
		}
		info.OSVersion = sanitizeHardwareField(osDesc, false)
	}

	vendor, serial := collectSystemHardware()
	info.Vendor = sanitizeHardwareField(vendor, true)
	info.SerialNumber = sanitizeHardwareField(serial, true)

	ips := collectNonLoopbackIPs()
	if len(ips) > 0 {
		info.PrimaryIP = ips[0]
		info.IPAddresses = ips
	}
	return info
}

func collectNonLoopbackIPs() []string {
	addrs, err := collectInterfaceAddrsFn()
	if err != nil {
		return nil
	}
	var ipv4s []string
	var ipv6s []string
	seen := make(map[netip.Addr]struct{})
	for _, raw := range addrs {
		var ip net.IP
		switch v := raw.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil {
			continue
		}
		addr, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		addr = addr.Unmap()
		if !addr.IsValid() || addr.IsLoopback() || addr.IsUnspecified() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() {
			continue
		}
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		if addr.Is4() {
			ipv4s = append(ipv4s, addr.String())
		} else {
			ipv6s = append(ipv6s, addr.String())
		}
	}
	ordered := make([]string, 0, len(ipv4s)+len(ipv6s))
	ordered = append(ordered, ipv4s...)
	ordered = append(ordered, ipv6s...)
	if len(ordered) > maxHardwareIPs {
		ordered = ordered[:maxHardwareIPs]
	}
	return ordered
}

func sanitizeHardwareField(raw string, rejectPlaceholders bool) string {
	cleaned := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, raw)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		return ""
	}
	if rejectPlaceholders && isHardwarePlaceholder(cleaned) {
		return ""
	}
	if len(cleaned) > maxHardwareFieldLength {
		cleaned = strings.TrimSpace(cleaned[:maxHardwareFieldLength])
	}
	return cleaned
}

func isHardwarePlaceholder(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "",
		"to be filled by o.e.m.",
		"default string",
		"not specified",
		"not available",
		"none",
		"n/a",
		"na",
		"unknown",
		"system serial number",
		"chassis serial number",
		"0",
		"00000000",
		"00000000-0000-0000-0000-000000000000",
		"ffffffff-ffff-ffff-ffff-ffffffffffff":
		return true
	default:
		return false
	}
}
