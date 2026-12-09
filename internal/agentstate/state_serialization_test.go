package agentstate

import (
	"encoding/json"
	"testing"

	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func TestAgentInstallationOwnershipJSONRemainsCompatible(t *testing.T) {
	installation := servicedomain.AgentInstallation{
		Platform: "windows", ServiceName: "agent-service", BinaryPath: `C:\Agent\agent.exe`,
		Ownership: servicedomain.OwnershipRecord{Resources: []servicedomain.OwnedResource{{Kind: "file", Identifier: `C:\Agent\agent.exe`}}},
	}
	encoded, err := json.Marshal(installation)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	want := `{"platform":"windows","serviceName":"agent-service","binaryPath":"C:\\Agent\\agent.exe","ownership":{"resources":[{"kind":"file","identifier":"C:\\Agent\\agent.exe"}]}}`
	if string(encoded) != want {
		t.Fatalf("installation JSON = %s, want %s", encoded, want)
	}
}

func TestDependencyOwnershipAndLifecycleJSONRemainCompatible(t *testing.T) {
	state := State{
		Dependencies: map[string]dependencydomain.DependencyState{
			"node-exporter": {
				Enabled: true,
				PendingTeardown: &dependencydomain.PendingTeardown{
					Action: dependencydomain.TeardownActionDisable, Generation: 5,
				},
			},
		},
	}
	if err := state.RecordOwnership("node-exporter", []servicedomain.OwnedResource{{Kind: "service", Identifier: "node-exporter"}}); err != nil {
		t.Fatalf("RecordOwnership() error = %v", err)
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		t.Fatalf("Marshal() error = %v", err)
	}
	const want = `{"collector":{"configRoot":"","binaryPath":"","configPath":"","gatewayEndpoint":"","healthEndpoint":""},"supervisor":{},"dependencies":{"node-exporter":{"enabled":true,"ownership":{"resources":[{"kind":"service","identifier":"node-exporter"}]},"pendingTeardown":{"action":"disable","generation":5}}}}`
	if string(encoded) != want {
		t.Fatalf("state JSON = %s, want %s", encoded, want)
	}

	var decoded State
	if err := json.Unmarshal([]byte(want), &decoded); err != nil {
		t.Fatalf("Unmarshal() error = %v", err)
	}
	if !decoded.OwnsDependency("node-exporter") || decoded.Dependencies["node-exporter"].PendingTeardown == nil {
		t.Fatalf("decoded dependency state lost ownership or lifecycle: %#v", decoded)
	}
	reencoded, err := json.Marshal(decoded)
	if err != nil {
		t.Fatalf("Marshal(decoded) error = %v", err)
	}
	if string(reencoded) != want {
		t.Fatalf("round-trip state JSON = %s, want %s", reencoded, want)
	}
}

func TestStateCloneCopiesServiceOwnedDependencyResources(t *testing.T) {
	state := State{
		Dependencies: map[string]dependencydomain.DependencyState{
			"node-exporter": {Enabled: true},
		},
	}
	if err := state.RecordOwnership("node-exporter", []servicedomain.OwnedResource{{
		Kind: "service", Identifier: "node-exporter",
	}}); err != nil {
		t.Fatalf("RecordOwnership() error = %v", err)
	}

	clone := state.Clone()
	clone.dependencyOwnership["node-exporter"].Resources[0].Identifier = "changed"
	if got := state.OwnedDependencyResources("node-exporter")[0].Identifier; got != "node-exporter" {
		t.Fatalf("cloned ownership mutation changed source state: %q", got)
	}
}
