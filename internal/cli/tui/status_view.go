package tui

import (
	"fmt"
	"io"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	tea "github.com/charmbracelet/bubbletea"
)

// StatusViewModel renders Fleet, Certificate, Gateway, and Doctor diagnostics in Bubbletea.
type StatusViewModel struct {
	Report     diagnostics.Report
	LiveHealth *agenthealth.Snapshot
	ShowDoctor bool
	quitting   bool
}

// NewStatusModel constructs a Bubbletea model for status/doctor views.
func NewStatusModel(report diagnostics.Report, live *agenthealth.Snapshot, detailed bool) StatusViewModel {
	return StatusViewModel{
		Report:     report,
		LiveHealth: live,
		ShowDoctor: detailed,
	}
}

// Init satisfies tea.Model.
func (m StatusViewModel) Init() tea.Cmd { return nil }

// Update handles tab toggling and quit keys.
func (m StatusViewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "esc", "ctrl+c", "enter":
			m.quitting = true
			return m, tea.Quit
		case "tab":
			m.ShowDoctor = !m.ShowDoctor
		}
	}
	return m, nil
}

// View renders the Oh-My-Posh styled status & diagnostics card.
func (m StatusViewModel) View() string {
	var b strings.Builder
	b.WriteString(styleHeader.Render(" AR-IMMS TELEMETRY AGENT v0.2 "))
	b.WriteString("  ")
	if m.Report.Fleet.Reachable {
		b.WriteString(styleBadgeOK.Render("FLEET CONNECTED"))
	} else {
		b.WriteString(styleBadgeErr.Render("FLEET UNREACHABLE"))
	}
	b.WriteString("\n\n")

	b.WriteString(kvRow("Agent ID", emptyDash(m.Report.AgentID)))
	b.WriteString(kvRow("Environment", emptyDash(m.Report.Environment)))
	b.WriteString(kvRow("Fleet Endpoint", formatProbe(m.Report.Fleet)))
	b.WriteString(kvRow("Certificate", formatCert(m.Report.Certificate)))
	b.WriteString(kvRow("Effective Hash", emptyDash(m.Report.Supervisor.ConfigHash)))
	b.WriteString(kvRow("OTLP Gateway", formatProbe(m.Report.Gateway)))
	b.WriteString(kvRow("Supervisor", formatBinary(m.Report.Supervisor.BinaryPresent, m.Report.Supervisor.BinaryPath)))
	b.WriteString(kvRow("Collector", formatBinary(m.Report.Collector.BinaryPresent, m.Report.Collector.BinaryPath)))
	b.WriteString(kvRow("Host Operations", emptyDash(m.Report.Operations.Detail)))

	if m.ShowDoctor {
		b.WriteString("\n")
		b.WriteString(styleSection.Render("Doctor Evidence"))
		b.WriteString("\n")
		if m.LiveHealth == nil {
			b.WriteString(kvRow("Live Endpoint", "unavailable (service stopped or unreachable)"))
		} else {
			b.WriteString(kvRow("Overall Health", string(m.LiveHealth.Status)))
			for _, comp := range m.LiveHealth.Assessment.Components {
				b.WriteString(kvRow(string(comp.Component), fmt.Sprintf("%s (%s)", comp.State, comp.ReasonCode)))
			}
		}
	}

	if !m.quitting {
		b.WriteString("\n")
		b.WriteString(styleHint.Render("tab: toggle doctor details • enter/q: exit"))
	}
	return styleCard.Render(b.String()) + "\n"
}

// ShowStatus renders interactive Bubbletea TUI on TTY or falls back to plain text on non-TTY.
func ShowStatus(w io.Writer, report diagnostics.Report, live *agenthealth.Snapshot, detailed bool) error {
	if !IsInteractiveTTY(w) {
		WritePlainStatus(w, report, live, detailed)
		return nil
	}
	p := tea.NewProgram(NewStatusModel(report, live, detailed), tea.WithOutput(w))
	_, err := p.Run()
	return err
}

// WritePlainStatus writes deterministic, ANSI-free diagnostic output for pipes and scripts.
func WritePlainStatus(w io.Writer, report diagnostics.Report, live *agenthealth.Snapshot, detailed bool) {
	if live != nil {
		fmt.Fprintf(w, "Overall status: %s\n", live.Status)
	}
	fmt.Fprintf(w, "Agent ID: %s\n", emptyDash(report.AgentID))
	fmt.Fprintf(w, "Environment: %s\n", emptyDash(report.Environment))
	fmt.Fprintf(w, "Fleet: %s\n", formatProbe(report.Fleet))
	fmt.Fprintf(w, "Certificate: %s\n", formatCert(report.Certificate))
	fmt.Fprintf(w, "Effective Config Hash: %s\n", emptyDash(report.Supervisor.ConfigHash))
	fmt.Fprintf(w, "OTLP Gateway: %s\n", formatProbe(report.Gateway))
	fmt.Fprintf(w, "Supervisor Binary: %t (%s)\n", report.Supervisor.BinaryPresent, emptyDash(report.Supervisor.BinaryPath))
	fmt.Fprintf(w, "Collector Binary: %t (%s)\n", report.Collector.BinaryPresent, emptyDash(report.Collector.BinaryPath))
	fmt.Fprintf(w, "Operations: %s\n", emptyDash(report.Operations.Detail))
	if detailed && live != nil {
		fmt.Fprintln(w, "Components:")
		for _, comp := range live.Assessment.Components {
			fmt.Fprintf(w, "- %s: %s (%s)\n", comp.Component, comp.State, comp.ReasonCode)
		}
	}
}

func kvRow(label, value string) string {
	return styleLabel.Render(label) + styleValue.Render(value) + "\n"
}

func emptyDash(v string) string {
	if strings.TrimSpace(v) == "" {
		return "-"
	}
	return v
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

func formatBinary(present bool, path string) string {
	if present {
		return "present (" + path + ")"
	}
	if strings.TrimSpace(path) == "" {
		return "not configured"
	}
	return "missing (" + path + ")"
}
