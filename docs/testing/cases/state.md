# State test cases

What Apptrol keeps across restarts and reloads: the live configuration reload, protection
against an invalid configuration, saved mute and solo, recovery after a PipeWire restart,
and the structured log format ([CFG-06, CFG-07](../../requirements.md#48-configuration),
[STATE-03, STATE-04, STATE-08](../../requirements.md#47-state),
[SVC-04](../../requirements.md#410-service-and-runtime), [LOG-01 to LOG-16](../../requirements.md#49-logging),
LED-07).

### TC-STATE-001 — Reload, invalid-config protection, saved mute/solo, PipeWire restart and the log format hold together

Covers: CFG-06, CFG-07, STATE-03, STATE-04, STATE-08, SVC-04, LED-07, LOG-01..LOG-16 · Phase 1
Config: two-apps, broken
Type: Manual
Scope: release
Was: H-15, H-16, H-17, H-18, H-19, H-48

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone both` (tone A on slider 1, tone B
  on slider 2)
- [ ] Edit the configuration and save it: move tone A to slider 2 (swap the assignments)
- [ ] Save an invalid configuration (e.g. add `knob3 = "nothing"` under
  `[layouts.default]`), then remove it again
- [ ] Press M1 (mute tone A), press S2 (solo tone B), then
  `systemctl --user restart apptrol`
- [ ] With tone A muted and tone B soloed, run
  `systemctl --user restart pipewire pipewire-pulse` while Apptrol runs
- [ ] Move a few sliders and press M1 again; put an error into the configuration, save, and
  restart Apptrol twice; then fix the error and save
- [ ] Read the journal and the log file after all of the above

**See & Hear**
- [ ] After the save: the new assignment works without a restart; only tone B is heard on
  slider 2's new app
- [ ] With the invalid file: the old configuration keeps working; after fixing, the reload
  works again
- [ ] After the restart: tone A stays muted (M1 lit) and only tone B is audible (S2 lit) —
  the saved mute and solo are restored
- [ ] After the PipeWire restart: volumes, mutes and the solo are re-applied to every stream
  that comes back, and within 2 seconds the LEDs show the same state as before. Some apps
  do not reconnect to a restarted audio server and stay silent until restarted themselves;
  that is outside Apptrol
- [ ] With the error in the file, both starts keep the saved state (same counts as before);
  after the fix, the sliders' volumes and M1's mute are back, M1 lit
- [ ] The log: every line has `apptrol.component`; every error has `error.type`; every
  configuration problem is its own single line; mute and solo lines name the layout,
  control, app and button; levels and formats follow [logging.md](../../logging.md)

**Auto-check**
- [ ] `release-helper.sh mark`, then do one step (e.g. the restart), then
  `release-helper.sh check --expect-log 'configuration reloaded|invalid configuration; waiting for a valid one|saved state applied|saved state kept until a valid configuration is loaded|lost the connection to the audio server|controller connected' --stream apptrol-test-a --stream apptrol-test-b` →
  each step's records are in the window, the two streams report their mute/volume state,
  and no `ERROR` is in the window (unless the step was the invalid config:
  `--allow-errors` then)

**Result:** Pass / Fail / Blocked
**Notes:** The `broken` fixture holds the invalid file for the protection steps.
