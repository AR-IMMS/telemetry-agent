package agentinstallation

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
)

func TestInstallerRequiresOpAMPForNewDefaultSupervisorRuntime(t *testing.T) {
	collectorInstallCalled := false
	supervisorInstallCalled := false
	copyAgentCalled := false
	store := &recordingStateStore{state: agentstate.State{}}
	installer := Installer{
		layoutFor: func(platform identity.PlatformInfo) (Layout, error) {
			return Layout{
				Platform:  platform.OS,
				StatePath: filepath.Join(t.TempDir(), "state.db"),
			}, nil
		},
		serviceFor: func(Layout) (serviceInstaller, error) {
			return serviceInstallerFunc(func(context.Context, Layout) error { return nil }), nil
		},
		newStateStore: func(string) stateStore { return store },
		installCollector: func(context.Context, string, identity.PlatformInfo) (string, error) {
			collectorInstallCalled = true
			return "/collector", nil
		},
		installSupervisor: func(context.Context, string, identity.PlatformInfo) (string, error) {
			supervisorInstallCalled = true
			return "/supervisor", nil
		},
		copyAgentBinary: func(context.Context, string, string) error {
			copyAgentCalled = true
			return nil
		},
	}

	_, err := installer.Install(context.Background(), Options{
		Platform:         identity.PlatformInfo{OS: "linux", Architecture: "amd64"},
		SourceBinaryPath: "/release/agentctl",
		GatewayEndpoint:  "gateway.example.test:4317",
		HealthEndpoint:   "http://127.0.0.1:13133",
	})
	if err == nil || !strings.Contains(err.Error(), "OpAMP server URL is required") {
		t.Fatalf("Install() error = %v, want a missing OpAMP server URL error", err)
	}
	if collectorInstallCalled || supervisorInstallCalled || copyAgentCalled {
		t.Fatalf("installation side effects ran before rejecting missing endpoint: collector=%t supervisor=%t copy=%t", collectorInstallCalled, supervisorInstallCalled, copyAgentCalled)
	}
	if store.state.Installation != nil {
		t.Fatalf("installation state changed on rejected configuration: %#v", store.state.Installation)
	}
}
