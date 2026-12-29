# Cloud Telemetry Monitoring Onboarding Runbook

Practical step-by-step runbook for onboarding a **Linux (`amd64`/`arm64`)** or **Windows (`amd64`)** node to monitor infrastructure on the **AR-IMMS Cloud Stack** (`OVH + Coolify + Tailscale`).

For full cross-repo platform architecture and public/internal API details, see [`docs/shared/integration/fleet-management/cloud-monitoring-onboarding.md`](../../shared/integration/fleet-management/cloud-monitoring-onboarding.md).

---

## 1. Prerequisites & Cloud Side Checklist (OVH / Coolify)

Before onboarding any host, ensure the cloud control & observability stacks are configured with Tailscale bindings (zero public Fleet/OTLP ports):

1. **OVH Server Certificates (SAN for Tailscale):**
   ```bash
   sudo bash scripts/reissue-tailscale-server-certs.sh \
     --tailscale-host <OVH-TAILSCALE-HOST> \
     --tailscale-ip <OVH-TAILSCALE-IP>
   ```
2. **Coolify — Backend Resource (`deploy/compose.production.yaml`):**
   - `TAILSCALE_BIND_ADDRESS=<OVH-TAILSCALE-IP>` (exposes `:28081` Fleet, `:28082` OpAMP WSS, `:14319` OTLP Ingress only on Tailscale)
   - `FLEET_OPAMP_ENDPOINT=wss://<OVH-TAILSCALE-HOST>:28082/v1/opamp`
   - `OTLP_INGRESS_GATEWAY_ORIGIN=http://otel-gateway:4318` (with Coolify `Connect to Predefined Network` enabled on both Backend & Observability resources; or private Tailscale IP if separated)
   - *(Optional for one-liner bootstrap)* `FLEET_BOOTSTRAP_CORE_ORIGIN=https://<CORE-DOMAIN>`, `FLEET_BOOTSTRAP_PUBLIC_ORIGIN=https://<OVH-TAILSCALE-HOST>:28081`, `FLEET_BOOTSTRAP_OTLP_ENDPOINT=https://<OVH-TAILSCALE-HOST>:14319`, `FLEET_BOOTSTRAP_AGENT_VERSION=v0.2.4`
   - *(Optional for Mode B remote collector updates)* `FLEET_ARTIFACTS_S3_ENDPOINT=https://<account-id>.r2.cloudflarestorage.com`, `FLEET_ARTIFACTS_S3_REGION=auto`, `FLEET_ARTIFACTS_S3_BUCKET=ar-imms-artifacts`, `FLEET_ARTIFACTS_S3_ACCESS_KEY_ID`, `FLEET_ARTIFACTS_S3_SECRET_ACCESS_KEY`
3. **Coolify — Observability Resource (`deploy/compose.observability.production.yaml`):**
   - `OTEL_BIND_ADDRESS=<OVH-TAILSCALE-IP>`
   - `TAILSCALE_BIND_ADDRESS=<OVH-TAILSCALE-IP>`
   - `GRAFANA_ADMIN_PASSWORD=<strong-password>`
   - *(For Grafana alert webhooks)* `CORE_ALERT_WEBHOOK_URL=http://core-backend:8080/api/v1/monitoring/alerts/grafana` and matching `MONITORING_GRAFANA_WEBHOOK_TOKEN` (same value as Backend)

---

## 2. Target Host Network & Root CA Setup

1. **Join Tailscale tailnet** on the target host and confirm connectivity to OVH private ports:
   ```bash
   # Linux
   nc -zv <OVH-TAILSCALE-HOST> 28081 28082 14319
   ```
   ```powershell
   # Windows PowerShell
   28081, 28082, 14319 | ForEach-Object { Test-NetConnection <OVH-TAILSCALE-HOST> -Port $_ }
   ```
2. **Download public Root CAs** from `core-backend` (never copy private `.key` files onto monitored hosts):
   ```bash
   # Linux
   sudo mkdir -p /etc/ar-imms/certs
   sudo curl -fsSL "https://<CORE-DOMAIN>/api/v1/fleet/bootstrap/ca/fleet.crt"   -o /etc/ar-imms/certs/fleet-root.crt
   sudo curl -fsSL "https://<CORE-DOMAIN>/api/v1/fleet/bootstrap/ca/ingress.crt" -o /etc/ar-imms/certs/ingress-root.crt
   ```
   ```powershell
   # Windows Administrator PowerShell
   New-Item -ItemType Directory -Force -Path "C:\ProgramData\AR-IMMS\certs" | Out-Null
   Invoke-WebRequest "https://<CORE-DOMAIN>/api/v1/fleet/bootstrap/ca/fleet.crt"   -OutFile "C:\ProgramData\AR-IMMS\certs\fleet-root.crt"
   Invoke-WebRequest "https://<CORE-DOMAIN>/api/v1/fleet/bootstrap/ca/ingress.crt" -OutFile "C:\ProgramData\AR-IMMS\certs\ingress-root.crt"
   ```

---

## 3. Issue Invitation Token

From Web DCIM or `core-backend` Swagger (`/api/docs`) using a user with `fleet:rollout:execute`:

```http
POST https://<CORE-DOMAIN>/api/v1/fleet/invitations
Authorization: Bearer <USER_JWT>
Idempotency-Key: inv-host-onboarding-0001
Content-Type: application/json

{ "node_id": "<NODE_UUID>" }
```

Copy `data.invitation_token` (single-use).

---

## 4. Install & Enroll on Target Host

### Linux (`amd64` / `arm64`, `sudo` + `systemd`)

```bash
# 1. Install systemd service + pinned opampsupervisor & ar-imms-otelcol
sudo ./agentctl install \
  --opamp-server-url "wss://<OVH-TAILSCALE-HOST>:28082/v1/opamp" \
  --opamp-credential-source fleet \
  --gateway-endpoint "https://<OVH-TAILSCALE-HOST>:14319" \
  --otlp-ca-file "/etc/ar-imms/certs/ingress-root.crt" \
  --env prod \
  --host-tag role=cloud-node

# 2. Enroll with Fleet Manager (automatically restarts the running service to connect Supervisor)
export AR_IMMS_FLEET_INVITATION_TOKEN="<INVITATION_TOKEN>"
sudo -E ./agentctl enroll \
  --fleet-origin "https://<OVH-TAILSCALE-HOST>:28081" \
  --fleet-ca-file "/etc/ar-imms/certs/fleet-root.crt" \
  --provision-supervisor

# 3. Install host exporter
sudo ./agentctl dependency install node-exporter

# 4. Verify live health, telemetry delivery & TLS connectivity
sudo ./agentctl status
sudo ./agentctl doctor --json
```

> **Interactive Command Center (`v0.2.3+`):** Running `sudo ./agentctl` (or `agentctl.exe` on Windows) with no arguments launches the unified alt-screen Command Center TUI. `agentctl enroll` also auto-detects `fleet-root.crt` from standard cert directories or `state.db` and automatically refreshes the Collector OTLP token on `--re-enroll` without requiring a manual service restart.

### Windows (`amd64`, Administrator PowerShell)

```powershell
# 1. Install Windows Service + pinned binaries
.\agentctl.exe install `
  --opamp-server-url "wss://<OVH-TAILSCALE-HOST>:28082/v1/opamp" `
  --opamp-credential-source fleet `
  --gateway-endpoint "https://<OVH-TAILSCALE-HOST>:14319" `
  --otlp-ca-file "C:\ProgramData\AR-IMMS\certs\ingress-root.crt" `
  --env prod `
  --host-tag role=cloud-node

# 2. Enroll with Fleet Manager (automatically restarts the running service to connect Supervisor)
$env:AR_IMMS_FLEET_INVITATION_TOKEN = "<INVITATION_TOKEN>"
.\agentctl.exe enroll `
  --fleet-origin "https://<OVH-TAILSCALE-HOST>:28081" `
  --fleet-ca-file "C:\ProgramData\AR-IMMS\certs\fleet-root.crt" `
  --provision-supervisor

# 3. Install Windows OS exporter (optional: libre-hardware-monitor for hardware sensors)
.\agentctl.exe dependency install windows-exporter
.\agentctl.exe dependency install libre-hardware-monitor

# 4. Verify live health, telemetry delivery & TLS connectivity
.\agentctl.exe status
.\agentctl.exe doctor --json
```

> **Air-gapped or custom mirror:** Pass `--artifact-base-url <https://mirror.internal/ar-imms>` (or `AR_IMMS_ARTIFACT_BASE_URL`). For `linux/arm64`, set `AR_IMMS_COLLECTOR_ARM64_SHA256` if not pre-pinned in `linux_collector_release.json`.

---

## 5. Secrets, Rollout & Verification

1. **Inject host secrets (`collector.env`)** when monitoring databases/caches such as Redis, PostgreSQL, or MongoDB (`mongodbreceiver v0.165.0` in `ar-imms-otelcol 0.2.2`; zero YAML secrets):
   ```powershell
   '<secret-value>' | agentctl env set REDIS_PASSWORD
   '<mongo-user>'   | agentctl env set MONGODB_USERNAME
   '<mongo-pass>'   | agentctl env set MONGODB_PASSWORD
   agentctl env list --json
   ```
   Wait ~5s for the Supervisor credential watcher to reload and publish key names under `arimms.env_keys`.
2. **Confirm `ONLINE` status:** Verify in Web DCIM or `GET https://<CORE-DOMAIN>/api/v1/fleet/agents`.
3. **Assign Collector pipeline:** Compile a starter template in Stack Builder (`host-metrics-otlp` on Linux, `windows-host-lhm-otlp` on Windows for `host_metrics` + `windows-exporter` + `libre-hardware-monitor` + `resource_detection`, or `mongodb-metrics-otlp` for `mongodbreceiver`) and attach via Policy (`selector: { role: "cloud-node" }`) or Bulk Deployment (`POST /deployments`, include `"force_override": true` if overriding a `MANUAL` agent).
4. **Verify Grafana:** Open `http://<OVH-TAILSCALE-IP>:13000` over Tailscale and check Dashboard 01 (`Fleet & Host Infrastructure`) or query Prometheus/Loki/Tempo filtered by host/instance attributes.

---

## 6. Troubleshooting Quick Checks

| Issue | Resolution |
|---|---|
| `x509: unknown authority` or SAN mismatch | Verify `fleet-root.crt` / `ingress-root.crt` paths and re-run `reissue-tailscale-server-certs.sh` on OVH |
| `doctor` timeout on `:28082` or `:14319` | Ensure Tailscale is active on host and OVH Coolify has `TAILSCALE_BIND_ADDRESS` set |
| `AwaitingEnrollment` after interrupted run | Run `agentctl enroll --resume` or `--re-enroll` with a fresh invitation |
| `MISSING_ENV_VARS` during deployment | Set missing variable on host with `agentctl env set <VAR>` and wait ~5s |
| `Telemetry: ✕ failing (0 sent, N failed)` in `status` | Expired/revoked OTLP token or unreachable `:14319` | Run `agentctl enroll --re-enroll` (service refreshes OTLP token automatically within ~5s) or check `otlp-ingress` logs |
| `Deployment COMPLETED with SKIPPED (OWNED_BY_MANUAL)` | Target agent is owned by `MANUAL` management | Re-run `POST /deployments` with `"force_override": true` or bind a Policy |
| `otlp-ingress` returns `HTTP 503` | Inspect `otlp-ingress` logs (`credential authority` / `gateway` error) and verify `OTLP_INGRESS_GATEWAY_ORIGIN=http://otel-gateway:4318` |
