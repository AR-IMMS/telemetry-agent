package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Test certificates are ephemeral and never installed into the system trust store.
type testTLSIdentity struct {
	cert     *x509.Certificate
	key      *ecdsa.PrivateKey
	certFile string
	keyFile  string
}

func issueTestTLSIdentity(t *testing.T, name string, parent *testTLSIdentity, usage x509.ExtKeyUsage, hosts []net.IP) testTLSIdentity {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: name}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, IPAddresses: hosts}
	issuer, signer := template, key
	if parent == nil {
		template.IsCA = true
		template.KeyUsage |= x509.KeyUsageCertSign
	} else {
		issuer, signer = parent.cert, parent.key
		template.ExtKeyUsage = []x509.ExtKeyUsage{usage}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, issuer, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	result := testTLSIdentity{cert: cert, key: key, certFile: filepath.Join(dir, "cert.pem"), keyFile: filepath.Join(dir, "key.pem")}
	for path, block := range map[string]*pem.Block{result.certFile: {Type: "CERTIFICATE", Bytes: der}, result.keyFile: {Type: "PRIVATE KEY", Bytes: keyDER}} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return result
}

func startTestFleetTLS(t *testing.T, server, clientCA testTLSIdentity) *httptest.Server {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(server.certFile, server.keyFile)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(clientCA.cert)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || r.TLS.PeerCertificates[0].Subject.CommonName != "ingress" {
			http.Error(w, "unexpected client identity", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{pair}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestFleetHTTPClientTLS(t *testing.T) {
	serverCA := issueTestTLSIdentity(t, "fleet-ca", nil, 0, nil)
	clientCA := issueTestTLSIdentity(t, "client-ca", nil, 0, nil)
	wrongCA := issueTestTLSIdentity(t, "wrong-ca", nil, 0, nil)
	server := issueTestTLSIdentity(t, "fleet", &serverCA, x509.ExtKeyUsageServerAuth, []net.IP{net.ParseIP("127.0.0.1")})
	wrongHost := issueTestTLSIdentity(t, "fleet", &serverCA, x509.ExtKeyUsageServerAuth, []net.IP{net.ParseIP("192.0.2.1")})
	client := issueTestTLSIdentity(t, "ingress", &clientCA, x509.ExtKeyUsageClientAuth, nil)
	wrongClient := issueTestTLSIdentity(t, "ingress", &wrongCA, x509.ExtKeyUsageClientAuth, nil)
	fleet := startTestFleetTLS(t, server, clientCA)
	badHostFleet := startTestFleetTLS(t, wrongHost, clientCA)
	baseline := config{fleetCAFile: serverCA.certFile, fleetCertFile: client.certFile, fleetKeyFile: client.keyFile}
	invalidCA := filepath.Join(t.TempDir(), "invalid.pem")
	if err := os.WriteFile(invalidCA, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name        string
		change      func(*config)
		url         string
		initError   string
		verifyError string
		success     bool
	}{
		{name: "correct custom CA and client identity", url: fleet.URL, success: true},
		{name: "wrong custom CA", change: func(c *config) { c.fleetCAFile = wrongCA.certFile }, url: fleet.URL, verifyError: "authority"},
		{name: "missing CA file", change: func(c *config) { c.fleetCAFile = filepath.Join(t.TempDir(), "missing.pem") }, initError: "read Fleet trust root"},
		{name: "invalid CA file", change: func(c *config) { c.fleetCAFile = invalidCA }, initError: "Fleet trust root is invalid"},
		{name: "default roots reject private CA", change: func(c *config) { c.fleetCAFile = "" }, url: fleet.URL, verifyError: "authority"},
		{name: "wrong server SAN", url: badHostFleet.URL, verifyError: "hostname"},
		{name: "untrusted client issuer", change: func(c *config) { c.fleetCertFile = wrongClient.certFile; c.fleetKeyFile = wrongClient.keyFile }, url: fleet.URL, verifyError: "client"},
		{name: "mismatched client key", change: func(c *config) { c.fleetKeyFile = wrongClient.keyFile }, initError: "load Fleet client certificate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseline
			if tc.change != nil {
				tc.change(&cfg)
			}
			hc, err := cfg.fleetHTTPClient()
			if tc.initError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.initError) {
					t.Fatalf("expected initialization error %q, got %v", tc.initError, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer hc.CloseIdleConnections()
			resp, err := hc.Get(tc.url)
			if resp != nil {
				defer resp.Body.Close()
				_, _ = io.Copy(io.Discard, resp.Body)
			}
			if tc.success {
				if err != nil {
					t.Fatal(err)
				}
				if resp.StatusCode != http.StatusNoContent {
					t.Fatalf("unexpected status %d", resp.StatusCode)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected TLS rejection, got status %d", resp.StatusCode)
			}
			switch tc.verifyError {
			case "authority":
				var target x509.UnknownAuthorityError
				if !errors.As(err, &target) {
					t.Fatalf("expected unknown authority, got %v", err)
				}
			case "hostname":
				var target x509.HostnameError
				if !errors.As(err, &target) {
					t.Fatalf("expected hostname error, got %v", err)
				}
			case "client":
				if !strings.Contains(err.Error(), "remote error: tls:") {
					t.Fatalf("expected peer TLS rejection, got %v", err)
				}
			}
		})
	}
	t.Run("default roots selected without custom CA", func(t *testing.T) {
		cfg := baseline
		cfg.fleetCAFile = ""
		hc, err := cfg.fleetHTTPClient()
		if err != nil {
			t.Fatal(err)
		}
		defer hc.CloseIdleConnections()
		if hc.Transport.(*http.Transport).TLSClientConfig.RootCAs != nil {
			t.Fatal("expected nil RootCAs for runtime default trust")
		}
	})
	t.Run("custom pool contains only configured CA", func(t *testing.T) {
		hc, err := baseline.fleetHTTPClient()
		if err != nil {
			t.Fatal(err)
		}
		defer hc.CloseIdleConnections()
		expected := x509.NewCertPool()
		expected.AddCert(serverCA.cert)
		if !expected.Equal(hc.Transport.(*http.Transport).TLSClientConfig.RootCAs) {
			t.Fatal("custom roots must replace, not extend, default roots")
		}
	})
}
