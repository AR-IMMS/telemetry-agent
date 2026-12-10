package agentinstallation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

type testStopperInstaller struct{}

func (testStopperInstaller) Install(context.Context, Layout) error { return nil }
func (testStopperInstaller) Stop(context.Context, Layout) error    { return nil }

func TestInstallerPreservesServerCAFileOnReinstall(t *testing.T) {
	store := &recordingStateStore{
		state: agentstate.State{
			Installation: &servicedomain.AgentInstallation{
				Platform:    "linux",
				ServiceName: "ar-imms-agent",
				BinaryPath:  "/usr/local/bin/agentctl",
				Ownership:   servicedomain.OwnershipRecord{Resources: []servicedomain.OwnedResource{{Kind: "file", Identifier: "/usr/local/bin/agentctl"}}},
			},
			Supervisor: opampdomain.SupervisorContext{
				Enabled:          true,
				OpAMPServerURL:   "wss://fleet.example/v1/opamp",
				CredentialSource: opampdomain.CredentialSourceFleet,
				ServerCAFile:     "/etc/ar-imms/fleet-ca.pem",
			},
		},
	}
	installer := Installer{
		layoutFor: func(platform identity.PlatformInfo) (Layout, error) {
			layout, err := DefaultLayout(platform)
			if err != nil {
				return Layout{}, err
			}
			layout.StatePath = filepath.Join(t.TempDir(), "state.db")
			return layout, nil
		},
		serviceFor: func(Layout) (serviceInstaller, error) {
			return testStopperInstaller{}, nil
		},
		newStateStore: func(string) stateStore { return store },
		installCollector: func(context.Context, string, identity.PlatformInfo) (string, error) {
			return "/usr/local/bin/ar-imms-otelcol", nil
		},
		installSupervisor: func(context.Context, string, identity.PlatformInfo) (string, error) {
			return "/usr/local/bin/opampsupervisor", nil
		},
		copyAgentBinary: func(context.Context, string, string) error { return nil },
	}

	_, err := installer.Install(context.Background(), Options{
		Platform:         identity.PlatformInfo{OS: "linux", Architecture: "amd64"},
		SourceBinaryPath: "/release/agentctl",
		GatewayEndpoint:  "127.0.0.1:4317",
		HealthEndpoint:   "http://127.0.0.1:13133/",
		Environment:      "prod",
	})
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if store.state.Supervisor.ServerCAFile != "/etc/ar-imms/fleet-ca.pem" {
		t.Fatalf("ServerCAFile = %q, want preserved /etc/ar-imms/fleet-ca.pem", store.state.Supervisor.ServerCAFile)
	}
	if store.state.Supervisor.Environment != "prod" {
		t.Fatalf("Environment = %q, want prod", store.state.Supervisor.Environment)
	}
}
