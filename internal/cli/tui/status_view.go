package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	defaultCardWidth = 92
	minCardWidth     = 60
	maxCardWidth     = 112
	labelColWidth    = 22
)

// StatusFetcher retrieves a fresh diagnostics report and optional live health snapshot.
type StatusFetcher func(context.Context) (diagnostics.Report, *agenthealth.Snapshot)

type tickMsg time.Time
type refreshMsg struct {
	report diagnostics.Report
	live   *agenthealth.Snapshot
}

// StatusViewModel renders Fleet, Certificate, Gateway, and Doctor diagnostics in Bubbletea.
type StatusViewModel struct {
	Report      diagnostics.Report
	LiveHealth  *agenthealth.Snapshot
	ShowDoctor  bool
	WatchMode   bool
	BackToMenu  bool
	Width       int
	LastRefresh time.Time
	ctx         context.Context
	interval    time.Duration
	fetch       StatusFetcher
	quitting    bool
}

// NewStatusModel constructs a Bubbletea model for status/doctor views.
func NewStatusModel(report diagnostics.Report, live *agenthealth.Snapshot, detailed bool) StatusViewModel {
	return StatusViewModel{
		Report:      report,
		LiveHealth:  live,
		ShowDoctor:  detailed,
		Width:       defaultCardWidth,
		LastRefresh: time.Now(),
	}
}

// Init satisfies tea.Model.
func (m StatusViewModel) Init() tea.Cmd {
	if m.WatchMode && m.fetch != nil && m.interval > 0 {
		return tickAfter(m.interval)
	}
	return nil
}

func tickAfter(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Update handles window resize, live refresh ticks, tab toggling, and quit keys.
func (m StatusViewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.Width = clampWidth(msg.Width - 2)
		}
	case tickMsg:
		if m.WatchMode && m.fetch != nil {
			return m, m.runFetchCmd()
		}
	case refreshMsg:
		m.Report = msg.report
		m.LiveHealth = msg.live
		m.LastRefresh = time.Now()
		if m.WatchMode && m.interval > 0 {
			return m, tickAfter(m.interval)
		}
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c", "enter":
			m.quitting = true
			return m, tea.Quit
		case "tab":
			m.ShowDoctor = !m.ShowDoctor
		case "r":
			if m.WatchMode && m.fetch != nil {
				return m, m.runFetchCmd()
			}
		}
	}
	return m, nil
}

func (m StatusViewModel) runFetchCmd() tea.Cmd {
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	fetch := m.fetch
	return func() tea.Msg {
		r, l := fetch(ctx)
		return refreshMsg{report: r, live: l}
	}
}

// View renders the styled status & diagnostics card.
func (m StatusViewModel) View() string {
	width := clampWidth(m.Width)
	maxVal := width - labelColWidth - 8
	if maxVal < 24 {
		maxVal = 24
	}

	var b strings.Builder
	title := " AR-IMMS TELEMETRY AGENT "
	if v := agentVersionLabel(m.LiveHealth); v != "" {
		title = fmt.Sprintf(" AR-IMMS TELEMETRY AGENT %s ", v)
	}
	b.WriteString(styleHeader.Render(title))
	b.WriteString("  ")
	b.WriteString(m.renderTopBadge())
	b.WriteString("\n\n")

	if m.Report.StateWarning != "" {
		b.WriteString(styleWarn.Render("◐ " + truncateMiddle(m.Report.StateWarning, width-8)))
		b.WriteString("\n\n")
	}

	b.WriteString(kvRow("Agent ID", styleValue.Render(emptyDash(m.Report.AgentID))))
	if host := hostLabel(m.LiveHealth); host != "" {
		b.WriteString(kvRow("Host", styleValue.Render(truncateMiddle(host, maxVal))))
	}
	b.WriteString(kvRow("Environment", styleValue.Render(emptyDash(m.Report.Environment))))
	b.WriteString(kvRow("Fleet Endpoint", formatStyledProbe(m.Report.Fleet, maxVal)))
	b.WriteString(kvRow("OTLP Gateway", formatStyledProbe(m.Report.Gateway, maxVal)))
	if m.Report.Telemetry.State != "" {
		b.WriteString(kvRow("Telemetry", formatStyledTelemetry(m.Report.Telemetry, maxVal)))
	}
	b.WriteString(kvRow("Exporters", formatStyledDependencies(m.Report.Dependencies, maxVal)))
	b.WriteString(kvRow("TLS Trust", formatStyledCert(m.Report.Certificate, m.Report.ServerCA, maxVal)))
	if m.Report.Supervisor.ConfigHash != "" {
		b.WriteString(kvRow("Effective Hash", styleDim.Render(m.Report.Supervisor.ConfigHash)))
	}
	b.WriteString(kvRow("Supervisor", formatStyledBinary(m.Report.Supervisor.BinaryPresent, m.Report.Supervisor.BinaryPath, supervisorVersion(m.LiveHealth), m.ShowDoctor, maxVal)))
	b.WriteString(kvRow("Collector", formatStyledBinary(m.Report.Collector.BinaryPresent, m.Report.Collector.BinaryPath, collectorVersion(m.LiveHealth), m.ShowDoctor, maxVal)))
	b.WriteString(kvRow("Control Channel", styleDim.Render(truncateMiddle(emptyDash(m.Report.Operations.Detail), maxVal))))

	if m.ShowDoctor {
		b.WriteString("\n")
		b.WriteString(styleSection.Render("Doctor Evidence"))
		b.WriteString("\n")
		renderDoctorEvidence(&b, m.Report, m.LiveHealth, maxVal)
		if tips := DoctorRemediations(m.Report, m.LiveHealth); len(tips) > 0 {
			b.WriteString("\n")
			b.WriteString(styleSection.Render("Suggested Fixes"))
			b.WriteString("\n")
			for _, tip := range tips {
				b.WriteString(styleWarn.Render("  → ") + styleValue.Render(truncateMiddle(tip, width-10)) + "\n")
			}
		}
	} else if len(DoctorRemediations(m.Report, m.LiveHealth)) > 0 {
		b.WriteString("\n")
		b.WriteString(styleHint.Render("Tip: run 'agentctl doctor' or 'agentctl logs' for troubleshooting."))
	}

	if m.WatchMode && !m.quitting {
		b.WriteString("\n")
		updated := m.LastRefresh.Format("15:04:05")
		exitHint := "q: exit"
		if m.BackToMenu {
			exitHint = "esc/q: back to menu"
		}
		b.WriteString(styleHint.Render(fmt.Sprintf("updated %s • tab: toggle doctor • r: refresh • %s", updated, exitHint)))
	}
	return styleCard.MaxWidth(width).Render(b.String()) + "\n"
}

func (m StatusViewModel) renderTopBadge() string {
	if m.Report.Fleet.Reachable {
		if m.Report.Telemetry.State == "failing" {
			return styleBadgeWarn.Render("FLEET CONNECTED • DELIVERY FAILING")
		}
		return styleBadgeOK.Render("FLEET CONNECTED")
	}
	if m.Report.StateWarning != "" {
		return styleBadgeWarn.Render("LOCAL STATE UNREADABLE")
	}
	if m.LiveHealth != nil && m.LiveHealth.Status == agenthealth.StatusHealthy {
		return styleBadgeWarn.Render("AGENT READY • FLEET CHECK FAILED")
	}
	return styleBadgeErr.Render("FLEET UNREACHABLE")
}

// ShowStatus renders the styled status card once without blocking on TTY, or
// falls back to plain text on pipes/NO_COLOR terminals.
func ShowStatus(w io.Writer, report diagnostics.Report, live *agenthealth.Snapshot, detailed bool) error {
	if !IsInteractiveTTY(w) || NoColorEnabled() {
		WritePlainStatus(w, report, live, detailed)
		return nil
	}
	model := NewStatusModel(report, live, detailed)
	model.quitting = true
	_, err := io.WriteString(w, model.View())
	return err
}

// WatchStatus runs an interactive Bubbletea TUI that refreshes status every interval.
func WatchStatus(ctx context.Context, w io.Writer, interval time.Duration, fetch StatusFetcher, detailed bool) error {
	if fetch == nil {
		return fmt.Errorf("status fetcher is required")
	}
	report, live := fetch(ctx)
	if !IsInteractiveTTY(w) || NoColorEnabled() {
		WritePlainStatus(w, report, live, detailed)
		return nil
	}
	if interval <= 0 {
		interval = 2 * time.Second
	}
	model := NewStatusModel(report, live, detailed)
	model.WatchMode = true
	model.ctx = ctx
	model.interval = interval
	model.fetch = fetch
	p := tea.NewProgram(model, tea.WithOutput(w), tea.WithContext(ctx), tea.WithAltScreen())
	_, err := p.Run()
	return err
}

// WritePlainStatus writes deterministic, ANSI-free diagnostic output for pipes and scripts.
func WritePlainStatus(w io.Writer, report diagnostics.Report, live *agenthealth.Snapshot, detailed bool) {
	if live != nil {
		fmt.Fprintf(w, "Overall status: %s\n", live.Status)
	}
	if report.StateWarning != "" {
		fmt.Fprintf(w, "State warning: %s\n", report.StateWarning)
	}
	fmt.Fprintf(w, "Agent ID: %s\n", emptyDash(report.AgentID))
	fmt.Fprintf(w, "Environment: %s\n", emptyDash(report.Environment))
	fmt.Fprintf(w, "Fleet: %s\n", formatProbe(report.Fleet))
	fmt.Fprintf(w, "Certificate: %s\n", formatCert(report.Certificate))
	fmt.Fprintf(w, "Effective Config Hash: %s\n", emptyDash(report.Supervisor.ConfigHash))
	fmt.Fprintf(w, "OTLP Gateway: %s\n", formatProbe(report.Gateway))
	if report.Telemetry.State != "" {
		fmt.Fprintf(w, "Telemetry: %s (%s)\n", report.Telemetry.State, emptyDash(report.Telemetry.Detail))
	}
	if len(report.Dependencies.Enabled) > 0 {
		fmt.Fprintf(w, "Exporters: %s\n", strings.Join(report.Dependencies.Enabled, ", "))
	}
	fmt.Fprintf(w, "Supervisor Binary: %t (%s)\n", report.Supervisor.BinaryPresent, emptyDash(report.Supervisor.BinaryPath))
	fmt.Fprintf(w, "Collector Binary: %t (%s)\n", report.Collector.BinaryPresent, emptyDash(report.Collector.BinaryPath))
	fmt.Fprintf(w, "Operations: %s\n", emptyDash(report.Operations.Detail))
	if detailed && live != nil {
		fmt.Fprintln(w, "Components:")
		for _, comp := range live.Assessment.Components {
			if isPrunedComponent(comp.Component) {
				continue
			}
			fmt.Fprintf(w, "- %s: %s (%s)\n", comp.Component, comp.State, comp.ReasonCode)
		}
	}
}

func kvRow(label, renderedValue string) string {
	return styleLabel.Render(label) + renderedValue + "\n"
}

func emptyDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
}

func clampWidth(w int) int {
	if w <= 0 {
		return defaultCardWidth
	}
	if w < minCardWidth {
		return minCardWidth
	}
	if w > maxCardWidth {
		return maxCardWidth
	}
	return w
}

func truncateMiddle(s string, maxLen int) string {
	if maxLen <= 6 || len(s) <= maxLen {
		return s
	}
	keep := (maxLen - 3) / 2
	return s[:keep] + "..." + s[len(s)-(maxLen-3-keep):]
}

func isPrunedComponent(c agenthealth.Component) bool {
	switch c {
	case agenthealth.ComponentCoreConnectivity, agenthealth.ComponentInventory, agenthealth.ComponentMonitoring:
		return true
	default:
		return false
	}
}

func formatComponentName(c agenthealth.Component) string {
	return strings.ReplaceAll(string(c), "_", " ")
}

func formatHealthState(state, reason string) string {
	var glyph, styled string
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "healthy", "ready", "ok":
		glyph, styled = "● ", styleOK.Render(state)
	case "degraded", "unknown", "stale":
		glyph, styled = "◐ ", styleWarn.Render(state)
	default:
		glyph, styled = "✕ ", styleErr.Render(state)
	}
	if reason != "" {
		return glyph + styled + " " + styleDim.Render("("+reason+")")
	}
	return glyph + styled
}

func formatStyledProbe(p diagnostics.ProbeResult, maxVal int) string {
	if p.Endpoint == "" {
		return styleDim.Render("○ not configured")
	}
	if p.Reachable {
		return styleOK.Render("● reachable") + " " + styleDim.Render(truncateMiddle(fmt.Sprintf("%s (%dms)", p.Endpoint, p.LatencyMS), maxVal-12))
	}
	return styleErr.Render("✕ unreachable") + " " + styleDim.Render(truncateMiddle(fmt.Sprintf("%s: %s", p.Endpoint, p.Error), maxVal-14))
}

func formatStyledCert(client diagnostics.CertStatus, serverCA *diagnostics.CertStatus, maxVal int) string {
	if client.Present {
		return formatOneStyledCert("client", client, maxVal)
	}
	if serverCA != nil && serverCA.Present {
		return formatOneStyledCert("server CA", *serverCA, maxVal)
	}
	return styleDim.Render("○ " + truncateMiddle(emptyDash(client.Error), maxVal-2))
}

func formatOneStyledCert(kind string, c diagnostics.CertStatus, maxVal int) string {
	if c.Error != "" {
		return styleErr.Render("✕ " + kind + " error: " + truncateMiddle(c.Error, maxVal-14))
	}
	if c.Expired {
		return styleErr.Render(fmt.Sprintf("✕ %s EXPIRED (%s)", kind, c.NotAfter))
	}
	if c.DaysRemaining < 14 {
		return styleWarn.Render(fmt.Sprintf("◐ %s valid (%dd left)", kind, c.DaysRemaining))
	}
	return styleOK.Render(fmt.Sprintf("● %s valid", kind)) + " " + styleDim.Render(fmt.Sprintf("(%dd left)", c.DaysRemaining))
}

func formatStyledBinary(present bool, path, version string, showPath bool, maxVal int) string {
	if present {
		label := "● present"
		if version != "" {
			label = fmt.Sprintf("● v%s", strings.TrimPrefix(version, "v"))
		}
		if showPath && path != "" {
			return styleOK.Render(label) + " " + styleDim.Render(truncateMiddle(path, maxVal-len(label)-1))
		}
		return styleOK.Render(label)
	}
	if strings.TrimSpace(path) == "" {
		return styleDim.Render("○ not configured")
	}
	return styleErr.Render("✕ missing") + " " + styleDim.Render(truncateMiddle(path, maxVal-10))
}

func agentVersionLabel(live *agenthealth.Snapshot) string {
	if live == nil || live.EnvironmentEvidence == nil {
		return "v0.2"
	}
	return FormatVersionLabel(live.EnvironmentEvidence.AgentVersion)
}

func hostLabel(live *agenthealth.Snapshot) string {
	if live == nil || live.EnvironmentEvidence == nil {
		return ""
	}
	env := live.EnvironmentEvidence
	if env.Hostname == "" {
		return ""
	}
	return fmt.Sprintf("%s (%s/%s)", env.Hostname, env.OS, env.Architecture)
}

func supervisorVersion(live *agenthealth.Snapshot) string {
	if live == nil || live.EnvironmentEvidence == nil {
		return ""
	}
	return strings.TrimSpace(live.EnvironmentEvidence.SupervisorVersion)
}

func collectorVersion(live *agenthealth.Snapshot) string {
	if live == nil || live.EnvironmentEvidence == nil {
		return ""
	}
	return strings.TrimSpace(live.EnvironmentEvidence.CollectorVersion)
}

func formatProbe(p diagnostics.ProbeResult) string {
	if p.Endpoint == "" {
		return "not configured"
	}
	if p.Reachable {
		return fmt.Sprintf("reachable (%s, %dms)", p.Endpoint, p.LatencyMS)
	}
	return fmt.Sprintf("unreachable (%s: %s)", p.Endpoint, p.Error)
}

func formatCert(c diagnostics.CertStatus) string {
	if !c.Present {
		return emptyDash(c.Error)
	}
	if c.Error != "" {
		return "error: " + c.Error
	}
	if c.Expired {
		return fmt.Sprintf("EXPIRED (%s)", c.NotAfter)
	}
	return fmt.Sprintf("valid (%d days left, expires %s)", c.DaysRemaining, c.NotAfter)
}
