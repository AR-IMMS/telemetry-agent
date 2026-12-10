package agentinstallation

import (
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func TestSupervisorEndpointResolutionForInstall(t *testing.T) {
	endpoint := "wss://opamp.example.test/v1/opamp"
	if _, err := supervisorEndpointForInstall("", agentstate.State{}); err == nil {
		t.Fatal("fresh install without endpoint succeeded, want required endpoint error")
	}
	if gotURL, err := supervisorEndpointForInstall(endpoint, agentstate.State{}); err != nil || gotURL != endpoint {
		t.Fatalf("fresh install = (%q, %v), want (%q, nil)", gotURL, err, endpoint)
	}
	managed := agentstate.State{
		Installation: &servicedomain.AgentInstallation{},
		Supervisor:   opampdomain.SupervisorContext{OpAMPServerURL: endpoint, Enabled: true},
	}
	if gotURL, err := supervisorEndpointForInstall("", managed); err != nil || gotURL != endpoint {
		t.Fatalf("managed upgrade without endpoint = (%q, %v), want preserved (%q, nil)", gotURL, err, endpoint)
	}
	newEndpoint := "wss://fleet2.example.test/v1/opamp"
	if gotURL, err := supervisorEndpointForInstall(newEndpoint, managed); err != nil || gotURL != newEndpoint {
		t.Fatalf("managed upgrade with explicit endpoint = (%q, %v), want (%q, nil)", gotURL, err, newEndpoint)
	}
}
