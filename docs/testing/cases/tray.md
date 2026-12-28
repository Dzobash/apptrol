# Status tray icon test cases

The status tray icon of [ADR 0053](../../adr/0053-status-tray-icon.md) and
[TRAY-01 to TRAY-07](../../requirements.md#416-status-tray-icon-phase-17): what the icon in
the desktop panel shows on KDE Plasma and on GNOME. "The warning icon" and "the problem
icon" name the two non-normal levels; their drawing is not described here. The cases run on
the desktop with the controller (KDE Plasma) and in a GNOME virtual machine, against the
candidate package. Stopping the audio server in these cases means
`systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`: stopping
`pipewire-pulse` alone does not last, because systemd's socket activation starts it again
as soon as Apptrol reconnects. Stopping the audio server also drops the fixture's
runtime `pactl` modules — the test tones and the virtual microphone (`apptrol-test-mic`)
— while the fixture's module file keeps their old IDs, so a later fixture would skip
the microphone and `--restore` could unload other modules. Every case that stops the
audio server therefore recreates the microphone in place with the step of
[TC-LED-003](led.md#tc-led-003--two-seconds-without-the-audio-server-run-a-light-on-m-and-r-never-on-the-microphone)
in `led.md`, which also writes the fresh module IDs into the file.

### TC-TRAY-001 — Starting on KDE Plasma shows the normal icon with the tooltip "Running"; clicking it does nothing; a panel restart brings it back

Covers: TRAY-01, TRAY-03, TRAY-05, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps`
- [ ] Run `systemctl --user stop apptrol`
- [ ] Run `docs/testing/release-helper.sh mark` — after the old service has stopped, so the check below reads only the records of the restarted one
- [ ] Run `systemctl --user start apptrol`
- [ ] Look at the system tray in the panel
- [ ] Hover the mouse over the Apptrol icon
- [ ] Left-click the Apptrol icon
- [ ] Right-click the Apptrol icon
- [ ] Middle-click the Apptrol icon
- [ ] Scroll the mouse wheel over the Apptrol icon
- [ ] Run `systemctl --user restart plasma-plasmashell.service` and wait for the panel to come back

**See & Hear**
- [ ] The panel shows the normal icon
- [ ] The tooltip reads `Running`
- [ ] Nothing happens for any click or scroll: no menu, no window, no other change
- [ ] After the panel restart the normal icon is back

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep 'tray icon'` → exactly one record, `tray icon registered` (debug), and no `tray icon level changed` record at all (the first level at startup is not logged); a panel restart does not change the watcher's owner, so there is no second registration

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-002 — A controller that is missing at start shows the warning icon only after 5 seconds; plugging it in returns the normal icon

Covers: TRAY-02, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Unplug the controller
- [ ] Run `systemctl --user stop apptrol`
- [ ] Run `docs/testing/release-helper.sh mark` — between the two services, so the check below reads only the restarted one
- [ ] Run `systemctl --user start apptrol`
- [ ] Watch the system tray from the moment Apptrol starts
- [ ] Wait until the warning icon appears (after about 5 seconds)
- [ ] Hover over the tray icon
- [ ] Plug the controller back in

**See & Hear**
- [ ] For the first about 5 seconds the normal icon is shown (the controller grace runs)
- [ ] After about 5 seconds the warning icon appears; hovering shows the tooltip `Controller not connected`
- [ ] After plugging the controller in, the normal icon returns and the tooltip reads `Running` again

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'Apptrol starting|controller connected|tray icon level changed' | grep -v 'status line sent'` → exactly four records, in this order: `Apptrol starting`, `apptrol.tray.level=warning` with `apptrol.tray.reason=controller_missing`, `controller connected`, `apptrol.tray.level=ok` with `apptrol.tray.reason=none`; compare the wall-clock times: the warning record must be about 5 seconds after `Apptrol starting` (the grace), and the ok record after `controller connected`

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-003 — Unplugging the controller while Apptrol runs shows the warning icon at once

Covers: TRAY-02, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in, so the normal icon shows
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Unplug the controller
- [ ] Look at the tray
- [ ] Hover over the tray icon
- [ ] Plug the controller back in

**See & Hear**
- [ ] The warning icon appears at once, with no 5-second wait; hovering shows `Controller not connected`
- [ ] After replugging, the normal icon returns and the tooltip reads `Running`

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'controller disconnected|controller connected|tray icon level changed' | grep -v 'status line sent'` → exactly two level records, in this order: `apptrol.tray.level=warning` with `apptrol.tray.reason=controller_missing` within a second of `controller disconnected`, then `apptrol.tray.level=ok` with `apptrol.tray.reason=none` after `controller connected`

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-004 — A rejected configuration reload shows the warning icon until a good reload succeeds

Covers: TRAY-02, TRAY-03, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone both` with the controller plugged in
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Edit `"${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"`: add `knob3 = "nothing"` under `[layouts.default]` and save
- [ ] Move slider 1: the tone behind it still changes, as the previous configuration runs (CFG-07)
- [ ] Hover over the tray icon
- [ ] Remove the line and save
- [ ] Hover over the tray icon again
- [ ] Move the configuration file away, to a unique temporary folder whose path the command prints — never to a fixed `.bak` name, which could overwrite a backup of yours:
  ```bash
  bak="$(mktemp -d)" && echo "moved to $bak" && \
  mv "${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml" "$bak/config.toml"
  ```
- [ ] Hover over the tray icon
- [ ] Put it back from that folder:
  ```bash
  mv "<the printed folder>/config.toml" "${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"
  ```
- [ ] Hover over the tray icon again

**See & Hear**
- [ ] After the bad save, the warning icon appears and the tooltip reads `Configuration reload rejected; previous configuration active`; the sliders still work with the previous configuration
- [ ] After the good save, the normal icon returns and the tooltip reads `Running`
- [ ] After the file is removed, the warning icon appears again with the same tooltip — a removed file is a rejected reload too
- [ ] After the file is back, the normal icon returns and the tooltip reads `Running`

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'configuration reloaded|configuration file was removed|changed configuration is invalid|tray icon level changed'` → the reload records `the changed configuration is invalid`, `the configuration file was removed; keeping the current settings` and `configuration reloaded` alternate, and the level records are in this order: `warning`/`reload_rejected`, `ok`/`none`, `warning`/`reload_rejected`, `ok`/`none`

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-005 — Starting with no valid configuration shows the problem icon; correcting the file in place returns the normal icon

Covers: TRAY-02, TRAY-03, TRAY-07 · Phase 1.7
Config: broken
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh broken` (invalid on purpose)
- [ ] Run `systemctl --user stop apptrol`
- [ ] Run `docs/testing/release-helper.sh mark` — between the two services, so the check below reads only the restarted one
- [ ] Run `systemctl --user start apptrol`
- [ ] Look at the system tray
- [ ] Hover over the Apptrol icon
- [ ] Correct the file in place without a restart: run
  `cp docs/testing/fixtures/two-apps.toml "${XDG_CONFIG_HOME:-$HOME/.config}/apptrol/config.toml"` while Apptrol runs (the running service reloads the file on save; `apply-fixture.sh` cannot be used here because it stops and starts the service). `apply-fixture.sh --restore` still works afterwards: the first apply saved your own `config.toml` as `config.toml.before-test`
- [ ] Wait a few seconds
- [ ] Hover over the tray icon again

**See & Hear**
- [ ] The problem icon is shown and the tooltip reads `No valid configuration`
- [ ] After the in-place correction, with no restart, the normal icon is back and the tooltip reads `Running`

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'Apptrol starting|configuration reloaded|tray icon level changed'` → exactly three records, in this order: `Apptrol starting`, `configuration reloaded`, one level record: `apptrol.tray.level=ok` with `apptrol.tray.reason=none`, after `configuration reloaded`; the problem level at startup is the first level, so it is never logged

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-006 — A stopped audio server shows the problem icon after about 2 seconds, and the normal icon returns when the server returns

Covers: TRAY-02, TRAY-03, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service` (to go back, run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`)
- [ ] Wait 3 seconds
- [ ] Hover over the tray icon
- [ ] Run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
- [ ] Recreate the virtual microphone in place, as the header says:
  ```bash
  {
    pactl load-module module-null-sink sink_name=apptrol-test-mic-sink
    pactl load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic
  } >"$XDG_RUNTIME_DIR/apptrol-test/modules"
  ```
- [ ] Wait a few seconds
- [ ] Hover over the tray icon again

**See & Hear**
- [ ] Within about 2 seconds the problem icon appears and the tooltip reads `Audio server not reachable`
- [ ] When the audio server is back, the normal icon returns and the tooltip reads `Running`

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'lost the connection to the audio server|tray icon level changed'` → the ERROR `lost the connection to the audio server; reconnecting` is expected while the server is down; exactly two level records, in this order: `apptrol.tray.level=problem` with `apptrol.tray.reason=audio_outage` about 2 seconds after that ERROR, then `apptrol.tray.level=ok` with `apptrol.tray.reason=none` after the server is back

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-007 — With a problem and a warning at once, the tooltip lists the problem line first

Covers: TRAY-03, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`
- [ ] Wait 3 seconds, so the problem icon is shown first
- [ ] Unplug the controller
- [ ] Hover over the tray icon
- [ ] Run `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'lost the connection to the audio server|tray icon level changed'` → so far exactly one level record, the problem one, is there
- [ ] To go back: run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
- [ ] Recreate the virtual microphone in place, as the header says:
  ```bash
  {
    pactl load-module module-null-sink sink_name=apptrol-test-mic-sink
    pactl load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic
  } >"$XDG_RUNTIME_DIR/apptrol-test/modules"
  ```
- [ ] Wait until the warning icon shows (reconnecting to the audio server can take up to 5 seconds)
- [ ] Plug the controller back in

**See & Hear**
- [ ] The problem icon is shown (the problem wins over the warning)
- [ ] The tooltip has two lines, in this order: `Audio server not reachable`, then `Controller not connected`

**Auto-check**
- [ ] After restoring, `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'lost the connection to the audio server|tray icon level changed'` → exactly three level records, in this order: `apptrol.tray.level=problem` with `apptrol.tray.reason=audio_outage` (the unplugged controller joins the same level, so no second record), then `apptrol.tray.level=warning` with `apptrol.tray.reason=controller_missing` when the audio server returns, then `apptrol.tray.level=ok` with `apptrol.tray.reason=none` when the controller is back

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-008 — The warning icon and the problem icon are told apart by shape at the panel's normal icon size, on a light and on a dark theme

Covers: TRAY-04 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in
- [ ] Unplug the controller, so the warning icon shows
- [ ] Look at the warning icon in the panel at its normal size
- [ ] In KDE System Settings, switch the theme to the dark variant
- [ ] Look at the warning icon again
- [ ] Switch the theme to the light variant
- [ ] Look at the warning icon again
- [ ] Plug the controller back in
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`, so the problem icon shows
- [ ] Look at the problem icon at the panel's normal size on the light theme
- [ ] Switch the theme to the dark variant
- [ ] Look at the problem icon again
- [ ] Run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
- [ ] Recreate the virtual microphone in place, as the header says:
  ```bash
  {
    pactl load-module module-null-sink sink_name=apptrol-test-mic-sink
    pactl load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic
  } >"$XDG_RUNTIME_DIR/apptrol-test/modules"
  ```
- [ ] Switch the theme back to the one you started with

**See & Hear**
- [ ] On both themes, at the panel's normal icon size, the warning icon and the problem icon are told apart by their shape, not only by colour

**Auto-check**
- [ ] none — this case is about what is seen, not logged

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-009 — On GNOME, the icon with the AppIndicator extension, and nothing breaks without it

Covers: TRAY-01, TRAY-05, TRAY-07 · Phase 1.7
Config: minimal
Type: Manual
Scope: release

**Do**
- [ ] In the GNOME virtual machine, apply `docs/testing/apply-fixture.sh minimal --tone a` (the virtual machine needs mpv installed; the fixture refuses to start the tone without it)
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] With the AppIndicator extension installed, open the Extensions app, turn the extension on explicitly and note its name and version (so the first half runs with it, whatever its state was)
- [ ] Run `systemctl --user restart apptrol`
- [ ] Look at the top bar. If the controller is not attached to the virtual machine, the icon may show as the warning icon after the 5-second grace — record which icon appears
- [ ] Run `systemctl --user stop apptrol` — first, so the running Apptrol does not log the extension going away
- [ ] Turn the extension off (or test in a GNOME session without it)
- [ ] Run `docs/testing/release-helper.sh mark` — the records of the second half start here, so the new start's own `tray icon waits` line is counted alone
- [ ] Run `systemctl --user start apptrol`
- [ ] Run `systemctl --user status apptrol`
- [ ] If the controller is attached to the virtual machine: move slider 1, then press M1
- [ ] Do the Auto-check below now, before the two steps that restore your setup
- [ ] Restore the extension's original state (on or off, as you found it)
- [ ] In the virtual machine, run `docs/testing/apply-fixture.sh --restore` → your own configuration is back and the test tone stops

**See & Hear**
- [ ] With the extension: record in Notes whether the icon appears in the top bar at all (a menu-less icon may not show — this is unknown today) and the extension's version; GNOME shows no tooltip for tray icons
- [ ] Without the extension: `systemctl --user status apptrol` still shows the service active (running), and nothing breaks
- [ ] With the controller attached: slider 1 changes the volume of Test tone A, and M1 lights up

**Auto-check**
- [ ] Without the extension: `docs/testing/release-helper.sh check --expect-log 'no status notifier watcher; tray icon waits'` → the record appears at least once; then count it by eye: `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -c 'no status notifier watcher; tray icon waits'` → exactly 1 (for the restart without the extension; the first half, with the extension, logged none)
- [ ] Without the extension: `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep ERROR` → no `ERROR` (a mark is a journal cursor, not a time, so `--after-cursor` reads it, never `--since`)

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-010 — A watcher restart while Apptrol runs brings the icon back

Covers: TRAY-05, TRAY-07 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in, so the normal icon shows
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Run `systemctl --user restart plasma-kded6.service` (`plasma-kded.service` on Plasma 5) — on Plasma the status notifier watcher runs in kded, not in the panel, so this restarts the owner of `org.kde.StatusNotifierWatcher`
- [ ] Wait for kded to come back
- [ ] Look at the system tray

**See & Hear**
- [ ] After the watcher restart the normal icon is back: Apptrol registered with the new watcher owner

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep 'tray icon registered'` → exactly one record, after the kded restart (debug): the new watcher owner is registered with

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-011 — Switching to another user and back shows no warning for a released controller, then the 5-second grace

Covers: TRAY-02, SVC-09, TRAY-07 · Phase 1.7
Config: minimal
Type: Manual
Scope: release

**Do**
- [ ] A second user account exists; otherwise mark this case blocked
- [ ] Apply `docs/testing/apply-fixture.sh minimal --tone a` with the controller plugged in, so the normal icon shows *(when following [journeys.md](../journeys.md) Pass 4, the combined Switch-User pass has already applied this fixture: do not apply it again, which would restart Apptrol and the tones in the middle of the pass)*
- [ ] Run `docs/testing/release-helper.sh mark`
- [ ] Choose *Switch user* and log in as the second user
- [ ] Choose *Switch user* again and log in as yourself
- [ ] Watch the system tray from the moment you are back

**See & Hear**
- [ ] While the other user is in front, no warning icon appears for the released controller (a released controller is not a warning)
- [ ] After you are back, the normal icon shows; if the controller is not taken back at once, the warning icon appears only after about 5 seconds (the grace), and the normal icon returns when the controller connects

**Auto-check**
- [ ] `journalctl --user -u apptrol --after-cursor "$(cat "$XDG_RUNTIME_DIR/apptrol-test/cursor")" -o short-precise | grep -E 'another user is in front; releasing the controller|this user is in front again; taking the controller|tray icon level changed'` → no `warning`/`controller_missing` level record between the two "in front" records; any level record after `this user is in front again; taking the controller` comes only about 5 seconds later (the grace) and is followed by `apptrol.tray.level=ok` with `apptrol.tray.reason=none` on the real connect

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-012 — A detected LED write fault shows the warning icon with its own tooltip line, superseded by disconnect

Covers: TRAY-02, TRAY-03, TRAY-07 · Phase 1.7
Config: none (Go test)
Type: Automated
Scope: release

Test: `TestLED13_OSD31_TRAY02_BothWarnAfterTwoSecondsAndStopTogether`,
`TestLED13_TieFollowedByDisconnectEndsFault`,
`TestLED13_DisconnectReleaseAndStopEndTheFault` and
`TestLED13_AnUnplugErrorOpensNoFault` in
`internal/service/led_fault_test.go` (`make check`).

No manual case exists: the tray line needs a detected LED write fault, and we
know no safe way for a person to make a connected controller refuse LED writes.
See [TC-LED-004](led.md#tc-led-004--a-detected-led-write-fault-warns-after-2-seconds-on-both-surfaces-and-clears-on-recovery)
for the fault itself and
[Testing](../testing.md#led-write-fault-and-microphone-open-gate) for the full
list of automated coverage.
