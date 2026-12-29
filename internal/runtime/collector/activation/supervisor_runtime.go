package agentlifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	fleetenrollment "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/application"
	fleetdomain "github.com/ar-imms/telemetry-agent/internal/identity/fleetenrollment/domain"
	hostidentity "github.com/ar-imms/telemetry-agent/internal/identity/host"
	opampsupervisorconfig "github.com/ar-imms/telemetry-agent/internal/runtime/opamp"
	opampdomain "github.com/ar-imms/telemetry-agent/internal/runtime/opamp/domain"
	processowner "github.com/ar-imms/telemetry-agent/internal/runtime/process"
)

// SupervisorCollectorOptions describes the Collector runtime parameters handed
// to the official OpAMP Supervisor.
type SupervisorCollectorOptions struct {
	BinaryPath      string
	ConfigPath      string
	GatewayEndpoint string
	HealthEndpoint  string
	ReadinessBody   string
	OTLPTokenFile   string
	OTLPCAFile      string
	OnReady         func() error
}

const managedSupervisorStartupTimeout = 30 * time.Second
const managedCredentialPollInterval = 5 * time.Second

var (
	errSupervisorCredentialChanged = errors.New("Supervisor credential changed")
	errSupervisorPausedForUpgrade  = errors.New("Supervisor paused for binary upgrade")
)

// runManagedSupervisor starts the sole Collector owner for one activated
// configuration snapshot and binds readiness to that exact snapshot.
func runManagedSupervisor(ctx context.Context, statePath string, managed opampdomain.SupervisorContext, collector SupervisorCollectorOptions, fleetRepository fleetenrollment.AttemptRepository, gates ...*SupervisorUpgradeGate) error {
	var gate *SupervisorUpgradeGate
	if len(gates) > 0 {
		gate = gates[0]
	}
	for {
		if err := gate.waitWhilePaused(ctx); err != nil {
			return err
		}
		credentialReference, err := currentSupervisorCredentialReference(fleetRepository, managed)
		if err != nil {
			return err
		}
		otlpReference := currentOTLPCredentialReference(fleetRepository)
		err = runManagedSupervisorOnce(ctx, statePath, credentialReference, otlpReference, managed, collector, fleetRepository, gate)
		if errors.Is(err, errSupervisorCredentialChanged) || errors.Is(err, errSupervisorPausedForUpgrade) {
			continue
		}
		if gate.reportActivationError(err) {
			if waitErr := gate.waitWhilePaused(ctx); waitErr != nil {
				return waitErr
			}
			continue
		}
		return err
	}
}

func runManagedSupervisorOnce(ctx context.Context, statePath, credentialReference, otlpReference string, managed opampdomain.SupervisorContext, collector SupervisorCollectorOptions, fleetRepository fleetenrollment.AttemptRepository, gate *SupervisorUpgradeGate) error {
	if !managed.Enabled || strings.TrimSpace(managed.BinaryPath) == "" || strings.TrimSpace(managed.OpAMPServerURL) == "" || strings.TrimSpace(managed.StateDirectory) == "" {
		return fmt.Errorf("enabled OpAMP Supervisor runtime context is incomplete")
	}
	if err := checkHealthPortAvailable(collector.HealthEndpoint); err != nil {
		return err
	}
	credentials := credentialstore.New(statePath)
	tokenPath := ""
	if credentialReference != "" {
		var err error
		tokenPath, err = credentials.ProvisionSupervisorToken(credentialReference)
		if err != nil {
			return fmt.Errorf("provision protected Supervisor bearer file: %w", err)
		}
	}
	if tokenPath == "" {
		if err := credentials.DeleteSupervisorToken(); err != nil {
			return err
		}
	}
	if fleetRepository != nil && strings.TrimSpace(statePath) != "" {
		if refreshedOTLP, otlpErr := PrepareCollectorOTLPToken(statePath, fleetRepository); otlpErr != nil {
			return fmt.Errorf("re-provision Collector OTLP bearer file: %w", otlpErr)
		} else if refreshedOTLP != "" {
			collector.OTLPTokenFile = refreshedOTLP
		}
	}
	localConfigPath := collector.ConfigPath
	fallbackConfigPath := collector.ConfigPath
	if managed.CredentialSource == opampdomain.CredentialSourceFleet || isMissingConfigFile(localConfigPath) {
		var minErr error
		localConfigPath, fallbackConfigPath, minErr = opampsupervisorconfig.EnsureMinimalConfigsWithHealthEndpoint(managed.StateDirectory, collector.HealthEndpoint)
		if minErr != nil {
			return fmt.Errorf("materialize minimal Collector configs for Fleet Supervisor: %w", minErr)
		}
	}
	attrs := buildSupervisorAgentAttributes(statePath, managed)
	configBytes, err := opampsupervisorconfig.Render(opampsupervisorconfig.Config{
		ServerEndpoint: managed.OpAMPServerURL,
		ServerCAFile:   managed.ServerCAFile,
		TokenFile:      tokenPath,
		CollectorPath:  collector.BinaryPath,
		LocalConfig:    localConfigPath,
		FallbackConfig: fallbackConfigPath,
		StateDirectory: managed.StateDirectory,
		Attributes:     attrs,
	})
	if err != nil {
		return fmt.Errorf("render protected OpAMP Supervisor configuration: %w", err)
	}
	configPath, err := credentials.WriteSupervisorConfig(configBytes)
	if err != nil {
		return err
	}
	if managed.ConfigurationPath != "" && !samePath(managed.ConfigurationPath, configPath) {
		return fmt.Errorf("Supervisor configuration path differs from the protected credential-store path")
	}
	stateDirectory, err := credentials.PrepareSupervisorStateDirectory()
	if err != nil {
		return err
	}
	if !samePath(managed.StateDirectory, stateDirectory) {
		return fmt.Errorf("Supervisor state directory differs from the protected credential-store path")
	}

	processContext, cancel := context.WithCancel(ctx)
	defer cancel()
	processDone := make(chan error, 1)
	initialEnvFingerprint := CollectorEnvFingerprint(statePath)
	environment, err := buildSupervisorEnvironment(statePath, collector)
	if err != nil {
		return err
	}
	go func() {
		processDone <- processowner.Run(processContext, processowner.Options{
			Executable:  managed.BinaryPath,
			Arguments:   []string{"--feature-gates=opampsupervisor.Extensions", "--config=" + configPath},
			Environment: environment,
		})
	}()
	credentialChanged := make(chan struct{}, 1)
	credentialWatchContext, cancelCredentialWatch := context.WithCancel(processContext)
	defer cancelCredentialWatch()
	go watchSupervisorCredential(credentialWatchContext, fleetRepository, managed, credentialReference, otlpReference, statePath, initialEnvFingerprint, credentialChanged)
	readinessDone := make(chan error, 1)
	go func() {
		readinessDone <- waitForManagedCollectorReadiness(processContext, collector.HealthEndpoint, collector.ReadinessBody, managedSupervisorStartupTimeout)
	}()
	select {
	case err := <-readinessDone:
		if err != nil {
			cancel()
			processErr := <-processDone
			if processErr != nil && !errors.Is(processErr, context.Canceled) {
				return errors.Join(fmt.Errorf("wait for Collector readiness under OpAMP Supervisor: %w", err), processErr)
			}
			return fmt.Errorf("wait for Collector readiness under OpAMP Supervisor: %w", err)
		}
		if collector.OnReady != nil {
			if err := collector.OnReady(); err != nil {
				cancel()
				if processErr := <-processDone; processErr != nil {
					return errors.Join(fmt.Errorf("record Supervisor Collector readiness: %w", err), processErr)
				}
				return fmt.Errorf("record Supervisor Collector readiness: %w", err)
			}
		}
	case err := <-processDone:
		cancel()
		if err == nil {
			return fmt.Errorf("OpAMP Supervisor exited before Collector readiness")
		}
		return fmt.Errorf("OpAMP Supervisor exited before Collector readiness: %w", err)
	case <-credentialChanged:
		cancel()
		if err := <-processDone; err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("restart Supervisor after credential replacement: %w", err)
		}
		return errSupervisorCredentialChanged
	case <-gate.pauseChannel():
		cancel()
		_ = <-processDone
		return errSupervisorPausedForUpgrade
	case <-ctx.Done():
		cancel()
		if err := <-processDone; err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("stop contained OpAMP Supervisor process tree: %w", err)
		}
		return nil
	}

	select {
	case err := <-processDone:
		if err == nil {
			return fmt.Errorf("OpAMP Supervisor exited unexpectedly")
		}
		return fmt.Errorf("OpAMP Supervisor exited unexpectedly: %w", err)
	case <-credentialChanged:
		cancel()
		if err := <-processDone; err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("restart Supervisor after credential replacement: %w", err)
		}
		return errSupervisorCredentialChanged
	case <-gate.pauseChannel():
		cancel()
		_ = <-processDone
		return errSupervisorPausedForUpgrade
	case <-ctx.Done():
		cancel()
		if err := <-processDone; err != nil && !errors.Is(err, context.Canceled) {
			return fmt.Errorf("stop contained OpAMP Supervisor process tree: %w", err)
		}
		return nil
	}
}

func currentSupervisorCredentialReference(fleetRepository fleetenrollment.AttemptRepository, supervisor opampdomain.SupervisorContext) (string, error) {
	endpoint := strings.TrimSpace(supervisor.OpAMPServerURL)
	switch supervisor.CredentialSource {
	case opampdomain.CredentialSourceFleet, "":
		return fleetSupervisorCredentialReference(fleetRepository, endpoint)
	default:
		return "", fmt.Errorf("unsupported Supervisor credential source %q", supervisor.CredentialSource)
	}
}

func fleetSupervisorCredentialReference(repository fleetenrollment.AttemptRepository, endpoint string) (string, error) {
	if repository == nil {
		return "", fmt.Errorf("fleet Supervisor endpoint has no fleet enrollment repository")
	}
	attempt, err := repository.LoadAttempt()
	if err != nil {
		return "", fmt.Errorf("load Fleet credential reference for Supervisor: %w", err)
	}
	if attempt.Status != fleetdomain.AttemptRegistered || attempt.Result == nil || attempt.CredentialRef == "" {
		return "", fmt.Errorf("fleet Supervisor endpoint has no registered fleet credential")
	}
	if strings.TrimSpace(attempt.Result.OpAMPEndpoint) != endpoint {
		return "", fmt.Errorf("fleet Supervisor endpoint does not match registered fleet enrollment state")
	}
	return attempt.CredentialRef, nil
}

func currentOTLPCredentialReference(repository fleetenrollment.AttemptRepository) string {
	if repository == nil {
		return ""
	}
	attempt, err := repository.LoadAttempt()
	if err != nil || attempt.Status != fleetdomain.AttemptRegistered || attempt.Result == nil || strings.TrimSpace(attempt.Result.OTLPCredentialID) == "" {
		return ""
	}
	return strings.TrimSpace(attempt.OTLPCredentialRef)
}

func watchSupervisorCredential(ctx context.Context, fleetRepository fleetenrollment.AttemptRepository, supervisor opampdomain.SupervisorContext, initialReference, initialOTLPReference, statePath, initialEnvFingerprint string, changed chan<- struct{}) {
	ticker := time.NewTicker(managedCredentialPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			current, err := currentSupervisorCredentialReference(fleetRepository, supervisor)
			currentOTLP := currentOTLPCredentialReference(fleetRepository)
			envChanged := strings.TrimSpace(statePath) != "" && CollectorEnvFingerprint(statePath) != initialEnvFingerprint
			if (err == nil && current != initialReference) || currentOTLP != initialOTLPReference || envChanged {
				select {
				case changed <- struct{}{}:
				default:
				}
				return
			}
		}
	}
}
func waitForManagedCollectorReadiness(ctx context.Context, endpoint, body string, timeout time.Duration) error {
	if ctx == nil || strings.TrimSpace(endpoint) == "" || timeout <= 0 {
		return fmt.Errorf("Collector readiness context, endpoint, and timeout are required")
	}
	readinessContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client := &http.Client{Timeout: time.Second}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		request, err := http.NewRequestWithContext(readinessContext, http.MethodGet, endpoint, nil)
		if err == nil {
			response, requestErr := client.Do(request)
			if requestErr == nil {
				content, readErr := io.ReadAll(io.LimitReader(response.Body, 4096))
				response.Body.Close()
				if readErr == nil && response.StatusCode >= 200 && response.StatusCode < 300 && (body == "" || strings.Contains(string(content), body)) {
					return nil
				}
			}
		}
		select {
		case <-readinessContext.Done():
			return readinessContext.Err()
		case <-ticker.C:
		}
	}
}

func isMissingConfigFile(path string) bool {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return true
	}
	info, err := os.Stat(trimmed)
	return err != nil || info.IsDir()
}

func samePath(left, right string) bool {
	return strings.EqualFold(strings.TrimSpace(left), strings.TrimSpace(right))
}

func buildSupervisorEnvironment(statePath string, collector SupervisorCollectorOptions) ([]string, error) {
	storageDir, err := prepareCollectorStorageDir(statePath)
	if err != nil {
		return nil, err
	}
	userEntries, warnings, err := LoadCollectorEnv(statePath)
	if err != nil {
		return nil, err
	}
	for _, warning := range warnings {
		fmt.Fprintf(os.Stderr, "collector env warning: %s\n", warning)
	}
	environment := make([]string, 0, len(userEntries)+4)
	environment = append(environment, userEntries...)
	environment = append(environment,
		"OTEL_GATEWAY_ENDPOINT="+normalizeOTELGatewayEndpoint(collector.GatewayEndpoint),
		"AR_IMMS_COLLECTOR_STORAGE_DIR="+storageDir,
	)
	if collector.OTLPTokenFile != "" {
		environment = append(environment,
			"AR_IMMS_OTLP_TOKEN_FILE="+collector.OTLPTokenFile,
			"AR_IMMS_OTLP_CA_FILE="+collector.OTLPCAFile,
		)
	}
	return environment, nil
}

func normalizeOTELGatewayEndpoint(raw string) string {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "https://"):
		trimmed = trimmed[len("https://"):]
	case strings.HasPrefix(lower, "http://"):
		trimmed = trimmed[len("http://"):]
	}
	return strings.TrimRight(trimmed, "/")
}

func prepareCollectorStorageDir(statePath string) (string, error) {
	trimmed := strings.TrimSpace(statePath)
	if trimmed == "" {
		return "", fmt.Errorf("Agent state path is required to prepare Collector storage directory")
	}
	dataDir := filepath.Clean(filepath.Dir(trimmed))
	storageDir := filepath.Join(dataDir, "collector-storage")
	credentialsDir := filepath.Join(dataDir, "credentials")
	if strings.EqualFold(filepath.Clean(storageDir), filepath.Clean(credentialsDir)) ||
		strings.HasPrefix(strings.ToLower(storageDir), strings.ToLower(credentialsDir+string(filepath.Separator))) {
		return "", fmt.Errorf("Collector storage directory %q must remain separate from credentials directory", storageDir)
	}
	if err := os.MkdirAll(storageDir, 0o700); err != nil {
		return "", fmt.Errorf("create Collector storage directory: %w", err)
	}
	return storageDir, nil
}

func buildSupervisorAgentAttributes(statePath string, managed opampdomain.SupervisorContext) map[string]string {
	osName := runtime.GOOS
	arch := runtime.GOARCH
	hostname, _ := os.Hostname()
	if info, err := hostidentity.CollectPlatformInfo(); err == nil {
		if strings.TrimSpace(info.OS) != "" {
			osName = info.OS
		}
		if strings.TrimSpace(info.Hostname) != "" {
			hostname = info.Hostname
		}
	}
	hw := hostidentity.CollectHardwareInfo()
	if strings.TrimSpace(hw.CPUArch) != "" {
		arch = hw.CPUArch
	}
	envKeys := LoadCollectorEnvKeys(statePath)
	return opampsupervisorconfig.BuildAgentAttributesFull(
		osName,
		arch,
		hostname,
		managed.Environment,
		managed.HostTags,
		envKeys,
		opampsupervisorconfig.HostHardwareAttributes{
			OSVersion:    hw.OSVersion,
			Vendor:       hw.Vendor,
			SerialNumber: hw.SerialNumber,
			IPAddresses:  hw.IPAddresses,
		},
	)
}
