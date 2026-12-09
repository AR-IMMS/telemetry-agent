package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const rootHelpText = `Usage:
  agentctl <command> [options]

Commands:
  dependency  Manage telemetry dependencies.
  run         Run the OpenTelemetry Collector under OpAMP supervision.
  status      Show live Agent health.
  doctor      Explain available health evidence and unknown dimensions.
  enroll      Enroll this Agent installation with the Fleet Management Server.
  service     Run the Windows Service dispatcher (Windows internal entrypoint).
  install     Install and start the Agent as a managed service.
  uninstall   Safely remove the Agent and its managed dependencies.
  help        Show this help.
`

func TestRunHelpWritesCommandSummary(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run(
		context.Background(),
		[]string{"help"},
		&stdout,
		&stderr,
		dependencies{},
	)

	if exitCode != 0 {
		t.Fatalf("run(help) exit code = %d, want 0", exitCode)
	}

	if stdout.String() != rootHelpText {
		t.Fatalf(
			"help stdout = %q, want %q",
			stdout.String(),
			rootHelpText,
		)
	}

	if stderr.Len() != 0 {
		t.Fatalf("help stderr = %q, want empty", stderr.String())
	}
}

func TestRunWithoutCommandWritesHelpToStandardError(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run(
		context.Background(),
		nil,
		&stdout,
		&stderr,
		dependencies{},
	)

	if exitCode != 2 {
		t.Fatalf("run() exit code = %d, want 2", exitCode)
	}

	if stdout.Len() != 0 {
		t.Fatalf(
			"run() stdout = %q, want empty",
			stdout.String(),
		)
	}

	wantStderr := "usage error: command is required\n\n" + rootHelpText

	if stderr.String() != wantStderr {
		t.Fatalf(
			"run() stderr = %q, want %q",
			stderr.String(),
			wantStderr,
		)
	}
}

func TestRunWithUnknownCommandWritesHelpToStandardError(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run(
		context.Background(),
		[]string{"deploy"},
		&stdout,
		&stderr,
		dependencies{},
	)

	if exitCode != 2 {
		t.Fatalf("run(deploy) exit code = %d, want 2", exitCode)
	}

	if stdout.Len() != 0 {
		t.Fatalf(
			"run(deploy) stdout = %q, want empty",
			stdout.String(),
		)
	}

	wantStderr := "usage error: unknown command \"deploy\"\n\n" + rootHelpText

	if stderr.String() != wantStderr {
		t.Fatalf(
			"run(deploy) stderr = %q, want %q",
			stderr.String(),
			wantStderr,
		)
	}
}

func TestCobraHelpExposesV02Commands(t *testing.T) {
	code, stdout, stderr := runForTest(t, []string{"--help"}, dependencies{})
	if code != 0 || stderr != "" {
		t.Fatalf("run([--help]) = (%d, stderr=%q), want successful help", code, stderr)
	}
	for _, want := range []string{"dependency", "run", "enroll", "install", "uninstall", "status", "doctor"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help output %q does not contain %q", stdout, want)
		}
	}
}
