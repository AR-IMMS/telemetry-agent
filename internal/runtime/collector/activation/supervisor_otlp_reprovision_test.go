package agentlifecycle

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

type mutableAttemptRepo struct {
	mu      sync.Mutex
	attempt fleetdomain.Attempt
	err     error
}

func (m *mutableAttemptRepo) LoadAttempt() (fleetdomain.Attempt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.attempt, m.err
}

func (m *mutableAttemptRepo) CreateAttempt(fleetdomain.Attempt) error          { return nil }
func (m *mutableAttemptRepo) CompleteAttempt(string, fleetdomain.Result) error { return nil }
func (m *mutableAttemptRepo) FailAttempt(string, string) error                 { return nil }

func TestCurrentOTLPCredentialReference(t *testing.T) {
	if got := currentOTLPCredentialReference(nil); got != "" {
		t.Fatalf("nil repo = %q, want empty", got)
	}
	if got := currentOTLPCredentialReference(supervisorFleetAttemptRepository{err: fleetenrollment.ErrNoAttempt}); got != "" {
		t.Fatalf("error repo = %q, want empty", got)
	}
	repo := supervisorFleetAttemptRepository{
		attempt: fleetdomain.Attempt{
			Status:            fleetdomain.AttemptRegistered,
			OTLPCredentialRef: "fleet/otlp/agent/attempt-1",
			Result:            &fleetdomain.Result{OTLPCredentialID: "otlp-id-1"},
		},
	}
	if got := currentOTLPCredentialReference(repo); got != "fleet/otlp/agent/attempt-1" {
		t.Fatalf("currentOTLPCredentialReference() = %q, want fleet/otlp/agent/attempt-1", got)
	}
}

func TestWatchSupervisorCredentialDetectsOTLPOnlyRotation(t *testing.T) {
	const endpoint = "wss://fleet.example.test/v1/opamp"
	repo := &mutableAttemptRepo{
		attempt: fleetdomain.Attempt{
			Status:            fleetdomain.AttemptRegistered,
			CredentialRef:     "fleet/opamp/ref-1",
			OTLPCredentialRef: "fleet/otlp/ref-1",
			Result: &fleetdomain.Result{
				OpAMPEndpoint:    endpoint,
				OTLPCredentialID: "otlp-1",
			},
		},
	}
	managed := opampdomain.SupervisorContext{
		OpAMPServerURL:   endpoint,
		CredentialSource: opampdomain.CredentialSourceFleet,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := make(chan struct{}, 1)
	go watchSupervisorCredential(ctx, repo, managed, "fleet/opamp/ref-1", "fleet/otlp/ref-1", "", "", changed)

	// Simulate OTLP-only rotation (OpAMP CredentialRef stays identical, OTLPCredentialRef changes).
	repo.mu.Lock()
	repo.attempt.OTLPCredentialRef = "fleet/otlp/ref-2"
	repo.attempt.Result.OTLPCredentialID = "otlp-2"
	repo.mu.Unlock()

	select {
	case <-changed:
	case <-time.After(7 * time.Second):
		t.Fatal("watchSupervisorCredential did not trigger on OTLP credential ref change")
	}
}

func TestPrepareCollectorOTLPTokenOverwritesOnReEnroll(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows protected-store integration requires a service-account test environment")
	}
	statePath := filepath.Join(t.TempDir(), "state.db")
	store := credentialstore.New(statePath)

	first := fleetdomain.Attempt{
		Status:            fleetdomain.AttemptRegistered,
		OTLPCredentialRef: "fleet/otlp/agent/attempt-1",
		Result:            &fleetdomain.Result{OTLPCredentialID: "otlp-1", OTLPCredentialScope: "otlp.write"},
	}
	if err := store.Put(first.OTLPCredentialRef, "bearer-token-v1-0123456789abcdef0123456789"); err != nil {
		t.Fatal(err)
	}
	path1, err := PrepareCollectorOTLPToken(statePath, supervisorFleetAttemptRepository{attempt: first})
	if err != nil {
		t.Fatal(err)
	}

	second := fleetdomain.Attempt{
		Status:            fleetdomain.AttemptRegistered,
		OTLPCredentialRef: "fleet/otlp/agent/attempt-2",
		Result:            &fleetdomain.Result{OTLPCredentialID: "otlp-2", OTLPCredentialScope: "otlp.write"},
	}
	if err := store.Put(second.OTLPCredentialRef, "bearer-token-v2-fedcba9876543210fedcba9876"); err != nil {
		t.Fatal(err)
	}
	path2, err := PrepareCollectorOTLPToken(statePath, supervisorFleetAttemptRepository{attempt: second})
	if err != nil {
		t.Fatal(err)
	}
	if path1 != path2 {
		t.Fatalf("token paths differ: %q vs %q", path1, path2)
	}
	got, err := os.ReadFile(path2)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "bearer-token-v2-fedcba9876543210fedcba9876" {
		t.Fatalf("stale OTLP token remained on disk: %q", string(got))
	}
}
