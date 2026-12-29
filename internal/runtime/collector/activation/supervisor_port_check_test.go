package agentlifecycle

import (
	"context"
	"net"
	"strings"
	"testing"

	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
)

func TestRunManagedSupervisorOnceFailsFastOnHealthPortConflict(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	managed := opampdomain.SupervisorContext{
		Enabled:        true,
		BinaryPath:     "/nonexistent/opampsupervisor",
		OpAMPServerURL: "wss://fleet.example.test/v1/opamp",
		StateDirectory: t.TempDir(),
	}
	collector := SupervisorCollectorOptions{
		HealthEndpoint: "http://" + ln.Addr().String() + "/",
	}
	err = runManagedSupervisorOnce(context.Background(), t.TempDir()+"/state.db", "", "", managed, collector, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "port conflict") {
		t.Fatalf("expected port conflict error, got: %v", err)
	}
}
