package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

type ccScreen int

const (
	ccScreenHome ccScreen = iota
	ccScreenStatus
	ccScreenEnroll
	ccScreenInstall
	ccScreenRunning
	ccScreenResult
	ccScreenUninstallConfirm
)

// CommandCenterCallbacks wires CLI/service operations into the single-program Command Center TUI.
type CommandCenterCallbacks struct {
	FetchStatus        StatusFetcher
	LoadEnrollDefaults func() EnrollWizardDefaults
	DefaultGateway     string
	ExecuteEnroll      func(context.Context, EnrollPromptResult) (string, error)
	ExecuteInstall     func(context.Context, InstallPromptResult) (string, error)
	FetchExporters     func(context.Context) (string, error)
	FetchLogs          func(context.Context) (string, error)
	ExecuteUninstall   func(context.Context) (string, error)
}

type ccSummaryMsg struct {
	summary HomeSummary
}

type ccActionResultMsg struct {
	title        string
	output       string
	err          error
	reloadAction HomeAction
}

// CommandCenterModel hosts the entire interactive agentctl TUI inside one continuous alt-screen session.
type CommandCenterModel struct {
	ctx          context.Context
	cb           CommandCenterCallbacks
	screen       ccScreen
	width        int
	height       int
	home         HomeMenuModel
	status       StatusViewModel
	enroll       EnrollWizardModel
	install      InstallWizardModel
	busyTitle    string
	resultTitle  string
	resultLines  []string
	resultErr    error
	resultScroll int
	reloadAction HomeAction
}

// NewCommandCenterModel constructs the unified single-program Command Center router.
func NewCommandCenterModel(ctx context.Context, initial HomeSummary, cb CommandCenterCallbacks) CommandCenterModel {
	if ctx == nil {
		ctx = context.Background()
	}
	return CommandCenterModel{
		ctx:    ctx,
		cb:     cb,
		screen: ccScreenHome,
		width:  defaultCardWidth,
		height: 30,
		home:   NewHomeMenuModel(initial),
	}
}

// Init satisfies tea.Model.
func (m CommandCenterModel) Init() tea.Cmd { return nil }

// Update routes messages across embedded sub-models without ever exiting alt-screen until Exit.
func (m CommandCenterModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = clampWidth(msg.Width - 2)
			m.home.width = m.width
			m.status.Width = m.width
			m.enroll.form.width = m.width
			m.install.form.width = m.width
		}
		if msg.Height > 0 {
			m.height = msg.Height
		}
		return m, nil
	case ccSummaryMsg:
		m.home.Summary = msg.summary
		return m, nil
	case ccActionResultMsg:
		m.resultTitle = msg.title
		m.resultLines = splitResultLines(msg.output)
		m.resultErr = msg.err
		m.resultScroll = 0
		m.reloadAction = msg.reloadAction
		m.screen = ccScreenResult
		return m, nil
	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			return m, tea.Quit
		}
	}

	switch m.screen {
	case ccScreenHome:
		return m.updateHome(msg)
	case ccScreenStatus:
		return m.updateStatus(msg)
	case ccScreenEnroll:
		return m.updateEnroll(msg)
	case ccScreenInstall:
		return m.updateInstall(msg)
	case ccScreenUninstallConfirm:
		return m.updateUninstallConfirm(msg)
	case ccScreenResult:
		return m.updateResult(msg)
	default:
		return m, nil
	}
}

func (m CommandCenterModel) updateHome(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, _ := m.home.Update(msg)
	m.home = next.(HomeMenuModel)
	if !m.home.quitting {
		return m, nil
	}
	action := m.home.selected
	m.home.quitting = false
	m.home.selected = HomeActionNone

	switch action {
	case HomeActionNone, HomeActionExit:
		return m, tea.Quit
	case HomeActionStatusWatch:
		return m.enterStatusScreen(false)
	case HomeActionDoctor:
		return m.enterStatusScreen(true)
	case HomeActionEnroll:
		defaults := EnrollWizardDefaults{ProvisionSupervisor: true}
		if m.cb.LoadEnrollDefaults != nil {
			defaults = m.cb.LoadEnrollDefaults()
		}
		m.enroll = NewEnrollWizardModelWithDefaults(defaults)
		m.enroll.form.width = m.width
		m.screen = ccScreenEnroll
		return m, nil
	case HomeActionInstall:
		m.install = NewInstallWizardModel(m.cb.DefaultGateway)
		m.install.form.width = m.width
		m.screen = ccScreenInstall
		return m, nil
	case HomeActionDependencies:
		return m.startAsyncAction("Exporters Status", "Inspecting installed exporters...", HomeActionDependencies, m.cb.FetchExporters)
	case HomeActionLogs:
		return m.startAsyncAction("Agent Service Logs", "Loading recent Agent logs...", HomeActionLogs, m.cb.FetchLogs)
	case HomeActionUninstall:
		m.screen = ccScreenUninstallConfirm
		return m, nil
	default:
		return m, nil
	}
}

func (m CommandCenterModel) enterStatusScreen(showDoctor bool) (tea.Model, tea.Cmd) {
	st := StatusViewModel{
		ShowDoctor:  showDoctor,
		WatchMode:   true,
		BackToMenu:  true,
		Width:       m.width,
		LastRefresh: time.Now(),
		ctx:         m.ctx,
		interval:    2 * time.Second,
		fetch:       m.cb.FetchStatus,
	}
	m.status = st
	m.screen = ccScreenStatus
	if m.cb.FetchStatus == nil {
		return m, nil
	}
	return m, tea.Batch(m.status.runFetchCmd(), m.status.Init())
}

func (m CommandCenterModel) updateStatus(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, isTick := msg.(tickMsg); isTick && m.screen != ccScreenStatus {
		return m, nil
	}
	next, cmd := m.status.Update(msg)
	m.status = next.(StatusViewModel)
	if m.status.quitting {
		m.status.quitting = false
		m.screen = ccScreenHome
		return m, m.refreshHomeSummaryCmd()
	}
	return m, cmd
}

func (m CommandCenterModel) updateEnroll(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, _ := m.enroll.Update(msg)
	m.enroll = next.(EnrollWizardModel)
	if m.enroll.form.cancelled {
		m.screen = ccScreenHome
		return m, nil
	}
	if m.enroll.form.completed {
		res := m.enroll.Result()
		fn := m.cb.ExecuteEnroll
		return m.startAsyncAction("Fleet Enrollment", "Enrolling with Fleet Management Server...", HomeActionNone, func(ctx context.Context) (string, error) {
			if fn == nil {
				return "", fmt.Errorf("enrollment handler not configured")
			}
			return fn(ctx, res)
		})
	}
	return m, nil
}

func (m CommandCenterModel) updateInstall(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, _ := m.install.Update(msg)
	m.install = next.(InstallWizardModel)
	if m.install.form.cancelled {
		m.screen = ccScreenHome
		return m, nil
	}
	if m.install.form.completed {
		res := m.install.Result()
		fn := m.cb.ExecuteInstall
		return m.startAsyncAction("Agent Installation", "Installing Agent binaries & OS service...", HomeActionNone, func(ctx context.Context) (string, error) {
			if fn == nil {
				return "", fmt.Errorf("install handler not configured")
			}
			return fn(ctx, res)
		})
	}
	return m, nil
}

func (m CommandCenterModel) updateUninstallConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch strings.ToLower(key.String()) {
		case "y":
			return m.startAsyncAction("Uninstall Agent", "Stopping and removing Agent service...", HomeActionNone, m.cb.ExecuteUninstall)
		case "n", "esc", "q":
			m.screen = ccScreenHome
		}
	}
	return m, nil
}

func (m CommandCenterModel) updateResult(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		if m.resultScroll > 0 {
			m.resultScroll--
		}
	case "down", "j":
		if maxScroll := m.maxResultScroll(); m.resultScroll < maxScroll {
			m.resultScroll++
		}
	case "pgup":
		m.resultScroll = max(0, m.resultScroll-10)
	case "pgdown":
		m.resultScroll = min(m.maxResultScroll(), m.resultScroll+10)
	case "r":
		switch m.reloadAction {
		case HomeActionDependencies:
			return m.startAsyncAction("Exporters Status", "Inspecting installed exporters...", HomeActionDependencies, m.cb.FetchExporters)
		case HomeActionLogs:
			return m.startAsyncAction("Agent Service Logs", "Loading recent Agent logs...", HomeActionLogs, m.cb.FetchLogs)
		}
	case "enter", "esc", "q":
		m.screen = ccScreenHome
		return m, m.refreshHomeSummaryCmd()
	}
	return m, nil
}

func (m CommandCenterModel) startAsyncAction(title, busy string, reload HomeAction, fn func(context.Context) (string, error)) (tea.Model, tea.Cmd) {
	m.screen = ccScreenRunning
	m.busyTitle = busy
	ctx := m.ctx
	return m, func() tea.Msg {
		if fn == nil {
			return ccActionResultMsg{title: title, err: fmt.Errorf("action handler not configured"), reloadAction: reload}
		}
		out, err := fn(ctx)
		return ccActionResultMsg{title: title, output: out, err: err, reloadAction: reload}
	}
}

func (m CommandCenterModel) refreshHomeSummaryCmd() tea.Cmd {
	fetch := m.cb.FetchStatus
	if fetch == nil {
		return nil
	}
	ctx := m.ctx
	fallbackVer := m.home.Summary.Version
	return func() tea.Msg {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		report, live := fetch(probeCtx)
		summary := SummaryFromReport(report, live)
		if summary.Version == "v0.2" && fallbackVer != "" {
			summary.Version = fallbackVer
		}
		return ccSummaryMsg{summary: summary}
	}
}

// View renders whichever screen is active inside the single continuous alt-screen.
func (m CommandCenterModel) View() string {
	switch m.screen {
	case ccScreenStatus:
		return m.status.View()
	case ccScreenEnroll:
		return m.enroll.View()
	case ccScreenInstall:
		return m.install.View()
	case ccScreenRunning:
		return m.renderRunningView()
	case ccScreenResult:
		return m.renderResultView()
	case ccScreenUninstallConfirm:
		return m.renderUninstallConfirmView()
	default:
		return m.home.View()
	}
}

// RunCommandCenter runs the unified single-program Command Center TUI in alt-screen mode.
func RunCommandCenter(ctx context.Context, stdin io.Reader, stdout io.Writer, initial HomeSummary, cb CommandCenterCallbacks) error {
	if !IsInteractiveTTY(stdout) {
		return fmt.Errorf("interactive command center requires a TTY")
	}
	p := tea.NewProgram(
		NewCommandCenterModel(ctx, initial, cb),
		tea.WithInput(stdin),
		tea.WithOutput(stdout),
		tea.WithAltScreen(),
		tea.WithContext(ctx),
	)
	_, err := p.Run()
	return err
}
