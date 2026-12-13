# 0051. The controller's LED language: shapes, ticks from the service, and who wins

- **Status:** Proposed
- **Date:** 2026-12-13

Covers [#100](https://github.com/Dzobash/apptrol/issues/100),
[#101](https://github.com/Dzobash/apptrol/issues/101),
[#103](https://github.com/Dzobash/apptrol/issues/103) and
[#108](https://github.com/Dzobash/apptrol/issues/108) (Phase 1.7, 0.4.0). Builds on
ADR 0006 (mute and solo), ADR 0015 (the mixer has no clock), ADR 0019 and ADR 0020
(buttons), ADR 0023 (LEDs after sleep), ADR 0024 and ADR 0030 (screen states) and
ADR 0033 (R and ▶ ignore short pauses). Leaves room for Phase 2's blinking M (pick-up)
and the pinned layout on Cycle ([#216](https://github.com/Dzobash/apptrol/issues/216)).

Every point marked **Owner decision needed** has options and one recommendation. The
rest follows from those choices and from earlier ADRs. At a glance:

| # | Question | Recommendation | Section |
|---|---|---|---|
| D1 | How do ticks reach the LEDs? *(architectural)* | the mixer says the pattern, the service animates | 1 |
| D2 | Which pattern wins when two meet? | menu, then a press's answer, then problems, then the rest | 3 |
| D3 | Which problems get a pattern? | two: no valid configuration, no audio server; third shape reserved | 4 |
| D4 | Does a problem pattern cover mute and solo LEDs? | yes, every column LED | 4 |
| D5 | Marker Set without configuration? | `show_player` by default | 6 |
| D6 | Cycle as a modifier: does the order matter? | Cycle first, always | 7 |
| D7 | Do sliders and knobs work in the menu? | yes; other buttons close it and act | 7 |
| D8 | When does an idle menu close? | after 30 s | 7 |
| D9 | Lock screen and other screen states? | everything shows the same, the menu opens too | 8 |

## Context

Today every LED is either on or off (LED-01 … LED-06). The only movement is the Record
LED's short flash when it starts an app (LAUNCH-08), timed by the service. Four wishes
need more than on and off:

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
   press SET:   R1 ●   R2 ●○●○●○ then ●   R5 ●      ▶ controls Chrome (R2)
   ```

4. **The controller cannot show its own setup (#108).** A service menu (hold Cycle,
   then Set, for 3 seconds) would show per column what is configured, page by page.

Each of these makes LEDs move, and they can meet on the same LED. So they are designed
together, as one small "language": every meaning has its own **shape**, not only its
own speed, because speed alone is hard to tell apart on a small LED.

**What is already decided and not repeated here.** #100's comment about R flickering
while a YouTube video is seeked with the mouse is covered by
[ADR 0033](0033-r-and-play-ignore-short-pauses.md): R and ▶ go dark only after a
pause of 500 ms (#100 proposed about 1 s; the owner accepted 500 ms there). #101's
"S blinks only after about 2 seconds without playing" uses the same idea: going into
the blinking state waits, coming back to steady is immediate.

**Constraint from ADR 0015.** The mixer (`internal/mixer`) is a pure function from
events to actions and has no clock. Anything timed comes from the service
(`internal/service`), as the Record flash (`recordFlash`) and ADR 0033's
`HoldPauseLED` → `PlayerPauseSettled` already do.

**Constraint from Phase 2 (#216).** Cycle *tapped alone* will toggle a pinned layout,
acting when Cycle is released with no other button pressed meanwhile. Track ◀ ▶ will
step through layouts, outside the menu.

## Decision

### 1. How blinking is timed: ticks from the service, the mixer stays clockless

Two different things need time:

- **Animation**: an LED going on and off by itself (a blink, a running light).
- **Waiting decisions**: "S starts blinking after 2 s without playing", "the menu
  opens after 3 s of holding", "the menu closes after 30 s idle", "the audio-server
  pattern starts after 2 s".

Waiting decisions reuse ADR 0033's mechanism, generalised once: the mixer emits
`After{Seq, Reason, Delay}`, the service starts a timer and sends back
`Elapsed{Seq, Reason}`, and the mixer ignores an `Elapsed` whose `Seq` is no longer
current. `HoldPauseLED` / `PlayerPauseSettled` become one `Reason` of it.

For animation, **Owner decision needed (D1, architectural):** how do ticks reach the
LEDs?

```text
A. the mixer says WHAT, the service animates
   mixer ──SetLED{S5, Blink}──► LED driver (service) ──on/off every 100 ms──► controller
                                     ▲ one 100 ms ticker, running only while something moves

B. the service sends ticks INTO the mixer
   service ──Tick{n} every 100 ms──► mixer ──SetLED{S5, on/off}──► controller

C. one timer per flip
   mixer ──After{S5 off in 500 ms}──► service ──Elapsed──► mixer ──After{S5 on…}──► …
```

| | A. Mixer says the pattern, the service animates (recommended) | B. Ticks into the mixer | C. One timer per flip |
|---|---|---|---|
| How | `SetLED` carries a pattern (`Steady`, `Blink`, …) and, for a short one, the LED's state afterwards. A small LED driver (new pure package, e.g. `internal/leds`: frame = f(pattern, tick)) runs in the service loop and sends only LEDs that change. | The mixer asks for ticks while anything moves; the service sends `Tick{n}` every 100 ms; `ledStates` computes each frame. | Generalise `HoldPauseLED`: a delayed event for every on/off change. |
| Mixer | Stays clockless, as for the Record flash today. Tests check "S5 is `Blink`", not frames. | Clockless on paper, but holds phase counters: a clock in disguise. Every blinking test feeds ticks. | Clockless, but books a `Seq` per LED flip. |
| Cost | `SetLED` changes shape; the driver needs fake-clock tests; the Record flash moves into the driver. | 10 events per second through the event loop, batching, `Coalesce` and the fuzz test while anything blinks; more state in the mixer. | Many timers; LEDs drift out of step; most bookkeeping. |
| Exit cost | Low: the pattern list and frame function live in one package; moving them into the mixer later (B) is a contained change. | Medium: blinking logic spreads into the mixer and its tests. | High: timer bookkeeping everywhere. |

**Recommendation: A.** It keeps the line ADR 0015 already draws for the Record flash:
the mixer decides *what* each LED shows, the service decides *when* it is on. Every
pattern takes its phase from one shared counter, so two blinking LEDs blink together
(calmer to look at). On a controller connect, after sleep and after the audio server
reconnects (LED-07, LED-09), the driver sends its current frame of every LED; on stop
and when another user comes to the front (LED-08, SVC-09) it turns everything off and
stops its ticker.

### 2. The shapes

One tick is 100 ms; one character below is one tick (● on, ○ off). Shapes differ in
**where** (one LED or the whole controller), **how long** (endless while true, or a
short answer that ends by itself) and **rhythm**.

| Shape | Where | How long | Looks like | Means | Issue |
|---|---|---|---|---|---|
| Steady | one LED | while true | `●●●●●●●●●●●●` | today's meanings (LED-01 … LED-06) | – |
| Flash | one LED | 300 ms, once | `●●●` then normal | ● started an app (LAUNCH-08, exists) | – |
| Blink | one LED | endless | `●●●●●○○○○○●●●●●○○○○○` (1 s, even) | S: solo on an app that is not playing | #101 |
| Triple answer | one LED | 1.2 s, once | `●●○○●●○○●●○○` then normal | R (or ▶): the media keys control this column | #103 |
| Double pulse | one LED | endless | `●○●○○○○○○○●○●○○○○○○○` | **reserved:** M of a control that waits for pick-up (Phase 2); also fits #213's "fader not at OBS's level" | Phase 2 |
| Running light | column LEDs | endless | column 1 → 8, one tick each, then 4 dark ticks (1.2 s) | a problem; which rows are lit says which (below) | #100 |
| Alternating columns | column LEDs | endless | columns 1 3 5 7 / 2 4 6 8, 5 ticks each | **reserved** for a third problem (D3) | #100 |
| Menu | whole controller | while open | Cycle blinks; the page's LEDs (section 6) | the service menu is open | #108 |

The running light, drawn over one cycle (ticks 0 … 11):

```text
tick     0 1 2 3 4 5 6 7 8 9 10 11
col 1    ● ○ ○ ○ ○ ○ ○ ○ ○ ○ ○  ○
col 2    ○ ● ○ ○ ○ ○ ○ ○ ○ ○ ○  ○
 …
col 8    ○ ○ ○ ○ ○ ○ ○ ● ○ ○ ○  ○      ticks 8–11: all dark, then again

S+M+R lit in the moving column  →  no valid configuration
  M+R lit, S stays dark         →  no connection to the audio server
```

How they stay apart:

- **Blink vs. double pulse**: same length of cycle, different rhythm (one long glow vs.
  two short taps), and on different LEDs (S vs. M).
- **Blink vs. triple answer**: the answer stops by itself after three quick blinks and
  only comes after a press; the blink goes on while the reason lasts.
- **One LED vs. running light**: a problem moves across the whole controller; nothing
  else does.
- **Menu**: the blinking Cycle LED marks it. In Phase 2 a *steady* Cycle LED means "the
  pinned layout is active", so the two do not clash.

### 3. Who wins when patterns meet

**Owner decision needed (D2):** in which order do patterns cover each other?

```text
A (recommended)                         B
1 service menu         whole controller 1 problem pattern     column LEDs
2 triple answer        one LED, ~1 s    2 service menu        whole controller
3 problem pattern      column LEDs      3 triple answer       one LED
4 blink / double pulse one LED          4 blink / double pulse
5 steady               today            5 steady
```

- **A. What you just asked for wins.** The menu and the triple answer only appear after
  a press, and the answer ends after 1.2 s. The menu can show problems itself (a later
  "Health" page). Cost: while the menu is open, a new problem shows only on its page
  or after leaving.
- **B. Problems always win.** A problem can never be missed. Cost: the menu cannot open
  while a problem runs, which is when it would help most; Marker Set's answer is hidden.

**Recommendation: A.** With two problems at once, *no valid configuration* wins over
*no audio server*: without a configuration nothing is assigned, so the audio server
does not matter yet. Problem patterns use only the 24 column LEDs; the transport LEDs
(▶, ●, Cycle) keep their meaning.

### 4. Problem patterns (#100)

**Owner decision needed (D3):** which problems get a pattern?

A guiding rule, proposed: **a whole-controller pattern only for problems where the
controller cannot do its main job** (set volumes and mutes). Everything else goes to
logs, the Status line and Phase 1.7's desktop notifications (ADR 0021).

- **A. Two problems, and the third shape reserved (recommended).** Running light S+M+R:
  *no valid configuration is loaded* (at start: invalid, unreadable or missing, CFG-07;
  ADR 0025's `NewWithoutConfig`). Running light M+R: *no connection to the audio
  server*. Alternating columns stays unused. Phase 1.8's "OBS offline"
  ([#212](https://github.com/Dzobash/apptrol/issues/212)) then decides in its own ADR
  whether it takes the reserved shape or a pattern on ● only; under the rule above, ●
  only fits better, because volumes keep working while OBS is away.
- **B. Add a third now: "screen state unknown"** (no system bus; launchers blocked,
  ADR 0024). Cost: everything except launchers works, so a whole-controller pattern
  would hide working LEDs for a minor problem; on a setup without logind it would run
  all day.
- **C. Add a third now: "media players unavailable"** (session bus lost). Cost: R and ▶
  stop working, volumes do not; same objection as B.

Details under A:

- **A rejected reload gets no pattern.** CFG-07 keeps the previous valid configuration
  active, so the LEDs are still true. The error log and the desktop notification
  report it.
- **The audio-server pattern starts after 2 s** without a connection, so a PipeWire
  restart (about a second) does not flash it; it uses the `After` mechanism. The
  no-configuration pattern starts at once: there is nothing else to show.
- **Both end at once** when the problem ends, followed by the usual re-send (LED-07).
- **Not possible**: an unplugged controller (no LEDs to light) and LED mode "Internal"
  (HW-02: the controller lights LEDs itself, only while a button is held). Both stay
  for the desktop notification and the logs.

**Owner decision needed (D4):** while a problem pattern runs, what happens to the
mute and solo LEDs?

- **A. The pattern replaces every column LED (recommended).** Without a configuration
  they are all dark anyway (LED-05). Without the audio server no mute or solo can be
  applied, so the LEDs would show wishes, not facts. The shape stays whole and
  recognisable. Cost: you cannot see your mutes until the server is back; they are
  kept and come back with the re-send.
- **B. Only LEDs that are off take part.** Mutes stay visible. Cost: a running light
  with holes where M is lit; the shape breaks up and is hard to read.
- **C. Take turns**: the pattern runs for 3 s, then the normal LEDs for 5 s, and so on.
  Cost: a third timing to learn, and neither view is ever steady.

### 5. Solo on an app that is not playing (#101)

As decided in #101 (option C), recorded here as requirements:

- S of the soloed column **blinks** while its app does not play, after **2 s** without
  playing; it is steady again **at once** when the app plays. "Playing" means an
  uncorked stream of the app (MEDIA-10) or a player of the app reporting `Playing`
  (MEDIA-09's matching).
- Solo itself is unchanged (SOLO-01 … SOLO-06): "solo the game, then start it" keeps
  working.
- Logged **once** at info when S is pressed and when a saved solo is restored, not on
  every pause and play during the solo (table in section 9). The Status line names the
  state (SVC-13, e.g. `… · solo on slider 5 (VLC paused)`; #168 already names the solo).
- ADR 0006 gets a dated note pointing here.

### 6. Show the media-key player on Marker Set (#103)

- Pressing **Marker Set** in mode `show_player` gives the **triple answer** on the R LED
  of the column whose app owns the media-key player (MEDIA-06), then that LED shows
  its normal state again. A second press during the answer starts it again.
- When that player belongs to no column, the **▶ LED** gives the triple answer instead.
  With no player at all, nothing blinks (debug record).
- It only shows and starts nothing, so it works in every screen state (see D9).
- Marker Set has no LED of its own; nothing changes there.

**Owner decision needed (D5):** what does Marker Set do when the configuration says
nothing about it?

- **A. `show_player` is the default (recommended).** A configured launcher on
  `marker_set` keeps working exactly as today; `mode = "off"` turns it off. Cost:
  Marker Set gains a job for everyone after the upgrade (harmless: it only blinks).
- **B. Opt-in only.** `marker_set = { mode = "show_player" }` must be written.
  Cost: few people will find it; the example configuration has to advertise it.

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
in the menu: ◀ Track / Track ▶   → previous / next page         (was: Cycle, per #216)
Cycle + Set (a press, no hold)   → leave
30 s without a press (D8)        → leave
```

**Cycle as a modifier. Owner decision needed (D6):**

- **A. Cycle first, always (recommended).** While Cycle is held, Set's own job (launcher
  or `show_player`) does not run; holding both for 3 s opens the menu. Set pressed first
  does its job at once, as today, and Cycle pressed afterwards opens nothing. Cycle's
  own job (Phase 2's pin toggle) runs on Cycle's **release**, and only when no other
  button went down while it was held. One rule to learn.
- **B. Any order, unless Set is a launcher.** With `show_player` or nothing on Set,
  Set then Cycle also opens the menu (the triple answer just shows first). Cost: two
  rules, depending on the configuration.
- **C. Any order, always; Set acts on release.** Set waits to see whether Cycle
  follows. Cost: a launcher on Set becomes slower and changes behaviour (ADR 0019).

Under A, other buttons pressed while Cycle is held keep their normal jobs and only
cancel the pin toggle (Cycle + S / M / R was dropped in #216).

**Page 1, "Configuration"** (the owner's example), per column; everything else dark:

| LED | Steady | Blink |
|---|---|---|
| S | the column's knob controls something | – |
| M | the column's slider controls something | – |
| R | – | R is set up as a launcher |

Page markers: the **Cycle** LED blinks for as long as the menu is open; **◀◀** is lit
on page 1, **▶▶** on page 2, **■** on page 3. ▶ and ● stay dark in the menu. Later
pages ("Health": on = OK, blinking = problem; "Apps": which configured apps run) come
in their own PRs, each adding a row to the menu's documentation page.

Inside the menu, the meanings of section 2 are suspended; the blinking Cycle LED says
so. That is why page 1 may reuse **Blink** for "launcher".

**Owner decision needed (D7):** do sliders and knobs keep working inside the menu?

- **A. Yes, and the menu stays open (recommended).** The menu only shows; a slider
  bumped while reading a page still changes the volume, as expected from a volume
  controller. Any other button (S, M, R, the media keys, Record, the Marker buttons)
  **closes the menu and then does its normal job**, so a microphone mute is never one
  step away. Cost: a volume change is not visible on the LEDs while the menu is open.
- **B. Yes, and moving one closes the menu.** Cost: a small bump ends the menu while
  you read it.
- **C. No, they are ignored in the menu.** Cost: the volume jumps at the next touch
  after leaving (the controller has priority, ADR 0005), and you cannot turn music down
  quickly.

**Owner decision needed (D8):** how long until an idle menu closes?

- **A. 15 s.** Cost: too short to read 8 columns and compare with the configuration.
- **B. 30 s (recommended).** Long enough to read a page; short enough that a forgotten
  menu does not leave the LEDs wrong for long.
- **C. No idle close.** Cost: a forgotten menu keeps the normal LEDs hidden until
  someone presses Cycle + Set.

The menu also closes when the controller disconnects, when Apptrol stops, and when the
controller is released to another user (SVC-09). A configuration reload while it is
open redraws the current page.

**Needed in the controller adapter:** today a transport button's release gives no event
(`controller.Map.Decode`). Holding Cycle and Set, and Phase 2's "Cycle released alone",
need `TransportReleased` for Cycle and Marker Set.

### 8. Screen states

**Owner decision needed (D9):** do the patterns and the menu depend on the screen
state (ADR 0024, ADR 0030)?

- **A. Same in every state (recommended).** Locked, switched away (`inactive`) or
  `unknown`: every pattern shows, Marker Set answers, the menu opens. All of them only
  show and start nothing, which is the line ADR 0024 draws (launchers are blocked
  because they start something unseen). Every press is still logged as a warning while
  locked or `inactive` (LAUNCH-15), so a menu opened at the lock screen appears in the
  log. A launcher on Set stays blocked as before.
- **B. The menu opens only while unlocked**; patterns show everywhere. Cost: one more
  exception to remember; the menu reveals little (which columns have launchers).
- **C. No movement while locked or `inactive`**: patterns become steady, the menu does
  not open. A calm desk at night. Cost: a silent solo or a lost audio server is not
  visible when you come back to the desk until you unlock.

With another user's session in front, Apptrol holds no controller (SVC-08), so none of
this applies.

### 9. Logging

Following ADR 0016; decisions are logged by the mixer, which makes them
(`apptrol.component=mixer`). The LED driver writes no record per frame; an LED it
cannot send is logged as today (`could not set an LED`, debug, `controller`).

| Level | Message | Attributes (besides layout, control, app and button, LOG-14) |
|---|---|---|
| info | `solo on an app that is not playing; every other app is silent` | `apptrol.solo.app_state` (`paused`, `not_running`); on a restored solo without `apptrol.button` |
| debug | `S blinks: the soloed app has not played for 2 s` | `apptrol.solo.app_state` |
| debug | `S steady: the soloed app plays` | – |
| info | `media keys control this player` | `apptrol.player.bus_name`, `apptrol.player.identity`, `apptrol.player.selection` (`most_recent`, `pinned`), `apptrol.led` (`R2` or `▶`) |
| debug | `no media player for the media keys; nothing shown` | `apptrol.player.selection` |
| info | `LEDs show a problem` | `apptrol.problem` (`config_invalid`, `audio_server_lost`), `apptrol.led_pattern` (`running_light_smr`, `running_light_mr`) |
| info | `LEDs no longer show a problem` | `apptrol.problem` |
| debug | `problem pattern hidden by a higher pattern` | `apptrol.problem`, `apptrol.led_pattern` of the winner (D2) |
| debug | `marker set pressed while cycle is held; its own job skipped` | `apptrol.button="marker set"` |
| info | `service menu opened` | `apptrol.menu.page` (`configuration`) |
| info | `service menu page changed` | `apptrol.menu.page`, `apptrol.button` (`track◀`, `track▶`) |
| info | `service menu closed` | `apptrol.menu.close_reason` (`buttons`, `idle`, `button_pressed`, `controller_disconnected`, `controller_released`, `stopping`); with `button_pressed` also `apptrol.button` |

New attributes: `apptrol.solo.app_state`, `apptrol.problem`, `apptrol.led_pattern`,
`apptrol.menu.page`, `apptrol.menu.close_reason`. Not `apptrol.led.pattern`: the
existing `apptrol.led` must not be the start of another name (ADR 0016's rule for log
stores). No new error types: problems keep their existing error records
(`config_invalid`, `audio_connection_lost`); the records above only say what the LEDs
show. Each new attribute gets a constant in `internal/logattr` and a row in
`docs/log-attributes.md`.

Example: pressing Set while Chrome plays, then opening the menu at the lock screen:

```text
INFO media keys control this player apptrol.component=mixer apptrol.button="marker set" apptrol.layout=default apptrol.control=slider2 apptrol.app.id=chrome apptrol.player.bus_name=org.mpris.MediaPlayer2.chromium.instance<pid> apptrol.player.identity=Chrome apptrol.player.selection=most_recent apptrol.led=R2
WARN button pressed while the screen is locked apptrol.component=mixer apptrol.button=cycle apptrol.screen.state=locked
WARN button pressed while the screen is locked apptrol.component=mixer apptrol.button="marker set" apptrol.screen.state=locked
DEBU marker set pressed while cycle is held; its own job skipped apptrol.component=mixer apptrol.button="marker set"
INFO service menu opened apptrol.component=mixer apptrol.menu.page=configuration
INFO service menu closed apptrol.component=mixer apptrol.menu.close_reason=idle
```

### 10. Configuration impact

- `marker_set = { mode = "show_player" }` and `{ mode = "off" }` (section 6). The
  example configuration documents both, commented out (CFG-17).
- No setting for tick length, shapes, delays or the idle time: constants in the code,
  as ADR 0033's `playerPauseDelay`. A setting can come later if someone needs it.
- Nothing else changes; existing files stay valid.

### 11. Proposed requirements

IDs are proposals; the PR that builds each part writes them into
`docs/requirements.md`.

| ID | Proposed wording (short) |
|---|---|
| LED-10 | LEDs MUST use only the shapes of ADR 0051 (steady, flash, blink, triple answer, running light; double pulse and alternating columns reserved). Animation MUST be timed by the service from one shared 100 ms clock; the mixer MUST NOT hold a clock (ADR 0015). |
| LED-11 | When patterns meet, the order of ADR 0051 section 3 MUST apply (D2). |
| LED-12 | While no valid configuration is loaded, the column LEDs MUST show the running light with S, M and R. Without a connection to the audio server for 2 s, they MUST show the running light with M and R (D3, D4). Each MUST end at once when the problem ends, followed by LED-07's re-send. |
| SOLO-08 | While the soloed app has not played for 2 s (no uncorked stream, no player `Playing`), its S LED MUST blink; it MUST be steady again at once when the app plays. Solo itself MUST NOT change. It MUST be logged once at info on pressing S and on restoring a saved solo. |
| MEDIA-13 | Marker Set in mode `show_player` MUST give the triple answer on the R LED of the media-key player's column, or on ▶ when that player is on no column; with no player, nothing MUST blink (debug record). It MUST work in every screen state (D9). |
| CFG-25 | `marker_set` MUST accept `mode = "show_player"` (the default while unset, D5) and `mode = "off"`; `show_player` MUST be rejected on any other button. |
| BTN-02 | Cycle MUST act as a modifier (D6): while Cycle is held, Marker Set MUST NOT do its own job; Cycle and Marker Set held together for 3 s MUST open the service menu. |
| BTN-03 | In the service menu, Track ◀ ▶ MUST change the page and Cycle + Set MUST leave; it MUST close after 30 s without a press (D8), on a controller disconnect or release, and on stop. Sliders and knobs MUST keep working (D7); any other button MUST close the menu and then do its job. |

Changed: **LED-05** (columns without a target are dark *unless a problem pattern runs or the menu is open*),
**LED-06** (▶ may give the triple answer; Cycle blinks and ◀◀ ▶▶ ■ mark the page in the
menu), **BTN-01** (Track and Cycle get jobs in the menu; Marker Set gets `show_player`),
**LOG-15** (gains section 9's records).

### 12. Order of work: one small PR each

```text
1  LED driver + ticks     SetLED with a pattern; internal/leds; Record flash moved in;
                          After/Elapsed replaces HoldPauseLED.  No visible change.
2  #101 silent solo       S blinks after 2 s; logs; ADR 0006 note; SOLO-08
3  #103 show_player       Marker Set answers; config mode; MEDIA-13, CFG-25
4  #100 problem patterns  running lights; priority; LED-11, LED-12, LED-05
5  #108 menu, part 1      transport releases; Cycle as modifier; open/leave/idle; page 1
6  #108 menu, later pages Health, Apps (each its own PR)
```

PR 1 comes first because every later one needs it, and it can be checked on its own:
nothing on the controller looks different. PR 5's "Cycle held / released" handling is
the kind of guard code that ships separately from the simple behaviour, so the menu's
pages do not wait on it. Each PR adds manual test cases for what it makes visible.

## Consequences

- The controller can say "something is wrong", "your solo is silent", "this is the
  media keys' column" and "here is your setup" without a screen. Nothing it shows
  starts anything.
- One small vocabulary of shapes, documented in one table (a docs page lists every
  shape and every menu page). New meanings must fit a free shape or argue for a new
  one; Phase 2's pick-up and #213's OBS fader already have theirs reserved.
- The mixer keeps no clock. Animation lives in one pure LED driver; waiting decisions
  share one `After` / `Elapsed` mechanism instead of growing one per feature.
- The controller sends more MIDI while something moves (at most 24 changes per 100 ms
  tick for a running light, only changed LEDs). USB MIDI handles this easily; nothing
  moves in the normal case.
- Marker Set gets a job by default (D5 A). Cycle and Track get jobs in the menu, ahead
  of Phase 2, in a way that does not collide with the pinned layout or with layout
  stepping outside the menu.
- **Out of scope:** an unplugged controller and LED mode "Internal" (no way to show
  anything; desktop notifications and logs cover them); OBS's own patterns (#212,
  #213, Phase 1.8); a running LED for launchers (#239's backlog); per-user settings for
  speeds or delays.
- Until the owner decides D1 … D9, nothing here is built. A changed decision updates
  this record while it is Proposed; once Accepted, a later change gets a new ADR.
