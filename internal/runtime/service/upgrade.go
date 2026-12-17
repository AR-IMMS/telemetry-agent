package agentinstallation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	opampsupervisorconfig "github.com/ar-imms/telemetry-agent/internal/runtime/opamp"
)

const (
	defaultUpgradeCheckInterval = 30 * time.Second
	defaultHealthCheckTimeout   = 30 * time.Second
	collectorPackageName        = "ar-imms-otelcol"
)

// DesiredPackageClient queries Fleet Manager for a target binary upgrade descriptor.
type DesiredPackageClient interface {
	GetDesiredPackage(ctx context.Context, origin domain.Origin, opampToken, osName, arch string) (domain.DesiredPackage, error)
}

// PackageStatusReporter reports Mode B binary upgrade progress back to Fleet Manager.
type PackageStatusReporter interface {
	ReportPackageStatus(ctx context.Context, origin domain.Origin, opampToken string, report domain.PackageStatusReport) error
}

// UpgradeOutcome reports the result of checking and optionally applying a binary upgrade.
type UpgradeOutcome struct {
	Available   bool
	Applied     bool
	PackageName string
	Version     string
	TargetPath  string
	RolledBack  bool
}

// UpgradeLoop polls Fleet Manager for desired binary packages and stages/swaps them via PackageSyncer.
type UpgradeLoop struct {
	Repository         application.OTLPAttemptStore
	StateStore         stateStore
	Credentials        application.CredentialStore
	Client             DesiredPackageClient
	StatusReporter     PackageStatusReporter
	HTTPClient         *http.Client
	StagingDir         string
	TargetPathOverride string
	CurrentVersion     string
	CheckInterval      time.Duration
	OS                 string
	Arch               string
	DryRun             bool
	AllowInsecureHTTP  bool
	PreSwapStop        func(context.Context) error
	PostSwapStart      func(context.Context) error
	PostActivateVerify func(context.Context, string) error
	Logger             *slog.Logger
}

// Run checks for binary upgrades periodically until ctx ends.
func (l UpgradeLoop) Run(ctx context.Context) {
	interval := l.CheckInterval
	if interval <= 0 {
		if raw := strings.TrimSpace(os.Getenv("AR_IMMS_UPGRADE_POLL_INTERVAL")); raw != "" {
			if parsed, err := time.ParseDuration(raw); err == nil && parsed > 0 {
				interval = parsed
			}
		}
	}
	if interval <= 0 {
		interval = defaultUpgradeCheckInterval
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

func (l UpgradeLoop) checkOnce(ctx context.Context) {
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	outcome, err := l.CheckAndApply(reqCtx)
	if err != nil && ctx.Err() == nil && l.Logger != nil {
		l.Logger.Warn("remote binary upgrade check failed", "error", err)
		return
	}
	if outcome.Applied && l.Logger != nil {
		l.Logger.Info("applied remote binary upgrade", "package", outcome.PackageName, "version", outcome.Version, "target", outcome.TargetPath)
	}
}

// CheckAndApply checks Fleet Manager for a desired package and applies it if newer.
func (l UpgradeLoop) CheckAndApply(ctx context.Context) (UpgradeOutcome, error) {
	if l.Repository == nil || l.Credentials == nil || l.Client == nil {
		return UpgradeOutcome{}, fmt.Errorf("upgrade dependencies are incomplete")
	}
	attempt, err := l.Repository.LoadAttempt()
	if errors.Is(err, application.ErrNoAttempt) {
		return UpgradeOutcome{}, nil
	}
	if err != nil {
		return UpgradeOutcome{}, err
	}
	if attempt.Status != domain.AttemptRegistered || attempt.CredentialRef == "" {
		return UpgradeOutcome{}, nil
	}
	origin, err := domain.ParseOrigin(attempt.Origin)
	if err != nil {
		return UpgradeOutcome{}, err
	}
	opampToken, err := l.Credentials.Get(attempt.CredentialRef)
	if err != nil {
		return UpgradeOutcome{}, err
	}
	osName := strings.TrimSpace(l.OS)
	if osName == "" {
		osName = runtime.GOOS
	}
	arch := strings.TrimSpace(l.Arch)
	if arch == "" {
		arch = runtime.GOARCH
	}
	desired, err := l.Client.GetDesiredPackage(ctx, origin, opampToken, osName, arch)
	if err != nil || !desired.HasUpdate {
		return UpgradeOutcome{}, err
	}

	if desired.PackageName != collectorPackageName {
		if l.Logger != nil {
			l.Logger.Warn("ignoring unsupported upgrade package (Phase 1 supports ar-imms-otelcol only)", "package", desired.PackageName)
		}
		if desired.OperationID != "" {
			l.reportStatus(ctx, origin, opampToken, domain.PackageStatusReport{
				OperationID:  desired.OperationID,
				PackageName:  desired.PackageName,
				Status:       "INSTALL_FAILED",
				ErrorMessage: fmt.Sprintf("unsupported upgrade package %q (only %s is supported)", desired.PackageName, collectorPackageName),
			})
		}
		return UpgradeOutcome{}, nil
	}

	targetPath, loadedState, err := l.resolveTargetPath(desired.PackageName)
	if err != nil {
		return UpgradeOutcome{}, err
	}
	outcome := UpgradeOutcome{
		Available:   true,
		PackageName: desired.PackageName,
		Version:     desired.Version,
		TargetPath:  targetPath,
	}
	if l.isVersionActive(targetPath, desired.Version) || l.DryRun {
		return outcome, nil
	}

	l.reportStatus(ctx, origin, opampToken, domain.PackageStatusReport{
		OperationID: desired.OperationID,
		PackageName: desired.PackageName,
		Status:      "DOWNLOADING",
	})
	syncer := opampsupervisorconfig.PackageSyncer{
		StagingDir:         l.StagingDir,
		HTTPClient:         l.HTTPClient,
		AllowInsecureHTTP:  l.AllowInsecureHTTP,
		PreSwapStop: func(stopCtx context.Context) error {
			l.reportStatus(stopCtx, origin, opampToken, domain.PackageStatusReport{
				OperationID: desired.OperationID,
				PackageName: desired.PackageName,
				Status:      "INSTALLING",
			})
			if l.PreSwapStop != nil {
				return l.PreSwapStop(stopCtx)
			}
			return nil
		},
		PostSwapStart:      l.PostSwapStart,
		PostActivateVerify: l.postVerifyFunc(loadedState.Collector.HealthEndpoint),
	}
	result, syncErr := syncer.Sync(ctx, opampsupervisorconfig.PackageSpec{
		Name:        desired.PackageName,
		Version:     desired.Version,
		DownloadURL: desired.DownloadURL,
		SHA256:      desired.SHA256,
		TargetPath:  targetPath,
		Executable:  true,
	})
	outcome.RolledBack = result.RolledBack
	if syncErr != nil {
		l.reportStatus(ctx, origin, opampToken, domain.PackageStatusReport{
			OperationID:  desired.OperationID,
			PackageName:  desired.PackageName,
			Status:       "INSTALL_FAILED",
			ErrorMessage: syncErr.Error(),
			RolledBack:   result.RolledBack,
		})
		return outcome, syncErr
	}
	_ = writeInstalledVersionMarker(targetPath, desired.Version)
	l.reportStatus(ctx, origin, opampToken, domain.PackageStatusReport{
		OperationID:     desired.OperationID,
		PackageName:     desired.PackageName,
		Status:          "INSTALLED",
		AgentHasVersion: desired.Version,
		AgentHasHash:    desired.SHA256,
	})
	outcome.Applied = true
	return outcome, nil
}

func (l UpgradeLoop) reportStatus(ctx context.Context, origin domain.Origin, opampToken string, report domain.PackageStatusReport) {
	if l.StatusReporter == nil || strings.TrimSpace(report.OperationID) == "" {
		return
	}
	_ = l.StatusReporter.ReportPackageStatus(ctx, origin, opampToken, report)
}

func (l UpgradeLoop) resolveTargetPath(packageName string) (string, agentstate.State, error) {
	var loaded agentstate.State
	if l.StateStore != nil {
		if st, err := l.StateStore.Load(); err == nil {
			loaded = st
		}
	}
	if override := strings.TrimSpace(l.TargetPathOverride); override != "" {
		return override, loaded, nil
	}
	if strings.TrimSpace(packageName) != collectorPackageName {
		return "", loaded, fmt.Errorf("unsupported upgrade package %q", packageName)
	}
	if path := strings.TrimSpace(loaded.Collector.BinaryPath); path != "" {
		return path, loaded, nil
	}
	return "", loaded, fmt.Errorf("cannot resolve target path for package %q before Collector installation", packageName)
}

func (l UpgradeLoop) isVersionActive(targetPath, desiredVersion string) bool {
	if v := strings.TrimSpace(l.CurrentVersion); v != "" && v == desiredVersion {
		return true
	}
	if marker, err := os.ReadFile(versionMarkerPath(targetPath)); err == nil && strings.TrimSpace(string(marker)) == desiredVersion {
		return true
	}
	if l.CurrentVersion == "" {
		if info, ok := debug.ReadBuildInfo(); ok && info != nil {
			if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" && v == desiredVersion {
				return true
			}
		}
	}
	return false
}

func (l UpgradeLoop) postVerifyFunc(healthEndpoint string) func(context.Context, string) error {
	if l.PostActivateVerify != nil {
		return l.PostActivateVerify
	}
	return func(ctx context.Context, path string) error {
		ep := ""
		if l.PostSwapStart != nil {
			ep = healthEndpoint
		}
		return VerifyActivatedCollector(ctx, path, ep, l.HTTPClient, nil)
	}
}

// VerifyActivatedCollector validates binary executability (--version), catches early Supervisor exits,
// and waits for the Collector health endpoint to return HTTP 2xx within defaultHealthCheckTimeout.
func VerifyActivatedCollector(ctx context.Context, binaryPath, healthEndpoint string, client *http.Client, crashCh <-chan error) error {
	info, err := os.Stat(binaryPath)
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("upgraded binary %s is empty", binaryPath)
	}
	verCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(verCtx, binaryPath, "--version").CombinedOutput(); err != nil {
		return fmt.Errorf("collector binary --version smoke test failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	if strings.TrimSpace(healthEndpoint) == "" {
		return nil
	}
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	probeCtx, probeCancel := context.WithTimeout(ctx, defaultHealthCheckTimeout)
	defer probeCancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		req, reqErr := http.NewRequestWithContext(probeCtx, http.MethodGet, healthEndpoint, nil)
		if reqErr == nil {
			if resp, doErr := client.Do(req); doErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					return nil
				}
			}
		}
		select {
		case crashErr := <-crashCh:
			return fmt.Errorf("collector crashed during upgrade verification: %w", crashErr)
		case <-probeCtx.Done():
			return fmt.Errorf("collector health check %s timed out: %w", healthEndpoint, probeCtx.Err())
		case <-ticker.C:
		}
	}
}

func versionMarkerPath(targetPath string) string {
	return targetPath + ".version"
}

func writeInstalledVersionMarker(targetPath, version string) error {
	return os.WriteFile(versionMarkerPath(targetPath), []byte(strings.TrimSpace(version)+"\n"), 0o644)
}
