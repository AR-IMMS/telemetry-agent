package application

import (
	"context"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

type stubRotationStore struct {
	attempt domain.Attempt
	updated bool
}

func (s *stubRotationStore) LoadAttempt() (domain.Attempt, error) {
	return s.attempt, nil
}

func (s *stubRotationStore) UpdateOTLPCredential(attemptID, credID, scope string, expiresAt *time.Time) error {
	if s.attempt.AttemptID != attemptID {
		return ErrNoAttempt
	}
	s.attempt.Result.OTLPCredentialID = credID
	s.attempt.Result.OTLPCredentialScope = scope
	s.attempt.Result.OTLPCredentialExpiresAt = expiresAt
	s.updated = true
	return nil
}

type stubRotationClient struct {
	cred  domain.OTLPCredential
	calls int
}

func (c *stubRotationClient) RotateOTLP(_ context.Context, _ domain.Origin, _, _ string) (domain.OTLPCredential, error) {
	c.calls++
	return c.cred, nil
}

type memRotationCredStore struct{ items map[string]string }

func (m memRotationCredStore) Put(k, v string) error { m.items[k] = v; return nil }
func (m memRotationCredStore) Get(k string) (string, error) {
	v, ok := m.items[k]
	if !ok {
		return "", ErrCredentialNotFound
	}
	return v, nil
}
func (m memRotationCredStore) Delete(k string) error { delete(m.items, k); return nil }

func TestOTLPRotationLoopRotatesOnlyWhenWithinThreshold(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	farExp := now.Add(40 * 24 * time.Hour)
	nearExp := now.Add(5 * 24 * time.Hour)
	newExp := now.Add(90 * 24 * time.Hour)

	creds := memRotationCredStore{items: map[string]string{}}
	_ = creds.Put("fleet/opamp/a1", "opamp-token-012345678901234567890123456789")
	_ = creds.Put("fleet/otlp/a1", "old-otlp-token-01234567890123456789012345")

	store := &stubRotationStore{
		attempt: domain.Attempt{
			AttemptID:         "11111111-1111-4111-8111-111111111111",
			AgentID:           "22222222-2222-4222-8222-222222222222",
			Origin:            "https://fleet.example.test",
			CredentialRef:     "fleet/opamp/a1",
			OTLPCredentialRef: "fleet/otlp/a1",
			Status:            domain.AttemptRegistered,
			Result: &domain.Result{
				AgentID:                 "22222222-2222-4222-8222-222222222222",
				NodeID:                  "33333333-3333-4333-8333-333333333333",
				OTLPCredentialID:        "otlp-1",
				OTLPCredentialScope:     "otlp.write",
				OTLPCredentialExpiresAt: &farExp,
			},
		},
	}
	client := &stubRotationClient{
		cred: domain.OTLPCredential{
			ID:        "otlp-2",
			Token:     "new-otlp-token-01234567890123456789012345",
			Scope:     "otlp.write",
			ExpiresAt: &newExp,
		},
	}
	var materialized int
	loop := OTLPRotationLoop{
		Repository:   store,
		Credentials:  creds,
		Client:       client,
		RotateBefore: 15 * 24 * time.Hour,
		Now:          func() time.Time { return now },
		OnRotated: func(string) error {
			materialized++
			return nil
		},
	}

	// Not due yet (40d > 15d).
	rotated, err := loop.RotateIfDue(context.Background())
	if err != nil || rotated || client.calls != 0 {
		t.Fatalf("expected no rotation when far from expiry: rotated=%v calls=%d err=%v", rotated, client.calls, err)
	}

	// Due when within 15d threshold.
	store.attempt.Result.OTLPCredentialExpiresAt = &nearExp
	rotated, err = loop.RotateIfDue(context.Background())
	if err != nil || !rotated || client.calls != 1 || !store.updated || materialized != 1 {
		t.Fatalf("expected rotation when near expiry: rotated=%v calls=%d updated=%v mat=%d err=%v", rotated, client.calls, store.updated, materialized, err)
	}
	gotToken, _ := creds.Get("fleet/otlp/a1")
	if gotToken != "new-otlp-token-01234567890123456789012345" || store.attempt.Result.OTLPCredentialID != "otlp-2" {
		t.Fatalf("rotated state mismatch: token=%q id=%q", gotToken, store.attempt.Result.OTLPCredentialID)
	}
}
