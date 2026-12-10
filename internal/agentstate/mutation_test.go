package agentstate

import (
	"testing"

	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func TestStateEnableAndDisableDependency(t *testing.T) {
	state := State{
		Dependencies: map[string]dependencydomain.DependencyState{
			"node-exporter": {Enabled: false},
		},
	}

	changed, err := state.EnableDependency("  NODE-EXPORTER  ")
	if err != nil {
		t.Fatalf("EnableDependency() error = %v", err)
	}
	if !changed || !state.Dependencies["node-exporter"].Enabled {
		t.Fatalf("expected node-exporter enabled, changed=%v state=%#v", changed, state.Dependencies["node-exporter"])
	}

	changed, err = state.EnableDependency("node-exporter")
	if err != nil {
		t.Fatalf("EnableDependency() repeat error = %v", err)
	}
	if changed {
		t.Fatal("expected EnableDependency repeat changed = false")
	}

	changed, err = state.DisableDependency(" NODE-EXPORTER ")
	if err != nil {
		t.Fatalf("DisableDependency() error = %v", err)
	}
	if !changed || state.Dependencies["node-exporter"].Enabled {
		t.Fatalf("expected node-exporter disabled, changed=%v state=%#v", changed, state.Dependencies["node-exporter"])
	}
}

func TestStateCloneIsolatesHostTagsAndOwnership(t *testing.T) {
	state := State{
		Dependencies: map[string]dependencydomain.DependencyState{
			"node-exporter": {Enabled: true},
		},
	}
	state.Supervisor.HostTags = map[string]string{"asset_id": "node-01"}
	if err := state.RecordOwnership("node-exporter", []servicedomain.OwnedResource{{Kind: "service", Identifier: "node-exporter"}}); err != nil {
		t.Fatalf("RecordOwnership() error = %v", err)
	}

	cloned := state.Clone()
	cloned.Supervisor.HostTags["asset_id"] = "mutated"
	if state.Supervisor.HostTags["asset_id"] != "node-01" {
		t.Fatalf("Clone mutated original HostTags: %#v", state.Supervisor.HostTags)
	}
	if !cloned.OwnsDependency("node-exporter") {
		t.Fatal("cloned state lost dependency ownership")
	}
}
