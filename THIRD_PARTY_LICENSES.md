# Firehawk VPN Next — Third-Party Dependency & License Audit

**Generated:** 2026-12-19 (from `go list -m -json all`, cached module `LICENSE` headers, and `frontend/package-lock.json`)

## Primary Project License
- **Firehawk VPN Next** (derived from `MHSanaei/3x-ui` @ `3aea3db9`): **GPL-3.0** ([LICENSE](LICENSE), [UPSTREAM.md](UPSTREAM.md)).
- **Distribution obligation:** Any distribution of compiled Firehawk VPN Next binaries or release tarballs must make the exact corresponding modified source code (including reseller, installer, and frontend modifications) available to recipients under GPL-3.0. **No public source URL has been published yet** — this is an external release blocker prior to public binary distribution.

## Go Dependencies (`go.mod` / `go list -m -json all`)
- **Total modules enumerated:** **271** (123 cached locally and inspected; **148 indirect/test/platform modules uncached** in the local WSL2 module cache — full offline/SBOM scan of all 271 modules should be run in CI during release).
- **Cached license breakdown (header-verified for copyleft/weak-copyleft):**
  - `MIT`: 66
  - `BSD-3-Clause`: 28
  - `Apache-2.0`: 22
  - `BSD-2-Clause`: 2
  - `MPL-2.0` *(header-verified; automated keyword scan initially flagged GPL-3.0 text inside MPL-2.0 §13 compatibility clause)*:
    - `github.com/xtls/xray-core@v1.260327.1-0.20261109052709-676eaf66f8f0` (direct)
    - `github.com/xtls/reality@v0.0.0-20261108101329-4bb46b2afd8b` (indirect)
    - `layeh.com/gopher-luar@v1.0.11` (indirect)
  - `LGPL-3.0`:
    - `github.com/juju/ratelimit@v1.0.2` (indirect)
  - `GPL-3.0` *(test dependency, not manually re-checked)*:
    - `pgregory.net/rapid@v1.3.0` (direct)
- All inspected licenses (MIT, BSD, Apache-2.0, MPL-2.0, LGPL-3.0) are generally compatible with GPL-3.0 combined works.

## Frontend / npm Dependencies (`frontend/package-lock.json`)
- **Total packages enumerated:** **726**
- **License breakdown:**
  - `MIT`: 593
  - `Apache-2.0`: 81
  - `ISC`: 16
  - `MPL-2.0`: 13 (`axe-core@4.14.1`, `lightningcss@1.33.0` + 11 platform binaries)
  - `BSD-3-Clause`: 6
  - `BSD-2-Clause`: 4
  - `BlueOak-1.0.0`: 3
  - `(MIT OR CC0-1.0)`: 2
  - `(MPL-2.0 OR Apache-2.0)`: 1 (`dompurify@3.5.1`)
  - `(MIT AND BSD-3-Clause)`: 1
  - `Python-2.0`: 1 · `CC-BY-4.0`: 1 · `CC0-1.0`: 1 · `0BSD`: 1 · `Unlicense`: 1
  - **Missing license field (1 package):** `node_modules/format@0.2.2` (resolved from `registry.npmjs.org`; verify exact license notice in CI/release review before commercial distribution).

## Bundled / External Runtime & Container Components
| Component | Source / Pin | License Notes |
|---|---|---|
| Base container image | `alpine:3.21` (`Dockerfile`) | Alpine Linux packages (various OSS licenses; generate container SBOM via `docker/build-push-action` `sbom: true`, already enabled in `docker.yml`) |
| Bundled Xray binary | `XTLS/Xray-core v26.11.9` | **MPL-2.0** (verified from Go module header; verify release tarball license notice before redistribution) |
| Geodata (`geoip.dat`, `geosite.dat`) | Bundled from `XTLS/Xray-core v26.11.9` release zip | Derived from V2Ray/Loyalsoldier/MaxMind rulesets — confirm attribution notices when redistributing bundled archives |
| Cryptographic signing | `minisign` (CI-time tool, not bundled) | ISC |

## External Requirements Still Needed for Public Distribution
1. Publish the complete corresponding GPL-3.0 source archive/repository alongside any binary release.
2. Run a complete transitive Go SBOM scan (all 271 modules, including the 148 uncached indirect modules) and verify `node_modules/format@0.2.2` license.
3. Preserve `LICENSE`, `UPSTREAM.md`, and `THIRD_PARTY_LICENSES.md` inside every distributed archive.
