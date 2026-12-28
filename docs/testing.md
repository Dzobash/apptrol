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
| `make test-desktop` | D-Bus integration tests in a private session bus (`dbus-run-session`): media players, a fake notification service, the tray icon with a fake tray, and a fake logind standing in for the system bus; your desktop's buses and media players are not touched |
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
| **Fuzz** | Runs every fuzz test (config, saved state, MIDI decoding, launch commands, mixer) for 20 seconds, with the newest stable Go |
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
which drives `Bus.Run` through fake connect and session hooks,
`TestDESK02_ReconnectBacksOffAndLogsRepeatedLossesAtDebug` (the reconnect backoff with
repeated losses at debug, and its `a stable real session resets the backoff and error
logging` subtest, which drives the real session past its startup scan),
`TestMEDIA01_FollowToleratesNilSignalQueue`, and `TestMEDIA01_APlaybackStatusReadErrorIsLogged`
(`make check`). Playing means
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

The on-screen display (#31, ADR 0052) is tested in five places. `internal/mixer`
(`feedback_test.go`): which outcome each press, move and outside change reports, and which
report none. `internal/launcher` (`outcome_test.go`): the outcome of each kind of start.
`internal/service` (`display_test.go` and `tray_display_test.go`): tables with every text,
named and generic, and the service with a recording display in simulated time: a rejected
reload, a refused change of the target and of another one, a dropped command, a late answer
and the timestamped Play/Pause window, an outcome that is withdrawn before a slow write,
the outage warning at 2 s, and `Quit` before the log and the session bus's end. The tray
and display tests also check the shared problem rows, every rejected reload, startup
without a valid configuration, a missing tray and a hanging reload log. `FuzzMixer` checks
after every event that an outcome that can still wait is true. `internal/session`
(`display_test.go`): the display gets the screen's state while the log and the event
queue hang, and while a read is stalled, also when the seat puts another session in
front. The session also waits for a started connection-loss callback before it returns.
What real desktops show is for the [OSD cases](testing/cases/osd.md).

The fifth is the sender: the `TestOSD…` tests in `internal/desktop` cover its rules with a fake bus, one group per
requirement. `internal/desktop/osd_problem_test.go` covers the shared problem box:
priority and replacement, per-occurrence closes, each rejected reload as a new occurrence,
late reports, and the 30 s wait after errors or service loss.
`TestOSD17_BetweenChoosingAndCalling` stops exactly between the choice of a
command and its call; `TestOSD28_StalledWrite` and `TestOSD28_Quit` hold a write, the bus
or the log; `TestOSD17_LockClosesTheLastFeedback` locks the screen
after closes and answers that cross, and `TestOSD28_CloseOvertakesTheReplacement` lets a
close overtake the replacement that it was meant for. The three
`…_OldContentReportedAfterTheAnswer` tests report a close of replaced content only after
the answer to the replacement.
`TestOSD26_ServiceGoes` lets a service crash on a warning again and again.
`TestOSD19_RandomPlays` plays 300 fixed random sequences against a model of a desktop
with `make check`; `FuzzOSD` plays others. The model keeps to the
specification: ids are unique, and a replacement keeps its id. In every play strangers
answer calls, all closes are reported late, also after the answer to a replacement, and a close can overtake a replacement, which is
then shown again. Every play ends with a lock, after which no name may be on screen. `TestOSD28_QuitAtAnyPoint` quits after a random
play, ends the connection at once, and checks that nothing is left on screen.
`TestOSD30_RecordsNameTheControl` reports something newer while a Notify is open, and
checks that its record still names the control of the older one. The
`TestIntegration_OSD…` tests use a fake notification service on a private bus
(`make test-desktop`); `TestIntegration_OSD28_PlayersWorkWhileTheDaemonIsSilent` controls a
media player while that service leaves a Notify unanswered.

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

## LED write fault and microphone open gate

The LED write fault and microphone open gate (LED-13, LED-14, OSD-31,
[ADR 0054](adr/0054-led-write-fault-warning-and-tray-line.md), #371) have no manual
hardware case: we know no safe way for a person to make a connected controller refuse LED
writes, and nobody has seen it on real hardware. Unplugging does not cause it, and neither
does the LED mode "Internal". Automated tests cover every layer: `TestLED13_…` in
`internal/controller/rawmidi` and `internal/leds`; `TestLED14_…` in `internal/leds`
(`Driver.WriteOn`) and `internal/mixer/micopen_test.go` (`MicOpens` and
`HandleRejectedMicOpens`); `internal/service/led_fault_test.go` and
`internal/service/led_mic_gate_test.go` (including random plays against state oracles in
simulated time); and in `internal/desktop`: `TestOSD31_RejectedMicrophone` in
`osd_test.go`, `osd_random_test.go` and `TestIntegration_OSD31_LEDFaultAndRejectedMicRepeat`.

## Manual test cases

The release is tested with the manual test cases in [docs/testing/cases/](testing/cases/README.md),
run in the passes of the [release runbook](testing/journeys.md), with fixtures applied by
`docs/testing/apply-fixture.sh` and the automated pre-flight of
`docs/testing/release-helper.sh preflight` ([ADR 0031](adr/0031-manual-test-cases-as-docs.md)).
Every row of the old hardware checklist, `H-00` to `H-54`, has been migrated to a case in
`docs/testing/cases/` — find the case for a row by its `Was: H-…` line
(`git grep 'Was:.*H-' docs/testing/cases/`) — which completes ADR 0031 point 7. The run is
recorded in `docs/testing/runs/vX.Y.Z-rcN.md`; how to run it is in
[Running the release tests](testing/how-to-run-release-tests.md).
