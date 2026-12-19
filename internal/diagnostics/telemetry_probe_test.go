package diagnostics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestProbeCollectorTelemetryAllStates(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		want     string
		wantRecv int64
		wantSent int64
		wantFail int64
	}{
		{
			name: "delivering with _total suffix",
			body: "# TYPE otelcol_receiver_accepted_metric_points_total counter\n" +
				"otelcol_receiver_accepted_metric_points_total{receiver=\"prometheus\"} 120\n" +
				"otelcol_exporter_sent_metric_points_total{exporter=\"otlp_http\"} 120\n" +
				"otelcol_exporter_send_failed_metric_points_total{exporter=\"otlp_http\"} 0\n",
			want:     "delivering",
			wantRecv: 120,
			wantSent: 120,
			wantFail: 0,
		},
		{
			name: "degraded without _total suffix",
			body: "otelcol_receiver_accepted_metric_points{receiver=\"prometheus\"} 50\n" +
				"otelcol_exporter_sent_metric_points{exporter=\"otlp_http\"} 40\n" +
				"otelcol_exporter_send_failed_metric_points{exporter=\"otlp_http\"} 10\n",
			want:     "degraded",
			wantRecv: 50,
			wantSent: 40,
			wantFail: 10,
		},
		{
			name: "failing",
			body: "otelcol_receiver_accepted_metric_points_total 25\n" +
				"otelcol_exporter_sent_metric_points_total 0\n" +
				"otelcol_exporter_send_failed_metric_points_total 25\n",
			want:     "failing",
			wantRecv: 25,
			wantSent: 0,
			wantFail: 25,
		},
		{
			name: "idle",
			body: "# no pipeline points yet\notelcol_process_uptime_seconds 12.5\n",
			want: "idle",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			got := probeCollectorTelemetry(context.Background(), srv.URL)
			if !got.Observed || got.State != tc.want {
				t.Fatalf("got=%+v, want Observed=true State=%q", got, tc.want)
			}
			if got.PointsReceived != tc.wantRecv || got.PointsSent != tc.wantSent || got.PointsFailed != tc.wantFail {
				t.Fatalf("counts = (%d,%d,%d), want (%d,%d,%d)",
					got.PointsReceived, got.PointsSent, got.PointsFailed,
					tc.wantRecv, tc.wantSent, tc.wantFail)
			}
		})
	}

	// Unreachable -> unavailable
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	got := probeCollectorTelemetry(context.Background(), srv.URL)
	if got.Observed || got.State != "unavailable" {
		t.Fatalf("closed server got=%+v, want unavailable", got)
	}
}
