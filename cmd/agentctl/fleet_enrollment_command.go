package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleethttp "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/delivery/http"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	installationapp "github.com/ar-imms/telemetry-agent/internal/identity/installation/application"
	agentlifecycle "github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	agentservice "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

const fleetEnrollmentRequestTimeout = 15 * time.Second

type fleetEnrollmentRunFunc func(context.Context, string, string, string, string, bool, bool) (domain.Result, error)
type fleetSupervisorProvisionFunc func(string, string, string) error

func runEnrollment(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	flags := flag.NewFlagSet("enroll", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl enroll [options]   [Requires Administrator / root]")
		fmt.Fprintln(stderr, "\nEnroll this Agent installation with the Fleet Management Server.")
		fmt.Fprintln(stderr, "Run without --fleet-origin on an interactive terminal to launch the guided wizard.")
		fmt.Fprintln(stderr, "\nOptions:")
		flags.PrintDefaults()
		fmt.Fprintln(stderr, "\nExamples:")
		fmt.Fprintln(stderr, "  agentctl enroll  # interactive guided wizard (auto-detects fleet-root.crt & prior state)")
		fmt.Fprintln(stderr, "  agentctl enroll --fleet-origin https://fleet.example.com:28081 --provision-supervisor")
		fmt.Fprintln(stderr, "  agentctl enroll --resume     # recover interrupted enrollment")
		fmt.Fprintln(stderr, "  agentctl enroll --re-enroll  # replace revoked/expired credentials")
	}

	fleetOrigin := flags.String("fleet-origin", "", "Fleet Management Server base URL")
	fleetCAFile := flags.String("fleet-ca-file", "", "PEM CA file for Fleet Management Server TLS verification")
	statePath := flags.String("state-path", agentservice.DefaultStatePath(), "persistent Agent state path")
	resume := flags.Bool("resume", false, "resume an interrupted Fleet enrollment attempt")
	reEnroll := flags.Bool("re-enroll", false, "replace existing Fleet credentials using a new invitation token")
	provisionSupervisor := flags.Bool("provision-supervisor", false, "provision the OpAMP Supervisor with the enrolled Fleet endpoint")

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(stderr, flags, "enroll does not accept positional arguments")
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(stderr, flags, "--state-path must not be empty")
	}
	if *resume && *reEnroll {
		return usageError(stderr, flags, "--resume cannot be combined with --re-enroll")
	}
	reEnrollExplicit := false
	provisionExplicit := false
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "re-enroll":
			reEnrollExplicit = true
		case "provision-supervisor":
			provisionExplicit = true
		}
	})
	if strings.TrimSpace(*fleetCAFile) == "" {
		*fleetCAFile = resolveDefaultFleetCAFile(*statePath)
	}
	var wizardToken string
	var wizardEnv string
	var wizardHostTags map[string]string
	if !*resume && strings.TrimSpace(*fleetOrigin) == "" {
		if tui.IsInteractiveTTY(stdout) {
			defaults := loadEnrollWizardDefaults(*statePath, *fleetCAFile)
			if reEnrollExplicit {
				defaults.ReEnroll = *reEnroll
			}
			if provisionExplicit {
				defaults.ProvisionSupervisor = *provisionSupervisor
			}
			wizardResult, wizardErr := tui.RunEnrollWizardWithDefaults(os.Stdin, stdout, defaults)
			if wizardErr != nil {
				fmt.Fprintf(stderr, "Fleet enrollment wizard cancelled: %v\n", wizardErr)
				return 1
			}
			*fleetOrigin = wizardResult.FleetOrigin
			wizardToken = wizardResult.InvitationToken
			if strings.TrimSpace(*fleetCAFile) == "" && wizardResult.FleetCAFile != "" {
				*fleetCAFile = wizardResult.FleetCAFile
			}
			if !reEnrollExplicit {
				*reEnroll = wizardResult.ReEnroll
			}
			if !provisionExplicit {
				*provisionSupervisor = wizardResult.ProvisionSupervisor
			}
			wizardEnv = wizardResult.Environment
			wizardHostTags = wizardResult.HostTags
		} else {
			return usageError(stderr, flags, "--fleet-origin is required unless --resume is set")
		}
	}

	var invitationToken string
	if !*resume {
		if wizardToken != "" {
			invitationToken = wizardToken
		} else {
			readToken := deps.readFleetInvitationToken
			if readToken == nil {
				readToken = readFleetInvitationToken
			}
			var err error
			invitationToken, err = readToken(stdout)
			if err != nil {
				fmt.Fprintf(stderr, "read Fleet invitation token: %v\n", err)
				return 1
			}
		}
		if strings.TrimSpace(invitationToken) == "" {
			fmt.Fprintln(stderr, "Fleet invitation token must not be empty")
			return 1
		}
	}

	enrollFleet := deps.runFleetEnrollment
	if enrollFleet == nil {
		enrollFleet = runAgentFleetEnrollment
	}
	result, err := enrollFleet(ctx, *statePath, strings.TrimSpace(*fleetOrigin), invitationToken, strings.TrimSpace(*fleetCAFile), *resume, *reEnroll)
	if err != nil {
		tui.PrintErrorWithHint(stderr, "Fleet enrollment failed", err, "")
		return 1
	}
	if strings.TrimSpace(result.OTLPCredentialID) != "" {
		if _, otlpErr := agentlifecycle.PrepareCollectorOTLPToken(*statePath, newAgentFleetEnrollmentStore(*statePath)); otlpErr != nil {
			fmt.Fprintf(stderr, "warning: could not refresh local Collector OTLP token file immediately (%v)\n", otlpErr)
		}
	}

	if *provisionSupervisor && strings.TrimSpace(result.OpAMPEndpoint) != "" {
		provision := deps.provisionFleetSupervisor
		if provision == nil {
			provision = provisionFleetSupervisor
		}
		if err := provision(*statePath, result.OpAMPEndpoint, strings.TrimSpace(*fleetCAFile)); err != nil {
			fmt.Fprintf(stderr, "provision Fleet OpAMP Supervisor: %v\n", err)
			return 1
		}
		if wizardEnv != "" || len(wizardHostTags) > 0 {
			if _, updErr := newAgentStateStore(*statePath).Update(func(state *agentstate.State) error {
				if wizardEnv != "" {
					state.Supervisor.Environment = wizardEnv
				}
				if len(wizardHostTags) > 0 {
					state.Supervisor.HostTags = wizardHostTags
				}
				return nil
			}); updErr != nil {
				fmt.Fprintf(stderr, "persist wizard environment/host tags: %v\n", updErr)
				return 1
			}
		}
		restartEnrolledService(ctx, *statePath, deps.restartInstalledService, stdout, stderr)
	}

	fmt.Fprintf(stdout, "Fleet enrollment complete: agent_id=%s node_id=%s credential_id=%s\n", result.AgentID, result.NodeID, result.CredentialID)
	if tui.IsInteractiveTTY(stdout) {
		tui.PrintNextSteps(stdout, []string{
			"Verify live health:     agentctl status",
			"Manage local exporters: agentctl dependency list",
		})
	}
	return 0
}

func readFleetInvitationToken(prompt io.Writer) (string, error) {
	if token := strings.TrimSpace(os.Getenv("AR_IMMS_FLEET_INVITATION_TOKEN")); token != "" {
		return token, nil
	}
	if tui.IsInteractiveTTY(prompt) {
		fmt.Fprint(prompt, "Invitation token: ")
	}
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

func runAgentFleetEnrollment(ctx context.Context, statePath, origin, invitationToken, fleetCAFile string, resume, reEnroll bool) (domain.Result, error) {
	client, err := fleethttp.NewClientWithCA(&http.Client{Timeout: fleetEnrollmentRequestTimeout}, fleetCAFile)
	if err != nil {
		return domain.Result{}, fmt.Errorf("configure Fleet TLS trust: %w", err)
	}
	service := application.Service{
		Repository:  newAgentFleetEnrollmentStore(statePath),
		Credentials: credentialstore.New(statePath),
		Client:      client,
	}
	if resume {
		return service.Resume(ctx)
	}
	installationID, err := installationapp.EnsureInstallationIdentity(newAgentIdentityStore(statePath), rand.Reader)
	if err != nil {
		return domain.Result{}, fmt.Errorf("load Agent installation identity: %w", err)
	}
	if reEnroll {
		return service.ReEnroll(ctx, origin, installationID.String(), invitationToken)
	}
	return service.Start(ctx, origin, installationID.String(), invitationToken)
}

func provisionFleetSupervisor(statePath, endpoint, fleetCAFile string) error {
	if err := agentservice.ValidateOpAMPServerURL(endpoint); err != nil {
		return fmt.Errorf("validate Fleet OpAMP endpoint: %w", err)
	}
	store := newAgentStateStore(statePath)
	_, err := store.Update(func(state *agentstate.State) error {
		if !state.Supervisor.Enabled || strings.TrimSpace(state.Supervisor.BinaryPath) == "" {
			return fmt.Errorf("Fleet Supervisor provisioning requires an installed, enabled OpAMP Supervisor")
		}
		state.Supervisor.OpAMPServerURL = endpoint
		state.Supervisor.CredentialSource = opampdomain.CredentialSourceFleet
		state.Supervisor.ServerCAFile = strings.TrimSpace(fleetCAFile)
		return nil
	})
	if err != nil {
		return fmt.Errorf("persist Fleet OpAMP endpoint for explicit Supervisor provisioning: %w", err)
	}
	return nil
}

func startFleetOTLPRotationLoop(ctx context.Context, statePath string) {
	state, err := newAgentStateStore(statePath).Load()
	if err != nil {
		return
	}
	fleetClient, err := fleethttp.NewClientWithCA(&http.Client{Timeout: fleetEnrollmentRequestTimeout}, strings.TrimSpace(state.Supervisor.ServerCAFile))
	if err != nil {
		return
	}
	rotClient, ok := fleetClient.(application.OTLPRotationClient)
	if !ok {
		return
	}
	rotStore, ok := newAgentFleetEnrollmentStore(statePath).(application.OTLPAttemptStore)
	if !ok {
		return
	}
	credStore := credentialstore.New(statePath)
	loop := application.OTLPRotationLoop{
		Repository:  rotStore,
		Credentials: credStore,
		Client:      rotClient,
		OnRotated: func(otlpRef string) error {
			_, err := credStore.ProvisionOTLPToken(otlpRef)
			return err
		},
	}
	loop.Run(ctx)
}

func startFleetDiscoveryLoop(ctx context.Context, statePath string) {
	state, err := newAgentStateStore(statePath).Load()
	if err != nil {
		return
	}
	fleetClient, err := fleethttp.NewClientWithCA(&http.Client{Timeout: fleetEnrollmentRequestTimeout}, strings.TrimSpace(state.Supervisor.ServerCAFile))
	if err != nil {
		return
	}
	discClient, ok := fleetClient.(application.DiscoveryClient)
	if !ok {
		return
	}
	loop := application.DiscoveryLoop{
		Repository:  newAgentFleetEnrollmentStore(statePath),
		Credentials: credentialstore.New(statePath),
		Client:      discClient,
	}
	loop.Run(ctx)
}

type uninstallNotifier interface {
	NotifyUninstall(ctx context.Context, origin domain.Origin, opampToken string, req fleethttp.UninstallNotifyRequest) error
}

func notifyRemoteUninstallBestEffort(ctx context.Context, statePath string, purge bool, stderr io.Writer) {
	state, err := newAgentStateStore(statePath).Load()
	if err != nil {
		return
	}
	attempt, err := newAgentFleetEnrollmentStore(statePath).LoadAttempt()
	if err != nil || attempt.Status != domain.AttemptRegistered || attempt.CredentialRef == "" {
		return
	}
	origin, err := domain.ParseOrigin(attempt.Origin)
	if err != nil {
		return
	}
	token, err := credentialstore.New(statePath).Get(attempt.CredentialRef)
	if err != nil || strings.TrimSpace(token) == "" {
		return
	}
	fleetClient, err := fleethttp.NewClientWithCA(&http.Client{Timeout: 5 * time.Second}, strings.TrimSpace(state.Supervisor.ServerCAFile))
	if err != nil {
		fmt.Fprintf(stderr, "warning: could not initialize Fleet client for uninstall notify: %v\n", err)
		return
	}
	notifier, ok := fleetClient.(uninstallNotifier)
	if !ok {
		return
	}
	agentVersion := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info != nil {
		if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
			agentVersion = v
		}
	}
	notifyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := notifier.NotifyUninstall(notifyCtx, origin, token, fleethttp.UninstallNotifyRequest{
		Reason:       "AGENT_UNINSTALLED",
		AgentVersion: agentVersion,
		Purge:        purge,
	}); err != nil {
		fmt.Fprintf(stderr, "warning: Fleet uninstall notification failed (continuing local uninstall): %v\n", err)
	}
}

func startFleetUpgradeLoop(ctx context.Context, statePath string, gate *agentlifecycle.SupervisorUpgradeGate) {
	loop, err := buildFleetUpgradeLoop(statePath, "", false)
	if err != nil {
		return
	}
	state, _ := newAgentStateStore(statePath).Load()
	healthEndpoint := strings.TrimSpace(state.Collector.HealthEndpoint)
	if gate != nil {
		loop.PreSwapStop = func(stopCtx context.Context) error {
			gate.SetActivating(false)
			return gate.Pause(stopCtx)
		}
		loop.PostSwapStart = func(context.Context) error {
			gate.SetActivating(true)
			gate.Resume()
			return nil
		}
		loop.PostActivateVerify = func(vCtx context.Context, path string) error {
			defer gate.SetActivating(false)
			return agentservice.VerifyActivatedCollector(vCtx, path, healthEndpoint, loop.HTTPClient, gate.ActivationErrors())
		}
	}
	loop.Run(ctx)
}

func restartEnrolledService(
	ctx context.Context,
	statePath string,
	restart func(context.Context, string) (bool, error),
	stdout io.Writer,
	stderr io.Writer,
) {
	if restart == nil {
		return
	}
	state, err := newAgentStateStore(statePath).Load()
	if err != nil || state.Installation == nil {
		return
	}
	serviceName := strings.TrimSpace(state.Installation.ServiceName)
	if serviceName == "" {
		return
	}
	restartCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	restarted, restartErr := restart(restartCtx, serviceName)
	if restartErr != nil {
		fmt.Fprintf(stderr, "warning: could not restart Agent service %q after enrollment (%v); restart it manually to start OpAMP Supervisor\n", serviceName, restartErr)
		return
	}
	if restarted {
		fmt.Fprintf(stdout, "Restarted Agent service (%s) to apply Fleet Supervisor provisioning.\n", serviceName)
	}
}

func resolveDefaultFleetCAFile(statePath string) string {
	var candidates []string
	if state, err := newAgentStateStore(statePath).Load(); err == nil {
		if ca := strings.TrimSpace(state.Supervisor.ServerCAFile); ca != "" {
			candidates = append(candidates, ca)
		}
		if otlpCA := strings.TrimSpace(state.Collector.OTLPCAFile); otlpCA != "" {
			candidates = append(candidates, filepath.Join(filepath.Dir(otlpCA), "fleet-root.crt"))
		}
	}
	if runtime.GOOS == "windows" {
		programData := strings.TrimSpace(os.Getenv("ProgramData"))
		if programData == "" {
			programData = `C:\ProgramData`
		}
		candidates = append(candidates,
			filepath.Join(programData, "ar-imms", "certs", "fleet-root.crt"),
			filepath.Join(programData, "AR-IMMS", "certs", "fleet-root.crt"),
		)
	} else {
		candidates = append(candidates,
			"/etc/ar-imms/certs/fleet-root.crt",
			"/etc/ar-imms/fleet-root.crt",
		)
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func loadEnrollWizardDefaults(statePath, resolvedCAFile string) tui.EnrollWizardDefaults {
	defaults := tui.EnrollWizardDefaults{
		ProvisionSupervisor: true,
		DetectedCAFile:      strings.TrimSpace(resolvedCAFile),
	}
	if attempt, err := newAgentFleetEnrollmentStore(statePath).LoadAttempt(); err == nil {
		defaults.FleetOrigin = strings.TrimSpace(attempt.Origin)
		if attempt.Status == domain.AttemptRegistered && attempt.Result != nil {
			defaults.ReEnroll = true
		}
	}
	if state, err := newAgentStateStore(statePath).Load(); err == nil {
		defaults.Environment = strings.TrimSpace(state.Supervisor.Environment)
		defaults.HostTags = state.Supervisor.HostTags
	}
	return defaults
}
