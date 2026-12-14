# 0052. An on-screen display for volume and mute changes

- **Status:** Proposed
- **Date:** 2026-12-14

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
(godbus/dbus/v5 v5.2.4, ADR 0017) for the MPRIS players, plus the system bus through
`internal/session`. It sends **no desktop notifications yet** (`mixer.Notice` goes
to the log only, LOG-09); the OSD is its first `org.freedesktop.Notifications` client.

### What each desktop can show (each fact checked against the upstream source on 2026-12-14, tagged URLs under [Sources](#sources-checked-2026-12-14))

1. **KDE Plasma.** The interface `org.kde.osdService` (the `Q_CLASSINFO` name — an
   interface, not a bus name) is exported at `/org/kde/osdService` by **plasmashell**
   (bus name `org.kde.plasmashell`), registered with `ExportAllSlots`, so only
   *public* slots are callable (v6.2.0 `shell/osd.cpp` L31). The signature is
   detected **per owner**: introspect `/org/kde/osdService` on the current owner of
   `org.kde.plasmashell` and re-probe on `NameOwnerChanged`. The public slots
   (v5.20.0 `shell/osd.h` L44–50; same set in v6.2.0 `osd.h` L32–50):

   | slot | notes |
   |---|---|
   | `volumeChanged(i percent)` | means `volumeChanged(p, 100)` (v5.27.0 `osd.cpp` L44–47) |
   | `volumeChanged(i percent, i maximum)` | already in **v5.20.0** (`osd.h` L48), not first in 5.27 |
   | `microphoneVolumeChanged(i percent)` | |
   | `mediaPlayerVolumeChanged(i percent, s player, s icon)` | the only slot that carries a target label (v5.27.0 `osd.cpp` L86–93) |
   | `showText(s icon, s text)` | |
   | a slot named `hide` callable over D-Bus | **no** — `hideOsd` is private (v6.2.0 `osd.h` L55–56) |

   Semantics (v5.27.0 `osd.cpp` L44–93, clamp L200): `percent <= 0` in the volume and
   mic slots means muted ("Audio Muted" / "Microphone Muted" text), `percent == 0` in
   the app slot means "<player> Muted"; anything else shows a bar clamped with
   `qBound`. The output and mic slots take only a percent — **no target label in any
   version** (v6.2.0 `osd.h` L36–38). A *successful* call can still render nothing
   (OSD disabled in the shell settings: `init()` false, early returns; v5.27.0
   `osd.cpp` L156–160, L194–196, L213–215), and what the installed look-and-feel
   draws cannot be queried over D-Bus (v5.12.0 Breeze: bar only during progress,
   `maximumValue` 100, label `""`, `osdAdditionalText` never rendered;
   `OsdItem.qml` L52–86). A deliberate support minimum is a separate statement from
   the version that first exposes a method.

2. **GNOME Shell** has `org.gnome.Shell.ShowOSD(a{sv} params)`, but per version Apptrol
   is not an allowed sender: **40.0** has no sender check on the method (plain
   `ShowOSD(params)`, `shellDBus.js` L80–100); **47.0** allows only
   `org.gnome.Settings` and `org.gnome.SettingsDaemon.MediaKeys` (L24–27, checked at
   L114–116); **49.0** adds `org.freedesktop.impl.portal.desktop.gnome` (L27–31).
   Apptrol's bus name is on none of these, so on GNOME 47/49 only desktop
   notifications work; the one-off `AccessDenied` trial names the GNOME version.

3. **Notification daemons** (freedesktop spec). `Notify` is `susssasa{sv}i → u` with
   `(app_name, replaces_id, app_icon, summary, body, actions, hints, expire_timeout)`
   returning `id`; the **summary is required, the body optional** (spec §9.1.2).
   `replaces_id = 0` means "new notification" (fresh id, always > 0); a non-zero id
   replaces that notification *while it is live on the current server* and returns
   the same value; after `NotificationClosed(id, reason)` (1 expired, 2 dismissed, 3
   `CloseNotification`, 4 undefined) the id is invalid, and after a daemon restart it
   may name a different notification. The hints table has no `value` hint
   (vendor-prefix rule `x-*vendor*-*name*`). In practice mako documents `value` 0–100
   inclusive (mako v1.10.0 `mako.5.scd` L194–195), dunst draws its bar on a `value`
   hint, and swaync v0.12.6 parses `value` as INT32 only (`notiModel.vala` L269–272),
   clamps to 0–100 (L141–149) and draws a bar at `value * 0.01` (`notification.vala`
   L292–294). GNOME Shell's daemon ignores `value`. Owning
   `org.freedesktop.Notifications` does not guarantee a *visible* banner:
   gnome-shell 50.0 suppresses banners unless the source policy allows them or
   urgency is critical (`messageTray.js` L943; `bannerBlocked` L855–880) — delivery
   is subject to desktop policy.

4. **Routing and rendering contract** — method availability does not guarantee the
   display (the lnf decides what renders, a disabled OSD renders nothing, a daemon
   may not show a banner). The route is chosen **per target** when rendering
   capability is unknown:

   | target | native route (KDE) | fallback |
   |---|---|---|
   | app volume | `mediaPlayerVolumeChanged` (carries the app label) | notification |
   | output volume | `volumeChanged` (two-argument when introspected, values above 100) | notification |
   | mic volume | `microphoneVolumeChanged` | notification |
   | text states (muted, solo, transport, launcher, menu, problem) | `showText` | notification |

   An event goes to the native OSD only when its slot can carry every part #31 asks
   for; everything else — a label or percentage the slot cannot carry, a value above
   100 without the two-argument slot, a failed call, a disabled OSD, a non-KDE
   desktop — goes to the notification, whose **summary carries the target name and
   the actual percentage** (e.g. "<app>: 150 %"). Where the route draws a bar, an
   unmuted 0 % keeps a **zero-value bar** with the text "0 %"; the muted icon/word is
   reserved for a confirmed mute. The 150 % and input/output trials check the chosen
   route.

### Three facts the display must never conflate: volume, requested mute, confirmed mute

Plasma conflates zero volume with mute (fact 1), and a mute press can precede a
failed audio write. The feedback event carries three separate facts:

- **volume** — a level from 0 to the control's `max_volume`; 0 % is a level, not a
  mute.
- **requested mute** — the mixer wants the target muted (M pressed, or an outside
  mute taken over, MUTE-07); the write may still fail.
- **confirmed mute** — the write was accepted, or a fresh read shows the target
  muted; for a microphone exactly ADR 0051 §3.1, with nothing newer showing it live.

Mapping to the display: volume v > 0 → the target's bar route with v. Volume 0 while
unmuted → "<target>: 0 %", never the muted icon. Confirmed mute → "<target>: muted".
Requested but unconfirmed mute → "<target>: muting…"; for the microphone never
"Muted" before §3.1 confirms. Example: dragging an unmuted mic to 0 % shows
"Microphone: 0 %"; a failed M write shows "muting…" until a later write or read
confirms.

### Feedback comes from interpreted outcomes — and adapter results, not actions

Forwarding input events or mixer actions leaves the shown outcome undefined: the
`LaunchApp` action leaves the service before the launcher's running check and launch
attempt, and a `PlayerCommand` leaves before the player's reply and any playback
change. So the service reports outcomes from the **adapter results**:

- **Launchers:** "Starting <app>" only after the launch was attempted; "already
  running; skipped" when the running check found the app; "could not tell whether
  <app> runs; not started" when the check was inconclusive (LAUNCH-07); "not started"
  when the launch failed (`app_start_failed`). A command-only launcher (no desktop
  ID) never shows its command line (it can contain paths) — only a generic label.
- **Transport and R:** the player's resulting state, "<player>: playing" / "paused";
  Stop / Next / Previous may not change playback, so they show as the command sent to
  <player>. The player label is the MPRIS identity only — never a media title; with no
  player assigned, a generic "media" label.
- **Held microphone controls** (`hold_to_talk`, cough, talk-over): press and release
  outcomes (INPUT-07, INPUT-08) as text, e.g. "Microphone: live" / "muted (hold)".
- **Outside mutes (MUTE-07):** an outside unmute taken over while another app is
  soloed is muted again by that solo; the OSD shows the resulting state.
- **Menu and problem states** (ADR 0051 §7, §4): menu open / page / close and problem
  patterns as text. Buttons without a function show nothing on screen (debug log
  only); a Set press swallowed by a held Cycle (ADR 0051 D6 A) must never report a
  launch.

```text
mixer outcome (volume, confirmed mute, solo, transport, launcher, menu, problem)
        │   input coalesced per control in a batch (service.Coalesce, CTRL-07)
        ▼
OSD sender in internal/desktop (shared session bus, ADR 0017)
        │   bounded per-target queue, one call in flight (rules below)
        ├─ org.kde.plasmashell, /org/kde/osdService   (KDE; signature introspected per owner)
        └─ org.freedesktop.Notifications.Notify       (fallback, and non-KDE)
```

## Rules the implementation must meet

- **Microphone "Muted"** is shown only while ADR 0051 §3.1's confirmation holds for
  the current default mic and the current mute request, re-checked right before the
  call is sent; a read showing the mic live withdraws it whatever its age. *Test:*
  the fake audio server withdraws the confirmation while a mute update is pending and
  while one is visible.
- **replaces_id is owner-scoped:** a non-zero `replaces_id` is sent only to the
  unique bus name (owner) that issued it; a reply arriving after `NotificationClosed`
  for that id, or after the owner changed, is discarded, not stored. *Test:* with the
  fake daemon, a reply after `NotificationClosed` and a replacement racing
  `NameOwnerChanged`.
- **Bounded per-target queue:** at most one pending volume entry per target (latest
  value wins, the trailing edge delivers the final value) plus discrete results in
  order up to a small fixed cap; on overflow the newest result per target is kept.
  *Test:* two button results and two faders behind one slow call, including a volume
  notification followed by KDE native mute feedback.
- **The sender never blocks the event loop:** calls go out asynchronously with the
  MPRIS `callTimeout`; shutdown waits at most ~200 ms for the last update, as the
  Status-line sender does (SVC-13). *Test:* a fast drag against a slow fake daemon
  while the loop keeps answering.

## Options and recommendation

**Recommendation: option A** — Plasma OSD where it can meet the routing contract,
desktop notification with `value` hint, actual percentage in the summary and a scoped
`replaces_id` everywhere else and as fallback. It is what #31 and Phase 1.7 of
`docs/requirements.md` already describe ("KDE's native volume OSD when available, a
desktop notification elsewhere"), it needs no new dependency, and the fallback keeps
every other desktop working.

**A. Plasma OSD where available, notification fallback everywhere else.** Detect
the bus name `org.kde.plasmashell`, introspect the slot signature on its current
owner, re-probe on owner change; route per target as in fact 4. Whenever the native
call cannot carry the whole event, fails, renders nothing (disabled OSD), or the
desktop is not KDE, send a freedesktop notification with the `value` hint, the actual
percentage in the summary and the scoped `replaces_id`.
- Costs: two code paths; two trials before acceptance.
- Exit cost: low — the notification path is a subset of A; if the KDE OSD ever
  misbehaves, detection falls back and only the look changes.

**B. Notifications only, on every desktop.** One code path everywhere, including
KDE. Costs: on KDE the native OSD is the expected look, and text states ("muted",
"solo") lose the OSD's icon; on stock GNOME the bar is missing anyway (OD-2). Exit
cost: trivial — the KDE path can be added later without rework.

**C. No on-screen display; LEDs only; defer the OSD part of Phase 1.7.** Costs:
#31's core wish stays unmet and 0.4.0's "see every change on screen" goal slips; the
GNOME VM trial (#116) still has value for the install tests. Exit cost: none.

## Open owner decisions

**OD-1. OSD content while the screen is locked, inactive or unknown.** ADR 0024
covers launchers, ADR 0051 covers LEDs (D9: everything shows the same); neither covers
OSD. The control gates are fixed and unchanged by this decision: a launcher starts
while `unlocked`, and while `locked` or `inactive` only with `when_locked = true`
(LAUNCH-14); while `unknown` no launcher starts at all (LAUNCH-13); separately the
transport buttons and R send nothing while `inactive` (MEDIA-11, ADR 0030). The OSD
never makes a blocked launcher look started — it shows only the outcome the adapter
reports. What is open is the *content*, and what happens on **entry** to `locked` /
`inactive` / `unknown`: queued feedback is dropped (nothing queued across the state
change); an in-flight call is not cancelled (D-Bus has no cancel) but its reply is
discarded if the state changed first; an already-visible notification can be
withdrawn with `CloseNotification` while live, while the KDE OSD cannot be withdrawn
by a call (`hide` is private) and hides by itself after its timeout (v5.27.0
`osd.cpp` L227–246). Remaining exposure: gnome-shell 47 shows an existing
notification's title and body on the lock screen (`unlockDialog.js` L131–158).
Options:

- **A. Suppress.** No OSD content at all in `locked`, `inactive`, `unknown`; our own
  live notification is withdrawn with `CloseNotification` on entry. Cost: no feedback
  at the lock screen, though the audio controls still work there (ADR 0024).
- **B. Redact (recommended).** In `locked`, `inactive`, `unknown` the bar and
  percentage still show, actions as generic text ("muted", "volume", "solo") — no app
  or target names; a named notification already visible is withdrawn and, if still
  relevant, re-sent redacted. Consistent with ADR 0024 without naming configured apps
  on a lock screen.
- **C. Allow unchanged.** The same content as unlocked in every state. Cost: GNOME's
  lock screen can show a named notification's details to anyone at the desk
  (`unlockDialog.js` L131–158).

*Trial:* lock the screen with a named notification visible and another call in
flight, on KDE and in the GNOME VM.

**OD-2. Text-only volume feedback where no bar is drawn.** #31 does not approve a
"without a volume bar" exception, and the spec makes hints optional: stock GNOME
Shell's daemon ignores `value` (fact 3), so on stock GNOME the volume fallback is
text-only. The trade-off is about **volume feedback only** — mute, transport and
launcher results can still be shown as text there. Delivery of even that is subject
to desktop policy: owning the Notifications name does not guarantee a visible banner
(fact 3, `messageTray.js` L943). In the notification, the target name and the actual
percentage go in the **summary** (required); the body is optional per the spec.
Options:

- **A. Accept text-only volume feedback where no daemon draws the bar (recommended).**
  The actual percentage is always in the summary, so no information is lost;
  daemons that draw the bar (mako, dunst, swaync) get the `value` hint.
- **B. Require a bar everywhere.** On stock GNOME this means no *volume* feedback at
  all there (other events still show as text), contradicting #31's "every press and
  every move gets feedback".
- **C. Draw our own OSD window.** Out of scope for Phase 1.7 (ADR 0021: no desktop
  GUI).

Qualification: "the fallback works everywhere" means everywhere a notification
daemon exists. With no daemon owning `org.freedesktop.Notifications`, nothing is
shown and the absence is logged **once** per outage (not per event).

## Logging

Following ADR 0016 and the ADR template; all records carry `apptrol.component=desktop`.
New attributes get a constant in `internal/logattr` and a row in
`docs/log-attributes.md`. Under LOG-12 every error record carries a fixed
`error.type` (one word per failure site) and `exception.message` with the **D-Bus
error name only** (e.g. `org.freedesktop.DBus.Error.AccessDenied`) — not the
free-text message: that text is written by a foreign process and may echo personal
data (a notification body, a path), while the error name is a closed, spec-defined
vocabulary.

| Level | Message | Attributes (besides layout, control, app id/name/type, LOG-14) |
|---|---|---|
| info | `on-screen display route changed` | `apptrol.osd.route` (`kde_osd`, `notification`), `apptrol.osd.reason` |
| debug | `on-screen event shown` | `apptrol.osd.event` (`volume`, `mute`, `solo`, `transport`, `launcher`, `menu`, `problem`), `apptrol.osd.route`, `apptrol.osd.value` (volume) |
| debug | `osd call failed` | target, `error.type=osd_call_failed`, `exception.message` (D-Bus error name only); the notification fallback is then tried |
| debug | `notification not sent` | `error.type=notification_send_failed`, `exception.message` (D-Bus error name only) |
| warn | `no notification daemon` | `error.type=notification_daemon_missing`; once per outage, not per event |
| debug | `notification closed; replaces id forgotten` | `apptrol.osd.notification_id`, `apptrol.osd.close_reason` |

## Configuration impact

`docs/config.md` reserves `[osd]` for Phase 1.7. Proposed: one key, `enabled`
(bool, default `true`) — #31 asks for a switch to turn the feedback *off*, so it is
on by default. No other keys in this record; per-event toggles would be noise.

## Privacy and safety

Notifications and OSD text carry only the configured app name (from `config.toml`,
chosen by the user), the percentage and the action ("muted", "solo", …). Never
media titles, command lines, file paths, hostnames or any secret — media titles are
personal data (AGENTS.md §1). While the screen is locked, inactive or unknown, OD-1
decides what may be shown.

## Dependencies

None. `github.com/godbus/dbus/v5` v5.2.4 is already a direct dependency (ADR 0017);
the OSD and notification calls are written directly on the shared session-bus
connection in `internal/desktop`. If a wrapper library is ever proposed instead, it
needs the STD-32 upstream check (AGENTS.md §6) before approval — not proposed here.

## Trials (run both before this record is accepted)

The private-bus fakes automate routing, signatures, races and the fallback — not real
rendering; what a real look-and-feel draws is the desktop trials.

**KDE hardware:**

1. Slider on **two distinct targets**: the chosen route shows a bar with app name and
   percentage — or one fallback notification with the actual percentage in the summary.
2. `max_volume = 150`, control at the top: 150 % — two-argument `volumeChanged` when
   introspected on the current owner, else the summary "<app>: 150 %" (checks the
   chosen route).
3. M: "<app> Muted", again: unmuted; an applet mute (MUTE-07) shows too.
4. Unmuted zero volume: zero-value bar with "<target>: 0 %", never "Muted".
5. Mic, failed write: "muting…", never "Muted" before ADR 0051 §3.1 confirms; a lost
   confirmation (outside unmute a fresh read shows) shows unmuted.
6. Output column → output route; input column → mic route (checks the route per target).
7. `dbus-monitor` during a fast fader move: bounded coalescing, trailing edge
   delivers the final value, no stacking.
8. Vary ownership of the **bus name** `org.kde.plasmashell` (the interface name is
   `org.kde.osdService`): signature re-probed, fallback notification with a bar, one
   debug line.
9. `[osd] enabled = false`: nothing on screen; LEDs and audio work.
10. No notification daemon: no crash, absence logged once; audio unaffected (ADR 0017).
11. A track with a distinctive title: the OSD shows the app name only, never the title.
12. Lock with a named notification visible and another call in flight: OD-1 entry
    behaviour; gates unchanged — no `when_locked`, no start while `locked`; while
    `unknown` no launcher starts (LAUNCH-13/14).

**Private bus, fake daemons** (`dbus-run-session`, ADR 0017; QA-13's
`APPTROL_DBUS_TEST=1`):

1. Fake `org.kde.plasmashell` with an introspectable `/org/kde/osdService` plus a fake
   Notifications daemon: routing per target, signature per owner and re-probe on owner
   change, fallback when a KDE call errors.
2. replaces_id races: reply after `NotificationClosed` and replacement racing
   `NameOwnerChanged` discarded; a stored id never updates a foreign notification;
   after dismissal or daemon restart the next `Notify` uses 0.
3. Slow fake daemon: two button results and two faders behind one slow call (queue
   rule holds, incl. a volume notification followed by KDE native mute feedback); a
   fast drag ending in a mute press shows the mute last.
4. A Set press swallowed by a held Cycle sends no "Starting <app>".

**GNOME VM (#116):**

1. Slider move: one notification (not a stack) with app name and actual percentage in
   the summary; note whether the daemon draws a `value` bar — stock GNOME Shell does
   not (OD-2); a banner may be suppressed by desktop policy (fact 3).
2. One-off, naming the GNOME version in the report: `org.gnome.Shell.ShowOSD` with
   Apptrol's bus name — on 47/49 expect `AccessDenied`, logged once at debug (40.0 has
   no sender check); the runtime uses notifications.
3. Mute: "muted" text; `[osd] enabled = false`: silent.
4. `dbus-monitor` during a fader move: coalescing as on KDE.
5. With mako, dunst or swaync running instead: confirm the `value` bar (swaync
   v0.12.6: INT32, clamped 0–100, bar at `value * 0.01`).
6. Lock with a named notification visible and another call in flight: OD-1 entry
   behaviour; gates unchanged (ADR 0024, ADR 0030).

## Order of work

0. **Requirement IDs first.** Add the Phase 1.7 rows to `docs/requirements.md` with
   owner-approved IDs — every requirement has a stable ID, and the review of this ADR
   requires the IDs to exist before implementation. No code step before this lands.
1. `internal/desktop`: an OSD sender behind a small interface (the mixer stays
   pure, ADR 0015/0017) — detection on the bus name `org.kde.plasmashell` plus
   per-owner introspection, routed interpreted-outcome events, the rules above,
   notification fallback.
2. Config: `[osd] enabled` (default `true`) in `internal/config`, and the
   `docs/config.md` row.
3. Service: forward interpreted outcomes and adapter results (not raw input or
   actions) to the sender, asynchronously, never blocking the loop.
4. Tests: unit tests with a fake behind the interface (QA-06); integration on a
   private bus via `dbus-run-session` with a fake osdService and Notifications daemon
   (ADR 0017; the D-Bus row is QA-13 — QA-09 is the headless PipeWire integration,
   not this).
5. The trials above; then the owner accepts, changes or rejects this record.

## Consequences

- **Easier:** every control change is visible on screen, naming the app (#31), and
  the shown state is the interpreted outcome or the adapter's result, so the screen
  agrees with the LEDs (ADR 0051) and the audio; the same sender later carries
  ADR 0021's "needs attention" notifications.
- **Harder:** two display paths to keep honest; the fallback gets the automated
  tests (see Trials).
- **Left open:** OD-1 (lock screen content) and OD-2 (text-only volume fallback);
  the exact wording per event (step 0's requirement rows).

## Sources (checked 2026-12-14)

- KDE plasma-workspace: `v6.2.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/shell/osd.cpp>
  (L31) and <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/shell/osd.h>
  (slots L32–50; `hideOsd` private L55–56); two-argument `volumeChanged` already in
  `v5.20.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.20.0/shell/osd.h>
  (L44–50, two-argument L48); `v5.27.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.27.0/shell/osd.cpp>
  (L44–93; clamp L200; OSD disabled L156–160, L194–196, L213–215; `showOsd` L227–246);
  `v5.12.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.12.0/lookandfeel/contents/osd/OsdItem.qml>
  (L52–86).
- GNOME Shell: <https://raw.githubusercontent.com/GNOME/gnome-shell/main/data/dbus-interfaces/org.gnome.Shell.xml>;
  **40.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/40.0/js/ui/shellDBus.js>
  (L80–100, no sender check); **47.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/47.0/js/ui/shellDBus.js>
  (L24–27, L114–116) and <https://raw.githubusercontent.com/GNOME/gnome-shell/47.0/js/ui/unlockDialog.js>
  (L131–158, lock screen); **49.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/49.0/js/ui/shellDBus.js>
  (L27–31); **50.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/50.0/js/ui/messageTray.js>
  (L855–880, L943); <https://raw.githubusercontent.com/GNOME/gnome-shell/main/js/ui/notificationDaemon.js>
  (no `value` hint).
- freedesktop Notifications spec: <https://specifications.freedesktop.org/notification/latest/protocol.html>
  (`Notify`, `replaces_id`, `NotificationClosed`); <https://specifications.freedesktop.org/notification/latest/hints.html>
  (no `value`; vendor-prefix rule).
- mako v1.10.0 <https://raw.githubusercontent.com/emersion/mako/v1.10.0/doc/mako.5.scd>
  (L194–195); swaync v0.12.6 <https://raw.githubusercontent.com/ErikReider/SwayNotificationCenter/v0.12.6/src/notiModel/notiModel.vala>
  (L141–149, L269–272) and <https://raw.githubusercontent.com/ErikReider/SwayNotificationCenter/v0.12.6/src/notification/notification.vala>
  (L292–294); dunst <https://dunst-project.org/documentation/>,
  <https://dunst-project.org/static/dunstrc2>.

Not verified: the exact Plasma release that first added the two-argument
`volumeChanged` (absent in v5.12.0, present in v5.20.0 — detection is per-owner
introspection, so the exact first release does not matter); what newer Breeze
look-and-feel packages render (the v5.27+ lnf QML lives in the breeze repo and could
not be fetched at a tag — the contract therefore treats rendering capability as
unknown and routes per target); GNOME lock-screen notification behaviour on versions
other than 47.0; dunst's `value` support (documentation only).
