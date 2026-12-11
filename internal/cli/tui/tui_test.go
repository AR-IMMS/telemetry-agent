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
	sendKey := func(k tea.KeyType) {
		next, _ := m.Update(tea.KeyMsg{Type: k})
		m = next.(EnrollWizardModel)
	}

	// Verify required marker '*' and Submit box appear in View.
	if v := m.View(); !strings.Contains(v, "*") || !strings.Contains(v, "Enroll") {
		t.Fatalf("expected required '*' marker and Enroll submit box in View:\n%s", v)
	}

	typeText("https://fleet.example.com")
	sendKey(tea.KeyDown)
	typeText("secret-token-123")
	if strings.Contains(m.View(), "secret-token-123") {
		t.Fatalf("invitation token must be masked in View()")
	}
	sendKey(tea.KeyDown)
	typeText("/etc/ar-imms/ca.pem")
	// Navigate back up with Up arrow, then back down with Down arrow.
	sendKey(tea.KeyUp)
	if m.form.focus != 1 {
		t.Fatalf("Up arrow focus = %d, want 1", m.form.focus)
	}
	sendKey(tea.KeyDown)
	sendKey(tea.KeyDown)
	typeText("wrong")
	sendKey(tea.KeyCtrlU)
	typeText("staging")
	sendKey(tea.KeyDown)
	typeText("rack=r2,role=web")
	// Move onto the Submit button and press Enter.
	sendKey(tea.KeyDown)
	if m.form.focus != len(m.form.fields) {
		t.Fatalf("expected focus on Submit button (%d), got %d", len(m.form.fields), m.form.focus)
	}
	sendKey(tea.KeyEnter)

	if !m.form.completed || m.form.cancelled {
		t.Fatalf("expected completed wizard state, got completed=%t cancelled=%t", m.form.completed, m.form.cancelled)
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

func TestInstallWizardModelValidatesOnSubmitAndNavigatesWithArrows(t *testing.T) {
	m := NewInstallWizardModel("127.0.0.1:14319")
	typeText := func(s string) {
		for _, r := range s {
			next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
			m = next.(InstallWizardModel)
		}
	}
	sendKey := func(k tea.KeyType) {
		next, _ := m.Update(tea.KeyMsg{Type: k})
		m = next.(InstallWizardModel)
	}

	// Move down all the way to Submit without filling required Fleet OpAMP Server URL.
	for range len(m.form.fields) {
		sendKey(tea.KeyDown)
	}
	sendKey(tea.KeyEnter)
	if m.form.completed || m.form.errMsg == "" || m.form.focus != 0 {
		t.Fatalf("expected validation failure jumping to field 0, got completed=%t err=%q focus=%d", m.form.completed, m.form.errMsg, m.form.focus)
	}

	// Fill required URL, leave default gateway, fill optional fields, then submit.
	typeText("wss://fleet.example.com:28082/v1/opamp")
	sendKey(tea.KeyEnter) // moves to field 1
	sendKey(tea.KeyEnter) // moves to field 2 (keeps default gateway)
	typeText("/etc/ar-imms/ingress-root.crt")
	sendKey(tea.KeyEnter) // moves to field 3
	typeText("prod")
	sendKey(tea.KeyEnter) // moves to field 4
	typeText("rack=r1,role=db")
	sendKey(tea.KeyEnter) // moves to Submit button
	if m.form.completed {
		t.Fatal("Enter on last text field should focus Submit, not submit prematurely")
	}
	sendKey(tea.KeyEnter) // presses Submit

	if !m.form.completed || m.form.cancelled {
		t.Fatalf("expected completed install wizard, got completed=%t cancelled=%t", m.form.completed, m.form.cancelled)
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
