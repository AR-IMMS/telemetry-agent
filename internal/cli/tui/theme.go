package tui

import (
	"io"
	"os"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-isatty"
)

var (
	colorPrimary = lipgloss.Color("#38BDF8")
	colorAccent  = lipgloss.Color("#A78BFA")
	colorSuccess = lipgloss.Color("#34D399")
	colorWarn    = lipgloss.Color("#FBBF24")
	colorDanger  = lipgloss.Color("#F87171")
	colorMuted   = lipgloss.Color("#94A3B8")
	colorBorder  = lipgloss.Color("#334155")

	styleHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#0F172A")).
			Background(colorPrimary).
			Padding(0, 1)

	styleSection = lipgloss.NewStyle().
			Bold(true).
			Foreground(colorAccent)

	styleLabel = lipgloss.NewStyle().
			Width(22).
			Foreground(colorMuted)

	styleValue = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#F8FAFC"))

	styleOK = lipgloss.NewStyle().
		Foreground(colorSuccess)

	styleWarn = lipgloss.NewStyle().
			Foreground(colorWarn)

	styleErr = lipgloss.NewStyle().
			Foreground(colorDanger)

	styleDim = lipgloss.NewStyle().
			Foreground(colorMuted)
	styleCard = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colorBorder).
			Padding(1, 2)

	styleBadgeOK = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#022C22")).
			Background(colorSuccess).
			Padding(0, 1)

	styleBadgeWarn = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#451A03")).
			Background(colorWarn).
			Padding(0, 1)

	styleBadgeErr = lipgloss.NewStyle().
			Bold(true).
			Foreground(lipgloss.Color("#450A0A")).
			Background(colorDanger).
			Padding(0, 1)

	styleHint = lipgloss.NewStyle().
			Foreground(colorMuted).
			Italic(true)
)

// NoColorEnabled reports whether the environment disables ANSI color output.
func NoColorEnabled() bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok && os.Getenv("NO_COLOR") != "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb")
}

// IsInteractiveTTY reports whether w is backed by a terminal device.
func IsInteractiveTTY(w io.Writer) bool {
	file, ok := w.(*os.File)
	if !ok || file == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb") {
		return false
	}
	fd := file.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}
