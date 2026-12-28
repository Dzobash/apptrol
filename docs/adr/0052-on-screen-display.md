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
[LED-12 warning lifetime](#led-12-warning-lifetime-decided-2026-12-19). **On 2026-12-27
the owner replaced the sender's rules with a
[simple version](#2026-12-27-simple-version); where another part of this record says
something else, the simple version wins.** Builds on ADR 0017
(one session-bus connection, godbus, `internal/desktop`), ADR 0015 (the mixer has
no clock), ADR 0021 point 4, ADR 0024 (screen states), ADR 0051 (§3.1 microphone
confirmation, LED-12 problem notification, menu) and `docs/requirements.md` MUTE-07;
`docs/config.md` already reserves `[osd]` and allows `max_volume` up to 150.

## 2026-12-27: simple version

The first design tried to stay perfect while the desktop does not answer: several
unanswered messages at a time, a table for late replies, a history of closed ids. Three
full reviews of its code found 2, 9 and 9 blocking problems, each in a rare order of
events. The owner decided to drop that goal: **while the desktop does not answer, a box
shows nothing new.** That one limit makes most of the old rules unnecessary.

After the first full review of the new code the owner changed two rules on the same day:
a false "muted" is only closed, no longer replaced by "live" (rule 10), and Quit closes the
feedback too (rule 12).

**Owner decision of 2026-12-27: trust the ids of the specification.** Later reviews kept
finding rare orders of events in which the service gives the id of a closed notification to
another one at once. Apptrol no longer guards against that. The
[Desktop Notifications specification](https://specifications.freedesktop.org/notification/latest/protocol.html)
forbids it: a new id "will not be reused unless a `MAXINT` number of notifications have been
generated", and a replacement keeps the id that it replaces. So an id belongs to one
notification for good. The code gets simpler, and a lock always closes the last feedback
that Apptrol knows (rule 9). The accepted risk: a desktop that breaks the specification
could, in rare cases, leave an app name on the locked screen or hide a warning.

On the same day the owner decided that the check for app names that look like commands
stays as it is, and that the documents say it can miss some (see
[Accepted limits](#accepted-limits)).

**Words.** A *box* is one place on screen: at most one notification of Apptrol. A Notify is
*open* from the moment it is sent until its answer arrives. The *service* is the program
that shows notifications, the owner of `org.freedesktop.Notifications`.

### The rules

1. **Three boxes** *(amended on 2026-12-27 by the [fourth problem box](#2026-12-27-a-fourth-box-for-the-other-problems-owners-decision))*: feedback (volume, mute, solo, … of all targets together), the audio
   warning (LED-12) and the LED warning (ADR 0054). In the feedback box the newest result
   replaces the one before, whatever its target.
2. **One open Notify per box.** While it is open, only the newest wanted content of that
   box is remembered: one value, no queue.
3. **One decision at a time.** When the answer comes, Apptrol compares what is shown with
   what is wanted, and then replaces, closes or does nothing.

   ```text
   App 40 %  ── Notify ─────────────► (open)
   App 45 %, App 50 %, Game 10 %      only "Game 10 %" is remembered
              ◄──────── answer: 7 ──
   Game 10 % ── Notify, replaces 7 ─►
   ```

4. **No answer:** the box sends no further Notify until the answer arrives, the service's
   owner changes or the session bus reconnects. No second try and no count. The log says
   so once.
5. **An error answer:** feedback is dropped. A warning is tried again every 30 s while its
   problem lasts, or at once when a service appears. When the service disappears, or the
   session bus does, every warning that is still wanted waits 30 s from then, whether it
   was visible, had an open Notify or was waiting after an error. Only a service that
   appears ends this wait early. Example: a service that crashes on the warning, and that
   the warning's Notify starts, is started every 30 s and not without a pause.
6. **No service:** Apptrol just sends, and the bus may start one. It does not ask
   beforehand whether one can be started. The error that says there is none is logged
   once per outage of the service.
7. **The user closes a warning, or it expires:** the audio warning stays away until the
   next outage. After a restart of the service or a bus reconnect, a warning whose problem
   still lasts and that was not closed is shown again.
8. **The problem ends:** its warning is closed. If the Notify is still open, it is closed
   as soon as the answer comes.
9. **The screen is locked, inactive or unknown:** the feedback box is closed, feedback that
   still waits is dropped, and an open Notify is closed when its answer comes. This happens
   at every step into one of these states, also from one of them to the next. Apptrol then
   closes the last feedback it knows from the present service, also when that one was
   already reported closed or already closed by Apptrol: one close too many does no harm.
   New feedback then shows percentages and generic words without any name. Nothing is sent
   again on lock or unlock. The warnings name nothing and are not touched.
10. **Microphone "muted" only while confirmed,** checked again right before sending. If a
    live reading comes while the box shows, or may show, that microphone as muted, the box
    is closed; with an open Notify, as soon as the answer comes. This holds for any
    microphone. If the box is known to show something else, nothing is sent. Apptrol never
    names a microphone as live to correct a message.

    ```text
    "Mic A: muted" shown,  A is live                     → closed
    "Mic A: muted" shown,  "App 40 %" sent,  A is live   → wait for the answer:
                             answer 7 → "App 40 %" is on screen, nothing to do
                             error    → "Mic A: muted" is still there, closed
    ```
11. **`enabled = false`** drops waiting feedback and sends none; the warnings still work.
    Turning it on again never shows an old value.
12. **Quit:** nothing new is sent after Quit has returned, and all boxes (including the
    [fourth problem box](#2026-12-27-a-fourth-box-for-the-other-problems-owners-decision))
    are closed.
    The feedback is closed as in rule 9, also when it seems gone. Quit waits for an open
    Notify, so that it can be closed too, but takes about 200 ms at most, also with a silent
    bus, a stalled write or a slow log.
13. **Audio warning:** due 2 s after the audio is lost, urgency critical, never expires.
    **LED warning:** normal urgency, the desktop's own expiry. A rejected microphone open
    shows it again at most once per fault, and only when the earlier one was confirmed
    shown and is gone.
14. **KDE's native slots and the `native` key** move to a later release (OSD-02, OSD-03,
    OSD-04, OSD-16, OSD-29).

Details that follow from these rules:

- An id counts only for the unique bus name that issued it. When the owner changes or the
  bus reconnects, Apptrol forgets every id and every open Notify, and an answer from a
  former owner is discarded. A call that was given up can still be answered by the service
  that is there now: it went to the well-known name, or its own service is back. Then its
  notification is always closed: the box has started again.
- Anybody on the bus can send an answer. One from a program that was not asked changes
  nothing: the call stays open for the real one. A call to a unique name counts as answered
  only by that name. For a call to the service, the bus itself
  may only send errors, such as "no answer" or "no such service".
- When an answer gives a box another id than the last known one, the old notification is
  closed once more, also if it was already reported closed or already closed by Apptrol. It
  can still be on screen, because a report can be late and about older content:

  ```text
  5 is on screen ── Notify "App 45 %", replaces 5 ─►
                 ◄─ answer: 5 ─            "App 45 %" is on screen as 5
                 ◄─ late report: 5 closed  this was the content before "App 45 %"
                 ── Notify "App 50 %", replaces 0 ─►
                 ◄─ answer: 6 ─
                 ── close 5 ─►             only "App 50 %" stays
  ```

  So Apptrol often sends one close too many, for example for each new volume message after
  the last one has expired. The service ignores it.
- For the same reason a "muted" that was reported closed counts as "may show" in rule 10,
  until Apptrol itself has closed it.
- An id belongs to one notification for good. Only a replacement keeps the id of the one
  before.
- When the answer to a feedback Notify that must not stay arrives (locked, Quit, a false
  "muted"), the id that it names is always closed, whatever was reported or sent before.
  Apptrol's own close can overtake the replacement, and the service then shows it again:

  ```text
  5 is on screen ── Notify "App 45 %", replaces 5 ─►  (open)
  screen locks   ── close 5 ─►  the service handles this one first
                 ◄─ answer: 5 ─  "App 45 %" is on screen again as 5
                 ── close 5 ─►  gone
  ```
- A close that is reported while a feedback Notify is open can be about the old or the new
  content. The feedback then counts as visible.
- The audio and LED warnings are never replacements, so their ids are always new (the
  [fourth problem box](#2026-12-27-a-fourth-box-for-the-other-problems-owners-decision)
  replaces in place). A close reported for a new id is
  a close of that notification, also when it arrives before the answer. For this, Apptrol
  remembers the newest 64 closes while a warning's or problem box's Notify is open. If the
  close is an older one, the notification counts as visible.
- A close asks for no answer: the service reports what it closes, and nothing else about it
  matters.
- Feedback from a time without a session bus is not kept: it would be old news.
- Quitting drops feedback that still waits. From then on Apptrol only closes: what must
  not stay, such as a warning whose answer comes late.
- The two decisions of 2026-12-26 stay. A late audio warning stays on screen while its
  outage lasts: with one open Notify there is no second copy it could compete with. And
  quitting closes the audio warning.
- The log never holds up the sender. Records wait for a writer of their own, at most 64;
  what does not fit is counted. When Apptrol ends, the last records can be missing.

### Details settled by the review of 2026-12-27

The first full review of the service's part found places where the screen said more than
Apptrol knew, or said it too late. These details follow from the rules above:

- **The screen's state goes straight to the display.** The session watcher hands it over
  first, then logs it, then queues it for the mixer. The display gets it from nowhere else:
  an older "unlocked" in the queue could undo a newer lock.

  ```text
  logind: locked ──► display (at once) ──► log ──► event queue ──► mixer
  ```

- **From a sign to the answer, the screen counts as not unlocked.** When logind reports a
  change of the session or the connection breaks, the display hears `unknown` at that
  moment, even while the watcher is still busy. Reading the state takes several calls, and
  each can take seconds: `locked` goes to the display as soon as `LockedHint` says so,
  before `Active` is read, and an "unlocked" that a newer sign has overtaken is not passed
  on. The launchers and the log follow only the finished read, as before (LAUNCH-13).

  ```text
  sign ──► display: unknown ──► LockedHint=true ──► display: locked ──► Active ──► log, mixer
  ```

- **Close first, log afterwards.** This also holds for Quit, and for the audio warning when
  the service handles the end of an outage.
- **"Muted" needs something that is muted.** An app without a stream, a missing device and
  a mute that failed show "muting…". A later press that writes nothing new does not change
  that: the service tells the mixer about a failed mute. Unmuting something that is not
  there, or whose change failed, shows nothing.
- **The mixer decides whether an outcome is true, and keeps asking.** It remembers the last
  outcome that it told. The service first carries out the changes, tells the mixer which
  ones failed (`ActionFailed`), and then shows the outcome as it is by then. So only
  failures of what the outcome is about count: an app's failed volume does not hide
  "Microphone: live". After every later event the mixer checks the outcome again. Once it
  is not true any more, the display drops it if it still waits. One value is enough, because
  the feedback box remembers only one (rule 2). A message that was sent expires by itself,
  except for rule 10. What a launcher did stays true and is never dropped this way.

  ```text
  M ── "muting…" waits behind an open Notify ── M again: not muted ── dropped, never sent
  ```
- **During talk-over** the display shows the lowered percentage, because that is what is
  heard.
- **Play and Pause wait for the player's report**, for 2 s at most. The first "playing" or
  "paused" that the player reports is shown, whichever it is, and ends the wait. It also
  ends when the command was not sent at all, when the player or the session bus goes, and
  at a reload. A refusal is only logged. MPRIS does not say which report or refusal belongs
  to which command, and matching them went wrong in each new order of events. Without
  matching, the screen shows only what the player really reported. The service keeps the
  time, and the timer of an older wait never ends a newer one.
- **A launcher `name` that cannot be shown** gives the generic text, not the default name:
  the user may have set it to hide that one. A warning at load names the button. The name
  is checked as it is written, before spaces are trimmed: a line break at the end counts.
- **An app's `Name` that looks like a path or a command line** gives the generic text too.
  This check is best effort and can miss some (see [Accepted limits](#accepted-limits)).
  A desktop file made by a script can hold its command there. Every Unicode space is read
  as a plain one before that check, so a no-break or an ideographic space hides nothing
  from it; the name that is shown keeps its own spaces.

  ```text
  hidden   /home/you/bin/tool --flag   ~/tool   KEY=value   tool -v
           tool<U+00A0>--flag   ssh user@example.com   echo sample | tool   tool > out
           first; second
  shown    TCP/IP Monitor   Audio / Video   LibreOffice - Writer   GIMP 3.0
           Rock & Roll   AT&T Tool   Mail @ Work   Files (Beta)
  ```

### What they replace

| Before | Now |
|---|---|
| one queue and one id per target, plus a queue cap | one feedback box, one remembered value |
| a timeout ends the wait; retries; up to four open audio warnings | one open Notify, no retry without an answer (rule 4) |
| the reply table with marks, own-close entries, outage numbers and timeout counts | one comparison when the answer comes (rule 3) |
| "activatable" is told apart from "unavailable" beforehand | just send; the error says it (rule 6) |
| on lock: queued feedback goes out without names, and each closed one is sent again without its name | on lock: closed and dropped, nothing sent again (rule 9) |
| a rejected microphone open retries an LED warning that was never shown | the 30 s retry of rule 5 does that |
| KDE native slots as an opt-in now | a later release (rule 14) |

### Accepted limits

- A call that has already started when the screen locks or Apptrol quits still goes out,
  and may show a name until its answer comes.
- If the service shows a notification but Apptrol gets an error for it, or never an answer,
  Apptrol does not learn its id and cannot close it. A name in it can stay, also on a locked
  screen, until the service or the user closes it.
- The log is not rebuilt for this. A log that hangs still holds up whoever writes to it,
  and with it what comes next: the event loop, the session watcher and the audio adapter.
  So it can delay the closing of the audio warning at the end of an outage, the closing of
  `No valid configuration` after a first valid reload (which clears only after `ConfigChanged`
  runs), a return to "unlocked", and the start of Quit's work if the event loop hangs at
  that moment. The same holds for the watcher while the event queue is full. A lock is
  never delayed: the display hears of it as soon as the signal arrives.
- After Play or Pause, a change that somebody makes elsewhere within 2 s is shown as well.
  It is what the player reports, so it is true.
- Feedback that waits behind an open Notify is dropped at a reload of the configuration,
  also if it is still true.
- Apptrol does not follow volume changes that others make on a microphone or an output. A
  percentage of one that still waits can be out of date by the time it is sent.
- An app's name that holds a folder-like word, such as "TCP/UDP/ICMP", gives the generic
  text; the launcher's `name` can show it.
- The check of a desktop file's `Name`, and that of a program's file name, is best effort.
  It can miss a command line without any sign of one, such as "ssh example.com" or
  "tool s3cret". This is accepted, because the desktop's own app menu shows the same `Name`
  and Apptrol shows it only on an unlocked screen. The launcher's `name` replaces it.
- While the desktop does not answer, that box shows nothing new. For the audio warning
  this is one narrow exception to "never withheld": behind a service that left it
  unanswered, a later outage's warning waits too.
- After a crash of Apptrol the audio warning stays on screen until the user closes it.
  When the service answers only after Quit has given up waiting, what it shows stays, too.
  Quit also waits for a call that was given up after a change of the service, if the
  present service may have got it. If a former one got it, no answer comes, and Quit takes
  its whole 200 ms.
- A service that breaks the specification and gives the id of a closed notification to
  another one can leave a name on the locked screen or hide a warning.
- `NotificationClosed` carries only the id and the reason, not which occurrence the close
  was about. When a replacement keeps the same id, a delayed close report for the older
  content can arrive after the answer: `b.shown` already names the new occurrence, so the
  new occurrence is marked as closed and is not shown again until its problem ends and
  comes back once more.
- Apptrol's own closes of the shared problem box are counted (`ownCloses`) so that their
  late reports do not dismiss a newer occurrence. If such a report never arrives, a later
  `CloseNotification` call by another program on the same id can be counted as Apptrol's
  own close report instead: the occurrence is then not marked as dismissed, and the problem
  can be shown again although another program closed it.
- If more than 64 notifications are reported closed while a warning's Notify is open, and
  the user's own close of it is an older one, the warning counts as visible: it can come
  back after a restart of the service, and the LED warning is not shown again on a rejected
  microphone open. Apptrol never guesses that a warning was closed.
- The same 64-entry bound can forget another program's close of the id that an open
  warning or shared-problem Notify later names. If newer close reports push that close out
  before the answer arrives, Apptrol counts the notification as visible and can show it
  once more after a service restart or bus reconnect, although the other program closed it.
- A program that gives up the name of the service but keeps running keeps what it showed:
  Apptrol has forgotten those ids (OSD-18).
- D-Bus says who answered a call: the bus puts the sender into every answer, and Apptrol
  checks it. It does not say on the way who will get a call to the well-known name. If the
  service changes meanwhile, Apptrol gives the call up, as it cannot know whether an answer
  will come. It remembers one such call per box to close its notification later. If the
  service changes again before that answer, the notification of the older call stays.
- All writers share one connection (ADR 0017), so a session-bus socket that accepts nothing
  more blocks each of them. `Quit` still returns after its 200 ms, but `Bus.Run` waits for
  the display's goroutine, and that one can hang in a write. If the socket never accepts
  anything again, `Bus.Run` does not return. ADR 0053 accepts the same for the tray icon.

## 2026-12-27: a fourth box for the other problems (owner's decision)

The owner decided that a rejected reload, no valid configuration and an unplugged
controller share **one additional problem box**. This section amends the simple version
for that box only. The LED-12 audio warning and the ADR 0054 LED warning keep their own
boxes and their existing rules. The box is built for `0.4.0`, since the same day.

### Rules

1. **One box, one open Notify.** The problem box holds at most one notification. The
   general rules for one open Notify, no second try, and comparing the answer with what is
   shown and wanted apply (rules 2–4 and OSD-19), as do the close and answer handling of
   OSD-23 and OSD-25, trusting the specification's ids. It is not the feedback box, and it
   never carries the audio or LED warning.
2. **Use the tray's facts, texts and priority.** The three rows are the corresponding
   rows of `trayConditions`, in this order:

   | Priority | Tray fact | Fixed text |
   |---|---|---|
   | 1 | `no_config` (`trayFacts.noConfig`) | `No valid configuration` |
   | 2 | `controller_missing` (`trayFacts.controllerMissing`) | `Controller not connected` |
   | 3 | `reload_rejected` (`trayFacts.reloadRejected && !trayFacts.noConfig`) | `Configuration reload rejected; previous configuration active` |

   `audio_outage` and `led_output_failing` are deliberately not rows of this box. The
   service MUST give the display the same fact snapshot in the same event-loop pass in
   which it evaluates the tray line, including when the tray's published status is
   unchanged. The problem therefore becomes due and ends with the tray line, and inherits
   the tray's 5 s controller grace, its released-controller suppression (a controller
   released to another user is no problem), and its rule that a rejected reload counts only
   while a valid configuration runs. The display MUST NOT keep a second grace timer,
   controller flag or reload flag. A repeated rejected reload
   MUST still reach the display when neither the tray fact nor its text changes. The fact
   snapshot alone cannot carry that event: the service MUST also report a new rejected
   reload as an event or generation, including while `noConfig` is true.
3. **Select one current occurrence.** For `no_config` and `controller_missing`, an
   occurrence begins when its fact first becomes true, including the first evaluation at
   start, and ends when the fact becomes false. For `reload_rejected`, every rejected
   reload while a valid configuration runs begins a new occurrence and supersedes the
   earlier reload occurrence for this box, even though the tray fact remains true until a
   successful reload. The box wants the highest-priority current occurrence that has not
   been closed by the user or expired since that occurrence began. A higher-priority
   occurrence becomes wanted under the same one-open-Notify and answer comparison as any
   other content; while a Notify is open, only the newest wanted occurrence is remembered.
   When the wanted occurrence changes, the box MUST use the normal replace/close decision
   for the shown notification, not leave the old text until it expires. If the shown
   occurrence ends, the next eligible current occurrence takes its place, or the box
   closes when there is none. A replacement or withdrawal asked by Apptrol does
   not count as the user closing an occurrence.
4. **A close or expiry is per occurrence.** A notification closed by the user or expired
   is not sent again while that occurrence's problem lasts; it does not suppress the other
   problems or a later occurrence. Close reports that race a Notify answer are handled as
   OSD-23 describes, and a report for an earlier occurrence must not suppress a newer one.
   As with the feedback box, a close reported for the replaced id while a replacement
   Notify is open can be about either text, so the replacement counts as visible; and when
   a problem ends, Apptrol still closes its last shown id even after an earlier close
   report, so a late report about older content never leaves a finished problem on screen.
   **Exception:** each new rejected reload is a new event and shows its text again under
   rule 3, even after the previous copy was closed or expired. Occurrence identity, not
   text alone, distinguishes that event from the previous copy. If no valid configuration
   is running, that event instead re-arms `No valid configuration`; it does not raise
   `reload_rejected` or add a tray line. The user has just saved a file and must see that
   it failed. The one-box rules still prevent a second simultaneous copy or a second try
   while a Notify is open.
5. **Normal urgency, default expiry.** The problem box uses normal (default) urgency and
   the notification service's default `expire_timeout`, like the LED warning. It never
   becomes critical and never uses `expire_timeout = 0`; only the LED-12 audio warning is
   critical.
6. **Generic text, independent of screen state and `enabled`.** Its text names no app,
   target, device, file or path. A screen-state change therefore MUST NOT close, replace
   or send it, including on lock or unlock. `[osd] enabled = false` MUST NOT switch it off.
7. **Errors and a lost service.** Error answers and loss of the notification service or
   session bus use OSD-26's 30 s wait, whether the notification was visible, had an open
   Notify or was already waiting after an error; only a service that appears ends the wait
   early. When the wait ends, send only the currently wanted occurrence, and only if its
   problem still lasts then; never send the old text after its problem has ended. A closed
   or expired occurrence stays suppressed unless rule 4's rejected-reload exception
   applies. After a service restart or bus reconnect, ids are forgotten as OSD-18 says,
   and an occurrence that was not closed or expired may be shown again after this wait.
8. **Quit.** Quit closes all four boxes within the same approximately 200 ms limit as
   today, including an open Notify whose answer arrives while Quit waits. Nothing new is
   sent after Quit has returned.
9. **The other warnings stay separate.** The LED-12 audio warning and the LED write-fault
   warning keep their own boxes, texts, urgency and lifetime rules; neither is part of this
   shared box.

```text
same service facts, same event-loop pass
           ├─► tray line (all tray conditions)
           └─► shared problem box
                 no_config > controller_missing > reload_rejected
                 one wanted occurrence, one open Notify
```

Example: the controller is unplugged → `Controller not connected`. The user closes it →
that occurrence stays suppressed. A reload is then rejected →
`Configuration reload rejected; previous configuration active` appears. The controller
returns → nothing changes on screen, because the rejected-reload problem is still current.
If the rejected reload happens while no valid configuration is running, the event re-arms
`No valid configuration` instead.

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
   sends `replaces_id = 0` next in both cases. (Since 2026-12-27 a lock still closes the
   last id of the present service, rule 9.) The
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
   it. Apptrol does not ask beforehand; the bus's error says when there is none.

4. **Routing and rendering contract** *(the native route is planned for a later release,
   rule 14 of the [simple version](#2026-12-27-simple-version); until then everything
   uses the default route)* — no call can prove rendering (fact 1), so the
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
   OSD-16.) Above 100, app and mic targets use the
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
"Microphone Muted" — is the one exception, OSD-16); confirmed mute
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
  never a source of the text: they can hold paths or secrets. For a command, "Started" means only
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
        or blocked by a gate)
        ▼
OSD sender in internal/desktop (shared session bus, ADR 0017)
        │  four boxes, one open Notify each (simple version + fourth-box decision)
        └─ org.freedesktop.Notifications.Notify
           (later, as an opt-in: org.kde.plasmashell, /org/kde/osdService)
```

## Rules the implementation must meet

The sender's rules are those of the [simple version](#2026-12-27-simple-version). The long
rules that stood here until 2026-12-27 (per-target queues and ids, the reply table, the
LED-12 delivery check) are gone; the git history has them. What stays beside the simple
version:

- **Microphone "muted"** means ADR 0051 §3.1's confirmation for the device the column's
  control owns (default mic or fixed match, INPUT-09) and the current mute request.
- **An unmuted 0 % is a level,** shown as "<target>: 0 %" with `value` 0, never as muted.
- **The LED-12 warning is never suppressed:** not by a screen state, not by a missing bar
  and not by `[osd] enabled = false` (owner decision 2026-12-14: it is a safety warning,
  not a volume popup). Its text names no app, target or device ("Audio server not
  reachable"). It is the only notification of this record with **urgency critical** (the
  `urgency` hint, byte 2) and **`expire_timeout = 0`**: the spec says critical
  notifications should not expire automatically, Plasma sets their timeout to 0, and GNOME
  Shell gives a critical banner no timeout and shows it also while the desktop is busy or
  fullscreen (Sources). Desktop policy still decides what is visible, such as Do Not
  Disturb. If a rule here were read to conflict with ADR 0051, ADR 0051 wins. The one
  exception, an unanswered Notify, is an accepted limit above.
- **The user closing the warning is not suppression** (owner decision 2026-12-19,
  [LED-12 warning lifetime](#led-12-warning-lifetime-decided-2026-12-19)).
- **The sender never blocks the event loop:** a report of the service is work in memory
  only. It never waits for the bus or the log.

**For the later release with KDE's native slots** (OSD-02 to OSD-04, OSD-16, OSD-29):

- An unmuted 0 % never uses a native volume slot: the output and mic slots read
  `percent <= 0` as muted and the app slot `percent == 0` as "<player> Muted" (fact 1).
- A native "Microphone Muted" popup (default mic only, fact 4) is corrected with one
  `showText` carrying the live text (e.g. "Microphone: live, 40 %"), whatever the live
  level and on every Plasma version, never with `microphoneVolumeChanged` or `hide()`. A
  text slot cannot read 0 as muted and has no 100 % cap.
- On lock, Plasma 6.7 and later can hide the popup with `hide()`; through 6.6 no slot can,
  and it hides by itself after its timeout. `hide()` acts on the one shared shell OSD, so
  it may hide another program's popup early.
- These rules need a fresh look then: they were written for the old sender.

## Route: options and the owner's decision

**Decided (owner, 2026-12-14): option A** — the desktop notification is the default
route on every desktop (target name and actual percentage in the summary, `value`
hint, scoped `replaces_id`), with the KDE native slots as an opt-in
(`[osd] native = true`) routed per target as in fact 4 (moved to a later release on
2026-12-27). It reverses the order #31 and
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

**Entry into `locked`/`inactive`/`unknown`, and the way back:** rule 9 of the
[simple version](#2026-12-27-simple-version). The feedback box is closed, waiting feedback
is dropped, and nothing is sent again on lock or unlock. (Until 2026-12-27 a copy without
names was sent again on lock.) Residual exposure: a named notification whose answer never
arrives stays visible until it expires (on GNOME 47 the lock screen shows it,
`unlockDialog.js` L131–158).

- **A. Suppress (rejected).** Cost: no feedback at all at the lock screen, though the
  audio controls still work there (ADR 0024).
- **C. Allow unchanged (rejected).** Cost: gnome-shell 47 shows an existing
  notification's title and body on the lock screen (`unlockDialog.js` L131–158), so
  anyone at the desk could read app names.

*Trial:* lock the screen with a named notification visible, on KDE and in the GNOME VM: it
goes away, and neither locking nor unlocking sends anything.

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
with none, nothing is shown, and the bus's error is logged **once** per outage of the
service.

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
     AudioSnapshot ───────┴──▶ closed; the next outage shows a new one
     or Apptrol quits
```

- **Re-send after every dismissal (the previous rule, rejected).** Cost: a warning the
  user cannot get rid of while the outage lasts.
- **Re-send once after a daemon expiry (rejected).** Cost: more state for a case KDE
  and GNOME never produce; the tray carries the lasting signal.

## Logging

Following ADR 0016 and the ADR template; all records but the one about a launcher's `name`
carry `apptrol.component=desktop`,
new attributes get a constant in `internal/logattr` and a row in
`docs/log-attributes.md`. Under LOG-12 every error record carries a fixed
`error.type` and `exception.message` with a **fixed local value**: D-Bus error names
are extensible and sender-chosen, so the name is never logged verbatim — recognised
names (`...Error.ServiceUnknown`, `AccessDenied`, `NoReply`, `UnknownMethod`) map each
to fixed text, everything else to one fixed `other D-Bus error`.

| Level | Message | Attributes (besides layout, control, app id/name/type, `apptrol.button` where a button caused it, LOG-14) |
|---|---|---|
| debug | `on-screen event sent` (an acknowledged send; it does not confirm visibility) | `apptrol.osd.event` (`volume`, `mute`, `solo`, `transport`, `launcher`, `menu`, `problem`), `apptrol.osd.value` for a volume |
| debug | `notification not sent` | `apptrol.osd.event`, `error.type=notification_send_failed`, `exception.message` (fixed local value); an error, or once for a Notify without an answer after 2 s |
| debug | `notification service not known` | `error.type=notification_send_failed`; the bus refused to say who shows notifications, asked again after 30 s |
| warn | `no notification daemon` | `error.type=notification_daemon_missing`, `exception.message` (fixed local value); once per outage of the service, when the bus answers that there is none and that it cannot start one |
| debug | `notification closed; replaces id forgotten` | `apptrol.osd.notification_id`, `apptrol.osd.close_reason` |
| warn | `on-screen log records dropped` | `apptrol.osd.dropped`; writing the log took too long, so this many of the records above are missing |
| warn | `the launcher's name cannot be shown on screen; a text without a name is shown instead` | `apptrol.layout`, `apptrol.button`; at load, once per button, with `apptrol.component=config`; never the name |
| info | `problem notification closed; not sent again this outage` | `apptrol.osd.close_reason`; the audio warning, when the user closed it or it expired |

The first, second and fourth record are about one Notify. They name the layout, control,
app and button of what that Notify carried, also when something newer was reported since.
The audio warning, LED warning and shared problem box belong to no control, so their
records name none. The other records are
about a notification's id or the service, not about a control.

With the native slots, in a later release: `on-screen display route changed` (info),
`osd call failed` (debug), `apptrol.osd.route` and `apptrol.osd.reason`.

## Configuration impact

`docs/config.md` reserves `[osd]` for Phase 1.7. One key: `enabled` (bool, default
`true`; #31 asks for a switch to turn the feedback *off*). The second one, `native` (bool,
default `false`; the opt-in of route A for the KDE native slots of fact 4), comes with
those slots in a later release.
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
  desktop file (the `Name` key, e.g. "Discord"), unless it looks like a path or a
  command line (best effort, see [Accepted limits](#accepted-limits));
- unlocked only, for a `command` launcher without `name`: the program's file name
  (the last part of `command[0]`, never the folder or the arguments), or "Command
  started" for a wrapper.

Never a source of the text: media titles, the player-supplied MPRIS `Identity`, and a
launcher's configured command line, folders and arguments. Media titles are personal data
(AGENTS.md §1). A desktop file's `Name` or a script's file name can itself reveal
something, even a command line that the check misses, so the launcher's `name` is the safe
override for both defaults. While the screen is locked, inactive or unknown, OD-1 B decides what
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

*Everything about native slots, `native = true`, `showText` and `hide()` below belongs to the
later release (simple version, rule 14).*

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
   device; a lost confirmation (a fresh read shows it live) closes it;
   with the opt-in, a "Microphone Muted" popup corrected by a live read (0 % and
   above 0 %) shows the `showText` live text.
6. With the opt-in: a column on the default output → output slot; a column on the
   default mic → mic slot; a column with a fixed device match (e.g. a second, named
   microphone) → notification naming it, for its volume and its mute text alike
   (checks the route per target).
7. `dbus-monitor` during a fast fader move: one Notify at a time, the last one carries
   the final value, no stacking.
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
11. No daemon owning `org.freedesktop.Notifications`: if the bus can start one, the first
    Notify does; if it cannot, no crash, absence logged once;
    audio unaffected (ADR 0017).
12. A track with a distinctive title: the OSD shows the configured app name only,
    never the title or the player's `Identity`.
13. Lock with a named notification visible: it is closed; moving a slider then shows the
    percentage without a name; unlocking sends nothing. An LED-12 outage notification
    shows while locked with the same text as unlocked and is not touched by locking or
    unlocking; gates unchanged (LAUNCH-13/14).
14. LED-12 lifetime: stop the audio server on an all-microphone layout — the warning
    stays on screen (critical) until closed; close it — nothing more during this
    outage, also not after a restart of the notification service; restart the audio
    server and stop it again — a new warning. Note whether
    Do Not Disturb holds it back.

**Private bus, fake daemons** (`dbus-run-session`, ADR 0017; QA-13's
`APPTROL_DBUS_TEST=1`):

1. Every rule of the simple version, with answers that come late, fail or never come, and
   the service, the user and the screen acting in between.
2. Session-bus reconnect with the same textual unique name handed out: no id of the old
   bus is used on the new one.
3. A bus that can start a service: the first Notify starts it. A bus that cannot: one
   `no notification daemon` warning per outage.
4. With the next parts of #31: a microphone's confirmation is withdrawn while "muted" is
   shown or on its way (fake audio server), and a Set press swallowed by a held Cycle sends
   no "Starting <app>".
5. With the native slots, in a later release: fake `org.kde.plasmashell` with an
   introspectable `/org/kde/osdService`, routing per target as in fact 4, signature per
   owner, fallback to the notification.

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
4. `dbus-monitor` during a fader move: one Notify at a time, as on KDE.
5. With mako, dunst or swaync running instead of the stock daemon (on GNOME or KDE):
   confirm the `value` bar; on stock Plasma the popup is expected to draw none
   (unverified).
6. Lock with a named notification visible: it is closed, and nothing is sent again on lock
   or unlock; an LED-12 outage notification shows while locked with the same text as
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
   ADR 0015/0017), with the rules of the simple version.
2. Config: `[osd] enabled` (default `true`) in `internal/config`, the optional launcher `name` (string) on buttons in
   `[layouts.<name>.buttons]`, and the `docs/config.md` rows.
3. Service: forward interpreted outcomes, gate decisions and adapter results (not raw
   input or actions) to the sender, asynchronously, never blocking the loop.
4. Tests: unit tests with a fake behind the interface (QA-06); integration on a
   private bus via `dbus-run-session` with a fake Notifications daemon
   (ADR 0017; the D-Bus row is QA-13 — QA-09 is the headless PipeWire integration).
5. The trials above, before the `0.4.0` release; what they find changes this record
   by a dated note.

## Consequences

- **Easier:** every control change is visible on screen, naming the app (#31), and
  the shown state is the interpreted outcome, a gate decision or the adapter's
  result, so the screen agrees with the LEDs (ADR 0051) and the audio; the same
  sender carries ADR 0021's and ADR 0051's LED-12 notifications, and this record
  never suppresses LED-12.
- **Harder:** with the native slots, in a later release, there will be two display paths
  to keep honest.
- **Decided on 2026-12-14:** the route (option A — notification default, KDE native
  opt-in via `[osd] native = true`), OD-1 (B, redact) and OD-2 (A — text-only where no daemon draws a bar, percentage always in
  the summary).
- **Also decided on 2026-12-14:** `enabled = false` never silences the LED-12
  notification; launcher buttons get an optional `name` for their feedback, with the
  app's name or the program's file name as the default.
- **Decided on 2026-12-19:** the LED-12 warning is critical and shown once per outage;
  closed or expired means gone until the next outage, independent of the status tray
  icon (ADR 0053). The record was accepted the same day, before the trials.
- **Decided on 2026-12-26:** a late audio warning stays while its outage lasts, and
  quitting closes it.
- **Decided on 2026-12-27:** the [simple version](#2026-12-27-simple-version) of the
  sender's rules, the native slots in a later release, and the
  [shared fourth problem box](#2026-12-27-a-fourth-box-for-the-other-problems-owners-decision),
  built the same day.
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

- 2026-12-28: **Play/Pause answer window boundary (decided 2026-12-28, #396).**
  The two-second answer window for a Play or Pause command starts when the D-Bus
  `GoWithContext` send call returns (`[sentAt, sentAt + 2 s)`), comparing timestamps
  carrying Go's monotonic clock reading recorded on send return and on signal arrival
  in `DeliverSignal`. Reports queued before submission or arriving behind unrelated
  player discovery are ordered by those arrival timestamps rather than queue delivery
  order, and untimestamped reports cannot answer a timestamped wait. Accepted
  limitation: a genuinely fast player report received while `GoWithContext` is still
  executing can be ignored for on-screen feedback (playback state and LEDs still
  update normally).
- 2026-12-27: the service is connected to the sender.
  - A microphone always shows "muting…", because the confirmation of ADR 0051 §3.1 comes
    in a later version (OSD-15).
  - The LED warning waited for the detection of ADR 0054; both the 2 s warning and its
    single repeat on a rejected microphone open were connected on 2026-12-28 (#371).
  - The owner decided where a rejected reload, no valid configuration and an unplugged
    controller are shown (OSD-20): the
    [shared fourth problem box](#2026-12-27-a-fourth-box-for-the-other-problems-owners-decision).
    It was built the same day on the current simple-version rules.
- 2026-12-27: tests found two mistakes in the code that all boxes share, both with a
  service that soon gives out an id again. A late report of Apptrol's own close was taken
  for a close of the notification that has the id now, so a name could stay on a locked
  screen. And a warning that the user had closed could come back after a restart of the
  service. No rule changed (OSD-17, OSD-23).
- 2026-12-27: a review found more of these orders. Apptrol now tells its own closes from
  the user's by the reason in the report, and remembers which call a notification that it
  still has to close belongs to. A seat that puts another session in front makes the screen
  "unknown" at once, and a reload drops all feedback that waits, also a launcher's. No rule
  changed (OSD-05, OSD-09, OSD-17, OSD-23).
- 2026-12-27: the owner dropped the guard against ids that are given out again, which the
  two notes above describe (see
  [simple version](#2026-12-27-simple-version)). Apptrol trusts the specification: an id
  belongs to one notification for good. A lock always closes the last known feedback
  (OSD-17, OSD-18, OSD-19, OSD-23, OSD-26).
- 2026-12-27: the [simple version](#2026-12-27-simple-version) replaced the sender's rules.
- 2026-12-25: [ADR 0054](0054-led-write-fault-warning-and-tray-line.md) (accepted
  2026-12-25) adds the detected LED write-fault warning
  (`Controller LED output is failing`) to this record's problem notifications (always
  the desktop-notification route, never a native KDE slot, never switched off by
  `[osd] enabled = false`, a box of its own). Unlike LED-12, it uses **normal (default)
  urgency** and the **daemon's default `expire_timeout`**, dismissible (LED-12 remains the
  only critical / `expire_timeout = 0` notification). Like LED-12, it becomes due after
  **2 s** without a complete active LED frame delivered, carries no app/target/device name
  and therefore stays **unchanged across `locked`/`inactive`/`unknown`**, and is closed
  when the fault clears or is superseded. Since 2026-12-27, rules 3 to 8 and 13 of the
  simple version say when it is sent, tried again and shown once more.
  Possible limit (unverified, checked in the
  GNOME trial): detecting "gone" relies on `NotificationClosed`, so if GNOME Shell
  moves an expired banner to its message list without that signal, the repeat will not
  show (owner decision if confirmed). Detection is OS write acceptance only (not
  LED mode `"Internal"`, a broken LED, or a controller that accepts writes and hangs).
