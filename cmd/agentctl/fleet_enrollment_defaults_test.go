package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	collectordomain "github.com/ar-imms/telemetry-agent/internal/runtime/collector/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

func TestResolveDefaultFleetCAFilePrefersStateThenSibling(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")

	serverCA := filepath.Join(dir, "custom-fleet-root.crt")
	if err := os.WriteFile(serverCA, []byte("cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := newAgentStateStore(statePath).Update(func(state *agentstate.State) error {
		state.Supervisor = opampdomain.SupervisorContext{ServerCAFile: serverCA}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultFleetCAFile(statePath); got != serverCA {
		t.Fatalf("resolveDefaultFleetCAFile() = %q, want %q", got, serverCA)
	}

	// Fallback to sibling fleet-root.crt beside OTLPCAFile when ServerCAFile is absent.
	certsDir := filepath.Join(dir, "certs")
	if err := os.MkdirAll(certsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ingressCA := filepath.Join(certsDir, "ingress-root.crt")
	siblingFleetCA := filepath.Join(certsDir, "fleet-root.crt")
	if err := os.WriteFile(ingressCA, []byte("ingress"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(siblingFleetCA, []byte("fleet"), 0o600); err != nil {
		t.Fatal(err)
	}
	statePath2 := filepath.Join(dir, "state2.db")
	if _, err := newAgentStateStore(statePath2).Update(func(state *agentstate.State) error {
		state.Collector = collectordomain.CollectorContext{OTLPCAFile: ingressCA}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := resolveDefaultFleetCAFile(statePath2); got != siblingFleetCA {
		t.Fatalf("resolveDefaultFleetCAFile() sibling = %q, want %q", got, siblingFleetCA)
	}
}

func TestLoadEnrollWizardDefaultsFromStateAndPriorAttempt(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "state.db")

	fresh := loadEnrollWizardDefaults(statePath, "")
	if fresh.ReEnroll || !fresh.ProvisionSupervisor || fresh.FleetOrigin != "" {
		t.Fatalf("unexpected fresh defaults: %+v", fresh)
	}

	if _, err := newAgentStateStore(statePath).Update(func(state *agentstate.State) error {
		state.Supervisor = opampdomain.SupervisorContext{
			Environment: "prod",
			HostTags:    map[string]string{"role": "cloud-node"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	repo := newAgentFleetEnrollmentStore(statePath)
	attempt := fleetdomain.Attempt{
		AttemptID:         "11111111-1111-4111-8111-111111111111",
		AgentID:           "22222222-2222-4222-8222-222222222222",
		Origin:            "https://fleet.example.com:28081",
		InvitationRef:     "inv-ref",
		RecoveryProofRef:  "rec-ref",
		CredentialRef:     "cred-ref",
		OTLPCredentialRef: "otlp-ref",
		Status:            fleetdomain.AttemptPending,
	}
	if err := repo.CreateAttempt(attempt); err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteAttempt(attempt.AttemptID, fleetdomain.Result{
		AgentID:         attempt.AgentID,
		NodeID:          "33333333-3333-4333-8333-333333333333",
		CredentialID:    "cred-1",
		CredentialScope: "opamp.connect",
		OpAMPEndpoint:   "wss://fleet.example.com:28082/v1/opamp",
	}); err != nil {
		t.Fatal(err)
	}

	reenroll := loadEnrollWizardDefaults(statePath, "/etc/ar-imms/certs/fleet-root.crt")
	if !reenroll.ReEnroll ||
		!reenroll.ProvisionSupervisor ||
		reenroll.FleetOrigin != "https://fleet.example.com:28081" ||
		reenroll.Environment != "prod" ||
		reenroll.HostTags["role"] != "cloud-node" ||
		reenroll.DetectedCAFile != "/etc/ar-imms/certs/fleet-root.crt" {
		t.Fatalf("unexpected re-enroll defaults: %+v", reenroll)
	}
}
