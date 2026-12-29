package discovery

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"runtime"
	"slices"
	"strings"
	"time"
)

type tcpTarget struct {
	stack string
	addr  string
	port  int
}

// Detector combines Docker container inspection, systemd units, host process/cmdline
// inspection, listening-socket PID correlation, safe config/env hints, and loopback
// TCP fallback probes into a bounded Report.
type Detector struct {
	Rules            *RuleSet
	Docker           DockerScanner
	Process          func(ctx context.Context) []string
	ProcessDetails   func(ctx context.Context) []ProcessInfo
	ListeningSockets func(ctx context.Context) []ListeningSocket
	SystemdUnits     func(ctx context.Context) []SystemdUnit
	ConfigHints      func(ctx context.Context, rules []StackRule) map[string][]string
	TCPProbe         func(ctx context.Context, addr string) bool
	Now              func() time.Time
}

// NewDefaultDetector returns a Detector wired to the local host scanners and rules.
func NewDefaultDetector() Detector {
	rules, err := LoadRulesFromEnv()
	if err != nil {
		slog.Warn("failed to load custom discovery rules; using embedded defaults", "error", err)
	}
	return Detector{
		Rules:            rules,
		Docker:           DefaultDockerScanner,
		Process:          scanHostProcesses,
		ProcessDetails:   scanHostProcessDetails,
		ListeningSockets: scanListeningSockets,
		SystemdUnits:     scanSystemdUnits,
		ConfigHints:      ScanConfigAndEnvHints,
		TCPProbe:         defaultTCPProbe,
		Now:              time.Now,
	}
}

// Scan executes multi-signal host stack discovery and returns a deterministically
// sorted, bounded Report.
func (d Detector) Scan(ctx context.Context) Report {
	nowFn := d.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	rules := d.Rules
	if rules == nil {
		rules = DefaultRules()
	}
	dockerScanner := d.Docker
	if dockerScanner == nil {
		dockerScanner = DefaultDockerScanner
	}
	tcpProbe := d.TCPProbe
	if tcpProbe == nil {
		tcpProbe = defaultTCPProbe
	}

	supported := []DetectedStack{
		{
			Stack:      StackHost,
			Supported:  true,
			Source:     SourceHostBaseline,
			Confidence: ConfidenceHigh,
			RuntimeEnv: RuntimeHost,
			Name:       "host",
			Signals:    []string{"host_baseline"},
		},
	}
	unknown := make([]DetectedStack, 0)
	// Tracks host-level stacks already discovered so fallback probes do not duplicate them.
	detectedSupportedStacks := make(map[string]bool)
	detectedUnsupportedStacks := make(map[string]bool)
	// Track host-level entries by stack so listening ports & config hints enrich them.
	hostIdxByStack := make(map[string]int)
	unsupportedIdxByStack := make(map[string]int)

	dockerAccess, containers, dockerErr := dockerScanner(ctx)
	if dockerAccess == "" {
		if dockerErr != nil {
			dockerAccess = classifyDockerError(dockerErr)
		} else {
			dockerAccess = DockerAccessUnavailable
		}
	}

	if dockerAccess == DockerAccessAccessible {
		supported = append(supported, DetectedStack{
			Stack:      StackDocker,
			Supported:  true,
			Source:     SourceDockerContainer,
			Confidence: ConfidenceHigh,
			RuntimeEnv: RuntimeContainer,
			Name:       "docker",
			Signals:    []string{"docker_daemon"},
		})
		for _, c := range containers {
			rule, repo, matched := rules.MatchImage(c.Image)
			if matched && rule.Supported {
				detectedSupportedStacks[rule.Stack] = true
				normName := truncateString(repoBase(repo), 128)
				supported = append(supported, DetectedStack{
					Stack:         rule.Stack,
					Supported:     true,
					Source:        SourceDockerContainer,
					Confidence:    ConfidenceHigh,
					RuntimeEnv:    RuntimeContainer,
					RuleID:        rule.ID,
					Priority:      rule.Priority,
					TemplateHint:  rule.TelemetryTemplate,
					Signals:       appendUniqueSignal(nil, "docker_image:"+truncateString(repo, 96)),
					Name:          normName,
					Image:         truncateString(c.Image, 128),
					ContainerName: truncateString(c.Name, 128),
					EndpointHint:  endpointHintFromPorts(rule.Stack, c.Ports),
					Ports:         slices.Clone(c.Ports),
				})
			} else {
				stackName := StackUnknown
				ruleID := ""
				priority := 0
				sigs := appendUniqueSignal(nil, "docker_image:"+truncateString(repo, 96))
				if matched {
					stackName = rule.Stack
					ruleID = rule.ID
					priority = rule.Priority
					detectedUnsupportedStacks[rule.Stack] = true
				}
				unknown = append(unknown, DetectedStack{
					Stack:         stackName,
					Supported:     false,
					Source:        SourceDockerContainer,
					Confidence:    ConfidenceHigh,
					RuntimeEnv:    RuntimeContainer,
					RuleID:        ruleID,
					Priority:      priority,
					Signals:       sigs,
					Name:          truncateString(repo, 128),
					Image:         truncateString(c.Image, 128),
					ContainerName: truncateString(c.Name, 128),
					Ports:         slices.Clone(c.Ports),
				})
			}
		}
	}

	// Collect running systemd units to distinguish systemd-managed services from bare host processes.
	systemdStacks := make(map[string]string)
	if d.SystemdUnits != nil {
		for _, unit := range d.SystemdUnits(ctx) {
			if rule, ok := rules.MatchSystemdUnit(unit.Name); ok {
				systemdStacks[rule.Stack] = unit.Name
				if rule.Supported {
					if !detectedSupportedStacks[rule.Stack] {
						detectedSupportedStacks[rule.Stack] = true
						idx := len(supported)
						hostIdxByStack[rule.Stack] = idx
						supported = append(supported, DetectedStack{
							Stack:        rule.Stack,
							Supported:    true,
							Source:       SourceSystemdUnit,
							Confidence:   ConfidenceHigh,
							RuntimeEnv:   RuntimeSystemd,
							RuleID:       rule.ID,
							Priority:     rule.Priority,
							TemplateHint: rule.TelemetryTemplate,
							Signals:      []string{"systemd:" + unit.Name},
							Name:         truncateString(strings.TrimSuffix(unit.Name, ".service"), 128),
							EndpointHint: defaultEndpointForStack(rule.Stack),
						})
					}
				} else if !detectedUnsupportedStacks[rule.Stack] {
					detectedUnsupportedStacks[rule.Stack] = true
					unsupportedIdxByStack[rule.Stack] = len(unknown)
					unknown = append(unknown, DetectedStack{
						Stack:      rule.Stack,
						Supported:  false,
						Source:     SourceSystemdUnit,
						Confidence: ConfidenceHigh,
						RuntimeEnv: RuntimeSystemd,
						RuleID:     rule.ID,
						Priority:   rule.Priority,
						Signals:    []string{"systemd:" + unit.Name},
						Name:       truncateString(strings.TrimSuffix(unit.Name, ".service"), 128),
					})
				}
			}
		}
	}

	// Collect process metadata (name + sanitized cmdline + PID).
	procs := collectProcessInfos(ctx, d)
	procByPID := make(map[int]ProcessInfo, len(procs))
	for _, p := range procs {
		if p.PID > 0 {
			procByPID[p.PID] = p
		}
		rule, sigs, matched := rules.MatchProcess(p.Name, p.Cmdline)
		if !matched {
			continue
		}
		runtimeEnv := RuntimeHost
		if unitName, isSys := systemdStacks[rule.Stack]; isSys {
			runtimeEnv = RuntimeSystemd
			sigs = appendUniqueSignal(sigs, "systemd:"+unitName)
		}
		if rule.Supported {
			if idx, exists := hostIdxByStack[rule.Stack]; exists {
				for _, sig := range sigs {
					supported[idx].Signals = appendUniqueSignal(supported[idx].Signals, sig)
				}
				continue
			}
			if detectedSupportedStacks[rule.Stack] {
				continue
			}
			detectedSupportedStacks[rule.Stack] = true
			hostIdxByStack[rule.Stack] = len(supported)
			supported = append(supported, DetectedStack{
				Stack:        rule.Stack,
				Supported:    true,
				Source:       SourceHostProcess,
				Confidence:   ConfidenceHigh,
				RuntimeEnv:   runtimeEnv,
				RuleID:       rule.ID,
				Priority:     rule.Priority,
				TemplateHint: rule.TelemetryTemplate,
				Signals:      sigs,
				Name:         truncateString(p.Name, 128),
				EndpointHint: defaultEndpointForStack(rule.Stack),
			})
		} else if !detectedUnsupportedStacks[rule.Stack] {
			detectedUnsupportedStacks[rule.Stack] = true
			unsupportedIdxByStack[rule.Stack] = len(unknown)
			unknown = append(unknown, DetectedStack{
				Stack:      rule.Stack,
				Supported:  false,
				Source:     SourceHostProcess,
				Confidence: ConfidenceHigh,
				RuntimeEnv: runtimeEnv,
				RuleID:     rule.ID,
				Priority:   rule.Priority,
				Signals:    sigs,
				Name:       truncateString(p.Name, 128),
			})
		}
	}

	// Listening-socket + PID correlation attributes non-default ports accurately
	// and tracks ports with known non-matching owners to prevent false positives on TCP fallback.
	unknownOwnedPorts := make(map[int]bool)
	if d.ListeningSockets != nil {
		for _, sock := range d.ListeningSockets(ctx) {
			if sock.Port <= 0 || sock.Port > 65535 {
				continue
			}
			ownerName := sock.ProcessName
			ownerCmd := ""
			if p, ok := procByPID[sock.PID]; ok {
				if ownerName == "" {
					ownerName = p.Name
				}
				ownerCmd = p.Cmdline
			}
			rule, sigs, matched := rules.MatchProcess(ownerName, ownerCmd)
			if !matched {
				// Record explicitly owned ports so default-port TCP probes do not misattribute them.
				if strings.TrimSpace(ownerName) != "" || sock.PID > 0 {
					unknownOwnedPorts[sock.Port] = true
				}
				continue
			}
			sigs = appendUniqueSignal(sigs, fmt.Sprintf("listening_port:%d", sock.Port))
			if !rule.Supported {
				if uIdx, exists := unsupportedIdxByStack[rule.Stack]; exists {
					unknown[uIdx].Ports = appendUniquePort(unknown[uIdx].Ports, sock.Port)
					unknown[uIdx].EndpointHint = endpointHintFromPorts(rule.Stack, unknown[uIdx].Ports)
					for _, sig := range sigs {
						unknown[uIdx].Signals = appendUniqueSignal(unknown[uIdx].Signals, sig)
					}
				}
				continue
			}
			if idx, exists := hostIdxByStack[rule.Stack]; exists {
				supported[idx].Ports = appendUniquePort(supported[idx].Ports, sock.Port)
				supported[idx].EndpointHint = endpointHintFromPorts(rule.Stack, supported[idx].Ports)
				for _, sig := range sigs {
					supported[idx].Signals = appendUniqueSignal(supported[idx].Signals, sig)
				}
				continue
			}
			if detectedSupportedStacks[rule.Stack] {
				continue
			}
			runtimeEnv := RuntimeHost
			if _, isSys := systemdStacks[rule.Stack]; isSys {
				runtimeEnv = RuntimeSystemd
			}
			detectedSupportedStacks[rule.Stack] = true
			hostIdxByStack[rule.Stack] = len(supported)
			supported = append(supported, DetectedStack{
				Stack:        rule.Stack,
				Supported:    true,
				Source:       SourceListeningPort,
				Confidence:   ConfidenceHigh,
				RuntimeEnv:   runtimeEnv,
				RuleID:       rule.ID,
				Priority:     rule.Priority,
				TemplateHint: rule.TelemetryTemplate,
				Signals:      sigs,
				Name:         truncateString(ownerName, 128),
				EndpointHint: fmt.Sprintf("127.0.0.1:%d", sock.Port),
				Ports:        []int{sock.Port},
			})
		}
	}

	// Safe config file / env key presence hints enrich detected stacks or emit low-confidence entries.
	if d.ConfigHints != nil {
		hintsByRule := d.ConfigHints(ctx, rules.Rules())
		for _, r := range rules.Rules() {
			hints := hintsByRule[r.ID]
			if len(hints) == 0 {
				continue
			}
			if idx, exists := hostIdxByStack[r.Stack]; exists {
				for _, h := range hints {
					supported[idx].Signals = appendUniqueSignal(supported[idx].Signals, h)
				}
				continue
			}
			if !r.Supported {
				if uIdx, exists := unsupportedIdxByStack[r.Stack]; exists {
					for _, h := range hints {
						unknown[uIdx].Signals = appendUniqueSignal(unknown[uIdx].Signals, h)
					}
				}
				continue
			}
			if r.Supported && !detectedSupportedStacks[r.Stack] {
				detectedSupportedStacks[r.Stack] = true
				hostIdxByStack[r.Stack] = len(supported)
				supported = append(supported, DetectedStack{
					Stack:        r.Stack,
					Supported:    true,
					Source:       SourceConfigHint,
					Confidence:   ConfidenceLow,
					RuntimeEnv:   RuntimeHost,
					RuleID:       r.ID,
					Priority:     r.Priority,
					TemplateHint: r.TelemetryTemplate,
					Signals:      boundSignals(hints),
					Name:         r.Stack,
					EndpointHint: defaultEndpointForStack(r.Stack),
				})
			}
		}
	}

	// Loopback TCP probe fallback derives targets from supported rules' default ports
	// (skipping HTTP 80/443 generic web ports) and never overrides a port with a known unrelated owner.
	for _, target := range buildTCPFallbackTargets(rules) {
		if detectedSupportedStacks[target.stack] || unknownOwnedPorts[target.port] {
			continue
		}
		if tcpProbe(ctx, target.addr) {
			detectedSupportedStacks[target.stack] = true
			rule, _ := rules.MatchDefaultPort(target.port)
			supported = append(supported, DetectedStack{
				Stack:        target.stack,
				Supported:    true,
				Source:       SourceTCPPort,
				Confidence:   ConfidenceMedium,
				RuntimeEnv:   RuntimeHost,
				RuleID:       rule.ID,
				Priority:     rule.Priority,
				TemplateHint: rule.TelemetryTemplate,
				Signals:      []string{fmt.Sprintf("tcp_probe:%d", target.port)},
				Name:         target.stack,
				EndpointHint: target.addr,
				Ports:        []int{target.port},
			})
		}
	}

	slices.SortFunc(supported, compareDetectedStack)
	slices.SortFunc(unknown, compareDetectedStack)

	if len(unknown) > MaxUnknownStacks {
		unknown = unknown[:MaxUnknownStacks]
	}
	all := make([]DetectedStack, 0, len(supported)+len(unknown))
	all = append(all, supported...)
	all = append(all, unknown...)
	if len(all) > MaxDetectedStacks {
		all = all[:MaxDetectedStacks]
	}

	return Report{
		OS:             runtime.GOOS,
		DockerAccess:   dockerAccess,
		DetectedStacks: all,
		ScannedAt:      nowFn().UTC(),
	}
}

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
