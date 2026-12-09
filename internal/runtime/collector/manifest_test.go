package collectorruntime

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	definitionapp "github.com/ar-imms/telemetry-agent/internal/monitoring/profiles/definitions/application"
	redisprofile "github.com/ar-imms/telemetry-agent/internal/monitoring/profiles/definitions/redis"
	"github.com/ar-imms/telemetry-agent/internal/runtime/bootstrap"
	"github.com/ar-imms/telemetry-agent/internal/runtime/collector/contracts"
	"gopkg.in/yaml.v3"
)

func TestStaticManifestIsBoundToPinnedPlatformArtifacts(t *testing.T) {
	for _, platform := range []identity.PlatformInfo{{OS: "linux", Architecture: "amd64"}, {OS: "windows", Architecture: "amd64"}} {
		artifact, err := bootstrap.SelectArtifact(platform)
		if err != nil {
			t.Fatal(err)
		}
		if len(artifact.ArchiveSHA256) != 64 {
			t.Fatalf("manifest does not match %s artifact %s", artifact.OS, artifact.ArchiveSHA256)
		}
		catalog, err := StaticCatalog(platform)
		if err != nil {
			t.Fatal(err)
		}
		if catalog.version != artifact.Version || catalog.manifestVersion != manifestVersion {
			t.Fatalf("catalog pin = %s/%s", catalog.version, catalog.manifestVersion)
		}
		if len(catalog.Manifest()) == 0 {
			t.Fatalf("catalog for %s has no declared capabilities", artifact.OS)
		}
	}
}

func TestStaticManifestRejectsDuplicateAndMalformedEntries(t *testing.T) {
	entry := Capability{ID: "duplicate", NativeName: "otlp", Kind: "receiver", OS: []string{"linux"}, Signals: []string{"metrics"}, Pipeline: "metrics"}
	if _, err := NewCatalog("0.160.0", "test", []Capability{entry, entry}); !errors.Is(err, ErrInvalidCatalog) {
		t.Fatalf("duplicate entry error=%v", err)
	}
	entry.ID = "Bad ID"
	if _, err := NewCatalog("0.160.0", "test", []Capability{entry}); !errors.Is(err, ErrInvalidCatalog) {
		t.Fatalf("malformed entry error=%v", err)
	}
}

func TestStaticManifestMatchesActualCollectorBinaryWhenProvided(t *testing.T) {
	binary := os.Getenv("OTELCOL_CONTRIB_BINARY")
	if binary == "" {
		t.Skip("exact platform Collector artifact is not available in this test environment")
	}
	artifact, err := bootstrap.SelectArtifact(identity.PlatformInfo{OS: runtime.GOOS, Architecture: runtime.GOARCH})
	if err != nil {
		t.Fatal(err)
	}
	expectedArtifact := artifact.ArchiveSHA256
	moduleVersion := "0.160.0"
	if runtime.GOOS == "linux" {
		moduleVersion = "0.165.0"
	}
	if got := os.Getenv("OTELCOL_ARTIFACT_SHA256"); got != expectedArtifact {
		t.Fatalf("Collector archive checksum evidence=%q, want %q", got, expectedArtifact)
	}
	output, err := exec.Command(binary, "components").Output()
	if err != nil {
		t.Fatalf("Collector components probe: %v", err)
	}
	var inventory struct {
		BuildInfo struct {
			Version string `yaml:"version"`
		} `yaml:"buildinfo"`
		Receivers []struct {
			Name   string `yaml:"name"`
			Module string `yaml:"module"`
		} `yaml:"receivers"`
		Processors []struct {
			Name string `yaml:"name"`
		} `yaml:"processors"`
		Exporters []struct {
			Name string `yaml:"name"`
		} `yaml:"exporters"`
		Connectors []struct {
			Name string `yaml:"name"`
		} `yaml:"connectors"`
	}
	if err := yaml.Unmarshal(output, &inventory); err != nil {
		t.Fatalf("decode Collector components output: %v", err)
	}
	if inventory.BuildInfo.Version != artifact.Version {
		t.Fatalf("Collector version=%q, want %s", inventory.BuildInfo.Version, artifact.Version)
	}
	available := map[string]bool{}
	modules := map[string]string{}
	for _, c := range inventory.Receivers {
		available["receiver/"+c.Name] = true
		modules["receiver/"+c.Name] = c.Module
	}
	for _, c := range inventory.Processors {
		available["processor/"+c.Name] = true
	}
	for _, c := range inventory.Exporters {
		available["exporter/"+c.Name] = true
	}
	for _, c := range inventory.Connectors {
		available["connector/"+c.Name] = true
	}
	for _, entry := range staticCatalogEntriesForPlatform(runtime.GOOS) {
		if !available[entry.Kind+"/"+entry.NativeName] {
			t.Errorf("manifest component %s/%s absent from pinned binary", entry.Kind, entry.NativeName)
		}
	}
	if catalogHasCapability(staticCatalogEntriesForPlatform(runtime.GOOS), "otel.receiver.redis.metrics") && !strings.Contains(modules["receiver/redis"], "receiver/redisreceiver v"+moduleVersion) {
		t.Fatalf("Redis receiver module identity=%q, want receiver/redisreceiver v%s", modules["receiver/redis"], moduleVersion)
	}
	if catalogHasCapability(staticCatalogEntriesForPlatform(runtime.GOOS), "otel.receiver.postgresql.metrics") && !strings.Contains(modules["receiver/postgresql"], "receiver/postgresqlreceiver v"+moduleVersion) {
		t.Fatalf("PostgreSQL receiver module identity=%q, want receiver/postgresqlreceiver v%s", modules["receiver/postgresql"], moduleVersion)
	}
	if catalogHasCapability(staticCatalogEntriesForPlatform(runtime.GOOS), "otel.receiver.prometheus.metrics") && !strings.Contains(modules["receiver/prometheus"], "receiver/prometheusreceiver v"+moduleVersion) {
		t.Fatalf("Prometheus receiver module identity=%q, want receiver/prometheusreceiver v%s", modules["receiver/prometheus"], moduleVersion)
	}
}

func TestRedisCapabilityIsEnabledOnlyForVerifiedArtifactPlatforms(t *testing.T) {
	windows, err := StaticCatalog(identity.PlatformInfo{OS: "windows", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if !catalogHasCapability(windows.Manifest(), "otel.receiver.redis.metrics") {
		t.Fatal("verified Windows catalog is missing the Redis metrics receiver")
	}

	linux, err := StaticCatalog(identity.PlatformInfo{OS: "linux", Architecture: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if !catalogHasCapability(linux.Manifest(), "otel.receiver.redis.metrics") {
		t.Fatal("verified Linux catalog is missing the Redis metrics receiver")
	}
}

func TestPostgreSQLAndPrometheusCapabilitiesAreEnabledForPinnedPlatforms(t *testing.T) {
	for _, platform := range []identity.PlatformInfo{{OS: "windows", Architecture: "amd64"}, {OS: "linux", Architecture: "amd64"}} {
		catalog, err := StaticCatalog(platform)
		if err != nil {
			t.Fatal(err)
		}
		for _, capability := range []string{"otel.receiver.postgresql.metrics", "otel.receiver.prometheus.metrics"} {
			if !catalogHasCapability(catalog.Manifest(), capability) {
				t.Errorf("%s catalog is missing %s", platform.OS, capability)
			}
		}
	}
}

func TestStaticCatalogRejectsUnsupportedArchitecture(t *testing.T) {
	if _, err := StaticCatalog(identity.PlatformInfo{OS: "linux", Architecture: "arm64"}); err == nil {
		t.Fatal("StaticCatalog() error = nil for an artifact without pinned evidence")
	}
}

func catalogHasCapability(entries []Capability, id string) bool {
	for _, entry := range entries {
		if entry.ID == id {
			return true
		}
	}
	return false
}

func TestRedisCandidateNativeValidationWhenPinnedArtifactProvided(t *testing.T) {
	binary := os.Getenv("OTELCOL_CONTRIB_BINARY")
	if binary == "" {
		t.Skip("exact pinned Collector binary is not available in this test environment")
	}
	platformKey := runtime.GOOS + "/" + runtime.GOARCH
	artifact, err := bootstrap.SelectArtifact(identity.PlatformInfo{OS: runtime.GOOS, Architecture: runtime.GOARCH})
	if err != nil {
		t.Fatal(err)
	}
	expectedChecksum := artifact.ArchiveSHA256
	if got := os.Getenv("OTELCOL_ARTIFACT_SHA256"); got != expectedChecksum {
		t.Fatalf("Collector archive checksum evidence=%q, want %q", got, expectedChecksum)
	}
	definition := redisprofile.Definition()
	registry, err := definitionapp.NewRegistry(definition)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := definitionapp.NewResolver(registry).Resolve(definitionapp.ResolveInput{
		DefinitionID: definition.ID, Version: definition.Version,
		Enabled: true, Settings: map[string]any{"endpoint": "127.0.0.1:6379"},
	})
	if err != nil {
		t.Fatal(err)
	}
	input := testInput(t)
	input.Platform = identity.PlatformInfo{OS: runtime.GOOS, Architecture: runtime.GOARCH}
	catalog, err := StaticCatalog(input.Platform)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := NewCompiler(catalog).Compile(input, []contracts.ResolvedContribution{{InstanceID: "redis-e2e", Contribution: resolved.Contribution}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateCandidate(context.Background(), bootstrap.OSCommandRunner{}, binary, candidate, nil); err != nil {
		t.Fatalf("pinned %s Collector rejected Redis candidate: %v", platformKey, err)
	}
}
