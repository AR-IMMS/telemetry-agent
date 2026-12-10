package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	operations "github.com/ar-imms/telemetry-agent/internal/operations/command"
)

// DependencyRestarter safely restarts one allowlisted Agent-managed dependency.
type DependencyRestarter interface {
	Restart(context.Context, string) (DependencyObservation, error)
}

// DependencyRestartParameters selects one Agent-managed dependency by catalog name.
type DependencyRestartParameters struct {
	Name string `json:"name"`
}

// DependencyRestart safely restarts an allowlisted OS exporter or hardware monitor dependency.
type DependencyRestart struct {
	Restarter DependencyRestarter
}

// Type returns the stable dependency restart operation name.
func (DependencyRestart) Type() operations.OperationType {
	return operations.OperationDependencyRestart
}

// Execute validates the static allowlist and target identity before restarting a managed dependency.
func (h DependencyRestart) Execute(ctx context.Context, request operations.RequestMetadata, parameters DependencyRestartParameters) (json.RawMessage, error) {
	if h.Restarter == nil {
		return nil, &operations.OperationError{Code: "DEPENDENCY_RESTART_UNAVAILABLE", Message: "managed dependency restart is unavailable"}
	}
	name := canonicalDependencyName(parameters.Name)
	targetID := canonicalDependencyName(request.Target.ResourceID)
	if request.Target.Kind != "managed_dependency" || request.Target.ProviderID != "agent" ||
		name == "" || len(name) > 128 || name != targetID || !isAllowlistedDependency(name) {
		return nil, &operations.OperationError{Code: "UNSUPPORTED_TARGET", Message: "request does not identify an allowlisted Agent-managed dependency"}
	}
	observation, err := h.Restarter.Restart(ctx, name)
	if err != nil {
		return nil, &operations.OperationError{Code: "DEPENDENCY_RESTART_FAILED", Message: "Agent could not restart the requested managed dependency"}
	}
	if canonicalDependencyName(observation.Name) != name {
		return nil, fmt.Errorf("dependency restarter returned a mismatched identity")
	}
	return encodeBounded(observation)
}

func canonicalDependencyName(raw string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(raw)), "_", "-")
}

func isAllowlistedDependency(name string) bool {
	switch canonicalDependencyName(name) {
	case "libre-hardware-monitor", "node-exporter", "windows-exporter":
		return true
	default:
		return false
	}
}
