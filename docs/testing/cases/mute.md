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
  virtual microphone is on slider 8) and mute it from the desktop's sound settings (or
  `pactl set-source-mute apptrol-test-mic 1`), then unmute it there

**See & Hear**
- [ ] First M1: tone A is silent and M1 lights up; second M1: tone A is back and M1 goes dark
- [ ] The outside unmute turns M1 off, the outside mute turns it on again, following the
  applet
- [ ] The outside mic mute turns M8 off (the input is not live); the outside unmute turns
  M8 on again

**Auto-check**
- [ ] `release-helper.sh mark`, do the outside mutes, then
  `release-helper.sh check --expect-log '(muted|unmuted) outside Apptrol' --stream apptrol-test-a --source apptrol-test-mic` →
  each outside change is logged once per target and reported by `check`; the change
  survives a `systemctl --user restart apptrol` (saved mute, STATE-03)

**Result:** Pass / Fail / Blocked
**Notes:**
