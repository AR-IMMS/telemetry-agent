package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	operations "github.com/ar-imms/telemetry-agent/internal/operations/command"
)

type fakeDependencyRestarter struct {
	called []string
	obs    DependencyObservation
	err    error
}

func (f *fakeDependencyRestarter) Restart(_ context.Context, name string) (DependencyObservation, error) {
	f.called = append(f.called, name)
	if f.err != nil {
		return DependencyObservation{}, f.err
	}
	obs := f.obs
	if obs.Name == "" {
		obs.Name = name
	}
	return obs, nil
}

func TestDependencyRestartRejectsUnlistedOrMismatchedTargets(t *testing.T) {
	restarter := &fakeDependencyRestarter{}
	handler := DependencyRestart{Restarter: restarter}

	for _, tc := range []struct {
		name   string
		target operations.Target
		param  DependencyRestartParameters
	}{
		{
			name:   "arbitrary binary outside allowlist",
			target: operations.Target{Kind: "managed_dependency", ProviderID: "agent", ResourceID: "bash"},
			param:  DependencyRestartParameters{Name: "bash"},
		},
		{
			name:   "mismatched target kind",
			target: operations.Target{Kind: "host_service", ProviderID: "agent", ResourceID: "node_exporter"},
			param:  DependencyRestartParameters{Name: "node_exporter"},
		},
		{
			name:   "mismatched resource id",
			target: operations.Target{Kind: "managed_dependency", ProviderID: "agent", ResourceID: "windows_exporter"},
			param:  DependencyRestartParameters{Name: "node_exporter"},
		},
	} {
		_, err := handler.Execute(context.Background(), operations.RequestMetadata{Target: tc.target}, tc.param)
		var opErr *operations.OperationError
		if !errors.As(err, &opErr) || opErr.Code != "UNSUPPORTED_TARGET" {
			t.Fatalf("%s: err = %v, want UNSUPPORTED_TARGET", tc.name, err)
		}
	}
	if len(restarter.called) != 0 {
		t.Fatalf("restarter called %v, want 0 calls", restarter.called)
	}
}

func TestDependencyRestartExecutesForAllowlistedDependency(t *testing.T) {
	for _, tc := range []struct {
		input     string
		canonical string
	}{
		{input: "libre_hardware_monitor", canonical: "libre-hardware-monitor"},
		{input: "node-exporter", canonical: "node-exporter"},
	} {
		restarter := &fakeDependencyRestarter{
			obs: DependencyObservation{Name: tc.canonical, Availability: "ready", Health: "healthy"},
		}
		handler := DependencyRestart{Restarter: restarter}
		raw, err := handler.Execute(
			context.Background(),
			operations.RequestMetadata{Target: operations.Target{Kind: "managed_dependency", ProviderID: "agent", ResourceID: tc.input}},
			DependencyRestartParameters{Name: tc.input},
		)
		if err != nil {
			t.Fatalf("%s: Execute() error = %v", tc.input, err)
		}
		var got DependencyObservation
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		if got.Name != tc.canonical || got.Health != "healthy" || len(restarter.called) != 1 || restarter.called[0] != tc.canonical {
			t.Fatalf("%s: got=%+v called=%v", tc.input, got, restarter.called)
		}
	}
}
