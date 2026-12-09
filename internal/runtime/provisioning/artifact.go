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

	baseURL := fmt.Sprintf(
		"https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v%s/",
		collectorVersion,
	)

	switch osName {
	case "linux":
		return selectLinuxCollector()

	case "windows":
		archiveName := fmt.Sprintf(
			"otelcol-contrib_%s_windows_amd64.tar.gz",
			collectorVersion,
		)

		return Artifact{
			Version:          collectorVersion,
			OS:               "windows",
			Architecture:     "amd64",
			URL:              baseURL + archiveName,
			ArchiveName:      archiveName,
			ArchiveFormat:    "tar.gz",
			ArchiveSHA256:    "d8de67cf9dc3ffe928610d52b192cb029365bb42dc79a23e0586c040c83293cf",
			ArchiveSizeBytes: 101587627,
			BinaryPath:       "otelcol-contrib.exe",
			BinaryName:       "otelcol-contrib.exe",
		}, nil

	default:
		return Artifact{}, fmt.Errorf(
			"unsupported Collector operating system %q",
			platform.OS,
		)
	}
}
