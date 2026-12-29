package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	opampsupervisorconfig "github.com/ar-imms/telemetry-agent/internal/runtime/opamp"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

func runStatus(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	return runHealthReport(ctx, args, stdout, stderr, deps, false)
}

func runDoctor(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	return runHealthReport(ctx, args, stdout, stderr, deps, true)
}

func runHealthReport(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
	detailed bool,
) int {
	command := "status"
	if detailed {
		command = "doctor"
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintf(stderr, "Usage: agentctl %s [options]\n\n", command)
		if detailed {
			fmt.Fprintln(stderr, "Deep diagnostics with component evidence and remediation hints.")
		} else {
			fmt.Fprintln(stderr, "Quick Agent, Fleet, Gateway, and Collector health summary.")
		}
		fmt.Fprintln(stderr, "\nOptions:")
		flags.PrintDefaults()
		fmt.Fprintf(stderr, "\nExamples:\n  agentctl %s\n  agentctl %s --watch\n  agentctl %s --json\n", command, command, command)
	}

	endpoint := flags.String(
		"endpoint",
		defaultStatusEndpoint,
		"local Agent status endpoint",
	)
	statePath := flags.String(
		"state-path",
		agentinstallation.DefaultStatePath(),
		"Agent lifecycle state path",
	)
	jsonOutput := flags.Bool(
		"json",
		false,
		"emit machine-readable JSON health and self-diagnostics",
	)
	watchMode := flags.Bool(
		"watch",
		false,
		"continuously refresh status in an interactive TUI",
	)
	flags.BoolVar(watchMode, "w", false, "shorthand for --watch")
	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(
			stderr,
			"usage error: "+command+" does not accept positional arguments",
		)
		flags.Usage()

		return 2
	}
	if strings.TrimSpace(*endpoint) == "" {
		return usageError(
			stderr,
			flags,
			"--endpoint must not be empty",
		)
	}

	fetchStatus := deps.fetchHealthStatus
	if fetchStatus == nil {
		fetchStatus = defaultFetchHealthStatus
	}

	if *watchMode && !*jsonOutput {
		fetch := func(callCtx context.Context) (diagnostics.Report, *agenthealth.Snapshot) {
			snap, snapErr := fetchStatus(callCtx, *endpoint)
			var ptr *agenthealth.Snapshot
			if snapErr == nil {
				ptr = &snap
			}
			return collectSelfDiagnostics(callCtx, *statePath, *endpoint, ptr), ptr
		}
		if tuiErr := tui.WatchStatus(ctx, stdout, 2*time.Second, fetch, detailed); tuiErr != nil {
			fmt.Fprintf(stderr, "watch TUI status: %v\n", tuiErr)
			return 1
		}
		return 0
	}

	snapshot, err := fetchStatus(ctx, *endpoint)
	if *jsonOutput || tui.IsInteractiveTTY(stdout) {
		var livePtr *agenthealth.Snapshot
		if err == nil {
			livePtr = &snapshot
		}
		report := collectSelfDiagnostics(ctx, *statePath, *endpoint, livePtr)
		if *jsonOutput {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if encErr := enc.Encode(struct {
				Health      *agenthealth.Snapshot `json:"health,omitempty"`
				HealthError string                `json:"health_error,omitempty"`
				Diagnostics diagnostics.Report    `json:"diagnostics"`
			}{
				Health:      livePtr,
				HealthError: safeHealthError(err),
				Diagnostics: report,
			}); encErr != nil {
				fmt.Fprintf(stderr, "encode JSON status: %v\n", encErr)
				return 1
			}
			return 0
		}
		if tuiErr := tui.ShowStatus(stdout, report, livePtr, detailed); tuiErr != nil {
			fmt.Fprintf(stderr, "render TUI status: %v\n", tuiErr)
			return 1
		}
		if err != nil {
			return 1
		}
		return 0
	}

	if err != nil {
		fmt.Fprintf(stderr, "agentctl %s: status endpoint is unavailable (%s)\n", command, statusErrorCategory(err))

		return 1
	}

	if detailed {
		writeDoctorSnapshot(stdout, snapshot)
	} else {
		writeStatusSummary(stdout, snapshot)
	}

	return 0
}

func safeHealthError(err error) string {
	if err == nil {
		return ""
	}
	return statusErrorCategory(err)
}

func collectSelfDiagnostics(ctx context.Context, statePath, healthEndpoint string, live *agenthealth.Snapshot) diagnostics.Report {
	cfg := diagnostics.Config{
		CollectorHealthURL:  healthEndpoint,
		CollectorMetricsURL: diagnostics.DefaultCollectorMetricsURL,
		NATSConfigured:      strings.TrimSpace(os.Getenv(operationsURLEnv)) != "",
		SignatureEnforced:   strings.TrimSpace(os.Getenv(operationsSignatureSecretRefEnv)) != "",
	}
	if live != nil && live.EnvironmentEvidence != nil {
		cfg.AgentID = strings.TrimSpace(live.EnvironmentEvidence.AgentID)
	}
	if st, err := newAgentStateStore(statePath).Load(); err == nil {
		cfg.FleetEndpoint = st.Supervisor.OpAMPServerURL
		cfg.CertFile = st.Supervisor.ClientCertFile
		cfg.ServerCAFile = st.Supervisor.ServerCAFile
		cfg.Environment = st.Supervisor.Environment
		cfg.HostTags = st.Supervisor.HostTags
		cfg.SupervisorEnabled = st.Supervisor.Enabled
		cfg.SupervisorBinaryPath = st.Supervisor.BinaryPath
		cfg.SupervisorConfigPath = st.Supervisor.ConfigurationPath
		cfg.GatewayEndpoint = st.Collector.GatewayEndpoint
		cfg.CollectorBinaryPath = st.Collector.BinaryPath
		if derived := opampsupervisorconfig.DeriveCollectorMetricsEndpoint(st.Collector.HealthEndpoint); derived != "" {
			cfg.CollectorMetricsURL = derived
		}
		for name, dep := range st.Dependencies {
			if dep.Enabled {
				cfg.EnabledDependencies = append(cfg.EnabledDependencies, name)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		cfg.StateWarning = fmt.Sprintf("could not read local state (%v)", err)
	}
	if cfg.AgentID == "" {
		if id, err := newAgentSQLiteStore(statePath).LoadInstallationID(); err == nil && id != "" {
			cfg.AgentID = id
		}
	}
	return diagnostics.Run(ctx, cfg)
}

func statusErrorCategory(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return "timeout"
	}
	var dnsError *net.DNSError
	if errors.As(err, &dnsError) {
		return "dns_resolution_failed"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "connection_refused"
	}
	return "request_failed"
}

func isPrunedLegacyComponent(component agenthealth.Component) bool {
	switch component {
	case agenthealth.ComponentCoreConnectivity,
		agenthealth.ComponentInventory,
		agenthealth.ComponentMonitoring:
		return true
	default:
		return false
	}
}

func writeEnvironmentSummary(output io.Writer, snapshot agenthealth.Snapshot) {
	env := snapshot.EnvironmentEvidence
	if env == nil {
		return
	}
	if strings.TrimSpace(env.AgentID) != "" {
		fmt.Fprintf(output, "Agent ID: %s\n", env.AgentID)
	}
	if strings.TrimSpace(env.Hostname) != "" {
		fmt.Fprintf(output, "Host: %s (%s/%s)\n", env.Hostname, env.OS, env.Architecture)
	}
	if strings.TrimSpace(env.CollectorVersion) != "" || strings.TrimSpace(env.SupervisorVersion) != "" {
		fmt.Fprintf(output, "Versions: collector=%s supervisor=%s\n", env.CollectorVersion, env.SupervisorVersion)
	}
}

func writeStatusSummary(output io.Writer, snapshot agenthealth.Snapshot) {
	fmt.Fprintf(output, "Agent health: %s\n", snapshot.Status)
	writeEnvironmentSummary(output, snapshot)
	fmt.Fprintf(output, "Collector state: %s\n", snapshot.CollectorState)
	if snapshot.DesiredGeneration > 0 || snapshot.ActivatedGeneration > 0 || snapshot.AppliedGeneration > 0 {
		fmt.Fprintf(output, "Configuration generations: desired=%d activated=%d applied=%d\n", snapshot.DesiredGeneration, snapshot.ActivatedGeneration, snapshot.AppliedGeneration)
	}
	if snapshot.PendingTeardowns > 0 {
		fmt.Fprintf(output, "Pending dependency teardowns: %d\n", snapshot.PendingTeardowns)
	}
	writeSummaryComponent(output, snapshot.Assessment, agenthealth.ComponentAgentRuntime)
	writeSummaryComponent(output, snapshot.Assessment, agenthealth.ComponentSupervisor)
	writeSummaryComponent(output, snapshot.Assessment, agenthealth.ComponentCollector)
	writeSummaryComponent(output, snapshot.Assessment, agenthealth.ComponentTelemetryDelivery)
	if snapshot.LastError != "" {
		fmt.Fprintf(output, "Last error: %s\n", snapshot.LastError)
	}
	for _, failure := range snapshot.CollectorFailures {
		fmt.Fprintf(output, "Collector endpoint failure: receiver=%s endpoint=%s code=%s\n", failure.Receiver, failure.Endpoint, failure.Code)
	}
}

func writeSummaryComponent(output io.Writer, assessment agenthealth.Assessment, component agenthealth.Component) {
	for _, evidence := range assessment.Components {
		if evidence.Component != component {
			continue
		}
		fmt.Fprintf(output, "%s: %s (freshness=%s)\n", component, evidence.State, evidence.Freshness)
		return
	}
	fmt.Fprintf(output, "%s: %s (freshness=%s)\n", component, agenthealth.EvidenceUnknown, agenthealth.FreshnessUnknown)
}

func writeDoctorSnapshot(output io.Writer, snapshot agenthealth.Snapshot) {
	assessmentState := snapshot.Assessment.State
	if assessmentState == "" {
		assessmentState = agenthealth.EvidenceUnknown
	}
	fmt.Fprintf(output, "Agent health: %s\n", snapshot.Status)
	writeEnvironmentSummary(output, snapshot)
	fmt.Fprintf(output, "Evidence assessment: %s\n", assessmentState)
	if snapshot.Assessment.GeneratedAt.IsZero() {
		fmt.Fprintln(output, "Assessment generated: unknown")
	} else {
		fmt.Fprintf(output, "Assessment generated: %s\n", snapshot.Assessment.GeneratedAt.UTC().Format(time.RFC3339Nano))
	}
	fmt.Fprintf(output, "Collector runtime state: %s\n", snapshot.CollectorState)
	if snapshot.DesiredGeneration > 0 || snapshot.ActivatedGeneration > 0 || snapshot.AppliedGeneration > 0 {
		fmt.Fprintf(output, "Configuration generations: desired=%d activated=%d applied=%d\n", snapshot.DesiredGeneration, snapshot.ActivatedGeneration, snapshot.AppliedGeneration)
	}
	if snapshot.PendingTeardowns > 0 {
		fmt.Fprintf(output, "Pending dependency teardowns: %d\n", snapshot.PendingTeardowns)
	}
	fmt.Fprintln(output, "Component evidence:")
	for _, evidence := range snapshot.Assessment.Components {
		if isPrunedLegacyComponent(evidence.Component) {
			continue
		}
		fmt.Fprintf(output, "  %s: state=%s freshness=%s completeness=%s", evidence.Component, evidence.State, evidence.Freshness, evidence.Completeness)
		if evidence.ObservedAt != nil {
			fmt.Fprintf(output, " observed_at=%s", evidence.ObservedAt.UTC().Format(time.RFC3339Nano))
		}
		if evidence.ValidUntil != nil {
			fmt.Fprintf(output, " valid_until=%s", evidence.ValidUntil.UTC().Format(time.RFC3339Nano))
		}
		if evidence.ReasonCode != "" {
			fmt.Fprintf(output, " reason=%s", evidence.ReasonCode)
		}
		fmt.Fprintln(output)
	}
	if snapshot.LastError != "" {
		fmt.Fprintf(output, "Last error: %s\n", snapshot.LastError)
	}
	for _, failure := range snapshot.CollectorFailures {
		fmt.Fprintf(output, "Collector endpoint failure: receiver=%s endpoint=%s code=%s observed_at=%s\n", failure.Receiver, failure.Endpoint, failure.Code, failure.ObservedAt)
	}
}
