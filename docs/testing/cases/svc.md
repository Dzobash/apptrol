# Service test cases

The service: how it starts, what `systemctl --user status apptrol` shows, how it runs
beside another user's Apptrol. Each case runs with Apptrol installed from the candidate
package and started by systemd, unless a step says otherwise.

### TC-SVC-001 — The Status line starts with the version and says what Apptrol is doing

Covers: SVC-13, SVC-09 · Phase 1.6
Config: two-apps
Type: Manual

```
systemctl --user status apptrol
     Active: active (running) since …
     Status: "<version> · controller connected · 2 controls assigned"
```

**Setup**
- [ ] The controller is plugged in; Apptrol was installed from the candidate package
- [ ] `systemctl --user daemon-reload`, then `systemctl --user restart apptrol`, so systemd runs the installed unit and binary
- [ ] A second user account exists for the last step; otherwise mark that step blocked

**Steps**
- [ ] Run `apptrol --version` → note the version, e.g. `v0.3.0`
- [ ] Run `systemctl --user status apptrol` → the `Status:` line is `"<that version> · controller connected · 2 controls assigned"`
- [ ] Unplug the controller and run `systemctl --user status apptrol` again → `Status:` is `"<version> · controller not found"`
- [ ] Plug the controller in and run `systemctl --user status apptrol` once more → `Status:` is `"<version> · controller connected · 2 controls assigned"` again
- [ ] In `~/.config/apptrol/config.toml` add `knob3 = "nothing"` under `[layouts.default]`, save, and run `systemctl --user restart apptrol`, then `systemctl --user status apptrol` → `Status:` is `"<version> · waiting for a valid configuration"`
- [ ] Remove the line again, save, wait two seconds and run `systemctl --user status apptrol` → `Status:` is `"<version> · controller connected · 2 controls assigned"`
- [ ] Run `systemctl --user stop apptrol`, then `apptrol --log-level debug` in a terminal → the log has `status line not sent; Apptrol was not started by systemd` once and no ERROR; Ctrl+C stops it
- [ ] Run `systemctl --user start apptrol`, note the time, then *Switch user* and log in as the second user, then *Switch user* and log in as yourself again *(when following [journeys.md](../journeys.md) Pass 4, skip this separate switch and verify the `status line sent` lines during the combined Switch-User pass in `TC-SVC-004`)*
- [ ] Run `journalctl --user -u apptrol --since <noted time> | grep "status line sent"` → in this order, `apptrol.status` ends with `controller released (another user in front)`, `controller not found`, `controller connected · 2 controls assigned` *(or `1 controls assigned` when run with `minimal` inside `TC-SVC-004` in Pass 4)*

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SVC-002 — The unit has Apptrol's summary as its title and still starts at once

Covers: SVC-13 · Phase 1.6
Config: none (package check)
Type: Manual

**Setup**
- [ ] The candidate package is installed, and `systemctl --user daemon-reload` has been run

**Steps**
- [ ] Run `systemctl --user status apptrol` → the first line reads `apptrol.service - Apptrol: control each app's volume with a hardware MIDI controller`
- [ ] Run `systemctl --user cat apptrol` → `Description=` is that text, `Documentation=` is the repository's address, `Type=simple` and `NotifyAccess=main` are present, and `Type=notify` is not
- [ ] Run `systemctl --user restart apptrol` → the command returns at once, without a wait of about 90 seconds
- [ ] Open the package's AppStream data (`/usr/share/metainfo/io.github.dzobash.apptrol.metainfo.xml`) → its `<summary>` is the same text as `Description=` after `Apptrol: `. It starts
  with a capital letter: a software centre shows `<name>` (Apptrol) and `<summary>` on
  separate lines

The unit/AppStream title check and the unit's `Type=simple` / `NotifyAccess=main` lines
are also automated: `TestSVC13_UnitTitleIsTheAppStreamSummary` in
`packaging/packaging_test.go`, and `release-helper.sh preflight` checks the installed
unit, the AppStream summary, the service's active state and its Status line on every run
(see [journeys.md](../journeys.md) Pass 0).

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SVC-003 — The Status line names an active solo

Covers: SVC-13, SOLO-01, SOLO-04, SOLO-05, STATE-04 · Phase 1.6
Config: two-apps
Type: Manual

```
S1, tone A closed   controller connected · solo on slider 1 (Test tone A not playing)
start tone A       controller connected · solo on slider 1 (Test tone A)
S2                 controller connected · solo on slider 2 (Test tone B not playing)
S2 again           controller connected · 2 controls assigned
```

**Setup**
- [ ] Install the candidate and start Apptrol with the controller plugged in
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` (silent by default); switch the tones
  only when a step asks: `docs/testing/apply-fixture.sh --tone a` starts tone A,
  `--tone off` stops both (see [how to run release tests](../how-to-run-release-tests.md))
- [ ] Run `docs/testing/release-helper.sh mark`. After each step, check the exact Status
  text with `release-helper.sh check --expect-status`, using the full installed version
  and the text shown for the step. For example, after S1 with tone A closed:

  ```bash
  installed_version=$(apptrol --version | awk '{print $2}')
  docs/testing/release-helper.sh check --expect-status \
    "$installed_version · controller connected · solo on slider 1 (Test tone A not playing)"
  ```

**Steps**
- [ ] Press S1 → `controller connected · solo on slider 1 (Test tone A not playing)`
- [ ] Run `docs/testing/apply-fixture.sh --tone a` → the suffix becomes `(Test tone A)`; the assignment count is absent
- [ ] Run `docs/testing/apply-fixture.sh --tone off` → the suffix becomes `(Test tone A not playing)`
- [ ] Restart Apptrol → the saved solo returns with the same Status text
- [ ] Unplug the controller → `controller not found · solo on slider 1 (Test tone A not playing)`
- [ ] Plug it back in → the solo stays visible after `controller connected`
- [ ] Press S2 → `controller connected · solo on slider 2 (Test tone B not playing)`
- [ ] Press S2 again → `controller connected · 2 controls assigned`
- [ ] Inspect the debug journal's `status line sent` records → `apptrol.status` shows each changed solo text

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SVC-004 — One combined multi-user and login-screen pass: Switch User, `at_login_screen`, and an optional SSH second user

Covers: SVC-08, SVC-09, SVC-10, SVC-11, HW-08, CFG-24, LAUNCH-13, LAUNCH-15, MEDIA-11 · Phase 1.5
Config: minimal
Type: Manual
Scope: release
Was: H-47, H-49, H-50, H-51

One combined pass covers the multi-user and login-screen steps of `TC-SVC-004`,
[TC-MEDIA-001](media.md#tc-media-001--at-the-login-screen-after-switch-user-the-media-buttons-send-nothing),
and the Switch-User step of
[TC-SVC-001](#tc-svc-001--the-status-line-starts-with-the-version-and-says-what-apptrol-is-doing)
in a single second-user round-trip (plus one quick cancel-back check for
`at_login_screen = "release"`).

**Setup**
- [ ] A second user account runs its own Apptrol (`systemctl --user enable --now apptrol`
  once in its own login; its configuration puts the microphone on slider 8, so S8, M8 and
  R8 light up when that Apptrol has the controller). Otherwise mark the second-user steps
  blocked
- [ ] For the multi-user log read, set `level = "debug"` in every user's configuration
- [ ] Apply `docs/testing/apply-fixture.sh minimal --tone a` in your own session (keeps
  default `at_login_screen = "keep"` and default `r1 = play_pause`), add
  `record = { app = "<desktop ID>" }` under `[layouts.default.buttons]` and save
- [ ] Play music in a media player (e.g. a browser tab) so ▶ is lit, and press M1 once so
  M1 stays lit as a visible LED across the session switches

**Do**
- [ ] Run `docs/testing/release-helper.sh mark` and note the time
- [ ] Choose *Switch user* to reach the login screen. **Before logging in as the second
  user**, do the `keep` / `TC-MEDIA-001` checks at the login screen: verify M1 stays lit,
  move slider 1, press M1 twice (toggling it off and back on so M1 stays lit), press ● a
  few times, press ▶, press ■ and press R1
- [ ] From that same login screen, log in as the second user; press M1 and move slider 1;
  then *Switch user* back to the login screen and log in as yourself again; press ▶
- [ ] Set `[controller] at_login_screen = "release"`, save; run `date +%T` and note the
  time; *Switch user* to the login screen, move slider 1, then cancel back to your session
- [ ] If an SSH server is installed: while logged in at the desk, log in as the second user
  over SSH (`ssh <second user>@localhost`) and start its Apptrol; use the controller

**See & Hear**
- [ ] At the login screen with `keep`: your LEDs stay lit, slider 1 and M1 work, and ●
  starts nothing; ▶, ■ and R1 send nothing. The music pauses when the login screen appears
  (the system takes the speakers, outside Apptrol)
- [ ] On logging in as the second user: your LEDs go out, then the second user's S8, M8, R8
  light up; their M1 and slider 1 act on their apps. At the login screen on the way back,
  the controller stays with them; after you log in, your LEDs return within about 5 seconds
  and ▶ resumes playback
- [ ] With `at_login_screen = "release"`: at the login screen all LEDs are off and slider 1
  does nothing; back in your session the LEDs return within about 5 seconds
- [ ] Over SSH: the controller stays with you at the desk

**Auto-check**
- [ ] After logging back in from the combined pass, run
  `docs/testing/release-helper.sh check --expect-log 'login screen in front; keeping the controller' --expect-log 'launcher pressed while the screen is locked; nothing started' --expect-log 'media button pressed while this session is not in front; nothing sent' --expect-log 'another user is in front; releasing the controller' --expect-log 'this user is in front again; taking the controller' --expect-log 'controller connected' --forbid-log 'no permission|in use by another program'` →
  every transition is logged with `apptrol.seat.front=other_user` / `login_screen` (and
  `check` verifies no `ERROR` lines, permission errors or busy errors); also verify
  `TC-SVC-001`'s `status line sent` order in the journal
- [ ] For the `release` cancel-back, run
  `journalctl --user -u apptrol --since <time noted before it> | grep -E 'controller (released|disconnected|connected)|controller\.grace='` →
  `controller released`, then `controller connected` (in records and status lines), and no
  `controller disconnected`: a deliberate release is no disconnect, even when you cancel
  back at once (SVC-09). If the controller was not ready at once, the retry before the
  connect is a `DEBUG` line with `apptrol.controller.grace=taken_back` (SVC-11). The exact
  Release/Take race cannot be forced by hand; the fake-controller tests in
  `internal/controller/rawmidi` cover it
- [ ] The second user's log since the noted time (as an administrator:
  `journalctl _SYSTEMD_USER_UNIT=apptrol.service _UID=<id>`) has no `ERROR` either; at
  debug it may have `controller not accessible yet` with `apptrol.controller.grace=started`
  (HW-08)

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SVC-005 — Audio server connection setup is bounded and cancellable

Covers: SVC-04, CFG-10 · Phase 1
Config: none (private TCP and Unix sockets)
Type: Automated

Test: `TestSVC04_DialCancelsDuringHandshake`, `TestSVC04_DialDeadlineExpiresDuringHandshake`,
`TestSVC04_DialClosesLateSuccessConnection`, `TestSVC04_DialFailsWhenDeadlinePassesBeforeClear`,
`TestSVC04_DialFailsWhenReadLoopRecordsError`,
`TestSVC04_DialCancelsMidDialWithoutTryingFallbacks`, `TestSVC04_DialHonorsAlreadyCanceledContext`,
`TestSVC04_DialFallbackAuthAndOutlivesSetupContext`, `TestSVC04_DialClientPropertiesParity`,
`TestSVC04_DialUnclosedBraceReturnsError`, `TestSVC04_RunCancelsStalledDial`,
`TestCFG10_ListCancelsStalledDialAndRequest`, `TestSVC04_ParseServerString`,
`TestSVC04_ResolveEndpointsEnvOrder`, `TestSVC04_LoadPulseCookieOrder`,
`TestSVC04_DialUnreadableCookieMovesToNextCandidate`,
`TestSVC04_DialEmptyPulseCookieSendsZeroBytes`,
`TestSVC04_DialFallsBackAfterStalledCandidate`, and
`TestSVC04_DialErrorIncludesEndpointsAndEarlierErrors` in `internal/audio/pulse/conn_test.go`,
plus `TestCFG10_ListCanceledExitsQuietlyWith130` in `cmd/apptrol/main_test.go` (`make check`).

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SVC-006 — Slow audio requests keep the connection up and reconnects back off until stable

Covers: SVC-04 · Phase 1
Config: none (private TCP socket and fake clock)
Type: Automated

Test: `TestSVC04_RequestTimeoutKeepsConnectionUpAndIgnoresLateReply`,
`TestSVC04_NonEOFReadErrorMarksConnectionLost`,
`TestSVC04_TimedOutReadSchedulesResyncWithoutDroppingSession`,
`TestSVC04_ServerErrorSchedulesResyncWithoutDroppingSession`,
`TestSVC04_StreamWritesAcrossResync`,
`TestSVC04_SustainedRequestTimeoutsBackOffWithBoundedLogs`,
`TestSVC04_TimedOutWritesAreNotRememberedAsDone`,
`TestSVC04_TimedOutWriteTriggersResyncAndReappliesMicMute`,
`TestSVC04_FrozenPeerWriteDeadlineEndsSessionAndUnblocksCancel`,
`TestSVC04_PartialSlownessBacksOffResyncUntilStable`,
`TestSVC04_LateEchoOfTimedOutMuteWriteIsDrainedBeforeResync`,
`TestSVC04_ControlMoveDuringStallBeatsOutsideChange`,
`TestSVC04_NewStreamGuardSurvivesResync`,
`TestSVC04_ReconnectBacksOffUntilSessionIsStable`,
`TestSVC04_SilentServerEndsSessionAndReconnects`,
`TestSVC04_AnsweringServerKeepsSessionDespiteTimeouts`,
`TestSVC04_SilenceDoesNotCountAsStableSession`, and
`TestSVC04_ShutdownDuringLastSilentResync` in
`internal/audio/pulse/timeout_test.go`, plus `TestSVC04_InvalidOutputLayoutIsLocal`
in `internal/audio/pulse/output_balance_test.go` and `TestSVC04_TalkOverResync`
in `internal/mixer/input_test.go` (`make check`).

**Result:** Pass / Fail / Blocked
**Notes:**
