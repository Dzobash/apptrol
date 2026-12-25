# 0013. Releases and packaging with GoReleaser

- **Status:** Accepted
- **Date:** 2026-09-28

## Context

Users should be able to install Apptrol like any other program, without Go. The release
process should be repeatable and not depend on anyone's machine.

## Decision

- Releases are built by **GoReleaser** in GitHub Actions when a `v*` tag is pushed.
- Targets: Linux **amd64** and **arm64**; `.tar.gz` archives, **`.deb`** and **`.rpm`**
  packages (via GoReleaser's built-in nFPM), and a SHA-256 checksums file.
- Binaries are built with `CGO_ENABLED=0`: static, no C toolchain needed for cross-compiling.
- Packages install the systemd **user** unit but do not enable it; a post-install message
  explains the one command each user runs.
- Version, commit and date are injected at build time (`internal/version`).
- GitHub release notes are generated from Conventional Commit messages; `CHANGELOG.md`
  stays hand-written for users.

## Consequences

- One tag produces everything; `make snapshot` reproduces it locally without publishing.
- **Phase 1 constraint:** MIDI access should be pure Go (ALSA raw MIDI or sequencer via
  the kernel interfaces) to keep `CGO_ENABLED=0`. If a C library such as `libasound` turns
  out to be necessary, cross-compiling for arm64 needs a C cross-compiler and this record
  must be revisited.
- Package repositories (a PPA, AUR, COPR) are not covered; they can be added later.

## Notes

- 2026-11-20: CI's Packaging job and the release workflow install one exact GoReleaser
  version (v2.20.2) instead of the newest v2 (`~> v2`). v2.20.3 rejects the `~` in the
  snapshot version (`~snapshot`) and the Packaging check failed on every pull request.
  The `~` stays: it makes a snapshot sort before the real release in apt and dnf. A
  floating version also lets a new GoReleaser release into CI and releases unreviewed.
  A developer installs the same version for a local `make snapshot`
  ([releasing.md](../releasing.md#trying-it-locally-first)); the Makefile runs whichever
  `goreleaser` is on `PATH`. The written way to update the pin stays open in #194.
- 2026-10-20: `make check` and a step in CI's existing Build job cross-compile
  `internal/mixer`, `internal/config`, `internal/state`, `internal/controller`,
  `internal/logattr` and `internal/version` for Windows with `CGO_ENABLED=0`
  (NFR-11, #93). This guards shared code against Linux dependencies without adding
  a CI job or a Windows runner. The config adapter keeps its inode check on Linux;
  elsewhere its watcher compares modification time and size. A replacement preserving
  both can be missed there. Windows adapters and path changes remain in #92.
- 2026-10-07: Every release file also gets a build provenance attestation from GitHub
  (`actions/attest-build-provenance`), keyless, checked with `gh attestation verify`. A
  checksum shows damage, not tampering: whoever could replace a package could replace
  `checksums.txt` too. A GPG signature was considered; it needs a key kept in the
  repository's secrets, so it guards against the same threat, and its gain is that users
  already have `gpg`. It is planned before 1.0 (#94). Pre-release packages are named with
  `-` instead of `~`, which GitHub does not allow in file names; the version inside keeps
  `~` (#74).
- 2026-10-07: The packages also install AppStream metadata
  (`/usr/share/metainfo/io.github.dzobash.apptrol.metainfo.xml`) and the app icon, so
  software centers such as KDE Discover show the name, developer, icon, links and
  releases instead of the file name and "unknown author". The id
  `io.github.dzobash.apptrol` follows the convention for projects on GitHub and is
  permanent: software centers remember the app by it; a later move would need a
  `<replaces>` entry, not a new id. The component is a `console-application` (no window).
  CI validates the file (`appstreamcli validate`); every release adds itself to
  `<releases>`.
- 2026-10-19: Debian packages install `packaging/debian/copyright` in DEP-5 format
  at `/usr/share/doc/apptrol/copyright` (NFR-09, #97). It carries Apptrol's copyright
  notice and full MIT text; bundled libraries and Go remain in `THIRD_PARTY_LICENSES`
  (NFR-08). RPM packages and archives keep `LICENSE`. Discover's license display for
  a local deb still needs observation; DEP-5 does not promise that Discover will show the license.
- 2026-10-19: CI's Packaging job runs on every pull request, without a path filter
  (the ruleset on `main` wants its checks on every pull request, and a skipped job
  counts as missing). It runs `goreleaser check`, a snapshot build and `lintian` on the
  .deb; errors fail it, warnings and informational tags are printed (NFR-05, NFR-08, NFR-09, #146). Two tags are
  suppressed because the package is built by GoReleaser, not by Debian's tools:
  `no-changelog` (we ship `CHANGELOG.md`, not `changelog.Debian.gz`) and
  `statically-linked-binary` (the static binary is intended, above). A test keeps the MIT
  text in `packaging/debian/copyright` equal to `LICENSE`.
- 2026-12-13: Pin [GoReleaser v2.20.6](https://github.com/goreleaser/goreleaser/releases/tag/v2.20.6),
  released 2026-12-10 and marked Latest (#312, STD-32). Upstream is active and the
  release lists its maintainers and contributors. The owner approved adopting it
  before the proposed seven-day wait in #194. Upstream supports the most recent
  stable release and takes private reports through GitHub advisories.
  [Upstream security policy](https://github.com/goreleaser/goreleaser/security/policy)

  Upstream fixed [GHSA-qx28-5g8c-9fw6](https://github.com/goreleaser/goreleaser/security/advisories/GHSA-qx28-5g8c-9fw6)
  (affected v2.0.0 through v2.20.2) in v2.20.3, then published fixes for
  [GHSA-9r5f-rcwj-xjr9](https://github.com/goreleaser/goreleaser/security/advisories/GHSA-9r5f-rcwj-xjr9)
  in v2.20.4, [GHSA-79fr-fm79-p6hc](https://github.com/goreleaser/goreleaser/security/advisories/GHSA-79fr-fm79-p6hc)
  in v2.20.5, and [GHSA-5gw7-cgm7-rvfg](https://github.com/goreleaser/goreleaser/security/advisories/GHSA-5gw7-cgm7-rvfg)
  in v2.20.6.

  The upstream release publishes `checksums.txt`, a Sigstore bundle and a release
  attestation. `goreleaser-action` v7.1+ verifies the archive checksum and verifies
  the checksum file's signature when `cosign` is available on `PATH`. Neither workflow
  installs `cosign`, and the runner image does not ship it, so CI and releases verify
  only the download against that release's `checksums.txt` today: it catches a damaged
  download, not a forged release. A wrong hash fails the step, but if `checksums.txt`
  itself cannot be downloaded the action only warns and installs unverified, so the
  workflow log is the place to look for that warning. Adding `cosign` is a new dependency and a signing
  decision of its own, left out of #312. The local
  install uses a versioned `go install` with Go's module checksum verification.
  [Action verification](https://github.com/goreleaser/goreleaser-action#verification)

  GoReleaser's snapshot template now uses
  `{{ incpatch .Version }}-snapshot.g{{ .ShortCommit }}` because its version
  validator excludes `~`. The `g` prefix keeps all-digit commit abbreviations
  with leading zeros valid as SemVer prerelease identifiers. The bundled nFPM v2.49.1
  parses the prerelease and writes `~snapshot.g<commit>` inside Debian and RPM packages. Both package
  managers sort that before the stable version. The GitHub-safe file names and
  checksums keep the hyphen (#74). CI checks both package formats and architectures.
  [Snapshot docs](https://goreleaser.com/customization/publish/snapshots/),
  [SemVer prereleases](https://semver.org/#spec-item-9),
  [nFPM integration](https://goreleaser.com/customization/package/nfpm/),
  [Debian version ordering](https://www.debian.org/doc/debian-policy/ch-controlfields.html#version),
  [RPM version ordering](https://rpm.org/docs/6.0.x/man/rpm-version.7)

  `make snapshot` and `make release-check` check the local GoReleaser's `GitVersion`
  against the Makefile pin before invoking either operation. The repository test
  keeps both workflow pins in sync with it.
  [Install, verify, and update the pin](../releasing.md#trying-it-locally-first)
- 2026-12-24: Move the pin to [GoReleaser v2.20.7](https://github.com/goreleaser/goreleaser/releases/tag/v2.20.7),
  released 2026-12-22 and marked Latest (STD-32). The project is active and not
  archived, and supports only its latest stable release. The owner approved adopting
  it before the seven-day wait proposed in #194, because it removes known
  vulnerabilities.

  v2.20.6 requires Go 1.27.4 and `golang.org/x/net` v0.63.0. For these, the Go
  vulnerability database (through OSV) lists
  [GO-2026-7037](https://pkg.go.dev/vuln/GO-2026-7037),
  [GO-2026-7038](https://pkg.go.dev/vuln/GO-2026-7038),
  [GO-2026-7039](https://pkg.go.dev/vuln/GO-2026-7039),
  [GO-2026-7049](https://pkg.go.dev/vuln/GO-2026-7049),
  [GO-2026-7051](https://pkg.go.dev/vuln/GO-2026-7051) and
  [GO-2026-7052](https://pkg.go.dev/vuln/GO-2026-7052). v2.20.7 requires Go 1.27.5
  and `golang.org/x/net` v0.65.0, for which it listed none on 2026-12-24. Whether
  GoReleaser reaches the vulnerable code was not checked. None of GoReleaser's own
  [published advisories](https://github.com/goreleaser/goreleaser/security/advisories)
  covers v2.20.6 or v2.20.7.

  The bundled nFPM moves from v2.49.1 to
  [v2.49.2](https://github.com/goreleaser/nfpm/releases/tag/v2.49.2), which replaces the
  library that writes the `.deb` archive. CI's Packaging job checks the resulting
  packages. How downloads are verified has not changed (2026-12-13 note).
