package agentlifecycle

import (
	"errors"
	"fmt"

	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

// requiresFleetEnrollment reports whether the managed runtime
// must remain inactive until its initial Fleet enrollment.
func requiresFleetEnrollment(
	managed opampdomain.SupervisorContext,
	repository fleetenrollment.AttemptRepository,
) (bool, error) {
	if !managed.Enabled ||
		managed.CredentialSource != opampdomain.CredentialSourceFleet {
		return false, nil
	}

	if repository == nil {
		return false, fmt.Errorf("Fleet enrollment repository is required")
	}

	attempt, err := repository.LoadAttempt()

	if errors.Is(err, fleetenrollment.ErrNoAttempt) {
		return true, nil
	}

	if err != nil {
		return false, fmt.Errorf("load Fleet enrollment state: %w", err)
	}

	switch attempt.Status {
	case fleetdomain.AttemptPending, fleetdomain.AttemptFailed:
		return true, nil

	case fleetdomain.AttemptRegistered:
		return false, nil

	default:
		return false, fmt.Errorf(
			"unsupported Fleet enrollment status: %q",
			attempt.Status,
		)
	}
}
