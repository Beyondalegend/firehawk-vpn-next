#!/usr/bin/env bash
# Firehawk VPN native CLI manager.
# Installed to /usr/local/bin/firehawk-vpn-cli by install.sh.
# Manages ONLY the Firehawk VPN namespace (/opt/firehawk-vpn, /etc/firehawk-vpn,
# /var/lib/firehawk-vpn, /var/log/firehawk-vpn, /run/firehawk-vpn, firehawk-vpn.service).

set -euo pipefail

APP_DIR="${FIREHAWK_APP_FOLDER:-/opt/firehawk-vpn}"
CONFIG_DIR="${FIREHAWK_CONFIG_FOLDER:-/etc/firehawk-vpn}"
DATA_DIR="${FIREHAWK_DB_FOLDER:-/var/lib/firehawk-vpn}"
LOG_DIR="${FIREHAWK_LOG_FOLDER:-/var/log/firehawk-vpn}"
RUN_DIR="${FIREHAWK_RUNTIME_FOLDER:-/run/firehawk-vpn}"
BACKUP_DIR="${DATA_DIR}/backups"
SERVICE_NAME="firehawk-vpn.service"
SERVICE_USER="firehawk"
BIN="${APP_DIR}/firehawk-vpn"
ENV_FILE="${CONFIG_DIR}/firehawk-vpn.env"
DB_FILE="${DATA_DIR}/firehawk.db"

if [[ -t 1 && -z "${NO_COLOR:-}" ]]; then
  RED='\033[0;31m'
  GREEN='\033[0;32m'
  YELLOW='\033[0;33m'
  CYAN='\033[0;36m'
  NC='\033[0m'
else
  RED='' GREEN='' YELLOW='' CYAN='' NC=''
fi

log()  { printf '%b[firehawk-vpn-cli]%b %s\n' "${GREEN}" "${NC}" "$*"; }
warn() { printf '%b[firehawk-vpn-cli] WARN:%b %s\n' "${YELLOW}" "${NC}" "$*" >&2; }
die()  { printf '%b[firehawk-vpn-cli] ERROR:%b %s\n' "${RED}" "${NC}" "$*" >&2; exit 1; }

require_root() {
  [[ "${EUID}" -eq 0 ]] || die "This command requires root privileges (run with sudo)."
}

read_panel_port() {
  local p=""
  if [[ -f "${ENV_FILE}" ]]; then
    p="$(grep -E '^FIREHAWK_PORT=' "${ENV_FILE}" | tail -n1 | cut -d= -f2- | tr -d '[:space:]"' || true)"
  fi
  if [[ -z "${p}" && -x "${BIN}" ]]; then
    p="$(sudo -u "${SERVICE_USER}" env FIREHAWK_DB_FOLDER="${DATA_DIR}" "${BIN}" setting -show 2>/dev/null | awk '/^port:/{print $2}' | tail -n1 || true)"
  fi
  printf '%s' "${p:-2053}"
}

cmd_status() {
  systemctl status "${SERVICE_NAME}" --no-pager
}

cmd_start() {
  require_root
  systemctl start "${SERVICE_NAME}"
  cmd_health
}

cmd_stop() {
  require_root
  systemctl stop "${SERVICE_NAME}"
  log "Stopped ${SERVICE_NAME}."
}

cmd_restart() {
  require_root
  systemctl restart "${SERVICE_NAME}"
  sleep 1
  cmd_health
}

cmd_logs() {
  local lines="${1:-100}"
  if command -v journalctl >/dev/null 2>&1; then
    journalctl -u "${SERVICE_NAME}" -n "${lines}" --no-pager
  elif [[ -f "${LOG_DIR}/firehawk-vpn.log" ]]; then
    tail -n "${lines}" "${LOG_DIR}/firehawk-vpn.log"
  else
    die "No journalctl or ${LOG_DIR}/firehawk-vpn.log found."
  fi
}

cmd_health() {
  local ok=0
  if systemctl is-active --quiet "${SERVICE_NAME}"; then
    log "Service: active"
  else
    warn "Service: NOT active"
    return 1
  fi
  local port
  port="$(read_panel_port)"
  local scheme="http"
  if [[ -f "${CONFIG_DIR}/certs/fullchain.pem" && -f "${CONFIG_DIR}/certs/privkey.pem" ]]; then
    scheme="https"
  fi
  local code
  code="$(curl -k -s -o /dev/null -w '%{http_code}' --max-time 5 "${scheme}://127.0.0.1:${port}/" || true)"
  if [[ "${code}" =~ ^(200|301|302|307|308|401|403|404)$ ]]; then
    log "Panel probe (${scheme}://127.0.0.1:${port}/): HTTP ${code} OK"
    ok=1
  else
    # Fallback probe on plain HTTP (e.g. TLS terminated at Nginx).
    code="$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 "http://127.0.0.1:${port}/" || true)"
    if [[ "${code}" =~ ^(200|301|302|307|308|401|403|404)$ ]]; then
      log "Panel probe (http://127.0.0.1:${port}/): HTTP ${code} OK"
      ok=1
    else
      warn "Panel probe failed on port ${port} (HTTP ${code:-none})"
    fi
  fi
  [[ "${ok}" -eq 1 ]]
}

cmd_version() {
  [[ -x "${BIN}" ]] || die "Binary not found at ${BIN}"
  "${BIN}" --version-info 2>/dev/null || "${BIN}" -v
}

verify_tar_safe() {
  local archive="$1"
  local listing
  listing="$(tar -tvzf "${archive}")" || die "Failed to read archive listing: ${archive}"
  while IFS= read -r line; do
    [[ -z "${line}" ]] && continue
    local ftype="${line:0:1}"
    if [[ "${ftype}" != "-" && "${ftype}" != "d" ]]; then
      die "Refusing archive containing unsafe entry type (${ftype}): ${line}"
    fi
    local name
    name="$(printf '%s' "${line}" | awk '{print $NF}')"
    if [[ "${name}" == /* || "${name}" == *".."* ]]; then
      die "Refusing archive containing unsafe path traversal entry: ${name}"
    fi
  done <<< "${listing}"
}

cmd_backup() {
  require_root
  local encrypt=0
  local retain="${FIREHAWK_BACKUP_RETAIN:-7}"
  local out_path=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --encrypt) encrypt=1; shift ;;
      --retain) retain="$2"; shift 2 ;;
      --out) out_path="$2"; shift 2 ;;
      *) die "Unknown backup option: $1" ;;
    esac
  done

  install -d -m 0700 -o root -g root "${BACKUP_DIR}"
  local ts stage archive rc=0
  ts="$(date -u +%Y%m%dT%H%M%SZ)"
  stage="$(mktemp -d "${BACKUP_DIR}/.stage-${ts}.XXXXXX")"
  chmod 0700 "${stage}"

  if [[ -f "${DB_FILE}" ]]; then
    if command -v sqlite3 >/dev/null 2>&1; then
      if ! sqlite3 "${DB_FILE}" ".backup '${stage}/firehawk.db'"; then
        rm -rf "${stage}"; die "SQLite backup failed."
      fi
      if [[ "$(sqlite3 "${stage}/firehawk.db" 'PRAGMA integrity_check;')" != "ok" ]]; then
        rm -rf "${stage}"; die "SQLite backup integrity_check failed."
      fi
    else
      cp -a "${DB_FILE}" "${stage}/firehawk.db"
    fi
  fi
  if [[ -d "${CONFIG_DIR}" ]]; then
    cp -a "${CONFIG_DIR}" "${stage}/etc-firehawk-vpn"
  fi
  if [[ -f "${APP_DIR}/bin/config.json" ]]; then
    mkdir -p "${stage}/bin"
    cp -a "${APP_DIR}/bin/config.json" "${stage}/bin/config.json"
  fi
  if [[ -f "${APP_DIR}/VERSION.json" ]]; then
    cp -a "${APP_DIR}/VERSION.json" "${stage}/VERSION.json"
  fi

  (cd "${stage}" && find . -type f ! -name 'SHA256SUMS' -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)

  archive="${out_path:-${BACKUP_DIR}/firehawk-backup-${ts}.tar.gz}"
  tar -C "${stage}" -czf "${archive}" . || rc=$?
  rm -rf "${stage}"
  [[ "${rc}" -eq 0 ]] || die "Failed to create backup tarball."
  chmod 0600 "${archive}"

  if [[ "${encrypt}" -eq 1 ]]; then
    [[ -n "${FIREHAWK_BACKUP_PASSPHRASE:-}" ]] || die "--encrypt requires FIREHAWK_BACKUP_PASSPHRASE in environment."
    [[ -x "${BIN}" ]] || die "${BIN} is required for AES-256-GCM authenticated backup encryption."
    local sealed="${archive}.fhaead"
    if ! FIREHAWK_BACKUP_PASSPHRASE="${FIREHAWK_BACKUP_PASSPHRASE}" "${BIN}" backup-seal --in "${archive}" --out "${sealed}"; then
      rm -f "${archive}" "${sealed}"
      die "AES-256-GCM backup encryption failed; plaintext archive removed."
    fi
    rm -f "${archive}"
    chmod 0600 "${sealed}"
    archive="${sealed}"
  fi

  sha256sum "${archive}" > "${archive}.sha256"
  chmod 0600 "${archive}.sha256"
  log "Backup created: ${archive}"

  if [[ "${retain}" =~ ^[0-9]+$ && "${retain}" -gt 0 ]]; then
    local old
    while IFS= read -r old; do
      rm -f "${old}" "${old}.sha256"
      log "Pruned old backup: ${old}"
    done < <(ls -1t "${BACKUP_DIR}"/firehawk-backup-*.tar.gz* 2>/dev/null | grep -v '\.sha256$' | tail -n +"$((retain + 1))" || true)
  fi
}

cmd_restore() {
  require_root
  local archive="${1:-}"
  [[ -n "${archive}" && -f "${archive}" ]] || die "Usage: firehawk-vpn-cli restore <backup-archive>"

  if [[ -f "${archive}.sha256" ]]; then
    (cd "$(dirname "${archive}")" && sha256sum -c "$(basename "${archive}.sha256")") || die "Backup checksum verification FAILED."
  fi

  local work plain
  work="$(mktemp -d "${BACKUP_DIR}/.restore.XXXXXX")"
  chmod 0700 "${work}"

  plain="${archive}"
  if [[ "${archive}" == *.fhaead ]]; then
    [[ -n "${FIREHAWK_BACKUP_PASSPHRASE:-}" ]] || { rm -rf "${work}"; die "Encrypted backup requires FIREHAWK_BACKUP_PASSPHRASE."; }
    [[ -x "${BIN}" ]] || { rm -rf "${work}"; die "${BIN} is required to open .fhaead backups."; }
    plain="${work}/plain.tar.gz"
    if ! FIREHAWK_BACKUP_PASSPHRASE="${FIREHAWK_BACKUP_PASSPHRASE}" "${BIN}" backup-open --in "${archive}" --out "${plain}"; then
      rm -rf "${work}"; die "Backup authentication/decryption FAILED (wrong passphrase or tampered archive)."
    fi
  elif [[ "${archive}" == *.enc ]]; then
    rm -rf "${work}"
    die "Legacy unauthenticated .enc CBC backups are deprecated for restore; decrypt manually with openssl if migrating."
  fi

  verify_tar_safe "${plain}"
  tar -xzf "${plain}" -C "${work}"
  if [[ -f "${work}/SHA256SUMS" ]]; then
    (cd "${work}" && sha256sum -c SHA256SUMS) || { rm -rf "${work}"; die "Inner backup integrity check FAILED."; }
  fi
  if [[ -f "${work}/firehawk.db" ]] && command -v sqlite3 >/dev/null 2>&1; then
    if [[ "$(sqlite3 "${work}/firehawk.db" 'PRAGMA integrity_check;')" != "ok" ]]; then
      rm -rf "${work}"; die "Backup SQLite integrity_check FAILED; live installation untouched."
    fi
  fi

  log "Stopping ${SERVICE_NAME} before restore..."
  if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
    systemctl stop "${SERVICE_NAME}" || true
  fi

  # Preserve pre-restore snapshot just in case.
  local pre="${BACKUP_DIR}/pre-restore-$(date -u +%Y%m%dT%H%M%SZ)"
  mkdir -p "${pre}"
  chmod 0700 "${pre}"
  [[ -f "${DB_FILE}" ]] && cp -a "${DB_FILE}" "${pre}/firehawk.db" || true
  [[ -d "${CONFIG_DIR}" ]] && cp -a "${CONFIG_DIR}" "${pre}/etc-firehawk-vpn" || true

  if [[ -f "${work}/firehawk.db" ]]; then
    install -d -m 0750 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${DATA_DIR}"
    rm -f "${DB_FILE}-wal" "${DB_FILE}-shm"
    local db_tmp="${DATA_DIR}/.firehawk.db.restore.$$"
    install -m 0600 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${work}/firehawk.db" "${db_tmp}"
    mv -f "${db_tmp}" "${DB_FILE}"
  fi
  if [[ -d "${work}/etc-firehawk-vpn" ]]; then
    install -d -m 0750 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${CONFIG_DIR}"
    cp -a "${work}/etc-firehawk-vpn/." "${CONFIG_DIR}/"
    chown -R root:"${SERVICE_USER}" "${CONFIG_DIR}"
    chmod 0750 "${CONFIG_DIR}"
    [[ -f "${CONFIG_DIR}/node_token_key.json" ]] && chown "${SERVICE_USER}:${SERVICE_USER}" "${CONFIG_DIR}/node_token_key.json" && chmod 0600 "${CONFIG_DIR}/node_token_key.json" || true
    [[ -f "${CONFIG_DIR}/firehawk-vpn.env" ]] && chmod 0640 "${CONFIG_DIR}/firehawk-vpn.env" || true
    if [[ -d "${CONFIG_DIR}/certs" ]]; then
      chmod 0750 "${CONFIG_DIR}/certs"
      find "${CONFIG_DIR}/certs" -type f -name '*key*.pem' -exec chmod 0640 {} +
    fi
  fi

  rm -rf "${work}"
  if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
    systemctl start "${SERVICE_NAME}"
    sleep 1
    cmd_health
  fi
  log "Restore complete (pre-restore copy saved at ${pre})."
}

cmd_update() {
  require_root
  local updater="${APP_DIR}/update.sh"
  [[ -f "${updater}" ]] || die "Updater not found at ${updater}"
  exec bash "${updater}" "$@"
}

cmd_rollback() {
  require_root
  local prev="${APP_DIR}/firehawk-vpn.prev"
  [[ -x "${prev}" ]] || die "No previous binary found at ${prev}."
  log "Rolling back to ${prev}..."
  systemctl stop "${SERVICE_NAME}" || true
  cp -a "${BIN}" "${APP_DIR}/firehawk-vpn.failed" 2>/dev/null || true
  install -m 0755 -o root -g root "${prev}" "${BIN}"
  systemctl start "${SERVICE_NAME}"
  sleep 1
  cmd_health
  log "Rollback complete. Note: database schema was NOT downgraded automatically; restore a pre-update backup if needed."
}

cmd_repair() {
  require_root
  log "Repairing Firehawk VPN directory ownership and permissions..."
  id "${SERVICE_USER}" >/dev/null 2>&1 || useradd --system --no-create-home --shell /usr/sbin/nologin "${SERVICE_USER}"
  install -d -m 0750 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${DATA_DIR}" "${LOG_DIR}" "${RUN_DIR}"
  install -d -m 0750 -o root -g "${SERVICE_USER}" "${CONFIG_DIR}" "${CONFIG_DIR}/certs"
  install -d -m 0755 -o root -g root "${APP_DIR}"
  install -d -m 0750 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${APP_DIR}/bin"
  [[ -f "${BIN}" ]] && chown root:root "${BIN}" && chmod 0755 "${BIN}" || true
  [[ -f "${DB_FILE}" ]] && chown "${SERVICE_USER}:${SERVICE_USER}" "${DB_FILE}" && chmod 0600 "${DB_FILE}" || true
  [[ -f "${ENV_FILE}" ]] && chown root:"${SERVICE_USER}" "${ENV_FILE}" && chmod 0640 "${ENV_FILE}" || true
  [[ -f "${CONFIG_DIR}/node_token_key.json" ]] && chown "${SERVICE_USER}:${SERVICE_USER}" "${CONFIG_DIR}/node_token_key.json" && chmod 0600 "${CONFIG_DIR}/node_token_key.json" || true
  systemctl daemon-reload
  systemctl restart "${SERVICE_NAME}"
  sleep 1
  cmd_health
}

cmd_uninstall() {
  require_root
  local purge=0
  local yes=0
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --purge-data) purge=1; shift ;;
      --yes|-y) yes=1; shift ;;
      *) die "Unknown uninstall option: $1" ;;
    esac
  done
  if [[ "${yes}" -ne 1 ]]; then
    read -r -p "Uninstall Firehawk VPN service? (data kept unless --purge-data) [y/N]: " ans
    [[ "${ans}" =~ ^[Yy]$ ]] || { log "Aborted."; exit 0; }
  fi
  systemctl stop "${SERVICE_NAME}" 2>/dev/null || true
  systemctl disable "${SERVICE_NAME}" 2>/dev/null || true
  rm -f "/etc/systemd/system/${SERVICE_NAME}"
  rm -rf "/etc/systemd/system/${SERVICE_NAME}.d"
  rm -f /etc/logrotate.d/firehawk-vpn
  rm -f /etc/letsencrypt/renewal-hooks/deploy/firehawk-vpn.sh
  rm -f /usr/local/bin/firehawk-vpn-cli
  systemctl daemon-reload
  rm -rf "${APP_DIR}"
  if [[ "${purge}" -eq 1 ]]; then
    rm -rf "${CONFIG_DIR}" "${DATA_DIR}" "${LOG_DIR}" "${RUN_DIR}"
    id "${SERVICE_USER}" >/dev/null 2>&1 && userdel "${SERVICE_USER}" 2>/dev/null || true
    log "Firehawk VPN and all data removed."
  else
    log "Firehawk VPN uninstalled. Data preserved in ${DATA_DIR} and ${CONFIG_DIR}."
  fi
}

cmd_settings() {
  require_root
  printf '%b═══════════════════════════════════════════%b\n' "${CYAN}" "${NC}"
  printf '%b     Firehawk VPN Current Settings%b\n' "${CYAN}" "${NC}"
  printf '%b═══════════════════════════════════════════%b\n' "${CYAN}" "${NC}"
  if [[ -x "${BIN}" ]]; then
    sudo -u "${SERVICE_USER}" bash -c "set -a; [[ -f '${ENV_FILE}' ]] && source '${ENV_FILE}'; set +a; '${BIN}' setting -show" || true
  fi
  if [[ -f "${CONFIG_DIR}/install-result.env" ]]; then
    printf '\n%bSaved install info (%s/install-result.env):%b\n' "${YELLOW}" "${CONFIG_DIR}" "${NC}"
    grep -E '^FIREHAWK_(PORT|WEB_BASE_PATH|ACCESS_URL|SSL)=' "${CONFIG_DIR}/install-result.env" || true
  fi
}

menu() {
  printf '\n%b┌──────────────────────────────────────────────────────────┐%b\n' "${CYAN}" "${NC}"
  printf '%b│  firehawk-vpn-cli control menu usages (subcommands):     │%b\n' "${CYAN}" "${NC}"
  printf '%b│                                                          │%b\n' "${CYAN}" "${NC}"
  printf '%b│  1) status     - Current Status                          │%b\n' "${CYAN}" "${NC}"
  printf '%b│  2) start      - Start                                   │%b\n' "${CYAN}" "${NC}"
  printf '%b│  3) stop       - Stop                                    │%b\n' "${CYAN}" "${NC}"
  printf '%b│  4) restart    - Restart                                 │%b\n' "${CYAN}" "${NC}"
  printf '%b│  5) logs       - Check logs                              │%b\n' "${CYAN}" "${NC}"
  printf '%b│  6) health     - Health Check                            │%b\n' "${CYAN}" "${NC}"
  printf '%b│  7) backup     - Backup database/config                  │%b\n' "${CYAN}" "${NC}"
  printf '%b│  8) version    - Show version                            │%b\n' "${CYAN}" "${NC}"
  printf '%b│  9) update     - Update                                  │%b\n' "${CYAN}" "${NC}"
  printf '%b│ 10) rollback   - Rollback last update                    │%b\n' "${CYAN}" "${NC}"
  printf '%b│ 11) repair     - Repair permissions/unit                 │%b\n' "${CYAN}" "${NC}"
  printf '%b│ 12) uninstall  - Uninstall                               │%b\n' "${CYAN}" "${NC}"
  printf '%b│ 13) settings   - Current Settings                        │%b\n' "${CYAN}" "${NC}"
  printf '%b│  0) exit                                                 │%b\n' "${CYAN}" "${NC}"
  printf '%b└──────────────────────────────────────────────────────────┘%b\n' "${CYAN}" "${NC}"
  read -r -p "Select: " ch
  case "${ch}" in
    1) cmd_status ;;
    2) cmd_start ;;
    3) cmd_stop ;;
    4) cmd_restart ;;
    5) cmd_logs ;;
    6) cmd_health ;;
    7) cmd_backup ;;
    8) cmd_version ;;
    9) cmd_update ;;
    10) cmd_rollback ;;
    11) cmd_repair ;;
    12) cmd_uninstall ;;
    13) cmd_settings ;;
    0) exit 0 ;;
    *) die "Invalid selection." ;;
  esac
}

case "${1:-menu}" in
  status)    cmd_status ;;
  start)     cmd_start ;;
  stop)      cmd_stop ;;
  restart)   cmd_restart ;;
  settings)  cmd_settings ;;
  logs)      shift; cmd_logs "$@" ;;
  health)    cmd_health ;;
  backup)    shift; cmd_backup "$@" ;;
  restore)   shift; cmd_restore "$@" ;;
  update)    shift; cmd_update "$@" ;;
  rollback)  cmd_rollback ;;
  repair)    cmd_repair ;;
  uninstall) shift; cmd_uninstall "$@" ;;
  version)   cmd_version ;;
  menu)      menu ;;
  -h|--help|help)
    echo "Usage: firehawk-vpn-cli {status|start|stop|restart|settings|logs|health|backup|restore|update|rollback|repair|uninstall|version}"
    ;;
  *) die "Unknown command: $1" ;;
esac
