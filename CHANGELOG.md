## [0.2.5] - 2026-12-29

### Added
- **Best-effort remote uninstall notification (`POST /v1/agents/self/uninstall`):** `agentctl uninstall` (and the interactive TUI uninstall action) now notifies Fleet Manager using the active OpAMP bearer token before local teardown so bindings and credentials auto-revoke cleanly. Pass `--skip-remote-notify` to bypass; offline or server failures emit a warning and remain non-blocking.
- **Host stack auto-discovery (`agentctl discovery`):** Added `internal/identity/discovery` (Docker containers, local processes, and listening TCP port fallback) and a periodic fingerprint-deduplicated reporter loop submitting secret-free snapshots to Fleet Manager.
- **Pluggable `SecretProvider` chain (`internal/identity/secrets`):** Added `env_file`, `file_dir`, and `vault_kv2` providers wired into Collector environment resolution, `arimms.env_keys`, and `agentctl env`.

### Fixed
- **`otlp-ingress` NATS cache eviction:** Evicts cached OTLP principals immediately on `fleet.agent.uninstalled` and `fleet.otlp.credential_rotated` events.

## [0.2.4] - 2026-12-27

### Added
- **MongoDB Receiver (`mongodbreceiver v0.165.0`) in `ar-imms-otelcol 0.2.2`:** Added `mongodbreceiver` to `packaging/collector/builder-config.yaml`, `Dockerfile`, and `smoke.yaml`, and pinned verified `windows/amd64` and `linux/amd64` `collector-v0.2.2` release checksums (`abe2509`, `be9ad64`).

### Changed
- **Centralized Collector Version & Build Tooling:** Centralized `PinnedCollectorVersion` in `internal/runtime/provisioning` and parameterized `scripts/build-custom-collector-windows.ps1` and `scripts/pin-custom-collector.py` (`deba12b`, `a9898bd`).
- **End-User Installation & Usage Documentation:** Rewrote [Agent Installation & Usage Guide](docs/local/runbooks/agent-installation.md) for `v0.2.4` (1-line Core bootstrap, manual SHA-256 verification, `agentctl env`, `dependency`, local Docker setup, day-2 ops, and clean uninstall), updated [README.md](README.md), [Cloud Monitoring Onboarding Runbook](docs/local/runbooks/cloud-monitoring-onboarding.md), and [Docs Index](docs/README.md), and synced `docs/shared` to `81ca798`.

## [0.2.3] - 2026-12-20

### Added
- **Single-program Interactive Command Center TUI (`agentctl`):** Running `agentctl` (or double-clicking `agentctl.exe`) with no arguments on an interactive TTY opens a continuous alt-screen Bubbletea Command Center (`Live Status & Watch`, `Enroll / Re-enroll`, `Install`, `Exporters`, `Doctor`, `Logs`, `Uninstall`) with zero terminal flash between screens ([#57](https://github.com/AR-IMMS/telemetry-agent/pull/57), [#58](https://github.com/AR-IMMS/telemetry-agent/pull/58), [#59](https://github.com/AR-IMMS/telemetry-agent/pull/59)).
- **Live Telemetry Collection & Delivery status (`127.0.0.1:13135/metrics`):** Enabled loopback-only Collector self-telemetry (`level: basic`) in `otel-minimal.yaml` (auto-disabled for ephemeral test ports). Added `internal/diagnostics/telemetry_probe.go` to surface live `Telemetry` counters (`delivering` / `degraded` / `failing` / `idle`) and enabled `Exporters` in `agentctl status` and `doctor` ([#57](https://github.com/AR-IMMS/telemetry-agent/pull/57)).
- **Host hardware metadata reporting:** Collects `OSVersion`, `Vendor`, `SerialNumber`, `IPAddresses`, and `CPUArch` for OpAMP `AgentDescription` ([#55](https://github.com/AR-IMMS/telemetry-agent/pull/55)).

### Changed
- **Upgraded `agentctl enroll` TUI & automatic Fleet CA detection:** Prefills Fleet URL, Environment, and Host Tags from `state.db`, focuses directly on `Invitation Token` when Fleet URL is known, adds Space-toggleable `Re-enroll existing Agent` and `Provision & restart Supervisor` checkboxes, and auto-resolves `fleet-root.crt` from `state.db` or standard OS cert paths ([#56](https://github.com/AR-IMMS/telemetry-agent/pull/56)).
- **Clean `doctor` & version header formatting:** Replaced confusing `unknown` rows in `Doctor Evidence` with truthful local state (`OpAMP Fleet`, `Configuration`, `Exporters`, `Telemetry Collection`, `Telemetry Delivery`), added `FLEET CONNECTED • DELIVERY FAILING` warning badge, and formatted Go pseudo-versions as clean `-dev` labels ([#57](https://github.com/AR-IMMS/telemetry-agent/pull/57), [#58](https://github.com/AR-IMMS/telemetry-agent/pull/58)).

### Fixed
- **Automatic OTLP bearer token re-provisioning on re-enroll / rotation:** `watchSupervisorCredential` now watches both OpAMP `CredentialRef` and `OTLPCredentialRef`, and `runManagedSupervisorOnce` + `agentctl enroll` refresh `otlp-collector.token` automatically via `PrepareCollectorOTLPToken`, eliminating silent `401` drops without requiring a manual OS service restart ([#57](https://github.com/AR-IMMS/telemetry-agent/pull/57)).

## [0.2.2] - 2026-12-18

### Changed
- `agentctl enroll --provision-supervisor` now automatically restarts the installed OS service (`ar-imms-telemetry-agent`) when present so OpAMP Supervisor connects immediately without requiring a manual `Restart-Service` / `systemctl restart`.
- Updated [Cloud Monitoring Onboarding Runbook](docs/local/runbooks/cloud-monitoring-onboarding.md) and [README.md](README.md) with Coolify predefined-network gateway routing (`http://otel-gateway:4318`), `windows-host-lhm-otlp`, and `OWNED_BY_MANUAL` / `503` troubleshooting notes.

### Fixed
- Stripped accidental `http://` / `https://` scheme prefixes when exporting `OTEL_GATEWAY_ENDPOINT` in managed `collector.env` / Supervisor startup (`normalizeOTELGatewayEndpoint`), preventing `https://https://...` export failures.
- Fixed `agentctl uninstall` / `agentctl uninstall --purge` hanging (`wait for dependency teardowns: context canceled`) when the OS Agent service is already stopped by falling back to direct local dependency teardown and skipping waits when no dependencies are registered.
- Fixed `agentctl dependency install libre-hardware-monitor` refusing to recover an Agent-owned, enabled Scheduled Task that is currently stopped (`unhealthy` stopped state self-heals via managed update).
- Added structured `slog` warning/error logs in `otlp-ingress` for credential introspection (`503`/`401`/`403`), malformed payloads (`400`), and upstream gateway failures (`503`) without logging bearer tokens or raw bodies.

## [0.2.1] - 2026-12-12

### Added
- Improved TUI install/enroll wizards (`Ctrl+V` Windows clipboard paste, required markers, keyboard navigation) and interactive one-click setup ergonomics.
- Managed logs & traces pipelines with pinned `ar-imms-otelcol 0.2.0` (`file_log`, `resource_detection`, `filter`, `file_storage`, `bearertokenauth/otlp`), isolated `AR_IMMS_COLLECTOR_STORAGE_DIR`, `node_id` + `agent_id` OTLP/HTTP protobuf/gzip ingress attribution, and non-root `otlp-ingress` GHCR releases.
- Mode B remote collector binary upgrade worker (`UpgradeLoop` + `SupervisorUpgradeGate` atomic `.bak` swap + automatic rollback) for `ar-imms-otelcol`.

## [0.1.4a-next] - Legacy Integration Baseline

This is the release-candidate changelog for the `chore/v0.1.4a-next`
integration branch. It describes the target contents; this version is not
published yet.

### Highlights

- Install, upgrade, recover, and uninstall the Agent and its managed runtime on
  Windows and Linux while preserving installation identity and owned resources.
- Enroll Agents with protected credentials and retain local recovery behavior
  when control-plane connectivity is unavailable.
- Use the pinned OpenTelemetry Collector and OpAMP Supervisor for supported
  native runtime flows, with validation, readiness checks, last-known-good
  recovery, and an explicit legacy ownership path.
- Monitor hosts and supported workloads with OpenTelemetry-native collection,
  including Docker-discovered Redis and PostgreSQL profiles and generic
  Prometheus endpoints where configured and reachable.
- Retain Agent-managed Windows Exporter and Libre Hardware Monitor support, and
  optional Linux Node Exporter integration, alongside Collector-managed
  collection.
- Inspect inventory, health evidence, and diagnostics; execute authorized
  infrastructure operations through the existing Core-authorized Operations
  channel. Mutating container operations remain disabled by default.
- Preserve existing `agentctl` commands and behavior while organizing newer
  commands around the shared application use cases.

### Developer notes

- Keep Fleet enrollment, desired Collector configuration, and publication
  contracts separate from Core business authorization and local Agent
  orchestration. The Mock Fleet is test-only and provisional; production
  Fleet/NestJS interoperability is not verified by Mock Fleet tests.
- Existing SQLite state and migration history remain supported. Agent-managed
  exporters and OS integration remain distinct from Collector lifecycle
  ownership.
- Verification covers Windows and Ubuntu CI, including live Ubuntu Docker,
  JetStream, Collector/OTLP, Supervisor fallback, and Mock Fleet E2Es. Windows
  Docker-dependent hosted E2Es are skipped; see the PR-09.5 verification report
  for exact-head evidence and limitations.

## [0.1.2] - 2026-10-01

### Added

- Added dependency lifecycle commands for `disable`, `uninstall`, and
  `pending`.
- Added safe teardown adapters for Windows Exporter and Libre Hardware Monitor.
- Added persisted ownership checks before physical dependency cleanup.
- Added lifecycle documentation and operator runbook diagrams.
- Added Windows service regression coverage for Agent runtime lifetime.

### Changed

- Collector configuration now activates dependency changes before the runtime
  restarts for the new generation.
- Dependency status now distinguishes dependencies that are `not installed`
  from dependencies tracked as disabled.
- Dependency status accepts `--state-path` for explicit lifecycle-state
  inspection.
- Canonical Agent state paths now match packaged installation paths on Windows
  and Linux.
- Windows service lifetime is controlled by SCM requests instead of the
  command-process context.
- Documented the local metrics path from managed dependencies through Gateway,
  Prometheus, and Grafana.

### Fixed

- Fixed Windows Exporter MSI uninstall when its installer recreates a missing
  installation directory during removal.
- Fixed CLI tests to use temporary lifecycle state instead of the production
  state path.
- Fixed Collector generation restart when a Windows service cannot send a
  console shutdown signal to its child process.
- Fixed Linux path expectations when the test suite runs on Windows.

### Security

- Physical teardown is limited to resources recorded as Agent-owned during a
  fresh installation.
