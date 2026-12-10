package agentlifecycle

import (
	"context"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	collectordomain "github.com/ar-imms/telemetry-agent/internal/runtime/collector/domain"
	runtimecontracts "github.com/ar-imms/telemetry-agent/internal/runtime/collector/contracts"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

type recordingObservationReporter struct {
	mu     sync.Mutex
	states []runtimecontracts.CollectorState
}

func (r *recordingObservationReporter) Report(obs runtimecontracts.RuntimeObservation) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, obs.CollectorState)
}

type fakeRuntimeStateRepo struct {
	mu    sync.Mutex
	state agentstate.State
}

func (r *fakeRuntimeStateRepo) Load() (agentstate.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state.Clone(), nil
}

func (r *fakeRuntimeStateRepo) Save(s agentstate.State) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state = s.Clone()
	return nil
}

func (r *fakeRuntimeStateRepo) Update(fn agentstate.StateMutation) (agentstate.State, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	copyState := r.state.Clone()
	if err := fn(&copyState); err != nil {
		return agentstate.State{}, err
	}
	r.state = copyState
	return copyState.Clone(), nil
}

type fakeFleetAttemptRepo struct{}

func (fakeFleetAttemptRepo) LoadAttempt() (fleetdomain.Attempt, error) {
	return fleetdomain.Attempt{}, nil
}
func (fakeFleetAttemptRepo) CreateAttempt(fleetdomain.Attempt) error             { return nil }
func (fakeFleetAttemptRepo) CompleteAttempt(string, fleetdomain.Result) error    { return nil }
func (fakeFleetAttemptRepo) FailAttempt(string, string) error                    { return nil }

func TestRunCollectorRuntimeReportsStartingAndFailedStates(t *testing.T) {
	statePath := filepath.Join(t.TempDir(), "state.db")
	repo := &fakeRuntimeStateRepo{
		state: agentstate.State{
			Collector: collectordomain.CollectorContext{
				BinaryPath:      "/nonexistent/collector",
				GatewayEndpoint: "127.0.0.1:4317",
				HealthEndpoint:  "http://127.0.0.1:13133/",
			},
			Supervisor: opampdomain.SupervisorContext{
				Enabled:        true,
				BinaryPath:     "/nonexistent/supervisor",
				OpAMPServerURL: "ws://127.0.0.1:4320/v1/opamp",
				StateDirectory: t.TempDir(),
			},
			Dependencies: map[string]dependencydomain.DependencyState{},
		},
	}
	reporter := &recordingObservationReporter{}
	err := RunCollectorRuntime(
		context.Background(),
		statePath,
		func(context.Context, string, dependencydomain.TeardownAction, []servicedomain.OwnedResource) error {
			return nil
		},
		reporter,
		func(string) (agentstate.Repository, fleetenrollment.AttemptRepository) {
			return repo, fakeFleetAttemptRepo{}
		},
	)
	if err == nil {
		t.Fatal("expected error for nonexistent supervisor binary")
	}
	if len(reporter.states) < 2 || reporter.states[0] != runtimecontracts.CollectorStateStarting || reporter.states[len(reporter.states)-1] != runtimecontracts.CollectorStateFailed {
		t.Fatalf("unexpected reported states: %v", reporter.states)
	}
}
