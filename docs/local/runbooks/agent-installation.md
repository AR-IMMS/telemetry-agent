# Agent Installation, Enrollment & Usage Guide (`v0.2.4`)

End-user guide for installing, enrolling, configuring, operating, and cleanly removing the **AR-IMMS Telemetry Agent (`agentctl`)** across **Windows (`amd64`)**, **Linux (`amd64`)**, and **Linux (`arm64`)**.

- **Pinned OpAMP Supervisor:** `v0.165.0`
- **Pinned Collector:** `ar-imms-otelcol 0.2.2` (includes `mongodbreceiver v0.165.0`, `hostmetrics`, `docker_stats`, `redis`, `postgresql`, `prometheus`, `filelog`, `journald`, `windowseventlog`)
- **Cloud / Tailscale Setup:** For OVH / Coolify / Tailscale server-side configuration, see the [Cloud Monitoring Onboarding Runbook](cloud-monitoring-onboarding.md).

---

## End-to-End Lifecycle

```mermaid
flowchart LR
  Get["1. Download / Bootstrap agentctl"] --> Inst["2. agentctl install (OS service + Supervisor v0.165.0 + Collector 0.2.2)"]
  Inst --> Enr["3. agentctl enroll (HTTPS token exchange + DPAPI / 0600 vault)"]
  Enr --> Deps["4. agentctl env / dependency install (optional)"]
  Deps --> Check["5. agentctl status & doctor"]
  Check --> Uninst["6. Core unlink + agentctl uninstall --purge"]
```

---

## 1. Prerequisites

- **OS & Architecture:** Windows `amd64` (Administrator PowerShell) or Linux `amd64` / `arm64` (`sudo` + `systemd`).
- **Network Access:** Reachable Core API (to fetch public Root CAs and/or one-line bootstrap scripts), Fleet HTTP (`:28081`), Fleet OpAMP WSS (`:28082`), and OTLP Ingress (`:14319`).
- **Invitation Token:** A single-use `invitation_token` issued from the Web DCIM UI (`/fleet` → **Enroll Agent**) or `POST /api/v1/fleet/invitations`.
- **Air-Gapped Mirrors (optional):** Set `AR_IMMS_ARTIFACT_BASE_URL` or pass `--artifact-base-url <url>` to `agentctl install` / `upgrade` to download pinned Supervisor and Collector artifacts from an internal mirror (SHA-256 verification remains enforced). For `linux/arm64` custom Collector builds, set `AR_IMMS_COLLECTOR_ARM64_SHA256` if not pre-pinned in `linux_collector_release.json`.

---

## 2. Option A — One-Line Core Bootstrap Install (Recommended)

When `core-backend` serves the bootstrap endpoints, one command downloads `agentctl`, verifies `SHA256SUMS.txt`, fetches public `fleet-root.crt` and `ingress-root.crt`, installs the OS service, enrolls the host, and starts telemetry collection.

### Windows (`amd64` — Administrator PowerShell)

```powershell
$env:AR_IMMS_FLEET_INVITATION_TOKEN = "<INVITATION_TOKEN>"
irm "https://<CORE-HOST>/api/v1/fleet/bootstrap/install.ps1" | iex
```

### Linux (`amd64` — `sudo` + `systemd`)

```bash
export AR_IMMS_FLEET_INVITATION_TOKEN="<INVITATION_TOKEN>"
curl -fsSL "https://<CORE-HOST>/api/v1/fleet/bootstrap/install.sh" | sudo -E bash
```

---

## 3. Option B — Manual Binary Download & SHA-256 Verification

Use this method when installing from GitHub Releases directly or when customizing `--env`, `--host-tag`, or `--artifact-base-url`.

### 3.1 Download & Verify `agentctl` (`v0.2.4`)

#### Windows (`amd64` — Administrator PowerShell)

```powershell
$ver = "v0.2.4"
$base = "https://github.com/AR-IMMS/telemetry-agent/releases/download/$ver"
Invoke-WebRequest -UseBasicParsing "$base/agentctl-windows-amd64.exe" -OutFile ".\agentctl.exe"
Invoke-WebRequest -UseBasicParsing "$base/SHA256SUMS.txt" -OutFile ".\SHA256SUMS.txt"

$expected = ((Get-Content .\SHA256SUMS.txt | Where-Object { $_ -match 'agentctl-windows-amd64\.exe$' }) -split '\s+')[0].ToLowerInvariant()
$actual = (Get-FileHash .\agentctl.exe -Algorithm SHA256).Hash.ToLowerInvariant()
if ($actual -ne $expected) { throw "Checksum mismatch: $actual != $expected" }
```

#### Linux (`amd64` — `sudo`)

```bash
VER="v0.2.4"
BASE="https://github.com/AR-IMMS/telemetry-agent/releases/download/${VER}"
curl -fsSL "${BASE}/agentctl-linux-amd64" -o /tmp/agentctl
curl -fsSL "${BASE}/SHA256SUMS.txt" -o /tmp/SHA256SUMS.txt
(cd /tmp && grep -E "  agentctl-linux-amd64$" SHA256SUMS.txt | sha256sum -c -)
sudo install -m 0755 /tmp/agentctl /usr/local/bin/agentctl
```

### 3.2 Fetch Public Root CAs

Never copy private `.key` files onto monitored hosts—only the public Root CAs:

```powershell
# Windows (Administrator PowerShell)
New-Item -ItemType Directory -Force -Path "C:\ProgramData\AR-IMMS\certs" | Out-Null
Invoke-WebRequest -UseBasicParsing "https://<CORE-HOST>/api/v1/fleet/bootstrap/ca/fleet.crt"   -OutFile "C:\ProgramData\AR-IMMS\certs\fleet-root.crt"
Invoke-WebRequest -UseBasicParsing "https://<CORE-HOST>/api/v1/fleet/bootstrap/ca/ingress.crt" -OutFile "C:\ProgramData\AR-IMMS\certs\ingress-root.crt"
```

```bash
# Linux
sudo mkdir -p /etc/ar-imms/certs
sudo curl -fsSL "https://<CORE-HOST>/api/v1/fleet/bootstrap/ca/fleet.crt"   -o /etc/ar-imms/certs/fleet-root.crt
sudo curl -fsSL "https://<CORE-HOST>/api/v1/fleet/bootstrap/ca/ingress.crt" -o /etc/ar-imms/certs/ingress-root.crt
sudo chmod 0644 /etc/ar-imms/certs/fleet-root.crt /etc/ar-imms/certs/ingress-root.crt
```

### 3.3 Install OS Service & Enroll

#### Windows (`amd64` — Administrator PowerShell)

```powershell
.\agentctl.exe install `
  --opamp-server-url "wss://<FLEET-HOST>:28082/v1/opamp" `
  --opamp-credential-source fleet `
  --gateway-endpoint "https://<OTLP-HOST>:14319" `
  --otlp-ca-file "C:\ProgramData\AR-IMMS\certs\ingress-root.crt" `
  --env prod `
  --host-tag role=worker

$env:AR_IMMS_FLEET_INVITATION_TOKEN = "<INVITATION_TOKEN>"
.\agentctl.exe enroll `
  --fleet-origin "https://<FLEET-HOST>:28081" `
  --fleet-ca-file "C:\ProgramData\AR-IMMS\certs\fleet-root.crt" `
  --provision-supervisor
```

#### Linux (`amd64` / `arm64` — `sudo` + `systemd`)

```bash
sudo agentctl install \
  --opamp-server-url "wss://<FLEET-HOST>:28082/v1/opamp" \
  --opamp-credential-source fleet \
  --gateway-endpoint "https://<OTLP-HOST>:14319" \
  --otlp-ca-file "/etc/ar-imms/certs/ingress-root.crt" \
  --env prod \
  --host-tag role=worker

export AR_IMMS_FLEET_INVITATION_TOKEN="<INVITATION_TOKEN>"
sudo -E agentctl enroll \
  --fleet-origin "https://<FLEET-HOST>:28081" \
  --fleet-ca-file "/etc/ar-imms/certs/fleet-root.crt" \
  --provision-supervisor
```

- `--provision-supervisor` automatically restarts the installed OS service (`ar-imms-telemetry-agent`) when running so OpAMP Supervisor connects immediately.
- Use `--resume` to retry an interrupted enrollment attempt, or `--re-enroll` to replace credentials with a fresh targeted invitation token.

---

## 4. Interactive Command Center TUI

Running `agentctl` (or double-clicking `agentctl.exe`) with **no arguments** on an interactive TTY opens a single continuous alt-screen Bubble Tea **Command Center** (`Live Status & Watch`, `Enroll / Re-enroll`, `Install`, `Exporters`, `Doctor`, `Logs`, `Uninstall`) with prefilled `state.db` values and automatic Fleet CA detection.

---

## 5. Per-Host Secrets (`agentctl env`) & Exporters (`agentctl dependency`)

### Per-Host Secrets (`collector.env`)

Never put plaintext passwords or tokens inside Fleet YAML revisions. Reference `${env:VAR}` in the Fleet Config Builder / Raw YAML and set the value locally on each host via stdin:

```powershell
# Windows PowerShell
'monitor_user' | .\agentctl.exe env set MONGODB_USERNAME
's3cr3t!'      | .\agentctl.exe env set MONGODB_PASSWORD
.\agentctl.exe env list
```

```bash
# Linux
printf '%s' 'monitor_user' | sudo agentctl env set MONGODB_USERNAME
printf '%s' 's3cr3t!'      | sudo agentctl env set MONGODB_PASSWORD
sudo agentctl env list
```

The 5-second credential watcher reloads `collector.env` automatically and advertises key names (never values) under `arimms.env_keys`.

### Managed OS Exporters

```powershell
# Windows
.\agentctl.exe dependency install windows-exporter
.\agentctl.exe dependency install libre-hardware-monitor
.\agentctl.exe dependency status
```

```bash
# Linux
sudo agentctl dependency install node-exporter
sudo agentctl dependency status
```

---

## 6. Local Docker Stack Setup & Verification

When testing against the local `ar-imms-infra` Docker Compose stack, use these local endpoints:

| Service | Local Endpoint |
|---|---|
| `core-backend` (HTTP API & CAs) | `http://127.0.0.1:18080` |
| `fleet-manager` (HTTPS API) | `https://127.0.0.1:28081` |
| `fleet-manager` (OpAMP WSS) | `wss://127.0.0.1:28082/v1/opamp` |
| `otlp-ingress` (OTLP/HTTPS) | `https://127.0.0.1:14319` |
| `otel-gateway` (Health) | `http://127.0.0.1:14133` |

```powershell
# 1. Fetch local Root CAs from core-backend
New-Item -ItemType Directory -Force -Path "C:\ProgramData\AR-IMMS\certs" | Out-Null
Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:18080/api/v1/fleet/bootstrap/ca/fleet.crt"   -OutFile "C:\ProgramData\AR-IMMS\certs\fleet-root.crt"
Invoke-WebRequest -UseBasicParsing "http://127.0.0.1:18080/api/v1/fleet/bootstrap/ca/ingress.crt" -OutFile "C:\ProgramData\AR-IMMS\certs\ingress-root.crt"

# 2. Install & enroll against local Docker stack (Administrator PowerShell)
.\agentctl.exe install `
  --opamp-server-url "wss://127.0.0.1:28082/v1/opamp" `
  --opamp-credential-source fleet `
  --gateway-endpoint "https://127.0.0.1:14319" `
  --otlp-ca-file "C:\ProgramData\AR-IMMS\certs\ingress-root.crt" `
  --env local

$env:AR_IMMS_FLEET_INVITATION_TOKEN = "<INVITATION_TOKEN>"
.\agentctl.exe enroll `
  --fleet-origin "https://127.0.0.1:28081" `
  --fleet-ca-file "C:\ProgramData\AR-IMMS\certs\fleet-root.crt" `
  --provision-supervisor

# 3. Verify connection & telemetry delivery
.\agentctl.exe status
.\agentctl.exe doctor --json
```

*(For unprivileged local user-space testing without modifying Windows SCM, pass `--state-path <temp-dir>\state.db` to `enroll`, `env`, `run`, `status`, and `doctor`.)*

---

## 7. Day-2 Operations & Clean Uninstall

```powershell
.\agentctl.exe version
.\agentctl.exe status --watch
.\agentctl.exe doctor --json
.\agentctl.exe logs --lines 100
.\agentctl.exe upgrade --check
```

To cleanly remove an Agent:
1. Revoke the asset association in Core (`POST /api/v1/fleet/asset-associations/{associationId}/unlink` or **Revoke Agent** in Web DCIM).
2. Run purge on the host:
   ```powershell
   .\agentctl.exe uninstall --purge
   ```

---

## 8. Installed Paths & Loopback Ports

| Platform | Service | Binary Directory | Persistent State & Config |
|---|---|---|---|
| **Windows (`amd64`)** | `ar-imms-telemetry-agent` (`LocalSystem`) | `C:\Program Files\AR-IMMS\Telemetry Agent\` | `C:\ProgramData\AR-IMMS\Telemetry Agent\` |
| **Linux (`amd64`/`arm64`)** | `ar-imms-telemetry-agent.service` (`arimms-agent`) | `/opt/ar-imms/telemetry-agent/` | `/var/lib/ar-imms/telemetry-agent/` |

| Loopback Port | Owner | Purpose |
|---|---|---|
| `127.0.0.1:13133` | `ar-imms-otelcol` | Collector `health_check` readiness probe |
| `127.0.0.1:13134` | `agentctl` service | Local `/v1/status` snapshot & host environment evidence |
| `127.0.0.1:13135` | `ar-imms-otelcol` | Loopback self-telemetry (`/metrics`) read by `status` / `doctor` |
| `:9182` / `:9190` / `:9100` | Managed Exporters | `windows_exporter` (`:9182`), `LibreHardwareMonitor` (`:9190`), `node_exporter` (`:9100`) |

---

## 9. Troubleshooting Quick Checks

| Symptom | Fix |
|---|---|
| `x509: certificate signed by unknown authority` | Verify `fleet-root.crt` / `ingress-root.crt` paths and re-run `enroll --fleet-ca-file ... --provision-supervisor` |
| `AwaitingEnrollment` in `status` | Run `agentctl enroll --resume` or `--re-enroll` with a fresh invitation token |
| `Telemetry: failing` (`401` / `503`) | Re-enroll (`agentctl enroll --re-enroll`) so the 5s watcher refreshes `otlp-collector.token`, or check `otlp-ingress` |
| `MISSING_ENV_VARS` on Fleet rollout | Set the variable via `agentctl env set <VAR>` and wait ~5s |
