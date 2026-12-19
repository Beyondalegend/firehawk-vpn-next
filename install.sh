#!/usr/bin/env bash
# Firehawk VPN Next — Native Linux Installer
#
# Installs Firehawk VPN into its independent non-root namespace:
#   /opt/firehawk-vpn       (application binaries; main binary root:root 0755)
#   /etc/firehawk-vpn       (config, env, node_token_key.json, certs/)
#   /var/lib/firehawk-vpn   (firehawk.db, backups/)
#   /var/log/firehawk-vpn   (logs + logrotate)
#   /run/firehawk-vpn       (runtime state)
#   firehawk:firehawk       (dedicated system account; NO CAP_DAC_OVERRIDE)
#
# Usage:
#   curl -fsSL https://YOUR-DOMAIN/install.sh | sudo bash
#   sudo bash install.sh --local-archive /path/to/firehawk-vpn-linux-amd64.tar.gz --non-interactive
#
# Never references /usr/local/x-ui, /etc/x-ui, x-ui.service, or XUI_* variables.

set -euo pipefail

APP_DIR="/opt/firehawk-vpn"
CONFIG_DIR="/etc/firehawk-vpn"
CERT_DIR="${CONFIG_DIR}/certs"
DATA_DIR="/var/lib/firehawk-vpn"
LOG_DIR="/var/log/firehawk-vpn"
RUN_DIR="/run/firehawk-vpn"
BACKUP_DIR="${DATA_DIR}/backups"
ENV_FILE="${CONFIG_DIR}/firehawk-vpn.env"
KEYRING_FILE="${CONFIG_DIR}/node_token_key.json"
SERVICE_NAME="firehawk-vpn.service"
SERVICE_PATH="/etc/systemd/system/${SERVICE_NAME}"
SERVICE_USER="firehawk"
CLI_PATH="/usr/local/bin/firehawk-vpn-cli"

RELEASE_REPO="${FIREHAWK_RELEASE_REPO:-Beyondalegend/firehawk-vpn-next}"
RELEASE_BASE_URL="${FIREHAWK_RELEASE_BASE_URL:-}"
VERSION="${FIREHAWK_VERSION:-latest}"
LOCAL_ARCHIVE=""
MINISIGN_PUBKEY="${FIREHAWK_MINISIGN_PUBKEY:-RWTsEYJn8SHvkfM+f77yZFZeEpf4KCj0qMQu5NngOrbw0TwC6N1a3o8p}"
ALLOW_UNSIGNED_DEV="${FIREHAWK_ALLOW_UNSIGNED_DEV:-0}"
NONINTERACTIVE="${FIREHAWK_NONINTERACTIVE:-0}"
DOMAIN="${FIREHAWK_DOMAIN:-}"
ACME_EMAIL="${FIREHAWK_ACME_EMAIL:-}"
WITH_NGINX=0
HTTP_ONLY=0
CONFIGURE_FIREWALL=0
PANEL_PORT="${FIREHAWK_PORT:-2053}"
WEB_BASE_PATH="${FIREHAWK_BASE_PATH:-}"
ADMIN_USER="${FIREHAWK_ADMIN_USER:-}"
ADMIN_PASS="${FIREHAWK_ADMIN_PASSWORD:-}"
PINNED_XRAY_VERSION="v26.11.9"

log()  { printf '[firehawk-install] %s\n' "$*"; }
warn() { printf '[firehawk-install] WARN: %s\n' "$*" >&2; }
die()  { printf '[firehawk-install] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Firehawk VPN Next Installer
Options:
  --version <tag>          Release tag to install (default: latest)
  --release-base-url <url> Override base URL holding firehawk-vpn-linux-<arch>.tar.gz + .sha256
  --local-archive <path>   Install from a local release tarball (verifies sibling .sha256/.minisig if present)
  --minisign-pubkey <key>  Trusted minisign public key string or file path (REQUIRED for remote installs)
  --allow-unsigned-dev     Allow unsigned remote install (DEV/STAGING ONLY; unsafe for production)
  --port <port>            Panel listen port (default: 2053)
  --base-path <path>       Panel base path (default: random or existing)
  --username <user>        Initial admin username (only applied if DB has no chosen user yet)
  --password <pass>        Initial admin password (only applied if DB has no chosen user yet)
  --domain <domain>        Domain name for Nginx + Let's Encrypt TLS
  --email <email>          Email for Let's Encrypt certificate registration
  --with-nginx             Install and configure Nginx reverse proxy
  --http-only              Explicitly allow HTTP-only operation (no TLS; warns clearly)
  --configure-firewall     Safely open panel/HTTP/HTTPS ports in detected UFW/firewalld
  --non-interactive        Disable prompts
  -h, --help               Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --version) VERSION="$2"; shift 2 ;;
    --release-base-url) RELEASE_BASE_URL="$2"; shift 2 ;;
    --local-archive) LOCAL_ARCHIVE="$2"; shift 2 ;;
    --minisign-pubkey) MINISIGN_PUBKEY="$2"; shift 2 ;;
    --allow-unsigned-dev) ALLOW_UNSIGNED_DEV=1; shift ;;
    --port) PANEL_PORT="$2"; shift 2 ;;
    --base-path) WEB_BASE_PATH="$2"; shift 2 ;;
    --username) ADMIN_USER="$2"; shift 2 ;;
    --password) ADMIN_PASS="$2"; shift 2 ;;
    --domain) DOMAIN="$2"; shift 2 ;;
    --email) ACME_EMAIL="$2"; shift 2 ;;
    --with-nginx) WITH_NGINX=1; shift ;;
    --http-only) HTTP_ONLY=1; shift ;;
    --configure-firewall) CONFIGURE_FIREWALL=1; shift ;;
    --non-interactive) NONINTERACTIVE=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "Unknown option: $1 (see --help)" ;;
  esac
done

[[ -t 0 ]] || NONINTERACTIVE=1
[[ "${EUID}" -eq 0 ]] || die "Run as root (e.g. sudo bash install.sh)."
[[ "${PANEL_PORT}" =~ ^[0-9]+$ && "${PANEL_PORT}" -ge 1 && "${PANEL_PORT}" -le 65535 ]] || die "Invalid port: ${PANEL_PORT}"

detect_arch() {
  local m
  m="$(uname -m)"
  case "${m}" in
    x86_64|amd64) echo "amd64" ;;
    aarch64|arm64) echo "arm64" ;;
    *) die "Unsupported CPU architecture: ${m} (supported: amd64, arm64)" ;;
  esac
}

detect_os() {
  [[ -f /etc/os-release ]] || die "Missing /etc/os-release; unsupported OS."
  # Source in a subshell so /etc/os-release keys like VERSION= never clobber script globals.
  local os_info
  os_info="$(
    # shellcheck disable=SC1091
    source /etc/os-release
    printf '%s\n%s\n%s\n' "${ID:-unknown}" "${ID_LIKE:-}" "${VERSION_ID:-unknown}"
  )"
  OS_ID="$(sed -n '1p' <<< "${os_info}")"
  OS_LIKE="$(sed -n '2p' <<< "${os_info}")"
  OS_VER="$(sed -n '3p' <<< "${os_info}")"
  case "${OS_ID}" in
    ubuntu|debian|armbian|raspbian) PKG_MGR="apt" ;;
    centos|rhel|almalinux|rocky|fedora|ol|amzn) PKG_MGR="dnf" ;;
    *)
      if [[ "${OS_LIKE}" == *debian* ]]; then
        PKG_MGR="apt"
      elif [[ "${OS_LIKE}" == *rhel* || "${OS_LIKE}" == *fedora* ]]; then
        PKG_MGR="dnf"
      else
        die "Unsupported Linux distribution: ${OS_ID} ${OS_VER}"
      fi
      ;;
  esac
  log "Detected OS: ${OS_ID} ${OS_VER} (${PKG_MGR}), arch: ${ARCH}"
}

check_resources() {
  local avail_kb mem_kb
  avail_kb="$(df -Pk /opt /var 2>/dev/null | awk 'NR>1{print $4}' | sort -n | head -n1 || echo 0)"
  if [[ "${avail_kb}" -lt 524288 ]]; then
    die "Insufficient disk space (${avail_kb} KiB free); need at least 512 MiB."
  fi
  mem_kb="$(awk '/MemTotal:/{print $2}' /proc/meminfo 2>/dev/null || echo 0)"
  if [[ "${mem_kb}" -gt 0 && "${mem_kb}" -lt 262144 ]]; then
    warn "Low memory detected (${mem_kb} KiB). Recommended >= 512 MiB."
  fi
}

install_packages() {
  local pkgs=(curl tar gzip unzip ca-certificates jq sqlite3 logrotate openssl)
  if [[ "${WITH_NGINX}" -eq 1 ]]; then
    pkgs+=(nginx)
    if [[ -n "${DOMAIN}" && "${HTTP_ONLY}" -eq 0 ]]; then
      pkgs+=(certbot python3-certbot-nginx)
    fi
  fi
  if [[ "${PKG_MGR}" == "apt" ]]; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    apt-get install -y -qq "${pkgs[@]}"
  else
    dnf install -y -q "${pkgs[@]}"
  fi
}

systemd_major_version() {
  if command -v systemctl >/dev/null 2>&1; then
    systemctl --version 2>/dev/null | awk 'NR==1{print $2}' | tr -cd '0-9' || echo 0
  else
    echo 0
  fi
}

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

ensure_minisign() {
  command -v minisign >/dev/null 2>&1 && return 0
  if [[ "${PKG_MGR}" == "apt" ]]; then
    apt-get install -y -qq minisign >/dev/null 2>&1 && command -v minisign >/dev/null 2>&1 && return 0
  elif [[ "${PKG_MGR}" == "dnf" ]]; then
    dnf install -y -q minisign >/dev/null 2>&1 && command -v minisign >/dev/null 2>&1 && return 0
  fi
  # Fallback for Ubuntu 22.04 and older distros without a minisign package.
  local ms_ver="0.12"
  local ms_sha256="9a599b48ba6eb7b1e80f12f36b94ceca7c00b7a5173c95c3efc88d9822957e73"
  local ms_arch="x86_64"
  [[ "${ARCH}" == "arm64" ]] && ms_arch="aarch64"
  local ms_tmp
  ms_tmp="$(mktemp -d)"
  log "Installing pinned minisign ${ms_ver} (${ms_arch})..."
  curl -fsSL --retry 3 --retry-delay 2 -o "${ms_tmp}/minisign.tar.gz" \
    "https://github.com/jedisct1/minisign/releases/download/${ms_ver}/minisign-${ms_ver}-linux.tar.gz"
  local ms_actual
  ms_actual="$(sha256sum "${ms_tmp}/minisign.tar.gz" | awk '{print $1}')"
  if [[ "${ms_actual}" != "${ms_sha256}" ]]; then
    rm -rf "${ms_tmp}"
    die "minisign SHA-256 mismatch (expected=${ms_sha256}, actual=${ms_actual})"
  fi
  tar -xzf "${ms_tmp}/minisign.tar.gz" -C "${ms_tmp}" "minisign-linux/${ms_arch}/minisign"
  install -m 0755 -o root -g root "${ms_tmp}/minisign-linux/${ms_arch}/minisign" /usr/local/bin/minisign
  rm -rf "${ms_tmp}"
}

verify_signature_and_checksum() {
  local archive="$1" sha_file="$2" sig_file="$3"
  if [[ -f "${sha_file}" ]]; then
    local expected actual
    expected="$(awk '{print $1}' "${sha_file}" | head -n1 | tr -d '[:space:]')"
    actual="$(sha256sum "${archive}" | awk '{print $1}')"
    [[ -n "${expected}" && "${expected}" == "${actual}" ]] || die "SHA-256 mismatch for ${archive} (expected=${expected}, actual=${actual})"
    log "SHA-256 verified: ${actual}"
  elif [[ -z "${LOCAL_ARCHIVE}" ]]; then
    die "Missing SHA-256 checksum file for remote release; refusing unverified install."
  else
    warn "No sibling .sha256 file found for local archive ${archive}."
  fi

  if [[ -n "${MINISIGN_PUBKEY}" ]]; then
    ensure_minisign
    command -v minisign >/dev/null 2>&1 || die "minisign is required when --minisign-pubkey is configured."
    [[ -f "${sig_file}" ]] || die "Signature file ${sig_file} is required when --minisign-pubkey is configured."
    if [[ -f "${MINISIGN_PUBKEY}" ]]; then
      minisign -Vm "${archive}" -p "${MINISIGN_PUBKEY}" -x "${sig_file}" || die "Release signature verification FAILED."
    else
      minisign -Vm "${archive}" -P "${MINISIGN_PUBKEY}" -x "${sig_file}" || die "Release signature verification FAILED."
    fi
    log "Cryptographic release signature verified."
  elif [[ -z "${LOCAL_ARCHIVE}" && "${ALLOW_UNSIGNED_DEV}" -ne 1 ]]; then
    die "Refusing remote install without cryptographic signature verification. Provide --minisign-pubkey <key> (or --allow-unsigned-dev for non-production testing only)."
  elif [[ -z "${LOCAL_ARCHIVE}" ]]; then
    warn "UNSIGNED remote install permitted via --allow-unsigned-dev. Do NOT use this in production."
  fi
}

resolve_download_url() {
  local archive_name="firehawk-vpn-linux-${ARCH}.tar.gz"
  if [[ -n "${RELEASE_BASE_URL}" ]]; then
    printf '%s/%s' "${RELEASE_BASE_URL%/}" "${archive_name}"
    return
  fi
  if [[ "${VERSION}" == "latest" ]]; then
    printf 'https://github.com/%s/releases/latest/download/%s' "${RELEASE_REPO}" "${archive_name}"
  else
    printf 'https://github.com/%s/releases/download/%s/%s' "${RELEASE_REPO}" "${VERSION}" "${archive_name}"
  fi
}

ensure_user_and_dirs() {
  if ! id "${SERVICE_USER}" >/dev/null 2>&1; then
    useradd --system --no-create-home --shell /usr/sbin/nologin --home-dir "${DATA_DIR}" "${SERVICE_USER}"
    log "Created dedicated system account: ${SERVICE_USER}"
  fi
  install -d -m 0755 -o root -g root "${APP_DIR}"
  install -d -m 0750 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${APP_DIR}/bin" "${DATA_DIR}" "${BACKUP_DIR}" "${LOG_DIR}" "${RUN_DIR}"
  install -d -m 0750 -o root -g "${SERVICE_USER}" "${CONFIG_DIR}" "${CERT_DIR}"
}

ensure_keyring_and_env() {
  if [[ ! -f "${KEYRING_FILE}" ]]; then
    local key_b64 key_id tmp_k
    key_b64="$(openssl rand -base64 32)"
    key_id="fh-$(date -u +%Y%m%d%H%M%S)"
    tmp_k="$(mktemp "${CONFIG_DIR}/.keyring.XXXXXX")"
    cat > "${tmp_k}" <<EOF
{"active":"${key_id}","keys":{"${key_id}":"${key_b64}"}}
EOF
    chown "${SERVICE_USER}:${SERVICE_USER}" "${tmp_k}"
    chmod 0600 "${tmp_k}"
    mv -f "${tmp_k}" "${KEYRING_FILE}"
    log "Generated node-token keyring at ${KEYRING_FILE} (mode 0600 ${SERVICE_USER}:${SERVICE_USER})."
  else
    chown "${SERVICE_USER}:${SERVICE_USER}" "${KEYRING_FILE}"
    chmod 0600 "${KEYRING_FILE}"
  fi

  if [[ ! -f "${ENV_FILE}" ]]; then
    cat > "${ENV_FILE}" <<EOF
# Firehawk VPN Next runtime environment (loaded by firehawk-vpn.service)
FIREHAWK_APP_FOLDER=${APP_DIR}
FIREHAWK_CONFIG_FOLDER=${CONFIG_DIR}
FIREHAWK_DB_FOLDER=${DATA_DIR}
FIREHAWK_LOG_FOLDER=${LOG_DIR}
FIREHAWK_RUNTIME_FOLDER=${RUN_DIR}
FIREHAWK_BIN_FOLDER=${APP_DIR}/bin
FIREHAWK_NODE_TOKEN_KEY_FILE=${KEYRING_FILE}
NODE_TOKEN_ENCRYPTION=required
FIREHAWK_LOG_LEVEL=info
EOF
    chown root:"${SERVICE_USER}" "${ENV_FILE}"
    chmod 0640 "${ENV_FILE}"
    log "Wrote ${ENV_FILE} (mode 0640 root:${SERVICE_USER})."
  else
    log "Preserving existing ${ENV_FILE}."
  fi
}

install_logrotate() {
  cat > /etc/logrotate.d/firehawk-vpn <<EOF
${LOG_DIR}/*.log {
    daily
    rotate 14
    compress
    delaycompress
    missingok
    notifempty
    copytruncate
    create 0640 ${SERVICE_USER} ${SERVICE_USER}
}
EOF
  chmod 0644 /etc/logrotate.d/firehawk-vpn
}

install_systemd_unit() {
  local stage="$1"
  local unit_src="${stage}/deploy/systemd/firehawk-vpn.service"
  [[ -f "${unit_src}" ]] || unit_src="${stage}/firehawk-vpn.service"
  [[ -f "${unit_src}" ]] || die "firehawk-vpn.service missing from release archive."

  install -m 0644 -o root -g root "${unit_src}" "${SERVICE_PATH}"
  install -d -m 0755 "${SERVICE_PATH}.d"

  local sd_ver
  sd_ver="$(systemd_major_version)"
  local sc_src="${stage}/deploy/systemd/20-syscall-filter.conf.example"
  [[ -f "${sc_src}" ]] || sc_src="${stage}/20-syscall-filter.conf.example"
  if [[ -f "${sc_src}" && "${sd_ver}" -ge 239 ]]; then
    install -m 0644 -o root -g root "${sc_src}" "${SERVICE_PATH}.d/20-syscall-filter.conf"
    log "Installed systemd syscall filter drop-in (systemd ${sd_ver} >= 239)."
  elif [[ "${sd_ver}" -gt 0 ]]; then
    warn "Skipping SystemCallFilter drop-in (systemd ${sd_ver} < 239)."
  fi

  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload || true
  fi
}

install_xray_if_missing() {
  local xray_bin="${APP_DIR}/bin/xray-linux-${ARCH}"
  if [[ -x "${xray_bin}" ]]; then
    chown "${SERVICE_USER}:${SERVICE_USER}" "${xray_bin}"
    chmod 0755 "${xray_bin}"
    return
  fi
  warn "Xray binary not bundled in archive; downloading pinned ${PINNED_XRAY_VERSION}..."
  local zip_name="Xray-linux-64.zip"
  [[ "${ARCH}" == "arm64" ]] && zip_name="Xray-linux-arm64-v8a.zip"
  local tmp_x
  tmp_x="$(mktemp -d)"
  curl -fsSL --retry 3 --retry-delay 2 -o "${tmp_x}/${zip_name}" \
    "https://github.com/XTLS/Xray-core/releases/download/${PINNED_XRAY_VERSION}/${zip_name}"
  if curl -fsSL --retry 2 -o "${tmp_x}/${zip_name}.dgst" \
    "https://github.com/XTLS/Xray-core/releases/download/${PINNED_XRAY_VERSION}/${zip_name}.dgst"; then
    local x_exp x_act
    x_exp="$(awk '/^SHA2-256=/{print $2}' "${tmp_x}/${zip_name}.dgst" | tr -d '[:space:]')"
    x_act="$(sha256sum "${tmp_x}/${zip_name}" | awk '{print $1}')"
    [[ -n "${x_exp}" && "${x_exp}" == "${x_act}" ]] || { rm -rf "${tmp_x}"; die "Xray SHA-256 mismatch!"; }
  fi
  if command -v unzip >/dev/null 2>&1; then
    unzip -Z1 "${tmp_x}/${zip_name}" | grep -Eq '(^/|\.\.)' && { rm -rf "${tmp_x}"; die "Unsafe path in Xray zip archive."; }
    unzip -qo "${tmp_x}/${zip_name}" -d "${tmp_x}/out"
  else
    rm -rf "${tmp_x}"
    die "unzip is required to extract Xray archive safely."
  fi
  install -m 0755 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${tmp_x}/out/xray" "${xray_bin}"
  for gf in geoip.dat geosite.dat; do
    [[ -f "${tmp_x}/out/${gf}" ]] && install -m 0644 -o "${SERVICE_USER}" -g "${SERVICE_USER}" "${tmp_x}/out/${gf}" "${APP_DIR}/bin/${gf}" || true
  done
  rm -rf "${tmp_x}"
}

configure_nginx_and_tls() {
  [[ "${WITH_NGINX}" -eq 1 ]] || return 0
  [[ -n "${DOMAIN}" ]] || die "--with-nginx requires --domain <fqdn>."
  [[ "${DOMAIN}" =~ ^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$ && "${DOMAIN}" != *".."* ]] || die "Invalid domain name: ${DOMAIN}"

  local cert_file="${CERT_DIR}/fullchain.pem"
  local key_file="${CERT_DIR}/privkey.pem"

  if [[ "${HTTP_ONLY}" -eq 0 ]]; then
    [[ -n "${ACME_EMAIL}" ]] || die "--with-nginx with TLS requires --email <addr> (or pass --http-only)."
    [[ "${ACME_EMAIL}" =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]] || die "Invalid email address: ${ACME_EMAIL}"
    certbot certonly --nginx --non-interactive --agree-tos -m "${ACME_EMAIL}" -d "${DOMAIN}"
    install -m 0644 -o root -g "${SERVICE_USER}" "/etc/letsencrypt/live/${DOMAIN}/fullchain.pem" "${cert_file}"
    install -m 0640 -o root -g "${SERVICE_USER}" "/etc/letsencrypt/live/${DOMAIN}/privkey.pem" "${key_file}"

    install -d -m 0755 /etc/letsencrypt/renewal-hooks/deploy
    cat > /etc/letsencrypt/renewal-hooks/deploy/firehawk-vpn.sh <<EOF
#!/usr/bin/env bash
set -euo pipefail
install -m 0644 -o root -g ${SERVICE_USER} "/etc/letsencrypt/live/${DOMAIN}/fullchain.pem" "${cert_file}"
install -m 0640 -o root -g ${SERVICE_USER} "/etc/letsencrypt/live/${DOMAIN}/privkey.pem" "${key_file}"
systemctl reload nginx || true
systemctl restart ${SERVICE_NAME} || true
EOF
    chmod 0755 /etc/letsencrypt/renewal-hooks/deploy/firehawk-vpn.sh
  else
    warn "HTTP-ONLY mode explicitly requested; traffic will NOT be encrypted!"
  fi

  local tpl="${APP_DIR}/firehawk-vpn.conf.template"
  if [[ -f "${tpl}" && "${HTTP_ONLY}" -eq 0 ]]; then
    local conf="/etc/nginx/sites-available/firehawk-vpn.conf"
    [[ -d /etc/nginx/sites-available ]] || conf="/etc/nginx/conf.d/firehawk-vpn.conf"
    sed -e "s|__DOMAIN__|${DOMAIN}|g" \
        -e "s|__PANEL_PORT__|${PANEL_PORT}|g" \
        -e "s|__CERT_FILE__|${cert_file}|g" \
        -e "s|__KEY_FILE__|${key_file}|g" \
        "${tpl}" > "${conf}"
    if [[ -d /etc/nginx/sites-enabled ]]; then
      ln -sf "${conf}" /etc/nginx/sites-enabled/firehawk-vpn.conf
    fi
    nginx -t
    systemctl enable --now nginx
    systemctl reload nginx
    log "Configured Nginx reverse proxy for https://${DOMAIN}."
  fi
}

configure_firewall() {
  [[ "${CONFIGURE_FIREWALL}" -eq 1 ]] || return 0
  if command -v ufw >/dev/null 2>&1 && ufw status | grep -qi "active"; then
    if [[ "${WITH_NGINX}" -eq 1 ]]; then
      ufw allow 80/tcp comment "Firehawk HTTP/ACME"
      ufw allow 443/tcp comment "Firehawk HTTPS"
    else
      ufw allow "${PANEL_PORT}/tcp" comment "Firehawk panel"
    fi
    log "Updated existing UFW rules without resetting policy."
  elif command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld; then
    if [[ "${WITH_NGINX}" -eq 1 ]]; then
      firewall-cmd --permanent --add-port=80/tcp
      firewall-cmd --permanent --add-port=443/tcp
    else
      firewall-cmd --permanent --add-port="${PANEL_PORT}/tcp"
    fi
    firewall-cmd --reload
    log "Updated firewalld rules."
  else
    warn "No active UFW/firewalld detected; skipped firewall changes."
  fi
}

main() {
  ARCH="$(detect_arch)"
  detect_os
  check_resources
  install_packages

  local tmp_work archive sha_file sig_file
  tmp_work="$(mktemp -d /tmp/firehawk-install.XXXXXX)"
  trap 'rm -rf "${tmp_work}"' EXIT

  if [[ -n "${LOCAL_ARCHIVE}" ]]; then
    [[ -f "${LOCAL_ARCHIVE}" ]] || die "Local archive not found: ${LOCAL_ARCHIVE}"
    archive="${LOCAL_ARCHIVE}"
    sha_file="${LOCAL_ARCHIVE}.sha256"
    sig_file="${LOCAL_ARCHIVE}.minisig"
  else
    local url
    url="$(resolve_download_url)"
    archive="${tmp_work}/firehawk-vpn-linux-${ARCH}.tar.gz"
    sha_file="${archive}.sha256"
    sig_file="${archive}.minisig"
    log "Downloading ${url}..."
    curl -fsSL --retry 3 --retry-delay 2 -o "${archive}" "${url}"
    curl -fsSL --retry 3 --retry-delay 2 -o "${sha_file}" "${url}.sha256"
    if [[ -n "${MINISIGN_PUBKEY}" ]]; then
      curl -fsSL --retry 3 --retry-delay 2 -o "${sig_file}" "${url}.minisig"
    fi
  fi

  verify_signature_and_checksum "${archive}" "${sha_file}" "${sig_file}"
  verify_tar_safe "${archive}"

  local stage="${tmp_work}/stage"
  mkdir -p "${stage}"
  tar -xzf "${archive}" -C "${stage}"

  local new_bin="${stage}/firehawk-vpn"
  [[ -f "${new_bin}" ]] || die "Archive is missing firehawk-vpn binary."
  chmod 0755 "${new_bin}"
  "${new_bin}" --version-info >/dev/null || die "Staged binary failed --version-info sanity check."

  ensure_user_and_dirs
  ensure_keyring_and_env
  install_logrotate

  # Preserve existing binary for instant rollback before swapping atomically.
  if [[ -x "${APP_DIR}/firehawk-vpn" ]]; then
    cp -a "${APP_DIR}/firehawk-vpn" "${APP_DIR}/firehawk-vpn.prev"
  fi
  local bin_tmp="${APP_DIR}/.firehawk-vpn.new.$$"
  install -m 0755 -o root -g root "${new_bin}" "${bin_tmp}"
  mv -f "${bin_tmp}" "${APP_DIR}/firehawk-vpn"

  for f in VERSION.json LICENSE UPSTREAM.md update.sh; do
    [[ -f "${stage}/${f}" ]] && install -m 0644 -o root -g root "${stage}/${f}" "${APP_DIR}/${f}" || true
  done
  [[ -f "${APP_DIR}/update.sh" ]] && chmod 0755 "${APP_DIR}/update.sh" || true
  [[ -f "${stage}/deploy/nginx/firehawk-vpn.conf.template" ]] && install -m 0644 -o root -g root "${stage}/deploy/nginx/firehawk-vpn.conf.template" "${APP_DIR}/firehawk-vpn.conf.template" || true
  if [[ -d "${stage}/bin" ]]; then
    # Preserve existing custom geodata/configs; copy only missing or runtime binaries.
    cp -rn "${stage}/bin/." "${APP_DIR}/bin/" 2>/dev/null || true
    chown -R "${SERVICE_USER}:${SERVICE_USER}" "${APP_DIR}/bin"
  fi
  install_xray_if_missing

  local cli_src="${stage}/deploy/firehawk-vpn-cli.sh"
  [[ -f "${cli_src}" ]] || cli_src="${stage}/firehawk-vpn-cli"
  if [[ -f "${cli_src}" ]]; then
    install -m 0755 -o root -g root "${cli_src}" "${CLI_PATH}"
  fi

  install_systemd_unit "${stage}"

  # Initialize DB schema as dedicated service user (never root).
  if [[ ! -f "${DATA_DIR}/firehawk.db" ]]; then
    sudo -u "${SERVICE_USER}" bash -c "set -a; source '${ENV_FILE}'; set +a; '${APP_DIR}/firehawk-vpn' migrate"
    local args=(-port "${PANEL_PORT}")
    [[ -n "${ADMIN_USER}" ]] && args+=(-username "${ADMIN_USER}")
    [[ -n "${ADMIN_PASS}" ]] && args+=(-password "${ADMIN_PASS}")
    [[ -n "${WEB_BASE_PATH}" ]] && args+=(-webBasePath "${WEB_BASE_PATH}")
    [[ "${WITH_NGINX}" -eq 1 ]] && args+=(-listenIP "127.0.0.1")
    sudo -u "${SERVICE_USER}" bash -c "set -a; source '${ENV_FILE}'; set +a; '${APP_DIR}/firehawk-vpn' setting $(printf '%q ' "${args[@]}")"
  else
    log "Existing database detected at ${DATA_DIR}/firehawk.db; running additive migrate only."
    sudo -u "${SERVICE_USER}" bash -c "set -a; source '${ENV_FILE}'; set +a; '${APP_DIR}/firehawk-vpn' migrate"
  fi

  configure_nginx_and_tls
  configure_firewall

  if command -v systemctl >/dev/null 2>&1 && [[ -d /run/systemd/system ]]; then
    systemctl reset-failed "${SERVICE_NAME}" 2>/dev/null || true
    systemctl enable "${SERVICE_NAME}"
    systemctl restart "${SERVICE_NAME}"
    sleep 1
    if [[ -x "${CLI_PATH}" ]]; then
      "${CLI_PATH}" health || die "Post-install health check failed; check 'journalctl -u ${SERVICE_NAME}'."
    fi
  else
    warn "systemd not running in this environment; skipped systemctl enable --now."
  fi

  echo ""
  log "Firehawk VPN Next installation completed!"
  if [[ "${WITH_NGINX}" -eq 1 && "${HTTP_ONLY}" -eq 0 && -n "${DOMAIN}" ]]; then
    log "Panel URL: https://${DOMAIN}/"
  else
    log "Panel URL: http://<SERVER-IP>:${PANEL_PORT}/"
    if [[ "${HTTP_ONLY}" -eq 0 ]]; then
      warn "TLS is not configured yet. Put a reverse proxy in front or install certs into ${CERT_DIR} (root:${SERVICE_USER} 0640)."
    fi
  fi
  log "Manage with: sudo firehawk-vpn-cli {status|restart|logs|health|backup|restore|update|rollback|uninstall}"
  log "First-boot credentials (if auto-generated) are logged in: journalctl -u ${SERVICE_NAME}"
}

main "$@"
