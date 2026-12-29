package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
	"io"
	"os"
	"strings"
)

func runInstall(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	flags := flag.NewFlagSet("install", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl install [options]   [Requires Administrator / root]")
		fmt.Fprintln(stderr, "\nInstall binaries, register the OS service, and add agentctl to system PATH.")
		fmt.Fprintln(stderr, "Run without --opamp-server-url on an interactive terminal to launch the guided wizard.")
		fmt.Fprintln(stderr, "\nOptions:")
		flags.PrintDefaults()
		fmt.Fprintln(stderr, "\nExamples:")
		fmt.Fprintln(stderr, "  agentctl install  # interactive guided wizard")
		fmt.Fprintln(stderr, "  agentctl install --opamp-server-url wss://fleet.example.com:28082/v1/opamp --gateway-endpoint gateway.example.com:4318 --env prod")
	}

	gatewayEndpoint := flags.String(
		"gateway-endpoint",
		defaultGatewayEndpoint,
		"runtime OpenTelemetry Gateway endpoint",
	)
	otlpCAFile := flags.String(
		"otlp-ca-file",
		"",
		"PEM CA file for OTLP Ingress TLS verification",
	)
	opampServerURL := flags.String("opamp-server-url", "", "Fleet OpAMP server endpoint; required for new installs")
	opampCredentialSource := flags.String("opamp-credential-source", "", "credential issuer for a remote Supervisor endpoint: fleet")
	envName := flags.String("env", strings.TrimSpace(os.Getenv("AR_IMMS_ENV")), "deployment environment name for Fleet policy matching")
	artifactBaseURL := flags.String("artifact-base-url", strings.TrimSpace(os.Getenv("AR_IMMS_ARTIFACT_BASE_URL")), "optional HTTPS mirror base URL for Collector and Supervisor artifacts")
	var hostTagFlags stringSliceFlag
	flags.Var(&hostTagFlags, "host-tag", "host tag key=value for Fleet policy matching (repeatable)")

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(
			stderr,
			flags,
			"install does not accept positional arguments",
		)
	}
	hostTags, err := parseHostTags(hostTagFlags)
	if err != nil {
		return usageError(stderr, flags, err.Error())
	}
	if strings.TrimSpace(*gatewayEndpoint) == "" {
		return usageError(
			stderr,
			flags,
			"--gateway-endpoint must not be empty",
		)
	}
	resolvedOpAMPURL := strings.TrimSpace(*opampServerURL)
	if resolvedOpAMPURL == "" && *opampCredentialSource == "" && tui.IsInteractiveTTY(stdout) {
		wizardResult, wizardErr := tui.RunInstallWizard(os.Stdin, stdout, *gatewayEndpoint)
		if wizardErr != nil {
			fmt.Fprintf(stderr, "Agent installation cancelled: %v\n", wizardErr)
			return 1
		}
		resolvedOpAMPURL = wizardResult.OpAMPServerURL
		if wizardResult.GatewayEndpoint != "" {
			*gatewayEndpoint = wizardResult.GatewayEndpoint
		}
		if strings.TrimSpace(*otlpCAFile) == "" && wizardResult.OTLPCAFile != "" {
			*otlpCAFile = wizardResult.OTLPCAFile
		}
		if strings.TrimSpace(*envName) == "" && wizardResult.Environment != "" {
			*envName = wizardResult.Environment
		}
		if len(hostTags) == 0 && len(wizardResult.HostTags) > 0 {
			hostTags = wizardResult.HostTags
		}
	}
	if resolvedOpAMPURL != "" {
		if err := agentinstallation.ValidateOpAMPServerURL(resolvedOpAMPURL); err != nil {
			return usageError(stderr, flags, err.Error())
		}
	}
	if *opampCredentialSource != "" && *opampCredentialSource != string(opampdomain.CredentialSourceFleet) {
		return usageError(stderr, flags, "--opamp-credential-source must be fleet")
	}
	if *opampCredentialSource == string(opampdomain.CredentialSourceFleet) && resolvedOpAMPURL == "" {
		if attempt, loadErr := newAgentFleetEnrollmentStore(agentinstallation.DefaultStatePath()).LoadAttempt(); loadErr == nil && attempt.Result != nil {
			resolvedOpAMPURL = strings.TrimSpace(attempt.Result.OpAMPEndpoint)
		}
		if resolvedOpAMPURL == "" {
			return usageError(stderr, flags, "--opamp-credential-source requires --opamp-server-url (or prior agentctl enroll)")
		}
		if err := agentinstallation.ValidateOpAMPServerURL(resolvedOpAMPURL); err != nil {
			return usageError(stderr, flags, err.Error())
		}
	}
	resolvedCredentialSource := opampdomain.CredentialSource(*opampCredentialSource)
	if resolvedOpAMPURL != "" && resolvedCredentialSource == "" {
		resolvedCredentialSource = opampdomain.CredentialSourceFleet
	}

	collectPlatform := deps.collectPlatform
	if collectPlatform == nil {
		collectPlatform = identity.CollectPlatformInfo
	}

	platform, err := collectPlatform()
	if err != nil {
		fmt.Fprintf(stderr, "collect platform information: %v\n", err)

		return 1
	}

	currentExecutable := deps.currentExecutable
	if currentExecutable == nil {
		currentExecutable = os.Executable
	}

	sourceBinaryPath, err := currentExecutable()
	if err != nil {
		fmt.Fprintf(stderr, "resolve current Agent executable: %v\n", err)

		return 1
	}

	installAgent := deps.installAgent
	if installAgent == nil {
		if !tui.IsElevated() {
			tui.PrintErrorWithHint(stderr, "install Agent", fmt.Errorf("Administrator / root privileges are required"), tui.ElevationHint())
			return 1
		}
		tui.PrintStep(stdout, 1, 2, "Installing Agent binaries, Collector, Supervisor, OS service, and PATH...")
		installAgent = agentinstallation.NewInstaller(
			deps.downloader,
			newAgentStateStore,
		).Install
	}

	result, err := installAgent(ctx, agentinstallation.Options{
		Platform:         platform,
		SourceBinaryPath: sourceBinaryPath,
		GatewayEndpoint:  *gatewayEndpoint,
		OTLPCAFile:       strings.TrimSpace(*otlpCAFile),
		OpAMPServerURL:   resolvedOpAMPURL,
		CredentialSource: resolvedCredentialSource,
		Environment:      strings.TrimSpace(*envName),
		HostTags:         hostTags,
		ArtifactBaseURL:  strings.TrimSpace(*artifactBaseURL),
		HealthEndpoint:   defaultHealthEndpoint,
	})
	if err != nil {
		tui.PrintErrorWithHint(stderr, "install Agent", err, "")

		return 1
	}

	if deps.installAgent == nil {
		tui.PrintStep(stdout, 2, 2, "Agent service registered and added to system PATH.")
	}
	fmt.Fprintf(
		stdout,
		"Agent installation complete: %s\n",
		result.ServiceName,
	)
	fmt.Fprintf(stdout, "Agent state path: %s\n", result.StatePath)
	if tui.IsInteractiveTTY(stdout) {
		tui.PrintNextSteps(stdout, []string{
			"Open a new terminal so 'agentctl' is on PATH",
			"Enroll this node:   agentctl enroll",
			"Verify live health: agentctl status",
		})
	}

	return 0
}

func runUninstall(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	flags := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl uninstall [options]   [Requires Administrator / root]")
		fmt.Fprintln(stderr, "\nStop and remove the Agent service, binaries, and PATH entry.")
		fmt.Fprintln(stderr, "Without --purge, state.db and credentials are preserved. With --purge, all local data is permanently deleted.")
		fmt.Fprintln(stderr, "\nOptions:")
		flags.PrintDefaults()
		fmt.Fprintln(stderr, "\nExamples:")
		fmt.Fprintln(stderr, "  agentctl uninstall")
		fmt.Fprintln(stderr, "  agentctl uninstall --purge --yes")
	}

	statePath := flags.String(
		"state-path",
		agentinstallation.DefaultStatePath(),
		"Agent lifecycle state path",
	)
	timeout := flags.Duration(
		"timeout",
		defaultUninstallTimeout,
		"maximum time to wait for safe dependency teardown",
	)
	purge := flags.Bool(
		"purge",
		false,
		"remove persisted state database, mTLS certificates, and credentials",
	)
	assumeYes := flags.Bool(
		"yes",
		false,
		"skip interactive confirmation prompt",
	)
	flags.BoolVar(assumeYes, "y", false, "shorthand for --yes")
	skipRemoteNotify := flags.Bool(
		"skip-remote-notify",
		false,
		"skip best-effort Fleet Manager uninstall notification",
	)

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(
			stderr,
			flags,
			"uninstall does not accept positional arguments",
		)
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(
			stderr,
			flags,
			"--state-path must not be empty",
		)
	}
	if *timeout <= 0 {
		return usageError(
			stderr,
			flags,
			"--timeout must be greater than zero",
		)
	}

	uninstallAgent := deps.uninstallAgent
	if uninstallAgent == nil {
		fmt.Fprintln(stderr, "Agent uninstaller is not configured")

		return 1
	}

	if !*assumeYes && tui.IsInteractiveTTY(stdout) {
		title := "Uninstall AR-IMMS Telemetry Agent"
		impacts := []string{
			"Stops and removes OS service 'ar-imms-telemetry-agent'",
			"Removes installed agentctl, Collector, and Supervisor binaries",
			"Removes agentctl from system PATH",
		}
		requireWord := ""
		if *purge {
			title = "PURGE AR-IMMS Telemetry Agent (Permanent Data Deletion)"
			impacts = append(impacts, fmt.Sprintf("PERMANENTLY DELETES state.db, enrollment credentials, and certificates under %s", *statePath))
			requireWord = "yes"
		} else {
			impacts = append(impacts, fmt.Sprintf("Preserves state.db and credentials at %s (pass --purge to wipe them)", *statePath))
		}
		confirmed, confirmErr := tui.ConfirmAction(os.Stdin, stdout, title, impacts, requireWord)
		if confirmErr != nil || !confirmed {
			fmt.Fprintln(stdout, "Uninstall cancelled.")
			return 0
		}
	}

	waitIfTrampolineChild()
	defer cleanupIfTrampolineChild(deps.currentExecutable)

	handedOff, handoffErr := maybeHandoffSelfUninstall(
		*statePath,
		*timeout,
		*purge,
		*skipRemoteNotify,
		deps.currentExecutable,
		stdout,
		stderr,
		nil,
	)
	if handoffErr != nil {
		tui.PrintErrorWithHint(stderr, "uninstall Agent", handoffErr, "")
		return 1
	}
	if handedOff {
		fmt.Fprintln(stdout, "Continuing uninstall in background temporary uninstaller...")
		return 0
	}

	var supervisorStateDir string
	if *purge {
		if st, loadErr := newAgentStateStore(*statePath).Load(); loadErr == nil {
			supervisorStateDir = strings.TrimSpace(st.Supervisor.StateDirectory)
		}
	}

	var preparedNotify *preparedRemoteUninstall
	if !*skipRemoteNotify {
		prepare := deps.prepareUninstallNotifier
		if prepare == nil {
			prepare = prepareRemoteUninstallNotifier
		}
		preparedNotify = prepare(*statePath, stderr)
	}

	if err := uninstallAgent(ctx, *statePath, *timeout); err != nil {
		tui.PrintErrorWithHint(stderr, "uninstall Agent", err, "")

		return 1
	}

	var purgeErr error
	if *purge {
		purgeErr = purgeAgentStateAndCredentials(*statePath, supervisorStateDir)
	}

	if preparedNotify != nil {
		preparedNotify.Notify(ctx, *purge && purgeErr == nil, stderr)
	}

	if purgeErr != nil {
		fmt.Fprintf(stderr, "purge Agent state and credentials: %v\n", purgeErr)

		return 1
	}
	if *purge {
		fmt.Fprintln(stdout, "Agent uninstall and purge complete")
		return 0
	}

	fmt.Fprintln(stdout, "Agent uninstall complete")

	return 0
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string {
	return strings.Join(*s, ",")
}

func (s *stringSliceFlag) Set(value string) error {
	if len(*s) > 0 && value == s.String() {
		return nil
	}
	*s = append(*s, value)
	return nil
}

func parseHostTags(entries []string) (map[string]string, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	tags := make(map[string]string, len(entries))
	for _, entry := range entries {
		k, v, ok := strings.Cut(entry, "=")
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return nil, fmt.Errorf("--host-tag %q must be in key=value format", entry)
		}
		tags[k] = v
	}
	return tags, nil
}
