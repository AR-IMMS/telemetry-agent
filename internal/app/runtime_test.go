package app

import (
	"context"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
)

func TestRunRuntimeValidatesRequiredInputs(t *testing.T) {
	if err := RunRuntime(context.Background(), RuntimeOptions{}); err == nil {
		t.Fatal("expected error when StoreFactory is nil")
	}
	err := RunRuntime(context.Background(), RuntimeOptions{
		StatePath: "",
		StoreFactory: func(string) (agentstate.Repository, fleetenrollment.AttemptRepository) {
			return nil, nil
		},
	})
	if err == nil {
		t.Fatal("expected error when StatePath is empty")
	}
}
