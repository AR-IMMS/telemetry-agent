package provisioning

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const windowsCollectorVersion = "0.2.0"
const windowsCollectorArchive = "ar-imms-otelcol_0.2.0_windows_amd64.tar.gz"

// This is installation release metadata, not a runtime capability manifest.
//
//go:embed windows_collector_release.json
var windowsCollectorRelease []byte

func selectWindowsCollector() (Artifact, error) {
	var pin struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		SHA256  string `json:"archive_sha256"`
		Size    int64  `json:"archive_size_bytes"`
	}
	if err := json.Unmarshal(windowsCollectorRelease, &pin); err != nil {
		return Artifact{}, fmt.Errorf("decode Windows Collector release pin: %w", err)
	}
	u, err := url.Parse(pin.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(u.Path, "/"+windowsCollectorArchive) || pin.Version != windowsCollectorVersion || pin.Size <= 0 || pin.Size > maxArtifactBytes || validateExpectedSHA256(pin.SHA256) != nil {
		return Artifact{}, fmt.Errorf("Windows custom Collector release is not pinned; build, verify and pin the release archive before installing")
	}
	return Artifact{Version: pin.Version, OS: "windows", Architecture: "amd64", URL: pin.URL, ArchiveName: windowsCollectorArchive, ArchiveFormat: "tar.gz", ArchiveSHA256: pin.SHA256, ArchiveSizeBytes: pin.Size, BinaryPath: "ar-imms-otelcol.exe", BinaryName: "ar-imms-otelcol.exe"}, nil
}
