<p align="center">
  <img src="frontend/public/icons/firehawk-512.png" alt="Firehawk VPN Logo" width="140" />
</p>

<h1 align="center">Firehawk VPN Next</h1>

<p align="center">
  Independent, non-root Linux VPN management panel built with Go, React, SQLite/PostgreSQL, and Xray-core.
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-GPL--3.0-orange.svg" alt="License: GPL-3.0" /></a>
  <img src="https://img.shields.io/badge/arch-amd64%20%7C%20arm64-12151C.svg" alt="Arch: amd64 | arm64" />
  <img src="https://img.shields.io/badge/runtime-non--root%20systemd-FF6B00.svg" alt="Non-root systemd" />
</p>

---

## Quick Install

Run as `root` on a clean Ubuntu (`22.04` / `24.04` LTS), Debian, or RHEL-family `amd64` / `arm64` VPS:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/Beyondalegend/firehawk-vpn-next/main/install.sh)
```

With **domain + Nginx + Let's Encrypt HTTPS + firewall + signature verification**:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/Beyondalegend/firehawk-vpn-next/main/install.sh) \
  --domain panel.example.com \
  --email ops@example.com \
  --with-nginx \
  --configure-firewall \
  --minisign-pubkey <TRUSTED_MINISIGN_PUBKEY>
```

> **Note:** Remote installs fail closed unless `--minisign-pubkey` verifies the release signature (for local testing/staging you can pass `--local-archive <path>` or `--allow-unsigned-dev`). Publish a tagged release via **Actions → Release Firehawk VPN** first so GitHub Releases hosts `firehawk-vpn-linux-{amd64,arm64}.tar.gz`, `.sha256`, and `.minisig`.

## Quick Update

Preserves your database (`/var/lib/firehawk-vpn/firehawk.db`), config, keys, and TLS certificates, takes a pre-update backup, and automatically rolls back the previous binary on failure:

```bash
bash <(curl -fsSL https://raw.githubusercontent.com/Beyondalegend/firehawk-vpn-next/main/update.sh) \
  --minisign-pubkey <TRUSTED_MINISIGN_PUBKEY>
```

## CLI Management (`firehawk-vpn-cli`)

```bash
sudo firehawk-vpn-cli status
sudo firehawk-vpn-cli health
sudo firehawk-vpn-cli logs 100
sudo firehawk-vpn-cli backup --encrypt          # AES-256-GCM; requires FIREHAWK_BACKUP_PASSPHRASE
sudo firehawk-vpn-cli restore <archive.fhaead>
sudo firehawk-vpn-cli update --version v2.0.0 --minisign-pubkey <KEY>
sudo firehawk-vpn-cli rollback
sudo firehawk-vpn-cli repair
sudo firehawk-vpn-cli uninstall                 # preserves data unless --purge-data
sudo firehawk-vpn-cli version
```

## Runtime Layout (Linux)

| Component | Path / Name |
|---|---|
| Binary | `/opt/firehawk-vpn/firehawk-vpn` (`root:root 0755`) |
| Xray / geodata | `/opt/firehawk-vpn/bin/` (`firehawk:firehawk 0750`) |
| Config & env | `/etc/firehawk-vpn/firehawk-vpn.env` (`root:firehawk 0640`) |
| Node-token keyring | `/etc/firehawk-vpn/node_token_key.json` (`root:firehawk 0640`) |
| TLS certificates | `/etc/firehawk-vpn/certs/` (`root:firehawk 0640`) |
| Database | `/var/lib/firehawk-vpn/firehawk.db` (`firehawk:firehawk 0600`) |
| Backups | `/var/lib/firehawk-vpn/backups/` (`0700`) |
| Logs | `/var/log/firehawk-vpn/` (`firehawk:firehawk 0750`, logrotate) |
| Runtime | `/run/firehawk-vpn/` |
| Service account | `firehawk:firehawk` (no `CAP_DAC_OVERRIDE`) |
| Systemd unit | `firehawk-vpn.service` (+ version-gated `20-syscall-filter.conf`) |
| CLI wrapper | `/usr/local/bin/firehawk-vpn-cli` |

## Local / Air-Gapped Install

```bash
make package-linux
sudo bash install.sh \
  --local-archive ./dist-release/firehawk-vpn-linux-amd64.tar.gz \
  --non-interactive \
  --http-only
```

## Building from Source

```bash
make build          # Build embedded React UI + native firehawk-vpn binary
make package-linux  # Emit dist-release/firehawk-vpn-linux-<arch>.tar.gz + .sha256
make verify         # Codegen check, lint, format, typecheck, tests, build, Storybook
```

```bash
firehawk-vpn -v               # Foundation version (compatibility)
firehawk-vpn --version-info   # Product version, core version, commit, build date, OS/arch
```

To sign release archives in CI, add `FIREHAWK_MINISIGN_SECRET_KEY` (and `FIREHAWK_MINISIGN_PASSWORD`) in GitHub repository secrets.

## Security

- Fresh installations default to `NODE_TOKEN_ENCRYPTION=required` with a generated mode-`0640` keyring.
- Configured TLS certificates fail closed (no silent fallback to plaintext HTTP).
- Encrypted backups use authenticated **AES-256-GCM** (`.fhaead`) with PBKDF2-HMAC-SHA256.
- In-panel self-update is disabled until a signed privileged helper is installed; update via `sudo firehawk-vpn-cli update`.
- See [SECURITY.md](SECURITY.md) for vulnerability reporting and privilege-boundary details.

## Upstream Provenance & License

Firehawk VPN Next is derived from [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui) (`3aea3db9`, foundation `3.12.0`) under the [GNU General Public License v3.0](LICENSE). See [UPSTREAM.md](UPSTREAM.md) and [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md) for modification notices and dependency licenses.
