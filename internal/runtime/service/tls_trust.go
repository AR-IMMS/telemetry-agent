package agentinstallation

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolveOTLPCAFile validates an optional PEM CA bundle and resolves
// its absolute path for use by the installed Agent service.
func resolveOTLPCAFile(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}

	path, err := filepath.Abs(value)
	if err != nil {
		return "", fmt.Errorf("resolve OTLP CA path: %w", err)
	}

	contents, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read OTLP CA file: %w", err)
	}

	remaining := bytes.TrimSpace(contents)
	count := 0

	for len(remaining) > 0 {
		block, rest := pem.Decode(remaining)
		if block == nil || block.Type != "CERTIFICATE" {
			return "", fmt.Errorf("invalid OTLP CA PEM bundle")
		}

		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return "", fmt.Errorf("parse OTLP CA certificate: %w", err)
		}

		if !certificate.IsCA {
			return "", fmt.Errorf("OTLP trust bundle contains a non-CA certificate")
		}

		count++
		remaining = bytes.TrimSpace(rest)
	}

	if count == 0 {
		return "", fmt.Errorf("OTLP trust bundle contains no CA certificates")
	}

	return path, nil
}
