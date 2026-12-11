package tui

import (
	"fmt"
	"io"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// EnrollPromptResult captures interactive enrollment inputs collected from the Bubbletea wizard.
type EnrollPromptResult struct {
	FleetOrigin     string
	InvitationToken string
	FleetCAFile     string
	Environment     string
	HostTags        map[string]string
}

// EnrollWizardModel guides the user through Fleet enrollment on an interactive TTY.
type EnrollWizardModel struct {
	step      int
	inputs    [5][]rune
	cursors   [5]int
	width     int
	errMsg    string
	completed bool
	cancelled bool
}

var enrollPrompts = [5]struct {
	title       string
	placeholder string
	masked      bool
}{
	{title: "Fleet Management URL", placeholder: "https://fleet.example.com"},
	{title: "Invitation Token", placeholder: "arimms_inv_...", masked: true},
	{title: "Fleet CA File (optional)", placeholder: "/path/to/fleet-root.crt"},
	{title: "Environment (optional)", placeholder: "prod"},
	{title: "Host Tags (optional, k=v,...)", placeholder: "rack=r1,role=db"},
}

// NewEnrollWizardModel constructs a fresh interactive enrollment wizard.
func NewEnrollWizardModel() EnrollWizardModel {
	return EnrollWizardModel{width: defaultCardWidth}
}

// Init satisfies tea.Model.
func (m EnrollWizardModel) Init() tea.Cmd { return nil }

// Update processes keyboard input, cursor movement, and back-navigation across the 5 enrollment steps.
func (m EnrollWizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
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
			if m.step < 2 && val == "" {
				m.errMsg = enrollPrompts[m.step].title + " is required"
				return m, nil
			}
			m.errMsg = ""
			if m.step == len(enrollPrompts)-1 {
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

func (m *EnrollWizardModel) insertRunes(runes []rune) {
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

// View renders the interactive enrollment wizard.
func (m EnrollWizardModel) View() string {
	var b strings.Builder
	b.WriteString(styleHeader.Render(" AR-IMMS FLEET ENROLLMENT WIZARD "))
	b.WriteString("  ")
	b.WriteString(styleDim.Render(fmt.Sprintf("step %d/%d", m.step+1, len(enrollPrompts))))
	b.WriteString("\n\n")
	for i, p := range enrollPrompts {
		prefix := "  "
		if i == m.step {
			prefix = styleBadgeOK.Render(">") + " "
		} else if i < m.step {
			prefix = styleOK.Render("✓ ")
		}
		raw := m.inputs[i]
		var display string
		if i == m.step {
			shown := raw
			if p.masked {
				shown = []rune(strings.Repeat("*", len(raw)))
			}
			pos := m.cursors[i]
			if pos > len(shown) {
				pos = len(shown)
			}
			if len(shown) == 0 {
				display = styleOK.Render("▌") + styleHint.Render(p.placeholder)
			} else {
				display = string(shown[:pos]) + styleOK.Render("▌") + string(shown[pos:])
			}
		} else if len(raw) > 0 {
			if p.masked {
				display = styleDim.Render(strings.Repeat("*", len(raw)))
			} else {
				display = styleValue.Render(string(raw))
			}
		} else {
			display = styleDim.Render("-")
		}
		b.WriteString(fmt.Sprintf("%s%s: %s\n", prefix, p.title, display))
	}
	if m.errMsg != "" {
		b.WriteString("\n" + styleBadgeErr.Render(" "+m.errMsg+" ") + "\n")
	}
	b.WriteString("\n" + styleHint.Render("enter: next/submit • shift+tab/↑: back • ←/→/ctrl+u: edit • esc: cancel"))
	return styleCard.MaxWidth(clampWidth(m.width)).Render(b.String()) + "\n"
}

// Result extracts the collected enrollment parameters.
func (m EnrollWizardModel) Result() EnrollPromptResult {
	tags := map[string]string{}
	for _, entry := range strings.Split(string(m.inputs[4]), ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(entry), "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && v != "" {
			tags[k] = v
		}
	}
	return EnrollPromptResult{
		FleetOrigin:     strings.TrimSpace(string(m.inputs[0])),
		InvitationToken: strings.TrimSpace(string(m.inputs[1])),
		FleetCAFile:     strings.TrimSpace(string(m.inputs[2])),
		Environment:     strings.TrimSpace(string(m.inputs[3])),
		HostTags:        tags,
	}
}

// RunEnrollWizard runs the interactive Bubbletea enrollment wizard on TTYs.
func RunEnrollWizard(stdin io.Reader, stdout io.Writer) (EnrollPromptResult, error) {
	if !IsInteractiveTTY(stdout) {
		return EnrollPromptResult{}, fmt.Errorf("interactive enrollment wizard requires a TTY; pass --fleet-origin and AR_IMMS_FLEET_INVITATION_TOKEN")
	}
	p := tea.NewProgram(NewEnrollWizardModel(), tea.WithInput(stdin), tea.WithOutput(stdout))
	finalModel, err := p.Run()
	if err != nil {
		return EnrollPromptResult{}, err
	}
	m, ok := finalModel.(EnrollWizardModel)
	if !ok || m.cancelled || !m.completed {
		return EnrollPromptResult{}, fmt.Errorf("enrollment cancelled")
	}
	return m.Result(), nil
}
