package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"strings"

	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	agentlifecycle "github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	"github.com/ar-imms/telemetry-agent/internal/runtime/dependencies"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	agentservice "github.com/ar-imms/telemetry-agent/internal/runtime/service"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func runCollector(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(
			stderr,
			"usage: agentctl run [--state-path <path>]",
		)
	}

	statePath := flags.String(
		"state-path",
		agentservice.DefaultStatePath(),
		"persistent Agent state path",
	)
	statusAddress := flags.String(
		"status-address",
		defaultStatusListenAddress,
		"Agent status HTTP listen address",
	)

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(
			stderr,
			"usage error: run does not accept positional arguments",
		)
		flags.Usage()

		return 2
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(
			stderr,
			flags,
			"--state-path must not be empty",
		)
	}
	if strings.TrimSpace(*statusAddress) == "" {
		return usageError(
			stderr,
			flags,
			"--status-address must not be empty",
		)
	}
	deps.statusListenAddress = strings.TrimSpace(*statusAddress)
	if err := runCollectorRuntime(ctx, *statePath, deps); err != nil {
		fmt.Fprintf(stderr, "run Collector: %v\n", err)

		return 1
	}

	fmt.Fprintln(stdout, "Collector stopped")

	return 0
}

func runCollectorRuntime(
	ctx context.Context,
	statePath string,
	deps dependencies,
) error {
	prepareIdentity := deps.prepareInstallationIdentity
	if prepareIdentity == nil {
		prepareIdentity = prepareAgentInstallationIdentity
	}
	if err := prepareIdentity(statePath); err != nil {
		return fmt.Errorf("prepare installation identity: %w", err)
	}

	teardown := deps.teardownDependency
	if teardown == nil {
		teardown = defaultDependencyTeardown
	}

	upgradeGate := agentlifecycle.NewSupervisorUpgradeGate()
	runRuntimeWithHealth := deps.runCollectorRuntimeWithHealth
	if runRuntimeWithHealth == nil {
		runRuntime := deps.runCollectorRuntime
		if runRuntime == nil {
			runRuntimeWithHealth = func(
				ctx context.Context,
				statePath string,
				teardown dependencyTeardownFunc,
				_ agenthealth.ObservationReporter,
			) error {
				return runAgentCollectorRuntimeWithGate(ctx, statePath, teardown, upgradeGate)
			}
		} else {
			runRuntimeWithHealth = func(
				ctx context.Context,
				statePath string,
				teardown dependencyTeardownFunc,
				_ agenthealth.ObservationReporter,
			) error {
				return runRuntime(ctx, statePath, teardown)
			}
		}
	}

	listenStatus := deps.listenStatus
	if listenStatus == nil {
		listenStatus = net.Listen
	}

	listenAddr := strings.TrimSpace(deps.statusListenAddress)
	if listenAddr == "" {
		listenAddr = defaultStatusListenAddress
	}
	listener, err := listenStatus(
		"tcp",
		listenAddr,
	)
	if err != nil {
		return fmt.Errorf("listen Agent status endpoint: %w", err)
	}
	defer listener.Close()

	serveStatus := deps.serveStatus
	if serveStatus == nil {
		serveStatus = agenthealth.ServeStatus
	}

	var evidenceSources []agenthealth.EvidenceSource
	if deps.healthEvidenceSources != nil {
		evidenceSources = deps.healthEvidenceSources(statePath)
	}
	var environmentEvidence *identity.EnvironmentEvidence
	if deps.environmentEvidence != nil {
		environmentEvidence = deps.environmentEvidence(statePath)
	}
	reporter := agenthealth.NewReporterWithEnvironmentEvidence(
		agenthealth.RuntimeObservation{
			CollectorState: agenthealth.CollectorStateStarting,
		},
		environmentEvidence,
		evidenceSources...,
	)

	runContext, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	statusDone := make(chan error, 1)

	go func() {
		statusDone <- serveStatus(
			runContext,
			listener,
			reporter,
		)
	}()

	opsDone := make(chan struct{})
	if opsRunner := newRuntimeOperationsRunner(statePath, reporter); opsRunner != nil {
		go func() {
			defer close(opsDone)
			_ = opsRunner.Run(runContext)
		}()
	} else {
		close(opsDone)
	}

	rotDone := make(chan struct{})
	go func() {
		defer close(rotDone)
		startFleetOTLPRotationLoop(runContext, statePath)
	}()

	discoveryDone := make(chan struct{})
	go func() {
		defer close(discoveryDone)
		startFleetDiscoveryLoop(runContext, statePath)
	}()

	upgradeDone := make(chan struct{})
	go func() {
		defer close(upgradeDone)
		startFleetUpgradeLoop(runContext, statePath, upgradeGate)
	}()

	runtimeErr := runRuntimeWithHealth(
		runContext,
		statePath,
		teardown,
		reporter,
	)

	cancelRun()
	statusErr := <-statusDone
	<-opsDone
	<-rotDone
	<-discoveryDone
	<-upgradeDone

	if runtimeErr != nil {
		return runtimeErr
	}
	if statusErr != nil {
		return fmt.Errorf("run Agent status endpoint: %w", statusErr)
	}

	return nil
}

func defaultDependencyTeardown(
	ctx context.Context,
	name string,
	action dependencydomain.TeardownAction,
	resources []servicedomain.OwnedResource,
) error {
	platform, err := identity.CollectPlatformInfo()
	if err != nil {
		return fmt.Errorf(
			"collect platform information: %w",
			err,
		)
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		return fmt.Errorf(
			"build dependency catalog: %w",
			err,
		)
	}

	return (dependency.Service{
		Catalog: catalog,
		OS:      platform.OS,
	}).Teardown(ctx, name, action, resources)
}
