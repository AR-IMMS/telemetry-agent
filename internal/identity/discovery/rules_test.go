package discovery

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultRulesLoadAndPriorityMatch(t *testing.T) {
	rs := DefaultRules()
	if len(rs.Rules()) < 8 {
		t.Fatalf("expected at least 8 embedded rules, got %d", len(rs.Rules()))
	}

	rule, repo, ok := rs.MatchImage("docker.io/library/mysql:8.4")
	if !ok || !rule.Supported || rule.Stack != StackMySQL || repo != "docker.io/library/mysql" {
		t.Fatalf("unexpected mysql match: rule=%+v repo=%q ok=%v", rule, repo, ok)
	}

	rule, _, ok = rs.MatchImage("clickhouse/clickhouse-server:24.3")
	if !ok || rule.Supported || rule.Stack != StackClickHouse {
		t.Fatalf("unexpected clickhouse match: rule=%+v ok=%v", rule, ok)
	}

	rule, _, ok = rs.MatchImage("prometheuscommunity/postgres-exporter:v0.15")
	if ok {
		t.Fatalf("exporter must be excluded from postgres rule, got %+v", rule)
	}

	rule, ok = rs.MatchSystemdUnit("postgresql@16-main.service")
	if !ok || rule.Stack != StackPostgreSQL {
		t.Fatalf("expected postgresql@ unit match, got %+v ok=%v", rule, ok)
	}

	// Tightened matchers must avoid false positives on backup images, clients, and generic Erlang/Java.
	for _, img := range []string{"myorg/postgres-backup:1.0", "bitnami/redis-sentinel:7.2", "ghcr.io/postgres-org/api:1.0"} {
		if matched, _, ok := rs.MatchImage(img); ok {
			t.Fatalf("image %q should not match rule %+v", img, matched)
		}
	}
	for _, proc := range [][2]string{
		{"psql", "psql -h localhost postgres"},
		{"beam.smp", "beam.smp -sname emqx"},
		{"java", "java -jar app.jar /etc/app/server.properties"},
		{"grep", "grep postgres /var/log/syslog"},
	} {
		if matched, _, ok := rs.MatchProcess(proc[0], proc[1]); ok {
			t.Fatalf("process %v should not match rule %+v", proc, matched)
		}
	}
}

func TestLoadRulesFromEnvMergesAndOverridesByID(t *testing.T) {
	dir := t.TempDir()
	customPath := filepath.Join(dir, "custom_rules.yaml")
	content := []byte(`
rules:
  - id: clickhouse
    stack: clickhouse
    supported: true
    priority: 120
    telemetry_template: clickhouse-metrics
    image_patterns:
      - clickhouse/clickhouse-server
  - id: custom-queue
    stack: kafka
    supported: true
    priority: 110
    process_names:
      - my-kafka-broker
`)
	if err := os.WriteFile(customPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvDiscoveryRulesFile, customPath)

	rs, err := LoadRulesFromEnv()
	if err != nil {
		t.Fatalf("LoadRulesFromEnv failed: %v", err)
	}
	ch, _, ok := rs.MatchImage("clickhouse/clickhouse-server:24.3")
	if !ok || !ch.Supported || ch.Priority != 120 || ch.TelemetryTemplate != "clickhouse-metrics" {
		t.Fatalf("expected overridden clickhouse rule, got %+v ok=%v", ch, ok)
	}
	k, sigs, ok := rs.MatchProcess("my-kafka-broker", "")
	if !ok || k.Stack != StackKafka || len(sigs) == 0 {
		t.Fatalf("expected custom kafka rule match, got %+v sigs=%v ok=%v", k, sigs, ok)
	}
}
