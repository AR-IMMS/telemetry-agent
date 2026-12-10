package app

import (
	"database/sql"
	"fmt"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/app/migrations"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetenrollmentsqlite "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/sqlite"
	installationid "github.com/ar-imms/telemetry-agent/internal/identity/installation/application"
	identitysqlite "github.com/ar-imms/telemetry-agent/internal/identity/sqlite"
	platformsqlite "github.com/ar-imms/telemetry-agent/internal/platform/sqlite"
	sqlitemigrate "github.com/ar-imms/telemetry-agent/internal/platform/sqlite/migrate"
)

// NewAgentSQLiteStore constructs the Agent's shared SQLite adapter.
func NewAgentSQLiteStore(path string) agentstate.SQLiteStore {
	return agentstate.NewSQLiteStore(path, initializeAgentSQLiteSchema)
}

// NewAgentStateStore constructs the Agent state repository.
func NewAgentStateStore(path string) agentstate.Repository {
	return agentstate.NewStore(path, initializeAgentSQLiteSchema)
}

// NewInstallationIdentityStore constructs the Identity SQLite adapter.
func NewInstallationIdentityStore(path string) installationid.InstallationIdentityRepository {
	store := agentstate.NewSQLiteStoreForPath(path, initializeAgentSQLiteSchema)
	return identitysqlite.New(store.OpenDatabase)
}

// NewFleetEnrollmentAttemptStore constructs Fleet's secret-free registration adapter.
func NewFleetEnrollmentAttemptStore(path string) fleetenrollment.AttemptRepository {
	store := agentstate.NewSQLiteStoreForPath(path, initializeAgentSQLiteSchema)
	return fleetenrollmentsqlite.New(store.OpenDatabase, platformsqlite.UpdateLocker())
}

// NewRuntimeStores constructs the stores consumed by the thin Supervisor runtime.
func NewRuntimeStores(path string) (agentstate.Repository, fleetenrollment.AttemptRepository) {
	return NewAgentStateStore(path), NewFleetEnrollmentAttemptStore(path)
}

func initializeAgentSQLiteSchema(db *sql.DB) error {
	registry, err := migrations.BuildAgentRegistry(migrations.Hooks{
		InitializeAgentState: agentstate.InitializeAgentStateBaseSchema,
	})
	if err != nil {
		return err
	}
	return sqlitemigrate.Apply(db, registry)
}

// CheckSQLiteStore verifies the Agent state database can be opened and migrated.
func CheckSQLiteStore(path string) error {
	store := NewAgentSQLiteStore(path)
	db, err := store.OpenDatabase()
	if err != nil {
		return fmt.Errorf("open Agent SQLite store: %w", err)
	}
	return db.Close()
}
