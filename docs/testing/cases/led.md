# LED test cases

What the controller's LEDs show ([LED-01 to LED-11](../../requirements.md#45-led-feedback)). The
per-column rules (LED-01, LED-02, LED-04, LED-06) are checked inside the area cases that
change the state; this file covers the LEDs as a whole after the computer wakes up.

### TC-LED-001 — Waking from suspend or hibernate resends every LED within 5 seconds

Covers: LED-09 · Phase 1.5
Config: full-layout
Type: Manual
Scope: release
Was: H-44

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout` (silent; the microphone is on
  slider 8 with `m8 = hold_to_talk`, so S8 and R8 are lit and M8 is dark)
- [ ] Press M1, so M1, S8 and R8 are lit
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Run `systemctl suspend`, wait a minute, wake the computer, and look at the controller
  before touching it (the lock screen is still up). Repeat with `systemctl hibernate` if
  hibernation is set up

**See & Hear**
- [ ] Within about 5 seconds of waking up, M1, S8 and R8 are lit again without pressing
  anything

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'system resumed; sending LEDs again' --expect-log 'LEDs sent again after waking up' --forbid-log 'controller disconnected'` →
  the resume is logged with `apptrol.component=session` and the re-sent LEDs with
  `apptrol.session.resend` 1, 2 and 3 (debug), and no disconnect is in the window

**Result:** Pass / Fail / Blocked
**Notes:**
