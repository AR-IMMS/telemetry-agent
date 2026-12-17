package agentinstallation

import (
	"context"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	"github.com/ar-imms/telemetry-agent/internal/runtime/provisioning"
)

// NewInstaller wires the production effects for a packaged Agent installation.
func NewInstaller(
	downloader provisioning.Downloader,
	stateStoreFactory func(string) agentstate.Repository,
) Installer {
	var newStateStore func(string) stateStore
	if stateStoreFactory != nil {
		newStateStore = func(path string) stateStore { return stateStoreFactory(path) }
	}
	return Installer{
		layoutFor:       DefaultLayout,
		copyAgentBinary: CopyAgentBinary,
		installCollector: func(ctx context.Context, installDir string, platform identity.PlatformInfo) (string, error) {
			return provisioning.InstallCollectorBinary(ctx, installDir, platform, downloader)
		},
		installSupervisor: func(ctx context.Context, installDir string, platform identity.PlatformInfo) (string, error) {
			artifact, err := provisioning.SelectSupervisorArtifactWithBaseURL(platform, provisioning.ArtifactBaseURLFromContext(ctx))
			if err != nil {
				return "", err
			}
			result, err := provisioning.InstallSupervisorBinary(ctx, installDir, artifact, downloader)
			if err != nil {
				return "", err
			}
			return result.BinaryPath, nil
		},
		newStateStore: newStateStore,
		serviceFor:    newDefaultServiceInstaller,
		registerPath:  defaultPathRegistrar().EnsureOnPath,
	}
}
