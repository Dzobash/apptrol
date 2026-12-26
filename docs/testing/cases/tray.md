# Status tray icon test cases

The status tray icon of [ADR 0053](../../adr/0053-status-tray-icon.md) and
[TRAY-01 to TRAY-07](../../requirements.md#416-status-tray-icon): what the icon in the
desktop panel shows on KDE Plasma and on GNOME. "The warning icon" and "the problem icon"
name the two non-normal levels; their drawing is not described here. The cases run on the
desktop with the controller (KDE Plasma) and in a GNOME virtual machine, against the
candidate package. Stopping the audio server in these cases means
`systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`: stopping
`pipewire-pulse` alone does not last, because systemd's socket activation starts it again
as soon as Apptrol reconnects.

### TC-TRAY-001 — Starting on KDE Plasma shows the normal icon with the tooltip "Running"; clicking it does nothing; a panel restart brings it back

Covers: TRAY-01, TRAY-03, TRAY-05 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps`
- [ ] Run `systemctl --user restart apptrol`
- [ ] Look at the system tray in the panel
- [ ] Hover the mouse over the Apptrol icon
- [ ] Click the Apptrol icon
- [ ] Run `systemctl --user restart plasma-plasmashell.service` and wait for the panel to come back

**See & Hear**
- [ ] The panel shows the normal icon
- [ ] The tooltip reads `Running`
- [ ] Nothing happens: no menu, no window, no other change
- [ ] After the panel restart the normal icon is back

**Auto-check**
- [ ] `journalctl --user -u apptrol --since <time before the restart>` → `tray icon registered` appears once (debug), and no `tray icon level changed` record appears at all (the first level at startup is not logged)

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-002 — A controller that is missing at start shows the warning icon only after 5 seconds; plugging it in returns the normal icon

Covers: TRAY-02 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Unplug the controller
- [ ] Run `docs/testing/release-helper.sh mark` and note the time
- [ ] Run `systemctl --user restart apptrol`
- [ ] Watch the system tray from the moment Apptrol starts
- [ ] Wait until the warning icon appears (after about 5 seconds)
- [ ] Hover over the tray icon
- [ ] Plug the controller back in

**See & Hear**
- [ ] For the first about 5 seconds the normal icon is shown (the controller grace runs)
- [ ] After about 5 seconds the warning icon appears; hovering shows the tooltip `Controller not connected`
- [ ] After plugging the controller in, the normal icon returns and the tooltip reads `Running` again

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'tray icon level changed'` → the record has `apptrol.tray.level=warning` and `apptrol.tray.reason=controller_missing`, about 5 seconds after the start, and no `tray icon level changed` record before it

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-003 — Unplugging the controller while Apptrol runs shows the warning icon at once

Covers: TRAY-02 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in, so the normal icon shows
- [ ] Run `docs/testing/release-helper.sh mark` and note the time
- [ ] Unplug the controller
- [ ] Plug the controller back in

**See & Hear**
- [ ] The warning icon appears at once, with no 5-second wait; hovering shows `Controller not connected`
- [ ] After replugging, the normal icon returns and the tooltip reads `Running`

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'tray icon level changed'` → `apptrol.tray.level=warning` with `apptrol.tray.reason=controller_missing` within a second of the unplug, then later `apptrol.tray.level=ok` with `apptrol.tray.reason=none`

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-004 — A rejected configuration reload shows the warning icon until a good reload succeeds

Covers: TRAY-02, TRAY-03 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in
- [ ] Edit `~/.config/apptrol/config.toml`: add `knob3 = "nothing"` under `[layouts.default]` and save. To go back: remove that line again and save
- [ ] Hover over the tray icon
- [ ] Remove the line and save
- [ ] Hover over the tray icon again

**See & Hear**
- [ ] After the bad save, the warning icon appears and the tooltip reads `Configuration reload rejected; previous configuration active`; the sliders still work with the previous configuration
- [ ] After the good save, the normal icon returns and the tooltip reads `Running`

**Auto-check**
- [ ] `journalctl --user -u apptrol --since <time before the bad save> | grep 'tray icon level changed'` → first `apptrol.tray.level=warning` with `apptrol.tray.reason=reload_rejected`, then `apptrol.tray.level=ok` with `apptrol.tray.reason=none`

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-005 — Starting with no valid configuration shows the problem icon

Covers: TRAY-02, TRAY-03 · Phase 1.7
Config: broken
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh broken` (invalid on purpose)
- [ ] Run `systemctl --user restart apptrol`
- [ ] Look at the system tray
- [ ] Hover over the Apptrol icon
- [ ] To go back: apply `docs/testing/apply-fixture.sh two-apps`
- [ ] Run `systemctl --user restart apptrol` again

**See & Hear**
- [ ] The problem icon is shown and the tooltip reads `No valid configuration`
- [ ] After restoring `two-apps` and restarting, the normal icon is back with the tooltip `Running`

**Auto-check**
- [ ] `journalctl --user -u apptrol --since <time before the first restart> | grep 'tray icon level changed'` → `apptrol.tray.level=problem` with `apptrol.tray.reason=no_config`, then `apptrol.tray.level=ok` with `apptrol.tray.reason=none`

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-006 — A stopped audio server shows the problem icon after about 2 seconds, and the normal icon returns when the server returns

Covers: TRAY-02, TRAY-03 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in
- [ ] Run `docs/testing/release-helper.sh mark` and note the time
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service` (to go back, run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`)
- [ ] Wait 3 seconds
- [ ] Hover over the tray icon
- [ ] Run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
- [ ] Wait a few seconds

**See & Hear**
- [ ] Within about 2 seconds the problem icon appears and the tooltip reads `Audio server not reachable`
- [ ] When the audio server is back, the normal icon returns and the tooltip reads `Running`

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'tray icon level changed'` → `apptrol.tray.level=problem` with `apptrol.tray.reason=audio_outage` about 2 seconds after the stop, then `apptrol.tray.level=ok` with `apptrol.tray.reason=none` after the start

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-007 — With a problem and a warning at once, the tooltip lists the problem line first

Covers: TRAY-03 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` with the controller plugged in
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`
- [ ] Wait 3 seconds, so the problem icon is shown first
- [ ] Unplug the controller
- [ ] Hover over the tray icon
- [ ] To go back: run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`
- [ ] Plug the controller back in

**See & Hear**
- [ ] The problem icon is shown (the problem wins over the warning)
- [ ] The tooltip has two lines, in this order: `Audio server not reachable`, then `Controller not connected`

**Auto-check**
- [ ] `journalctl --user -u apptrol --since <time before the stop> | grep 'tray icon level changed'` → only `apptrol.tray.level=problem` with `apptrol.tray.reason=audio_outage` is logged (the second condition joins the same level, so no second record)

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
- [ ] Run `systemctl --user stop pipewire-pulse.socket pipewire-pulse.service`, so the problem icon shows (to go back afterwards, run `systemctl --user start pipewire-pulse.socket pipewire-pulse.service`)
- [ ] Look at the problem icon at the panel's normal size on the light theme
- [ ] Switch the theme to the dark variant
- [ ] Look at the problem icon again

**See & Hear**
- [ ] On both themes, at the panel's normal icon size, the warning icon and the problem icon are told apart by their shape, not only by colour

**Auto-check**
- [ ] none — this case is about what is seen, not logged

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-TRAY-009 — On GNOME, the icon with the AppIndicator extension, and nothing breaks without it

Covers: TRAY-01, TRAY-05 · Phase 1.7
Config: minimal
Type: Manual
Scope: release

**Do**
- [ ] In the GNOME virtual machine, apply `docs/testing/apply-fixture.sh minimal`
- [ ] Run `systemctl --user restart apptrol`
- [ ] With the AppIndicator extension installed, open the Extensions app and note the extension's name and version
- [ ] Look at the top bar. If the controller is not attached to the virtual machine, the icon may show as the warning icon after the 5-second grace — record which icon appears
- [ ] Disable the extension (or test in a GNOME session without it)
- [ ] Run `systemctl --user restart apptrol`
- [ ] Run `systemctl --user status apptrol`

**See & Hear**
- [ ] With the extension: record in Notes whether the icon appears in the top bar at all (a menu-less icon may not show — this is unknown today) and the extension's version; GNOME shows no tooltip for tray icons
- [ ] Without the extension: `systemctl --user status apptrol` still shows the service active (running), sliders and LEDs work, and nothing breaks

**Auto-check**
- [ ] Without the extension: `journalctl --user -u apptrol --since <time before the restart> | grep -E 'tray icon|ERROR'` → at debug, `no status notifier watcher; tray icon waits` once, and no `ERROR`

**Result:** Pass / Fail / Blocked
**Notes:**
