package tui

import (
	"fmt"
	"io"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// InstallPromptResult captures interactive installation inputs collected from the Bubbletea wizard.
type InstallPromptResult struct {
	OpAMPServerURL  string
	GatewayEndpoint string
	OTLPCAFile      string
	Environment     string
	HostTags        map[string]string
}

// InstallWizardModel guides the user through Agent installation on an interactive TTY.
type InstallWizardModel struct {
	step           int
	inputs         [5][]rune
	cursors        [5]int
	defaultGateway string
	width          int
	errMsg         string
	completed      bool
	cancelled      bool
}

var installPrompts = [5]struct {
	title       string
	placeholder string
	required    bool
}{
	{title: "Fleet OpAMP Server URL", placeholder: "wss://fleet.example.com:28082/v1/opamp", required: true},
	{title: "OTLP Gateway Endpoint (optional)", placeholder: "127.0.0.1:14319"},
	{title: "OTLP CA File (optional)", placeholder: "/path/to/ingress-root.crt"},
	{title: "Environment (optional)", placeholder: "prod"},
	{title: "Host Tags (optional, k=v,...)", placeholder: "rack=r1,role=app"},
}

// NewInstallWizardModel constructs a fresh interactive installation wizard.
func NewInstallWizardModel(defaultGateway string) InstallWizardModel {
	return InstallWizardModel{
		defaultGateway: strings.TrimSpace(defaultGateway),
		width:          defaultCardWidth,
	}
}

// Init satisfies tea.Model.
func (m InstallWizardModel) Init() tea.Cmd { return nil }

// Update processes keyboard input, cursor movement, and back-navigation across the 5 install steps.
func (m InstallWizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = clampWidth(msg.Width - 2)
		}
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			m.cancelled = true
			return m, tea.Quit
		case tea.KeyShiftTab, tea.KeyUp:
			if m.step > 0 {
				m.step--
				m.errMsg = ""
			}
			return m, nil
		case tea.KeyEnter:
			val := strings.TrimSpace(string(m.inputs[m.step]))
			if installPrompts[m.step].required && val == "" {
				m.errMsg = installPrompts[m.step].title + " is required"
				return m, nil
			}
			m.errMsg = ""
			if m.step == len(installPrompts)-1 {
				m.completed = true
				return m, tea.Quit
			}
			m.step++
			return m, nil
		case tea.KeyLeft:
			if m.cursors[m.step] > 0 {
				m.cursors[m.step]--
			}
			return m, nil
		case tea.KeyRight:
			if m.cursors[m.step] < len(m.inputs[m.step]) {
				m.cursors[m.step]++
			}
			return m, nil
		case tea.KeyHome, tea.KeyCtrlA:
			m.cursors[m.step] = 0
			return m, nil
		case tea.KeyEnd, tea.KeyCtrlE:
			m.cursors[m.step] = len(m.inputs[m.step])
			return m, nil
		case tea.KeyCtrlU:
			m.inputs[m.step] = nil
			m.cursors[m.step] = 0
			return m, nil
		case tea.KeyBackspace:
			pos := m.cursors[m.step]
			if pos > 0 {
				buf := m.inputs[m.step]
				m.inputs[m.step] = append(buf[:pos-1], buf[pos:]...)
				m.cursors[m.step] = pos - 1
			}
			return m, nil
		case tea.KeyDelete:
			pos := m.cursors[m.step]
			if pos < len(m.inputs[m.step]) {
				buf := m.inputs[m.step]
				m.inputs[m.step] = append(buf[:pos], buf[pos+1:]...)
			}
			return m, nil
		case tea.KeySpace:
			m.insertRunes([]rune{' '})
			return m, nil
		case tea.KeyRunes:
			m.insertRunes(msg.Runes)
			return m, nil
		}
	}
	return m, nil
}

func (m *InstallWizardModel) insertRunes(runes []rune) {
	if len(runes) == 0 {
		return
	}
	pos := m.cursors[m.step]
	buf := m.inputs[m.step]
	next := make([]rune, 0, len(buf)+len(runes))
	next = append(next, buf[:pos]...)
	next = append(next, runes...)
	next = append(next, buf[pos:]...)
	m.inputs[m.step] = next
	m.cursors[m.step] = pos + len(runes)
}

// View renders the interactive installation wizard.
func (m InstallWizardModel) View() string {
	var b strings.Builder
	b.WriteString(styleHeader.Render(" AR-IMMS AGENT INSTALL WIZARD "))
	b.WriteString("  ")
	b.WriteString(styleDim.Render(fmt.Sprintf("step %d/%d", m.step+1, len(installPrompts))))
	b.WriteString("\n\n")
	for i, p := range installPrompts {
		prefix := "  "
		if i == m.step {
			prefix = styleBadgeOK.Render(">") + " "
		} else if i < m.step {
			prefix = styleOK.Render("✓ ")
		}
		placeholder := p.placeholder
		if i == 1 && m.defaultGateway != "" {
			placeholder = "default: " + m.defaultGateway
		}
		raw := m.inputs[i]
		var display string
		if i == m.step {
			pos := m.cursors[i]
			if pos > len(raw) {
				pos = len(raw)
			}
			if len(raw) == 0 {
				display = styleOK.Render("▌") + styleHint.Render(placeholder)
			} else {
				display = string(raw[:pos]) + styleOK.Render("▌") + string(raw[pos:])
			}
		} else if len(raw) > 0 {
			display = styleValue.Render(string(raw))
		} else if i == 1 && m.defaultGateway != "" {
			display = styleDim.Render(m.defaultGateway)
		} else {
			display = styleDim.Render("-")
		}
		b.WriteString(fmt.Sprintf("%s%s: %s\n", prefix, p.title, display))
	}
	if m.errMsg != "" {
		b.WriteString("\n" + styleBadgeErr.Render(" "+m.errMsg+" ") + "\n")
	}
	b.WriteString("\n" + styleHint.Render("enter: next/install • shift+tab/↑: back • ←/→/ctrl+u: edit • esc: cancel"))
	return styleCard.MaxWidth(clampWidth(m.width)).Render(b.String()) + "\n"
}

// Result extracts the collected installation parameters.
func (m InstallWizardModel) Result() InstallPromptResult {
	tags := map[string]string{}
	for _, entry := range strings.Split(string(m.inputs[4]), ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(entry), "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && v != "" {
			tags[k] = v
		}
	}
	gw := strings.TrimSpace(string(m.inputs[1]))
	if gw == "" {
		gw = m.defaultGateway
	}
	return InstallPromptResult{
		OpAMPServerURL:  strings.TrimSpace(string(m.inputs[0])),
		GatewayEndpoint: gw,
		OTLPCAFile:      strings.TrimSpace(string(m.inputs[2])),
		Environment:     strings.TrimSpace(string(m.inputs[3])),
		HostTags:        tags,
	}
}

// RunInstallWizard runs the interactive Bubbletea installation wizard on TTYs.
func RunInstallWizard(stdin io.Reader, stdout io.Writer, defaultGateway string) (InstallPromptResult, error) {
	if !IsInteractiveTTY(stdout) {
		return InstallPromptResult{}, fmt.Errorf("interactive install wizard requires a TTY; pass --opamp-server-url")
	}
	p := tea.NewProgram(NewInstallWizardModel(defaultGateway), tea.WithInput(stdin), tea.WithOutput(stdout))
	finalModel, err := p.Run()
	if err != nil {
		return InstallPromptResult{}, err
	}
	m, ok := finalModel.(InstallWizardModel)
	if !ok || m.cancelled || !m.completed {
		return InstallPromptResult{}, fmt.Errorf("installation cancelled")
	}
	return m.Result(), nil
}
