# Upstream Source Provenance

Firehawk VPN Next is a modified work derived from [MHSanaei/3x-ui](https://github.com/MHSanaei/3x-ui), distributed under the GNU General Public License v3.0 (GPL-3.0). See [LICENSE](LICENSE) for the full license text.

## Verified Upstream Baseline

| Field | Value |
|---|---|
| Upstream repository | `https://github.com/MHSanaei/3x-ui` |
| Upstream license | GPL-3.0 |
| Upstream branch | `main` (post-`v3.12.0` tag `0ed4e0355cf1fe94a396d60cb637745a2ded28ec`) |
| Exact upstream commit | `3aea3db9457ed83b6796593c5096d6cc14ecb98f` |
| Commit date | `2026-12-18T16:06:35Z` |
| Commit subject | `refactor(inbounds): render the Mixed proxy links on the panel (#7645)` |
| Embedded `internal/config/version` | `3.12.0` |
| Official commit tarball URL | `https://codeload.github.com/MHSanaei/3x-ui/tar.gz/3aea3db9457ed83b6796593c5096d6cc14ecb98f` |
| Official commit tarball SHA-256 | `a73300823dd3cd0fbc6b3dc20a24cc6722dbc23008d114fa10e908acccbfe3a3` |
| Local archive (`3x-ui-main.zip`) SHA-256 | `59e20bbf830363bb355f463a4ab3d56a56f9eb3ad2b00032f7c9f22df10d1c96` |
| Tagged `v3.12.0` tarball SHA-256 (for contrast) | `d81337cc4ea6fff9cd1bbd691847fa147da8197967d25d211ab333d2509aa350` (2,576 files) |
| Tree comparison vs commit `3aea3db9` | 3,111 / 3,111 files, 0 byte differences |
| Initial import commit in this repo | `c416413` (`3,109` tracked files, no fabricated upstream history) |

## Notice of Modifications (GPL-3.0 Section 5(a))

### Milestone 3 (2026-12-19)

- Changed product binary/CLI identity in `internal/config/name` from `x-ui` to `firehawk-vpn`.
- Changed default Linux runtime filesystem paths in `internal/config/config.go` to:
  - Application directory: `/opt/firehawk-vpn`
  - Configuration directory: `/etc/firehawk-vpn`
  - Identity marker file: `/etc/firehawk-vpn/identity.json`
  - Node-token keyring: `/etc/firehawk-vpn/node_token_key.json`
  - Environment files: `/etc/firehawk-vpn/firehawk-vpn.env`, `/etc/default/firehawk-vpn`
  - Data directory: `/var/lib/firehawk-vpn`
  - Database file: `/var/lib/firehawk-vpn/firehawk.db`
  - Log directory: `/var/log/firehawk-vpn`
  - Runtime directory: `/run/firehawk-vpn`
- Removed silent legacy `/etc/x-ui` auto-copy logic in `internal/config/config.go`.
- Migrated Go runtime environment variables from `XUI_*` to `FIREHAWK_*`.
- Updated CLI help/startup strings, backup fallback filenames (`firehawk.db`, `firehawk.dump`, `firehawk-vpn`), and AmneziaWG kernel helper command path to `firehawk-vpn`.
- Added native `build-bin` Makefile target emitting `firehawk-vpn`.
- Added least-privilege systemd unit `deploy/systemd/firehawk-vpn.service` (non-root `firehawk:firehawk`, no `CAP_DAC_OVERRIDE`), optional `deploy/systemd/10-network-admin.conf.example` drop-in, and `deploy/systemd/PRIVILEGE_MATRIX.md`.
- Changed default log filename and logger module name in `internal/logger/logger.go` from `3xui.log` / `x-ui` to `firehawk-vpn.log` / `firehawk-vpn`.
- Regenerated OpenAPI/Zod artifacts where `internal/amneziawgkern/preflight.go` example strings changed.

### Milestone 4 (2026-12-19)

- Added official Firehawk VPN logo assets derived from the authorized `logo-icon.png` crest: `frontend/public/icons/firehawk-{16,24,32,64,192,512}.png`, `frontend/src/assets/firehawk-mark.png`, and `frontend/src/assets/firehawk-crest.png`. Removed `frontend/public/icons/3x-ui-*.png`.
- Updated `frontend/public/manifest.webmanifest`, `internal/web/controller/pwa.go`, `internal/web/controller/pwa_test.go`, `internal/web/controller/dist.go`, and `frontend/{index,login,subpage}.html` with Firehawk VPN titles, favicons, PWA metadata, and runtime-injected version split (`FIREHAWK_PRODUCT_NAME`, `FIREHAWK_VER=2.0.0-dev`, `FIREHAWK_CORE_VER=3.12.0`, `FIREHAWK_CORE_COMMIT=3aea3db9`).
- Added `internal/config/product_version` (`2.0.0-dev`) and `internal/config/foundation_commit` (`3aea3db9`), exported `GetProductName()`, `GetProductVersion()`, `GetFoundationVersion()`, and `GetFoundationCommit()` in `internal/config/config.go` with unit tests in `internal/config/config_test.go`.
- Updated `internal/web/mcp/mcp.go` server implementation name to `firehawk-vpn`, `frontend/vite.config.js` dev DB defaults to `FIREHAWK_DB_FOLDER`/`firehawk.db`, and `frontend/package.json` + `package-lock.json` root name/version to `firehawk-vpn-frontend` / `2.0.0-dev`.
- Applied Firehawk Charcoal & Flame theme tokens (`#12151c`, `#181c26`, `#212734`, `#ff6b00`, `#ffd000`, `#d91e18`, `#ffffff`, light primary `#b84200`) with WCAG AA button foreground contrast (`#12151c` on `#ff6b00` in dark/ultra-dark; `#ffffff` on `#b84200` in light) in `frontend/src/hooks/useTheme.tsx` and `frontend/src/styles/page-shell.css`.
- Wired dynamic RTL/LTR switching (`fa-IR`, `ar-EG` RTL; others LTR) across the admin panel, login page, and subscription portal in `frontend/src/i18n/react.ts` and `frontend/src/i18n/AntdRootConfig.tsx`, including RTL-aware Ant Design `<Drawer>` placement (`right` in RTL, `left` in LTR) and logical CSS properties.
- Rebranded native React components (`LoginPage`, `AppSidebar`, `SubHeader`, `SubHero`, `CommandPalette`, `IndexPage`, `PanelUpdateModal`, `LogModal`, `XrayLogModal`, `logParse`, `TwoFactorModal`, `EmailTab`, `SubscriptionGeneralTab`, `ApiDocsPage`, `usePageTitle`), removed generic login background blobs/grid/indigo gradients, linked the sidebar version badge to `https://t.me/Firehawkvpn`, and ensured `44x44px` mobile toolbar targets.
- Updated 265 product-brand keys across all 14 `internal/web/translation/*.json` bundles while preserving `pages.sponsors.intro` and `pages.sponsors.yourBrandText` attributed to upstream `3X-UI` sponsors.
- Added `frontend/src/test/firehawk-branding.test.tsx` and updated contract assertions in `document-lang.test.tsx`, `log-parse.test.ts`, `overview-global-range.test.tsx`, and `internal/web/service/wechat/report_test.go`.

### Milestone 5A & 5B (2026-12-19)

- Removed Webdade `SponsorSlot` placements from Login/Dashboard, Sanaei doc/donate links, and remaining upstream blue chart tokens (`bf76b06`).
- Implemented native reseller backend foundation: additive schema (`resellers`, `reseller_clients`, `reseller_ledger`, `reseller_audit_logs`), isolated `RESELLER_USER` session namespace, server-side ownership enforcement, atomic ledger debits, and HTTP controllers (`f7ed48d`).
- Implemented Super Admin reseller management UI (`ResellersPage`) and isolated reseller portal SPA (`reseller.html` / `ResellerPortalPage`) (`e34f8a5`).
- Connected reseller client mutations to the authoritative `ClientService` pipeline (`TrackNodeApplies`), added persistent operation state (`reseller_operations`) and per-target multi-node sync tracking (`reseller_operation_targets`), and fixed post-login CSRF token rotation.

### Product Completion & Release Engineering (2026-12-19, uncommitted)

- Hardened reseller billing and quota enforcement (`CalculateClientCostCentsChecked` overflow checks, derived billing months for explicit `expiryTime`, unlimited-quota allocation guard, usage-mode quota checks in `RenewClient`, blocked free quota/expiry increases in `UpdateClient`, rejected oversized idempotency keys, service-layer `DeleteClient` active/expiry checks).
- Hardened reseller session logout (`MaxAge: -1` + `login_epoch` bump), login body/username limits, sanitized 502 responses, and dummy bcrypt timing defense.
- Enforced fail-closed TLS (`wrapWebListenerTLS`) with explicit TLS 1.2 minimum when certificates are configured.
- Disabled the unverified upstream `MHSanaei/3x-ui` in-panel self-updater (`ErrSelfUpdateDisabled`).
- Implemented safe OS-thread-pinned Linux `Pdeathsig` child lifetime management and `KillStrayXrayProcesses` in `internal/xray/process_linux.go`.
- Replaced `journalctl -u x-ui` with `config.GetName()`, fixed `updateSetting` CLI exit codes, unified `FIREHAWK_APP_FOLDER`, and added `--version-info`.
- Added Firehawk-native `install.sh`, `update.sh`, `deploy/firehawk-vpn-cli.sh`, `deploy/nginx/firehawk-vpn.conf.template`, version-gated `deploy/systemd/20-syscall-filter.conf.example`, `Makefile` `package-linux` target, and updated `.github/workflows/release.yml` + `.github/workflows/ci.yml`.

## GPL-3.0 Corresponding Source Obligation

Recipients of compiled Firehawk VPN Next binaries or release archives are entitled to the complete corresponding modified source code under the GPL-3.0 license, including all reseller, installer, and frontend modifications. Before any public binary release, ensure the corresponding source tag/archive is published alongside the release artifacts.

## Upstream Attribution

Original copyright notices and license headers are preserved verbatim throughout the codebase. No upstream authorship or copyright claim has been altered.
