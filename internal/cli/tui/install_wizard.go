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
	form formModel
}

// NewInstallWizardModel constructs a fresh interactive installation wizard.
func NewInstallWizardModel(defaultGateway string) InstallWizardModel {
	gw := strings.TrimSpace(defaultGateway)
	gwPlaceholder := "127.0.0.1:14319"
	if gw != "" {
		gwPlaceholder = "default: " + gw
	}
	return InstallWizardModel{
		form: newFormModel("AR-IMMS AGENT INSTALL WIZARD", "Install", []formField{
			{label: "Fleet OpAMP Server URL", placeholder: "wss://fleet.example.com:28082/v1/opamp", required: true},
			{label: "OTLP Gateway Endpoint", placeholder: gwPlaceholder, defaultValue: gw},
			{label: "OTLP CA File", placeholder: "/path/to/ingress-root.crt"},
			{label: "Environment", placeholder: "prod"},
			{label: "Host Tags (k=v,...)", placeholder: "rack=r1,role=app"},
		}),
	}
}

// Init satisfies tea.Model.
func (m InstallWizardModel) Init() tea.Cmd { return nil }

// Update processes keyboard input across form fields and the Submit button.
func (m InstallWizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmd := m.form.update(msg)
	return m, cmd
}

// View renders the interactive installation form.
func (m InstallWizardModel) View() string {
	return m.form.view()
}

// Result extracts the collected installation parameters.
func (m InstallWizardModel) Result() InstallPromptResult {
	return InstallPromptResult{
		OpAMPServerURL:  m.form.value(0),
		GatewayEndpoint: m.form.value(1),
		OTLPCAFile:      m.form.value(2),
		Environment:     m.form.value(3),
		HostTags:        parseHostTagsCSV(m.form.value(4)),
	}
}

// RunInstallWizard runs the interactive Bubbletea installation wizard on TTYs.
func RunInstallWizard(stdin io.Reader, stdout io.Writer, defaultGateway string) (InstallPromptResult, error) {
	if !IsInteractiveTTY(stdout) {
		return InstallPromptResult{}, fmt.Errorf("interactive install wizard requires a TTY; pass --opamp-server-url")
	}
	p := tea.NewProgram(NewInstallWizardModel(defaultGateway), tea.WithInput(stdin), tea.WithOutput(stdout), tea.WithAltScreen())
	finalModel, err := p.Run()
	if err != nil {
		return InstallPromptResult{}, err
	}
	m, ok := finalModel.(InstallWizardModel)
	if !ok || m.form.cancelled || !m.form.completed {
		return InstallPromptResult{}, fmt.Errorf("installation cancelled")
	}
	return m.Result(), nil
}
