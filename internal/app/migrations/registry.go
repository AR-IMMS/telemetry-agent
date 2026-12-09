package migrations

import (
	"database/sql"
	"fmt"

	fleetenrollmentsqlite "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/sqlite"
	identityinstallationsqlite "github.com/ar-imms/telemetry-agent/internal/identity/sqlite"
	operationssqlite "github.com/ar-imms/telemetry-agent/internal/operations/sqlite"
	"github.com/ar-imms/telemetry-agent/internal/platform/sqlite/migrate"
)

// Hooks supplies Agent-owned schema initialization used when composing
// context migrations.
type Hooks struct {
	InitializeAgentState func(*sql.DB) error
}

// BuildAgentRegistry returns the contiguous v0.2 schema registry while
// preserving historical version numbers (3..13 retired as no-ops) so existing
// SQLite databases upgrade cleanly.
func BuildAgentRegistry(hooks Hooks) ([]migrate.Migration, error) {
	if hooks.InitializeAgentState == nil {
		return nil, fmt.Errorf("Agent base schema initializer is required")
	}

	registry := []migrate.Migration{{
		Version: 1,
		Name:    "Agent state",
		Apply: func(db *sql.DB) error {
			if err := migrate.InitializeLedger(db); err != nil {
				return err
			}
			if err := hooks.InitializeAgentState(db); err != nil {
				return fmt.Errorf("initialize Agent State base schema: %w", err)
			}
			return migrate.RecordApplied(db, 1)
		},
	}}
	registry = append(registry, identityinstallationsqlite.Migrations()...)
	for version := 3; version <= 13; version++ {
		v := version
		registry = append(registry, migrate.Migration{
			Version: v,
			Name:    fmt.Sprintf("Retired v0.1.x schema v%d", v),
			Apply: func(db *sql.DB) error {
				return migrate.RecordApplied(db, v)
			},
		})
	}
	registry = append(registry, operationssqlite.Migrations()...)
	registry = append(registry, fleetenrollmentsqlite.Migrations()...)
	return registry, nil
}
