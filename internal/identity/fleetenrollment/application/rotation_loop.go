package application

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

const (
	defaultRotationCheckInterval = time.Hour
	defaultRotateBeforeExpiry    = 15 * 24 * time.Hour
)

// OTLPAttemptStore loads registered Fleet enrollment metadata and persists rotated
// OTLP credential metadata.
type OTLPAttemptStore interface {
	LoadAttempt() (domain.Attempt, error)
	UpdateOTLPCredential(attemptID, credentialID, scope string, expiresAt *time.Time) error
}

// OTLPRotationClient exchanges an active OpAMP token for a new OTLP bearer.
type OTLPRotationClient interface {
	RotateOTLP(ctx context.Context, origin domain.Origin, agentID, opampToken string) (domain.OTLPCredential, error)
}

// OTLPRotationLoop periodically checks the enrolled OTLP token expiration and
// rotates it before expiry without interrupting the running Collector.
type OTLPRotationLoop struct {
	Repository    OTLPAttemptStore
	Credentials   CredentialStore
	Client        OTLPRotationClient
	CheckInterval time.Duration
	RotateBefore  time.Duration
	Now           func() time.Time
	OnRotated     func(otlpRef string) error
	Logger        *slog.Logger
}

// Run checks for OTLP credential rotation on startup and periodically until ctx ends.
func (l OTLPRotationLoop) Run(ctx context.Context) {
	interval := l.CheckInterval
	if interval <= 0 {
		interval = defaultRotationCheckInterval
	}
	l.checkOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.checkOnce(ctx)
		}
	}
}

func (l OTLPRotationLoop) checkOnce(ctx context.Context) {
	reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	rotated, err := l.RotateIfDue(reqCtx)
	if err != nil && ctx.Err() == nil && l.Logger != nil {
		l.Logger.Warn("OTLP credential rotation check failed", "error", err)
	}
	if rotated && l.Logger != nil {
		l.Logger.Info("rotated Fleet OTLP credential")
	}
}

// RotateIfDue rotates the OTLP credential if an active enrollment is registered
// and its OTLP token expires within RotateBefore.
func (l OTLPRotationLoop) RotateIfDue(ctx context.Context) (bool, error) {
	if l.Repository == nil || l.Credentials == nil || l.Client == nil {
		return false, fmt.Errorf("OTLP rotation dependencies are incomplete")
	}
	attempt, err := l.Repository.LoadAttempt()
	if errors.Is(err, ErrNoAttempt) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if attempt.Status != domain.AttemptRegistered || attempt.Result == nil ||
		attempt.Result.OTLPCredentialExpiresAt == nil || attempt.OTLPCredentialRef == "" || attempt.CredentialRef == "" {
		return false, nil
	}
	nowFn := l.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	rotateBefore := l.RotateBefore
	if rotateBefore <= 0 {
		rotateBefore = defaultRotateBeforeExpiry
	}
	if attempt.Result.OTLPCredentialExpiresAt.Sub(nowFn()) > rotateBefore {
		return false, nil
	}
	origin, err := domain.ParseOrigin(attempt.Origin)
	if err != nil {
		return false, err
	}
	opampToken, err := l.Credentials.Get(attempt.CredentialRef)
	if err != nil {
		return false, fmt.Errorf("load OpAMP credential for rotation: %w", err)
	}
	cred, err := l.Client.RotateOTLP(ctx, origin, attempt.AgentID, opampToken)
	if err != nil {
		return false, err
	}
	if err := l.Credentials.Put(attempt.OTLPCredentialRef, cred.Token); err != nil {
		return false, fmt.Errorf("persist rotated OTLP credential: %w", err)
	}
	if err := l.Repository.UpdateOTLPCredential(attempt.AttemptID, cred.ID, cred.Scope, cred.ExpiresAt); err != nil {
		return false, err
	}
	if l.OnRotated != nil {
		if err := l.OnRotated(attempt.OTLPCredentialRef); err != nil {
			return false, fmt.Errorf("materialize rotated OTLP credential: %w", err)
		}
	}
	return true, nil
}
