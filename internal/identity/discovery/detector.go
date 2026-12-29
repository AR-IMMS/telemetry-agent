package discovery

import (
	"context"
	"net"
	"runtime"
	"slices"
	"time"
)

type tcpTarget struct {
	stack string
	addr  string
	port  int
}

var defaultTCPProbes = []tcpTarget{
	{stack: StackPostgreSQL, addr: "127.0.0.1:5432", port: 5432},
	{stack: StackMongoDB, addr: "127.0.0.1:27017", port: 27017},
	{stack: StackRedis, addr: "127.0.0.1:6379", port: 6379},
}

// Detector combines Docker container inspection, host process inspection,
// and loopback TCP fallback probes into a bounded Report.
type Detector struct {
	Docker   DockerScanner
	Process  func(ctx context.Context) []string
	TCPProbe func(ctx context.Context, addr string) bool
	Now      func() time.Time
}

// NewDefaultDetector returns a Detector wired to the local host scanners.
func NewDefaultDetector() Detector {
	return Detector{
		Docker:   DefaultDockerScanner,
		Process:  scanHostProcesses,
		TCPProbe: defaultTCPProbe,
		Now:      time.Now,
	}
}

// Scan executes host stack discovery and returns a deterministically sorted,
// bounded Report.
func (d Detector) Scan(ctx context.Context) Report {
	nowFn := d.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	dockerScanner := d.Docker
	if dockerScanner == nil {
		dockerScanner = DefaultDockerScanner
	}
	procScanner := d.Process
	if procScanner == nil {
		procScanner = scanHostProcesses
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
			Name:       "host",
		},
	}
	unknown := make([]DetectedStack, 0)
	detectedSupportedStacks := make(map[string]bool)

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
			Name:       "docker",
		})
		for _, c := range containers {
			stack, isSupported, normName := MatchDockerImage(c.Image)
			if isSupported {
				detectedSupportedStacks[stack] = true
				supported = append(supported, DetectedStack{
					Stack:         stack,
					Supported:     true,
					Source:        SourceDockerContainer,
					Confidence:    ConfidenceHigh,
					Name:          truncateString(normName, 128),
					Image:         truncateString(c.Image, 128),
					ContainerName: truncateString(c.Name, 128),
					EndpointHint:  endpointHintFromPorts(stack, c.Ports),
					Ports:         c.Ports,
				})
			} else {
				unknown = append(unknown, DetectedStack{
					Stack:         StackUnknown,
					Supported:     false,
					Source:        SourceDockerContainer,
					Confidence:    ConfidenceHigh,
					Name:          truncateString(normName, 128),
					Image:         truncateString(c.Image, 128),
					ContainerName: truncateString(c.Name, 128),
					Ports:         c.Ports,
				})
			}
		}
	}

	// Process scanner detects native host services (and acts as fallback when Docker is inaccessible).
	for _, procName := range procScanner(ctx) {
		stack, ok := MatchProcessName(procName)
		if !ok || detectedSupportedStacks[stack] {
			continue
		}
		detectedSupportedStacks[stack] = true
		supported = append(supported, DetectedStack{
			Stack:        stack,
			Supported:    true,
			Source:       SourceHostProcess,
			Confidence:   ConfidenceHigh,
			Name:         truncateString(procName, 128),
			EndpointHint: defaultEndpointForStack(stack),
		})
	}

	// Loopback TCP probe fallback only fills stacks not yet discovered above.
	for _, target := range defaultTCPProbes {
		if detectedSupportedStacks[target.stack] {
			continue
		}
		if tcpProbe(ctx, target.addr) {
			detectedSupportedStacks[target.stack] = true
			supported = append(supported, DetectedStack{
				Stack:        target.stack,
				Supported:    true,
				Source:       SourceTCPPort,
				Confidence:   ConfidenceMedium,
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

func defaultTCPProbe(ctx context.Context, addr string) bool {
	dialer := net.Dialer{Timeout: 200 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
