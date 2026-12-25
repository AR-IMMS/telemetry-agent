package provisioning

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// PinnedCollectorVersion is the single source of truth for the pinned custom
// ar-imms-otelcol release version installed by provisioning on all platforms.
const PinnedCollectorVersion = "0.2.0"

// This is installation release metadata, not a runtime capability manifest.
//
//go:embed linux_collector_release.json
var linuxCollectorRelease []byte

type linuxCollectorReleasePin struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"archive_sha256"`
	Size    int64  `json:"archive_size_bytes"`
	Arm64   *struct {
		URL    string `json:"url"`
		SHA256 string `json:"archive_sha256"`
		Size   int64  `json:"archive_size_bytes"`
	} `json:"arm64,omitempty"`
}

func selectLinuxCollector(architecture string) (Artifact, error) {
	var pin linuxCollectorReleasePin
	if err := json.Unmarshal(linuxCollectorRelease, &pin); err != nil {
		return Artifact{}, fmt.Errorf("decode Linux Collector release pin: %w", err)
	}
	switch architecture {
	case "amd64":
		archive := fmt.Sprintf("ar-imms-otelcol_%s_linux_amd64.tar.gz", PinnedCollectorVersion)
		u, err := url.Parse(pin.URL)
		if err != nil || !isAllowedArtifactURL(u) || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(u.Path, "/"+archive) || pin.Version != PinnedCollectorVersion || pin.Size <= 0 || pin.Size > maxArtifactBytes || validateExpectedSHA256(pin.SHA256) != nil {
			return Artifact{}, fmt.Errorf("Linux custom Collector release is not pinned; build, verify and pin the release archive before installing")
		}
		return Artifact{Version: pin.Version, OS: "linux", Architecture: "amd64", URL: pin.URL, ArchiveName: archive, ArchiveFormat: "tar.gz", ArchiveSHA256: pin.SHA256, ArchiveSizeBytes: pin.Size, BinaryPath: "ar-imms-otelcol", BinaryName: "ar-imms-otelcol"}, nil
	case "arm64":
		archive := fmt.Sprintf("ar-imms-otelcol_%s_linux_arm64.tar.gz", PinnedCollectorVersion)
		rawURL := fmt.Sprintf("https://github.com/AR-IMMS/telemetry-agent/releases/download/collector-v%s/%s", PinnedCollectorVersion, archive)
		rawSHA := strings.TrimSpace(os.Getenv("AR_IMMS_COLLECTOR_ARM64_SHA256"))
		var size int64
		if pin.Arm64 != nil {
			if strings.TrimSpace(pin.Arm64.URL) != "" {
				rawURL = strings.TrimSpace(pin.Arm64.URL)
			}
			if rawSHA == "" {
				rawSHA = strings.TrimSpace(pin.Arm64.SHA256)
			}
			size = pin.Arm64.Size
		}
		if envURL := strings.TrimSpace(os.Getenv("AR_IMMS_COLLECTOR_ARM64_URL")); envURL != "" {
			rawURL = envURL
		}
		if envSize := strings.TrimSpace(os.Getenv("AR_IMMS_COLLECTOR_ARM64_SIZE_BYTES")); envSize != "" {
			if parsedSize, parseErr := strconv.ParseInt(envSize, 10, 64); parseErr == nil {
				size = parsedSize
			}
		}
		u, err := url.Parse(rawURL)
		if err != nil || !isAllowedArtifactURL(u) || u.RawQuery != "" || u.Fragment != "" || validateExpectedSHA256(rawSHA) != nil || size < 0 || size > maxArtifactBytes {
			return Artifact{}, fmt.Errorf("Linux arm64 Collector release is not pinned; set AR_IMMS_COLLECTOR_ARM64_SHA256 or build with collector-release workflow")
		}
		return Artifact{Version: PinnedCollectorVersion, OS: "linux", Architecture: "arm64", URL: rawURL, ArchiveName: archive, ArchiveFormat: "tar.gz", ArchiveSHA256: strings.ToLower(rawSHA), ArchiveSizeBytes: size, BinaryPath: "ar-imms-otelcol", BinaryName: "ar-imms-otelcol"}, nil
	default:
		return Artifact{}, fmt.Errorf("unsupported Collector architecture %q", architecture)
	}
}
