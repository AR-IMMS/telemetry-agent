package arimmspreviewreceiver

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
)

// ComponentType is the OTel Collector factory type for zero-network file preview input.
var ComponentType = component.MustNewType("arimms_preview_in")

// Config configures the zero-network ephemeral preview receiver.
type Config struct {
	InputPath      string `mapstructure:"input_path"`
	DoneMarkerPath string `mapstructure:"done_marker_path"`
	Signal         string `mapstructure:"signal"`
}

// NewFactory constructs the arimms_preview_in receiver factory.
func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		ComponentType,
		func() component.Config { return &Config{} },
		receiver.WithTraces(createTracesReceiver, component.StabilityLevelDevelopment),
		receiver.WithMetrics(createMetricsReceiver, component.StabilityLevelDevelopment),
		receiver.WithLogs(createLogsReceiver, component.StabilityLevelDevelopment),
	)
}

func createTracesReceiver(_ context.Context, _ receiver.Settings, cfg component.Config, next consumer.Traces) (receiver.Traces, error) {
	return newPreviewReceiver(cfg.(*Config), next, nil, nil), nil
}

func createMetricsReceiver(_ context.Context, _ receiver.Settings, cfg component.Config, next consumer.Metrics) (receiver.Metrics, error) {
	return newPreviewReceiver(cfg.(*Config), nil, next, nil), nil
}

func createLogsReceiver(_ context.Context, _ receiver.Settings, cfg component.Config, next consumer.Logs) (receiver.Logs, error) {
	return newPreviewReceiver(cfg.(*Config), nil, nil, next), nil
}
