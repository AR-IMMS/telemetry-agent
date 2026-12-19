package tui

import (
	"fmt"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
)

// SummaryFromReport builds a compact HomeSummary from a diagnostics report and optional live health snapshot.
func SummaryFromReport(report diagnostics.Report, live *agenthealth.Snapshot) HomeSummary {
	return HomeSummary{
		Version:         agentVersionLabel(live),
		AgentID:         report.AgentID,
		FleetReachable:  report.Fleet.Reachable,
		FleetConfigured: strings.TrimSpace(report.Fleet.Endpoint) != "",
		TelemetryState:  report.Telemetry.State,
		TelemetryDetail: report.Telemetry.Detail,
	}
}

func (m CommandCenterModel) renderRunningView() string {
	width := clampWidth(m.width)
	var b strings.Builder
	b.WriteString(styleHeader.Render(" AR-IMMS TELEMETRY AGENT "))
	b.WriteString("\n\n")
	b.WriteString(styleWarn.Render("◐ " + m.busyTitle))
	b.WriteString("\n\n")
	b.WriteString(styleHint.Render("Please wait...  •  ctrl+c: abort"))
	return styleCard.MaxWidth(width).Render(b.String()) + "\n"
}

func (m CommandCenterModel) renderUninstallConfirmView() string {
	width := clampWidth(m.width)
	var b strings.Builder
	b.WriteString(styleHeader.Render(" UNINSTALL AR-IMMS TELEMETRY AGENT "))
	b.WriteString("\n\n")
	b.WriteString(styleWarn.Render("◐ This will stop and remove the Agent OS service and binaries."))
	b.WriteString("\n")
	b.WriteString(styleDim.Render("Local state.db and certs are preserved unless --purge is run via CLI."))
	b.WriteString("\n\n")
	b.WriteString(styleValue.Render("Press 'y' to confirm uninstall, or 'n' / Esc to cancel."))
	return styleCard.MaxWidth(width).Render(b.String()) + "\n"
}

func (m CommandCenterModel) renderResultView() string {
	width := clampWidth(m.width)
	var b strings.Builder
	b.WriteString(styleHeader.Render(" " + strings.ToUpper(m.resultTitle) + " "))
	b.WriteString("  ")
	if m.resultErr != nil {
		b.WriteString(styleBadgeErr.Render("FAILED"))
	} else {
		b.WriteString(styleBadgeOK.Render("DONE"))
	}
	b.WriteString("\n\n")

	if m.resultErr != nil {
		b.WriteString(styleErr.Render("✕ " + m.resultErr.Error()))
		b.WriteString("\n\n")
	}

	pageSize := m.resultPageSize()
	total := len(m.resultLines)
	if total == 0 && m.resultErr == nil {
		b.WriteString(styleDim.Render("(no output)"))
		b.WriteString("\n")
	} else {
		start := m.resultScroll
		if start > total {
			start = total
		}
		end := start + pageSize
		if end > total {
			end = total
		}
		for _, line := range m.resultLines[start:end] {
			b.WriteString(styleValue.Render(truncateRight(line, width-6)))
			b.WriteString("\n")
		}
		if total > pageSize {
			b.WriteString("\n")
			b.WriteString(styleDim.Render(fmt.Sprintf("lines %d–%d of %d", start+1, end, total)))
			b.WriteString("\n")
		}
	}

	b.WriteString("\n")
	hint := "enter/esc/q: back to menu"
	if m.maxResultScroll() > 0 {
		hint = "↑/↓/pgup/pgdn: scroll  •  " + hint
	}
	if m.reloadAction != HomeActionNone {
		hint = "r: refresh  •  " + hint
	}
	b.WriteString(styleHint.Render(hint))
	return styleCard.MaxWidth(width).Render(b.String()) + "\n"
}

func (m CommandCenterModel) resultPageSize() int {
	if m.height > 12 {
		return m.height - 11
	}
	return 16
}

func (m CommandCenterModel) maxResultScroll() int {
	maxScroll := len(m.resultLines) - m.resultPageSize()
	if maxScroll < 0 {
		return 0
	}
	return maxScroll
}

func splitResultLines(raw string) []string {
	trimmed := strings.TrimRight(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "\n")
}

func truncateRight(s string, maxLen int) string {
	if maxLen <= 4 || len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}
