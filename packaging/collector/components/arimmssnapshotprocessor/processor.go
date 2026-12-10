package arimmssnapshotprocessor

import (
	"context"

	"github.com/ar-imms/telemetry-agent/collector/components/arimmssnapshotextension"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

const maxTapItemBytes = 128 * 1024

type baseTap struct {
	pipeline string
	sink     arimmssnapshotextension.TapSink
}

func (b *baseTap) Start(_ context.Context, host component.Host) error {
	if host == nil {
		return nil
	}
	for _, ext := range host.GetExtensions() {
		if sink, ok := ext.(arimmssnapshotextension.TapSink); ok {
			b.sink = sink
			break
		}
	}
	return nil
}

func (b *baseTap) Shutdown(context.Context) error { return nil }

func (b *baseTap) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (b *baseTap) tap(signal string, marshalFn func() ([]byte, error)) {
	if b.sink == nil || !b.sink.HasActiveSessions() {
		return
	}
	raw, err := marshalFn()
	if err != nil || len(raw) == 0 || len(raw) > maxTapItemBytes {
		return
	}
	pName := b.pipeline
	if pName == "" {
		pName = signal
	}
	b.sink.OfferSample(pName, signal, raw)
}

type tracesTap struct {
	baseTap
	next      consumer.Traces
	marshaler ptrace.JSONMarshaler
}

func newTracesTap(cfg *Config, next consumer.Traces) *tracesTap {
	p := ""
	if cfg != nil {
		p = cfg.Pipeline
	}
	return &tracesTap{baseTap: baseTap{pipeline: p}, next: next}
}

func (t *tracesTap) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	t.tap("traces", func() ([]byte, error) { return t.marshaler.MarshalTraces(td) })
	return t.next.ConsumeTraces(ctx, td)
}

type metricsTap struct {
	baseTap
	next      consumer.Metrics
	marshaler pmetric.JSONMarshaler
}

func newMetricsTap(cfg *Config, next consumer.Metrics) *metricsTap {
	p := ""
	if cfg != nil {
		p = cfg.Pipeline
	}
	return &metricsTap{baseTap: baseTap{pipeline: p}, next: next}
}

func (m *metricsTap) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	m.tap("metrics", func() ([]byte, error) { return m.marshaler.MarshalMetrics(md) })
	return m.next.ConsumeMetrics(ctx, md)
}

type logsTap struct {
	baseTap
	next      consumer.Logs
	marshaler plog.JSONMarshaler
}

func newLogsTap(cfg *Config, next consumer.Logs) *logsTap {
	p := ""
	if cfg != nil {
		p = cfg.Pipeline
	}
	return &logsTap{baseTap: baseTap{pipeline: p}, next: next}
}

func (l *logsTap) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	l.tap("logs", func() ([]byte, error) { return l.marshaler.MarshalLogs(ld) })
	return l.next.ConsumeLogs(ctx, ld)
}
