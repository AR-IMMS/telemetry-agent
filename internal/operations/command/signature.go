package command

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ErrInvalidSignature indicates an operation envelope failed cryptographic verification.
var ErrInvalidSignature = errors.New("operation envelope signature is invalid")

// EnvelopeVerifier validates the authenticity and integrity of an operation envelope.
type EnvelopeVerifier interface {
	Verify(Request) error
}

// HMACSHA256Verifier verifies hex-encoded HMAC-SHA256 signatures over canonical envelopes.
type HMACSHA256Verifier struct {
	Secret []byte
}

// Verify checks Request.Signature against the canonical HMAC-SHA256 digest.
func (v HMACSHA256Verifier) Verify(request Request) error {
	if len(v.Secret) == 0 {
		return fmt.Errorf("%w: signing secret is empty", ErrInvalidSignature)
	}
	sigHex := strings.TrimSpace(request.Signature)
	sigHex = strings.TrimPrefix(sigHex, "sha256=")
	provided, err := hex.DecodeString(sigHex)
	if err != nil || len(provided) != sha256.Size {
		return fmt.Errorf("%w: malformed signature", ErrInvalidSignature)
	}
	expected, err := computeEnvelopeHMAC(v.Secret, request)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidSignature, err)
	}
	if !hmac.Equal(provided, expected) {
		return ErrInvalidSignature
	}
	return nil
}

// SignEnvelope produces a lowercase hex HMAC-SHA256 signature for a Request envelope.
func SignEnvelope(secret []byte, request Request) (string, error) {
	if len(secret) == 0 {
		return "", fmt.Errorf("signing secret is required")
	}
	mac, err := computeEnvelopeHMAC(secret, request)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(mac), nil
}

func computeEnvelopeHMAC(secret []byte, request Request) ([]byte, error) {
	var normalized any
	if len(request.Parameters) == 0 {
		normalized = map[string]any{}
	} else if err := json.Unmarshal(request.Parameters, &normalized); err != nil {
		return nil, fmt.Errorf("decode parameters for signature: %w", err)
	}
	canonicalParams, err := json.Marshal(normalized)
	if err != nil {
		return nil, fmt.Errorf("encode canonical parameters: %w", err)
	}
	request.Parameters = canonicalParams
	request.Signature = ""
	payload, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode canonical envelope: %w", err)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(payload)
	return mac.Sum(nil), nil
}
