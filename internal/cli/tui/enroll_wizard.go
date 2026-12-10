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
	Environment     string
	HostTags        map[string]string
}

// EnrollWizardModel guides the user through Fleet enrollment on an interactive TTY.
type EnrollWizardModel struct {
	step      int
	inputs    [4]string
	errMsg    string
	completed bool
	cancelled bool
}

var enrollPrompts = [4]struct {
	title       string
	placeholder string
	masked      bool
}{
	{title: "Fleet Management URL", placeholder: "https://fleet.example.com"},
	{title: "Invitation Token", placeholder: "arimms_inv_...", masked: true},
	{title: "Environment (optional)", placeholder: "prod"},
	{title: "Host Tags (optional, k=v,...)", placeholder: "rack=r1,role=db"},
}

// NewEnrollWizardModel constructs a fresh interactive enrollment wizard.
func NewEnrollWizardModel() EnrollWizardModel {
	return EnrollWizardModel{}
}

// Init satisfies tea.Model.
func (m EnrollWizardModel) Init() tea.Cmd { return nil }

// Update processes keyboard input across the 4 enrollment steps.
func (m EnrollWizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC, tea.KeyEsc:
			m.cancelled = true
			return m, tea.Quit
		case tea.KeyEnter:
			val := strings.TrimSpace(m.inputs[m.step])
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
		case tea.KeyBackspace, tea.KeyDelete:
			if len(m.inputs[m.step]) > 0 {
				runes := []rune(m.inputs[m.step])
				m.inputs[m.step] = string(runes[:len(runes)-1])
			}
			return m, nil
		case tea.KeyRunes, tea.KeySpace:
			m.inputs[m.step] += string(msg.Runes)
			return m, nil
		}
	}
	return m, nil
}

// View renders the interactive enrollment wizard.
func (m EnrollWizardModel) View() string {
	var b strings.Builder
	b.WriteString(styleHeader.Render(" AR-IMMS FLEET ENROLLMENT WIZARD "))
	b.WriteString("\n\n")
	for i, p := range enrollPrompts {
		prefix := "  "
		if i == m.step {
			prefix = styleBadgeOK.Render(">") + " "
		} else if i < m.step {
			prefix = styleSection.Render("✓ ")
		}
		display := m.inputs[i]
		if p.masked && display != "" {
			display = strings.Repeat("*", len([]rune(display)))
		}
		if display == "" && i == m.step {
			display = styleHint.Render(p.placeholder)
		}
		b.WriteString(fmt.Sprintf("%s%s: %s\n", prefix, p.title, display))
	}
	if m.errMsg != "" {
		b.WriteString("\n" + styleBadgeErr.Render(" "+m.errMsg+" ") + "\n")
	}
	b.WriteString("\n" + styleHint.Render("enter: next/submit • esc/ctrl+c: cancel"))
	return styleCard.Render(b.String()) + "\n"
}

// Result extracts the collected enrollment parameters.
func (m EnrollWizardModel) Result() EnrollPromptResult {
	tags := map[string]string{}
	for _, entry := range strings.Split(m.inputs[3], ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(entry), "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && v != "" {
			tags[k] = v
		}
	}
	return EnrollPromptResult{
		FleetOrigin:     strings.TrimSpace(m.inputs[0]),
		InvitationToken: strings.TrimSpace(m.inputs[1]),
		Environment:     strings.TrimSpace(m.inputs[2]),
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
