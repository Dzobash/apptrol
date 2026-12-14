# 0052. An on-screen display for volume and mute changes

- **Status:** Proposed
- **Date:** 2026-12-14 (revised the same day after an independent review; the nine
  blocking findings are addressed in this text, two of them as open owner decisions
  OD-1 and OD-2 below)

Proposed, not decided: the owner accepts, changes or rejects this record after two
hands-on trials (one on KDE hardware, one in a GNOME VM,
[#116](https://github.com/Dzobash/apptrol/issues/116)). Covers Phase 1.7's on-screen
feedback, [#31](https://github.com/Dzobash/apptrol/issues/31). Builds on ADR 0017
(one session-bus connection, godbus, `internal/desktop`), ADR 0015 (the mixer has
no clock), ADR 0021 point 4 (notifications from the service), ADR 0024 (screen
states), ADR 0051 (the LED language, its §3.1 microphone confirmation and its menu)
and `docs/requirements.md` MUTE-07. `docs/config.md` already reserves an `[osd]`
section for Phase 1.7 and allows `max_volume` up to 150.

## Context

The owner's scope for #31 (comment of 2026-10-02): every press and every move gets
adequate feedback on screen, and with many apps configured the display must say
*which* app and *what* happened — app name, a volume bar and the percentage for
sliders and knobs; "<app>: muted" / "unmuted" (also for mutes made outside Apptrol,
MUTE-07); "Solo: <app>"; "<app>: playing" / "paused"; launcher outcomes; buttons
without a function show nothing on screen (debug log only).

Today Apptrol shows changes only on the controller's LEDs. It already talks to the
desktop over D-Bus: one shared session-bus connection in `internal/desktop`
(godbus/dbus/v5 v5.2.4, ADR 0017) for the MPRIS players, and the system bus through
`internal/session` (logind, go-systemd). It sends **no desktop notifications yet**:
`mixer.Notice` goes to the log only (LOG-09); ADR 0021 point 4 plans notifications
for this phase. The on-screen display is Apptrol's first
`org.freedesktop.Notifications` client.

### What each desktop can show (each fact checked against the upstream source on 2026-12-14, tagged URLs under [Sources](#sources-checked-2026-12-14))

1. **KDE Plasma**, version by version. The interface `org.kde.osdService` (the
   `Q_CLASSINFO` name — an interface, not a bus name) is exported at object path
   `/org/kde/osdService` by **plasmashell**, whose bus name is
   `org.kde.plasmashell`; the object is registered with `ExportAllSlots`, so only
   *public* slots are callable over D-Bus (`shell/osd.cpp` line 39). The public
   slots, per tag:

   | slot | v5.12.0 | v5.27.0 / v6.1.0 / v6.2.0 | master |
   |---|---|---|---|
   | `volumeChanged(i percent)` | yes | yes | yes |
   | `volumeChanged(i percent, i maximum)` | **no** | yes | yes |
   | `microphoneVolumeChanged(i percent)` | yes | yes | yes |
   | `mediaPlayerVolumeChanged(i percent, s player, s icon)` | yes | yes | yes |
   | `showText(s icon, s text)` | yes | yes | yes |
   | a slot named `hide` callable over D-Bus | **no** (`hideOsd` is a *private* slot) | **no** (still private in v6.2.0) | **yes** (public `hide()`) |

   Semantics (`shell/osd.cpp`, master lines 90–144; the same mute rules exist in
   v5.12.0 lines 54–96): `volumeChanged(p)` means `volumeChanged(p, 100)`.
   `volumeChanged` and `microphoneVolumeChanged` treat `percent <= 0` as muted and
   show the text "Audio Muted" / "Microphone Muted"; `mediaPlayerVolumeChanged`
   treats `percent == 0` as muted and shows "<player> Muted"; anything else shows a
   progress bar. `showProgress` clamps with `qBound(0, percent, maximumPercent)`
   (master line 279); in v5.12.0 the one-argument path hard-caps at 100 (line 202).
   So the one-argument calls and the app/mic calls cap at 100 even though
   `docs/config.md` allows `max_volume` up to 150 — only the two-argument
   `volumeChanged(p, max)` (Plasma ≥ 5.27) can show above 100.

2. **GNOME Shell** has `org.gnome.Shell.ShowOSD(a{sv} params)`, but in a normal
   GNOME session it is not open to Apptrol: `js/ui/shellDBus.js` runs the method
   through a `DBusSenderChecker` (lines 28–31) whose allow list is only
   `org.gnome.Settings`, `org.gnome.SettingsDaemon.MediaKeys` and
   `org.freedesktop.impl.portal.desktop.gnome`; `js/misc/util.js` throws
   `Gio.DBusError.ACCESS_DENIED` for any other sender (lines 349, 413). Apptrol's
   own bus name is not on the list, so on GNOME only desktop notifications work.

3. **Notification daemons** (freedesktop spec). `Notify` has the full signature
   `susssasa{sv}i → u` — `(STRING app_name, UINT32 replaces_id, STRING app_icon,
   STRING summary, STRING body, as actions, a{sv} hints, INT32 expire_timeout)`
   returning `UINT32 id` (spec §9.1.2). `replaces_id = 0` means "new notification"
   and the server returns a fresh id (always > 0); a non-zero `replaces_id`
   replaces that notification *while it is still live on the current server* and
   returns the same value. After the notification closed — signal
   `NotificationClosed(id, reason)`, reasons 1 expired, 2 dismissed by the user,
   3 `CloseNotification`, 4 undefined — the id is invalid, and after the daemon
   restarts the id may name a different notification. The hints table has no
   `value` hint (unregistered hints should be vendor-prefixed, `x-…`), and hints
   and the daemon itself are optional: in practice mako documents a `value` hint of
   0–100 inclusive (mako(5)), dunst shows its progress bar when a `value` hint is
   passed, and swaync v0.12.6 parses `value` as INT32 only, clamps it to 0–100 and
   renders a progress bar with fraction `value/100` (`notiModel.vala` lines
   140–148 and 270–275; `notification.vala` lines 26, 292–293). GNOME Shell's
   built-in daemon does **not** consume `value` (`js/ui/notificationDaemon.js`
   reads only image, sound, urgency, resident, transient and privacy-scope hints).

4. **Rendering contract** — method availability does not guarantee the promised
   display. The Plasma 5.12 Breeze look-and-feel renders **only the bar** while a
   progress OSD is up: the label's text is `""` during progress and the bar's
   `maximumValue` is 100 (`lookandfeel/contents/osd/OsdItem.qml` lines 52–86); the
   `osdAdditionalText` property the app slot fills is not rendered at all. The
   output and mic slots carry no target label in any version. Master passes
   `osdValue`/`osdMaxValue`/`osdAdditionalText` to the QML (`osd.cpp` lines
   287–289), so on newer shells what appears depends on the installed
   look-and-feel package, which cannot be queried over D-Bus. Rule: an event goes
   to the native OSD only when its slot can show every part #31 asks for on the
   detected version — text states via `showText`; volume bars via the volume slots
   when the value fits (≤ 100, or ≤ max via `volumeChanged(i, i)` on Plasma ≥
   5.27). Everything else — an app name or a percentage the native slot cannot
   show (5.12-Breeze bar-only rendering, output/mic labels, values above 100 on
   older shells), a failed call, a non-KDE desktop — goes to the notification,
   whose text always carries the **actual** percentage, e.g. "VLC: 150 %".

### Three facts the display must never conflate: volume, requested mute, confirmed mute

Plasma conflates zero volume with mute (fact 1 above), and a mute press can
precede a failed audio write. The feedback event therefore carries the mixer's
interpreted outcome with three separate facts:

- **volume** — a level from 0 to the control's `max_volume`; 0 % is a level, not a
  mute.
- **requested mute** — the mixer wants the target muted (M pressed, or an outside
  mute taken over, MUTE-07); the write may still fail.
- **confirmed mute** — the write was accepted, or a fresh read shows the target
  muted. For a microphone this is exactly ADR 0051 §3.1: the accepted write of
  that mute, a fresh read showing it muted, or an outside mute taken over — and
  nothing newer showing it live.

Mapping to the two display paths: volume v > 0 → bar call with v (two-argument on
Plasma ≥ 5.27 when v > 100). Volume 0 while unmuted → text "<target>: 0 %"
(`showText`, or the notification body) — never the muted icon. Confirmed mute →
0 to the volume slot (Plasma shows "Muted") or "<target>: muted" text. Requested
but unconfirmed mute (failed write, lost confirmation, audio outage) → "<target>:
muting…" text; for the microphone never "Muted" before §3.1 confirms it.
Example: dragging an unmuted mic to 0 % shows "Microphone: 0 %", not
"Microphone Muted"; pressing M and having the write fail shows "muting…" until a
later write or read confirms.

### Feedback comes from interpreted outcomes, not raw input

Forwarding input events leaves the shown outcome undefined. The service forwards
the mixer's *interpreted outcomes* only:

- **Held microphone controls** (`hold_to_talk`, cough, talk-over): the press and
  release outcomes (INPUT-07, INPUT-08), shown as text, e.g. "Microphone: live" /
  "Microphone: muted (hold)".
- **Transport and R:** the player's resulting state, "<player>: playing" /
  "paused".
- **Launchers:** "Starting <app>", or that the app was already running and was
  skipped, or that the screen state blocked it (ADR 0024). A Set press swallowed
  by a held Cycle (ADR 0051 D6 A) opens the menu instead and must never report a
  launch.
- **Outside mutes (MUTE-07):** an outside unmute taken over while another app is
  soloed is muted again by that solo; the OSD shows the resulting state, not the
  raw event.
- **Menu and problem states** (ADR 0051 §7, §4): menu open / page / close and the
  problem patterns as text. Buttons without a function show nothing on screen
  (debug log only).

### Flood control: bounded latest-value coalescing

The mixer emits one `ControlMoved` per MIDI message, and the service already
coalesces input per control within a batch (`service.Coalesce`, CTRL-07: only the
last position of each control survives a batch). The OSD sender adds bounded
latest-value coalescing across batches: **at most one display call in flight**, and
while one is in flight new events go into a single pending slot. A new volume
event replaces a pending volume event; a discrete event (mute, solo, transport,
launcher, menu) always replaces a pending volume event but is itself never
dropped; a volume event never replaces a pending discrete event. When the
in-flight call returns, the pending event is sent — so the trailing edge always
delivers the final value, and a stale volume update can never overwrite a newer
button result.

```text
mixer outcome (interpreted: volume, confirmed mute, solo, transport, launcher, menu, problem)
        │   input already coalesced per control in a batch (service.Coalesce, CTRL-07)
        ▼
OSD sender in internal/desktop (shared session bus, ADR 0017)
        │   one call in flight + one pending slot; trailing edge delivers the final value
        ├─ bus name org.kde.plasmashell, /org/kde/osdService   (KDE only, version-checked slots)
        └─ org.freedesktop.Notifications.Notify  susssasa{sv}i → u   (everywhere else, and fallback)
              hints: value = 0..100 (INT32); replaces_id scoped to the current daemon owner
```

### replaces_id lifecycle

The stored `replaces_id` is scoped to the **current owner of
`org.freedesktop.Notifications` on the current bus connection**: it is cleared on
`NotificationClosed` for that id, on `NameOwnerChanged` of the daemon name, and on
a bus reconnect, and the next notification is sent with `replaces_id = 0`. A
non-zero id only ever replaces a live notification on the current server (fact 3);
after dismissal it is invalid and after a daemon restart it may refer to another
notification, so reusing it blindly could overwrite someone else's popup.

## Options and recommendation

**Recommendation: option A** — Plasma OSD where it can meet the rendering contract,
desktop notification with `value` hint, actual percentage in the text and a
scoped `replaces_id` everywhere else and as fallback. It is what #31 and
`docs/requirements.md` Phase 1.7 already describe ("KDE's native volume OSD when
available, a desktop notification elsewhere"), it needs no new dependency, and the
fallback keeps every other desktop working.

**A. Plasma OSD where available, notification fallback everywhere else.** Detect
the bus name `org.kde.plasmashell` on the session bus (name-owner watch plus one
probe call); on KDE use `mediaPlayerVolumeChanged` for app volumes (bar + app
name where the look-and-feel renders it), `volumeChanged` — two-argument on Plasma
≥ 5.27 — for outputs, `microphoneVolumeChanged` for inputs and `showText` for all
text states. Whenever the native call cannot show the whole event (rendering
contract above), fails, or the desktop is not KDE, send a freedesktop notification
with the `value` hint, the actual percentage in the text and the scoped
`replaces_id`.
- Costs: two code paths; the KDE path cannot run in CI (needs plasmashell), so the
  fallback must also be exercised on KDE; two trials before acceptance.
- Exit cost: low. The notification path is a subset of A; if the KDE OSD ever
  misbehaves, detection falls back and only the look changes.

**B. Notifications only, on every desktop.** One code path everywhere, including
KDE. Costs: on KDE the native OSD is the expected look, and text states ("muted",
"solo") lose the OSD's icon; on stock GNOME the bar is missing anyway (OD-2). Exit
cost: trivial — the KDE path can be added later without rework.

**C. No on-screen display; LEDs only; defer the OSD part of Phase 1.7.** Costs:
#31's core wish stays unmet and 0.4.0's "see every change on screen" goal slips;
the GNOME VM trial (#116) still has value for the install tests. Exit cost: none.

## Open owner decisions

**OD-1. OSD content while the screen is locked, inactive or unknown.** ADR 0024
covers launchers, ADR 0051 covers LEDs (D9: everything shows the same); neither
covers OSD, and GNOME can show notification details while locked, including an app
name. Options:

- **A. Suppress.** No OSD content at all in `locked`, `inactive`, `unknown`.
- **B. Redact (recommended).** In `locked`, `inactive`, `unknown` the bar and the
  percentage still show, and actions show as generic text ("muted", "volume",
  "solo") — no app or target names. Consistent with ADR 0024 (audio controls work
  while locked and the user should see the mic mute land) without naming configured
  apps on a lock screen to anyone at the desk.
- **C. Allow unchanged.** The same content as unlocked in every state.

Whatever is chosen: feedback already pending when the lock starts is dropped (nothing
is queued across the lock), and the choice changes nothing about the control and
launcher gates — a launcher still does not start while `locked`/`inactive`/`unknown`
(LAUNCH-13/14, ADR 0024), and the OSD never makes a blocked launcher look started.

**OD-2. Text-only feedback where no bar is drawn.** Issue #31 does not approve a
"without a volume bar" exception, and the spec makes hints optional: stock GNOME
Shell's daemon ignores `value` (fact 3), so on stock GNOME the fallback is
text-only. Options:

- **A. Accept text-only where no daemon draws the bar (recommended).** The actual
  percentage is always in the text, so no information is lost; daemons that do
  draw the bar (mako, dunst, swaync) get the `value` hint.
- **B. Require a bar everywhere.** On stock GNOME this means no feedback at all,
  which contradicts #31's "every press and every move gets feedback".
- **C. Draw our own OSD window.** A GUI of our own — out of scope for Phase 1.7
  (ADR 0021: no desktop GUI).

Qualification: "the fallback works everywhere" means everywhere a notification
daemon exists. With no daemon owning `org.freedesktop.Notifications`, nothing is
shown and the absence is logged **once** (not per event). The `ShowOSD` restriction
applies to normal GNOME sessions (the `util.js` sender check); the `AccessDenied`
path is verified once in a trial, because the runtime goes straight to
notifications.

## Configuration impact

`docs/config.md` reserves `[osd]` for Phase 1.7. Proposed: one key, `enabled`
(bool, default `true`) — #31 asks for a switch to turn the feedback *off*, so it is
on by default. No other keys in this record; per-event toggles would be noise.

## Privacy and safety

Notifications and OSD text carry only the configured app name (from `config.toml`,
chosen by the user), the percentage and the action ("muted", "solo", …). Never
media titles, file paths, hostnames or any secret — media titles are personal data
(AGENTS.md §1). While the screen is locked, inactive or unknown, OD-1 decides what
may be shown. D-Bus errors are logged by error name only. The sender must never
block the event loop: calls go out asynchronously with a timeout like the MPRIS
calls (`callTimeout`), and shutdown waits at most ~200 ms for the last update, as
the Status-line sender does (SVC-13).

## Dependencies

None. `github.com/godbus/dbus/v5` v5.2.4 is already a direct dependency (ADR 0017);
the OSD and notification calls are written directly on the shared session-bus
connection in `internal/desktop`. If a wrapper library is ever proposed instead, it
needs the STD-32 upstream check (AGENTS.md §6) before approval — not proposed here.

## Trials (run both before this record is accepted)

**KDE hardware (the owner's Kubuntu):**

1. Move a slider on **two distinct targets**: the Plasma OSD shows a bar with the
   app name and the percentage — or, where the rendering contract sends it to the
   fallback, one notification with the app name and the actual percentage.
2. With `max_volume = 150` configured, move the control to the top: the display
   shows 150 % (two-argument `volumeChanged` on Plasma ≥ 5.27; otherwise the
   notification text "<app>: 150 %").
3. Press M: "<app> Muted"; press again: unmuted. Mute the app in the desktop
   applet (MUTE-07): the OSD shows that too.
4. Zero volume on an **unmuted** target: "<target>: 0 %", never "Muted".
5. Microphone, failed write: press M while the audio server rejects the write —
   "muting…", never "Muted" before ADR 0051 §3.1 confirms; then a lost confirmation
   (an outside unmute that a fresh read shows): unmuted is shown.
6. Output column → volume bar; input column → microphone OSD.
7. `dbus-monitor` during a fast fader move: bounded coalescing (one call in flight,
   one pending), the trailing edge delivers the final position, no stacking.
8. Vary ownership of the **bus name** `org.kde.plasmashell` (different shell /
   plasmashell stopped; `org.kde.osdService` is the interface name, not the bus
   name): falls back to a notification with a bar; one debug log line.
9. `[osd] enabled = false`: nothing on screen; LEDs and audio still work.
10. No notification daemon running: no crash, nothing shown, absence logged once;
    audio control unaffected (ADR 0017).
11. Play a track with a distinctive title: the OSD shows the app name only, never
    the title.
12. Lock the screen: the behaviour OD-1 chooses; the control and launcher gates are
    unchanged — a launcher still does not start while locked and the warning is
    still logged (ADR 0024).

**Private bus, fake daemons** (`dbus-run-session`, ADR 0017; QA-13's
`APPTROL_DBUS_TEST=1`) — this automates KDE routing, call signatures and the
fallback, not real Plasma rendering (that is the desktop trial above):

1. A fake `org.kde.plasmashell` owning `/org/kde/osdService` and a fake
   `org.freedesktop.Notifications` daemon on a private bus: correct routing per
   event kind, correct signatures (including two-argument `volumeChanged`),
   fallback to the notification when a KDE call errors.
2. replaces_id lifecycle: after a dismissal (`NotificationClosed` reason 2) the
   next `Notify` uses 0; after the daemon restarts (new owner) the stored id is
   cleared and the next `Notify` uses 0; a stored id never updates a foreign
   notification.
3. Slow fake daemon: a fast drag ending in a mute press — the last thing shown is
   the mute; no stale volume update overwrites it.
4. A Set press swallowed by a held Cycle sends no "Starting <app>".

**GNOME VM (#116, e.g. Fedora Workstation):**

1. Move a slider: one notification appears (not a stack) with the app name and the
   actual percentage; check whether the running daemon draws a bar for the `value`
   hint — stock GNOME Shell does not (text-only per OD-2).
2. One-off: call `org.gnome.Shell.ShowOSD` with Apptrol's bus name — expect
   `AccessDenied`, logged once at debug, no retry spam; the runtime uses
   notifications.
3. Mute: "muted" text. `[osd] enabled = false`: silent.
4. `dbus-monitor` during a fader move: coalescing as on KDE.
5. Visual trial with mako, dunst or swaync running instead: confirm the `value`
   bar (swaync v0.12.6: INT32 `value`, clamped 0–100, bar at `value/100`).
6. Lock the screen: the OD-1 behaviour; the launcher gates are unchanged (ADR 0024).

## Order of work

0. **Requirement IDs first.** Add the Phase 1.7 rows for this feature to
   `docs/requirements.md` with owner-approved IDs — the review of this ADR requires
   the IDs to exist before implementation, and the repo convention is that every
   requirement has a stable ID. No code step before this lands.
1. `internal/desktop`: an OSD sender behind a small interface (the mixer stays
   pure, ADR 0015/0017) — detection on the bus name `org.kde.plasmashell` plus a
   probe call, version-checked slots, interpreted-outcome events, bounded
   latest-value coalescing, scoped `replaces_id`, notification fallback.
2. Config: `[osd] enabled` (default `true`) in `internal/config`, and the
   `docs/config.md` row.
3. Service: forward the mixer's interpreted outcomes (not raw input events) to the
   sender, asynchronously, never blocking the loop.
4. Tests: unit tests with a fake behind the interface (QA-06); integration on a
   private bus via `dbus-run-session` with a fake osdService and a fake
   Notifications daemon (ADR 0017; the D-Bus integration row is QA-13 — QA-09 is
   the headless PipeWire integration, not this).
5. The trials above; then the owner accepts, changes or rejects this record.

## Consequences

- **Easier:** every control change is visible on screen, naming the app (#31), and
  the shown state is the mixer's interpreted outcome, so the screen agrees with the
  LEDs (ADR 0051) and the audio; the same sender later carries ADR 0021's
  "needs attention" notifications.
- **Harder:** two display paths to keep honest; the KDE path is untestable in CI
  (the private-bus fake automates routing, signatures and fallback; what a real
  look-and-feel draws is the desktop trial), so the fallback gets the automated
  tests.
- **Left open:** OD-1 (lock screen content) and OD-2 (text-only fallback); the exact
  wording per event (step 0's requirement rows).

## Sources (checked 2026-12-14)

- KDE plasma-workspace, interface and object path (registered with
  `ExportAllSlots`, so only public slots are callable):
  <https://raw.githubusercontent.com/KDE/plasma-workspace/master/shell/osd.cpp>
  (line 39; mute semantics lines 90–144; `qBound` clamp line 279;
  `osdValue`/`osdMaxValue`/`osdAdditionalText` lines 287–289) and
  <https://raw.githubusercontent.com/KDE/plasma-workspace/master/shell/osd.h>
  (public slots lines 30–47, incl. two-argument `volumeChanged` line 34 and
  `hide()` line 47).
- Version scoping of the slots — `v5.12.0` (four one-argument volume methods and
  `showText` public; `hideOsd` private; no two-argument `volumeChanged`):
  <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.12.0/shell/osd.h>,
  <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.12.0/shell/osd.cpp>
  (mute rules lines 54–96; hard cap 100 line 202);
  `v5.27.0`, `v6.1.0`, `v6.2.0` (two-argument `volumeChanged` added; `hideOsd`
  still private in v6.2.0, lines 55–56):
  <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.27.0/shell/osd.h>,
  <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.1.0/shell/osd.h>,
  <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/shell/osd.h>.
- Plasma 5.12 Breeze rendering (bar only during progress, `maximumValue` 100,
  label text empty, `osdAdditionalText` not rendered):
  <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.12.0/lookandfeel/contents/osd/OsdItem.qml>.
- GNOME Shell: interface
  <https://raw.githubusercontent.com/GNOME/gnome-shell/main/data/dbus-interfaces/org.gnome.Shell.xml>
  (`ShowOSD(a{sv})`, lines 9–11); sender allow list
  <https://raw.githubusercontent.com/GNOME/gnome-shell/main/js/ui/shellDBus.js>
  (lines 28–31, `ShowOSDAsync` line 124); `DBusSenderChecker` /
  `ACCESS_DENIED` <https://raw.githubusercontent.com/GNOME/gnome-shell/main/js/misc/util.js>
  (lines 349, 413); the built-in daemon reads no `value` hint
  <https://raw.githubusercontent.com/GNOME/gnome-shell/main/js/ui/notificationDaemon.js>.
- freedesktop Notifications spec: `Notify` signature and `replaces_id` semantics
  (§9.1.2, incl. "returns the same value" for a live id),
  `NotificationClosed` reasons:
  <https://specifications.freedesktop.org/notification/latest/protocol.html>;
  hints table (no `value`; vendor-prefix rule `x-*vendor*-*name*`; `a{sv}` values):
  <https://specifications.freedesktop.org/notification/latest/hints.html>.
- mako(5), `value` hint 0–100 inclusive:
  <https://raw.githubusercontent.com/emersion/mako/master/doc/mako.5.scd>
  (lines 194–195).
- swaync v0.12.6, `value` as INT32 clamped 0–100, progress bar at `value/100`:
  <https://raw.githubusercontent.com/ErikReider/SwayNotificationCenter/v0.12.6/src/notiModel/notiModel.vala>
  (lines 140–148, 270–275),
  <https://raw.githubusercontent.com/ErikReider/SwayNotificationCenter/v0.12.6/src/notification/notification.vala>
  (lines 26, 292–293).
- dunst, `value` hint draws the progress bar:
  <https://dunst-project.org/documentation/>,
  <https://dunst-project.org/static/dunstrc2>.

Not verified: the exact Plasma release that first added the two-argument
`volumeChanged` (the tags prove v5.12.0 lacks it and v5.27.0 has it, not the first
release); whether newer Breeze look-and-feel packages render the label or a numeric
percent (master passes the properties; the newer lnf QML could not be fetched);
GNOME's per-version lock-screen notification behaviour (OD-1 covers it regardless);
dunst's `value` support (docs, cited from the previous revision, not re-fetched).
