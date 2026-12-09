package migrations

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestBuildAgentRegistryPreservesContiguousV02Versions(t *testing.T) {
	registry, err := BuildAgentRegistry(Hooks{
		InitializeAgentState: func(*sql.DB) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(registry) != 16 {
		t.Fatalf("migration registry length=%d, want 16", len(registry))
	}
	for i, m := range registry {
		if m.Version != i+1 || m.Apply == nil {
			t.Fatalf("migration[%d]=(%d, apply=%t), want version %d", i, m.Version, m.Apply != nil, i+1)
		}
	}
}

func TestBuildAgentRegistryRequiresOwnerCallbacks(t *testing.T) {
	if _, err := BuildAgentRegistry(Hooks{}); err == nil {
		t.Fatal("BuildAgentRegistry() accepted missing schema initializer")
	}
}
