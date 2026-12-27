# Telemetry Agent Documentation

**Target Baseline:** `v0.2.4` (Thin OpAMP Supervisor `v0.165.0` + Custom `ar-imms-otelcol 0.2.2` Collector with `mongodbreceiver` across `windows/amd64`, `linux/amd64`, `linux/arm64`).  
Repository-specific documentation lives under [`docs/local/`](local/). Cross-repository contracts live in the read-only submodule [`docs/shared/`](shared/).

## Architecture Map

```mermaid
flowchart TD
  CLI["agentctl (cmd/agentctl + internal/cli)"] --> Install["Install & OS Service (internal/runtime/service)"]
  CLI --> Enroll["Fleet Enrollment (internal/identity/fleetenrollment)"]
  CLI --> Dep["Dependencies (internal/runtime/dependencies)"]
  CLI --> Diag["Status & Doctor (internal/diagnostics, health)"]
  Install --> Act["Supervisor Runtime (internal/runtime/collector/activation)"]
  Enroll --> Creds["OS Credential Store (DPAPI / 0600)"]
  Act --> Sup["opampsupervisor v0.165.0"]
  Sup --> Col["ar-imms-otelcol 0.2.2"]
```

## Documentation Index

| Category | Document | Scope |
|---|---|---|
| **Architecture** | [Telemetry Agent v0.2](local/architecture/telemetry-agent-v0.2.md) | Core principles, package layout, Collector/Supervisor wiring, PKI boundaries |
| **Architecture** | [Managed Dependency Lifecycle](local/architecture/managed-dependency-lifecycle.md) | Desired vs applied state, `PendingTeardown` gate, supported exporters |
| **Runbooks** | [Agent Installation & Usage Guide](local/runbooks/agent-installation.md) | `v0.2.4` 1-line bootstrap, manual SHA-256 install, `enroll`, `env`, `status`, `doctor`, local Docker setup & `uninstall` |
| **Runbooks** | [Cloud Monitoring Onboarding](local/runbooks/cloud-monitoring-onboarding.md) | OVH/Coolify/Tailscale env vars, CA fetch, invitations, host onboarding |
| **Runbooks** | [Managed Dependencies Runbook](local/runbooks/managed-dependencies.md) | `windows-exporter`, `libre-hardware-monitor`, `node-exporter` CLI operations |
| **ADRs** | [0003](local/adr/0003-read-only-agent-operations.md) · [0005](local/adr/0005-fleet-management-and-otel-native-ownership.md) · [0006](local/adr/0006-agent-identity-and-environment-evidence.md) | Operations safety, OTel-native ownership, host identity evidence |
| **Engineering** | [AGENTS.md](../AGENTS.md) · [Coding Policy](local/development/coding-policy.md) | Architecture rules (`check-architecture.ps1`), 450 LOC limit, testing |
| **Contracts** | [Shared Fleet Contracts](shared/contracts/internal/fleet-events-and-grpc/README.md) · [Operations Contracts](../contracts/operations/) | Cross-repo contracts and NATS JetStream operation schemas |

## Quick CLI Reference

- `agentctl install` — Install OS service, pin `opampsupervisor v0.165.0` & `ar-imms-otelcol 0.2.2`, configure OTLP & OpAMP URLs.
- `agentctl enroll` — Enroll host with Fleet Manager (`--resume`, `--re-enroll`, or interactive TUI wizard).
- `agentctl env {set,unset,list}` — Manage per-host secrets in strict-ACL `collector.env` (`5s` auto-reload).
- `agentctl dependency {list,install,status,pending,disable,uninstall}` — Manage OS telemetry exporters.
- `agentctl upgrade [--check]` — Apply Mode B binary upgrade for `ar-imms-otelcol` with SHA-256 verification and automatic rollback.
- `agentctl status` / `agentctl doctor [--json]` — Inspect local health, certificate trust, and endpoint reachability.
- `agentctl uninstall [--purge]` — Remove OS service, managed dependencies, binaries, and state.
