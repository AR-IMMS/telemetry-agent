package agentinstallation

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	identity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	collectordomain "github.com/ar-imms/telemetry-agent/internal/runtime/collector/domain"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	"github.com/ar-imms/telemetry-agent/internal/runtime/provisioning"
)

// Options contains the caller-provided inputs for one packaged Agent
// installation. Paths owned by the Agent are resolved from Platform.
type Options struct {
	Platform         identity.PlatformInfo
	SourceBinaryPath string
	GatewayEndpoint  string
	// OTLPCAFile optionally specifies the exclusive CA trust
	// bundle used for OTLP Ingress TLS verification.
	OTLPCAFile     string
	HealthEndpoint string
	// OpAMPServerURL configures the Supervisor endpoint on a new installation.
	OpAMPServerURL string
	// CredentialSource explicitly identifies which issuer's credential the
	// Supervisor will use for a remote endpoint.
	CredentialSource opampdomain.CredentialSource
	Environment      string
	HostTags         map[string]string
	ArtifactBaseURL  string
}

type stateStore interface {
	Load() (agentstate.State, error)
	Update(agentstate.StateMutation) (agentstate.State, error)
}

type serviceInstaller interface {
	Install(context.Context, Layout) error
}

type serviceStopper interface {
	Stop(context.Context, Layout) error
}

type serviceInstallerFunc func(context.Context, Layout) error

// ValidateOpAMPServerURL accepts secure WSS URLs and loopback-only WS URLs.
func ValidateOpAMPServerURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("OpAMP server URL is invalid")
	}
	if port := parsed.Port(); port != "" {
		parsedPort, portErr := strconv.Atoi(port)
		if portErr != nil || parsedPort < 1 || parsedPort > 65535 {
			return fmt.Errorf("OpAMP server URL port is invalid")
		}
	}
	switch strings.ToLower(parsed.Scheme) {
	case "wss":
		return nil
	case "ws":
		host := strings.ToLower(parsed.Hostname())
		if host == "localhost" || net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback() {
			return nil
		}
		return fmt.Errorf("cleartext OpAMP is allowed only on loopback")
	default:
		return fmt.Errorf("OpAMP server URL must use wss, or ws on loopback")
	}
}

func (f serviceInstallerFunc) Install(ctx context.Context, layout Layout) error {
	return f(ctx, layout)
}

// Installer coordinates the concrete effects of a packaged Agent installation.
type Installer struct {
	layoutFor         func(identity.PlatformInfo) (Layout, error)
	copyAgentBinary   func(context.Context, string, string) error
	installCollector  func(context.Context, string, identity.PlatformInfo) (string, error)
	installSupervisor func(context.Context, string, identity.PlatformInfo) (string, error)
	newStateStore     func(string) stateStore
	serviceFor        func(Layout) (serviceInstaller, error)
	registerPath      func(Layout) error
}

// Install stages the durable Agent binary, provisions the Collector & Supervisor
// binaries, persists ownership and Supervisor context, then starts the service.
func (i Installer) Install(ctx context.Context, options Options) (Layout, error) {
	if ctx == nil {
		return Layout{}, fmt.Errorf("Agent installation context is required")
	}
	if i.layoutFor == nil || i.copyAgentBinary == nil || i.installCollector == nil ||
		i.installSupervisor == nil || i.newStateStore == nil || i.serviceFor == nil {
		return Layout{}, fmt.Errorf("Agent installer dependencies are incomplete")
	}
	if strings.TrimSpace(options.SourceBinaryPath) == "" {
		return Layout{}, fmt.Errorf("Agent source binary path is required")
	}
	if strings.TrimSpace(options.GatewayEndpoint) == "" {
		return Layout{}, fmt.Errorf("Collector gateway endpoint is required")
	}
	if strings.TrimSpace(options.HealthEndpoint) == "" {
		return Layout{}, fmt.Errorf("Collector health endpoint is required")
	}
	if options.OpAMPServerURL != "" {
		if err := ValidateOpAMPServerURL(options.OpAMPServerURL); err != nil {
			return Layout{}, err
		}
		options.OpAMPServerURL = strings.TrimSpace(options.OpAMPServerURL)
	}
	if options.CredentialSource != "" && options.CredentialSource != opampdomain.CredentialSourceFleet {
		return Layout{}, fmt.Errorf("OpAMP credential source must be fleet")
	}
	if options.CredentialSource != "" && options.OpAMPServerURL == "" {
		return Layout{}, fmt.Errorf("OpAMP credential source requires an explicit server URL")
	}
	otlpCAFile, err := resolveOTLPCAFile(options.OTLPCAFile)
	if err != nil {
		return Layout{}, err
	}

	layout, err := i.layoutFor(options.Platform)
	if err != nil {
		return Layout{}, fmt.Errorf("resolve Agent installation layout: %w", err)
	}
	service, err := i.serviceFor(layout)
	if err != nil {
		return Layout{}, fmt.Errorf("resolve Agent service installer: %w", err)
	}
	if service == nil {
		return Layout{}, fmt.Errorf("Agent service installer is required")
	}

	store := i.newStateStore(layout.StatePath)
	previousState, previousErr := store.Load()
	if previousErr != nil && !errors.Is(previousErr, os.ErrNotExist) {
		return Layout{}, fmt.Errorf("load Agent state before installation update: %w", previousErr)
	}
	previousState = previousState.Clone()

	opampServerURL, err := supervisorEndpointForInstall(options.OpAMPServerURL, previousState)
	if err != nil {
		return Layout{}, err
	}
	credentialSource := options.CredentialSource
	if credentialSource == "" && strings.TrimSpace(previousState.Supervisor.OpAMPServerURL) == opampServerURL {
		credentialSource = previousState.Supervisor.CredentialSource
	}
	if opampServerURL != "" && !isLoopbackOpAMPEndpoint(opampServerURL) && credentialSource == "" {
		return Layout{}, fmt.Errorf("remote OpAMP endpoint requires an explicit credential source")
	}

	installCtx := provisioning.WithArtifactBaseURL(ctx, options.ArtifactBaseURL)
	collectorBinaryPath, err := i.installCollector(installCtx, layout.CollectorInstallDirectory, options.Platform)
	if err != nil {
		return Layout{}, fmt.Errorf("install Collector binary: %w", err)
	}
	supervisorBinaryPath, err := i.installSupervisor(installCtx, layout.SupervisorInstallDirectory, options.Platform)
	if err != nil {
		return Layout{}, fmt.Errorf("install OpAMP Supervisor: %w", err)
	}

	if previousState.Installation != nil {
		stopper, ok := service.(serviceStopper)
		if !ok {
			return Layout{}, fmt.Errorf("Agent service stop capability is required to replace an installed binary")
		}
		if err := stopper.Stop(ctx, layout); err != nil {
			return Layout{}, fmt.Errorf("stop existing Agent service before binary replacement: %w", err)
		}
	}
	if err := i.copyAgentBinary(ctx, options.SourceBinaryPath, layout.AgentBinaryPath); err != nil {
		if previousState.Installation != nil {
			if restartErr := service.Install(ctx, layout); restartErr != nil {
				return Layout{}, fmt.Errorf("stage Agent binary: %w; restart previous Agent service: %v", err, restartErr)
			}
		}
		return Layout{}, fmt.Errorf("stage Agent binary: %w", err)
	}

	_, err = store.Update(func(state *agentstate.State) error {
		if state.Dependencies == nil {
			state.Dependencies = make(map[string]dependencydomain.DependencyState)
		}
		state.Collector = collectordomain.CollectorContext{
			BinaryPath:      collectorBinaryPath,
			ConfigPath:      layout.CollectorConfigurationPath,
			GatewayEndpoint: options.GatewayEndpoint,
			HealthEndpoint:  options.HealthEndpoint,
			OTLPCAFile:      otlpCAFile,
		}
		state.Supervisor = opampdomain.SupervisorContext{
			BinaryPath:        supervisorBinaryPath,
			ConfigurationPath: layout.SupervisorConfigurationPath,
			StateDirectory:    layout.SupervisorStateDirectory,
			OpAMPServerURL:    opampServerURL,
			ServerCAFile:      previousState.Supervisor.ServerCAFile,
			CredentialSource:  credentialSource,
			Environment:       strings.TrimSpace(options.Environment),
			HostTags:          options.HostTags,
			Enabled:           true,
		}
		return state.RecordAgentInstallation(layout.Installation())
	})
	if err != nil {
		if previousState.Installation != nil {
			if restartErr := service.Install(ctx, layout); restartErr != nil {
				return Layout{}, fmt.Errorf("persist Agent installation state: %w; restart previous Agent service: %v", err, restartErr)
			}
		}
		return Layout{}, fmt.Errorf("persist Agent installation state: %w", err)
	}

	if err := service.Install(ctx, layout); err != nil {
		installErr := fmt.Errorf("install Agent service: %w", err)
		if previousState.Installation == nil {
			return Layout{}, installErr
		}
		if stopper, ok := service.(serviceStopper); ok {
			_ = stopper.Stop(ctx, layout)
		}
		_, _ = store.Update(func(state *agentstate.State) error {
			*state = previousState
			return nil
		})
		_ = service.Install(ctx, layout)
		return Layout{}, installErr
	}

	if i.registerPath != nil {
		if err := i.registerPath(layout); err != nil {
			return Layout{}, fmt.Errorf("register Agent on system PATH: %w", err)
		}
	}

	return layout, nil
}

func isLoopbackOpAMPEndpoint(endpoint string) bool {
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil {
		return false
	}
	host := strings.TrimSpace(parsed.Hostname())
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

func supervisorEndpointForInstall(requestedEndpoint string, previous agentstate.State) (string, error) {
	if strings.TrimSpace(requestedEndpoint) != "" {
		return requestedEndpoint, nil
	}
	if previous.Installation != nil && previous.Supervisor.Enabled && strings.TrimSpace(previous.Supervisor.OpAMPServerURL) != "" {
		return previous.Supervisor.OpAMPServerURL, nil
	}
	return "", fmt.Errorf("OpAMP server URL is required for a new installation")
}
