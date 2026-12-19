# Firehawk VPN Next

Independent, non-root Linux VPN management panel built with Go, React, SQLite/PostgreSQL, and Xray-core.

> **Upstream Provenance & License:** Derived from [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui) (`3aea3db9`, foundation `3.12.0`) under the [GNU General Public License v3.0](LICENSE). See [UPSTREAM.md](UPSTREAM.md) for modification notices and GPL-3.0 corresponding-source obligations.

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

## Installation

### From a Published Release URL

Replace `YOUR-DOMAIN` with the URL hosting `install.sh` and release artifacts (see `FIREHAWK_RELEASE_REPO` / `--release-base-url`):

```bash
curl -fsSL https://YOUR-DOMAIN/install.sh | sudo bash -s -- \
  --domain panel.example.com \
  --email ops@example.com \
  --with-nginx \
  --configure-firewall
```

To verify cryptographic signatures during installation, pass `--minisign-pubkey <key-or-path>`.

### From a Local Release Archive

```bash
make package-linux
sudo bash install.sh \
  --local-archive ./dist-release/firehawk-vpn-linux-amd64.tar.gz \
  --non-interactive \
  --http-only
```

## Operations (`firehawk-vpn-cli`)

```bash
sudo firehawk-vpn-cli status
sudo firehawk-vpn-cli health
sudo firehawk-vpn-cli logs 100
sudo firehawk-vpn-cli backup --encrypt        # requires FIREHAWK_BACKUP_PASSPHRASE
sudo firehawk-vpn-cli restore <archive.enc>
sudo firehawk-vpn-cli update --version v2.0.0
sudo firehawk-vpn-cli rollback
sudo firehawk-vpn-cli repair
sudo firehawk-vpn-cli uninstall               # preserves data unless --purge-data
sudo firehawk-vpn-cli version
```

## Version Information

```bash
firehawk-vpn -v               # Foundation version (for compatibility)
firehawk-vpn --version-info   # Product version, core version, commit, build date, OS/arch
```

## Building from Source

```bash
make build          # Build embedded React UI + native firehawk-vpn binary
make package-linux  # Emit dist-release/firehawk-vpn-linux-<arch>.tar.gz + .sha256
make verify         # Codegen check, lint, format, typecheck, tests, build, Storybook
```

Set `MINISIGN_SECRET_KEY=/path/to/key` during `make package-linux` (or GitHub secrets `FIREHAWK_MINISIGN_SECRET_KEY` / `FIREHAWK_MINISIGN_PASSWORD` in `.github/workflows/release.yml`) to sign release archives.

## Security

See [SECURITY.md](SECURITY.md) for vulnerability reporting and privilege-boundary notes.

- Fresh installations default to `NODE_TOKEN_ENCRYPTION=required` with a generated mode-`0640` keyring.
- In-panel self-update is intentionally disabled until a signed privileged helper is installed; update via `sudo firehawk-vpn-cli update`.
- Configured TLS certificates fail closed (no silent fallback to plaintext HTTP).
