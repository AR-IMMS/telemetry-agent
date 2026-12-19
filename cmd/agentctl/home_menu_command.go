package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

func runHomeMenu(
	ctx context.Context,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	statePath := agentinstallation.DefaultStatePath()
	fetchStatus := deps.fetchHealthStatus
	if fetchStatus == nil {
		fetchStatus = defaultFetchHealthStatus
	}
	reader := bufio.NewReader(stdin)

	for {
		summary := collectHomeSummary(ctx, statePath, fetchStatus)
		action, err := tui.RunHomeMenu(stdin, stdout, summary)
		if err != nil {
			fmt.Fprintf(stderr, "home menu: %v\n", err)
			return 1
		}
		switch action {
		case tui.HomeActionNone, tui.HomeActionExit:
			return 0
		case tui.HomeActionStatusWatch:
			_ = runStatus(ctx, []string{"--watch"}, stdout, stderr, deps)
		case tui.HomeActionEnroll:
			_ = runEnrollment(ctx, nil, stdout, stderr, deps)
			pauseBeforeMenu(reader, stdout)
		case tui.HomeActionInstall:
			_ = runInstall(ctx, nil, stdout, stderr, deps)
			pauseBeforeMenu(reader, stdout)
		case tui.HomeActionDependencies:
			_ = runDependency(ctx, []string{"status"}, stdout, stderr, deps)
			pauseBeforeMenu(reader, stdout)
		case tui.HomeActionDoctor:
			_ = runDoctor(ctx, nil, stdout, stderr, deps)
			pauseBeforeMenu(reader, stdout)
		case tui.HomeActionLogs:
			_ = runLogs(ctx, []string{"--lines", "50"}, stdout, stderr)
			pauseBeforeMenu(reader, stdout)
		case tui.HomeActionUninstall:
			fmt.Fprint(stdout, "\nType 'yes' to confirm uninstalling AR-IMMS Telemetry Agent: ")
			line, _ := reader.ReadString('\n')
			if strings.EqualFold(strings.TrimSpace(line), "yes") {
				_ = runUninstall(ctx, []string{"--yes"}, stdout, stderr, deps)
			} else {
				fmt.Fprintln(stdout, "Uninstall cancelled.")
			}
			pauseBeforeMenu(reader, stdout)
		}
	}
}

func collectHomeSummary(
	ctx context.Context,
	statePath string,
	fetchStatus func(context.Context, string) (agenthealth.Snapshot, error),
) tui.HomeSummary {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var livePtr *agenthealth.Snapshot
	if snap, err := fetchStatus(probeCtx, defaultStatusEndpoint); err == nil {
		livePtr = &snap
	}
	report := collectSelfDiagnostics(probeCtx, statePath, defaultStatusEndpoint, livePtr)
	version := "v0.2"
	if livePtr != nil && livePtr.EnvironmentEvidence != nil && strings.TrimSpace(livePtr.EnvironmentEvidence.AgentVersion) != "" {
		v := strings.TrimSpace(livePtr.EnvironmentEvidence.AgentVersion)
		if len(v) > 24 {
			v = v[:24]
		}
		version = v
	}
	return tui.HomeSummary{
		Version:         version,
		AgentID:         report.AgentID,
		FleetReachable:  report.Fleet.Reachable,
		FleetConfigured: strings.TrimSpace(report.Fleet.Endpoint) != "",
		TelemetryState:  report.Telemetry.State,
		TelemetryDetail: report.Telemetry.Detail,
	}
}

func pauseBeforeMenu(reader *bufio.Reader, stdout io.Writer) {
	fmt.Fprint(stdout, "\nPress Enter to return to Command Center...")
	_, _ = reader.ReadString('\n')
}
