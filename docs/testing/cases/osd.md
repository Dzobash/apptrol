# On-screen display tests

What Apptrol shows on screen, as desktop notifications
([OSD-01 to OSD-31](../../requirements.md), [ADR 0052](../../adr/0052-on-screen-display.md)).
Go tests cover the texts and the order of messages; these cases check what real desktops
make of them.

### TC-OSD-001 — Each press and move shows one notification that the next one replaces

Covers: OSD-01, OSD-05, OSD-07, OSD-08, OSD-12, OSD-13, OSD-14, OSD-15, OSD-27 · Phase 1.7
Config: full-layout
Type: Manual + Automated
Scope: release

Test: `TestOSD12_TextOfEachOutcome`, `TestOSD07_TextOfEachLauncherOutcome` and
`TestOSD05_EnabledAtStartAndOnAValidReload` in `internal/service/display_test.go`.

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout --tone both`, then run
  `docs/testing/release-helper.sh mark`
- [ ] Move slider 1 slowly from the bottom to the middle, then quickly up and down
- [ ] Move slider 1 to the bottom
- [ ] Press M1, then M1 again
- [ ] Press S1, then S1 again
- [ ] Hold M8 for two seconds, then let go
- [ ] Move slider 1 to about three quarters and wait for its notification. It must be well
  above 25 %, the level to which M8 turns apps down in this fixture
- [ ] Hold M8, move slider 1 a little without going below the middle, then let go of M8
- [ ] Press Record
- [ ] Press R1 (it is switched off in this fixture)
- [ ] Add `[osd]` with `enabled = false` to the configuration and save
- [ ] Run `docs/testing/release-helper.sh check --expect-log 'configuration reloaded'` until
  it finds the message, then move slider 1

**See & Hear**
- [ ] Slider: `Test tone A: <n> %`; one notification changes its number, and no pile of
  notifications builds up. The last number is where the slider stopped
- [ ] Bottom: `Test tone A: 0 %`, not "muted"
- [ ] M1: `Test tone A: muted`, then `Test tone A: unmuted`
- [ ] S1: `Solo: Test tone A`, then `Solo off`
- [ ] M8: `Test microphone: live`, then `Test microphone: muting…`
- [ ] Slider 1 while M8 is held: `Test tone A: 25 %`, not the slider's position
- [ ] Record: `Started: notify-send`, beside the notification that the command sends itself
- [ ] R1: nothing
- [ ] After `enabled = false`: nothing more is shown, and the sound still follows the slider
- [ ] Note for each desktop whether a bar is drawn, and how long the notification stays

**Auto-check**
- [ ] `docs/testing/release-helper.sh check` → no error is logged

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-OSD-002 — A locked screen shows no name

Covers: OSD-09, OSD-11, OSD-17 · Phase 1.7
Config: full-layout
Type: Manual + Automated
Scope: release

Test: `TestOSD09_TheDisplayKnowsTheScreenBeforeTheLogAndTheQueue` in
`internal/session/display_test.go`; the `TestOSD17_…` tests in `internal/desktop`.

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout --tone both`
- [ ] Look up whether the desktop shows notifications on the lock screen, and write the
  setting that you find here: `__________`. Then turn it on, if the desktop can
- [ ] Move slider 1 and lock the screen at once
- [ ] While the screen is locked, move slider 1, press M1 twice, and press Record
- [ ] Unlock the screen
- [ ] Set the lock-screen setting back to the value that you wrote down. Do this also if you
  stop the case early

**See & Hear**
- [ ] On locking: the notification with `Test tone A` goes away
- [ ] While locked: `Volume: <n> %`, `Muted`, `Unmuted` and `Launcher blocked`, or nothing
  if the desktop hides notifications there; never `Test tone A`
- [ ] After unlocking: no notification from before or during the lock is shown again by
  Apptrol. A desktop that keeps a history shows no name from the locked time in it

**Auto-check** none: only the desktop knows what the lock screen showed.

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-OSD-003 — The audio warning stays until the audio server is back, also with enabled = false

Covers: OSD-05, OSD-20, OSD-21, OSD-22, OSD-23, OSD-25, OSD-28 · Phase 1.7
Config: two-apps
Type: Manual + Automated
Scope: release

Test: `TestOSD22_TheOutageWarningIsDueAfterTwoSeconds` and
`TestOSD28_QuitComesOnceAndBeforeTheBusEnds` in `internal/service/display_test.go`.

This case restarts the audio server, which drops every module that was loaded while it ran
(for example a loopback or a combined output). Apptrol cannot bring those back, so check
first.

**Before you start**
- [ ] Run this check, which changes nothing:
  ```bash
  pactl list short modules | grep -v libpipewire-module-
  ```
  `module-always-sink`, `module-device-manager` and `module-gsettings` come from PipeWire's
  own configuration and return by themselves. Lines with `apptrol-test-mic` belong to a
  fixture that is applied already. If any other line is shown, stop here and write `NOT RUN` with the reason "other audio modules are loaded"

**If you are interrupted,** bring everything back in this order. Each step is safe to
repeat:

1. `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
2. Wait until `pactl info` answers
3. If `pactl list short modules` shows no `apptrol-test-mic`, empty the list of the modules
   that are gone, so that nothing else is unloaded by their old numbers:
   `: >"$XDG_RUNTIME_DIR/apptrol-test/modules"`
4. `docs/testing/apply-fixture.sh --restore`, which also brings your configuration back

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps`, then run
  `docs/testing/release-helper.sh mark`
- [ ] Add `[osd]` with `enabled = false` to the configuration and save
- [ ] Run `docs/testing/release-helper.sh check --expect-log 'configuration reloaded'` until
  it finds the message, then move a fader
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service` and wait
  ten seconds
- [ ] Run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
- [ ] Wait until the warning is gone and `pactl info` answers. Stopping `pipewire-pulse`
  also discarded the virtual microphone; recreate it in place without restarting Apptrol,
  so that `apply-fixture.sh --restore` stays clean:
  ```bash
  {
    pactl load-module module-null-sink sink_name=apptrol-test-mic-sink
    pactl load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic
  } >"$XDG_RUNTIME_DIR/apptrol-test/modules"
  ```
- [ ] Stop the two units again, wait until the warning is there, and close it by hand
- [ ] While the units are still stopped, restart the notification service, for example
  `systemctl --user restart plasma-plasmashell.service` on KDE or
  `systemctl --user restart mako.service` with mako, and wait 40 seconds. On GNOME the
  service is the desktop itself: write `NOT RUN` for this step
- [ ] Start the two units, wait ten seconds and until `pactl info` answers, and recreate
  the virtual microphone with the same commands
- [ ] Stop the two units a third time, wait until the warning is there, and run
  `systemctl --user stop apptrol`
- [ ] Start the two units, wait until `pactl info` answers, recreate the virtual microphone
  with the same commands, and run `systemctl --user start apptrol`

**See & Hear**
- [ ] After `enabled = false`: moving a fader shows no ordinary message
- [ ] About two seconds after the stop: `Audio server not reachable`, and it stays
- [ ] After the start: the warning goes away by itself within a few seconds
- [ ] Second outage: a new warning. After it was closed by hand it does not come back, also
  not after the restart of the notification service
- [ ] Third outage: a new warning again; it goes away when Apptrol stops

**Auto-check** none: the log says what was sent, not what is on screen.

**Result:** Pass / Fail / Blocked
**Notes:**
