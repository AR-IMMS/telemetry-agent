package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"

	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	"github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	"github.com/ar-imms/telemetry-agent/internal/runtime/dependencies"
)

func runForTest(t *testing.T, args []string, deps dependencies) (int, string, string) {
	t.Helper()

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr, deps)

	return code, stdout.String(), stderr.String()
}

func testDependencies(platform identity.PlatformInfo) dependencies {
	return dependencies{
		collectPlatform: func() (identity.PlatformInfo, error) {
			return platform, nil
		},
	}
}

func TestRunPassesExplicitStatePathToRuntime(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	wantStatePath := filepath.Join(t.TempDir(), "state.json")
	var gotStatePath string

	exitCode := run(
		context.Background(),
		[]string{
			"run",
			"--state-path",
			wantStatePath,
		},
		&stdout,
		&stderr,
		dependencies{
			prepareInstallationIdentity: skipInstallationIdentityPreparation,
			listenStatus: func(network, _ string) (net.Listener, error) {
				return net.Listen(network, "127.0.0.1:0")
			},
			runCollectorRuntime: func(
				ctx context.Context,
				statePath string,
				_ agentlifecycle.DependencyTeardownFunc,
			) error {
				gotStatePath = statePath

				return nil
			},
		},
	)

	if exitCode != 0 {
		t.Fatalf(
			"run() exit code = %d, want 0; stderr = %s",
			exitCode,
			stderr.String(),
		)
	}
	if gotStatePath != wantStatePath {
		t.Fatalf(
			"runtime state path = %q, want %q",
			gotStatePath,
			wantStatePath,
		)
	}
	if stdout.String() != "Collector stopped\n" {
		t.Fatalf(
			"stdout = %q, want Collector stopped message",
			stdout.String(),
		)
	}
}

func TestDependencyInstallInvokesInstaller(t *testing.T) {
	var gotName string

	deps := dependencies{
		installDependency: func(
			_ context.Context,
			name string,
		) (dependency.InstallResult, error) {
			gotName = name

			return dependency.InstallResult{
				Name:   "windows-exporter",
				Reused: false,
			}, nil
		},
	}

	code, stdout, stderr := runForTest(
		t,
		[]string{
			"dependency",
			"install",
			"windows-exporter",
		},
		deps,
	)

	if code != 0 {
		t.Fatalf(
			"exit code = %d, want 0; stderr = %s",
			code,
			stderr,
		)
	}

	if gotName != "windows-exporter" {
		t.Fatalf(
			"installer dependency name = %q, want windows-exporter",
			gotName,
		)
	}

	if !strings.Contains(
		stdout,
		"Dependency installed: windows-exporter",
	) {
		t.Fatalf(
			"stdout = %q, want installation result",
			stdout,
		)
	}
}

func TestDefaultDependenciesConfigureDependencyInstaller(t *testing.T) {
	deps := defaultDependencies()

	if deps.installDependency == nil {
		t.Fatal("default dependency installer is nil")
	}
}

func TestDefaultDependencyCatalogIncludesBuiltInIntegrations(
	t *testing.T,
) {
	tests := []struct {
		name          string
		supportedOS   string
		unsupportedOS string
	}{
		{
			name:          "windows-exporter",
			supportedOS:   "windows",
			unsupportedOS: "linux",
		},
		{
			name:          "node-exporter",
			supportedOS:   "linux",
			unsupportedOS: "windows",
		},
		{
			name:          "libre-hardware-monitor",
			supportedOS:   "windows",
			unsupportedOS: "linux",
		},
	}

	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			integration, found := catalog.Find(test.name)

			if !found {
				t.Fatalf(
					"defaultDependencyCatalog() does not contain %q",
					test.name,
				)
			}
			if integration.Install == nil {
				t.Fatalf("integration %q installer is nil", test.name)
			}
			if integration.Definition.DisplayName == "" {
				t.Fatalf("integration %q display name is empty", test.name)
			}
			if integration.Definition.Description == "" {
				t.Fatalf("integration %q description is empty", test.name)
			}
			if !integration.Definition.SupportsOS(test.supportedOS) {
				t.Fatalf(
					"integration %q does not support %q",
					test.name,
					test.supportedOS,
				)
			}
			if integration.Definition.SupportsOS(test.unsupportedOS) {
				t.Fatalf(
					"integration %q unexpectedly supports %q",
					test.name,
					test.unsupportedOS,
				)
			}
		})
	}
}

func TestDefaultDependencyCatalogConfiguresNodeExporterInspector(
	t *testing.T,
) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	integration, found := catalog.Find("node-exporter")
	if !found {
		t.Fatal("node-exporter integration was not found")
	}
	if integration.Inspect == nil {
		t.Fatal("node-exporter inspector is nil")
	}
}

func TestDefaultDependencyCatalogConfiguresWindowsExporterInspector(
	t *testing.T,
) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	integration, found := catalog.Find("windows-exporter")
	if !found {
		t.Fatal("windows-exporter integration was not found")
	}
	if integration.Inspect == nil {
		t.Fatal("windows-exporter inspector is nil")
	}
}

func TestDefaultDependencyCatalogConfiguresLibreHardwareMonitorInspector(
	t *testing.T,
) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	integration, found := catalog.Find("libre-hardware-monitor")
	if !found {
		t.Fatal("libre-hardware-monitor integration was not found")
	}
	if integration.Inspect == nil {
		t.Fatal("libre-hardware-monitor inspector is nil")
	}
}

func TestDefaultDependencyCatalogConfiguresCollectorReceivers(t *testing.T) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	for name, want := range map[string]string{
		"windows-exporter":       "prometheus/windows_exporter",
		"node-exporter":          "prometheus/node_exporter",
		"libre-hardware-monitor": "prometheus/libre_hardware_monitor",
	} {
		integration, found := catalog.Find(name)
		if !found {
			t.Fatalf("catalog does not contain %q", name)
		}
		if integration.CollectorReceiver != want {
			t.Fatalf(
				"%s CollectorReceiver = %q, want %q",
				name,
				integration.CollectorReceiver,
				want,
			)
		}
	}
}

func TestRunCollectorPassesExplicitStatePath(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	wantStatePath := filepath.Join(t.TempDir(), "state.json")
	var gotStatePath string

	exitCode := runCollector(
		context.Background(),
		[]string{"--state-path", wantStatePath},
		&stdout,
		&stderr,
		dependencies{
			prepareInstallationIdentity: skipInstallationIdentityPreparation,
			listenStatus: func(network, _ string) (net.Listener, error) {
				return net.Listen(network, "127.0.0.1:0")
			},
			runCollectorRuntime: func(
				ctx context.Context,
				statePath string,
				_ agentlifecycle.DependencyTeardownFunc,
			) error {
				gotStatePath = statePath

				return nil
			},
		},
	)

	if exitCode != 0 {
		t.Fatalf(
			"runCollector() exit code = %d, want 0; stderr = %q",
			exitCode,
			stderr.String(),
		)
	}
	if gotStatePath != wantStatePath {
		t.Fatalf(
			"state path = %q, want %q",
			gotStatePath,
			wantStatePath,
		)
	}
}

func TestRunCollectorRejectsEmptyStatePath(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := runCollector(
		context.Background(),
		[]string{"--state-path", "   "},
		&stdout,
		&stderr,
		dependencies{},
	)

	if exitCode != 2 {
		t.Fatalf("runCollector() exit code = %d, want 2", exitCode)
	}
	if !strings.Contains(
		stderr.String(),
		"--state-path must not be empty",
	) {
		t.Fatalf(
			"stderr = %q, want empty-state-path error",
			stderr.String(),
		)
	}
}

func TestDefaultDependencyCatalogConfiguresNodeExporterTeardown(
	t *testing.T,
) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	integration, found := catalog.Find("node-exporter")
	if !found {
		t.Fatal("node-exporter integration was not found")
	}
	if integration.Teardown == nil {
		t.Fatal("node-exporter Teardown = nil")
	}
}

func TestDefaultDependencyCatalogConfiguresWindowsExporterTeardown(
	t *testing.T,
) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	integration, found := catalog.Find("windows-exporter")
	if !found {
		t.Fatal("windows-exporter integration was not found")
	}
	if integration.Teardown == nil {
		t.Fatal("windows-exporter Teardown = nil")
	}
}

func TestDefaultDependencyCatalogConfiguresLHMTeardown(t *testing.T) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	integration, found := catalog.Find("libre-hardware-monitor")
	if !found {
		t.Fatal("LHM integration not found")
	}

	if integration.Teardown == nil {
		t.Fatal("LHM teardown = nil, want configured teardown")
	}
}

func TestDefaultDependencyCatalogConfiguresEnablers(
	t *testing.T,
) {
	catalog, err := defaultDependencyCatalog()
	if err != nil {
		t.Fatalf("defaultDependencyCatalog() error = %v", err)
	}

	for _, name := range []string{
		"windows-exporter",
		"node-exporter",
		"libre-hardware-monitor",
	} {
		integration, found := catalog.Find(name)
		if !found {
			t.Fatalf("catalog does not contain %q", name)
		}
		if integration.Enable == nil {
			t.Fatalf("catalog integration %q enabler is nil", name)
		}
	}
}

func TestRunCollectorServesRuntimeHealthSnapshot(
	t *testing.T,
) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	defer listener.Close()

	var stdout bytes.Buffer
	var stderr bytes.Buffer

	var gotListenAddress string
	var servedSnapshot agenthealth.Snapshot

	exitCode := runCollector(
		context.Background(),
		nil,
		&stdout,
		&stderr,
		dependencies{
			prepareInstallationIdentity: skipInstallationIdentityPreparation,
			environmentEvidence: func(string) *identity.EnvironmentEvidence {
				return &identity.EnvironmentEvidence{AgentID: "11111111-2222-4333-8444-555555555555"}
			},
			listenStatus: func(
				network string,
				address string,
			) (net.Listener, error) {
				if network != "tcp" {
					t.Fatalf("status network = %q, want tcp", network)
				}

				gotListenAddress = address

				return listener, nil
			},
			serveStatus: func(
				ctx context.Context,
				_ net.Listener,
				provider agenthealth.Provider,
			) error {
				<-ctx.Done()
				servedSnapshot = provider.Snapshot()

				return nil
			},
			runCollectorRuntimeWithHealth: func(
				context.Context,
				string,
				dependencyTeardownFunc,
				agenthealth.ObservationReporter,
			) error {
				return nil
			},
		},
	)

	if exitCode != 0 {
		t.Fatalf(
			"runCollector() exit code = %d, want 0; stderr = %q",
			exitCode,
			stderr.String(),
		)
	}

	if gotListenAddress != defaultStatusListenAddress {
		t.Fatalf(
			"status listen address = %q, want %q",
			gotListenAddress,
			defaultStatusListenAddress,
		)
	}

	if servedSnapshot.CollectorState != agenthealth.CollectorStateStarting {
		t.Fatalf(
			"served Collector state = %q, want %q",
			servedSnapshot.CollectorState,
			agenthealth.CollectorStateStarting,
		)
	}
	if servedSnapshot.EnvironmentEvidence == nil || servedSnapshot.EnvironmentEvidence.AgentID != "11111111-2222-4333-8444-555555555555" {
		t.Fatalf("served environment evidence = %+v", servedSnapshot.EnvironmentEvidence)
	}

	if stdout.String() != "Collector stopped\n" {
		t.Fatalf("runCollector() stdout = %q", stdout.String())
	}
}

func TestRunStatusRendersLiveAgentHealth(
	t *testing.T,
) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	var gotEndpoint string

	exitCode := run(
		context.Background(),
		[]string{"status"},
		&stdout,
		&stderr,
		dependencies{
			fetchHealthStatus: func(
				ctx context.Context,
				endpoint string,
			) (agenthealth.Snapshot, error) {
				gotEndpoint = endpoint

				return agenthealth.Snapshot{
					Status:              agenthealth.StatusHealthy,
					CollectorState:      agenthealth.CollectorStateReady,
					DesiredGeneration:   4,
					ActivatedGeneration: 4,
					AppliedGeneration:   4,
					PendingTeardowns:    0,
					Assessment: agenthealth.Assessment{
						State: agenthealth.EvidenceUnknown,
						Components: []agenthealth.ComponentEvidence{
							{Component: agenthealth.ComponentAgentRuntime, State: agenthealth.EvidenceHealthy, Freshness: agenthealth.FreshnessFresh},
							{Component: agenthealth.ComponentCollector, State: agenthealth.EvidenceHealthy, Freshness: agenthealth.FreshnessFresh},
							{Component: agenthealth.ComponentConfiguration, State: agenthealth.EvidenceHealthy, Freshness: agenthealth.FreshnessFresh},
							{Component: agenthealth.ComponentTelemetryDelivery, State: agenthealth.EvidenceUnknown, Freshness: agenthealth.FreshnessUnknown},
						},
					},
				}, nil
			},
		},
	)

	if exitCode != 0 {
		t.Fatalf(
			"run(status) exit code = %d, want 0; stderr = %q",
			exitCode,
			stderr.String(),
		)
	}

	if gotEndpoint != defaultStatusEndpoint {
		t.Fatalf(
			"status endpoint = %q, want %q",
			gotEndpoint,
			defaultStatusEndpoint,
		)
	}

	want := "" +
		"Agent health: healthy\n" +
		"Collector state: ready\n" +
		"Configuration generations: desired=4 activated=4 applied=4\n" +
		"Pending dependency teardowns: 0\n" +
		"Status scope: Collector/configuration runtime readiness (legacy projection)\n" +
		"agent_runtime: healthy (freshness=fresh)\n" +
		"Evidence assessment: unknown\n" +
		"collector: healthy (freshness=fresh)\n" +
		"configuration: healthy (freshness=fresh)\n" +
		"telemetry_delivery: unknown (freshness=unknown)\n"

	if stdout.String() != want {
		t.Fatalf(
			"status stdout = %q, want %q",
			stdout.String(),
			want,
		)
	}
}

func TestRunStatusReportsUnavailableAgent(
	t *testing.T,
) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run(
		context.Background(),
		[]string{"status"},
		&stdout,
		&stderr,
		dependencies{
			fetchHealthStatus: func(
				context.Context,
				string,
			) (agenthealth.Snapshot, error) {
				return agenthealth.Snapshot{}, errors.New(
					"connect: connection refused",
				)
			},
		},
	)

	if exitCode != 1 {
		t.Fatalf(
			"run(status) exit code = %d, want 1; stderr = %q",
			exitCode,
			stderr.String(),
		)
	}

	if stdout.Len() != 0 {
		t.Fatalf("status stdout = %q, want empty", stdout.String())
	}

	want := "" +
		"agentctl status: status endpoint is unavailable (request_failed)\n"

	if stderr.String() != want {
		t.Fatalf(
			"status stderr = %q, want %q",
			stderr.String(),
			want,
		)
	}
}

func TestRunStatusRendersLastError(
	t *testing.T,
) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer

	exitCode := run(
		context.Background(),
		[]string{"status"},
		&stdout,
		&stderr,
		dependencies{
			fetchHealthStatus: func(
				context.Context,
				string,
			) (agenthealth.Snapshot, error) {
				return agenthealth.Snapshot{
					Status:              agenthealth.StatusDegraded,
					CollectorState:      agenthealth.CollectorStateFailed,
					DesiredGeneration:   4,
					ActivatedGeneration: 4,
					AppliedGeneration:   3,
					PendingTeardowns:    1,
					LastError:           "Collector exited unexpectedly",
					CollectorFailures: []agenthealth.CollectorFailure{{
						Receiver: "redis",
						Endpoint: "redis:6379",
						Code:     "connection_failed",
					}},
				}, nil
			},
		},
	)

	if exitCode != 0 {
		t.Fatalf(
			"run(status) exit code = %d, want 0; stderr = %q",
			exitCode,
			stderr.String(),
		)
	}

	want := "" +
		"Agent health: degraded\n" +
		"Collector state: failed\n" +
		"Configuration generations: desired=4 activated=4 applied=3\n" +
		"Pending dependency teardowns: 1\n" +
		"Status scope: Collector/configuration runtime readiness (legacy projection)\n" +
		"agent_runtime: unknown (freshness=unknown)\n" +
		"Evidence assessment: unknown\n" +
		"collector: unknown (freshness=unknown)\n" +
		"configuration: unknown (freshness=unknown)\n" +
		"telemetry_delivery: unknown (freshness=unknown)\n" +
		"Last error: Collector exited unexpectedly\n" +
		"Collector endpoint failure: receiver=redis endpoint=redis:6379 code=connection_failed\n"

	if stdout.String() != want {
		t.Fatalf(
			"status stdout = %q, want %q",
			stdout.String(),
			want,
		)
	}
}
