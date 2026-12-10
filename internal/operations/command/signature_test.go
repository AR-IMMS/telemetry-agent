package command

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type testDependencyRestartHandler struct{ calls int }

func (h *testDependencyRestartHandler) Type() OperationType { return OperationDependencyRestart }
func (h *testDependencyRestartHandler) Execute(_ context.Context, _ RequestMetadata, p struct {
	Name string `json:"name"`
}) (json.RawMessage, error) {
	h.calls++
	return json.Marshal(map[string]string{"name": p.Name, "health": "healthy"})
}

func TestExecutorRejectsCommandsOutsideAllowlistBeforeClaim(t *testing.T) {
	registry := NewRegistry()
	if err := Register(registry, &testDependencyRestartHandler{}); err != nil {
		t.Fatal(err)
	}
	store := &executionStoreFake{}
	executor := Executor{
		Registry:       registry,
		Store:          store,
		InstallationID: "install-1",
		BindingID:      "binding-1",
		Now:            fixedNow,
	}

	for _, disallowed := range []OperationType{"shell.exec", "os.run", "cmd.powershell", "arbitrary.command"} {
		req := validRequest()
		req.OperationType = disallowed
		req.Parameters = json.RawMessage(`{"cmd":"rm -rf /"}`)
		if _, err := executor.Execute(context.Background(), req); !errors.Is(err, ErrInvalidEnvelope) {
			t.Fatalf("operation %q error = %v, want ErrInvalidEnvelope", disallowed, err)
		}
	}
	if store.claims != 0 {
		t.Fatalf("disallowed operations claimed %d times, want 0", store.claims)
	}
}

func TestExecutorRejectsInvalidOrMissingSignatureAndAcceptsValidSignature(t *testing.T) {
	secret := []byte("super-secret-ops-hmac-key-32bytes!")
	registry := NewRegistry()
	handler := &testDependencyRestartHandler{}
	if err := Register(registry, handler); err != nil {
		t.Fatal(err)
	}
	store := &executionStoreFake{}
	executor := Executor{
		Registry:         registry,
		Store:            store,
		Verifier:         HMACSHA256Verifier{Secret: secret},
		RequireSignature: true,
		InstallationID:   "install-1",
		BindingID:        "binding-1",
		Now:              fixedNow,
	}

	req := Request{
		SchemaVersion:    RequestSchemaV1,
		OperationID:      "op-sig-1",
		OperationType:    OperationDependencyRestart,
		InstallationID:   "install-1",
		BindingID:        "binding-1",
		Target:           Target{Kind: "managed_dependency", ProviderID: "agent", ResourceID: "node_exporter"},
		Parameters:       json.RawMessage(`{"name":"node_exporter"}`),
		RequestedBy:      "operator-1",
		AuthorizationRef: "authz-1",
		RequestedAt:      fixedNow().Add(-time.Minute).Format(time.RFC3339Nano),
		ExpiresAt:        fixedNow().Add(time.Minute).Format(time.RFC3339Nano),
	}

	// Missing signature must fail closed before claim.
	if _, err := executor.Execute(context.Background(), req); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("missing signature error = %v, want ErrInvalidSignature", err)
	}
	if store.claims != 0 {
		t.Fatalf("unsigned request claimed %d times, want 0", store.claims)
	}

	// Tampered signature must fail closed before claim.
	req.Signature = "0000000000000000000000000000000000000000000000000000000000000000"
	if _, err := executor.Execute(context.Background(), req); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("invalid signature error = %v, want ErrInvalidSignature", err)
	}
	if store.claims != 0 {
		t.Fatalf("badly signed request claimed %d times, want 0", store.claims)
	}

	// Valid signature must succeed.
	sig, err := SignEnvelope(secret, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Signature = sig
	res, err := executor.Execute(context.Background(), req)
	if err != nil {
		t.Fatalf("signed Execute() error = %v", err)
	}
	if res.Status != StatusSucceeded || handler.calls != 1 {
		t.Fatalf("signed Execute() status=%s calls=%d, want SUCCEEDED/1", res.Status, handler.calls)
	}
}
