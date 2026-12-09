package app

import (
	"path/filepath"
	"testing"
)

func TestNewRuntimeStoresInitializesV02SQLiteSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	if err := CheckSQLiteStore(path); err != nil {
		t.Fatalf("CheckSQLiteStore() error = %v", err)
	}
	stateStore, fleetStore := NewRuntimeStores(path)
	if stateStore == nil || fleetStore == nil {
		t.Fatal("expected non-nil runtime stores")
	}
}
