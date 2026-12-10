package arimmssnapshotprocessor

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/processor"
)

// ComponentType is the OTel Collector factory type for arimms_snapshot processor.
var ComponentType = component.MustNewType("arimms_snapshot")

// Config configures pipeline matching for arimms_snapshot processor.
type Config struct {
	Pipeline string `mapstructure:"pipeline"`
}

// NewFactory builds the non-blocking arimms_snapshot processor factory.
func NewFactory() processor.Factory {
	return processor.NewFactory(
		ComponentType,
		func() component.Config { return &Config{} },
		processor.WithTraces(createTracesProcessor, component.StabilityLevelDevelopment),
		processor.WithMetrics(createMetricsProcessor, component.StabilityLevelDevelopment),
		processor.WithLogs(createLogsProcessor, component.StabilityLevelDevelopment),
	)
}

func createTracesProcessor(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Traces) (processor.Traces, error) {
	return newTracesTap(cfg.(*Config), next), nil
}

func createMetricsProcessor(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Metrics) (processor.Metrics, error) {
	return newMetricsTap(cfg.(*Config), next), nil
}

func createLogsProcessor(_ context.Context, _ processor.Settings, cfg component.Config, next consumer.Logs) (processor.Logs, error) {
	return newLogsTap(cfg.(*Config), next), nil
}
