package tui

import (
	"fmt"
	"io"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// HomeAction identifies the command selected from the interactive Home Menu.
type HomeAction int

const (
	HomeActionNone HomeAction = iota
	HomeActionStatusWatch
	HomeActionEnroll
	HomeActionInstall
	HomeActionDependencies
	HomeActionDoctor
	HomeActionLogs
	HomeActionUninstall
	HomeActionExit
)

// HomeSummary displays live Agent health context in the Home Menu header.
type HomeSummary struct {
	Version         string
	AgentID         string
	FleetReachable  bool
	FleetConfigured bool
	TelemetryState  string
	TelemetryDetail string
}

type homeMenuItem struct {
	action HomeAction
	title  string
	desc   string
}

var defaultHomeMenuItems = []homeMenuItem{
	{action: HomeActionStatusWatch, title: "Live Status & Watch", desc: "Real-time Agent, Fleet, Gateway, and Telemetry status"},
	{action: HomeActionEnroll, title: "Enroll / Re-enroll with Fleet", desc: "Bind or re-bind this host using a Fleet invitation token"},
	{action: HomeActionInstall, title: "Install / Configure Agent", desc: "Set up binaries, OS service, OTLP gateway, and PATH"},
	{action: HomeActionDependencies, title: "Manage Exporters", desc: "Inspect installed exporters (windows/node/LHM)"},
	{action: HomeActionDoctor, title: "Deep Diagnostics (Doctor)", desc: "Inspect component evidence and remediation hints"},
	{action: HomeActionLogs, title: "View Recent Logs", desc: "Show the last 50 lines of Agent service logs"},
	{action: HomeActionUninstall, title: "Uninstall Agent", desc: "Stop and remove the Agent service"},
	{action: HomeActionExit, title: "Exit", desc: "Close agentctl"},
}

// HomeMenuModel is a Bubbletea launcher menu for interactive TTY sessions.
type HomeMenuModel struct {
	Summary  HomeSummary
	items    []homeMenuItem
	cursor   int
	selected HomeAction
	quitting bool
	width    int
}

// NewHomeMenuModel constructs a Home Menu model with the given live summary.
func NewHomeMenuModel(summary HomeSummary) HomeMenuModel {
	return HomeMenuModel{
		Summary: summary,
		items:   defaultHomeMenuItems,
		width:   defaultCardWidth,
	}
}

// Init satisfies tea.Model.
func (m HomeMenuModel) Init() tea.Cmd { return nil }

// Update handles arrow/vim navigation, number hotkeys 1-8, Enter, and quit keys.
func (m HomeMenuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.width = clampWidth(msg.Width - 2)
		}
	case tea.KeyMsg:
		switch msg.String() {
		case "up", "k":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down", "j":
			if m.cursor < len(m.items)-1 {
				m.cursor++
			}
		case "enter":
			m.selected = m.items[m.cursor].action
			m.quitting = true
			return m, tea.Quit
		case "q", "esc", "ctrl+c":
			m.selected = HomeActionExit
			m.quitting = true
			return m, tea.Quit
		default:
			if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
				r := msg.Runes[0]
				if r >= '1' && r <= rune('0'+len(m.items)) {
					idx := int(r - '1')
					m.cursor = idx
					m.selected = m.items[idx].action
					m.quitting = true
					return m, tea.Quit
				}
			}
		}
	}
	return m, nil
}

// SelectedAction returns the action chosen by the user.
func (m HomeMenuModel) SelectedAction() HomeAction {
	return m.selected
}

// View renders the styled Command Center menu.
func (m HomeMenuModel) View() string {
	width := clampWidth(m.width)
	var b strings.Builder

	title := " AR-IMMS TELEMETRY AGENT "
	if v := strings.TrimSpace(m.Summary.Version); v != "" {
		title = fmt.Sprintf(" AR-IMMS TELEMETRY AGENT %s ", v)
	}
	b.WriteString(styleHeader.Render(title))
	b.WriteString("  ")
	b.WriteString(m.renderBadge())
	b.WriteString("\n\n")

	if id := strings.TrimSpace(m.Summary.AgentID); id != "" {
		b.WriteString(kvRow("Agent ID", styleValue.Render(id)))
	}
	if m.Summary.TelemetryState != "" {
		b.WriteString(kvRow("Telemetry", formatHomeTelemetry(m.Summary.TelemetryState, m.Summary.TelemetryDetail, width-30)))
	}
	b.WriteString("\n")
	b.WriteString(styleSection.Render("Command Center"))
	b.WriteString("\n")

	for i, item := range m.items {
		num := fmt.Sprintf("%d.", i+1)
		if i == m.cursor {
			b.WriteString(fmt.Sprintf("%s %s %s\n",
				styleOK.Render("› "+num),
				styleValue.Render(item.title),
				styleHint.Render("— "+item.desc),
			))
		} else {
			b.WriteString(fmt.Sprintf("  %s %s %s\n",
				styleDim.Render(num),
				styleDim.Render(item.title),
				styleHint.Render("— "+item.desc),
			))
		}
	}

	b.WriteString("\n")
	b.WriteString(styleHint.Render("↑/↓ or 1-8: select  •  enter: run  •  q/esc: exit"))
	return styleCard.MaxWidth(width).Render(b.String()) + "\n"
}

func (m HomeMenuModel) renderBadge() string {
	if m.Summary.FleetReachable {
		if m.Summary.TelemetryState == "failing" {
			return styleBadgeWarn.Render("FLEET CONNECTED • DELIVERY FAILING")
		}
		return styleBadgeOK.Render("FLEET CONNECTED")
	}
	if !m.Summary.FleetConfigured {
		return styleBadgeWarn.Render("NOT ENROLLED")
	}
	return styleBadgeErr.Render("FLEET UNREACHABLE")
}

func formatHomeTelemetry(state, detail string, maxVal int) string {
	trimmed := truncateMiddle(detail, maxVal)
	switch state {
	case "delivering":
		return styleOK.Render("● delivering") + " " + styleDim.Render("("+trimmed+")")
	case "degraded":
		return styleWarn.Render("◐ degraded") + " " + styleDim.Render("("+trimmed+")")
	case "failing":
		return styleErr.Render("✕ failing") + " " + styleDim.Render("("+trimmed+")")
	case "idle":
		return styleDim.Render("○ idle (" + trimmed + ")")
	default:
		return styleDim.Render("○ unavailable")
	}
}

// ClearScreen resets the terminal viewport on interactive TTYs before rendering non-TUI output.
func ClearScreen(w io.Writer) {
	if IsInteractiveTTY(w) {
		_, _ = io.WriteString(w, "\x1b[2J\x1b[H")
	}
}

// RunHomeMenu runs the interactive Home Menu launcher and returns the selected action.
func RunHomeMenu(stdin io.Reader, stdout io.Writer, summary HomeSummary) (HomeAction, error) {
	if !IsInteractiveTTY(stdout) {
		return HomeActionNone, fmt.Errorf("interactive home menu requires a TTY")
	}
	p := tea.NewProgram(NewHomeMenuModel(summary), tea.WithInput(stdin), tea.WithOutput(stdout), tea.WithAltScreen())
	finalModel, err := p.Run()
	if err != nil {
		return HomeActionNone, err
	}
	m, ok := finalModel.(HomeMenuModel)
	if !ok {
		return HomeActionNone, nil
	}
	return m.SelectedAction(), nil
}
