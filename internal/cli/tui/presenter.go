package tui

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// PrintStep writes a numbered operation progress line (e.g. "[1/4] Downloading...").
func PrintStep(w io.Writer, step, total int, message string) {
	prefix := fmt.Sprintf("[%d/%d]", step, total)
	if IsInteractiveTTY(w) && !NoColorEnabled() {
		fmt.Fprintf(w, "%s %s\n", styleDim.Render(prefix), styleValue.Render(message))
		return
	}
	fmt.Fprintf(w, "%s %s\n", prefix, message)
}

// PrintSuccess writes a highlighted success line.
func PrintSuccess(w io.Writer, message string) {
	if IsInteractiveTTY(w) && !NoColorEnabled() {
		fmt.Fprintf(w, "%s %s\n", styleOK.Render("✓"), styleValue.Render(message))
		return
	}
	fmt.Fprintf(w, "OK: %s\n", message)
}

// PrintWarn writes a highlighted warning line.
func PrintWarn(w io.Writer, message string) {
	if IsInteractiveTTY(w) && !NoColorEnabled() {
		fmt.Fprintf(w, "%s %s\n", styleWarn.Render("◐"), styleWarn.Render(message))
		return
	}
	fmt.Fprintf(w, "Warning: %s\n", message)
}

// PrintErrorWithHint writes a consistent error message and an optional recovery hint.
func PrintErrorWithHint(w io.Writer, operation string, err error, hint string) {
	if hint == "" && err != nil {
		hint = SuggestErrorHint(err.Error())
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if IsInteractiveTTY(w) && !NoColorEnabled() {
		if operation != "" {
			fmt.Fprintf(w, "%s %s: %s\n", styleErr.Render("✕"), styleErr.Render(operation), msg)
		} else {
			fmt.Fprintf(w, "%s %s\n", styleErr.Render("✕"), msg)
		}
		if hint != "" {
			fmt.Fprintf(w, "  %s %s\n", styleHint.Render("Try:"), hint)
		}
		return
	}
	if operation != "" {
		fmt.Fprintf(w, "%s: %s\n", operation, msg)
	} else {
		fmt.Fprintln(w, msg)
	}
	if hint != "" {
		fmt.Fprintf(w, "Hint: %s\n", hint)
	}
}

// PrintNextSteps renders a concise numbered list of recommended follow-up commands.
func PrintNextSteps(w io.Writer, steps []string) {
	if len(steps) == 0 {
		return
	}
	if IsInteractiveTTY(w) && !NoColorEnabled() {
		fmt.Fprintf(w, "\n%s\n", styleSection.Render("Next steps:"))
		for i, s := range steps {
			fmt.Fprintf(w, "  %s %s\n", styleDim.Render(fmt.Sprintf("%d.", i+1)), s)
		}
		return
	}
	fmt.Fprintln(w, "\nNext steps:")
	for i, s := range steps {
		fmt.Fprintf(w, "  %d. %s\n", i+1, s)
	}
}

// PrintTable renders a clean aligned table with headers and rows.
func PrintTable(w io.Writer, headers []string, rows [][]string) {
	if len(headers) == 0 {
		return
	}
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = len(h)
	}
	for _, row := range rows {
		for i := 0; i < len(headers) && i < len(row); i++ {
			if len(row[i]) > widths[i] {
				widths[i] = len(row[i])
			}
		}
	}
	styled := IsInteractiveTTY(w) && !NoColorEnabled()
	writeRow := func(cols []string, header bool) {
		var b strings.Builder
		for i := range headers {
			val := ""
			if i < len(cols) {
				val = cols[i]
			}
			padded := val
			if i < len(headers)-1 {
				padded = val + strings.Repeat(" ", widths[i]-len(val)+2)
			}
			if styled && header {
				b.WriteString(styleDim.Render(padded))
			} else {
				b.WriteString(padded)
			}
		}
		fmt.Fprintln(w, b.String())
	}
	writeRow(headers, true)
	for _, row := range rows {
		writeRow(row, false)
	}
}

// ConfirmAction prints an impact summary and prompts the user to confirm before
// executing a destructive operation. When requireWord is non-empty (e.g. "yes"),
// the user must type that exact word; otherwise "y" or "yes" is accepted.
func ConfirmAction(stdin io.Reader, stdout io.Writer, title string, impacts []string, requireWord string) (bool, error) {
	if IsInteractiveTTY(stdout) && !NoColorEnabled() {
		fmt.Fprintf(stdout, "\n%s\n", styleBadgeWarn.Render(" "+title+" "))
	} else {
		fmt.Fprintf(stdout, "\nWARNING: %s\n", title)
	}
	for _, line := range impacts {
		fmt.Fprintf(stdout, "  - %s\n", line)
	}
	if requireWord != "" {
		fmt.Fprintf(stdout, "\nType %q to continue (anything else cancels): ", requireWord)
	} else {
		fmt.Fprint(stdout, "\nContinue? [y/N]: ")
	}
	reader := bufio.NewReader(stdin)
	line, err := reader.ReadString('\n')
	if err != nil && len(line) == 0 {
		return false, err
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	if requireWord != "" {
		return answer == strings.ToLower(requireWord), nil
	}
	return answer == "y" || answer == "yes", nil
}

// SuggestErrorHint returns a concrete remediation hint for common Agent CLI errors.
func SuggestErrorHint(errText string) string {
	lower := strings.ToLower(strings.TrimSpace(errText))
	switch {
	case strings.Contains(lower, "access is denied") || strings.Contains(lower, "permission denied") || strings.Contains(lower, "readonly database"):
		return ElevationHint()
	case strings.Contains(lower, "external agent binary"):
		return "Run uninstall from a copy of agentctl outside the install directory (e.g. your downloaded or repo bin/agentctl binary)."
	case strings.Contains(lower, "connection_refused") || strings.Contains(lower, "actively refused") || strings.Contains(lower, "status endpoint is unavailable"):
		return "Verify the Agent service is running ('agentctl logs' for recent service errors)."
	case strings.Contains(lower, "unknown authority") || strings.Contains(lower, "certificate"):
		return "Pass the private PKI root CA via --fleet-ca-file (enroll) or --otlp-ca-file (install)."
	case strings.Contains(lower, "already exists") || strings.Contains(lower, "in progress"):
		return "Resume an interrupted enrollment with 'agentctl enroll --resume' or replace credentials with '--re-enroll'."
	case strings.Contains(lower, "revoked") || strings.Contains(lower, "unauthorized") || strings.Contains(lower, "401"):
		return "Re-enroll this node with a new invitation token using 'agentctl enroll --re-enroll'."
	default:
		return ""
	}
}
