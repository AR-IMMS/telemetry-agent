package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	fleethttp "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/delivery/http"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

type uninstallNotifier interface {
	NotifyUninstall(ctx context.Context, origin domain.Origin, opampToken string, req fleethttp.UninstallNotifyRequest) error
}

type preparedRemoteUninstall struct {
	notifier     uninstallNotifier
	origin       domain.Origin
	token        string
	agentVersion string
}

// prepareRemoteUninstallNotifier loads the registered enrollment origin, bearer
// credential, and CA-configured Fleet HTTP client into memory while local state
// files still exist so Notify can safely run after local uninstall and purge.
func prepareRemoteUninstallNotifier(statePath string, stderr io.Writer) *preparedRemoteUninstall {
	state, err := newAgentStateStore(statePath).Load()
	if err != nil {
		return nil
	}
	attempt, err := newAgentFleetEnrollmentStore(statePath).LoadAttempt()
	if err != nil || attempt.Status != domain.AttemptRegistered || attempt.CredentialRef == "" {
		return nil
	}
	origin, err := domain.ParseOrigin(attempt.Origin)
	if err != nil {
		return nil
	}
	token, err := credentialstore.New(statePath).Get(attempt.CredentialRef)
	if err != nil || strings.TrimSpace(token) == "" {
		return nil
	}
	fleetClient, err := fleethttp.NewClientWithCA(&http.Client{Timeout: 5 * time.Second}, strings.TrimSpace(state.Supervisor.ServerCAFile))
	if err != nil {
		fmt.Fprintf(stderr, "warning: could not initialize Fleet client for uninstall notify: %v\n", err)
		return nil
	}
	notifier, ok := fleetClient.(uninstallNotifier)
	if !ok {
		return nil
	}
	agentVersion := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info != nil {
		if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
			agentVersion = v
		}
	}
	return &preparedRemoteUninstall{
		notifier:     notifier,
		origin:       origin,
		token:        token,
		agentVersion: agentVersion,
	}
}

func (p *preparedRemoteUninstall) Notify(ctx context.Context, purge bool, stderr io.Writer) {
	if p == nil || p.notifier == nil {
		return
	}
	notifyCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := p.notifier.NotifyUninstall(notifyCtx, p.origin, p.token, fleethttp.UninstallNotifyRequest{
		Reason:       "AGENT_UNINSTALLED",
		AgentVersion: p.agentVersion,
		Purge:        purge,
	}); err != nil {
		fmt.Fprintf(stderr, "warning: Fleet uninstall notification failed (continuing local uninstall): %v\n", err)
	}
}

func notifyRemoteUninstallBestEffort(ctx context.Context, statePath string, purge bool, stderr io.Writer) {
	if prepared := prepareRemoteUninstallNotifier(statePath, stderr); prepared != nil {
		prepared.Notify(ctx, purge, stderr)
	}
}
