# AI Agent Guide — AR-IMMS Telemetry Agent (`v0.2`)

Cross-platform Go **Telemetry Agent** (`github.com/ar-imms/telemetry-agent`, Windows & Linux `amd64`/`arm64`) operating in thin OpAMP Supervisor mode.

## Mandatory Engineering Policy

- Read [`docs/shared/engineering/AI_CODING_POLICY.md`](docs/shared/engineering/AI_CODING_POLICY.md) before starting any task.
- **Dual Sources of Truth (Code & Docs):** Code and documentation (`docs/shared/` and `docs/local/`) are dual sources of truth and must always stay synchronized. Any change to CLI flags/commands, env vars, OpAMP attributes, provisioning/upgrade behavior, or HTTP/NATS contracts must update the matching documentation alongside the code.

## System Topology (`v0.2`)

```mermaid
flowchart LR
  Core["Core Backend"] -->|NATS Host Ops (HMAC-SHA256)| Ops["agentctl Operations Engine"]
  Fleet["Fleet Manager"] <-->|HTTPS Enroll :8081| Enroll["Fleet Enrollment"]
  Fleet <-->|OpAMP WSS :18082| Sup["opampsupervisor v0.165.0"]
  Sup -->|Lifecycle + $REMOTE_CONFIG| Otel["ar-imms-otelcol 0.1.0"]
  Exp["Managed Exporters (windows_exporter / LHM / node_exporter)"] -->|scrape| Otel
  Otel -->|"OTLP/HTTP (json, none + Bearer token)"| GW["OTLP Ingress / Gateway"]
```

## Non-Negotiables (`v0.2`)

1. **Control-plane first:** Zero local YAML pipeline compilation or merging. `fleet-manager` owns desired Collector pipelines (`$REMOTE_CONFIG`); `configs/fleet/otel-minimal.yaml` and `otel-fallback.yaml` keep only `health_check` (`127.0.0.1:13133`) and `bearertokenauth/otlp` (fallback `nop`).
2. **Official OpAMP Supervisor is sole Collector owner:** Do not spawn or configure `ar-imms-otelcol` directly outside `opampsupervisor v0.165.0` (`internal/runtime/collector/activation/supervisor_runtime.go`).
3. **Architecture & LOC checks:** Every PR must pass `./scripts/check-architecture.ps1` (mandatory `doc.go` per package, strict domain/application/adapter separation, **≤ 450 LOC hard limit** per non-generated production Go file, docs **≤ 400–500 LOC**).
4. **Fail-closed security & strict JSON:** Decode Fleet HTTP responses with `DisallowUnknownFields()`. Store bearer/OTLP secrets only in OS-protected storage (`internal/identity/credentials`: Windows DPAPI + SDDL, Linux `0700`/`0600`) — never in SQLite or env var values.
5. **Whitelist-only operations:** NATS host commands allow only typed `Registry` handlers (`agent.diagnostics`, `dependency.inspect`, `dependency.restart`, `container.inspect`, opt-in `container.restart`). No arbitrary shell execution.
6. **Legacy v0.1 CLI removals:** Do **not** recreate `bootstrap`, `dependency configure`, `--config-root`, or `--core-origin`. Use `install`, `enroll`, `run`, `dependency {list,install,status,pending,disable,uninstall}`, `status`, `doctor`, `uninstall [--purge]`.
7. **Submodule & Docs Sync rule:** Propose shared contract/guide/policy updates in `AR-IMMS/shared-docs` (`docs/shared/`) and update matching `docs/local/` specs in the same PR — never leave code and docs out of sync.

## Package Map

| Path | Responsibility |
|---|---|
| `cmd/agentctl` | CLI entrypoints (`install`, `enroll`, `run`, `dependency`, `status`, `doctor`, `uninstall`, `service`) |
| `internal/cli` | Cobra dispatch, settings compatibility, Bubble Tea TUI (`tui/`) |
| `configs/fleet` | Embedded `otel-minimal.yaml`, `otel.yaml`, `otel-fallback.yaml` |
| `internal/identity/{credentials,fleetenrollment,host,installation,sqlite}` | Enrollment client, DPAPI/`0600` credential store, host/installation UUID |
| `internal/runtime/opamp` | Supervisor YAML renderer (`v0.165.0` capabilities), attributes, `PackageSyncer` |
| `internal/runtime/{collector/activation,provisioning,dependencies,service}` | Managed Supervisor loop, enrollment gate, artifact pinning, OS exporters, SCM/`systemd` |
| `internal/operations/{command,handlers,nats,sqlite,dockeradapter}` | Typed NATS host operations, HMAC-SHA256 verifier, durable outbox |
| `internal/{agentstate,diagnostics,health,platform}` | Local SQLite lifecycle state, certificate/endpoint probes, health model |
| `packaging/collector` | Custom OCB `builder-config.yaml` (`ar-imms-otelcol 0.1.0`) + `arimms_*` Go components |

## Build & Verification Commands

```powershell
go test ./... -count=1
go vet ./...
go build ./cmd/agentctl
./scripts/check-architecture.ps1
golangci-lint run ./internal/identity/fleetenrollment/...
```

- **Custom Collector (Windows):** `./scripts/build-custom-collector-windows.ps1` (`packaging/collector/Dockerfile` for Linux).
- **Env-gated E2Es:** `AR_IMMS_PR07C_RUNTIME_E2E`, `AR_IMMS_PR09_MOCKFLEET_LIVE_E2E`, `AR_IMMS_PR07C_NATIVE_SERVICE_E2E`, `AR_IMMS_REQUIRE_PROTECTED_ENROLLMENT_TEST`.
