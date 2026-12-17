package http

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

func TestClientWithCAUsesOnlyTheSuppliedFleetTrustAnchor(t *testing.T) {
	serverCertificate, serverCA := newFleetCATestCertificate(t)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(response())
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{serverCertificate}}
	server.StartTLS()
	defer server.Close()

	trustedFile := t.TempDir() + "/fleet-ca.pem"
	if err := os.WriteFile(trustedFile, serverCA, 0600); err != nil {
		t.Fatal(err)
	}
	client, err := NewClientWithCA(&http.Client{Timeout: 5 * time.Second}, trustedFile)
	if err != nil {
		t.Fatalf("NewClientWithCA(): %v", err)
	}
	origin, _ := domain.ParseOrigin(server.URL)
	request := domain.ExchangeRequest{AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222", InvitationToken: "invite", RecoveryProof: strings.Repeat("p", 32)}
	if _, err := client.Exchange(context.Background(), origin, request); err != nil {
		t.Fatalf("trusted Fleet exchange: %v", err)
	}

	_, wrongCA := newFleetCATestCertificate(t)
	wrongFile := t.TempDir() + "/wrong-ca.pem"
	if err := os.WriteFile(wrongFile, wrongCA, 0600); err != nil {
		t.Fatal(err)
	}
	untrustedClient, err := NewClientWithCA(&http.Client{Timeout: 5 * time.Second}, wrongFile)
	if err != nil {
		t.Fatalf("NewClientWithCA(wrong CA): %v", err)
	}
	if _, err := untrustedClient.Exchange(context.Background(), origin, request); err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("wrong Fleet CA error=%v, want TLS verification failure", err)
	}
}

func newFleetCATestCertificate(t *testing.T) (tls.Certificate, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: "Fleet test CA"},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true,
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certificatePEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyPEM})
	pair, err := tls.X509KeyPair(certificatePEM, keyBytes)
	if err != nil {
		t.Fatal(err)
	}
	return pair, certificatePEM
}

func TestClientUsesContractExchangeAndRecoveryRoutesAndNoStore(t *testing.T) {
	var exchangeBody, recoveryBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		content, _ := io.ReadAll(r.Body)
		body := strings.NewReader(string(content))
		switch r.URL.Path {
		case "/v1/enrollment/exchanges":
			data, _ := io.ReadAll(body)
			exchangeBody = string(data)
			if r.Method != http.MethodPost {
				t.Errorf("exchange method=%s", r.Method)
			}
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(response())
		case "/v1/enrollment/recoveries":
			data, _ := io.ReadAll(body)
			recoveryBody = string(data)
			if r.Method != http.MethodPost {
				t.Errorf("recovery method=%s", r.Method)
			}
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(response())
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	origin, err := domain.ParseOrigin(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(server.Client())
	request := domain.ExchangeRequest{AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222", InvitationToken: "invite", RecoveryProof: strings.Repeat("p", 32)}
	if _, err := client.Exchange(context.Background(), origin, request); err != nil {
		t.Fatalf("Exchange(): %v", err)
	}
	if !strings.Contains(exchangeBody, `"agent_id":"22222222-2222-4222-8222-222222222222"`) || strings.Contains(exchangeBody, "instance_uid") {
		t.Fatalf("exchange body has wrong identity contract: %s", exchangeBody)
	}
	if _, err := client.Recover(context.Background(), origin, domain.RecoveryRequest{AttemptID: request.AttemptID, AgentID: request.AgentID, RecoveryProof: request.RecoveryProof}); err != nil {
		t.Fatalf("Recover(): %v", err)
	}
	if !strings.Contains(recoveryBody, `"recovery_proof"`) || strings.Contains(recoveryBody, "invitation_token") {
		t.Fatalf("recovery body has wrong secret contract: %s", recoveryBody)
	}
}

func TestClientRotateOTLPSendsBearerAndValidatesNoStore(t *testing.T) {
	expires := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/credentials/rotate" || r.Method != http.MethodPost {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer opamp-secret-token" {
			t.Fatalf("missing OpAMP bearer header: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema_version":        1,
			"credential_id":         "otlp-rotated-1",
			"credential":            "rotated-otlp-token-01234567890123456789",
			"credential_scope":      "otlp.write",
			"credential_expires_at": expires,
		})
	}))
	defer server.Close()
	origin, _ := domain.ParseOrigin(server.URL)
	rotClient := NewClient(server.Client()).(interface {
		RotateOTLP(context.Context, domain.Origin, string, string) (domain.OTLPCredential, error)
	})
	got, err := rotClient.RotateOTLP(context.Background(), origin, "22222222-2222-4222-8222-222222222222", "opamp-secret-token")
	if err != nil {
		t.Fatalf("RotateOTLP() error = %v", err)
	}
	if got.ID != "otlp-rotated-1" || got.Scope != "otlp.write" || got.ExpiresAt == nil || !got.ExpiresAt.Equal(expires) {
		t.Fatalf("unexpected rotated credential: %+v", got)
	}
}

func TestClientGetDesiredPackageHandlesNoContentAndOK(t *testing.T) {
	statusCode := http.StatusNoContent
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agents/self/desired-package" || r.Method != http.MethodGet {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("os") != "linux" || r.URL.Query().Get("arch") != "arm64" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Bearer opamp-secret-token" {
			t.Fatalf("missing OpAMP bearer header: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(statusCode)
	if statusCode == http.StatusOK {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schema_version": 1,
				"operation_id":   "00000000-0000-4000-8000-000000000555",
				"package_name":   "ar-imms-otelcol",
				"version":        "0.4.0",
				"download_url":   "https://mirror.internal/ar-imms-otelcol",
				"sha256":         strings.Repeat("c", 64),
				"size_bytes":     1024,
			})
		}
	}))
	defer server.Close()
	origin, _ := domain.ParseOrigin(server.URL)
	pkgClient := NewClient(server.Client()).(interface {
		GetDesiredPackage(context.Context, domain.Origin, string, string, string) (domain.DesiredPackage, error)
	})
	got, err := pkgClient.GetDesiredPackage(context.Background(), origin, "opamp-secret-token", "linux", "arm64")
	if err != nil || got.HasUpdate {
		t.Fatalf("204 expected no update, got %+v err=%v", got, err)
	}
	statusCode = http.StatusOK
	got, err = pkgClient.GetDesiredPackage(context.Background(), origin, "opamp-secret-token", "linux", "arm64")
	if err != nil || !got.HasUpdate || got.Version != "0.4.0" || got.PackageName != "ar-imms-otelcol" || got.OperationID == "" || got.SizeBytes != 1024 {
		t.Fatalf("200 expected update, got %+v err=%v", got, err)
	}
}

func TestClientReportPackageStatusPostsAuthenticatedJSON(t *testing.T) {
	var gotBody domain.PackageStatusReport
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/agents/self/package-status" || r.Method != http.MethodPost {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer opamp-secret-token" {
			t.Fatalf("missing bearer token: %q", r.Header.Get("Authorization"))
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatal(err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	origin, _ := domain.ParseOrigin(server.URL)
	reporter := NewClient(server.Client()).(interface {
		ReportPackageStatus(context.Context, domain.Origin, string, domain.PackageStatusReport) error
	})
	err := reporter.ReportPackageStatus(context.Background(), origin, "opamp-secret-token", domain.PackageStatusReport{
		OperationID: "00000000-0000-4000-8000-000000000555",
		PackageName: "ar-imms-otelcol",
		Status:      "INSTALL_FAILED",
		RolledBack:  true,
	})
	if err != nil || gotBody.Status != "INSTALL_FAILED" || !gotBody.RolledBack {
		t.Fatalf("unexpected ReportPackageStatus result: err=%v body=%+v", err, gotBody)
	}
}

func TestClientRejectsCredentialResponseWithoutNoStore(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(response())
	}))
	defer server.Close()
	origin, _ := domain.ParseOrigin(server.URL)
	_, err := NewClient(server.Client()).Exchange(context.Background(), origin, domain.ExchangeRequest{
		AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222",
		InvitationToken: "invite", RecoveryProof: strings.Repeat("p", 32),
	})
	if err == nil || !strings.Contains(err.Error(), "no-store") {
		t.Fatalf("Exchange() error=%v, want no-store rejection", err)
	}
}

func TestClientProblemErrorDoesNotExposeResponseDetails(t *testing.T) {
	const secretDetail = "invitation-token-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"status":409,"code":"ENROLLMENT_CONFLICT","detail":"` + secretDetail + `"}`))
	}))
	defer server.Close()
	origin, _ := domain.ParseOrigin(server.URL)
	_, err := NewClient(server.Client()).Exchange(context.Background(), origin, domain.ExchangeRequest{
		AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222",
		InvitationToken: "invite", RecoveryProof: strings.Repeat("p", 32),
	})
	if err == nil || strings.Contains(err.Error(), secretDetail) {
		t.Fatalf("error leaks detail: %v", err)
	}
	var problem ProblemError
	if !errors.As(err, &problem) || problem.Code != "ENROLLMENT_CONFLICT" {
		t.Fatalf("sanitized error=%v, want stable problem code", err)
	}
}

func response() domain.EnrollmentResponse {
	return domain.EnrollmentResponse{AgentID: "22222222-2222-4222-8222-222222222222", NodeID: "33333333-3333-4333-8333-333333333333", CredentialID: "cred", Credential: "secret", CredentialScope: "opamp.connect", OpAMPEndpoint: "wss://fleet.example.test/opamp"}
}

func TestClientDoesNotFollowCredentialBearingRedirect(t *testing.T) {
	var redirectedRequests int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectedRequests++
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(response())
	}))
	defer target.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", target.URL+"/capture")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	origin, err := domain.ParseOrigin(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = NewClient(server.Client()).Exchange(context.Background(), origin, domain.ExchangeRequest{
		AttemptID: "11111111-1111-4111-8111-111111111111", AgentID: "22222222-2222-4222-8222-222222222222",
		InvitationToken: "invitation-secret", RecoveryProof: strings.Repeat("p", 32),
	})
	if err == nil {
		t.Fatal("Exchange followed a redirect carrying invitation credentials")
	}
	var problem ProblemError
	if !errors.As(err, &problem) || problem.Status != http.StatusTemporaryRedirect {
		t.Fatalf("Exchange() error=%v, want sanitized HTTP 307 response", err)
	}
	if redirectedRequests != 0 {
		t.Fatalf("redirect target received %d credential-bearing request(s)", redirectedRequests)
	}
}

func TestProblemErrorClassifiesOnlyAmbiguousResponsesAsUncertain(t *testing.T) {
	for _, test := range []struct {
		status    int
		uncertain bool
	}{
		{status: http.StatusTemporaryRedirect, uncertain: false},
		{status: http.StatusUnauthorized, uncertain: false},
		{status: http.StatusRequestTimeout, uncertain: true},
		{status: http.StatusTooEarly, uncertain: true},
		{status: http.StatusTooManyRequests, uncertain: true},
		{status: http.StatusBadGateway, uncertain: true},
	} {
		if got := (ProblemError{Status: test.status}).OutcomeUncertain(); got != test.uncertain {
			t.Errorf("status %d uncertain=%t, want %t", test.status, got, test.uncertain)
		}
	}
}

func TestClientWithCAReplacesExistingTrustRoots(t *testing.T) {
	_, existingCA := newFleetCATestCertificate(t)
	_, customCA := newFleetCATestCertificate(t)

	existingRoots := x509.NewCertPool()
	if !existingRoots.AppendCertsFromPEM(existingCA) {
		t.Fatal("load existing trust roots")
	}

	customRoots := x509.NewCertPool()
	if !customRoots.AppendCertsFromPEM(customCA) {
		t.Fatal("load custom trust roots")
	}

	caFile := t.TempDir() + "/fleet-ca.pem"
	if err := os.WriteFile(caFile, customCA, 0600); err != nil {
		t.Fatal(err)
	}

	originalTransport := &http.Transport{
		TLSClientConfig: &tls.Config{
			RootCAs: existingRoots,
		},
	}

	client, err := NewClientWithCA(
		&http.Client{Transport: originalTransport},
		caFile,
	)
	if err != nil {
		t.Fatal(err)
	}

	transport := client.(httpClient).client.Transport.(*http.Transport)

	if !transport.TLSClientConfig.RootCAs.Equal(customRoots) {
		t.Fatal("custom CA must replace all existing trust roots")
	}

	if !originalTransport.TLSClientConfig.RootCAs.Equal(existingRoots) {
		t.Fatal("original transport must remain unchanged")
	}
}

func TestClientWithCARejectsInvalidFiles(t *testing.T) {
	dir := t.TempDir()

	invalidFile := dir + "/invalid.pem"
	if err := os.WriteFile(invalidFile, []byte("invalid PEM"), 0600); err != nil {
		t.Fatal(err)
	}

	emptyFile := dir + "/empty.pem"
	if err := os.WriteFile(emptyFile, nil, 0600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"missing", dir + "/missing.pem"},
		{"invalid", invalidFile},
		{"empty", emptyFile},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewClientWithCA(nil, tc.path); err == nil {
				t.Fatal("expected invalid CA file to be rejected")
			}
		})
	}
}

func TestClientWithoutCAUsesDefaultTrust(t *testing.T) {
	client, err := NewClientWithCA(nil, "")
	if err != nil {
		t.Fatal(err)
	}

	adapter := client.(httpClient)

	if adapter.client.Transport != nil {
		t.Fatal("expected default HTTP transport without custom CA")
	}
}

func TestClientWithCARejectsInsecureTLS(t *testing.T) {
	_, ca := newFleetCATestCertificate(t)

	caFile := t.TempDir() + "/fleet-ca.pem"
	if err := os.WriteFile(caFile, ca, 0600); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true,
			},
		},
	}

	if _, err := NewClientWithCA(client, caFile); err == nil {
		t.Fatal("expected insecure TLS configuration to be rejected")
	}
}
