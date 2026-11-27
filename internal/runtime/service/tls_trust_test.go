package agentinstallation

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestResolveOTLPCAFile(t *testing.T) {
	dir := t.TempDir()

	validFile := filepath.Join(dir, "valid-ca.pem")
	invalidFile := filepath.Join(dir, "invalid.pem")
	emptyFile := filepath.Join(dir, "empty.pem")
	leafFile := filepath.Join(dir, "leaf.pem")

	files := map[string][]byte{
		validFile:   createOTLPTestCertificate(t, true),
		invalidFile: []byte("invalid PEM"),
		emptyFile:   nil,
		leafFile:    createOTLPTestCertificate(t, false),
	}

	for path, contents := range files {
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{"omitted", "", "", false},
		{"whitespace", "   ", "", false},
		{"valid CA", validFile, validFile, false},
		{"missing file", filepath.Join(dir, "missing.pem"), "", true},
		{"invalid PEM", invalidFile, "", true},
		{"empty file", emptyFile, "", true},
		{"non-CA certificate", leafFile, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveOTLPCAFile(tc.input)

			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr = %v", err, tc.wantErr)
			}

			if got != tc.want {
				t.Fatalf("path = %q, want %q", got, tc.want)
			}
		})
	}
}

// createOTLPTestCertificate generates a temporary certificate
// for trust-bundle validation tests.
func createOTLPTestCertificate(t *testing.T, isCA bool) []byte {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	certificate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		BasicConstraintsValid: true,
		IsCA:                  isCA,
		KeyUsage:              x509.KeyUsageDigitalSignature,
	}

	if isCA {
		certificate.KeyUsage |= x509.KeyUsageCertSign
	}

	der, err := x509.CreateCertificate(
		rand.Reader,
		certificate,
		certificate,
		&key.PublicKey,
		key,
	)
	if err != nil {
		t.Fatal(err)
	}

	return pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: der,
	})
}
