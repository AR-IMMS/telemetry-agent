package agentlifecycle

import (
	"testing"

	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

type supervisorFleetAttemptRepository struct {
	attempt fleetdomain.Attempt
	err     error
}

func (r supervisorFleetAttemptRepository) LoadAttempt() (fleetdomain.Attempt, error) {
	return r.attempt, r.err
}

func (r supervisorFleetAttemptRepository) CreateAttempt(fleetdomain.Attempt) error {
	return nil
}

func (r supervisorFleetAttemptRepository) CompleteAttempt(string, fleetdomain.Result) error {
	return nil
}

func (r supervisorFleetAttemptRepository) FailAttempt(string, string) error {
	return nil
}

func TestFleetSupervisorCredentialFailsClosedWhenFleetAttemptIsMissing(t *testing.T) {
	fleetRepository := supervisorFleetAttemptRepository{err: fleetenrollment.ErrNoAttempt}
	supervisor := opampdomain.SupervisorContext{
		CredentialSource: opampdomain.CredentialSourceFleet,
		OpAMPServerURL:   "wss://fleet.example.test/v1/opamp",
	}

	credential, err := currentSupervisorCredentialReference(fleetRepository, supervisor)
	if err == nil || credential != "" {
		t.Fatalf("Fleet endpoint without Fleet enrollment state returned credential %q, err=%v", credential, err)
	}
}

func TestFleetSupervisorCredentialFailsClosedWhenFleetEndpointMismatches(t *testing.T) {
	fleetRepository := supervisorFleetAttemptRepository{attempt: fleetdomain.Attempt{
		Status:        fleetdomain.AttemptRegistered,
		CredentialRef: "fleet-credential-ref",
		Result:        &fleetdomain.Result{OpAMPEndpoint: "wss://different-fleet.example.test/v1/opamp"},
	}}
	supervisor := opampdomain.SupervisorContext{
		CredentialSource: opampdomain.CredentialSourceFleet,
		OpAMPServerURL:   "wss://fleet.example.test/v1/opamp",
	}

	credential, err := currentSupervisorCredentialReference(fleetRepository, supervisor)
	if err == nil || credential != "" {
		t.Fatalf("mismatched Fleet enrollment returned credential %q, err=%v", credential, err)
	}
}

func TestCoreSupervisorCredentialSourceIsRejected(t *testing.T) {
	fleetRepository := supervisorFleetAttemptRepository{attempt: fleetdomain.Attempt{
		Status:        fleetdomain.AttemptRegistered,
		CredentialRef: "fleet-credential-ref",
		Result:        &fleetdomain.Result{OpAMPEndpoint: "wss://fleet.example.test/v1/opamp"},
	}}
	supervisor := opampdomain.SupervisorContext{
		CredentialSource: opampdomain.CredentialSourceCore,
		OpAMPServerURL:   "wss://fleet.example.test/v1/opamp",
	}

	credential, err := currentSupervisorCredentialReference(fleetRepository, supervisor)
	if err == nil || credential != "" {
		t.Fatalf("core credential source returned credential %q, err=%v", credential, err)
	}
}

func TestFleetSupervisorCredentialSucceedsWhenMatched(t *testing.T) {
	fleetRepository := supervisorFleetAttemptRepository{attempt: fleetdomain.Attempt{
		Status:        fleetdomain.AttemptRegistered,
		CredentialRef: "fleet-credential-ref",
		Result:        &fleetdomain.Result{OpAMPEndpoint: "wss://fleet.example.test/v1/opamp"},
	}}
	supervisor := opampdomain.SupervisorContext{
		CredentialSource: opampdomain.CredentialSourceFleet,
		OpAMPServerURL:   "wss://fleet.example.test/v1/opamp",
	}

	credential, err := currentSupervisorCredentialReference(fleetRepository, supervisor)
	if err != nil || credential != "fleet-credential-ref" {
		t.Fatalf("expected fleet-credential-ref, got %q, err=%v", credential, err)
	}
}
