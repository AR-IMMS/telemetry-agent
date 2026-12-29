package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
)

func main() {
	// Convert termination signals into cancellation for graceful shutdown.
	deps := defaultDependencies()

	ctx, stop := signal.NotifyContext(
		context.Background(),
		terminationSignals()...,
	)

	exitCode := run(ctx, os.Args[1:], os.Stdout, os.Stderr, deps)

	stop()
	os.Exit(exitCode)
}

func writeRootHelp(output io.Writer) {
	fmt.Fprint(output, `Usage:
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
`)
}

func run(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	return executeAgentctl(ctx, args, stdout, stderr, deps)
}

func runLegacy(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	if len(args) == 0 {
		if tui.IsInteractiveTTY(stdout) && tui.IsInteractiveTTY(os.Stdin) {
			return runHomeMenu(ctx, os.Stdin, stdout, stderr, deps)
		}
		fmt.Fprintln(stderr, "usage error: command is required")
		fmt.Fprintln(stderr)
		writeRootHelp(stderr)

		return 2
	}

	switch args[0] {
	case "run":
		return runCollector(ctx, args[1:], stdout, stderr, deps)

	case "dependency":
		return runDependency(ctx, args[1:], stdout, stderr, deps)

	case "status":
		return runStatus(ctx, args[1:], stdout, stderr, deps)

	case "doctor":
		return runDoctor(ctx, args[1:], stdout, stderr, deps)

	case "enroll":
		return runEnrollment(ctx, args[1:], stdout, stderr, deps)

	case "env":
		return runEnv(ctx, args[1:], stdout, stderr, deps)

	case "discovery":
		return runDiscovery(ctx, args[1:], stdout, stderr)

	case "service":
		return runService(ctx, args[1:], stdout, stderr, deps)

	case "install":
		return runInstall(ctx, args[1:], stdout, stderr, deps)

	case "upgrade":
		return runUpgrade(ctx, args[1:], stdout, stderr, deps)

	case "uninstall":
		return runUninstall(ctx, args[1:], stdout, stderr, deps)

	case "logs":
		return runLogs(ctx, args[1:], stdout, stderr)

	case "version":
		return runVersion(args[1:], stdout, stderr)

	case "help":
		writeRootHelp(stdout)
		return 0
	default:
		fmt.Fprintf(
			stderr,
			"usage error: unknown command %q\n",
			args[0],
		)
		if suggestion := suggestCommand(args[0]); suggestion != "" {
			fmt.Fprintf(stderr, "Did you mean %q?\n", suggestion)
		}
		fmt.Fprintln(stderr)
		writeRootHelp(stderr)

		return 2
	}
}

func suggestCommand(input string) string {
	known := []string{"status", "doctor", "discovery", "logs", "dependency", "enroll", "env", "install", "upgrade", "uninstall", "run", "version", "help"}
	best, bestDist := "", 3
	for _, candidate := range known {
		d := editDistance(input, candidate)
		if d < bestDist {
			best, bestDist = candidate, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	curr := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		curr[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			m := prev[j] + 1
			if curr[j-1]+1 < m {
				m = curr[j-1] + 1
			}
			if prev[j-1]+cost < m {
				m = prev[j-1] + cost
			}
			curr[j] = m
		}
		prev, curr = curr, prev
	}
	return prev[len(rb)]
}

func usageError(stderr io.Writer, flags *flag.FlagSet, message string) int {
	fmt.Fprintln(stderr, "usage error: "+message)
	flags.Usage()
	return 2
}
