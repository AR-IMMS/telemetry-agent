package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	agentservice "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

func writeDependencyHelp(output io.Writer) {
	fmt.Fprint(output, `Usage:
  agentctl dependency <command>

Commands:
  list                               List dependencies available on this operating system.
  install <dependency-name>          Install a managed dependency by name.
  status [--state-path <path>]       Show lifecycle status of managed dependencies.
  pending [--state-path <path>]      List scheduled dependency teardowns.
  disable <dependency-name> [--state-path <path>]
                                    Persist desired disable; Agent Service converges asynchronously.
  uninstall <dependency-name> [--state-path <path>]
                                    Persist teardown request; Agent Service applies it asynchronously.
  help                              Show this help.
`)
}

func parseDependencyInstallArguments(
	args []string,
) ([]string, string, error) {
	names, statePath, _, err := parseDependencyArguments(args, false)
	return names, statePath, err
}

func parseDependencyLifecycleArguments(
	args []string,
) ([]string, string, bool, error) {
	return parseDependencyArguments(args, true)
}

func parseDependencyArguments(
	args []string,
	allowYes bool,
) ([]string, string, bool, error) {
	statePath := agentservice.DefaultStatePath()
	names := make([]string, 0, 1)
	assumeYes := false

	for index := 0; index < len(args); index++ {
		argument := args[index]

		switch {
		case argument == "--state-path":
			if index+1 == len(args) {
				return nil, "", false, fmt.Errorf(
					"--state-path requires a value",
				)
			}

			index++
			statePath = args[index]

		case strings.HasPrefix(argument, "--state-path="):
			statePath = strings.TrimPrefix(
				argument,
				"--state-path=",
			)

		case allowYes && (argument == "--yes" || argument == "-y"):
			assumeYes = true

		case strings.HasPrefix(argument, "-"):
			return nil, "", false, fmt.Errorf(
				"unknown dependency install option %q",
				argument,
			)

		default:
			names = append(names, argument)
		}
	}

	if strings.TrimSpace(statePath) == "" {
		return nil, "", false, fmt.Errorf(
			"--state-path must not be empty",
		)
	}

	return names, statePath, assumeYes, nil
}
func runDependency(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer, deps dependencies) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage error: dependency command is required")
		fmt.Fprintln(stderr)
		writeDependencyHelp(stderr)
		return 2
	}
	if len(args) == 1 && args[0] == "help" {
		writeDependencyHelp(stdout)
		return 0
	}
	switch args[0] {
	case "list":
		return runDependencyList(ctx, args, stdout, stderr, deps)
	case "status":
		return runDependencyStatus(ctx, args, stdout, stderr, deps)
	case "pending":
		return runDependencyPending(ctx, args, stdout, stderr, deps)
	case "disable", "uninstall":
		return runDependencyLifecycle(ctx, args, stdout, stderr, deps)
	case "install":
		return runDependencyInstall(ctx, args, stdout, stderr, deps)
	default:
		fmt.Fprintf(stderr, "usage error: unknown dependency command %q\n\n", args[0])
		writeDependencyHelp(stderr)
		return 2
	}
}
