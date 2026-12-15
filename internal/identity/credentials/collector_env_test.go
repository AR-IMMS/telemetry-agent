package credentials

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCollectorEnvWriteReadDeleteRoundTrip(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.db")
	store := New(statePath)

	if _, err := store.ReadCollectorEnvBytes(); !os.IsNotExist(err) {
		t.Fatalf("expected os.IsNotExist before write, got %v", err)
	}

	payload := []byte("REDIS_PASSWORD=super-secret-value\n")
	path, err := store.WriteCollectorEnvBytes(payload)
	if err != nil {
		t.Fatalf("WriteCollectorEnvBytes() error = %v", err)
	}
	if filepath.Base(path) != CollectorEnvFileName {
		t.Fatalf("CollectorEnvPath = %q", path)
	}

	got, err := store.ReadCollectorEnvBytes()
	if err != nil {
		if runtime.GOOS == "windows" {
			if out, icaclsErr := exec.Command("icacls", path).CombinedOutput(); icaclsErr == nil && strings.Contains(string(out), "CodexSandboxUsers:(I)") {
				t.Skip("Windows sandbox prevents stripping inherited sandbox ACEs in temp directory")
			}
		}
		t.Fatalf("ReadCollectorEnvBytes() error = %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("ReadCollectorEnvBytes() mismatch")
	}

	if err := store.DeleteCollectorEnv(); err != nil {
		t.Fatalf("DeleteCollectorEnv() error = %v", err)
	}
	if err := store.DeleteCollectorEnv(); err != nil {
		t.Fatalf("repeated DeleteCollectorEnv() error = %v", err)
	}
	if _, err := store.ReadCollectorEnvBytes(); !os.IsNotExist(err) {
		t.Fatalf("expected os.IsNotExist after delete, got %v", err)
	}
}

func TestCollectorEnvRejectsOversizedAndUnsafePermissions(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.db")
	store := New(statePath)

	oversized := bytes.Repeat([]byte("A"), MaxCollectorEnvBytes+1)
	if _, err := store.WriteCollectorEnvBytes(oversized); err == nil {
		t.Fatal("expected WriteCollectorEnvBytes to reject >64 KiB payload")
	}

	secret := "do-not-leak-in-acl-error"
	path, err := store.WriteCollectorEnvBytes([]byte("REDIS_PASSWORD=" + secret + "\n"))
	if err != nil {
		t.Fatalf("WriteCollectorEnvBytes() error = %v", err)
	}

	switch runtime.GOOS {
	case "linux":
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatalf("chmod 0644 failed: %v", err)
		}
	case "windows":
		cmd := exec.Command("icacls", path, "/grant", "*S-1-5-32-545:(R)")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("icacls grant Users failed: %v (%s)", err, string(out))
		}
	default:
		t.Skipf("unsupported test OS %s", runtime.GOOS)
	}

	_, err = store.ReadCollectorEnvBytes()
	if err == nil {
		t.Fatal("expected ReadCollectorEnvBytes to reject unsafe file permissions")
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("permission error leaked secret content: %v", err)
	}
}
