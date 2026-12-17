package agentinstallation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	"github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	opampsupervisorconfig "github.com/ar-imms/telemetry-agent/internal/runtime/opamp"
)

const defaultUpgradeCheckInterval = 15 * time.Minute

// DesiredPackageClient queries Fleet Manager for a target binary upgrade descriptor.
type DesiredPackageClient interface {
	GetDesiredPackage(ctx context.Context, origin domain.Origin, opampToken, osName, arch string) (domain.DesiredPackage, error)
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
	HTTPClient         *http.Client
	StagingDir         string
	TargetPathOverride string
	CurrentVersion     string
	CheckInterval      time.Duration
	OS                 string
	Arch               string
	DryRun             bool
	PostActivateVerify func(context.Context, string) error
	Logger             *slog.Logger
}

// Run checks for binary upgrades on startup and periodically until ctx ends.
func (l UpgradeLoop) Run(ctx context.Context) {
	interval := l.CheckInterval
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

	targetPath, err := l.resolveTargetPath(desired.PackageName)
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

	syncer := opampsupervisorconfig.PackageSyncer{
		StagingDir:         l.StagingDir,
		HTTPClient:         l.HTTPClient,
		PostActivateVerify: l.postVerifyFunc(),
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
		return outcome, syncErr
	}
	_ = writeInstalledVersionMarker(targetPath, desired.Version)
	outcome.Applied = true
	return outcome, nil
}

func (l UpgradeLoop) resolveTargetPath(packageName string) (string, error) {
	if override := strings.TrimSpace(l.TargetPathOverride); override != "" {
		return override, nil
	}
	var loaded agentstate.State
	if l.StateStore != nil {
		if st, err := l.StateStore.Load(); err == nil {
			loaded = st
		}
	}
	switch strings.TrimSpace(packageName) {
	case "agentctl":
		if loaded.Installation != nil && strings.TrimSpace(loaded.Installation.BinaryPath) != "" {
			return loaded.Installation.BinaryPath, nil
		}
		if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
			return exe, nil
		}
		layout, err := DefaultLayout(identity.PlatformInfo{OS: runtime.GOOS, Architecture: runtime.GOARCH})
		if err != nil {
			return "", err
		}
		return layout.AgentBinaryPath, nil
	case "ar-imms-otelcol":
		if path := strings.TrimSpace(loaded.Collector.BinaryPath); path != "" {
			return path, nil
		}
		return "", fmt.Errorf("cannot resolve target path for package %q before Collector installation", packageName)
	default:
		return "", fmt.Errorf("unsupported upgrade package %q", packageName)
	}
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

func (l UpgradeLoop) postVerifyFunc() func(context.Context, string) error {
	if l.PostActivateVerify != nil {
		return l.PostActivateVerify
	}
	return func(_ context.Context, path string) error {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Size() == 0 {
			return fmt.Errorf("upgraded binary %s is empty", path)
		}
		return nil
	}
}

func versionMarkerPath(targetPath string) string {
	return targetPath + ".version"
}

func writeInstalledVersionMarker(targetPath, version string) error {
	return os.WriteFile(versionMarkerPath(targetPath), []byte(strings.TrimSpace(version)+"\n"), 0o644)
}
