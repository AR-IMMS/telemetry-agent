package arimmspreviewexporter

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

const defaultMaxBytes = 256 * 1024

type previewExporter struct {
	outputPath string
	maxBytes   int
	mu         sync.Mutex
	items      []json.RawMessage
	totalBytes int
}

func newPreviewExporter(cfg *Config) *previewExporter {
	outPath := ""
	maxB := defaultMaxBytes
	if cfg != nil {
		outPath = cfg.OutputPath
		if cfg.MaxBytes > 0 {
			maxB = cfg.MaxBytes
		}
	}
	return &previewExporter{outputPath: outPath, maxBytes: maxB}
}

func (e *previewExporter) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (e *previewExporter) Start(context.Context, component.Host) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.items = []json.RawMessage{}
	return e.flushLocked()
}

func (e *previewExporter) Shutdown(context.Context) error {
	return nil
}

func (e *previewExporter) ConsumeTraces(_ context.Context, td ptrace.Traces) error {
	raw, err := (&ptrace.JSONMarshaler{}).MarshalTraces(td)
	if err != nil {
		return err
	}
	return e.appendAndFlush(raw)
}

func (e *previewExporter) ConsumeMetrics(_ context.Context, md pmetric.Metrics) error {
	raw, err := (&pmetric.JSONMarshaler{}).MarshalMetrics(md)
	if err != nil {
		return err
	}
	return e.appendAndFlush(raw)
}

func (e *previewExporter) ConsumeLogs(_ context.Context, ld plog.Logs) error {
	raw, err := (&plog.JSONMarshaler{}).MarshalLogs(ld)
	if err != nil {
		return err
	}
	return e.appendAndFlush(raw)
}

func (e *previewExporter) appendAndFlush(raw []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.totalBytes+len(raw) > e.maxBytes {
		return fmt.Errorf("preview output exceeds limit of %d bytes", e.maxBytes)
	}
	e.totalBytes += len(raw)
	e.items = append(e.items, json.RawMessage(append([]byte(nil), raw...)))
	return e.flushLocked()
}

func (e *previewExporter) flushLocked() error {
	if e.outputPath == "" {
		return fmt.Errorf("output_path is required")
	}
	encoded, err := json.Marshal(e.items)
	if err != nil {
		return err
	}
	tmp := e.outputPath + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, e.outputPath)
}
