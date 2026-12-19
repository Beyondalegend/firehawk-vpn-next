# Firehawk VPN Next — Deployment Assets

This directory contains the native Linux deployment assets packaged into `firehawk-vpn-linux-<arch>.tar.gz`.

## Contents

- `systemd/firehawk-vpn.service` — least-privilege non-root systemd unit (`firehawk:firehawk`, `CAP_NET_BIND_SERVICE` only, no `CAP_DAC_OVERRIDE`).
- `systemd/10-network-admin.conf.example` — optional drop-in enabling `CAP_NET_ADMIN` / `CAP_NET_RAW` and `/dev/net/tun` when kernel-mode WireGuard/AmneziaWG or TPROXY is used.
- `systemd/20-syscall-filter.conf.example` — version-gated `SystemCallFilter=@system-service` drop-in installed automatically on `systemd >= 239`.
- `systemd/PRIVILEGE_MATRIX.md` — 8-domain least-privilege capability matrix.
- `nginx/firehawk-vpn.conf.template` — Nginx reverse-proxy template (TLS 1.2+, WebSocket, security headers).
- `firehawk-vpn-cli.sh` — installed to `/usr/local/bin/firehawk-vpn-cli` (`status`, `start`, `stop`, `restart`, `logs`, `health`, `backup`, `restore`, `update`, `rollback`, `repair`, `uninstall`, `version`).
- `cloud-init/cloud-init.yaml` — cloud-init bootstrap using Firehawk's native installer.

## Quick Non-Interactive Install

```bash
curl -fsSL https://YOUR-DOMAIN/install.sh | sudo bash -s -- \
  --non-interactive \
  --port 2053 \
  --domain panel.example.com \
  --email ops@example.com \
  --with-nginx \
  --configure-firewall
```

## Local Archive Install (Air-Gapped / Staging)

```bash
sudo bash install.sh \
  --local-archive ./firehawk-vpn-linux-amd64.tar.gz \
  --non-interactive \
  --http-only
```
