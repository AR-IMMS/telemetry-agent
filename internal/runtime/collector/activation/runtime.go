package agentlifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	runtimecontracts "github.com/ar-imms/telemetry-agent/internal/runtime/collector/contracts"
)

// RuntimeStoreFactory supplies context-owned persistence ports assembled by
// application composition for one Agent state database.
type RuntimeStoreFactory func(string) (agentstate.Repository, fleetenrollment.AttemptRepository)

// RunCollectorRuntime loads the installed Supervisor & Collector context and
// runs the official OpAMP Supervisor until ctx is canceled.
func RunCollectorRuntime(
	ctx context.Context,
	statePath string,
	teardown DependencyTeardownFunc,
	healthReporter runtimecontracts.ObservationReporter,
	storeFactory RuntimeStoreFactory,
) error {
	statePath = strings.TrimSpace(statePath)
	if statePath == "" {
		return fmt.Errorf("Agent state path is required")
	}
	if teardown == nil {
		return fmt.Errorf("Collector runtime dependency teardown executor is required")
	}
	if storeFactory == nil {
		return fmt.Errorf("Collector runtime store factory is required")
	}
	store, fleetEnrollmentStore := storeFactory(statePath)
	if store == nil || fleetEnrollmentStore == nil {
		return fmt.Errorf("Collector runtime state stores are required")
	}

	state, err := store.Load()
	if err != nil {
		return fmt.Errorf("load Collector runtime state: %w", err)
	}
	if !state.Supervisor.Enabled {
		return fmt.Errorf("OpAMP Supervisor is not enabled in Agent state")
	}
	collector := state.Collector
	if strings.TrimSpace(collector.BinaryPath) == "" ||
		strings.TrimSpace(collector.GatewayEndpoint) == "" ||
		strings.TrimSpace(collector.HealthEndpoint) == "" {
		return fmt.Errorf("Collector context is incomplete; install the Agent before running it")
	}

	otlpTokenFile, err := PrepareCollectorOTLPToken(statePath, fleetEnrollmentStore)
	if err != nil {
		return err
	}
	_ = healthReporter

	return runManagedSupervisor(
		ctx,
		statePath,
		state.Supervisor,
		SupervisorCollectorOptions{
			BinaryPath:      collector.BinaryPath,
			ConfigPath:      collector.ConfigPath,
			GatewayEndpoint: collector.GatewayEndpoint,
			HealthEndpoint:  collector.HealthEndpoint,
			OTLPTokenFile:   otlpTokenFile,
			OTLPCAFile:      collector.OTLPCAFile,
		},
		fleetEnrollmentStore,
	)
}
