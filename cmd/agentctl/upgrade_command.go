package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleethttp "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/delivery/http"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

func runUpgrade(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	flags := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: agentctl upgrade [--check] [--state-path <path>] [--target-path <path>]")
	}
	statePath := flags.String("state-path", agentinstallation.DefaultStatePath(), "Agent lifecycle state path")
	targetPath := flags.String("target-path", "", "optional override target binary path")
	checkOnly := flags.Bool("check", false, "check if an upgrade is advertised without modifying binaries")

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(stderr, flags, "upgrade does not accept positional arguments")
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(stderr, flags, "--state-path must not be empty")
	}

	loop, err := buildFleetUpgradeLoop(strings.TrimSpace(*statePath), strings.TrimSpace(*targetPath), *checkOnly)
	if err != nil {
		fmt.Fprintf(stderr, "upgrade setup failed: %v\n", err)
		return 1
	}
	outcome, err := loop.CheckAndApply(ctx)
	if err != nil {
		if outcome.RolledBack {
			fmt.Fprintf(stderr, "upgrade failed and rolled back to previous binary: %v\n", err)
		} else {
			fmt.Fprintf(stderr, "upgrade failed: %v\n", err)
		}
		return 1
	}
	if !outcome.Available {
		fmt.Fprintln(stdout, "No remote binary upgrade is currently configured.")
		return 0
	}
	if outcome.Applied {
		fmt.Fprintf(stdout, "Upgraded %s to %s at %s\n", outcome.PackageName, outcome.Version, outcome.TargetPath)
		return 0
	}
	if *checkOnly {
		fmt.Fprintf(stdout, "Upgrade available: %s %s -> %s\n", outcome.PackageName, outcome.Version, outcome.TargetPath)
		return 0
	}
	fmt.Fprintf(stdout, "%s is already at desired version %s\n", outcome.PackageName, outcome.Version)
	return 0
}

func buildFleetUpgradeLoop(statePath, targetPath string, dryRun bool) (agentinstallation.UpgradeLoop, error) {
	store := newAgentStateStore(statePath)
	state, err := store.Load()
	if err != nil && !os.IsNotExist(err) {
		return agentinstallation.UpgradeLoop{}, err
	}
	fleetClient, err := fleethttp.NewClientWithCA(&http.Client{Timeout: fleetEnrollmentRequestTimeout}, strings.TrimSpace(state.Supervisor.ServerCAFile))
	if err != nil {
		return agentinstallation.UpgradeLoop{}, err
	}
	pkgClient, ok := fleetClient.(agentinstallation.DesiredPackageClient)
	if !ok {
		return agentinstallation.UpgradeLoop{}, fmt.Errorf("fleet client does not support desired-package checks")
	}
	statusReporter, _ := fleetClient.(agentinstallation.PackageStatusReporter)
	attemptRepo, ok := newAgentFleetEnrollmentStore(statePath).(application.OTLPAttemptStore)
	if !ok {
		return agentinstallation.UpgradeLoop{}, fmt.Errorf("enrollment store does not implement attempt reader")
	}
	allowInsecure := strings.EqualFold(strings.TrimSpace(os.Getenv("AR_IMMS_ALLOW_INSECURE_ARTIFACT_HTTP")), "true")
	return agentinstallation.UpgradeLoop{
		Repository:         attemptRepo,
		StateStore:         store,
		Credentials:        credentialstore.New(statePath),
		Client:             pkgClient,
		StatusReporter:     statusReporter,
		StagingDir:         filepath.Join(filepath.Dir(statePath), "upgrade-staging"),
		TargetPathOverride: targetPath,
		DryRun:             dryRun,
		AllowInsecureHTTP:  allowInsecure,
	}, nil
}
