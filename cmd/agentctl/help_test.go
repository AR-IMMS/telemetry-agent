package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

const rootHelpText = `Usage:
  agentctl <command> [options]

Quickstart:
  1. agentctl install     Install binaries, OS service, and PATH [Admin/root]
  2. agentctl enroll      Enroll node with Fleet Management Server [Admin/root]
  3. agentctl status      Verify Agent, Fleet, and Collector health

Setup & Lifecycle:
  install     Install and start the Agent as a managed OS service [Admin/root].
  enroll      Enroll this Agent with the Fleet Management Server [Admin/root].
  env         Manage local Collector environment variables (set, unset, list).
  uninstall   Stop and remove the Agent (--purge wipes state & certs) [Admin/root].

Inspect & Troubleshoot:
  discovery   Detect running host stacks and Docker workloads (--json for scripts).
  status      Quick health summary (--watch for live TUI, --json for scripts).
  doctor      Deep diagnostics with component evidence and remediation hints.
  logs        Show recent Agent service logs (--lines N).
  version     Show Agent, Collector, and Supervisor versions.

Dependencies:
  dependency  Manage local exporters (list, status, install, disable, uninstall).

Advanced / Debug:
  run         Run Collector in foreground for debugging (normal installs use OS service).
  help        Show this help.

Run 'agentctl <command> --help' for flags, defaults, and examples.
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
