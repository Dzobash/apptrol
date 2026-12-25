---
description: Walk through the manual release test run for a version, pass by pass
argument-hint: vX.Y.Z-rcN, the candidate's tag (e.g. v0.2.2-rc1)
---

We are doing the manual test run for $ARGUMENTS. Follow
docs/testing/how-to-run-release-tests.md and the passes of
docs/testing/journeys.md. Create docs/testing/runs/$ARGUMENTS.md from
docs/testing/runs/template.md and walk me through the runbook pass by pass: run the
pre-flight, then for each case apply its fixture, tell me what to do, and wait for my
result before continuing. Record each result and note failures as GitHub issues (draft
the text, don't create them without asking). At the end, write the summary and list any
failed or blocked cases.

Rules for this run (ADR 0031):

- **Commands.** During this run only, you may also run
  `docs/testing/release-helper.sh preflight`, `docs/testing/release-helper.sh mark` /
  `check`, `docs/testing/apply-fixture.sh <fixture> [--tone a|b|both|off]` (and
  `--restore` at the end), and read Apptrol's journal (`journalctl --user -u apptrol …`,
  or `journalctl _SYSTEMD_USER_UNIT=apptrol.service …` for several users). Say in one
  sentence before each what you are doing and why; afterwards, what it showed. Everything
  else stays as AGENTS.md says.
- **Pass 0 first, zero hardware.** Run `docs/testing/release-helper.sh preflight
  [--deb <candidate.deb>]` and quote its `SUMMARY:` line in the run record's *Pre-flight*
  row; then run `make test-systemd`, `make snapshot` followed by `make test-install`, and
  — after requesting the live-setup lock per AGENTS.md §5/§9 — `make test-launcher`
  (releasing the live-setup lock afterwards), recording their results (TC-SVC-002,
  TC-CFG-008, TC-NFR-001 non-GUI, TC-QA-003, TC-QA-004).
- **Then walk docs/testing/journeys.md pass by pass** (Pass 1 to Pass 4), so fixtures,
  tones and users switch as few times as possible; the combined Switch-User pass in
  Pass 4 covers TC-SVC-004, TC-MEDIA-001 and TC-SVC-001's Switch-User step together.
- **One case at a time.** Apply the case's fixture with
  `docs/testing/apply-fixture.sh <fixture> [--tone …]` unless it is `none` or already in
  place; around a step whose log the case quotes, run `release-helper.sh mark` before and
  `release-helper.sh check …` after with the flags the case's `**Auto-check**` names. Give
  the setup and the `**Do**` steps as the case writes them, then stop and wait for my
  result. After it, read the log since the case started and say whether it matches the
  expected lines. Write the result into the run record before the next case.
- **Show the configuration.** Whenever a fixture is applied, show me the whole file now
  in place, so I see what Apptrol loaded. When a case changes it, give me the exact
  lines before and after, ready to paste; where saving the file is what the case tests
  (a reload), I make the edit myself.
- **Scope first** (ADR 0032). Before the first case, say whether $ARGUMENTS is a MINOR
  or a PATCH release. For a PATCH, work out the scope as "Choosing what to run" in the
  how-to says; show me the list and write it into the record's *Scope* row. Run only
  those, unless I add cases; `Scope: dev-tooling` cases (TC-QA-005, 006, 007, 009) run
  only when their trigger files changed since the last release. The scope always includes
  the exploratory session: its own 30 minutes after the cases, with the charter written
  before it starts, not time gathered while running the cases.
- **Order.** The passes of docs/testing/journeys.md; within an area file, the cases that
  could leave audio muted or too loud come first. Ask before skipping a case.
- **Privacy.** The run record is committed and public: no device names or IDs, process
  numbers, user names, home paths or media titles from my system. Use placeholders
  (`<pid>`, `<device>`, `/home/you`); measured values keep their form, not their value.
  Check the file for them before suggesting a commit.
- **At the end,** in this order: help me write the exploratory charter into the record;
  then I explore for 30 minutes and you read the log with me; write the notes; run
  `apply-fixture.sh --restore`; write the summary and list the failed and blocked cases
  with their draft issues; draft the decision lines and wait for me to confirm them, as
  "What passed means" in the how-to says. Ask before committing, pushing or creating
  issues.
