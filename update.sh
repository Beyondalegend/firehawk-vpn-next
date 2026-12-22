#!/usr/bin/env bash
# Firehawk VPN Next — Secure Updater with Pre-Upgrade Backup & Automatic Rollback
# Never downloads or executes upstream MHSanaei/3x-ui artifacts.

set -euo pipefail

APP_DIR="${FIREHAWK_APP_FOLDER:-/opt/firehawk-vpn}"
CONFIG_DIR="${FIREHAWK_CONFIG_FOLDER:-/etc/firehawk-vpn}"
DATA_DIR="${FIREHAWK_DB_FOLDER:-/var/lib/firehawk-vpn}"
BACKUP_DIR="${DATA_DIR}/backups"
SERVICE_NAME="firehawk-vpn.service"
SERVICE_USER="firehawk"
BIN="${APP_DIR}/firehawk-vpn"
PREV_BIN="${APP_DIR}/firehawk-vpn.prev"
ENV_FILE="${CONFIG_DIR}/firehawk-vpn.env"
STATUS_FILE="${FIREHAWK_UPDATE_STATUS_FILE:-${DATA_DIR}/update-status.json}"
RUN_ID="${FIREHAWK_UPDATE_RUN_ID:-$(date +%s%N)}"
LOCK_FILE="/run/firehawk-vpn-update.lock"

RELEASE_REPO="${FIREHAWK_RELEASE_REPO:-Beyondalegend/firehawk-vpn-next}"
RELEASE_BASE_URL="${FIREHAWK_RELEASE_BASE_URL:-}"
VERSION="${FIREHAWK_VERSION:-latest}"
LOCAL_ARCHIVE=""
MINISIGN_PUBKEY="${FIREHAWK_MINISIGN_PUBKEY:-RWTsEYJn8SHvkfM+f77yZFZeEpf4KCj0qMQu5NngOrbw0TwC6N1a3o8p}"
ALLOW_UNSIGNED_DEV="${FIREHAWK_ALLOW_UNSIGNED_DEV:-0}"
PRE_BACKUP_DIR=""
ROLLED_BACK=0

log()  { printf '[firehawk-update] %s\n' "$*"; }
warn() { printf '[firehawk-update] WARN: %s\n' "$*" >&2; }
die()  { printf '[firehawk-update] ERROR: %s\n' "$*" >&2; exit 1; }

verify_tar_safe() {
  local archive="$1"
  local listing
  listing="$(tar -tvzf "${archive}")" || die "Failed to inspect archive: ${archive}"
  while IFS= read -r line; do
    [[ -z "${line}" ]] && continue
    local ftype="${line:0:1}"
    if [[ "${ftype}" != "-" && "${ftype}" != "d" ]]; then
      die "Refusing archive with unsafe entry type (${ftype}): ${line}"
    fi
    local name
    name="$(printf '%s' "${line}" | awk '{print $NF}')"
    if [[ "${name}" == /* || "${name}" == *".."* ]]; then
      die "Refusing archive with unsafe traversal path: ${name}"
    fi
  done <<< "${listing}"
}

write_status() {
  local rc="$1" state="failed"
  [[ "${rc}" -eq 0 ]] && state="success"
  local ts tmp_s
  ts="$(date +%s)"
  mkdir -p "$(dirname "${STATUS_FILE}")"
  tmp_s="$(mktemp "$(dirname "${STATUS_FILE}")/.status.XXXXXX")"
  printf '{"runId":"%s","state":"%s","exitCode":%d,"finishedAt":%d}\n' \
    "${RUN_ID}" "${state}" "${rc}" "${ts}" > "${tmp_s}" || true
  chmod 0644 "${tmp_s}" 2>/dev/null || true
  chown "${SERVICE_USER}:${SERVICE_USER}" "${tmp_s}" 2>/dev/null || true
  mv -f "${tmp_s}" "${STATUS_FILE}" || true
}

rollback_if_needed() {
  local rc="$1"
  if [[ "${rc}" -ne 0 && "${ROLLED_BACK}" -eq 0 && -x "${PREV_BIN}" && -n "${PRE_BACKUP_DIR}" ]]; then
    ROLLED_BACK=1
    warn "Update failed (exit ${rc}); restoring previous binary and metadata..."
    if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
      systemctl stop "${SERVICE_NAME}" 2>/dev/null || true
    fi
    install -m 0755 -o root -g root "${PREV_BIN}" "${BIN}" || true
    [[ -f "${PRE_BACKUP_DIR}/VERSION.json" ]] && install -m 0644 -o root -g root "${PRE_BACKUP_DIR}/VERSION.json" "${APP_DIR}/VERSION.json" || true
    [[ -f "${PRE_BACKUP_DIR}/firehawk-vpn-cli" ]] && install -m 0755 -o root -g root "${PRE_BACKUP_DIR}/firehawk-vpn-cli" /usr/local/bin/firehawk-vpn-cli || true
    if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
      systemctl start "${SERVICE_NAME}" 2>/dev/null || true
    fi
    warn "Previous binary restored. Pre-update DB/config backup retained at ${PRE_BACKUP_DIR}."
    warn "Schema was NOT automatically downgraded; restore DB manually if migration altered it."
  fi
  write_status "${rc}"
}

on_exit() {
  local rc=$?
  rollback_if_needed "${rc}"
  [[ -n "${TMP_WORK:-}" ]] && rm -rf "${TMP_WORK}" || true
}
trap on_exit EXIT

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --release-base-url) RELEASE_BASE_URL="$2"; shift 2 ;;
    --local-archive) LOCAL_ARCHIVE="$2"; shift 2 ;;
    --minisign-pubkey) MINISIGN_PUBKEY="$2"; shift 2 ;;
    --allow-unsigned-dev) ALLOW_UNSIGNED_DEV=1; shift ;;
    *) die "Unknown option: $1" ;;
  esac
done

[[ "${EUID}" -eq 0 ]] || die "Run as root (sudo firehawk-vpn-cli update)."
[[ -x "${BIN}" ]] || die "Existing Firehawk binary not found at ${BIN}. Run install.sh first."

exec 9>"${LOCK_FILE}"
flock -n 9 || die "Another Firehawk update is already running."

case "$(uname -m)" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) die "Unsupported arch: $(uname -m)" ;;
esac

avail_kb="$(df -Pk /opt /var | awk 'NR>1{print $4}' | sort -n | head -n1)"
[[ "${avail_kb}" -ge 262144 ]] || die "Insufficient disk space (${avail_kb} KiB free; need >= 256 MiB)."

TMP_WORK="$(mktemp -d /tmp/firehawk-update.XXXXXX)"
if [[ -n "${LOCAL_ARCHIVE}" ]]; then
  [[ -f "${LOCAL_ARCHIVE}" ]] || die "Archive not found: ${LOCAL_ARCHIVE}"
  ARCHIVE="${LOCAL_ARCHIVE}"
  SHA_FILE="${LOCAL_ARCHIVE}.sha256"
  SIG_FILE="${LOCAL_ARCHIVE}.minisig"
else
  archive_name="firehawk-vpn-linux-${ARCH}.tar.gz"
  if [[ -n "${RELEASE_BASE_URL}" ]]; then
    URL="${RELEASE_BASE_URL%/}/${archive_name}"
  elif [[ "${VERSION}" == "latest" ]]; then
    URL="https://github.com/${RELEASE_REPO}/releases/latest/download/${archive_name}"
  else
    URL="https://github.com/${RELEASE_REPO}/releases/download/${VERSION}/${archive_name}"
  fi
  ARCHIVE="${TMP_WORK}/${archive_name}"
  SHA_FILE="${ARCHIVE}.sha256"
  SIG_FILE="${ARCHIVE}.minisig"
  log "Downloading ${URL}..."
  curl -fsSL --retry 3 --retry-delay 2 -o "${ARCHIVE}" "${URL}"
  curl -fsSL --retry 3 --retry-delay 2 -o "${SHA_FILE}" "${URL}.sha256"
  if [[ -n "${MINISIGN_PUBKEY}" ]]; then
    curl -fsSL --retry 3 --retry-delay 2 -o "${SIG_FILE}" "${URL}.minisig"
  fi
fi

if [[ -f "${SHA_FILE}" ]]; then
  expected="$(awk '{print $1}' "${SHA_FILE}" | head -n1 | tr -d '[:space:]')"
  actual="$(sha256sum "${ARCHIVE}" | awk '{print $1}')"
  [[ -n "${expected}" && "${expected}" == "${actual}" ]] || die "SHA-256 mismatch (expected=${expected}, actual=${actual})"
  log "SHA-256 verified."
elif [[ -z "${LOCAL_ARCHIVE}" ]]; then
  die "Missing checksum file for remote update."
fi

if [[ -n "${MINISIGN_PUBKEY}" ]]; then
  command -v minisign >/dev/null 2>&1 || die "minisign is required for signature verification."
  [[ -f "${SIG_FILE}" ]] || die "Signature file missing: ${SIG_FILE}"
  if [[ -f "${MINISIGN_PUBKEY}" ]]; then
    minisign -Vm "${ARCHIVE}" -p "${MINISIGN_PUBKEY}" -x "${SIG_FILE}" || die "Signature verification FAILED."
  else
    minisign -Vm "${ARCHIVE}" -P "${MINISIGN_PUBKEY}" -x "${SIG_FILE}" || die "Signature verification FAILED."
  fi
  log "Signature verified."
elif [[ -z "${LOCAL_ARCHIVE}" && "${ALLOW_UNSIGNED_DEV}" -ne 1 ]]; then
  die "Refusing remote update without cryptographic signature verification. Provide --minisign-pubkey <key> (or --allow-unsigned-dev for non-production testing only)."
elif [[ -z "${LOCAL_ARCHIVE}" ]]; then
  warn "UNSIGNED remote update permitted via --allow-unsigned-dev. Do NOT use this in production."
fi

verify_tar_safe "${ARCHIVE}"
STAGE="${TMP_WORK}/stage"
mkdir -p "${STAGE}"
tar -xzf "${ARCHIVE}" -C "${STAGE}"
NEW_BIN="${STAGE}/firehawk-vpn"
[[ -f "${NEW_BIN}" ]] || die "Release archive missing firehawk-vpn binary."
chmod 0755 "${NEW_BIN}"
"${NEW_BIN}" --version-info >/dev/null || die "Staged binary failed sanity check."

# Pre-upgrade backup (binary + metadata + config).
PRE_BACKUP_DIR="${BACKUP_DIR}/pre-update-$(date -u +%Y%m%dT%H%M%SZ)"
install -d -m 0700 -o root -g root "${PRE_BACKUP_DIR}"
cp -a "${BIN}" "${PREV_BIN}"
cp -a "${BIN}" "${PRE_BACKUP_DIR}/firehawk-vpn"
[[ -f "${APP_DIR}/VERSION.json" ]] && cp -a "${APP_DIR}/VERSION.json" "${PRE_BACKUP_DIR}/VERSION.json" || true
[[ -f /usr/local/bin/firehawk-vpn-cli ]] && cp -a /usr/local/bin/firehawk-vpn-cli "${PRE_BACKUP_DIR}/firehawk-vpn-cli" || true
[[ -d "${CONFIG_DIR}" ]] && cp -a "${CONFIG_DIR}" "${PRE_BACKUP_DIR}/etc-firehawk-vpn" || true

if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
  systemctl stop "${SERVICE_NAME}"
fi

# Take consistent DB backup after stopping service so WAL is quiescent.
if [[ -f "${DATA_DIR}/firehawk.db" ]]; then
  if command -v sqlite3 >/dev/null 2>&1; then
    sqlite3 "${DATA_DIR}/firehawk.db" ".backup '${PRE_BACKUP_DIR}/firehawk.db'"
  else
    cp -a "${DATA_DIR}/firehawk.db" "${PRE_BACKUP_DIR}/firehawk.db"
  fi
  chmod 0600 "${PRE_BACKUP_DIR}/firehawk.db"
fi
log "Pre-update backup saved at ${PRE_BACKUP_DIR}"

# Atomic swap (do NOT delete bin/ or DB).
BIN_TMP="${APP_DIR}/.firehawk-vpn.new.$$"
install -m 0755 -o root -g root "${NEW_BIN}" "${BIN_TMP}"
mv -f "${BIN_TMP}" "${BIN}"
[[ -f "${STAGE}/VERSION.json" ]] && install -m 0644 -o root -g root "${STAGE}/VERSION.json" "${APP_DIR}/VERSION.json" || true
if [[ -f "${STAGE}/deploy/firehawk-vpn-cli.sh" ]]; then
  install -m 0755 -o root -g root "${STAGE}/deploy/firehawk-vpn-cli.sh" /usr/local/bin/firehawk-vpn-cli
fi
if [[ -f "${STAGE}/deploy/firehawk-net-helper.py" || -f "${STAGE}/deploy/firehawk-tun-helper.py" ]]; then
  install -d -m 0755 -o root -g root "${APP_DIR}/deploy" "${APP_DIR}/deploy/systemd"
  for h in firehawk-net-helper firehawk-tun-helper; do
    [[ -f "${STAGE}/deploy/${h}.py" ]] && install -m 0755 -o root -g root "${STAGE}/deploy/${h}.py" "${APP_DIR}/deploy/${h}.py" || true
    if [[ -f "${STAGE}/deploy/systemd/${h}.service" ]]; then
      install -m 0644 -o root -g root "${STAGE}/deploy/systemd/${h}.service" "${APP_DIR}/deploy/systemd/${h}.service"
      install -m 0644 -o root -g root "${STAGE}/deploy/systemd/${h}.service" "/etc/systemd/system/${h}.service"
    fi
  done
  # Ensure helper runtime dependencies exist by default on upgrades too.
  if ! command -v python3 >/dev/null 2>&1 || ! command -v sshpass >/dev/null 2>&1; then
    if command -v apt-get >/dev/null 2>&1; then
      DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq python3 sshpass >/dev/null 2>&1 || true
    elif command -v dnf >/dev/null 2>&1; then
      dnf install -y -q python3 sshpass >/dev/null 2>&1 || true
    fi
  fi
fi

# Run additive DB migration as non-root service user.
sudo -u "${SERVICE_USER}" bash -c "set -a; [[ -f '${ENV_FILE}' ]] && source '${ENV_FILE}'; set +a; '${BIN}' migrate"

if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
  systemctl daemon-reload
  systemctl start "${SERVICE_NAME}"
  for h in firehawk-net-helper firehawk-tun-helper; do
    if [[ -f "/etc/systemd/system/${h}.service" ]]; then
      systemctl enable "${h}.service" >/dev/null 2>&1 || true
      systemctl restart "${h}.service" >/dev/null 2>&1 || true
    fi
  done
  sleep 2
  if [[ -x /usr/local/bin/firehawk-vpn-cli ]]; then
    /usr/local/bin/firehawk-vpn-cli health || die "Post-update health check failed!"
  else
    systemctl is-active --quiet "${SERVICE_NAME}" || die "Service failed to stay active after update!"
  fi
fi

# Prevent rollback on clean exit.
PRE_BACKUP_DIR=""
log "Update succeeded! Run 'firehawk-vpn-cli version' to confirm."
