#!/usr/bin/env bash
# Firehawk VPN Next — Repeatable Disposable VPS Acceptance Script
# Run on a CLEAN Ubuntu 22.04 or 24.04 (amd64 or arm64) VPS ONLY — never production!
#
# Usage:
#   sudo bash deploy/vps-acceptance.sh --local-archive ./firehawk-vpn-linux-amd64.tar.gz
#   sudo bash deploy/vps-acceptance.sh --domain panel.example.com --email ops@example.com --minisign-pubkey <pub>

set -euo pipefail

ARCHIVE=""
DOMAIN=""
EMAIL=""
PUBKEY=""
PASS="$(openssl rand -base64 18)"
ADMIN_PASS="$(openssl rand -base64 16 | tr -dc 'A-Za-z0-9')!A1"
STEP=0

ok()   { STEP=$((STEP+1)); printf 'PASS [%02d] %s\n' "${STEP}" "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

while [[ $# -gt 0 ]]; do
  case "$1" in
    --local-archive) ARCHIVE="$2"; shift 2 ;;
    --domain) DOMAIN="$2"; shift 2 ;;
    --email) EMAIL="$2"; shift 2 ;;
    --minisign-pubkey) PUBKEY="$2"; shift 2 ;;
    *) fail "Unknown option: $1" ;;
  esac
done

[[ "${EUID}" -eq 0 ]] || fail "Run as root."

INSTALL_ARGS=(--non-interactive --port 2053 --username fhadmin --password "${ADMIN_PASS}")
if [[ -n "${ARCHIVE}" ]]; then
  INSTALL_ARGS+=(--local-archive "${ARCHIVE}")
fi
if [[ -n "${PUBKEY}" ]]; then
  INSTALL_ARGS+=(--minisign-pubkey "${PUBKEY}")
fi
if [[ -n "${DOMAIN}" && -n "${EMAIL}" ]]; then
  INSTALL_ARGS+=(--domain "${DOMAIN}" --email "${EMAIL}" --with-nginx --configure-firewall)
else
  INSTALL_ARGS+=(--http-only)
fi

# 1. Fresh install
bash install.sh "${INSTALL_ARGS[@]}"
ok "Fresh installation succeeded"

# 2. Verify non-root service account & absence of CAP_DAC_OVERRIDE
SVC_USER="$(systemctl show -p User --value firehawk-vpn.service)"
[[ "${SVC_USER}" == "firehawk" ]] || fail "Service ran as '${SVC_USER}', expected 'firehawk'"
PID="$(systemctl show -p MainPID --value firehawk-vpn.service)"
CAP_BND="$(awk '/^CapBnd:/{print $2}' "/proc/${PID}/status")"
# CAP_DAC_OVERRIDE is bit 1 (0x2)
if (( 16#${CAP_BND} & 2 )); then
  fail "CAP_DAC_OVERRIDE is unexpectedly set (CapBnd=${CAP_BND})"
fi
ok "Service runs as non-root 'firehawk' without CAP_DAC_OVERRIDE (CapBnd=${CAP_BND})"

# 3. Verify NODE_TOKEN_ENCRYPTION=required and keyring permissions
grep -q '^NODE_TOKEN_ENCRYPTION=required$' /etc/firehawk-vpn/firehawk-vpn.env || fail "NODE_TOKEN_ENCRYPTION not set to required"
[[ "$(stat -c '%a %U:%G' /etc/firehawk-vpn/node_token_key.json)" == "600 firehawk:firehawk" ]] || fail "Bad keyring ownership/mode"
ok "Keyring and NODE_TOKEN_ENCRYPTION=required verified"

# 4. Idempotent reinstall (must preserve existing DB)
DB_INO_BEFORE="$(stat -c '%i' /var/lib/firehawk-vpn/firehawk.db)"
bash install.sh "${INSTALL_ARGS[@]}"
DB_INO_AFTER="$(stat -c '%i' /var/lib/firehawk-vpn/firehawk.db)"
[[ "${DB_INO_BEFORE}" == "${DB_INO_AFTER}" ]] || fail "Reinstall replaced database inode!"
ok "Idempotent reinstall preserved existing database"

# 5. CLI health & version
firehawk-vpn-cli health
firehawk-vpn-cli version
ok "CLI health and version verified"

# 6. AEAD encrypted backup & restore
FIREHAWK_BACKUP_PASSPHRASE="${PASS}" firehawk-vpn-cli backup --encrypt --out /tmp/fh-accept-backup.tar.gz
[[ -f /tmp/fh-accept-backup.tar.gz.fhaead ]] || fail "Missing .fhaead backup"
FIREHAWK_BACKUP_PASSPHRASE="${PASS}" firehawk-vpn-cli restore /tmp/fh-accept-backup.tar.gz.fhaead
rm -f /tmp/fh-accept-backup.tar.gz.fhaead /tmp/fh-accept-backup.tar.gz.fhaead.sha256
ok "Authenticated AEAD backup & restore verified"

# 7. Unexpected SIGKILL recovery & zero orphan Xray
kill -9 "${PID}" || true
sleep 8
NEW_PID="$(systemctl show -p MainPID --value firehawk-vpn.service)"
[[ "${NEW_PID}" -gt 0 && "${NEW_PID}" != "${PID}" ]] || fail "Service did not recover after SIGKILL"
STRAY_XRAY="$(pgrep -f '/opt/firehawk-vpn/bin/xray-linux-' | while read -r xp; do
  pp="$(ps -o ppid= -p "${xp}" 2>/dev/null | tr -d '[:space:]')"
  [[ "${pp}" != "${NEW_PID}" ]] && echo "${xp}"
done || true)"
[[ -z "${STRAY_XRAY}" ]] || fail "Orphan xray process(es) survived SIGKILL: ${STRAY_XRAY}"
firehawk-vpn-cli health
ok "Service recovered after SIGKILL with zero orphan xray processes (old=${PID} new=${NEW_PID})"

# 8. Repair restores ownership/perms without replacing database
DB_INO_PRE_REPAIR="$(stat -c '%i' /var/lib/firehawk-vpn/firehawk.db)"
firehawk-vpn-cli repair
DB_INO_POST_REPAIR="$(stat -c '%i' /var/lib/firehawk-vpn/firehawk.db)"
[[ "${DB_INO_PRE_REPAIR}" == "${DB_INO_POST_REPAIR}" ]] || fail "Repair replaced database inode!"
[[ "$(stat -c '%a %U:%G' /var/lib/firehawk-vpn/firehawk.db)" == "600 firehawk:firehawk" ]] || fail "Repair did not restore DB perms"
ok "CLI repair preserved DB inode and restored permissions"

# 9. Bad update archive rejection leaves live service healthy
echo "corrupt" > /tmp/fh-bad.tar.gz
sha256sum /tmp/fh-bad.tar.gz > /tmp/fh-bad.tar.gz.sha256
if firehawk-vpn-cli update --local-archive /tmp/fh-bad.tar.gz >/dev/null 2>&1; then
  fail "Corrupt archive update unexpectedly succeeded"
fi
rm -f /tmp/fh-bad.tar.gz /tmp/fh-bad.tar.gz.sha256
firehawk-vpn-cli health
ok "Corrupt update archive rejected; live service remained healthy"

# 10. Uninstall preserving data
firehawk-vpn-cli uninstall --yes
[[ -f /var/lib/firehawk-vpn/firehawk.db ]] || fail "Uninstall deleted database without --purge-data!"
ok "Uninstall preserved persistent data"

printf '\nVPS ACCEPTANCE AUTOMATED CHECKS PASSED (%d steps).\n' "${STEP}"
printf 'Manual checks still required before production sign-off:\n'
printf '  - Admin UI login & real VLESS/REALITY client tunnel connectivity + traffic counter\n'
printf '  - Actual VPS reboot persistence (sudo reboot && sudo firehawk-vpn-cli health)\n'
printf '  - Let'\''s Encrypt renewal dry-run (sudo certbot renew --dry-run) if --domain used\n'
