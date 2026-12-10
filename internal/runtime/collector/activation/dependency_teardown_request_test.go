package agentlifecycle

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
)

func TestRequestAllDependencyUninstallsUsesOneGenerationForAllPersistedDependencies(t *testing.T) {
	store := agentstate.NewFileStore(filepath.Join(t.TempDir(), "state.json"))
	if err := store.Save(agentstate.State{
		Dependencies: map[string]dependencydomain.DependencyState{
			"windows-exporter":       {Enabled: true},
			"libre-hardware-monitor": {Enabled: true},
		},
	}); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	changed, err := RequestAllDependencyUninstalls(context.Background(), store)
	if err != nil {
		t.Fatalf("RequestAllDependencyUninstalls() error = %v", err)
	}
	if got, want := changed, []string{"libre-hardware-monitor", "windows-exporter"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("changed dependencies = %v, want %v", got, want)
	}

	state, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	for _, name := range changed {
		dependency := state.Dependencies[name]
		if dependency.Enabled || dependency.PendingTeardown == nil || dependency.PendingTeardown.Action != dependencydomain.TeardownActionUninstall {
			t.Fatalf("dependency %q teardown state = %+v", name, dependency)
		}
	}
}
