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
- [ ] Repeat TC-INPUT-001's setup with `input-default-hold` instead, but apply the fixture
  with a tone: `docs/testing/apply-fixture.sh input-default-hold --tone a` → B default,
  A available, both silent; M8 dark; tone A (slider 1) plays — the fixture is silent by
  default, so the tone must be requested explicitly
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
- [ ] Apply `docs/testing/apply-fixture.sh full-layout --tone a` (tone A on slider 1; the
  virtual microphone `apptrol-test-mic` is on slider 8)
- [ ] Look at column 8, press M8, and speak into the microphone (watch the desktop's
  microphone level or a recording)
- [ ] Hold S8 while speaking, then release
- [ ] In the fixture's configuration set `m8 = { mode = "hold_to_talk" }`, save; speak, then
  hold M8 and speak; then unmute the mic in the desktop's volume applet
- [ ] Set `m8 = { mode = "mute" }` (the default), save; press M8, then hold and release S8
  (cough)
- [ ] Set `s8 = { mode = "talk_over" }`, save. With tone A at about 80 %: hold S8; while
  holding, move slider 1 to the middle; release. Repeat with an app whose slider has not
  been moved since it was assigned
- [ ] Set `m8 = { mode = "hold_to_talk", talk_over = true }`, save; hold M8, unplug the
  controller, plug it back in, then stop Apptrol

**See & Hear**
- [ ] Column 8 shows S8, M8 and R8 lit (the input column is recognisable); M8 turns off and
  the mic is muted when M8 is pressed
- [ ] Held S8: the mic is muted only while S8 is held; M8 is off while held and lit after;
  S8 and R8 stay lit
- [ ] `hold_to_talk`: muted (M8 off) until M8 is held; live (M8 lit) while held; the
  applet's unmute is undone
- [ ] Cough in mode `mute`: the mic stays muted throughout and after
- [ ] `talk_over` while held: the apps drop to 25 % in the desktop's volume settings;
  slider 1's move has no effect until release, then tone A is at its new position; an app
  whose slider was never moved is muted while held, and the log says why
- [ ] Hold M8, unplug: the mic is muted and the music back, and the log says the held state
  ended (`controller_disconnected`); after plugging in and stopping Apptrol, the mic is
  still muted

**Auto-check**
- [ ] `release-helper.sh mark`, do one held step, then
  `release-helper.sh check --expect-log 'held state ended|talk-over on|talk-over off' --source apptrol-test-mic --stream apptrol-test-a` →
  the held-state records name their reason, and the source and stream report their mute
  and volume

**Result:** Pass / Fail / Blocked
**Notes:**
