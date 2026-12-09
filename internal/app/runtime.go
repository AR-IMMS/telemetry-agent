package app

import (
	"context"
	"fmt"
	"log"
	"sync"

	agentlifecycle "github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	runtimecontracts "github.com/ar-imms/telemetry-agent/internal/runtime/collector/contracts"
)

// OperationsRunner is an optional remote command consumer. It recovers
// independently from broker outages.
type OperationsRunner interface {
	Run(context.Context) error
}

// RuntimeOptions provides the stable lifecycle inputs for one Agent Service run.
type RuntimeOptions struct {
	StatePath    string
	Teardown     agentlifecycle.DependencyTeardownFunc
	Reporter     runtimecontracts.ObservationReporter
	StoreFactory agentlifecycle.RuntimeStoreFactory
	Operations   OperationsRunner
}

// RunRuntime starts the optional Operations runner and the thin OpAMP Supervisor
// runtime until ctx is canceled.
func RunRuntime(ctx context.Context, options RuntimeOptions) error {
	if ctx == nil || options.StoreFactory == nil {
		return fmt.Errorf("Agent runtime context and state store factory are required")
	}

	var opsWG sync.WaitGroup
	opsCtx, cancelOps := context.WithCancel(ctx)
	defer func() {
		cancelOps()
		opsWG.Wait()
	}()
	if options.Operations != nil {
		opsWG.Add(1)
		go func() {
			defer opsWG.Done()
			if err := options.Operations.Run(opsCtx); err != nil && opsCtx.Err() == nil {
				log.Printf("operations runner exited: %v", err)
			}
		}()
	}

	return agentlifecycle.RunCollectorRuntime(
		ctx,
		options.StatePath,
		options.Teardown,
		options.Reporter,
		options.StoreFactory,
	)
}
