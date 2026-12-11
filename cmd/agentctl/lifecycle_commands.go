package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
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
			"usage: agentctl install --opamp-server-url <wss://host/path> [--opamp-credential-source fleet] [--gateway-endpoint <host:port>] [--otlp-ca-file <path>] [--env <name>] [--host-tag key=value]",
		)
		_, _ = fmt.Fprintln(stderr, "remote OpAMP endpoints require --opamp-credential-source=fleet; existing installs preserve their persisted endpoint when omitted")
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
	if strings.TrimSpace(*opampServerURL) != "" {
		if err := agentinstallation.ValidateOpAMPServerURL(*opampServerURL); err != nil {
			return usageError(stderr, flags, err.Error())
		}
	}
	if *opampCredentialSource != "" && *opampCredentialSource != string(opampdomain.CredentialSourceFleet) {
		return usageError(stderr, flags, "--opamp-credential-source must be fleet")
	}
	resolvedOpAMPURL := strings.TrimSpace(*opampServerURL)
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
		CredentialSource: opampdomain.CredentialSource(*opampCredentialSource),
		Environment:      strings.TrimSpace(*envName),
		HostTags:         hostTags,
		HealthEndpoint:   defaultHealthEndpoint,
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
			"usage: agentctl uninstall [--state-path <path>] [--timeout <duration>] [--purge]",
		)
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

	var supervisorStateDir string
	if *purge {
		if st, loadErr := newAgentStateStore(*statePath).Load(); loadErr == nil {
			supervisorStateDir = strings.TrimSpace(st.Supervisor.StateDirectory)
		}
	}

	if err := uninstallAgent(ctx, *statePath, *timeout); err != nil {
		fmt.Fprintf(stderr, "uninstall Agent: %v\n", err)

		return 1
	}

	if *purge {
		if err := purgeAgentStateAndCredentials(*statePath, supervisorStateDir); err != nil {
			fmt.Fprintf(stderr, "purge Agent state and credentials: %v\n", err)

			return 1
		}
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
