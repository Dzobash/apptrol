# Running the release tests

How to run the manual test cases on a release candidate, record the results and finish
with your own setup back in place. Why these tests are manual is in
[Testing strategy](strategy.md); the case format is in [Test cases](cases/README.md).

```text
install the candidate ─► restart Apptrol ─► copy the run template
        │
        ▼
for each case:  apply its fixture ─► do the steps ─► note Pass / Fail / Blocked
        │
        ▼
exploratory charter ─► --restore ─► summary, issues ─► owner's decision
        │
        ▼
commit runs/vX.Y.Z-rcN.md
```

## Before you start

- **Install the release candidate** and restart Apptrol in **every** user's session that
  runs it: a running Apptrol keeps the version it started with. Check the running
  version in the log: `journalctl --user -u apptrol | grep "Apptrol starting"` names
  `service.version`.
- **The controller:** a Korg nanoKONTROL2 in CC mode, buttons *Momentary*, LED mode
  *External* ([install guide](../install.md)).
- **Tools:** `pactl` (the virtual microphone), `notify-send` (the Record launcher of
  the `full-layout` fixture), and `mpv` (only for cases that request a test tone with
  `--tone`).
- **Hearing safety:** set the system volume to about 20 % and do not wear headphones for
  the first case. Fixtures start **silent by default** (#226); only cases that need sound
  request `--tone a|b|both`:
  - **Tone A (`apptrol-test-a`):** soft low-passed pink noise (`mpv --volume=65`)
  - **Tone B (`apptrol-test-b`):** gentle 330 Hz tremolo hum (`mpv --volume=88`)

  No general fixture goes above 100 %. Only a case that tests amplification
  (`max_volume` above 100) uses a fixture that does, and says so in its setup
  ([Hearing safety](../config.md#hearing-safety)).

  ```text
  gentle tone (opt-in) ─► mpv internal volume ─► stream volume (Apptrol) ─► system volume ~20 % ─► speakers
  ```

  On the first case that starts tone A, check your desktop's volume settings:
  `apptrol-test-a` shows the slider's value, not mpv's internal 65 %. If it shows 65 %,
  note it in the run record.
- **Make a run record:** copy [runs/template.md](runs/template.md) to a file named after
  the tag of the candidate you test, `runs/vX.Y.Z-rcN.md` (e.g. `runs/v0.2.2-rc1.md`),
  and fill in the header. One record per tested candidate: a second candidate gets its
  own record, and the first one stays as it is.

  ```text
  v0.3.0-rc1 tested ─► runs/v0.3.0-rc1.md   (a case failed, fixed)
  v0.3.0-rc2 tested ─► runs/v0.3.0-rc2.md   (passed ─► release v0.3.0)
  ```

## Choosing what to run

A MINOR release (a new phase, `0.3.0`) runs every case. A PATCH release (`0.2.2`) runs
the smoke set and the cases that check what changed
([ADR 0032](../adr/0032-patch-releases-test-what-changed.md)). Both collect Pass 0
evidence for the cases in scope and record the real launcher check in Pass 4.
Only run the container release cases on PATCH when selected by the changed requirements.

1. **List the changed requirements:** the IDs in the code commits from the last
   release's tag to the tag of the candidate you test (not `docs:`, `test:`, `ci:` or
   `chore:`). End at the candidate's tag, not at `HEAD`: commits merged after the
   candidate are not in what you test.

   ```bash
   git log --format=%s v0.2.1..v0.2.2-rc1 | grep -E '^(fix|feat|perf|refactor)' \
     | grep -oE '\b[A-Z]+-[0-9]+\b' | sort -u
   ```

2. **Find their cases:** every case whose `Covers:` (the old checklist's *Req.* column)
   names one of those IDs.
3. **Add the smoke set:** [TC-HW-001](cases/hw.md), [TC-HW-002](cases/hw.md),
   [TC-CTRL-001](cases/ctrl.md) and [TC-MUTE-001](cases/mute.md) — every control and LED,
   starting and connecting, a slider's volume, M's mute (the cases that replaced H-00,
   H-01, H-03 and H-08; see the [runbook](journeys.md#the-patch-smoke-set)).
4. **Write the scope** in the run record: the IDs and the cases they gave. You may add
   cases (a change without an ID, a failure that worries you), with the reason; never
   leave one of the selected cases out. `Scope: dev-tooling` cases (in
   [qa.md](cases/qa.md)) run only when their listed trigger files changed since the last
   release.

```text
v0.2.2:  CFG-06 HW-08 INPUT-03 MEDIA-01 MUTE-07 SVC-11
           → 7 consolidated cases (Was: H-01 H-15 H-20 H-22 H-29 H-37 H-40 H-47) + remaining smoke = 9 cases
```

## Recording automated evidence

Use [Pass 0](journeys.md#pass-0--automated-evidence-and-pre-flight-zero-hardware)
to map the selected cases to the checks that ran. For each result, record the
command or CI job link and the full SHA actually tested. Source and container
checks must use a clean checkout of the candidate. For installed checks, verify
the binary, service and package version in use.

`make check` alone leaves integration tests off. CI's Test jobs enable private
D-Bus and headless PipeWire. Only reuse CI evidence from the candidate's exact
SHA if the relevant tests ran. A green job without per-test output can hide
runtime skips. For cases whose execution you cannot verify, record missing
evidence or use the relevant local integration target. Always record the live
launcher result separately.

Mark missing or skipped evidence `NOT RUN` with its reason. If a case needs
that evidence, mark the case `Blocked`. For mixed cases, record the automated
result and the remaining hands-on observations. Keep prior run records as they are.

### Preflight boundaries

- **TC-SVC-002:** preflight checks the installed unit description, `Type=simple`,
  `NotifyAccess=main`, AppStream summary, active service and Status line. The case's
  `Documentation=` and restart-returns-at-once observations remain manual;
  `TestSVC13_UnitTitleIsTheAppStreamSummary` is separate `make check` evidence.
- **TC-CFG-008:** preflight's `check` only establishes that the installed
  `apptrol check` accepts the configuration (exit status 0). It does not verify the exact
  `output: device = "default"`, `output: apptrol-test-mic-sink` and `max 80 %` output,
  or the reload step. `TestCFG20_CheckShowsOutputSelectors` covers formatting in
  `make check`; the installed candidate's exact output and reload still need their
  case evidence.
- **TC-NFR-001:** preflight `--deb` fails on lintian `E:`/`I:` tags and copyright
  tags (`no-copyright-file`, `*-dep5-copyright`, `copyright-`), while other warnings
  are non-gating but must be recorded; it suppresses `no-changelog` and
  `statically-linked-binary`. CI Packaging instead uses `--fail-on error`, so `E:` tags
  are gating there and `I:`/`W:` tags are printed. Preflight's copyright check
  looks for DEP-5 `Format:`, `Files: *` and `License: MIT`; it does not replace reading
  the installed holder/years, source URL and full MIT text, or the
  `THIRD_PARTY_LICENSES` notices. CI Build's `make third-party-licenses` and the
  packaging tests are separate exact-SHA evidence. The Discover observations remain
  optional and manual.

## Running a case

Run the cases in the passes of the [release runbook](journeys.md), which batches them so
you switch fixtures and users as few times as possible.

1. **Apply the fixture** named on its `Config:` line, unless it is `none` or already in place:

   ```bash
   docs/testing/apply-fixture.sh two-apps               # silent by default (#226)
   docs/testing/apply-fixture.sh two-apps --tone both   # start tone A and tone B
   docs/testing/apply-fixture.sh --tone a               # switch tones without resetting state
   docs/testing/apply-fixture.sh --tone off             # stop tones without touching the fixture
   ```

   The first time, it moves your `config.toml` and `state.json` aside; every fixture then
   starts with an empty saved state, a virtual microphone (`apptrol-test-mic`), and no
   sound unless `--tone` asks for one. Pass 0 collects the automated evidence
   before you touch the controller. Around individual steps use `release-helper.sh mark` and
   `release-helper.sh check …` (the case's `**Auto-check**` block names the exact flags).
   The `--expect-…` flags compare the values and fail the step if they differ.
   For example, `--expect-stream-volume 'apptrol-test-a=75%±2'` accepts 73–77 %
   on all channels of the named test stream when they agree.
   `--expect-sink-mute apptrol-test-mic-sink=yes` checks the muted test output,
   and `--expect-status` compares the full Status text. Supply one
   `--expect-order` per expected journal record, in the order they must appear.
   Record only results from test fixtures and replace any identifying details
   in the output with placeholders before saving the run record.
2. **Do the case's `**Do**` steps**, then read its `**See & Hear**` expectations and its
   `**Auto-check**` output: one action per step, then what follows.
3. **Write the result** in the run record: `Pass`, `Fail` or `Blocked`
   ([what each means](#what-passed-means)), with a note for anything but a plain pass.
4. **A failure** gets an issue: what you did, what you expected, what happened, and the
   log lines (`journalctl --user -u apptrol --since "10 min ago"`), with placeholders
   for anything from your system.

Within an area file, the cases that could leave audio muted or too loud come first. Short
on time, run the first case of every area before the rest.

## The exploratory charter

Each release also gets one **exploratory session**: 30 minutes without a script, looking
for what no case describes. It is part of every scope, MINOR or PATCH, and a session of
its own after the cases: time spent off-script while running the cases does not count.
Write the charter in the run record before you start:

```text
Explore   <the area or feature>
with      <the setup, the fixture, the tools>
to find   <the kind of problem>
```

Pick the area that changed most in the release. For example, for 0.2.2:

```text
Explore   starting Apptrol while the controller and the session are not ready yet
with      two user accounts, Switch user, plugging the controller in during a login
to find   false errors in the log, or a controller nobody can use
```

Note what you tried and what you found in the run record. A problem becomes an issue; an
idea for a missing case becomes a case in the same pull request as the run record.

## Finishing

1. Put your own setup back:

   ```bash
   docs/testing/apply-fixture.sh --restore
   ```

   It attempts to stop the test tones, removes the virtual microphone, and puts your
   `config.toml` and `state.json` back. A tone that exits on its own does not interrupt
   the restore. The script removes regular test log files and reports unexpected
   entries such as directories or symlinks on stderr, leaving those entries in place.
2. Write the **summary** in the run record: how many cases passed, failed, were blocked,
   and every failed or blocked case with its issue or reason.
3. Get the **owner's decision** and write it at the end of the record
   ([what passed means](#what-passed-means)).
4. **Check the run record for private data** before committing: no device names or IDs,
   process numbers, user names, home paths or media titles. Measured values keep their
   form (`<pid>`, `<device>`, `/home/you`).
5. Commit it in a pull request (`docs: release test run vX.Y.Z-rcN`). When the run has
   passed, the release is made as in [Releasing](../releasing.md), from the code of this
   candidate.

## What passed means

Each case gets one of three results:

```text
Pass      every step did what follows its →
Fail      a step did something else; the failure gets an issue
Blocked   the case could not be run; the note says why (e.g. no second user account)
```

A run has **passed**, and its candidate may be released, only when one of these holds:

- every case passed; or
- every case that did not pass has the owner's written decision: a **waiver** for a
  blocked case (why it is safe to release without it), or an **acceptance** for a failed
  case (its issue, and the version that will fix it).

An agent never decides alone that a blocked or failed case is fine. It drafts the
decision lines; the owner confirms them. The record ends with the decision, one line per
case that did not pass:

```text
Decision: release v0.3.0 — owner, 2026-11-02
  TC-MEDIA-001   Blocked   waived: needs Switch user; login-screen code unchanged since v0.2.2
  TC-QA-006      Blocked   waived: needs files of another user ID; make test-clean unchanged
  TC-OUT-007     Fail      accepted: LED only, cosmetic; fix in 0.3.1 (#210)
```

When every case passed, the decision is the first line alone. **Without the decision
line, the run has not passed**, even when every case did. When the owner does not
release, the decision says so, and the fix gets a new candidate with its own record:

```text
Decision: no release; fix #210, then v0.3.0-rc2 — owner, 2026-11-02
```

## With Claude Code

In a Claude Code session in this repository, type:

```text
/test-run v0.2.2-rc1
```

Claude creates the run record from the template, applies each case's fixture and shows
you the whole file, gives every change a case makes to it as lines to paste, tells you
what to do, waits for your result, reads Apptrol's log, records the result and drafts an
issue for a failure (it asks before creating it). At the end it writes the summary and
drafts the decision lines for you to confirm. The
command is [`.claude/commands/test-run.md`](https://github.com/Dzobash/apptrol/blob/main/.claude/commands/test-run.md).
