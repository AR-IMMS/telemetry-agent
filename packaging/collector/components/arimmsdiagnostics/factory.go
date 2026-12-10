package arimmsdiagnostics

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/extension"
)

const (
	defaultMaxLogLines = 200
	defaultMaxBytes    = 128 * 1024
)

// ComponentType is the OTel Collector factory type for arimms_diagnostics extension.
var ComponentType = component.MustNewType("arimms_diagnostics")

// Config configures bounded diagnostics health & redacted error log collection.
type Config struct {
	MaxLogLines int    `mapstructure:"max_log_lines"`
	MaxBytes    int    `mapstructure:"max_bytes"`
	LogFile     string `mapstructure:"log_file"`
}

// Validate clamps configuration bounds.
func (c *Config) Validate() error {
	if c.MaxLogLines <= 0 || c.MaxLogLines > defaultMaxLogLines {
		c.MaxLogLines = defaultMaxLogLines
	}
	if c.MaxBytes <= 0 || c.MaxBytes > defaultMaxBytes {
		c.MaxBytes = defaultMaxBytes
	}
	return nil
}

// NewFactory creates the extension factory for arimms_diagnostics.
func NewFactory() extension.Factory {
	return extension.NewFactory(
		ComponentType,
		func() component.Config {
			return &Config{
				MaxLogLines: defaultMaxLogLines,
				MaxBytes:    defaultMaxBytes,
			}
		},
		createExtension,
		component.StabilityLevelDevelopment,
	)
}

func createExtension(_ context.Context, set extension.Settings, cfg component.Config) (extension.Extension, error) {
	typedCfg, _ := cfg.(*Config)
	if typedCfg == nil {
		typedCfg = &Config{MaxLogLines: defaultMaxLogLines, MaxBytes: defaultMaxBytes}
	}
	_ = typedCfg.Validate()
	return newDiagnosticsExtension(set.Logger, typedCfg), nil
}
