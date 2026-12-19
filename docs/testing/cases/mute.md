# Mute test cases

M on an app column toggles its user mute, and Apptrol follows mutes made outside it
([MUTE-01](../../requirements.md#43-mute-m), MUTE-07).

### TC-MUTE-001 — M mutes and unmutes an app, and Apptrol follows outside mutes

Covers: MUTE-01, MUTE-07, LED-02 · Phase 1
Config: two-apps, full-layout
Type: Manual
Scope: release
Was: H-08, H-22

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone a` (tone A on slider 1)
- [ ] Press M1, then press M1 again
- [ ] With tone A playing, unmute or mute it in the desktop's volume applet, then the
  other way round
- [ ] For the microphone: apply `docs/testing/apply-fixture.sh full-layout --tone a` (the
  virtual microphone is on slider 8), set `m8 = { mode = "mute" }` under
  `[layouts.default.buttons]` and save (`full-layout.toml` defaults `m8` to
  `hold_to_talk`, which undoes outside unmutes instead of following them), then mute the
  mic from the desktop's sound settings (or `pactl set-source-mute apptrol-test-mic 1`)
  and unmute it there

**See & Hear**
- [ ] First M1: tone A is silent and M1 lights up; second M1: tone A is back and M1 goes dark
- [ ] The outside unmute turns M1 off, the outside mute turns it on again, following the
  applet
- [ ] In `mute` mode, M8 starts lit (mic live); the outside mic mute turns M8 off, and the
  outside unmute turns M8 on again

**Auto-check**
- [ ] `docs/testing/release-helper.sh mark`, do the outside mute and unmute, then
  `docs/testing/release-helper.sh check --expect-log '^[^"]*apptrol(\[[0-9]+\])?: (DEBUG|INFO|WARN|ERROR) muted outside Apptrol( [a-z.]+=|$)|(^| )msg="muted outside Apptrol"( |$)' --expect-log '^[^"]*apptrol(\[[0-9]+\])?: (DEBUG|INFO|WARN|ERROR) unmuted outside Apptrol( [a-z.]+=|$)|(^| )msg="unmuted outside Apptrol"( |$)' --stream apptrol-test-a --source apptrol-test-mic` →
  both expected records are present in the window, each matched on the full log message —
  the record at the start of the journal line (text format) or the message field (logfmt) —
  so an `unmuted` record cannot satisfy the mute expectation (#342); `check` reports only
  their presence, not a count per target; the change survives a
  `systemctl --user restart apptrol` (saved mute, STATE-03)

**Result:** Pass / Fail / Blocked
**Notes:**
