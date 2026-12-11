package agentinstallation

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppendPathEntryWindowsCaseInsensitiveAndIdempotent(t *testing.T) {
	dir := `C:\Program Files\AR-IMMS\Telemetry Agent`
	initial := `C:\Windows\system32;C:\Windows`

	updated, changed := AppendPathEntry(initial, dir, ';', true)
	if !changed {
		t.Fatal("expected changed=true on initial append")
	}
	want := `C:\Windows\system32;C:\Windows;C:\Program Files\AR-IMMS\Telemetry Agent`
	if updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}

	// Trailing slash and different casing must be treated as already present.
	again, changedAgain := AppendPathEntry(updated, `c:\program files\ar-imms\telemetry agent\`, ';', true)
	if changedAgain || again != updated {
		t.Fatalf("expected idempotent no-op, got changed=%t path=%q", changedAgain, again)
	}
}

func TestRemovePathEntryRemovesMatchingEntryAndPreservesOthers(t *testing.T) {
	initial := `C:\Windows\system32;C:\Program Files\AR-IMMS\Telemetry Agent\;C:\Program Files\Git\cmd`
	updated, changed := RemovePathEntry(initial, `c:\program files\ar-imms\telemetry agent`, ';', true)
	if !changed {
		t.Fatal("expected changed=true on remove")
	}
	want := `C:\Windows\system32;C:\Program Files\Git\cmd`
	if updated != want {
		t.Fatalf("updated = %q, want %q", updated, want)
	}

	again, changedAgain := RemovePathEntry(updated, `C:\Program Files\AR-IMMS\Telemetry Agent`, ';', true)
	if changedAgain || again != updated {
		t.Fatalf("expected idempotent no-op on second remove, got changed=%t path=%q", changedAgain, again)
	}
}

func TestAppendAndRemovePathEntryLinuxCaseSensitive(t *testing.T) {
	updated, changed := AppendPathEntry("/usr/local/bin:/usr/bin", "/opt/ar-imms/telemetry-agent", ':', false)
	if !changed || updated != "/usr/local/bin:/usr/bin:/opt/ar-imms/telemetry-agent" {
		t.Fatalf("unexpected Linux append: changed=%t updated=%q", changed, updated)
	}
	removed, changed := RemovePathEntry(updated, "/opt/ar-imms/telemetry-agent", ':', false)
	if !changed || removed != "/usr/local/bin:/usr/bin" {
		t.Fatalf("unexpected Linux remove: changed=%t removed=%q", changed, removed)
	}
}

func TestEnsureAndRemoveSymlinkOnPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test runs on Unix/Linux")
	}
	root := t.TempDir()
	installDir := filepath.Join(root, "opt", "ar-imms", "telemetry-agent")
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binPath := filepath.Join(installDir, "agentctl")
	if err := os.WriteFile(binPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(root, "usr", "local", "bin", "agentctl")

	if err := ensureSymlinkOnPath(linkPath, binPath); err != nil {
		t.Fatalf("ensureSymlinkOnPath() error = %v", err)
	}
	if err := ensureSymlinkOnPath(linkPath, binPath); err != nil {
		t.Fatalf("idempotent ensureSymlinkOnPath() error = %v", err)
	}
	gotTarget, err := os.Readlink(linkPath)
	if err != nil || gotTarget != binPath {
		t.Fatalf("Readlink() = %q, err=%v; want %q", gotTarget, err, binPath)
	}
	if err := removeSymlinkFromPath(linkPath, installDir); err != nil {
		t.Fatalf("removeSymlinkFromPath() error = %v", err)
	}
	if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
		t.Fatalf("expected symlink removed, got err=%v", err)
	}
}
