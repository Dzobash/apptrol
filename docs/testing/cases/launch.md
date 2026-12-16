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
