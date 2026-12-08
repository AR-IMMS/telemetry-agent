package components_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ar-imms/telemetry-agent/collector/components/arimmsdiagnostics"
	"github.com/ar-imms/telemetry-agent/collector/components/arimmspreviewexporter"
	"github.com/ar-imms/telemetry-agent/collector/components/arimmspreviewreceiver"
	"github.com/ar-imms/telemetry-agent/collector/components/arimmssnapshotextension"
	"github.com/ar-imms/telemetry-agent/collector/components/arimmssnapshotprocessor"
	"github.com/open-telemetry/opamp-go/client/types"
	"github.com/open-telemetry/opamp-go/protobufs"
	"github.com/open-telemetry/opentelemetry-collector-contrib/extension/opampcustommessages"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componentstatus"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensioncapabilities"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/receiver"
)

type fakeOpAMPRegistry struct {
	component.StartFunc
	component.ShutdownFunc
	in  chan *protobufs.CustomMessage
	out chan []byte
}

func newFakeOpAMPRegistry() *fakeOpAMPRegistry {
	return &fakeOpAMPRegistry{
		in:  make(chan *protobufs.CustomMessage, 4),
		out: make(chan []byte, 4),
	}
}

func (f *fakeOpAMPRegistry) Register(cap string, _ ...opampcustommessages.CustomCapabilityRegisterOption) (opampcustommessages.CustomCapabilityHandler, error) {
	if cap != arimmssnapshotextension.Capability && cap != arimmsdiagnostics.Capability {
		panic("unexpected capability " + cap)
	}
	return f, nil
}
func (f *fakeOpAMPRegistry) Message() <-chan *protobufs.CustomMessage { return f.in }
func (f *fakeOpAMPRegistry) Unregister()                              { close(f.in) }
func (f *fakeOpAMPRegistry) SendMessage(_ string, data []byte) (chan struct{}, error) {
	f.out <- append([]byte(nil), data...)
	ch := make(chan struct{})
	close(ch)
	return ch, nil
}

var _ opampcustommessages.CustomCapabilityRegistry = (*fakeOpAMPRegistry)(nil)

var _ = types.ErrCustomMessagePending // keep types import verified

type fakeHost struct {
	exts map[component.ID]component.Component
}

func (h fakeHost) GetExtensions() map[component.ID]component.Component {
	return h.exts
}

type spyTracesNext struct {
	count atomic.Int32
}

func (s *spyTracesNext) Capabilities() consumer.Capabilities { return consumer.Capabilities{} }
func (s *spyTracesNext) ConsumeTraces(context.Context, ptrace.Traces) error {
	s.count.Add(1)
	return nil
}

func TestSnapshotExtensionAndNonBlockingProcessor(t *testing.T) {
	extFactory := arimmssnapshotextension.NewFactory()
	extComp, err := extFactory.Create(context.Background(), extension.Settings{ID: component.NewID(arimmssnapshotextension.ComponentType)}, extFactory.CreateDefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	reg := newFakeOpAMPRegistry()
	host := fakeHost{exts: map[component.ID]component.Component{
		component.MustNewID("opamp"):           reg,
		component.MustNewID("arimms_snapshot"): extComp,
	}}
	if err := extComp.Start(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = extComp.Shutdown(context.Background()) }()

	next := &spyTracesNext{}
	procFactory := arimmssnapshotprocessor.NewFactory()
	procComp, err := procFactory.CreateTraces(context.Background(), processor.Settings{ID: component.MustNewID("arimms_snapshot")}, procFactory.CreateDefaultConfig(), next)
	if err != nil {
		t.Fatal(err)
	}
	if err := procComp.Start(context.Background(), host); err != nil {
		t.Fatal(err)
	}

	// Send capture request with max_items=1.
	reqBytes, _ := json.Marshal(map[string]any{
		"correlation_id": "corr-1",
		"pipeline":       "traces",
		"max_items":      1,
		"max_bytes":      65536,
		"timeout_ms":     1000,
	})
	reg.in <- &protobufs.CustomMessage{Capability: arimmssnapshotextension.Capability, Type: arimmssnapshotextension.RequestType, Data: reqBytes}
	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if extComp.(arimmssnapshotextension.TapSink).HasActiveSessions() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !extComp.(arimmssnapshotextension.TapSink).HasActiveSessions() {
		t.Fatal("snapshot extension did not activate capture session in time")
	}

	// Push 3 trace batches; ALL 3 must reach next consumer even after session buffer fills at 1.
	for i := 0; i < 3; i++ {
		td := ptrace.NewTraces()
		td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName("probe")
		if err := procComp.ConsumeTraces(context.Background(), td); err != nil {
			t.Fatal(err)
		}
	}
	if next.count.Load() != 3 {
		t.Fatalf("expected all 3 batches delivered to main pipeline, got %d", next.count.Load())
	}

	select {
	case respRaw := <-reg.out:
		var parsed struct {
			CorrelationID string            `json:"correlation_id"`
			Signal        string            `json:"signal"`
			Items         []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(respRaw, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.CorrelationID != "corr-1" || parsed.Signal != "traces" || len(parsed.Items) != 1 {
			t.Fatalf("unexpected snapshot response: %+v", parsed)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for capture response")
	}
}

func TestPreviewFileReceiverAndExporterRoundTrip(t *testing.T) {
	dir := t.TempDir()
	inPath := filepath.Join(dir, "input.json")
	outPath := filepath.Join(dir, "output.json")
	donePath := filepath.Join(dir, "done.marker")

	td := ptrace.NewTraces()
	s := td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty()
	s.SetName("preview-span")
	s.Attributes().PutStr("user.email", "alice@example.com")
	rawSpan, err := (&ptrace.JSONMarshaler{}).MarshalTraces(td)
	if err != nil {
		t.Fatal(err)
	}
	inBytes, _ := json.Marshal([]json.RawMessage{json.RawMessage(rawSpan)})
	if err := os.WriteFile(inPath, inBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	expFactory := arimmspreviewexporter.NewFactory()
	expComp, err := expFactory.CreateTraces(context.Background(), exporter.Settings{ID: component.MustNewID("arimms_preview_out")}, &arimmspreviewexporter.Config{
		OutputPath: outPath,
		MaxBytes:   256 * 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := expComp.Start(context.Background(), fakeHost{}); err != nil {
		t.Fatal(err)
	}

	rcvFactory := arimmspreviewreceiver.NewFactory()
	rcvComp, err := rcvFactory.CreateTraces(context.Background(), receiver.Settings{ID: component.MustNewID("arimms_preview_in")}, &arimmspreviewreceiver.Config{
		InputPath:      inPath,
		DoneMarkerPath: donePath,
		Signal:         "traces",
	}, expComp)
	if err != nil {
		t.Fatal(err)
	}
	if err := rcvComp.Start(context.Background(), fakeHost{}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rcvComp.Shutdown(context.Background()) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(donePath); err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, err := os.Stat(donePath); err != nil {
		t.Fatalf("expected done marker at %s: %v", donePath, err)
	}
	outBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	var outItems []json.RawMessage
	if err := json.Unmarshal(outBytes, &outItems); err != nil || len(outItems) != 1 {
		t.Fatalf("expected 1 output item, got len=%d err=%v", len(outItems), err)
	}
}

func TestDiagnosticsExtensionHealthRingBufferAndRedaction(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "agent.log")
	seedLog := "2026-12-09T00:00:01Z\terror\texporter/otlp_http\tExporting failed authorization=Bearer tail-secret-token api_key=sk_tail_999\n"
	if err := os.WriteFile(logFile, []byte(seedLog), 0o600); err != nil {
		t.Fatal(err)
	}

	diagFactory := arimmsdiagnostics.NewFactory()
	diagCfg := diagFactory.CreateDefaultConfig().(*arimmsdiagnostics.Config)
	diagCfg.LogFile = logFile
	extComp, err := diagFactory.Create(context.Background(), extension.Settings{ID: component.NewID(arimmsdiagnostics.ComponentType)}, diagCfg)
	if err != nil {
		t.Fatal(err)
	}
	watcher, ok := extComp.(extensioncapabilities.ComponentStatusWatcher)
	if !ok {
		t.Fatal("arimms_diagnostics does not implement extensioncapabilities.ComponentStatusWatcher")
	}

	reg := newFakeOpAMPRegistry()
	host := fakeHost{exts: map[component.ID]component.Component{
		component.MustNewID("opamp"):              reg,
		component.MustNewID("arimms_diagnostics"): extComp,
	}}
	if err := extComp.Start(context.Background(), host); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = extComp.Shutdown(context.Background()) }()

	// Emit >200 error events containing secrets so ring buffer bounds (<=200) and redaction are both exercised.
	expID := componentstatus.NewInstanceID(component.MustNewID("otlp_http"), component.KindExporter)
	for i := 0; i < 225; i++ {
		watcher.Changed(expID, componentstatus.NewRecoverableErrorEvent(
			fmt.Errorf("dial tcp 127.0.0.1:19999 failed line=%d Bearer secret-tok-%d password=dbpass_%d", i, i, i),
		))
	}

	reqBytes, _ := json.Marshal(map[string]any{
		"correlation_id": "diag-corr-1",
		"max_log_lines":  200,
		"max_bytes":      131072,
	})
	reg.in <- &protobufs.CustomMessage{Capability: arimmsdiagnostics.Capability, Type: arimmsdiagnostics.RequestType, Data: reqBytes}

	select {
	case respRaw := <-reg.out:
		var parsed struct {
			CorrelationID     string `json:"correlation_id"`
			OverallHealthy    bool   `json:"overall_healthy"`
			StartTimeUnixNano uint64 `json:"start_time_unix_nano"`
			Truncated         bool   `json:"truncated"`
			Redacted          bool   `json:"redacted"`
			ComponentsHealth  []struct {
				ComponentID string `json:"component_id"`
				Kind        string `json:"kind"`
				Status      string `json:"status"`
				Healthy     bool   `json:"healthy"`
				LastError   string `json:"last_error"`
			} `json:"components_health"`
			ErrorLogs []string `json:"error_logs"`
		}
		if err := json.Unmarshal(respRaw, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.CorrelationID != "diag-corr-1" || parsed.OverallHealthy || !parsed.Redacted || !parsed.Truncated {
			t.Fatalf("unexpected diagnostics summary: %+v", parsed)
		}
		if parsed.StartTimeUnixNano == 0 || len(parsed.ErrorLogs) > 200 || len(parsed.ErrorLogs) == 0 {
			t.Fatalf("unexpected bounds: start=%d logs=%d", parsed.StartTimeUnixNano, len(parsed.ErrorLogs))
		}
		if len(parsed.ComponentsHealth) == 0 || parsed.ComponentsHealth[0].Status != "UNHEALTHY" || parsed.ComponentsHealth[0].Healthy {
			t.Fatalf("expected UNHEALTHY otlp_http component, got %+v", parsed.ComponentsHealth)
		}
		joined := string(respRaw)
		for _, leaked := range []string{"secret-tok-", "dbpass_", "tail-secret-token", "sk_tail_999"} {
			if strings.Contains(joined, leaked) {
				t.Fatalf("secret leaked in diagnostics response (%q): %s", leaked, joined)
			}
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for diagnostics response")
	}
}
