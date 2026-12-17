package opampsupervisorconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageSyncerValidSHA256SwapsAtomically(t *testing.T) {
	newPayload := []byte("ar-imms-otelcol-v0.2.1-binary-payload")
	sum := sha256.Sum256(newPayload)
	expectedHex := hex.EncodeToString(sum[:])

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(newPayload)
	}))
	defer server.Close()

	tempDir := t.TempDir()
	stagingDir := filepath.Join(tempDir, "staging")
	targetPath := filepath.Join(tempDir, "bin", "ar-imms-otelcol")
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetPath, []byte("old-binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	syncer := PackageSyncer{
		StagingDir: stagingDir,
		HTTPClient: server.Client(),
	}
	result, err := syncer.Sync(context.Background(), PackageSpec{
		Name:        "ar-imms-otelcol",
		Version:     "0.2.1",
		DownloadURL: server.URL + "/ar-imms-otelcol",
		SHA256:      expectedHex,
		TargetPath:  targetPath,
		Executable:  true,
	})
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if result.RolledBack || result.SHA256 != expectedHex {
		t.Fatalf("unexpected result = %+v", result)
	}
	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(newPayload) {
		t.Fatalf("target content = %q, want %q", got, newPayload)
	}
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("staging directory not cleaned: %d entries left", len(entries))
	}
}

func TestPackageSyncerRejectsSHA256MismatchAndPreservesExistingBinary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("tampered-or-corrupted-binary"))
	}))
	defer server.Close()

	tempDir := t.TempDir()
	stagingDir := filepath.Join(tempDir, "staging")
	targetPath := filepath.Join(tempDir, "bin", "ar-imms-otelcol")
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("known-good-v0.2.0-binary")
	if err := os.WriteFile(targetPath, original, 0o755); err != nil {
		t.Fatal(err)
	}

	syncer := PackageSyncer{
		StagingDir: stagingDir,
		HTTPClient: server.Client(),
	}
	_, err := syncer.Sync(context.Background(), PackageSpec{
		Name:        "ar-imms-otelcol",
		Version:     "0.2.1",
		DownloadURL: server.URL + "/ar-imms-otelcol",
		SHA256:      strings.Repeat("a", 64),
		TargetPath:  targetPath,
		Executable:  true,
	})
	if !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("Sync() error = %v, want ErrChecksumMismatch", err)
	}
	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatalf("existing binary modified on checksum mismatch: got %q want %q", got, original)
	}
	entries, err := os.ReadDir(stagingDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("staging file leaked after checksum failure: %d entries left", len(entries))
	}
}

func TestPackageSyncerRollsBackOnPostActivateFailure(t *testing.T) {
	newPayload := []byte("bad-new-binary")
	sum := sha256.Sum256(newPayload)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(newPayload)
	}))
	defer server.Close()

	tempDir := t.TempDir()
	targetPath := filepath.Join(tempDir, "bin", "ar-imms-otelcol")
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := []byte("known-good-v0.2.0-binary")
	if err := os.WriteFile(targetPath, original, 0o755); err != nil {
		t.Fatal(err)
	}

	syncer := PackageSyncer{
		StagingDir: filepath.Join(tempDir, "staging"),
		HTTPClient: server.Client(),
		PostActivateVerify: func(context.Context, string) error {
			return errors.New("health check failed")
		},
	}
	result, err := syncer.Sync(context.Background(), PackageSpec{
		Name:        "ar-imms-otelcol",
		Version:     "0.2.1",
		DownloadURL: server.URL + "/ar-imms-otelcol",
		SHA256:      hex.EncodeToString(sum[:]),
		TargetPath:  targetPath,
		Executable:  true,
	})
	if !errors.Is(err, ErrPackageActivationFailed) || !result.RolledBack {
		t.Fatalf("Sync() result=%+v err=%v, want RolledBack + ErrPackageActivationFailed", result, err)
	}
	got, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(original) {
		t.Fatalf("rollback failed: got %q want %q", got, original)
	}
}

func TestPackageSyncerInvokesPreSwapStopAndPostSwapStartAndRetainsSingleBackup(t *testing.T) {
	newPayload := []byte("ar-imms-otelcol-v0.4.0")
	sum := sha256.Sum256(newPayload)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(newPayload)
	}))
	defer server.Close()

	tempDir := t.TempDir()
	targetPath := filepath.Join(tempDir, "bin", "ar-imms-otelcol")
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetPath, []byte("v0.3.0"), 0o755); err != nil {
		t.Fatal(err)
	}

	var events []string
	syncer := PackageSyncer{
		StagingDir: filepath.Join(tempDir, "staging"),
		HTTPClient: server.Client(),
		PreSwapStop: func(context.Context) error {
			events = append(events, "stop")
			return nil
		},
		PostSwapStart: func(context.Context) error {
			events = append(events, "start")
			return nil
		},
		PostActivateVerify: func(context.Context, string) error {
			events = append(events, "verify")
			return nil
		},
	}
	if _, err := syncer.Sync(context.Background(), PackageSpec{
		Name:        "ar-imms-otelcol",
		Version:     "0.4.0",
		DownloadURL: server.URL + "/ar-imms-otelcol",
		SHA256:      hex.EncodeToString(sum[:]),
		TargetPath:  targetPath,
		Executable:  true,
	}); err != nil {
		t.Fatalf("Sync() error = %v", err)
	}
	if strings.Join(events, ",") != "stop,start,verify" {
		t.Fatalf("unexpected lifecycle order: %v", events)
	}
	if bak, err := os.ReadFile(targetPath + ".bak"); err != nil || string(bak) != "v0.3.0" {
		t.Fatalf("expected single .bak retained with old binary, got %q err=%v", bak, err)
	}
}
