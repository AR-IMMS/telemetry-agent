package discovery

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"testing"
	"time"
)

func TestDetectorClassifiesSupportedAndUnknownDockerContainers(t *testing.T) {
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	d := Detector{
		Docker: func(context.Context) (string, []DockerContainerSummary, error) {
			return DockerAccessAccessible, []DockerContainerSummary{
				{Name: "pg-main", Image: "postgres:16-alpine", Ports: []int{5432}},
				{Name: "mongo-core", Image: "mongo:7.0", Ports: []int{27017}},
				{Name: "redis-cache", Image: "bitnami/redis:7.2", Ports: []int{6379}},
				{Name: "analytics-ch", Image: "clickhouse/clickhouse-server:24.3", Ports: []int{8123, 9000}},
				{Name: "edge-proxy", Image: "traefik:v3.1", Ports: []int{80, 443}},
				{Name: "pg-exporter", Image: "prometheuscommunity/postgres-exporter:v0.15", Ports: []int{9187}},
			}, nil
		},
		Process:  func(context.Context) []string { return []string{"postgres"} },
		TCPProbe: func(context.Context, string) bool { return true },
		Now:      func() time.Time { return now },
	}

	report := d.Scan(context.Background())
	if report.OS != runtime.GOOS {
		t.Fatalf("got os=%q, want %q", report.OS, runtime.GOOS)
	}
	if report.DockerAccess != DockerAccessAccessible {
		t.Fatalf("got docker_access=%q, want accessible", report.DockerAccess)
	}

	seenSupported := map[string]bool{}
	seenUnknown := map[string]bool{}
	for _, s := range report.DetectedStacks {
		if s.Supported {
			seenSupported[s.Stack] = true
		} else {
			seenUnknown[s.Name] = true
		}
	}
	for _, want := range []string{StackHost, StackDocker, StackPostgreSQL, StackMongoDB, StackRedis} {
		if !seenSupported[want] {
			t.Fatalf("missing supported stack %q in %+v", want, report.DetectedStacks)
		}
	}
	for _, want := range []string{"clickhouse/clickhouse-server", "traefik", "prometheuscommunity/postgres-exporter"} {
		if !seenUnknown[want] {
			t.Fatalf("missing unknown workload %q in %+v", want, report.DetectedStacks)
		}
	}

	// Fingerprint must ignore ScannedAt but distinguish OS.
	fp1 := Fingerprint(report)
	report.ScannedAt = now.Add(10 * time.Minute)
	fp2 := Fingerprint(report)
	if fp1 != fp2 {
		t.Fatalf("fingerprint changed only on timestamp: %s vs %s", fp1, fp2)
	}
	report.OS = "other-os"
	fp3 := Fingerprint(report)
	if fp1 == fp3 {
		t.Fatalf("fingerprint ignored OS change: %s vs %s", fp1, fp3)
	}
}

func TestDetectorFallsBackWhenDockerPermissionDenied(t *testing.T) {
	d := Detector{
		Docker: func(context.Context) (string, []DockerContainerSummary, error) {
			return DockerAccessPermissionDenied, nil, errors.New("permission denied")
		},
		Process: func(context.Context) []string { return []string{"mongod"} },
		TCPProbe: func(_ context.Context, addr string) bool {
			return addr == "127.0.0.1:6379"
		},
	}

	report := d.Scan(context.Background())
	if report.DockerAccess != DockerAccessPermissionDenied {
		t.Fatalf("got docker_access=%q, want permission_denied", report.DockerAccess)
	}

	byStack := map[string]DetectedStack{}
	for _, s := range report.DetectedStacks {
		byStack[s.Stack] = s
	}
	if byStack[StackMongoDB].Source != SourceHostProcess || byStack[StackMongoDB].Confidence != ConfidenceHigh {
		t.Fatalf("expected mongo from host_process high confidence, got %+v", byStack[StackMongoDB])
	}
	if byStack[StackRedis].Source != SourceTCPPort || byStack[StackRedis].Confidence != ConfidenceMedium {
		t.Fatalf("expected redis from tcp_port medium confidence, got %+v", byStack[StackRedis])
	}
	if _, hasDocker := byStack[StackDocker]; hasDocker {
		t.Fatal("must not report docker stack when access is permission_denied")
	}
}

func TestDetectorCapsUnknownAndTotalEntries(t *testing.T) {
	containers := make([]DockerContainerSummary, 0, 35)
	for i := 0; i < 35; i++ {
		containers = append(containers, DockerContainerSummary{
			Name:  fmt.Sprintf("app-%02d", i),
			Image: fmt.Sprintf("ghcr.io/org/app-%02d:1.0", i),
		})
	}
	d := Detector{
		Docker: func(context.Context) (string, []DockerContainerSummary, error) {
			return DockerAccessAccessible, containers, nil
		},
		Process:  func(context.Context) []string { return nil },
		TCPProbe: func(context.Context, string) bool { return false },
	}
	report := d.Scan(context.Background())
	unknownCount := 0
	for _, s := range report.DetectedStacks {
		if !s.Supported {
			unknownCount++
		}
	}
	if unknownCount > MaxUnknownStacks || len(report.DetectedStacks) > MaxDetectedStacks {
		t.Fatalf("exceeded caps: unknown=%d total=%d", unknownCount, len(report.DetectedStacks))
	}
}

func TestDetectorMultiSignalNonDefaultPortAndFalsePositiveGuard(t *testing.T) {
	d := Detector{
		Docker: func(context.Context) (string, []DockerContainerSummary, error) {
			return DockerAccessUnavailable, nil, nil
		},
		SystemdUnits: func(context.Context) []SystemdUnit {
			return []SystemdUnit{{Name: "nginx.service", SubState: "running"}}
		},
		ProcessDetails: func(context.Context) []ProcessInfo {
			return []ProcessInfo{
				{PID: 101, Name: "postgres", Cmdline: "postgres -D /var/lib/pg -p 15432"},
				{PID: 202, Name: "my-custom-app", Cmdline: "/opt/app/my-custom-app --listen :5432"},
			}
		},
		ListeningSockets: func(context.Context) []ListeningSocket {
			return []ListeningSocket{
				{Port: 15432, PID: 101, ProcessName: "postgres"},
				{Port: 5432, PID: 202, ProcessName: "my-custom-app"},
				{Port: 16379, PID: 303, ProcessName: "redis-server"},
			}
		},
		ConfigHints: func(context.Context, []StackRule) map[string][]string {
			return map[string][]string{
				"postgresql": {"config_exists:/etc/postgresql"},
			}
		},
		// Default port 5432 is open, but owned by my-custom-app -> must NOT trigger TCP fallback for postgres.
		// Default port 27017 has no known owner -> TCP fallback detects mongodb medium confidence.
		TCPProbe: func(_ context.Context, addr string) bool {
			return addr == "127.0.0.1:5432" || addr == "127.0.0.1:27017"
		},
	}

	report := d.Scan(context.Background())
	byStack := map[string]DetectedStack{}
	for _, s := range report.DetectedStacks {
		byStack[s.Stack] = s
	}

	pg := byStack[StackPostgreSQL]
	if pg.RuntimeEnv != RuntimeHost || pg.Source != SourceHostProcess || pg.EndpointHint != "127.0.0.1:15432" {
		t.Fatalf("unexpected postgres detection: %+v", pg)
	}
	if len(pg.Ports) != 1 || pg.Ports[0] != 15432 {
		t.Fatalf("expected non-default port 15432 attributed to postgres, got %+v", pg.Ports)
	}

	redis := byStack[StackRedis]
	if redis.Source != SourceListeningPort || redis.EndpointHint != "127.0.0.1:16379" {
		t.Fatalf("unexpected redis listening_port detection: %+v", redis)
	}

	nginx := byStack[StackNginx]
	if nginx.RuntimeEnv != RuntimeSystemd || nginx.Source != SourceSystemdUnit {
		t.Fatalf("unexpected nginx systemd detection: %+v", nginx)
	}

	mongo := byStack[StackMongoDB]
	if mongo.Source != SourceTCPPort || mongo.Confidence != ConfidenceMedium {
		t.Fatalf("unexpected mongo fallback detection: %+v", mongo)
	}
}

func TestDetectorFingerprintChangesOnServiceRestartOrRemoval(t *testing.T) {
	running := []DockerContainerSummary{
		{Name: "pg", Image: "postgres:16-alpine", Ports: []int{15432}},
		{Name: "cache", Image: "redis:7-alpine", Ports: []int{16379}},
	}
	makeDetector := func(cs []DockerContainerSummary) Detector {
		return Detector{
			Docker: func(context.Context) (string, []DockerContainerSummary, error) {
				return DockerAccessAccessible, cs, nil
			},
			Process:  func(context.Context) []string { return nil },
			TCPProbe: func(context.Context, string) bool { return false },
		}
	}
	fpBoth := Fingerprint(makeDetector(running).Scan(context.Background()))
	fpStopped := Fingerprint(makeDetector(running[:1]).Scan(context.Background()))
	if fpBoth == fpStopped {
		t.Fatal("expected fingerprint change when redis container stops")
	}
	// Verify unknown binary owning default port 5432 produces NO postgres entry when no postgres exists.
	noPG := Detector{
		Docker: func(context.Context) (string, []DockerContainerSummary, error) {
			return DockerAccessUnavailable, nil, nil
		},
		ListeningSockets: func(context.Context) []ListeningSocket {
			return []ListeningSocket{{Port: 5432, PID: 999, ProcessName: "custom-proxy"}}
		},
		TCPProbe: func(_ context.Context, addr string) bool { return addr == "127.0.0.1:5432" },
	}
	for _, s := range noPG.Scan(context.Background()).DetectedStacks {
		if s.Stack == StackPostgreSQL {
			t.Fatalf("false positive postgres detected on port owned by custom-proxy: %+v", s)
		}
	}
}
