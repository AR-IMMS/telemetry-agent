package tui

import (
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
)

// DoctorRemediations returns concrete, user-facing troubleshooting steps based
// on the current diagnostics report and live health snapshot.
func DoctorRemediations(report diagnostics.Report, live *agenthealth.Snapshot) []string {
	var tips []string
	if report.StateWarning != "" {
		tips = append(tips, ElevationHint())
	}
	if live == nil {
		tips = append(tips, "Agent service is not responding locally; run 'agentctl logs --lines 50' and verify the OS service is running.")
	}
	if report.Fleet.Endpoint == "" {
		tips = append(tips, "Fleet endpoint not configured; run 'agentctl install' then 'agentctl enroll'.")
	} else if !report.Fleet.Reachable {
		tips = append(tips, "Fleet endpoint unreachable; check network/TLS or re-enroll with 'agentctl enroll --re-enroll' (--fleet-ca-file for private PKI).")
	}
	if report.Gateway.Endpoint != "" && !report.Gateway.Reachable {
		tips = append(tips, "OTLP Gateway unreachable; check firewall/endpoint and --otlp-ca-file.")
	}
	switch report.Telemetry.State {
	case "failing":
		tips = append(tips, "Telemetry export is failing; run 'agentctl logs' or re-enroll with 'agentctl enroll --re-enroll' to refresh OTLP credentials.")
	case "idle":
		tips = append(tips, "No telemetry exported yet; deploy a configuration revision to this Agent in Fleet.")
	}
	if report.Certificate.Expired || (report.ServerCA != nil && report.ServerCA.Expired) {
		tips = append(tips, "TLS certificate expired; re-enroll or refresh the CA bundle.")
	}
	if (!report.Supervisor.BinaryPresent && report.Supervisor.BinaryPath != "") || (!report.Collector.BinaryPresent && report.Collector.BinaryPath != "") {
		tips = append(tips, "Missing runtime binary; re-run 'agentctl install' to restore Collector/Supervisor.")
	}
	return tips
}

func humanizeReason(code string) string {
	switch strings.TrimSpace(code) {
	case "status_snapshot_generated":
		return "live snapshot ok"
	case "managed_supervisor_collector_ready":
		return "supervisor managing collector"
	case "collector_ready":
		return "collector ready"
	case "opamp_session_evidence_unavailable":
		return "reported via Fleet server"
	case "configuration_not_initialized":
		return "managed remotely via OpAMP"
	case "collector_exporter_connectivity_not_observed":
		return "checked by gateway probe above"
	case "dependency_status_unavailable":
		return "run 'agentctl dependency status'"
	case "successful_collection_not_observed":
		return "verify metrics in Grafana/Prometheus"
	case "backend_receipt_not_measured":
		return "not measured locally"
	default:
		return strings.ReplaceAll(code, "_", " ")
	}
}
