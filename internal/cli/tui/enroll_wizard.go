package tui

import (
	"fmt"
	"io"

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
	form formModel
}

// NewEnrollWizardModel constructs a fresh interactive enrollment wizard.
func NewEnrollWizardModel() EnrollWizardModel {
	return EnrollWizardModel{
		form: newFormModel("AR-IMMS FLEET ENROLLMENT WIZARD", "Enroll", []formField{
			{label: "Fleet Management URL", placeholder: "https://fleet.example.com", required: true},
			{label: "Invitation Token", placeholder: "arimms_inv_...", required: true, masked: true},
			{label: "Fleet CA File", placeholder: "/path/to/fleet-root.crt"},
			{label: "Environment", placeholder: "prod"},
			{label: "Host Tags (k=v,...)", placeholder: "rack=r1,role=db"},
		}),
	}
}

// Init satisfies tea.Model.
func (m EnrollWizardModel) Init() tea.Cmd { return nil }

// Update processes keyboard input across form fields and the Submit button.
func (m EnrollWizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.form.update(msg)
	return m, cmd
}

// View renders the interactive enrollment form.
func (m EnrollWizardModel) View() string {
	return m.form.view()
}

// Result extracts the collected enrollment parameters.
func (m EnrollWizardModel) Result() EnrollPromptResult {
	return EnrollPromptResult{
		FleetOrigin:     m.form.value(0),
		InvitationToken: m.form.value(1),
		FleetCAFile:     m.form.value(2),
		Environment:     m.form.value(3),
		HostTags:        parseHostTagsCSV(m.form.value(4)),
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
	if !ok || m.form.cancelled || !m.form.completed {
		return EnrollPromptResult{}, fmt.Errorf("enrollment cancelled")
	}
	return m.Result(), nil
}
