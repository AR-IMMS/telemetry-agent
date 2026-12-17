package provisioning

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
)

// ArtifactOptions customizes artifact URL resolution without relaxing SHA-256 checks.
type ArtifactOptions struct {
	BaseURL string
}

// SelectArtifact returns the committed Collector artifact supported by platform.
func SelectArtifact(platform identity.PlatformInfo) (Artifact, error) {
	return SelectArtifactWithOptions(platform, ArtifactOptions{})
}

// SelectArtifactWithOptions returns the pinned Collector artifact for platform,
// optionally rewriting its download URL to an air-gapped mirror base URL.
func SelectArtifactWithOptions(platform identity.PlatformInfo, opts ArtifactOptions) (Artifact, error) {
	if platform.OS == "" {
		platform.OS = runtime.GOOS
	}
	if platform.Architecture == "" {
		platform.Architecture = runtime.GOARCH
	}

	osName := strings.ToLower(strings.TrimSpace(platform.OS))
	architecture := strings.ToLower(strings.TrimSpace(platform.Architecture))

	var (
		artifact Artifact
		err      error
	)
	switch osName {
	case "linux":
		artifact, err = selectLinuxCollector(architecture)
	case "windows":
		if architecture != "amd64" {
			return Artifact{}, fmt.Errorf("unsupported Collector architecture %q", platform.Architecture)
		}
		artifact, err = selectWindowsCollector()
	default:
		return Artifact{}, fmt.Errorf("unsupported Collector operating system %q", platform.OS)
	}
	if err != nil {
		return Artifact{}, err
	}
	rewritten, err := RewriteArtifactURL(artifact.URL, artifact.ArchiveName, opts.BaseURL)
	if err != nil {
		return Artifact{}, err
	}
	artifact.URL = rewritten
	return artifact, nil
}
