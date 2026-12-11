package agentinstallation

import (
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
	"reflect"
	"testing"
)

func TestDefaultLayoutReturnsOwnedPlatformPaths(t *testing.T) {
	tests := []struct {
		name     string
		platform identity.PlatformInfo
		want     Layout
	}{
		{
			name: "linux",
			platform: identity.PlatformInfo{
				OS: "linux",
			},
			want: Layout{
				Platform:                    "linux",
				InstallDirectory:            "/opt/ar-imms/telemetry-agent",
				DataDirectory:               "/var/lib/ar-imms/telemetry-agent",
				AgentBinaryPath:             "/opt/ar-imms/telemetry-agent/agentctl",
				CollectorInstallDirectory:   "/opt/ar-imms/telemetry-agent/collector",
				SupervisorInstallDirectory:  "/opt/ar-imms/telemetry-agent/opampsupervisor",
				CollectorConfigurationPath:  "/var/lib/ar-imms/telemetry-agent/collector.yaml",
				SupervisorConfigurationPath: "/var/lib/ar-imms/telemetry-agent/credentials/opamp-supervisor.yaml",
				SupervisorStateDirectory:    "/var/lib/ar-imms/telemetry-agent/credentials/opamp-supervisor-state",
				CollectorStorageDirectory:   "/var/lib/ar-imms/telemetry-agent/collector-storage",
				StatePath:                   "/var/lib/ar-imms/telemetry-agent/state.db",
				ServiceName:                 "ar-imms-telemetry-agent",
			},
		},
		{
			name: "windows",
			platform: identity.PlatformInfo{
				OS: "windows",
			},
			want: Layout{
				Platform:                    "windows",
				InstallDirectory:            `C:\Program Files\AR-IMMS\Telemetry Agent`,
				DataDirectory:               `C:\ProgramData\AR-IMMS\Telemetry Agent`,
				AgentBinaryPath:             `C:\Program Files\AR-IMMS\Telemetry Agent\agentctl.exe`,
				CollectorInstallDirectory:   `C:\Program Files\AR-IMMS\Telemetry Agent\collector`,
				SupervisorInstallDirectory:  `C:\Program Files\AR-IMMS\Telemetry Agent\opampsupervisor`,
				CollectorConfigurationPath:  `C:\ProgramData\AR-IMMS\Telemetry Agent\collector.yaml`,
				SupervisorConfigurationPath: `C:\ProgramData\AR-IMMS\Telemetry Agent\credentials\opamp-supervisor.yaml`,
				SupervisorStateDirectory:    `C:\ProgramData\AR-IMMS\Telemetry Agent\credentials\opamp-supervisor-state`,
				CollectorStorageDirectory:   `C:\ProgramData\AR-IMMS\Telemetry Agent\collector-storage`,
				StatePath:                   `C:\ProgramData\AR-IMMS\Telemetry Agent\state.db`,
				ServiceName:                 "ar-imms-telemetry-agent",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := DefaultLayout(test.platform)
			if err != nil {
				t.Fatalf("DefaultLayout() error = %v", err)
			}

			if !reflect.DeepEqual(got, test.want) {
				t.Fatalf("DefaultLayout() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestLayoutInstallationReturnsConcreteOwnedResources(t *testing.T) {
	layout, err := DefaultLayout(identity.PlatformInfo{
		OS: "linux",
	})
	if err != nil {
		t.Fatalf("DefaultLayout() error = %v", err)
	}

	got := layout.Installation()

	want := servicedomain.AgentInstallation{
		Platform:    "linux",
		ServiceName: "ar-imms-telemetry-agent",
		BinaryPath:  "/opt/ar-imms/telemetry-agent/agentctl",
		Ownership: servicedomain.OwnershipRecord{
			Resources: []servicedomain.OwnedResource{
				{
					Kind:       "systemd-service",
					Identifier: "ar-imms-telemetry-agent",
				},
				{
					Kind:       "file",
					Identifier: "/opt/ar-imms/telemetry-agent/agentctl",
				},
				{
					Kind:       "directory",
					Identifier: "/opt/ar-imms/telemetry-agent",
				},
				{
					Kind:       "directory",
					Identifier: "/var/lib/ar-imms/telemetry-agent",
				},
				{
					Kind:       "file",
					Identifier: "/etc/systemd/system/ar-imms-telemetry-agent.service",
				},
			},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Installation() = %#v, want %#v", got, want)
	}
}

func TestLayoutInstallationRecordsAgentBinaryPath(t *testing.T) {
	testCases := []struct {
		name     string
		platform identity.PlatformInfo
		wantPath string
	}{
		{
			name: "linux",
			platform: identity.PlatformInfo{
				OS:           "linux",
				Architecture: "amd64",
			},
			wantPath: "/opt/ar-imms/telemetry-agent/agentctl",
		},
		{
			name: "windows",
			platform: identity.PlatformInfo{
				OS:           "windows",
				Architecture: "amd64",
			},
			wantPath: `C:\Program Files\AR-IMMS\Telemetry Agent\agentctl.exe`,
		},
	}

	for _, test := range testCases {
		t.Run(test.name, func(t *testing.T) {
			layout, err := DefaultLayout(test.platform)
			if err != nil {
				t.Fatalf("DefaultLayout() error = %v", err)
			}

			installation := layout.Installation()

			if installation.BinaryPath != test.wantPath {
				t.Fatalf(
					"installation binary path = %q, want %q",
					installation.BinaryPath,
					test.wantPath,
				)
			}
		})
	}
}
