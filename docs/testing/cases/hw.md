# Controller test cases

The Korg nanoKONTROL2 itself: found, plugged in and out, permissions, and what
`apptrol test` shows ([HW-01 to HW-08](../../requirements.md#3-hardware-assumptions)). The controller
is in CC mode, buttons *Momentary*, LED mode *External* (see the
[install guide](../../install.md)); LED mode *Internal* still lets every control work, but
the LEDs then only light while a button is held (HW-02).

### TC-HW-001 — Every control and LED answers in `apptrol test`

Covers: HW-01, HW-02, HW-07 · Phase 1
Config: minimal
Type: Manual
Scope: release
Was: H-00

**Do**
- [ ] With Apptrol running and the controller plugged in, run `apptrol test` in a terminal
- [ ] Move every slider from bottom to top and back; turn every knob from left to right and back
- [ ] Press every button twice

**See & Hear**
- [ ] Each control is shown with its right name and a value from 0 to 127
- [ ] Each button's LED turns on while the button is pressed, then off when released
  (the Track and Marker buttons have no LED)

**Auto-check**
- [ ] `release-helper.sh check --expect-log 'controller connected' --forbid-log 'no permission to open the controller'` →
  the connect is in the journal, and no permission error

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-HW-002 — The controller connects on plug-in and restores its LEDs after a replug

Covers: SVC-03, LED-07, HW-08 · Phase 1
Config: minimal
Type: Manual
Scope: release
Was: H-01, H-02

**Do**
- [ ] Unplug the controller, then run `systemctl --user restart apptrol` and wait a few seconds
- [ ] Plug the controller in
- [ ] Mute the app on slider 1 (press M1), then unplug the controller and plug it back in
  while Apptrol runs

**See & Hear**
- [ ] Before plugging in: the log says Apptrol is waiting for the controller; the LEDs stay off
- [ ] After plugging in: the log says the controller is connected and the LEDs are set
- [ ] After the replug: within 2 seconds the LEDs show the same state as before — M1 lit for
  the muted app

**Auto-check**
- [ ] `release-helper.sh mark`, then do the unplug/replug, then
  `release-helper.sh check --expect-log 'controller disconnected' --expect-log 'controller connected' --forbid-log 'no permission to open the controller'` →
  disconnect and reconnect are logged in order, with no permission error (at debug,
  `controller not accessible yet` may appear while access is granted, HW-08)

**Result:** Pass / Fail / Blocked
**Notes:**
