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

# Update a key=value line inside install-result.env if that file exists (preserving mode 0600).
update_install_env() {
  local key="$1" val="$2"
  local f="${CONFIG_DIR}/install-result.env"
  [[ -f "${f}" ]] || return 0
  if grep -q "^${key}=" "${f}"; then
    local tmp
    tmp="$(mktemp "${CONFIG_DIR}/.res.XXXXXX")"
    awk -v k="${key}" -v v="${val}" 'BEGIN{FS=OFS="="} $1==k{print k "=" v; next} {print}' "${f}" > "${tmp}"
    chown root:root "${tmp}"
    chmod 0600 "${tmp}"
    mv -f "${tmp}" "${f}"
  else
    printf '%s=%s\n' "${key}" "${val}" >> "${f}"
    chmod 0600 "${f}"
  fi
}

gen_rand() {
  local len="$1" out=""
  while [[ "${#out}" -lt "${len}" ]]; do
    out+="$(openssl rand -base64 "$((len * 2))" | tr -dc 'A-Za-z0-9')"
  done
  printf '%s' "${out:0:${len}}"
}

detect_public_ipv4() {
  local ip=""
  for u in "https://api.ipify.org" "https://ipv4.icanhazip.com" "https://ifconfig.me/ip"; do
    ip="$(curl -4 -fsS --max-time 5 "${u}" 2>/dev/null | tr -d '[:space:]' || true)"
    if [[ "${ip}" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]]; then
      printf '%s' "${ip}"
      return 0
    fi
  done
  return 1
}

# Safely run a write operation against `firehawk-vpn setting|cert`.
# Stops firehawk-vpn.service briefly to avoid the SQLite maintenance lock,
# then always restarts the service if it was running before.
run_setting_write() {
  require_root
  local subcmd="$1"
  shift
  local was_active=0
  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet "${SERVICE_NAME}"; then
    was_active=1
    log "Stopping ${SERVICE_NAME} briefly to apply settings..."
    systemctl stop "${SERVICE_NAME}"
  fi
  local rc=0
  local escaped=""
  escaped="$(printf '%q ' "$@")"
  sudo -u "${SERVICE_USER}" bash -c "set -a; [[ -f '${ENV_FILE}' ]] && source '${ENV_FILE}'; set +a; '${BIN}' ${subcmd} ${escaped}" || rc=$?
  if [[ "${was_active}" -eq 1 ]]; then
    systemctl reset-failed "${SERVICE_NAME}" 2>/dev/null || true
    systemctl start "${SERVICE_NAME}"
  fi
  return "${rc}"
}

refresh_access_url() {
  local f="${CONFIG_DIR}/install-result.env"
  [[ -f "${f}" ]] || return 0
  local port base host scheme="http"
  port="$(grep -E '^FIREHAWK_PORT=' "${f}" | tail -n1 | cut -d= -f2- || echo 2053)"
  base="$(grep -E '^FIREHAWK_WEB_BASE_PATH=' "${f}" | tail -n1 | cut -d= -f2- || true)"
  if [[ -f "${CONFIG_DIR}/certs/fullchain.pem" && -f "${CONFIG_DIR}/certs/privkey.pem" ]]; then
    scheme="https"
  fi
  local prev_url
  prev_url="$(grep -E '^FIREHAWK_ACCESS_URL=' "${f}" | tail -n1 | cut -d= -f2- || true)"
  host="$(printf '%s' "${prev_url}" | sed -E 's|^https?://([^:/]+).*|\1|' || true)"
  if [[ -z "${host}" || "${host}" == "${prev_url}" ]]; then
    host="$(detect_public_ipv4 || echo '<SERVER-IP>')"
  fi
  base="${base#/}"
  update_install_env "FIREHAWK_ACCESS_URL" "${scheme}://${host}:${port}/${base}"
}

cmd_enable() {
  require_root
  systemctl enable "${SERVICE_NAME}"
  log "Autostart enabled for ${SERVICE_NAME}."
}

cmd_disable() {
  require_root
  systemctl disable "${SERVICE_NAME}"
  log "Autostart disabled for ${SERVICE_NAME}."
}

cmd_settings() {
  require_root
  printf '\n%b═══════════════════════════════════════════%b\n' "${CYAN}" "${NC}"
  printf '%b     Firehawk VPN Current Settings%b\n' "${CYAN}" "${NC}"
  printf '%b═══════════════════════════════════════════%b\n' "${CYAN}" "${NC}"
  if [[ -x "${BIN}" ]]; then
    sudo -u "${SERVICE_USER}" bash -c "set -a; [[ -f '${ENV_FILE}' ]] && source '${ENV_FILE}'; set +a; '${BIN}' setting -show -getListen -getCert" || true
  fi
  if [[ -f "${CONFIG_DIR}/install-result.env" ]]; then
    printf '\n%bSaved install summary (%s/install-result.env):%b\n' "${YELLOW}" "${CONFIG_DIR}" "${NC}"
    grep -E '^FIREHAWK_(USERNAME|PASSWORD|PORT|WEB_BASE_PATH|ACCESS_URL|SSL)=' "${CONFIG_DIR}/install-result.env" || true
    printf '%b(Reflects install / last CLI change; run option 11 to reset.)%b\n' "${YELLOW}" "${NC}"
  fi
}

cmd_url() {
  require_root
  local scheme="http" host port="" base=""
  if [[ -f "${CONFIG_DIR}/certs/fullchain.pem" && -f "${CONFIG_DIR}/certs/privkey.pem" ]]; then
    scheme="https"
  fi
  local show_out
  show_out="$(sudo -u "${SERVICE_USER}" bash -c "set -a; [[ -f '${ENV_FILE}' ]] && source '${ENV_FILE}'; set +a; '${BIN}' setting -show" 2>/dev/null || true)"
  port="$(printf '%s\n' "${show_out}" | awk '/^port:/{print $2}' | tail -n1 || true)"
  base="$(printf '%s\n' "${show_out}" | awk '/^webBasePath:/{print $2}' | tail -n1 || true)"
  [[ -n "${port}" ]] || port="$(read_panel_port)"
  host="$(detect_public_ipv4 || echo '<SERVER-IP>')"
  base="${base#/}"
  printf '\n%bAccess URL:%b %b%s://%s:%s/%s%b\n' "${CYAN}" "${NC}" "${GREEN}" "${scheme}" "${host}" "${port}" "${base}" "${NC}"
  if [[ -f "${CONFIG_DIR}/install-result.env" ]]; then
    local saved_u
    saved_u="$(grep -E '^FIREHAWK_USERNAME=' "${CONFIG_DIR}/install-result.env" | tail -n1 | cut -d= -f2- || true)"
    [[ -n "${saved_u}" ]] && printf '%bUsername:%b   %s\n' "${CYAN}" "${NC}" "${saved_u}"
    printf '%bFull saved credentials file:%b %s/install-result.env\n' "${YELLOW}" "${NC}" "${CONFIG_DIR}"
  fi
}

cmd_reset_credentials() {
  require_root
  local new_user="${1:-}" new_pass="${2:-}"
  if [[ -z "${new_user}" && -z "${new_pass}" ]]; then
    local confirm=""
    read -r -p "Are you sure you want to reset admin username and password? [y/N]: " confirm || true
    [[ "${confirm}" =~ ^[Yy]$ ]] || { warn "Canceled."; return 0; }
    read -r -p "New username (leave empty for random): " new_user || true
    read -r -s -p "New password (leave empty for random): " new_pass || true
    echo ""
    [[ -n "${new_user}" ]] || new_user="$(gen_rand 10)"
    [[ -n "${new_pass}" ]] || new_pass="$(gen_rand 12)"
  fi
  if run_setting_write setting -username "${new_user}" -password "${new_pass}"; then
    update_install_env "FIREHAWK_USERNAME" "${new_user}"
    update_install_env "FIREHAWK_PASSWORD" "${new_pass}"
    printf '%b✓ Username and password updated successfully%b\n' "${GREEN}" "${NC}"
    printf '  Username: %b%s%b\n' "${GREEN}" "${new_user}" "${NC}"
    printf '  Password: %b%s%b\n' "${GREEN}" "${new_pass}" "${NC}"
    printf '%b⚠ Save these credentials securely!%b\n' "${YELLOW}" "${NC}"
  else
    warn "Failed to update credentials."
    return 1
  fi
}

cmd_port() {
  require_root
  local new_port="${1:-}"
  if [[ -z "${new_port}" ]]; then
    read -r -p "Enter new panel port (1-65535): " new_port || true
  fi
  if [[ ! "${new_port}" =~ ^[0-9]+$ || "${new_port}" -lt 1 || "${new_port}" -gt 65535 ]]; then
    warn "Invalid port '${new_port}'. Must be 1-65535."
    return 1
  fi
  if run_setting_write setting -port "${new_port}"; then
    update_install_env "FIREHAWK_PORT" "${new_port}"
    refresh_access_url
    printf '%b✓ Panel port changed to %s%b\n' "${GREEN}" "${new_port}" "${NC}"
    printf '%bNote: Remember to allow port %s/tcp in your firewall if enabled.%b\n' "${YELLOW}" "${new_port}" "${NC}"
  else
    warn "Failed to update port."
    return 1
  fi
}

cmd_basepath() {
  require_root
  local mode="${1:-}"
  if [[ "${mode}" == "reset" ]]; then
    if run_setting_write setting -webBasePath "/"; then
      update_install_env "FIREHAWK_WEB_BASE_PATH" ""
      refresh_access_url
      printf '%b✓ Web base path reset to /%b\n' "${GREEN}" "${NC}"
    fi
    return 0
  fi
  local new_path="${mode}"
  if [[ -z "${new_path}" ]]; then
    read -r -p "Enter new WebBasePath (leave empty for random): " new_path || true
    [[ -n "${new_path}" ]] || new_path="$(gen_rand 18)"
  fi
  new_path="${new_path#/}"
  new_path="${new_path%/}"
  if [[ -z "${new_path}" ]]; then
    new_path="/"
  fi
  if run_setting_write setting -webBasePath "${new_path}"; then
    [[ "${new_path}" == "/" ]] && new_path=""
    update_install_env "FIREHAWK_WEB_BASE_PATH" "${new_path}"
    refresh_access_url
    printf '%b✓ WebBasePath updated to /%s%b\n' "${GREEN}" "${new_path}" "${NC}"
    cmd_url
  else
    warn "Failed to update WebBasePath."
    return 1
  fi
}

cmd_reset_2fa() {
  require_root
  local confirm=""
  read -r -p "Disable / reset two-factor authentication (2FA)? [y/N]: " confirm || true
  [[ "${confirm}" =~ ^[Yy]$ ]] || { warn "Canceled."; return 0; }
  run_setting_write setting -resetTwoFactor
}

cmd_listen() {
  require_root
  local ip="${1:-}"
  if [[ -z "${ip}" ]]; then
    read -r -p "Enter listen IP (e.g. 0.0.0.0 for all, 127.0.0.1 for local-only): " ip || true
  fi
  [[ -n "${ip}" ]] || { warn "Listen IP cannot be empty."; return 1; }
  run_setting_write setting -listenIP "${ip}"
}

cmd_reset_settings() {
  require_root
  local confirm=""
  read -r -p "Reset ALL panel settings to defaults? (clients/inbounds stay intact) [y/N]: " confirm || true
  [[ "${confirm}" =~ ^[Yy]$ ]] || { warn "Canceled."; return 0; }
  run_setting_write setting -reset
  refresh_access_url
}

cli_install_acme_sh() {
  if ! command -v socat >/dev/null 2>&1 || ! command -v crontab >/dev/null 2>&1; then
    if command -v apt-get >/dev/null 2>&1; then
      DEBIAN_FRONTEND=noninteractive apt-get install -y -qq socat cron >/dev/null 2>&1 || true
    elif command -v dnf >/dev/null 2>&1; then
      dnf install -y -q socat cronie >/dev/null 2>&1 || true
    fi
  fi
  if [[ ! -x /root/.acme.sh/acme.sh ]]; then
    log "Installing acme.sh..."
    curl -fsSL https://get.acme.sh | sh -s email="${1:-noreply@firehawk.invalid}" >/dev/null
    log "acme.sh installed successfully."
  fi
}

cmd_ssl() {
  require_root
  local cert_dir="${CONFIG_DIR}/certs"
  local cert_file="${cert_dir}/fullchain.pem"
  local key_file="${cert_dir}/privkey.pem"
  local reload_cmd="chown root:${SERVICE_USER} ${cert_file} ${key_file} && chmod 0644 ${cert_file} && chmod 0640 ${key_file} && systemctl restart ${SERVICE_NAME} || true"
  install -d -m 0750 -o root -g "${SERVICE_USER}" "${cert_dir}"

  printf '\n%b═══════════════════════════════════════════%b\n' "${CYAN}" "${NC}"
  printf '%b     SSL Certificate Management%b\n' "${CYAN}" "${NC}"
  printf '%b═══════════════════════════════════════════%b\n' "${CYAN}" "${NC}"
  printf "1. Let's Encrypt for Domain (90-day validity, auto-renews)\n"
  printf "2. Let's Encrypt for IP Address (6-day validity, auto-renews)\n"
  printf '3. Custom SSL Certificate (paths to existing files)\n'
  printf '4. Clear / disable SSL certificate (plain HTTP)\n'
  printf '0. Cancel\n'
  local ch=""
  read -r -p "Select option: " ch || true
  case "${ch}" in
    1)
      local domain="" email="" acme_port="80"
      read -r -p "Domain name (e.g. panel.example.com): " domain || true
      [[ -n "${domain}" && "${domain}" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ && "${domain}" != *".."* ]] || { warn "Invalid domain."; return 1; }
      read -r -p "Email (optional): " email || true
      read -r -p "ACME HTTP-01 listener port (default 80): " acme_port || true
      [[ -n "${acme_port}" ]] || acme_port="80"
      cli_install_acme_sh "${email:-noreply@firehawk.invalid}"
      /root/.acme.sh/acme.sh --set-default-ca --server letsencrypt >/dev/null
      local rc=0
      /root/.acme.sh/acme.sh --issue -d "${domain}" --standalone --httpport "${acme_port}" --keylength ec-384 || rc=$?
      if [[ "${rc}" -eq 0 || "${rc}" -eq 2 ]]; then
        /root/.acme.sh/acme.sh --install-cert -d "${domain}" --ecc --key-file "${key_file}" --fullchain-file "${cert_file}" --reloadcmd "${reload_cmd}"
        chown "root:${SERVICE_USER}" "${cert_file}" "${key_file}"
        chmod 0644 "${cert_file}"
        chmod 0640 "${key_file}"
        run_setting_write setting -webCert "${cert_file}" -webCertKey "${key_file}"
        update_install_env "FIREHAWK_SSL" "Let's Encrypt Domain"
        refresh_access_url
        log "✓ Domain SSL certificate configured for ${domain}."
      else
        warn "Certificate issuance failed (check that port ${acme_port} is free and DNS points to this server)."
        return 1
      fi
      ;;
    2)
      local pub_ip="" confirm="" acme_port="80"
      pub_ip="$(detect_public_ipv4 || true)"
      if [[ -n "${pub_ip}" ]]; then
        read -r -p "Is ${pub_ip} the correct public IPv4? [Default y]: " confirm || true
        [[ "${confirm}" =~ ^[Nn]$ ]] && read -r -p "Enter public IPv4: " pub_ip || true
      else
        read -r -p "Enter public IPv4: " pub_ip || true
      fi
      [[ "${pub_ip}" =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] || { warn "Invalid IPv4."; return 1; }
      read -r -p "ACME HTTP-01 listener port (default 80): " acme_port || true
      [[ -n "${acme_port}" ]] || acme_port="80"
      cli_install_acme_sh "noreply@firehawk.invalid"
      /root/.acme.sh/acme.sh --set-default-ca --server letsencrypt >/dev/null
      local rc=0
      /root/.acme.sh/acme.sh --issue -d "${pub_ip}" --standalone --httpport "${acme_port}" --certificate-profile shortlived --days 6 --keylength ec-384 || rc=$?
      if [[ "${rc}" -eq 0 || "${rc}" -eq 2 ]]; then
        /root/.acme.sh/acme.sh --install-cert -d "${pub_ip}" --ecc --key-file "${key_file}" --fullchain-file "${cert_file}" --reloadcmd "${reload_cmd}"
        chown "root:${SERVICE_USER}" "${cert_file}" "${key_file}"
        chmod 0644 "${cert_file}"
        chmod 0640 "${key_file}"
        run_setting_write setting -webCert "${cert_file}" -webCertKey "${key_file}"
        update_install_env "FIREHAWK_SSL" "Let's Encrypt IP"
        refresh_access_url
        log "✓ IP SSL certificate configured for ${pub_ip}."
      else
        warn "IP certificate issuance failed (check that port ${acme_port} is free and reachable)."
        return 1
      fi
      ;;
    3)
      local src_c="" src_k=""
      read -r -p "Path to fullchain certificate file: " src_c || true
      read -r -p "Path to private key file: " src_k || true
      [[ -f "${src_c}" && -f "${src_k}" ]] || { warn "Certificate or key file not found."; return 1; }
      install -m 0644 -o root -g "${SERVICE_USER}" "${src_c}" "${cert_file}"
      install -m 0640 -o root -g "${SERVICE_USER}" "${src_k}" "${key_file}"
      run_setting_write setting -webCert "${cert_file}" -webCertKey "${key_file}"
      update_install_env "FIREHAWK_SSL" "Custom SSL"
      refresh_access_url
      log "✓ Custom SSL certificate configured."
      ;;
    4)
      cmd_ssl_clear
      ;;
    0) return 0 ;;
    *) warn "Invalid selection." ;;
  esac
}

cmd_ssl_clear() {
  require_root
  local confirm=""
  read -r -p "Clear SSL certificate paths and switch to plain HTTP? [y/N]: " confirm || true
  [[ "${confirm}" =~ ^[Yy]$ ]] || { warn "Canceled."; return 0; }
  run_setting_write cert -reset
  rm -f "${CONFIG_DIR}/certs/fullchain.pem" "${CONFIG_DIR}/certs/privkey.pem"
  update_install_env "FIREHAWK_SSL" "Disabled (HTTP only)"
  refresh_access_url
  log "SSL cleared; panel is now on plain HTTP."
}

cmd_telegram() {
  require_root
  local token="" chatid="" runtime=""
  read -r -p "Telegram Bot Token: " token || true
  read -r -p "Telegram Chat ID: " chatid || true
  read -r -p "Notification cron schedule (e.g. @daily, optional): " runtime || true
  [[ -n "${token}" || -n "${chatid}" || -n "${runtime}" ]] || { warn "No values provided."; return 0; }
  local -a args=()
  [[ -n "${token}" ]] && args+=(-tgbottoken "${token}")
  [[ -n "${chatid}" ]] && args+=(-tgbotchatid "${chatid}")
  [[ -n "${runtime}" ]] && args+=(-tgbotRuntime "${runtime}")
  args+=(-enabletgbot)
  run_setting_write setting "${args[@]}"
  log "✓ Telegram bot settings updated."
}

cmd_api_token() {
  require_root
  sudo -u "${SERVICE_USER}" bash -c "set -a; [[ -f '${ENV_FILE}' ]] && source '${ENV_FILE}'; set +a; '${BIN}' setting -getApiToken"
}

menu() {
  while true; do
    printf '\n%b╔══════════════════════════════════════════════════════════╗%b\n' "${CYAN}" "${NC}"
    printf '%b║              Firehawk VPN Management Menu                ║%b\n' "${CYAN}" "${NC}"
    printf '%b╠══════════════════════════════════════════════════════════╣%b\n' "${CYAN}" "${NC}"
    printf '%b║   1. Start Panel             11. Reset Username/Password ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   2. Stop Panel              12. Change Panel Port       ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   3. Restart Panel           13. Change Web Base Path    ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   4. Panel Status            14. Reset Web Base Path     ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   5. View Current Settings   15. Reset 2FA               ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   6. Health Check            16. Change Listen IP        ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   7. View Logs               17. SSL Certificate Setup   ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   8. Enable Autostart        18. Clear SSL Certificate   ║%b\n' "${CYAN}" "${NC}"
    printf '%b║   9. Disable Autostart       19. Reset All Settings      ║%b\n' "${CYAN}" "${NC}"
    printf '%b║  10. Show Access URL         20. Backup Database/Config  ║%b\n' "${CYAN}" "${NC}"
    printf '%b╠══════════════════════════════════════════════════════════╣%b\n' "${CYAN}" "${NC}"
    printf '%b║  21. Update Panel            24. Repair Permissions/Unit ║%b\n' "${CYAN}" "${NC}"
    printf '%b║  22. Rollback Update         25. Show Version            ║%b\n' "${CYAN}" "${NC}"
    printf '%b║  23. Telegram Bot Config     26. Uninstall Panel         ║%b\n' "${CYAN}" "${NC}"
    printf '%b║  27. Generate API Token       0. Exit                    ║%b\n' "${CYAN}" "${NC}"
    printf '%b╚══════════════════════════════════════════════════════════╝%b\n' "${CYAN}" "${NC}"
    local ch=""
    read -r -p "Please enter your selection [0-27]: " ch || exit 0
    case "${ch}" in
      1)  cmd_start || true ;;
      2)  cmd_stop || true ;;
      3)  cmd_restart || true ;;
      4)  cmd_status || true ;;
      5)  cmd_settings || true ;;
      6)  cmd_health || true ;;
      7)  cmd_logs 100 || true ;;
      8)  cmd_enable || true ;;
      9)  cmd_disable || true ;;
      10) cmd_url || true ;;
      11) cmd_reset_credentials || true ;;
      12) cmd_port || true ;;
      13) cmd_basepath || true ;;
      14) cmd_basepath reset || true ;;
      15) cmd_reset_2fa || true ;;
      16) cmd_listen || true ;;
      17) cmd_ssl || true ;;
      18) cmd_ssl_clear || true ;;
      19) cmd_reset_settings || true ;;
      20) cmd_backup || true ;;
      21) cmd_update || true ;;
      22) cmd_rollback || true ;;
      23) cmd_telegram || true ;;
      24) cmd_repair || true ;;
      25) cmd_version || true ;;
      26) cmd_uninstall || true ;;
      27) cmd_api_token || true ;;
      0)  exit 0 ;;
      *)  warn "Invalid selection. Enter a number from 0 to 27." ;;
    esac
    read -r -p "Press Enter to return to menu..." _ || exit 0
  done
}

cmd_enable_helpers() {
  require_root
  log "Installing optional helper dependencies (python3, sshpass)..."
  if command -v apt-get >/dev/null 2>&1; then
    DEBIAN_FRONTEND=noninteractive apt-get update -qq >/dev/null 2>&1 || true
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq python3 sshpass >/dev/null 2>&1 || true
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y -q python3 sshpass >/dev/null 2>&1 || true
  fi
  for h in firehawk-net-helper firehawk-tun-helper; do
    if [[ -f "${APP_DIR}/deploy/systemd/${h}.service" && -f "${APP_DIR}/deploy/${h}.py" ]]; then
      chmod 0755 "${APP_DIR}/deploy/${h}.py"
      install -m 0644 -o root -g root "${APP_DIR}/deploy/systemd/${h}.service" "/etc/systemd/system/${h}.service"
    else
      warn "Helper files missing for ${h} under ${APP_DIR}/deploy/. Upgrade to the latest release first."
    fi
  done
  systemctl daemon-reload
  for h in firehawk-net-helper firehawk-tun-helper; do
    if [[ -f "/etc/systemd/system/${h}.service" ]]; then
      systemctl enable --now "${h}.service"
      log "Enabled ${h}.service"
    fi
  done
  log "✓ In-panel SSL & Over-Tun auto-deploy helpers are now active."
}

case "${1:-menu}" in
  enable-helpers)    cmd_enable_helpers ;;
  status)            cmd_status ;;
  start)             cmd_start ;;
  stop)              cmd_stop ;;
  restart)           cmd_restart ;;
  enable)            cmd_enable ;;
  disable)           cmd_disable ;;
  settings)          cmd_settings ;;
  url)               cmd_url ;;
  reset-credentials|creds) shift; cmd_reset_credentials "$@" ;;
  port)              shift; cmd_port "$@" ;;
  basepath)          shift; cmd_basepath "$@" ;;
  reset-2fa)         cmd_reset_2fa ;;
  listen)            shift; cmd_listen "$@" ;;
  ssl)               cmd_ssl ;;
  ssl-clear)         cmd_ssl_clear ;;
  reset-settings)    cmd_reset_settings ;;
  telegram)          cmd_telegram ;;
  api-token)         cmd_api_token ;;
  logs)              shift; cmd_logs "$@" ;;
  health)            cmd_health ;;
  backup)            shift; cmd_backup "$@" ;;
  restore)           shift; cmd_restore "$@" ;;
  update)            shift; cmd_update "$@" ;;
  rollback)          cmd_rollback ;;
  repair)            cmd_repair ;;
  uninstall)         shift; cmd_uninstall "$@" ;;
  version)           cmd_version ;;
  menu)              menu ;;
  -h|--help|help)
    echo "Usage: firehawk-vpn-cli {status|start|stop|restart|enable|disable|enable-helpers|settings|url|reset-credentials|port|basepath|reset-2fa|listen|ssl|ssl-clear|reset-settings|telegram|api-token|logs|health|backup|restore|update|rollback|repair|uninstall|version}"
    ;;
  *) die "Unknown command: $1" ;;
esac
