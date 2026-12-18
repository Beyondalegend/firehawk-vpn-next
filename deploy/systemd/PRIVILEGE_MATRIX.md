# Firehawk VPN Next: Systemd Privilege & Permission Matrix

This document defines the least-privilege service model for `firehawk-vpn.service` and explains why `CAP_DAC_OVERRIDE` is **not** granted by default.

Upstream `3x-ui` (`x-ui.service.debian`) runs as `root` with:
`CapabilityBoundingSet=CAP_DAC_OVERRIDE CAP_NET_ADMIN CAP_NET_BIND_SERVICE CAP_NET_RAW`.

In upstream, `CAP_DAC_OVERRIDE` exists solely so the daemon can read `0600` TLS private keys owned by other accounts (such as Caddy or `acme.sh`). That bypasses all UNIX DAC read/write permission checks across the entire filesystem for any panel or Xray compromise.

Firehawk VPN Next replaces that model with a dedicated non-root system user (`firehawk:firehawk`), explicit directory ownership via systemd (`ConfigurationDirectory`, `StateDirectory`, `LogsDirectory`, `RuntimeDirectory`), and optional opt-in drop-ins / scoped privileged helpers.

## 8-Domain Privilege Matrix

| # | Operational Domain | Default (`firehawk-vpn.service`) | Additional Privilege Needed? | Recommended Least-Privilege Mechanism |
|---|---|---|---|---|
| 1 | **Xray-Core process management** | Runs as `firehawk:firehawk`; binary and geofiles live in `/opt/firehawk-vpn/bin` (writable by `firehawk`). Main binary `/opt/firehawk-vpn/firehawk-vpn` is `root:root 0755` (read-only). | No | Keep `User=firehawk`, `ProtectSystem=strict`, `ReadWritePaths=-/opt/firehawk-vpn/bin`. Xray inherits only `AmbientCapabilities`. |
| 2 | **Low-numbered ports (`<1024`, e.g., 80/443)** | `AmbientCapabilities=CAP_NET_BIND_SERVICE` and `CapabilityBoundingSet=CAP_NET_BIND_SERVICE`. | Only `CAP_NET_BIND_SERVICE` | Granted natively by default so `firehawk` binds 443/80 without `root` or `CAP_DAC_OVERRIDE`. Can be dropped completely if all listeners are `>=1024` behind a reverse proxy. |
| 3 | **Kernel TUN (WireGuard outbound / TUN inbound)** | Denied by default (`ProtectKernelTunables=yes`, no `CAP_NET_ADMIN`). | `CAP_NET_ADMIN`, `/dev/net/tun rw`, `ReadWritePaths=-/proc/sys/net` (for `rp_filter`) | Opt-in drop-in `10-network-admin.conf.example`. Do **not** grant globally on hosts that only run userspace TCP/WS/gRPC/REALITY. |
| 4 | **AmneziaWG (userspace & kernel mode)** | Userspace mode works as `firehawk` without extra caps (except low ports). Kernel module install (`install-awg-kernel`) requires `root` for `apt` + `DKMS`. | Kernel interface management: `CAP_NET_ADMIN` + `CAP_NET_RAW`. Module build/load: `root` + `CAP_SYS_MODULE`. | Run `sudo /opt/firehawk-vpn/firehawk-vpn install-awg-kernel` manually as root (or via a scoped root-only CLI helper in Milestone 6). Never grant `CAP_SYS_MODULE` to the web daemon. Enable `10-network-admin.conf.example` only if kernel-mode AmneziaWG interfaces are configured. |
| 5 | **Fail2ban integration (`fail2ban-client`)** | `firehawk` cannot write `/etc/fail2ban` or run privileged `fail2ban-client` actions against `iptables`/`nftables` sockets unless granted access. | Fail2ban socket group or narrowly scoped helper (`sudoers`/`polkit`) | Preferred: run `fail2ban` separately as root; grant `firehawk` membership only in a dedicated control group or execute bans through a minimal root-owned helper script / socket proxy (`firehawk-vpn-ctl`) in Milestone 6. Do **not** run the whole web panel as root for Fail2ban. |
| 6 | **TLS certificate & private key access** | **No `CAP_DAC_OVERRIDE`.** Certs live in `/etc/firehawk-vpn/certs/` with `root:firehawk` ownership and `0640` private key permissions (dir `0750`). | None for panel-managed certs | ACME deploy hook (`acme.sh --install-cert` / `certbot --deploy-hook`) copies/reloads certs with `chown root:firehawk && chmod 0640`. For third-party external cert directories (e.g., Caddy), add the deploy hook or POSIX ACL (`setfacl -m u:firehawk:r`), never `CAP_DAC_OVERRIDE`. |
| 7 | **Host network configuration (`ip(8)`, TPROXY, IPv6 aliases)** | Denied by default (`CAP_NET_ADMIN` / `CAP_NET_RAW` absent). `AF_NETLINK` is allowed for read-only interface/route inspection. | `CAP_NET_ADMIN` (for `ip(8)`/TPROXY/routes), `CAP_NET_RAW` (for raw sockets / `SO_BINDTODEVICE`). | Opt-in drop-in `10-network-admin.conf.example`, or move one-shot `ip(8)` / `nft` changes into a narrow root helper invoked via Unix socket/polkit in Milestone 6. |
| 8 | **Database & secrets (`/var/lib/firehawk-vpn/firehawk.db`, keyring)** | Owned by `firehawk:firehawk` inside `StateDirectory=firehawk-vpn` (`0750`) and `ConfigurationDirectory=firehawk-vpn` (`0750`). Process runs with `UMask=0077`, creating SQLite DB/WAL files as `0600`. | None | Zero elevated privilege needed. `/etc/firehawk-vpn/node_token_key.json` and `/etc/firehawk-vpn/firehawk-vpn.env` stay `0600`/`0640` readable only by `root` and `firehawk`. |

## Self-Update & Privileged Maintenance Boundary (Milestone 6)

Because `firehawk-vpn.service` runs non-root with `ProtectSystem=strict` and `NoNewPrivileges=yes`, it cannot replace `/opt/firehawk-vpn/firehawk-vpn`, install OS packages, or reload systemd units directly.

Milestone 6 should keep this boundary strict:
- **Customer CLI update** (`update.sh`) and **kernel module installation** (`firehawk-vpn install-awg-kernel`) run explicitly as `root`.
- **In-panel self-update** (if enabled later) must trigger a pre-installed, root-owned helper (`systemd-run` or polkit-authorized unit executing `/usr/local/libexec/firehawk-vpn-update` with signature verification), never running the web daemon itself as `root`.

## Verification Notes (WSL2 Milestone 3 Test)

The default unit (`firehawk-vpn.service`) is tested live under `systemd` in WSL2 with:
- `User=firehawk`, `Group=firehawk`
- `AmbientCapabilities=CAP_NET_BIND_SERVICE`
- `CapabilityBoundingSet=CAP_NET_BIND_SERVICE` (hex mask `0000000000000400`, zero `CAP_DAC_OVERRIDE`)
- TLS key at `/etc/firehawk-vpn/certs/test.key` (`root:firehawk 0640`)
- Loopback listener on a privileged port (`<1024`)
- SQLite initialization at `/var/lib/firehawk-vpn/firehawk.db`
- `systemd-analyze verify` clean (0 errors)
