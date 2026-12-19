package tui

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// EnrollWizardDefaults pre-populates interactive enrollment inputs from local state.
type EnrollWizardDefaults struct {
	FleetOrigin         string
	Environment         string
	HostTags            map[string]string
	ReEnroll            bool
	ProvisionSupervisor bool
	DetectedCAFile      string
}

// EnrollPromptResult captures interactive enrollment inputs collected from the Bubbletea wizard.
type EnrollPromptResult struct {
	FleetOrigin         string
	InvitationToken     string
	FleetCAFile         string
	Environment         string
	HostTags            map[string]string
	ReEnroll            bool
	ProvisionSupervisor bool
}

// EnrollWizardModel guides the user through Fleet enrollment on an interactive TTY.
type EnrollWizardModel struct {
	form formModel
}

// NewEnrollWizardModel constructs a fresh interactive enrollment wizard with default options.
func NewEnrollWizardModel() EnrollWizardModel {
	return NewEnrollWizardModelWithDefaults(EnrollWizardDefaults{
		ProvisionSupervisor: true,
	})
}

// NewEnrollWizardModelWithDefaults constructs an interactive enrollment wizard prefilled from local state.
func NewEnrollWizardModelWithDefaults(defaults EnrollWizardDefaults) EnrollWizardModel {
	fleetOrigin := strings.TrimSpace(defaults.FleetOrigin)
	form := newFormModel("AR-IMMS FLEET ENROLLMENT WIZARD", "Enroll", []formField{
		{label: "Fleet Management URL", placeholder: "https://fleet.example.com:28081", initialValue: fleetOrigin, required: true},
		{label: "Invitation Token", placeholder: "paste single-use invitation token", required: true, masked: true},
		{label: "Re-enroll existing Agent", placeholder: "replace revoked/expired credentials", isToggle: true, defaultChecked: defaults.ReEnroll},
		{label: "Provision & restart Supervisor", placeholder: "apply OpAMP config & restart service", isToggle: true, defaultChecked: defaults.ProvisionSupervisor},
		{label: "Environment", placeholder: "prod", initialValue: strings.TrimSpace(defaults.Environment)},
		{label: "Host Tags (k=v,...)", placeholder: "rack=r1,role=db", initialValue: formatHostTagsCSV(defaults.HostTags)},
	})
	if fleetOrigin != "" {
		form.focus = 1
	}
	if ca := strings.TrimSpace(defaults.DetectedCAFile); ca != "" {
		form.subtitle = fmt.Sprintf("TLS Trust: auto-detected (%s)", filepath.Base(ca))
	}
	return EnrollWizardModel{form: form}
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
		FleetOrigin:         m.form.value(0),
		InvitationToken:     m.form.value(1),
		ReEnroll:            m.form.boolValue(2),
		ProvisionSupervisor: m.form.boolValue(3),
		Environment:         m.form.value(4),
		HostTags:            parseHostTagsCSV(m.form.value(5)),
	}
}

// RunEnrollWizard runs the interactive Bubbletea enrollment wizard on TTYs.
func RunEnrollWizard(stdin io.Reader, stdout io.Writer) (EnrollPromptResult, error) {
	return RunEnrollWizardWithDefaults(stdin, stdout, EnrollWizardDefaults{
		ProvisionSupervisor: true,
	})
}

// RunEnrollWizardWithDefaults runs the interactive Bubbletea enrollment wizard with prefilled defaults.
func RunEnrollWizardWithDefaults(stdin io.Reader, stdout io.Writer, defaults EnrollWizardDefaults) (EnrollPromptResult, error) {
	if !IsInteractiveTTY(stdout) {
		return EnrollPromptResult{}, fmt.Errorf("interactive enrollment wizard requires a TTY; pass --fleet-origin and AR_IMMS_FLEET_INVITATION_TOKEN")
	}
	p := tea.NewProgram(NewEnrollWizardModelWithDefaults(defaults), tea.WithInput(stdin), tea.WithOutput(stdout), tea.WithAltScreen())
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

func formatHostTagsCSV(tags map[string]string) string {
	if len(tags) == 0 {
		return ""
	}
	keys := make([]string, 0, len(tags))
	for k, v := range tags {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", strings.TrimSpace(k), strings.TrimSpace(tags[k])))
	}
	return strings.Join(parts, ",")
}
