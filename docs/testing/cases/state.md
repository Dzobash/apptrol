# State test cases

What Apptrol keeps across restarts and reloads: the live configuration reload, protection
against an invalid configuration, saved mute and solo, recovery after a PipeWire restart,
and the structured log format ([CFG-06, CFG-07](../../requirements.md#48-configuration),
[STATE-03, STATE-04, STATE-08](../../requirements.md#47-state),
[SVC-04](../../requirements.md#410-service-and-runtime), [LOG-01 to LOG-16](../../requirements.md#49-logging),
LED-07).

### TC-STATE-001 — Reload, invalid-config protection, saved mute/solo, PipeWire restart and the log format hold together

Covers: CFG-06, CFG-07, STATE-03, STATE-04, STATE-08, SVC-04, LED-07, LOG-01..LOG-16 · Phase 1
Config: two-apps, full-layout
Type: Manual
Scope: release
Was: H-15, H-16, H-17, H-18, H-19, H-48

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone both` (tone A on slider 1, tone B
  on slider 2)
- [ ] Edit `~/.config/apptrol/config.toml` in place and save: swap `slider1` and `slider2`
  (now slider 1 controls tone B, slider 2 controls tone A)
- [ ] Save an invalid configuration in place (e.g. add `knob3 = "nothing"` under
  `[layouts.default]`), verify old controls still work, then remove that line and save
- [ ] Press M1 (mutes tone B on slider 1), press S2 (solos tone A on slider 2), then run
  `systemctl --user restart apptrol`
- [ ] With tone B muted (M1) and tone A soloed (S2), run
  `systemctl --user restart pipewire pipewire-pulse` while Apptrol runs
- [ ] End solo (S2), move sliders 1 and 2 and keep M1 lit; edit `config.toml` in place to
  put `knob3 = "nothing"` back (do not run `apply-fixture.sh broken`, which clears
  `state.json`), save, and restart Apptrol twice (`systemctl --user restart apptrol`);
  then remove the error line and save
- [ ] Check the journal records from the steps above, and inspect
  `~/.local/state/apptrol/apptrol-test.log` once `full-layout` (which enables `[log.file]`)
  is active in Pass 1

**See & Hear**
- [ ] After swapping assignments: slider 2 now controls tone A and slider 1 controls tone B
  without a restart; both tones stay audible
- [ ] With the invalid file: the old configuration keeps working; after removing the bad
  line, reload works again
- [ ] After the restart: tone B stays muted (M1 lit) and only tone A is audible (S2 lit) —
  the saved mute and solo are restored
- [ ] After the PipeWire restart: volumes, mutes and the solo are re-applied to every stream
  that comes back, and within 2 seconds the LEDs show the same state as before. Some apps
  do not reconnect to a restarted audio server and stay silent until restarted themselves;
  that is outside Apptrol
- [ ] With the invalid file across two restarts: both starts keep the saved state (same
  counts as before); after fixing the error and saving, the sliders' volumes and M1's mute
  are back, M1 lit
- [ ] The journal and `full-layout`'s log file: every line has `apptrol.component`; every
  error has `error.type`; every configuration problem is its own single line; mute and solo
  lines name the layout, control, app and button; levels and formats follow
  [logging.md](../../logging.md)

**Auto-check**
- [ ] Around the live reload: `docs/testing/release-helper.sh mark`, swap assignments and
  save, then `docs/testing/release-helper.sh check --expect-log 'configuration reloaded'`
- [ ] Around the invalid-config double restart + fix: `docs/testing/release-helper.sh mark`,
  do the two restarts and fix, then
  `docs/testing/release-helper.sh check --allow-errors --expect-log 'invalid configuration; waiting for a valid one' --expect-log 'saved state kept until a valid configuration is loaded' --expect-log 'saved state applied' --stream apptrol-test-a --stream apptrol-test-b`
- [ ] Around the PipeWire restart: `docs/testing/release-helper.sh mark`, restart PipeWire,
  then `docs/testing/release-helper.sh check --allow-errors --expect-log 'lost the connection to the audio server' --expect-log '^[^"]*apptrol(\[[0-9]+\])?: (DEBUG|INFO|WARN|ERROR) connected to the audio server( [a-z.]+=|$)|(^| )msg="connected to the audio server"( |$)'` →
  the reconnect is matched on the full log message — the record at the start of the journal
  line (text format) or the message field (logfmt) — so neither the `not connected` error
  text nor a message-like value inside an attribute can satisfy it (#342)

**Result:** Pass / Fail / Blocked
**Notes:** Edit `config.toml` in place for the `STATE-08` invalid-config restart step; applying a new fixture clears `state.json`.
