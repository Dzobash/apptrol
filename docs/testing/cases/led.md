# LED test cases

What the controller's LEDs show ([LED-01 to LED-12](../../requirements.md#45-led-feedback)). The
per-column rules (LED-01, LED-02, LED-04, LED-06) are checked inside the area cases that
change the state; this file covers the LEDs as a whole after the computer wakes up and
the problem patterns (running lights).

### TC-LED-001 — Waking from suspend or hibernate resends every LED within 5 seconds

Covers: LED-09 · Phase 1.5
Config: full-layout
Type: Manual
Scope: release
Was: H-44

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout` (silent; the microphone is on
  slider 8 with `m8 = hold_to_talk`, so S8 and R8 are lit and M8 is dark)
- [ ] Press M1, so M1, S8 and R8 are lit
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Run `systemctl suspend`, wait a minute, wake the computer, and look at the controller
  before touching it (the lock screen is still up). Repeat with `systemctl hibernate` if
  hibernation is set up

**See & Hear**
- [ ] Within about 5 seconds of waking up, M1, S8 and R8 are lit again without pressing
  anything

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'system resumed; sending LEDs again' --expect-log 'LEDs sent again after waking up' --forbid-log 'controller disconnected'` →
  the resume is logged with `apptrol.component=session` and the re-sent LEDs with
  `apptrol.session.resend` 1, 2 and 3 (debug), and no disconnect is in the window

**Result:** Pass / Fail / Blocked
**Notes:**
### TC-LED-002 — Without a valid configuration a running light crosses S, M and R

Covers: LED-12, LED-05, LED-07, LED-11 · Phase 1.7
Config: broken
Type: Manual + Automated
Scope: release

Test: `TestLED12_NoConfigurationWinsAndEndsWithAValidOne` in
`internal/mixer/problem_test.go` (also: the audio outage under it stays hidden) and
`TestLED12_RunningLightCrossesTheColumnsOnTheGrid` in `internal/leds/driver_test.go`.

```text
tick   0 1 2 3 4 5 6 7 8 9 10 11
col 1  ● ○ ○ ○ ○ ○ ○ ○ ○ ○ ○  ○      S1, M1 and R1 together
col 2  ○ ● ○ ○ ○ ○ ○ ○ ○ ○ ○  ○
 …
col 8  ○ ○ ○ ○ ○ ○ ○ ● ○ ○ ○  ○      then four dark ticks, and again
```

**Do**
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Apply `docs/testing/apply-fixture.sh broken` (silent; Apptrol restarts with an invalid
  configuration) and watch the controller for a few seconds
- [ ] Replace `"${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"` in place with a valid
  configuration without restarting Apptrol (the same path `apply-fixture.sh` backs up and
  restores; for example
  `cp docs/testing/fixtures/two-apps.toml "${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"`)
  and watch the controller again

**See & Hear**
- [ ] With `broken`: at once, a light runs from column 1 to column 8, with S, M and R of a
  column lit together for a tenth of a second, then a short dark pause (about 1.2 s per
  pass); ▶, ● and Cycle stay dark
- [ ] After reloading the valid configuration in place (same Apptrol process): the light
  stops at once and the LEDs show the normal state (all dark with no solo, mute or playing
  app)

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --allow-errors --expect-log 'problem pattern started apptrol\.component=mixer apptrol\.problem=config_invalid apptrol\.led_pattern=running_light_smr' --expect-log 'problem pattern ended apptrol\.component=mixer apptrol\.problem=config_invalid'` →
  `problem pattern started` with `apptrol.problem=config_invalid` and
  `apptrol.led_pattern=running_light_smr`, then `problem pattern ended` with
  `apptrol.problem=config_invalid` (`--allow-errors` covers the deliberate
  `config_invalid` error log from `broken`). The helper only reports that each record
  appears at least once: count them in the journal by eye, exactly one
  `problem pattern started` and one `problem pattern ended`, the start before the end

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-LED-003 — Two seconds without the audio server run a light on M and R, never on the microphone

Covers: LED-12, LED-04, LED-07, LED-11 · Phase 1.7
Config: full-layout
Type: Manual + Automated
Scope: release

Test: `TestLED12_AudioOutageRunsMAndRAfterTheWait`,
`TestLED12_SnapshotWithinTheWaitShowsNothing` and
`TestLED12_NoColumnWithInputsOnEverySlider` in `internal/mixer/problem_test.go`;
`TestLED12_AudioOutageRunsTheLightAfterTwoSeconds` in
`internal/service/led_problem_test.go`.

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh full-layout` (silent; the microphone is on
  slider 8 with `m8 = hold_to_talk`, so S8 and R8 are lit and M8 is dark), press M1 so M1
  is lit, and run `docs/testing/release-helper.sh mark`
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`, watch the
  controller for about 10 seconds, then run
  `systemctl --user start pipewire-pulse.socket pipewire-pulse.service` and watch the
  controller before recreating the virtual microphone
- [ ] Stopping `pipewire-pulse` discards runtime `pactl` modules (including
  `apptrol-test-mic`); recreate the virtual microphone in place without restarting
  Apptrol (keeping `apply-fixture.sh --restore` clean):
  ```bash
  {
    pactl load-module module-null-sink sink_name=apptrol-test-mic-sink
    pactl load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic
  } >"$XDG_RUNTIME_DIR/apptrol-test/modules"
  ```
- [ ] Run the main-window auto-check below before the quick restart
- [ ] Run `docs/testing/release-helper.sh mark` (a separate window for the short restart),
  then run `systemctl --user restart pipewire-pulse.service`, watch the controller, and
  recreate `apptrol-test-mic` again with the same command block above so the fixture stays
  intact

**See & Hear**
- [ ] After the stop: on column 8, S8 and R8 stay lit and M8 stays dark (LED-04 keeps
  today's rule: the microphone remains muted); on columns 1 to 7 nothing changes for
  about 2 seconds, then a light runs from column 1 to column 7 on M and R only (S1 to
  S7 stay dark, M1 takes part like the others)
- [ ] After `pipewire-pulse` starts again (before recreating `apptrol-test-mic`): within a
  few seconds the running light stops and M1 is lit again; M8 stays dark while
  `apptrol-test-mic` is missing (`no input device matches`, LED-04)
- [ ] After recreating `apptrol-test-mic` in place: Apptrol matches it and reapplies the
  `hold_to_talk` mute; M8 stays dark
- [ ] After the quick restart (back within 2 seconds): no running light shows on columns
  1 to 7; M8 stays dark throughout

**Auto-check**
- [ ] Main outage window (before the second `mark`):
  `docs/testing/release-helper.sh check --allow-errors --expect-log 'problem pattern started apptrol\.component=mixer apptrol\.problem=audio_server_lost apptrol\.led_pattern=running_light_mr' --expect-log 'problem pattern ended apptrol\.component=mixer apptrol\.problem=audio_server_lost'` →
  `problem pattern started` with `apptrol.problem=audio_server_lost` and
  `apptrol.led_pattern=running_light_mr`, then `problem pattern ended`; the
  loss itself is logged as `audio_connection_lost` (`--allow-errors` covers the
  deliberate audio-server disconnect errors). The helper only reports that each
  record appears at least once: count them in the journal by eye, exactly one
  `problem pattern started` and one `problem pattern ended`, the start before the end
- [ ] Short-restart window (after the second `mark`):
  `docs/testing/release-helper.sh check --allow-errors --forbid-log 'problem pattern started apptrol\.component=mixer apptrol\.problem=audio_server_lost apptrol\.led_pattern=running_light_mr'` →
  no premature `problem pattern started` for the lost audio server appears during
  the quick restart (the pattern names the product's own record with its
  attributes, as in the main-outage window above, so an unrelated record that
  merely contains these words does not fail the check)

### TC-LED-004 — A detected LED write fault warns after 2 seconds on both surfaces and clears on recovery

Covers: LED-13 · Phase 1.7
Config: none (Go test)
Type: Automated
Scope: release

Test: `TestLED13_IsUnplug` in `internal/controller/rawmidi/rawmidi_test.go`;
`TestLED13_DrawReportsWhatBecameOfTheFrame` in `internal/leds/driver_test.go`;
`TestLED13_OSD31_TRAY02_BothWarnAfterTwoSecondsAndStopTogether`,
`TestLED13_RecoveryBeforeTwoSecondsShowsNothing`,
`TestLED13_OSD31_AFrameCrossingTwoSecondsKeepsItsWarning`,
`TestLED13_TieWithFailedWriteKeepsWarning`,
`TestLED13_TieSuccessThenStalledWriteKeepsWarning`,
`TestLED13_TieSuccessThenFailedWriteKeepsWarning`,
`TestLED13_TieCompletingFullFrameShowsNoWarning`,
`TestLED13_DirectWriteSuppliesMissingLightThenEmptyDrawClearsFault`,
`TestLED13_LED14_TieOnDirectMicOpenWriteKeepsWarning`,
`TestLED13_TieFollowedByDisconnectEndsFault`,
`TestLED13_ASkippedDrawClearsNothing`, `TestLED13_APartialFrameClearsNothing`,
`TestLED13_AnUnplugErrorOpensNoFault`,
`TestLED13_DisconnectReleaseAndStopEndTheFault`,
`TestLED13_UnpluggedAndBackAtOnceIsANewStart` and `TestLED13_RandomPlays` in
`internal/service/led_fault_test.go` (`make check`).

No manual case exists: we know no safe way for a person to make a connected
controller refuse LED writes without unplugging it, and nobody has seen this
fault on real hardware. Unplugging does not cause it (it supersedes the fault
with `Controller not connected`), and neither does LED mode `Internal`. See
[Testing](../testing.md#led-write-fault-and-microphone-open-gate) for the full
list of automated coverage.
