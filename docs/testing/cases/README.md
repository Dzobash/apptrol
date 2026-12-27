# Test cases

The manual test cases, one file per area, and the format every case follows. Why some
things are tested by hand is in [Testing strategy](../strategy.md); the passes a release
runs them in are in the [release runbook](../journeys.md), and how to run a release is in
[Running the release tests](../how-to-run-release-tests.md).

## The format

Every case has the same parts, in this order:

```markdown
### TC-SOLO-099 — Stopping Apptrol during solo leaves no app muted

Covers: SVC-07, STATE-04 · Phase 1
Config: two-apps
Type: Manual
Was: H-17

**Setup**
- [ ] Both test tones play (`apply-fixture.sh two-apps --tone both`); slider 1 and slider 2 in the middle

**Steps**
- [ ] Press S1 → S1 lights up; only tone A is heard
- [ ] Run `systemctl --user stop apptrol` → all LEDs go out; both tones are heard
- [ ] Run `systemctl --user start apptrol` → S1 lights up again; only tone A is heard

**Result:** Pass / Fail / Blocked
**Notes:**
```

| Part | Rule |
|---|---|
| Id and title | `TC-<AREA>-<NNN>`: the area as below, a three-digit number that is never reused. The title says what must hold, not what is done. |
| `Covers:` | The requirement IDs the case checks, then the phase: `SVC-07, STATE-04 · Phase 1`. A search for a requirement ID then finds the requirement, its Go test and its case. |
| `Config:` | The [fixture](../fixtures/) the case runs with, applied with `apply-fixture.sh <name>`. Every runtime case names one, so it starts from the same setup on every run. Package-only cases use `none (package check)` because they do not run the service; automated cases whose Go tests build their own configuration use `none (Go test)`. |
| `Type:` | `Manual`, `Automated` (a risk covered by a Go test, with no steps and a `Test:` line naming the tests), or `Manual + Automated` (automated Go tests for the logic/static parts plus manual steps for what needs hardware, ears or a GUI). |
| `Was:` | The step of the old hardware checklist it replaces, if any (H-00 to H-54). Optional. |
| `Scope:` | Optional. `release` (the default when omitted): checks the shipped binary or packages (all run on MINOR; smoke set plus changed requirements on PATCH). `dev-tooling`: checks contributor/CI/agent tooling and runs only when its listed trigger paths changed since the last release — `test/container/`, `Makefile` container targets, `.github/workflows/`, `.github/scripts/systemd-summary.sh`, or an agent permission config (`.claude/settings.json`, `.codex/rules/`, `.vibe/config.toml`, `opencode.jsonc`) ([ADR 0032](../../adr/0032-patch-releases-test-what-changed.md)). |
| Setup | What must be true before the first step, as checkboxes. The fixture is not repeated here. |
| Steps | Checkboxes. **One action per step**, then `→`, then what is seen, heard or in the log. A step with two actions becomes two steps. |
| Result | `Pass`, `Fail` or `Blocked` (could not be run, e.g. no second user account), and a `Notes:` line. In this file the result stays empty: results go into the [run record](../runs/template.md). |

What makes a good expected result:

- **Observable:** an LED, a sound, a number in the desktop's volume settings, a log line.
  "Works" is not a result.
- **Log lines** are quoted with their fixed message and the attribute that matters:
  `` `controller connected` ``, `` `apptrol.seat.front=other_user` ``.
- **No values from your own system:** no device names, IDs or process numbers. Use the
  fixture's names (`apptrol-test-a`, `apptrol-test-mic`) or placeholders (`<device>`).

## The guided format for new manual cases

New manual cases are written in plain English with three short blocks, instead of
interleaving raw shell and journal commands into the human steps:

```markdown
### TC-SOLO-099 — Stopping Apptrol during solo leaves no app muted

Covers: SVC-07, STATE-04 · Phase 1
Config: two-apps
Type: Manual
Scope: release
Was: H-17

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone both`, press S1, then stop and start `apptrol`

**See & Hear**
- [ ] On S1: S1 lights up and only tone A is heard
- [ ] On stop: all LEDs go out and both tones are heard
- [ ] On start: S1 lights up again and only tone A is heard

**Auto-check**
- [ ] `journalctl --user -u apptrol --since <start> | grep -E 'solo|state restored'` →
  records for S1 solo and restored solo, with no `ERROR`
```

`**Auto-check**` names the read-only check for the machine-checkable part of the result —
a `release-helper.sh mark` / `check` window, or a `journalctl` / `pactl` read — or says
`none` and why. `Covers:`, `Config:`, `Type:`, `Scope:` and `Was:` stay as in the table
above. Cases still in the old `Setup`/`Steps` form stay valid until they are migrated.

## Planned slots

Upcoming 0.4.0 features — the on-screen display (#31), problem LEDs (#100) and the
service menu (#108) — get reserved **Planned** slots in the [release runbook](../journeys.md)
and area files instead of unwritten `TC-` ids, so no unwritten case can be mistaken for a
passing one. A slot becomes a real case, with its id, when its feature lands.

## Areas

One file per area, named after the requirement group; within a file, the cases that could
leave audio muted or too loud come first.

| Area | File | Checks |
|---|---|---|
| HW | [hw.md](hw.md) | The controller: found, plugged in and out, permissions, `apptrol test` |
| CTRL | [ctrl.md](ctrl.md) | Sliders and knobs set the volume; `max_volume`. The old PRIO area (the controller's priority, new streams taking the control's position) is covered by [TC-CTRL-001](ctrl.md#tc-ctrl-001--sliders-and-knobs-set-volume-keep-priority-over-the-desktop-mixer-and-ignore-unassigned-controls), so `prio.md` no longer exists |
| MUTE | [mute.md](mute.md) | M, and mutes made outside Apptrol |
| SOLO | [solo.md](solo.md) | S on silent apps, including saved solos *(Phase 1.7)* |
| LED | [led.md](led.md) | What the LEDs show, including after waking from sleep |
| STATE | [state.md](state.md) | What is kept across restarts: reload, invalid files, saved mute/solo, PipeWire restart, the log format |
| CFG | [cfg.md](cfg.md) | The configuration: reload, invalid files, `apptrol check` |
| LOG | [log.md](log.md) | Log outputs, levels and records; so far the log file's recovery after it was deleted, a failed rotation or a reload *(Phase 1.7)* |
| SVC | [svc.md](svc.md) | The service: start, stop, crash, several users; the Status line *(Phase 1.6)* |
| MEDIA | [media.md](media.md) | R on app columns and on outputs with `player`, and the media keys *(Phase 1.5)* |
| LAUNCH | [launch.md](launch.md) | Launcher buttons and the lock screen *(Phase 1.5)* |
| INPUT | [input.md](input.md) | Default microphone switching, held buttons, talk-over and ownership *(Phase 1.6 follow-up)* |
| NFR | [nfr.md](nfr.md) | Package descriptions, copyright and license texts |
| QA | [qa.md](qa.md) | Agent permissions, container restrictions, audit records and real systemd checks |
| OUT | [out.md](out.md) | Output devices: listing, volume, the default output, M, S and R on output columns *(Phase 1.6)* |
| TRAY | [tray.md](tray.md) | The status tray icon on KDE Plasma and on GNOME with the AppIndicator extension *(Phase 1.7, planned for 0.4.0)* |

Every row of the old hardware checklist (`H-00` to `H-54` in `docs/testing.md`) is now a
case in one of these files — find it by its `Was: H-…` line. A release runs the cases in
the passes of the [release runbook](../journeys.md).
