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

## Upstream Attribution

Original copyright notices and license headers are preserved verbatim throughout the codebase. No upstream authorship or copyright claim has been altered.
