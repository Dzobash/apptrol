# Input test cases

The microphone column: its LEDs, M, cough (held S), hold-to-talk (held M), talk-over
(held S with `talk_over`) and unplug safety ([INPUT-02 to INPUT-07](../../requirements.md#414-input-column-buttons-phase-15),
LED-04, CTRL-05, CFG-16), and following the server's default microphone (INPUT-09,
[ADR 0038](../../adr/0038-default-output-follows-the-server.md)). Use silent virtual
microphones so changing a default never makes a real microphone live unexpectedly.

### TC-INPUT-001 — Default microphone, saved mute, cough and ownership

Covers: INPUT-09, INPUT-02, INPUT-07, CFG-20, MUTE-07 · Phase 1.6 follow-up (#221)
Config: input-default
Type: Manual + Automated

```text
default B: slider8 → B, knob8 → A
default A: slider8 → A, knob8 inactive
default B: slider8 → B, knob8 → A at its saved position
```

**Setup**
- [ ] Before applying the fixture, run `pactl get-default-source` → note
  `<original default>` privately for restoration
- [ ] Run `pactl load-module module-null-sink sink_name=apptrol-test-input-home-sink`
  → note `<home sink module>`
- [ ] Run `pactl load-module module-remap-source master=apptrol-test-input-home-sink.monitor source_name=apptrol-test-input-home`
  → note `<home source module>`; this is microphone B
- [ ] Run `pactl set-default-source apptrol-test-input-home` → B is the default
- [ ] Apply `input-default` → A (`apptrol-test-mic`) is created; the journal has
  `input matched` for slider8 with `apptrol.device.selected_by=default` on B

**Steps**
- [ ] Run `apptrol check` → slider8 shows `input: device = "default"`
- [ ] Move slider8 to the middle → B's volume is about 40 % in the desktop's input settings
- [ ] Move knob8 to the top → A's volume is 50 %
- [ ] Press M8 → B muted, M8 dark
- [ ] Run `pactl set-default-source apptrol-test-mic` → A muted at 50 %, B unmuted
  at about 40 %; journal has `default input changed`, `input matched` with
  `selected_by=default`, and the overlap line naming slider8 before knob8
- [ ] Move knob8 to the middle → A stays at 50 %: the later control is inactive
- [ ] Press M8 → A live, M8 lit
- [ ] Hold S8 → A muted, M8 dark
- [ ] While holding S8, run `pactl set-default-source apptrol-test-input-home`
  → the cough ends (`held state ended`, `apptrol.held.reason=input_changed`), B live,
  A live at knob8's saved position (about 25 %)
- [ ] Release S8 → B stays live
- [ ] Hold S8 again → B muted; release → B live
- [ ] Restore the fixture with `docs/testing/apply-fixture.sh --restore` → own config back
- [ ] Run `pactl set-default-source <original default>` → original default restored
- [ ] Unload `<home source module>`, then `<home sink module>` with `pactl unload-module`
  → no `apptrol-test-input-home` remains

Automated: `TestCFG20_InputsAcceptEitherSelector`, `TestCFG20_InputsRejectInvalidSelectors`,
`TestCFG20_CheckShowsDefaultInput`, `TestINPUT09_DefaultFollowsSwitchAndSnapshot`,
`TestINPUT09_NoDefaultAndDeviceArrivesLater`, `TestINPUT09_FirstControlOwnsOverlap`,
`TestINPUT09_GuardDefendsRestoresAndReleases`,
`TestINPUT09_FailedWritesPreserveAReportedRestore`,
`TestINPUT09_GuardWaitsForNewestIdentityAndSettlesMuteDebt`,
`TestINPUT09_RestoreReadBeforeDefaultTakeoverDoesNotChangeSavedMute`,
`TestMUTE07_HeldInputMuteConsumesEchoAndLogsOnlyChanges`,
`TestINPUT09_DefaultInputFollowedThroughTheService`, and
`TestIntegration_INPUT09_DefaultInputFollowsASwitch`.

The yielding slider's dark M LED and inactive M/S buttons (including cough and
talk-over) are automated-only here: `TestINPUT09_YieldingInputButtonsAndLEDsAreInactive`.
The manual fixture's yielding control is a knob, which has no buttons or LEDs.
`TestINPUT09_ReloadEndsHeldTalkOverOnlyOnce` checks that a selector reload ending a
held talk-over logs one transition and restores each app's volume once.
`TestINPUT09_DeviceReleaseAnsweredOnce` checks that description and snapshot
changes answer a released microphone once. The yielding-slider test also checks
that a move saves its position and logs why the device's volume stays unchanged.
`TestINPUT09_RepeatedDefaultNoticeDoesNothing` checks that a repeated server default
notice leaves held M and the microphone unchanged.

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-INPUT-002 — A held M cannot open the new default microphone

Covers: INPUT-09, INPUT-03, INPUT-04, INPUT-07, LED-04 · Phase 1.6 follow-up (#221)
Config: input-default-hold
Type: Manual + Automated

```text
M held: B live, music down ─ default A ─► A muted, B released, music restored
M release + fresh press ─────────────────► A live, music down
```

**Setup**
- [ ] Repeat TC-INPUT-001's setup with `input-default-hold` instead, applying the fixture
  with a tone: `docs/testing/apply-fixture.sh input-default-hold --tone a` → B default,
  A available, both virtual microphones silent; M8 dark; tone A (slider 1) plays (fixtures
  are silent by default, so `--tone a` is explicit)
- [ ] Move slider1 to the middle → tone A plays at that position

**Steps**
- [ ] Hold M8 → B live, M8 lit, tone A reduced
- [ ] While holding M8, run `pactl set-default-source apptrol-test-mic` → A muted
  immediately, B unmuted, M8 dark, tone A restored; journal says `held state ended`
  with `apptrol.held.reason=input_changed`
- [ ] Release M8 → A stays muted
- [ ] Hold M8 again → A live, M8 lit, tone A reduced
- [ ] Release M8 → A muted, M8 dark, tone A restored
- [ ] In the fixture config set `s8 = { mode = "talk_over" }` → valid reload
- [ ] Hold S8 → tone A reduced, A stays muted
- [ ] While holding S8, switch the default to B → B muted, tone A restored
- [ ] Release and hold S8 again → tone A reduced, B still muted
- [ ] Release S8 → tone A restored
- [ ] Follow TC-INPUT-001's cleanup → own configuration and original default restored,
  extra modules removed

Automated: `TestINPUT09_SwitchEndsHeldStatesAndAllowsFreshPress` and
`TestIntegration_INPUT09_DefaultInputFollowsASwitch`. Real late restores are covered
by the deterministic adapter tests listed in TC-INPUT-001; a reported restore is
imitated by `TestIntegration_INPUT09_NewDefaultDefendsReportedRestores`.

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-INPUT-003 — Microphone column LEDs, mute, cough, hold-to-talk, talk-over and unplug safety

Covers: CTRL-05, LED-04, INPUT-02, INPUT-03, INPUT-04, INPUT-05, INPUT-06, INPUT-07, CFG-16 · Phase 1.5
Config: full-layout
Type: Manual
Scope: release
Was: H-13, H-36, H-37, H-38, H-39, H-40

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout --tone both` (tone A on slider 1,
  tone B on knob 2, virtual microphone `apptrol-test-mic` on slider 8). Do not touch knob 2
  yet so tone B stays an unmoved control for the talk-over step below
- [ ] `full-layout.toml` sets `m8 = { mode = "hold_to_talk", talk_over = true }` and
  `s8 = { mode = "off" }`; replace those two lines with `m8 = { mode = "mute" }` and
  `s8 = { mode = "cough" }` and save so column 8 starts in default mute + cough mode
- [ ] Look at column 8, press M8, and check the desktop's microphone mute state; press M8
  again to unmute
- [ ] Hold S8 while watching the desktop's microphone mute state (cough), then release
- [ ] Set `m8 = { mode = "hold_to_talk" }` and `s8 = { mode = "off" }` (`cough` is rejected
  with `hold_to_talk`), save; check muted state, hold M8 to open the mic, then try unmuting
  the mic in the desktop's volume applet while M8 is released
- [ ] Set `m8 = { mode = "mute" }` and `s8 = { mode = "cough" }`, save; press M8 (mic
  muted), then hold and release S8 (cough)
- [ ] Set `s8 = { mode = "talk_over" }`, save. Move slider 1 (tone A) to about 80 %, leaving
  knob 2 (tone B) unmoved: hold S8; while holding, move slider 1 to the middle; release
- [ ] Set `m8 = { mode = "hold_to_talk", talk_over = true }`, save; hold M8, unplug the
  controller, plug it back in, then stop Apptrol

**See & Hear**
- [ ] In `mute` + `cough` mode: column 8 shows S8, M8 and R8 lit; pressing M8 turns M8 off
  and mutes the mic
- [ ] Held S8 (cough): the mic is muted only while S8 is held; M8 is off while held and lit
  after; S8 and R8 stay lit
- [ ] `hold_to_talk`: muted (M8 off) until M8 is held; live (M8 lit) while held; the
  applet's unmute is undone
- [ ] Cough while muted in mode `mute`: the mic stays muted throughout and after
- [ ] `talk_over` while held: tone A drops to 25 % in the desktop's volume settings;
  slider 1's move takes effect only on release, when tone A moves to the middle; unmoved
  tone B (knob 2) is muted while held, and the log says why
- [ ] Hold M8, unplug: the mic is muted and tone A is back, and the log says the held state
  ended (`controller_disconnected`); after plugging in and stopping Apptrol, the mic is
  still muted

**Auto-check**
- [ ] `docs/testing/release-helper.sh mark`, run the talk-over hold + release and unplug
  steps, then
  `docs/testing/release-helper.sh check --expect-log 'talk-over on' --expect-log 'talk-over off' --expect-log 'held state ended' --source apptrol-test-mic --stream apptrol-test-a` →
  all three records are present with their reason, and the source and stream report their
  mute and volume

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-INPUT-004 — Talk-over leaves a stream turned down elsewhere at its lower volume

Covers: INPUT-04, INPUT-06, PRIO-02 · Phase 1.5
Config: none (Go test); `full-layout` for the optional reproduction
Type: Automated
Scope: release

Test: `TestINPUT04_TalkOverLeavesAStreamTurnedDownElsewhere` in
`internal/mixer/input_test.go` checks that a stream at 10% stays there and one at
50% falls to 25% while held and returns to 50% on release.
`TestINPUT06_ControlMovedDuringTalkOverWinsOverAnOutsideLevel` in the same file
checks that the cap holds during talk-over and the new slider position takes effect
on release. Both run with `make check`. TC-INPUT-003 still exercises talk-over on
the real controller and audio server.

**Optional reproduction on an installed candidate**

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout --tone both`, set
  `m8 = { mode = "mute" }` and `s8 = { mode = "talk_over" }`, save, and move slider 1
  (tone A) to about 80 %
- [ ] In the desktop's volume settings, turn `apptrol-test-a` down to 10 % without
  touching slider 1; hold S8 for two seconds and release
- [ ] Turn `apptrol-test-a` to 50 % in the desktop's volume settings; hold S8 for two
  seconds and release
- [ ] While holding S8 again, move slider 1 to about 60 %, then release

**See & Hear**
- [ ] From 10 %: `apptrol-test-a` stays at 10 % while S8 is held and is still at 10 %
  after S8 is released (not raised to 25 % or 80 %)
- [ ] From 50 %: `apptrol-test-a` drops to 25 % while S8 is held and returns to 50 %
  after S8 is released (not 80 %)
- [ ] When slider 1 moves during talk-over: `apptrol-test-a` stays at 25 % while S8 is
  held and moves to about 60 % on release

**Auto-check**
- [ ] `docs/testing/release-helper.sh mark`, run the 10 % and 50 % holds, then
  `docs/testing/release-helper.sh check --expect-log 'talk-over on' --expect-log 'talk-over off' --stream apptrol-test-a` →
  both talk-over records are present and `apptrol-test-a` stays at 50 % after the second
  release

Automated: `TestINPUT04_TalkOverLeavesAStreamTurnedDownElsewhere`,
`TestINPUT04_OutsideRaiseDuringTalkOverIsKeptWhenSecondInputStarts`,
`TestINPUT04_OutsideChangeDuringTalkOverIsNotRevertedOnExit`,
`TestINPUT04_SnapshotAndStartWithLiveTalkOverKeepQuietStream`,
`TestINPUT04_NewQuietStreamAndReloadAssignmentDuringTalkOver`,
`TestINPUT04_TalkOverEndClearsRestore`,
`TestINPUT04_OwnStreamVolumeEchoesAreFiltered`, and
`TestINPUT04_LateOwnVolumeEchoesDoNotCorruptTalkOver`.

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-INPUT-005 — A rejected microphone open stays muted and is saved as a user mute

Covers: LED-14, INPUT-02, INPUT-05, STATE-01 · Phase 1.7
Config: none (Go test)
Type: Automated
Scope: release

Test: `TestLED14_WriteOnIsRememberedForTheFrame`,
`TestLED14_WriteOnWritesAnAlreadySentLEDAgain`,
`TestLED14_WriteOnReturnsTheWriteErrorUnchanged`,
`TestLED14_WriteOnErrorWhileIdleIsForgotten`,
`TestLED14_WriteOnDuringBackoffKeepsTheRetryDeadline` and
`TestLED14_WriteOnErrorDuringBackoffKeepsTheRetryDeadline` in
`internal/leds/driver_test.go`; `TestLED14_MicOpensIsPure`,
`TestLED14_MicOpensButtonPressedMuteMode`,
`TestLED14_MicOpensButtonPressedHoldToTalk`,
`TestLED14_MicOpensButtonPressedIgnoresNonMicColumns`,
`TestLED14_MicOpensButtonPressedOtherButtons`,
`TestLED14_MicOpensButtonPressedNoDevice`,
`TestLED14_MicOpensButtonReleasedCough`,
`TestLED14_MicOpensButtonReleasedCoughNotHeld`,
`TestLED14_MicOpensButtonReleasedNonCough`, `TestLED14_MicOpensOtherEvents`,
`TestLED14_MicOpensConfigChangedModeSwitch`,
`TestLED14_MicOpensConfigChangedMoved`,
`TestLED14_MicOpensConfigChangedRenamed`,
`TestLED14_MicOpensConfigChangedBlocked`,
`TestLED14_MicOpensConfigChangedMultiColumn`,
`TestLED14_MicOpensConfigChangedLoginScreen`,
`TestLED14_MicOpensConfigChangedFirstLoad`,
`TestLED14_RejectedButtonPressedMuteMode`,
`TestLED14_RejectedButtonPressedHoldToTalk`,
`TestLED14_RejectedButtonReleasedCough`, `TestLED14_RejectedConfigChanged`,
`TestLED14_RejectedConfigChangedMultiColumn`,
`TestLED14_RejectedConfigChangedRenamedUnavailable` and
`TestLED14_RejectedIgnoredEntries` in `internal/mixer/micopen_test.go`;
`TestLED14_ReloadMutesMatchHandle`,
`TestLED14_ReloadMutesHoldToTalkSwitch`,
`TestLED14_ReloadMutesExcludeControllerRelease` and
`TestLED14_MicOpensAndReloadMutesOtherEvents` in
`internal/mixer/reloadmutes_test.go`; `TestLED14_MuteModeUnmuteRejectedImmediately`,
`TestLED14_HoldToTalkPressRejectedLeavesNoHeldState`,
`TestLED14_CoughSReleaseRejectedLatchesMute`,
`TestLED14_CoughWithMPressDuringFaultStillGatesSRelease`,
`TestLED14_MicOpenRejectedComesBeforeTheLog`,
`TestLED14_RejectedOpenTriggersOneDrawAndOpensTheFault`,
`TestLED14_DirectWriteDuringBackoff`,
`TestLED14_RecoveryOpensNothingSpontaneously`,
`TestLED14_UnplugErrorsAreNoLEDFault`,
`TestLED14_UnplugOnDeliberateMPressDropsThePress`,
`TestLED14_ReloadOpeningsAreGatedWhileConnected`,
`TestLED14_RejectedOpenNeverStartsTalkOver`,
`TestLED14_MultiColumnReloadPartialRejection`,
`TestLED14_MixedErrorReloadKeepsEarlierRejection`,
`TestLED14_ReloadNotGatedWhileDisconnectedOrReleased`,
`TestLED14_ReloadRemovingTheMicIsNotGated`, `TestLED14_NeverGatedActions`,
`TestLED14_NonReleaseCoughEndingsAreNotGated` and `TestLED14_RandomPlays` in
`internal/service/led_mic_gate_test.go`;
`TestLED14_ReloadMuteDoesNotWaitOnAnotherColumnsMOnWrite` in
`internal/service/led_mic_gate_reload_test.go` (`make check`).

No manual case exists: the gate needs a failed direct M-on write, and we know no
safe way for a person to make a connected controller refuse LED writes. See
[TC-LED-004](led.md#tc-led-004--a-detected-led-write-fault-warns-after-2-seconds-on-both-surfaces-and-clears-on-recovery)
for the fault itself and
[Testing](../testing.md#led-write-fault-and-microphone-open-gate) for the full
list of automated coverage.

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-INPUT-006 — A refused microphone mute stays visible and is retried

Covers: INPUT-03, INPUT-07, LED-04, MUTE-07, SVC-04, SVC-07 · [ADR 0049](../../adr/0049-confirm-input-mute.md)
Config: none (Go test)
Type: Automated
Scope: release

A live audio server cannot be made to refuse a mute write on demand, so this case is
automated only. The tests imitate the refusal and check that M8 stays lit while the
mute is unconfirmed, that retries back off and stop on confirmation, ownership or
mode changes, that a refused restore of a new microphone's mute is retried by the
mixer's backoff alone, as is a refused M write of the mixer's, that a refused restore
of its volume does not skip the mute restore, light M8 by itself or end the
connection, that a restore lost with the connection sends nothing more on it and
keeps M8 lit until the reconnect, also when it was due on a change notification or
answered while disconnected, while a lost volume restore with no mute due lights
nothing, that a refused write
does not hide an outside change or Apptrol's own earlier echo, and that
shutdown asks once more for an unconfirmed mute that is still wanted, also one
reported just as Apptrol stops. A cough held
at shutdown ends first, so its refused mute gets one unmute instead, and an unmute
that fails is logged as leaving the microphone muted, not live.

Automated: `TestSVC09_StaleResyncCannotStartLEDFault`,
`TestOSD12_UnmuteAfterRefusedMicMute`, `TestSVC04_MicTimeoutWaitsForResync`,
`TestOSD12_RefusedMicOpenIsNeverShownLive`,
`TestLED04_KeepDeviceDuringResyncReportsDueMute`,
`TestINPUT03_ReleaseRetriesARefusedMuteWithCappedBackoff`,
`TestINPUT03_RefusedGuardRestoreIsRetried`, `TestINPUT03_RefusedGuardRestoreOnNotificationIsReported`,
`TestINPUT03_RefusedVolumeRestoreStillRestoresMute`,
`TestINPUT03_RefusedGuardMuteIsLeftToTheMixerBackoff`,
`TestINPUT03_FailedGuardVolumeRestoreIsNotAnUnconfirmedMute`,
`TestINPUT03_RefusedMixerMuteIsLeftToTheMixerBackoff`,
`TestINPUT03_RefusedVolumeAfterARefusedGuardMuteKeepsTheSession`,
`TestINPUT03_StaleMuteResultDoesNotScheduleAWrite`,
`TestINPUT03_ShutdownAsksAgainForAnUnconfirmedUserMute`,
`TestINPUT07_ShutdownDuringARefusedCoughOnlyUnmutes`,
`TestINPUT09_AnOldMuteRetryDoesNotSurviveOwnershipOrModeChanges`,
`TestINPUT09_MovingAKnobInputEndsItsOldMuteRetry`,
`TestLED04_UnconfirmedMuteShowsTheMicrophoneMayBeLive`,
`TestLED04_LostGuardRestoreOnNotificationReportsTheMute`,
`TestLED04_SessionSendsALostMuteBeforeItEnds`,
`TestLED04_KeepDeviceWhileDisconnectedReportsADueMute`,
`TestMUTE07_ARefusedInputMuteDoesNotHideAnOutsideChange`,
`TestMUTE07_ARefusedInputMuteKeepsAnEarlierEcho`,
`TestSVC04_ReconnectReappliesAnUnconfirmedMicMute`,
`TestSVC04_GuardLeavesALostConnectionToTheReconnect`,
`TestSVC04_LostGuardRestoreKeepsMLitUntilTheReconnect`,
`TestSVC04_FailedOutputDefenseSendsNoEvents`,
`TestSVC07_ShutdownCoversAQueuedUnconfirmedMicMute`,
`TestSVC07_ShutdownRetriesARefusedFinalMicMute`, and
`TestSVC07_AFailedFinalUnmuteIsNotCalledLive`.

**Result:** Pass / Fail / Blocked
**Notes:**
