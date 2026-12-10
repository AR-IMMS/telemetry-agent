package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/app"
	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	identityhost "github.com/ar-imms/telemetry-agent/internal/identity/host"
	installationid "github.com/ar-imms/telemetry-agent/internal/identity/installation/domain"
	identitysqlite "github.com/ar-imms/telemetry-agent/internal/identity/sqlite"
	dependency "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies"
	"github.com/ar-imms/telemetry-agent/internal/runtime/provisioning"
)

// dependencyEvidenceTimeout bounds dependency inspection
// without exhausting the local status request budget.
const dependencyEvidenceTimeout = time.Second

// newAgentEnvironmentEvidence reads the persisted installation ID and local
// host evidence without creating identity or asserting Core topology.
func newAgentEnvironmentEvidence(statePath string) *identityhost.EnvironmentEvidence {
	return newAgentEnvironmentEvidenceWithVersionInspector(statePath, provisioning.InspectInstalledRuntimeVersions)
}

func newAgentEnvironmentEvidenceWithVersionInspector(
	statePath string,
	inspectVersions func(string, string) identityhost.ManagedRuntimeVersions,
) *identityhost.EnvironmentEvidence {
	installationID := installationid.InstallationID{}
	var identityErr error
	var managedState agentstate.State
	var stateErr error
	if _, err := os.Stat(statePath); err != nil {
		identityErr = err
		stateErr = err
	} else {
		managedState, stateErr = app.NewAgentSQLiteStore(statePath).Load()
		db, err := app.NewAgentSQLiteStore(statePath).OpenDatabase()
		if err != nil {
			identityErr = err
		} else {
			var initialized bool
			installationID, initialized, identityErr = identitysqlite.ReadInstallationID(db)
			closeErr := db.Close()
			if identityErr == nil && closeErr != nil {
				identityErr = closeErr
			}
			if identityErr == nil && !initialized {
				identityErr = fmt.Errorf("Agent installation identity is not initialized")
			}
		}
	}

	versions := inspectVersions(
		managedState.Collector.BinaryPath,
		managedState.Supervisor.BinaryPath,
	)
	evidence := identityhost.CollectEnvironmentEvidenceWithVersions(installationID, versions)
	if stateErr != nil {
		evidence.Evidence = append(evidence.Evidence, identityhost.EnvironmentFact{
			Source: "managed-runtime-state", Outcome: identityhost.EvidenceOutcomeUnavailable,
			Confidence: identityhost.EvidenceConfidenceUnknown, ObservedAt: evidence.ObservedAt,
			Reason: "managed runtime state is unavailable",
		})
	} else {
		evidence.Evidence = appendManagedRuntimeVersionEvidence(evidence.Evidence, "collector-installed-version", managedState.Collector.BinaryPath, versions.Collector, evidence.ObservedAt)
		evidence.Evidence = appendManagedRuntimeVersionEvidence(evidence.Evidence, "supervisor-installed-version", managedState.Supervisor.BinaryPath, versions.Supervisor, evidence.ObservedAt)
	}
	if identityErr != nil {
		evidence.AgentID = ""
		evidence.Evidence = append(evidence.Evidence, identityhost.EnvironmentFact{
			Source: "agent-installation-id", Outcome: identityhost.EvidenceOutcomeUnavailable,
			Confidence: identityhost.EvidenceConfidenceUnknown, ObservedAt: evidence.ObservedAt,
			Reason: "persisted installation identity is unavailable",
		})
		return &evidence
	}
	evidence.Evidence = append(evidence.Evidence, identityhost.EnvironmentFact{
		Source: "agent-installation-id", Outcome: identityhost.EvidenceOutcomeObserved,
		Confidence: identityhost.EvidenceConfidenceVerified, ObservedAt: evidence.ObservedAt,
	})
	return &evidence
}

func appendManagedRuntimeVersionEvidence(
	facts []identityhost.EnvironmentFact,
	source string,
	binaryPath string,
	version string,
	observedAt time.Time,
) []identityhost.EnvironmentFact {
	if strings.TrimSpace(binaryPath) == "" {
		return facts
	}
	outcome := identityhost.EvidenceOutcomeObserved
	confidence := identityhost.EvidenceConfidenceVerified
	reason := ""
	if strings.TrimSpace(version) == "" {
		outcome = identityhost.EvidenceOutcomeUnavailable
		confidence = identityhost.EvidenceConfidenceUnknown
		reason = "installed binary could not be verified against its pinned artifact record"
	}
	return append(facts, identityhost.EnvironmentFact{
		Source: source, Outcome: outcome, Confidence: confidence,
		ObservedAt: observedAt, Reason: reason,
	})
}

func newAgentHealthEvidenceSources(statePath string) []agenthealth.EvidenceSource {
	_ = statePath
	return []agenthealth.EvidenceSource{
		func(parent context.Context, now time.Time) agenthealth.ComponentEvidence {
			ctx, cancel := context.WithTimeout(parent, dependencyEvidenceTimeout)
			defer cancel()
			statuses, err := defaultListDependencyStatuses(ctx)
			if ctx.Err() != nil {
				return agenthealth.EvaluateDependencyEvidence(
					now,
					nil,
					false,
				)
			}
			observations := make([]agenthealth.DependencyObservation, 0, len(statuses))
			for _, result := range statuses {
				observations = append(observations, dependencyObservation(result))
			}
			return agenthealth.EvaluateDependencyEvidence(now, observations, err == nil)
		},
	}
}

func dependencyObservation(result dependency.StatusResult) agenthealth.DependencyObservation {
	availability := agenthealth.DependencyAvailabilityUnknown
	switch result.Status.Availability {
	case dependency.AvailabilityEnabled:
		availability = agenthealth.DependencyAvailabilityEnabled
	case dependency.AvailabilityDisabled:
		availability = agenthealth.DependencyAvailabilityDisabled
	}

	health := agenthealth.DependencyHealthUnknown
	switch result.Status.Health {
	case dependency.HealthHealthy:
		health = agenthealth.DependencyHealthHealthy
	case dependency.HealthUnhealthy:
		health = agenthealth.DependencyHealthUnhealthy
	}

	return agenthealth.DependencyObservation{
		Availability: availability, Health: health,
		Drifted: result.Status.Drifted, InspectionFailed: result.InspectionError != nil,
	}
}
