package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	agenthealth "github.com/ar-imms/telemetry-agent/internal/health"
	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	identitysqlite "github.com/ar-imms/telemetry-agent/internal/identity/sqlite"
	operations "github.com/ar-imms/telemetry-agent/internal/operations/command"
	operationsdocker "github.com/ar-imms/telemetry-agent/internal/operations/dockeradapter"
	"github.com/ar-imms/telemetry-agent/internal/operations/handlers"
	operationsnats "github.com/ar-imms/telemetry-agent/internal/operations/nats"
	operationssqlite "github.com/ar-imms/telemetry-agent/internal/operations/sqlite"
	"github.com/ar-imms/telemetry-agent/internal/runtime/dependencies"
	dependencydomain "github.com/ar-imms/telemetry-agent/internal/runtime/dependencies/domain"
	"github.com/ar-imms/telemetry-agent/internal/runtime/lifecyclelock"
	servicedomain "github.com/ar-imms/telemetry-agent/internal/runtime/service/domain"
)

const (
	operationsURLEnv                 = "AR_IMMS_OPERATIONS_NATS_URL"
	operationsUserEnv                = "AR_IMMS_OPERATIONS_NATS_USER"
	operationsPasswordRefEnv         = "AR_IMMS_OPERATIONS_NATS_PASSWORD_REF"
	operationsSignatureSecretRefEnv  = "AR_IMMS_OPERATIONS_SIGNATURE_SECRET_REF"
	operationsCAEnv                  = "AR_IMMS_OPERATIONS_NATS_CA_FILE"
	operationsBindingIDEnv           = "AR_IMMS_OPERATIONS_BINDING_ID"
	operationsRevisionEnv            = "AR_IMMS_OPERATIONS_BINDING_REVISION"
	operationsStreamEnv              = "AR_IMMS_OPERATIONS_STREAM"
	operationsDurableEnv             = "AR_IMMS_OPERATIONS_DURABLE"
	operationsRestartEnabledEnv      = "AR_IMMS_OPERATIONS_CONTAINER_RESTART_ENABLED"
)

type dependencyOperationsInspector struct {
	service   dependency.Service
	statePath string
}

func (a dependencyOperationsInspector) Inspect(ctx context.Context, name string) (handlers.DependencyObservation, error) {
	status, err := a.service.Status(ctx, name)
	if err != nil {
		return handlers.DependencyObservation{}, err
	}
	return handlers.DependencyObservation{Name: name, Availability: string(status.Availability), Health: string(status.Health), Drifted: status.Drifted}, nil
}

func (a dependencyOperationsInspector) Restart(ctx context.Context, name string) (handlers.DependencyObservation, error) {
	var resources []servicedomain.OwnedResource
	if a.statePath != "" {
		if currentState, err := newAgentStateStore(a.statePath).Load(); err == nil {
			resources = currentState.OwnedDependencyResources(name)
		}
	}
	_ = a.service.Teardown(ctx, name, dependencydomain.TeardownActionDisable, resources)
	if err := a.service.Enable(ctx, name, resources); err != nil {
		return handlers.DependencyObservation{}, err
	}
	return a.Inspect(ctx, name)
}

type managedOperationsRunner struct {
	runner   *operationsnats.Runner
	journal  *operationssqlite.Repository
	lockPath string
}

func (r *managedOperationsRunner) Run(ctx context.Context) error {
	if ctx == nil || r == nil || r.runner == nil || r.journal == nil || r.lockPath == "" {
		return fmt.Errorf("Operations runtime runner, journal, lock path, and context are required")
	}
	var lock lifecyclelock.Lock
	for ctx.Err() == nil {
		var err error
		lock, err = lifecyclelock.Acquire(r.lockPath)
		if err == nil {
			break
		}
		log.Printf("Remote Operations waiting for the installation execution lock")
		if !waitOperationsRetry(ctx) {
			return nil
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	defer lock.Close()
	for ctx.Err() == nil {
		if _, err := r.journal.RecoverInterrupted(ctx, time.Now().UTC()); err == nil {
			break
		} else {
			log.Printf("Remote Operations startup recovery failed code=operations_recovery_failed")
		}
		if !waitOperationsRetry(ctx) {
			return nil
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return r.runner.Run(ctx)
}

func waitOperationsRetry(ctx context.Context) bool {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func operationsContainerRestartEnabled(value string) bool { return value == "true" }

func newRuntimeOperationsRunner(statePath string, reporter agenthealth.ObservationReporter) *managedOperationsRunner {
	url := strings.TrimSpace(os.Getenv(operationsURLEnv))
	if url == "" {
		return nil
	}
	store := newAgentSQLiteStore(statePath)
	db, err := store.OpenDatabase()
	if err != nil {
		log.Printf("Remote Operations disabled code=operations_identity_unavailable")
		return nil
	}
	installationID, initialized, err := identitysqlite.ReadInstallationID(db)
	closeErr := db.Close()
	if err != nil || closeErr != nil || !initialized {
		log.Printf("Remote Operations disabled code=operations_identity_unavailable")
		return nil
	}
	bindingID := strings.TrimSpace(os.Getenv(operationsBindingIDEnv))
	passwordRef := strings.TrimSpace(os.Getenv(operationsPasswordRefEnv))
	config := operationsnats.Config{URL: url, Username: os.Getenv(operationsUserEnv),
		CAFile: strings.TrimSpace(os.Getenv(operationsCAEnv)), InstallationID: installationID.String(), BindingID: bindingID,
		Stream: strings.TrimSpace(os.Getenv(operationsStreamEnv)), Durable: strings.TrimSpace(os.Getenv(operationsDurableEnv))}
	if config.Username == "" || config.CAFile == "" || config.BindingID == "" || config.Stream == "" || config.Durable == "" {
		log.Printf("Remote Operations disabled code=operations_configuration_incomplete")
		return nil
	}
	revision := strings.TrimSpace(os.Getenv(operationsRevisionEnv))
	if revision == "" {
		revision = "protected-credential-current"
	}
	credentials := credentialstore.New(statePath)
	loadBinding := operationsBindingLoader(config, revision, passwordRef, credentials.Get)
	var healthReader handlers.HealthReader
	if provider, ok := reporter.(agenthealth.ContextProvider); ok {
		healthReader = provider
	}
	registry := operations.NewRegistry()
	dockerEndpoint := strings.TrimSpace(os.Getenv("AR_IMMS_DOCKER_ENDPOINT"))
	if dockerEndpoint == "" {
		if runtime.GOOS == "windows" {
			dockerEndpoint = "npipe:////./pipe/docker_engine"
		} else {
			dockerEndpoint = "unix:///var/run/docker.sock"
		}
	}
	var containerInspector handlers.ContainerInspector
	if adapter, err := operationsdocker.New(dockerEndpoint); err == nil {
		containerInspector = adapter
	}
	restartEnabled := operationsContainerRestartEnabled(os.Getenv(operationsRestartEnabledEnv))
	var containerRestarter handlers.ContainerRestartRuntime
	if restartEnabled {
		if adapter, err := operationsdocker.New(dockerEndpoint); err == nil {
			containerRestarter = adapter
		} else {
			log.Printf("Remote container restart unavailable code=operations_docker_restart_adapter_error")
		}
	}
	var dependencyInspector handlers.DependencyInspector
	var dependencyRestarter handlers.DependencyRestarter
	platform, platformErr := identity.CollectPlatformInfo()
	if catalog, catalogErr := defaultDependencyCatalog(); catalogErr == nil && platformErr == nil {
		depAdapter := dependencyOperationsInspector{service: dependency.Service{Catalog: catalog, OS: platform.OS}, statePath: statePath}
		dependencyInspector = depAdapter
		dependencyRestarter = depAdapter
	} else {
		log.Printf("Remote dependency inspection unavailable code=operations_dependency_catalog_error")
	}
	for _, registration := range []func() error{
		func() error { return operations.Register(registry, handlers.Diagnostics{Health: healthReader}) },
		func() error {
			return operations.Register(registry, handlers.ContainerInspect{Containers: containerInspector})
		},
		func() error {
			return operations.Register(registry, handlers.DependencyInspect{Dependencies: dependencyInspector})
		},
		func() error {
			return operations.Register(registry, handlers.DependencyRestart{Restarter: dependencyRestarter})
		},
	} {
		if err := registration(); err != nil {
			log.Printf("Remote Operations disabled code=operations_registry_error")
			return nil
		}
	}
	if restartEnabled && containerRestarter != nil {
		if err := operations.Register(registry, handlers.ContainerRestart{Runtime: containerRestarter, Enabled: true}); err != nil {
			log.Printf("Remote Operations disabled code=operations_registry_error")
			return nil
		}
	}
	var verifier operations.EnvelopeVerifier
	requireSignature := false
	sigSecretRef := strings.TrimSpace(os.Getenv(operationsSignatureSecretRefEnv))
	if sigSecretRef == "" {
		log.Printf("Remote Operations NATS channel disabled: %s is not configured; Fleet OpAMP channel remains active", operationsSignatureSecretRefEnv)
		return nil
	}
	secret, sigErr := credentials.Get(sigSecretRef)
	if sigErr != nil || strings.TrimSpace(secret) == "" {
		log.Printf("Remote Operations NATS channel disabled code=operations_signature_secret_unavailable; Fleet OpAMP channel remains active")
		return nil
	}
	verifier = operations.HMACSHA256Verifier{Secret: []byte(secret)}
	requireSignature = true
	journal := operationssqlite.New(store)
	executor := &operations.Executor{
		Registry:         registry,
		Store:            journal,
		Verifier:         verifier,
		RequireSignature: requireSignature,
		InstallationID:   installationID.String(),
		BindingID:        bindingID,
	}
	return &managedOperationsRunner{runner: &operationsnats.Runner{Config: config, Binding: loadBinding, Executor: executor, Outbox: journal},
		journal: journal, lockPath: statePath + ".operations"}
}

func operationsBindingLoader(config operationsnats.Config, revision, credentialRef string,
	getCredential func(string) (string, error)) operationsnats.BindingLoader {
	return func(context.Context) (operationsnats.BindingState, error) {
		password, err := getCredential(credentialRef)
		if err != nil {
			if errors.Is(err, credentialstore.ErrCredentialNotFound) {
				return operationsnats.BindingState{SchemaVersion: operationsnats.BindingSchemaV1,
					Revision: revision, Active: false}, nil
			}
			return operationsnats.BindingState{}, err
		}
		current := config
		current.Password = password
		return operationsnats.BindingState{SchemaVersion: operationsnats.BindingSchemaV1,
			Revision: revision, Active: true, Config: current}, nil
	}
}

var _ interface {
	Inspect(context.Context, string) (handlers.DependencyObservation, error)
	Restart(context.Context, string) (handlers.DependencyObservation, error)
} = dependencyOperationsInspector{}
