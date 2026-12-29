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
