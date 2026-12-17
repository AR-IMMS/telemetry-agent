package agentinstallation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	opampsupervisorconfig "github.com/ar-imms/telemetry-agent/internal/runtime/opamp"
)

type stubUpgradeAttemptStore struct {
	attempt domain.Attempt
	err     error
}

func (r stubUpgradeAttemptStore) LoadAttempt() (domain.Attempt, error) { return r.attempt, r.err }
func (r stubUpgradeAttemptStore) UpdateOTLPCredential(string, string, string, *time.Time) error {
	return nil
}

type memUpgradeCreds struct{ items map[string]string }

func (m memUpgradeCreds) Put(k, v string) error { m.items[k] = v; return nil }
func (m memUpgradeCreds) Get(k string) (string, error) {
	v, ok := m.items[k]
	if !ok {
		return "", application.ErrCredentialNotFound
	}
	return v, nil
}
func (m memUpgradeCreds) Delete(k string) error { delete(m.items, k); return nil }

type stubDesiredPkgClient struct {
	pkg domain.DesiredPackage
	err error
}

func (s stubDesiredPkgClient) GetDesiredPackage(context.Context, domain.Origin, string, string, string) (domain.DesiredPackage, error) {
	return s.pkg, s.err
}

func registeredTestAttempt() (domain.Attempt, memUpgradeCreds) {
	creds := memUpgradeCreds{items: map[string]string{
		"fleet/opamp/a1": "opamp-token-012345678901234567890123456789",
	}}
	return domain.Attempt{
		AttemptID:     "11111111-1111-4111-8111-111111111111",
		AgentID:       "22222222-2222-4222-8222-222222222222",
		Origin:        "https://fleet.example.test",
		Status:        domain.AttemptRegistered,
		CredentialRef: "fleet/opamp/a1",
	}, creds
}

func TestUpgradeLoopNoUpdateIsNoop(t *testing.T) {
	attempt, creds := registeredTestAttempt()
	loop := UpgradeLoop{
		Repository:  stubUpgradeAttemptStore{attempt: attempt},
		Credentials: creds,
		Client:      stubDesiredPkgClient{pkg: domain.DesiredPackage{HasUpdate: false}},
	}
	outcome, err := loop.CheckAndApply(context.Background())
	if err != nil || outcome.Available || outcome.Applied {
		t.Fatalf("expected clean noop, got %+v err=%v", outcome, err)
	}
}

func TestUpgradeLoopAppliesVerifiesAndSkipsDuplicateVersion(t *testing.T) {
	oldBytes := []byte("old-binary-v0.2.0")
	newBytes := []byte("new-binary-v0.2.1")
	sum := sha256.Sum256(newBytes)
	wantHex := hex.EncodeToString(sum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(newBytes)
	}))
	defer srv.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "ar-imms-otelcol")
	if err := os.WriteFile(target, oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	var statuses []string
	reporter := stubStatusReporter{onReport: func(r domain.PackageStatusReport) {
		statuses = append(statuses, r.Status)
	}}
	attempt, creds := registeredTestAttempt()
	loop := UpgradeLoop{
		Repository:         stubUpgradeAttemptStore{attempt: attempt},
		Credentials:        creds,
		HTTPClient:         srv.Client(),
		StagingDir:         filepath.Join(dir, "staging"),
		TargetPathOverride: target,
		StatusReporter:     reporter,
		PostActivateVerify: func(context.Context, string) error { return nil },
		Client: stubDesiredPkgClient{pkg: domain.DesiredPackage{
			SchemaVersion: 1,
			OperationID:   "00000000-0000-4000-8000-000000000777",
			PackageName:   "ar-imms-otelcol",
			Version:       "0.2.1",
			DownloadURL:   srv.URL + "/ar-imms-otelcol",
			SHA256:        wantHex,
			HasUpdate:     true,
		}},
	}

	outcome, err := loop.CheckAndApply(context.Background())
	if err != nil || !outcome.Available || !outcome.Applied || outcome.RolledBack {
		t.Fatalf("expected successful upgrade, got %+v err=%v", outcome, err)
	}
	if len(statuses) != 3 || statuses[0] != "DOWNLOADING" || statuses[1] != "INSTALLING" || statuses[2] != "INSTALLED" {
		t.Fatalf("unexpected reported statuses: %v", statuses)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != string(newBytes) {
		t.Fatalf("target bytes = %q err=%v, want %q", got, err, newBytes)
	}

	// Second check skips download because marker matches 0.2.1.
	srv.Close()
	second, err := loop.CheckAndApply(context.Background())
	if err != nil || !second.Available || second.Applied {
		t.Fatalf("expected second pass to skip already-active version, got %+v err=%v", second, err)
	}
}

func TestUpgradeLoopRejectsChecksumMismatchAndRollsBackOnVerifyFailure(t *testing.T) {
	oldBytes := []byte("stable-binary-v0.2.0")
	badPayload := []byte("corrupted-or-failing-binary")
	badSum := sha256.Sum256(badPayload)
	payloadHex := hex.EncodeToString(badSum[:])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(badPayload)
	}))
	defer srv.Close()

	dir := t.TempDir()
	target := filepath.Join(dir, "ar-imms-otelcol")
	if err := os.WriteFile(target, oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	attempt, creds := registeredTestAttempt()

	// 0. Unsupported package name (agentctl self-upgrade) is ignored safely in Phase 1.
	unsupportedLoop := UpgradeLoop{
		Repository:         stubUpgradeAttemptStore{attempt: attempt},
		Credentials:        creds,
		TargetPathOverride: target,
		Client: stubDesiredPkgClient{pkg: domain.DesiredPackage{
			SchemaVersion: 1,
			PackageName:   "agentctl",
			Version:       "0.2.2",
			DownloadURL:   srv.URL + "/agentctl",
			SHA256:        payloadHex,
			HasUpdate:     true,
		}},
	}
	if out, err := unsupportedLoop.CheckAndApply(context.Background()); err != nil || out.Applied {
		t.Fatalf("expected unsupported package to skip safely, got %+v err=%v", out, err)
	}

	// 1. Checksum mismatch keeps original binary untouched.
	mismatchLoop := UpgradeLoop{
		Repository:         stubUpgradeAttemptStore{attempt: attempt},
		Credentials:        creds,
		HTTPClient:         srv.Client(),
		StagingDir:         filepath.Join(dir, "staging"),
		TargetPathOverride: target,
		Client: stubDesiredPkgClient{pkg: domain.DesiredPackage{
			SchemaVersion: 1,
			PackageName:   "ar-imms-otelcol",
			Version:       "0.2.2",
			DownloadURL:   srv.URL + "/ar-imms-otelcol",
			SHA256:        "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			HasUpdate:     true,
		}},
	}
	if _, err := mismatchLoop.CheckAndApply(context.Background()); !errors.Is(err, opampsupervisorconfig.ErrChecksumMismatch) {
		t.Fatalf("expected ErrChecksumMismatch, got %v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != string(oldBytes) {
		t.Fatalf("checksum mismatch altered target binary: %q", got)
	}

	// 2. Post-activation verification error triggers automatic rollback and status report.
	var failedReport domain.PackageStatusReport
	rollbackLoop := UpgradeLoop{
		Repository:         stubUpgradeAttemptStore{attempt: attempt},
		Credentials:        creds,
		HTTPClient:         srv.Client(),
		StagingDir:         filepath.Join(dir, "staging"),
		TargetPathOverride: target,
		StatusReporter: stubStatusReporter{onReport: func(r domain.PackageStatusReport) {
			failedReport = r
		}},
		PostActivateVerify: func(context.Context, string) error {
			return errors.New("health check failed")
		},
		Client: stubDesiredPkgClient{pkg: domain.DesiredPackage{
			SchemaVersion: 1,
			OperationID:   "00000000-0000-4000-8000-000000000888",
			PackageName:   "ar-imms-otelcol",
			Version:       "0.2.2",
			DownloadURL:   srv.URL + "/ar-imms-otelcol",
			SHA256:        payloadHex,
			HasUpdate:     true,
		}},
	}
	outcome, err := rollbackLoop.CheckAndApply(context.Background())
	if !errors.Is(err, opampsupervisorconfig.ErrPackageActivationFailed) || !outcome.RolledBack {
		t.Fatalf("expected activation failure rollback, got %+v err=%v", outcome, err)
	}
	if got, _ := os.ReadFile(target); string(got) != string(oldBytes) {
		t.Fatalf("rollback failed to restore original binary: %q", got)
	}
	if failedReport.Status != "INSTALL_FAILED" || !failedReport.RolledBack {
		t.Fatalf("expected INSTALL_FAILED with rolled_back=true, got %+v", failedReport)
	}
}

type stubStatusReporter struct {
	onReport func(domain.PackageStatusReport)
}

func (s stubStatusReporter) ReportPackageStatus(_ context.Context, _ domain.Origin, _ string, report domain.PackageStatusReport) error {
	if s.onReport != nil {
		s.onReport(report)
	}
	return nil
}
