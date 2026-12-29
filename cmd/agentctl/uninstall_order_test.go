package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	fleethttp "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/delivery/http"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

type recordingUninstallNotifier struct {
	onCall func(req fleethttp.UninstallNotifyRequest)
}

func (r recordingUninstallNotifier) NotifyUninstall(_ context.Context, _ domain.Origin, _ string, req fleethttp.UninstallNotifyRequest) error {
	if r.onCall != nil {
		r.onCall(req)
	}
	return nil
}

func TestRunUninstallSkipsRemoteNotifyAndPurgeWhenLocalUninstallFails(t *testing.T) {
	tempDir := t.TempDir()
	statePath := filepath.Join(tempDir, "agent-state.db")
	if err := os.WriteFile(statePath, []byte("sqlite-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	notifyCalled := false
	origin, err := domain.ParseOrigin("https://fleet.example.test")
	if err != nil {
		t.Fatal(err)
	}

	deps := dependencies{
		prepareUninstallNotifier: func(string, io.Writer) *preparedRemoteUninstall {
			return &preparedRemoteUninstall{
				notifier: recordingUninstallNotifier{onCall: func(fleethttp.UninstallNotifyRequest) {
					notifyCalled = true
				}},
				origin:       origin,
				token:        "opamp-token",
				agentVersion: "v0.2.5",
			}
		},
		uninstallAgent: func(context.Context, string, time.Duration) error {
			return errors.New("access denied")
		},
	}

	var stdout, stderr bytes.Buffer
	code := runUninstall(context.Background(), []string{"--state-path", statePath, "--purge", "--yes"}, &stdout, &stderr, deps)
	if code != 1 {
		t.Fatalf("runUninstall() exit=%d, want 1", code)
	}
	if notifyCalled {
		t.Fatal("remote uninstall notify must NOT run when local uninstall fails")
	}
	if _, statErr := os.Stat(statePath); statErr != nil {
		t.Fatalf("statePath must remain intact when local uninstall fails: %v", statErr)
	}
}

func TestRunUninstallRunsLocalUninstallAndPurgeBeforeRemoteNotify(t *testing.T) {
	tempDir := t.TempDir()
	statePath := filepath.Join(tempDir, "agent-state.db")
	if err := os.WriteFile(statePath, []byte("sqlite-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	origin, err := domain.ParseOrigin("https://fleet.example.test")
	if err != nil {
		t.Fatal(err)
	}

	var order []string
	var gotPurge bool
	deps := dependencies{
		prepareUninstallNotifier: func(string, io.Writer) *preparedRemoteUninstall {
			order = append(order, "prepare")
			return &preparedRemoteUninstall{
				notifier: recordingUninstallNotifier{onCall: func(req fleethttp.UninstallNotifyRequest) {
					order = append(order, "notify")
					gotPurge = req.Purge
					if _, statErr := os.Stat(statePath); !os.IsNotExist(statErr) {
						t.Errorf("expected state.db to be deleted before notify, statErr=%v", statErr)
					}
				}},
				origin:       origin,
				token:        "opamp-token",
				agentVersion: "v0.2.5",
			}
		},
		uninstallAgent: func(context.Context, string, time.Duration) error {
			order = append(order, "local_uninstall")
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := runUninstall(context.Background(), []string{"--state-path", statePath, "--purge", "--yes"}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("runUninstall() exit=%d stderr=%s", code, stderr.String())
	}
	if !gotPurge {
		t.Fatal("expected notify request purge=true after successful local purge")
	}
	wantOrder := []string{"prepare", "local_uninstall", "notify"}
	if !slices.Equal(order, wantOrder) {
		t.Fatalf("order=%v, want %v", order, wantOrder)
	}
}

func TestRunUninstallHonorsSkipRemoteNotifyFlag(t *testing.T) {
	tempDir := t.TempDir()
	statePath := filepath.Join(tempDir, "agent-state.db")
	prepareCalled := false
	deps := dependencies{
		prepareUninstallNotifier: func(string, io.Writer) *preparedRemoteUninstall {
			prepareCalled = true
			return nil
		},
		uninstallAgent: func(context.Context, string, time.Duration) error { return nil },
	}
	var stdout, stderr bytes.Buffer
	code := runUninstall(context.Background(), []string{"--state-path", statePath, "--skip-remote-notify", "--yes"}, &stdout, &stderr, deps)
	if code != 0 {
		t.Fatalf("runUninstall() exit=%d stderr=%s", code, stderr.String())
	}
	if prepareCalled {
		t.Fatal("prepareUninstallNotifier must not be called with --skip-remote-notify")
	}
}
