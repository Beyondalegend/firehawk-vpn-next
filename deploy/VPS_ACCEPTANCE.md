# Firehawk VPN Next — Clean VPS Acceptance Runbook

Run this on **disposable** clean **Ubuntu 22.04 and 24.04 LTS** VPS instances (AMD64 and ARM64) before declaring production readiness. Never run on a production host.

## Prerequisites
- Clean Ubuntu 22.04 or 24.04 LTS VPS (`root` / `sudo`, `>= 1 GiB` RAM, `>= 10 GiB` disk).
- Public DNS `A`/`AAAA` record pointing to the VPS (for TLS and ACME acceptance).
- Signed Firehawk release archive (`firehawk-vpn-linux-{amd64,arm64}.tar.gz`, `.sha256`, `.minisig`) and trusted `minisign` public key.
- External VPN client (e.g., v2rayNG / Nekobox / Clash / xray client) to validate real tunnel connectivity.

## Automated Acceptance Steps (Steps 1–10)
```bash
# With public domain + Nginx + Let's Encrypt TLS:
sudo bash deploy/vps-acceptance.sh \
  --domain panel.example.com \
  --email ops@example.com \
  --minisign-pubkey <TRUSTED_MINISIGN_PUBKEY>

# Or with local staging archive (HTTP-only):
sudo bash deploy/vps-acceptance.sh \
  --local-archive ./firehawk-vpn-linux-amd64.tar.gz
```

`deploy/vps-acceptance.sh` automatically verifies:
1. Fresh non-root installation (`firehawk:firehawk`, `/opt/firehawk-vpn`, `/etc/firehawk-vpn`, `/var/lib/firehawk-vpn`).
2. `CapBnd` lacks `CAP_DAC_OVERRIDE`.
3. `NODE_TOKEN_ENCRYPTION=required` and `/etc/firehawk-vpn/node_token_key.json` mode `600 firehawk:firehawk`.
4. Idempotent reinstall preserves `firehawk.db` inode.
5. `firehawk-vpn-cli health` and `firehawk-vpn-cli version`.
6. Authenticated AEAD (`.fhaead`) backup creation and restore round-trip.
7. Unexpected `SIGKILL` recovery via systemd with **zero stray `xray` processes**.
8. `firehawk-vpn-cli repair` preserves DB inode and restores `600 firehawk:firehawk` permissions.
9. Corrupt update archive rejection leaves live service healthy.
10. `firehawk-vpn-cli uninstall --yes` preserves `/var/lib/firehawk-vpn/firehawk.db`.

## Complete 19-Point Manual Production Sign-Off Checklist
1. Fresh install completed via `curl -fsSL https://YOUR-DOMAIN/install.sh | sudo bash -s -- --minisign-pubkey <KEY> --domain <FQDN> --email <EMAIL> --with-nginx --configure-firewall`.
2. Non-root service account `firehawk:firehawk` active with no `CAP_DAC_OVERRIDE`.
3. File/directory permissions verified (`0750` dirs, `0640` env/keyring/TLS key, `0600` DB).
4. Admin panel login works over HTTPS (2FA enroll/verify tested).
5. Create a VLESS/REALITY inbound and verify Xray starts cleanly.
6. Create a client and confirm generated URI / QR / subscription endpoint.
7. Connect with an **actual external VPN client** and verify outbound internet traffic succeeds.
8. Confirm upload/download **traffic accounting** increments in Firehawk.
9. Test **client expiration and quota exhaustion** (client disconnects / blocks traffic as expected).
10. Restart `firehawk-vpn.service` and confirm Xray & panel return healthy.
11. Perform full **`sudo reboot`** and confirm panel, Xray, and client reconnect automatically.
12. Confirm `kill -9` on `firehawk-vpn` leaves **zero orphaned `xray` processes** after systemd restarts it.
13. Verify **Nginx reverse proxy & TLS 1.2/1.3** headers (`HSTS`, `nosniff`, `DENY`, WebSocket `/ws`).
14. Run **`sudo certbot renew --dry-run`** and confirm renewal hook keeps `/etc/firehawk-vpn/certs/privkey.pem` as `root:firehawk 0640`.
15. Test **AEAD encrypted backup & restore** (`.fhaead`) including wrong-passphrase rejection.
16. Test **signed update** from prior release tag to current signed release tag (verifying data preserved).
17. Test **forced failed update & automatic rollback** (previous binary + `VERSION.json` + CLI restored, service healthy).
18. Test **`sudo firehawk-vpn-cli repair`** restores permissions without replacing DB.
19. Test **`sudo firehawk-vpn-cli uninstall --yes`** keeps DB/config, and `--purge-data` removes all Firehawk files cleanly.
