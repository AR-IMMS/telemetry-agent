package main

import (
	"context"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"fmt"
	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	fleethttp "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/delivery/http"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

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
