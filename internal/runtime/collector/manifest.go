package collectorruntime

import (
	"fmt"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	"github.com/ar-imms/telemetry-agent/internal/runtime/bootstrap"
)

const manifestVersion = "ar-imms-runtime-artifacts-v5"

const windowsManifestDigest = "d8de67cf9dc3ffe928610d52b192cb029365bb42dc79a23e0586c040c83293cf"

// StaticCatalogEntries declares generic receiver mappings for the pinned
// platform distributions. CI verifies each entry against each exact archive.
var staticCatalogEntries = []Capability{
	{ID: "otel.receiver.otlp.metrics", NativeName: "otlp", Kind: "receiver", OS: []string{"linux", "windows"}, Signals: []string{"metrics"}, Pipeline: "metrics"},
	{ID: "otel.receiver.otlp.logs", NativeName: "otlp", Kind: "receiver", OS: []string{"linux", "windows"}, Signals: []string{"logs"}, Pipeline: "logs"},
	{ID: "otel.receiver.otlp.traces", NativeName: "otlp", Kind: "receiver", OS: []string{"linux", "windows"}, Signals: []string{"traces"}, Pipeline: "traces"},
	{ID: "otel.receiver.prometheus.metrics", NativeName: "prometheus", Kind: "receiver", OS: []string{"linux", "windows"}, Signals: []string{"metrics"}, Pipeline: "metrics"},
	// Redis is enabled for Linux and Windows amd64 after artifact inventory and
	// native candidate validation against both exact shipped binaries.
	{ID: "otel.receiver.redis.metrics", NativeName: "redis", Kind: "receiver", OS: []string{"linux", "windows"}, Signals: []string{"metrics"}, Pipeline: "metrics"},
	// PostgreSQL and Prometheus are enabled after artifact inventory and native
	// candidate validation against both exact shipped binaries.
	{ID: "otel.receiver.postgresql.metrics", NativeName: "postgresql", Kind: "receiver", OS: []string{"linux", "windows"}, Signals: []string{"metrics"}, Pipeline: "metrics"},
}

// StaticCatalog returns the reviewed manifest for an exact platform artifact.
// No runtime component inventory is inspected. CI verifies every declared
// entry against the exact archive selected for each supported platform.
func StaticCatalog(platform identity.PlatformInfo) (Catalog, error) {
	artifact, err := bootstrap.SelectArtifact(platform)
	if err != nil {
		return Catalog{}, err
	}
	if artifact.OS == "windows" && (artifact.Version != "0.160.0" || artifact.ArchiveSHA256 != windowsManifestDigest) {
		return Catalog{}, fmt.Errorf("pinned Windows Collector artifact does not match capability manifest")
	}
	if artifact.OS == "linux" && (artifact.Version != "0.1.0" || artifact.BinaryName != "ar-imms-otelcol") {
		return Catalog{}, fmt.Errorf("pinned Linux Collector artifact does not match capability manifest")
	}
	return NewCatalog(artifact.Version, manifestVersion, staticCatalogEntriesForPlatform(artifact.OS))
}

func staticCatalogEntriesForPlatform(osName string) []Capability {
	entries := make([]Capability, 0, len(staticCatalogEntries))
	for _, entry := range staticCatalogEntries {
		for _, supportedOS := range entry.OS {
			if supportedOS == osName {
				entries = append(entries, entry)
				break
			}
		}
	}
	return entries
}
