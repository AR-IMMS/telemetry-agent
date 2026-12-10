package arimmssnapshotextension

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension"
)

// ComponentType is the OTel Collector factory type for arimms_snapshot extension.
var ComponentType = component.MustNewType("arimms_snapshot")

// Config configures the OpAMP live snapshot coordinator extension.
type Config struct{}

// NewFactory creates the extension factory for arimms_snapshot.
func NewFactory() extension.Factory {
	return extension.NewFactory(
		ComponentType,
		func() component.Config { return &Config{} },
		createExtension,
		component.StabilityLevelDevelopment,
	)
}

func createExtension(_ context.Context, set extension.Settings, _ component.Config) (extension.Extension, error) {
	return newSnapshotExtension(set.Logger), nil
}
