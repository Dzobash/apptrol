# 0052. An on-screen display for volume and mute changes

- **Status:** Accepted (2026-12-19)
- **Date:** 2026-12-14

Accepted by the owner on 2026-12-19, before the two hands-on trials (one on KDE
hardware, one in a GNOME VM, [#116](https://github.com/Dzobash/apptrol/issues/116)),
so the implementation can start; the trials run before the `0.4.0` release, and what
they find changes this record by a dated note. Covers Phase 1.7's on-screen
feedback, [#31](https://github.com/Dzobash/apptrol/issues/31). The owner decisions of
2026-12-14 (route option A, OD-1 B, OD-2 A) are recorded under
[Owner decisions](#owner-decisions-2026-12-14), and those of 2026-12-19 (how long the
LED-12 warning stays) under
[LED-12 warning lifetime](#led-12-warning-lifetime-decided-2026-12-19). Builds on ADR 0017
(one session-bus connection, godbus, `internal/desktop`), ADR 0015 (the mixer has
no clock), ADR 0021 point 4, ADR 0024 (screen states), ADR 0051 (§3.1 microphone
confirmation, LED-12 problem notification, menu) and `docs/requirements.md` MUTE-07;
`docs/config.md` already reserves `[osd]` and allows `max_volume` up to 150.

## Context

The owner's scope for #31 (comment of 2026-10-02): every press and every move gets
adequate feedback on screen, and with many apps configured the display must say
*which* app and *what* happened — app name, a volume bar and the percentage for
sliders and knobs; "<app>: muted" / "unmuted" (also for mutes made outside Apptrol,
MUTE-07); "Solo: <app>"; "<app>: playing" / "paused"; launcher outcomes; buttons
without a function show nothing on screen (debug log only). Today Apptrol shows
changes only on the controller's LEDs; it already talks to the desktop over D-Bus
(one shared session-bus connection in `internal/desktop`, ADR 0017) but sends **no
desktop notifications yet** (`mixer.Notice` goes to the log only, LOG-09) — the OSD
is its first `org.freedesktop.Notifications` client.

### What each desktop can show (each fact checked against the upstream source on 2026-12-14, tagged URLs under [Sources](#sources-checked-2026-12-14))

1. **KDE Plasma.** The interface `org.kde.osdService` (the `Q_CLASSINFO` name — an
   interface, not a bus name) is exported at `/org/kde/osdService` by **plasmashell**
   (bus name `org.kde.plasmashell`), registered with `ExportAllSlots`, so only
   *public* slots are callable (v6.2.0 `shell/osd.cpp` L31). The signature is detected
   **per owner**: introspect on the current owner, re-probe on `NameOwnerChanged`.
   The public slots (v5.20.0 `shell/osd.h` L44–50; same set in v6.2.0 `osd.h` L32–49):

   | slot | notes |
   |---|---|
   | `volumeChanged(i percent)` | means `volumeChanged(p, 100)` (v6.2.0 `osd.cpp` L79–82) |
   | `volumeChanged(i percent, i maximum)` | already in **v5.20.0** (`osd.h` L48); the only slot with a maximum |
   | `microphoneVolumeChanged(i percent)` | maximum hardcoded 100 (v6.2.0 `osd.cpp` L121) |
   | `mediaPlayerVolumeChanged(i percent, s player, s icon)` | the only slot with a target label; maximum hardcoded 100 (v6.2.0 `osd.cpp` L124–132) |
   | `showText(s icon, s text)` | carries arbitrary text |
   | `hide` callable over D-Bus | version-scoped: **no** through 6.6 (`hideOsd` private, v6.6.0 `osd.h` L55–56); **yes** from 6.7 (`hide()` public, v6.7.0 `osd.h` L50) |

   Semantics (v6.2.0 `osd.cpp` L79–132, clamp L275): `percent <= 0` in the volume and
   mic slots means muted ("Audio Muted" / "Microphone Muted", L87–90, L109–112),
   `percent == 0` in the app slot means "<player> Muted" (L127–128); else a bar
   clamped with `qBound`. The output and mic slots take only a percent — **no target
   label in any version** (v6.2.0 `osd.h` L36–38); the two-argument output slot lifts
   the 100 % cap only there, not for app/mic. A *successful* call cannot prove that
   anything rendered: the OSD can be disabled in the shell settings (`init()` reads
   `Enabled`, v6.2.0 `osd.cpp` L221–223) and the installed look-and-feel cannot be
   queried. Stock Breeze **6.2 does render** the extra label and the number when
   supplied (v6.2.0 `OsdItem.qml` L79, L119); Breeze 5.12 did not (v5.12.0
   `OsdItem.qml` L52–86) — a third-party look-and-feel may render less again.
   Rendering is therefore always unknown.

2. **GNOME Shell** has `org.gnome.Shell.ShowOSD(a{sv} params)`, but per version
   Apptrol is not an allowed sender: **40.0** has no sender check (`shellDBus.js`
   L80–100); **47.0** allows only `org.gnome.Settings` and `...MediaKeys` (L24–27,
   checked at L114–116); **49.0** adds `org.freedesktop.impl.portal.desktop.gnome`
   (L27–31). On GNOME 47/49 only notifications work; the `AccessDenied` trial names
   the version.

3. **Notification daemons** (freedesktop spec). `Notify` is `susssasa{sv}i → u`
   returning `id`; the **summary is required, the body optional** (spec §9.1.2).
   `replaces_id = 0` means "new notification" (fresh id, always > 0); a non-zero id
   replaces that notification *while live on the current server* and returns the same
   value; after `NotificationClosed(id, reason)` (1 expired, 2 dismissed, 3
   `CloseNotification`, 4 undefined) the id is invalid, and after a daemon restart
   (the name's owner changes) it may name a different notification — so the sender
   forgets the id in both cases and sends `replaces_id = 0` next (rules below). The
   hints table has no `value` hint (vendor-prefix rule). In practice mako documents
   `value` 0–100, dunst and swaync draw a bar from an INT32 `value` hint (tags and
   lines under Sources); GNOME Shell's daemon ignores `value`, and stock Plasma's
   notification popup is expected to render no bar either (an unverified expectation
   against a tagged source — no line reference claimed; treated the same as GNOME
   Shell). Owning the
   name does not guarantee a *visible* banner: gnome-shell 50.0 suppresses banners
   unless policy allows or urgency is
   critical (`messageTray.js` L943; `bannerBlocked` L855–880). An **unowned** name
   can still be D-Bus activatable — mako ships `fr.emersion.mako.service.in` with
   `Name=org.freedesktop.Notifications` (v1.10.0), so the first `Notify` may activate
   it; "activatable" (in `ListActivatableNames`, not owned) is not "unavailable" (in
   no list); only the second is an outage.

4. **Routing and rendering contract** — no call can prove rendering (fact 1), so the
   **notification is the default route** for every event; the native KDE slots are a
   config opt-in (`[osd] native = true`) used per target only where the slot can
   carry the whole event. The output and mic slots take no label, so they carry the
   whole event only for a control on the **default** output or the **default** mic —
   the device those slots stand for when KDE's own volume keys use them. A control
   with a fixed device match (e.g. two named microphones, INPUT-09) would show an
   unnamed popup there, so **all** its feedback — volume and text states (muted,
   muting…, live) alike — uses the notification, opt-in or not:

   | target | native route (KDE, opt-in only) | default route |
   |---|---|---|
   | app volume | `mediaPlayerVolumeChanged` (name + bar, capped at 100; `== 0` reads as "<player> Muted" — never for an unmuted 0 %) | notification |
   | output volume, default output only | two-argument `volumeChanged` when introspected (actual percentage vs the configured maximum, no label; `<= 0` reads as "Audio Muted" — never for an unmuted 0 %) | notification |
   | mic volume, default mic only | `microphoneVolumeChanged` (capped at 100; `<= 0` reads as "Microphone Muted" — never for an unmuted 0 %) | notification |
   | any feedback of an output or mic control with a fixed device match | none | notification, always |
   | text states (muted, solo, transport, launcher, menu) of every other control | `showText` | notification |
   | problem notifications (ADR 0021 point 4; ADR 0051 §4 and LED-12) | never a native slot | notification, always |

   **Problem notifications always use the desktop-notification route, never a native
   slot.** They are the ones ADR 0021 point 4 assigns to the service's notification
   sender with the on-screen display — an invalid configuration, an unplugged
   controller — plus ADR 0051's rejected-reload and LED-12 audio-outage notifications;
   this record's sender in `internal/desktop` sends them (ADR 0021 point 4, ADR 0051
   §4: "the desktop notification and the logs"). A native `showText` would turn them
   into a transient popup on the shared OSD, gone with the OSD timeout and able to
   replace volume feedback. The notification's **summary carries the target name and
   the actual percentage**
   (e.g. "<app>: 150 %"), with the `value` hint where the daemon draws a bar (mako,
   dunst, swaync; stock GNOME Shell's daemon ignores it, and stock Plasma's popup is
   expected to draw none — unverified, fact 3). An
   unmuted 0 % never uses any native volume slot — the output and mic slots read
   `<= 0` as muted and the app slot `== 0` — so the ordinary feedback for an unmuted
   0 % on any target (output, mic or app) goes to the notification as
   "<target>: 0 %" with `value` 0; the muted icon/word is reserved for a confirmed
   mute. (The one native call at an unmuted 0 % is the mic correction — a `showText`,
   a text slot, sent when Apptrol's last native call was its own "Microphone Muted",
   under Rules.) Above 100, app and mic targets use the
   notification (their slots cap at 100); only the two-argument output slot can show
   it; the 0 %, 150 % and disabled-OSD trials check the chosen route.

### Three facts the display must never conflate: volume, requested mute, confirmed mute

Plasma conflates zero volume with mute (fact 1), and a mute press can precede a
failed audio write. The feedback event carries three separate facts:

- **volume** — a level from 0 to the control's `max_volume`; 0 % is a level, not a mute.
- **requested mute** — the mixer wants the target muted (M, or an outside mute taken
  over, MUTE-07); the write may still fail.
- **confirmed mute** — the write was accepted, or a fresh read shows the target
  muted; for a microphone exactly ADR 0051 §3.1 for the device the column's control
  owns (default mic or fixed match, INPUT-09), with nothing newer showing it live.

Mapping: v > 0 → the target's route with v; unmuted 0 → "<target>: 0 %" on the
notification route only — never a native volume slot, never the muted icon (the
mic correction — a `showText` sent when Apptrol's last native call was its own
"Microphone Muted" — is the one exception, under Rules); confirmed mute
→ "<target>: muted"; unconfirmed → "<target>: muting…"
(never "Muted" for a mic before §3.1 confirms). A failed M write shows "muting…" till
a later write or read confirms.

### Feedback comes from interpreted outcomes — mixer gate decisions and adapter results, not actions

Forwarding input events or mixer actions leaves the shown outcome undefined:
`LaunchApp` leaves the service before the launcher's running check and launch
attempt, `PlayerCommand` before the player's reply. So the service reports outcomes
from the **adapter results** — and a press the mixer gates never reaches an adapter,
so the gate decision is itself an outcome, reported from the mixer as **blocked** (a
launcher while `locked` or `inactive` without `when_locked`, and every launcher
while `unknown`, `when_locked = true` included, LAUNCH-13/14; a media button
while `inactive` — MEDIA-11 gates the transport buttons and R **only in `play_pause`
mode**, `isMediaButton` in `internal/mixer/mediakeys.go`); OD-1 B's redaction needs it:

- **Launchers:** "Starting <app>" only after the launch was attempted; "already
  running; skipped" when the check found the app; "could not tell whether <app> runs;
  not started" when inconclusive (LAUNCH-07); "not started" on failure
  (`app_start_failed`). The label is the launcher's own `name` when set (owner
  decision 2026-12-14). Without `name`, an `app` launcher uses the app's name from its
  desktop file ("Starting Discord"). A `command` launcher uses only the program's file
  name, the last part of `command[0]` without folder or arguments ("Started:
  lights-off"), and a generic "Command started" when that program is a wrapper.
  "Wrapper" is defined by the code, not by examples. Two lists already exist and
  serve different checks: the running check's (`isWrapper` in
  `internal/launcher/running.go`: `flatpak`, `snap`, the shells, `java`, `xdg-open`,
  `gtk-launch`, `gio`, the `kioclient`/`kde-open` tools, `nohup`, `pkexec`, `env`, and
  every `python*`/`perl*`) and the blocked-command check's (the keys of `wrapperSpecs`
  in `internal/config/blocked.go`, e.g. `nice`, `exec`, `time`, `setsid`, `run0`).
  For the label a program is a wrapper when it is in **either** list (the union).
  Each check keeps its own list unchanged — e.g. `nice` stays out of `isWrapper`, so
  the running check under `if_running = "skip"` behaves exactly as before. The label reads
  both lists through one helper rather than a copy, so a program added to either
  list is a wrapper for the label too; docs/config.md's examples follow that helper. The unlocked default
  shows this file name; the launcher's `name` is the safe override when even the file
  name says too much (Privacy and safety). The command line and its arguments are
  never shown: they can hold paths or secrets. For a command, "Started" means only
  that the program was started, not that the macro did what it should.
- **Transport and R:** the player's resulting state, "<player>: playing" / "paused";
  Stop / Next / Previous may not change playback, so they show as the command sent.
  The label is the **configured `name`** of the owning control — never the
  player-supplied MPRIS `Identity` verbatim (matching only, MEDIA-12) nor a media
  title; with no configured target, a generic "Player".
- **Held microphone controls** (`hold_to_talk`, cough, talk-over): press and release
  outcomes (INPUT-07, INPUT-08) as text, e.g. "Microphone: live" / "muted (hold)".
- **Outside mutes (MUTE-07):** an outside unmute taken over while another app is
  soloed is muted again by that solo; the OSD shows the resulting state.
- **Menu and problem states** (ADR 0051 §7, §4): menu open / page / close as text;
  problem notifications (ADR 0021 point 4; ADR 0051 §4's rejected reload and LED-12)
  go through the notification route only, never a native slot (fact 4). Buttons
  without a function show nothing on screen (debug log only); a Set press swallowed
  by a held Cycle (ADR 0051 D6 A) must never report a launch.

```text
mixer outcome (volume, confirmed mute, solo, transport, launcher, menu, problem,
        or blocked by a gate)  │  coalesced per control (service.Coalesce, CTRL-07)
        ▼
OSD sender in internal/desktop (shared session bus, ADR 0017)
        │  bounded per-target queue, one call in flight (rules below)
        ├─ org.kde.plasmashell, /org/kde/osdService  (KDE; opt-in, signature per owner)
        └─ org.freedesktop.Notifications.Notify      (default route, and non-KDE)
```

## Rules the implementation must meet

- **Microphone "Muted"** is shown only while ADR 0051 §3.1's confirmation holds for
  the device the column's control owns (default mic or fixed match, INPUT-09) and the
  current mute request, re-checked right before the call is sent; a read showing that
  device live withdraws it whatever its age. Withdrawal while "Muted" is visible
  corrects the screen on the route that showed it: a notification is replaced with
  its stored `replaces_id`. If the "Muted" `Notify` has not been answered yet, the
  correction waits as that target's newest queued entry (one call in flight per
  target) and goes out as soon as the reply arrives, with the id the reply
  stored. If the "Muted" call passes its timeout first, the correction goes out at
  once: with the target's stored id when it has one (the "Muted" call updated that
  id, so its late reply returns the same id and row 2 keeps it, now showing the
  correction), or with `replaces_id = 0` when it has none (the "Muted" call is then
  marked, and row 4 closes its copy when its reply comes). Either way, after the
  reply only the corrected text is on screen. This relies on the daemon applying
  one connection's calls in the order it receives them, as every daemon named in
  this record does (it handles calls one at a time); a daemon that reorders them
  can briefly show the older text — a documented residual limit that never
  concerns names, because OD-1 entry withdraws every id on lock. A native "Microphone Muted" popup (default mic only,
  fact 4) is always corrected with **one** `showText` carrying the live text (e.g.
  "Microphone: live, 40 %" or "Microphone: live, 0 %"), whatever the live level and
  on every Plasma version: a text slot cannot read 0 as muted and has no 100 % cap.
  It is sent whenever Apptrol's last native call was its own "Microphone Muted" —
  with no time limit, because Apptrol cannot know how long the shell keeps the popup
  up. If that popup had already timed out, the correction simply opens a fresh,
  correct popup; that costs nothing. `hide()` is not used for this correction: the
  mic popup names no app, and the corrected text is what the user needs.
  *Test:* the fake audio server shows the owned device live while a mute update is
  pending and while "Muted" is visible; what the fake backend shows after the live
  read is not "Muted". With a native "Microphone Muted" as Apptrol's last native call
  and a live read at 0 %, at 40 % and at 120 %, the fake (≤ 6.6 and ≥ 6.7 alike)
  receives `showText` with the live text — never `microphoneVolumeChanged` and never
  `hide()` for the correction.
- **An unmuted 0 % never uses a native KDE volume slot.** The output and mic slots read
  `percent <= 0` as muted and the app slot `percent == 0` as "<player> Muted"
  (fact 1), so an unmuted 0 % on any target — output, mic or app — is sent only to
  the notification as "<target>: 0 %" with `value` 0. **One exception:** the
  correction of a native "Microphone Muted" popup (previous rule) uses `showText` —
  a text slot, not a volume slot, so it cannot read 0 as muted; the ordinary 0 %
  feedback for that event still goes to the notification. *Test:* an unmuted mic at 0 %
  with `[osd] native = true` goes to `Notify`, never to `microphoneVolumeChanged`.
- **Notification IDs are scoped per target and per daemon owner, and every reply is
  handled by one table.** A stored `replaces_id` is valid only for the target it was
  stored for and only for the unique bus name that issued it while that name still
  owns `org.freedesktop.Notifications`; a non-zero `replaces_id` is sent only to that
  unique name, never to the well-known name. The sender forgets a stored id when
  `NotificationClosed(id, reason)` arrives for it from the owning unique name, and
  forgets **all** stored ids on an owner *replacement* — `NameOwnerChanged` with a
  non-empty old owner and a different new owner (e.g. a daemon restart) — or a
  session-bus reconnect; the next send then uses `replaces_id = 0`. An *initial
  activation* — `NameOwnerChanged` from no owner to a new owner, which the first
  `Notify` on a D-Bus-activatable daemon produces (fact 3) — is not a replacement
  and changes nothing for the call in flight. Replies and `NotificationClosed`
  signals are matched to the unique name that sent them; a signal from a unique name
  that does not own the well-known name is ignored.

  A `Notify` is **outstanding** from the moment it is sent until its reply arrives,
  its owner is replaced or the bus reconnects — its call timeout does not end it,
  because a reply can still come. While a call is outstanding the sender remembers
  the ids its owner reports closed, each with its close reason. Four events **mark**
  outstanding calls, and nothing else does:
  - entering `locked`/`inactive`/`unknown` marks every outstanding call except the
    LED-12 warning's, named or not (OD-1 B, entry item 3);
  - the LED-12 warning stopping being due marks every outstanding LED-12 call;
  - the LED-12 warning becoming **closed** marks every outstanding LED-12 call of
    the current outage (Rules, LED-12);
  - sending a newer call for the same target marks that target's older outstanding
    calls.

  **Every reply** (id N from owner O for target T) is handled by the first matching
  row — there is no other reply rule in this record:

  | # | when | then |
  |---|---|---|
  | 1 | O no longer owns the name, or the bus reconnected | discard |
  | 2 | N is an id currently stored by O for any target | nothing — N already names a live, wanted notification; a stale reply never closes it |
  | 3 | O reported N closed while this call was outstanding | nothing is stored or closed; for an LED-12 call of the current outage this sets **closed** (unless Apptrol closed N itself) before the LED-12 check runs |
  | 4 | the call is marked | `CloseNotification(N)` once, sent to O; then forgotten |
  | 5 | otherwise | store N for T |

  *Test:* one fake-daemon case per row; a daemon that shows the notification before
  returning its ID; the first `Notify(0)` activating an activatable daemon with
  `NameOwnerChanged` (no owner → owner) arriving before the reply — stored (row 5),
  the next `replaces_id` goes to that unique owner; `NotificationClosed` for a stored
  id (the next `Notify` sends 0); two updates sent with the same live id, the first
  timing out and replying after the second — the late first reply closes nothing
  (row 2); a reply after its call timed out with nothing newer sent — stored (row 5);
  a named call that timed out, then a lock, then its reply — closed (row 4); a
  name-free `Notify(0)` unanswered at lock — marked too, its late reply closed (row
  4) and one fresh redacted copy sent if still relevant (item 5); a
  named update re-using a stored redacted id, then a lock before its reply — the id
  is withdrawn on entry (OD-1 entry item 2), so the reply is not kept by row 2; a
  named launcher result, then a name-free update to the same id that fails, then a
  lock — the id is withdrawn (item 2 withdraws every stored id); a still-relevant named
  `Notify(0)` shown by the daemon but unanswered at lock — one redacted copy is sent
  (item 5) and the named one closed when its reply comes (row 4); LED-12 call A
  timed out, retry B stored, B dismissed, then A's reply — row 4 closes A and the
  warning is not sent again (B's dismissal **closed** it for this outage); LED-12
  call A timed out, retry B stored, B dismissed while A has not replied — nothing
  is sent, and A's late reply is closed by row 4; A timed out, retry B errors, then
  A's reply after its own `NotificationClosed` during the error delay — closed:
  nothing is sent, also after the 30 s delay ends; a named update to stored id N times out, a newer name-free update to
  N is answered, the screen locks, then the named reply comes — N is withdrawn on
  entry, one redacted copy is sent, the named reply is closed (row 3 or 4) and only
  the redacted copy remains; a lock during an outage leaves the LED-12 warning and
  its calls untouched; LED-12: timeout, error, 30 s delay,
  timeout — the check sends again (the error reset the count); a "Muted"
  notification shown before its reply, then a live read — after the reply only the
  corrected text is shown, in three cases: the reply comes within the timeout; it
  comes after the timeout and the target had **no** stored id ("Muted" was a
  `Notify(0)`: the correction is a new notification and row 4 closes the old copy);
  it comes after the timeout and the target **had** stored id N ("Muted" updated
  N: the correction re-uses N and row 2 keeps N); an
  LED-12 retry stored, then the earlier call's reply after its own
  `NotificationClosed` — row 3 sets **closed**, and the stored retry is closed too; two timeouts, then an
  owner replacement in the same outage — the warning is sent to the new owner; a
  `NotificationClosed` from a non-owner unique name ignored; a reply racing an owner
  replacement (owner A → owner B) discarded (row 1), all stored ids forgotten and the
  next `Notify` uses 0; a new owner that would reuse a stored id's value (never sent
  to it).
- **The LED-12 outage notification is never suppressed.** No rule in this record may
  drop, withhold or silence it: not a screen state, not a missing bar or daemon
  route, and not `[osd] enabled = false`
  (owner decision 2026-12-14: it is a safety warning, not a volume popup). ADR 0051's LED-12 requires this notification; if any rule here were read to
  conflict with ADR 0051, ADR 0051 wins — this record says so explicitly and does not
  amend ADR 0051. The bounded queue never drops it: the warning has its own slot
  outside the per-target cap and is delivered ahead of queued volume entries. If no
  daemon owns or can be activated under `org.freedesktop.Notifications` when it is
  due, the `no notification daemon` warning is logged once per outage. Its text names
  no app, target or device (e.g. "Audio server not reachable"), so OD-1 B has nothing
  to redact: it is the same while `locked`/`inactive`/`unknown` and `unlocked`, and a
  screen-state change neither withdraws, replaces nor re-sends it. It is the only
  notification of this record sent with **urgency critical** (the `urgency` hint,
  byte 2) and **`expire_timeout = 0`** (never expire): the spec says critical
  notifications should not expire automatically, Plasma sets a critical
  notification's timeout to 0, and GNOME Shell gives a critical banner no timeout,
  and shows it even with the banner setting off or while the desktop is busy or
  fullscreen (Sources). Desktop policy still decides what is visible: Plasma's Do
  Not Disturb can hold critical popups back, and GNOME hides banners while its
  banner area is blocked. Volume, mute and launcher
  feedback keep the default urgency. **The user closing it is not suppression**
  (owner decision 2026-12-19, [LED-12 warning lifetime](#led-12-warning-lifetime-decided-2026-12-19)):
  no Apptrol rule drops it, but once the user has closed it — or the daemon expired
  it anyway — it stays away until the next outage. The warning follows ADR 0051's
  outage lifecycle as one state, **due** or not, plus one flag, **closed**; every
  reply to one of its calls is handled by the reply table above:
  - **Outage numbers.** Each outage that becomes due gets a new number, and every
    LED-12 call remembers the number it was sent in. Calls and copies of an earlier
    outage are only cleaned up (rows 1–4, the withdrawal): nothing about them — a
    reply, a `NotificationClosed`, an error or a timeout — changes **closed**, the
    error delay or the timeout count of the current outage;
  - it becomes **due** after the first `AudioLost` and 2 s without an `AudioSnapshot`,
    and is sent then with `replaces_id = 0`; **closed** starts false, no error delay
    runs and the timeout count is 0 — the first send of a new outage ignores the
    gates of an earlier one;
  - **closed** becomes true when the owning unique name reports a copy of the
    current outage closed and Apptrol did not close that id itself, whatever the
    reason (1 expired, 2 dismissed, 3 closed by another caller, 4 undefined): either
    a `NotificationClosed` for a stored id; row 3 of the reply table — a close
    reported before its call's reply; or a `NotificationClosed` with reason 1, 2 or
    4 for an own-close entry of the current outage — a dismissal that won the race
    against Apptrol's close. It is set before the check below runs. The ids Apptrol
    closes itself (row 4, the sibling close below and the withdrawal) are remembered
    as own-close entries with their owner and outage number until their
    `NotificationClosed` arrives; an owner
    replacement or a session-bus reconnect forgets them, with every stored id; an
    entry is also dropped when `CloseNotification` for it returns an error (the
    copy was already gone, so no signal will come) and when row 5 stores that id
    again for that owner. A close remembered by an outstanding call records whether
    it was Apptrol's own at the moment it arrived, so row 3 can still tell after the
    entry is dropped. For such an id only reason 3 (closed by a `CloseNotification` call) counts as
    Apptrol's own close: a dismissal that wins the race against Apptrol's close
    arrives with reason 2 (or 1, 4) and is a real close. Once
    true, **closed** stays true for the rest of the outage — an owner replacement, a
    daemon appearing, a lock or a session-bus reconnect does not clear it;
  - when **closed** becomes true, Apptrol also closes the warning's other copies: a
    stored copy gets `CloseNotification` and its id is forgotten at once, and every
    outstanding call of the outage
    is marked, so its late reply closes its copy (row 4). A retry shown next to the
    dismissed copy does not stay on screen;
  - a copy whose id never arrives (its daemon never replies) cannot be matched:
    `NotificationClosed` carries only an id and a reason, so closing that copy
    cannot set **closed**, and a `NotificationClosed` for an id Apptrol does not
    know resets nothing;
  - while due and not closed, it must be **delivered**: a copy stored with, or a
    call in flight to, the current daemon. Whether the daemon shows it is desktop
    policy (Do Not Disturb, banner rules), which Apptrol cannot see. **One check**
    enforces delivery, and
    it is the only place that re-sends the warning. It runs after every event that
    touches the warning — a reply (any row of the table), a `NotificationClosed` for
    it, a call error, a call timeout, an owner change, a daemon appearing, the
    daemon's owner read after a session-bus reconnect, or the error delay ending —
    and sends it with `replaces_id = 0` when **all** of these
    hold:
    1. it is due;
    2. it is not **closed**;
    3. it has no stored id;
    4. no call for it is **in flight** — a call past its timeout no longer counts
       here (its reply is still handled by the table when it comes, and row 4 closes
       that copy if a newer one was sent);
    5. no **error delay** is running — after a call error the daemon showed
       nothing, and the next send waits 30 s;
    6. fewer than two calls to the current owner have **timed out in a row** — the
       count is reset by any reply from that owner to a call of this outage —
       success **or error**, since both prove it answers — by a
       `NotificationClosed` from it for an id of this outage (stored, or an
       own-close entry of this outage), and by a new owner;
       when the limit is reached the `notification not sent` line is logged.
    This covers a copy closed by row 4, an owner replacement (a daemon restart
    loses its copy: the warning is sent to the new owner, unless it was closed), a
    daemon that appears when none was reachable, and a session-bus reconnect: once
    the daemon's owner is read on the new connection, the check runs — an
    already-owned daemon sends no `NameOwnerChanged`. Its own initial activation is
    not a reason to send: its call is still in flight. Residual limits, documented:
    a daemon that shows the warning but never replies leaves at most two copies on
    screen, which Apptrol cannot close or match — the user closes them, and that
    does not set **closed**, so an owner replacement still sends one; a new owner
    does not prove the old copy is gone — GNOME Shell keeps its notifications in the
    shell while its D-Bus side is a separate process, so a restart of that process
    can leave the old copy on screen next to the new one, and Apptrol, having
    forgotten its id, cannot withdraw it; a daemon that accepts the call but shows
    nothing (fact 3) cannot be detected;
  - it stops being due only when an `AudioSnapshot` ends the outage; then it is
    withdrawn: `CloseNotification` with its stored id, owner-scoped, the id forgotten
    at once, and its
    outstanding calls are marked, so a reply that comes later closes its copy
    (row 4). This is the only withdrawal. **closed** is reset, so the next outage
    sends a new warning.
  The lasting signal for the rest of a closed outage is the status tray icon
  (ADR 0053). This rule does not depend on it: Apptrol cannot tell whether a tray
  icon is visible (plain GNOME has none), so the warning behaves the same with or
  without one.
  *Test:* while `locked`, an audio outage on an all-microphone layout still opens the
  notification, with the same text as unlocked; locking and unlocking during an
  outage send nothing for it; with `[osd] enabled = false` and a daemon available it
  still opens; it is sent with the `urgency` hint 2 and `expire_timeout` 0, and no
  other notification of this record is; under queue pressure (slow daemon, full
  queue) it is still delivered; with no daemon at all it is logged once per outage
  and sent when one appears; its own `Notify(0)` activating the daemon yields exactly
  one notification, not two; delivered, then the daemon restarts during the same
  outage: it is re-sent to the new owner; delivered, dismissed (reason 2), then the
  daemon restarts during the same outage: nothing is sent; delivered and expired
  (reason 1): nothing is sent for the rest of the outage; a copy Apptrol closed by
  row 4 sets nothing, and the warning is still shown; closed, then the outage ends
  and a new one starts: a new warning is sent; an `AudioSnapshot` withdraws it; an
  `AudioSnapshot` arriving before the first reply closes that notification once the
  reply arrives, also when that first call activated the daemon; a daemon that shows
  it and sends `NotificationClosed` before its reply: closed, no re-send (row 3); a
  daemon that answers with an error gets a re-send every 30 s and ends with one
  notification once it accepts; a daemon that shows nothing and never answers gets
  exactly one re-send, then the log line; a daemon that shows it and never answers
  ends with at most two copies; outage 1's copy closed before its reply, outage 1
  ends, outage 2 becomes due, then the old reply arrives — row 3 matches but outage 2
  stays not closed, and the old copy is not stored; a `NotificationClosed` for a
  withdrawn copy of outage 1 arriving during outage 2 sets nothing; call A times out,
  retry B is stored, A's late reply matches row 3 — **closed**, and B is closed with
  `CloseNotification`; closed while a retry is outstanding — its late reply is closed
  (row 4), not stored; an error in outage 1 leaves the 30 s delay running when
  outage 2 becomes due — outage 2's first send goes out at once; a session-bus
  reconnect during an outage with the daemon already owned — the check runs once the
  owner is read, and the warning is sent unless closed; call A times out, retry B is
  stored, A's late reply makes row 4 close A, and the user dismissed A first — reason
  2 for A's own-close entry sets **closed** and B is closed too (reason 3 would set
  nothing); an earlier outage's withdrawal losing the same race during a new outage
  sets nothing; outage 2 has two timeouts, then outage 1's
  withdrawal acknowledgement arrives — the count stays at two; a
  `NotificationClosed` for an id Apptrol never learned (a copy whose call never
  replied) leaves **closed** false and the count unchanged; `CloseNotification` for
  a copy already gone returns an error and its own-close entry is dropped, so a
  later copy that reuses the id is not mistaken for Apptrol's own close.
- **Session-bus reconnect resets the sender:** on reconnect every stored notification
  ID and pending reply is invalidated — a new bus can hand out the same textual
  unique name. *Test:* a fake daemon on a new bus handed the same unique name; the
  first `Notify` after the reconnect sends `replaces_id` 0.
- **Daemon detection:** an unowned `org.freedesktop.Notifications` may be D-Bus
  activatable (fact 3); the first ID-0 send may activate it — one call with the usual
  timeout. "Activatable" is told apart from "unavailable" before an outage is logged,
  once per outage. *Test:* a bus that lists the name as activatable but owns nothing,
  then a bus that lists nothing.
- **Bounded per-target queue:** at most one pending volume entry per target (latest
  wins, the trailing edge delivers the final value) plus discrete results in order up
  to a small fixed cap; on overflow the newest per target is kept. *Test:* two button
  results and two faders behind one slow call, incl. volume notification then native
  mute feedback under the opt-in.
- **The sender never blocks the event loop:** calls go out asynchronously with the
  MPRIS `callTimeout`; shutdown waits at most ~200 ms for the last update, as the
  Status-line sender does (SVC-13). *Test:* a fast drag against a slow fake daemon
  while the loop keeps answering.

## Route: options and the owner's decision

**Decided (owner, 2026-12-14): option A** — the desktop notification is the default
route on every desktop (target name and actual percentage in the summary, `value`
hint, scoped `replaces_id`), with the KDE native slots as an opt-in
(`[osd] native = true`) routed per target as in fact 4. It reverses the order #31 and
the roadmap described ("KDE's native volume OSD when available, a desktop
notification elsewhere"); the roadmap was updated on acceptance (2026-12-19) and #31
gets a comment. It needs no new dependency (godbus only, ADR 0017), and keeps every
other desktop — and a disabled or plain KDE OSD — working. Accepted costs: two code
paths; two trials before the `0.4.0` release.

- **B. Notifications only, on every desktop (rejected).** Cost: on KDE the native OSD
  is the expected look and text states ("muted", "solo") lose its icon; on stock
  GNOME the bar is missing anyway, and on stock Plasma it is expected to be
  (unverified until the KDE trial, OD-2).
- **C. No on-screen display; LEDs only; defer the OSD part of Phase 1.7 (rejected).**
  Cost: #31's core wish stays unmet and 0.4.0's "see every change on screen" goal
  slips.

## Owner decisions (2026-12-14)

**OD-1. OSD content while the screen is `locked`, `inactive` or `unknown`. Decided:
B, redact.** ADR 0024 covers launchers, ADR 0051 covers LEDs (D9 A: all the same);
neither covers OSD. The control gates are fixed and unchanged: a launcher starts
while `unlocked`, while `locked`/`inactive` only with `when_locked = true`
(LAUNCH-14), never while `unknown` (LAUNCH-13); the transport buttons and R in
`play_pause` mode send nothing while `inactive` (MEDIA-11, ADR 0030). The OSD never
makes a blocked launcher look started — it shows only the reported outcome.

While the screen is `locked`, `inactive` or `unknown`, the **percentage still shows,
and the bar where the route supports one** (the native slot's bar, the `value` hint
where the daemon draws one); actions show as generic text ("muted", "volume",
"solo") with **no app or target names**.

**Entry behaviour into `locked`/`inactive`/`unknown` (exactly):**

1. queued feedback is not dropped — it is sent redacted (the percentage and any
   supported bar kept, names stripped);
2. **every** stored id — named or not, except the LED-12 warning's (which names
   nothing, Rules) — is withdrawn: `CloseNotification` to its owner, then
   forgotten. Apptrol does not try to work out which notification may show a name:
   closing all of them is simpler and safe, and costs at most a brief flicker when
   item 5 re-sends a name-free one;
3. every outstanding call except LED-12's — in flight, or past its timeout with its
   reply still possible — is not cancelled (D-Bus has no cancel); entry marks it.
   Since item 2 forgot every stored id, row 2 of the reply table cannot keep its
   id (item 5's copies are new notifications with new ids): its reply is
   discarded if its owner was replaced (row 1), stores nothing if its id is
   already closed (row 3), and is otherwise closed once (row 4) — a harmless
   second close when item 2 already closed the same id. Residual exposure,
   documented: if no reply ever arrives and the call was a new notification
   (`replaces_id = 0`), Apptrol never learns its id and cannot withdraw it; it
   stays visible until it expires (on GNOME 47 the lock screen shows it,
   `unlockDialog.js` L131–158);
4. KDE native OSD withdrawal follows its version limits: through Plasma 6.6 no slot
   can hide the OSD (`hideOsd` private, v6.6.0 `osd.h` L55–56) and it hides by itself
   after its timeout (v6.2.0 `osd.cpp` L304–322); from Plasma 6.7 `hide()` is public
   (v6.7.0 `osd.h` L50). `hide()` takes no caller or popup ID and acts on the one
   shared shell OSD, so Apptrol can never prove the visible OSD is its own: another
   program may have replaced it since, and the OSD's timeout is a shell setting
   Apptrol cannot read. The rule therefore uses no time window and no notion of
   which popup carries a name: on entry on ≥ 6.7, `hide()` is called once if
   Apptrol sent **any** native call since the screen was last `unlocked` — it may
   then hide another program's OSD early, an accepted, harmless cost — and not
   otherwise. A native call still in flight on entry cannot be recalled (D-Bus has
   no cancel): on ≥ 6.7 `hide()` is called once more when its reply or its timeout
   comes; on ≤ 6.6 it stays visible until its timeout. While the screen is not
   `unlocked`, native calls carry only redacted text (OD-1 B), so nothing later
   needs hiding.
   Residual exposure, documented: on Plasma ≤ 6.6 a named native OSD shown just
   before locking stays up for its timeout (a few seconds) — users who want none
   keep the default notification route (`native = false`).

5. then, for every target touched by item 2 or item 3 — a withdrawn id or a
   marked call — whose feedback is still relevant, **one** redacted copy is sent
   with `replaces_id = 0`, whether or not the daemon had shown the named version
   or the feedback already was name-free; its reply is stored by row 5 as usual.

**On the way back to `unlocked`: nothing is re-sent retroactively** — a withdrawn
notification stays withdrawn until a new event arrives. The LED-12 warning is not an
exception: it names nothing, so locking never changed it and unlocking has nothing
to restore (Rules).

- **A. Suppress (rejected).** Cost: no feedback at all at the lock screen, though the
  audio controls still work there (ADR 0024).
- **C. Allow unchanged (rejected).** Cost: gnome-shell 47 shows an existing
  notification's title and body on the lock screen (`unlockDialog.js` L131–158), so
  anyone at the desk could read app names.

*Trial:* lock the screen with a named notification visible and another call in
flight, on KDE and in the GNOME VM; unlock again and check that nothing is re-sent.

**The LED-12 problem notification is kept, and never suppressed.** Accepted ADR 0051
already requires a desktop notification for an audio outage when all eight columns
are microphones (no column left for the LED pattern, LED-12). This record sends it
from the same sender in `internal/desktop` over the notification route. No rule in
this record suppresses it — not a screen state (its text names nothing, so it shows
unchanged while `locked`/`inactive`/`unknown`), not a missing bar or daemon route, and not
`[osd] enabled = false` (decided below). If any rule
here were read to conflict with ADR 0051, ADR 0051 wins; this record says so
explicitly and does not amend ADR 0051.

**LED-12 and `enabled = false` (decided 2026-12-14): no.** `[osd] enabled = false`
switches off only the ordinary feedback of this record — volume, mute, solo,
transport, button and launcher results. It never switches off problem
notifications: not the LED-12 outage notification, not ADR 0021 point 4's problem
notifications (invalid configuration, controller disconnect) and not ADR 0051 §4's
rejected-reload notification. The LED-12 warning is singled out here because it is
a safety warning, the only way to learn of an outage when no LED is left for it. While
the screen is `locked`/`inactive`/`unknown` it shows unchanged: its text names no
app, target or device.

**Launcher names (decided 2026-12-14).** Every launcher button gets an optional
`name`, shown in its feedback instead of the default label (see "Launchers" above):

```toml
[layouts.default.buttons]
r6 = { command = ["ydotool", "key", "29:1", "20:1", "20:0", "29:0"], name = "New tab" }
r8 = { command = ["handy", "--toggle-transcription"], name = "Voice typing" }
record = { command = ["~/bin/lights-off"], when_locked = true }   # "Started: lights-off"
```

While the screen is `locked`/`inactive`/`unknown` no name is shown (OD-1 B); the
launcher outcomes keep generic text: "launcher started" only for a successful start,
"launcher blocked" for a gate-blocked press, "launcher skipped" when the running
check found it running, "launcher not started" when inconclusive or failed. The
`name` is shown text only; it changes nothing about how the launcher runs or is
matched.

**OD-2. Text-only volume feedback where no daemon draws the bar. Decided: A.** #31
does not approve a "without a volume bar" exception, and the spec makes hints
optional: stock GNOME Shell's daemon ignores `value` (fact 3), and stock Plasma's
notification popup is expected to render no bar either (an unverified expectation —
fact 3), so on stock GNOME the volume feedback is text-only, and on stock Plasma it is
expected to be text-only until the KDE trial records the result (mute,
transport and launcher results still show as text). In the notification the target name and actual
percentage go in the **summary** (required); daemons that draw a bar (mako, dunst,
swaync) get the `value` hint.

- **B. Require a bar everywhere (rejected).** Cost: no volume feedback at all on
  stock GNOME, and — if the KDE trial confirms the expectation — on stock Plasma,
  contradicting #31's "every press and every move gets feedback".
- **C. Draw our own OSD window (rejected).** Cost: out of scope for Phase 1.7
  (ADR 0021).

Qualification: the default route works wherever a daemon exists or can be activated;
with none owning or activatable under `org.freedesktop.Notifications`, nothing is
shown and the absence is logged **once** per outage.

## LED-12 warning lifetime (decided 2026-12-19)

Before this decision the rules kept the LED-12 warning on screen for the whole
outage: a dismissed copy was sent again at once. The owner decided against a
warning that keeps coming back:

- **Critical, once per outage.** It is sent as critical with `expire_timeout = 0`, so
  KDE and GNOME keep it until the user closes it or the outage ends (whether it is
  visible meanwhile is desktop policy, e.g. Do Not Disturb).
- **Closed means gone until the next outage.** A user dismissal ends it for this
  outage. So does an expiry by a daemon that ignores the critical urgency: "once is
  enough", because the status tray icon (ADR 0053) shows the problem for as long as
  it lasts.
- **A daemon restart brings it back only if it was not closed.** The old copy usually
  dies with the old daemon; the new owner gets one, unless the user had closed it.
  (GNOME keeps notifications in the shell, so restarting only its D-Bus side can
  leave the old copy next to the new one — a documented limit.)
- **Independent of the tray.** Apptrol cannot tell whether a tray icon is visible, so
  the rule is the same with or without one.

```text
outage starts ──2 s──▶ warning shown (critical, never expires)
                          │
          user closes it  │  daemon restarts, not closed
       (or daemon expires)│        │
                          ▼        ▼
          stays away until     sent again to
          the outage ends      the new daemon
                          │
     AudioSnapshot ───────┴──▶ withdrawn; the next outage shows a new one
```

- **Re-send after every dismissal (the previous rule, rejected).** Cost: a warning the
  user cannot get rid of while the outage lasts.
- **Re-send once after a daemon expiry (rejected).** Cost: more state for a case KDE
  and GNOME never produce; the tray carries the lasting signal.

## Logging

Following ADR 0016 and the ADR template; all records carry `apptrol.component=desktop`,
new attributes get a constant in `internal/logattr` and a row in
`docs/log-attributes.md`. Under LOG-12 every error record carries a fixed
`error.type` and `exception.message` with a **fixed local value**: D-Bus error names
are extensible and sender-chosen, so the name is never logged verbatim — recognised
names (`...Error.ServiceUnknown`, `AccessDenied`, `NoReply`, `UnknownMethod`) map each
to fixed text, everything else to one fixed `other D-Bus error`.

| Level | Message | Attributes (besides layout, control, app id/name/type, `apptrol.button` where a button caused it, LOG-14) |
|---|---|---|
| info | `on-screen display route changed` | `apptrol.osd.route` (`kde_osd`, `notification`), `apptrol.osd.reason` |
| debug | `on-screen event sent` (an acknowledged send; neither backend confirms visibility) | `apptrol.osd.event` (`volume`, `mute`, `solo`, `transport`, `launcher`, `menu`, `problem`), `apptrol.osd.route`, `apptrol.osd.value` |
| debug | `osd call failed` | target, `error.type=osd_call_failed`, `exception.message` (fixed local value); the notification route is then tried |
| debug | `notification not sent` | `error.type=notification_send_failed`, `exception.message` (fixed local value) |
| warn | `no notification daemon` | `error.type=notification_daemon_missing`; once per outage, only when neither owned nor activatable |
| debug | `notification closed; replaces id forgotten` | `apptrol.osd.notification_id`, `apptrol.osd.close_reason` |
| info | `problem notification closed; not sent again this outage` | `apptrol.osd.close_reason`; once per outage, when **closed** becomes true |

## Configuration impact

`docs/config.md` reserves `[osd]` for Phase 1.7. Two keys — `enabled` (bool, default
`true`; #31 asks for a switch to turn the feedback *off*) and `native` (bool, default
`false`; the decided opt-in of route A for the KDE native slots of fact 4).
`enabled = false` switches off ordinary feedback only, never a problem notification
(LED-12, ADR 0021 point 4, ADR 0051 §4; Owner decisions).
One key outside `[osd]`: an optional `name` (string) on launcher buttons in
`[layouts.<name>.buttons]`, the label their feedback shows; without it, the defaults
of "Launchers" above apply. No other keys; per-event toggles would be noise.

## Privacy and safety

Notifications and OSD text carry only a name from this list, the percentage and the
action ("muted", "solo", …):

- a name configured in `config.toml` (an app, target or launcher `name`, chosen by
  the user);
- unlocked only, for an `app` launcher without `name`: the app's name from its
  desktop file (the `Name` key, e.g. "Discord");
- unlocked only, for a `command` launcher without `name`: the program's file name
  (the last part of `command[0]`, never the folder or the arguments), or "Command
  started" for a wrapper.

Never media titles, the player-supplied MPRIS `Identity`, command lines, file paths,
hostnames or any secret — media titles are personal data (AGENTS.md §1). A desktop
file's name or a script's file name can itself reveal something, so the launcher's
`name` is the safe override for both defaults. While the screen is locked, inactive or unknown, OD-1 B decides what
may be shown: the percentage and any supported bar, never app, target or launcher
names.

## Dependencies

None. `github.com/godbus/dbus/v5` v5.2.4 is already a direct dependency (ADR 0017);
the calls are written directly on the shared session-bus connection in
`internal/desktop`. A wrapper library, if ever proposed, needs the STD-32 upstream
check (AGENTS.md §6) first — not proposed here.

## Trials (run both before the `0.4.0` release)

The private-bus fakes automate routing, signatures, races and the fallback — not real
rendering; what a real look-and-feel draws is the desktop trials.

**KDE hardware:**

1. Slider on **two distinct targets**: default route — one notification with app
   name and actual percentage in the summary and the `value` hint sent; record the
   Plasma version and whether the stock popup rendered a bar (the expectation is
   text-only, unverified — OD-2); with `[osd] native = true`, the native slot per
   fact 4.
2. `max_volume = 150` at the top: on a column controlling the **default output**,
   with the opt-in and the two-argument slot introspected, 150 % on the output slot;
   on every other target (app, mic, or a fixed output device) the summary
   "<target>: 150 %" (the app and mic slots cap at 100) — checks the chosen route.
3. M: "<app>: muted", again: unmuted; an applet mute (MUTE-07) shows too.
4. Unmuted zero volume on output, mic and app alike: the ordinary feedback is the
   notification "<target>: 0 %" with `value` 0 (a bar only where the daemon draws
   one), never "Muted" — it never uses a native volume slot (`<= 0` in the
   output/mic slots, `== 0` in the app slot, reads as muted there).
5. Mic, failed write: "muting…", never "Muted" before §3.1 confirms for the owned
   device; a lost confirmation (a fresh read shows it live) corrects or withdraws it;
   with the opt-in, a "Microphone Muted" popup corrected by a live read (0 % and
   above 0 %) shows the `showText` live text.
6. With the opt-in: a column on the default output → output slot; a column on the
   default mic → mic slot; a column with a fixed device match (e.g. a second, named
   microphone) → notification naming it, for its volume and its mute text alike
   (checks the route per target).
7. `dbus-monitor` during a fast fader move: bounded coalescing, trailing edge
   delivers the final value, no stacking.
8. Vary ownership of the **bus name** `org.kde.plasmashell` (the interface name is
   `org.kde.osdService`): signature re-probed, fallback notification (text-only on
   stock Plasma — expected, unverified), one debug line.
9. `[osd] enabled = false`: no volume, mute, button or launcher feedback; problem
   notifications still open — an invalid configuration on reload and the LED-12
   outage notification, which still opens while a daemon is available (decided: never
   silenced), following ADR 0051's outage lifecycle — out after the first `AudioLost`
   and the 2 s wait, withdrawn by an `AudioSnapshot`; LEDs and audio work.
10. OSD disabled in the Plasma shell settings: the default route is unaffected; with
    `[osd] native = true` the native calls render nothing — the opt-in's trade-off.
11. No daemon owning `org.freedesktop.Notifications`: if activatable, one ID-0 call
    activates it; if neither owned nor activatable, no crash, absence logged once;
    audio unaffected (ADR 0017).
12. A track with a distinctive title: the OSD shows the configured app name only,
    never the title or the player's `Identity`.
13. Lock with a named notification visible and another call in flight: OD-1 B entry —
    the named notification is withdrawn and re-sent redacted if still relevant,
    queued feedback goes out redacted, the in-flight reply (also one arriving after
    the call timeout) only closes that one notification, unless already closed or
    its daemon owner replaced; a redacted notification updated with a name after
    unlock (same `replaces_id`) and locked again before the reply: the shared id is
    withdrawn on entry and a redacted copy sent, and the late reply leaves nothing
    named on screen; with the opt-in, lock after a native `showText`
    launcher result ("Started: <name>"): on KDE ≥ 6.7 `hide()` is called (Apptrol
    sent a native call since the last unlock), on ≤ 6.6 the OSD times out by itself
    — record the OSD's real timeout; an LED-12 outage notification shows while locked with the same text as
    unlocked and is not touched by locking or unlocking, and with
    `[osd] enabled = false` it still opens while a daemon is available (ADR 0051's
    outage lifecycle); unlocking re-sends nothing; gates unchanged (LAUNCH-13/14).
14. LED-12 lifetime: stop the audio server on an all-microphone layout — the warning
    stays on screen (critical) until closed; close it — nothing more during this
    outage; restart the audio server and stop it again — a new warning. Note whether
    Do Not Disturb holds it back.

**Private bus, fake daemons** (`dbus-run-session`, ADR 0017; QA-13's
`APPTROL_DBUS_TEST=1`):

1. Fake `org.kde.plasmashell` with an introspectable `/org/kde/osdService` plus a
   fake Notifications daemon: with the default, every event goes to the
   notification; with the opt-in, routing per target as in fact 4, signature per
   owner, re-probe on owner change, fallback when a KDE call errors; a control with
   a fixed device match goes to `Notify` even with the opt-in; the ordinary feedback
   for an unmuted 0 % on any target goes to `Notify`, never to a native volume slot
   (the mic-popup correction's `showText` is fake 4).
2. replaces_id races, closed ids and the LED-12 lifecycle: every case listed under
   *Test:* in the reply-table rule and in the LED-12 rule (Rules) — those two lists
   are the test list; they are not repeated here. Plus, with the opt-in on the
   ≥ 6.7 fake, entering `locked` after any native call since the last unlock calls
   `hide()` once, and after none calls nothing.
3. Session-bus reconnect with the same textual unique name handed out: all stored ids
   and pending replies invalidated; the first `Notify` after the reconnect sends
   `replaces_id` 0.
4. Fake audio server: the owned mic's confirmation is withdrawn while a mute update
   is pending and while "Muted" is visible; what the fake backend shows after the
   live read is not "Muted". With a native "Microphone Muted" as Apptrol's last
   native call, a live read at 0 %, 40 % and 120 % each sends `showText` with the
   live text on the ≤ 6.6 and ≥ 6.7 fakes alike — never `microphoneVolumeChanged`,
   never `hide()` for the correction.
5. Slow fake daemon: two button results and two faders behind one slow call (queue
   rule holds); a fast drag ending in a mute press shows the mute last.
6. A Set press swallowed by a held Cycle sends no "Starting <app>".
7. `ListActivatableNames` lists `org.freedesktop.Notifications` but nothing owns it:
   the first ID-0 `Notify` activates it (one call with the timeout); a bus that lists
   nothing gets the once-per-outage warning.

**GNOME VM (#116):**

1. Slider move: one notification (not a stack) with app name and actual percentage in
   the summary; note whether the daemon draws a `value` bar — stock GNOME Shell does
   not (OD-2 A); a banner may be suppressed by desktop policy (fact 3).
2. One-off, naming the GNOME version in the report: `org.gnome.Shell.ShowOSD` on stock
   GNOME Shell with Apptrol's bus name — on 47/49 expect `AccessDenied`, logged once
   at debug with a fixed `exception.message` (40.0 has no sender check); the runtime
   uses notifications.
3. Mute: "muted" text; `[osd] enabled = false`: no volume popup, but the LED-12
   outage notification still opens while a daemon is available (never silenced),
   following ADR 0051's outage lifecycle.
4. `dbus-monitor` during a fader move: coalescing as on KDE.
5. With mako, dunst or swaync running instead of the stock daemon (on GNOME or KDE):
   confirm the `value` bar; on stock Plasma the popup is expected to draw none
   (unverified).
6. Lock with a named notification visible and another call in flight: OD-1 B entry
   behaviour (withdraw, re-send redacted if still relevant; nothing re-sent on
   unlock); an LED-12 outage notification shows while locked with the same text as
   unlocked, untouched by locking or unlocking, and with
   `[osd] enabled = false` a warning still opens while a daemon is available
   (ADR 0051's outage lifecycle); gates unchanged (ADR 0024, ADR 0030).
7. LED-12 lifetime as KDE hardware item 14: the critical banner stays until closed, a closed
   one does not come back in the same outage, a new outage shows a new one.

## Order of work

0. **Requirement IDs first.** Add the Phase 1.7 rows to `docs/requirements.md` with
   owner-approved IDs — the review of this ADR requires the IDs to exist before
   implementation. No code step before this lands.
1. `internal/desktop`: an OSD sender behind a small interface (the mixer stays pure,
   ADR 0015/0017) — bus-name detection plus per-owner introspection, routed outcomes,
   the rules above, notification route by default.
2. Config: `[osd] enabled` (default `true`) and `[osd] native` (default `false`) in
   `internal/config`, the optional launcher `name` (string) on buttons in
   `[layouts.<name>.buttons]`, and the `docs/config.md` rows.
3. Service: forward interpreted outcomes, gate decisions and adapter results (not raw
   input or actions) to the sender, asynchronously, never blocking the loop.
4. Tests: unit tests with a fake behind the interface (QA-06); integration on a
   private bus via `dbus-run-session` with a fake osdService and Notifications daemon
   (ADR 0017; the D-Bus row is QA-13 — QA-09 is the headless PipeWire integration).
5. The trials above, before the `0.4.0` release; what they find changes this record
   by a dated note.

## Consequences

- **Easier:** every control change is visible on screen, naming the app (#31), and
  the shown state is the interpreted outcome, a gate decision or the adapter's
  result, so the screen agrees with the LEDs (ADR 0051) and the audio; the same
  sender carries ADR 0021's and ADR 0051's LED-12 notifications, and this record
  never suppresses LED-12.
- **Harder:** two display paths to keep honest (the notification default and the KDE
  native opt-in); both routes get the automated tests.
- **Decided on 2026-12-14:** the route (option A — notification default, KDE native
  opt-in via `[osd] native = true`), OD-1 (B, redact, with the entry behaviour
  above) and OD-2 (A — text-only where no daemon draws a bar, percentage always in
  the summary).
- **Also decided on 2026-12-14:** `enabled = false` never silences the LED-12
  notification; launcher buttons get an optional `name` for their feedback, with the
  app's name or the program's file name as the default.
- **Decided on 2026-12-19:** the LED-12 warning is critical and shown once per outage;
  closed or expired means gone until the next outage, independent of the status tray
  icon (ADR 0053). The record was accepted the same day, before the trials.
- **Left open:** the exact wording per event, settled in the implementation PR.
- **On acceptance (done 2026-12-19):** `docs/roadmap.md` names the decided route A
  (notification default, KDE native opt-in); #31's native-first wording is updated
  in a comment.

## Sources (checked 2026-12-14)

- KDE plasma-workspace `v6.2.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/shell/osd.cpp> (L31 `ExportAllSlots`; volume slots L79–103; mic slot L106–122, cap L121; app slot L124–132, cap L130; disabled OSD L221–223; clamp L275; `showOsd` timer L304–322) and <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/shell/osd.h> (public slots L32–49; `hideOsd` private L55–56) and <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/lookandfeel/org.kde.breeze/contents/osd/OsdItem.qml> (additional label L79, percentage number L119); `v6.6.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.6.0/shell/osd.h> (`hideOsd` private L55–56); `v6.7.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.7.0/shell/osd.h> (public `hide()` L50, slots L32–50); two-argument `volumeChanged` already in `v5.20.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.20.0/shell/osd.h> (L44–50, two-argument L48); `v5.12.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.12.0/lookandfeel/contents/osd/OsdItem.qml> (L52–86); `v5.27.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v5.27.0/shell/osd.cpp> (L44–93; clamp L200; `showOsd` L227–246).
- GNOME Shell `50.0` <https://raw.githubusercontent.com/GNOME/gnome-shell/50.0/data/dbus-interfaces/org.gnome.Shell.xml> (`ShowOSD`); **40.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/40.0/js/ui/shellDBus.js> (L80–100, no sender check); **47.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/47.0/js/ui/shellDBus.js> (L24–27, L114–116) and <https://raw.githubusercontent.com/GNOME/gnome-shell/47.0/js/ui/unlockDialog.js> (L131–158, lock screen); **49.0** <https://raw.githubusercontent.com/GNOME/gnome-shell/49.0/js/ui/shellDBus.js> (L27–31); `50.0` <https://raw.githubusercontent.com/GNOME/gnome-shell/50.0/js/ui/messageTray.js> (L855–880, L943) and <https://raw.githubusercontent.com/GNOME/gnome-shell/50.0/js/ui/notificationDaemon.js> (no `value` hint).
- freedesktop Notifications spec <https://specifications.freedesktop.org/notification/latest/protocol.html> (`Notify`, `replaces_id`, `NotificationClosed`) and <https://specifications.freedesktop.org/notification/latest/hints.html> (no `value`; vendor-prefix rule).
- Critical urgency, checked 2026-12-19: the spec's urgency levels <https://specifications.freedesktop.org/notification/latest/urgency-levels.html> ("Critical notifications should not automatically expire"); Plasma `v6.2.0` <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/libnotificationmanager/notification.cpp> (`Notification::Private::setUrgency`: critical sets `timeout = 0`); GNOME Shell `50.0` <https://raw.githubusercontent.com/GNOME/gnome-shell/50.0/js/ui/messageTray.js> (`_showNotificationCompleted` sets no timeout for `Urgency.CRITICAL`; `_onNotificationRequestBanner` lets a critical banner past `showBanners` and the queue cap; `_updateState` lets it show while busy or fullscreen; `bannerBlocked` still hides it).
- mako v1.10.0 <https://raw.githubusercontent.com/emersion/mako/v1.10.0/doc/mako.5.scd> (L194–195) and <https://raw.githubusercontent.com/emersion/mako/v1.10.0/fr.emersion.mako.service.in> (`[D-Bus Service] Name=org.freedesktop.Notifications` — activatable); swaync v0.12.6 <https://raw.githubusercontent.com/ErikReider/SwayNotificationCenter/v0.12.6/src/notiModel/notiModel.vala> (L141–149, L269–272) and <https://raw.githubusercontent.com/ErikReider/SwayNotificationCenter/v0.12.6/src/notification/notification.vala> (L292–294); dunst v1.12.2 <https://raw.githubusercontent.com/dunst-project/dunst/v1.12.2/src/dbus.c> (`value` hint read as INT32) and <https://raw.githubusercontent.com/dunst-project/dunst/v1.12.2/src/draw.c> (`have_progress_bar` L233; bar clamped `MIN(progress, 100)` L879–880).

Not verified: the exact Plasma release that first added the two-argument
`volumeChanged` (absent in v5.12.0, present in v5.20.0; per-owner introspection makes
the exact first release irrelevant); what a third-party look-and-feel renders
(rendering is always treated as unknown, hence the notification default); whether
stock Plasma's notification popup renders the `value` hint as a bar (this record
treats it as not drawing one, like stock GNOME Shell — no tagged source claimed);
GNOME lock-screen behaviour on versions other than 47.0.

## Notes

- 2026-12-25: [ADR 0054](0054-led-write-fault-warning-and-tray-line.md) (accepted
  2026-12-25) adds the detected LED write-fault warning
  (`Controller LED output is failing`) to this record's problem notifications (always
  the desktop-notification route, never a native KDE slot, never switched off by
  `[osd] enabled = false`, own slot outside the per-target volume queue cap,
  `no notification daemon` logged once per due fault). Unlike LED-12, it uses **normal
  (default) urgency** and the **daemon's default `expire_timeout`**, dismissible
  (LED-12 remains the only critical / `expire_timeout = 0` notification). Like LED-12,
  it becomes due after **2 s** without a complete active LED frame delivered, carries
  no app/target/device name and therefore stays **unchanged across
  `locked`/`inactive`/`unknown`** (amending OD-1 B entry items 2–3 and the reply-table
  marking rules to exempt it alongside LED-12), and is withdrawn via
  `CloseNotification` (with outstanding calls marked for reply-table row 4) when the
  fault clears or is superseded. If the fault is due and the first notification could
  not be shown (no daemon yet or error reply), rejected opens keep trying whenever no
  copy is visible or still outstanding (including a call past its timeout under the
  reply table) until one is confirmed shown, without spending the repeat. Once
  confirmed shown and gone (closed or expired) while the fault still lasts, the first
  rejected microphone open (ADR 0054 §4) shows it once more — at most one repeat per
  fault; while still visible or outstanding (or before 2 s), nothing is sent again.
  Possible limit (unverified, checked in the
  GNOME trial): detecting "gone" relies on `NotificationClosed`, so if GNOME Shell
  moves an expired banner to its message list without that signal, the repeat will not
  show (owner decision if confirmed). Detection is OS write acceptance only (not
  LED mode `"Internal"`, a broken LED, or a controller that accepts writes and hangs).
