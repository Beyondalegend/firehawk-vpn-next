# Firehawk VPN Next — Full Project Completion & Linux Release Audit

**Date:** 2026-12-19  
**Workspace:** `H:\Hogwarts\firehawk-vpn-next`  
**Mode:** Audit only (no source code, configuration, schema, Git history, or protected repository modified)  
**Target Outcome:** An independent, repeatable, one-command Linux VPS installation (`curl -fsSL https://YOUR-DOMAIN/install.sh | sudo bash`) delivering a complete, operational Firehawk VPN management product.

---

## 1. Executive Summary

Firehawk VPN Next has a **strong, genuinely functional Go + React + SQLite/Postgres + Xray core** inherited from `MHSanaei/3x-ui` (`3aea3db9`, embedded `3.12.0`), with meaningful Firehawk-specific work already completed on the **Go runtime identity** (`firehawk-vpn`, `/opt/firehawk-vpn`, `/etc/firehawk-vpn`, `/var/lib/firehawk-vpn/firehawk.db`, `/var/log/firehawk-vpn`, `/run/firehawk-vpn`, `FIREHAWK_*`), **least-privilege systemd unit** (`deploy/systemd/firehawk-vpn.service`), **React frontend rebrand & dynamic RTL/LTR** (14 locales), and **native reseller backend/portal with per-target multi-node sync tracking** (uncommitted Phase 5B.4.2 + 5B.4.3).

However, **Firehawk VPN Next is NOT currently installable on a clean Linux VPS as an independent Firehawk product.** Every piece of the **distribution, installation, self-update, CLI menu, Docker, CI, and release pipeline** is still wired to upstream `MHSanaei/3x-ui`:

- `install.sh`, `update.sh`, `x-ui.sh`, `x-ui.service.*`, `x-ui.rc`, `deploy/cloud-init/cloud-init.yaml`, `.github/workflows/release.yml`, `.github/workflows/docker.yml`, `Dockerfile`, `docker-compose.yml`, `.env.example`, and `README.md` all target `MHSanaei/3x-ui`, `/usr/local/x-ui`, `/etc/x-ui`, `x-ui.service` (as `root` with `CAP_DAC_OVERRIDE`), and `XUI_*` environment variables.
- The compiled `firehawk-vpn` binary reads `/opt/firehawk-vpn`, `/etc/firehawk-vpn`, `/var/lib/firehawk-vpn/firehawk.db`, and `FIREHAWK_*` — so the current binary and current installer/updater/Docker/CI **actively contradict each other**.
- The in-panel self-updater (`internal/web/service/panel/panel.go`) downloads and executes upstream `https://raw.githubusercontent.com/MHSanaei/3x-ui/main/update.sh` without signature/checksum verification while passing `FIREHAWK_*` env vars that `update.sh` ignores.
- **No automated Nginx reverse proxy setup, no firewall provisioning, no rollback on failed install/update, and no published Firehawk release artifacts** exist in this repo.
- **Three High-severity reseller/runtime security gaps** remain: reseller billing/quota bypasses in `UpdateClient`/`CreateClient`/`CalculateClientCostCents`, the upstream unverified self-updater, and silent TLS fail-open to plaintext HTTP.
- **Smart Direct, Over-Tun, and native Multi-domain do not exist** in this codebase (zero source matches in `internal/` or `frontend/src/`).

**Bottom line:** The fastest safe path to a working Linux VPS release does **not** require rewriting the Go/React/Xray core. It requires building the missing **release, installer, updater, TLS/Nginx, CLI, CI, and security-hardening layer** around the already-working `firehawk-vpn` binary, then proving it end-to-end on a clean Ubuntu 22.04/24.04 VPS with a real running `xray` process.

---

## 2. Current Repository State

Verified directly via read-only Git commands:

| Property | Value |
|---|---|
| Active branch | `main` |
| `HEAD` commit | `e34f8a57de4e1f366707ec34882168343dc4ab8a` (`e34f8a5`) |
| `HEAD` subject | `feat(reseller): add admin management and reseller portal` |
| Git tags | *(none)* |
| Git remotes | *(none configured)* |
| Protected repos | `H:\Hogwarts\firehawk-vpn` (clean), `H:\Hogwarts\firehawk-vpn-installer` (clean), `H:\Hogwarts\3x-ui-main` (untouched, no `.git`) |

### Commit History (all local)
| Commit | Branch / Checkpoint | Summary |
|---|---|---|
| `e34f8a5` | `HEAD -> main`, `m5b4-baseline`, `m5b4-2-baseline`, `m5b42-baseline` | `feat(reseller): add admin management and reseller portal` |
| `f7ed48d` | `m5b3-baseline` | `feat(reseller): implement native reseller backend foundation` |
| `bf76b06` | `m5b2-baseline-bf76b06` | `chore(branding): remove sponsor slots, Sanaei links, and remaining blue chart tokens (Milestone 5A)` |
| `5ed8b9e` | `m5-baseline-5ed8b9e` | `feat(frontend): rebrand React UI, theme, dynamic RTL, assets, and 14 locales for Firehawk VPN Next (Milestone 4)` |
| `d803684` | `m4-baseline-d803684` | `feat(core): implement Firehawk VPN Next runtime identity, paths, env namespace, and least-privilege systemd unit` |
| `c416413` | — | `chore(import): import unmodified MHSanaei/3x-ui main @ 3aea3db9` |

### Working-Tree Status (Uncommitted — Preserved Intact)
- **Modified (10 files):**
  - `frontend/src/api/reseller.ts`
  - `frontend/src/pages/reseller-portal/ResellerPortalPage.tsx`
  - `frontend/src/pages/resellers/ResellersPage.tsx`
  - `frontend/src/test/reseller-ui.test.tsx`
  - `internal/database/db.go`
  - `internal/database/model/reseller.go`
  - `internal/web/controller/reseller.go`
  - `internal/web/controller/reseller_test.go`
  - `internal/web/service/reseller.go`
  - `internal/web/service/reseller_test.go`
- **Untracked (2 files):**
  - `internal/web/service/reseller_multinode_test.go`
  - `internal/web/service/reseller_runtime.go`
- **Note:** `internal/web/dist/` is empty in this checkout because `dist/` is in `.gitignore` and built at compile time via `make build-fe`.

### TODO / FIXME / HACK / XXX Inventory
- `internal/` non-test Go files: **0**
- `internal/` test Go files: **1** (`internal/sub/external_remark_test.go:11`, test fixture string `pbk=XXX`)
- `frontend/src/` (excluding `test/` and `generated/`): **2** (`frontend/src/schemas/protocols/outbound/vless.ts:18` `TODO`, `frontend/src/lib/xray/forms/transport/FinalMaskForm.tsx:153` comment mentioning `stub`)

---

## 3. Architecture Assessment

### Actual Stack
- **Backend:** Go `1.27.5` (`go.mod:3`), Gin `v1.12.0`, GORM `v1.31.2`, SQLite (`go-sqlite3 v1.14.55`), PostgreSQL (`pgx/v5 v5.13.0`), embedded Xray-core module dep (`v1.260327.1-0.20261109052709-676eaf66f8f0`), AmneziaWG (`amneziawg-go/v3`), OpenVPN (`openvpn-go`), Telegram (`telego`), MCP (`go-sdk`).
- **Frontend:** React `19.3.1`, Ant Design `6.7.4`, Vite `8.4.4`, React Router `8.5.5`, TanStack Query `5.108.7`, i18next `27.2.13`, Zod `4.6.7`, TypeScript `7.0.2`. Multi-entry build (`index.html`, `login.html`, `subpage.html`, `reseller.html`) embedded via `//go:embed all:dist` (`internal/web/web.go:61-62`).
- **Product Identity (`internal/config/`):**
  - `name` = `firehawk-vpn`
  - `product_version` = `2.0.0-dev`
  - `version` (core foundation) = `3.12.0`
  - `foundation_commit` = `3aea3db9`
  - Default Linux paths (`internal/config/config.go:155-311`): `/opt/firehawk-vpn`, `/etc/firehawk-vpn`, `/var/lib/firehawk-vpn/firehawk.db`, `/var/log/firehawk-vpn`, `/run/firehawk-vpn`, env files `/etc/firehawk-vpn/firehawk-vpn.env` & `/etc/default/firehawk-vpn`.
  - **Mismatch:** `GetPanelVersion()` (`config.go:104-113`) returns `GetBaseVersion()` (`3.12.0`), so `firehawk-vpn -v` prints `3.12.0` rather than `2.0.0-dev` unless a dev `buildCommit` is injected via `-ldflags`.

### Independence Breakdown

| Layer | Status | Details |
|---|---|---|
| Go binary & runtime paths | **Independent** | Uses `FIREHAWK_*`, `/opt/firehawk-vpn`, `/etc/firehawk-vpn`, `/var/lib/firehawk-vpn/firehawk.db`, `/var/log/firehawk-vpn`, `/run/firehawk-vpn`. Does not auto-copy `/etc/x-ui` (`config.go:313-316`). |
| Frontend UI & assets | **Mostly Independent** | HTML entries, manifest, Firehawk icons, Charcoal & Flame theme, dynamic RTL/LTR. Minor `3x-ui` leftovers in `endpoints.ts`, `OutboundsTab.tsx`, `openapi.json`, sponsor strings in 14 locales, and `window.X_UI_*` internal identifiers. |
| Systemd unit (`deploy/systemd/`) | **Independent (not installed by `install.sh`)** | Non-root `firehawk:firehawk`, `CAP_NET_BIND_SERVICE` only, no `CAP_DAC_OVERRIDE`. Optional `10-network-admin.conf.example`. |
| Reseller system | **Independent (native Go/React)** | Separate session namespace, ledger, audit log, operations, and per-target sync state. Zero Over-Panel dependency. |
| Installer / Updater / CLI menu | **Dependent on upstream `3x-ui`** | `install.sh`, `update.sh`, `x-ui.sh`, `x-ui.service.*`, `x-ui.rc` are 100% unmodified upstream `MHSanaei/3x-ui`. |
| In-panel self-updater & sponsors | **Dependent on upstream `3x-ui`** | `internal/web/service/panel/panel.go:44,440,442` fetches `MHSanaei/3x-ui`; `sponsor.go:65-66` fetches `MHSanaei/sponsors`. |
| Release / Docker / CI / Docs | **Dependent on upstream `3x-ui`** | `release.yml`, `docker.yml`, `Dockerfile`, `docker-compose.yml`, `.env.example`, `cloud-init.yaml`, `README.md`, `SECURITY.md`, `FUNDING.yml`, and `ci.yml` (`XUI_*` env drift). |
| External runtime binaries | **External download required** | Xray-core (`XTLS/Xray-core v26.11.9`), MTProto (`mhsanaei/mtg-multi`), geoip/geosite rules (`Loyalsoldier`, `FDeghy`, `runetfreedom`), AmneziaWG kernel modules (`scripts/install-amneziawg-kernel.sh`). |
| Internal naming / module path | **Inherited** | `go.mod:1` is `github.com/mhsanaei/3x-ui/v3`; session cookie `"3x-ui"` (`web.go:242`, `session.go:20`); `journalctl -u x-ui` (`server.go:1366`); Telegram test text `"✅ Test message from 3x-ui"` (`web.go:769`); `xui_awg%d` (`amneziawgkern/config.go:46`). |
| Over-Panel dependency | **None** | 0 code references to `over-panel` / `overpanel` in `internal/` or `frontend/src/`. |

### Can It Build Independently Today?
Yes — with Go `1.27.x`, CGO (`gcc`), Node.js (`.nvmrc`), and network access for Go/npm modules, `make build` builds the embedded Vite frontend into `internal/web/dist` and compiles the native `firehawk-vpn` binary without any external Firehawk repo or Over-Panel source. However, **no `Makefile` or CI target packages `firehawk-vpn` with `deploy/systemd/firehawk-vpn.service`, Xray binary, geo files, installer scripts, and checksums into a distributable Linux release archive.**

---

## 4. Feature Completion Matrix

Statuses distinguish **code existence** from **real runtime/Linux verification**.

### A. Core Application
| Capability | Status | Evidence & Notes |
|---|---|---|
| Admin auth & session management | COMPLETE (Code) / PARTIAL (Security) | Bcrypt (`internal/util/crypto/crypto.go:12-20`), random first-boot creds (`internal/database/db.go:1580-1594`), `LoginEpoch`, CSRF, login rate limiter. Caveat: password/username change silently disables 2FA (`internal/web/service/panel/user.go:131-159`). |
| Admin TOTP (2FA) | COMPLETE (Code) | `LoginPage.tsx:57-78`, `TwoFactorModal.tsx`, `SecurityTab.tsx:298-337`, `/getTwoFactorEnable`. |
| API bearer tokens | COMPLETE (Code) | SHA-256 stored, 48-char random, scoped (`monitor`/`node-sync`/`node-admin`/`admin`), expiry (`api_token.go`, `api.go:108-226`). Missing rate limit on invalid bearer lookups. |
| Admin dashboard & server stats | COMPLETE (Code) | `IndexPage`, `web.go`, `server.go`. System journal viewer broken on Firehawk unit (`server.go:1366` hardcodes `journalctl -u x-ui`). |
| Client CRUD, bulk ops, quotas, expiry | COMPLETE (Code) / UNTESTED (Real Linux) | `client_crud.go`, `client_bulk.go`, `client_inbound_apply.go`, `client_link.go`. Verified via unit/SQLite tests; not live-verified on clean Firehawk VPS. |
| Inbound / Outbound / Routing management | COMPLETE (Code) / UNTESTED (Real Linux) | `inbound*.go`, `outbound_subscription.go`, `xray_setting*.go`, `XrayPage`. |
| Subscriptions, QR codes, client app formats | COMPLETE (Code) | `internal/sub/` (Happ, Incy, Loon, Shadowrocket, JSON, MASQUE, HWID limits, balancers) + `subpage.html` / `SubPage.tsx`. |
| Multi-language (14 locales) & RTL/LTR | PARTIAL | 14 bundles in `internal/web/translation/`, dynamic `dir` for `fa-IR`/`ar-EG` (`react.ts:11-24`, `AntdRootConfig.tsx:9-13`). Gaps: 2 `3X-UI` sponsor strings remain per locale (lines ~2880/2885); Reseller pages hardcode English and bypass `t(...)`. |
| Responsive frontend & PWA | PARTIAL | Responsive layouts & Firehawk manifest/icons complete. `frontend/public/service-worker.js:1-9` has an empty `fetch` listener (installable only, no offline cache). |
| Sidebar Docs button | MISSING (Disabled) | `frontend/src/layouts/AppSidebar.tsx:178` hardcodes `const docsUrl = '';` — always renders `null`. |
| White-label / custom branding engine | MISSING | Zero matches for `whiteLabel`, `customLogo`, `customCss`, `panelTitle`, `webTitle` across `frontend/src/` and `internal/web/`. Only subscription `subTitle`/`subSupportUrl`/`subAnnounce` exist. |
| In-panel self-update (`PanelUpdateModal`) | BLOCKED | `internal/web/service/panel/panel.go:44,440,442` points to `MHSanaei/3x-ui` and passes `FIREHAWK_*` to `update.sh` (which expects `XUI_*`). Fails under non-root `firehawk-vpn.service`. |
| Sponsors page | PARTIAL (Upstream) | Slots removed from Login/Dashboard, but `/sponsors` still queries `MHSanaei/sponsors` (`internal/web/service/panel/sponsor.go:65-66`). |
| Telegram / Discord / WeChat / Email notifiers | COMPLETE (Code) / UNTESTED (Runtime) | `tgbot/` (25 files), `discord/` (4), `wechat/` (4), `email/` (2). Minor branding leaks: `"✅ Test message from 3x-ui"` (`web.go:769`), `discord.go:23`, `wechat.go:118-208`. |

### B. VPN Runtime
| Capability | Status | Evidence & Notes |
|---|---|---|
| Xray installation (automated for Firehawk) | MISSING | `install.sh` installs Xray into `/usr/local/x-ui/bin`, not `/opt/firehawk-vpn/bin`. In-panel updater (`server.go:973-974`) downloads from `XTLS/Xray-core` at runtime. |
| Xray config generation, preflight, atomic write | COMPLETE (Code) / UNTESTED (This Audit) | `internal/xray/process.go:1158-1353`, mode `0600`, fsync, OpenVPN `stdin:`. Repo has `make xray-e2e` (14 test files) but not run in this audit or on Firehawk VPS. |
| Xray gRPC API, hot diff & restart coalescing | COMPLETE (Code) / UNTESTED (This Audit) | `internal/xray/api.go`, `hot_diff.go`, `internal/web/service/xray.go` (`pendingXrayRestart`, `xrayApplySeq`, `xrayLastCompletedSeq`, `ApplyPendingRestart`). |
| Xray readiness & crash recovery | COMPLETE (Code) / UNTESTED (Real Linux) | `xray_readiness.go` (socket-to-PID verification, 15s poll), `xray_recovery.go`, `check_xray_running_job.go` (1s cron, backoff). |
| Xray orphan cleanup on Linux (`SIGKILL`) | MISSING | `internal/xray/process_other.go:7` is an empty stub (no `Pdeathsig` and no `/proc` stray reaper, unlike `mtproto/orphans_linux.go:29-53` and Windows `process_windows.go:21-67`). |
| Protocol support (VLESS, VMess, Trojan, SS, Hysteria2, WireGuard, TUIC, MTProto, MASQUE) | COMPLETE (Code) / UNTESTED (Real Linux) | `inbound_protocol.go:64-84`, `internal/tuic/`, `internal/mtproto/`, `client_wireguard*.go`. |
| OpenVPN | PARTIAL (Experimental) | `internal/openvpn/` gated behind `FIREHAWK_EXPERIMENTAL_OPENVPN`. |

### C. Node Management
| Capability | Status | Evidence & Notes |
|---|---|---|
| Registration, mTLS / cert pinning / encrypted token | PARTIAL | `model.Node`, `node_mtls.go`, `internal/crypto/nodetoken`. **Default `NODE_TOKEN_ENCRYPTION=off`** (`config.go:264-266`) stores node tokens in plaintext unless operator opts in. |
| Heartbeat / health monitoring | COMPLETE (Code) / UNTESTED (Real Linux) | `job/node_heartbeat_job.go` (5s cron, 32 workers, 4s timeout, debouncing, tree discovery). |
| Config sync, fencing & durable queues (delete/depletion/reset/retire) | COMPLETE (Code) / UNTESTED (This Audit) | `node_sync_authority.go`, `node_config_sync.go`, `node_client_delete_queue.go`, `node_depletion_queue.go`, `node_reset_queue.go`, `node_replica_retire.go`. Repo has `internal/nodee2e/` (19 files), broken in CI by `XUI_NODE_E2E_*` drift. |
| General per-mutation remote apply-ack ledger | PARTIAL | `ResellerOperationTarget` tracks per-target state for **reseller** ops, but upstream `NodeService` has no general out-of-band per-operation apply-ack ledger (only `config_dirty`/`config_dirty_at` and in-memory `ClientNodeApplyResponse`). |

### D. Reseller System
| Capability | Status | Evidence & Notes |
|---|---|---|
| Admin CRUD, suspension, reset, limits, audit logs | COMPLETE (Code + Tests) | `reseller.go`, `reseller_runtime.go`, `controller/reseller.go`, `ResellersPage.tsx`. Tested via Go `-race` + live Playwright. |
| Isolated session, CSRF rotation, login rate limit | COMPLETE (Code + Tests) | Separate `RESELLER_USER` session key, `Active`/`ExpiryTime`/`LoginEpoch` enforced, fresh CSRF returned on login. **Gaps:** logout doesn't set `MaxAge: -1` or bump `login_epoch` (`reseller_session.go:33-38`); login missing 16 KiB body limit & username cap. |
| Pricing, ledger, idempotency | PARTIAL (High Bug) | Atomic debits and ledger idempotency work, **but** `UpdateClient` allows free quota/expiry edits (`reseller_runtime.go:743-804`), `CreateClient` bills 0 months for `months:0` + explicit `expiryTime` and skips allocation limit for `quotaGB:0` (`:511-570`), and `CalculateClientCostCents` (`reseller.go:289-313`) clamps `int64` overflow to `0`. `scopedIdempotencyKey` (`:426-428`) truncates >128 bytes instead of rejecting. |
| Multi-node per-target sync tracking & reconcile | PARTIAL (Verified Mock/Unit) | `reseller_operation_targets` + `ReconcileOperation` verified in `TestResellerMultiNodeSyncHardening` (8/8 scenarios, `-race`). Live remote ack awaits upstream `NodeService` per-op ack ledger. |
| Reseller TOTP / MFA | MISSING | `TotpSecret`/`TotpEnabled` columns exist (`model/reseller.go:14-15`) but no enroll/verify endpoints or UI exist (explicitly marked unavailable in UI). |
| Reseller i18n (RTL/fa-IR labels) | PARTIAL | `dir="rtl"` switches correctly, but copy in `ResellersPage.tsx` and `ResellerPortalPage.tsx` is hardcoded English (bypasses `t(...)`). |
| Reseller password change / self-service profile | PARTIAL | Admin can reset passwords; check `ResellerPortalPage` — no TOTP; `DeleteClient` (`reseller_runtime.go:1060-1135`) lacks redundant service-level active/expiry check (gated at HTTP layer). |

### E. Advanced Networking Features
| Capability | Status | Evidence & Notes |
|---|---|---|
| AmneziaWG (userspace & kernel mode) | COMPLETE (Code) / UNTESTED (Real Linux) | `internal/amneziawg`, `amneziawgkern`, `amneziawgnet`, `scripts/install-amneziawg-kernel.sh` (embedded in `main.go:830`). Kernel mode requires root + DKMS + `10-network-admin.conf.example`. |
| Fail2ban / IP limit | PARTIAL | Backend `server.go:251-293` & `check_client_ip_job.go` exist, **but** non-root `firehawk` service lacks `/etc/fail2ban` & `fail2ban-client` privileges without a root helper/socket group. `x-ui.sh` still sets up `3x-ipl` jail for `x-ui`. |
| WireGuard kernel TUN | COMPLETE (Code) / UNTESTED (Real Linux) | Requires opt-in `deploy/systemd/10-network-admin.conf.example` (`CAP_NET_ADMIN`, `/dev/net/tun`, `/proc/sys/net`). |
| Smart Direct | MISSING | 0 matches in `internal/` and `frontend/src/`. |
| Over-Tun | MISSING | 0 matches in `internal/` and `frontend/src/`. |
| Multi-domain (native) | MISSING | Only legacy migration `inbound_migration.go:248`. |

---

## 5. Linux Installation Gap Analysis

Comparison between the intended command (`curl -fsSL https://YOUR-DOMAIN/install.sh | sudo bash`) and the actual repository today:

| Installer Step | Current State | Exact Gap / File |
|---|---|---|
| 1. Detect Linux distro & arch | Upstream exists (`install.sh:28-39`) | Supports `amd64`/`arm64`/etc. and Debian/Ubuntu/RHEL/Arch/Alpine — must be forked/retargeted to Firehawk. |
| 2. Check CPU, RAM, disk, ports, root | Partial | Root check exists; no systematic disk/RAM/port-conflict preflight before mutating system. |
| 3. Install required system packages | Upstream exists | Installs curl/tar/socat/etc.; does **not** install Nginx or Certbot. |
| 4. Download Firehawk release | **MISSING / WRONG** | `install.sh:2286-2385` downloads `MHSanaei/3x-ui` `x-ui-linux-<arch>.tar.gz`. No Firehawk release archive or public URL is produced by `release.yml`. No GPG/cosign signature (only `.sha256` sidecar from same origin). |
| 5. Install Xray runtime | Wrong path | Installs into `/usr/local/x-ui/bin`, not `/opt/firehawk-vpn/bin`. |
| 6. Create Firehawk directories | **MISSING** | Creates `/usr/local/x-ui`, `/etc/x-ui`, `/var/log/x-ui` — binary expects `/opt/firehawk-vpn`, `/etc/firehawk-vpn`, `/var/lib/firehawk-vpn`, `/var/log/firehawk-vpn`, `/run/firehawk-vpn`. |
| 7. Create `firehawk:firehawk` user/group | **MISSING** | Never creates a dedicated system user; runs everything as `root`. |
| 8. Set least-privilege ownership/perms | **MISSING** | `update.sh:675` runs `chown -R root:root`; `install.sh` never configures `0750`/`0640` for `firehawk:firehawk` or `/etc/firehawk-vpn/certs/`. |
| 9. Initialize SQLite database | Wrong path | `install.sh:1799` expects `/etc/x-ui/x-ui.db`; binary initializes `/var/lib/firehawk-vpn/firehawk.db`. |
| 10. Generate secrets & keyring | Partial | Binary auto-generates random first-start admin creds and session secret, **but** `NODE_TOKEN_ENCRYPTION` is left `off` and no `/etc/firehawk-vpn/node_token_key.json` is generated. |
| 11. Configure `FIREHAWK_*` env file | **MISSING / WRONG** | Writes `/etc/default/x-ui` with `XUI_*` vars (`install.sh:2065-2071`); binary reads `/etc/firehawk-vpn/firehawk-vpn.env` or `/etc/default/firehawk-vpn` with `FIREHAWK_*` vars. |
| 12. Install frontend assets | Embedded | Assets are embedded in `firehawk-vpn` binary via `//go:embed all:dist` (requires `make build-fe` before `go build`). |
| 13. Install `firehawk-vpn.service` | **MISSING / WRONG** | Installs upstream `x-ui.service.*` (`root`, `CAP_DAC_OVERRIDE`). Does **not** install `deploy/systemd/firehawk-vpn.service` (also note `SystemCallFilter=@system-service` hazard on systemd < 239). |
| 14. Configure Nginx reverse proxy | **MISSING** | Neither `install.sh` nor `x-ui.sh` installs or configures Nginx (only text hints and `--reloadcmd` presets). |
| 15. Obtain & renew TLS certs | **INCOMPATIBLE** | Uses `acme.sh` writing `0600` keys to `/root/cert/<domain>/` (`install.sh:1314`). Non-root `firehawk-vpn.service` has `ProtectHome=yes` and **no `CAP_DAC_OVERRIDE`**, so it **cannot read** `/root/cert/...`. Must install certs into `/etc/firehawk-vpn/certs/` (`root:firehawk 0640`) via deploy hook. |
| 16. Firewall rules (`ufw`/`nftables`) | **MISSING** | `install.sh` does not configure firewall rules. `x-ui.sh:1856-1857` manual helper hardcodes `2053`/`2096`. |
| 17. Start & verify service health | Wrong unit | Targets `x-ui.service` instead of `firehawk-vpn.service`; no post-install health probe against `/panel/` or login endpoint. |
| 18. Non-interactive & safe re-run | Partial / Unsafe | `XUI_NONINTERACTIVE=1` exists, needs `FIREHAWK_*` rename. `install.sh:2463` runs `rm -rf ${xui_folder}` **before** extracting/verifying the new archive. |
| 19. CLI & uninstall | Wrong unit | `/usr/bin/x-ui` (`x-ui.sh`) manages/uninstalls `x-ui` only, not `firehawk-vpn` user/dirs/service. |
| 20. Restricted-network / offline install | **MISSING** | No mirror/offline bundle mode documented or implemented beyond `XUI_UPDATE_PROXY`. |

**Manual actions an admin would still have to perform today** if they compiled `firehawk-vpn` themselves:
Create `firehawk` user/group, create 5 directories with `0750` perms, place `firehawk-vpn` + `xray-linux-*` + geo files in `/opt/firehawk-vpn/bin`, write `/etc/firehawk-vpn/firehawk-vpn.env`, install `deploy/systemd/firehawk-vpn.service`, install and configure Nginx + TLS + `root:firehawk 0640` deploy hook, open firewall ports, run `firehawk-vpn setting ...`, enable/start systemd unit, and configure logrotate + backup cron + fail2ban helper.

---

## 6. Runtime and Networking Gap Analysis

1. **No verified real Xray lifecycle on Firehawk Linux layout:** The Go code (`internal/xray/` + `internal/web/service/xray.go`) is mature, with preflight `-test`, atomic `0600` config writes, socket-to-PID readiness checks, gRPC peer verification, hot diffing, and crash recovery. However, **zero end-to-end runs** have executed the Firehawk binary + `firehawk-vpn.service` + real `xray` process on a clean Linux VPS.
2. **Linux Xray orphan risk:** `internal/xray/process_other.go:7` has an empty `attachChildLifetime(_ *exec.Cmd) {}`. If `firehawk-vpn` is `SIGKILL`'d or OOM-killed on Linux, `xray` can remain running and hold inbound ports (unlike Windows Job Objects and `mtproto/orphans_linux.go`).
3. **Hardcoded `journalctl -u x-ui`:** `internal/web/service/server.go:1366,1374` breaks the in-panel system log viewer under `firehawk-vpn.service`.
4. **Privilege boundary gaps under non-root `firehawk-vpn.service`:**
   - `fail2ban-client` calls (`db.go:2018`, `server.go:289`, `check_client_ip_job.go:506`) require a scoped root helper/socket group (`firehawk-vpn-ctl`), not yet built.
   - Kernel-mode AmneziaWG (`install-awg-kernel`) and WireGuard TUN / TPROXY require `deploy/systemd/10-network-admin.conf.example` and manual root DKMS installation.
   - In-panel self-update cannot execute privileged updates under `NoNewPrivileges=yes` + `ProtectSystem=strict` without a root-owned helper (`/usr/local/libexec/firehawk-vpn-update` via `systemd-run`/polkit, deferred in `deploy/systemd/PRIVILEGE_MATRIX.md`).
5. **Multi-node acknowledgement gap:** While Phase 5B.4.3 hardened reseller operations with `reseller_operation_targets` so local reloads never clear pending/failed remote nodes, upstream `NodeService` still lacks a **general durable per-operation apply-ack ledger**. Remote client mutations not synchronously acknowledged as `"applied"` by `TrackNodeApplies()` remain honestly stuck in `queued` during default reconciliation.
6. **Missing planned networking modules:** Smart Direct, Over-Tun, and native Multi-domain do not exist in this repository. (If required from the legacy Over-Panel/Firehawk repo, they must be ported as separate, scoped Go integrations.)

---

## 7. Database and Data Safety

### Strengths Verified
- Default SQLite mode: `WAL`, `busy_timeout=10000`, `synchronous=FULL`, `_txlock=immediate`, `0700` dir / `0600` file permissions (`internal/database/db.go`).
- PostgreSQL supported (`FIREHAWK_DB_TYPE=postgres`, `FIREHAWK_DB_DSN`) with retry backoff, `MaintenanceLease` flock + PG advisory locks (`internal/database/maintenance.go`), and `LockPostgresWriter` + `40001` retry.
- `BackupSQLite` / `RestoreSQLite` (`db.go:3898`, `dump_sqlite.go:153`) disable `ATTACH`/`VACUUM INTO` (`SQLITE_LIMIT_ATTACHED=0`); panel restore pauses/drains DB work, checks listener collisions, and keeps a `.backup` fallback (`server.go:1731-1865`).
- Reseller schema is additive (`resellers`, `reseller_clients`, `reseller_ledger`, `reseller_audit_logs`, `reseller_operations`, `reseller_operation_targets`), coexisting cleanly with existing 3x-ui tables.

### Risks & Gaps
1. **No foreign-key enforcement in SQLite:** `db.go:3573` sets `DisableForeignKeyConstraintWhenMigrating: true` and `openDB` (`db.go:3615-3622`) never sets `PRAGMA foreign_keys=ON`. Only 1 GORM `foreignKey` tag exists across `internal/database/model/`. Reseller tables rely solely on application transactions for referential integrity.
2. **Forward-only migrations (no down-migrations):** Rollback across schema changes requires restoring a verified pre-upgrade DB backup taken **before** migration ran.
3. **Destructive installer/updater:** `install.sh:2463` and `update.sh:607-631` delete old binaries/files before extracting and verifying the new tarball — leaving the host broken on extraction failure.
4. **No automated backup encryption or retention schedule:** Backups sent via Telegram/Discord (`tgbot_report.go:108-137`, `discord/report.go:171-190`) are unencrypted raw DBs containing bcrypt hashes, session secret, TLS/mTLS private keys, bot tokens, SMTP/LDAP passwords, client UUIDs, and plaintext node API tokens (when `NODE_TOKEN_ENCRYPTION=off`).
5. **No automated pre-upgrade backup hook** wired into a Firehawk `update.sh`.
6. **Direct `BackupSQLite` callers** don't enforce `chmod 0600` (`db.go:3898`); safe today only because `server.go:1744` uses a `0700` temp dir and systemd sets `UMask=0077`.
7. **Legacy `/etc/x-ui/x-ui.db` migration tool:** Intentionally not auto-copied (`config.go:313-316`), and no dedicated Firehawk migration script exists in this repo yet.

---

## 8. Security and Reliability Findings (Ranked by Severity)

| Sev | Finding | Location |
|---|---|---|
| **HIGH** | **Reseller billing & quota bypass:** `UpdateClient` allows raising `quotaGB`/`expiryTime` for `$0` and ignores `TotalQuotaBytes` in default `"usage"` mode; `CreateClient` with `months:0` + explicit `expiryTime` bills 0 months and `quotaGB:0` escapes allocation limit; `CalculateClientCostCents` / `RenewClient` clamp `int64` overflow `< 0` to `0`. | `internal/web/service/reseller_runtime.go:511-570, 743-804, 940-944`; `reseller.go:289-313` |
| **HIGH** | **Unverified remote script execution & upstream hijack:** In-panel self-updater downloads `MHSanaei/3x-ui/main/update.sh` with no checksum/signature verification and executes it via `systemd-run`/`bash -lc`. | `internal/web/service/panel/panel.go:44, 250-290, 381-424, 439-443` |
| **HIGH** | **Silent TLS fail-open to plaintext HTTP:** If `tls.LoadX509KeyPair` fails when certs are configured, server logs an error and starts plaintext HTTP (session cookie loses `Secure`). Default empty cert paths also serve HTTP. | `internal/web/web.go:652-681, 235` |
| **MED** | **Unencrypted DB backups over Telegram/Discord** expose all secrets, private keys, and credentials. | `server.go:1731-1865`; `tgbot_report.go:108-137`; `discord/report.go:171-190` |
| **MED** | **Plaintext secrets in `settings` table & `NODE_TOKEN_ENCRYPTION=off` default.** | `setting.go:66-293`; `config.go:264-266`; `nodetoken.go:42-53` |
| **MED** | **Reseller logout does not expire cookie (`MaxAge: -1`) or bump `login_epoch`** — copied cookies remain valid until `sessionMaxAge` (6h). | `internal/web/session/reseller_session.go:33-38`; `controller/reseller.go:455-458` |
| **MED** | **Admin password/username change silently disables 2FA** without requiring current TOTP or password, and has no minimum password length. | `internal/web/service/panel/user.go:131-159` |
| **MED** | **No rate limiting on API bearer token auth** (unbounded DB lookups on invalid tokens). | `internal/web/controller/api.go:58-104` |
| **MED** | **SQLite `foreign_keys` disabled** at runtime and during migrations. | `internal/database/db.go:3573, 3615-3622` |
| **MED** | **Reseller TOTP/MFA is dead schema** (`TotpSecret`/`TotpEnabled` unused). | `internal/database/model/reseller.go:14-15`; `controller/reseller.go:423-453` |
| **MED** | **`Dockerfile` runs as root, uses unpinned `FROM alpine`, and sets `XUI_*` env vars ignored by binary.** | `Dockerfile:37, 67-74` |
| **LOW** | No-op `<`/`>`/`&` entries in `jsEscape` (low current risk, fragile if untrusted values ever enter `serveDistPage`). | `internal/web/controller/dist.go:122-130` |
| **LOW** | Timing side-channel on unknown username in admin `CheckUser` and reseller `Authenticate` (no dummy bcrypt). | `panel/user.go:62-64`; `service/reseller.go:386-388` |
| **LOW** | Reseller login lacks 16 KiB body cap and username length cap; 502 responses return raw `err.Error()`. | `controller/reseller.go:387, 423-453, 544-657` |
| **LOW** | `scopedIdempotencyKey` truncates >128-byte keys instead of rejecting; `DeleteClient` lacks redundant service-level active/expiry check. | `reseller_runtime.go:426-428, 1060-1135` |
| **LOW** | Bare IPv6 Host bug in `DomainValidatorMiddleware` (`strings.LastIndex(host, ":")` breaks `[::1]`). | `internal/web/middleware/domainValidator.go:20-23` |
| **LOW** | Leading `-` not rejected in `sni` passed to `xray tls ech --serverName` (no shell, arg-injection hardening only). | `internal/web/service/server.go:3263` |
| **LOW** | Signed (unencrypted) session cookie; explicit `MinVersion: tls.VersionTLS12` omitted in `web.go:655-657`. | `internal/web/web.go:230-242, 655-657` |
| **LOW** | N+1 queries in `ListResellers` / `computeResellerTrafficUsed`. | `internal/web/service/reseller.go:436-453, 718-732` |
| **LOW** | `SystemCallFilter=@system-service` directly in `firehawk-vpn.service` can fail on systemd < 239. | `deploy/systemd/firehawk-vpn.service:61` |
| **LOW** | `updateSetting` CLI (`main.go:410-462`) returns `nil` even when individual setters fail. | `main.go:410-462` |

### Verified Protections (Confirmed in Code)
- `bcrypt.DefaultCost` password hashing; `crypto/rand` tokens/credentials/first-boot admin user (`EnsureFirstUser`).
- Session cookies: `HttpOnly`, `SameSite: Lax`, `Secure: directHTTPS`, `s.Clear()` on login (rotates CSRF), `LoginEpoch` checked per request, constant-time CSRF compare.
- Reseller isolation: separate `RESELLER_USER` session key, server-side ownership filters, atomic balance debit (`WHERE balance_cents + ? >= ?`), `sanitizeAuditDetails`, `json:"-"` on sensitive fields.
- Login rate limiter: 5 failures / 5m per `(ip, username)` (15m cooldown), 25 IP-wide, capped at 10,000 entries, applied to both admin and reseller logins.
- SSRF guard (`netsafe.SSRFGuardedDialContext`) on direct outbound sub fetches, cert pin probes, and reality scan; CSP with per-request nonce; `X-Frame-Options: DENY`; `nosniff`; `Referrer-Policy: no-referrer`; LDAP filter escaping; WebSocket `Origin` check; SQLite `WAL` + `SQLITE_LIMIT_ATTACHED=0` on restore.
- Least-privilege `deploy/systemd/firehawk-vpn.service`: non-root `firehawk:firehawk`, `CAP_NET_BIND_SERVICE` only, no `CAP_DAC_OVERRIDE`, `NoNewPrivileges=yes`, `ProtectSystem=strict`, `UMask=0077`.

---

## 9. Build and Release Readiness

| Item | Status | Exact Blocker |
|---|---|---|
| Go + React local build (`make build`) | READY | Works locally with Go 1.27.x, CGO, Node. |
| Version stamping (`-ldflags`) | PARTIAL | `Makefile:97-104` and `Dockerfile:31` omit `-X .../config.buildCommit` / `buildDate`; `-v` prints `3.12.0` instead of `2.0.0-dev`. |
| Linux AMD64 / ARM64 release packaging | **BLOCKED** | `.github/workflows/release.yml` packages `x-ui`, `x-ui.service.*`, `x-ui.sh` into `x-ui-linux-<arch>.tar.gz` — not `firehawk-vpn`, `deploy/systemd/firehawk-vpn.service`, or Firehawk installer/CLI. |
| Cryptographic release signing | **MISSING** | Only `.sha256` sidecars uploaded to the same GitHub release; no minisign/cosign/GPG signature verification. |
| CI test pipeline health | **BROKEN (Env Drift)** | `.github/workflows/ci.yml:122-123, 678, 1093-1096, 1135` still exports `XUI_DB_TYPE`, `XUI_DB_DSN`, `XUI_TEST_PG_DSN`, `XUI_NODE_E2E_*` while Go reads `FIREHAWK_*`. |
| Root script regression tests | **DRIFTED** | `scripts_base_path_test.go`, `scripts_fail2ban_test.go`, `scripts_menu_base_path_test.go` test legacy `x-ui` / `3x-ipl` / `XUI_*`. |
| Docker distribution | **BROKEN (Env Drift)** | `Dockerfile`, `DockerInit.sh`, `DockerEntrypoint.sh`, `docker-compose.yml`, `docker.yml` target `hsanaeii/3x-ui`, `x-ui`, `/etc/x-ui`, `XUI_*`, and root user. |
| Public distribution channel | **NOT WIRED** | This repo has no remotes and no release tags; public installer repo (`firehawk-vpn-installer`) is separate and untouched in this audit. |

### GPL-3.0 & Attribution Compliance
- `LICENSE` (GPL-3.0, 674 lines) and `docs/LICENSE` are present verbatim.
- `UPSTREAM.md` accurately documents provenance (`MHSanaei/3x-ui` @ `3aea3db9`) and Milestones 3 & 4, **but is missing GPL-3.0 §5(a) modification notices for commits `bf76b06`, `f7ed48d`, and `e34f8a5`** (and the pending Phase 5B.4.2/5B.4.3 changes once committed).
- Stale upstream metadata to clean up: `SECURITY.md:16` (routes vulns to `ho3ein.sanaei@gmail.com`), `.github/FUNDING.yml`, `README.md`, `media/3x-ui-*.png` + `donation-button-black.svg`, `.oss-scanner/*`, `deploy/README.md`, `deploy/cloud-init/*`, `deploy/marketplace/hetzner/README.md`, `.env.example`, and 2 sponsor strings per locale in `internal/web/translation/*.json`.
- **Corresponding source obligation:** Any public binary/installer distribution of modified GPL-3.0 code must provide access to the exact corresponding modified source code (including reseller backend/frontend) under GPL-3.0 to recipients of the binary.
- Transitive Go/npm license scan was **not** executed during this audit.

---

## 10. Missing Tests & Current Verification Classification

Repository contains **980 `*_test.go` files**, **103 Vitest unit files**, **177 Vitest component files**, and **54 Storybook Chromium stories** (`@vitest/browser-playwright`).

| Capability | Unit | Integration (SQLite/PG) | Browser (Mocked) | Real Xray Runtime | Clean Linux VPS |
|---|---|---|---|---|---|
| Reseller CRUD, ledger, isolation, multi-node target model | Yes | Yes (SQLite, `-race`) | Yes (`reseller-ui.test.tsx`) + live Go/SQLite Playwright (14/14, prior run) | **Not verified** | **Not verified** |
| Core Xray hot reload, API, config preflight | Yes | Yes | N/A | Suite exists (`make xray-e2e`, 14 files) — **not run in this audit** | **Not verified** |
| Master ↔ Node sync, mTLS, queues | Yes | Yes (SQLite; PG CI env drifted) | N/A | Harness exists (`make node-e2e`, 19 files) — **not run in this audit** | **Not verified** |
| Admin UI, Login, Sub page, RTL | Yes | N/A | Yes (Storybook + Vitest; no visual RTL diff suite) | **Not verified** | **Not verified** |
| Fresh `curl \| sudo bash` install (Ubuntu 22.04/24.04, amd64/arm64) | N/A | Legacy `x-ui` smoke only | N/A | **Not verified** | **MISSING** |
| Nginx + Let's Encrypt TLS + `0640 root:firehawk` deploy hook + renewal | N/A | N/A | N/A | **Not verified** | **MISSING** |
| Reboot persistence, `SIGKILL` orphan Xray check, crash restart | N/A | N/A | N/A | **Not verified** | **MISSING** |
| Real VPN client connectivity (VLESS/VMess/Trojan/REALITY) & traffic metering | N/A | N/A | N/A | **Not verified** | **MISSING** |
| Backup → destructive upgrade → rollback / restore to clean host | N/A | Partial (unit) | N/A | **Not verified** | **MISSING** |

---

## 11. Prioritized Remaining Work

### P0 — Critical Blockers for a Working Linux Installation
1. **Firehawk Release Packaging (`release.yml` + `Makefile`)**: Build and package `firehawk-vpn` (AMD64 + ARM64, static musl/CGO), `deploy/systemd/firehawk-vpn.service`, `10-network-admin.conf.example`, `xray-linux-*`, `mtg-linux-*`, geo data, Firehawk CLI wrapper, `.sha256` checksums, and cryptographic signatures (minisign/cosign). Stamp version/commit via `-ldflags`.
2. **Firehawk `install.sh` (Clean VPS Bootstrap)**: Fork/replace upstream `install.sh` to create `firehawk:firehawk`, create `/opt/firehawk-vpn`, `/etc/firehawk-vpn` (+ `certs/`), `/var/lib/firehawk-vpn`, `/var/log/firehawk-vpn`, `/run/firehawk-vpn` with `0750`/`0640` perms, write `/etc/firehawk-vpn/firehawk-vpn.env` (`FIREHAWK_*`), enable `NODE_TOKEN_ENCRYPTION=required` with generated keyring, install `firehawk-vpn.service` (moving `SystemCallFilter` to a systemd-version-gated drop-in), install pinned Xray into `/opt/firehawk-vpn/bin`, configure firewall option, support atomic extract + backup-before-replace (no `rm -rf` before extract), non-interactive mode, and post-install health probe.
3. **Automated Nginx + TLS Setup (Non-Root Compatible)**: Add optional automated Nginx reverse proxy (WebSocket, API, sub, reseller portal, security headers) and ACME/Certbot setup installing certs into `/etc/firehawk-vpn/certs/` with `chown root:firehawk && chmod 0640` + renewal deploy hook (avoid `/root/cert/` because `ProtectHome=yes` and no `CAP_DAC_OVERRIDE`).
4. **Fix Self-Updater & Build Firehawk `update.sh` + Rollback**: Point `internal/web/service/panel/panel.go` to Firehawk's own release repo & signed manifest (or disable in-panel auto-update until `/usr/local/libexec/firehawk-vpn-update` root helper exists). Make `update.sh` preserve `bin/` + DB, take a verified pre-upgrade backup, extract atomically into a staging dir, verify binary/health, and auto-rollback the previous binary on failure.
5. **Fix High-Severity Reseller Billing & Quota Bypasses + TLS Fail-Open**: Enforce server-side billing/quota checks in `UpdateClient`, reject/price explicit `expiryTime` and unlimited `quotaGB=0` in `CreateClient`, add overflow-safe arithmetic in `CalculateClientCostCents`/`RenewClient`, and fail closed (or clearly gate) when configured TLS certs fail to load in `internal/web/web.go:652-681`.

### P1 — Critical Blockers for Actual VPN Functionality & Operations
6. **Linux Xray Orphan Protection**: Implement `Pdeathsig` (Linux) in `internal/xray/process_other.go` (or `/proc` stray reaper mirroring `mtproto/orphans_linux.go`) so `SIGKILL` of `firehawk-vpn` cannot leave orphaned `xray` holding ports.
7. **Fix `journalctl -u x-ui` & Firehawk CLI (`firehawk-vpn.sh`)**: Update `server.go:1366,1374` to `-u firehawk-vpn`; replace `x-ui.sh` with a Firehawk CLI handling status/start/stop/restart/logs/backup/restore/update/uninstall cleanly for `firehawk-vpn.service`.
8. **Run & Fix `make xray-e2e`, `make node-e2e`, and CI `FIREHAWK_*` Drift**: Update `.github/workflows/ci.yml` (`FIREHAWK_DB_*`, `FIREHAWK_NODE_E2E_*`) and run real Xray + real multi-node E2E suites.
9. **Fix `updateSetting` CLI Exit Code**: Return non-zero from `main.go:410-462` when a setting update fails so installers can rely on exit codes instead of stdout grepping.
10. **Clean VPS End-to-End Verification**: Execute full Ubuntu 22.04/24.04 (AMD64 + ARM64) test matrix: install, admin login, TLS/Nginx, create real VLESS/REALITY client, verify tunnel connectivity + traffic accounting, reseller lifecycle, reboot, `SIGKILL` recovery, backup/restore, upgrade, rollback, uninstall.

### P2 — Important Product & Commercial Functionality
11. **Reseller Security Hardening**: Expire cookie (`MaxAge: -1`) and bump `login_epoch` on logout; implement Reseller TOTP enrollment/verification; add login 16 KiB body cap + username length cap + dummy bcrypt; sanitize 502 error strings; reject >128-byte idempotency keys; enforce active/expiry in `DeleteClient`.
12. **General Multi-Node Per-Op Apply-Ack Ledger**: Add durable per-operation acknowledgement tracking in `NodeService` so remote reseller and admin mutations can confirm applied state asynchronously instead of staying `queued`.
13. **Admin Auth & Backup Confidentiality**: Require current password/TOTP before disabling admin 2FA and enforce min password length; add optional backup encryption (e.g., age/AES-GCM) before Telegram/Discord upload; add API bearer token rate limiting.
14. **Reseller i18n & Remaining Brand Cleanup**: Replace hardcoded English in `ResellersPage.tsx` and `ResellerPortalPage.tsx` with `t(...)`; remove `MHSanaei/sponsors` backend fetch, remaining `3X-UI` sponsor strings in 14 locales, `"3x-ui"` Telegram/Discord/WeChat strings, and `frontend/src/` leftovers (`endpoints.ts`, `OutboundsTab.tsx`).
15. **Fail2ban Privileged Helper**: Add minimal root-owned socket/sudoers helper (`firehawk-vpn-ctl`) so Fail2ban works safely under non-root `firehawk-vpn.service`.

### P3 — Operational Quality, Reliability & Usability
16. **Docker, `.env.example`, Docs, & Root Script Tests**: Update `Dockerfile` (non-root, pinned Alpine, `FIREHAWK_*`), `DockerEntrypoint.sh`, `docker-compose.yml`, `docker.yml`, `.env.example`, `deploy/cloud-init/*`, `deploy/README.md`, `README.md`, `SECURITY.md`, and `scripts_*_test.go`.
17. **SQLite FK & Perf Hygiene**: Evaluate enabling `PRAGMA foreign_keys=ON` (with orphan-safe migration audit), fix `ListResellers` N+1 traffic queries, fix `domainValidator.go` bare IPv6 bug, fix `dist.go` no-op `jsEscape`, set explicit `MinVersion: tls.VersionTLS12`, fix `FIREHAWK_MAIN_FOLDER` vs `FIREHAWK_APP_FOLDER` naming consistency, decide whether `-v` prints `2.0.0-dev` or `3.12.0`, fix `login-page.test.tsx` teardown rejection & AntD `Space direction` deprecation.
18. **GPL-3.0 & Provenance Update**: Update `UPSTREAM.md` with Milestones 5A/5B.2/5B.3/5B.4 changes, update `media/` assets, run transitive Go/npm license audit, and finalize GPL-3.0 corresponding-source distribution URL.

### P4 — Optional Improvements (Post-Release)
19. Port **Smart Direct**, **Over-Tun**, and native **Multi-domain** from authorized legacy source if needed as separate Go modules with scoped privileged helpers.
20. White-label per-reseller subscription branding engine (custom logo/colors/domain).
21. Offline/restricted-network bundle installer, service worker offline caching, and signed cookie encryption key.
22. Visual RTL Playwright screenshot regression suite.

---

## 12. Recommended Completion Roadmap

Shortest dependency-ordered path to a real, shippable Linux VPS release:

1. **Task 1 — Commit/Checkpoint Current Work & Update Provenance** *(after user approval)*
   - *Files:* uncommitted Phase 5B.4.2/5B.4.3 files, `UPSTREAM.md`.
   - *Goal:* Establish a clean local checkpoint before release engineering.
   - *Acceptance:* Clean tree; `UPSTREAM.md` documents all modified milestones.
2. **Task 2 — Fix High-Severity Core & Reseller Security Bugs (P0.5)**
   - *Files:* `reseller_runtime.go`, `reseller.go`, `reseller_session.go`, `controller/reseller.go`, `internal/web/web.go`, `panel/user.go`, `panel/panel.go`.
   - *Goal:* Close billing/quota bypasses, overflow clamp, TLS silent fail-open, logout epoch/cookie clear, and upstream updater hijack.
   - *Verify:* New unit/integration tests + `-race` + controller auth tests.
3. **Task 3 — Linux Runtime Polish (P1.6, P1.7, P1.9)**
   - *Files:* `internal/xray/process_other.go`, `internal/web/service/server.go`, `main.go`, `internal/config/config.go`.
   - *Goal:* Add Linux `Pdeathsig` / orphan protection, fix `journalctl -u firehawk-vpn`, fix CLI exit codes, unify `FIREHAWK_APP_FOLDER` / `-v` reporting.
   - *Verify:* `go test -race` + Linux orphan test + `make xray-e2e`.
4. **Task 4 — Build & Release Pipeline (P0.1)**
   - *Files:* `Makefile`, `.github/workflows/release.yml`, `.github/workflows/ci.yml`.
   - *Goal:* Emit version-stamped, signed `firehawk-vpn-linux-{amd64,arm64}.tar.gz` containing `firehawk-vpn`, `deploy/systemd/firehawk-vpn.service`, `10-network-admin.conf.example`, Firehawk CLI, Xray, geo files, and `.sha256`/signature. Fix CI `FIREHAWK_*` env vars.
   - *Verify:* Dry-run build emits reproducible tarball; `ci.yml` runs green.
5. **Task 5 — Clean-VPS `install.sh`, `update.sh`, Nginx/TLS & CLI Wrapper (P0.2–P0.4)**
   - *Files:* `install.sh`, `update.sh`, `firehawk-vpn.sh` (replacing `x-ui.sh`), `deploy/systemd/firehawk-vpn.service`, `deploy/test/smoke-noninteractive.sh`.
   - *Goal:* Single-command non-root install with `firehawk:firehawk`, `FIREHAWK_*` env file, keyring, Xray binary, Nginx + ACME (`0640 root:firehawk` in `/etc/firehawk-vpn/certs/`), optional firewall rules, atomic upgrade + backup + auto-rollback, and clean uninstall.
   - *Verify:* Container smoke test (`ubuntu:22.04` & `24.04`) + idempotent reinstall test + forced-failure rollback test.
6. **Task 6 — Real Disposable VPS Acceptance Run (P1.10)**
   - *Goal:* Run actual `curl | sudo bash` on clean Ubuntu 22.04/24.04 VPS (AMD64 + ARM64 if available), verify panel login, TLS/Nginx, real VLESS/REALITY client tunnel + traffic counter, reseller flow, reboot, `SIGKILL` recovery (no orphan Xray), backup/restore, upgrade, rollback, and uninstall.
   - *Risks:* Systemd < 239 `SystemCallFilter`, ACME HTTP-01 port 80 conflicts, IPv6-only hosts, non-root Fail2ban permissions.
7. **Task 7 — Commercial Hardening & Public Docs (P2–P3)**
   - Reseller TOTP, per-op remote node ack ledger, backup encryption, API token rate limit, reseller i18n, sponsor cleanup, Docker/README/`SECURITY.md` update, GPL-3.0 source distribution URL.

---

## 13. Final Release Assessment

1. **Can the current project be installed on a clean Linux VPS today?**  
   **No.** `install.sh` installs upstream `MHSanaei/3x-ui` (`x-ui`, `/usr/local/x-ui`, `/etc/x-ui`, `root` user, `XUI_*`), not `firehawk-vpn`. No Firehawk release archive or Firehawk installer exists in this repo.
2. **Can it run independently of the original upstream panel?**  
   **Runtime core: yes** (if compiled and deployed manually). **Lifecycle (install, self-update, sponsors, docs, Docker, release CI): no** — all still point to `MHSanaei/3x-ui`.
3. **Can it provision real VPN clients?**  
   **Code says yes, but unverified on a Firehawk Linux deployment.** The Go/Xray provisioning engine is complete and shared by admin and reseller paths, and `make xray-e2e` exists, but real Xray client connectivity has not been verified for Firehawk VPN Next.
4. **Can it reliably manage local and remote nodes?**  
   **Partially.** Upstream node sync, mTLS, heartbeats, and durable delete/depletion/reset/retire queues are implemented, and reseller ops now track per-target states cleanly. However, no general durable per-mutation remote apply-ack ledger exists, and `NODE_TOKEN_ENCRYPTION` defaults to `off`.
5. **Can it survive reboot and service failures?**  
   **Unverified on real Linux.** `deploy/systemd/firehawk-vpn.service` has `Restart=on-failure`, `WantedBy=multi-user.target`, and graceful signal handling, **but** `install.sh` does not install it, `attachChildLifetime` is a no-op on Linux (orphan Xray risk on `SIGKILL`), and reboot persistence has not been tested on a VPS.
6. **Can it safely upgrade existing installations?**  
   **No.** `update.sh` targets upstream `3x-ui`, deletes old files before extracting (zero rollback), lacks a pre-upgrade DB backup hook, and mismatches the Go binary's `FIREHAWK_*` env vars and paths.
7. **Exact blockers preventing a public release:**
   1. No Firehawk release pipeline/signed Linux artifacts (`release.yml` builds `x-ui`).
   2. `install.sh`, `update.sh`, `x-ui.sh`, `panel.go`, Docker, and CI still target upstream `MHSanaei/3x-ui` / `/etc/x-ui` / `XUI_*` / `root`.
   3. No automated Nginx + non-root-compatible TLS (`root:firehawk 0640` certs) or rollback-safe upgrade flow.
   4. High-severity reseller billing/quota bypasses, overflow clamp, unverified upstream self-updater, and silent TLS fail-open.
   5. Zero end-to-end verification on a clean Linux VPS with a live Xray tunnel, reboot, backup/restore, and upgrade/rollback.
8. **Shortest realistic path to a working installable release:**  
   Fix the P0 security bugs (Task 2) + Linux orphan/journalctl/CLI fixes (Task 3) → emit signed `firehawk-vpn-linux-{amd64,arm64}.tar.gz` via `release.yml` (Task 4) → ship Firehawk-native `install.sh` / `update.sh` / CLI with non-root `firehawk:firehawk`, `FIREHAWK_*`, Nginx + ACME `0640` certs, and atomic rollback (Task 5) → pass the real Ubuntu 22.04/24.04 VPS acceptance run (Task 6). Do **not** delay the first working Linux release on Smart Direct, Over-Tun, or white-label subscription engines.

---

*Audit performed using read-only source inspection across four parallel tracks (installer/release, backend/Xray/networking, database/security/reseller/GPL, and frontend/tests). No code, configuration, schema, Git commit, or protected repository was modified.*
