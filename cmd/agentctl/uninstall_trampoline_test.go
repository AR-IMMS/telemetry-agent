package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func TestMaybeHandoffSelfUninstallTriggersWhenRunningInstalledBinary(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")
	installedBin := filepath.Join(dir, "agentctl.exe")
	if err := os.WriteFile(installedBin, []byte("fake-binary"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}

	store := newAgentStateStore(statePath)
	saveTestState(t, store, agentstate.State{
		Installation: &servicedomain.AgentInstallation{
			Platform:   runtime.GOOS,
			BinaryPath: installedBin,
		},
	})

	var spawnedBin string
	var spawnedArgs []string
	var spawnedEnv []string
	var stdout, stderr bytes.Buffer

	handedOff, err := maybeHandoffSelfUninstall(
		statePath,
		2*time.Minute,
		true,
		true,
		func() (string, error) { return installedBin, nil },
		&stdout,
		&stderr,
		func(tempBinary string, args []string, env []string, _ io.Writer, _ io.Writer) error {
			spawnedBin = tempBinary
			spawnedArgs = append([]string(nil), args...)
			spawnedEnv = append([]string(nil), env...)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("maybeHandoffSelfUninstall() error = %v", err)
	}
	if !handedOff {
		t.Fatal("maybeHandoffSelfUninstall() handedOff = false, want true")
	}
	if spawnedBin == "" || spawnedBin == installedBin {
		t.Fatalf("spawnedBin = %q, want temp path distinct from %q", spawnedBin, installedBin)
	}
	t.Cleanup(func() { _ = os.Remove(spawnedBin) })

	if _, statErr := os.Stat(spawnedBin); statErr != nil {
		t.Fatalf("expected temp binary %q to exist: %v", spawnedBin, statErr)
	}
	wantArgs := []string{"uninstall", "--state-path", statePath, "--timeout", "2m0s", "--yes", "--purge", "--skip-remote-notify"}
	if !slices.Equal(spawnedArgs, wantArgs) {
		t.Fatalf("spawnedArgs = %v, want %v", spawnedArgs, wantArgs)
	}
	if !slices.Contains(spawnedEnv, uninstallTrampolineEnv+"=1") {
		t.Fatalf("missing %s=1 in env", uninstallTrampolineEnv)
	}
	hasParentPID := false
	for _, entry := range spawnedEnv {
		if strings.HasPrefix(entry, uninstallParentPIDEnv+"=") {
			hasParentPID = true
			break
		}
	}
	if !hasParentPID {
		t.Fatalf("missing %s in env", uninstallParentPIDEnv)
	}
}

func TestMaybeHandoffSelfUninstallSkipsExternalOrTrampolineChild(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")
	installedBin := filepath.Join(dir, "installed-agentctl.exe")
	externalBin := filepath.Join(dir, "external-agentctl.exe")
	if err := os.WriteFile(installedBin, []byte("installed"), 0o755); err != nil {
		t.Fatalf("write installed binary: %v", err)
	}
	if err := os.WriteFile(externalBin, []byte("external"), 0o755); err != nil {
		t.Fatalf("write external binary: %v", err)
	}

	store := newAgentStateStore(statePath)
	saveTestState(t, store, agentstate.State{
		Installation: &servicedomain.AgentInstallation{
			Platform:   runtime.GOOS,
			BinaryPath: installedBin,
		},
	})

	called := false
	spawner := func(string, []string, []string, io.Writer, io.Writer) error {
		called = true
		return nil
	}

	// External binary should not hand off.
	handedOff, err := maybeHandoffSelfUninstall(
		statePath,
		time.Minute,
		false,
		false,
		func() (string, error) { return externalBin, nil },
		io.Discard,
		io.Discard,
		spawner,
	)
	if err != nil || handedOff || called {
		t.Fatalf("external binary: handedOff=%v called=%v err=%v", handedOff, called, err)
	}

	// Trampoline child must never re-handoff even if path matches.
	t.Setenv(uninstallTrampolineEnv, "1")
	handedOff, err = maybeHandoffSelfUninstall(
		statePath,
		time.Minute,
		false,
		false,
		func() (string, error) { return installedBin, nil },
		io.Discard,
		io.Discard,
		spawner,
	)
	if err != nil || handedOff || called {
		t.Fatalf("trampoline child: handedOff=%v called=%v err=%v", handedOff, called, err)
	}
}

func TestMaybeHandoffSelfUninstallRemovesTempBinaryWhenSpawnFails(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")
	installedBin := filepath.Join(dir, "agentctl.exe")
	if err := os.WriteFile(installedBin, []byte("fake-binary"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	saveTestState(t, newAgentStateStore(statePath), agentstate.State{
		Installation: &servicedomain.AgentInstallation{
			Platform:   runtime.GOOS,
			BinaryPath: installedBin,
		},
	})

	var tempPath string
	handedOff, err := maybeHandoffSelfUninstall(
		statePath,
		time.Minute,
		false,
		false,
		func() (string, error) { return installedBin, nil },
		io.Discard,
		io.Discard,
		func(tempBinary string, _ []string, _ []string, _ io.Writer, _ io.Writer) error {
			tempPath = tempBinary
			return errors.New("boom")
		},
	)
	if err == nil || handedOff {
		t.Fatalf("expected error and handedOff=false, got handedOff=%v err=%v", handedOff, err)
	}
	if _, statErr := os.Stat(tempPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("expected temp binary %q to be cleaned up on spawn failure, statErr=%v", tempPath, statErr)
	}
}
