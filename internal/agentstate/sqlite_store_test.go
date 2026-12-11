package agentstate

import (
	"database/sql"
	"os"
	"path/filepath"
	"sync"
	"testing"

	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

func newTestSQLiteStore(path string) SQLiteStore {
	return NewSQLiteStore(path, InitializeAgentStateBaseSchema)
}

func TestSQLiteStorePersistsStateAndUsesWAL(t *testing.T) {
	store := newTestSQLiteStore(filepath.Join(t.TempDir(), "state.db"))
	if _, err := store.Update(func(state *State) error {
		state.Supervisor.OpAMPServerURL = "wss://fleet.example.test/v1/opamp"
		return nil
	}); err != nil {
		t.Fatalf("Update() error = %v", err)
	}
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Supervisor.OpAMPServerURL != "wss://fleet.example.test/v1/opamp" {
		t.Fatalf("OpAMPServerURL = %q, want wss://fleet.example.test/v1/opamp", got.Supervisor.OpAMPServerURL)
	}
	db, err := store.open()
	if err != nil {
		t.Fatalf("open SQLite database: %v", err)
	}
	defer db.Close()
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", mode)
	}
}

func TestSQLiteStoreImportsLegacyJSONAndSerializesConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "state.json")
	dbPath := filepath.Join(dir, "state.db")

	legacy := NewFileStore(jsonPath)
	if err := legacy.Save(State{
		Dependencies: map[string]dependencydomain.DependencyState{
			"node-exporter": {Enabled: true},
		},
	}); err != nil {
		t.Fatalf("save legacy JSON state: %v", err)
	}

	store := newTestSQLiteStore(dbPath)
	got, err := store.Load()
	if err != nil {
		t.Fatalf("Load() after legacy import error = %v", err)
	}
	if !got.Dependencies["node-exporter"].Enabled {
		t.Fatalf("expected node-exporter enabled after legacy JSON import")
	}
	if _, err := os.Stat(jsonPath); err != nil {
		t.Fatalf("legacy JSON backup removed unexpectedly: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, updateErr := store.Update(func(state *State) error {
				return state.RecordOwnership("node-exporter", []servicedomain.OwnedResource{{Kind: "service", Identifier: "node-exporter"}})
			})
			if updateErr != nil {
				t.Errorf("concurrent Update() error = %v", updateErr)
			}
		}()
	}
	wg.Wait()
}

func TestSQLiteStoreLoadOpensReadOnlyWithoutRunningWriteMigrations(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "state.db")
	writer := newTestSQLiteStore(dbPath)
	if _, err := writer.Update(func(state *State) error {
		state.Supervisor.OpAMPServerURL = "wss://fleet.readonly.test/v1/opamp"
		return nil
	}); err != nil {
		t.Fatalf("seed state.db: %v", err)
	}

	// A reader whose schema initializer fails proves Load() uses OpenReadOnly
	// and never attempts write migrations when state.db already exists.
	reader := NewSQLiteStore(dbPath, func(_ *sql.DB) error {
		return os.ErrPermission
	})
	got, err := reader.Load()
	if err != nil {
		t.Fatalf("Load() on existing DB with read-only path failed: %v", err)
	}
	if got.Supervisor.OpAMPServerURL != "wss://fleet.readonly.test/v1/opamp" {
		t.Fatalf("OpAMPServerURL = %q, want wss://fleet.readonly.test/v1/opamp", got.Supervisor.OpAMPServerURL)
	}
}
