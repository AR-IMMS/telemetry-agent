package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
)

func runDependencyLifecycle(ctx context.Context, args []string, stdout io.Writer, stderr io.Writer, deps dependencies) int {

	command := args[0]
	action := dependencyLifecycleDisable

	if command == "uninstall" {
		action = dependencyLifecycleUninstall
	}

	names, statePath, assumeYes, err := parseDependencyLifecycleArguments(args[1:])
	if err != nil {
		fmt.Fprintf(stderr, "usage error: %v\n\n", err)
		writeDependencyHelp(stderr)

		return 2
	}

	if len(names) != 1 {
		fmt.Fprintf(
			stderr,
			"usage error: dependency %s accepts exactly one dependency name\n",
			command,
		)
		fmt.Fprintln(stderr)
		writeDependencyHelp(stderr)

		return 2
	}

	if deps.manageDependencyLifecycle == nil {
		fmt.Fprintf(
			stderr,
			"%s dependency: lifecycle manager is not configured\n",
			command,
		)

		return 1
	}
	if !assumeYes && tui.IsInteractiveTTY(stdout) {
		var title string
		var impacts []string
		if command == "uninstall" {
			title = fmt.Sprintf("Uninstall dependency %q", names[0])
			impacts = []string{
				fmt.Sprintf("Queues teardown and removal of %q after Agent Service converges", names[0]),
				"Metrics from this exporter will stop being collected",
			}
		} else {
			title = fmt.Sprintf("Disable dependency %q", names[0])
			impacts = []string{
				fmt.Sprintf("Marks %q disabled in state.db; Agent stops monitoring it", names[0]),
				"Installed binaries and local files are preserved",
			}
		}
		confirmed, confirmErr := tui.ConfirmAction(os.Stdin, stdout, title, impacts, "")
		if confirmErr != nil || !confirmed {
			fmt.Fprintf(stdout, "Dependency %s cancelled.\n", command)
			return 0
		}
	}

	if err := deps.manageDependencyLifecycle(
		ctx,
		names[0],
		statePath,
		action,
	); err != nil {
		tui.PrintErrorWithHint(stderr, command+" dependency", err, "")

		return 1
	}

	fmt.Fprintf(stdout, "Dependency %s desired state committed: %s (Agent Service convergence is pending)\n", command, names[0])

	return 0

}
