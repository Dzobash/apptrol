# Launcher test cases

Launcher buttons: starting apps from the controller, and the `apptrol list` words that
help write the configuration for them ([ADR 0019](../../adr/0019-launcher-and-column-buttons.md)).

### TC-LAUNCH-001 — The sections of `apptrol list` can be asked for alone

Covers: LAUNCH-16 · Phase 1.5
Config: none (Go test)
Type: Automated

Test: `TestLAUNCH16_ListSectionAlone`, `TestLAUNCH16_ListKeepsEverySection`,
`TestLAUNCH16_ListSectionWithoutConfig`, `TestLAUNCH16_ListSectionServerError`,
`TestCFG10_ListShowsNamesAndControls`, `TestOUT12_ListShowsOutputControl`, and
`TestINPUT09_ListShowsDefaultInputOwner` in `cmd/apptrol/list_test.go`; and
`TestRun` (the `list` section subtests and `unknown word after list`) in
`cmd/apptrol/main_test.go` (`make check`).

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LAUNCH-002 — Launcher presses share a healthy systemd connection

Covers: LAUNCH-04, LAUNCH-07, LAUNCH-11 · Phase 1.5
Config: none (fake manager and private sockets)
Type: Automated

Test: `TestLAUNCH04_TransportFailureClosesOnlyFailedConnection`,
`TestLAUNCH04_ReconnectsAfterDisconnectBetweenPresses`, `TestLAUNCH11_JobFailureKeepsConnection`,
and `TestLAUNCH11_LostJobSignalConnectionIsClosed` in `internal/launcher/start_test.go`,
`TestLAUNCH04_WaitingPressHasItsOwnDeadline`, `TestLAUNCH04_SetupCancellation`,
`TestLAUNCH04_ConnectionOutlivesSetupContext`, `TestLAUNCH04_SystemdBusAddressTransports`,
and `TestLAUNCH04_InvalidSystemdBusAddresses`
in `internal/launcher/systemd_test.go`, and `TestLAUNCH07_OnlyTransportFailureClosesConnection`
in `internal/launcher/running_test.go`.

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LAUNCH-003 — An unreadable screen lock state warns once per outage and a logind restart is followed from scratch

Covers: LAUNCH-13 · Phase 1.5
Config: none (unit tests and private D-Bus with fake logind)
Type: Automated

Test: `TestLAUNCH13_UnreadableScreenWarnsOnceAndRecovers`,
`TestLAUNCH13_ResetClearsCachedSession`,
`TestIntegration_LAUNCH13_UnreadableScreenWarnsOnceAcrossRetriesAndRecovers`,
and `TestIntegration_LAUNCH13_LogindRestartClearsCachedSession` in
`internal/session/session_test.go` (`TestIntegration_*` run under `make test-desktop` and CI).

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LAUNCH-004 — A desktop file that cannot be read counts as not installed

Covers: LAUNCH-02 · Phase 1.5
Config: none (Go test)
Type: Automated

Test: `TestLAUNCH02_ARejectedFileIsLogged` and
`TestLAUNCH02_ARejectedFileKeepsFirstFolderWins` in
`internal/launcher/launcher_test.go`;
`TestLAUNCH02_APressLogsOnlyItsOwnRejectedDesktopFile` in
`internal/launcher/start_test.go`;
`TestLAUNCH02_ARejectedDesktopFileIsLoggedOnStart` and
`TestLAUNCH02_ButtonPressLogsOnlyPressedRejectedDesktopFileAndRecovers` in
`internal/service/service_test.go`;
`TestLAUNCH10_CheckWarnsAboutSkippedFilesOnStderr` in `cmd/apptrol/main_test.go`;
and `TestLAUNCH09_ListAppsWarnsAboutSkippedFilesOnStderr` and
`TestLAUNCH09_ListAppsCommand` in `cmd/apptrol/listapps_test.go` (`make check`).

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LAUNCH-005 — App and command launchers start, survive a service restart, and `if_running = "skip"` skips a running app

Covers: LAUNCH-01, LAUNCH-04, LAUNCH-05, LAUNCH-06, LAUNCH-07, LAUNCH-08, LAUNCH-09 · Phase 1.5
Config: full-layout
Type: Manual
Scope: release
Was: H-31, H-32, H-33, H-34, H-43

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout` (its `record` button runs
  `notify-send`)
- [ ] Find an installed app's desktop ID with `apptrol list apps <name>`; set
  `record = { app = "<desktop ID>" }` in the fixture's configuration, save, press ●
- [ ] With that app open: `systemctl --user restart apptrol`
- [ ] Set `if_running = "skip"` on the launcher; with the app open from the menu, press ●;
  then close it, start it from a terminal, press ● again; press ● a few more times in a
  row with the app closed
- [ ] Put a Steam game's desktop ID on a launcher, as `apptrol list apps` shows it (Steam
  games are listed under their own name, not as `steam_app_<number>`), with
  `if_running = "skip"`; press it twice while the game runs; quit the game, leave Steam
  open, press it again
- [ ] Set `marker_prev = { command = ["konsole", "-e", "htop"] }` (or another terminal) and
  press Marker ◀

**See & Hear**
- [ ] ● starts the app; the Record LED flashes briefly
- [ ] After the service restart the app keeps running
- [ ] With `if_running = "skip"`: the app is not started a second time, whether it was found
  as a `unit` or as a `process`; presses in a row all work
- [ ] Steam does not start the game twice; after quitting the game (Steam still running),
  pressing the launcher starts it again
- [ ] Marker ◀ runs the command in a new window

**Auto-check**
- [ ] `docs/testing/release-helper.sh mark`, press the launchers, then
  `docs/testing/release-helper.sh check --expect-log 'starting app'` → each press logs the
  unit or process it found (or that it was skipped), with no `ERROR` lines

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LAUNCH-006 — The lock screen blocks normal launchers and allows `when_locked = true`

Covers: LAUNCH-13, LAUNCH-14, LAUNCH-15 · Phase 1.5
Config: full-layout
Type: Manual
Scope: release
Was: H-45, H-46

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout`; set
  `record = { app = "<desktop ID>" }` (find it with `apptrol list apps <name>`)
- [ ] Lock the screen (Meta+L), press ●, M1 and S1, move slider 1; unlock and read the log
- [ ] Set `record = { command = ["notify-send", "Apptrol", "started while locked"], when_locked = true }`,
  save; lock the screen, press ●, unlock

**See & Hear**
- [ ] While locked: nothing starts, the Record LED does not flash; M1 and S1 still work
  (M1 lights)
- [ ] After unlocking: ● starts the app
- [ ] With `when_locked = true`: the configuration load warns about `when_locked`; after
  unlocking, the notification is there

**Auto-check**
- [ ] `docs/testing/release-helper.sh mark`, lock and press, unlock, then
  `docs/testing/release-helper.sh check --expect-log 'launchers blocked: the screen is not known to be unlocked' --expect-log 'launcher pressed while the screen is locked; nothing started' --expect-log 'launcher pressed while the screen is locked; started \(when_locked\)' --expect-log 'button pressed while the screen is locked' --expect-log 'launchers allowed: the screen is unlocked'` →
  one `nothing started` warning for ●, one `button pressed while the screen is locked`
  each for M1 and S1, none for the slider, and the `when_locked` start line

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LAUNCH-007 — A launcher for a missing desktop ID warns in `apptrol check` and at startup

Covers: LAUNCH-10 · Phase 1.5
Config: none (Go test)
Type: Automated
Scope: release
Was: H-35

Test: `TestLAUNCH10_LaunchersOfMissingAppsAreWarnedAbout` in
`internal/service/service_test.go` (the startup warning, with the rest of the
configuration still valid); `TestLAUNCH10_MissingLaunchers` in
`internal/launcher/launcher_test.go`; `TestLAUNCH10_CheckWarnsAboutSkippedFilesOnStderr`
and `TestCFG11_Check` in `cmd/apptrol/main_test.go` (the `apptrol check` warning:
`warning: layouts.default.buttons.record: desktop ID "<id>" is not installed`, exit
status 0 while the rest is valid).

**Result:** Pass / Fail / Blocked
**Notes:**
