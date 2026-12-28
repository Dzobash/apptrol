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
- [ ] With the controller plugged in, stop the service first (`systemctl --user stop apptrol` — only one program can open the controller at a time) and run `apptrol test` in a terminal
- [ ] Move every slider from bottom to top and back; turn every knob from left to right and back
- [ ] Press every button twice, then press Ctrl+C and restart Apptrol (`systemctl --user start apptrol`)

**See & Hear**
- [ ] Each control is shown with its right name and a value from 0 to 127
- [ ] Each button's LED toggles on with the first press and off with the second press (External LED mode; the Track and Marker buttons have no LED). If an LED lights only while held, the controller is in Internal LED mode (HW-02)

**Auto-check**
- [ ] `none` — `apptrol test` runs interactively in the terminal while `apptrol.service` is stopped; its output and the physical LEDs are the check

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
- [ ] Run `docs/testing/release-helper.sh mark`, then unplug and reconnect the controller. Run this check
  for the two controller records in order and the absence of a permission error:

  ```bash
  docs/testing/release-helper.sh check \
    --expect-order '^[^"]*apptrol(\[[0-9]+\])?: (INFO controller disconnected( [a-z.]+=|$)|(time=[^ ]+ )?level=info msg="controller disconnected"( |$))' \
    --expect-order '^[^"]*apptrol(\[[0-9]+\])?: (INFO controller connected( [a-z.]+=|$)|(time=[^ ]+ )?level=info msg="controller connected"( |$))' \
    --forbid-log 'no permission to open the controller'
  ```

  The debug record `controller not accessible yet` may appear while access is granted (HW-08).

**Result:** Pass / Fail / Blocked
**Notes:**
