package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ar-imms/telemetry-agent/internal/agentstate"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	"github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	"github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

type dependencyUninstallRequestFunc func(
	context.Context,
	string,
) error

type dependencyTeardownWaitFunc func(
	context.Context,
	string,
) (agentstate.State, error)

type agentRemoverFactory func(
	identity.PlatformInfo,
) (agentinstallation.Remover, error)

// managedAgentUninstaller coordinates the safe dependency teardown and final
// removal of the Agent installation.
type managedAgentUninstaller struct {
	collectPlatform     func() (identity.PlatformInfo, error)
	currentExecutable   func() (string, error)
	resolveExecutable   func(string) (string, error)
	isServiceRunning    func(context.Context, string) (bool, error)
	teardownDependency  dependencyTeardownFunc
	requestUninstalls   dependencyUninstallRequestFunc
	waitForDependencies dependencyTeardownWaitFunc
	newRemover          agentRemoverFactory
}

// Uninstall removes managed dependencies only after their Collector changes
// have been applied, then removes the Agent-owned installation resources.
func (u managedAgentUninstaller) Uninstall(
	ctx context.Context,
	statePath string,
	timeout time.Duration,
) error {
	if ctx == nil {
		return fmt.Errorf("Agent uninstall context is required")
	}

	statePath = strings.TrimSpace(statePath)
	if statePath == "" {
		return fmt.Errorf("Agent lifecycle state path is required")
	}
	if timeout <= 0 {
		return fmt.Errorf("Agent uninstall timeout must be positive")
	}

	currentExecutable := u.currentExecutable
	if currentExecutable == nil {
		currentExecutable = os.Executable
	}

	resolveExecutable := u.resolveExecutable
	if resolveExecutable == nil {
		resolveExecutable = filepath.EvalSymlinks
	}

	requestUninstalls := u.requestUninstalls
	if requestUninstalls == nil {
		return fmt.Errorf("dependency uninstall requester is required")
	}

	waitForDependencies := u.waitForDependencies
	if waitForDependencies == nil {
		return fmt.Errorf("dependency teardown waiter is required")
	}

	newRemover := u.newRemover
	if newRemover == nil {
		newRemover = agentinstallation.NewRemover
	}

	executablePath, err := currentExecutable()
	if err != nil {
		return fmt.Errorf("resolve current Agent executable: %w", err)
	}

	executablePath, err = resolveExecutable(executablePath)
	if err != nil {
		return fmt.Errorf("resolve current Agent executable path: %w", err)
	}

	store := newAgentStateStore(statePath)
	state, err := store.Load()
	if err != nil {
		return fmt.Errorf("load Agent state: %w", err)
	}
	if state.Installation == nil {
		return fmt.Errorf("Agent installation is not recorded in state")
	}

	if err := agentinstallation.ValidateExternalUninstaller(
		executablePath,
		*state.Installation,
	); err != nil {
		return err
	}

	collectPlatform := u.collectPlatform
	if collectPlatform == nil {
		collectPlatform = identity.CollectPlatformInfo
	}

	platform, err := collectPlatform()
	if err != nil {
		return fmt.Errorf("collect platform information: %w", err)
	}
	if !strings.EqualFold(platform.OS, state.Installation.Platform) {
		return fmt.Errorf(
			"installed Agent platform %q does not match current platform %q",
			state.Installation.Platform,
			platform.OS,
		)
	}

	uninstallContext, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var finalState agentstate.State
	switch {
	case u.isServiceRunning != nil && len(state.Dependencies) == 0:
		finalState = state
	case u.isServiceRunning != nil:
		if err := requestUninstalls(uninstallContext, statePath); err != nil {
			return fmt.Errorf("request dependency uninstalls: %w", err)
		}
		running, runningErr := u.isServiceRunning(uninstallContext, state.Installation.ServiceName)
		if runningErr == nil && !running {
			finalState, err = teardownStoppedServiceDependencies(uninstallContext, store, u.teardownDependency)
			if err != nil {
				return fmt.Errorf("teardown stopped service dependencies: %w", err)
			}
			break
		}
		finalState, err = waitForDependencies(uninstallContext, statePath)
		if err != nil {
			return fmt.Errorf("wait for dependency teardowns: %w", err)
		}
	default:
		if err := requestUninstalls(uninstallContext, statePath); err != nil {
			return fmt.Errorf("request dependency uninstalls: %w", err)
		}
		finalState, err = waitForDependencies(uninstallContext, statePath)
		if err != nil {
			return fmt.Errorf("wait for dependency teardowns: %w", err)
		}
	}
	if len(finalState.Dependencies) != 0 {
		return fmt.Errorf(
			"dependency teardowns are incomplete: %d dependencies remain",
			len(finalState.Dependencies),
		)
	}
	if finalState.Installation == nil {
		return fmt.Errorf(
			"Agent installation is not recorded after dependency teardown",
		)
	}

	remover, err := newRemover(platform)
	if err != nil {
		return fmt.Errorf("resolve Agent remover: %w", err)
	}

	if err := remover.Remove(
		uninstallContext,
		*finalState.Installation,
		statePath,
	); err != nil {
		return fmt.Errorf("remove Agent installation: %w", err)
	}

	return nil
}

type dependencyUninstallAllRequestFunc func(
	context.Context,
	agentstate.Repository,
) ([]string, error)

type managedAgentUninstallRequester struct {
	requestAll dependencyUninstallAllRequestFunc
}

// Request persists teardown requests for every dependency in the current
// catalog; it does not remove host resources directly.
func (r managedAgentUninstallRequester) Request(
	ctx context.Context,
	statePath string,
) error {
	if ctx == nil {
		return fmt.Errorf("dependency uninstall request context is required")
	}

	statePath = strings.TrimSpace(statePath)
	if statePath == "" {
		return fmt.Errorf("Agent lifecycle state path is required")
	}

	store := newAgentStateStore(statePath)
	state, err := store.Load()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf(
				"Agent lifecycle state was not found; install the Agent first",
			)
		}

		return fmt.Errorf("load Agent state: %w", err)
	}

	if strings.TrimSpace(state.Collector.BinaryPath) == "" ||
		strings.TrimSpace(state.Collector.GatewayEndpoint) == "" {
		return fmt.Errorf(
			"Collector context is not recorded; install the Agent first",
		)
	}

	requestAll := r.requestAll
	if requestAll == nil {
		requestAll = agentlifecycle.RequestAllDependencyUninstalls
	}

	if _, err := requestAll(
		ctx,
		store,
	); err != nil {
		return fmt.Errorf("request all dependency uninstalls: %w", err)
	}

	return nil
}

const dependencyTeardownPollInterval = 250 * time.Millisecond

func newManagedAgentUninstaller(
	collectPlatform func() (identity.PlatformInfo, error),
	currentExecutable func() (string, error),
) agentUninstallFunc {
	requester := managedAgentUninstallRequester{}

	uninstaller := managedAgentUninstaller{
		collectPlatform:    collectPlatform,
		currentExecutable:  currentExecutable,
		isServiceRunning:   agentinstallation.IsServiceRunning,
		teardownDependency: defaultDependencyTeardown,
		requestUninstalls:  requester.Request,
		waitForDependencies: func(
			ctx context.Context,
			statePath string,
		) (agentstate.State, error) {
			return agentlifecycle.WaitForDependenciesRemoved(
				ctx,
				newAgentStateStore(statePath),
				dependencyTeardownPollInterval,
			)
		},
		newRemover: agentinstallation.NewRemover,
	}

	return uninstaller.Uninstall
}

func purgeAgentStateAndCredentials(statePath, supervisorStateDir string) error {
	cleanedState := filepath.Clean(strings.TrimSpace(statePath))
	if cleanedState == "" || cleanedState == "." {
		return fmt.Errorf("state path is required for purge")
	}
	for _, target := range []string{
		cleanedState,
		cleanedState + "-wal",
		cleanedState + "-shm",
	} {
		if err := os.Remove(target); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", target, err)
		}
	}
	credDir := filepath.Join(filepath.Dir(cleanedState), "credentials")
	if err := os.RemoveAll(credDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove credentials directory %s: %w", credDir, err)
	}
	if dir := strings.TrimSpace(supervisorStateDir); dir != "" {
		if err := os.RemoveAll(filepath.Clean(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove supervisor state directory %s: %w", dir, err)
		}
	}
	return nil
}

func teardownStoppedServiceDependencies(
	ctx context.Context,
	store agentstate.Repository,
	teardown dependencyTeardownFunc,
) (agentstate.State, error) {
	state, err := store.Load()
	if err != nil {
		return agentstate.State{}, fmt.Errorf("load Agent state for stopped-service teardown: %w", err)
	}
	names := make([]string, 0, len(state.Dependencies))
	for name := range state.Dependencies {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		dep := state.Dependencies[name]
		if dep.PendingTeardown == nil {
			continue
		}
		if state.OwnsDependency(name) && teardown != nil {
			if err := teardown(ctx, name, dependencydomain.TeardownActionUninstall, state.OwnedDependencyResources(name)); err != nil {
				return agentstate.State{}, fmt.Errorf("teardown dependency %q: %w", name, err)
			}
		}
		updated, err := store.Update(func(current *agentstate.State) error {
			latest, exists := current.Dependencies[name]
			if !exists || latest.PendingTeardown == nil {
				return nil
			}
			return current.CompleteTeardown(name, latest.PendingTeardown.Generation)
		})
		if err != nil {
			return agentstate.State{}, fmt.Errorf("complete teardown for %q: %w", name, err)
		}
		state = updated
	}
	return state, nil
}
