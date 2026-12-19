package tui

import (
	"fmt"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
)

func formatStyledTelemetry(t diagnostics.TelemetryStatus, maxVal int) string {
	detail := truncateMiddle(t.Detail, maxVal-16)
	switch t.State {
	case "delivering":
		return styleOK.Render("● delivering") + " " + styleDim.Render("("+detail+")")
	case "degraded":
		return styleWarn.Render("◐ degraded") + " " + styleDim.Render("("+detail+")")
	case "failing":
		return styleErr.Render("✕ failing") + " " + styleDim.Render("("+detail+")")
	case "idle":
		return styleDim.Render("○ idle (" + detail + ")")
	default:
		if detail == "" {
			detail = "collector self-metrics unavailable"
		}
		return styleDim.Render("○ unavailable (" + detail + ")")
	}
}

func formatStyledDependencies(d diagnostics.DependencySummary, maxVal int) string {
	if len(d.Enabled) == 0 {
		return styleDim.Render("○ none installed")
	}
	list := truncateMiddle(strings.Join(d.Enabled, ", "), maxVal-18)
	return styleOK.Render(fmt.Sprintf("● %d enabled", len(d.Enabled))) + " " + styleDim.Render("("+list+")")
}

func renderDoctorEvidence(b *strings.Builder, report diagnostics.Report, live *agenthealth.Snapshot, maxVal int) {
	if live == nil {
		b.WriteString(kvRow("Live Endpoint", styleErr.Render("✕ unavailable (service stopped or unreachable)")))
		return
	}
	b.WriteString(kvRow("Overall Health", formatHealthState(string(live.Status), "")))
	for _, name := range []agenthealth.Component{
		agenthealth.ComponentAgentRuntime,
		agenthealth.ComponentSupervisor,
		agenthealth.ComponentCollector,
	} {
		if comp, ok := findComponentEvidence(live, name); ok {
			reason := humanizeReason(comp.ReasonCode)
			b.WriteString(kvRow(formatComponentName(comp.Component), formatHealthState(string(comp.State), truncateMiddle(reason, maxVal-16))))
		}
	}

	b.WriteString(kvRow("OpAMP Fleet", formatDoctorFleetState(report.Fleet)))
	b.WriteString(kvRow("Configuration", formatDoctorConfigState(report.Supervisor)))
	b.WriteString(kvRow("Exporters", formatStyledDependencies(report.Dependencies, maxVal)))
	b.WriteString(kvRow("Telemetry Collection", formatDoctorCollectionState(report.Telemetry, maxVal)))
	b.WriteString(kvRow("Telemetry Delivery", formatStyledTelemetry(report.Telemetry, maxVal)))
}

func findComponentEvidence(live *agenthealth.Snapshot, target agenthealth.Component) (agenthealth.ComponentEvidence, bool) {
	if live == nil {
		return agenthealth.ComponentEvidence{}, false
	}
	for _, comp := range live.Assessment.Components {
		if comp.Component == target {
			return comp, true
		}
	}
	return agenthealth.ComponentEvidence{}, false
}

func formatDoctorFleetState(fleet diagnostics.ProbeResult) string {
	if fleet.Endpoint == "" {
		return styleDim.Render("○ not configured")
	}
	if fleet.Reachable {
		return styleOK.Render("● connected") + " " + styleDim.Render(fmt.Sprintf("(%dms)", fleet.LatencyMS))
	}
	return styleErr.Render("✕ unreachable")
}

func formatDoctorConfigState(sup diagnostics.RuntimeStatus) string {
	if strings.TrimSpace(sup.ConfigHash) != "" {
		return styleOK.Render("● remote-managed") + " " + styleDim.Render("("+sup.ConfigHash+")")
	}
	return styleWarn.Render("◐ awaiting remote config")
}

func formatDoctorCollectionState(t diagnostics.TelemetryStatus, maxVal int) string {
	if !t.Observed {
		return styleDim.Render("○ unavailable (collector self-metrics unreachable)")
	}
	if t.PointsReceived > 0 {
		return styleOK.Render("● active") + " " + styleDim.Render(truncateMiddle(fmt.Sprintf("(%d pts received)", t.PointsReceived), maxVal-12))
	}
	return styleDim.Render("○ idle (0 pts received)")
}

// FormatVersionLabel shortens Go pseudo-versions and dirty suffixes for TUI headers.
func FormatVersionLabel(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" || v == "unknown" {
		return "v0.2"
	}
	if idx := strings.Index(v, "-0."); idx > 0 {
		return v[:idx] + "-dev"
	}
	if strings.HasSuffix(v, "+dirty") {
		return strings.TrimSuffix(v, "+dirty") + "-dev"
	}
	if len(v) > 20 {
		return strings.TrimRight(v[:20], "-.")
	}
	return v
}
