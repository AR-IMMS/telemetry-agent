package agentinstallation

import (
	"fmt"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

// DefaultAgentServiceName is the OS service identity used by default layouts.
const DefaultAgentServiceName = "ar-imms-telemetry-agent"

// Layout defines the concrete paths and service identity owned by a packaged
// Agent installation on one supported platform.
type Layout struct {
	Platform                    string
	InstallDirectory            string
	DataDirectory               string
	AgentBinaryPath             string
	CollectorInstallDirectory   string
	SupervisorInstallDirectory  string
	CollectorConfigurationPath  string
	SupervisorConfigurationPath string
	SupervisorStateDirectory    string
	CollectorStorageDirectory   string
	StatePath                   string
	ServiceName                 string
}

// DefaultLayout returns the standard Agent-owned layout for a supported
// platform. User-supplied configuration roots are intentionally not included:
// they remain user-owned.
func DefaultLayout(platform identity.PlatformInfo) (Layout, error) {
	switch strings.ToLower(strings.TrimSpace(platform.OS)) {
	case "linux":
		return Layout{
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
			ServiceName:                 DefaultAgentServiceName,
		}, nil

	case "windows":
		return Layout{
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
			ServiceName:                 DefaultAgentServiceName,
		}, nil

	default:
		return Layout{}, fmt.Errorf(
			"Agent installation is not supported on platform %q",
			platform.OS,
		)
	}
}

// Installation returns the concrete Agent-owned resources represented by this
// resolved installation layout.
func (l Layout) Installation() servicedomain.AgentInstallation {
	serviceKind := "systemd-service"
	if strings.EqualFold(l.Platform, "windows") {
		serviceKind = "windows-service"
	}

	resources := []servicedomain.OwnedResource{
		{
			Kind:       serviceKind,
			Identifier: l.ServiceName,
		},
		{
			Kind:       "file",
			Identifier: l.AgentBinaryPath,
		},
		{
			Kind:       "directory",
			Identifier: l.InstallDirectory,
		},
		{
			Kind:       "directory",
			Identifier: l.DataDirectory,
		},
	}

	if strings.EqualFold(l.Platform, "linux") {
		resources = append(resources, servicedomain.OwnedResource{
			Kind:       "file",
			Identifier: "/etc/systemd/system/" + l.ServiceName + ".service",
		})
	}

	return servicedomain.AgentInstallation{
		Platform:    l.Platform,
		ServiceName: l.ServiceName,
		BinaryPath:  l.AgentBinaryPath,
		Ownership: servicedomain.OwnershipRecord{
			Resources: resources,
		},
	}
}
