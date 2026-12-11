package tui

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/diagnostics"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	tea "github.com/charmbracelet/bubbletea"
)

func TestStatusViewModelTabToggleAndPlainFallback(t *testing.T) {
	report := diagnostics.Report{
		AgentID:     "agent-1",
		Environment: "prod",
		Fleet:       diagnostics.ProbeResult{Endpoint: "wss://fleet.example", Reachable: true, LatencyMS: 12},
		Certificate: diagnostics.CertStatus{Present: true, DaysRemaining: 45, NotAfter: "2027-01-23T00:00:00Z"},
		Supervisor:  diagnostics.RuntimeStatus{BinaryPresent: true, BinaryPath: "/usr/bin/opampsupervisor", ConfigHash: "abc123def456"},
		Gateway:     diagnostics.ProbeResult{Endpoint: "localhost:4317", Reachable: true, LatencyMS: 2},
	}
	live := &agenthealth.Snapshot{Status: agenthealth.StatusHealthy}

	m := NewStatusModel(report, live, false)
	view := m.View()
	if !strings.Contains(view, "FLEET CONNECTED") || !strings.Contains(view, "abc123def456") {
		t.Fatalf("unexpected initial view:\n%s", view)
	}

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m2 := updated.(StatusViewModel)
	if !m2.ShowDoctor || !strings.Contains(m2.View(), "Doctor Evidence") {
		t.Fatalf("expected Doctor Evidence after tab toggle")
	}

	var plain bytes.Buffer
	if IsInteractiveTTY(&plain) {
		t.Fatal("bytes.Buffer must not report as TTY")
	}
	if err := ShowStatus(&plain, report, live, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain.String(), "Effective Config Hash: abc123def456") {
		t.Fatalf("plain fallback missing config hash:\n%s", plain.String())
	}
}

func TestEnrollWizardModelCollectsAndMasksInputs(t *testing.T) {
	m := NewEnrollWizardModel()
	typeText := func(s string) {
		for _, r := range s {
			next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = next.(EnrollWizardModel)
		}
	}
	pressEnter := func() {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = next.(EnrollWizardModel)
	}

	typeText("https://fleet.example.com")
	pressEnter()
	typeText("secret-token-123")
	if strings.Contains(m.View(), "secret-token-123") {
		t.Fatalf("invitation token must be masked in View()")
	}
	pressEnter()
	// Step 3: Fleet CA file (with cursor edit + space test)
	typeText("/etc/ar-imms/ca.pem")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m = next.(EnrollWizardModel)
	if m.step != 1 {
		t.Fatalf("Shift+Tab step = %d, want 1", m.step)
	}
	pressEnter() // back to step 2 (CA file)
	pressEnter() // advance to step 3 (env)
	typeText("wrong")
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	m = next.(EnrollWizardModel)
	typeText("staging")
	pressEnter()
	typeText("rack=r2,role=web")
	pressEnter()

	if !m.completed || m.cancelled {
		t.Fatalf("expected completed wizard state, got completed=%t cancelled=%t", m.completed, m.cancelled)
	}
	res := m.Result()
	if res.FleetOrigin != "https://fleet.example.com" ||
		res.InvitationToken != "secret-token-123" ||
		res.FleetCAFile != "/etc/ar-imms/ca.pem" ||
		res.Environment != "staging" ||
		res.HostTags["rack"] != "r2" {
		t.Fatalf("unexpected wizard result: %+v", res)
	}
}

func TestStatusViewModelHandlesStateWarningResizeAndWatchRefresh(t *testing.T) {
	report := diagnostics.Report{
		AgentID:      "97e5a58d-da03-4286-aae1-6acfd93776a3",
		StateWarning: "could not read local state (permission denied)",
	}
	m := NewStatusModel(report, nil, false)
	m.WatchMode = true
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 72, Height: 24})
	m2 := updated.(StatusViewModel)
	if m2.Width != 70 {
		t.Fatalf("Width = %d, want 70", m2.Width)
	}
	view := m2.View()
	if !strings.Contains(view, "LOCAL STATE UNREADABLE") {
		t.Fatalf("expected LOCAL STATE UNREADABLE badge:\n%s", view)
	}
	if !strings.Contains(view, "r: refresh") {
		t.Fatalf("expected watch hint in WatchMode:\n%s", view)
	}

	nextReport := diagnostics.Report{
		AgentID: report.AgentID,
		Fleet:   diagnostics.ProbeResult{Endpoint: "wss://fleet.example/v1/opamp", Reachable: true, LatencyMS: 8},
	}
	updated, _ = m2.Update(refreshMsg{report: nextReport, live: &agenthealth.Snapshot{Status: agenthealth.StatusHealthy}})
	m3 := updated.(StatusViewModel)
	if !strings.Contains(m3.View(), "FLEET CONNECTED") {
		t.Fatalf("expected FLEET CONNECTED after refreshMsg:\n%s", m3.View())
	}
}

func TestNoColorDisablesANSI(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if !NoColorEnabled() {
		t.Fatal("expected NoColorEnabled() = true when NO_COLOR=1")
	}
}

func TestInstallWizardModelCollectsAndNavigatesSteps(t *testing.T) {
	m := NewInstallWizardModel("127.0.0.1:14319")
	typeText := func(s string) {
		for _, r := range s {
			next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = next.(InstallWizardModel)
		}
	}
	pressEnter := func() {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = next.(InstallWizardModel)
	}

	// Empty required URL should stay on step 0 with error.
	pressEnter()
	if m.step != 0 || m.errMsg == "" {
		t.Fatalf("expected required error on empty URL, step=%d err=%q", m.step, m.errMsg)
	}
	typeText("wss://fleet.example.com:28082/v1/opamp")
	pressEnter()
	// Accept default gateway by pressing Enter on empty input.
	pressEnter()
	typeText("/etc/ar-imms/ingress-root.crt")
	pressEnter()
	typeText("prod")
	pressEnter()
	typeText("rack=r1,role=db")
	pressEnter()

	if !m.completed || m.cancelled {
		t.Fatalf("expected completed install wizard, got completed=%t cancelled=%t", m.completed, m.cancelled)
	}
	res := m.Result()
	if res.OpAMPServerURL != "wss://fleet.example.com:28082/v1/opamp" ||
		res.GatewayEndpoint != "127.0.0.1:14319" ||
		res.OTLPCAFile != "/etc/ar-imms/ingress-root.crt" ||
		res.Environment != "prod" ||
		res.HostTags["role"] != "db" {
		t.Fatalf("unexpected install wizard result: %+v", res)
	}
}
