package tui

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestPresenterOutputsCleanPlainTextAndHints(t *testing.T) {
	var buf bytes.Buffer
	PrintStep(&buf, 1, 3, "Downloading Collector")
	PrintSuccess(&buf, "Installed")
	PrintWarn(&buf, "Service not enrolled yet")
	PrintErrorWithHint(&buf, "install Agent", errors.New("Access is denied"), "")
	PrintNextSteps(&buf, []string{"agentctl enroll", "agentctl status"})

	out := buf.String()
	for _, want := range []string{
		"[1/3] Downloading Collector",
		"OK: Installed",
		"Warning: Service not enrolled yet",
		"install Agent: Access is denied",
		"Hint:",
		"Next steps:",
		"1. agentctl enroll",
		"2. agentctl status",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("presenter output missing %q:\n%s", want, out)
		}
	}
}

func TestPrintTableAlignsColumns(t *testing.T) {
	var buf bytes.Buffer
	PrintTable(&buf, []string{"NAME", "STATE"}, [][]string{
		{"windows-exporter", "healthy"},
		{"lhm", "enabled"},
	})
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 table lines, got %d:\n%s", len(lines), buf.String())
	}
	if !strings.HasPrefix(lines[0], "NAME") || !strings.Contains(lines[1], "windows-exporter  healthy") {
		t.Fatalf("unexpected table formatting:\n%s", buf.String())
	}
}

func TestConfirmActionRespectsAcceptAndReject(t *testing.T) {
	var out bytes.Buffer
	ok, err := ConfirmAction(strings.NewReader("y\n"), &out, "Uninstall Agent", []string{"Stops service"}, "")
	if err != nil || !ok {
		t.Fatalf("expected y to confirm, got ok=%t err=%v", ok, err)
	}
	out.Reset()
	ok, err = ConfirmAction(strings.NewReader("n\n"), &out, "Purge Agent", []string{"Deletes state.db"}, "yes")
	if err != nil || ok {
		t.Fatalf("expected n to cancel, got ok=%t err=%v", ok, err)
	}
	out.Reset()
	ok, err = ConfirmAction(strings.NewReader("yes\n"), &out, "Purge Agent", []string{"Deletes state.db"}, "yes")
	if err != nil || !ok {
		t.Fatalf("expected 'yes' to confirm purge, got ok=%t err=%v", ok, err)
	}
}
