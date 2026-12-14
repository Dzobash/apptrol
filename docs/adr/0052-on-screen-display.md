# 0052. An on-screen display for volume and mute changes

- **Status:** Proposed
- **Date:** 2026-12-14

Proposed, not decided: the owner accepts, changes or rejects this record after two
hands-on trials (one on KDE hardware, one in a GNOME VM,
[#116](https://github.com/Dzobash/apptrol/issues/116)). Covers Phase 1.7's on-screen
feedback, [#31](https://github.com/Dzobash/apptrol/issues/31). Builds on ADR 0017
(one session-bus connection, godbus, `internal/desktop`), ADR 0015 (the mixer has
no clock), ADR 0021 point 4 (notifications from the service) and ADR 0051 (the LED
language). `docs/config.md` already reserves an `[osd]` section for Phase 1.7.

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

What each desktop can show, each fact checked against the upstream source on
2026-12-14 (URLs under [Sources](#sources-checked-2026-12-14)):

1. **KDE Plasma** exports the D-Bus interface `org.kde.osdService` at object path
   `/org/kde/osdService` on the session bus (bus name `org.kde.plasmashell`), with
   these slots: `volumeChanged(i percent)`, `volumeChanged(i percent, i maximum)`,
   `microphoneVolumeChanged(i percent)`,
   `mediaPlayerVolumeChanged(i percent, s playerName, s playerIconName)`,
   `showText(s icon, s text)` and `hide()`. Verified in `shell/osd.h` at the tags
   v5.12.0, v5.27.0, v6.1.0, v6.2.0 and master: the slots exist since at least
   Plasma 5.12 — the earlier research note "6.2+" is wrong. Semantics from
   `shell/osd.cpp` (master): `volumeChanged(p)` means `volumeChanged(p, 100)`; a
   percent of 0 or less shows the muted icon with the text "Audio Muted" (for
   `mediaPlayerVolumeChanged`: "<playerName> Muted"); anything else shows a
   progress bar with a volume icon, and `showProgress` clamps the value with
   `qBound(0, percent, maximumPercent)`, so the one-argument call caps at 100.
   `mediaPlayerVolumeChanged` shows the bar with the player name as additional
   text — the "which app" #31 asks for.

2. **GNOME Shell** has `org.gnome.Shell.ShowOSD(a{sv} params)`, but it is not open:
   `js/ui/shellDBus.js` runs the method through a `DBusSenderChecker` whose allow
   list is only `org.gnome.Settings`, `org.gnome.SettingsDaemon.MediaKeys` and
   `org.freedesktop.impl.portal.desktop.gnome`; `js/misc/util.js` throws
   `Gio.DBusError.ACCESS_DENIED` for any other sender. Apptrol's own bus name is
   not on the list, so on GNOME only desktop notifications work, without a native
   volume bar.

3. **Notification daemons** (freedesktop spec):
   `org.freedesktop.Notifications.Notify(app_name, replaces_id, app_icon, summary,
   body, actions, hints, expire_timeout)` at `/org/freedesktop/Notifications`. A
   non-zero `replaces_id` updates that one notification in place and returns the
   same id. The spec's hints table has no `value` hint (unregistered hints should
   be vendor-prefixed, `x-…`), but in practice daemons draw a progress bar for a
   `value` hint of 0–100: mako documents it in mako(5); dunst shows its progress
   bar when a `value` hint is passed (`progress_bar = true`, example
   `dunstify -h int:value:12`). swaync is reported to do the same, but that could
   not be verified against its own docs — a trial item below.

4. **Flood control** (a design choice, not a sourced fact): while a fader moves, the
   mixer emits one `ControlMoved` per MIDI message. OSD calls replace the current
   OSD, and a notification with `replaces_id` updates one popup, so updates do not
   stack; throttle them to roughly 50–100 ms so a moving fader does not spam the
   bus.

```text
mixer event (ControlMoved, M/S/R, transport, launch, outside mute …)
        │
        ▼
service ──► OSD sender in internal/desktop (shared session bus, ADR 0017)
             │   one update in flight, throttled to ~50–100 ms
             ├─ org.kde.plasmashell  /org/kde/osdService   (KDE only)
             │     mediaPlayerVolumeChanged / volumeChanged / showText
             └─ org.freedesktop.Notifications  Notify      (everywhere else)
                   hints: value = 0..100, replaces_id reused
```

## Options and recommendation

**Recommendation: option A** — Plasma OSD where available, desktop notification
with `value` hint and `replaces_id` as the fallback everywhere else. It is what
#31 and `docs/requirements.md` Phase 1.7 already describe ("KDE's native volume
OSD when available, a desktop notification elsewhere"), it needs no new
dependency, and the fallback keeps every other desktop working.

**A. Plasma OSD where available, notification fallback everywhere else.** Detect
`org.kde.plasmashell` on the session bus (name-owner watch plus one probe call); on
KDE use `mediaPlayerVolumeChanged` for app volumes (bar + app name),
`volumeChanged` for outputs, `microphoneVolumeChanged` for inputs and `showText`
for mute/solo/playing/launcher states. Everywhere else — and whenever the KDE call
fails — send a freedesktop notification with the `value` hint and a reused
`replaces_id`.
- Costs: two code paths; the KDE path cannot run in CI (needs plasmashell), so the
  fallback must also be exercised on KDE; two trials before acceptance.
- Exit cost: low. The notification path is a subset of A; if the KDE OSD ever
  misbehaves, detection falls back and only the look changes.

**B. Notifications only, on every desktop.** One code path everywhere, including
KDE (whether KDE's daemon draws the bar from `value` is not verified). Costs: on
KDE the native OSD is the expected look, and text states ("muted", "solo") lose the
OSD's icon. Exit cost: trivial — the KDE path can be added later without rework.

**C. No on-screen display; LEDs only; defer the OSD part of Phase 1.7.** Costs:
#31's core wish stays unmet and 0.4.0's "see every change on screen" goal slips;
the GNOME VM trial (#116) still has value for the install tests. Exit cost: none.

## Configuration impact

`docs/config.md` reserves `[osd]` for Phase 1.7. Proposed: one key, `enabled`
(bool, default `true`) — #31 asks for a switch to turn the feedback *off*, so it is
on by default. No other keys in this record; per-event toggles would be noise.

## Privacy and safety

Notifications and OSD text carry only the configured app name (from `config.toml`,
chosen by the user), the percentage and the action ("muted", "solo", …). Never
media titles, file paths, hostnames or any secret — media titles are personal data
(AGENTS.md §1). D-Bus errors are logged by error name only. The sender must never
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

1. Move a slider: the Plasma OSD shows a bar, the app name and the percentage.
2. Press M: "<app> Muted"; press again: unmuted. Mute the app in the desktop
   applet (MUTE-07): the OSD shows that too.
3. Output column → volume bar; input column → microphone OSD.
4. `dbus-monitor` during a fast fader move: at most one call per ~50–100 ms, no
   stacking of OSDs.
5. `[osd] enabled = false`: nothing on screen; LEDs and audio still work.
6. With the `org.kde.osdService` name not owned (different shell): falls back to a
   notification with a bar; only a debug log line.
7. No notification daemon running: no crash, audio control unaffected (ADR 0017).
8. Play a track with a distinctive title: the OSD shows the app name only, never
   the title.

**GNOME VM (#116, e.g. Fedora Workstation):**

1. Move a slider: one notification appears (not a stack) with app name and
   percentage; check whether GNOME's built-in daemon draws a bar for the `value`
   hint — if not, text-only is acceptable per #31 ("without a volume bar").
2. Call `org.gnome.Shell.ShowOSD` with Apptrol's bus name: expect `AccessDenied`;
   Apptrol logs it once at debug and uses notifications, without retry spam.
3. Mute: "muted" text. `[osd] enabled = false`: silent.
4. `dbus-monitor` during a fader move: updates throttled as on KDE.
5. If mako, dunst or swaync run instead: confirm the `value` bar (swaync's support
   is unverified, see above).

## Order of work

1. `internal/desktop`: an OSD sender behind a small interface (the mixer stays
   pure, ADR 0015/0017) — KDE detection, probe call, throttle, `replaces_id` reuse,
   one in-flight call.
2. Config: `[osd] enabled` (default `true`) in `internal/config`, and the
   `docs/config.md` row.
3. Service: forward the relevant mixer events (`ControlMoved`, M/S/R, transport,
   launcher, outside mutes) to the sender, asynchronously, never blocking the loop.
4. Tests: unit tests with a fake behind the interface (QA-06); integration on a
   private bus via `dbus-run-session` with a fake osdService and a fake
   Notifications daemon (QA-09).
5. The two trials above; then the owner accepts, changes or rejects this record.

## Consequences

- **Easier:** every control change is visible on screen, naming the app (#31); the
  same sender later carries ADR 0021's "needs attention" notifications.
- **Harder:** two display paths to keep honest; the KDE path is untestable in CI,
  so the fallback gets the automated tests.
- **Left open:** the exact wording per event (Phase 1.7's requirement rows still
  need IDs); whether GNOME's daemon draws the `value` bar; swaync's `value`
  support.

## Sources (checked 2026-12-14)

- KDE Plasma, `shell/osd.h` / `shell/osd.cpp` (interface, object path, slots,
  mute at 0, `qBound` clamp):
  <https://raw.githubusercontent.com/KDE/plasma-workspace/master/shell/osd.h>,
  <https://raw.githubusercontent.com/KDE/plasma-workspace/master/shell/osd.cpp>;
  the same slots verified in the tags `v5.12.0`, `v5.27.0`, `v6.1.0`, `v6.2.0`
  (e.g. <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.12.0/shell/osd.h>).
- GNOME Shell: interface
  <https://raw.githubusercontent.com/GNOME/gnome-shell/main/data/dbus-interfaces/org.gnome.Shell.xml>,
  sender allow list in
  <https://raw.githubusercontent.com/GNOME/gnome-shell/main/js/ui/shellDBus.js>,
  `DBusSenderChecker` / `ACCESS_DENIED` in
  <https://raw.githubusercontent.com/GNOME/gnome-shell/main/js/misc/util.js>.
- freedesktop Notifications spec: `Notify` signature and `replaces_id`
  <https://specifications.freedesktop.org/notification/latest/protocol.html>;
  hints table (no `value`; vendor-prefix rule)
  <https://specifications.freedesktop.org/notification/latest/hints.html>.
- mako(5), `value` hint 0–100:
  <https://raw.githubusercontent.com/emersion/mako/master/doc/mako.5.scd>.
- dunst, `value` hint draws the progress bar:
  <https://dunst-project.org/documentation/>,
  <https://dunst-project.org/static/dunstrc2>.

Not verified: swaync's `value` hint; whether GNOME Shell's built-in notification
daemon draws a bar for `value`; the exact Plasma release that first added
`mediaPlayerVolumeChanged` (the tags prove "at least 5.12", not the first release).
