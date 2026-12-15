# 0033. R and ▶ ignore pauses shorter than half a second

- **Status:** Accepted
- **Date:** 2026-10-21

## Context

R (mode `play_pause`) and ▶ show the player's real state: lit while a player reports
`Playing` (MEDIA-09, LED-03, LED-06; ADR 0018, note of 2026-10-02). They followed every
status change at once.

When you seek in a browser video with the mouse, many web players pause the video while
you scrub, and the browser reports it over MPRIS (#163). R and ▶ blink:

```
seek inside the loaded part   →  Paused  57–100 ms  → a blink without meaning
seek beyond the loaded part   →  Paused  0.7–1.2 s  → buffering: nothing plays
```

The pause is real and no app has a bug (nothing for *Known issues*). Players that do not
pause while you seek (Spotify, VLC, Elisa, Video.js, SoundCloud) never show it.

## Decision

1. **Going dark waits.** R and ▶ go dark only when a player has stayed `Paused` for
   **500 ms**. Lighting up stays immediate. Buffering, which is longer, still darkens the
   LEDs. `Stopped` and a player that goes away darken them at once.
2. **A pause Apptrol asked for shows at once.** After R or ▶ sent `Pause`, the player's
   next `Paused` darkens the LEDs without the wait, so a press does not feel slow.
3. **Buttons act on the real status.** Only the LEDs wait. R and ▶ decide between *Play*
   and *Pause* from the player's real status, so a press during the 500 ms resumes.
4. **The mixer stays pure (ADR 0015).** It has no clock: a pause that Apptrol did not
   ask for makes the mixer emit `HoldPauseLED{BusName, Seq}`; the service starts a timer
   and, after the delay, sends `PlayerPauseSettled{BusName, Seq}`. The mixer darkens the
   LEDs only if `Seq` names the player's running hold. `Seq` comes from one counter of
   the whole mixer, so a timer for a pause that has ended, for a newer one, or for a
   player that went away and came back under the same bus name, does nothing.

```
status:  Playing ──┐ ~80 ms ┌── Playing        (seek inside the loaded part)
LED old: ●●●●●●●●●○○○○○○○●●●●●●●●
LED new: ●●●●●●●●●●●●●●●●●●●●●●●●

status:  Playing ──┐ 1 s, buffering ┌── Playing
LED new: ●●●●●●●●●●●●●○○○○○○○○○○○●●●●●
                  └ 500 ms ┘
```

5. **Logging** follows ADR 0016 (component `mixer`; no new attributes):

   | Level | Message | Attributes |
   |---|---|---|
   | debug | `short pause not shown on the LEDs` | bus name, `Identity`, `DesktopEntry` |
   | debug | `pause shown on the LEDs` | bus name, `Identity`, `DesktopEntry` |

   Together with the existing `playback status changed` (debug, desktop), the log shows
   every pause, and whether the LEDs skipped it or went dark.

   ```text
   DEBU playback status changed apptrol.component=desktop apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid> apptrol.player.status=Paused
   DEBU playback status changed apptrol.component=desktop apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid> apptrol.player.status=Playing
   DEBU short pause not shown on the LEDs apptrol.component=mixer apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid> apptrol.player.identity=Chrome
   ```

## Consequences

- Mouse seeking in a browser no longer blinks R and ▶. The same holds for any pause
  shorter than 500 ms, wanted or not.
- A pause made in the browser's own window darkens the LEDs half a second late. A
  pause made with R or ▶ does not.
- If Apptrol sends `Pause` and the player ignores it, the next real `Paused` (for
  example a seek) darkens the LEDs at once, once.
- The delay is a constant in the service (`playerPauseDelay`). A setting can come later
  if someone needs another value.

## Notes

- 2026-11-03: Ignored players (MEDIA-02) are excluded from the delay: no LED ever
  follows one, so its pause darkens at once, runs no timer and logs neither line
  (MEDIA-09, LOG-15, #224).
- 2026-12-05: Player names on one D-Bus connection are **one program** (ADR 0018's
  #254 note): they share one status, one hold and one `Pause`. A pause Apptrol asked
  for through any name darkens the LEDs at once, and R or ▶ decides from the
  program's status, also between the names' updates. The hold belongs to the program:
  its wait (ADR 0051 replaced `HoldPauseLED` and `PlayerPauseSettled` with `After` and
  `Elapsed`) is keyed by the D-Bus connection, or by the bus name of a player without
  one, not by one bus name (point 4), so it still settles after the name it started
  under left. Both debug lines name a name of the program that is not ignored and
  never an ignored one: a short pause is logged under the name whose `Playing` ended
  it, or under the program's first name that is not ignored, by bus name, when that
  `Playing` came through an ignored name; a hold that settles is logged under that
  first name too, also after the name it started under left or changed owner. The 2026-11-03 rule above applies when
  **every** name of the program is ignored. A name whose status could not be read
  (empty) never replaces the program's known status, and the adapter reads a new
  name's properties through its owner's unique name, so a name that moved on before
  the read cannot bring another program's status (MEDIA-09, MEDIA-02, MEDIA-01, #278).
  Three more points of #278. A `PlayerAdded` for a name the mixer already knows is
  a reread. The desktop adapter no longer sends one: the startup scan's own queued
  acquisition, which used to read the name again and report it as added without a
  removal, is now skipped (ADR 0018's 2026-12-14 note). The mixer still handles a
  reread this way, and a reread can observe a real short pause, e.g. a browser
  seeking at that moment. For a
  program with only that name, the new status shows at once, with no hold, as
  before names were grouped; such a seek can then blink the LEDs. For a program
  with more names the reread goes through the pause delay like any other status
  change: the queued `Paused` of its other names finds the status already `Paused`
  and could no longer start the hold. The adapter keeps a name in the set of one
  connection only, so after such a replay a status of the first owner no longer
  reaches it. And a `PlayerCommand` carries the connection that owned the chosen
  name, and the adapter sends the command there: R sends one command per program,
  so a name that moved to another program before the mixer handled the handover
  must not take it with it (MEDIA-09, MEDIA-07, MEDIA-04, MEDIA-01, #278). This is
  an implementation note; the decision above is unchanged.

  ```text
  one program, names a and b      reread of a      b's queued Paused   a, b Playing
  R, ▶ (reread → pause delay)     lit, hold        lit                 lit, hold ends
  one program, name a only        reread of a      a's queued Paused   a Playing
  R, ▶ (reread at once)           dark             dark                lit
  ```

  ```text
  one program, names a and b    before                       after
  R → Pause through a           a: dark at once              a, b: dark at once
                                b: Paused → 500 ms hold      b's Paused changes nothing
  ```
