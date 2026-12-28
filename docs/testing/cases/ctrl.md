# Volume control test cases

Sliders and knobs set their target's volume, and the controller keeps priority over the
desktop mixer ([CTRL-01 to CTRL-03](../../requirements.md#41-controls-and-volume),
[PRIO-01, PRIO-03](../../requirements.md#42-controller-priority)). The controller-priority
rules that used to be listed as a separate PRIO area are covered here, in
[TC-CTRL-001](#tc-ctrl-001--sliders-and-knobs-set-volume-keep-priority-over-the-desktop-mixer-and-ignore-unassigned-controls).

### TC-CTRL-001 — Sliders and knobs set volume, keep priority over the desktop mixer, and ignore unassigned controls

Covers: CTRL-01, CTRL-02, PRIO-01, PRIO-03 · Phase 1
Config: two-apps, full-layout
Type: Manual
Scope: release
Was: H-03, H-04, H-05, H-06, H-07

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone a` (tone A on slider 1 plays;
  tone B on slider 2 is silent)
- [ ] Move slider 1 slowly from the bottom to the top and back
- [ ] For the knob: apply `docs/testing/apply-fixture.sh full-layout --tone both` and turn
  knob 2 (tone B) from left to right and back
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone a` again; move an unassigned slider (e.g. slider 3)
- [ ] Change tone A's volume in the desktop's volume settings, then touch slider 1
- [ ] Set slider 1 to about 30 %, stop tone A (`docs/testing/apply-fixture.sh --tone off`),
  then start it again (`--tone a`)

**See & Hear**
- [ ] Slider 1: tone A gets louder and quieter smoothly from 0 % to 100 %, with no jumps;
  the desktop's volume settings show the same percentage for `apptrol-test-a`
- [ ] Knob 2: tone B's volume follows the knob
- [ ] Slider 3: nothing changes
- [ ] After the desktop change and the slider touch: the volume jumps back to the slider's
  position (the controller has priority, PRIO-01)
- [ ] When tone A starts again with slider 1 at about 30 %: it starts at about 30 %
  (PRIO-03)

**Auto-check**
- [ ] `release-helper.sh mark`, move slider 1, then
  `release-helper.sh check --expect-log 'volume changed' --stream apptrol-test-a` →
  the stream's `Volume:` line shows the slider's percentage, and no `ERROR` is in the window

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-CTRL-002 — `max_volume = 150` amplifies smoothly above 100 %

Covers: CTRL-03, CFG-06 · Phase 1
Config: two-apps
Type: Manual
Scope: release
Was: H-20

**Hearing safety:** keep the system volume around 20 % and do not wear headphones; this
case is the one that can get loud. Put slider 1 at the bottom before saving the change.

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone a`
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] In the fixture's configuration, set `max_volume = 150` under `[apps.tone-a]` and save
  (the file reloads without a restart)
- [ ] Move slider 1 from the bottom to the top. Run the top check below before
  moving it to the middle and running the middle check.

**See & Hear**
- [ ] The tone follows the slider smoothly, with no jumps

**Auto-check**
- [ ] At the top, run
  `docs/testing/release-helper.sh check --expect-log 'configuration reloaded' --expect-stream-volume apptrol-test-a=150%` →
  the helper checks the reload and the 150 % cap (CTRL-03)
- [ ] At the middle, run
  `docs/testing/release-helper.sh check --expect-stream-volume 'apptrol-test-a=75%±2'` →
  the helper checks for 75 % within two percentage points

**Result:** Pass / Fail / Blocked
**Notes:** Misplacing `max_volume` under a layout is covered by
[TC-CFG-001](cfg.md#tc-cfg-001--app-settings-under-a-layout-name-the-right-table).

### TC-CTRL-003 — A stream's guard follows its current assignment

Covers: CTRL-06, PRIO-03, PRIO-04, MUTE-07, CFG-06, SVC-04 · Phase 1
Type: Automated

The mixer tests in `internal/mixer/stream_release_test.go` exercise a reload and
a property change during solo and held talk-over, a move to an unknown control
position, an unchanged assignment, a property change observed on resync, and a
queued resync overtaken by a release. The service reload test verifies that the
release reaches the audio adapter. `TestCTRL06_ReleaseStreamGuard` and
`TestCTRL06_ReleaseStreamDuringStallAndResync` in
`internal/audio/pulse/stream_release_test.go` feed the adapter changes within
the original guard window and across slow-request resyncs, checking that old
guards and missed writes never return after release, late echoes are filtered,
timed-out unmute releases schedule a resync, and a surviving assignment keeps
its remaining window with the latest slider move winning.
