# Firehawk VPN Next — Release Gate Completion Status

**Last Updated:** 2026-12-19  
**Workspace:** `H:\Hogwarts\firehawk-vpn-next` (`main` @ `e34f8a5`, uncommitted, no remote)  
**Pre-Roadmap Checkpoint:** `C:\Users\Kami\.gemini\antigravity\brain\3d84e239-f2ea-45a6-ab99-e91e6305c380\scratch\pre-roadmap-checkpoint\` (`stash_create=5747a71927890b4932a48ca09989d5792ab13b2f`, intact)  
**Audit Baseline:** [FIREHAWK_PROJECT_COMPLETION_AUDIT.md](FIREHAWK_PROJECT_COMPLETION_AUDIT.md) (preserved intact)  
**License / SBOM Inventory:** [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md)  
**VPS Acceptance Runbook & Script:** [deploy/VPS_ACCEPTANCE.md](deploy/VPS_ACCEPTANCE.md) · [deploy/vps-acceptance.sh](deploy/vps-acceptance.sh)

Allowed states: `VERIFIED` · `IMPLEMENTED_NOT_RUNTIME_VERIFIED` · `BLOCKED_EXTERNAL_DEPENDENCY` · `DEFERRED_OPTIONAL` · `NOT_IMPLEMENTED`

---

## Pre-VPS Release Closure Matrix

| Item | State | Files Changed / Evidence | Verification / Exit |
|---|---|---|---|
| Root Go script tests & legacy upstream retirement | **VERIFIED** | Retired `x-ui.sh`, `x-ui.service.{debian,rhel,arch}`, `x-ui.rc`, `scripts_{base_path,fail2ban,menu_base_path}_test.go`; added Firehawk-native `firehawk_scripts_test.go`; updated `.github/workflows/ci.yml` | `go test -count=1 -timeout 15m ./...` **EXIT 0 (64/64 pkgs, 0 failures)** |
| `go vet ./...` | **VERIFIED** | All Go packages incl. `firehawk_scripts_test.go` | `GO_VET_EXIT=0` |
| Targeted `-race` suites (crypto, middleware, session, xray, database, panel, reseller service/controller, TLS) | **VERIFIED** | `internal/util/crypto`, `middleware`, `session`, `xray`, `database`, `panel`, `service` (`TestReseller*`), `controller` (`TestReseller*`), `web` (`TestWrapWebListenerTLS`) | `GO_RACE_CORE_EXIT=0`, `GO_RACE_RESELLER_EXIT=0`, `GO_RACE_TLS_EXIT=0` |
| Authenticated AEAD backup encryption (`AES-256-GCM` + `PBKDF2-HMAC-SHA256` 310k) | **VERIFIED** | Hardened `internal/util/crypto/backup_aead.go` (`clear(key)`, atomic mode-`0600` temp-file rename, exact max size bound), `backup_aead_test.go` (empty passphrase/plaintext, unique header, failed open leaves no file, overwrite tightens `0644`→`0600`), `main.go` (`clear(pass)`, passphrase-file perm warning), `deploy/firehawk-vpn-cli.sh` (cleanup plaintext tarball on seal failure) | `go test -race ./internal/util/crypto` **EXIT 0**; live `AEAD_BACKUP_CREATED=OK`, `AEAD_RESTORE_ROUNDTRIP=OK` (plus prior tamper & legacy `.enc` rejections) |
| Reseller billing, quota, overflow, explicit expiry, idempotency & multi-node targets | **VERIFIED** | `internal/web/service/reseller.go`, `reseller_runtime.go`, `reseller_security_test.go`, `reseller_multinode_test.go` | `go test -race -run TestReseller` **EXIT 0** |
| Cross-DB migration model parity & API route registry contract | **VERIFIED** | `internal/database/migrate_data.go`, `frontend/src/pages/api-docs/endpoints.ts` | Included in `64/64` Go PASS |
| TLS fail-closed (TLS 1.2+) & disabled upstream updater/sponsors | **VERIFIED** | `internal/web/web.go`, `panel.go`, `sponsor.go` | `-race` **EXIT 0** |
| Full Frontend suite (lint, typecheck, format-check, unit + components, production build) | **VERIFIED** | `frontend/` | `FE_LINT_EXIT=0`, `FE_TYPECHECK_EXIT=0`, `FE_FMT_EXIT=0`, Vitest **280/280 files, 2774/2774 tests PASS**, Vite build OK inside `package-linux` |
| Linux AMD64 release packaging & version stamping | **VERIFIED** | `Makefile` (`package-linux`), `firehawk-vpn-linux-amd64.tar.gz` (`30M`) | `PACKAGE_EXIT=0`, SHA-256 `OK`, `VER_SHORT=dev+e34f8a57`, `VER_INFO=Firehawk VPN 2.0.0-dev (core 3.12.0 @ 3aea3db9, commit e34f8a57, built 2026-12-19T03:23:32Z, linux/amd64)` |
| Release workflow signing & Xray integrity hardening | **IMPLEMENTED_NOT_RUNTIME_VERIFIED** | `.github/workflows/release.yml` (Xray `.dgst` SHA-256 + zip-slip guard; **fails hard on tagged releases** if `FIREHAWK_MINISIGN_SECRET_KEY` absent; emits `UNSIGNED-BUILD.txt` on unsigned `workflow_dispatch`) | Static review & local syntax; requires CI run with secrets |
| Shell scripts & systemd unit validation | **VERIFIED (syntax/unit) / IMPLEMENTED_NOT_RUNTIME_VERIFIED (VPS)** | `install.sh`, `update.sh`, `deploy/firehawk-vpn-cli.sh`, `deploy/vps-acceptance.sh`, `DockerEntrypoint.sh`, `deploy/systemd/firehawk-vpn.service` | `BASH_SYNTAX_ALL=OK`; `systemd-analyze verify` clean; `CORRUPT_UPDATE_REJECTED=OK` |
| Dependency & License Audit (Go + npm + runtime) | **IMPLEMENTED_NOT_RUNTIME_VERIFIED** | [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md) (271 Go modules: 123 cached inspected + 148 uncached; 726 npm packages: 1 missing license `format@0.2.2`; `xray-core`/`reality`/`gopher-luar` header-verified **MPL-2.0**, `ratelimit` **LGPL-3.0**) | Complete 271-module Go SBOM scan + GPL-3.0 public source URL still needed before public release |
| Nginx reverse proxy, Let's Encrypt, `0640 root:firehawk` renewal hook, firewall | **IMPLEMENTED_NOT_RUNTIME_VERIFIED** | `deploy/nginx/firehawk-vpn.conf.template`, `install.sh` | Live Certbot/Nginx test requires public domain + VPS |
| Linux ARM64 cross-compile artifact | **BLOCKED_EXTERNAL_DEPENDENCY** | `.github/workflows/release.yml` (Bootlin musl `arm64`) | `aarch64-linux-gnu-gcc` absent locally; verify in CI |
| Cryptographic release signing (`minisign` keypair) & public release hosting | **BLOCKED_EXTERNAL_DEPENDENCY** | `release.yml`, `Makefile`, `install.sh`, `update.sh` | No keypair provisioned and no Git remote configured |
| Clean Ubuntu 22.04 / 24.04 VPS acceptance (19-point runbook) | **BLOCKED_EXTERNAL_DEPENDENCY** | `deploy/vps-acceptance.sh` (adds stray `xray` + `repair` checks), `deploy/VPS_ACCEPTANCE.md` | Docker not installed in WSL2; disposable VPS required |
| Legacy `deploy/test/installer-panel-port.sh`, `smoke-noninteractive.sh`, `scripts/sync-ip-ssl-helpers.sh` | **DEFERRED_OPTIONAL** | Upstream `x-ui`-only helper scripts no longer invoked by `ci.yml` | Retain/retire if IP-SSL helper is ported to Firehawk |
| General per-op remote node ack ledger, reseller TOTP, reseller i18n, encrypted TG/Discord backups, admin 2FA password-change policy | **DEFERRED_OPTIONAL** | Documented previously; non-blocking for v2.0.0 pre-VPS RC | Post-v2.0 enhancements |
| Smart Direct, Over-Tun, native Multi-domain, white-label sub engine | **NOT_IMPLEMENTED** | Not present in this 3x-ui-derived codebase | Explicitly deferred out of v2.0.0 first release |

---

## Remaining External Blockers Before Production Release
1. **Disposable VPS acceptance:** Run `deploy/vps-acceptance.sh` + 19-point manual checklist on clean Ubuntu 22.04 & 24.04 (AMD64 + ARM64), verifying live VLESS/REALITY client tunnel traffic, traffic metering, expiration/quota, reboot persistence, `SIGKILL` recovery, Nginx/Let's Encrypt renewal, signed update, forced rollback, repair, and uninstall.
2. **Release signing & hosting:** Provision offline `minisign` keypair (`FIREHAWK_MINISIGN_SECRET_KEY`), publish signed AMD64/ARM64 tarballs + `.sha256` + `.minisig` + `install.sh`/`update.sh` + GPL-3.0 corresponding source.
3. **ARM64 CI build verification:** Run `.github/workflows/release.yml` on GitHub Actions.
4. **Full 271-module Go SBOM & `format@0.2.2` license check:** Complete in CI before commercial redistribution.
