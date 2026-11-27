package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	config "github.com/ar-imms/telemetry-agent/internal/runtime/collector/configuration"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
	agentservice "github.com/ar-imms/telemetry-agent/internal/runtime/service"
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
		fmt.Fprintln(
			stderr,
			"usage: agentctl install --config-root <path> [--gateway-endpoint <host:port>] [--otlp-ca-file <path>] [--opamp-server-url <wss://host/path> --opamp-credential-source <core|fleet>] [--disable-opamp-supervisor] [--validation-endpoint <host:port>] [--timeout <duration>]",
		)
		_, _ = fmt.Fprintln(stderr, "remote OpAMP endpoints require an explicit --opamp-credential-source; existing installs preserve their persisted owner when the endpoint is omitted")
	}

	configRoot := flags.String(
		"config-root",
		"",
		"root directory containing configuration fragments",
	)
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
	opampServerURL := flags.String("opamp-server-url", "", "Supervisor endpoint; required for new installs unless legacy runtime is explicitly selected")
	opampCredentialSource := flags.String("opamp-credential-source", "", "credential issuer for a remote Supervisor endpoint: core or fleet")
	disableSupervisor := flags.Bool("disable-opamp-supervisor", false, "explicitly select the legacy Agent Collector runtime for a new install or rollback")
	validationEndpoint := flags.String(
		"validation-endpoint",
		defaultValidationEndpoint,
		"endpoint supplied only to Collector validation",
	)
	validationTimeout := flags.Duration(
		"timeout",
		defaultValidationTimeout,
		"Collector validation timeout",
	)

	if err := parseCompatibilityFlags(flags, args); err != nil {
		flags.Usage()

		return 2
	}
	if flags.NArg() != 0 {
		return usageError(
			stderr,
			flags,
			"install does not accept positional arguments",
		)
	}
	if strings.TrimSpace(*configRoot) == "" {
		return usageError(stderr, flags, "--config-root is required")
	}
	if strings.TrimSpace(*gatewayEndpoint) == "" {
		return usageError(
			stderr,
			flags,
			"--gateway-endpoint must not be empty",
		)
	}
	if strings.TrimSpace(*validationEndpoint) == "" {
		return usageError(
			stderr,
			flags,
			"--validation-endpoint must not be empty",
		)
	}
	if strings.TrimSpace(*opampServerURL) != "" {
		if err := agentinstallation.ValidateOpAMPServerURL(*opampServerURL); err != nil {
			return usageError(stderr, flags, err.Error())
		}
	}
	if *opampCredentialSource != "" && *opampCredentialSource != string(opampdomain.CredentialSourceCore) && *opampCredentialSource != string(opampdomain.CredentialSourceFleet) {
		return usageError(stderr, flags, "--opamp-credential-source must be core or fleet")
	}
	if *opampCredentialSource != "" && strings.TrimSpace(*opampServerURL) == "" {
		return usageError(stderr, flags, "--opamp-credential-source requires --opamp-server-url")
	}
	if *disableSupervisor && strings.TrimSpace(*opampServerURL) != "" {
		return usageError(stderr, flags, "--disable-opamp-supervisor cannot be combined with --opamp-server-url")
	}
	if *validationTimeout <= 0 {
		return usageError(
			stderr,
			flags,
			"--timeout must be greater than zero",
		)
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

	layoutFor := deps.agentInstallationLayout
	if layoutFor == nil {
		layoutFor = agentinstallation.DefaultLayout
	}

	layout, err := layoutFor(platform)
	if err != nil {
		fmt.Fprintf(stderr, "resolve Agent installation layout: %v\n", err)

		return 1
	}

	stateStore := newAgentStateStore(layout.StatePath)
	state, err := stateStore.Load()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "load Agent state: %v\n", err)

			return 1
		}

		state = agentstate.State{
			Dependencies: make(map[string]dependencydomain.DependencyState),
		}
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		fmt.Fprintf(stderr, "build dependency catalog: %v\n", err)

		return 1
	}

	receiverLayer, err := dependencyMetricsReceiverLayer(
		catalog,
		platform.OS,
		state,
	)
	if err != nil {
		fmt.Fprintf(
			stderr,
			"configure managed dependency receivers: %v\n",
			err,
		)

		return 1
	}

	layers, err := configurationLayers(*configRoot, platform.OS)
	if err != nil {
		fmt.Fprintln(stderr, err)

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
		installAgent = agentinstallation.NewInstaller(
			deps.downloader,
			deps.runner,
			newAgentStateStore,
		).Install
	}

	result, err := installAgent(ctx, agentinstallation.Options{
		Platform:          platform,
		SourceBinaryPath:  sourceBinaryPath,
		ConfigRoot:        *configRoot,
		GatewayEndpoint:   *gatewayEndpoint,
		OTLPCAFile:        strings.TrimSpace(*otlpCAFile),
		OpAMPServerURL:    *opampServerURL,
		CredentialSource:  opampdomain.CredentialSource(*opampCredentialSource),
		DisableSupervisor: *disableSupervisor,
		HealthEndpoint:    defaultHealthEndpoint,
		ConfigInput: config.RenderInput{
			Platform: platform,
			Layers:   layers,
			InlineLayers: []config.InlineLayer{
				receiverLayer,
			},
		},
		ValidationEnvironment: []string{
			"OTEL_GATEWAY_ENDPOINT=" + *validationEndpoint,
		},
		ValidationTimeout: *validationTimeout,
	})
	if err != nil {
		fmt.Fprintf(stderr, "install Agent: %v\n", err)

		return 1
	}

	fmt.Fprintf(
		stdout,
		"Agent installation complete: %s\n",
		result.ServiceName,
	)
	fmt.Fprintf(stdout, "Agent state path: %s\n", result.StatePath)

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
		fmt.Fprintln(
			stderr,
			"usage: agentctl uninstall [--state-path <path>] [--timeout <duration>]",
		)
	}

	statePath := flags.String(
		"state-path",
		agentservice.DefaultStatePath(),
		"Agent lifecycle state path",
	)
	timeout := flags.Duration(
		"timeout",
		defaultUninstallTimeout,
		"maximum time to wait for safe dependency teardown",
	)

	if err := parseCompatibilityFlags(flags, args); err != nil {
		flags.Usage()

		return 2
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

	if err := uninstallAgent(ctx, *statePath, *timeout); err != nil {
		fmt.Fprintf(stderr, "uninstall Agent: %v\n", err)

		return 1
	}

	fmt.Fprintln(stdout, "Agent uninstall complete")

	return 0
}
