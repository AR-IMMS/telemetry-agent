package arimmspreviewexporter

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter"
)

// ComponentType is the OTel Collector factory type for zero-network file preview output.
var ComponentType = component.MustNewType("arimms_preview_out")

// Config configures the ephemeral preview output writer.
type Config struct {
	OutputPath string `mapstructure:"output_path"`
	MaxBytes   int    `mapstructure:"max_bytes"`
}

// NewFactory builds the arimms_preview_out exporter factory.
func NewFactory() exporter.Factory {
	return exporter.NewFactory(
		ComponentType,
		func() component.Config { return &Config{MaxBytes: 256 * 1024} },
		exporter.WithTraces(createTracesExporter, component.StabilityLevelDevelopment),
		exporter.WithMetrics(createMetricsExporter, component.StabilityLevelDevelopment),
		exporter.WithLogs(createLogsExporter, component.StabilityLevelDevelopment),
	)
}

func createTracesExporter(_ context.Context, _ exporter.Settings, cfg component.Config) (exporter.Traces, error) {
	return newPreviewExporter(cfg.(*Config)), nil
}

func createMetricsExporter(_ context.Context, _ exporter.Settings, cfg component.Config) (exporter.Metrics, error) {
	return newPreviewExporter(cfg.(*Config)), nil
}

func createLogsExporter(_ context.Context, _ exporter.Settings, cfg component.Config) (exporter.Logs, error) {
	return newPreviewExporter(cfg.(*Config)), nil
}
