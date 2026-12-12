# 0050. Pin govulncheck in a tools module

- **Status:** Accepted
- **Date:** 2026-12-12

Decided by the owner after an independent multi-model council. Requirements:
QA-01, QA-05. Issue:
[#303](https://github.com/Dzobash/apptrol/issues/303).

## Context

The Makefile `vulncheck` target and the CI job "Vulnerability check" ran
`go run golang.org/x/vuln/cmd/govulncheck@latest ./...`. The unpinned `@latest`
breaks STD-32 (never use unpinned tags): a CI run is not reproducible, nobody
reviews which scanner version ran, and no automated update stream keeps it
current. The scan also only ran on pushes and pull requests, so a new advisory
for a dependency that nothing changed could surface only when some later change
happened to run CI.

Five goals:

1. The scanner version is **pinned**, and the pin is reviewed like any change.
2. It stays **current without the maintainer** doing anything.
3. Pinning has **no effect on the shipped program**: no new module graph edges,
   no raised dependency versions, no changed build.
4. The app is scanned **in quiet weeks** too, not only when a change runs CI.
5. The whole arrangement stays **simple** to understand and to remove.

## Options considered

**Version pin in the Makefile** (`go run golang.org/x/vuln/cmd/govulncheck@v1.11.0`).
Rejected: Dependabot cannot see a version inside a Makefile recipe, so the pin
would go stale until someone remembers to bump it by hand (fails goal 2).

**`tool` directive in the root go.mod.** Rejected: tool dependencies join the
app's module graph, and resolving them can raise the versions of modules the
shipped program actually builds against (fails goal 3). Dependabot does not
update `tool` directives (dependabot-core issue #12050, still open; fails goal 2).

**`tool` directive in a tools module.** Rejected for the same Dependabot gap:
the directive would stay current only by hand (fails goal 2).

## Decision

govulncheck is pinned as a normal direct requirement in a nested Go module,
`tools/`, with a blank import that keeps the requirement direct so Dependabot
can update it (its gomod ecosystem counts requirements without `// indirect` as
direct).

1. `tools/go.mod`: `module github.com/Dzobash/apptrol/tools`, `go 1.26.0`,
   `require golang.org/x/vuln v1.11.0`.
2. `tools/tools.go`: `//go:build tools`, `package tools`, and a blank import of
   `golang.org/x/vuln/cmd/govulncheck` — the only file of the module; `go mod
   tidy` treats all build tags as enabled, so the tools-tagged import keeps the
   requirement.
3. Makefile: `vulncheck` runs
   `GOENV=off GOWORK=off GOFLAGS=-mod=readonly go -C tools run golang.org/x/vuln/cmd/govulncheck -C .. ./...`.
   `GOENV=off` ignores the user's saved Go settings (`go env -w`, including any
   that would disable checksum checks), `GOWORK=off` keeps the run out of any
   workspace, and the non-empty `GOFLAGS=-mod=readonly` overrides any shell
   value, so a caller's environment cannot skip the scan or swap the manifest
   and checksum file. No version suffix and no `|| true`: a non-zero scanner
   exit — findings or errors — fails the target.
4. `.github/workflows/ci.yml`: the `vulncheck` job (required check
   "Vulnerability check", stable Go) runs `make vulncheck`, the same target as
   a developer's machine.
5. `.github/dependabot.yml`: a second gomod entry with `directory: /tools`,
   weekly, so scanner updates arrive as reviewable `chore(deps)` pull requests.
6. `.github/workflows/vulncheck-schedule.yml`: runs `make vulncheck` every
   Tuesday 06:17 UTC and on demand. The weekly schedule scans the default
   branch (`main`); a manual `workflow_dispatch` run scans the branch or tag
   selected when starting it.

`go -C tools run pkg` (no version suffix) selects the version and verifies
checksums from the tools module's go.mod and go.sum; govulncheck's `-C ..`
scans the root module. The root `./...` patterns stop at the nested module
boundary, so `tools/` is not part of the app's vet, test or lint runs.

### Dependency record (STD-32)

- **golang.org/x/vuln v1.11.0**, tagged 2026-12-10 (commit
  039e9e7ff8de846d324f0c5d818718b35cb10194,
  [refs](https://go.googlesource.com/vuln/+refs)); its go.mod requires
  `go 1.26.0`. No deprecation, archive, EOL or successor notice on the upstream
  or the [GitHub mirror](https://github.com/golang/vuln).
- **Verification:** Go modules are published as git tags and downloaded through
  proxy.golang.org; content is authenticated by go.sum and the public checksum
  database sum.golang.org ([go.dev/ref/mod#authenticating](https://go.dev/ref/mod#authenticating)).
- **Security:** report to the address on Go's
  [security policy page](https://go.dev/doc/security/policy); no public advisory against
  golang.org/x/vuln found in the sources checked (GitHub security advisories,
  pkg.go.dev/vuln/list). Active maintenance by Go team members.
- govulncheck queries the live vulnerability database at vuln.go.dev
  (https://vuln.go.dev) on every run, so a scanner version a few weeks old
  still sees new advisories.

## Consequences

- The scanner is pinned and reproducible, and Dependabot keeps it current with
  ordinary pull requests.
- Two Dependabot update streams exist (root and `/tools`); a scanner update
  never mixes with an app dependency update.
- The scheduled run is best-effort: GitHub may delay or drop a run under load,
  schedules in public repositories are disabled after 60 days without repository
  activity (re-enable by editing the cron), and failure notifications go to the
  user who last edited the cron.
- Dependabot security updates for `/tools` need the dependency graph, alerts
  and security updates enabled; docs/releasing.md records them as enabled.
- The app is scanned weekly even without changes; a few-week-old scanner still
  sees new advisories because govulncheck queries the live database at
  vuln.go.dev on every run.
- `tools/` adds a nested module: nothing in the app's build, vet, test or lint
  reads it, and `make check`'s format check covers its one file.
- Exit cost is low: delete `tools/`, the Dependabot `/tools` entry and the
  scheduled workflow, and restore a versioned `go run` in the Makefile.
