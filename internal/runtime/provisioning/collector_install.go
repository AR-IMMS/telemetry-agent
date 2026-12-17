package provisioning

import (
	"context"
	"fmt"
	"os"
	"strings"

	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
)

// InstallCollectorBinary ensures the pinned Collector binary is downloaded,
// SHA-256 verified, and installed under installDir without rendering local
// telemetry pipelines.
func InstallCollectorBinary(
	ctx context.Context,
	installDir string,
	platform identity.PlatformInfo,
	downloader Downloader,
) (string, error) {
	if ctx == nil || strings.TrimSpace(installDir) == "" || downloader == nil {
		return "", fmt.Errorf("Collector install context, directory, and downloader are required")
	}
	artifact, err := SelectArtifactWithOptions(platform, ArtifactOptions{
		BaseURL: ArtifactBaseURLFromContext(ctx),
	})
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return "", fmt.Errorf("create Collector install directory: %w", err)
	}
	if binaryPath, reused, err := findVerifiedInstallation(installDir, artifact); err != nil {
		return "", err
	} else if reused {
		return binaryPath, nil
	}
	return downloadAndInstall(ctx, installDir, downloader, artifact)
}

func downloadAndInstall(
	ctx context.Context,
	installDir string,
	downloader Downloader,
	artifact Artifact,
) (string, error) {
	archiveFile, err := os.CreateTemp("", "arimms-collector-*.tar.gz")
	if err != nil {
		return "", fmt.Errorf("create temporary Collector archive: %w", err)
	}
	archivePath := archiveFile.Name()
	defer os.Remove(archivePath)

	if _, err := downloadAndVerify(ctx, downloader, artifact, archiveFile); err != nil {
		_ = archiveFile.Close()
		return "", err
	}
	if err := archiveFile.Close(); err != nil {
		return "", fmt.Errorf("close temporary Collector archive: %w", err)
	}
	return installArchive(ctx, archivePath, installDir, artifact)
}
