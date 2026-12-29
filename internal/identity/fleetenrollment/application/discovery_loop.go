package application

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/identity/discovery"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
)

const (
	// EnvDiscoveryInterval configures periodic host stack auto-discovery ("0" disables).
	EnvDiscoveryInterval = "AR_IMMS_DISCOVERY_INTERVAL"

	defaultDiscoveryInterval = 5 * time.Minute
)

// DiscoveryClient submits secret-free host stack discovery reports to Fleet Manager.
type DiscoveryClient interface {
	ReportDiscovery(ctx context.Context, origin domain.Origin, opampToken string, report discovery.Report) error
}

// DiscoveryLoop runs host stack discovery on startup and periodically, posting to
// Fleet Manager only when the canonical report fingerprint changes.
type DiscoveryLoop struct {
	Repository  AttemptRepository
	Credentials CredentialStore
	Client      DiscoveryClient
	Scan        func(ctx context.Context) discovery.Report
	Interval    time.Duration
	Logger      *slog.Logger
}

// ParseDiscoveryInterval reads AR_IMMS_DISCOVERY_INTERVAL. Returns (0, false) when disabled.
func ParseDiscoveryInterval(raw string) (time.Duration, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return defaultDiscoveryInterval, true
	}
	if trimmed == "0" {
		return 0, false
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil || d <= 0 {
		return defaultDiscoveryInterval, true
	}
	return d, true
}

// Run executes discovery until ctx is canceled.
func (l DiscoveryLoop) Run(ctx context.Context) {
	interval := l.Interval
	if interval == 0 {
		var enabled bool
		interval, enabled = ParseDiscoveryInterval(os.Getenv(EnvDiscoveryInterval))
		if !enabled {
			return
		}
	}
	if interval < 0 {
		return
	}

	lastFingerprint := ""
	lastFingerprint = l.runOnce(ctx, lastFingerprint)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			lastFingerprint = l.runOnce(ctx, lastFingerprint)
		}
	}
}

// ReportOnce scans the host and reports to Fleet only if the fingerprint differs from lastFingerprint.
func (l DiscoveryLoop) ReportOnce(ctx context.Context, lastFingerprint string) (newFingerprint string, sent bool, err error) {
	if l.Repository == nil || l.Credentials == nil || l.Client == nil {
		return lastFingerprint, false, errors.New("discovery loop dependencies are incomplete")
	}
	attempt, err := l.Repository.LoadAttempt()
	if errors.Is(err, ErrNoAttempt) {
		return lastFingerprint, false, nil
	}
	if err != nil {
		return lastFingerprint, false, err
	}
	if attempt.Status != domain.AttemptRegistered || attempt.CredentialRef == "" {
		return lastFingerprint, false, nil
	}
	origin, err := domain.ParseOrigin(attempt.Origin)
	if err != nil {
		return lastFingerprint, false, err
	}
	opampToken, err := l.Credentials.Get(attempt.CredentialRef)
	if err != nil {
		return lastFingerprint, false, err
	}
	scanFn := l.Scan
	if scanFn == nil {
		scanFn = discovery.NewDefaultDetector().Scan
	}
	report := scanFn(ctx)
	fp := discovery.Fingerprint(report)
	if fp == lastFingerprint && lastFingerprint != "" {
		return lastFingerprint, false, nil
	}
	if err := l.Client.ReportDiscovery(ctx, origin, opampToken, report); err != nil {
		return lastFingerprint, false, err
	}
	return fp, true, nil
}

func (l DiscoveryLoop) runOnce(ctx context.Context, lastFingerprint string) string {
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	fp, sent, err := l.ReportOnce(reqCtx, lastFingerprint)
	if err != nil && ctx.Err() == nil && l.Logger != nil {
		l.Logger.Warn("host stack discovery report failed", "error", err)
	}
	if sent && l.Logger != nil {
		l.Logger.Info("reported host stack discovery to Fleet")
	}
	return fp
}
