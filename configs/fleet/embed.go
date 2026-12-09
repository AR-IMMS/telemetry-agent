package fleetconfig

import _ "embed"

// MinimalLocalYAML is merged with $REMOTE_CONFIG by opampsupervisor and
// intentionally defines no receivers, exporters, or pipelines.
//
//go:embed otel-minimal.yaml
var MinimalLocalYAML []byte

// FallbackYAML is used by opampsupervisor only when no cached or remote
// configuration is available on first startup.
//
//go:embed otel-fallback.yaml
var FallbackYAML []byte
