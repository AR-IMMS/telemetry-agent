#!/usr/bin/env bash
set -euo pipefail

# AR-IMMS Telemetry Agent v0.2 — 1-Line Linux Installer
# Usage:
#   curl -fsSL https://releases.ar-imms.example/install.sh | sudo bash -s -- \
#     --token <invitation-token> --fleet-url <https://fleet.example> \
#     [--fleet-ca-file /path/ca.pem] [--env prod] [--host-tag rack=r1]

VERSION="${AR_IMMS_AGENT_VERSION:-v0.2.0}"
BASE_URL="${AR_IMMS_RELEASE_BASE_URL:-https://github.com/ar-imms/telemetry-agent/releases/download}"
ARTIFACT_BASE_URL="${AR_IMMS_ARTIFACT_BASE_URL:-}"
INSTALL_BIN="/usr/local/bin/agentctl"

TOKEN=""
FLEET_URL=""
OPAMP_URL=""
FLEET_CA_FILE=""
ENV_NAME="${AR_IMMS_ENV:-}"
ENABLE_DOCKER_DISCOVERY=0
HOST_TAGS=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --token)                   TOKEN="${2:-}"; shift 2 ;;
    --fleet-url)               FLEET_URL="${2:-}"; shift 2 ;;
    --opamp-url)               OPAMP_URL="${2:-}"; shift 2 ;;
    --fleet-ca-file)           FLEET_CA_FILE="${2:-}"; shift 2 ;;
    --env)                     ENV_NAME="${2:-}"; shift 2 ;;
    --enable-docker-discovery) ENABLE_DOCKER_DISCOVERY=1; shift ;;
    --host-tag)                HOST_TAGS+=("${2:-}"); shift 2 ;;
    --version)           VERSION="${2:-}"; shift 2 ;;
    --base-url)          BASE_URL="${2:-}"; shift 2 ;;
    --artifact-base-url) ARTIFACT_BASE_URL="${2:-}"; shift 2 ;;
    *)
      echo "Unknown option: $1" >&2
      exit 2
      ;;
  esac
done

if [[ $EUID -ne 0 ]]; then
  echo "Please run as root (e.g., curl ... | sudo bash -s -- ...)" >&2
  exit 1
fi
if [[ -z "$TOKEN" || -z "$FLEET_URL" ]]; then
  echo "Both --token and --fleet-url are required." >&2
  exit 2
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
if [[ "$OS" != "linux" ]]; then
  echo "install.sh supports Linux only (detected: $OS)" >&2
  exit 1
fi

ARCH_RAW="$(uname -m)"
case "$ARCH_RAW" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "Unsupported architecture: $ARCH_RAW" >&2
    exit 1
    ;;
esac

ARCHIVE="telemetry-agent_${VERSION#v}_${OS}_${ARCH}.tar.gz"
DOWNLOAD_URL="${BASE_URL}/${VERSION}/${ARCHIVE}"
CHECKSUM_URL="${BASE_URL}/${VERSION}/SHA256SUMS"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

echo "Downloading ${ARCHIVE}..."
curl -fsSL "$DOWNLOAD_URL" -o "${TMP_DIR}/${ARCHIVE}"
curl -fsSL "$CHECKSUM_URL" -o "${TMP_DIR}/SHA256SUMS"

echo "Verifying SHA-256 checksum..."
(
  cd "$TMP_DIR"
  grep " ${ARCHIVE}\$" SHA256SUMS | sha256sum -c -
)

tar -xzf "${TMP_DIR}/${ARCHIVE}" -C "$TMP_DIR"
install -m 0755 "${TMP_DIR}/agentctl" "$INSTALL_BIN"

echo "Enrolling with Fleet Management Server (${FLEET_URL})..."
ENROLL_ARGS=(enroll --fleet-origin "$FLEET_URL")
if [[ -n "$FLEET_CA_FILE" ]]; then
  ENROLL_ARGS+=(--fleet-ca-file "$FLEET_CA_FILE")
fi
AR_IMMS_FLEET_INVITATION_TOKEN="$TOKEN" "$INSTALL_BIN" "${ENROLL_ARGS[@]}"

echo "Provisioning arimms-agent system account..."
if ! id -u arimms-agent >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin arimms-agent
fi
for grp in systemd-journal adm; do
  if getent group "$grp" >/dev/null 2>&1; then
    usermod -aG "$grp" arimms-agent
  fi
done
if [[ "$ENABLE_DOCKER_DISCOVERY" -eq 1 ]] && getent group docker >/dev/null 2>&1; then
  echo "Enabling Docker discovery (opt-in): adding arimms-agent to docker group."
  usermod -aG docker arimms-agent
fi
if [[ -d /var/lib/ar-imms/telemetry-agent ]]; then
  chown -R arimms-agent:arimms-agent /var/lib/ar-imms/telemetry-agent
fi

echo "Installing and starting systemd service..."
INSTALL_ARGS=(install --opamp-credential-source fleet)
if [[ -n "$OPAMP_URL" ]]; then
  INSTALL_ARGS+=(--opamp-server-url "$OPAMP_URL")
fi
if [[ -n "$FLEET_CA_FILE" ]]; then
  INSTALL_ARGS+=(--otlp-ca-file "$FLEET_CA_FILE")
fi
if [[ -n "$ENV_NAME" ]]; then
  INSTALL_ARGS+=(--env "$ENV_NAME")
fi
if [[ -n "$ARTIFACT_BASE_URL" ]]; then
  INSTALL_ARGS+=(--artifact-base-url "$ARTIFACT_BASE_URL")
fi
for tag in "${HOST_TAGS[@]}"; do
  INSTALL_ARGS+=(--host-tag "$tag")
done
"$INSTALL_BIN" "${INSTALL_ARGS[@]}"

if [[ -d /var/lib/ar-imms/telemetry-agent ]]; then
  chown -R arimms-agent:arimms-agent /var/lib/ar-imms/telemetry-agent
  chmod 0700 /var/lib/ar-imms/telemetry-agent/credentials /var/lib/ar-imms/telemetry-agent/collector-storage 2>/dev/null || true
  systemctl restart ar-imms-telemetry-agent
fi

echo "AR-IMMS Telemetry Agent installed and started successfully."
