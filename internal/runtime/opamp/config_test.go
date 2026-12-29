package opampsupervisorconfig

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestRenderAllowlistedFallbackAndAuthenticatedConfiguration(t *testing.T) {
	content, err := Render(Config{
		ServerEndpoint: "wss://opamp.example.test/v1/opamp",
		TokenFile:      "C:/ProgramData/AR-IMMS/credentials/opamp-supervisor.token",
		CollectorPath:  "C:/Program Files/AR-IMMS/collector/otelcol-contrib.exe",
		LocalConfig:    "C:/ProgramData/AR-IMMS/collector.yaml",
		FallbackConfig: "C:/ProgramData/AR-IMMS/collector.yaml",
		StateDirectory: "C:/ProgramData/AR-IMMS/opampsupervisor",
	})
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	for _, expected := range []string{
		"auth: bearertokenauth",
		"accepts_remote_config: true",
		"accepts_restart_command: true",
		"reports_available_components: true",
		"reports_effective_config: true",
		"reports_health: true",
		"$REMOTE_CONFIG",
		"automatic_config_rollback: true",
		"filename:",
		"opamp-supervisor.token",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("Supervisor config lacks %q: %s", expected, text)
		}
	}
	if strings.Contains(text, "access_token") || strings.Contains(text, "secret") {
		t.Fatalf("Supervisor config contains credential material: %s", text)
	}
	var parsed map[string]any
	if err := yaml.Unmarshal(content, &parsed); err != nil {
		t.Fatalf("rendered YAML is invalid: %v", err)
	}
}

func TestRenderRejectsMissingEndpointAndRequiredPaths(t *testing.T) {
	if _, err := Render(Config{}); err == nil {
		t.Fatal("empty Supervisor config was accepted")
	}
	base := Config{ServerEndpoint: "ws://127.0.0.1:4320/v1/opamp", CollectorPath: "collector", LocalConfig: "local.yaml", FallbackConfig: "fallback.yaml", StateDirectory: "state"}
	base.TokenFile = "token\nfile"
	if _, err := Render(base); err == nil {
		t.Fatal("token file containing a line break was accepted")
	}
}

func TestRenderUsesExplicitServerTrustRoot(t *testing.T) {
	content, err := Render(Config{
		ServerEndpoint: "wss://opamp.example.test/v1/opamp",
		ServerCAFile:   "C:/ProgramData/AR-IMMS/credentials/opamp-server-ca.pem",
		CollectorPath:  "collector",
		LocalConfig:    "local.yaml",
		FallbackConfig: "fallback.yaml",
		StateDirectory: "state",
	})
	if err != nil {
		t.Fatal(err)
	}
	var rendered struct {
		Server struct {
			TLS struct {
				CAFile string `yaml:"ca_file"`
			} `yaml:"tls"`
		} `yaml:"server"`
	}
	if err := yaml.Unmarshal(content, &rendered); err != nil {
		t.Fatal(err)
	}
	if got := rendered.Server.TLS.CAFile; got != "C:/ProgramData/AR-IMMS/credentials/opamp-server-ca.pem" {
		t.Fatalf("Supervisor server TLS CA file = %q", got)
	}
}

func TestRenderRejectsInvalidServerTrustRootPath(t *testing.T) {
	base := Config{ServerEndpoint: "wss://opamp.example.test/v1/opamp", CollectorPath: "collector", LocalConfig: "local.yaml", FallbackConfig: "fallback.yaml", StateDirectory: "state"}
	for _, path := range []string{" \t", "ca.pem\nextra", "ca.pem\x00"} {
		base.ServerCAFile = path
		if _, err := Render(base); err == nil {
			t.Fatalf("CA path %q was accepted", path)
		}
	}
}

func TestRenderIncludesAgentDescriptionAndMTLS(t *testing.T) {
	attrs := BuildAgentAttributes("Linux", "amd64", "node-01", "prod", map[string]string{
		"asset_id": "asset-42",
		"rack":     "rack-a1",
	})
	content, err := Render(Config{
		ServerEndpoint: "wss://opamp.example.test/v1/opamp",
		ServerCAFile:   "ca.pem",
		ClientCertFile: "client.crt",
		ClientKeyFile:  "client.key",
		CollectorPath:  "collector",
		LocalConfig:    "local.yaml",
		FallbackConfig: "fallback.yaml",
		StateDirectory: "state",
		Attributes:     attrs,
	})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Server struct {
			TLS struct {
				CAFile   string `yaml:"ca_file"`
				CertFile string `yaml:"cert_file"`
				KeyFile  string `yaml:"key_file"`
			} `yaml:"tls"`
		} `yaml:"server"`
		Capabilities map[string]bool `yaml:"capabilities"`
		Agent        struct {
			Description struct {
				NonIdentifyingAttributes map[string]string `yaml:"non_identifying_attributes"`
			} `yaml:"description"`
		} `yaml:"agent"`
	}
	if err := yaml.Unmarshal(content, &parsed); err != nil {
		t.Fatal(err)
	}
	for _, capName := range []string{"accepts_remote_config", "accepts_restart_command", "reports_available_components", "reports_effective_config", "reports_health"} {
		if !parsed.Capabilities[capName] {
			t.Fatalf("expected capability %s=true", capName)
		}
	}
	gotAttrs := parsed.Agent.Description.NonIdentifyingAttributes
	if gotAttrs["os.type"] != "linux" || gotAttrs["deployment.environment.name"] != "prod" || gotAttrs["arimms.tag.asset_id"] != "asset-42" || gotAttrs["arimms.tag.rack"] != "rack-a1" {
		t.Fatalf("unexpected non_identifying_attributes: %#v", gotAttrs)
	}
	if parsed.Server.TLS.CertFile != "client.crt" || parsed.Server.TLS.KeyFile != "client.key" {
		t.Fatalf("unexpected mTLS paths: %#v", parsed.Server.TLS)
	}
}

func TestBuildAgentAttributesWithEnvKeys_SanitizesAndRendersLongList(t *testing.T) {
	manyKeys := make([]string, 0, 35)
	for i := range 30 {
		manyKeys = append(manyKeys, "CUSTOM_TOKEN_"+string(rune('A'+(i%26)))+string(rune('0'+(i/26))))
	}
	manyKeys = append(manyKeys, "REDIS_PASSWORD", "REDIS_PASSWORD", "OTEL_GATEWAY_ENDPOINT", "AR_IMMS_INTERNAL", "API_KEY")

	attrs := BuildAgentAttributesWithEnvKeys("Linux", "amd64", "node-01", "prod", nil, manyKeys)
	raw := attrs[AgentEnvKeysAttribute]
	if raw == "" {
		t.Fatal("expected arimms.env_keys attribute to be populated")
	}
	if strings.Contains(raw, "OTEL_GATEWAY_ENDPOINT") || strings.Contains(raw, "AR_IMMS_INTERNAL") {
		t.Fatalf("reserved keys must not be included in %q", raw)
	}
	if strings.Count(raw, "REDIS_PASSWORD") != 1 || !strings.Contains(raw, "API_KEY") {
		t.Fatalf("expected deduplicated keys, got %q", raw)
	}
	if len(raw) <= maxAttrValueLength {
		t.Fatalf("expected test env_keys string longer than %d bytes to verify relaxed cap, got %d", maxAttrValueLength, len(raw))
	}

	if _, err := Render(Config{
		ServerEndpoint: "wss://opamp.example.test/v1/opamp",
		CollectorPath:  "collector",
		LocalConfig:    "local.yaml",
		FallbackConfig: "fallback.yaml",
		StateDirectory: "state",
		Attributes:     attrs,
	}); err != nil {
		t.Fatalf("Render() with long %s rejected: %v", AgentEnvKeysAttribute, err)
	}
}

func TestRenderRejectsPartialMTLSAndInvalidAttributes(t *testing.T) {
	base := Config{
		ServerEndpoint: "wss://opamp.example.test/v1/opamp",
		CollectorPath:  "collector",
		LocalConfig:    "local.yaml",
		FallbackConfig: "fallback.yaml",
		StateDirectory: "state",
	}
	partial := base
	partial.ClientCertFile = "client.crt"
	if _, err := Render(partial); err == nil {
		t.Fatal("expected error when client cert is set without client key")
	}
	badAttr := base
	badAttr.Attributes = map[string]string{"bad\nkey": "val"}
	if _, err := Render(badAttr); err == nil {
		t.Fatal("expected error for attribute key containing newline")
	}
}

func TestEnsureMinimalConfigs(t *testing.T) {
	dir := t.TempDir()
	localPath, fallbackPath, err := EnsureMinimalConfigs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if localPath == "" || fallbackPath == "" {
		t.Fatal("expected non-empty minimal config paths")
	}
	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(readFileForTest(t, localPath)), &parsed); err != nil {
		t.Fatalf("minimal local config invalid YAML: %v", err)
	}
	svc, _ := parsed["service"].(map[string]any)
	if _, hasPipelines := svc["pipelines"]; hasPipelines {
		t.Fatal("minimal local config must not define service.pipelines")
	}
}

func TestEnsureMinimalConfigsCustomHealthPortPreservesDerivedSelfMetrics(t *testing.T) {
	dir := t.TempDir()
	localPath, _, err := EnsureMinimalConfigsWithHealthEndpoint(dir, "http://127.0.0.1:13143/")
	if err != nil {
		t.Fatal(err)
	}
	content := readFileForTest(t, localPath)
	if !strings.Contains(content, "127.0.0.1:13143") {
		t.Fatalf("expected custom health endpoint 127.0.0.1:13143 in:\n%s", content)
	}
	if !strings.Contains(content, "port: 13145") {
		t.Fatalf("expected derived self-metrics port 13145 in:\n%s", content)
	}
	if strings.Contains(content, "level: none") {
		t.Fatalf("expected self-metrics to stay enabled on custom port, got:\n%s", content)
	}
	if got := DeriveCollectorMetricsEndpoint("http://127.0.0.1:13143/"); got != "http://127.0.0.1:13145/metrics" {
		t.Fatalf("DeriveCollectorMetricsEndpoint() = %q, want http://127.0.0.1:13145/metrics", got)
	}
	if got := DeriveCollectorMetricsEndpoint(""); got != "http://127.0.0.1:13135/metrics" {
		t.Fatalf("DeriveCollectorMetricsEndpoint(\"\") = %q, want http://127.0.0.1:13135/metrics", got)
	}
}

func TestBuildAgentAttributesFull_EmitsHostHardwareAttributes(t *testing.T) {
	attrs := BuildAgentAttributesFull("windows", "amd64", "DESKTOP-WIN11", "prod", nil, nil, HostHardwareAttributes{
		OSVersion:    "Windows 11 Pro 23H2",
		Vendor:       "LENOVO",
		SerialNumber: "PF3A9K21",
		IPAddresses:  []string{"192.168.1.45", "192.168.1.45", "2001:db8::1"},
	})
	if attrs["os.description"] != "Windows 11 Pro 23H2" ||
		attrs["host.vendor"] != "LENOVO" ||
		attrs["host.serial_number"] != "PF3A9K21" ||
		attrs["host.ip"] != "192.168.1.45,2001:db8::1" {
		t.Fatalf("unexpected hardware attributes: %#v", attrs)
	}
}

func readFileForTest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
