package dependency

import (
	"context"
	"io"

	"github.com/spf13/cobra"
)

// NewCommand builds the existing dependency command group. It forwards the
// untouched legacy arguments, context, streams, and exit code to the caller.
func NewCommand(
	dispatch func(context.Context, []string, io.Writer, io.Writer) int,
	setExitCode func(int),
) *cobra.Command {
	group := &cobra.Command{
		Use:   "dependency",
		Short: "Manage local telemetry exporter dependencies",
		Long: `Manage local telemetry exporters (e.g. windows-exporter, libre-hardware-monitor, node-exporter).

State meanings:
  enabled / disabled  Desired state persisted in Agent state.db.
  healthy / stopped   Live runtime status of the exporter service/endpoint.
  pending             Change queued; waiting for Agent Service to converge.`,
		Example: `  agentctl dependency list
  agentctl dependency status
  agentctl dependency install windows-exporter
  agentctl dependency disable libre-hardware-monitor`,
		DisableFlagParsing: true,
		Run: func(command *cobra.Command, args []string) {
			if hasHelpArgument(args) {
				_ = command.Help()
				return
			}
			setExitCode(dispatch(command.Context(), append([]string{"dependency"}, args...), command.OutOrStdout(), command.ErrOrStderr()))
		},
	}
	subcommands := []struct {
		use     string
		short   string
		long    string
		example string
	}{
		{
			use:     "list",
			short:   "List supported dependencies for this operating system",
			example: "  agentctl dependency list",
		},
		{
			use:     "status",
			short:   "Show desired and live runtime status of managed dependencies",
			example: "  agentctl dependency status",
		},
		{
			use:     "pending",
			short:   "List dependency teardown operations awaiting Agent Service convergence",
			example: "  agentctl dependency pending",
		},
		{
			use:     "install <name>",
			short:   "Install or adopt a telemetry dependency [Admin/root]",
			long:    "Install a managed exporter or adopt an already-running local instance into Agent state. Requires Administrator (Windows) or root (Linux).",
			example: "  agentctl dependency install windows-exporter\n  agentctl dependency install libre-hardware-monitor",
		},
		{
			use:     "disable <name>",
			short:   "Stop monitoring a dependency without deleting its files [Admin/root]",
			long:    "Marks the dependency disabled in state.db so the Agent stops scraping it; binaries and local files are kept. Use --yes to skip confirmation.",
			example: "  agentctl dependency disable windows-exporter\n  agentctl dependency disable windows-exporter --yes",
		},
		{
			use:     "uninstall <name>",
			short:   "Schedule removal of a managed dependency [Admin/root]",
			long:    "Queues safe teardown and removal of the managed dependency after Collector convergence. Use --yes to skip confirmation.",
			example: "  agentctl dependency uninstall windows-exporter\n  agentctl dependency uninstall windows-exporter --yes",
		},
	}
	for _, sub := range subcommands {
		op := sub.use
		if idx := indexSpace(op); idx > 0 {
			op = op[:idx]
		}
		legacyOperation := op
		group.AddCommand(&cobra.Command{
			Use:                sub.use,
			Short:              sub.short,
			Long:               sub.long,
			Example:            sub.example,
			DisableFlagParsing: true,
			Run: func(command *cobra.Command, args []string) {
				if hasHelpArgument(args) {
					_ = command.Help()
					return
				}
				setExitCode(dispatch(command.Context(), append([]string{"dependency", legacyOperation}, args...), command.OutOrStdout(), command.ErrOrStderr()))
			},
		})
	}
	return group
}

func indexSpace(s string) int {
	for i := range len(s) {
		if s[i] == ' ' {
			return i
		}
	}
	return -1
}

func hasHelpArgument(args []string) bool {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			return true
		}
	}
	return false
}
