package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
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

Commands:
  status      Show live Agent health (--watch for live TUI, --json for JSON).
  doctor      Explain available health evidence and diagnostics.
  logs        Show recent Agent service logs.
  dependency  Manage telemetry dependencies.
  enroll      Enroll this Agent installation with the Fleet Management Server.
  install     Install and start the Agent as a managed service.
  uninstall   Safely remove the Agent and its managed dependencies.
  run         Run the OpenTelemetry Collector under OpAMP supervision.
  version     Show Agent, Collector, and Supervisor versions.
  help        Show this help.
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

	case "service":
		return runService(ctx, args[1:], stdout, stderr, deps)

	case "install":
		return runInstall(ctx, args[1:], stdout, stderr, deps)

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
			"usage error: unknown command %q\n\n",
			args[0],
		)
		writeRootHelp(stderr)

		return 2
	}
}

func usageError(stderr io.Writer, flags *flag.FlagSet, message string) int {
	fmt.Fprintln(stderr, "usage error: "+message)
	flags.Usage()
	return 2
}
