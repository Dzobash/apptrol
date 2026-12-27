# 0051. The controller's LED language: shapes, ticks from the service, and who wins

- **Status:** Accepted
- **Date:** 2026-12-13

Decided by the owner on 2026-12-13 after an independent multi-model council: D1 A,
D2 A, D3 A, D4 A, D5 A, D6 A, D7 A, D8 B (30 s), D9 A.

Covers [#100](https://github.com/Dzobash/apptrol/issues/100),
[#101](https://github.com/Dzobash/apptrol/issues/101),
[#103](https://github.com/Dzobash/apptrol/issues/103) (Phase 1.7, 0.4.0) and
[#108](https://github.com/Dzobash/apptrol/issues/108) (moved to 0.7.0 on 2026-12-27,
was Phase 1.7, 0.4.0). Builds on
ADR 0006 (mute and solo), ADR 0015 (the mixer has no clock), ADR 0019 and ADR 0020
(buttons), ADR 0023 (LEDs after sleep), ADR 0024 and ADR 0030 (screen states),
ADR 0033 (R and ▶ ignore short pauses) and ADR 0045 (a player list on outputs). Leaves
room for Phase 2's blinking M (pick-up) and the pinned layout on Cycle
([#216](https://github.com/Dzobash/apptrol/issues/216)).

Every point marked **Owner decision** names the chosen option ("Decided: A") and keeps
the rejected options with their costs as the record of alternatives. Points marked
**Fixed rule** are not choices: they protect something earlier ADRs promise and hold
whatever the owner picked. At a glance:

| # | Question | Decided | Section |
|---|---|---|---|
| D1 | How do ticks reach the LEDs? *(architectural)* | A: the mixer says the pattern, the service animates | 1 |
| D2 | Does a running problem stop the menu from opening? | A: no, the menu opens over it; a *new highest* problem closes the menu | 3 |
| D3 | Which problems get a pattern? | A: two, no valid configuration and no audio server; third shape reserved | 4 |
| D4 | Does a problem pattern cover mute and solo LEDs? | A: yes, on app and output columns; microphone columns never | 4 |
| D5 | Marker Set without configuration? | A: `show_player` by default | 6 |
| D6 | Cycle as a modifier: does the order matter? | A: Cycle first, always | 7 |
| D7 | Do sliders and knobs work in the menu? | A: yes, and the menu stays open | 7 |
| D8 | When does an idle menu close? | B: after 30 s | 7 |
| D9 | Lock screen and other screen states? | A: everything shows the same, the menu opens too | 8 |
| Fixed | When is M on a microphone column dark? | only while the mixer wants the microphone muted and Apptrol has confirmed that mute (INPUT-09's owner exception aside); a muted microphone shows M lit, normally for under a second, at start and after a reconnect, and also for the whole audio outage and after a failed mute write until a later write or read confirms it. *(2026-12-27, accepted by the owner: section 3.1 moves to a later version; until then M follows today's LED-04.)* | 3.1 |

## Context

Today every LED is either on or off (LED-01 … LED-06). The only movement is the Record
LED's short flash (LAUNCH-08), timed by the service. It confirms that Record *asked* for
a launch: it also flashes when the launcher later finds the app running or fails to
start it, because the launcher works on its own after the request. Four wishes need
more than on and off:

1. **Problems are invisible (#100).** With no valid configuration at start, nothing is
   assigned and every LED is off (LED-05). The controller looks dead or unplugged,
   although Apptrol runs and waits. The same when the audio server is gone: the LEDs
   show mutes that cannot be applied.

   ```text
   Apptrol starts, config.toml has a typo:   S ○○○○○○○○   all dark: "is it broken?"
                                             M ○○○○○○○○
                                             R ○○○○○○○○
   ```

2. **A solo can silence everything (#101).** S5 on VLC while VLC is closed: every
   other app is silent (SOLO-02), and nothing is heard. A saved solo comes back after a
   restart (STATE-04), so this can happen unnoticed. Decided with the owner (option C
   in #101): solo keeps working, but S **blinks** while the soloed app does not play.

3. **Which column do the media keys control? (#103)** With Spotify, Chrome and VLC
   playing, R1, R2 and R5 are lit, and ▶ acts on one of them (MEDIA-06). Pressing
   Marker Set should answer: the R LED of that column blinks three times.

   ```text
   press SET:   R1 ●   R2 ●●○○●●○○●●○○ then ●   R5 ●      ▶ controls Chrome (R2)
   ```

4. **The controller cannot show its own setup (#108).** A service menu (hold Cycle,
   then Set, for 3 seconds) would show per column what is configured, page by page.

Each of these makes LEDs move, and they can meet on the same LED. So they are designed
together, as one small "language": every meaning has its own **shape**, not only its
own speed, because speed alone is hard to tell apart on a small LED.

**What is already decided and not repeated here.** #100's comment about R flickering
while a YouTube video is seeked with the mouse is covered by
[ADR 0033](0033-r-and-play-ignore-short-pauses.md): a `Paused` that the player reports
by itself darkens R and ▶ only after 500 ms (#100 proposed about 1 s; the owner
accepted 500 ms there). A pause that R or ▶ asked for, `Stopped`, and a player that goes
away darken them at once. #101's "S blinks only after about 2 seconds without playing"
uses the same idea: going into the blinking state waits, coming back to steady is
immediate.

**Constraint from ADR 0015.** The mixer (`internal/mixer`) is a pure function from
events to actions and has no clock. Anything timed comes from the service
(`internal/service`), as the Record flash (`recordFlash`) and ADR 0033's
`HoldPauseLED` → `PlayerPauseSettled` already do.

**Constraint from LED-04.** On a microphone (input) column, a lit M means "this
microphone is live". People rely on it before they speak. No new pattern may light M
on a muted microphone or darken it on a live one.

**Constraint from Phase 2 (#216).** Cycle *tapped alone* will toggle a pinned layout.
Track ◀ ▶ will step through layouts, outside the menu.

## Decision

### 1. How blinking is timed: ticks from the service, the mixer stays clockless

Two different things need time:

- **Animation**: an LED going on and off by itself (a blink, a running light).
- **Waiting decisions**: "S starts blinking after 2 s without playing", "the menu
  opens after 3 s of holding", "the menu closes after 30 s idle", "the audio-server
  pattern starts after 2 s".

**Waiting decisions (fixed rule)** reuse ADR 0033's mechanism, generalised once. Each
wait has a **reason** and a **key**, so waits for different things never replace each
other:

```text
mixer   ──After{Reason: pause, Key: <bus name of Chrome>, Seq: 41, 500 ms}──► service
mixer   ──After{Reason: pause, Key: <bus name of VLC>,    Seq: 42, 500 ms}──► service
service ──Elapsed{pause, <Chrome>, 41}──► mixer   still waiting for 41? yes → act
service ──Elapsed{pause, <VLC>,    42}──► mixer   still waiting for 42? yes → act
```

- The mixer remembers one pending `Seq` per reason and key. A new wait for the same
  reason and key replaces the old one; ending a wait forgets it.
- An `Elapsed` counts only if its `Seq` is still the pending one for its reason and
  key; anything else is stale and ignored.
- `Seq` comes from one counter for the whole mixer that is never reset, as ADR 0033's
  `holdSeq` today: a player that goes away and comes back under the same bus name never
  matches its predecessor's timer.
- Keys: the player's bus name for pauses (two players pausing in the same 500 ms keep
  their own deadlines), the column for the solo wait, none for the audio-server wait
  and the menu's waits (there is only one of each).

`HoldPauseLED` / `PlayerPauseSettled` become the `pause` reason of it.

For animation, **Owner decision (D1, architectural):** how do ticks reach the
LEDs? **Decided: A.**

```text
A. the mixer says WHAT, the service animates
   mixer ──SetLED{S5, Blink}──► LED driver (service) ──on/off every 100 ms──► controller
                                     ▲ one 100 ms ticker, running only while something moves

B. the service sends ticks INTO the mixer
   service ──Tick{n} every 100 ms──► mixer ──SetLED{S5, on/off}──► controller

C. one timer per flip
   mixer ──After{S5 off in 500 ms}──► service ──Elapsed──► mixer ──After{S5 on…}──► …
```

| | A. Mixer says the pattern, the service animates (decided) | B. Ticks into the mixer (rejected) | C. One timer per flip (rejected) |
|---|---|---|---|
| How | `SetLED` carries a pattern (`Steady`, `Blink`, …); short answers are their own action. A small LED driver (new pure package, e.g. `internal/leds`: frame = f(patterns, tick)) runs in the service loop and sends only LEDs that change. | The mixer asks for ticks while anything moves; the service sends `Tick{n}` events every 100 ms; `ledStates` computes each frame. | Generalise the wait above: a delayed event for every on/off change. |
| Mixer | Stays clockless, as for the Record flash today. Tests check "S5 is `Blink`", not frames. | Stays clockless too (ADR 0015 allows events from the service), but keeps more state: which tick each pattern started on. Every blinking test feeds ticks. | Clockless, but books a `Seq` per LED flip. |
| Cost | `SetLED` changes shape; the driver needs fake-clock tests; the Record flash moves into the driver. | 10 events per second through the event loop, batching, `Coalesce` and the fuzz test while anything blinks; more mixer state. | Many timers. Each flip must still land on the shared 100 ms grid (the fixed rule in section 2, LED-10); chained relative waits drift, so the service must hand the mixer a shared phase reference (exact fields settled in PR 1) and the mixer computes every next flip from it: most bookkeeping. |
| Exit cost | Low: the pattern list and frame function live in one package; moving them into the mixer later (B) is a contained change. | Medium: blinking logic spreads into the mixer and its tests. | High: timer bookkeeping everywhere. |

**Decided: A.** It keeps the line ADR 0015 already draws for the Record flash: the
mixer decides *what* each LED shows, the service decides *when* it is on. Below, "the
LED driver" means the new package, `internal/leds`.

**One place decides each LED (fixed rule).** The mixer resolves the order of section 3
and enforces LED-04's microphone rule (section 3.1); it sends **one pattern per LED**.
The LED driver decides nothing about meaning. It only:

- animates the patterns it gets on the shared 100 ms grid (section 2);
- draws a short answer (section 2) over the pattern of its one LED and times the
  answer's end itself (the mixer has no clock, ADR 0015). The mixer never asks for an
  answer on any LED of a microphone column (S, M or R). The only layer above an answer
  is the menu: when the menu opens, the mixer ends a running answer, and a new answer
  replaces it (section 2). When a column becomes a microphone column (for example after
  a configuration reload), the mixer ends an answer running on that column's LEDs, and
  only there. The mixer cannot know whether the answer is still running, so it sends
  that end unconditionally; an answer that has already ended is unaffected;
- holds each short answer's start tick, so the answer runs from its own beginning;
- sends only LEDs that change, and clears that record of what it sent at **every**
  re-send LED-07 and LED-09 require, the delayed ones included: on a controller
  connect and again once the controller has started up, after sleep and again once the
  controller has started up, when the audio server (re)connects and again 2 s later,
  and on the full re-send after a configuration or state change. Every LED is then sent
  again as it is in the current frame. A send that fails is never recorded as sent and
  is tried again even while nothing else moves, so a microphone M that should turn lit
  does not wait for the next event (how the driver schedules that retry: PR 1).

On stop and when another user comes to the front (LED-08, SVC-09) everything turns off
and the ticking stops.

### 2. The shapes

One tick is 100 ms; one character below is one tick (● on, ○ off). Shapes differ in
**where** (one LED or many), **how long** (endless while true, or a short answer that
ends by itself) and **rhythm**.

| Shape | Where | How long | Looks like | Means | Issue |
|---|---|---|---|---|---|
| Steady | one LED | while true | `●●●●●●●●●●●●` | today's meanings (LED-01 … LED-06) | – |
| Flash | one LED | up to 300 ms, once | `●●●` then normal | ●: a launch was requested (LAUNCH-08, exists) | – |
| Blink | one LED | endless | `●●●●●○○○○○●●●●●○○○○○` (1 s, even) | S: solo on an app that is not playing | #101 |
| Triple answer | one LED | up to 1.2 s, once | `●●○○●●○○●●○○` then normal | R (or ▶): the media keys control this column | #103 |
| Double pulse | one LED | endless | `●○●○○○○○○○●○●○○○○○○○` | **reserved:** M of a control that waits for pick-up (Phase 2); also fits #213's "fader not at OBS's level" | Phase 2 |
| Running light | column LEDs | endless | column 1 → 8, one tick each, then 4 dark ticks (1.2 s) | a problem; which rows are lit says which (below) | #100 |
| Alternating columns | column LEDs | endless | columns 1 3 5 7 / 2 4 6 8, 5 ticks each | **reserved** for a third problem (D3) | #100 |
| Menu | whole controller except microphone columns | while open | Cycle blinks; the page's LEDs (section 7) | the service menu is open | #108 |

The running light, drawn over one cycle (ticks 0 … 11). Microphone columns are never
part of it (section 3); here column 3 is a microphone:

```text
tick     0 1 2 3 4 5 6 7 8 9 10 11
col 1    ● ○ ○ ○ ○ ○ ○ ○ ○ ○ ○  ○
col 2    ○ ● ○ ○ ○ ○ ○ ○ ○ ○ ○  ○
col 3    (microphone: shows LED-04 as always)
col 4    ○ ○ ○ ● ○ ○ ○ ○ ○ ○ ○  ○
 …
col 8    ○ ○ ○ ○ ○ ○ ○ ● ○ ○ ○  ○      ticks 8–11: all dark, then again

S+M+R lit in the moving column  →  no valid configuration
  M+R lit, S stays dark         →  no connection to the audio server
```

The two running lights differ only in the S row, so the docs PR that describes the LEDs
(there is no LED page yet) shows a picture of **both**, side by side.

How they stay apart:

- **Blink vs. double pulse**: same length of cycle, different rhythm (one long glow vs.
  two short taps), and on different LEDs (S vs. M).
- **Blink vs. triple answer**: the answer stops by itself after three quick blinks and
  only comes after a press; the blink goes on while the reason lasts.
- **One LED vs. running light**: a problem moves across the controller; nothing else
  does.
- **Menu**: the blinking Cycle LED marks it. In Phase 2 a *steady* Cycle LED means "the
  pinned layout is active", so the two do not clash.

**Short answers: start, restart, end (fixed rule).** The flash and the triple answer
answer a press, so they follow the press, not the shared rhythm:

```text
press SET at 0.0 s:   R2 ●●○○●●○○●●○○ ●      the answer starts at its own beginning
press again at 0.5 s: R2 ●●○○● ●●○○●●○○●●○○ ●  it starts over: always three whole blinks
the player stops at 0.8 s (R2's own state: off):
                      R2 ●●○○●●○○●●○○ ○      the answer ends on the newest state, off
```

- An endless pattern (blink, double pulse, running light) takes its phase from one
  shared counter, so two blinking LEDs blink together (calmer to look at).
- A short answer starts at its own first tick when it is asked for, never in the middle.
- **One answer at a time.** A new answer replaces the running one at once, wherever
  it is: if the media keys moved from Chrome (R2) to VLC (R5), R2 stops answering and
  R5 starts.
- The answer only covers the LED; it never stores what was below it. The LED's own
  state keeps following events underneath, and when the answer ends the LED shows its
  **newest** state. A player that stopped during the answer leaves R dark.
- An answer lasts up to its 1.2 s (or 300 ms) from its start and is never shown later. Only
  the menu is above it (section 3): a menu that opens while an answer runs ends it
  early, and so do a new answer that replaces it and its column becoming a microphone
  column (section 1).

### 3. Who wins when patterns meet

**Microphone columns are never covered (fixed rule, LED-04).** On a column whose
slider controls an input, S, M and R always show LED-04, whatever else runs: a problem
pattern, the menu, any page. Two details:

- **When Apptrol cannot tell**, M shows the microphone as **live (lit)**: M is dark
  only while the mixer wants the microphone muted and Apptrol has confirmed that mute
  (INPUT-09's exception aside, section 3.1). *(2026-12-27, accepted by the owner:
  section 3.1 moves to a later version; until then M follows today's LED-04, so a
  muted microphone shows M dark through an outage.)*

- **Releases always arrive.** A button's release always reaches its normal job, also
  while the menu is open or a pattern runs; it never closes the menu and is never
  swallowed. A hold-to-talk M or a cough S that is held when the menu opens ends when
  you let go (INPUT-07, INPUT-08).

**The order on all other LEDs**, resolved by the mixer, which sends one pattern per LED
(section 1):

```text
1 service menu         whole controller, except microphone columns
2 short answer         one LED, up to 1.2 s (or the 300 ms flash)
3 problem pattern      column LEDs, except microphone columns
4 blink / double pulse one LED
5 steady               today
```

With two problems at once, *no valid configuration* wins over *no audio server*:
without a configuration nothing is assigned, so the audio server does not matter yet.
Problem patterns use only column LEDs; the transport LEDs (▶, ●, Cycle) keep their
meaning, so ▶'s answer always shows over a problem pattern (only the menu or a new
answer ends it early).

The order only says what an LED shows. Whether a problem stops the menu is a separate
question. **Owner decision (D2):** does a running problem stop the service menu from
opening? **Decided: A.**

```text
                                            A (decided)            B (rejected)
problem running, hold Cycle + Set           menu opens over it     nothing opens (debug record)
new highest problem while the menu is open  menu closes, problem   menu closes, problem
                                            shows                  shows
```

- **A. The menu opens over a problem (decided).** The menu is most useful when
  something is wrong, and a later "Health" page will say what. When the menu closes,
  the problem pattern shows again.
- **B (rejected). Problems keep the menu shut.** The menu cannot open while a problem
  pattern runs. Cost: no menu exactly when something is wrong.

D2 is only about the menu. Short answers follow the order above in both options:
Marker Set's answer shows on R over a running problem pattern; a problem pattern never
ends it early (only the menu, a new answer or its column becoming a microphone column
can, section 2).

In both, **a new highest problem that starts while the menu is open closes the menu** (close
reason `problem`), so a new fault is never hidden behind a menu, even one left open.
"Starts" means a pattern begins **and becomes the highest problem**:

- The audio-server pattern starts only after 2 s and at most once per outage
  (section 4), so a PipeWire restart does not throw you out of the menu, and a menu
  reopened over a running pattern stays open.
- An `audio_server_lost` pattern that begins while `config_invalid` already runs is
  not the highest problem (no valid configuration wins, above), so it does not close a
  menu opened over `config_invalid`. Only a new highest problem closes the menu.

**Decided: A.** Exit cost: low; switching to B later is one condition in the menu's
entry check.

### 3.1 The microphone mute: M is dark only when Apptrol has confirmed the mute it wants (fixed rule, LED-04)

> **Note (2026-12-27, accepted by the owner):** this section moves to a later
> version; until then M follows today's LED-04. The PR 4 of section 12 ships the
> problem patterns only.

**The guarantee.** On a microphone column, M is dark for the column's own mute **only
while the mixer wants the microphone muted and Apptrol has confirmed that mute since**,
for the current device: the write of that mute was accepted, or a fresh read shows it
muted, and no read handled since has shown the microphone live (the order rule
below).
Otherwise M is lit. A wrong "live" makes you careful; a
wrong "muted" could make you speak into a live microphone. Apptrol can only promise what
it can confirm, so the guarantee is worded that way.

**The one exception, INPUT-09.** On a column whose device an earlier control owns, M is
dark and its press does nothing. That dark M says "another column controls this
microphone", **not** "muted"; the owner's M shows the truth.

**What you see (accepted by the owner, 2026-12-13).** A muted microphone shows M **lit,
normally for under a second,** at start and after a reconnect to the audio server,
until Apptrol has confirmed the mute; then M turns dark. M also stays lit for the whole
audio outage, and after a failed mute write until a later write or read confirms the
mute (the table below).

**What Apptrol cannot see at once.** When something outside Apptrol unmutes the
microphone (another app, the desktop's sound settings), M stays dark for the short
interval until the audio server reports the change; as soon as Apptrol reads it, the
confirmation is withdrawn and M turns lit.

**How (details for PR 4).** Today the mixer darkens M as soon as it *wants* the mute, so
the Pulse adapter gets one new answer per microphone: **confirmed muted**, or **not
confirmed**. A confirmation belongs to one device identity (name and generation, as
INPUT-09's ownership answers). *(2026-12-27, accepted by the owner: this moves to a
later version with all of section 3.1; until then M follows today's LED-04.)*

**The order rule.** Only a confirmation is ordered; a withdrawal is not. **A
confirmation counts only for the mixer's current wish to mute, and only if nothing
newer contradicts it.** Three things confirm:

- the accepted write of that mute;
- a read taken after that wish that shows the microphone muted;
- **an outside mute (MUTE-07):** the read that shows the microphone muted from outside
  Apptrol (a mute key, the desktop's sound settings) and that the mixer takes over as
  its wish. That read creates the wish, so it cannot come after it; it sets the wish
  and confirms it at once, with no write needed. In `hold_to_talk` nothing is taken
  over (INPUT-03), so this case does not exist there.

Every confirming read must also belong to the current device identity and be newer
than Apptrol's last unmute write and the last read that showed the microphone live; a
muted read from before the wish (other than the outside-mute read itself), from before
that unmute write or from before that live read never confirms, even when it is
handled after them. A read that passes this rule is *fresh*; "a read shows it muted"
means a fresh read everywhere in this ADR, also in the table below.

When the mixer wants the microphone live, M is lit at once, and no read can darken it
until the mixer wants it muted again (by its own action, or by taking over an outside
mute, above). A read that shows the microphone live withdraws the confirmation whatever
its age, so a mistake can only leave M lit. The mechanism (for example a sequence per
device) is settled in PR 4. *(2026-12-27, accepted by the owner: that PR 4 is a later
version; until then M follows today's LED-04.)*

A confirmation must not outlive the facts. Today `setSourceMute` does not update the
mute `sourceEvent` last read, so after an accepted write an outside unmute that arrives
before Pulse's next read can look like "no change" and send no `DeviceMuteChanged`. The
adapter therefore compares every read with the confirmation, not with its last read,
and withdraws it on **any** read that shows the microphone live, also a read the
new-input guard holds back from saved-mute handling or treats as an echo (INPUT-09,
ADR 0038). The mute is not confirmed, and M lit, in these cases:

```text
Apptrol starts                  until confirmed; a ControllerConnected that comes
                                before any audio event already shows M lit
AudioSnapshot, new identity     a snapshot or a new generation carries no mute:
                                until, after it, a mute write is accepted or a read
                                shows it muted
the mixer wants it live         at once, before the unmute write is answered, and
                                whatever reads arrive until it wants it muted again
a read shows it live            at once, whatever the guard does with that read
a mute write fails (connected)  until a later write is accepted or a read shows it muted
AudioLost (section 4)           until, after the next AudioSnapshot, a mute write is
                                accepted or a read shows it muted
```

When in doubt, M is lit. The exact answer and fields are settled in PR 4.
*(2026-12-27, accepted by the owner: with all of section 3.1 this moves to a later
version; until then M follows today's LED-04.)*

### 4. Problem patterns (#100)

**Owner decision (D3):** which problems get a pattern? **Decided: A**, together with its
guiding rule: **a pattern across the controller only when it cannot set volumes and
mutes** (its main job). Everything else goes to logs, the Status line and Phase 1.7's
desktop notifications (ADR 0021).

- **A. Two problems, and the third shape reserved (decided).** Running light S+M+R:
  *no valid configuration is loaded* (at start: invalid, unreadable or missing, CFG-07;
  ADR 0025's `NewWithoutConfig`). Running light M+R: *no connection to the audio
  server*. Alternating columns stays unused. Phase 1.8's "OBS offline"
  ([#212](https://github.com/Dzobash/apptrol/issues/212)) then decides in its own ADR
  whether it takes the reserved shape or a pattern on ● only; under the rule above, ●
  only fits better, because volumes keep working while OBS is away.
- **B (rejected). Add a third now: "screen state unknown"** (no system bus; launchers blocked,
  ADR 0024). Cost: everything except launchers works, so a pattern across the
  controller would hide working LEDs for a minor problem; on a setup without logind it
  would run all day.
- **C (rejected). Add a third now: "media players unavailable"** (session bus lost). Cost: R and ▶
  stop working, volumes do not; same objection as B.

Exit cost of A: adding a problem later is cheap (its shape is reserved); taking one away
after release is a visible change.

Details under A:

- **A rejected reload gets no pattern.** CFG-07 keeps the previous valid configuration
  active, so the LEDs are still true. The error log and the desktop notification
  report it.
- **The no-configuration pattern starts at once**: there is nothing else to show.
- **Both end at once** when the problem ends, followed by the usual re-send (LED-07).
- **Not possible**: an unplugged controller (no LEDs to light) and LED mode "Internal"
  (HW-02: the controller lights LEDs itself, only while a button is held). Both stay
  for the desktop notification and the logs.
- **Not visible with inputs on all eight sliders.** The running light skips microphone
  columns, so it has no column left, and the microphone columns show LED-04 with M lit
  (not confirmed, section 3.1; a column whose device an earlier control owns keeps its
  dark M): if every microphone was live, the controller looks exactly as
  before the loss. LED-04 wins; the desktop notification and the logs report the loss.
  (No valid configuration means no microphone columns, so that pattern always shows.)
  *(2026-12-27, accepted by the owner: until section 3.1's later version, M follows
  today's LED-04 — a muted microphone keeps M dark in an outage, so the columns show
  LED-04 as always, and a live one the same.)*

**Where the audio-server wait starts and ends (fixed rule).** Today the Pulse adapter
only *logs* a failed connect and a lost connection; the mixer hears nothing until the
next `AudioSnapshot`. So the adapter gets a new event, `AudioLost`:

```text
Apptrol starts ── AudioLost ──┬── snapshot within 2 s ─────► nothing shown
                              └── 2 s, no snapshot ────────► running light M+R
connected ── connection breaks ── AudioLost ── 2 s ────────► running light M+R
pattern running ── AudioSnapshot ─────────────────────────► pattern ends, LEDs re-sent
```

- **An outage opens with `AudioLost` and closes only with an `AudioSnapshot`.** The
  adapter sends `AudioLost` when it starts and each time a connection attempt ends,
  also one that dialled but failed to subscribe or read before its snapshot (today's
  `session` can end that way). A dial that fails sends nothing.
- **`AudioLost` counts once per outage.** The first one starts the 2 s wait (reason
  `audio`); when it elapses with no snapshot, the pattern starts. Every further
  `AudioLost` before a snapshot changes nothing: it does not restart the wait,
  restart the pattern or close a menu reopened over it (D2).
- Any `AudioSnapshot` means "connected": it ends the outage, the wait and the pattern.
  A snapshot read again within a running connection (after too many changes at once)
  means the same; no outage is open then, so nothing changes.
- An idle disconnect therefore starts the wait too: it needs no stream or volume event.
- The mixer treats audio as unknown from its start (section 3.1, section 5), without
  waiting for the first `AudioLost`.

**Owner decision (D4):** while a problem pattern runs, what happens to the mute and
solo LEDs of app and output columns? (Microphone columns keep LED-04 in every option,
section 3.) **Decided: A.**

- **A. The pattern replaces those column LEDs (decided).** Without a configuration
  they are all dark anyway (LED-05). Without the audio server no mute or solo can be
  applied, so the LEDs would show wishes, not facts. The shape stays whole and
  recognisable. Cost: you cannot see app mutes until the server is back; they are kept
  and come back with the re-send.
- **B (rejected). Only LEDs that are off take part.** App mutes stay visible. Cost: a running
  light with holes where M is lit; the shape breaks up and is hard to read.
- **C (rejected). Take turns**: the pattern runs for 3 s, then the normal LEDs for 5 s, and so on.
  Cost: a third timing to learn, and neither view is ever steady.

Exit cost: low for all three; it is one rule in the mixer's order (section 3), which
picks the one pattern each LED gets.

### 5. Solo on an app that is not playing (#101)

As decided in #101 (option C), recorded here as requirements.

**What counts as playing.** The same facts as today's Status line (`SoloStatus`,
SVC-13), sorted into four states. The first row that fits wins:

| What Apptrol sees for the soloed app | State | S LED |
|---|---|---|
| a matched player reporting `Playing` (players known), or a matched stream that is not corked (MEDIA-10; streams known) | playing | steady |
| streams or players not known (below) | unknown | steady (during an audio outage covered by the problem pattern after 2 s, D4) |
| matched streams, all corked, or matched players, none `Playing` | paused | blinks after 2 s |
| no matched stream and no matched player | not running | blinks after 2 s |

- **Streams are known** from the first `AudioSnapshot` until an `AudioLost`, and again
  from the next snapshot (section 4). The mixer keeps the last stream list through an
  outage (SVC-04), but for S it counts as unknown.
- **Players are known** from the first `PlayerSnapshot` until a `DesktopDisconnected`,
  and again from the next `PlayerSnapshot`. The mixer may see the `AudioSnapshot`
  first; until the player list arrives, "no matched player" is startup order, not
  evidence. A session bus that never answers keeps players unknown, so S stays steady
  for a solo that streams alone cannot show as playing; the desktop adapter's own error
  record (`cannot connect to the session bus`) reports that.
- One source is enough for "playing": a matched player reporting `Playing` keeps S
  steady during an audio outage, and an uncorked matched stream while players are
  unknown. Unknown ends a running solo wait and a blink; nothing is logged.
- The player's real status counts here, not ADR 0033's delayed LED view; the 2 s wait
  already covers short pauses.

**When S blinks.** S blinks once the app has not played for **2 s** (reason `solo`, key
the column); it is steady again **at once** when the app plays. Moving or ending the
solo ends the wait. Solo itself is unchanged (SOLO-01 … SOLO-06): "solo the game, then
start it" keeps working.

**When it is logged (once per solo), as agreed in #101: on pressing S, and when a
saved solo is restored.**

```text
S5 pressed, VLC closed:
  0.0 s  INFO solo on …                                    (as today)
  0.0 s  INFO solo on an app that is not playing; …  apptrol.solo.app_state=not_running
  2.0 s  S5 starts blinking (debug record); later pauses and plays only write debug

S5 pressed, Spotify plays:
  0.0 s  INFO solo on …                                    (as today; nothing more)

saved solo restored at start (unknown until the first AudioSnapshot and PlayerSnapshot):
  both arrived, VLC not playing:
         INFO solo on an app that is not playing; …  (no apptrol.button)
```

- The info record says what Apptrol sees **at that moment**; it does not wait 2 s. If
  the state is unknown then (audio server away, player list not yet read), it comes
  when the state is first known, so `not_running` is never a guess from start order.
  It is still based on what was reported: a player the desktop adapter is still
  retrying can appear later. PR 2 either waits for that discovery or words the record
  as "no matching player reported".
- So a short pause at the press (Chrome between two videos) writes the record with
  `paused`, while S never blinks if the app plays again within 2 s. The record and the
  blink are separate.
- A new press of S starts over.

**Status line.** SVC-13 and `SoloStatus` stay unchanged: `… · solo on slider 5 (VLC not
playing)`, for paused and not running alike; the log has the detail. The text follows
at once, without the 2 s wait, so it may say `not playing` while S is still steady for
those 2 s. During an audio outage, or before the first player list, it uses what the
mixer has, as today, so it may say `not playing` while S is steady as unknown.

ADR 0006 gets a dated note pointing here.

### 6. Show the media-key player on Marker Set (#103)

- Pressing **Marker Set** in mode `show_player` gives the **triple answer** for the
  media-key player (MEDIA-06), then the LED shows its normal state again (section 2's
  short-answer rules).
- With no player at all, nothing blinks (debug record).
- It only shows and starts nothing; for the screen states see section 8.
- Marker Set has no LED of its own; nothing changes there.

**R or ▶: which LED answers (fixed rule).** R answers only where R already shows this
player. "Belongs to" is the player's own match (MEDIA-12: the first control, in the
order of CFG-12), whatever made it the media-key player. A player chosen through a
pinned `[media] player` may belong to another control than the pinned one (ADR 0045);
then that control's column answers, or ▶.

```text
the player belongs to the target on column N's SLIDER, and R on column N is play_pause
    → R of column N answers
anything else → ▶ answers
```

| The media-key player belongs to … | LED that answers | Why |
|---|---|---|
| an app on slider 2, R2 in `play_pause` (default) | R2 | R2 shows this player (MEDIA-09) |
| an output on slider 4 with `player` (ADR 0045), R4 in `play_pause` (default) | R4 | R4 shows this player (MEDIA-12) |
| an app on slider 2, R2 a launcher or `mode = "off"` | ▶ | R2 does not show players there (MEDIA-09) |
| an app on knob 2 (slider 2 holds something else; R2 belongs to slider 2) | ▶ | R2 is slider 2's button |
| no control (only `[media] player`, or not matched at all) | ▶ | no column |

So R answers only on a column whose R follows this player. The answer still lights R
for a paused player, where MEDIA-09 says off; LED-11 (section 11) makes the short
answer an explicit exception while it runs.

**Owner decision (D5):** what does Marker Set do when the configuration says nothing
about it? **Decided: A.**

- **A. `show_player` is the default (decided).** A configured launcher on
  `marker_set` keeps working exactly as today; `mode = "off"` turns it off. Cost:
  Marker Set gains a job for everyone after the upgrade (harmless: it only blinks).
- **B (rejected). Opt-in only.** `marker_set = { mode = "show_player" }` must be written.
  Cost: few people will find it; the example configuration has to advertise it.

Exit cost: a default is shipped behaviour. Changing it later (A to B, or B to A) changes
what an untouched configuration does for everyone, so it needs a changelog entry and a
release note. The timings (1.2 s, 100 ms ticks) are code constants and can change in
any PR without that.

Configuration (per layout, as ADR 0019 point 11):

```toml
[layouts.default.buttons]
marker_set = { mode = "show_player" }   # default while marker_set is not set (D5 A)
# marker_set = { mode = "off" }         # does nothing
# marker_set = { app = "discord" }      # a launcher, as today
```

`show_player` is accepted only on `marker_set`. Widening it to other buttons belongs
to the configurable-buttons ADR planned for
[#239](https://github.com/Dzobash/apptrol/issues/239).

### 7. The service menu (#108)

```text
Cycle held, then Set held, 3 s   → menu opens on page 1        (Cycle LED blinks)
in the menu: ◀ Track / Track ▶   → previous / next page; ◀ on the first or ▶ on the
                                   last page does nothing
in the menu: Cycle held + Set    → leave
30 s idle (D8)                   → leave; every button press and every slider or
                                   knob move in the menu restarts the 30 s
a new highest problem (D2)       → leave
```

**Holding buttons (fixed rule).** The mixer keeps track of which buttons are down. For
that the controller adapter must report the release of **every** transport button
(today `controller.Map.Decode` drops them); column buttons already report releases.

- **Opening:** the press that makes the chord complete (which one, D6) starts the 3 s
  wait (reason `menu_hold`). Letting go of either ends the wait. When it elapses with
  both still held, the menu opens. Letting go of them afterwards does nothing.
- **Cycle tapped alone** (Phase 2's pin toggle) means all of this: when Cycle went
  down, **no other button was held**, and **no other button went down** before Cycle
  came up. Holding Set and then tapping Cycle is not a tap; neither is any chord.
- **Re-arm:** after a chord, the next tap counts only once every button is up again.
- **Disconnect, controller released to another user, stop:** every held button is
  forgotten, a running `menu_hold` wait ends, and no tap is pending. A release that
  arrives without its press (held across a reconnect) is ignored.

The pin toggle itself comes in Phase 2; this ADR only fixes when it may fire, so the
menu PR builds the tracking it needs.

**Cycle as a modifier. Owner decision (D6): Decided: A.**

- **A. Cycle first, always (decided).** While Cycle is held, Set's own job (launcher
  or `show_player`) does not run; holding both for 3 s opens the menu. Set pressed first
  does its job at once, as today, and Cycle pressed afterwards opens nothing; that Cycle
  press writes one debug record (the menu was not opened because Set came first). One
  rule to learn.
- **B (rejected). Any order, unless Set is a launcher.** With `show_player` or `off` on Set, Set
  then Cycle also opens the menu (the triple answer just shows first). Cost: two rules,
  depending on the configuration.
- **C (rejected). Any order, always; Set acts on release.** Set waits to see whether Cycle
  follows. Cost: a launcher on Set starts on release instead of press, slower and a
  change to ADR 0019's behaviour; the screen state must be remembered from press to
  release (section 8).

| | Which press starts the 3 s wait | Chord let go before 3 s |
|---|---|---|
| A (decided) | Set going down while Cycle is held | nothing; Set's job stays skipped, no tap |
| B (rejected) | as A; also Cycle going down while Set is held, if Set is not a launcher | nothing more; a Set-first answer has already shown |
| C (rejected) | the second of the two going down, in either order | nothing; Set's job does not run, no tap |

Exit cost: A to B later only loosens a rule; going from B or C back to A breaks habits.

Under A, other buttons pressed while Cycle is held keep their normal jobs and only
cancel the tap (Cycle + S / M / R was dropped in #216).

**Buttons in the menu (fixed rule):**

- Track ◀ ▶ change the page; ◀ on the first page and ▶ on the last page do nothing
  (debug record), so the page markers always show where you are. With page 1 as the
  only page, Track stays on it.
- Cycle by itself does nothing in the menu, and a Cycle press or release inside the menu
  never counts as a Cycle tap (BTN-02); Set pressed while Cycle is held leaves.
- **Every other press** (S, M, R, Set alone, the media keys, Record, Marker ◀ ▶)
  **closes the menu and then does its normal job**, so a microphone mute is never one
  step away.
- Releases always pass through (section 3).

**Page 1, "Configuration"** (the owner's example), on every column except microphone
columns. Each LED answers for itself, so a knob or an R launcher on a column with an
empty slider shows too:

| LED | Steady | Blink | Dark |
|---|---|---|---|
| S | the column's knob controls something | – | no knob target |
| M | the column's slider controls something | – | empty slider |
| R | – | R is set up as a launcher | no launcher |

Microphone columns show LED-04 as always (section 3); their lit S and R already say
"input", and M keeps saying "live". Page markers: the **Cycle** LED blinks for as long as
the menu is open; **◀◀** is lit on page 1, **▶▶** on page 2, **■** on page 3. ▶ and ●
stay dark in the menu. Later pages ("Health": on = OK, blinking = problem; "Apps":
which configured apps run) come in their own PRs, each adding a row to the menu's
documentation page.

Inside the menu, the meanings of section 2 are suspended; the blinking Cycle LED says
so. That is why page 1 may reuse **Blink** for "launcher".

**Owner decision (D7):** do sliders and knobs keep working inside the menu? (Buttons
follow the fixed rule above in every option.) **Decided: A.**

- **A. Yes, and the menu stays open (decided).** The menu only shows; a slider
  bumped while reading a page still changes the volume, as expected from a volume
  controller. Cost: a volume change is not visible on the LEDs while the menu is open.
- **B (rejected). Yes, and moving one closes the menu.** Cost: a small bump ends the
  menu while you read it.
- **C (rejected). No, they are ignored in the menu.** Cost: the volume jumps at the next touch
  after leaving (the controller has priority, ADR 0005), and you cannot turn music down
  quickly.

Exit cost: low; one condition in the mixer.

**Owner decision (D8):** how long until an idle menu closes? **Decided: B, 30 s.**

- **A (rejected). 15 s.** Cost: too short to read 8 columns and compare with the
  configuration.
- **B. 30 s (decided).** Long enough to read a page; short enough that a forgotten
  menu does not leave the LEDs wrong for long.
- **C (rejected). No idle close.** Cost: a forgotten menu keeps the normal LEDs hidden until
  someone presses Cycle + Set (a new highest problem still closes it, D2).

**What counts as activity.** Every button press in the menu restarts the 30 s, also
Track ◀ on the first page and ▶ on the last, which otherwise do nothing; so does every
slider or knob move (D7 A). A press that closes the menu ends the timer with it.

Exit cost: 15 s and 30 s are a code constant; adding or removing the idle close is a
visible change.

The menu also closes when the controller disconnects, when Apptrol stops and when the
controller is released to another user (SVC-09). It stays open when the screen locks
(D9 A). A configuration reload while it is open redraws the current page.

### 8. Screen states

**Today's gates stay exactly as they are (fixed rule):**

- **Set's own job keeps today's screen gates.** A launcher on Set starts while
  unlocked; with `when_locked = true` also while locked or `inactive` (LAUNCH-14); while
  the screen state is `unknown`, no launcher starts (LAUNCH-13). Under D6 A the gates
  and LAUNCH-15's warning work on press, as today. (Rejected D6 C would have run Set's
  job on release and had to remember the screen state from press to release, starting a
  launcher only if both allowed it.)
- **A Set press swallowed by Cycle still warns.** While locked or `inactive`, every
  press is one warning (LAUNCH-15). Today a launcher's warning is written where it is
  started, and the general warning skips launchers; a swallowed press reaches neither.
  So a swallowed launcher on Set gets the launcher's warning that says it did not start,
  `launcher pressed while the screen is locked; nothing started` (also with
  `when_locked`, since Cycle swallowed it); a swallowed `show_player` or `off` gets the
  general `button pressed while the screen is locked`. Both carry
  `apptrol.button="marker set"`.
- **`inactive` keeps MEDIA-11.** Marker Set's answer can show which player the media
  keys would control, but ▶, ■, ◀◀, ▶▶ and R still send nothing while `inactive`.
  Marker Set sends nothing, so it is not a media button.

**Owner decision (D9):** do the patterns, the answer and the menu depend on the screen
state (ADR 0024, ADR 0030)? **Decided: A.**

- **A. Same in every state (decided).** Locked, `inactive` or `unknown`: every
  pattern shows, Marker Set answers, the menu opens. All of them only show and start
  nothing, which is the line ADR 0024 draws (launchers are blocked because they start
  something unseen). Presses are still warned about while locked or `inactive`
  (LAUNCH-15), so a menu opened at the lock screen appears in the log. **Accepted
  costs:** the menu at the lock screen shows which columns have launchers (page 1), and
  a problem pattern can run all night at a locked desk. Both are accepted; switching to
  B or C later is one check.
- **B (rejected). The menu does not open while locked or `inactive`**; patterns show
  everywhere. Cost: one more exception to remember; the menu reveals little (which
  columns have launchers).
- **C (rejected). No endless patterns while locked or `inactive`, and no menu.** The blinking S
  shows steady and a problem pattern is not drawn (the LEDs show as without it); both
  come back, on the shared phase, when the screen is unlocked again. Short answers
  still show, because they answer a press: the Record flash of a `when_locked`
  launcher (LAUNCH-08) and Marker Set's answer. A calm desk at night. Cost: a silent
  solo or a lost audio server is not visible when you come back to the desk until you
  unlock.

Under A, a menu that is open when the screen locks stays open. (B and C would have
closed it, with close reason `screen_locked`.)

With another user's session in front, Apptrol holds no controller (SVC-08), so none of
this applies.

### 9. Logging

Following ADR 0016; decisions are logged by the mixer, which makes them
(`apptrol.component=mixer`). The LED driver writes no record per frame; an LED it
cannot send is logged as today (`could not set an LED`, debug, `controller`).

| Level | Message | Attributes (besides layout, control, app id, name and type, and button, LOG-14) |
|---|---|---|
| info | `solo on an app that is not playing; every other app is silent` | `apptrol.solo.app_state` (`paused`, `not_running`); on a restored solo without `apptrol.button` |
| debug | `S blinks: the soloed app has not played for 2 s` | `apptrol.solo.app_state` |
| debug | `S steady: the soloed app plays` | – |
| info | `media keys control this player` | `apptrol.player.bus_name`, `apptrol.player.identity`, `apptrol.player.selection` (`most_recent`, `pinned`), `apptrol.led` (`R2` or `▶`) |
| debug | `no media player for the media keys; nothing shown` | `apptrol.player.selection` |
| info | `problem pattern started` | `apptrol.problem` (`config_invalid`, `audio_server_lost`), `apptrol.led_pattern` (`running_light_smr`, `running_light_mr`) |
| info | `problem pattern ended` | `apptrol.problem` |
| debug | `problem pattern not visible` | `apptrol.problem`; written by the mixer, which resolves the order (section 1): covered by a higher pattern (`apptrol.led_pattern` of the winner, D2) or no column to show it on (inputs on all eight sliders); wording settled in PR 4 |
| debug | `marker set pressed while cycle is held; its own job skipped` | `apptrol.button="marker set"` |
| debug | Cycle went down while Marker Set was held, so no menu (D6 A); wording settled in PR 5 | `apptrol.button=cycle` |
| info | `service menu opened` | `apptrol.menu.page` (`configuration`), `apptrol.button="marker set"` (the press that started the hold, D6 A) |
| info | `service menu page changed` | `apptrol.menu.page`, `apptrol.button` (`track◀`, `track▶`) |
| debug | `service menu has no page further` | `apptrol.menu.page`, `apptrol.button` |
| info | `service menu closed` | `apptrol.menu.close_reason` (`buttons`, `idle`, `button_pressed`, `problem`, `controller_disconnected`, `controller_released`, `stopping`; no `screen_locked`, D9 A); with `buttons` `apptrol.button="marker set"`; with `button_pressed` the button that closed it; with `problem` `apptrol.problem` |

Each problem occurrence logs `problem pattern started` once, when its pattern
first becomes visible, and `problem pattern ended` once, when the problem itself
ends or a different one takes over, and only if the start was logged: a pattern
that merely loses its last column and comes back logs nothing, and each
`problem pattern not visible` reason is logged at most once per outage (settled
with the implementation, 2026-12-27). A pattern is visible when the column
LEDs' wanted picture shows it: no higher problem covers it and at least one
column can carry it. Whether a controller is connected or released at that
moment does not matter: the records describe the problem, the picture is drawn
as soon as a controller is back, and connection and release have their own
records. Holding the records back until a controller is there was rejected: an
outage while unplugged would leave no pattern record, and the mixer would need
another hidden state.

New attributes: `apptrol.solo.app_state`, `apptrol.problem`, `apptrol.led_pattern`,
`apptrol.menu.page`, `apptrol.menu.close_reason`. Not `apptrol.led.pattern`: the
existing `apptrol.led` must not be the start of another name (ADR 0016's rule for log
stores). No new error types: problems keep their existing error records
(`config_invalid`, `audio_connection_lost`); the records above only say what the LEDs
show. Each new attribute gets a constant in `internal/logattr` and a row in
`docs/log-attributes.md`.

Example: pressing Set while Chrome plays, then opening the menu at the lock screen
(Set has `show_player`; with a launcher on Set the second warning would be
`launcher pressed while the screen is locked; nothing started`, section 8):

```text
INFO media keys control this player apptrol.component=mixer apptrol.button="marker set" apptrol.layout=default apptrol.control=slider2 apptrol.app.id=chrome apptrol.app.name=Chrome apptrol.app.type=app apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid> apptrol.player.identity=Chrome apptrol.player.selection=most_recent apptrol.led=R2
WARN button pressed while the screen is locked apptrol.component=mixer apptrol.button=cycle apptrol.screen.state=locked
WARN button pressed while the screen is locked apptrol.component=mixer apptrol.button="marker set" apptrol.screen.state=locked
DEBU marker set pressed while cycle is held; its own job skipped apptrol.component=mixer apptrol.button="marker set"
INFO service menu opened apptrol.component=mixer apptrol.menu.page=configuration apptrol.button="marker set"
INFO service menu closed apptrol.component=mixer apptrol.menu.close_reason=idle
```

### 10. Configuration impact

- `marker_set = { mode = "show_player" }` and `{ mode = "off" }` (section 6). The
  example configuration documents both, commented out (CFG-17).
- No setting for tick length, shapes, delays or the idle time: constants in the code,
  as ADR 0033's `playerPauseDelay`. A setting can come later if someone needs it.
- Nothing else changes; existing files stay valid.

### 11. Requirements (accepted wording)

These rows are the **accepted wording**, for the decided options (D1 A … D9 A, D8 B:
for example Marker Set's `show_player` default and the 30 s idle close). They are **not
added to `docs/requirements.md` now**: each implementation PR of section 12 adds the
rows for the part it builds, so the requirements list only says what the code already
does.

| ID | Accepted wording (short) |
|---|---|
| LED-10 | LEDs MUST use only the shapes of ADR 0051 (steady, flash, blink, triple answer, running light; double pulse and alternating columns reserved). Animation MUST be timed by the service; endless patterns MUST share one 100 ms counter. A short answer MUST start at its own beginning, a new answer MUST replace it (one at a time), and when it ends the LED MUST show its newest state. The mixer MUST NOT hold a clock (ADR 0015). |
| LED-11 | When patterns meet, the order of ADR 0051 section 3 MUST apply (D2). While the service menu, a short answer or a problem pattern covers an LED, it MUST show that pattern instead of its steady-state requirement (LED-01 … LED-03, OUT-10, MEDIA-09, MEDIA-11's LED clause); what buttons send to players and launchers stays as MEDIA-11 and LAUNCH-13 say. The mixer MUST resolve this order and send one pattern per LED. Opening the service menu MUST end a running short answer, and a new answer MUST replace it (LED-10), so ▶'s answer and the Record flash (LAUNCH-08, LED-06's ● part) may be cut short; when a column becomes a microphone column, the mixer MUST end a short answer running on that column's LEDs. Microphone columns MUST always show LED-04, with no short answer on S, M or R, and a release MUST always reach its job. A problem pattern that starts and becomes the highest problem MUST close the service menu; one that starts below a running higher problem MUST NOT. |
| LED-12 | While no valid configuration is loaded, the column LEDs MUST show the running light with S, M and R. An audio outage MUST open with the adapter's first `AudioLost` (at start, and when a connection attempt ends) and close only with an `AudioSnapshot`; when no snapshot follows within 2 s, the column LEDs except microphone columns MUST show the running light with M and R (D3, D4). A further `AudioLost` in the same outage MUST change nothing. Each pattern MUST end at once when the problem ends, followed by LED-07's re-send. With inputs on all eight sliders the audio pattern has no column; the desktop notification and the logs report it. |
| SOLO-08 | While the soloed app has not played for 2 s (section 5's table; not while its state is unknown), its S LED MUST blink; it MUST be steady again at once when the app plays. Solo itself MUST NOT change. When S is pressed, or a saved solo is restored, and the app is not playing, one info record MUST say so with `paused` or `not_running`, at once, or when the state is first known. |
| MEDIA-13 | Marker Set in mode `show_player` MUST give the triple answer on R of column N only when the media-key player belongs (MEDIA-12's first control) to the target on slider N and R on column N is in `play_pause`; otherwise on ▶. With no player, nothing MUST blink (debug record). Screen states as D9; MEDIA-11's gate is unchanged (its LED clause: LED-11). |
| CFG-25 | `marker_set` MUST accept `mode = "show_player"` (the default while unset, D5) and `mode = "off"`; `show_player` MUST be rejected on any other button. |
| BTN-02 | Cycle MUST act as a modifier (D6): while Cycle is held, Marker Set MUST NOT do its own job, and a swallowed press MUST still be warned about while locked or `inactive` (LAUNCH-15; a launcher's warning MUST say it did not start). Marker Set pressed while Cycle is held, both held for 3 s, MUST open the service menu. A Cycle tap MUST count only when no other button was held at its press or pressed before its release, and a Cycle press or release inside the service menu MUST NOT count as a tap; held buttons MUST be forgotten on disconnect, release and stop. |
| BTN-03 | In the service menu, Track ◀ ▶ MUST change the page; ◀ on the first and ▶ on the last page MUST do nothing; Cycle held + Set MUST leave; it MUST close after 30 s idle (D8), where every button press in the menu (◀ on the first and ▶ on the last page too) and every slider or knob move MUST restart the 30 s; it MUST close when a new highest problem pattern starts, on a controller disconnect or release, and on stop. Sliders and knobs MUST keep working (D7); any other press MUST close the menu and then do its job; releases MUST pass through. |

Changed: **LED-04** (on a microphone column M is dark only while the mixer wants the
microphone muted and Apptrol has confirmed that mute since, by an accepted write or a
fresh read, with no live read handled since (section 3.1); otherwise lit, so a muted
microphone shows M lit, normally for under a second, at start and after a reconnect,
and for the whole audio outage and after a failed mute write until a later write or
read confirms it, as the owner accepted; on a column whose device an earlier control
owns, M stays dark as INPUT-09 says, and that dark M says nothing about the mute;
2026-12-27, accepted by the owner: this changed wording belongs to section 3.1 and
moves to a later version — until then LED-04 keeps today's wording),
**LED-05** (columns without a target are dark *unless a problem pattern runs or the
menu is open*), **LED-06** (▶ may give the triple answer; ▶ and ● are dark in the
menu, where Cycle blinks and ◀◀ ▶▶ ■ mark the page), **BTN-01** (Track and Cycle get
jobs in the menu; Marker Set gets `show_player`), **LAUNCH-01** (its "Without a
launcher, Record and the Marker buttons do nothing" changes with Marker Set's
`show_player` default, D5 A; PR 3), **LOG-15** (gains section 9's records).
Excepted, through LED-11 only while a higher pattern covers the LED: **LED-01 …
LED-03**, **OUT-10** (e.g. S lit on an output column by a pattern or the menu),
**MEDIA-09** (e.g. R answers for a paused player, or blinks as a launcher on menu
page 1) and **MEDIA-11**'s clause that the ▶ and R LEDs keep following the players.
Also excepted, through LED-10 and LED-11 whether or not anything covers ●: **LED-06**'s
● part with **LAUNCH-08** (the Record flash may be cut short when the menu opens or a
new answer on R or ▶ replaces it). Unchanged: LAUNCH-13 … LAUNCH-15, MEDIA-11's gate
(nothing sent while `inactive`), SVC-13.

### 12. Order of work: one small PR each

```text
1  animation + waits      After/Elapsed with reason and key replaces HoldPauseLED;
                          short answers; Record flash moved in.  No visible change.
                          Animation as D1 A: SetLED with a pattern; new
                          internal/leds driver; LED-10
2  #101 silent solo       AudioLost from the Pulse adapter (section 4's outage rules,
                          no pattern yet); streams and players known or unknown;
                          S blinks after 2 s; logs; ADR 0006 note; SOLO-08
3  #103 show_player       Marker Set answers; R-or-▶ rule; config mode; MEDIA-13, CFG-25,
                          LAUNCH-01;
                          LED-11's short-answer part (LED-06's change for ▶; the
                          exceptions to MEDIA-09, MEDIA-11's LED clause and
                          LAUNCH-08 / LED-06's ●, which a new answer can cut short),
                          so the answer and the rules agree
4  #100 problem patterns  running lights on AudioLost; priority; microphone columns;
                          LED-11's problem-pattern part (with ending an answer on a
                          column that becomes a microphone column), LED-12, LED-05
                          Note (2026-12-27, accepted by the owner): PR 4 ships the
                          problem patterns only. The microphone mute confirmation
                          from the Pulse adapter and LED-04's change (section 3.1,
                          M dark only after a confirmed mute) move to a later
                          version, and until then M follows today's LED-04.
5  #108 menu, part 1      transport releases; held buttons; Cycle as modifier;
                          open/leave/idle; page 1; LED-11's menu part, BTN-02, BTN-03
6  #108 menu, later pages Health, Apps (each its own PR)
   The menu work in steps 5 and 6 (#108) now comes in 0.7.0, not 0.4.0
   (moved on 2026-12-27).
```

PR 1 comes first because every later one needs it, and it can be checked on its own:
nothing on the controller looks different. `AudioLost` ships with PR 2 because today
the mixer keeps uncorked streams through a disconnect with no event, so without it a
solo could stay "playing" and a solo wait could run through an outage. PR 5's held-button tracking is the kind of
guard code that ships separately from the simple behaviour, so the menu's pages do not
wait on it. Each PR adds manual test cases for what it makes visible.

## Consequences

- The controller can say "something is wrong", "your solo is silent", "this is the
  media keys' column" and "here is your setup" without a screen. Nothing it shows
  starts anything.
- A lit M on a microphone column keeps meaning "live" through every pattern and the
  menu; when Apptrol cannot tell, it errs on "live". A muted microphone therefore shows
  M lit, normally for under a second, at start and after a reconnect, and for the whole
  audio outage and after a failed mute write until a later write or read confirms it
  (accepted, section 3.1). *(2026-12-27, accepted by the owner: section 3.1 moves to a
  later version; until then M follows today's LED-04, dark while the mixer wants the
  microphone muted, also through an outage.)*
- One small vocabulary of shapes, documented in one table (a docs page lists every
  shape and every menu page, with a picture of both running lights). New meanings must
  fit a free shape or argue for a new one; Phase 2's pick-up and #213's OBS fader
  already have theirs reserved.
- The mixer keeps no clock. It decides what each LED shows (one pattern per LED);
  animation lives in one place, the pure LED driver `internal/leds`; waiting decisions share one `After` /
  `Elapsed` mechanism, keyed by reason and key, instead of growing one per feature.
- The Pulse adapter gains two answers (`AudioLost`, and whether a microphone's mute
  is confirmed); the controller adapter reports every transport release.
  *(2026-12-27: the mute-confirmation answer belongs to section 3.1 and moves to a
  later version with it; `AudioLost` already ships with PR 2, #101.)*
- The controller sends more MIDI while something moves (at most 24 changes per 100 ms
  tick for a running light, only changed LEDs). USB MIDI handles this easily; nothing
  moves in the normal case.
- Marker Set gets a job by default (D5 A). Cycle and Track get jobs in the menu, in a
  way that does not collide with the pinned layout or with layout stepping outside the
  menu.
- **Out of scope:** an unplugged controller and LED mode "Internal" (no way to show
  anything; desktop notifications and logs cover them); OBS's own patterns (#212,
  #213, Phase 1.8); a running LED for launchers (#239's backlog); per-user settings for
  speeds or delays.
- Accepted on 2026-12-13; building starts with PR 1 (section 12). A later change to
  any decision here gets a new ADR.

## Notes

- 2026-12-25: [ADR 0054](0054-led-write-fault-warning-and-tray-line.md) (accepted
  2026-12-25) amends §3's release rule and §11's `LED-11` wording for one case:
  while the controller is connected and owned, releasing S in `mode = "cough"` while
  `held[S]` is still set and M is not muted is gated on a direct M-on write (Option A
  with cough model A1). When
  that write fails, the cough ends (`held[S]` clears), but reopening the microphone is
  withheld and the column is latched muted as a saved user mute (`m.muted[c] = true`)
  until a fresh M press whose direct M-on write succeeds; a cough ended by disconnect,
  release, device switch or stop stays ungated (INPUT-07). ADR 0054 also adds a
  2 s-delayed desktop warning and `Warning` tray line for sustained detected LED write
  faults (OS write acceptance only; LED mode `"Internal"`, a broken LED, or a
  controller that accepts writes and hangs remain undetectable).
