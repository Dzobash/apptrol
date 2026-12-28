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

### TC-OSD-004 — A rejected reload, an invalid configuration and an unplugged controller share one notification that closes when the problem ends

Covers: OSD-05, OSD-17, OSD-20, OSD-26, OSD-27, OSD-28 · Phase 1.7
Config: two-apps, broken
Type: Manual + Automated
Scope: release

Test: `TestOSD20_OneNotificationForTheOtherProblems`, `TestOSD25_AClosedProblemStaysAway`,
`TestOSD26_AProblemWaitsAfterAnError`, `TestOSD27_EachRejectedReloadIsShown` and
`TestOSD17_OSD05_ProblemsAreShownLockedAndSwitchedOff` in
`internal/desktop/osd_problem_test.go`, `TestOSD28_Quit` in `internal/desktop/osd_test.go`,
and `TestOSD20_SharedProblemsAreTheTraysRows`,
`TestOSD20_OSD27_StartWithoutAValidConfiguration` and
`TestOSD27_EachRejectedReloadReachesTheDisplay` in `internal/service/tray_display_test.go`.

One notification of normal urgency that the desktop lets disappear by itself, shared by
the three problems whose texts the tray's tooltip also uses, most important first:
`No valid configuration`, `Controller not connected`,
`Configuration reload rejected; previous configuration active`. It shows the most important
current problem that has not been closed by hand and has not expired; when that problem
ends, it closes or shows the next such problem in its place. `[osd] enabled = false` does
not switch it off, and neither does a locked screen, because it names no app, device or
file. The audio-server and LED write-fault warnings are separate notifications
(TC-OSD-003 covers the audio one).

Work promptly: the desktop may let the notification disappear by itself at any time, and an
expired notification counts like one closed by hand. Judge "it closes" only while the
notification is still visible; if it has already gone, repeat the step's pair (an invalid
save then a valid save, or an unplug then a replug) to see the close. An unplugged
controller counts as missing at once; the 5 seconds of grace exist only after Apptrol
starts and after it takes the controller back. After every unplug, wait until the
notification appears before you go on.

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in, so no problem notification is up
- [ ] Run `docs/testing/release-helper.sh mark` (first mark)
- [ ] Edit `"${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"`: add `knob3 = "nothing"` under `[layouts.default]` and save; wait until the notification reading `Configuration reload rejected; previous configuration active` appears
- [ ] Close that notification by hand (its close button, or dismiss it in the desktop's notification list)
- [ ] Change the line to `knob3 = "nothing-else"` and save; wait until a new notification with the same text appears (OSD-27: every rejected reload is shown again, even after the previous copy was closed)
- [ ] Remove the line again and save; wait until the notification has closed
- [ ] Unplug the controller; wait until the notification `Controller not connected` appears
- [ ] Plug the controller back in; wait until the notification has closed
- [ ] Unplug the controller again; wait until `Controller not connected` appears
- [ ] Close the notification by hand (its close button, or dismiss it in the desktop's notification list); wait 30 seconds, longer than a notification stays up: no notification comes back
- [ ] While the controller is still unplugged, add `knob3 = "nothing"` under `[layouts.default]` and save; wait until the notification with the rejected-reload text appears again
- [ ] Remove the line and save; wait until the notification has closed, then plug the controller back in
- [ ] Run the first auto-check now, before the next mark overwrites the cursor:
  `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'the changed configuration is invalid|configuration reloaded|controller disconnected|controller connected|tray icon level changed'`
- [ ] Apply `docs/testing/apply-fixture.sh broken` (invalid on purpose) and wait until
  `No valid configuration` appears; applying the fixture already starts Apptrol
- [ ] Run `systemctl --user stop apptrol`; the notification closes
- [ ] Run `docs/testing/release-helper.sh mark` (second mark) — after that stop and before
  the explicit start, so the check below reads only the restarted service
- [ ] Run `systemctl --user start apptrol`; wait until `No valid configuration` appears again
- [ ] Correct the file in place without a restart, while Apptrol runs (the running service reloads the file on save; `apply-fixture.sh` cannot be used here because it stops and starts the service):
  `cp docs/testing/fixtures/two-apps.toml "${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"`; wait until the notification has closed
- [ ] Run the second auto-check now, before the next mark overwrites the cursor, with this pattern instead:
  `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'Apptrol starting|invalid configuration; waiting|configuration reloaded|tray icon level changed'`
- [ ] Run `docs/testing/release-helper.sh mark` (third mark)
- [ ] Add `[osd]` with `enabled = false` to the configuration and save; wait a few seconds for the reload
- [ ] Unplug the controller; wait until `Controller not connected` appears (`enabled = false` does not switch the problem notification off)
- [ ] Plug the controller back in; wait until the notification has closed
- [ ] Unplug the controller again; wait until `Controller not connected` appears
- [ ] Run `systemctl --user stop apptrol`; the notification closes
- [ ] Run the third auto-check now, at the end, before the restart writes more records: the first `journalctl … grep` command again
- [ ] Plug the controller back in
- [ ] Run `systemctl --user start apptrol`, so Apptrol runs again for the next case
- [ ] Bring the configuration back to the fixture, in place as in TC-LED-002: `cp docs/testing/fixtures/two-apps.toml "${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"` (this drops the `[osd]` section again); wait a few seconds for the reload

**See & Hear**
- [ ] First invalid save: one notification appears, reading `Configuration reload rejected; previous configuration active`; it names no app, device or file
- [ ] After you closed it by hand, the second invalid save shows a new notification with the same text (the desktop may otherwise update the first one in place, which says nothing about a new occurrence)
- [ ] Valid save: the notification closes by itself
- [ ] Each unplug: `Controller not connected` within about a second; after replugging it closes
- [ ] After you closed the notification by hand it does not come back while the controller stays unplugged (30 seconds)
- [ ] Rejected reload while unplugged: the notification appears again with the rejected-reload text; the valid save closes it, and replugging shows nothing new
- [ ] Applying the broken fixture already starts Apptrol and shows `No valid configuration`
- [ ] The explicit stop closes it; the start after the second mark shows it again, and the
  in-place correction closes it
- [ ] With `enabled = false`: unplugging still shows `Controller not connected`, and replugging closes it
- [ ] Stopping Apptrol while the notification is up: it closes

**Auto-check** — each check is a step in **Do** above, run where it says:
- [ ] First check, before the second mark: the configuration records appear in this order: `the changed configuration is invalid; keeping the current settings`, again the same, `configuration reloaded`, again `the changed configuration is invalid; keeping the current settings`, `configuration reloaded`; `controller disconnected` and `controller connected` alternate, twice each, in that order; the level records are in this order: `apptrol.tray.level=warning` with `apptrol.tray.reason=reload_rejected`, `ok`/`none`, `warning`/`controller_missing`, `ok`/`none`, `warning`/`controller_missing`, `ok`/`none`
- [ ] Second check, before the third mark: exactly one `Apptrol starting`, from the explicit start after the second mark, then the records `invalid configuration; waiting for a valid one (run `apptrol check`)` (one per problem of the broken fixture), then `configuration reloaded` after the in-place correction, then exactly one level record: `apptrol.tray.level=ok` with `apptrol.tray.reason=none` after `configuration reloaded` (the problem level at startup is the first level, so it is never logged); the fixture application's own stop/start and the explicit stop are before the second mark, so their `Apptrol stopping` records and the fixture's `Apptrol starting` record are outside this check
- [ ] Third check, at the end: one `configuration reloaded` (the `enabled = false` save), then `controller disconnected`, `controller connected`, `controller disconnected`, with the level records `warning`/`controller_missing`, `ok`/`none`, `warning`/`controller_missing` in that order; the `Apptrol stopping` record of that stop is inside the range but is not matched by the pattern, and the restart's records come after this check

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-OSD-005 — The LED write-fault warning has its own box, normal urgency, and one repeat on a rejected microphone open

Covers: OSD-20, OSD-31 · Phase 1.7
Config: none (Go test)
Type: Automated
Scope: release

Test: `TestOSD31_RejectedMicrophone` in `internal/desktop/osd_test.go`;
`TestOSD19_RandomPlays` (includes `LEDFault` calls) in
`internal/desktop/osd_random_test.go`; and
`TestIntegration_OSD31_LEDFaultAndRejectedMicRepeat` in
`internal/desktop/osd_integration_test.go` (`make check`, `make test-desktop`).

No manual case exists: the warning needs a detected LED write fault, and we know
no safe way for a person to make a connected controller refuse LED writes. See
[TC-LED-004](led.md#tc-led-004--a-detected-led-write-fault-warns-after-2-seconds-on-both-surfaces-and-clears-on-recovery)
for the fault itself and [Testing](../testing.md#led-write-fault-and-microphone-open-gate)
for the full list of automated coverage.

### TC-OSD-006 — Play and Pause show the reported state inside the two-second answer window

Covers: OSD-12 · Phase 1.7
Config: browser-player
Type: Manual + Automated
Scope: release

Test: `TestOSD12_PlayersShowWhatTheyReport` and
`TestOSD12_WindowBoundsAreInclusiveThenExclusive` in `internal/mixer/feedback_test.go`,
and `TestOSD12_PreQueuedPlayerReportDoesNotConsumeWait` and
`TestOSD12_DelayedSubmissionAndSlowDiscoveryOrdering` in
`internal/service/display_test.go`.

The exact start and end of the window and the ordering of delayed reports are automated;
do not try to time them by hand. This case checks a real player and the desktop's
notification.

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh browser-player`, then run
  `docs/testing/release-helper.sh mark`
- [ ] Play a video in the browser on slider 1
- [ ] Press R1 to pause the video, then R1 again to play it
- [ ] Press ▶ to pause the video, then ▶ again to play it
- [ ] Pause the video in the browser's own window, then press R1 to play it
- [ ] Close the browser's player, then press R1 and ▶

**See & Hear**
- [ ] R1 shows `Browser: paused` when the player reports the pause, and `Browser: playing`
  when it reports playback; the text does not appear merely because the command was sent
- [ ] ▶ shows the same two texts, and each new notification replaces the previous one
- [ ] After pausing in the browser, R1 shows `Browser: playing` when playback starts
- [ ] The texts name the configured `Browser` target, never a media title or the player's
  own identity
- [ ] With no player, R1 and ▶ show no Play/Pause notification

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'playback status changed'` → the
  player's reports are logged and no error is logged

**Result:** Pass / Fail / Blocked
**Notes:**
