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
		res.Environment != "staging" ||
		res.HostTags["rack"] != "r2" {
		t.Fatalf("unexpected wizard result: %+v", res)
	}
}
