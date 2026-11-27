package health

import "testing"

func TestEnrollmentStandbyEvidence(t *testing.T) {
	observation := RuntimeObservation{
		CollectorState:       CollectorStateStopped,
		SupervisorConfigured: true,
		AwaitingEnrollment:   true,
	}

	state, reason := collectorEvidence(observation)
	if state != EvidenceUnknown || reason != "awaiting_enrollment" {
		t.Fatalf("Collector evidence = %q, %q", state, reason)
	}

	state, reason = supervisorEvidence(observation)
	if state != EvidenceUnknown || reason != "awaiting_enrollment" {
		t.Fatalf("Supervisor evidence = %q, %q", state, reason)
	}
}

func TestEnrollmentStandbyDoesNotMaskRuntimeFailure(t *testing.T) {
	observation := RuntimeObservation{
		CollectorState:       CollectorStateFailed,
		SupervisorConfigured: true,
		AwaitingEnrollment:   true,
		LastError:            "runtime failure",
	}

	state, _ := collectorEvidence(observation)
	if state != EvidenceDegraded {
		t.Fatalf("Collector evidence = %q, want degraded", state)
	}

	state, _ = supervisorEvidence(observation)
	if state != EvidenceDegraded {
		t.Fatalf("Supervisor evidence = %q, want degraded", state)
	}
}

func TestStoppedCollectorWithoutEnrollmentStandbyRemainsDegraded(t *testing.T) {
	observation := RuntimeObservation{
		CollectorState:       CollectorStateStopped,
		SupervisorConfigured: true,
	}

	state, _ := collectorEvidence(observation)
	if state != EvidenceDegraded {
		t.Fatalf("Collector evidence = %q, want degraded", state)
	}

	state, _ = supervisorEvidence(observation)
	if state != EvidenceDegraded {
		t.Fatalf("Supervisor evidence = %q, want degraded", state)
	}
}
