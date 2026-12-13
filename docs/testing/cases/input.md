# Input test cases

Following the server's default microphone (INPUT-09,
[ADR 0038](../../adr/0038-default-output-follows-the-server.md)). Use silent virtual
microphones so changing a default never makes a real microphone live unexpectedly.
Microphone buttons are also covered by the [hardware checklist](../../testing.md#manual-hardware-checklist).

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
- [ ] Repeat TC-INPUT-001's setup with `input-default-hold` instead → B default,
  A available, both silent; M8 dark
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

### TC-INPUT-003 — A refused microphone mute stays visible and is retried

Covers: INPUT-03, INPUT-07, LED-04, MUTE-07, SVC-04, SVC-07 · [ADR 0049](../../adr/0049-confirm-input-mute.md)
Type: Automated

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

Automated: `TestINPUT03_ReleaseRetriesARefusedMuteWithCappedBackoff`,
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
