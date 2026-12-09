package sqlitefixture

import (
	"database/sql"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/app/migrations"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetenrollmentsqlite "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/sqlite"
	installation "github.com/ar-imms/telemetry-agent/internal/identity/installation/application"
	identitysqlite "github.com/ar-imms/telemetry-agent/internal/identity/sqlite"
	platformsqlite "github.com/ar-imms/telemetry-agent/internal/platform/sqlite"
	sqlitemigrate "github.com/ar-imms/telemetry-agent/internal/platform/sqlite/migrate"
)

// NewSQLiteStore returns a fixture store using the v0.2 migration registry.
func NewSQLiteStore(path string) agentstate.SQLiteStore {
	return agentstate.NewSQLiteStore(path, initialize)
}

// NewStore returns a fixture Agent state repository.
func NewStore(path string) agentstate.Repository {
	return agentstate.NewStore(path, initialize)
}

// NewIdentityStore returns a fixture Installation Identity repository.
func NewIdentityStore(path string) installation.InstallationIdentityRepository {
	store := agentstate.NewSQLiteStoreForPath(path, initialize)
	return identitysqlite.New(store.OpenDatabase)
}

// NewFleetEnrollmentStore returns a fixture Fleet Enrollment repository.
func NewFleetEnrollmentStore(path string) fleetenrollment.AttemptRepository {
	store := agentstate.NewSQLiteStoreForPath(path, initialize)
	return fleetenrollmentsqlite.New(store.OpenDatabase, platformsqlite.UpdateLocker())
}

func initialize(db *sql.DB) error {
	registry, err := migrations.BuildAgentRegistry(migrations.Hooks{
		InitializeAgentState: agentstate.InitializeAgentStateBaseSchema,
	})
	if err != nil {
		return err
	}
	return sqlitemigrate.Apply(db, registry)
}
