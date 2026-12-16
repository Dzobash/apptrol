# Apptrol — Testing

This page explains how Apptrol is tested and how to run the tests. The reasoning behind the
approach is in [ADR 0012](adr/0012-testing-strategy.md); the requirements are the QA section
of [requirements.md](requirements.md#51-quality-assurance).

## Running the checks

| Command | What it does |
|---|---|
| `make check` | Format check, `go vet`, `golangci-lint`, race tests, AppStream metadata and the portable Windows build (NFR-11) |
| `make check-portable` | Cross-compile `internal/mixer`, `internal/config`, `internal/state`, `internal/controller`, `internal/logattr` and `internal/version` for Windows with `CGO_ENABLED=0`; builds packages without running Windows code (NFR-11) |
| `make release-check` | Validate GoReleaser packaging configuration (needs GoReleaser, the version CI pins: [releasing](releasing.md#trying-it-locally-first)) |
| `make snapshot` | Build release packages locally without publishing (needs GoReleaser, the version CI pins) |
| `lintian --info --display-info dist/*.deb` | Check built Debian packages, including description hints (NFR-10) and the DEP-5 copyright file (needs lintian; see [package checks](releasing.md#trying-it-locally-first)) |
| `make test` | Tests with the race detector |
| `make test-audio` | Integration tests against your running PipeWire (they add a silent test output and inputs and remove them afterwards) |
| `make test-desktop` | D-Bus integration tests in a private session bus (`dbus-run-session`): media players, and a fake logind standing in for the system bus; your desktop's buses and media players are not touched |
| `make test-launcher` | Starts harmless test units (`true`) in your systemd user manager and checks they are removed; CI's container job checks only the Status line, so run this before a release |
| `make test-systemd` | Builds Apptrol and checks its Status line in rootless Ubuntu 26.04 and Fedora 44 containers; `RUNS=<n>` repeats it n times per distro |
| `make test-install` | Installs the `.deb` from `make snapshot` with `apt` in an Ubuntu 26.04 container and the `.rpm` with `dnf` in a Fedora 44 container, then runs the same Status checks on the installed program (QA-17) |
| `make test-clean` | Removes the folders and logs that failed container runs keep (`.tmp/run-*`, `.audit/logs/`), in this checkout only; starts no container (QA-18) |
| `make container-run RECIPE=sample` | Runs a reviewed recipe with the same fixed restrictions and audit record |
| `make cover` | Tests with coverage; fails below the minimum; writes `coverage.html` to open in a browser |
| `make vulncheck` | Scans dependencies for known vulnerabilities with the govulncheck pinned in `tools/` ([ADR 0050](adr/0050-pin-govulncheck-in-a-tools-module.md)) |
| `make lint` | `golangci-lint` only ([install it](https://golangci-lint.run/welcome/install/) first) |

The format check and the log-call audit skip directories whose names start with `.` or
`_`, matching Go's package discovery, and also skip `dist` build output. For example,
`.claude/worktrees/` and `.worktrees/` can contain another checkout's unfinished code
without affecting these checks (QA-01, LOG-11, LOG-13, #130).

## What runs in CI

Every push to `main` and every pull request runs [`.github/workflows/ci.yml`](https://github.com/Dzobash/apptrol/blob/main/.github/workflows/ci.yml):

| Job | Checks |
|---|---|
| **Lint** | `golangci-lint` with the rules in [`.golangci.yml`](https://github.com/Dzobash/apptrol/blob/main/.golangci.yml) (includes `gofmt` and `goimports`) |
| **Test** | Starts a headless PipeWire (PipeWire, then WirePlumber and pipewire-pulse, waiting until each is ready; their logs are printed when a step fails), then `go vet` and all tests including the audio integration tests, with the race detector, on the minimum Go version and the latest stable; coverage report in the job summary; fails below the minimum |
| **Fuzz** | Runs every fuzz test (config, saved state, MIDI decoding, mixer) for 20 seconds |
| **Systemd in containers** | `make test-systemd AGENT=ci`: the shipped binary and service unit's Status line in rootless Ubuntu 26.04 and Fedora 44, with build and runtime limit proofs; a per-distro result/time table in the job summary and `.audit/` upload run even on failure (SVC-13, QA-16). A required check since 2026-10-29 (#172, [ADR 0034](adr/0034-containers-through-one-script.md#required-check--2026-10-29)). |
| **Vulnerability check** | `make vulncheck`: govulncheck, pinned in `tools/` and kept current by Dependabot ([ADR 0050](adr/0050-pin-govulncheck-in-a-tools-module.md)) |
| **Build** | Builds the Linux binary, runs `apptrol --version`, cross-compiles the portable packages for Windows without cgo (`make check-portable`, NFR-11), and checks third-party licenses |
| **Packaging** | `make release-check` and `make snapshot` with the pinned GoReleaser, followed by checksums and internal Debian/RPM version ordering for amd64 and arm64. `lintian` checks the Debian packages. Errors fail the job. Warnings and informational tags are printed, and the job comments explain each suppression (NFR-05, NFR-08, NFR-09, #146, #312) |

The Packaging job has no path filter: the ruleset on `main` wants its checks on every
pull request, and a skipped job would count as missing. `go test ./packaging` also keeps
the MIT text in `packaging/debian/copyright` equal to `LICENSE` (NFR-09); it runs in the
Test job. So does `go test ./internal/repocheck`, which keeps the command lists for
Claude Code and Codex equal and checks that Vibe's file allows the same commands plus
Vibe's own readers and that OpenCode's file does the same as Codex's (QA-15). For
OpenCode, whose last matching rule wins and which allows everything without a rule,
the test also decides each command in rule order and checks that any other command,
path outside the repository or T3 tool asks
([ADR 0040](adr/0040-where-agent-rules-live.md#opencode--2026-11-09)). Lists kept in
the test itself make every file ask before pushing or changing GitHub (also
`gh cache delete` and all of `gh api`, and no broader or narrower allow may cover
them), block typed container commands, keep Vibe's deny defaults and grant only the
named T3 tools, never one from a must-ask list. These check the files, not that an
installed tool loaded them
([ADR 0040](adr/0040-where-agent-rules-live.md#permission-configuration--2026-11-04)).
QA-16 tests invoke the
real Make target against a fake Podman, checking mounts, environment isolation,
hostile flags and rejected recipe names, and, in a real Git repository, that a
checkout's own `core.fsmonitor` never runs and another repository is refused. They do
not require Podman. They also substitute private host proc/cgroup fixtures: correct
runtime limits pass; wrong memory, swap, pids, nice or network, unreadable evidence
and writable recipe cgroups fail before `start`, even when the image would report
exit code zero. File gates also exercise cancellation during launch, execution,
cleanup and audit writing, with repeated signals, through all four run paths,
including both serial and concurrent default Systemd/install dispatch. A private
pseudo-terminal checks actual Ctrl-C during a foreground dispatcher command, worker
stdin and final output with terminal output stopping enabled
(`TestQA16_CancellationDrainsTransactions`,
`TestQA16_TerminalCancellationKeepsDispatcherForeground`, QA-16, ADR 0034).

The separate Systemd in containers job prepares Podman, user
namespace mappings and a systemd user manager with delegated memory and pids
controllers on its disposable runner before invoking the same local command.
The host's enforcing `unix-chkpwd` AppArmor profile receives a local
`dac_override` allowance so Fedora's PAM helper can read container account data
([ADR 0034](adr/0034-containers-through-one-script.md#ci-policy-clarification--2026-10-26)).
Its `ci` audit label is removed before Podman runs. Artifacts retain `.audit/`,
including hidden files and failed-run logs, for 14 days; CI never commits them.
The artifact is named `systemd-container-audit-<attempt>` to distinguish workflow
attempts without requesting overwrite. PR runs test a detached merge commit;
their audit records use that commit with an empty branch, linked to the PR by the
workflow run.

```text
checkout audit history → remember line count → setup → test appends distro records
                                                        ↓ even after failure
                                      summary reads only new records → audit upload
```

The job summary names the tested commit and lists Ubuntu 26.04 and Fedora 44 in
that order, with `✅ pass` or `❌ fail` and the audit's elapsed seconds. The workflow
records the audit line count immediately after checkout, before toolchain and
rootless setup. The summary reads only records appended after that boundary for
the tested commit and the two `systemd-*` recipes; package-install records do not
count. The artifact still contains the full audit history.

The summary step uses `if: always()` and runs immediately after the test, before
failure diagnostics and artifact upload. Missing files, missing boundary metadata,
absent or invalid results, and duplicate distro records show `no result` with `—`
for time. A valid result with an absent or invalid duration keeps its result and
shows `—` for time. A setup or binary-build failure can leave both distros without
records; a cancelled run can leave only one. The table never infers a distro's
result from the overall job status. Runner loss, force cancellation or a job
timeout can prevent the summary from completing, even with `always()`.

`internal/repocheck` executes `.github/scripts/systemd-summary.sh` with synthetic
audit files and checks the workflow's boundary, ordering and failure handling,
without containers. A real PR CI run is still needed to verify the rendered
summary. This table describes one job attempt; it does not count streaks or
change #172's per-distro evidence gates.

## Rootless container checks

```text
host checkout/           → /src   read-only
host checkout/.tmp/run/  → /work  writable

start → controller not found → restart with broken config → waiting for a valid configuration
                                                        → fix config → controller not found
```

Install rootless Podman first, with subordinate UID/GID ranges and delegated cgroup
v2 `memory` and `pids` controllers. The script refuses rootful operation and fails
if a limit cannot be applied. It needs Bash, GNU coreutils, util-linux and a working
systemd user manager on the host.
The runtime has no network, 512 MiB memory, no swap, at most 256 processes and nice
priority 10 or lower. Image builds may download packages. The build engine and its
container share a limited user scope: 512 MiB, no swap and 256 tasks, with builds
at reduced priority. An uncached two-step probe proves ancestry and limits before
any recipe build ([ADR 0037](adr/0037-builds-in-a-limited-user-scope.md)).
Only that trusted probe sees the host cgroup namespace; recipes use a private one.
After creation and mount inspection, `podman init` leaves the entrypoint waiting.
The host verifies the actual process's cgroup limits, nice value and loopback-only
network through `/proc/<pid>` and `/sys/fs/cgroup` before starting either recipes
or systemd containers. Recipe cgroup mounts must be read-only. Missing evidence
fails and removes the container. In-image limit checks remain diagnostic logs;
an image-controlled shell and exit code cannot prove kernel enforcement.
Images are retained and reused until their build inputs change. Systemd image inputs
are their Dockerfiles; custom recipes include their whole folder. Both also hash the
build worker, probe and pinned configuration. A new image is built without reusing
old layers. There is no CPU quota and no need for a CPU controller (ADR 0034).

`make test-systemd` builds `bin/apptrol` through a fixed helper after clearing the
caller environment; Make's `BINARY`, `LDFLAGS`, version fields and `GOFLAGS` cannot
change that build. It runs each distro once (or `RUNS` times, see
[below](#collecting-the-172-evidence)) and installs the binary and the shipped
unit, checks the version-prefixed Status text, restarts with invalid configuration,
then fixes the file and waits for recovery. It allows 60 seconds for systemd and
the user manager to start, and 15 seconds for each Status change. The fixture is
`test/container/valid.toml`; no controller or sound server is exposed. Hardware,
multi-user desktop behavior and the brief stopping state remain in
[TC-SVC-001](testing/cases/svc.md).

The concurrency ceiling is 8, reduced from available memory to leave 4 GiB free
before starting. Each container reserves 512 MiB in that calculation. Memory alone is
not enough: per-user inotify instances (`fs.inotify.max_user_instances`) are shared
by every rootless container and the desktop, and 16 systemd containers at once ran out
of them ([ADR 0034](adr/0034-containers-through-one-script.md#repeated-runs--2026-10-28)). The two
distros run side by side when possible; invocations across this repository's worktrees
wait on `apptrol-containers.lock` in Git's common directory. That host-only lock is
never mounted and prevents budgeting the same memory twice. Only `make test-systemd
RUNS=<n>` repeats runs; the other targets run each recipe once. `JOBS` from the caller
does not override the ceiling.

For another experiment, add `.audit/recipes/<name>/Dockerfile` and `commands.sh`,
then run `make container-run RECIPE=<name>`. Names start with a letter or digit and
contain only letters, digits and hyphens. The recipe folder and its contents must
not be symlinks. The image must provide `/bin/sh` and the basic commands used by the
recipe. `commands.sh` runs inside the container, from `/work`, after the limit checks.
The sample recipe writes `/work/result.txt`. Host environment variables, image
environment defaults and additional script arguments cannot add container flags;
`FLAGS=--privileged` is ignored. Container defaults come from the repository's
`containers.conf`; default `mounts.conf` mounts and host OCI hooks are disabled.
The runner checks the two mounts before starting.
Make pins its shell and shell flags. Alternative Makefiles (`-f`, `MAKEFILES`),
`--eval`, Make-language expressions in variable assignments, and other ways to
replace or execute code before the approved targets remain forbidden by policy.
Prefix allow rules cannot enforce those argument restrictions on their own.
Builds use an empty registry-auth file and certificate directory. Host-side Git
transports are disabled, including HTTPS, to prevent access to saved logins or
`.netrc`; use public archive URLs instead of Git sources in Dockerfiles. These
temporary credential-control files and the probe's image-ID file are removed
before the runtime container starts, leaving `/work` empty.

Each attempt appends a line to `.audit/runs.log`, including failures and invalid
recipe names. It records a recipe hash so changed test code is distinguishable.
`commit=` identifies the source commit captured at invocation start; `dirty=yes|no`
records source changes, including untracked non-ignored files. Only `.audit/runs.log`
is excluded, so appending the first distro's result does not taint the second.
For acceptance evidence, commit source changes first and require `dirty=no`.
Use `make test-systemd AGENT=gpt-6-astra` (or the model/caller actually starting it)
to record attribution. `AGENT` and `RUNS` are the only environment exceptions, both
validated and never passed to Podman: `AGENT` is an audit-only label (omitted, it is
`unspecified`), `RUNS` a number of repeats.
Successful workspaces and logs are removed; failed ones remain in `.tmp/` and
`.audit/logs/` until `make test-clean` removes them
([clean-up](#clean-up-of-kept-failed-runs)). Those full logs can contain private host data and must not be
committed. A damaged or symlinked audit directory is refused before writing anything.
The initial setup-proof records without a hash predate the complete Status test;
they must not count toward #172's consecutive-pass gate.

### Collecting the #172 evidence

The CI job became a required check after 300 green runs in a row per distro on the
owner's machine and 10 green CI runs per distro
([ADR 0034](adr/0034-containers-through-one-script.md#required-check--2026-10-29),
point 6); a distro or recipe added later collects its own the same way. One call
collects them (QA-16, #172):

```text
commit first (dirty=no), then:
make test-systemd RUNS=300 AGENT=<model>

  build bin/apptrol once
  ubuntu #1, fedora #1          each builds and proves its image
  up to <jobs> at once          ubuntu #2 … #300, fedora #2 … #300, each its own audit line
  summary                       RUNS=300, up to 8 at once, wall time <seconds> s
                                systemd-ubuntu: 300 passed, 0 failed, 0 not started
                                systemd-fedora: 300 passed, 0 failed, 0 not started
```

`RUNS` is a plain number from 1 to 1000 (no sign, space or leading zero); anything
else is refused before any container starts. The default is 1. Every run writes its
own line to `.audit/runs.log`, and the call holds the shared lock throughout, so other
worktrees wait. `<jobs>` is the ceiling above (at most 8).

**A red run resets the count.** One failed run starts that distro's count from zero,
so the call stops starting new runs after the first failure, lets the running ones
finish, exits 1 and prints `First failed run: run-<id>`. Its folder and log are kept
for a look and an issue (ADR 0034, point 6); the count starts again with the next
call, from the next green line in `runs.log`.

### Package installs

`make test-install` checks the packages people install, not a binary copied in by hand
(QA-17, QA-16, [ADR 0034](adr/0034-containers-through-one-script.md#package-installs--2026-10-26)).

```text
make snapshot        you run it: dist/*.deb and dist/*.rpm (GoReleaser, on your machine)
make test-install    Ubuntu 26.04:  apt-get install /tmp/apptrol.deb
                     Fedora 44:     dnf install /tmp/apptrol.rpm
                     then, from the installed files: start → controller not found
                       → broken config → waiting for a valid configuration → fixed → controller not found
```

The script never runs GoReleaser: it would run unsandboxed on the host. It reads the
packages from `dist/`, which the container already sees as part of the read-only checkout,
so the mounts, limits and proofs are exactly those of `make test-systemd`. Each
container starts from the same image and has no `apptrol` file yet (a leftover fails
the run). Inside, the check:

- picks the one package for the container's own architecture whose file name carries
  `snapshot.g<hash>` or the older `snapshot.<hash>`, where the hash (seven or more
  hex digits, whatever length GoReleaser chose) starts this checkout's full commit
  (`test/container/pick-package.sh`); a
  snapshot left in `dist/` by an earlier commit, a second match or no match fails with
  "run make snapshot". The runner passes the full commit, because the length of Git's
  short form depends on the checkout's own `core.abbrev`;
- installs it with `apt-get install --no-install-recommends` or
  `dnf install --disablerepo='*'`, which also runs the package's maintainer script;
- checks that the package manager owns `/usr/bin/apptrol` and the unit
  (`dpkg -S`, `rpm -qf`), that the package's `~snapshot` version matches the
  `-snapshot` version in `apptrol --version`,
  and that the binary's embedded `(commit <rev>, built ...)` revision is at least
  7 hexadecimal digits and matches the start of this checkout's full commit
  (proving a 7-hex-digit / 28-bit prefix match, since `internal/version/version.go`
  abbreviates `Commit` to 7 characters, and rejecting missing or unusable revision
  evidence);
- then runs the Status checks of `status.sh`, with the unit from the package.

The maintainer script runs as root, but only inside the container: root there is your
unprivileged user on the host, with no network, the checkout read-only, `/work` the only
writable folder, and the memory, process and priority limits proven from the host
before the container starts. The only code that runs is the repository's own
`packaging/scripts/postinstall.sh`.

**What it cannot check.** There is no network, so a distribution's repositories are not
used: dependencies the package might declare are not resolved, and Recommends
(`pipewire-pulse`) are not installed. The packages declare none that are required, so
the install works; a new required dependency would make the check fail where a real
install would succeed, and then belongs in #116's VM tests. Removing and upgrading the
package, `zypper` and the PipeWire part stay in #116.

Each distro writes its own audit line, `recipe=install-ubuntu` and `recipe=install-fedora`.
They are counted on their own and are not part of the Status check's 300-run gate: a
check added later runs outside the required job until it has its own evidence
(ADR 0034).

### Clean-up of kept failed runs

A failed run keeps its folder and its log, to look at. `make test-clean` removes them
when you are done looking (QA-18, [ADR 0034](adr/0034-containers-through-one-script.md#clean-up-of-kept-failed-runs--2026-10-27)).

```text
.tmp/run-AbCd1234/            ┐ failed run's workspace; may hold files of other user IDs
.audit/logs/run-AbCd1234.log  ┘ its full log                                   → removed
.tmp/keep-me, .audit/logs/notes.log          other names                       → left alone, listed
.audit/runs.log                              the evidence ledger               → kept, one line added
```

The folders are written by container users that map to subordinate user IDs, so your
own user often cannot delete them. The script removes them with `podman unshare rm`,
the same call it makes after a passed run. That is not a container: no image, no mount,
nothing is started. What keeps it safe:

- **Exact names only.** `run-` plus 8 letters or digits, directly inside this checkout's
  `.tmp/` (and the same with `.log` in `.audit/logs/`). Anything else is left alone and
  printed. Other worktrees and clones have their own folders; the script never looks at
  them.
- **Links are never followed.** `.tmp/`, `.audit/` and `.audit/logs/` must not be links
  (the script refuses before it writes anything, as for every run). A link *named* like
  a run is removed as a link; what it points at stays. The wait for the lock can be as
  long as a run, so the folders are looked at again after it and before every removal:
  a link swapped in meanwhile stops the clean-up (and the audit line is never appended
  through a linked `.audit/runs.log`).
- **A mount stops the removal of its folder.** `rm --one-file-system` does not stop at a
  bind mount of the same file system, so a run folder with a mount at or below it is
  left alone and reported (`has a mount in it`); the others are still removed.
- **Not under a running check.** The script's shared lock is held for a whole run, and the
  clean-up takes it first, so it waits for any run in progress.
- **One failure does not stop the rest.** Each failed removal is printed, the exit status
  is 1 and the audit line says `result=FAIL`.
- **Recorded like a run:** one line in `.audit/runs.log` with your `AGENT=` label,
  `recipe=@clean` (an `@` cannot be part of a recipe name, so it never mixes with a
  recipe's evidence) and `image=none`; the names and counts are only printed. A refusal
  by the shared preflight (a link, another repository) writes nothing, as for runs.

```text
2026-10-27T… run=clean-<id> agent=<model> branch=… commit=… dirty=no recipe=@clean hash=… image=none jobs=8 result=PASS seconds=1
```

Run it as `make test-clean AGENT=<model>`. Manual case:
[TC-QA-006](testing/cases/qa.md#tc-qa-006--make-test-clean-removes-kept-failed-runs-including-files-of-other-user-ids).

## Writing tests

- **No hardware, no network, no desktop.** Tests use fakes for the controller and the audio
  server. Integration tests are the only exception: they talk to a real audio server and
  run only when `APPTROL_PULSE_TEST=1` is set (see `internal/audio/pulse/integration_test.go`),
  and against a private D-Bus with fake media players or a fake logind when
  `APPTROL_DBUS_TEST=1` is set (see `internal/desktop/integration_test.go` and
  `internal/session/session_test.go`). CI runs both.
- **Table-driven.** One test function, a table of cases — see `cmd/apptrol/main_test.go`.
- **Name tests after requirements** where one applies, e.g. `TestSOLO05_PressingSoloAgainTurnsItOff`.
- **Bug fixes** come with a test that fails without the fix (QA-11). Write it first and
  watch it fail, then fix: a test written after the fix can pass by accident. Name it
  after the requirement the fix restores, e.g. `TestCFG06_WatchRecoversAfterPermissionsAreFixed`.
  If only hardware or another program can show the bug, add a manual test case in
  [docs/testing/](testing/cases/README.md) instead.
- **Test behaviour, not lines.** Coverage is a safety net, not the goal.

CI's Packaging job runs `lintian` on every pull request (see *What runs in CI*), so the
copyright file and the rest of the .deb are checked before a candidate exists. For
Debian packaging changes, also run [TC-NFR-001](testing/cases/nfr.md) on the
installed candidate, including its description in Discover (NFR-10). Record missing tools as
blocked checks and Discover's license display as an observation, not a guarantee of
the package format.

## Status line

Status-line tests in `internal/service/status_solo_test.go` use fake adapters to
exercise solo on, off and moved, stream cork/uncork and removal/addition, MPRIS
play/pause and removal, the session bus disconnecting (players are forgotten until
the reconnect's snapshot, #297), and controller disconnect/release (SVC-13). The
adapter side of a bus outage is `TestDESK02_BusDisconnectClearsStalePlaybackIndicators`,
which drives `Bus.Run` through fake connect and session hooks. Playing means
any matched uncorked stream or any matched player reporting `Playing`; unrelated
apps do not count, and changes that leave the text unchanged send no Status line.
Saved solo is covered with the same read-only mixer state. Run
[TC-SVC-003](testing/cases/svc.md#tc-svc-003--the-status-line-names-an-active-solo)
on an installed candidate for the controller and systemd check.

## Configuration tables

[TC-CFG-005 to TC-CFG-008](testing/cases/cfg.md) cover `[outputs]` selectors and
cross-table validation (CFG-20), monitor warnings without rejecting the file (CFG-21),
and device discovery instructions (CFG-22). Config and CLI tests need no audio server;
service tests use fake adapters to verify warnings at startup and reload, and rejection
of invalid output reloads. The `outputs-table` and `device-monitors` fixtures exercise
the new table and warnings. A regression test checks that a fixed output matching
`"speaker"` never controls an app stream named `"speaker"` (OUT-01).

The list command's sections are also covered by Go tests: `TestLAUNCH16_…` in
`cmd/apptrol/list_test.go` and `main_test.go` check that `apptrol list outputs`,
`list inputs` and `list playing` print only their section from the same code as
`apptrol list`, that an unknown word after `list` names the valid ones, and that the
whole listing keeps its sections and headings (LAUNCH-16).

Desktop files are read without a line-length limit, and a file whose read fails or that
is over the 4 MiB cap is rejected and logged: `TestLAUNCH02_…` in
`internal/launcher/launcher_test.go` and `internal/service/service_test.go` cover a line
over 64 KiB with keys before and after it, read errors, the warning and debug log
records, startup logging in the service, first-folder-wins over a rejected file, the
cap's boundary and a last line without a trailing newline (LAUNCH-02, LAUNCH-03).
[TC-LAUNCH-004](testing/cases/launch.md#tc-launch-004--a-desktop-file-that-cannot-be-read-counts-as-not-installed)
lists the automated Go tests covering startup, CLI warnings, first-folder-wins,
press-time isolation (`TestLAUNCH02_ButtonPressLogsOnlyPressedRejectedDesktopFileAndRecovers`)
and recovery.

## Launcher connections

[TC-LAUNCH-002](testing/cases/launch.md#tc-launch-002--launcher-presses-share-a-healthy-systemd-connection)
exercises the shared systemd connection with a fake manager and private Unix sockets.
It checks that a failed app start keeps a healthy connection, a transport failure closes
the failed connection, and a press reconnects if the connection broke while idle. The
first press's context can cancel stalled setup and a completed connection serves later
presses (LAUNCH-04, LAUNCH-11).

## Default input

INPUT-09 and CFG-20 are covered without real audio by
`internal/config/inputs_default_test.go`, the CLI's
`TestCFG20_CheckShowsDefaultInput`, `internal/mixer/input_default_test.go`,
`internal/audio/pulse/input_test.go` and `internal/service/input_test.go`.
`TestINPUT09_ListShowsDefaultInputOwner` checks both the full listing and
`apptrol list inputs`, including an overlapping fixed input that yields.
They check selector errors, saved mute transfer, volume kept until a move,
switches and snapshots, no default or a device arriving later, both overlap orders,
held M/cough/talk-over ending and working on a fresh press, late restores, released
guards, stale generations, and a held mute debt settled after its window.
The adapter tests count writes before and after a distinct restore, verify that
failed writes preserve a pending restore, and check mute echo attribution and
held-mute logging with volume-only notifications (INPUT-09, MUTE-07, #252).
Review regressions also check a yielding slider's dark M LED and inactive M/S
buttons, including cough and talk-over, and one talk-over transition and app-volume
write when a selector reload ends a held state.
`TestINPUT09_DeviceReleaseAnsweredOnce` covers description changes and snapshot
default switches without duplicate ownership releases. Yielding-move tests check
position persistence and the explanatory log without a device volume write;
`TestINPUT09_RepeatedDefaultNoticeDoesNothing` keeps a held M live on a repeated notice.

```text
make check / make test ─► fake devices, no live setup
make test-audio        ─► silent sources, real default switched and restored
manual input cases    ─► controller LEDs, held buttons and talk-over
```

`TestIntegration_INPUT09_DefaultInputFollowsASwitch` and
`TestIntegration_INPUT09_NewDefaultDefendsReportedRestores` are gated by
`APPTROL_PULSE_TEST=1`, run by `make test-audio`. They switch only silent test
microphones, restore the original default, and check both M modes and reported
volume/mute restores. Run them only while holding the owner's live-setup grant.
Default-source requests wait until a server read reports the requested device,
including during restoration: a successful request can precede the actual change.
`TestIntegration_Backend` answers each new input's reported identity with
`KeepDevice` before expecting guard defense, as the real mixer does (INPUT-09).
They do not prove read-back of silently lost input writes (#174).
[TC-INPUT-001 and TC-INPUT-002](testing/cases/input.md) use `input-default` and
`input-default-hold`; each case restores the original default as well as the fixture.

## Output volume

Output balance (OUT-14 to OUT-16,
[ADR 0039](adr/0039-output-volume-keeps-channel-balance.md), #156) is covered by
requirement-named tests in `internal/audio/pulse/output_balance_test.go`:
channel scaling, mono/surround, zero, boost, rounding drift, snapshots/reconnect,
overflow resync, layout changes, outside edits, failures, guard retries/read-back,
ownership generations, release, default takeover and latest-move ordering.
Delayed-echo regressions interleave two writes and their reads; boundary tests
cover the one-unit consistency tolerance, near silence and levels above the
control's write cap (ADR 0039).
`make check` runs these without an audio server. `make test-audio` additionally
checks actual channel vectors on silent stereo and six-channel outputs with active
silent streams. [TC-OUT-010](testing/cases/out.md#tc-out-010--output-volume-keeps-channel-balance)
and the `output-balance` fixture cover controller movement and listening, which
need the owner during the rc1 run; automated results do not mark that case passed.

A fixed output (`match`) on a slider or knob sets its device's volume (OUT-01, OUT-02,
[ADR 0027](adr/0027-output-volume.md)); one with `device = "default"` acts on the
system's default output and follows it (OUT-03, [ADR 0038](adr/0038-default-output-follows-the-server.md)).
`internal/mixer/output_default_test.go` covers following each change (the new default
keeps its volume, the mute moves, the previous one is released and gets no more
writes), the volume set only by a move (not at connect, reload or a change), no
default or one not reported yet, an outside mute on the default, and the overlap with
a fixed output in both control orders, logged at info (OUT-04). The fuzz test changes
the default too and checks that nothing but a move sets its volume.
`TestOUT03_ServerChangeReportsANewDefaultOutput` covers the adapter's `serverChange`,
`TestOUT03_DefaultOutputFollowedThroughTheService` the whole loop, and
`TestIntegration_OUT03_DefaultOutputFollowsASwitch` switches the real default between
two silent test outputs with `pactl set-default-sink` and restores the one it found
(the owner chose this, 2026-10-19). It waits out the new-output guard first;
`TestIntegration_OUT03_NewOutputBecomesTheDefault` covers a new device that becomes
the default inside its window, twice: one no fixed control matches, and one a fixed
knob set to 80 % first. A `pactl` change inside the window stands in for WirePlumber's
restore: the mute is set back, the control's saved mute stays, and the earlier owner's
80 % is not defended. The mixer starts only once a test output is the default, from a
snapshot of test outputs only. In `output_mute_test.go`, with the real mixer,
`TestOUT03_NewDefaultOutputRestoreDuringTakeoverIsNotTakenOver` forces the narrow
order (a restore read after the release, handled after the takeover),
`TestOUT03_DefaultNamedBeforeTheDeviceAppearsDefendsTheMute` the other order, and
`TestOUT03_DefaultTakeoverStopsDefendingTheEarlierOwnersVolume` the stale volume
(ADR 0038 point 6). `TestOUT03_DefaultTakeoverForgetsTheEarlierOwnersVolume` and
`TestOUT03_ReloadToDefaultForgetsTheFixedVolume` (a reload that makes the same target
follow the default) and `TestOUT03_DefaultToDefaultHandoverForgetsTheVolume` (one
default control hands the device to another) check when the mixer sends `ForgetOutputVolume`; the fuzz test checks it only names a device
a default control holds. The mixer's tests in
`internal/mixer/output_test.go` cover choosing the device (case-insensitive, first by
name with a warning, kept while it matches), the volume up to `max_volume`, an unknown
position (left alone, PRIO-04), outside changes (not reverted), first-control ownership
when outputs match one device, and releasing a device no control holds any more
(CTRL-06). `output_mute_test.go` covers M, saved mute, outside mute on sliders and
knobs, re-plug, ownership transfer (OUT-04/05/06, ADR 0035), and M's LED: lit while
muted with M or from outside, also from saved state, dark on a control whose device an
earlier control owns (OUT-10). App solo, talk-over and S never change an output
(OUT-07, OUT-11, ADR 0036).
`TestIntegration_OUT06_OutputMuteAndOutsideChange` exercises output mute writes and
outside events on a silent output through the real server: an outside unmute within
the new-output guard's 3 seconds is set back, one after them is taken over (#177).
The guard's mute defense is unit-tested in `output_mute_test.go` by feeding
`sinkEvent` the reads a notification would give, with writes through the
`outputMuteWrite` hook: `TestOUT05_LateServerMuteRestoreIsSetAgain` is the
regression (write muted → echo → server unmutes → the mixer hears nothing and muted
is set again; it fails without the fix, QA-11), and the others cover an outside change
after the window (`TestMUTE07_OutputMuteChangeAfterTheGuardIsTakenOver`), an M press
within it (`TestOUT06_MPressWithinTheGuardWins`), release and a stale release
(`TestCTRL06_ReleasedOutputMuteIsNoLongerDefended`: a released output's change is held
within the window and reported after it, ADR 0038 point 6), ownership moving to another
control with the real mixer (`TestOUT04_OwnershipTransferDefendsTheNewOwnersMute`),
removal and reappearance (`TestOUT05_ReappearedOutputDefendsOnlyItsNewMute`), a lost
mute write (`TestOUT05_ReadBackSetsALostMuteAgain`), pending ownership
(`TestOUT05_PendingOwnershipHoldsTheMuteUntilKept`), the window ending while the
guard writes (`TestOUT05_GuardEndingDuringItsWriteStillHoldsTheRead`) or after it held
a read but before its defense, through the `afterHold` hook
(`TestOUT05_GuardEndingBeforeItsDefenseStillSetsTheMute`), and a change
held while ownership was pending whose answer comes after the window: kept, released,
a stale answer first, a change by the user after the window, removed
(`TestOUT05_HeldMuteIsSetWhenTheAnswerComesAfterTheWindow`). A guard kept past its
window never undoes a newer change: a rename without a mute change owes nothing, a
read-back after the window does not read, a newer M press wins, and a matching read
or read-back settles a debt (`TestMUTE07_GuardPastItsWindowNeverRevertsANewerChange`).
`TestOUT05_DescriptionAndMuteChangePreserveOwnersState` feeds a combined adapter
notification into the mixer: newly matched, still matched and no longer matched
devices keep physical and saved mute consistent. The fuzz test generates outside
output mutes and overlapping matches, checking that ignored controls cannot write outputs.
The adapter's unit tests check that a slider move is never overwritten by the
new-output guard (`TestOUT01_LatestSliderPositionWinsOverAGuardWrite`) and that a
released output is no longer defended (`TestCTRL06_ReleasedOutputIsNoLongerDefended`);
both wait on a hook in `Apply` (`beforeWire`), not on sleeps. A read that sees a new
description with a restored volume is defended only once the mixer keeps the output
(`TestOUT05_RenamedOutputIsDefendedOnceTheMixerKeepsIt`; in the mixer,
`TestOUT05_OutputThatStillMatchesAfterARenameIsKept`), and each release is logged once
(`TestOUT13_OutputReleasedIsLogged`).
`TestCTRL06_RenamedOutputWaitsForReleaseAcrossNotifications` forces rename → second
notification with restored volume → no guard write → late release, without sleeps;
it fails on the original guard with an unwanted 30 % write (QA-11).
`TestCTRL06_OutputOwnershipRejectsOlderGenerations` checks stale keep/release answers
and removal/reappearance, and `TestCTRL06_OutputOwnershipEchoesReportedGeneration`
checks that the pure mixer echoes tokens, including snapshots and reload releases.
The fuzz test has outputs on slider 7 and knob 7, and checks that a released device is
held by no target and a kept one by a target. `make test-audio` sets a silent test
output to 30 % right after it appears and reads it back
(`TestIntegration_OUT01_OutputVolume`), and checks the guard on a real server
(`TestIntegration_OUT05_GuardSetsTheOutputVolumeAgain`): a volume set from outside
within the 3 seconds goes back to 30 %, one set after them stays.
`TestIntegration_OUT05_GuardSetsALostWriteAgain` drops Apptrol's first write, as
PipeWire 1.0 lost one on CI (#166): the server reports no change, and the guard's read
200 ms after the write sets 30 % again. Tests that count or drop writes wrap
`serverOutputWrite`. All three log the
adapter's debug records, so a failure on CI shows each read and write; the manual
cases are [TC-OUT-003 and TC-OUT-004](testing/cases/out.md), with the `output-fixed`
fixture.

## Media players on outputs

An output with a `player` list (MEDIA-12, [ADR 0045](adr/0045-a-player-list-on-outputs.md),
#231) is covered without an audio server or a session bus.
`internal/mixer/output_player_test.go` checks R on such an output's column (play and
pause, its LED and the pause delay, `off` and launchers), that an output's `match` is
never compared with players, that a player matching an app and an output goes to the
first control in both orders and is logged with the output (`apptrol.app.type=output`,
`matched_by`), two outputs with one player, R on a control whose device an earlier
control owns (it still works, M stays ignored), a reload that removes the list, and
`[media] player` pinned to an output on a control or not (MEDIA-06).
`internal/config/players_test.go` checks the key and every rejection: in `[apps]`,
`[inputs]` and the old form, on `device = "default"`, an empty list or fragment, under a
layout (CFG-08), `play_pause` on an output without it (CFG-14) and `[media] player`
naming an output without it (CFG-15). `TestMEDIA12_CheckShowsAnOutputsPlayers` checks
`apptrol check`. The manual case is
[TC-MEDIA-003](testing/cases/media.md#tc-media-003--r-on-an-output-with-a-player-list-plays-and-pauses-that-player),
with the `output-player` fixture and a browser video.

One program with several player names (#254): `TestIntegration_MEDIA01_OneConnectionWithTwoPlayerNames`
checks that a status change reaches every name of the connection and that a released
name leaves the other followed, with no stray change for the released one;
`TestIntegration_MEDIA01_ABacklogOfChangesKeepsItsOrder` sends 301 changes while the
events go unread and checks that every one arrives in order (MEDIA-01, `make test-desktop`).
The automated case is
[TC-MEDIA-004](testing/cases/media.md#tc-media-004--a-program-with-several-player-names-is-followed-under-each).

A player that is ready a moment after taking its name (#254):
`TestIntegration_MEDIA01_APlayerExportingItsObjectLateIsFound` takes a name, exports the
object only after Apptrol's first read failed, and checks that the player is added, at
connect and while running; `AChangeWhileWaitingIsNotLost` plays it right after the export
and checks that it ends *Playing*; `APlayerThatNeverExportsIsGivenUp` counts the retries
and the one warning; `APlayerGoneBeforeItIsReadyIsForgotten` and
`AHandoverWhileWaitingAddsTheNewOwner` end the wait without a warning, the second with the
new owner's player (MEDIA-01, `make test-desktop`). The unit tests
`TestMEDIA01_OnlyNotReadyAnswersAreReadAgain` (which D-Bus answers lead to another
read), `TestMEDIA01_TheEarliestWaitingPlayerIsReadFirst` and
`TestMEDIA01_AnAddedPlayerThatWaitsAgainIsStillRemoved` run with `make check`. The
automated case is
[TC-MEDIA-005](testing/cases/media.md#tc-media-005--a-player-that-is-ready-a-moment-after-taking-its-name-is-found).

## Log file

The file output's rotation and reloads (LOG-06, LOG-07, LOG-08,
[ADR 0008](adr/0008-logging.md), #250) are covered without a running service, with the
race detector: `TestLOG07_…` in `internal/logging/rotate_test.go` and `TestLOG08_…` in
`internal/logging/logging_test.go`. They check a deleted log file or folder, a rotation
that fails and is tried again after another `max_size` or a reload, a failed reopen,
archives kept on failed tries and trimmed after `max_files` was lowered, and reloads that
keep, replace, revive or fall back from the file while records are being written or a
write is stuck. The package variables `openFile` and `rename` let the tests make the
file system fail on demand. [TC-LOG-001 and TC-LOG-002](testing/cases/log.md) list the
tests; [TC-LOG-003](testing/cases/log.md#tc-log-003--a-deleted-log-file-comes-back-without-a-restart)
lists `TestLOG06_LOG07_DeletedLogFileRecoversWithoutRestart` in
`internal/service/log_path_test.go`, which exercises rotation and recovery of a deleted
log file through the running service without a restart or reload.
[TC-LOG-004](testing/cases/log.md#tc-log-004--file-logging-protects-the-configuration-and-saved-state)
lists the tests that reject a log path leading to the configuration or saved-state file,
or a configuration file at one of the log's archive names (#298).

## Manual hardware checklist

> This checklist is being turned into [test cases](testing/cases/README.md) with fixed
> configurations and a record of every run ([ADR 0031](adr/0031-manual-test-cases-as-docs.md)):
> Phase 1 first, then Phase 1.5. Until then, it is what a release is tested with; see
> [Running the release tests](testing/how-to-run-release-tests.md) for the fixtures and
> the run record.

Complete this on a real nanoKONTROL2 (CC mode, Momentary buttons, LED mode *External*)
before each release and note the result in the release description: all of it for a
MINOR release; for a PATCH release, the smoke set (H-00, H-01, H-03, H-08) and the steps
whose *Req.* names a requirement changed since the last release
([Choosing what to run](testing/how-to-run-release-tests.md#choosing-what-to-run),
ADR 0032). Start from an empty
state file unless a step says otherwise. For steps about volume, use a player that ties
its own volume to its stream, such as VLC or Elisa, not Spotify: Spotify resets its
volume on every track change ([#67](https://github.com/Dzobash/apptrol/issues/67)), which
would fail a step for a reason outside Apptrol.

After installing a candidate, restart Apptrol in **every** user's session that runs it
(`systemctl --user restart apptrol`, or log that user out): a running Apptrol keeps the
version it started with, whatever is installed. Check the running version in the log, not
only with `apptrol --version`, which shows the installed file:
`journalctl --user -u apptrol | grep "Apptrol starting"` names `service.version`, and the
Status line of `systemctl --user status apptrol` starts with it (SVC-13).

For the steps with several users, set `level = "debug"` in every user's configuration, and
read all users' logs in one timeline (as a member of the `adm` group, as the first user on
Ubuntu is):

```bash
journalctl _SYSTEMD_USER_UNIT=apptrol.service --since "18:00" | grep -E "front|releas|taking|stays with|controller (connected|released)|still held|ERROR"
```

### Phase 1

| # | Step | Expected | Req. |
|---|---|---|---|
| H-00 | `apptrol test`: move every slider and knob, press every button twice | Every control is shown with the right name and 0–127; each button's LED turns on, then off (Track and Marker buttons have no LED) | HW-01, HW-02, HW-07 |
| H-01 | Start the service with the controller unplugged, then plug it in | Log says it is waiting, then connected; LEDs set; no `no permission to open the controller` error (at debug, `controller not accessible yet` may appear) | SVC-03, LED-07, HW-08 |
| H-02 | Mute two apps, then unplug and replug the controller while running | Disconnect and reconnect logged; within 2 seconds the LEDs show the same state as before (M lit for the muted apps, input column lit) | SVC-03, LED-07 |
| H-03 | Play music in an app assigned to slider 1; move slider 1 from bottom to top | Volume follows smoothly from 0 % to 100 %; the desktop's volume settings show the same percentage (there is no on-screen popup yet; that comes in Phase 1.7) | CTRL-02 |
| H-04 | Same with an app on a knob | Volume follows | CTRL-02 |
| H-05 | Move an unassigned slider | Nothing changes | CTRL-01 |
| H-06 | Change the app's volume in the desktop mixer, then touch the slider | Volume jumps back to the slider's position | PRIO-01 |
| H-07 | Set slider 1 to about 30 %, then start the app | App starts at about 30 % | PRIO-03 |
| H-08 | Press M on slider 1, then again | App mutes (M lit), then unmutes (M off) | MUTE-01, LED-02 |
| H-09 | Press S on slider 1 | Only that app is audible; S lit on column 1 only; other M LEDs unchanged | SOLO-01, SOLO-02, LED-01, LED-02 |
| H-10 | With solo on column 1, press S on column 2 | Solo moves to column 2 | SOLO-04 |
| H-11 | Press S on column 2 again | Solo off; everything audible except user-muted apps | SOLO-05 |
| H-12 | Mute column 3, solo column 1, end solo | Column 3 is still muted | MUTE-04, SOLO-05 |
| H-13 | Mic on a slider: check LEDs, press M, speak | S, M, R lit; M turns off and mic is muted | LED-04, CTRL-05 |
| H-14 | Solo an app column while the mic is on a slider | Mic is not affected | SOLO-03 |
| H-15 | Edit and save the config (move an app to another slider) | Reload logged; new assignment works without restart | CFG-06 |
| H-16 | Save an invalid config | Error logged; old config keeps working | CFG-07 |
| H-17 | Mute an app, solo another (e.g. slider 1), restart the service (`systemctl --user restart apptrol`) | Mute restored; solo restored: S lit on the same column and only that app audible | STATE-03, STATE-04 |
| H-18 | With an app muted and another soloed: `systemctl --user restart pipewire pipewire-pulse` while running | Reconnect logged; volumes, mutes and solo re-applied to every stream that comes back; within 2 seconds the LEDs show the same state as before. Some apps do not reconnect to the restarted audio server and stay silent until they are restarted themselves; that is outside Apptrol | SVC-04, LED-07 |
| H-19 | Check `journalctl --user -u apptrol` and the log file, including the lines from H-16 and the button presses from H-08 to H-12 | Entries at the expected levels and formats, as in [`logging.md`](logging.md); every line has `apptrol.component`; each error has `error.type`; each configuration problem is its own single line; mute and solo lines name layout, control, app and button | LOG-* |
| H-20 | Set `max_volume = 150` under `[apps.tone-a]` for the test app on slider 1, save, move slider 1 to the top | The desktop mixer shows 150 %; with the slider in the middle, 75 %. Misplacing the setting under a layout is covered by [TC-CFG-001](testing/cases/cfg.md#tc-cfg-001--app-settings-under-a-layout-name-the-right-table). | CTRL-03, CFG-06 |
| H-21 | Assign two apps whose match lists overlap (`"fire"` and `"firefox"`); run `apptrol check` | Warning names both apps and which one gets the streams | CFG-12 |
| H-22 | With music on slider 1: press M1, then unmute the app in the Plasma volume applet; then mute it there again. Also mute the mic with the desktop (or `pactl set-source-mute`) | M1 turns off, then on again, following the applet; the mic's M LED turns off; each change is logged as "muted/unmuted outside Apptrol" and survives a restart | MUTE-07, LED-02 |

### Phase 1.5

Set the log level to `debug` (`[log] level`, or `apptrol --log-level debug` in a terminal)
so the reasons in the log can be checked too. Unless a step says otherwise: Spotify on
slider 1, a browser on slider 2, the microphone on slider 8; for steps about volume (e.g.
talk-over), VLC or Elisa on slider 1 instead of Spotify.

| # | Step | Expected | Req. |
|---|---|---|---|
| H-23 | Play music in Spotify, then a video in the browser. Press ▶, then ▶ again; then ▶▶ | The browser video pauses and ▶'s LED goes off, then it plays and ▶ lights (it started playing most recently); ▶▶ goes to the next item in the browser | MEDIA-05, MEDIA-06, LED-06 |
| H-24 | Set `[media] player = "spotify"`, save; with the browser video playing last, press ▶; then close Spotify and press ▶ | Spotify pauses, the browser video keeps playing; with Spotify closed, ▶ does nothing | MEDIA-06, CFG-15 |
| H-25 | Press ■ while VLC plays, then ▶ | VLC stops, then starts the track again from the beginning (Spotify only pauses on ■, see [Known issues](known-issues.md#-only-pauses-spotify)) | MEDIA-05 |
| H-26 | With Spotify playing, press R1; then R1 again; then pause Spotify in its own window | Spotify pauses and the R1 LED goes off at once; then it plays and R1 lights; pausing in Spotify turns R1 off too, half a second later (ADR 0033) | MEDIA-07, MEDIA-09 |
| H-27 | Play videos in two browser tabs; press R2; then M2 | R2 pauses only the most recently used tab; the other keeps playing (known issue), R2 goes off. M2 silences both tabs | MEDIA-07, MEDIA-09 |
| H-28 | Put an app without MPRIS on a slider (e.g. mpv without its plugin, or Discord) and play sound; press its R | Nothing happens; its R LED stays off; the log says there is no media player for the app | MEDIA-08, MEDIA-09 |
| H-29 | Restart the browser and play a video again; press R2 | R2 pauses it (the player's new instance number is found) | MEDIA-01, MEDIA-03 |
| H-30 | If KDE Connect is used: **close Spotify on the computer first**, then play Spotify on the phone; press R1 and ▶; then pause on the phone | Neither affects the phone; the log shows the phone's player as ignored (`other_device`). Pausing on the phone logs no `pause shown on the LEDs`: no LED follows an ignored player. With Spotify open on the computer, its R and ▶ pause the phone too: the desktop app controls the phone's playback through Spotify Connect, outside Apptrol; the log then shows the commands going to the desktop's `org.mpris.MediaPlayer2.spotify`, not to the phone's player | MEDIA-02, MEDIA-09, LOG-15 |
| H-31 | Set `record = { app = "<desktop ID>" }` (find it with `apptrol list apps <name>`), save, press ● | The app starts; the Record LED flashes briefly; the log names the unit | LAUNCH-01, LAUNCH-04, LAUNCH-08, LAUNCH-09 |
| H-32 | With that app open: `systemctl --user restart apptrol` | The app keeps running | LAUNCH-04 |
| H-33 | Set `if_running = "skip"`; with the app open from the menu, press ●; then close it, start it from a terminal and press ● again; press ● a few more times in a row with the app closed | Not started a second time either way; the log says how it was found (`unit`, then `process`). Presses in a row all work | LAUNCH-04, LAUNCH-06, LAUNCH-07 |
| H-43 | Put a Steam game's desktop ID on a launcher, as `apptrol list apps` shows it (Steam games are listed under their own name, not as `steam_app_<number>`), with `if_running = "skip"`; press it twice while the game runs; quit the game, leave Steam open, press it again | Steam does not start the game twice; after quitting, it starts again although Steam still runs | LAUNCH-07 |
| H-34 | Set `marker_prev = { command = ["konsole", "-e", "htop"] }` (or another terminal) and press Marker ◀ | The command runs in a new window | LAUNCH-05 |
| H-35 | Set a desktop ID that is not installed; run `apptrol check` | A warning names it; the rest of the configuration is valid | LAUNCH-10 |
| H-36 | Hold S8 while speaking (watch the desktop's microphone level or a recording), release | The mic is muted only while S8 is held; M8 is off while held, lit after; S8 and R8 stay lit | INPUT-02, LED-04 |
| H-37 | Set `m8 = { mode = "hold_to_talk" }`, save; speak, then hold M8 and speak; then unmute the mic in the desktop's volume applet | Muted (M8 off) until M8 is held; live (M8 lit) while held; the applet's unmute is undone and logged | INPUT-03, LED-04 |
| H-38 | In mode `mute`: press M8 (mic muted), then hold and release S8 (cough) | The mic stays muted throughout and after | INPUT-05 |
| H-39 | Set `s8 = { mode = "talk_over" }`. Music at about 80 %: hold S8; while holding, move slider 1 to the middle; release. Repeat with an app whose slider has not been moved since it was assigned | While held, apps drop to 25 % (desktop mixer); slider 1's move has no effect until release, then Spotify is at its new position. The unmoved app is muted while held, and the log says why | INPUT-04, INPUT-06, CFG-16 |
| H-40 | Set `m8 = { mode = "hold_to_talk", talk_over = true }`: hold M8 and unplug the controller; then plug it in, and stop Apptrol | While held, the mic is live and the music down; on unplug, the mic is muted, the music back, and the log says the held state ended (`controller_disconnected`). After stopping, the mic is still muted | INPUT-03, INPUT-04, INPUT-07 |
| H-41 | Run `apptrol --log-level debug` in a terminal (service stopped), then Ctrl+C and start the service | Debug lines in the terminal; the start record says the level came from the flag; the config file is unchanged; the service logs at the configured level | LOG-16 |
| H-42 | With `debug` set, check the log after H-23 to H-40 | Every player is listed as matched (with `matched_by`), not matched or ignored (with the reason); D-Bus records carry `apptrol.component=desktop` | LOG-10, LOG-15 |
| H-44 | Mute the app on slider 1 (M1 lit; S8, M8, R8 lit). `systemctl suspend`, wait a minute, wake the computer; look at the controller before touching it (lock screen still up). Repeat with `systemctl hibernate` if hibernation is set up | Within about 5 seconds of waking up, M1 and S8, M8, R8 are lit again without pressing anything. No `controller disconnected` in the log; it shows `system going to sleep` (debug), then `system resumed; sending LEDs again` with `apptrol.component=session`, then (debug) `LEDs sent again after waking up` with `apptrol.session.resend` 1, 2 and 3 | LED-09 |
| H-45 | Set `record = { app = "<desktop ID>" }`. Lock the screen (Meta+L), press ●, M1 and S1, move slider 1; unlock and read the log | Nothing starts, the Record LED does not flash; M1 and S1 work (M1 lit). The log has `launchers blocked` (`apptrol.screen.state=locked`), one warning `launcher pressed while the screen is locked; nothing started` for ●, one `button pressed while the screen is locked` each for M1 and S1, none for the slider, then `launchers allowed: the screen is unlocked`. After unlocking, ● starts the app | LAUNCH-13, LAUNCH-15 |
| H-46 | Set `record = { command = ["notify-send", "Apptrol", "started while locked"], when_locked = true }`, save; lock the screen, press ●, unlock | The configuration load warns about `when_locked`; after unlocking, the notification is there; the log has `launcher pressed while the screen is locked; started (when_locked)` | LAUNCH-14 |
| H-47 | Prepare once: a second user account runs its own Apptrol (`systemctl --user enable --now apptrol` once in its own login; its example configuration puts the microphone on slider 8, so S8, M8 and R8 light up when that Apptrol has the controller). Then: 1. note the time; 2. *Switch user* and log in as the second user; 3. press M1 and move slider 1; 4. *Switch user* again and log in as yourself; 5. read your log since the noted time | Step 2: your LEDs go out, then the second user's S8, M8, R8 light up. Step 3: M1 and slider 1 act on the second user's apps. Step 4: at the login screen the controller stays the second user's (their LEDs); after you log in, your LEDs are back within about 5 seconds. Your log: `another user is in front; releasing the controller` (`apptrol.seat.front=other_user`), `controller released`, `login screen in front; the controller stays with the other user`, `this user is in front again; taking the controller`, `controller connected`, and no ERROR (`no permission`, `in use by another program`). The second user's log since the noted time (as an administrator: `journalctl _SYSTEMD_USER_UNIT=apptrol.service _UID=<id>`) has no ERROR either; at debug level it may have `controller not accessible yet; retrying` with `apptrol.controller.grace=started` | SVC-08, SVC-09, SVC-10, SVC-11, HW-08 |
| H-48 | Move a few sliders and mute an app (M1). Put an error into the configuration (e.g. `knob3 = "nothing"`), save, and restart Apptrol twice (`systemctl --user restart apptrol`); then fix the error and save | Both starts log `invalid configuration; waiting for a valid one` and `saved state kept until a valid configuration is loaded` with the same counts as before; after fixing, `saved state applied`: the sliders' volumes and M1's mute are back, M1 lit | STATE-08 |
| H-49 | Default `at_login_screen`. Note the time; play music; *Switch user*, and at the login screen move slider 1, press M1, press ● a few times, press ▶ and press R1; then log in as yourself again | At the login screen your LEDs stay lit, slider 1 and M1 work, and ● starts nothing: one warning per press, `launcher pressed while the screen is locked; nothing started` with `apptrol.screen.state=inactive`; the log has `login screen in front; keeping the controller`. The music pauses when the login screen appears and does not resume by itself: the system takes the speakers from your session (outside Apptrol). ▶ and R1 start nothing either: one warning per press, `media button pressed while this session is not in front; nothing sent`, and no `button pressed while the screen is locked` for them; the log has `media buttons blocked: this session is not in front` at the login screen and `media buttons allowed: this session is in front` after logging in (TC-MEDIA-001) | SVC-10, LAUNCH-13, LAUNCH-15, MEDIA-11 |
| H-50 | Set `[controller] at_login_screen = "release"`, save. *Switch user*, at the login screen move slider 1; cancel back to your session | At the login screen all LEDs are off and slider 1 does nothing; the log has `another user is in front; releasing the controller` with `apptrol.seat.front=login_screen`. Back in the session, the LEDs return within about 5 seconds | SVC-10, CFG-24 |
| H-51 | If an SSH server is installed: while you are logged in at the desk, log in as the second user over SSH (`ssh <second user>@localhost`) and start its Apptrol (`systemctl --user start apptrol`); use the controller | The controller stays with you at the desk; the second user's log (`journalctl --user -u apptrol`) has `another user is in front; releasing the controller` and no `controller_busy` errors | SVC-08 |

### Phase 1.6

| # | Step | Expected | Req. |
|---|---|---|---|
| H-52 | **Hearing safety: turn the speakers' own knob or amplifier low first, keep headphones off, and put slider 7 at the bottom before saving.** Put your real speakers on slider 7 (`[outputs.speakers]` with `match` = part of their name from `apptrol list`, `max_volume = 100`), save; play music; move slider 7 slowly from the bottom up to the middle, then down; move it to the middle and change the volume with the volume keys | The desktop's volume settings show the speakers' volume following slider 7 (about 50 % in the middle), and the music gets louder and quieter with it; the apps' own volumes do not move. The log has `output matched` with `apptrol.device.selected_by=match`. The volume keys' change stays until slider 7 is moved again. Left/right balance is preserved; the loudest channel follows the control (TC-OUT-010) | OUT-01, OUT-02, OUT-05 |
| H-53 | With the speakers on slider 7 and music playing: press M7, press S7, press M7 again; then solo an app on another column with its S | M7 lights and the music stops; S7 does nothing and stays dark; the second M7 brings the music back and M7 goes dark. The app solo silences the other apps but not the speakers, and S7 and M7 stay dark | OUT-06, OUT-07, OUT-10, SOLO-03 |
| H-54 | **Hearing safety: put the headphones' volume low in the desktop's sound settings and keep them off your ears until the step says so; put slider 6 at the bottom before saving.** Add `[outputs.main]` with `device = "default"` on slider 6, save; play music on the speakers; move slider 6 to the middle. Choose the headphones in the desktop's sound settings; put them on and listen before touching slider 6; then move slider 6 a little. Press M6, choose the speakers again, press M6 | The music moves to the headphones at their own low volume: slider 6's middle is not put on them until slider 6 moves, and then it is. M6 mutes the headphones; after switching back, M6 stays lit and the speakers are muted (the mute moves with the control), and the headphones are unmuted again; the second M6 brings the music back on the speakers at the volume they had before. The log has `default output changed` with `apptrol.device.previous_name` for each switch, and `default output keeps its volume until the control is moved` | OUT-03, OUT-06, OUT-13 |
