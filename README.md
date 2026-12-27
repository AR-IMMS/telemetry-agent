# AR-IMMS Telemetry Agent (`agentctl` & `otlp-ingress`)

[![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platforms](https://img.shields.io/badge/OS-Windows%20%7C%20Linux%20(amd64%2Farm64)-4B5563)](#supported-platforms--pinned-runtime)
[![OpAMP Supervisor](https://img.shields.io/badge/OpAMP%20Supervisor-v0.165.0-2563EB)](internal/runtime/provisioning/supervisor_artifact.go)
[![Collector](https://img.shields.io/badge/ar--imms--otelcol-0.2.2-059669)](packaging/collector/builder-config.yaml)

Cross-platform Go telemetry agent, authenticated OTLP edge ingress, and fleet supervisor runtime for the **AR-IMMS** data-center infrastructure monitoring platform.

Rather than templating or merging collector YAML locally, `agentctl` acts as a thin, fail-closed **control-plane runtime**: it enrolls a host identity with `fleet-manager`, secures credentials in OS-native vaults, runs the official **OpenTelemetry OpAMP Supervisor (`v0.165.0`)** alongside the custom **`ar-imms-otelcol`** OpenTelemetry distribution, manages host OS exporters, and executes whitelisted host diagnostics over NATS JetStream.

---

## Quick Start

> For step-by-step installation, local Docker setup, and day-2 CLI usage, see the [Agent Installation & Usage Guide](docs/local/runbooks/agent-installation.md). For OVH / Coolify / Tailscale production setup, see the [Cloud Monitoring Onboarding Runbook](docs/local/runbooks/cloud-monitoring-onboarding.md).
> **Interactive Command Center (`v0.2.3+`):** Running `agentctl` (or double-clicking `agentctl.exe`) with no arguments on an interactive TTY opens a single continuous alt-screen TUI (`Live Status & Watch`, `Enroll / Re-enroll`, `Install`, `Exporters`, `Doctor`, `Logs`, `Uninstall`) with zero terminal flash. All subcommands below also remain directly scriptable for automation and CI/CD.

### One-Line Core Bootstrap (Recommended)

`core-backend` serves signed bootstrap installers that download `agentctl`, verify `SHA256SUMS.txt`, fetch public Root CAs, install the OS service, and enroll the host:

```powershell
# Windows (amd64 — Administrator PowerShell)
$env:AR_IMMS_FLEET_INVITATION_TOKEN = "<invitation-token>"
irm "https://<core-host>/api/v1/fleet/bootstrap/install.ps1" | iex
```

```bash
# Linux (amd64 — sudo + systemd)
export AR_IMMS_FLEET_INVITATION_TOKEN="<invitation-token>"
curl -fsSL "https://<core-host>/api/v1/fleet/bootstrap/install.sh" | sudo -E bash
```

### Manual Install (`v0.2.4` Release Binaries)

Download `agentctl-windows-amd64.exe` / `agentctl-linux-amd64` and `SHA256SUMS.txt` from [GitHub Releases (`v0.2.4`)](https://github.com/AR-IMMS/telemetry-agent/releases/tag/v0.2.4), verify SHA-256, then run:

### Windows (`amd64` — Administrator PowerShell)

```powershell
# 1. Install Windows Service + pinned opampsupervisor v0.165.0 & ar-imms-otelcol 0.2.2
.\agentctl.exe install `
  --opamp-server-url wss://<fleet-host>:28082/v1/opamp `
  --opamp-credential-source fleet `
  --gateway-endpoint https://<otlp-host>:14319 `
  --otlp-ca-file C:\ProgramData\AR-IMMS\certs\ingress-root.crt `
  --env prod --host-tag role=worker

# 2. Enroll host with single-use invitation token from core-backend (auto-restarts running service)
$env:AR_IMMS_FLEET_INVITATION_TOKEN = "<invitation-token>"
.\agentctl.exe enroll `
  --fleet-origin https://<fleet-host>:28081 `
  --fleet-ca-file C:\ProgramData\AR-IMMS\certs\fleet-root.crt `
  --provision-supervisor

# 3. Provision host exporter & per-host secrets (e.g. Redis / MongoDB)
.\agentctl.exe dependency install windows-exporter
'<secret>' | .\agentctl.exe env set MONGODB_PASSWORD

# 4. Inspect health & connectivity
.\agentctl.exe status
.\agentctl.exe doctor --json
```

### Linux (`amd64` / `arm64` — `sudo` + `systemd`)

```bash
# 1. Install systemd unit (ar-imms-telemetry-agent.service) + pinned binaries
sudo ./agentctl install \
  --opamp-server-url wss://<fleet-host>:28082/v1/opamp \
  --opamp-credential-source fleet \
  --gateway-endpoint https://<otlp-host>:14319 \
  --otlp-ca-file /etc/ar-imms/certs/ingress-root.crt \
  --env prod --host-tag role=worker

# 2. Enroll & start Supervisor
export AR_IMMS_FLEET_INVITATION_TOKEN="<invitation-token>"
sudo -E ./agentctl enroll \
  --fleet-origin https://<fleet-host>:28081 \
  --fleet-ca-file /etc/ar-imms/certs/fleet-root.crt \
  --provision-supervisor

# 3. Install OS exporter & verify
sudo ./agentctl dependency install node-exporter
sudo ./agentctl status
sudo ./agentctl doctor --json
```

Standalone installer templates are also stored in `scripts/install/install.sh` and `scripts/install/install.ps1`.

---

## System Architecture

```mermaid
flowchart LR
  subgraph Cloud["AR-IMMS Control & Data Plane"]
    CORE["core-backend (NestJS)"]
    FLEET["fleet-manager (HTTPS :28081 / OpAMP WSS :28082)"]
    NATS["NATS JetStream (FLEET_COMMANDS)"]
    ING["otlp-ingress (:14319 TLS)"]
    GW["otel-gateway (:4318 HTTP)"]
    CORE <-->|mTLS gRPC + NATS| FLEET
    CORE -->|HMAC-SHA256 ops| NATS
    ING -->|bearer introspection| FLEET
  end

  subgraph Host["Managed Host (agentctl OS Service)"]
    direction TB
    CLI["agentctl service / runner"]
    GATE["EnrollmentGate + Credential Watcher (5s)"]
    UPG["Mode B Upgrade Worker (30s poll)"]
    SUP["opampsupervisor v0.165.0"]
    COL["ar-imms-otelcol (custom OCB build)"]
    EXP["Exporters: node_exporter | windows_exporter | LHM"]
    OPS["Whitelist Ops Handler (diagnostics / docker / dep)"]

    CLI --> GATE --> SUP -->|"lifecycle + $REMOTE_CONFIG"| COL
    UPG -.->|"pause -> verify SHA-256 -> atomic .bak swap"| COL
    EXP -->|"local scrape :9100/:9182/:9190"| COL
  end

  CLI -->|"HTTPS Enroll + Desired Package"| FLEET
  SUP <-->|"OpAMP WSS ($REMOTE_CONFIG, health, env_keys)"| FLEET
  COL -->|"OTLP/HTTP + Bearer token"| ING --> GW
  NATS <-->|"typed commands + outbox"| OPS
```

---

## Core Capabilities

- **Control-Plane First (`v0.2`):** Zero local pipeline compilation or YAML merging. `fleet-manager` authors and delivers collector pipelines via OpAMP `$REMOTE_CONFIG`; local `configs/fleet/otel-minimal.yaml` and `otel-fallback.yaml` define only `health_check` (`127.0.0.1:13133`), `bearertokenauth/otlp`, and loopback Collector self-telemetry (`127.0.0.1:13135/metrics`) so `agentctl status` / `doctor` report live telemetry collection & delivery counters.
- **Dual-Binary Workspace:** Builds both the host agent CLI/service (`cmd/agentctl`) and the authenticating OTLP HTTP/protobuf/JSON edge proxy (`cmd/otlp-ingress`).
- **OS-Protected Vaults & Zero-Revision Secrets:** Fleet & OTLP credentials use Windows DPAPI (`CRYPTPROTECT_LOCAL_MACHINE` + restricted SDDL) or Linux `0700`/`0600` (`O_NOFOLLOW` + UID checks). Both OpAMP and OTLP bearer files are automatically re-provisioned on `--re-enroll` or credential rotation by the 5s watcher without requiring a manual OS service restart. Per-host secrets managed via `agentctl env set` are persisted in `collector.env` (ACL-verified fail-closed), auto-reloaded by the 5s watcher, and advertised only by key names (`arimms.env_keys`).
- **Mode B Remote Collector Upgrade:** `agentctl collector run` polls `GET /v1/agents/self/desired-package`, pauses `opampsupervisor` via `SupervisorUpgradeGate`, verifies SHA-256 digests, performs an atomic single-`.bak` binary swap of `ar-imms-otelcol`, monitors collector health for `30s`, and rolls back automatically on crash. Operators can also trigger manual updates with `agentctl upgrade`.
- **Managed OS Exporters (`PendingTeardown` Gate):** Safely installs, inspects, disables, and tears down only Agent-owned `windows-exporter` (`0.31.8`), `libre-hardware-monitor` (`0.9.6`), and `node-exporter` (`1.12.1`) resources once the collector generation removes their scrape jobs.
- **Typed Whitelist NATS Host Operations:** Consumes JetStream `FLEET_COMMANDS`, verifies HMAC-SHA256 envelopes, enforces strict JSON (`DisallowUnknownFields`), and dispatches only registered handlers (`agent.diagnostics`, `dependency.inspect`, `dependency.restart`, `container.inspect`, opt-in `container.restart`) — zero arbitrary shell execution.
- **Air-Gapped Mirrors & Multi-Arch:** `--artifact-base-url` / `AR_IMMS_ARTIFACT_BASE_URL` rewrites download origins while preserving pinned SHA-256 verification.

---

## Repository Structure

```text
telemetry-agent/
├── cmd/
│   ├── agentctl/                 # CLI commands & Cobra entrypoint (install, enroll, env, dependency, upgrade, status, doctor)
│   └── otlp-ingress/             # Authenticated OTLP edge ingress binary (bearer introspection + NATS revocation)
├── internal/
│   ├── cli/                      # Cobra router, compatibility bridge, Bubble Tea Command Center, wizards & status TUI
│   ├── identity/                 # Host evidence, installation UUID, OS credential store (DPAPI/0600), fleet enrollment & OTLP rotation
│   ├── runtime/
│   │   ├── opamp/                # supervisor.yaml renderer (v0.165.0 capabilities), attribute mapping, PackageSyncer
│   │   ├── collector/activation/ # EnrollmentGate, 5s OpAMP/OTLP/env watcher, Supervisor runtime & Mode B upgrade gate
│   │   ├── provisioning/         # Pinned SHA-256 artifact manifests, downloader, atomic .bak swap/rollback
│   │   ├── dependencies/         # Exporter installers, inspectors, generation-gated teardown (windows/lhm/node)
│   │   ├── service/              # Windows SCM & Linux systemd domain + lifecycle adapters
│   │   ├── lifecyclelock/        # Process-level single-writer lock for install/uninstall/upgrade
│   │   └── process/              # Managed OS process spawning & graceful termination
│   ├── operations/               # NATS JetStream consumer, HMAC-SHA256 verifier, SQLite durable outbox, Docker & typed handlers
│   ├── otlp/ingress/             # HTTP/OTLP handler, bounded introspection cache, NATS eviction listener
│   ├── agentstate/               # SQLite state.db persistence (installations, enrollment attempts, dependency ownership)
│   ├── diagnostics/              # TLS CA verification, socket latency probes & :13135 Collector telemetry delivery probe
│   ├── health/                   # Agent health model, local `/v1/status` HTTP server, owner evidence
│   ├── platform/                 # Shared primitives: atomicfs, filelock, events, SQLite pragmas/migrations
│   └── testsupport/              # In-process mockfleet & deterministic SQLite fixtures
├── configs/fleet/                # Embedded otel-minimal.yaml, otel-fallback.yaml, reference otel.yaml
├── packaging/collector/          # Custom OCB builder-config.yaml (`ar-imms-otelcol 0.2.2`) + `arimms_*` Go components
├── scripts/
│   ├── install/                  # 1-line bootstrap scripts (install.sh, install.ps1)
│   ├── check-architecture.ps1    # Automated CI architectural boundary, doc.go, and 450-LOC gate
│   ├── build-custom-collector-windows.ps1 / pin-custom-collector.py / test-linux-local.ps1
├── contracts/operations/         # NATS operation JSON contracts
└── docs/
    ├── local/                    # Agent architecture, ADRs (0003, 0005, 0006), runbooks, operations playbook
    └── shared/                   # Read-only submodule -> AR-IMMS/shared-docs (canonical OpenAPI, proto, guides)
```

---

## Architecture Patterns & Engineering Standards

The codebase follows a **Bounded-Context Hexagonal Architecture** verified automatically on every build via [`scripts/check-architecture.ps1`](scripts/check-architecture.ps1):

| Pattern / Rule | Implementation |
|---|---|
| **Domain / Adapter Isolation** | Domain & application packages (`internal/identity`, `internal/health`, `internal/operations/{command,handlers}`, `.../domain`) cannot import OS service, SQLite persistence, or transport adapters directly. |
| **Mandatory `doc.go` & Size Cap** | Every non-test Go package requires a `doc.go`. Non-generated production Go files enforce a **450 LOC hard limit** (`scripts/check-architecture.ps1`). |
| **Fail-Closed Security** | External Fleet JSON responses decode with `DisallowUnknownFields()`. Secrets never enter SQLite, logs, or `ENV` blocks — only OS DPAPI (`Windows`) or `0600` files (`Linux`) read by file descriptor/ACL checks. |
| **Durable State & Atomic Writes** | Configuration and binary swaps write via temp + rename/fsync (`internal/platform/atomicfs`), protected by file/lifecycle locks (`filelock`, `lifecyclelock`), with SQLite outboxes for NATS operation delivery. |
| **Dual-OS CI Gate** | `.github/workflows/ci.yml` validates unit, architecture, real Collector manifests, pinned OpAMP Supervisor v0.165.0 runtime, and Docker/SQLite checks on both `ubuntu-latest` and `windows-latest`. |

---

## CLI Command Reference

| Command | Purpose |
|---|---|
| `agentctl` (no args, TTY) | Opens the continuous alt-screen **Command Center TUI** (`Live Status & Watch`, `Enroll`, `Install`, `Exporters`, `Doctor`, `Logs`, `Uninstall`) |
| `agentctl install` | Registers Windows Service / `systemd` unit, installs pinned `opampsupervisor v0.165.0` & `ar-imms-otelcol`, stores OpAMP/OTLP config |
| `agentctl enroll` | Exchanges single-use invitation token for Fleet/OTLP credentials (`--resume`, `--re-enroll`, `--provision-supervisor`, or TUI wizard with auto CA detection) |
| `agentctl env {set\|unset\|list}` | Manages per-host `${env:VAR}` secrets in strict-ACL `collector.env` (`set` reads from `stdin` without echoing values) |
| `agentctl dependency {list\|install\|status\|pending\|disable\|uninstall}` | Lifecycle-manages `windows-exporter`, `libre-hardware-monitor`, and `node-exporter` |
| `agentctl upgrade [--check]` | Checks or applies Mode B binary update for `ar-imms-otelcol` with SHA-256 verification and automatic rollback |
| `agentctl status [--watch] [--json]` | Live TUI/JSON health summary including `Telemetry` export counters (`delivering`/`failing`/`idle`) and enabled `Exporters` |
| `agentctl doctor [--json]` | Deep diagnostics against PKI CAs, Fleet HTTPS, OpAMP WSS, OTLP Ingress, Collector self-metrics, and actionable fixes |
| `agentctl logs [--lines N]` | Prints trailing Agent service logs (`service-debug.log`) |
| `agentctl version` | Shows `agentctl`, pinned `ar-imms-otelcol`, and `opampsupervisor` versions |
| `agentctl uninstall [--purge]` | Removes OS service, Agent-owned dependencies, binaries, credentials, and `state.db` |

### Local Loopback Ports

| Port | Owner | Purpose |
|---|---|---|
| `127.0.0.1:13133` | `ar-imms-otelcol` (`health_check`) | Collector readiness probe used by `agentctl` and `opampsupervisor` |
| `127.0.0.1:13134` | `agentctl` OS service (`/v1/status`) | Live Agent health snapshot & environment evidence endpoint |
| `127.0.0.1:13135` | `ar-imms-otelcol` (`/metrics`) | Loopback-only Prometheus self-telemetry read by `agentctl status` / `doctor` |
| `:9182` / `:9190` / `:9100` | Managed Exporters | `windows_exporter` (`:9182`), `LibreHardwareMonitor` (`:9190`), `node_exporter` (`:9100`) |

---

## Supported Platforms & Pinned Runtime

| Target | `agentctl` | `opampsupervisor` | `ar-imms-otelcol` |
|---|---|---|---|
| `windows/amd64` | Supported (LocalSystem SCM) | `v0.165.0` (pinned SHA-256) | `0.2.2` pinned (includes `mongodbreceiver`) |
| `linux/amd64` | Supported (`arimms-agent` systemd) | `v0.165.0` (pinned SHA-256) | `0.2.2` pinned (includes `mongodbreceiver`) |
| `linux/arm64` | Supported (`arimms-agent` systemd) | `v0.165.0` (pinned SHA-256) | Env-pinned via `AR_IMMS_COLLECTOR_ARM64_SHA256` |

---

## Development, Build & Verification

```powershell
# Fast unit tests & static checks
go test ./... -count=1
go vet ./...
go build ./cmd/agentctl
go build ./cmd/otlp-ingress

# Architecture & LOC boundary verification (required for every PR)
./scripts/check-architecture.ps1

# Test Linux binaries locally in Docker from a Windows workstation
./scripts/test-linux-local.ps1

# Rebuild custom ar-imms-otelcol (Windows OCB / Linux Docker)
./scripts/build-custom-collector-windows.ps1
docker build -f packaging/collector/Dockerfile packaging/collector
```

Env-gated end-to-end integration suites: `AR_IMMS_PR07C_RUNTIME_E2E`, `AR_IMMS_PR09_MOCKFLEET_LIVE_E2E`, `AR_IMMS_PR07C_NATIVE_SERVICE_E2E`, `AR_IMMS_REQUIRE_PROTECTED_ENROLLMENT_TEST`.

---

## Documentation Hub

- **Cloud Onboarding:** [Cloud Monitoring Onboarding Runbook](docs/local/runbooks/cloud-monitoring-onboarding.md) · [Shared Cloud Guide](docs/shared/integration/fleet-management/cloud-monitoring-onboarding.md)
- **Docs Index & Runbooks:** [Docs Hub](docs/README.md) · [Installation Runbook](docs/local/runbooks/agent-installation.md) · [Managed Dependencies](docs/local/runbooks/managed-dependencies.md) · [Shared Fleet Runbook](docs/shared/integration/fleet-management/runbook.md)
- **Architecture & ADRs:** [Telemetry Agent v0.2](docs/local/architecture/telemetry-agent-v0.2.md) · [Dependency Lifecycle](docs/local/architecture/managed-dependency-lifecycle.md) · [ADR-0003](docs/local/adr/0003-read-only-agent-operations.md) · [ADR-0005](docs/local/adr/0005-fleet-management-and-otel-native-ownership.md) · [ADR-0006](docs/local/adr/0006-agent-identity-and-environment-evidence.md)
- **Engineering & Contracts:** [AGENTS.md](AGENTS.md) · [AI Coding Policy](docs/shared/engineering/AI_CODING_POLICY.md) · [Internal Fleet Contracts](docs/shared/contracts/internal/fleet-events-and-grpc/README.md)
