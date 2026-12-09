package provisioning

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

const linuxCollectorVersion = "0.1.0"
const linuxCollectorArchive = "ar-imms-otelcol_0.1.0_linux_amd64.tar.gz"

// This is installation release metadata, not a runtime capability manifest.
//
//go:embed linux_collector_release.json
var linuxCollectorRelease []byte

func selectLinuxCollector() (Artifact, error) {
	var pin struct {
		Version string `json:"version"`
		URL     string `json:"url"`
		SHA256  string `json:"archive_sha256"`
		Size    int64  `json:"archive_size_bytes"`
	}
	if err := json.Unmarshal(linuxCollectorRelease, &pin); err != nil {
		return Artifact{}, fmt.Errorf("decode Linux Collector release pin: %w", err)
	}
	u, err := url.Parse(pin.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasSuffix(u.Path, "/"+linuxCollectorArchive) || pin.Version != linuxCollectorVersion || pin.Size <= 0 || pin.Size > maxArtifactBytes || validateExpectedSHA256(pin.SHA256) != nil {
		return Artifact{}, fmt.Errorf("Linux custom Collector release is not pinned; build, verify and pin the release archive before installing")
	}
	return Artifact{Version: pin.Version, OS: "linux", Architecture: "amd64", URL: pin.URL, ArchiveName: linuxCollectorArchive, ArchiveFormat: "tar.gz", ArchiveSHA256: pin.SHA256, ArchiveSizeBytes: pin.Size, BinaryPath: "ar-imms-otelcol", BinaryName: "ar-imms-otelcol"}, nil
}
