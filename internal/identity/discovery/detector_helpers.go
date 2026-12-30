package discovery

import (
	"context"
	"fmt"
	"net"
	"slices"
	"time"
)

func collectProcessInfos(ctx context.Context, d Detector) []ProcessInfo {
	if d.ProcessDetails != nil {
		return d.ProcessDetails(ctx)
	}
	procFn := d.Process
	if procFn == nil {
		procFn = scanHostProcesses
	}
	names := procFn(ctx)
	out := make([]ProcessInfo, 0, len(names))
	for _, name := range names {
		out = append(out, ProcessInfo{Name: name})
	}
	return out
}

func appendUniquePort(ports []int, port int) []int {
	if slices.Contains(ports, port) || len(ports) >= 16 {
		return ports
	}
	ports = append(ports, port)
	slices.Sort(ports)
	return ports
}

func appendUniqueSignal(signals []string, sig string) []string {
	sig = truncateString(sig, 128)
	if sig == "" || slices.Contains(signals, sig) || len(signals) >= MaxSignals {
		return signals
	}
	return append(signals, sig)
}

func boundSignals(in []string) []string {
	out := make([]string, 0, min(len(in), MaxSignals))
	for _, s := range in {
		out = appendUniqueSignal(out, s)
	}
	return out
}

func buildTCPFallbackTargets(rules *RuleSet) []tcpTarget {
	if rules == nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []tcpTarget
	for _, r := range rules.Rules() {
		if !r.Supported || seen[r.Stack] || len(r.DefaultPorts) == 0 {
			continue
		}
		for _, port := range r.DefaultPorts {
			if port <= 0 || port > 65535 || port == 80 || port == 443 {
				continue
			}
			seen[r.Stack] = true
			out = append(out, tcpTarget{
				stack: r.Stack,
				addr:  fmt.Sprintf("127.0.0.1:%d", port),
				port:  port,
			})
			break
		}
	}
	return out
}

func defaultTCPProbe(ctx context.Context, addr string) bool {
	dialer := net.Dialer{Timeout: 200 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
