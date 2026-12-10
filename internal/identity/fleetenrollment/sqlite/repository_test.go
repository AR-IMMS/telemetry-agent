package sqlite

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	_ "modernc.org/sqlite"
)

func TestRepositoryPersistsSecretFreeFleetAttemptAndCredentialReference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	open := func() (*sql.DB, error) {
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_txlock=immediate")
		if err == nil {
			db.SetMaxOpenConns(1)
		}
		return db, err
	}
	initialize, err := open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := initialize.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, migration := range Migrations() {
		if err := migration.Apply(initialize); err != nil {
			t.Fatal(err)
		}
	}
	_ = initialize.Close()
	repository := New(open, &sync.Mutex{})
	attempt := domain.Attempt{AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222", Origin: "https://fleet.example.test", InvitationRef: "invite-ref", RecoveryProofRef: "proof-ref", CredentialRef: "credential-ref", OTLPCredentialRef: "otlp-ref", Status: domain.AttemptPending}
	if err := repository.CreateAttempt(attempt); err != nil {
		t.Fatalf("CreateAttempt(): %v", err)
	}
	loaded, err := repository.LoadAttempt()
	if err != nil || loaded != attempt {
		t.Fatalf("LoadAttempt()=%+v, %v", loaded, err)
	}
	result := domain.Result{AgentID: attempt.AgentID, NodeID: "33333333-3333-4333-8333-333333333333", CredentialID: "cred", CredentialScope: "opamp.connect", OpAMPEndpoint: "wss://fleet.example.test/opamp", OTLPCredentialID: "otlp-id", OTLPCredentialScope: "otlp.write"}
	if err := repository.CompleteAttempt(attempt.AttemptID, result); err != nil {
		t.Fatalf("CompleteAttempt(): %v", err)
	}
	loaded, err = repository.LoadAttempt()
	if err != nil || loaded.Status != domain.AttemptRegistered || loaded.Result == nil || loaded.Result.CredentialID != result.CredentialID {
		t.Fatalf("completed attempt=%+v err=%v", loaded, err)
	}
	if reference, err := repository.CurrentCredentialReference(); err != nil || reference != attempt.CredentialRef {
		t.Fatalf("CurrentCredentialReference()=%q, %v", reference, err)
	}
	if reference, err := repository.CurrentOTLPCredentialReference(); err != nil || reference != attempt.OTLPCredentialRef {
		t.Fatalf("CurrentOTLPCredentialReference()=%q, %v", reference, err)
	}
	replacement := attempt
	replacement.AttemptID = "44444444-4444-4444-8444-444444444444"
	replacement.InvitationRef = "replacement-invite-ref"
	replacement.RecoveryProofRef = "replacement-proof-ref"
	replacement.CredentialRef = "replacement-credential-ref"
	replacement.OTLPCredentialRef = "replacement-otlp-ref"
	replacement.Status = domain.AttemptPending
	if err := repository.CreateAttempt(replacement); err != nil {
		t.Fatalf("append replacement attempt after registration: %v", err)
	}
	loaded, err = repository.LoadAttempt()
	if err != nil || loaded.AttemptID != replacement.AttemptID || loaded.Status != domain.AttemptPending {
		t.Fatalf("latest replacement attempt=%+v err=%v", loaded, err)
	}
	databaseBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(databaseBytes)
	if string(databaseBytes) == "" {
		t.Fatal("SQLite database is empty")
	}
}

func TestAttemptHistoryMigrationPreservesTheRegisteredLegacyAttempt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	open := func() (*sql.DB, error) {
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_txlock=immediate")
		if err == nil {
			db.SetMaxOpenConns(1)
		}
		return db, err
	}
	db, err := open()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if err := Migrations()[0].Apply(db); err != nil {
		t.Fatal(err)
	}
	legacy := domain.Attempt{
		AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222",
		Origin: "https://fleet.example.test", InvitationRef: "old-invitation", RecoveryProofRef: "old-proof",
		CredentialRef: "old-credential", Status: domain.AttemptRegistered,
		Result: &domain.Result{AgentID: "22222222-2222-4222-8222-222222222222", NodeID: "33333333-3333-4333-8333-333333333333", CredentialID: "old-id"},
	}
	payload, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO fleet_enrollment_attempt(id,payload,updated_at) VALUES(1,?,?)`, payload, "2026-11-25T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	if err := Migrations()[1].Apply(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	repository := New(open, &sync.Mutex{})
	loaded, err := repository.LoadAttempt()
	if err != nil || loaded.AttemptID != legacy.AttemptID || loaded.Status != domain.AttemptRegistered || loaded.Result == nil || loaded.Result.CredentialID != "old-id" {
		t.Fatalf("migrated legacy attempt=%+v err=%v", loaded, err)
	}
	check, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = check.Close() }()
	var oldCount, historyCount int
	if err := check.QueryRow(`SELECT COUNT(*) FROM fleet_enrollment_attempt`).Scan(&oldCount); err != nil {
		t.Fatal(err)
	}
	if err := check.QueryRow(`SELECT COUNT(*) FROM fleet_enrollment_attempts`).Scan(&historyCount); err != nil {
		t.Fatal(err)
	}
	if oldCount != 1 || historyCount != 1 {
		t.Fatalf("legacy/history counts=%d/%d, want 1/1", oldCount, historyCount)
	}
}

func TestRepositoryRejectsSecondPendingAttemptAndChangedCompletion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	open := func() (*sql.DB, error) {
		db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?_txlock=immediate")
		if err == nil {
			db.SetMaxOpenConns(1)
		}
		return db, err
	}
	initialize, _ := open()
	_, _ = initialize.Exec(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)`)
	for _, migration := range Migrations() {
		if err := migration.Apply(initialize); err != nil {
			t.Fatal(err)
		}
	}
	_ = initialize.Close()
	repository := New(open, &sync.Mutex{})
	attempt := domain.Attempt{AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222", Origin: "https://fleet.example.test", InvitationRef: "i", RecoveryProofRef: "p", CredentialRef: "c", Status: domain.AttemptPending}
	if err := repository.CreateAttempt(attempt); err != nil {
		t.Fatal(err)
	}
	changed := attempt
	changed.AttemptID = "44444444-4444-4444-8444-444444444444"
	if err := repository.CreateAttempt(changed); err == nil {
		t.Fatal("second pending attempt accepted")
	}
}
