package dependency

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/cli/tui"
	runtimeDependencies "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies"
)

// Status writes the existing dependency lifecycle presentation and returns its
// established exit code. Runtime inspection and Agent state loading stay with
// the caller.
func Status(
	ctx context.Context,
	stdout, stderr io.Writer,
	listStatuses func(context.Context) ([]runtimeDependencies.StatusResult, error),
	managedNames map[string]struct{},
) int {
	if listStatuses == nil {
		fmt.Fprintln(stderr, "dependency status: lister is not configured")
		return 1
	}

	results, err := listStatuses(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "dependency status: %v\n", err)
		return 1
	}

	if tui.IsInteractiveTTY(stdout) {
		writeTabularDependencyStatus(stdout, results, managedNames)
		return 0
	}

	fmt.Fprintln(stdout, "Dependency status:")
	for _, result := range results {
		if result.InspectionError != nil {
			fmt.Fprintf(stdout, "- %s: unknown (%v)\n", result.Definition.Name, result.InspectionError)
			continue
		}

		name := strings.ToLower(strings.TrimSpace(result.Definition.Name))
		_, managed := managedNames[name]
		if result.Status.Availability == runtimeDependencies.AvailabilityDisabled && !managed {
			fmt.Fprintf(stdout, "- %s: not installed\n", result.Definition.Name)
			continue
		}

		condition := string(result.Status.Health)
		if result.Status.Drifted {
			condition += ", drifted"
		}

		metricsEndpoint := strings.TrimSpace(result.Definition.MetricsEndpoint)
		if metricsEndpoint == "" {
			fmt.Fprintf(stdout, "- %s: %s (%s)\n", result.Definition.Name, result.Status.Availability, condition)
			continue
		}

		fmt.Fprintf(stdout, "- %s: %s (%s) — metrics: %s\n", result.Definition.Name, result.Status.Availability, condition, metricsEndpoint)
	}

	return 0
}

func writeTabularDependencyStatus(stdout io.Writer, results []runtimeDependencies.StatusResult, managedNames map[string]struct{}) {
	rows := make([][]string, 0, len(results))
	needsElevation := false
	for _, result := range results {
		endpoint := strings.TrimSpace(result.Definition.MetricsEndpoint)
		if endpoint == "" {
			endpoint = "-"
		}
		if result.InspectionError != nil {
			errText := result.InspectionError.Error()
			if strings.Contains(strings.ToLower(errText), "access is denied") || strings.Contains(strings.ToLower(errText), "permission denied") {
				needsElevation = true
				errText = "permission denied (run elevated)"
			}
			rows = append(rows, []string{result.Definition.Name, "unknown", "unknown", endpoint, errText})
			continue
		}
		name := strings.ToLower(strings.TrimSpace(result.Definition.Name))
		_, managed := managedNames[name]
		if result.Status.Availability == runtimeDependencies.AvailabilityDisabled && !managed {
			rows = append(rows, []string{result.Definition.Name, "not installed", "-", endpoint, "install with 'agentctl dependency install " + result.Definition.Name + "'"})
			continue
		}
		runtimeState := string(result.Status.Health)
		note := ""
		if result.Status.Drifted {
			note = "drifted from desired state"
		}
		rows = append(rows, []string{result.Definition.Name, string(result.Status.Availability), runtimeState, endpoint, note})
	}
	tui.PrintTable(stdout, []string{"NAME", "CONFIG", "RUNTIME", "ENDPOINT", "NOTE"}, rows)
	fmt.Fprintln(stdout, "\nLegend: enabled/disabled = desired config | healthy/stopped = live runtime | 'agentctl dependency pending' = queued changes")
	if needsElevation {
		fmt.Fprintf(stdout, "Hint: %s\n", tui.ElevationHint())
	}
}
