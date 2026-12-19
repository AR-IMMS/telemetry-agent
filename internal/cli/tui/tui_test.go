package tui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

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
	sendKey(tea.KeyDown) // focus Re-enroll toggle (default false)
	sendKey(tea.KeySpace)
	sendKey(tea.KeyDown) // focus Provision & restart Supervisor toggle (default true)
	sendKey(tea.KeySpace)
	// Navigate back up with Up arrow to Token (field 1), then back down to Environment (field 4).
	sendKey(tea.KeyUp)
	sendKey(tea.KeyUp)
	if m.form.focus != 1 {
		t.Fatalf("Up arrow focus = %d, want 1", m.form.focus)
	}
	sendKey(tea.KeyDown)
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
		!res.ReEnroll ||
		res.ProvisionSupervisor ||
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

func TestEnrollWizardModelPasteAndCtrlVMasksToken(t *testing.T) {
	origClipboard := readClipboard
	t.Cleanup(func() { readClipboard = origClipboard })

	m := NewEnrollWizardModel()

	// Type prefix + suffix, move cursor between them, then bracketed-paste at cursor.
	for _, r := range "https://example.com" {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(EnrollWizardModel)
	}
	for range len("example.com") {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyLeft})
		m = next.(EnrollWizardModel)
	}
	// Simulate Windows coninput spurious NUL rune on modifier key press.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{0}})
	m = next.(EnrollWizardModel)

	// Bracketed paste with trailing CRLF and tab must insert at cursor without changing focus or submitting.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("fleet.\r\n\t"), Paste: true})
	m = next.(EnrollWizardModel)
	if m.form.focus != 0 || m.form.completed || m.form.cancelled {
		t.Fatalf("paste changed focus or state: focus=%d completed=%t cancelled=%t", m.form.focus, m.form.completed, m.form.cancelled)
	}
	if got := string(m.form.inputs[0]); got != "https://fleet.example.com" {
		t.Fatalf("field 0 = %q, want %q", got, "https://fleet.example.com")
	}

	// Move to Invitation Token (field 1) and test Ctrl+V clipboard paste.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(EnrollWizardModel)
	readClipboard = func() (string, error) {
		return "arimms_inv_secret123\r\n", nil
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = next.(EnrollWizardModel)
	if m.form.focus != 1 || m.form.completed || m.form.cancelled {
		t.Fatalf("Ctrl+V changed focus or state: focus=%d completed=%t cancelled=%t", m.form.focus, m.form.completed, m.form.cancelled)
	}
	if got := string(m.form.inputs[1]); got != "arimms_inv_secret123" {
		t.Fatalf("token = %q, want %q", got, "arimms_inv_secret123")
	}
	view := m.View()
	if strings.Contains(view, "arimms_inv_secret123") {
		t.Fatalf("invitation token must remain masked in View():\n%s", view)
	}
	if !strings.Contains(view, strings.Repeat("*", len("arimms_inv_secret123"))) {
		t.Fatalf("expected masked asterisks in View():\n%s", view)
	}

	// Clipboard error sets errMsg without changing focus.
	readClipboard = func() (string, error) {
		return "", fmt.Errorf("clipboard unavailable")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = next.(EnrollWizardModel)
	if m.form.focus != 1 || m.form.errMsg != "clipboard unavailable" {
		t.Fatalf("expected errMsg='clipboard unavailable' at focus 1, got focus=%d err=%q", m.form.focus, m.form.errMsg)
	}

	// Ctrl+V on a toggle field is a no-op and does not error or flip state.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(EnrollWizardModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = next.(EnrollWizardModel)
	if m.form.focus != 2 || m.form.boolValue(2) {
		t.Fatalf("Ctrl+V on toggle must be a no-op: focus=%d checked=%t", m.form.focus, m.form.boolValue(2))
	}

	// Ctrl+V on Submit button is a no-op and does not submit.
	for m.form.focus < len(m.form.fields) {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
		m = next.(EnrollWizardModel)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = next.(EnrollWizardModel)
	if m.form.completed {
		t.Fatal("Ctrl+V on Submit button must not submit form")
	}
}

func TestEnrollWizardModelWithDefaultsPrefillsAndFocusesToken(t *testing.T) {
	m := NewEnrollWizardModelWithDefaults(EnrollWizardDefaults{
		FleetOrigin:         "https://fleet.example.com:28081",
		Environment:         "prod",
		HostTags:            map[string]string{"role": "db", "rack": "r1"},
		ReEnroll:            true,
		ProvisionSupervisor: true,
		DetectedCAFile:      "/etc/ar-imms/certs/fleet-root.crt",
	})
	if m.form.focus != 1 {
		t.Fatalf("initial focus = %d, want 1 (Invitation Token)", m.form.focus)
	}
	view := m.View()
	if !strings.Contains(view, "TLS Trust: auto-detected (fleet-root.crt)") {
		t.Fatalf("expected auto-detected CA subtitle in View():\n%s", view)
	}
	if !strings.Contains(view, "[x]") {
		t.Fatalf("expected checked toggle indicator in View():\n%s", view)
	}
	for _, r := range "arimms_inv_prefill" {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(EnrollWizardModel)
	}
	for range 6 {
		next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = next.(EnrollWizardModel)
	}
	if !m.form.completed {
		t.Fatalf("expected completed form after 6 Enters, focus=%d err=%q", m.form.focus, m.form.errMsg)
	}
	res := m.Result()
	if res.FleetOrigin != "https://fleet.example.com:28081" ||
		res.InvitationToken != "arimms_inv_prefill" ||
		!res.ReEnroll ||
		!res.ProvisionSupervisor ||
		res.Environment != "prod" ||
		res.HostTags["rack"] != "r1" ||
		res.HostTags["role"] != "db" {
		t.Fatalf("unexpected prefilled wizard result: %+v", res)
	}
}

func TestInstallWizardModelPasteAndCtrlV(t *testing.T) {
	origClipboard := readClipboard
	t.Cleanup(func() { readClipboard = origClipboard })

	m := NewInstallWizardModel("127.0.0.1:14319")

	// Paste OpAMP Server URL via Ctrl+V.
	readClipboard = func() (string, error) {
		return "wss://fleet.example.com:28082/v1/opamp\r\n", nil
	}
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	m = next.(InstallWizardModel)
	if m.form.focus != 0 || m.form.completed {
		t.Fatalf("Ctrl+V changed focus or submitted: focus=%d completed=%t", m.form.focus, m.form.completed)
	}

	// Move to OTLP CA File (field 2) and bracketed-paste.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(InstallWizardModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(InstallWizardModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("C:\\certs\\ca.pem\n"), Paste: true})
	m = next.(InstallWizardModel)
	if m.form.focus != 2 || m.form.completed {
		t.Fatalf("bracketed paste changed focus or submitted: focus=%d completed=%t", m.form.focus, m.form.completed)
	}

	res := m.Result()
	if res.OpAMPServerURL != "wss://fleet.example.com:28082/v1/opamp" || res.OTLPCAFile != `C:\certs\ca.pem` {
		t.Fatalf("unexpected install wizard result: %+v", res)
	}
}

func TestWizardProgramBracketedPasteEndToEnd(t *testing.T) {
	inR, inW := io.Pipe()
	var out bytes.Buffer

	p := tea.NewProgram(NewEnrollWizardModel(), tea.WithInput(inR), tea.WithOutput(&out))
	done := make(chan EnrollWizardModel, 1)
	errCh := make(chan error, 1)
	go func() {
		finalModel, err := p.Run()
		if err != nil {
			errCh <- err
			return
		}
		done <- finalModel.(EnrollWizardModel)
	}()

	// Send bracketed paste for Fleet URL, Enter to Token, bracketed paste for Token, then navigate to Submit and Enter.
	go func() {
		defer inW.Close()
		time.Sleep(50 * time.Millisecond)
		_, _ = io.WriteString(inW, "\x1b[200~https://fleet.example.com\r\n\x1b[201~")
		_, _ = io.WriteString(inW, "\r")
		_, _ = io.WriteString(inW, "\x1b[200~arimms_inv_e2e_token\n\x1b[201~")
		_, _ = io.WriteString(inW, "\r\r\r\r\r\r")
	}()

	select {
	case err := <-errCh:
		t.Fatalf("program failed: %v", err)
	case m := <-done:
		res := m.Result()
		if res.FleetOrigin != "https://fleet.example.com" || res.InvitationToken != "arimms_inv_e2e_token" {
			t.Fatalf("unexpected E2E result: %+v", res)
		}
		if strings.Contains(out.String(), "arimms_inv_e2e_token") {
			t.Fatal("rendered output leaked unmasked invitation token")
		}
	case <-time.After(5 * time.Second):
		p.Kill()
		t.Fatal("timed out waiting for wizard program")
	}
}

func TestStatusViewModelRendersTelemetryAndEliminatesUnknownNoise(t *testing.T) {
	report := diagnostics.Report{
		AgentID: "agent-1",
		Fleet:   diagnostics.ProbeResult{Endpoint: "wss://fleet.example/v1/opamp", Reachable: true, LatencyMS: 12},
		Gateway: diagnostics.ProbeResult{Endpoint: "https://ingress.example:14319", Reachable: true, LatencyMS: 15},
		Telemetry: diagnostics.TelemetryStatus{
			Observed:       true,
			State:          "failing",
			PointsReceived: 120,
			PointsSent:     0,
			PointsFailed:   120,
			Detail:         "0 sent, 120 failed — check OTLP auth or gateway",
		},
		Dependencies: diagnostics.DependencySummary{
			Enabled: []string{"libre-hardware-monitor", "windows-exporter"},
		},
		Supervisor: diagnostics.RuntimeStatus{BinaryPresent: true, ConfigHash: "abc123def456"},
		Collector:  diagnostics.RuntimeStatus{BinaryPresent: true},
	}
	live := &agenthealth.Snapshot{
		Status: agenthealth.StatusHealthy,
		Assessment: agenthealth.Assessment{
			Components: []agenthealth.ComponentEvidence{
				{Component: agenthealth.ComponentAgentRuntime, State: agenthealth.EvidenceHealthy, ReasonCode: "status_snapshot_generated"},
				{Component: agenthealth.ComponentSupervisor, State: agenthealth.EvidenceHealthy, ReasonCode: "managed_supervisor_collector_ready"},
				{Component: agenthealth.ComponentCollector, State: agenthealth.EvidenceHealthy, ReasonCode: "collector_ready"},
				{Component: agenthealth.ComponentTelemetryDelivery, State: agenthealth.EvidenceUnknown, ReasonCode: "backend_receipt_not_measured"},
			},
		},
	}

	m := NewStatusModel(report, live, true)
	view := m.View()
	if !strings.Contains(view, "DELIVERY FAILING") {
		t.Fatalf("expected DELIVERY FAILING top badge when telemetry is failing:\n%s", view)
	}
	if !strings.Contains(view, "libre-hardware-monitor, windows-exporter") {
		t.Fatalf("expected enabled exporters in view:\n%s", view)
	}
	if !strings.Contains(view, "remote-managed") {
		t.Fatalf("expected remote-managed configuration in Doctor Evidence:\n%s", view)
	}
	if strings.Contains(view, "not measured locally") {
		t.Fatalf("expected misleading unknown delivery text to be replaced:\n%s", view)
	}
}

func TestHomeMenuModelNavigationAndSelection(t *testing.T) {
	m := NewHomeMenuModel(HomeSummary{
		Version:         "v0.2.3",
		AgentID:         "agent-1",
		FleetReachable:  true,
		FleetConfigured: true,
		TelemetryState:  "delivering",
		TelemetryDetail: "500 pts sent, 0 failed",
	})
	view := m.View()
	if !strings.Contains(view, "Command Center") || !strings.Contains(view, "delivering") {
		t.Fatalf("unexpected Home Menu view:\n%s", view)
	}

	// Move down twice -> index 2 (Install / Configure Agent), then press Enter.
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m = next.(HomeMenuModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	m = next.(HomeMenuModel)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(HomeMenuModel)
	if m.SelectedAction() != HomeActionInstall {
		t.Fatalf("SelectedAction() = %v, want HomeActionInstall", m.SelectedAction())
	}

	// Number hotkey '5' selects Doctor directly.
	m2 := NewHomeMenuModel(HomeSummary{})
	next, _ = m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'5'}})
	m2 = next.(HomeMenuModel)
	if m2.SelectedAction() != HomeActionDoctor {
		t.Fatalf("hotkey '5' SelectedAction() = %v, want HomeActionDoctor", m2.SelectedAction())
	}

	// Esc exits cleanly.
	m3 := NewHomeMenuModel(HomeSummary{})
	next, _ = m3.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m3 = next.(HomeMenuModel)
	if m3.SelectedAction() != HomeActionExit {
		t.Fatalf("Esc SelectedAction() = %v, want HomeActionExit", m3.SelectedAction())
	}
}

func TestFormatVersionLabel(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "v0.2"},
		{"unknown", "v0.2"},
		{"v0.2.3", "v0.2.3"},
		{"v0.2.3+dirty", "v0.2.3-dev"},
		{"v0.2.3-0.20261219101152-dab50e7f38f7+dirty", "v0.2.3-dev"},
	}
	for _, tc := range cases {
		if got := FormatVersionLabel(tc.in); got != tc.want {
			t.Fatalf("FormatVersionLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCommandCenterTransitionsWithoutQuittingAltScreen(t *testing.T) {
	var enrolledOrigin string
	var uninstalled bool
	cb := CommandCenterCallbacks{
		FetchStatus: func(context.Context) (diagnostics.Report, *agenthealth.Snapshot) {
			return diagnostics.Report{
				AgentID: "agent-1",
				Fleet:   diagnostics.ProbeResult{Endpoint: "wss://fleet.example/v1/opamp", Reachable: true, LatencyMS: 10},
			}, &agenthealth.Snapshot{Status: agenthealth.StatusHealthy}
		},
		LoadEnrollDefaults: func() EnrollWizardDefaults {
			return EnrollWizardDefaults{FleetOrigin: "https://fleet.example:28081", ProvisionSupervisor: true}
		},
		ExecuteEnroll: func(_ context.Context, res EnrollPromptResult) (string, error) {
			enrolledOrigin = res.FleetOrigin
			return "Fleet enrollment complete", nil
		},
		ExecuteUninstall: func(context.Context) (string, error) {
			uninstalled = true
			return "Uninstalled cleanly", nil
		},
	}

	m := NewCommandCenterModel(context.Background(), HomeSummary{Version: "v0.2.3"}, cb)

	// 1) Home -> Status ('1') -> Esc returns to Home without quitting alt-screen.
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenStatus || cmd == nil {
		t.Fatalf("expected ccScreenStatus with fetch cmd, got screen=%v cmd=%v", m.screen, cmd)
	}
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenHome {
		t.Fatalf("expected Esc from Status to return to ccScreenHome, got %v", m.screen)
	}
	if cmd != nil {
		if _, isQuit := cmd().(tea.QuitMsg); isQuit {
			t.Fatal("returning from Status to Home must NOT emit tea.QuitMsg")
		}
	}

	// 2) Home -> Enroll ('2') -> type token -> submit -> async result -> Enter back to Home.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'2'}})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenEnroll {
		t.Fatalf("expected ccScreenEnroll, got %v", m.screen)
	}
	for _, r := range "inv_secret_123" {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(CommandCenterModel)
	}
	for range 6 {
		next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = next.(CommandCenterModel)
	}
	if m.screen != ccScreenRunning || cmd == nil {
		t.Fatalf("expected ccScreenRunning after Enroll submit, got screen=%v", m.screen)
	}
	resMsg := cmd()
	next, _ = m.Update(resMsg)
	m = next.(CommandCenterModel)
	if m.screen != ccScreenResult || enrolledOrigin != "https://fleet.example:28081" {
		t.Fatalf("expected ccScreenResult with enrolledOrigin, got screen=%v origin=%q", m.screen, enrolledOrigin)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenHome {
		t.Fatalf("expected Enter from Result to return to ccScreenHome, got %v", m.screen)
	}

	// 3) Home -> Uninstall ('7') -> 'n' cancels -> '7' -> 'y' executes.
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenUninstallConfirm {
		t.Fatalf("expected ccScreenUninstallConfirm, got %v", m.screen)
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenHome || uninstalled {
		t.Fatalf("expected 'n' to cancel uninstall back to Home")
	}
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'7'}})
	m = next.(CommandCenterModel)
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	m = next.(CommandCenterModel)
	if m.screen != ccScreenRunning || cmd == nil {
		t.Fatalf("expected ccScreenRunning after 'y' confirm")
	}
	_ = cmd()
	if !uninstalled {
		t.Fatal("expected ExecuteUninstall callback to run")
	}

	// 4) Exit ('8') emits tea.QuitMsg.
	m.screen = ccScreenHome
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'8'}})
	if cmd == nil {
		t.Fatal("expected quit cmd on Exit")
	}
	if _, isQuit := cmd().(tea.QuitMsg); !isQuit {
		t.Fatal("expected tea.QuitMsg on Exit")
	}
}
