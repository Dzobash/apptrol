# Apptrol — Requirements

| | |
|---|---|
| **Status** | Phase 1 (0.1.0), Phase 1.5 (0.2.0) and Phase 1.6 (0.3.0: output volume, separate configuration tables) released; later phases outlined |
| **Last updated** | 2026-11-02 |
| **Related** | [Roadmap](roadmap.md) · [Configuration reference](config.md) · [Decision records](adr/) |

## 1. Purpose

Apptrol turns a hardware MIDI controller into a per-application volume mixer on Linux.
Each slider or knob controls the volume of one application (or an input such as a
microphone), so the operating system's software mixer is no longer needed for
day-to-day volume changes.

The first supported controller is the **Korg nanoKONTROL2**. Apptrol is designed to run
next to a main audio interface (for example a GoXLR Mini), but it does not depend on one
and works just as well with a plain internal sound card.

### 1.1 Conventions

- The key words **MUST**, **SHOULD** and **MAY** are used as described in
  [RFC 2119](https://www.rfc-editor.org/rfc/rfc2119).
- Every requirement has a stable ID (`AREA-NN`). IDs are never reused; a dropped
  requirement is marked *withdrawn* rather than deleted. Commits, issues and tests
  reference these IDs.
- **Phase** says when a requirement is delivered. Phases 1 and 1.5 are specified in full;
  later phases are outlined in section 6 and in the [roadmap](roadmap.md).
- A requirement that changes keeps its ID; its text describes the current behaviour,
  followed by how it was before, e.g. *(Until 0.1.x: …)*.

### 1.2 Terms

| Term | Meaning |
|---|---|
| **Control** | A physical slider or knob on the controller. |
| **Column** | One of the eight vertical strips on the nanoKONTROL2: a slider, a knob above it, and the S / M / R buttons next to it. |
| **Target** | What a control acts on: an *app* (one or more playback streams), an *input* (a capture device such as a microphone) or, from Phase 1.6, an *output* (a playback device such as speakers, headphones or a channel of an audio interface). |
| **Default output** | The output the audio server plays new sound on, as chosen in the desktop's volume applet. |
| **Monitor** | A capture device that records what an output plays, named `<output>.monitor`. Never an input or an output for Apptrol. |
| **App** | A target defined in the config, matched against playback streams by name. |
| **Layout** | A set of control → target assignments. Phase 1 has exactly one layout, `default`. |
| **User mute** | Mute set by pressing a column's M button. |
| **Solo** | A temporary state in which only one column's app stays audible. |
| **Position** | The last known physical value of a control (0–127). *Unknown* until the control is first moved, unless restored from saved state. |
| **Media player** | A program that offers playback control over MPRIS on the session bus (Spotify, a browser, VLC, …). A browser offers one, for its most recently used playing tab. |
| **Launcher** | A button set up to start an app (Record, the Marker buttons, or an R button). |
| **Desktop ID** | The name of an installed app's `.desktop` file without `.desktop`, e.g. `com.obsproject.Studio` (Flatpak) or `firefox_firefox` (Snap). |
| **Held state** | A state that lasts only while a button is held: cough, push-to-talk live, talk-over. |

## 2. Scope

### 2.1 In scope (Phase 1)

- Sliders and knobs set the volume of configured apps and inputs.
- M (mute) and S (solo) buttons for slider columns, with LED feedback.
- The controller always has priority over other volume changes.
- State is saved and restored across restarts.
- A TOML configuration file that already uses the layout structure, reloaded automatically.
- Structured logging to journald and/or a log file.
- Runs as a systemd user service on any Linux desktop with PipeWire.

### 2.2 Out of scope for Phase 1

Media buttons, launcher buttons, functions for R and for S on an input column, on-screen
popups, multiple layouts, pick-up, a terminal setup and a tray icon. See section 6 and
the [roadmap](roadmap.md).

### 2.3 Never in scope

- Audio routing or effects (EQ, compression, mixing streams together, replacing the
  microphone signal with a tone ("bleep")).
- Windows or macOS support.
- Replacing the audio interface's own software (e.g. the GoXLR utility).

## 3. Hardware assumptions

| ID | Requirement | Level | Phase |
|---|---|---|---|
| HW-01 | Apptrol MUST support the Korg nanoKONTROL2 in its factory **CC mode** (not a DAW mode) with buttons set to **Momentary** (factory default). | MUST | 1 |
| HW-02 | LED feedback requires the controller's **LED mode set to "External"** (a one-time setting, e.g. with SysEx Controls on Linux or KONTROL Editor on Windows/macOS). With LED mode "Internal", all controls MUST still work; the LEDs then only light while a button is held. | MUST | 1 |
| HW-03 | When the controller connects, Apptrol MUST log an **info** message that LEDs show mute and solo only with LED mode "External", pointing to the README. It is not a warning, because Apptrol cannot yet tell which mode is set. | MUST | 1 |
| HW-04 | The controller mapping (CC numbers) SHOULD be defined in one place in the code so other controllers can be added later. | SHOULD | 1 |
| HW-05 | The controller MUST be found by its ALSA card id (from `[controller] port`), not by a fixed card or device number. | MUST | 1 |
| HW-06 | If the controller's MIDI device is busy (held by another program), Apptrol MUST log a clear error naming the device and retry. | MUST | 1 |
| HW-07 | A command `apptrol test` SHOULD show what the controller sends and toggle the LED of each pressed button, so the controller and its settings can be checked without a configuration. | SHOULD | 1 |
| HW-08 | Within 5 seconds of the controller's device appearing (plugged in while Apptrol runs), a "permission denied" when opening it MUST be logged at debug and retried every 100 ms, as access is granted a moment later. The same MUST apply within 5 seconds of Apptrol starting: a second user's Apptrol starts with their login, before the system gives them the rights. Afterwards it MUST be logged as the error of HW-06's kind (`controller_permission_denied`). The debug record MUST name the moment it follows (`apptrol.controller.grace`). *(Until 0.2.0: always an error. Until 0.2.1: an error at once if the device was present at start.)* | MUST | 1 |

Factory CC numbers of the nanoKONTROL2 (MIDI channel 1). Buttons send 127 on press and 0 on release.

| Element | Columns 1–8 | | Element | CC |
|---|---|---|---|---|
| Slider | 0–7 | | Track ◀ / ▶ | 58 / 59 |
| Knob | 16–23 | | Cycle | 46 |
| S button | 32–39 | | Marker Set / ◀ / ▶ | 60 / 61 / 62 |
| M button | 48–55 | | ◀◀ / ▶▶ | 43 / 44 |
| R button | 64–71 | | ■ / ▶ / ● | 42 / 41 / 45 |

## 4. Requirements

Sections 4.1–4.10 are delivered in Phase 1 (0.1.0); sections 4.11–4.14 and the
requirements marked *Phase 1.5* in other sections in Phase 1.5 (0.2.0), designed in
ADRs [0017](adr/0017-desktop-services-over-dbus.md),
[0018](adr/0018-media-players-through-mpris.md),
[0019](adr/0019-launcher-and-column-buttons.md),
[0020](adr/0020-microphone-column-buttons.md) and
[0022](adr/0022-launcher-command-safety.md). Section 4.15 and the requirements marked
*Phase 1.6* in Phase 1.6 (0.3.0), designed in ADRs
[0026](adr/0026-separate-tables-for-apps-inputs-outputs.md) and
[0027](adr/0027-output-volume.md). The requirements marked *0.2.1* come with that release, designed
in [ADR 0029](adr/0029-controller-follows-the-user-in-front.md).

### 4.1 Controls and volume

| ID | Requirement | Level |
|---|---|---|
| CTRL-01 | Each slider and each knob MAY be assigned one target in the active layout. Unassigned controls MUST do nothing. | MUST |
| CTRL-02 | Moving a control MUST set the volume of its target to the control's position, mapped linearly from 0–127 to 0 % – the target's `max_volume` (CTRL-03), in the audio server's displayed percentage scale, not linear amplitude. For outputs this is the loudest channel's percentage, preserving the other channels' proportions (OUT-14); apps and inputs continue to set every channel equally. | MUST |
| CTRL-03 | Volume MUST stay between 0 % and the app's `max_volume` (default 100 %). `max_volume` MAY be set per app from 1 to 150 %; the control then spans 0 to that value, so it also works as a cap below 100 %. | MUST |
| CTRL-04 | For an **app** target, the volume MUST be applied to every playback stream that matches the app, including several streams of the same program (e.g. several browser tabs). | MUST |
| CTRL-05 | For an **input** target, the volume MUST be applied to the matching capture device. | MUST |
| CTRL-06 | Apps, inputs and outputs that are not assigned to any control MUST NOT be touched (outputs: OUT-01). If a reload or matching-property change ends a playback stream's assignment, Apptrol MUST release any active mute on the newly unassigned stream and stop defending the old assignment's volume and mute (#292). | MUST |
| CTRL-07 | A burst of control events (moving a slider quickly) SHOULD be coalesced so that the latest value is applied without flooding the audio server. The final position MUST always be applied. | SHOULD |
| CTRL-08 | A volume change SHOULD reach the audio server within 50 ms of the control being moved. | SHOULD |

### 4.2 Controller priority

| ID | Requirement | Level |
|---|---|---|
| PRIO-01 | The controller always has priority: whenever a control is moved, its target MUST be set to the control's position, regardless of any volume change made elsewhere (e.g. in the desktop's mixer). | MUST |
| PRIO-02 | Volume changes made outside Apptrol MUST NOT be reverted actively; they are overridden the next time the control is moved. *(Rationale: some apps lower other apps' volume on purpose, e.g. voice-chat ducking.)* | MUST |
| PRIO-03 | When a new playback stream appears that matches an assigned app, its volume MUST be set to the control's known position immediately. During the first 3 seconds, the guard MUST defend the latest volume and mute written for the current assignment against late server restores (#292). If a stream changes controls during talk-over and its level is already low enough that the new control writes no volume, a late server volume restore stands (#375). | MUST |
| PRIO-04 | When a stream is newly assigned and the control's position is *unknown*, the stream's volume MUST be left unchanged. An earlier assignment's volume MUST NOT be restored (#292). | MUST |
| PRIO-05 | A new stream of an app that is user-muted or silenced by solo MUST be muted when it appears. | MUST |

### 4.3 Mute (M)

| ID | Requirement | Level |
|---|---|---|
| MUTE-01 | Pressing M on a slider column MUST toggle the user mute of that column's target; on an input column only in mode `mute` (INPUT-01). *(Phase 1.7, planned — ADR 0054: while the controller is connected and owned, unmuting a microphone column with M is gated on a direct M-on write under LED-14.)* | MUST |
| MUTE-02 | Knobs have no M button; a knob's target MUST only be silenced by solo (SOLO-03) or by a mute made outside Apptrol (MUTE-07). | MUST |
| MUTE-03 | Pressing M on a column without a slider target MUST do nothing. | MUST |
| MUTE-04 | User mute and solo are separate states. An app's stream is muted when it is user-muted **or** silenced by solo. | MUST |
| MUTE-05 | Pressing M on any column while solo is active MUST toggle that column's user mute; the effect becomes audible once solo ends. | MUST |
| MUTE-07 | When an assigned app or input is muted or unmuted outside Apptrol (e.g. in the desktop's volume applet, or with a microphone mute key), Apptrol MUST take over the new state as the control's mute: the M LED follows and the state is saved. The mute applies to the whole app, so its other streams follow. Solo still applies: an app unmuted outside Apptrol while another app is soloed MUST be muted again. An input in mode `hold_to_talk` is the exception: the change is undone (INPUT-03). Changes Apptrol made itself, and settings the audio server restores on new streams (PRIO-03), MUST NOT count as outside changes. *(Unlike volume (PRIO-02), mute is a two-state setting the controller can show, so the controller and the desktop stay in agreement.)* | MUST |

### 4.4 Solo (S)

| ID | Requirement | Level |
|---|---|---|
| SOLO-01 | Pressing S on a slider column whose target is an app MUST turn solo on for that column. | MUST |
| SOLO-02 | While solo is active, every other **app** target in the layout (on sliders and on knobs) MUST be silenced. | MUST |
| SOLO-03 | Solo MUST NOT affect input or output targets (OUT-07). | MUST |
| SOLO-04 | Only one column can be soloed at a time. Pressing S on another column MUST move the solo to that column. | MUST |
| SOLO-05 | Pressing S on the soloed column MUST turn solo off. Every app then returns to its own state: user-muted apps stay muted, all others become audible. Solo MUST NOT return to a previously soloed column. | MUST |
| SOLO-06 | A soloed column's own user mute still applies (soloing a user-muted app results in silence). | MUST |
| SOLO-07 | Pressing S on an input column MUST NOT solo; it acts in the column's S mode (INPUT-01, default cough). *(Until 0.1.x: it did nothing.)* | MUST |
| SOLO-08 | While the soloed app has not played for 2 s (section 5's table; not while its state is unknown), its S LED MUST blink; it MUST be steady again at once when the app plays. Solo itself MUST NOT change. When S is pressed, or a saved solo is restored, and the app is not playing, one info record MUST say so with `paused` or `not_running`, at once, or when the state is first known. | MUST |

Section 5 of [ADR 0051](adr/0051-the-controllers-led-language.md#5-solo-on-an-app-that-is-not-playing-101)
defines the playback states in SOLO-08.

### 4.5 LED feedback

| ID | Requirement | Level |
|---|---|---|
| LED-01 | **App column** — the S LED MUST be lit only on the soloed column. | MUST |
| LED-02 | **App column** — the M LED MUST be lit when the column's app is user-muted. It MUST NOT light up for apps that are only silenced by solo. | MUST |
| LED-03 | **App column** — the R LED MUST show whether the column's app plays and R can control it (MEDIA-09). *(Until 0.1.x: always off.)* | MUST |
| LED-04 | **Input column** — S, M and R LEDs MUST be lit by default so the column is recognisable as an input. S and R stay lit whatever their mode. The M LED MUST be lit only while the input is live: it turns off when the input is muted, with M or by a held state (INPUT-05), and while an earlier control owns its device (INPUT-09). *(Until 0.1.x: only the M mute counted. Phase 1.7, planned — ADR 0054: deliberate microphone opens are gated on a direct M-on write under LED-14; Apptrol detects only OS write acceptance, not LED mode "Internal", a broken LED, or a controller that accepts writes and hangs.)* | MUST |
| LED-05 | Columns without a slider target MUST have all LEDs off. | MUST |
| LED-06 | Transport button LEDs MUST be off, except the ▶ LED, lit while the media-key player plays (MEDIA-06) or giving the triple answer (MEDIA-13), and the Record LED's flash when a launch is requested (LAUNCH-08, LED-11). The ▶ LED follows the same 500 ms pause rule as R (MEDIA-09, ADR 0033). *(Until 0.1.x: always off.)* | MUST |
| LED-07 | LEDs MUST be re-sent whenever the controller (re)connects, the audio server (re)connects, and the configuration or state changes. After a controller connect they MUST be sent again once the controller has started up (it ignores LED messages for a moment after being plugged in); after an audio server connect, again 2 seconds later (a PipeWire restart can reset the controller's LEDs). Taking the controller back after another user was in front counts as a controller connect (SVC-09). | MUST |
| LED-08 | When Apptrol stops, it SHOULD turn all LEDs off, so no LED shows a state that no longer applies. | SHOULD |
| LED-09 | When the computer wakes from sleep or hibernation, Apptrol MUST send every LED again, and again once the controller has started up (it loses power during sleep and starts with its LEDs off). Apptrol learns of the wake-up from systemd-logind on the D-Bus system bus; without a system bus it MUST log a warning, keep working and reconnect (ADR 0023). | MUST |
| LED-10 | LEDs MUST use only the shapes of ADR 0051 (steady, flash, blink, triple answer, running light; double pulse and alternating columns reserved). Animation MUST be timed by the service; endless patterns MUST share one 100 ms counter. A short answer MUST start at its own beginning, a new answer MUST replace it (one at a time), and when it ends the LED MUST show its newest state. The mixer MUST NOT hold a clock (ADR 0015). | MUST |
| LED-11 | A short answer MUST cover the underlying pattern of its one LED (ADR 0051 section 3), including the steady-state clauses of LED-01 … LED-03, LED-06, OUT-10, MEDIA-09 and MEDIA-11's LED clause. The mixer MUST send one underlying pattern per LED and MUST NOT request a short answer on a microphone column. Player commands, launchers and button releases MUST follow their normal rules. A new answer MUST replace a running answer (LED-10), so the Record flash and the triple answer may be cut short. *(Phase 1.7, planned — ADR 0054: releasing S in `mode = "cough"` while M is not muted is gated on M-on under LED-14 — the cough ends, and on write failure the microphone is latched muted as a saved user mute instead of reopening.)* | MUST |
| LED-13 | *Phase 1.7 (planned, ADR 0054; built after #100, #346 and #31).* When a normal `Draw()` while the controller is connected and owned fails with a write error other than `rawmidi.ErrNotConnected` or an unplug error (`ENODEV`/`EOF`), the service MUST open an LED write fault and start one 2 s timer (ADR 0015); further failures MUST NOT restart it. Once 2 s elapse without one complete active `Draw()` frame delivered, the fault MUST become due at the same moment for the desktop warning (OSD-31) and the tray line (TRAY-02); recovery before 2 s MUST show neither. Only one complete active `Draw()` frame with no failed and no pending writes MUST clear the fault (not backoff skips, partial frames or single LED writes). Disconnect MUST supersede it immediately with no 5 s grace (TRAY-02); release (SVC-09) and shutdown MUST clear/suppress it; `ledsOff()` bypasses `Draw()`. Apptrol detects only OS write acceptance, never physical illumination: LED mode "Internal" (HW-02), a broken LED, or a controller that accepts writes and hangs give no warning. (`LED-12` stays reserved for ADR 0051 / #100.) | MUST |
| LED-14 | *Phase 1.7 (planned, ADR 0054; built after #100, #346 and #31).* While the controller is connected and owned, every deliberate open on a microphone column — M in `mode = "mute"` while muted only by M, M in `mode = "hold_to_talk"`, S release in `mode = "cough"` while `held[S]` is still set and M is not muted (if a device switch or other event already ended the cough, the later release is ungated and changes nothing), or a config reload that would make a muted microphone live **on a slider column after the reload** — MUST be gated immediately (not delayed by LED-13's 2 s timer) on that action's own direct bounded M-on write ahead of the frame (updating the driver's cache on success and deleting M's entry on failure, without waiting out or changing the driver's retry schedule). If the direct M-on write returns an unplug error (`rawmidi.ErrNotConnected`, `ENODEV` or `EOF`), it is not an LED fault: no mute latch and no `LED output is failing` warning; the cough or open ends as it does today for a disconnected controller. Any other failed direct M-on write MUST NOT itself open a fault or change the retry schedule; the service MUST then call one normal `Draw()` in the same event-loop turn (M's `sent` entry was deleted, so on an idle controller that frame opens the fault and starts LED-13's 2 s timer if it fails, while during backoff `Draw()` skips because the fault is already open; worst case two bounded writes, ~204 ms, for one column, or one direct write per gated column plus the `Draw()` on a multi-column reload). If the direct M-on write fails with a non-unplug error: the microphone MUST stay muted, talk-over ducking MUST NOT start, no open intent outlives that event (a rejected `hold_to_talk` M press MUST NOT leave `held[M]` set; recovery MUST NOT open the microphone spontaneously; a fresh action whose M-on write succeeds is required), a gated cough S release or config-reload open MUST end the held state and latch `m.muted[c] = true` as a saved user mute (STATE-01, STATE-03), and one warning MUST be logged (`microphone open rejected; LED output is failing`, LOG-14 attributes and `error.type=led_failed`, LOG-12). A reload while the controller is disconnected or released is not an LED fault and behaves as today (no latch, no `LED output is failing` warning), and a microphone removed from the layout or moved to a knob by a reload has no M LED and follows INPUT-09 as today. A cough ended by disconnect, release, device switch or stop stays ungated and reopens the microphone as today (INPUT-07). Mute, `hold_to_talk` re-mute, app/output controls, volume moves, solo, standalone S `talk_over`, guard defence and `AudioSnapshot` recovery MUST never wait on MIDI. Limits: LED mode "Internal", a broken LED, or a controller that accepts writes and hangs are undetectable and not protected by this gate; outside unmutes in `mode = "mute"` remain governed by MUTE-07; non-release cough endings follow INPUT-07. | MUST |

### 4.6 Other buttons

| ID | Requirement | Level |
|---|---|---|
| BTN-01 | Track ◀ / ▶ and Cycle MUST do nothing; they are reserved for layouts (Phase 2). Record, Marker ◀ and Marker ▶ do nothing unless set up as launchers (LAUNCH-01). Marker Set defaults to `show_player` (MEDIA-13, CFG-25). *(Until 0.1.x: R, the transport and the Marker buttons did nothing too.)* | MUST |

### 4.7 State

| ID | Requirement | Level |
|---|---|---|
| STATE-01 | Apptrol MUST save, per layout and per control, the last known position and the mute (set with M, or taken over from outside Apptrol, MUTE-07). *(Phase 1.7, planned — ADR 0054: a user mute latched by a gated cough S release or config-reload open under LED-14 is saved the same way.)* | MUST |
| STATE-02 | State MUST be saved after every change, at most once per second, and written atomically (write to a temporary file, then rename). | MUST |
| STATE-03 | On start, saved positions and user mutes MUST be restored and applied to matching streams and inputs. *(Phase 1.7, planned — ADR 0054: a user mute latched under LED-14 is restored like any other saved user mute.)* | MUST |
| STATE-04 | The soloed column MUST be saved and restored on start, if it still holds an app. (Until 0.1.0-rc2: solo was not saved.) | MUST |
| STATE-05 | If the state file is missing or unreadable, Apptrol MUST start with all positions *unknown* and no user mutes, leave current volumes unchanged, and log a warning (unless it is the first start). | MUST |
| STATE-06 | The state file MUST be stored at `$XDG_STATE_HOME/apptrol/state.json` (default `~/.local/state/apptrol/state.json`). | MUST |
| STATE-07 | State of controls whose assignment was removed from the config SHOULD be discarded. | SHOULD |
| STATE-08 | While no valid configuration is loaded (invalid, unreadable or missing at start), the saved state MUST stay unchanged, except for the positions of controls moved meanwhile, and MUST be applied when the first valid configuration arrives; only then does STATE-07 apply. An invalid input must never cause a write (ADR 0025). *(Until 0.2.0: a start with an invalid configuration erased the saved state.)* | MUST |

### 4.8 Configuration

| ID | Requirement | Level |
|---|---|---|
| CFG-01 | Configuration MUST be a TOML file at `$XDG_CONFIG_HOME/apptrol/config.toml` (default `~/.config/apptrol/config.toml`). A different path MAY be given with `--config`. | MUST |
| CFG-02 | Apps, inputs and outputs MUST each be defined once, in `[apps.<id>]`, `[inputs.<id>]` and `[outputs.<id>]` respectively (CFG-18); layouts MUST refer to them by id. | MUST |
| CFG-03 | Assignments MUST live in a `[layouts.<name>]` table. Phase 1 MUST use the layout named `default`; other layouts MUST be accepted and ignored with an info log. | MUST |
| CFG-04 | An app MUST be matched by a list of case-insensitive substrings compared with the stream's `application.name` and `application.process.binary`. | MUST |
| CFG-05 | An input (`[inputs.<id>]`) MUST be matched by a case-insensitive substring of the capture device's name or description. | MUST |
| CFG-06 | Apptrol MUST reload the configuration automatically when the file is saved, without restarting; a save made after the startup read but before the watcher starts MUST also be applied, without another save (ADR 0025, #294). *(Until 0.3.x: a save between the startup read and the watcher start was missed.)* | MUST |
| CFG-07 | An invalid configuration MUST be rejected with an error log naming the problem; the previous valid configuration MUST stay active. If there is no valid configuration at start, Apptrol MUST start, log the error and wait for a valid file, and load a valid file saved before the watcher starts without waiting for another save (#294). | MUST |
| CFG-08 | Validation MUST reject: unknown control names, references to undefined apps, inputs or outputs, the same target assigned to more than one control in a layout, and empty match lists. Settings of an app, input or output placed directly under a layout MUST be identified as such, with a hint naming the table they belong in (`[apps.<id>]`, `[inputs.<id>]`, `[outputs.<id>]`). | MUST |
| CFG-09 | If no configuration file exists, Apptrol SHOULD create a commented example file and log where it is. | SHOULD |
| CFG-10 | A command `apptrol list` SHOULD print the currently playing streams, capture devices and output devices (OUT-12) with the names used for matching and the control each app, input and output is on, to help write the config. | SHOULD |
| CFG-11 | A command `apptrol check` SHOULD validate the configuration file and exit. | SHOULD |
| CFG-12 | When two apps of the active layout can match the same streams (or input devices), because one match fragment contains another, Apptrol SHOULD warn and name the app that gets them: the one on the first control in the order slider1–slider8, knob1–knob8. When two controls of one kind in the active layout both select the default device (`device = "default"`), so that the later control can never control anything, Apptrol SHOULD warn and name both controls and their ids; a default and a fixed target MAY overlap without a warning (OUT-04, INPUT-09, ADR 0038). | SHOULD |
| CFG-13 | *Phase 1.5.* Buttons MUST be configured per layout in `[layouts.<name>.buttons]`, with the names `record`, `marker_set`, `marker_prev`, `marker_next`, `r1`–`r8`, `s1`–`s8` and `m1`–`m8`. A value is a launcher (`app` = a desktop ID, or `command` = a list of arguments; optional `if_running`) or a `mode`; an `m` button MAY also set `talk_over = true` (INPUT-04). | MUST |
| CFG-14 | *Phase 1.5.* Validation MUST reject, with one record per problem: a launcher with both `app` and `command` or neither, an unknown button name, an unknown `mode` or `if_running` value, a mode that does not fit the button or column (`play_pause` on an input column, or on an output column without `player`, MEDIA-12; `mute` or `hold_to_talk` on anything but M; `cough` or `talk_over` as a mode on anything but S; `cough` together with `hold_to_talk`), an `m` or `s` setting on a column without an input (an entry of `[inputs]`), `talk_over = true` on anything but an `m` button, and a launcher on an M or S button. | MUST |
| CFG-15 | *Phase 1.5.* `[media] player` MAY name an app from `[apps]`, or *(0.4.0)* an output with `player` (MEDIA-12), to pin the media keys to (MEDIA-06); any other id, such as an input or an output without `player`, MUST be rejected, and the error MUST say why (ADR 0045). *(Until 0.3.x: outputs were always rejected.)* | MUST |
| CFG-16 | *Phase 1.5.* An input (`[inputs.<id>]`) MAY set `talk_over_volume`, the volume in percent (0–100) that apps go down to during talk-over; default 25. On an app or output, or outside 0–100, it MUST be rejected. | MUST |
| CFG-17 | *Phase 1.5.* The example configuration (CFG-09) MUST document every Phase 1.5 setting: commented out, with an example value, the accepted values and the default. | MUST |
| CFG-18 | *Phase 1.6.* Apps MUST be defined in `[apps.<id>]`, inputs in `[inputs.<id>]` and outputs in `[outputs.<id>]`, without a `type` key. An id MUST be unique over the three tables, as layouts and `[media] player` refer to targets by id alone; a duplicate MUST be rejected, naming both tables. `talk_over_volume` MUST be rejected outside `[inputs]` (ADR 0026). | MUST |
| CFG-19 | *Phase 1.6.* Until 1.0, `[apps.<id>]` with `type = "input"` MUST still be read as an input, and `type = "app"` as an app; each such entry MUST get one warning at every configuration load and in `apptrol check`, naming the table to move it to. Any other `type` value in `[apps]`, and `type` in `[inputs]` or `[outputs]`, MUST be rejected. | MUST |
| CFG-20 | *Phase 1.6; inputs added after 0.3.0 (#221).* An input or output MUST have exactly one of `match` and `device`; both or neither MUST be rejected. `device` MUST be `"default"` and MUST be rejected on app targets. The old `type = "input"` form follows the input rules (CFG-19). *(0.4.0)* `player` (MEDIA-12) MUST be a nonempty list of nonempty fragments and MUST be rejected in `[apps]`, in `[inputs]` and on an output with `device`, each error naming the entry and saying why (ADR 0045). | MUST |
| CFG-21 | *Phase 1.6.* A match fragment of an input or output that ends in `.monitor` SHOULD be warned about at every configuration load and in `apptrol check`, saying that a monitor records an output and is never matched; the configuration MUST stay valid. | SHOULD |
| CFG-22 | *Phase 1.6.* The example configuration and `docs/config.md` MUST explain how to find the names of inputs and outputs (`apptrol list`; `pactl list short sources` and `pactl list short sinks` without Apptrol) and how `match` works for devices: a case-insensitive part of the name or description, the full name when a short part fits several devices, the first match used with a warning, monitors never matched. | MUST |
| CFG-23 | The example configuration and `docs/config.md` MUST warn about hearing safety where `max_volume` is described: above 100 % the sound is amplified in software and can damage hearing, the first move of a control sets its volume at once, 100 or less is recommended, and the user is responsible for the volumes they set (the software comes without warranty). From Phase 1.6 this also covers outputs, where nothing limits the volume after Apptrol. | MUST |
| CFG-24 | *0.2.1.* `[controller] at_login_screen` MUST accept `"keep"` (default) and `"release"` (SVC-10); any other value MUST be rejected. A reload MUST apply it at once. | MUST |
| CFG-25 | `marker_set` MUST accept `mode = "show_player"` (the default while unset, D5) and `mode = "off"`. `show_player` MUST be rejected on any other button. | MUST |

### 4.9 Logging

| ID | Requirement | Level |
|---|---|---|
| LOG-01 | Apptrol MUST use structured logging (charmbracelet's log library, module `charm.land/log/v2`). | MUST |
| LOG-02 | The log level MUST be configurable: `debug`, `info`, `warn`, `error`; the default MUST be `warn`. *(Until 0.1.x: `info`.)* | MUST |
| LOG-03 | Two outputs MUST be available, usable separately or together: **journald** and **file**. | MUST |
| LOG-04 | Each output MUST have its own format: journald `text` or `logfmt`; file `text`, `json` or `logfmt`. Timestamps MUST have millisecond precision. | MUST |
| LOG-05 | When running under systemd, the journald output MUST mark each line with its severity so that `journalctl -p` filtering works. When started from a terminal, it MUST print coloured text to the terminal instead. | MUST |
| LOG-06 | The file output MUST default to `$XDG_STATE_HOME/apptrol/apptrol.log`; the path MUST be configurable (e.g. to `/var/log/apptrol/` if the user has prepared that directory). If file output is enabled, configuration validation MUST reject a log path that refers to the selected configuration file or saved-state file, including path aliases. | MUST |
| LOG-07 | The file output MUST rotate by size, keeping a configurable number of old files. | MUST |
| LOG-08 | Log level and outputs MUST be updated on config reload without restarting. | MUST |
| LOG-09 | Events MUST be logged at these levels: **info** — start/stop, config loaded/reloaded, controller connected/disconnected, stream matched to a control, mute/solo changes; **warn** — config entry that matches nothing, controller not found, state file unreadable; **error** — invalid config, lost connection to the audio server; **debug** — every volume change, raw MIDI message and button press without a function. | MUST |
| LOG-10 | Every log record MUST carry `apptrol.component`: `service`, `config`, `state`, `audio`, `controller`, `desktop`, `session`, `launcher` or `mixer` (ADR 0016). *(Until 0.1.x: without `desktop`, `session` and `launcher`.)* | MUST |
| LOG-11 | Attribute names MUST follow the OpenTelemetry semantic conventions: their attribute where one exists (`error.type`, `exception.message`, `file.path`, …), otherwise a name in the `apptrol.` namespace; lower case, dot-separated, snake_case within a part. No name may be the start of another, and each name MUST always carry the same type of value, so that log stores can map them. | MUST |
| LOG-12 | Every record about an error MUST carry `error.type` (a fixed word for the kind of error) and, where there is an error message, `exception.message`. | MUST |
| LOG-13 | Every record MUST be one line with a fixed message; values go into attributes. Several problems (e.g. in the configuration) MUST be logged as one record each. | MUST |
| LOG-14 | A record about a control MUST name the layout, the control and, if assigned, the app on it (id, name, type); a record caused by a button MUST name the button. Every button press MUST be logged: mute and solo changes at info, presses without a function at debug. | MUST |
| LOG-15 | *Phase 1.5.* Every decision MUST be logged with its reason, so a feature can be troubleshot from its logs alone: a media player matched to a control (info, with what matched), not matched or ignored (debug, with the reason); an app started (info, with its unit), not started because it runs (info, with how that was found) or failed to start (error); held states starting and ending (info, with the reason they ended). Records follow ADR 0018 (point 9), ADR 0019 (point 15) and ADR 0020 (point 9). *Phase 1.7.* A solo activated on an app that is not playing is logged at info. S starting to blink and playback restoring steady S are logged at debug (SOLO-08, ADR 0051 section 9). Marker Set in `show_player` MUST log the player shown at info, with its bus name, identity, selection and LED, or the absence of a player at debug, with the selection (MEDIA-13, ADR 0051 section 9). | MUST |
| LOG-16 | *Phase 1.5.* `--log-level` SHOULD set the log level for one run without changing the configuration file. It MUST win over the configured level for the whole run, also after a reload; an invalid value MUST stop Apptrol with a clear message; the start record MUST say where the level came from (flag or configuration). | SHOULD |

### 4.10 Service and runtime

| ID | Requirement | Level |
|---|---|---|
| SVC-01 | Apptrol MUST run as a **systemd user service** (per logged-in user, not as root). | MUST |
| SVC-02 | Apptrol MUST NOT require root privileges for normal operation. | MUST |
| SVC-03 | If the controller is not connected, Apptrol MUST keep running, wait for it, and pick it up when it is plugged in. Unplugging MUST be handled the same way. While another user's session is in front, Apptrol does not look for it (SVC-09). | MUST |
| SVC-04 | If the connection to the audio server is lost (e.g. PipeWire restart), Apptrol MUST reconnect with growing waits (reset only after a stable session) and re-apply the current state. After the initial snapshot a reply timeout on a healthy socket MUST fail only that request, be logged, and leave the connection up; only when 4 resyncs in a row time out, with no good resync or refusal in between, MUST the server count as lost. Resync MUST follow control move > guard > outside change > talk-over step for streams (PRIO-01, PRIO-02, PRIO-03, INPUT-04, INPUT-06; an outside raise above an active talk-over limit is ducked and restored on release) and leave default-following device volumes alone (INPUT-09, OUT-03, #339). | MUST |
| SVC-05 | Apptrol MUST shut down cleanly on SIGTERM/SIGINT, saving state first. | MUST |
| SVC-06 | `apptrol --version` MUST print the version, commit and build date. | MUST |
| SVC-07 | On shutdown, Apptrol MUST end solo and unmute every app it silenced by solo. The audio server remembers mutes per app, so otherwise those apps would stay muted after Apptrol exits. User mutes (M) stay. Both are saved first and restored on the next start (STATE-03, STATE-04). *Known limit: if Apptrol quits with solo or talk-over active while audio is slow, the final unmute or volume restore can fail and leave apps muted or at the talk-over level (#339).* | MUST |
| SVC-08 | *0.2.1.* Apptrol MUST hold the controller unless a session of another user is in front at seat `seat0` (logind's `Seat.ActiveSession` and that session's `User` and `Class`). A session of the same user in front, graphical or not, and no session in front MUST NOT count as another user (ADR 0029). | MUST |
| SVC-09 | *0.2.1.* When another user's session comes to the front, Apptrol MUST turn every LED off, close the controller and stop looking for it; held states end (INPUT-07). When that is no longer so, it MUST look for the controller at once and connect as after plugging it in (LED-07). | MUST |
| SVC-10 | *0.2.1.* A login screen (session class `greeter`) in front MUST count as another user with `at_login_screen = "release"`. With `"keep"` it MUST change nothing: the controller stays with whoever had it, so an Apptrol that let go for another user takes it back only when its own user, or nobody, is in front (CFG-24). The lock screen of the user's own session is not a login screen. | MUST |
| SVC-11 | *0.2.1.* For 5 seconds after taking the controller back, and *(0.2.2)* for 5 seconds after Apptrol starts, "busy" (the other user's Apptrol has not let go yet) and "permission denied" (the system has not given this user the rights yet) when opening it MUST be logged at debug and retried every 100 ms; afterwards HW-06 and HW-08 apply. | MUST |
| SVC-12 | *0.2.1.* Without a system bus, or while the seat cannot be read, Apptrol MUST hold the controller whenever it is free, as before, and log a warning once (`seat_unreadable`). Every release and take-back MUST be logged at info with its reason (`apptrol.seat.front`), as in ADR 0029 (point 9). | MUST |
| SVC-13 | *0.3.0.* While running under systemd, Apptrol MUST keep the unit's Status line (`STATUS=` over sd_notify, shown by `systemctl --user status apptrol`) up to date: always the version first, then the state: `controller not found`, `controller connected · N controls assigned`, `controller released (another user in front)`, `waiting for a valid configuration` or `stopping`. An active app solo MUST replace `N controls assigned` with `solo on slider N (<configured app name>)`, and MUST also be appended when the controller is missing or released. The name MUST be followed by `not playing` when neither a matched uncorked stream nor a matched MPRIS player reporting `Playing` exists (the definition shared with #101). The text MUST follow solo on/off/move, saved-solo restoration, configuration changes and stream/player playback changes, without the LED pause delay. Waiting for valid configuration and stopping MUST retain their short texts. The mixer MUST expose only read-only facts; the service builds the text (ADR 0015, ADR 0007 note of 2026-10-25, #168). A text MUST be sent only when it changed, and sending MUST NOT hold up the event loop or the shutdown: systemd's socket can block, so a sender goroutine writes and shutdown waits at most 200 ms for the last text. Without `NOTIFY_SOCKET` (started in a terminal) nothing MUST be sent, and a failure to send MUST NOT stop Apptrol. The unit MUST NOT wait for a ready message (`Type=simple` with `NotifyAccess=main`, ADR 0007), and its `Description=` is Apptrol's one-line summary, the same as the AppStream summary (#99). | MUST |

### 4.11 Desktop connection *(Phase 1.5)*

| ID | Requirement | Level |
|---|---|---|
| DESK-01 | Apptrol MUST connect to the D-Bus session bus at start; every feature that needs D-Bus MUST share this connection, except calls to systemd, which go through go-systemd (ADR 0017), and the wake-up signal from the system bus (LED-09, ADR 0023). | MUST |
| DESK-02 | Without a session bus, or when the connection is lost, sliders, knobs, M, S and the input modes MUST keep working; features that need D-Bus do nothing, and stale media-player state MUST be cleared until reconnect. Apptrol MUST log an error and reconnect, then find the media players again. | MUST |
| DESK-03 | Apptrol MUST NOT start a D-Bus service as a side effect: names that are only activatable are never called. | MUST |

### 4.12 Media players and R on app columns *(Phase 1.5)*

| ID | Requirement | Level |
|---|---|---|
| MEDIA-01 | Apptrol MUST find every media player (bus name `org.mpris.MediaPlayer2.*` with a running owner) when it connects, and follow players appearing and disappearing while it runs. | MUST |
| MEDIA-02 | Players on other devices (`kdeconnect.*`), proxies (`playerctld`) and duplicates (`plasma-browser-integration`) MUST be ignored, before any matching. | MUST |
| MEDIA-03 | A player MUST belong to an app when one of the app's match fragments occurs, case-insensitively, in the player's bus name (without the prefix and without an `.instance…` suffix), in its `Identity`, or in its `DesktopEntry` if it has one. A player that matches apps on several controls belongs to the first control, in the order of CFG-12. | MUST |
| MEDIA-04 | Apptrol MUST send `Play` or `Pause` chosen from the player's `PlaybackStatus`, never the toggle `PlayPause`. | MUST |
| MEDIA-05 | ▶ MUST send `Pause` while the media-key player plays and `Play` otherwise, also when it is stopped (the player then starts the track again, or does nothing without one); ■ MUST send `Stop`, ◀◀ `Previous` and ▶▶ `Next`. Without a player, they do nothing (debug log). | MUST |
| MEDIA-06 | The media-key player MUST be the player that most recently started playing, among all players that are not ignored, on a control or not; without such history a paused one before a stopped one, then by bus name. With `[media] player` set (CFG-15), only that app's players count, or *(0.4.0)* the players of that output's `player` list (MEDIA-12), whether or not it is on a control; if it has none, the media keys MUST do nothing. | MUST |
| MEDIA-07 | R on an app column (mode `play_pause`, the default) MUST pause every playing player of the column's app; if none plays, it MUST play the paused player that started playing most recently, or without such history the first paused one by bus name. A stopped player MUST NOT be started. Player names on one D-Bus connection count as one player and get one command, sent to that connection even if the name has moved to another program meanwhile (ADR 0033, notes, #278). | MUST |
| MEDIA-08 | If the column's app has no player (e.g. mpv without its MPRIS plugin), R MUST do nothing (debug log). | MUST |
| MEDIA-09 | The R LED of an app column in mode `play_pause` MUST be lit while one of the column's app's players reports `Playing`; otherwise off. It MUST follow status changes and players appearing or disappearing, except that a pause MUST darken it only after the player has stayed `Paused` for 500 ms (a pause started by R or ▶ MUST darken it at once), so the short pauses of a browser video seeked with the mouse do not blink it; lighting up MUST stay immediate (ADR 0033). In mode `off` or as a launcher, it MUST be off. These rules describe R's underlying state while a short answer covers it (LED-11). *(Until 2026-10-02 planned to follow the corked state of the app's streams; see ADR 0018, notes. Until 0.3.0 every pause darkened it at once.)* | MUST |
| MEDIA-10 | The audio adapter MUST report whether each stream is corked, and every change of it. | MUST |
| MEDIA-11 | While the screen state is `inactive` (*Switch user*, the login screen in front with `at_login_screen = "keep"`: the session has lost the speakers), ▶, ■, ◀◀, ▶▶ and R in mode `play_pause` MUST send nothing to players. Each press MUST be logged as one warning, `media button pressed while this session is not in front; nothing sent` with the button and the screen state, also when there is no player or the pinned app has none; it replaces LAUNCH-15's warning for that press. The state turning `inactive`, and leaving it, MUST each be logged once at info. Sliders, knobs, M, S and the microphone buttons keep working, and the underlying states of the ▶ and R LEDs keep following the players (LED-11). While `locked` or `unknown`, the media buttons and R work as before. *(0.3.0, ADR 0030.)* | MUST |
| MEDIA-12 | *0.4.0.* An output with `match` MAY set `player`, a list of name fragments (CFG-20). A player MUST belong to such an output when one of the fragments matches as MEDIA-03 says; the output's `match` fragments MUST NOT be compared with players. A player that matches apps and outputs on several controls MUST belong to the first control, in the order of CFG-12, with no extra warning; the info record `media player matched` MUST name the output (`apptrol.app.type=output`) and `apptrol.player.matched_by`. R on the column of an output with `player` MUST default to `play_pause` and then act as MEDIA-07 and MEDIA-08 say, with the LED of MEDIA-09; this MUST also hold when an earlier control owns the output's device (OUT-04), as R never changes the device (OUT-09). Without `player`, R stays as OUT-09 says (ADR 0045). | MUST |
| MEDIA-13 | Marker Set in mode `show_player` MUST give the triple answer on R of column N only when the media-key player belongs (MEDIA-12's first control) to the target on slider N and R on column N is in `play_pause`. Otherwise it MUST answer on ▶. With no player, nothing MUST blink (debug record). The answer MUST work in every screen state while Apptrol holds the controller (D9). MEDIA-11's command gate still applies to the media keys and to R. LED-11 covers its LED clause. | MUST |

### 4.13 Launcher buttons *(Phase 1.5)*

| ID | Requirement | Level |
|---|---|---|
| LAUNCH-01 | Record, the Marker buttons and any R button set up as a launcher (CFG-13) MUST start their app when pressed and permitted by LAUNCH-13 and LAUNCH-14. Without a launcher, Record, Marker ◀ and Marker ▶ do nothing (debug log). Marker Set defaults to `show_player` and MAY be turned off (CFG-25, MEDIA-13). | MUST |
| LAUNCH-02 | A desktop ID MUST be resolved as the Desktop Entry and Base Directory specifications say: `applications/` under `$XDG_DATA_HOME`, then each `$XDG_DATA_DIRS` entry; the first file found wins. A file with `Hidden=true` counts as not installed. A file that cannot be read completely counts as not installed in the same way, and a later folder's copy does not replace it. | MUST |
| LAUNCH-03 | `Exec` MUST be parsed as the Desktop Entry specification says: quoting and escapes, `%f %F %u %U` removed, `%c` replaced by the app's name, `%i` and `%k` dropped. A file with `DBusActivatable=true` and no `Exec` MUST be started through `org.freedesktop.Application.Activate`. | MUST |
| LAUNCH-04 | An app MUST be started by systemd as a transient user unit (`app-apptrol-<desktop-id>@<random>.service`), never as a child process of Apptrol. It MUST keep running when Apptrol stops or restarts; its unit is removed after it exits. | MUST |
| LAUNCH-05 | A `command` MUST be run as a list of arguments, without a shell; `~/` at the start of an argument MUST be expanded. | MUST |
| LAUNCH-06 | With `if_running = "start"` (the default) the app MUST be started on every press; with `"skip"`, not if it already runs (LAUNCH-07). | MUST |
| LAUNCH-07 | Whether an app runs MUST be checked when the button is pressed: first the user manager's units for its desktop ID (`app-*<id>-*.scope`, `app-*<id>@*.service`, and `snap.<snap>.<app>-*.scope` for a Snap ID), then the running processes by the program name from `Exec` or `command`. Only active units count, and the desktop ID MUST be matched both as written and as systemd escapes it (`-` as `\x2d`). Steam games (`steam steam://…`) MUST be passed to Steam unchecked; for apps started through a wrapper (`flatpak`, a shell, `env`, `python`, …) only the units are checked. A check that fails MUST be logged as a warning with `error.type=running_check_failed` and `exception.message` (LOG-12), never taken as "not running": when no check found the app and one failed (systemd could not be asked, the process list could not be read), the app MUST NOT be started and the warning says why; an app found by one check counts as running although another failed. | MUST |
| LAUNCH-08 | When Record requests a launch, its LED MUST flash briefly (up to 0.3 s). A new short answer can cut the flash short (LED-10, LED-11). | MUST |
| LAUNCH-09 | `apptrol list apps [search]` SHOULD print the desktop ID, name and source (`system`, `flatpak`, `snap`, `user`) of every installed app, without `Hidden` or `NoDisplay` ones; the search is case-insensitive over ID and name. Two lines above the table SHOULD say the IDs are for launchers (`app = "<desktop ID>"`) and that a `match` name can differ (`apptrol list` while the app plays). The closing example SHOULD be the first listed ID when a search word narrowed the list, and `record = { app = "<desktop ID>" }` otherwise. | SHOULD |
| LAUNCH-10 | `apptrol check` and every configuration load SHOULD warn about desktop IDs that are not installed; this MUST NOT make the configuration invalid. | SHOULD |
| LAUNCH-11 | An app that cannot be started MUST be logged as an error (`app_start_failed`); Apptrol keeps running. | MUST |
| LAUNCH-12 | Validation MUST reject a launcher `command` that deletes everything (`rm` with `-r` and `-f` on `/`, `/*`, `~`, `$HOME`, `${HOME}`, `/home` or `/home/<user>`, each home form with an optional trailing `/` or `/*` but not deeper `…/…` descendants), wipes a disk (`mkfs*`, `wipefs`, `dd` to `/dev/…`, writing to a disk device), is a fork bomb, runs a download (`curl`/`wget` piped to a shell), changes rights on everything (`chmod -R`/`chown -R` on the same targets), or uses `sudo`, `su` or `doas`; also after wrappers and inside `sh -c` text. The error MUST name the group and point to docs/config.md. Desktop IDs are not checked. It is a safety net against accidents, not security (ADR 0022). | MUST |
| LAUNCH-13 | A launcher MUST start its app while the user's graphical session is unlocked and in front: logind reports it with `LockedHint` false and `Active` true. While it is locked, or another session is in front, a launcher MUST start nothing unless it has `when_locked = true` (LAUNCH-14). Whenever this cannot be told (no system bus, no graphical session, a lost connection, before the first answer), no launcher may start, whatever the configuration, and the press MUST be logged. An unreadable state MUST be warned about once per outage until a read succeeds or the system bus connection is lost (ADR 0024), matching SVC-12 (ADR 0029). Every other control works whatever the screen state (ADR 0024), except the media buttons and R while `inactive` (MEDIA-11, ADR 0030), as long as Apptrol holds the controller: while another user's session is in front, it does not (SVC-08), so `inactive` is only seen at the login screen with `at_login_screen = "keep"`. *(Until 0.2.0: Apptrol kept the controller while another user's session was in front. Until 0.3.x: the unreadable-state warning repeated at every retry, every 5 seconds.)* | MUST |
| LAUNCH-14 | `when_locked = true` on a launcher (only there; default `false`) MUST let it start its app also while the screen is locked or another session is in front. Every configuration load and `apptrol check` MUST warn about each launcher that has it. | MUST |
| LAUNCH-15 | While the screen is locked or another session is in front, every press of a button on the controller MUST be logged as one warning: a launcher with whether it started, a media button or R in mode `play_pause` while `inactive` with MEDIA-11's warning that nothing was sent, any other button with its name. Releases, sliders and knobs are not reported, and nothing is reported while the screen state is unknown. While another user's session is in front, Apptrol does not hold the controller (SVC-08), so no presses reach it. | MUST |
| LAUNCH-16 | `apptrol list outputs`, `apptrol list inputs` and `apptrol list playing` SHOULD each print only that section of `apptrol list` (CFG-10, OUT-12), from the same code, so the two cannot drift apart. They take no search word, unlike `list apps` (LAUNCH-09), which the `list playing` heading points to. An unknown word after `list` SHOULD name the valid ones (`apps`, `outputs`, `inputs`, `playing`). | SHOULD |

### 4.14 Input column buttons *(Phase 1.5)*

| ID | Requirement | Level |
|---|---|---|
| INPUT-01 | M, S and R on an input column MUST each act in a mode (CFG-13). M: `mute` (default) or `hold_to_talk`, with the option `talk_over`. S: `cough` (default; `off` with `hold_to_talk`), `talk_over` or `off`. R: `off` (default) or a launcher. | MUST |
| INPUT-02 | `cough`: the input MUST be muted while S is held. *(Phase 1.7, planned — ADR 0054: releasing S while M is not muted is gated on M-on under LED-14; if that write fails, the cough ends and the column is latched muted as a saved user mute.)* | MUST |
| INPUT-03 | `hold_to_talk`: the input MUST be live only while M is held, and muted otherwise: from the moment this mode is configured, after a restart and while Apptrol is stopped. A mute or unmute made outside Apptrol MUST be undone (unlike MUTE-07). A saved M mute of the control MUST be dropped. | MUST |
| INPUT-04 | Talk-over is active while S in mode `talk_over` is held, and, with `talk_over = true` on M, while the input is live through M (`hold_to_talk`: M held; `mute`: not muted with M; a cough does not end it). While it is active, every app stream of the layout MUST go down to the input's `talk_over_volume` (CFG-16), but never up: a stream already at or below it stays where it is and is not written. With talk-over active from several inputs, the lowest volume applies. An app whose control position is unknown (PRIO-04) MUST be muted instead, as its volume is unknown. When talk-over ends, each stream that talk-over turned down MUST return to the volume it had before talk-over started, unless its control was moved (INPUT-06), its volume was changed outside Apptrol meanwhile (PRIO-02), or it became unassigned or moved to a control with an unknown position during talk-over (CTRL-06, PRIO-04, #292). In those last two cases it keeps its ducked level. A stream talk-over did not write to stays unchanged, and an app muted by talk-over MUST be unmuted unless it is muted otherwise (MUTE-04). A stream whose earlier level is unknown goes to its control's position. Inputs are not changed. *(Until 0.3.x: every app returned to its control's position. Phase 1.7, planned — ADR 0054: a rejected microphone open under LED-14 MUST NOT start talk-over ducking, and a cough S release latched muted under LED-14 ends M talk-over.)* | MUST |
| INPUT-05 | Held states MUST be kept apart from the M mute, like solo (MUTE-04): an input is muted when it is muted with M (mode `mute`), or coughing, or in `hold_to_talk` and M is not held. *(Phase 1.7, planned — ADR 0054: a gated cough S release or config-reload open that fails M-on under LED-14 ends the held state and latches the existing M user mute rather than adding a new mute kind.)* | MUST |
| INPUT-06 | A control moved during talk-over MUST win over the stream's earlier level: its position is remembered and applied when talk-over ends (while talk-over stays active, capped at the talk-over volume). A stream appearing during talk-over whose volume is already at or below that lower level stays unchanged; otherwise it gets the lower of the talk-over volume and its control's position, and returns to its control's position when talk-over ends. *(Until 0.3.x: a new stream always got the lower of the two levels.)* | MUST |
| INPUT-07 | A held state (M in `hold_to_talk`, S in `cough` or `talk_over`) MUST end when its button is released, when the controller disconnects or is released for another user (SVC-09), when a configuration reload changes the button's mode or the column's input, when the column's microphone device changes (INPUT-09), and when Apptrol stops. Held states MUST NOT be saved. | MUST |
| INPUT-08 | Apptrol MUST act on the release message (value 0) of M and S on input columns; the controller's buttons must be set to Momentary (HW-01). | MUST |
| INPUT-09 | An input with `device = "default"` MUST follow the server's default capture device, including snapshots and a default named before its device appears. Its saved mute MUST follow the control; volume MUST stay with the device until the control moves. A device switch MUST end that column's held M and S states before muting the new default in `hold_to_talk`; a fresh press is needed to go live. The previous device MUST be released, unmuted if Apptrol muted it, with no further guard writes. The first control (sliders 1–8, then knobs 1–8) MUST own an input selected by several targets; later controls MUST NOT write it or change their saved mute. For 3 seconds after an input appears, the adapter MUST defend the owner's volume and mute against late server restores without taking them over as saved mutes; ownership answers MUST apply only to the newest reported identity. A default owner taking over MUST stop defending the earlier owner's volume. See ADR 0038's note of 2026-11-03. | MUST |

### 4.15 Output targets *(Phase 1.6)*

Designed in [ADR 0027](adr/0027-output-volume.md); fixed-output ownership updated
by [ADR 0035](adr/0035-first-control-owns-matched-output.md). Output balance
(OUT-14 to OUT-16), designed in [ADR 0039](adr/0039-output-volume-keeps-channel-balance.md),
is implemented for 0.3.0 (#156).

| ID | Requirement | Level |
|---|---|---|
| OUT-01 | A control assigned an output MUST set the output device's volume, mapped as for every target up to its `max_volume` (CTRL-02, CTRL-03), preserving its channel balance (OUT-14). Stream volumes MUST NOT be changed; outputs on no control MUST NOT be touched. | MUST |
| OUT-02 | An output with `match` MUST be matched by a case-insensitive part of the output device's name or description; monitors MUST NOT be matched. When several devices match, the first by name MUST be used and a warning MUST name all of them; the chosen device MUST be kept while it still matches. | MUST |
| OUT-03 | An output with `device = "default"` MUST act on the audio server's default output and follow every change of it at once. The new default MUST keep its own volume until the control is moved; the control's mute MUST apply to it at once. The previous default MUST keep its volume and MUST be unmuted if Apptrol muted it and no other control holds it. Without a default output, the control MUST do nothing. Only a move of the control MUST set the default output's volume: not a connect, reload or change of the default (ADR 0038). A device that appears and becomes the default within 3 seconds MUST get the control's mute defended as OUT-05 says, also when it first appeared with no owner; a volume an earlier owner set on it MUST NOT be defended once the default control holds it (ADR 0038 point 6). | MUST |
| OUT-04 | When fixed output targets choose the same device, the first control (sliders 1–8, then knobs 1–8) MUST own it. Later conflicting controls MUST NOT change its volume or mute; their M presses MUST NOT change saved mute. The conflict MUST be logged at warning when it begins and at reload, identifying the device, winning control and ignored control. Actual matched devices, not target display names or equality of match lists, decide conflicts (ADR 0035). The same rule MUST decide when the default output (`device = "default"`) is a device a fixed output holds; that overlap is allowed, so it MUST be logged at info instead, when it begins and at reload (ADR 0038). | MUST |
| OUT-05 | PRIO-01, PRIO-02 and MUTE-07 MUST apply to outputs as to apps: outside volume changes are not reverted, outside mutes are taken over. A device that appears and matches a fixed output MUST get the control's known position and mute. A volume or mute the audio server restores on the device afterwards MUST NOT count as an outside change: within 3 seconds of the device appearing, Apptrol MUST set the owning control's volume and mute again (as PRIO-03 and MUTE-07 do for streams). Within those 3 seconds, a mute change on a device no control holds MUST NOT be taken over by a control that gets the device afterwards (ADR 0027 note of 2026-10-26). | MUST |
| OUT-06 | M on an output column MUST toggle the output's mute (MUTE-01); the mute is saved per control (STATE-01). An output on a knob MUST only be silenced by an outside mute. | MUST |
| OUT-07 | Outputs have no solo: S on an output column MUST do nothing, and a press MUST be logged at debug. App solo MUST NOT touch outputs (SOLO-03). *(Planned until 2026-10-23: S solos the output; withdrawn by ADR 0036.)* | MUST |
| OUT-08 | *Withdrawn (ADR 0036).* Was: output solo saved and restored like app solo, and ended on shutdown. | – |
| OUT-09 | R on an output column MUST be `off` (default) or a launcher; `play_pause` MUST be rejected, unless the output has `player`: then `play_pause` is the default, and `off` or a launcher MAY be set (MEDIA-12, ADR 0045). R MUST NOT change the output or the default output. | MUST |
| OUT-10 | On an output column, the M LED MUST be lit while the control's output is muted, with M or by a mute taken over from outside Apptrol (LED-02); S MUST be off, and R too unless the output has `player`, when it follows MEDIA-09 (MEDIA-12). A control whose device an earlier control owns MUST NOT light M (OUT-04, ADR 0035). *(Until 2026-10-23: S was to be lit while soloed; ADR 0036. Until 0.3.x: R always off.)* | MUST |
| OUT-11 | Talk-over (INPUT-04) MUST NOT change outputs. | MUST |
| OUT-12 | `apptrol list` SHOULD print the output devices like the input devices: description, name, the control each is on, and `*` on the default output. Monitors MUST NOT be listed as inputs or outputs. | SHOULD |
| OUT-13 | Every output decision MUST be logged with its reason (LOG-15): a device matched (info, with `apptrol.device.selected_by` `match` or `default`), several or no devices matching (warning), the default output changing and keeping its volume (info), no default output (info), conflicting fixed controls on one device (warning, OUT-04), the default output on a device another control holds (info, OUT-04), devices on no control (debug); records as in ADR 0027 (point 12), updated for fixed-output ownership by ADR 0035 and for the default output by ADR 0038. | MUST |
| OUT-14 | Every output volume write, on a slider or knob and on a fixed or default output, MUST preserve the proportions of its channels in the server's displayed percentage scale: `requested × channel / loudest`, rounded to protocol units. The loudest channel MUST follow the control's requested percentage and no channel MUST exceed it. This MUST always apply, without a setting, to mono, stereo and multichannel outputs, including boost and silent channels. The output percentage in `apptrol list` MUST be the maximum channel percentage. Apps and inputs are unchanged (ADR 0039). | MUST |
| OUT-15 | Output balance MUST come from the server's channels and channel positions on connect, appearance and subsequent reads, subject to OUT-16. The adapter MUST retain the last usable nonzero balance for a live device and layout through zero volume, without drift from its own rounded writes or echoes. If all channels are zero and no balance is known, the next nonzero write MUST use equal channels. Removal and reconnect MUST discard cached balance; a new channel layout MUST NOT reuse old channel positions. Balance MUST NOT be saved to disk or carried between devices by a control, and mute MUST NOT change it. Outside changes after the guard window MUST stay and supply the balance for the next move (PRIO-02). | MUST |
| OUT-16 | Within OUT-05's three-second window, once a volume is requested, the output guard MUST defend the requested maximum-channel level while accepting the server's usable channel balance, including late restores and deliberate applet changes. Notifications and the 200 ms read-back MUST use the same path: retain ratios for own rounded echoes or all-zero reads (OUT-15), otherwise accept the read's balance, then correct the maximum to the requested level if it differs by more than 0.5 percentage points. Corrections MUST scale the latest balance; a balance-only change at the requested maximum MUST be kept. The latest move MUST replace the requested level. Generation-tagged ownership, release and `ForgetOutputVolume` MUST retain their existing effects; a pending ownership answer MUST NOT permit defense. A changed channel layout MUST discard obsolete channel positions and use the new layout's balance for any still-authorized defense. | MUST |

For OUT-05, the defended output volume is its maximum-channel level; server balance
changes are accepted even during the guard window (OUT-16). For OUT-13,
debug records MUST also explain the selected or retained balance and its source,
zero/layout fallbacks, per-channel reads and writes, and guard corrections, as in
ADR 0039's logging table.

OUT-16's same balance and level rules MUST also apply when `KeepOutput` checks
the latest read held while ownership was pending: use its channels and the latest
requested level, not a channel average or a flat write. A stale answer MUST do
nothing, and a keep answer MUST NOT restart an expired volume guard.

For OUT-15, a full resync after event overflow or a request failure MUST discard cached balance just
like reconnect, even if the device name, server index and channel positions still
match. Nonzero snapshot levels supply fresh ratios; an all-zero snapshot MUST use
equal-channel fallback for the next nonzero write. This is an explicit exception
to retaining balance through zero for a live device (ADR 0039).

### 4.16 Status tray icon *(Phase 1.7)*

Designed in [ADR 0053](adr/0053-status-tray-icon.md), accepted 2026-12-19
([#346](https://github.com/Dzobash/apptrol/issues/346)), and amended by
[ADR 0054](adr/0054-led-write-fault-warning-and-tray-line.md), accepted 2026-12-25
(built after #100, #346 and #31). Implementation pending. The menu stays in Phase 3
(ADR 0021).

| ID | Requirement | Level |
|---|---|---|
| TRAY-01 | The service MUST export one item at `/StatusNotifierItem` on the shared session-bus connection (DESK-01) with the interfaces `org.kde.StatusNotifierItem`, `org.freedesktop.DBus.Properties` (`Get`, `GetAll`) and `org.freedesktop.DBus.Introspectable`; `ItemIsMenu = false`, `Menu = "/NO_DBUSMENU"` with no object there, and `Activate`, `SecondaryActivate`, `ContextMenu` and `Scroll` MUST do nothing. | MUST |
| TRAY-02 | The icon MUST show one of three levels: **Problem** (`NeedsAttention`) while the audio outage is due (the same moment as LED-12) or no valid configuration is loaded; otherwise **Warning** (`Active`) while the controller is not connected and no controller grace runs, while a detected LED write fault is due (2 s without a complete active LED frame delivered, LED-13; ADR 0054), or after a failed reload while the previous valid configuration runs, until a reload succeeds; otherwise **OK** (`Active`). The service MUST run a 5 s controller grace after start and after taking the controller back, ending early only on a real `ControllerConnected` (not `Resync`, not while released) and cancelled by a release, and MUST evaluate the level again when it expires. A disconnect from a connected controller MUST supersede a due LED write fault immediately with no 5 s grace, and a release (SVC-09) or shutdown MUST clear/suppress it. The rejected-reload condition MUST be raised only while a valid configuration runs. A released controller (SVC-09) MUST NOT count as a warning. | MUST |
| TRAY-03 | `ToolTip` MUST carry every current ADR 0053 / ADR 0054 line in priority order (`audio_outage`, `no_config`, `controller_missing`, `led_output_failing` as `Controller LED output is failing`, `reload_rejected`), Problem lines first, joined with `\n` (or `Running`); `Title`, `IconAccessibleDesc` and `AttentionAccessibleDesc` MUST be `Apptrol`, or `Apptrol: <first line>` when not OK. No app, device or player names. The tray and the Status line (SVC-13, unchanged) MUST be built by the service from the same read-only facts (ADR 0015). | MUST |
| TRAY-04 | Icons MUST be built into the binary and sent as straight ARGB32 `IconPixmap` / `AttentionIconPixmap` (16, 24 and 32 px; `IconName` and `AttentionIconName` empty); in Problem both carry the problem image. Warning and Problem badges MUST differ by shape, not only by colour. The embedded PNGs MUST match `docs/assets/brand/png/` (a `make check` test). | MUST |
| TRAY-05 | The item MUST be exported before it registers with `org.kde.StatusNotifierWatcher`. The owner-change match MUST be added before `GetNameOwner`, ordered by the connection's sequence numbers; registration MUST go to the observed unique owner with `NO_AUTO_START`, again on every new owner and after every session-bus reconnect (DESK-02), and a reply from an old owner or connection MUST be discarded. An unowned watcher MUST NOT be called (DESK-03). | MUST |
| TRAY-06 | All tray calls, replies and signals MUST run on one tray goroutine fed by a one-slot, latest-wins channel; the event loop MUST only swap the snapshot and wake that goroutine, and MUST NOT wait for a tray reply. Property reads MUST use an immutable snapshot, never mixer state. A tray failure MUST NOT affect audio, LEDs, players or notifications. Known limit (ADR 0017, ADR 0018): a stalled session-bus socket blocks every writer on the shared connection, so a media command sent from the event loop — and a shutdown waiting for that loop — can wait behind a blocked tray write, as it already can behind any other D-Bus write. | MUST |
| TRAY-07 | Level changes, registration and failures MUST be logged as in ADR 0053's logging table, amended by ADR 0054 to include `apptrol.tray.reason=led_output_failing` (constant in `internal/logattr` and row in `docs/log-attributes.md` added on implementation). | MUST |

### 4.17 On-screen display *(Phase 1.7)*

Designed in [ADR 0052](adr/0052-on-screen-display.md), accepted 2026-12-19, and
amended by [ADR 0054](adr/0054-led-write-fault-warning-and-tray-line.md), accepted
2026-12-25 (built after #100, #346 and #31); ADR 0052's order of work step 0 adds these
rows before any code, for [#31](https://github.com/Dzobash/apptrol/issues/31). Implementation
pending. The sender lives in `internal/desktop` on the shared session-bus connection
(DESK-01, ADR 0017) behind a small interface (QA-06); the mixer stays pure (ADR 0015).
[ADR 0051](adr/0051-the-controllers-led-language.md) §3.1 (the microphone mute
confirmation) and §4 (LED-12, the rejected reload) apply where cited below.

| ID | Requirement | Level |
|---|---|---|
| OSD-01 | The default route for every on-screen event on every desktop MUST be the desktop notification (`org.freedesktop.Notifications.Notify`). (ADR 0052) | MUST |
| OSD-02 | The KDE native slots (`org.kde.osdService` at `/org/kde/osdService`, exported by `org.kde.plasmashell`) MUST be used only with `[osd] native = true` (OSD-05), per target as decided: app volume → `mediaPlayerVolumeChanged`, a control on the **default** output → the two-argument `volumeChanged` when introspected, a control on the **default** mic → `microphoneVolumeChanged`, and the text states (muted, solo, transport, launcher, menu) of every other control → `showText`. (ADR 0052) | MUST |
| OSD-03 | An output or mic control with a fixed device match (e.g. a named second microphone, INPUT-09) MUST use the notification for **all** its feedback — volume and text states (muted, muting…, live) alike — opt-in or not, and so MUST every problem notification (OSD-20). (ADR 0052) | MUST |
| OSD-04 | The slot signature MUST be introspected on the current owner of `org.kde.plasmashell` and re-probed on `NameOwnerChanged`. The app and mic slots cap at 100 %, so above 100 % app and mic targets MUST use the notification; only the two-argument output slot can show more. (ADR 0052) | MUST |
| OSD-05 | `[osd]` MUST accept exactly two keys: `enabled` (bool, default `true`) and `native` (bool, default `false`, the opt-in of OSD-02). `enabled = false` MUST switch off only the ordinary feedback of this section — volume, mute, solo, transport, button and launcher results — and MUST never switch off a problem notification (LED-12, ADR 0021 point 4, ADR 0051 §4, ADR 0054 / OSD-31). (ADR 0052, ADR 0054) | MUST |
| OSD-06 | A launcher button in `[layouts.<name>.buttons]` MUST accept an optional `name` (string) that its feedback shows instead of the default label; it MUST be shown text only and MUST NOT change how the launcher runs or is matched. (ADR 0052) | MUST |
| OSD-07 | Launcher outcomes MUST be reported from the adapter results: "Starting <app>" only after the launch was attempted; "already running; skipped" when the running check found the app (LAUNCH-07); "could not tell whether <app> runs; not started" when the check was inconclusive; and "not started" on `app_start_failed`. (ADR 0052) | MUST |
| OSD-08 | Without `name`, an `app` launcher MUST use the app's name from its desktop file and a `command` launcher the program's file name (the last part of `command[0]`, never folder or arguments), or a generic "Command started" when the program is a wrapper — a program in either the running check's or the blocked-command check's wrapper list (the union), read through one helper. The command line and its arguments MUST never be shown. (ADR 0052) | MUST |
| OSD-09 | While the screen is `locked`, `inactive` or `unknown`, launcher feedback MUST keep generic text with no name ("launcher started", "launcher blocked", "launcher skipped", "launcher not started"). (ADR 0052) | MUST |
| OSD-10 | A Set press swallowed by a held Cycle (ADR 0051 D6) MUST never report a launch. (ADR 0052) | MUST |
| OSD-11 | On-screen feedback MUST show interpreted outcomes — a mixer gate decision (a blocked press, reported as blocked: launchers while `locked`/`inactive` without `when_locked` and every launcher while `unknown`, LAUNCH-13/14; the media buttons and R in `play_pause` mode while `inactive`, MEDIA-11) or an adapter result — never a forwarded input event or action. (ADR 0052) | MUST |
| OSD-12 | The volume/mute mapping MUST keep volume, requested mute and confirmed mute apart: v > 0 shows v on the target's route (OSD-02); a confirmed mute shows "<target>: muted"; an unconfirmed one "<target>: muting…"; the other events show "Solo: <app>", "<player>: playing" / "paused" (Stop / Next / Previous shown as the command sent), held microphone controls as press/release text (e.g. "Microphone: live" / "muted (hold)", INPUT-07/08), menu open/page/close as text (ADR 0051 §7), and an outside mute taken over (MUTE-07) as the resulting state. The transport label MUST be the owning control's configured `name`, never the player-supplied MPRIS `Identity` or a media title, with a generic "Player" when no target is configured. A button without a function MUST show nothing on screen (debug log only). (ADR 0052) | MUST |
| OSD-13 | A volume (level) notification MUST carry the target name and the actual percentage in its summary (e.g. "<app>: 150 %"; the summary is required, the body optional), with the `value` hint where the daemon draws a bar (mako, dunst, swaync); where no daemon draws a bar (stock GNOME Shell's daemon; stock Plasma's popup is expected to draw none) the feedback is text-only, but the percentage MUST always be in the summary (OD-2). The only names shown MUST be: a name configured in `config.toml` (an app, target or launcher `name`); unlocked only, an `app` launcher's desktop-file `Name` without `name`; unlocked only, a `command` launcher's program file name or "Command started". Media titles, the player-supplied MPRIS `Identity`, command lines, file paths, hostnames and secrets MUST never appear on screen. (ADR 0052) | MUST |
| OSD-14 | An unmuted 0 % on any target (output, mic or app) MUST be sent only to the notification as "<target>: 0 %" with `value` 0 — never to a native KDE volume slot (the output and mic slots read `<= 0` and the app slot `== 0` as muted), and never with the muted icon or word. (ADR 0052) | MUST |
| OSD-15 | Microphone "Muted" MUST be shown only while ADR 0051 §3.1's confirmation holds for the device the column's control owns (default mic or fixed match, INPUT-09) and the current mute request, re-checked right before the call is sent; a read showing that device live MUST withdraw it whatever its age and correct the screen on the route that showed it: a notification replaced with its stored `replaces_id`; while the "Muted" `Notify` is unanswered, the correction waits as that target's newest queued entry (one call in flight per target) and goes out when the reply arrives; if the call times out first, the correction goes out at once, with the stored id when the target has one and with `replaces_id = 0` when it has none. (ADR 0052) | MUST |
| OSD-16 | A native "Microphone Muted" popup (default mic only) MUST always be corrected with exactly one `showText` carrying the live text (e.g. "Microphone: live, 40 %" or "Microphone: live, 0 %"), whatever the live level and on every Plasma version — never `microphoneVolumeChanged` and never `hide()` for the correction — sent whenever Apptrol's last native call was its own "Microphone Muted", with no time limit. (ADR 0052) | MUST |
| OSD-17 | While the screen is `locked`, `inactive` or `unknown`, the percentage and the bar (the native slot's bar, the `value` hint where the daemon draws one) MUST still show, and actions MUST show as generic text ("muted", "volume", "solo") with no app, target or launcher names (OD-1). On entry into one of those states: queued feedback MUST be sent redacted; every stored notification id — named or not, except the LED-12 and LED write-fault warnings' (OSD-31) — MUST be withdrawn (`CloseNotification` to its owner, then forgotten); every outstanding call except LED-12's and the LED write-fault warning's MUST be marked (its late reply is then closed once, per OSD-19); on Plasma ≥ 6.7 `hide()` MUST be called once if Apptrol sent any native call since the screen was last `unlocked`, and once more when a still in-flight native call's reply or timeout arrives (on ≤ 6.6 the OSD times out by itself); and then, for every target touched by the withdrawal or the marking (a withdrawn id or a marked call) whose feedback is still relevant, one redacted copy MUST be re-sent with `replaces_id = 0`. On the way back to `unlocked` nothing MUST be re-sent retroactively, and the LED-12 and LED write-fault warnings (which name nothing) MUST be neither withdrawn nor re-sent by a lock or unlock. (ADR 0052, ADR 0054) | MUST |
| OSD-18 | A stored `replaces_id` MUST be valid only for the target it was stored for and only for the unique bus name that issued it while that name still owns `org.freedesktop.Notifications`; a non-zero `replaces_id` MUST be sent only to that unique name, never to the well-known name. The sender MUST forget a stored id when `NotificationClosed(id, reason)` arrives for it from the owning unique name, and MUST forget all stored ids on an owner replacement (`NameOwnerChanged` with a non-empty old owner and a different new owner) and on a session-bus reconnect; the next send MUST then use `replaces_id = 0`. An initial activation (no owner → owner) MUST not count as a replacement, and a signal from a unique name that does not own the well-known name MUST be ignored. An unowned `org.freedesktop.Notifications` MAY be D-Bus activatable, and the first id-0 send MAY activate it (one call with the usual timeout); "activatable" MUST be told apart from "unavailable". When no daemon owns or can be activated under `org.freedesktop.Notifications`, nothing MUST be shown and the `no notification daemon` warning MUST be logged once per outage. (ADR 0052) | MUST |
| OSD-19 | A `Notify` MUST be outstanding from the moment it is sent until its reply arrives, its owner is replaced or the bus reconnects — its call timeout does not end it. Five events MUST mark outstanding calls: entering `locked`/`inactive`/`unknown` (every call except the LED-12 and LED write-fault warnings'), the LED-12 warning stopping being due, the LED-12 warning becoming closed, the LED write-fault warning stopping being due (cleared or superseded, OSD-31), and sending a newer call for the same target (marking that target's older outstanding calls). Every reply (id N from owner O for target T) MUST be handled by the first matching row of ADR 0052's reply table and by nothing else: (1) O no longer owns the name, or the bus reconnected → discard; (2) N is an id currently stored by O for any target → keep it (a stale reply never closes it); (3) O reported N closed while this call was outstanding → store and close nothing (for an LED-12 call of the current outage this sets closed before the delivery check runs; for an LED write-fault call of the current fault it marks the shown notification gone for OSD-31); (4) the call is marked → `CloseNotification(N)` once to O, then forgotten; (5) otherwise → store N for T. (ADR 0052, ADR 0054) | MUST |
| OSD-20 | Problem notifications — the LED-12 audio-outage warning (ADR 0051 §4), the detected LED write-fault warning (ADR 0054, OSD-31), the rejected-reload notification (ADR 0051 §4) and ADR 0021 point 4's problems (an invalid configuration, an unplugged controller) — MUST be sent by the same OSD sender in `internal/desktop`, over the notification route only, never a native slot. `[osd] enabled = false` MUST never switch them off (OSD-05). The LED-12 warning MUST never be suppressed by any rule: not a screen state, not a missing bar or daemon route; if any rule here were read to conflict with ADR 0051, ADR 0051 MUST win. The LED-12 and LED write-fault warnings MUST each have their own slot outside the per-target queue cap, delivered ahead of queued volume entries. Their text MUST name no app, target or device (e.g. "Audio server not reachable", "Controller LED output is failing"), so they show unchanged while `locked`/`inactive`/`unknown`, and a screen-state change MUST neither withdraw, replace nor re-send them. When no daemon owns or can be activated under `org.freedesktop.Notifications` when one is due, the once-per-outage / once-per-fault `no notification daemon` rule of OSD-18 applies. (ADR 0052, ADR 0054) | MUST |
| OSD-21 | The LED-12 warning MUST be the only notification of this section sent with urgency critical (the `urgency` hint, byte 2) and `expire_timeout = 0` (never expire); volume, mute and launcher feedback MUST keep the default urgency. (ADR 0052) | MUST |
| OSD-22 | The LED-12 warning MUST become due after the first `AudioLost` and 2 s without an `AudioSnapshot`, and MUST be sent then with `replaces_id = 0`, with closed starting false, no error delay and timeout count 0 — the first send of a new outage ignores the gates of an earlier one. Each outage that becomes due MUST get a new outage number, and every LED-12 call MUST remember the number it was sent in; nothing about an earlier outage (a reply, a `NotificationClosed`, an error or a timeout) MUST change the current outage's closed flag, error delay or timeout count. (ADR 0052) | MUST |
| OSD-23 | The LED-12 warning's closed flag MUST become true when the owning unique name reports a copy of the current outage closed and Apptrol did not close that id itself, whatever the reason (1 expired, 2 dismissed, 3 closed by another caller, 4 undefined): either a `NotificationClosed` for a stored id; reply-table row 3 (OSD-19) — a close reported before its call's reply; or a `NotificationClosed` with reason 1, 2 or 4 for an own-close entry of the current outage (OSD-24) — a dismissal that won the race against Apptrol's close. For such an id only reason 3 counts as Apptrol's own close. It MUST be set before the delivery check (OSD-26) runs. Once true, closed MUST stay true for the rest of the outage — an owner replacement, a daemon appearing, a lock or a session-bus reconnect MUST NOT clear it. A close remembered by an outstanding call MUST record whether it was Apptrol's own at the moment it arrived, so row 3 can still tell after the entry is dropped. A `NotificationClosed` for an id Apptrol never learned MUST change nothing. (ADR 0052) | MUST |
| OSD-24 | The ids Apptrol closes itself (reply-table row 4 of OSD-19, the sibling close in this row, and the withdrawal of OSD-25) MUST be remembered as own-close entries with their owner and outage number until their `NotificationClosed` arrives; an owner replacement or a session-bus reconnect MUST forget them, with every stored id; an entry MUST also be dropped when `CloseNotification` for it returns an error (the copy was already gone, so no signal will come) and when row 5 stores that id again for that owner. When closed becomes true, the warning's other copies MUST be closed too: a stored copy gets `CloseNotification` and its id is forgotten at once, and every outstanding call of the outage is marked, so its late reply closes its copy (row 4). (ADR 0052) | MUST |
| OSD-25 | The user closing the LED-12 warning — or the daemon expiring it anyway — MUST end it for the rest of the outage: shown once per outage, gone until the next outage; a daemon restart MUST bring it back only if it was not closed. It MUST stop being due only when an `AudioSnapshot` ends the outage, and MUST then be withdrawn (`CloseNotification` with its stored id, owner-scoped, the id forgotten at once, its outstanding calls marked), closed MUST be reset, and the next outage MUST send a new warning. The rule MUST be the same with or without a status tray icon (ADR 0053), because Apptrol cannot tell whether a tray icon is visible. (ADR 0052) | MUST |
| OSD-26 | One check — the only place that re-sends the LED-12 warning — MUST run after every event that touches it (any reply-table row, a `NotificationClosed` for it, a call error, a call timeout, an owner change, a daemon appearing, the daemon's owner read after a session-bus reconnect, or the error delay ending) and MUST send it with `replaces_id = 0` when all of these hold: it is due; it is not closed; it has no stored id; no call for it is in flight (a call past its timeout no longer counts, though its reply is still handled by OSD-19); no error delay is running (after a call error the daemon showed nothing, so the next send waits 30 s); and fewer than two calls to the current owner have timed out in a row — the count MUST be reset by any reply from that owner to a call of this outage (success or error), by a `NotificationClosed` from it for an id of this outage (stored, or an own-close entry), and by a new owner; when the limit is reached the `notification not sent` line MUST be logged. When closed becomes true, the info record `problem notification closed; not sent again this outage` MUST be logged once per outage. (ADR 0052) | MUST |
| OSD-27 | The OSD sender MUST use a bounded per-target queue: at most one pending volume entry per target (latest wins; the trailing edge delivers the final value) plus discrete results in order up to a small fixed cap; on overflow the newest per target MUST be kept. At most one call MUST be in flight per target. A fast drag that ends in a mute press MUST show the mute last. (ADR 0052) | MUST |
| OSD-28 | The sender MUST never block the service's event loop: calls MUST go out asynchronously with the MPRIS `callTimeout`, and shutdown MUST wait at most ~200 ms for the last update, as the Status-line sender does (SVC-13). (ADR 0052) | MUST |
| OSD-29 | When a KDE native call errors, or the introspected signature lacks the slot, the notification route MUST be tried for that event, with one debug record (`osd call failed`) carrying the fixed `error.type` and `exception.message` values of LOG-12; the two-argument `volumeChanged` MUST be used only when introspected. `org.gnome.Shell.ShowOSD` MUST NOT be called (on GNOME 47/49 Apptrol is not an allowed sender), so non-KDE desktops MUST use notifications. With the OSD disabled in the Plasma shell settings the default route MUST be unaffected, while the opt-in's native calls render nothing (an accepted trade-off). With no daemon owning or activatable under `org.freedesktop.Notifications`, the once-per-outage `no notification daemon` rule of OSD-18 applies, and audio MUST be unaffected (ADR 0017). No call, native or notification, MUST be treated as proof that anything rendered: a successful call proves no more than the desktop's policy allows. (ADR 0052) | MUST |
| OSD-30 | On-screen sends, route changes, call and notification failures, daemon absence and notification-id handling MUST be logged as in ADR 0052's logging table, all with `apptrol.component=desktop` (LOG-10); every new attribute MUST get a constant in `internal/logattr` and a row in [docs/log-attributes.md](log-attributes.md), and D-Bus error names MUST never be logged verbatim — recognised names MUST map to fixed local text and everything else to one fixed `other D-Bus error` value (LOG-12). (ADR 0052) | MUST |
| OSD-31 | The detected LED write-fault warning (`Controller LED output is failing`) MUST become due at the same 2 s moment as the tray line (LED-13) and MUST be sent once (`replaces_id = 0`) with **normal (default) urgency** and the **daemon's default `expire_timeout`**, dismissible, unchanged across `locked`/`inactive`/`unknown` (OSD-17), never suppressed by `[osd] enabled = false` (OSD-05, OSD-20), and withdrawn (`CloseNotification` to owning unique name, outstanding calls marked per OSD-19) when the fault clears or is superseded. Before 2 s, a rejected microphone open (LED-14) MUST only be logged and MUST NOT send early or spend the repeat budget. While the fault is due and a copy is visible (stored id live) or a `Notify` call for this fault is still **outstanding** under OSD-19 (including a call past its timeout until its reply arrives, its owner is replaced or the bus reconnects), a rejected open MUST send nothing. If the fault is due and its notification has not yet been confirmed shown (no daemon yet or error reply, leaving no stored id and no outstanding call), the next rejected open MUST try to show it (`replaces_id = 0`), and attempts that were not shown MUST NOT spend the repeat budget. Once a notification for this fault was confirmed shown (stored by reply-table row 5 or reported closed by row 3) and is gone (closed or expired, or owner replaced / bus reconnected) with no call outstanding while the fault still lasts, the first rejected open MUST show it once more (`replaces_id = 0`) — at most one repeat per fault. Possible limit (unverified, checked in the GNOME trial): detecting "gone" relies on `NotificationClosed`; if GNOME Shell moves an expired banner to its message list without that signal, the repeat will not show (owner decision if confirmed). Undetectable limits (LED-13): OS write acceptance only — LED mode "Internal", a broken LED, or a controller that accepts writes and hangs give no warning. (ADR 0054) | MUST |

## 5. Non-functional requirements

| ID | Requirement | Level | Phase |
|---|---|---|---|
| NFR-01 | Apptrol MUST run on Linux with PipeWire (through `pipewire-pulse`). It SHOULD also work on plain PulseAudio. | MUST | 1 |
| NFR-02 | The service MUST NOT depend on a specific desktop environment. It MUST work on KDE Plasma and GNOME, on Wayland and X11. | MUST | 1 |
| NFR-03 | Apptrol MUST be written in Go and ship as a single binary without runtime dependencies (no C libraries; the controller is read through the kernel's raw MIDI device). | MUST | 1 |
| NFR-04 | CPU usage while idle SHOULD be close to 0 %; memory use SHOULD stay below 30 MB. | SHOULD | 1 |
| NFR-05 | Releases MUST be built by CI and published with binaries for x86_64 and arm64, .deb and .rpm packages (including the systemd user unit), checksums, and a build provenance attestation for every file. The file names MUST be the names `checksums.txt` lists, also for pre-releases. *(Until 0.2.0: no attestations, and pre-release packages named with `~`, which GitHub renames, #74.)* | MUST | 0 |
| NFR-06 | The project MUST be published under the MIT license. | MUST | 0 |
| NFR-07 | Documentation MUST NOT use Korg trademarks in the project name or logo, and MUST state that the project is not affiliated with Korg. | MUST | 0 |
| NFR-08 | Every release archive and package MUST contain the copyright notices and license texts of all libraries compiled into the binary, and of Go's standard library, generated at build time; a library with an unknown or restricted license MUST fail the build. *(Missing in 0.1.0, #33.)* | MUST | 1.5 |
| NFR-09 | The .deb package MUST install a machine-readable DEP-5 copyright file at `/usr/share/doc/apptrol/copyright`, with Apptrol's copyright notice and full MIT license text. CI MUST check it with `lintian` and keep its MIT text equal to `LICENSE` (#146). *(Missing until 0.3.0, #97.)* | MUST | 1.6 |
| NFR-10 | The .deb and .rpm packages MUST have a short summary that is not a sentence (no full stop) and an extended description of what Apptrol does and needs, as software centres show them. CI's lintian run MUST report no informational (`I:`) tags about them (#152). | MUST | 1.6 |
| NFR-11 | OS-specific code MUST stay in adapters, and settings MUST describe user intent rather than OS mechanisms. The portable packages (`internal/mixer`, `internal/config`, `internal/state`, `internal/controller`, `internal/logattr`, `internal/version`) MUST build for Windows with `CGO_ENABLED=0`, checked by `make check` and CI. The config watcher MUST retain Linux's inode check; other systems MUST compare modification time and size (ADR 0013, #93). This does not provide Windows adapters or change paths (#92). | MUST | 1.6 |

### 5.1 Quality assurance

How these are met is described in [ADR 0012](adr/0012-testing-strategy.md) and
[testing.md](testing.md).

| ID | Requirement | Level | Phase |
|---|---|---|---|
| QA-01 | Every push and pull request MUST run CI: format check, `go vet`, `golangci-lint`, tests with the race detector, vulnerability scan, and a build with a smoke test. Since 0.3.0 also the packaging: `goreleaser check`, a snapshot build and `lintian` on the .deb (errors fail) (#146). | MUST | 0 |
| QA-02 | Changes SHOULD only reach `main` when CI passes. Once the repository is public, this MUST be enforced with branch protection. | SHOULD | 0 |
| QA-03 | Tests MUST run against the minimum Go version from `go.mod` and against the latest stable Go release. | MUST | 0 |
| QA-04 | CI MUST fail when total test coverage drops below the configured minimum (currently 75 %). Logic packages (matching, mixer state, config, saved state) SHOULD reach at least 85 %. | MUST | 0 |
| QA-05 | Dependencies MUST be checked with `govulncheck`; a known vulnerability in code Apptrol actually calls MUST fail CI. | MUST | 0 |
| QA-06 | Access to the controller, to the audio server and (from Phase 1.5) to desktop services over D-Bus MUST go through interfaces, so that all behaviour can be tested with fakes, without hardware, PipeWire or a desktop session. | MUST | 1 |
| QA-07 | Every MUST requirement that can be tested without hardware MUST have at least one automated test. Test names SHOULD include the requirement ID. *(Until 0.1.x: Phase 1 requirements.)* | MUST | 1 |
| QA-08 | Configuration parsing and MIDI message decoding MUST have fuzz tests; CI SHOULD run each for a short time on every push. | MUST | 1 |
| QA-09 | Integration tests against a real, headless PipeWire SHOULD run in CI. They run only when `APPTROL_PULSE_TEST=1` is set. | SHOULD | 1 |
| QA-10 | Automated tests (except integration tests) MUST NOT need network access, hardware or a desktop session. | MUST | 0 |
| QA-11 | A bug fix MUST include a test that fails without the fix, named after the requirement it restores. Where no automated test can show the bug (hardware, another program), the fix MUST add a manual test case in [docs/testing/](testing/cases/README.md) instead (QA-14). | MUST | 1 |
| QA-12 | Before each release, the manual hardware checklist in [testing.md](testing.md) MUST be completed on a real controller: all of it for a MINOR release; for a PATCH release, the smoke set and every step that checks a requirement changed since the last release (ADR 0032). | MUST | 1 |
| QA-13 | Integration tests against a private D-Bus session bus (`dbus-run-session`) SHOULD run in CI. They run only when `APPTROL_DBUS_TEST=1` is set. | SHOULD | 1.5 |
| QA-14 | Every new feature or change of behaviour MUST add or update its manual test cases and fixtures in [docs/testing/](testing/cases/README.md), in the format there. A phase MUST NOT be released without test cases for it; each release's run MUST be recorded in `docs/testing/runs/` (ADR 0031). | MUST | 1.5 |
| QA-15 | Coding agents' project permissions ([Claude settings](https://github.com/Dzobash/apptrol/blob/main/.claude/settings.json), [Codex rules](https://github.com/Dzobash/apptrol/blob/main/.codex/rules/apptrol.rules), [Vibe config](https://github.com/Dzobash/apptrol/blob/main/.vibe/config.toml), [OpenCode config](https://github.com/Dzobash/apptrol/blob/main/opencode.jsonc)) MUST allow, ask about and block the same shared commands; each tool's own shell readers MAY differ but MUST keep its native file scope and sandbox. Pushing, changes on GitHub (including `gh cache delete`) and all of `gh api` MUST ask in every file, and typed `docker`, `podman` and `buildah` MUST be blocked. Vibe's Bash MUST ask by default and keep its own deny defaults. OpenCode's shell and its access outside the repository MUST ask by default. T3 tools MAY be preapproved only by exact name, from the groups the owner chose (reads, thread tidying, orchestration, waiting, PR tracking), with no wildcard; deleting, scheduling, secrets, devices, browser actions, T3 settings and mixed tools MUST ask ([AGENTS.md](https://github.com/Dzobash/apptrol/blob/main/AGENTS.md) › Boundaries, QA-16, ADR 0040). | MUST | 1.6 |
| QA-16 | Every container a coding agent runs MUST run with rootless Podman through the repository's container script, with only the checkout mounted (read-only, plus `.tmp/<run>/` writable) and the script's fixed limits, and MUST leave a record in `.audit/` (recipe and one `runs.log` line). All four agent command lists MUST block `docker`, `podman` and `buildah` for agents (ADR 0034). CI's Systemd in containers job MUST attempt a per-distro result/time summary even after failure, using only this attempt's audit records; missing or invalid results MUST NOT appear as passes (#196). `make test-systemd RUNS=<n>` (a plain 1–1000, refused otherwise before any container) MUST run n checks per distro in one call under the shared lock, each with its own container, folder and `runs.log` line, and MUST start no new run after the first failure and exit non-zero naming it (#172). INT/TERM sent to the runner or its process group MUST stop dispatch, drain all started runs through normal cleanup and exactly one audit record each, print their summary and release the lock before returning the signal status; repeated signals MUST NOT interrupt draining (ADR 0034, cancellation note). | MUST | 1.6 |
| QA-17 | The `.deb` and `.rpm` that the release build produces SHOULD be installed with `apt` and `dnf` in rootless containers, through the same script and with the same restrictions as QA-16 (no network, so no dependency resolution). The service started from the installed files MUST show the Status line of SVC-13, and the check MUST fail when `dist/` holds no package built from the checked-out commit or when the installed binary's embedded revision (`apptrol --version`, abbreviated to 7 hex digits by `internal/version/version.go`) is missing, unusable, or does not match the checked-out commit's leading hex digits (ADR 0034, #172, #116, #301). | SHOULD | 1.6 |
| QA-18 | `make test-clean` SHOULD remove the folders and logs that failed container runs keep (`.tmp/run-*`, `.audit/logs/run-*.log`) through the repository's container script, so they do not pile up. It MUST start no container and mount nothing, MUST touch only exact run names directly inside this checkout's `.tmp/` and `.audit/logs/`, MUST NOT follow links (also not one that appears while it waits for the lock), MUST leave a run folder alone that has a mount in it, MUST NOT run while another container run holds the script's lock, and MUST leave `.audit/runs.log` as it is except for appending its own record (`recipe=@clean`) (ADR 0034, #195). | SHOULD | 1.6 |

## 6. Later phases (outline)

These are agreed directions, not yet full requirements. They will be refined and given IDs
before the phase starts. See the [roadmap](roadmap.md).

### Phase 1.5 — Media, launcher and column buttons
Specified in full: sections 4.11–4.14 and the requirements marked *Phase 1.5* (CFG-13 to
CFG-17, LOG-15, LOG-16), with changes to SOLO-07, LED-03, LED-04, LED-06, BTN-01 and LOG-10.
Desktops that do not pass the display to systemd user services (e.g. some Hyprland and
Sway setups) need one line in their config so started apps can open windows;
[docs/install.md](install.md#launched-apps-do-not-open-a-window) explains it.

### Phase 1.6 — Output volume
- Separate configuration tables and output volume: specified in full (CFG-18 to CFG-22,
  section 4.15; ADR 0026, ADR 0027).

### Phase 1.7 — On-screen display and LEDs
- On-screen feedback when a volume or mute changes: a desktop notification by default, KDE's native volume OSD as an opt-in (§4.17, ADR 0052, #31).
- A desktop notification when something needs attention, e.g. an invalid configuration or the controller unplugged (ADR 0021).
- A status tray icon with three levels (OK, Warning, Problem) and no menu (ADR 0053, ADR 0054, §4.16).
- Detected LED write-fault handling (built after #100, #346 and #31): a 2 s-delayed desktop warning (normal urgency, at most one repeat on a rejected microphone open) and Warning tray line, plus an immediate per-press M-on gate for deliberate microphone opens (ADR 0054, LED-13, LED-14, OSD-31, §4.16).
- An LED language beyond on and off: steady, blinking by itself, blinking on request, per screen state; used for problems, solo on a silent app, the media keys' column and a service menu (#100, #101, #103, #108).

### Phase 1.8 — OBS *(#216)*
- Start and stop recording and streaming in OBS from the controller, over OBS's built-in WebSocket server (obs-websocket v5); the Record LED lit while OBS records or streams (#212, ADR 0043). This finishes the recording control that was in the backlog (#62).
- OBS's audio sources on faders; M blinks while a fader is not at OBS's level (#213).
- Before the first connection: outgoing connections only, to hosts in an allow list (#209, ADR 0041), and the OBS password kept in the keyring or a password file (#210, ADR 0042).
- The transport buttons can be configured; media keys stay the default (#211).

### Phase 1.9 — Multiple devices and foot pedals *(#245)*
- Any number of input devices at the same time (e.g. the nanoKONTROL2, the Elgato Stream Deck Pedal and the M-VAVE Chocolate Plus); each connects and disconnects on its own, and the Status line and the logs name the device (#242, ADR 0047).
- Unplugging one device ends only the held states that device started; a pedal still held down when its device comes back is not a new press (#242).
- The Stream Deck Pedal is read through hidraw in pure Go, found by its USB ID, never by a fixed `hidrawN`; its serial number is never logged; `apptrol test` shows its presses (#243).
- The pedals are named by position, `pedal_left`, `pedal_middle` and `pedal_right`, and take the actions of the configurable transport buttons (#211); a pedal does nothing until it is configured (#243).
- The Chocolate Plus gets a controller profile for its four switches once the device is checked; Bluetooth MIDI is not part of it (#244).
- This takes the "two at once" part of support for other MIDI controllers (#64); other controllers, e.g. the M-VAVE SMC-Mixer, stay in the backlog.

### Phase 2 — Layouts
- Several layouts (e.g. *Work*, *Gaming*), each with its own assignments.
- Every layout keeps its own positions, user mutes and solo state, and restores them when it becomes active. Switching layouts does not change the state of apps that are not part of the new layout.
- Per layout, what happens on switch: set controls to a **fixed value** (a layout-wide default with optional per-control overrides), restore **this layout's last values**, or **carry over** the physical positions from the previous layout.
- **Pick-up** (as on the GoXLR): after a switch, a control does nothing until its physical position crosses the target's current level. The M LED of a waiting column blinks.
- Track ◀ / ▶ step through layouts. One layout can be the pinned layout, named in the config (e.g. `pinned = "Stream"`): Cycle tapped alone switches to it and lights the Cycle LED, and pressing Cycle again returns to the previous unpinned layout. *(Cycle + S / M / R to jump to a layout was dropped on 2026-10-31, #216.)*
- Optional automatic switching (e.g. when a game starts).

### Phase 3 — Setup and tray *(ADR 0021; no desktop GUI)*
- `apptrol setup`: a terminal interface in the same binary that shows the layout as the controller's columns and lets you assign apps (picked from what is playing now) and set the buttons.
- Every change is checked like `apptrol check` and saved to `config.toml`, keeping its comments and layout; the file stays the only place settings live (Q-6), and the service reloads it.
- A menu for the tray icon (the icon itself ships in Phase 1.7, ADR 0053): it opens the configuration file, the log, or `apptrol setup` in a terminal.
- The tray menu appears wherever the tray icon does (§4.16, ADR 0053): desktops with only an XEmbed tray (e.g. i3bar) and GNOME without the AppIndicator extension show neither, and nothing depends on them.

### Later (unscheduled)
- A man page and shell completions (bash, zsh, fish) in the packages, written without a command-line framework (ADR 0021).

### Backlog (unscheduled)
- Recording control beyond starting an app: planned in Phase 1.8 (OBS, #216), see above.
- A Home Assistant adapter (#214).
- Mute and deafen in Discord through its RPC, once Discord approves it (#215).
- Read the controller's LED mode over SysEx (read-only) and log a **warning** only when it is "Internal", replacing the HW-03 hint.
- Support for other MIDI controllers, e.g. the M-VAVE SMC-Mixer (#64); multiple devices at once come earlier, in Phase 1.9.

## 7. Open questions

| # | Question | Phase |
|---|---|---|
| Q-1 | When switching from a layout where an app is user-muted to a layout that does not contain that app, should the app stay muted or become audible until you switch back? | 2 |
| Q-2 | Should R also cycle an input column between input devices? **No longer applies (2026-10-04):** moving apps or inputs between devices with R is dropped; R plays or pauses its column's app or starts an app (ADR 0019, ADR 0020), so it has no press left for it ([#61](https://github.com/Dzobash/apptrol/issues/61)). | – |
| Q-3 | Should an output move made with R persist after the app restarts, and is it per layout or global? **No longer applies (2026-10-04):** see Q-2. | – |
| Q-4 | How does the GUI talk to the service (D-Bus or a local socket)? **Decided 2026-10-02: D-Bus** (session bus), recorded in ADR 0017. **No longer applies** since ADR 0021: there is no GUI program. | 3 |
| Q-5 | Should the journald output use the native journal protocol (structured fields) instead of stdout with severity prefixes? Phase 1 uses severity prefixes. | Backlog |
| Q-6 | Where do settings live when they can be changed outside the file? **Decided 2026-10-02: in `config.toml` only** (ADR 0021): `apptrol setup` edits the file, keeping its comments; nothing overrides it. Open: how to write the file without losing comments. | 3 |
