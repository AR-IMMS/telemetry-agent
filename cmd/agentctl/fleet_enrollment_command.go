package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleethttp "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/delivery/http"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	installationapp "github.com/ar-imms/telemetry-agent/internal/identity/installation/application"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	agentservice "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

const fleetEnrollmentRequestTimeout = 15 * time.Second

type fleetEnrollmentRunFunc func(context.Context, string, string, string, string, bool, bool) (domain.Result, error)
type fleetSupervisorProvisionFunc func(string, string, string) error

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
