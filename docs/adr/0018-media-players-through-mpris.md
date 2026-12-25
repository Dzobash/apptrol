# 0018. Media players through MPRIS: finding, matching and controlling them

- **Status:** Accepted
- **Date:** 2026-10-02

## Context

In Phase 1.5, ◀◀ ▶▶ ■ ▶ control media playback, and R on an app column plays and pauses
that column's app, with its LED showing that the app is playing. Media players offer
this through MPRIS on the session bus (ADR 0017). Each player has a bus name
(`org.mpris.MediaPlayer2.<name>`) and reports an `Identity` (a name for people), an
optional `DesktopEntry` (its desktop ID) and its `PlaybackStatus`.

Measured on the reference system (Kubuntu, KDE Plasma, PipeWire) on 2026-10-02:

| Bus name | `Identity` | `DesktopEntry` |
|---|---|---|
| `spotify` | `Spotify` | `spotify` |
| `firefox.instance_1_<n>` | `Mozilla firefox_firefox` | `firefox_firefox` (Snap) |
| `chromium.instance<pid>` (Google Chrome) | `Chrome` | *(none)* |
| `vivaldi.instance<pid>` | `Vivaldi` | *(none)* |
| `vlc` | `VLC media player` | `vlc` |
| `kdeconnect.mpris_…` (a phone) | `Spotify - <phone name>` | `org.kde.kdeconnect.app` |
| `plasma-browser-integration` | *(duplicates a browser's player; comes and goes)* | |
| `playerctld` | *(activatable proxy, not running)* | |

- The number in a browser's bus name changes every time the browser starts; Chromium
  based browsers all use `chromium` or their own name plus a process ID.
- `DesktopEntry` is missing for Chrome and Vivaldi. mpv has no MPRIS without the
  `mpv-mpris` plugin, although its volume works through PipeWire.
- A browser has **one** MPRIS player, even with several tabs playing. `Pause` and `Play`
  reach only the most recently used playing tab; the others keep playing.
- PipeWire has **one stream per tab**, and a paused tab's stream is corked (or closed
  and reopened corked). Idle apps (Viber) keep a corked stream open.

## Decision

1. **Finding players:** every bus name starting with `org.mpris.MediaPlayer2.` that has a
   running owner, followed live through `NameOwnerChanged`. Activatable names are never
   called, so Apptrol never starts a service by calling it.
2. **Ignored, before any matching:** `kdeconnect.*` (players on other devices),
   `playerctld` (a proxy) and `plasma-browser-integration` (a duplicate of the browsers'
   own players). Filtering first matters: the phone's Spotify reports "Spotify" too.
3. **Player and column:** an app's match list (CFG-04) is compared, as case-insensitive
   substrings, with the bus name without `.instance…`, the `Identity` and, if present,
   the `DesktopEntry`. No extra configuration. If a player matches apps on several
   controls, the first control gets it, in the order of CFG-12.
4. **Commands:** always `Play` or `Pause`, chosen from the current `PlaybackStatus`;
   never the toggle `PlayPause`, so a command reaching two players for the same media
   cannot cancel itself out.
5. **R on an app column:** pauses every playing player of the column's app; if none
   plays, plays the one that was active most recently.
6. **◀◀ ▶▶ ■ ▶:** act on the player that most recently started playing, or on the one
   pinned with `[media] player` (matched like an app). ▶ plays or pauses, ■ sends `Stop`,
   ◀◀ and ▶▶ send `Previous` and `Next`.
7. **R LED on an app column:** lit while the column's app has a stream that is not corked
   **and** a matching MPRIS player. The stream state comes from PipeWire (one stream per
   tab, so it covers every tab); the player decides whether R can do anything. A lit R
   always means that pressing it has an effect.
8. **Apps without MPRIS** (mpv without its plugin, Discord): R does nothing, logged at
   debug; the LED stays off.
9. **Logging** follows ADR 0016, so that every step from a player appearing to a button
   press can be traced: one line per record, a fixed message, attributes from
   `internal/logattr`. Records from the D-Bus adapter carry `apptrol.component=desktop`;
   decisions (which column, which player) are made in the mixer and carry `mixer`.

   | Level | Message | Attributes (besides layout, control and app, LOG-14) |
   |---|---|---|
   | info | `media player matched` | bus name, `Identity`, `DesktopEntry`, `matched_by` |
   | debug | `media player not matched` | bus name, `Identity`, `DesktopEntry` |
   | debug | `media player ignored` | bus name, `ignored_reason` (`other_device`, `proxy`, `duplicate`) |
   | debug | `media player gone`, `playback status changed` | bus name, `status` |
   | info | `paused`, `playing` (R) | button, bus name of each player commanded |
   | info | `media key` (◀◀ ▶▶ ■ ▶) | button, bus name, `selection` (`most_recent`, `pinned`) |
   | debug | `button has no function: no media player for this app` | button |
   | debug | `stream corked`, `stream uncorked` | stream id and name |
   | error | `media player command failed` | bus name, `error.type=media_command_failed`, `exception.message` |

   New attributes, in the `apptrol.` namespace (no OpenTelemetry convention exists for
   D-Bus or MPRIS): `apptrol.player.bus_name`, `apptrol.player.identity`,
   `apptrol.player.desktop_entry`, `apptrol.player.status` (`Playing`, `Paused`,
   `Stopped`), `apptrol.player.matched_by` (`bus_name`, `identity`, `desktop_entry`),
   `apptrol.player.ignored_reason`, `apptrol.player.selection` and
   `apptrol.stream.corked`. New error type: `media_command_failed`. Each gets a constant
   in `internal/logattr` and a row in `docs/log-attributes.md`; the existing test enforces both.

   Example, troubleshooting "why does R not pause Chrome?":

   ```text
   INFO media player matched apptrol.component=mixer apptrol.layout=default apptrol.control=slider2 apptrol.app.id=browser apptrol.app.name=Browser apptrol.app.type=app apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid> apptrol.player.identity=Chrome apptrol.player.matched_by=identity
   DEBU media player ignored apptrol.component=mixer apptrol.player.bus_name=org.mpris.MediaPlayer2.kdeconnect.mpris_<device id> apptrol.player.ignored_reason=other_device
   INFO paused apptrol.component=mixer apptrol.layout=default apptrol.control=slider2 apptrol.app.id=browser apptrol.app.name=Browser apptrol.app.type=app apptrol.button=R2 apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid>
   ```

## Consequences

- No new configuration for R: existing match lists find the players, including Chrome
  (through `Identity`) and Snap apps (`firefox_firefox`).
- R pauses only the last used tab of a browser; the other tabs keep playing. This is how
  browsers implement MPRIS, not an Apptrol bug, and it is listed under *Known issues* in
  the README when R ships. M silences every tab, because it acts on the streams.
- The audio adapter reports a stream's corked state to the mixer (`jfreymuth/pulse/proto`
  already provides it; changes arrive with the existing subscription).
- LED-03 (R LED off on app columns) ends with Phase 1.5; the new behaviour gets
  requirement IDs when the phase starts.
- Players on other devices cannot be controlled. If that is wanted later, it needs its
  own setting.
- With `level = "debug"`, the log shows every player Apptrol sees and why it was matched,
  ignored or left alone, so a wrong or missing match can be found without a debugger:
  `journalctl --user -u apptrol | grep apptrol.player`.

## Notes

- 2026-10-02: The R LED follows the players' `PlaybackStatus`, not the streams (replaces
  point 7): it is lit while one of the column's app's players reports *Playing*. Tested
  on the reference system, Chromium-based apps cork their stream only about 10 seconds
  after pausing, so an LED that followed the stream stayed lit after R paused the app.
  The status arrives about 10 ms after the press. Lit now means "R pauses", dark means
  "R resumes, or does nothing", which matches what pressing R does. A browser with two
  playing tabs shows R dark once the last-used tab is paused, although the other tab is
  still audible; R pausing only one tab is already a known issue.
- 2026-10-02: R never starts a *Stopped* player, only resumes a *Paused* one, like a
  keyboard's play / pause key: without history, the first paused player by name is
  resumed (MEDIA-07).
- 2026-10-02: Media keys (point 6). ▶ sends *Play* also to a stopped player, as the MPRIS
  specification expects after *Stop*: VLC and Elisa then start the track again; Spotify
  treats *Stop* as a pause (README, *Known issues*). A pinned app (`[media] player`) that
  is not running makes the media keys do nothing; they never fall back to another
  player. Players on no control count too. The ▶ LED is lit while the media-key player
  plays (LED-06), as R's LED is for its app.
- 2026-11-03: Players can belong to an output too ([ADR 0045](0045-a-player-list-on-outputs.md),
  #231). A fixed output's `player` list is matched as point 3 says for an app's match
  list, in the same first-control order; R on its column acts as point 5 says, and
  `[media] player` may name such an output (point 6). "No extra configuration" (point 3)
  still holds for apps.
- 2026-11-21: One connection, several names (point 1, MEDIA-01, #254). A program can
  own several `org.mpris.MediaPlayer2.*` names on one D-Bus connection, all on the same
  object. `PropertiesChanged` names only the connection, so the adapter keeps every
  name per connection and a change reaches all of them; a name that goes leaves the
  others followed. Signals are delivered in the order they arrive (godbus's sequential
  signal handler), also when Apptrol falls behind: godbus's default handler then
  delivers from goroutines, and an older status could come after a newer one. A player
  that takes its name a moment before it exports its object is a separate change.
- 2026-11-22: A player that is ready a moment after taking its name (point 1,
  MEDIA-01, #254). When the `Identity` read answers that the object, interface or
  property is not exported yet (`NoSuchObject`, `UnknownObject`, `UnknownInterface`,
  `UnknownMethod`, GDBus's `InvalidArgs`, `UnknownProperty`, godbus's
  `InterfaceNotFound` and `PropertyNotFound`), the name is read again after 50, 100,
  250 and 500 ms, then given up with the usual warning. A timeout is not retried, so a
  hanging player still costs one timeout (#119). The reads run on the adapter's own
  loop between signals, not in the background, one waiting player per turn: a read
  and a signal never overlap, and the signals that came during a read are handled
  after it, so the last status wins.
  A name that goes or changes owner while it waits ends its wait (debug
  `media player gone before it was ready`, or `media player gone` with its
  `PlayerRemoved` for one that was added before and waits again); the new owner is
  read from the start.
  Records, all from the desktop adapter: `media player not ready; retrying` (debug;
  bus name, `apptrol.retry.delay_s`, `error.type=media_player_unreadable`,
  `exception.message`), `media player gone before it was ready` (debug; bus name, and
  the error attributes when a read found the name without an owner), `media player
  read failed on the session bus connection` (debug; the read failed on the connection
  itself and the session ends, so the reconnect's scan finds the player again, DESK-02,
  #328, #344), `media player playback status unreadable` (debug; the player is still
  published without a status, until its first `PropertiesChanged`, #344), and, after the
  last read, the existing `media player does not answer; ignoring it` (warn).
  Known limits, accepted to keep this simple: a player that is not ready by its last
  retry (the waits add up to about a second; reads of other players can make it
  later) needs its next start; one whose Player interface comes after its `Identity`
  has no status until its first change, as before; each retry that then hangs holds
  the other players' signals for one timeout, as a first read already does; and while a
  player waits, the media keys' order of players (MEDIA-06) can be off. Two more,
  agreed with the reviewers: a player found by the startup scan and again by its own
  queued `NameOwnerChanged` starts its wait again from the first retry, so one that is
  never ready gets one more series of reads (part of #277); and one that goes during a read can be
  logged with the warning instead of at debug, as its release is handled after the
  read. A name handed on between two reads is #277; one program's names counted as
  separate players is #278.

  ```text
  x taken ── read: UnknownObject ── wait 50 ms ── read: UnknownObject ── wait 100 ms ── read: OK → added
             x released while waiting  →  wait ends, no event, no warning
  ```
- 2026-12-14: A queued name change from before the startup scan is skipped, and a
  later one applies only from the owner Apptrol knows (point 1, MEDIA-01, MEDIA-07,
  #277, #278). An implementation note; the decision stands. The adapter subscribes to
  `NameOwnerChanged` before its startup scan, so the changes from before the scan are
  replayed after it. Before, the replay of an older acquisition could publish a former
  owner that still exports its object, until the queued handover or release arrived,
  and R pressed meanwhile paused that program while the current owner played. godbus
  numbers every signal and answer of a connection in arrival order (`Signal.Sequence`,
  `Call.ResponseSequence`), and the bus sends them in the order it handled them, so a
  change that arrived before a scan answer is already in it. Each name's fence is the
  number of the bus's answer to its `GetNameOwner`, also `NameHasNoOwner`, or the
  `ListNames` answer's for any other name; a change numbered below it is skipped whole,
  with the debug record `media player name change already seen; skipped` (bus name,
  `apptrol.player.owner_old`, `apptrol.player.owner_new`,
  `apptrol.player.owner_known`). A name taken and released before the scan answered is
  never published, whether `ListNames` missed it or `GetNameOwner` answered
  `NameHasNoOwner`, and a name handed A → B → A between the subscription and the scan
  no longer publishes B. After the fence the adapter remembers each name's owner (the
  scan's answer, then each change it applies, also for a player that waits or does not
  answer; none for a name it does not hold) and applies a change only when its old
  owner is that owner, as a second line. Only a name whose owner the scan could not get
  (`GetNameOwner` failed otherwise) takes its first change from any old owner. Only
  the bus's own `NameOwnerChanged` counts, with the sender `org.freedesktop.DBus`,
  which the bus sets and godbus passes on: a client can send one straight to Apptrol,
  past the match rules, and such a copy is ignored (debug `media player name change not
  sent by the bus; ignored`). A retry reads only when its owner is still the known
  one; otherwise its wait ends (debug `media player wait ended; its name has another
  owner now`). The session loop handles one signal or one retry per turn and sends its
  events at once, so a release is never held behind later reads. The fence adds no bus call.
  The scan's own queued acquisition no longer reads a player again, so the extra
  series of retries of the 2026-11-22 note is gone too.

  ```text
  queued:  x "" → A,  x A → B        scan: x on B, its answer after both
  "" → A   before the fence → skipped    (before: A published until A → B)
  A → B    before the fence → skipped
  B → C    old B = B → applied           B removed, C read
  ```
  Later the same day, after review: before a player is published (the scan's, a new
  owner's or a retry's), the adapter asks the bus once more for its name's owner
  (`GetNameOwner`, after the property reads). The property reads (`Identity`,
  `DesktopEntry`, `PlaybackStatus`) keep their full 2-second `callTimeout` on their own
  context so slow replies within 2 seconds are not dropped (if `Identity` itself times
  out, confirmation is skipped and the read holds the loop for 2 seconds). After the
  reads, `GetNameOwner` runs on its own fresh 250 ms `confirmTimeout` context created
  right before the call is sent (well above the sub-millisecond reply time of a healthy
  bus daemon). That keeps the combined reply-wait budget of one publish at 2.25 seconds
  (`callTimeout + confirmTimeout`) instead of ~4 seconds, without letting a slow player
  or process descheduling during the read starve or skip the ownership check. These
  deadlines (2 seconds for reads, 250 ms for confirmation; 2.25 seconds combined) bound
  only the reply waits of one publish, not the total time a queued signal can wait:
  process descheduling, a blocked event send to the mixer, or a socket write blocked
  because the bus daemon stopped reading the socket (godbus sends messages synchronously
  under its output lock; in that case the whole session bus is stalled and every D-Bus
  client is affected) can extend how long a queued signal waits. A handover already made
  but still queued, or made during the read, then has a lower number than this answer.
  The same owner is published, and the answer becomes the name's fence — later dropped
  when an accepted release of that name is processed on the ordered signal stream, so
  per-process names do not grow the fence table without bound while preserving every
  ordering the fence still needs; another owner, or `NameHasNoOwner`, is not published
  (debug `media player not published; its name has another owner now`), and the queued
  change from the known owner then applies and reads the new owner; if the session is
  ending — shutting down, or the connection closed (godbus cancels the connection's
  context before it fails the waiting calls) — confirmation skips publishing rather
  than failing open, so no unconfirmed player is emitted during shutdown or from a
  closed connection before `DesktopDisconnected` (DESK-02), and an event still waiting
  for room in the event channel is dropped when the connection closes (one whose send
  happens at the very moment of the close may still go out, as one sent an instant
  earlier would, and `DesktopDisconnected` follows it); a call (whether a property
  read or the owner check) that
  failed on the connection itself (a transport-level `Call.Err` that is neither the
  bus's answer nor a timeout, e.g. a failed write — local reply decode failures after
  `Call.Err == nil` stay per-player and never end the session) is not published either,
  and it ends the session so the reconnect's
  scan finds the player again (while a non-connection `PlaybackStatus` read error is
  logged at debug and still publishes the player without a status until its first
  `PropertiesChanged`); an error the bus answered, or no answer within `confirmTimeout`
  (250 ms), while the session is alive publishes the player (fail-open; debug `media player owner
  check failed; publishing it`), so discovery never dies when the bus daemon itself
  fails or stalls (neither a slow player nor descheduling during the read can force
  fail-open on a healthy bus). It costs one short bus call per published player. Before
  publishing the startup `PlayerSnapshot`, the adapter also checks the signals already
  queued in its ordered `signalQueue` (which appends synchronously on godbus's `inWorker`
  rather than through a separate delivery goroutine, eliminating delivery lag relative
  to call replies): any earlier-confirmed player whose name already moved or was
  released in a queued post-fence `NameOwnerChanged` while later players were scanned
  is dropped from the snapshot (leaving its known owner, fence, and queued signal intact
  for the session loop to publish the new owner or finish the release with no spurious
  `PlayerRemoved`). A handover's `PlayerRemoved` now reaches the mixer before the new
  owner's read starts, not after it, so R cannot reach the old owner through a lost name
  while that read and its owner check wait up to their 2.25-second reply-wait budget
  (`callTimeout + confirmTimeout`). Only the bus's `NameOwnerChanged` counts, and only a
  `PropertiesChanged` from `/org/mpris/MediaPlayer2`.

  ```text
  queued:  x "" → A,  x A → B     (A still answers)
  "" → A   A read, GetNameOwner(x) = B → not published
  A → B    applied: B read, GetNameOwner(x) = B → B published
  ```
  A name that joins a connection the adapter already follows after the startup scan is
  published with the
  status that connection's other names hold, not the status its read returned: the read
  is newer than the connection's `PropertiesChanged` still queued, and those then reach
  every name in order. With the read's status, a queued start would reach only the old
  name, already counted as playing, and another player started before it would count
  as the last one started for the media keys and R (MEDIA-06, MEDIA-07). During the
  startup scan each name keeps its own read: the other names were read too, before the
  queued changes as well. A name the scan left waiting (not ready yet) is published
  later by a retry, after the scan, and then takes its program's status, as any name
  added after the scan does.
  Known limits:
  - **Players that start during the startup scan:** the scan reads each player at a
    different moment, after changes that are still queued. A player read as playing
    takes its place in the order when the snapshot is made, and its queued start
    changes nothing more; a player read before its start moves to the front when that
    start is handled. Of two players started while the scan runs, the media keys and R
    can therefore count the wrong one as last, until one of them changes again. This is
    as old as the scan and not part of #277 or #278.
  - A change the bus makes after its answer to the owner check cannot be known yet, as
    for any D-Bus client. The player that answer confirmed is published, and R's
    command goes to its connection, until the change's signal is handled.
  - **Fail-open on confirmation failure:** only when the session is still alive and the
    bus daemon itself fails `GetNameOwner` (an error other than `NameHasNoOwner`) or
    does not answer within its 250 ms timeout (`confirmTimeout`) — which the session bus
    daemon normally never does, and neither a slow player read nor descheduling during
    the read can cause on a healthy bus (and shutdown, a closed connection or a failed
    write skip publishing instead) — the
    adapter still publishes the player so discovery does not die. If a handover `A → B`
    (or release) is already queued (e.g., a retry or earlier acquisition reading `A`
    first), `A` is published briefly and removed when the queued handover is processed;
    an R press in that brief window goes to `A`'s connection.
  - **Blocked socket write, mixer send, or descheduling:** the context deadlines (2
    seconds for reads, 250 ms for confirmation; 2.25 seconds combined) bound only the
    reply waits of one publish. Process descheduling, a blocked event send to the mixer,
    or a socket write blocked because the bus daemon stopped reading the socket (godbus
    sends D-Bus calls synchronously under its output lock; in that case the whole
    session bus is stalled and every D-Bus client is affected) can extend how long a
    queued signal waits.
