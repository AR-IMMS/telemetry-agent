package diagnostics

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultCollectorMetricsURL is the loopback-only Prometheus self-telemetry endpoint
// exposed by the supervised Collector when running with otel-minimal.yaml.
const DefaultCollectorMetricsURL = "http://127.0.0.1:13135/metrics"

const telemetryProbeTimeout = 1500 * time.Millisecond

// TelemetryStatus summarizes live Collector pipeline collection and export counters.
type TelemetryStatus struct {
	Observed        bool   `json:"observed"`
	MetricsEndpoint string `json:"metrics_endpoint,omitempty"`
	State           string `json:"state"` // delivering | degraded | failing | idle | unavailable
	PointsReceived  int64  `json:"points_received"`
	PointsSent      int64  `json:"points_sent"`
	PointsFailed    int64  `json:"points_failed"`
	Detail          string `json:"detail,omitempty"`
}

// DependencySummary lists locally enabled exporter dependencies.
type DependencySummary struct {
	Enabled []string `json:"enabled,omitempty"`
}

func probeCollectorTelemetry(ctx context.Context, rawURL string) TelemetryStatus {
	endpoint := strings.TrimSpace(rawURL)
	if endpoint == "" {
		return TelemetryStatus{State: "unavailable", Detail: "collector self-metrics not configured"}
	}
	probeCtx, cancel := context.WithTimeout(ctx, telemetryProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return TelemetryStatus{MetricsEndpoint: endpoint, State: "unavailable", Detail: "invalid metrics endpoint"}
	}
	client := &http.Client{Timeout: telemetryProbeTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return TelemetryStatus{MetricsEndpoint: endpoint, State: "unavailable", Detail: "collector self-metrics unreachable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return TelemetryStatus{MetricsEndpoint: endpoint, State: "unavailable", Detail: fmt.Sprintf("metrics HTTP %d", resp.StatusCode)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if err != nil {
		return TelemetryStatus{MetricsEndpoint: endpoint, State: "unavailable", Detail: "read collector metrics failed"}
	}

	received, sent, failed := parseCollectorTelemetryCounters(string(body))
	status := TelemetryStatus{
		Observed:        true,
		MetricsEndpoint: endpoint,
		PointsReceived:  received,
		PointsSent:      sent,
		PointsFailed:    failed,
	}
	switch {
	case failed > 0 && sent == 0:
		status.State = "failing"
		status.Detail = fmt.Sprintf("0 sent, %d failed — check OTLP auth or gateway", failed)
	case failed > 0 && sent > 0:
		status.State = "degraded"
		status.Detail = fmt.Sprintf("%d sent, %d failed", sent, failed)
	case sent > 0:
		status.State = "delivering"
		status.Detail = fmt.Sprintf("%s pts sent, 0 failed", formatCount(sent))
	default:
		status.State = "idle"
		status.Detail = "0 pts exported (awaiting remote config or scrapes)"
	}
	return status
}

func parseCollectorTelemetryCounters(payload string) (received, sent, failed int64) {
	var recvSum, sentSum, failSum float64
	scanner := bufio.NewScanner(strings.NewReader(payload))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		name := fields[0]
		if idx := strings.IndexByte(name, '{'); idx >= 0 {
			name = name[:idx]
		}
		val, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		switch name {
		case "otelcol_receiver_accepted_metric_points",
			"otelcol_receiver_accepted_metric_points_total",
			"otelcol_receiver_accepted_log_records",
			"otelcol_receiver_accepted_log_records_total",
			"otelcol_receiver_accepted_spans",
			"otelcol_receiver_accepted_spans_total":
			recvSum += val
		case "otelcol_exporter_sent_metric_points",
			"otelcol_exporter_sent_metric_points_total",
			"otelcol_exporter_sent_log_records",
			"otelcol_exporter_sent_log_records_total",
			"otelcol_exporter_sent_spans",
			"otelcol_exporter_sent_spans_total":
			sentSum += val
		case "otelcol_exporter_send_failed_metric_points",
			"otelcol_exporter_send_failed_metric_points_total",
			"otelcol_exporter_send_failed_log_records",
			"otelcol_exporter_send_failed_log_records_total",
			"otelcol_exporter_send_failed_spans",
			"otelcol_exporter_send_failed_spans_total":
			failSum += val
		}
	}
	return int64(math.Round(recvSum)), int64(math.Round(sentSum)), int64(math.Round(failSum))
}

func formatCount(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}
