package main

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	"github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	"github.com/ar-imms/telemetry-agent/internal/runtime/dependencies"
	librehardwaremonitor "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/libre_hardware_monitor"
	nodeexporter "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/node_exporter"
	windowsexporter "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/windows_exporter"
	"github.com/ar-imms/telemetry-agent/internal/runtime/provisioning"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

const (
	defaultGatewayEndpoint      = "127.0.0.1:4317"
	defaultStatusListenAddress  = "127.0.0.1:13134"
	defaultHealthEndpoint       = "http://127.0.0.1:13133"
	defaultStartupTimeout       = 30 * time.Second
	defaultShutdownTimeout      = 10 * time.Second
	defaultStatusEndpoint       = "http://" + defaultStatusListenAddress + "/v1/status"
	defaultStatusRequestTimeout = 5 * time.Second
	defaultUninstallTimeout     = 5 * time.Minute
)

type dependencies struct {
	stdin                         io.Reader
	collectPlatform               func() (identity.PlatformInfo, error)
	downloader                    provisioning.Downloader
	installDependency             dependencyInstallFunc
	listDependencies              dependencyListFunc
	manageDependency              managedDependencyInstallFunc
	manageDependencyLifecycle     managedDependencyLifecycleFunc
	listDependencyStatuses        dependencyStatusListFunc
	runCollectorRuntime           collectorRuntimeRunFunc
	prepareInstallationIdentity   func(string) error
	runFleetEnrollment            fleetEnrollmentRunFunc
	readFleetInvitationToken      func(io.Writer) (string, error)
	provisionFleetSupervisor      fleetSupervisorProvisionFunc
	restartInstalledService       func(context.Context, string) (bool, error)
	teardownDependency            dependencyTeardownFunc
	listenStatus                  statusListenerFunc
	statusListenAddress           string
	serveStatus                   statusServerRunFunc
	healthEvidenceSources         func(string) []agenthealth.EvidenceSource
	environmentEvidence           func(string) *identity.EnvironmentEvidence
	runCollectorRuntimeWithHealth collectorRuntimeHealthRunFunc
	fetchHealthStatus             healthStatusFetchFunc
	agentInstallationLayout       func(
		identity.PlatformInfo,
	) (agentinstallation.Layout, error)

	currentExecutable func() (string, error)

	installAgent func(
		context.Context,
		agentinstallation.Options,
	) (agentinstallation.Layout, error)
	uninstallAgent           agentUninstallFunc
	prepareUninstallNotifier uninstallNotifierPreparer
}

type uninstallNotifierPreparer func(
	statePath string,
	stderr io.Writer,
) *preparedRemoteUninstall

type agentUninstallFunc func(
	context.Context,
	string,
	time.Duration,
) error

type healthStatusFetchFunc func(
	context.Context,
	string,
) (agenthealth.Snapshot, error)

type dependencyStatusListFunc func(
	context.Context,
) ([]dependency.StatusResult, error)

type dependencyInstallFunc func(
	context.Context,
	string,
) (dependency.InstallResult, error)

type dependencyListFunc func(
	context.Context,
) ([]dependency.Definition, error)

type dependencyTeardownFunc = agentlifecycle.DependencyTeardownFunc

type collectorRuntimeRunFunc func(
	context.Context,
	string,
	dependencyTeardownFunc,
) error

type collectorRuntimeHealthRunFunc func(
	context.Context,
	string,
	dependencyTeardownFunc,
	agenthealth.ObservationReporter,
) error

type statusListenerFunc func(
	string,
	string,
) (net.Listener, error)

type statusServerRunFunc func(
	context.Context,
	net.Listener,
	agenthealth.Provider,
) error

// defaultDependencies wires production implementations for the agentctl binary.
func defaultDependencies() dependencies {
	downloader := provisioning.HTTPDownloader{}
	agentInstaller := agentinstallation.NewInstaller(
		downloader,
		newAgentStateStore,
	)

	agentUninstaller := newManagedAgentUninstaller(
		identity.CollectPlatformInfo,
		os.Executable,
	)

	return dependencies{
		collectPlatform: identity.CollectPlatformInfo,
		downloader:      downloader,

		agentInstallationLayout: agentinstallation.DefaultLayout,
		uninstallAgent:          agentUninstaller,
		currentExecutable:       os.Executable,
		installAgent:            agentInstaller.Install,

		installDependency: defaultInstallDependency,
		manageDependency: newManagedDependencyInstaller(
			identity.CollectPlatformInfo,
			defaultInstallDependency,
		),
		manageDependencyLifecycle: newManagedDependencyLifecycle(
			identity.CollectPlatformInfo,
		),
		listDependencies:            defaultListDependencies,
		listDependencyStatuses:      defaultListDependencyStatuses,
		runCollectorRuntime:         runAgentCollectorRuntime,
		prepareInstallationIdentity: prepareAgentInstallationIdentity,
		runFleetEnrollment:          runAgentFleetEnrollment,
		readFleetInvitationToken:    readFleetInvitationToken,
		provisionFleetSupervisor:    provisionFleetSupervisor,
		restartInstalledService:     agentinstallation.RestartInstalledService,
		listenStatus:                net.Listen,
		serveStatus:                 agenthealth.ServeStatus,
		healthEvidenceSources:       newAgentHealthEvidenceSources,
		environmentEvidence:         newAgentEnvironmentEvidence,
		runCollectorRuntimeWithHealth: func(ctx context.Context, statePath string, teardown dependencyTeardownFunc, reporter agenthealth.ObservationReporter) error {
			return agentlifecycle.RunCollectorRuntime(ctx, statePath, teardown, reporter, newAgentRuntimeStoreFactory())
		},
		fetchHealthStatus: defaultFetchHealthStatus,
	}
}

func defaultFetchHealthStatus(
	ctx context.Context,
	endpoint string,
) (agenthealth.Snapshot, error) {
	return agenthealth.FetchStatus(
		ctx,
		&http.Client{
			Timeout: defaultStatusRequestTimeout,
		},
		endpoint,
	)
}

func defaultListDependencyStatuses(
	ctx context.Context,
) ([]dependency.StatusResult, error) {
	platform, err := identity.CollectPlatformInfo()
	if err != nil {
		return nil, fmt.Errorf(
			"collect platform information: %w",
			err,
		)
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		return nil, fmt.Errorf(
			"build dependency catalog: %w",
			err,
		)
	}

	return (dependency.Service{
		Catalog: catalog,
		OS:      platform.OS,
	}).ListStatus(ctx)
}

// defaultListDependencies returns integrations supported by the local platform.
func defaultListDependencies(
	context.Context,
) ([]dependency.Definition, error) {
	platform, err := identity.CollectPlatformInfo()
	if err != nil {
		return nil, fmt.Errorf(
			"collect platform information: %w",
			err,
		)
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		return nil, fmt.Errorf(
			"build dependency catalog: %w",
			err,
		)
	}

	return catalog.List(platform.OS), nil
}

// defaultDependencyCatalog creates the built-in integrations bundled with this
// agentctl release.
func defaultDependencyCatalog() (dependency.Catalog, error) {
	windowsExporterOptions := windowsexporter.DefaultWindowsExporterOptions()
	nodeExporterOptions := nodeexporter.DefaultOptions()
	lhmOptions := librehardwaremonitor.DefaultOptions()

	return dependency.NewCatalog([]dependency.Integration{
		{
			Definition: dependency.Definition{
				Name:        "windows-exporter",
				DisplayName: "Windows Exporter",
				Description: "Collects Windows host metrics.",
				MetricsEndpoint: "http://" +
					windowsExporterOptions.ListenAddress +
					"/metrics",
				SupportedOS: []string{"windows"},
			},
			CollectorReceiver: "prometheus/windows_exporter",
			Install: windowsexporter.NewWindowsExporterInstaller(
				windowsExporterOptions,
				provisioning.HTTPDownloader{},
			),
			Inspect: windowsexporter.NewWindowsExporterInspector(
				windowsExporterOptions,
			),
			Teardown: windowsexporter.NewWindowsExporterTeardown(
				windowsExporterOptions,
			),
			Enable: windowsexporter.NewWindowsExporterEnabler(
				windowsexporter.DefaultWindowsExporterOptions(),
			),
		},
		{
			Definition: dependency.Definition{
				Name:        "node-exporter",
				DisplayName: "Node Exporter",
				Description: "Collects Linux host metrics.",
				MetricsEndpoint: "http://" +
					nodeExporterOptions.ListenAddress +
					"/metrics",
				SupportedOS: []string{"linux"},
			},
			CollectorReceiver: "prometheus/node_exporter",
			Install: nodeexporter.NewInstaller(
				nodeExporterOptions,
				provisioning.HTTPDownloader{},
			),
			Inspect: nodeexporter.NewInspector(
				nodeExporterOptions,
			),
			Teardown: nodeexporter.NewTeardown(
				nodeExporterOptions,
			),
			Enable: nodeexporter.NewEnabler(
				nodeexporter.DefaultOptions(),
			),
		},
		{
			Definition: dependency.Definition{
				Name:        "libre-hardware-monitor",
				DisplayName: "Libre Hardware Monitor",
				Description: "Collects Windows hardware metrics.",
				MetricsEndpoint: fmt.Sprintf(
					"http://127.0.0.1:%d/metrics",
					lhmOptions.ListenPort,
				),
				SupportedOS: []string{"windows"},
			},
			CollectorReceiver: "prometheus/libre_hardware_monitor",
			Install: librehardwaremonitor.NewInstaller(
				lhmOptions,
				provisioning.HTTPDownloader{},
			),
			Inspect: librehardwaremonitor.NewInspector(
				lhmOptions,
			),
			Teardown: librehardwaremonitor.NewTeardown(
				lhmOptions,
			),
			Enable: librehardwaremonitor.NewEnabler(
				librehardwaremonitor.DefaultOptions(),
			),
		},
	})
}

// defaultInstallDependency selects the platform-safe dependency installer for
// one real CLI invocation.
func defaultInstallDependency(
	ctx context.Context,
	name string,
) (dependency.InstallResult, error) {
	platform, err := identity.CollectPlatformInfo()
	if err != nil {
		return dependency.InstallResult{}, fmt.Errorf(
			"collect platform information: %w",
			err,
		)
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		return dependency.InstallResult{}, fmt.Errorf(
			"build dependency catalog: %w",
			err,
		)
	}

	service := dependency.Service{
		Catalog: catalog,
		OS:      platform.OS,
	}

	return service.Install(ctx, name)
}

func defaultEnableDependency(
	ctx context.Context,
	name string,
	resources []servicedomain.OwnedResource,
) error {
	platform, err := identity.CollectPlatformInfo()
	if err != nil {
		return fmt.Errorf(
			"collect platform information: %w",
			err,
		)
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		return fmt.Errorf(
			"build dependency catalog: %w",
			err,
		)
	}

	return (dependency.Service{
		Catalog: catalog,
		OS:      platform.OS,
	}).Enable(ctx, name, resources)
}
