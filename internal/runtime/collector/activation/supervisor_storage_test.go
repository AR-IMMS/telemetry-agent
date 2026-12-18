package agentlifecycle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildSupervisorEnvironmentInjectsIsolatedCollectorStorageDir(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "state.db")
	tokenFile := filepath.Join(root, "credentials", "otlp.token")
	caFile := filepath.Join(root, "credentials", "ca.pem")

	env, err := buildSupervisorEnvironment(statePath, SupervisorCollectorOptions{
		GatewayEndpoint: "otlp.example:4317",
		OTLPTokenFile:   tokenFile,
		OTLPCAFile:      caFile,
	})
	if err != nil {
		t.Fatalf("buildSupervisorEnvironment() error = %v", err)
	}

	envMap := make(map[string]string, len(env))
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			envMap[k] = v
		}
	}

	wantStorage := filepath.Join(root, "collector-storage")
	if got := envMap["AR_IMMS_COLLECTOR_STORAGE_DIR"]; got != wantStorage {
		t.Fatalf("AR_IMMS_COLLECTOR_STORAGE_DIR = %q, want %q", got, wantStorage)
	}
	if strings.Contains(strings.ToLower(wantStorage), "credentials") {
		t.Fatalf("storage directory %q must not be under credentials", wantStorage)
	}
	info, err := os.Stat(wantStorage)
	if err != nil || !info.IsDir() {
		t.Fatalf("collector-storage directory was not created: %v", err)
	}
	if envMap["OTEL_GATEWAY_ENDPOINT"] != "otlp.example:4317" {
		t.Fatalf("OTEL_GATEWAY_ENDPOINT = %q", envMap["OTEL_GATEWAY_ENDPOINT"])
	}
	if envMap["AR_IMMS_OTLP_TOKEN_FILE"] != tokenFile || envMap["AR_IMMS_OTLP_CA_FILE"] != caFile {
		t.Fatalf("missing OTLP credential env vars: %+v", envMap)
	}
}

func TestPrepareCollectorStorageDirRequiresStatePath(t *testing.T) {
	if _, err := prepareCollectorStorageDir("   "); err == nil {
		t.Fatal("expected error for blank statePath")
	}
}

func TestNormalizeOTELGatewayEndpointStripsScheme(t *testing.T) {
	cases := map[string]string{
		"otlp.example:4317": "otlp.example:4317",
		"https://ar-imms-ovh-sg-01.tailfd1840.ts.net:14319": "ar-imms-ovh-sg-01.tailfd1840.ts.net:14319",
		"HTTP://otlp.local:14319/":                          "otlp.local:14319",
	}
	for input, want := range cases {
		if got := normalizeOTELGatewayEndpoint(input); got != want {
			t.Fatalf("normalizeOTELGatewayEndpoint(%q) = %q, want %q", input, got, want)
		}
	}
}
