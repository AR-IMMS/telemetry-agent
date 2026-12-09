# Telemetry Agent v0.2 — Lightweight Thin OpAMP Agent Architecture

**Status:** Active Source of Truth (`feat/v0.2`)  
**Target Environments:** Bare-metal Windows Hosts & Dedicated Linux VMs (containers running inside a Linux VM are monitored via OTel `docker_stats` receiver delivered through Fleet `$REMOTE_CONFIG`).

---

## 1. Core Principles

1. **Control-Plane First (Zero Local Config Compilation):** `telemetry-agent` does **not** compile, merge, match, or validate Collector YAML pipelines locally. `fleet-manager` owns desired Collector configuration, policy matching, and revision/drift control.
2. **Official OpAMP Supervisor Sole Collector Owner:** `opampsupervisor` manages `ar-imms-otelcol` lifecycle, receives `$REMOTE_CONFIG`, executes `CommandType_Restart`, reports available components (`ReportsAvailableComponents`), effective config, health, and `agent.description.non_identifying_attributes` (`os.type`, `host.arch`, `host.name`, `deployment.environment.name`, `arimms.tag.*`).
3. **Minimal Non-Conflicting Local Config:** Embedded `configs/fleet/otel-minimal.yaml` and `otel-fallback.yaml` define only `health_check` (`127.0.0.1:13133`) and `bearertokenauth/otlp` (fallback `nop`) so `$REMOTE_CONFIG` from `fleet-manager` merges without receiver/exporter/pipeline conflicts.
4. **Whitelist-Only Host Operations:** Remote operations over NATS/Core (`internal/operations/*`) use a static typed `Registry` (`agent.diagnostics`, `dependency.inspect`, `dependency.restart`, `container.inspect`, opt-in `container.restart`) with optional/configurable HMAC-SHA256 canonical envelope signature verification (`EnvelopeVerifier`). Arbitrary shell execution is forbidden.
5. **SHA-256 Verified OpAMP Package Sync:** `internal/runtime/opamp/package_sync.go` stages downloaded packages, verifies mandatory 64-char hex SHA-256 checksums before touching active binaries, performs atomic target swaps, and automatically rolls back on post-activation verification failure.

---

## 2. Package Layout (v0.2)

- `cmd/agentctl` — CLI entrypoint (`install`, `uninstall`, `run`, `collector`, `dependency`, `agent`, `health`).
- `configs/fleet` — Embedded minimal & fallback OTel configurations.
- `internal/identity/{credentials,fleetenrollment,host,installation,sqlite}` — Fleet mTLS/bearer enrollment, OS credential store, installation identity.
- `internal/runtime/opamp` — OpAMP Supervisor config renderer, `agent.description` attribute builder, minimal config materializer, and SHA-256 `PackageSyncer`.
- `internal/runtime/collector/activation` — Managed Supervisor runtime runner and startup/shutdown orchestration.
- `internal/runtime/provisioning` — Installed Collector & Supervisor artifact/version resolution.
- `internal/runtime/dependencies` — Managed OS exporters (`node_exporter`, `windows_exporter`, `libre_hardware_monitor`).
- `internal/runtime/service` — Native OS service registration (`systemd` / Windows Service).
- `internal/operations/{command,handlers,nats,sqlite,dockeradapter}` — Whitelist host operations executor, HMAC-SHA256 envelope verifier, durable outbox, and NATS transport.
- `packaging/collector/components` — Custom OCB Collector components (`arimms_snapshot`, `arimms_preview_*`, `arimms_diagnostics`).
