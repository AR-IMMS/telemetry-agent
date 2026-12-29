package agentlifecycle

import (
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// checkHealthPortAvailable verifies that the Collector health endpoint is not
// already bound by another process before starting the managed Supervisor,
// preventing false-positive readiness probes during port conflicts.
var checkHealthPortAvailable = defaultCheckHealthPortAvailable

func defaultCheckHealthPortAvailable(healthEndpoint string) error {
	hostPort := parseHealthHostPort(healthEndpoint)
	if hostPort == "" {
		return nil
	}
	conn, err := net.DialTimeout("tcp", hostPort, 150*time.Millisecond)
	if err != nil {
		return nil
	}
	_ = conn.Close()
	return fmt.Errorf("collector health endpoint %s is already in use by another process (port conflict)", hostPort)
}

func parseHealthHostPort(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "http://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Host)
}
