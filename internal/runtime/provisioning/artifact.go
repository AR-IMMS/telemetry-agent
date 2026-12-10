package provisioning

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
)

// SelectArtifact returns the committed Collector artifact supported by platform.
func SelectArtifact(platform identity.PlatformInfo) (Artifact, error) {
	if platform.OS == "" {
		platform.OS = runtime.GOOS
	}
	if platform.Architecture == "" {
		platform.Architecture = runtime.GOARCH
	}

	osName := strings.ToLower(strings.TrimSpace(platform.OS))
	architecture := strings.ToLower(strings.TrimSpace(platform.Architecture))

	if architecture != "amd64" {
		return Artifact{}, fmt.Errorf(
			"unsupported Collector architecture %q",
			platform.Architecture,
		)
	}

	switch osName {
	case "linux":
		return selectLinuxCollector()

	case "windows":
		return selectWindowsCollector()

	default:
		return Artifact{}, fmt.Errorf(
			"unsupported Collector operating system %q",
			platform.OS,
		)
	}
}
