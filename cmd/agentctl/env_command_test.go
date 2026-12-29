package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
)

func TestEnvSetListUnsetAndSecretRedaction(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.db")
	secret := "redis-secret-pw-99"

	// Flag after positional name works seamlessly.
	code, stdout, stderr := runForTest(
		t,
		[]string{"env", "set", "REDIS_PASSWORD", "--state-path", statePath},
		dependencies{stdin: strings.NewReader(secret + "\n")},
	)
	if code != 0 || stderr != "" {
		t.Fatalf("env set failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "REDIS_PASSWORD") || strings.Contains(stdout, secret) {
		t.Fatalf("env set output leaked or omitted name: stdout=%q", stdout)
	}

	// Skip read-back assertions only if Windows sandbox prevented stripping inherited CodexSandboxUsers ACEs.
	envPath := credentialstore.New(statePath).CollectorEnvPath()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("icacls", envPath).CombinedOutput(); err == nil && strings.Contains(string(out), "CodexSandboxUsers:(I)") {
			t.Skip("Windows sandbox prevents stripping inherited sandbox ACEs in temp directory")
		}
	}

	// Add a second variable with flag before name.
	code, stdout, stderr = runForTest(
		t,
		[]string{"env", "set", "--state-path", statePath, "POSTGRES_PASSWORD"},
		dependencies{stdin: strings.NewReader("pg-pw-42\r\n")},
	)
	if code != 0 || stderr != "" {
		t.Fatalf("second env set failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}

	// List must print only names, never values.
	code, stdout, stderr = runForTest(
		t,
		[]string{"env", "list", "--state-path", statePath},
		dependencies{},
	)
	if code != 0 || stderr != "" {
		t.Fatalf("env list failed: code=%d stderr=%q", code, stderr)
	}
	if stdout != "POSTGRES_PASSWORD  [env_file]\nREDIS_PASSWORD  [env_file]\n" {
		t.Fatalf("env list stdout = %q", stdout)
	}
	if strings.Contains(stdout, secret) || strings.Contains(stdout, "pg-pw-42") {
		t.Fatalf("env list leaked secret values: %q", stdout)
	}

	// JSON list output.
	code, stdout, stderr = runForTest(
		t,
		[]string{"env", "list", "--state-path", statePath, "--json"},
		dependencies{},
	)
	if code != 0 || stderr != "" {
		t.Fatalf("env list --json failed: code=%d stderr=%q", code, stderr)
	}
	var parsed struct {
		Variables []string `json:"variables"`
	}
	if err := json.Unmarshal([]byte(stdout), &parsed); err != nil {
		t.Fatalf("decode env list JSON failed: %v", err)
	}
	if len(parsed.Variables) != 2 || parsed.Variables[0] != "POSTGRES_PASSWORD" || parsed.Variables[1] != "REDIS_PASSWORD" {
		t.Fatalf("unexpected JSON variables: %+v", parsed)
	}

	// Unset both -> deletes collector.env cleanly.
	for _, name := range []string{"REDIS_PASSWORD", "POSTGRES_PASSWORD"} {
		code, stdout, stderr = runForTest(
			t,
			[]string{"env", "unset", name, "--state-path", statePath},
			dependencies{},
		)
		if code != 0 || stderr != "" || !strings.Contains(stdout, name) {
			t.Fatalf("env unset %s failed: code=%d stdout=%q stderr=%q", name, code, stdout, stderr)
		}
	}
	if _, err := os.Stat(envPath); !os.IsNotExist(err) {
		t.Fatalf("expected collector.env to be removed after last unset, err=%v", err)
	}
}

func TestEnvRejectsReservedAndInlineSecretArgs(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.db")

	// Reject reserved OTEL_GATEWAY_ENDPOINT and AR_IMMS_*.
	for _, reserved := range []string{"OTEL_GATEWAY_ENDPOINT", "AR_IMMS_OTLP_TOKEN_FILE"} {
		code, _, stderr := runForTest(
			t,
			[]string{"env", "set", reserved, "--state-path", statePath},
			dependencies{stdin: strings.NewReader("evil\n")},
		)
		if code != 2 || !strings.Contains(stderr, "reserved") {
			t.Fatalf("expected exit 2 reserved error for %s, got code=%d stderr=%q", reserved, code, stderr)
		}
	}

	// Reject passing secret value as second positional argument.
	code, _, stderr := runForTest(
		t,
		[]string{"env", "set", "REDIS_PASSWORD", "leaked-arg", "--state-path", statePath},
		dependencies{stdin: strings.NewReader("ignored\n")},
	)
	if code != 2 || !strings.Contains(stderr, "exactly one variable name") {
		t.Fatalf("expected exit 2 rejecting inline value arg, got code=%d stderr=%q", code, stderr)
	}

	// Reject multi-line value.
	code, _, _ = runForTest(
		t,
		[]string{"env", "set", "REDIS_PASSWORD", "--state-path", statePath},
		dependencies{stdin: strings.NewReader("line1\nline2\n")},
	)
	if code != 2 {
		t.Fatalf("expected exit 2 for multi-line value, got code=%d", code)
	}
}
