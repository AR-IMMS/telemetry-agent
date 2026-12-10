package diagnostics

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunDiagnosticsProbesReachableEndpointsAndValidCert(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	certPath := writeSelfSignedPEM(t, now.Add(-time.Hour), now.Add(30*24*time.Hour))

	supBin := filepath.Join(t.TempDir(), "opampsupervisor")
	if err := os.WriteFile(supBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	report := Run(context.Background(), Config{
		AgentID:              "agent-123",
		Environment:          "prod",
		HostTags:             map[string]string{"rack": "r1"},
		FleetEndpoint:        srv.URL,
		CertFile:             certPath,
		GatewayEndpoint:      srv.Listener.Addr().String(),
		SupervisorEnabled:    true,
		SupervisorBinaryPath: supBin,
		Now:                  func() time.Time { return now },
	})

	if !report.Fleet.Reachable || !report.Gateway.Reachable {
		t.Fatalf("expected fleet and gateway reachable, got fleet=%+v gateway=%+v", report.Fleet, report.Gateway)
	}
	if !report.Certificate.Present || report.Certificate.Expired || report.Certificate.DaysRemaining < 29 {
		t.Fatalf("unexpected cert status: %+v", report.Certificate)
	}
	if !report.Supervisor.BinaryPresent {
		t.Fatalf("expected supervisor binary present")
	}

	var buf bytes.Buffer
	if err := WriteJSONReport(&buf, report); err != nil {
		t.Fatal(err)
	}
	var decoded Report
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AgentID != "agent-123" {
		t.Fatalf("decoded agent_id=%q", decoded.AgentID)
	}
}

func TestInspectPEMCertificateDetectsExpiredCert(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	certPath := writeSelfSignedPEM(t, now.Add(-48*time.Hour), now.Add(-time.Hour))
	status := InspectPEMCertificate(certPath, now)
	if !status.Present || !status.Expired {
		t.Fatalf("expected expired certificate, got %+v", status)
	}
}

func TestRunDiagnosticsSeparatesServerCAFromClientCertificate(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	caPath := writeSelfSignedPEM(t, now.Add(-time.Hour), now.Add(30*24*time.Hour))

	report := Run(context.Background(), Config{
		ServerCAFile: caPath,
		Now:          func() time.Time { return now },
	})

	if report.Certificate.Present {
		t.Fatalf("expected client Certificate.Present=false when CertFile is empty, got %+v", report.Certificate)
	}
	if report.ServerCA == nil || !report.ServerCA.Present || report.ServerCA.Expired {
		t.Fatalf("expected valid ServerCA status, got %+v", report.ServerCA)
	}
}

func writeSelfSignedPEM(t *testing.T, notBefore, notAfter time.Time) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "ar-imms-agent-test"},
		NotBefore:    notBefore,
		NotAfter:     notAfter,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cert.pem")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
