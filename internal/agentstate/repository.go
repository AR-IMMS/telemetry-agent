package agentstate

import "database/sql"

// Repository loads and atomically updates Agent-owned state. Update serializes
// read-modify-write operations; callers must keep mutations limited to state
// changes and must not perform external I/O inside them.
type Repository interface {
	// Load returns the last committed state or an error when no state exists.
	Load() (State, error)
	// Update atomically applies a state-only mutation and returns the result.
	Update(StateMutation) (State, error)
}

// NewStore creates SQLite operational storage. An explicit legacy .json path is
// imported into a sibling .db file and preserved as migration backup.
func NewStore(path string, initializeSchema func(*sql.DB) error) Repository {
	return NewSQLiteStore(path, initializeSchema)
}

// NewSQLiteStoreForPath returns the compatibility-aware SQLite store used by
// owner repositories that share Agent database initialization and JSON import.
func NewSQLiteStoreForPath(path string, initializeSchema func(*sql.DB) error) SQLiteStore {
	return NewSQLiteStore(path, initializeSchema)
}
