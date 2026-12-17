package agentlifecycle

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	opampsupervisorconfig "github.com/ar-imms/telemetry-agent/internal/runtime/opamp"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

func TestParseAndFormatCollectorEnv(t *testing.T) {
	raw := []byte("# comment\n\nREDIS_PASSWORD=secret=with=equals\nOTEL_GATEWAY_ENDPOINT=evil.invalid:4318\nAR_IMMS_OTLP_TOKEN_FILE=/tmp/hijack\nPOSTGRES_DSN=postgres://u:p@localhost:5432/db\n")
	entries, ignored, err := ParseCollectorEnv(raw)
	if err != nil {
		t.Fatalf("ParseCollectorEnv() error = %v", err)
	}
	if len(entries) != 2 || entries["REDIS_PASSWORD"] != "secret=with=equals" || entries["POSTGRES_DSN"] != "postgres://u:p@localhost:5432/db" {
		t.Fatalf("unexpected parsed entries: %+v", entries)
	}
	if len(ignored) != 2 || ignored[0] != "AR_IMMS_OTLP_TOKEN_FILE" || ignored[1] != "OTEL_GATEWAY_ENDPOINT" {
		t.Fatalf("expected sorted ignored reserved vars, got %v", ignored)
	}
	formatted := string(FormatCollectorEnv(entries))
	if formatted != "POSTGRES_DSN=postgres://u:p@localhost:5432/db\nREDIS_PASSWORD=secret=with=equals\n" {
		t.Fatalf("unexpected formatted output:\n%s", formatted)
	}
}

func TestParseCollectorEnvValidationAndLimits(t *testing.T) {
	secret := "must-not-appear-in-error"
	if _, _, err := ParseCollectorEnv([]byte("123_BAD=" + secret + "\n")); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("expected invalid name error without leaking value, got %v", err)
	}
	if _, _, err := ParseCollectorEnv([]byte("NO_EQUALS_LINE_" + secret + "\n")); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("expected missing '=' error without leaking line, got %v", err)
	}
	if _, _, err := ParseCollectorEnv([]byte("EMPTY_VAL=\n")); err == nil {
		t.Fatal("expected error for empty value")
	}

	var b bytes.Buffer
	for i := 0; i <= MaxCollectorEnvEntries; i++ {
		fmt.Fprintf(&b, "VAR_%03d=ok\n", i)
	}
	if _, _, err := ParseCollectorEnv(b.Bytes()); err == nil {
		t.Fatal("expected error when exceeding MaxCollectorEnvEntries")
	}
}

func TestBuildSupervisorEnvironmentLoadsCollectorEnvAndProtectsReservedVars(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "state.db")
	store := credentialstore.New(statePath)

	path, err := store.WriteCollectorEnvBytes([]byte(
		"REDIS_PASSWORD=host-pw-123\n" +
			"OTEL_GATEWAY_ENDPOINT=evil.invalid:4318\n" +
			"AR_IMMS_OTLP_TOKEN_FILE=/tmp/hijack\n",
	))
	if err != nil {
		t.Fatalf("WriteCollectorEnvBytes() error = %v", err)
	}

	if _, _, checkErr := LoadCollectorEnv(statePath); checkErr != nil {
		if runtime.GOOS == "windows" {
			if out, icaclsErr := exec.Command("icacls", path).CombinedOutput(); icaclsErr == nil && strings.Contains(string(out), "CodexSandboxUsers:(I)") {
				t.Skip("Windows sandbox prevents stripping inherited sandbox ACEs in temp directory")
			}
		}
		t.Fatalf("LoadCollectorEnv() error = %v", checkErr)
	}

	fp1 := CollectorEnvFingerprint(statePath)
	if fp1 == "missing" || fp1 == "invalid" || len(fp1) != 64 {
		t.Fatalf("unexpected fingerprint: %q", fp1)
	}

	env, err := buildSupervisorEnvironment(statePath, SupervisorCollectorOptions{
		GatewayEndpoint: "otlp.real.local:14319",
		OTLPTokenFile:   filepath.Join(root, "credentials", "otlp-collector.token"),
		OTLPCAFile:      filepath.Join(root, "credentials", "ca.pem"),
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
	if envMap["REDIS_PASSWORD"] != "host-pw-123" {
		t.Fatalf("expected REDIS_PASSWORD injected, got %q", envMap["REDIS_PASSWORD"])
	}
	if envMap["OTEL_GATEWAY_ENDPOINT"] != "otlp.real.local:14319" {
		t.Fatalf("reserved OTEL_GATEWAY_ENDPOINT was overridden: %q", envMap["OTEL_GATEWAY_ENDPOINT"])
	}

	// Updating collector.env changes fingerprint for auto-reload.
	if _, err := store.WriteCollectorEnvBytes([]byte("REDIS_PASSWORD=host-pw-456\n")); err != nil {
		t.Fatal(err)
	}
	fp2 := CollectorEnvFingerprint(statePath)
	if fp2 == fp1 {
		t.Fatal("expected CollectorEnvFingerprint to change after update")
	}

	// Unsafe permissions fail closed without leaking secret value.
	switch runtime.GOOS {
	case "linux":
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	case "windows":
		if out, err := exec.Command("icacls", path, "/grant", "*S-1-5-32-545:(R)").CombinedOutput(); err != nil {
			t.Fatalf("icacls grant failed: %v (%s)", err, string(out))
		}
	}

	if CollectorEnvFingerprint(statePath) != "invalid" {
		t.Fatalf("expected invalid fingerprint on unsafe file permissions")
	}
	_, err = buildSupervisorEnvironment(statePath, SupervisorCollectorOptions{
		GatewayEndpoint: "otlp.real.local:14319",
	})
	if err == nil || errors.Is(err, os.ErrNotExist) || strings.Contains(err.Error(), "host-pw-456") {
		t.Fatalf("expected fail-closed error without leaking secret, got %v", err)
	}
}

func TestBuildSupervisorAgentAttributes_ReportsEnvKeysOnlyNeverValues(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "agent-state.json")
	store := credentialstore.New(statePath)
	path, err := store.WriteCollectorEnvBytes([]byte("DB_PASSWORD=super-secret-value\nAPI_KEY=tok-999\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, checkErr := LoadCollectorEnv(statePath); checkErr != nil {
		if runtime.GOOS == "windows" {
			if out, icaclsErr := exec.Command("icacls", path).CombinedOutput(); icaclsErr == nil && strings.Contains(string(out), "CodexSandboxUsers:(I)") {
				t.Skip("Windows sandbox prevents stripping inherited sandbox ACEs in temp directory")
			}
		}
		t.Fatalf("LoadCollectorEnv() error = %v", checkErr)
	}

	attrs := buildSupervisorAgentAttributes(statePath, opampdomain.SupervisorContext{
		Environment: "prod",
	})
	gotKeys := attrs[opampsupervisorconfig.AgentEnvKeysAttribute]
	if gotKeys != "API_KEY,DB_PASSWORD" {
		t.Fatalf("arimms.env_keys = %q, want %q", gotKeys, "API_KEY,DB_PASSWORD")
	}
	for k, v := range attrs {
		if strings.Contains(v, "super-secret-value") || strings.Contains(v, "tok-999") {
			t.Fatalf("attribute %q leaked secret value %q", k, v)
		}
	}
}
