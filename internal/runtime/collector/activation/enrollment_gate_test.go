package agentlifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	collectordomain "github.com/ar-imms/telemetry-agent/internal/runtime/collector/domain"
	runtimecontracts "github.com/ar-imms/telemetry-agent/internal/runtime/collector/contracts"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func TestRequiresFleetEnrollment(t *testing.T) {
	storageErr := errors.New("storage unavailable")

	managed := opampdomain.SupervisorContext{
		Enabled:          true,
		CredentialSource: opampdomain.CredentialSourceFleet,
	}

	cases := []struct {
		name    string
		repo    supervisorFleetAttemptRepository
		want    bool
		wantErr bool
	}{
		{
			name: "fresh installation",
			repo: supervisorFleetAttemptRepository{
				err: fleetenrollment.ErrNoAttempt,
			},
			want: true,
		},
		{
			name: "pending enrollment",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptPending,
				},
			},
			want: true,
		},
		{
			name: "failed enrollment",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptFailed,
				},
			},
			want: true,
		},
		{
			name: "registered",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptRegistered,
				},
			},
		},
		{
			name: "unknown status",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptStatus("unknown"),
				},
			},
			wantErr: true,
		},
		{
			name: "storage failure",
			repo: supervisorFleetAttemptRepository{
				err: storageErr,
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := requiresFleetEnrollment(
				managed,
				tc.repo,
			)

			if (err != nil) != tc.wantErr {
				t.Fatalf(
					"error = %v, wantErr = %v",
					err,
					tc.wantErr,
				)
			}

			if got != tc.want {
				t.Fatalf(
					"awaiting enrollment = %v, want %v",
					got,
					tc.want,
				)
			}

			if tc.repo.err == storageErr &&
				!errors.Is(err, storageErr) {
				t.Fatalf("storage error was not preserved: %v", err)
			}
		})
	}
}

func TestRequiresFleetEnrollmentBypassesNonFleetRuntime(t *testing.T) {
	cases := []opampdomain.SupervisorContext{
		{
			Enabled: false,
		},
		{
			Enabled:          true,
			CredentialSource: opampdomain.CredentialSourceCore,
		},
	}

	for _, managed := range cases {
		got, err := requiresFleetEnrollment(managed, nil)

		if err != nil || got {
			t.Fatalf(
				"awaiting enrollment = %v, error = %v",
				got,
				err,
			)
		}
	}
}

func TestRequiresFleetEnrollmentRejectsMissingRepository(t *testing.T) {
	managed := opampdomain.SupervisorContext{
		Enabled:          true,
		CredentialSource: opampdomain.CredentialSourceFleet,
	}

	if _, err := requiresFleetEnrollment(managed, nil); err == nil {
		t.Fatal("expected missing repository error")
	}
}

type awaitingObservationRecorder struct {
	mu           sync.Mutex
	observations []runtimecontracts.RuntimeObservation
}

func (r *awaitingObservationRecorder) Report(obs runtimecontracts.RuntimeObservation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.observations = append(r.observations, obs)
}

func (r *awaitingObservationRecorder) hasAwaitingEnrollment() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, obs := range r.observations {
		if obs.AwaitingEnrollment && obs.CollectorState == runtimecontracts.CollectorStateStopped {
			return true
		}
	}
	return false
}

func TestRunCollectorRuntimeWaitsCleanlyWhenAwaitingFleetEnrollment(t *testing.T) {
	previousPoll := enrollmentGatePollInterval
	enrollmentGatePollInterval = 10 * time.Millisecond
	defer func() { enrollmentGatePollInterval = previousPoll }()

	statePath := filepath.Join(t.TempDir(), "state.db")
	repo := &fakeRuntimeStateRepo{
		state: agentstate.State{
			Collector: collectordomain.CollectorContext{
				BinaryPath:      "/nonexistent/collector",
				GatewayEndpoint: "127.0.0.1:4317",
				HealthEndpoint:  "http://127.0.0.1:13133/",
			},
			Supervisor: opampdomain.SupervisorContext{
				Enabled:          true,
				BinaryPath:       "/nonexistent/supervisor",
				CredentialSource: opampdomain.CredentialSourceFleet,
				OpAMPServerURL:   "wss://fleet.example.test/v1/opamp",
				StateDirectory:   t.TempDir(),
			},
			Dependencies: map[string]dependencydomain.DependencyState{},
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(35 * time.Millisecond)
		cancel()
	}()

	recorder := &awaitingObservationRecorder{}
	err := RunCollectorRuntime(
		ctx,
		statePath,
		func(context.Context, string, dependencydomain.TeardownAction, []servicedomain.OwnedResource) error {
			return nil
		},
		recorder,
		func(string) (agentstate.Repository, fleetenrollment.AttemptRepository) {
			return repo, supervisorFleetAttemptRepository{err: fleetenrollment.ErrNoAttempt}
		},
	)
	if err != nil {
		t.Fatalf("RunCollectorRuntime() while awaiting enrollment error = %v, want nil on cancel", err)
	}
	if !recorder.hasAwaitingEnrollment() {
		t.Fatalf("expected AwaitingEnrollment=true observation, got %+v", recorder.observations)
	}
}
