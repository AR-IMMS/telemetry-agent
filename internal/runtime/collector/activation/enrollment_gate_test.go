package agentlifecycle

import (
	"errors"
	"testing"

	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

func TestRequiresFleetEnrollment(t *testing.T) {
	storageErr := errors.New("storage unavailable")

	managed := opampdomain.SupervisorContext{
		Enabled:          true,
		CredentialSource: opampdomain.CredentialSourceFleet,
	}

	cases := []struct {
		name    string
		repo    supervisorFleetAttemptRepository
		want    bool
		wantErr bool
	}{
		{
			name: "fresh installation",
			repo: supervisorFleetAttemptRepository{
				err: fleetenrollment.ErrNoAttempt,
			},
			want: true,
		},
		{
			name: "pending enrollment",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptPending,
				},
			},
			want: true,
		},
		{
			name: "failed enrollment",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptFailed,
				},
			},
			want: true,
		},
		{
			name: "registered",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptRegistered,
				},
			},
		},
		{
			name: "unknown status",
			repo: supervisorFleetAttemptRepository{
				attempt: fleetdomain.Attempt{
					Status: fleetdomain.AttemptStatus("unknown"),
				},
			},
			wantErr: true,
		},
		{
			name: "storage failure",
			repo: supervisorFleetAttemptRepository{
				err: storageErr,
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := requiresFleetEnrollment(
				managed,
				tc.repo,
			)

			if (err != nil) != tc.wantErr {
				t.Fatalf(
					"error = %v, wantErr = %v",
					err,
					tc.wantErr,
				)
			}

			if got != tc.want {
				t.Fatalf(
					"awaiting enrollment = %v, want %v",
					got,
					tc.want,
				)
			}

			if tc.repo.err == storageErr &&
				!errors.Is(err, storageErr) {
				t.Fatalf("storage error was not preserved: %v", err)
			}
		})
	}
}

func TestRequiresFleetEnrollmentBypassesNonFleetRuntime(t *testing.T) {
	cases := []opampdomain.SupervisorContext{
		{
			Enabled: false,
		},
		{
			Enabled:          true,
			CredentialSource: opampdomain.CredentialSourceCore,
		},
	}

	for _, managed := range cases {
		got, err := requiresFleetEnrollment(managed, nil)

		if err != nil || got {
			t.Fatalf(
				"awaiting enrollment = %v, error = %v",
				got,
				err,
			)
		}
	}
}

func TestRequiresFleetEnrollmentRejectsMissingRepository(t *testing.T) {
	managed := opampdomain.SupervisorContext{
		Enabled:          true,
		CredentialSource: opampdomain.CredentialSourceFleet,
	}

	if _, err := requiresFleetEnrollment(managed, nil); err == nil {
		t.Fatal("expected missing repository error")
	}
}
