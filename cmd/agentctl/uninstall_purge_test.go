package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunUninstallPreservesStateWithoutPurgeAndDeletesWithPurge(t *testing.T) {
	tempDir := t.TempDir()
	statePath := filepath.Join(tempDir, "agent-state.db")
	credDir := filepath.Join(tempDir, "credentials")
	if err := os.MkdirAll(credDir, 0o700); err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(credDir, "fleet-client.pem")
	if err := os.WriteFile(statePath, []byte("sqlite-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certFile, []byte("cert-pem"), 0o600); err != nil {
		t.Fatal(err)
	}

	deps := dependencies{
		uninstallAgent: func(context.Context, string, time.Duration) error {
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := runUninstall(context.Background(), []string{"--state-path", statePath}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("uninstall without --purge exit=%d stderr=%s", code, stderr.String())
	}
	if _, err := os.Stat(statePath); err != nil {
		t.Fatalf("statePath should be preserved without --purge: %v", err)
	}
	if _, err := os.Stat(certFile); err != nil {
		t.Fatalf("certFile should be preserved without --purge: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	code = runUninstall(context.Background(), []string{"--state-path", statePath, "--purge"}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("uninstall --purge exit=%d stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "purge complete") {
		t.Fatalf("unexpected stdout: %s", stdout.String())
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Fatalf("statePath still exists after --purge: %v", err)
	}
	if _, err := os.Stat(credDir); !os.IsNotExist(err) {
		t.Fatalf("credDir still exists after --purge: %v", err)
	}
}
