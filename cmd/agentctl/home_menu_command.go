package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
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

	statusFetcher := func(callCtx context.Context) (diagnostics.Report, *agenthealth.Snapshot) {
		var livePtr *agenthealth.Snapshot
		if snap, err := fetchStatus(callCtx, defaultStatusEndpoint); err == nil {
			livePtr = &snap
		}
		return collectSelfDiagnostics(callCtx, statePath, defaultStatusEndpoint, livePtr), livePtr
	}

	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	initialReport, initialLive := statusFetcher(probeCtx)
	cancel()
	initialSummary := tui.SummaryFromReport(initialReport, initialLive)

	cb := tui.CommandCenterCallbacks{
		FetchStatus: statusFetcher,
		LoadEnrollDefaults: func() tui.EnrollWizardDefaults {
			return loadEnrollWizardDefaults(statePath, resolveDefaultFleetCAFile(statePath))
		},
		DefaultGateway: defaultGatewayEndpoint,
		ExecuteEnroll: func(callCtx context.Context, res tui.EnrollPromptResult) (string, error) {
			return executeCommandCenterEnroll(callCtx, statePath, res, deps)
		},
		ExecuteInstall: func(callCtx context.Context, res tui.InstallPromptResult) (string, error) {
			return executeCommandCenterInstall(callCtx, res, deps)
		},
		FetchExporters: func(callCtx context.Context) (string, error) {
			var out bytes.Buffer
			code := runDependency(callCtx, []string{"status"}, &out, &out, deps)
			return out.String(), commandExitError("dependency status", code)
		},
		FetchLogs: func(callCtx context.Context) (string, error) {
			var out bytes.Buffer
			code := runLogs(callCtx, []string{"--lines", "50"}, &out, &out)
			return out.String(), commandExitError("logs", code)
		},
		ExecuteUninstall: func(callCtx context.Context) (string, error) {
			var out bytes.Buffer
			code := runUninstall(callCtx, []string{"--yes"}, &out, &out, deps)
			return out.String(), commandExitError("uninstall", code)
		},
	}

	if err := tui.RunCommandCenter(ctx, stdin, stdout, initialSummary, cb); err != nil {
		fmt.Fprintf(stderr, "command center: %v\n", err)
		return 1
	}
	return 0
}

func executeCommandCenterEnroll(
	ctx context.Context,
	statePath string,
	res tui.EnrollPromptResult,
	deps dependencies,
) (string, error) {
	args := []string{
		"--fleet-origin", res.FleetOrigin,
		"--state-path", statePath,
	}
	if res.ReEnroll {
		args = append(args, "--re-enroll")
	}
	if res.ProvisionSupervisor {
		args = append(args, "--provision-supervisor")
	}
	if strings.TrimSpace(res.Environment) != "" || len(res.HostTags) > 0 {
		_, _ = newAgentStateStore(statePath).Update(func(state *agentstate.State) error {
			if strings.TrimSpace(res.Environment) != "" {
				state.Supervisor.Environment = strings.TrimSpace(res.Environment)
			}
			if len(res.HostTags) > 0 {
				state.Supervisor.HostTags = res.HostTags
			}
			return nil
		})
	}
	localDeps := deps
	token := res.InvitationToken
	localDeps.readFleetInvitationToken = func(io.Writer) (string, error) {
		return token, nil
	}
	var out bytes.Buffer
	code := runEnrollment(ctx, args, &out, &out, localDeps)
	return out.String(), commandExitError("enroll", code)
}

func executeCommandCenterInstall(
	ctx context.Context,
	res tui.InstallPromptResult,
	deps dependencies,
) (string, error) {
	args := []string{
		"--opamp-server-url", res.OpAMPServerURL,
		"--opamp-credential-source", "fleet",
	}
	if strings.TrimSpace(res.GatewayEndpoint) != "" {
		args = append(args, "--gateway-endpoint", strings.TrimSpace(res.GatewayEndpoint))
	}
	if strings.TrimSpace(res.OTLPCAFile) != "" {
		args = append(args, "--otlp-ca-file", strings.TrimSpace(res.OTLPCAFile))
	}
	if strings.TrimSpace(res.Environment) != "" {
		args = append(args, "--env", strings.TrimSpace(res.Environment))
	}
	if len(res.HostTags) > 0 {
		keys := make([]string, 0, len(res.HostTags))
		for k := range res.HostTags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--host-tag", fmt.Sprintf("%s=%s", k, res.HostTags[k]))
		}
	}
	var out bytes.Buffer
	code := runInstall(ctx, args, &out, &out, deps)
	return out.String(), commandExitError("install", code)
}

func commandExitError(name string, code int) error {
	if code == 0 {
		return nil
	}
	return fmt.Errorf("%s exited with code %d", name, code)
}
