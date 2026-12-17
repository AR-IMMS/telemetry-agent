package opampsupervisorconfig

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const defaultMaxPackageBytes int64 = 256 << 20

var packageNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

var (
	// ErrInvalidPackageSpec indicates an OpAMP package descriptor failed validation.
	ErrInvalidPackageSpec = errors.New("opamp package spec is invalid")
	// ErrChecksumMismatch indicates the downloaded package SHA-256 did not match the expected digest.
	ErrChecksumMismatch = errors.New("opamp package sha256 checksum mismatch")
	// ErrPackageActivationFailed indicates post-swap verification failed and rollback was triggered.
	ErrPackageActivationFailed = errors.New("opamp package activation failed")
)

// PackageSpec describes one OpAMP PackagesAvailable package payload to stage, verify, and activate.
type PackageSpec struct {
	Name        string
	Version     string
	DownloadURL string
	SHA256      string
	TargetPath  string
	Executable  bool
}

// PackageSyncResult records the outcome of a verified package sync.
type PackageSyncResult struct {
	Name       string
	Version    string
	SHA256     string
	TargetPath string
	RolledBack bool
}

// PackageSyncer downloads OpAMP packages into a staging directory, enforces SHA-256 verification,
// performs an atomic swap, and rolls back on activation failure.
type PackageSyncer struct {
	StagingDir         string
	HTTPClient         *http.Client
	MaxPackageBytes    int64
	AllowInsecureHTTP  bool
	PreSwapStop        func(context.Context) error
	PostSwapStart      func(context.Context) error
	PostActivateVerify func(context.Context, string) error
}

// Sync stages, verifies, and atomically activates one package.
func (s PackageSyncer) Sync(ctx context.Context, spec PackageSpec) (PackageSyncResult, error) {
	if ctx == nil {
		return PackageSyncResult{}, fmt.Errorf("context is required")
	}
	expectedDigest, normalizedHex, err := validatePackageSpec(spec, s.AllowInsecureHTTP)
	if err != nil {
		return PackageSyncResult{}, err
	}

	targetPath := filepath.Clean(spec.TargetPath)
	stagingDir := strings.TrimSpace(s.StagingDir)
	if stagingDir == "" {
		stagingDir = filepath.Dir(targetPath)
	}
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return PackageSyncResult{}, fmt.Errorf("create staging directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return PackageSyncResult{}, fmt.Errorf("create target directory: %w", err)
	}

	stageFile, err := os.CreateTemp(stagingDir, fmt.Sprintf("%s-%s-*.stage", spec.Name, sanitizeFilenameToken(spec.Version)))
	if err != nil {
		return PackageSyncResult{}, fmt.Errorf("create staging file: %w", err)
	}
	stagePath := stageFile.Name()
	cleanupStage := true
	defer func() {
		_ = stageFile.Close()
		if cleanupStage {
			_ = os.Remove(stagePath)
		}
	}()

	actualDigest, err := s.downloadAndHash(ctx, spec.DownloadURL, stageFile)
	if closeErr := stageFile.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		return PackageSyncResult{}, err
	}
	if subtle.ConstantTimeCompare(actualDigest, expectedDigest) != 1 {
		return PackageSyncResult{}, fmt.Errorf("%w: got %s want %s", ErrChecksumMismatch, hex.EncodeToString(actualDigest), normalizedHex)
	}

	mode := os.FileMode(0o644)
	if spec.Executable {
		mode = 0o755
	}
	if err := os.Chmod(stagePath, mode); err != nil {
		return PackageSyncResult{}, fmt.Errorf("set staged package permissions: %w", err)
	}

	if s.PreSwapStop != nil {
		if stopErr := s.PreSwapStop(ctx); stopErr != nil {
			return PackageSyncResult{}, fmt.Errorf("stop runtime before package swap: %w", stopErr)
		}
	}

	backupPath, hadExisting, err := moveExistingTargetToBackup(targetPath)
	if err != nil {
		if s.PostSwapStart != nil {
			_ = s.PostSwapStart(ctx)
		}
		return PackageSyncResult{}, err
	}

	rollbackAndRestart := func(cause error) (PackageSyncResult, error) {
		if s.PreSwapStop != nil {
			_ = s.PreSwapStop(ctx)
		}
		rbErr := restoreBackup(targetPath, backupPath, hadExisting)
		if s.PostSwapStart != nil {
			_ = s.PostSwapStart(ctx)
		}
		if rbErr != nil {
			return PackageSyncResult{Name: spec.Name, Version: spec.Version, SHA256: normalizedHex, TargetPath: targetPath, RolledBack: false},
				fmt.Errorf("%w: %v (rollback failed: %v)", ErrPackageActivationFailed, cause, rbErr)
		}
		return PackageSyncResult{Name: spec.Name, Version: spec.Version, SHA256: normalizedHex, TargetPath: targetPath, RolledBack: true},
			fmt.Errorf("%w: %v", ErrPackageActivationFailed, cause)
	}

	if err := activateStagedFile(stagePath, targetPath, mode); err != nil {
		return rollbackAndRestart(err)
	}
	cleanupStage = false

	if s.PostSwapStart != nil {
		if startErr := s.PostSwapStart(ctx); startErr != nil {
			return rollbackAndRestart(startErr)
		}
	}

	if s.PostActivateVerify != nil {
		if verifyErr := s.PostActivateVerify(ctx, targetPath); verifyErr != nil {
			return rollbackAndRestart(verifyErr)
		}
	}

	return PackageSyncResult{
		Name:       spec.Name,
		Version:    spec.Version,
		SHA256:     normalizedHex,
		TargetPath: targetPath,
	}, nil
}

func (s PackageSyncer) downloadAndHash(ctx context.Context, downloadURL string, dst io.Writer) ([]byte, error) {
	client := s.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build package download request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download package: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download package failed with HTTP %d", resp.StatusCode)
	}

	maxBytes := s.MaxPackageBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxPackageBytes
	}
	hasher := sha256.New()
	limited := io.LimitReader(resp.Body, maxBytes+1)
	written, err := io.Copy(io.MultiWriter(dst, hasher), limited)
	if err != nil {
		return nil, fmt.Errorf("stream package to staging: %w", err)
	}
	if written > maxBytes {
		return nil, fmt.Errorf("%w: package exceeds %d byte limit", ErrInvalidPackageSpec, maxBytes)
	}
	return hasher.Sum(nil), nil
}

func validatePackageSpec(spec PackageSpec, allowInsecureHTTP bool) ([]byte, string, error) {
	if !packageNamePattern.MatchString(strings.TrimSpace(spec.Name)) {
		return nil, "", fmt.Errorf("%w: invalid package name", ErrInvalidPackageSpec)
	}
	version := strings.TrimSpace(spec.Version)
	if version == "" || len(version) > 64 || strings.ContainsAny(version, `/\`) {
		return nil, "", fmt.Errorf("%w: invalid package version", ErrInvalidPackageSpec)
	}
	if strings.TrimSpace(spec.TargetPath) == "" {
		return nil, "", fmt.Errorf("%w: target path is required", ErrInvalidPackageSpec)
	}
	parsed, err := url.Parse(strings.TrimSpace(spec.DownloadURL))
	if err != nil || parsed.Hostname() == "" || parsed.User != nil {
		return nil, "", fmt.Errorf("%w: invalid download url", ErrInvalidPackageSpec)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "https" {
		if scheme != "http" || (!allowInsecureHTTP && !isLoopbackHost(parsed.Hostname())) {
			return nil, "", fmt.Errorf("%w: download url must use https (or loopback http)", ErrInvalidPackageSpec)
		}
	}
	normalizedHex := strings.ToLower(strings.TrimSpace(spec.SHA256))
	digest, err := hex.DecodeString(normalizedHex)
	if err != nil || len(digest) != sha256.Size {
		return nil, "", fmt.Errorf("%w: sha256 must be a 64-char hex digest", ErrInvalidPackageSpec)
	}
	return digest, normalizedHex, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sanitizeFilenameToken(raw string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, strings.TrimSpace(raw))
}

func moveExistingTargetToBackup(targetPath string) (string, bool, error) {
	if _, err := os.Stat(targetPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("stat existing target: %w", err)
	}
	backupPath := targetPath + ".bak"
	_ = os.Remove(backupPath)
	if err := os.Rename(targetPath, backupPath); err != nil {
		return "", false, fmt.Errorf("move existing target to backup: %w", err)
	}
	return backupPath, true, nil
}

func activateStagedFile(stagePath, targetPath string, mode os.FileMode) error {
	if err := os.Rename(stagePath, targetPath); err == nil {
		return nil
	}
	// Fallback for cross-device staging -> target swap via temp file in target directory.
	tmpTarget, err := os.CreateTemp(filepath.Dir(targetPath), ".swap-*")
	if err != nil {
		return fmt.Errorf("create target swap file: %w", err)
	}
	tmpPath := tmpTarget.Name()
	cleanupTmp := true
	defer func() {
		_ = tmpTarget.Close()
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	src, err := os.Open(stagePath)
	if err != nil {
		return fmt.Errorf("open staged package: %w", err)
	}
	defer src.Close()
	if _, err := io.Copy(tmpTarget, src); err != nil {
		return fmt.Errorf("copy staged package to target: %w", err)
	}
	if err := tmpTarget.Close(); err != nil {
		return fmt.Errorf("close target swap file: %w", err)
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		return fmt.Errorf("chmod target swap file: %w", err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return fmt.Errorf("rename target swap file: %w", err)
	}
	cleanupTmp = false
	_ = os.Remove(stagePath)
	return nil
}

func restoreBackup(targetPath, backupPath string, hadExisting bool) error {
	if !hadExisting {
		err := os.Remove(targetPath)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if backupPath == "" {
		return fmt.Errorf("backup path missing for rollback")
	}
	if err := os.Rename(backupPath, targetPath); err != nil {
		return fmt.Errorf("restore backup %s -> %s: %w", backupPath, targetPath, err)
	}
	return nil
}
