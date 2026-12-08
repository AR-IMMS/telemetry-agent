package arimmspreviewreceiver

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

type previewReceiver struct {
	cfg     *Config
	traces  consumer.Traces
	metrics consumer.Metrics
	logs    consumer.Logs
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func newPreviewReceiver(cfg *Config, t consumer.Traces, m consumer.Metrics, l consumer.Logs) *previewReceiver {
	if cfg == nil {
		cfg = &Config{}
	}
	return &previewReceiver{cfg: cfg, traces: t, metrics: m, logs: l}
}

func (r *previewReceiver) Start(_ context.Context, _ component.Host) error {
	runCtx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		_ = r.runOnce(runCtx)
	}()
	return nil
}

func (r *previewReceiver) Shutdown(_ context.Context) error {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	return nil
}

func (r *previewReceiver) runOnce(ctx context.Context) error {
	if r.cfg.InputPath == "" {
		return fmt.Errorf("input_path is required")
	}
	raw, err := os.ReadFile(r.cfg.InputPath)
	if err != nil {
		return err
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}

	switch r.cfg.Signal {
	case "traces", "":
		if r.traces != nil {
			unm := ptrace.JSONUnmarshaler{}
			for _, item := range items {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				td, uErr := unm.UnmarshalTraces(item)
				if uErr != nil {
					return uErr
				}
				if cErr := r.traces.ConsumeTraces(ctx, td); cErr != nil {
					return cErr
				}
			}
		}
	case "metrics":
		if r.metrics != nil {
			unm := pmetric.JSONUnmarshaler{}
			for _, item := range items {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				md, uErr := unm.UnmarshalMetrics(item)
				if uErr != nil {
					return uErr
				}
				if cErr := r.metrics.ConsumeMetrics(ctx, md); cErr != nil {
					return cErr
				}
			}
		}
	case "logs":
		if r.logs != nil {
			unm := plog.JSONUnmarshaler{}
			for _, item := range items {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				ld, uErr := unm.UnmarshalLogs(item)
				if uErr != nil {
					return uErr
				}
				if cErr := r.logs.ConsumeLogs(ctx, ld); cErr != nil {
					return cErr
				}
			}
		}
	}

	if r.cfg.DoneMarkerPath != "" {
		tmp := r.cfg.DoneMarkerPath + ".tmp"
		if err := os.WriteFile(tmp, []byte("done\n"), 0o600); err == nil {
			_ = os.Rename(tmp, r.cfg.DoneMarkerPath)
		}
	}
	_, _ = os.Stdout.WriteString("ARIMMS_PREVIEW_DONE\n")
	return nil
}
