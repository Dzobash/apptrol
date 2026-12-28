# Apptrol — Architecture

How the service is put together. Decisions and their reasons are in
[ADR 0015](adr/0015-service-architecture.md); requirements in [requirements.md](requirements.md).

## Overview

```
 nanoKONTROL2 ──► controller ──┐                          ┌──► audio ──────► PipeWire
  (raw MIDI)      (decode MIDI,│                          │    (volume, mute, output channel balance)
                   drive LEDs) │       events   ┌───────┐ ├──► controller ─► LEDs
 config.toml ───► config ──────┼───────────────►│ mixer │─┤
                  (load,       │                │ (pure │ ├──► desktop ────► media players
                   validate,   │◄───────────────│ logic)│ │    (play, pause, next …)
                   watch)      │     actions    └───────┘ ├──► launcher ───► systemd
 PipeWire ──────► audio ───────┤                          │    (start an app in its own unit)
  (streams, inputs and         │                          └──► state ──────► state.json
   outputs appear / go,        │
   either default changes)     │
 session bus ───► desktop ─────┤
  (media players appear / go,  │
   playing or paused)          │
 system bus ────► session ─────┘
  (the computer woke up,
   the screen locked / unlocked)
```

- **`mixer`** holds all behaviour: assignments, mute, solo, the held microphone buttons,
  which input or output device each control sets (a matched one, or the system's default
  of that kind, which it follows), who owns a device two controls choose, and that nothing
  else touches it,
  which media player belongs to which control (an app by its `match`, a fixed output by
  its `player` list, ADR 0045), what R, the media keys and the launcher
  buttons do (and what they may do in each screen state), and every LED. It receives events and returns actions. It does no I/O and
  has no clock, so it is tested completely with plain unit tests.
  A read-only solo accessor supplies the column, configured app name and current
  playing state for the service's Status line (SVC-13).
  Output actions carry a scalar level; channel balance lives in the audio adapter
  (OUT-14, ADR 0039).
- **Adapters** (`controller`, `audio`, `desktop`, `session`, `launcher`, `systemd`,
  `config`, `state`, `logging`) talk to the outside world. The service uses them through
  small interfaces (`service.Controller`, `service.Audio`, `service.Desktop`,
  `service.Power`, `service.Launcher`, `service.Status`); tests use
  in-memory fakes (QA-06).
- **`service`** runs one event loop that owns all state: it takes events from the adapters,
  passes them to the mixer, and carries out the returned actions. One goroutine owns the
  state, so there are no data races by design. Actions that can take long (a media
  player's answer, systemd starting an app) are handed to their adapter without waiting,
  so the controller never stalls.

## Packages

| Package | Responsibility |
|---|---|
| `cmd/apptrol` | Command line: `run`, `list` (whole or one section, LAUNCH-16), `check`, `test`, `version`; wires everything together |
| `internal/service` | Event loop; the `Controller`, `Audio`, `Desktop`, `Power`, `Launcher`, `Status` and `Display` interfaces; turns mixer actions into adapter calls, and outcomes into on-screen text (`display.go`); owns the LED driver and the mixer's wait timers; keeps the Status line up to date; config reload and its warnings, each logged by its text or with its own message and attributes; shutdown |
| `internal/mixer` | Core logic (pure): matching streams, inputs, output devices and media players to controls, following default inputs and outputs, device ownership, device volume, positions, `max_volume`, user mutes, solo, held microphone buttons and talk-over, R, media keys, launcher presses, what is blocked in each screen state, LED computation |
| `internal/leds` | LED shapes and frames, short answers such as the Record flash, and scheduling animation and retries in the service loop (LED-10, ADR 0051) |
| `internal/controller` | MIDI decoding; the nanoKONTROL2 CC/LED map, including which buttons have LEDs |
| `internal/controller/rawmidi` | Linux raw MIDI backend: discovery by sound card id, plug/unplug, read/write; lets go of the controller and takes it back (ADR 0029) |
| `internal/audio/pulse` | PulseAudio-protocol backend for PipeWire (`pipewire-pulse`): playback streams, capture devices and output devices, their volume and mute; default inputs and outputs and their changes; output channel positions and ratios; input/output ownership guards; reconnects; `apptrol list` data |
| `internal/desktop` | D-Bus session bus (`godbus`, ADR 0017): finds MPRIS media players and follows them, sends them commands; exports the status tray icon (ADR 0053); also the sender for the on-screen display (ADR 0052); reconnects; never starts a service, except that a Notify may make the bus start a notification service (DESK-03, OSD-18) |
| `internal/session` | logind on the D-Bus system bus (`godbus`, ADR 0023, ADR 0024): reports each wake-up, repeated while the controller starts, whether the user's graphical session is unlocked, locked, behind another session or unknown, and whose session is in front at the seat (ADR 0029); reconnects |
| `internal/launcher` | Installed apps from their desktop files (XDG folders, `Exec` parsing) for `apptrol list apps`; starts launcher apps through systemd (`go-systemd`, ADR 0019) |
| `internal/systemd` | The unit's Status line: sends `STATUS=` to systemd through go-systemd's `daemon` package (pure Go, no `sdjournal`, ADR 0017); sends nothing without `NOTIFY_SOCKET` (SVC-13, ADR 0007) |
| `internal/config` | TOML loading: `[apps]`, `[inputs]` and `[outputs]` into one map of targets, input/output selector validation and monitor warnings (CFG-20, CFG-21), the old `type` form with a warning (ADR 0026); validation (including button rules, blocked commands and overlap warnings), its problems as `config.Problem`; warnings as `config.Warning`; file watching |
| `internal/state` | Saved state: JSON, atomic, batched writes |
| `internal/logging` | Log outputs (journald, rotating file) and formats; keeps every record on one line; a failed rotation or a removed log file does not end file logging; a file a reload replaces is closed after the records still being written to it, without the reload waiting for them (LOG-07, LOG-08) |
| `internal/logattr` | Names of log attributes and error types, following the OpenTelemetry conventions (ADR 0016); explained for users in [`log-attributes.md`](log-attributes.md) |
| `internal/version` | Build information |
| `examples` | The example configuration, built into the binary for the first start (CFG-09) |

Dependencies point inwards: adapters and `service` import `mixer`'s types; `mixer` imports
nothing from the adapters.

The portable packages are `mixer`, `config`, `state`, `controller` (without its
`rawmidi` backend), `logattr` and `version`. `make check` and CI's existing Build job
cross-compile them for Windows without cgo (NFR-11, ADR 0013). OS-specific code stays
inside adapters; settings express user intent, such as `at_login_screen`, while the
session adapter obtains the state from logind on Linux. The service still imports
Linux adapters, and logging detects journald through Linux file metadata; neither
is part of this guard. Windows adapters and path changes remain in #92.

## Event flow

1. An adapter produces an event: *slider 3 moved to 90*, *M pressed on column 2*,
   *S released on column 8*, *stream 57 (Spotify) appeared*, *output "USB Headset"
   appeared*, *the default output is now "USB Headset"*, *the default input changed*,
   *media player Spotify now playing*, *config reloaded*, *controller connected*, *controller disconnected*,
   *the computer woke up*, *the screen is locked*.
   Releases and disconnects only matter for buttons that act while held (INPUT-*,
   ADR 0020).
2. The service passes it to `mixer.Handle(event)`.
3. The mixer updates its model and returns actions: *set stream 57 to 71 %*, *mute
   input "GoXLR"*, *release the previous microphone*, *set output "USB Headset" to 50 %*, *mute an output*, *LED M2 on*, *pause the Spotify
   player*, *start OBS*, *state changed*.
4. The service executes them. Failures are logged; they never stop the loop. Player
   commands and app starts are only handed over: their adapters log the outcome later.
   An output's scalar volume becomes a per-channel vector in the audio adapter,
   using the device's latest usable balance (OUT-14, ADR 0039).

One loop runs inside the audio adapter without the mixer: for 3 seconds after a
stream, input or output appears, the new-device guard sets the volume and mute Apptrol
chose again when the server restores others, and reports no event for it (PRIO-03,
OUT-05, [Audio access](#audio-access)). When a reload or a change to a playback
stream's matching properties ends its assignment, the mixer sends `ReleaseStream`
(CTRL-06). After a rename the guard can still defend the previous assignment
until the adapter receives that answer. A new control's writes are defended
for the rest of the original window. If the stream was already quiet enough
when talk-over started and the new control writes no volume, a late server
restore during those first 3 seconds stays in effect (#375).

Bursts of slider events are coalesced before step 2 (CTRL-07): the loop reads every event
already waiting, and of several positions of one control only the last is handled.

The configuration file is checked once a second; after a change the loop reloads it
(CFG-06). File metadata is compared before contents are read:

```
Linux:         inode + size + modification time + mode + ctime ──► changed? ──► settle, read
Other systems:        size + modification time + mode ───────────► changed? ──► settle, read
```

Linux retains the inode check, including replacements with equal size and time.
Other systems use only size, modification time and mode and can miss a replacement
preserving all three (NFR-11, ADR 0013). The mode bits catch a chmod, or an ACL change
that alters the mode bits: size, modification time and inode all stay the
same, so without them the transition would never be detected or logged (CFG-06,
ADR 0013, #344). Linux also compares the file's status-change time (ctime), which the
kernel sets on every chmod, chown and hard link and on every ACL change: an ACL change
that leaves the mode bits as they are still makes the watcher read the file again, and a
file that became unreadable that way is logged once (#344). A stamp change that leaves
the contents the same costs that one read and is not reported. After a file it
could not read, the watcher reads it again every second until it can: a fix that
changes no stamp field at all, such as a directory's search bit, is caught this way
(#120). A file that stays unreadable is reported again whenever its metadata changes.
Its first check after start also settles and
reads the file even when the metadata did not change, because a save made between the
startup read and the watcher's start sits under the metadata it just recorded. When the
metadata changes while the file is read, that read is dropped, and the file is read again
after it settles, even if the metadata is back. A write that keeps size and modification
time, within one coarse timestamp step, is not seen this way (#294). On SIGTERM or Ctrl+C the loop saves the state (including the solo, which the next
start restores), ends solo and turns the LEDs off before the adapters are stopped (SVC-05,
STATE-04, SVC-07, LED-08).

**An invalid input never causes a write** ([ADR 0025](adr/0025-state-kept-while-config-invalid.md)).
An invalid file on reload is rejected and the running settings stay. The shared config
validator identifies app, input and output settings misplaced under a layout and names
the table they belong in (`[apps.<id>]`, `[inputs.<id>]`, `[outputs.<id>]`); reload errors
and `apptrol check` use the same diagnostic (CFG-08, CFG-11). Without a valid configuration at start, the mixer is created with `mixer.NewWithoutConfig`: it controls
nothing and keeps the saved state unchanged, so its snapshot equals what is on disk and
the saver writes nothing (apart from positions of controls moved meanwhile). The first
valid configuration applies the kept state like a normal start (STATE-08).

## Configuration

`internal/config` turns the file into one `Config`. Apps, inputs and outputs have their
own tables (CFG-18, [ADR 0026](adr/0026-separate-tables-for-apps-inputs-outputs.md)), but are read
into **one map of targets**, `Config.Apps`, each with its `Type`: layouts and `[media]
player` name a target by its id alone, so an id may be in only one table, and the mixer
can keep looking up targets by id. A fixed output becomes a `mixer.Output` target in
`Config.Setup()`; the mixer chooses its device and sets its volume (see
[Output volume](#output-volume)). No adapter interface is new: output volume goes
through `service.Audio` like every other volume.

```
[apps.spotify]              ─┐
[inputs.mic]                ─┤
[outputs.main]              ─┼─► Config.Apps[id]  TypeApp / TypeInput / TypeOutput
[apps.old] type = "input"    ─┘                    TypeInput + warning
```

The config API for input/output selectors (CFG-20, ADR 0038) is the existing `config.App`:

- `Type == config.TypeOutput` (`"output"`) identifies entries of `[outputs]`.
  `Type == config.TypeInput` (`"input"`) identifies inputs, including the old form.
- `Device == config.DeviceDefault` (`"default"`) selects the server's default of that kind;
  `Match` is empty in that case. Otherwise `Device` is empty and `Match` is nonempty.
- `Name` defaults to the id; `MaxVolume` defaults to 100 and accepts 1–150.
- `Player` holds the fragments of a fixed output's `player` list (MEDIA-12,
  [ADR 0045](adr/0045-a-player-list-on-outputs.md)); it is empty on apps, inputs and
  default-following outputs, which are rejected when they set it. `App.HasPlayers()`
  says whether a target can have media players: every app, and an output with `Player`.
  R's `play_pause` (CFG-14) and `[media] player` (CFG-15) need it.
- `Config.Apps[id]`, sorted `Config.AppIDs()`, `Config.Layout()` and
  `Layout.Assignment(control)` work for every target. There is no separate outputs map.

The parser checks key presence, so an empty `match` alongside `device` is still an
error. `type` and `talk_over_volume` cannot make an output behave like an input or app;
media-player pinning and R's `play_pause` are allowed only on an output with `player`,
whose players they then act on, never on its device. `apptrol check` displays either the
match list or `device = "default"`, and then the `player` list if there is one. The first-control-wins overlap warning covers apps, inputs
and fixed outputs. Runtime output matching also catches overlaps between different
fragments that resolve to the same device ([ADR 0035](adr/0035-first-control-owns-matched-output.md)).

`Config.Setup()` passes every output as `mixer.Output`, never as an app, so its match
list is compared with output devices only, never with playback streams (OUT-01). An
output with `device = "default"` becomes a `mixer.Output` with `FollowsDefault` set and
no match list: the mixer gives it the server's default output (OUT-03,
[ADR 0038](adr/0038-default-output-follows-the-server.md)). The parsed config stays
intact.

```
[outputs.speakers] match = [...]   ──► mixer.Output                  (the device that matches)
          + player = [...]         ──►   … with Player               (its media players, for R)
[outputs.main] device = "default"  ──► mixer.Output, FollowsDefault  (the server's default output)
[inputs.mic] device = "default"    ──► mixer.Input, FollowsDefault   (the server's default input)
```

Inputs use the same selector validation, including the old `type = "input"` form;
apps still require `match`. Both `apptrol check` and `apptrol list` use this setup,
and the latter passes both server defaults into the mixer's snapshot.

The old form (`[apps.<id>]` with `type`) is read until 1.0 (CFG-19). Each such entry adds
a `config.Warning`: a warning has a text for people, printed by `apptrol check`, and
optionally a fixed log message with attributes, so it can be searched for in the log
(ADR 0016). Warnings without one, such as an unused app, are logged by the service as
`configuration warning` with the text in `apptrol.warning`:

```
apptrol check   warning: apps.mic: type = "input" is the old form; move it to [inputs.mic]
log             WARN config uses an old form; move the entry to its own table … apptrol.app.id=mic apptrol.config.table=inputs
```

Monitor fragments on inputs (including the old form) and outputs add a warning with
ADR 0026's fixed message and `apptrol.app.id` / `apptrol.app.match`. The service logs it
at every startup and reload with `apptrol.component=config`; `apptrol check` prints its
text. Matching is case-insensitive, so the suffix check is too; whitespace is trimmed
as for any fragment. The configuration remains valid (CFG-21).

An invalid configuration is a `config.ValidationError`, a list of `config.Problem`s. A
problem works the same way: a text for people, and optionally attributes. The service
logs one record per problem under the fixed invalid-configuration message, with the text
in `exception.message` and the attributes added. Only an id defined in two tables has
attributes so far (CFG-18, ADR 0026 point 7):

```
apptrol check   - inputs.mic: the same id is defined in two tables ([apps] and [inputs])
log             ERROR the changed configuration is invalid; keeping the current settings … apptrol.app.id=mic error.type=config_invalid exception.message="inputs.mic: the same id …"
```

`[osd]` (OSD-05, [ADR 0052](adr/0052-on-screen-display.md)) and a launcher button's
optional `name` (OSD-06) belong to the [on-screen display](#on-screen-display). The
service hands over `enabled` at the start and on a valid reload; a rejected reload
changes nothing.

## Default input and microphone ownership

`deviceFor` holds the chosen inputs; `defaultInput` comes from
`AudioSnapshot.DefaultInput` and `DefaultInputChanged` (INPUT-09, ADR 0038).
`chooseDevices` gives each microphone to the first assigned control (sliders, then
knobs). `blockedInputs` keeps later controls inactive, including their M and S
buttons, talk-over and M LED; positions remain saved. Fixed inputs apply known
positions on acquiring a device, while default inputs set volume only on a move.
Mute follows the owning control in either case.

```text
DefaultInputChanged B ─► chooseDevices ─► end held M/S for changed bindings
                                     ├─► B gets effective mute (hold-to-talk: muted)
                                     ├─► A unmuted and ReleaseDevice
                                     └─► applyChange: app talk-over and LEDs updated
```

The owner chose to end held states on a microphone switch. A fresh M press is needed
to make a new default live in `hold_to_talk`, including when a snapshot changes it.
The mixer retains previous bindings through a snapshot so the previous microphone
is released too. `KeepDevice` and `ReleaseDevice` echo `Device.Generation` to the
adapter; the service forwards them through the unchanged `Audio.Apply` interface.
A release emitted while choosing is not repeated by the identity answer, as for
outputs. A yielding input's move saves its position and logs why it changes no volume.
`ForgetDeviceVolume` narrows the guard's defense when a default control takes over
from a fixed control or another default control. All device names and ownership
decisions remain in the pure mixer; timing and I/O stay in the adapter.

## Output volume

An output target names one output device by `match`, or follows the server's default
output ([ADR 0027](adr/0027-output-volume.md), [ADR 0038](adr/0038-default-output-follows-the-server.md)).
The mixer keeps the output devices the audio adapter reports (`AudioSnapshot.Outputs`,
`OutputAdded`, `OutputRemoved`), the name of the default output
(`AudioSnapshot.DefaultOutput`, `DefaultOutputChanged`, kept in `defaultOutput`) and,
for each output target on a control, the device it has chosen (`outputFor`):

- **Choosing** (`chooseOutputs`, OUT-02): the current device while it still matches,
  otherwise the first match by name, case-insensitive on name or description. It shares
  `pickDevice` with inputs (CFG-05); nothing else of the input code is shared, so solo,
  talk-over and held buttons, which only look at apps and inputs, can never reach an
  output. A target with `FollowsDefault` takes `defaultOutput` instead, while that
  device is there (OUT-03). Choosing runs after a snapshot, a device that appears,
  changes or goes, a change of the default output, and a reload.
- **Volume** (`SetOutputVolume`, its own action, not `SetDeviceVolume`): when the
  control moves, and when a device is newly chosen while the control's position is
  known (OUT-05). An unknown position leaves the device alone (PRIO-04); an output
  moved to another control or given another `max_volume` gets its volume again on a
  reload, as fixed inputs do. Outside changes are not reverted (PRIO-02): the adapter does not
  even report an output's volume. The default output is the exception: only a move
  sets its volume, never choosing or a reload, since the known position may belong to
  the previous default (ADR 0027 point 3, ADR 0038).
- **Following the default** (`defaultOutputChanged`, OUT-03): a new default name is
  logged (`default output changed`, with `apptrol.device.previous_name`) and choosing
  runs again. The default target moves to the new device and applies its mute there
  (`output matched` with `apptrol.device.selected_by=default`, then `default output keeps
  its volume until the control is moved`); the previous device is released as below
  unless another control holds it. The same name again changes nothing; a name with no
  device yet leaves the control without one until `OutputAdded` brings it.

  ```
  DefaultOutputChanged "headphones"
    ├─► slider6 (default) ─► headphones: SetOutputMute(slider6's mute); volume left alone
    └─► speakers: no control left ─► SetOutputMute(false), ReleaseOutput ─► nothing more is written there
  ```

  When the default control takes a device that another owner held at the last choice
  (`defaultHeld` remembers which control held each device for the default), that
  owner may have set a volume the adapter's new-output guard still defends: a fixed
  target, the same target before a reload turned its match into `device = "default"`,
  or another default control a reload took away.
  The default control sets none, so the mixer also sends `ForgetOutputVolume`: the
  guard stops defending the volume and keeps defending the mute (ADR 0038 point 6).
  It needs no generation, as it never resumes defense; the next move's
  `SetOutputVolume` is defended again.

  ```
  OutputAdded "headphones" ─► knob7 (match) ─► SetOutputVolume 80 % ─► guard defends 80 %
  DefaultOutputChanged "headphones" ─► slider6 owns ─► SetOutputMute, ForgetOutputVolume
  server restores 30 % ─► guard: no volume to defend ─► 30 % stays
  ```
- **Releasing** (`ReleaseOutput`, CTRL-06): a device that no output target holds any
  more after choosing (a reload took its control away or changed its match) is released;
  one another control still holds is kept, one that is gone has nothing to release. The
  adapter's new-output guard then stops defending Apptrol's volume on it, so a volume
  changed elsewhere within the guard's 3 seconds stays. Output volume writes and the
  guard take turns (`wire`, as mute writes do), so the guard never writes a position
  the slider has already left.

  ```
  reload: slider7 no longer on "main" ──► nobody holds Speakers ──► ReleaseOutput Speakers
                                                                     └─► the guard lets it go
  ```

  The mixer logs each release once at info (`output released; no control holds the
  device`), so the log says why an outside volume now stays.
- **Keeping** (`KeepOutput`, OUT-05, CTRL-06): a read that sees an output new, or with a new name
  or description, is not defended by the adapter at once, because a match on the
  description may have ended. The mixer decides: a device a control still holds
  is kept, even when it also gets `SetOutputVolume`, and the adapter checks the latest
  read against its guard without waiting for another change; one no control holds is
  released instead, and its volume stays.

  ```
  read: "Speakers Pro", 100 % ──► defense paused ──► OutputAdded ──► mixer
     still matches ──► KeepOutput    ──► guard: 100 % ≠ 30 % ──► 30 % again
     no longer     ──► ReleaseOutput ──► guard lets it go     ──► 100 % stays
  ```

  At debug, the adapter logs each read of an output (`output device read`, with
  `apptrol.audio.guard.state`) and the server's answer to each volume it sets.
  The server answers once it has passed a write on, not once the device has it, and
  PipeWire 1.0 can lose a write to a brand-new device without reporting anything. So
  within the guard's window, each accepted write schedules a read of the output
  200 ms later; `session` takes it from the `recheck` queue in turn with the change
  notifications (under `wire`) and defends it like a reported volume change (#166).

  ```
  write 30 % ─► success ─► (lost) ─► 200 ms: read 100 % ─► 30 % again ─► 200 ms: read 30 %
  ```

  Every reported output identity, including snapshots, carries an adapter-generated
  `Device.Generation`. The pure mixer only echoes it in `KeepOutput` or `ReleaseOutput`.
  The adapter accepts only the newest generation's answer; until then, subsequent
  volume-only notifications update the last read but cannot trigger a guard write
  (`ownership_pending` at debug). Such notifications do not report a new identity or
  advance its generation. A volume action does not acknowledge ownership, but a write
  the server accepted becomes the guard's last read, so the `KeepOutput` after the
  first volume of a new output does not set it twice. An ignored older answer is
  logged at debug with both generations. Generations
  are never reused on removal, resync or reconnect. All guard checks, ownership answers
  and output writes retain the `wire` then `mu` lock order; the adapter never waits
  for the mixer's answer.

  ```text
  rename (generation 2) -> OutputAdded(2) -> mixer answer buffered
  restored volume      -> ownership_pending -> no guard write
  KeepOutput(1)        -> stale answer ignored (logged: 1 vs 2)
  ReleaseOutput(2)     -> guard forgets its volume
  ```
- **Mute** (`SetOutputMute`, OUT-06): M toggles the owning slider's saved mute.
  `outputMuteSent` avoids redundant writes. `OutputMuteChanged` carries an outside
  change from the adapter; only the owner takes it over, including knobs. The service
  forwards output mute actions through `Audio.Apply`, as it does volume actions.
  Snapshot and re-plug apply the control's saved mute. Releasing the device unmutes it.
  The mixer needs nothing more for a late restore by the server: the adapter's
  new-output guard defends the mute as it does the volume, so such a restore never
  arrives as `OutputMuteChanged` (OUT-05, #177; see [Audio access](#audio-access)).
- **No solo** (OUT-07, ADR 0036): S on an output column does nothing and says so at
  debug; `toggleSolo` is never reached for it. App solo and talk-over never touch
  outputs (OUT-11): `effectiveMute` has no solo or talk-over rule for `Output`, so an
  output is muted only by its own saved mute. Next to app solo, a solo on outputs made
  everything too complicated: the two together could silence every app at once.
- **R and media players** (OUT-09, MEDIA-12, [ADR 0045](adr/0045-a-player-list-on-outputs.md)):
  an output with a `player` list gets players like an app. `setSetup` fills one map,
  `playerFragments`: an app's match fragments, an output's player fragments, nothing for
  inputs. `matchPlayer` (first control wins, CFG-12, over apps and outputs alike), the
  `[media] player` pin (`playerMatches`) and `rMode` read only that map, so an output's
  `match` is never compared with players. `rMode` defaults to `play_pause` when the
  slider's target `hasPlayers`; `playPause` and `rLit` then work on the output's id
  unchanged. R does not look at `blockedOutputs`: it never touches the device, so a
  control whose device an earlier control owns still plays and pauses its players.
- **LEDs** (OUT-10): `ledStates` lights M on an output column while the slider's saved
  mute is on, from M or taken over from outside, as LED-02 does for apps; S stays off,
  and R follows `rLit` (MEDIA-09), off unless the output has `player`. A control whose
  device an earlier control owns (`blockedOutputs`) shows no mute, since it does not
  decide it (ADR 0035). `outputAdded` and `outputRemoved` sync the
  LEDs, because ownership, and with it M's LED, can move when a device comes or goes.

  ```text
            app column     output column    output column, earlier control owns device
  S         lit on solo    off              off
  M         saved mute     saved mute       off (its saved mute is kept for later)
  R         player state   off; with player: player state (both output columns)
  ```
- **Conflicting matches** (OUT-04, ADR 0035): each target first chooses a device using
  OUT-02. In control order (sliders then knobs), only the first target can claim that
  device. Later targets have no `outputFor` entry; `blockedOutputs` remembers their
  conflicts, ignores M, and limits warnings to conflict starts and reloads. The saved
  position still follows movement, ready for a later ownership transfer. Labels play
  no part in this decision. M's LED follows the same ownership (OUT-10). The same rule
  covers the default output on a device a fixed output holds (ADR 0038); that overlap
  is allowed, so it is logged at info (`default output is the same device as another
  output; the earlier control owns it`), not as a conflict. When the default moves
  away, the control that yielded gets the device back with its own position and mute.

  ```text
  M7 -> saved mute -> SetOutputMute -> audio adapter -> sink mute
  outside mute -> OutputMuteChanged -> owning control's saved mute
  ```

```
OutputAdded "USB Headset" ──► chooseOutputs ──► knob7 "phones" holds it (output matched)
                                             └─► knob7 position known? ──► SetOutputVolume 40 %
ControlMoved knob7 = 51   ──► SetOutputVolume { "alsa_output.usb-…", 0.40 } ──► audio ──► PipeWire
```

`apptrol list` asks the mixer for each output target's device (`OutputDevice`) and
shows the control in the output devices' CONTROL column (OUT-12). It passes the
server's default output into the snapshot, so a `device = "default"` control shows on
the `*` device, and of two controls on one device only the owner is shown. Each
section of the listing can also be asked for alone — `apptrol list outputs`,
`list inputs` and `list playing` — printed by the same section code as the whole
listing, so the two cannot drift apart (LAUNCH-16).

### Preserving output balance

[ADR 0039](adr/0039-output-volume-keeps-channel-balance.md), OUT-14 to OUT-16,
is implemented in the audio adapter for 0.3.0 (#156):

```text
controller → pure mixer → SetOutputVolume 50% → audio adapter → channels 50/37.5
                                                   ↑
server → snapshot / notification → channels 80/60 → balance 1/0.75
                                                   ↓
                              guard → requested level × latest ratios → read-back
```

The mixer's ownership, scalar volume actions, default-following rules and the
service's `Audio` interface stay unchanged. The adapter keeps per-device channel
positions, last read values and usable ratios, distinct from the guard's requested
level. Subscription reads update balance even during active volume defense; own
rounded echoes retain the ratios to avoid drift. A read consistent with the
retained ratios within one protocol unit also retains them, covering earlier
echoes and server rounding without claiming attribution. At near-zero levels
that tolerance can hide a larger proportional outside adjustment (ADR 0039).
Every output write scales the
retained ratios so the maximum follows the scalar action. Apps and inputs retain
their existing conversion.

Zero retains usable ratios for the live device; without them it falls back to
equal channels. Reconnect, full resync after event overflow, removal and changed channel positions invalidate old
balance. Nothing is added to the saved state. A default change uses the new
device's balance and still writes no volume until a move. `apptrol list` reports
an output's maximum channel percentage instead of its average.

Guard notifications, delayed reads and `KeepOutput`'s check of the latest held
read accept usable server balance, then compare
the maximum channel level with the requested level. A correction scales the latest
ratios, including a late restore's balance; balance-only changes stay. Generation answers,
pending ownership, `ReleaseOutput`, `ForgetOutputVolume`, mute defense and the
`wire` then `mu` lock order retain their existing roles. Tests exercise the
conversion and these lifecycle boundaries, including lost writes and a move while
a correction is in progress; [TC-OUT-010](testing/cases/out.md#tc-out-010--output-volume-keeps-channel-balance)
records the controller checks for the owner's rc1 run. Real-server tests inspect
stereo and six-channel vectors on active silent outputs.

## Controller access

Raw MIDI (`/dev/snd/midiC<card>D<device>`), in pure Go:

- **Discovery:** the card whose `/proc/asound/card<N>/id` matches `[controller] port`
  (default `nanoKONTROL2`) — never a fixed card number, which can change.
- **Hot-plug:** while the controller is away, look for it once a second (a few file reads;
  no measurable CPU). Unplugging ends the pending read with an error.
- **Input:** read and decode MIDI Control Change messages (running status included).
- **Output:** Control Change messages to set LEDs (LED mode *External*), on the MIDI
  channel the controller sends on. Track ◀ ▶ and the three Marker buttons have no LED.
  LED messages are sent at least 2 ms apart: the controller drops some of a burst.
  Each write is bounded by a 100 ms write deadline, so a controller that stops
  accepting writes fails fast instead of blocking the event loop or the shutdown; the
  failure is logged once per outage, not once per LED (SVC-05, LED-08, HW-02, #258).
- **After a connect** the controller is still starting up for a moment and ignores LED
  messages. The full LED state is therefore sent at once, and again after 0.5 s and 2 s
  (LED-07).
- **Exclusive:** raw MIDI allows one reader. While Apptrol runs, other programs cannot use
  the controller, and if another program holds it, Apptrol logs a clear error and retries.

Checked on the reference system (Kubuntu, PipeWire 1.6): the controller appears as card 1,
`hw:1,0,0`, and is not held by PipeWire.

## Audio access

The PulseAudio protocol, served by `pipewire-pulse` (ADR 0003), through a pure-Go client:

- Playback streams ("sink inputs"), capture devices ("sources") and output devices
  ("sinks") are listed on connect and tracked through subscription events. Each kind
  arrives in the mixer as part of the snapshot after a (re)connect, then as single
  changes:

  ```
  start or a connected attempt ends ──► AudioLost
  connect or a full re-read ───────────► AudioSnapshot { Streams, StreamVolumes, Devices, Outputs,
                                                      DefaultOutput, DefaultInput, Resync }
  later   ──► StreamAdded / StreamRemoved    a playback stream
              StreamVolumeChanged            an outside stream volume change
              DeviceAdded / DeviceRemoved    an input
              OutputAdded / OutputRemoved    an output (also when its description changes)
              OutputMuteChanged              an outside output mute (own echoes filtered)
              DefaultInputChanged            the server's default microphone changed
  ```
- The first `AudioLost` opens an outage, even when subscription or the initial read
  failed. Failed dials send no event. The mixer retains its stream list for the
  existing controls and Status text, but solo feedback treats it as unknown until
  the next `AudioSnapshot`; and the 2-second `WaitAudio` timer starts before the
  `audio_server_lost` running light begins. Only an `AudioSnapshot` closes the
  outage, its wait and its pattern (with a full LED resend). Repeated losses in the
  same outage leave the mixer state as it is (SVC-04, LED-12, SOLO-08, ADR 0051).
- Output devices (OUT-12, [ADR 0027](adr/0027-output-volume.md)): the adapter reports
  each sink's unique name and description; a volume-only change is not an event.
  Mute changes are reported separately, including when the description changes in the
  same notification. The mute event comes first, so it belongs to the old owner;
  a newly matching control applies its saved mute afterwards. The mixer keeps devices
  and logs each one that no control acts on at debug
  (`output device not on a control`), so the log shows the exact name for a match list.
  `apptrol list` reads the default output from the server information and marks it
  with `*`.
- The default output (OUT-03, [ADR 0038](adr/0038-default-output-follows-the-server.md)):
  the adapter also subscribes to the server's own changes. Each (re)connect reads the
  server information into the snapshot's `DefaultOutput`; a server change notice reads
  it again (`serverChange`) and reports `DefaultOutputChanged` only when the default
  output is another one. The same read reports `DefaultInputChanged` only when the
  default input changes (INPUT-09). Snapshots include both defaults. Either default may
  name a device not reported yet; the mixer waits for it.

  ```
  server: change ─► serverInfo ─► same default? ── yes ─► nothing
                                        └─ no ─► DefaultOutputChanged / DefaultInputChanged
  ```
- An app matches a stream when a configured fragment is found in `application.name` or
  `application.process.binary`; some apps (Spotify) only report the name.
- Mute changes made by others (e.g. the desktop's volume applet) are reported to the mixer,
  which takes them over (MUTE-07). Apptrol remembers the mute it set last: the first change
  to that value counts as Apptrol's own, a change to the other value as outside, even right
  after Apptrol's (so a hold-to-talk input unmuted then is muted again, INPUT-03). The
  expected value is dropped after a second, e.g. when the write failed. Mute writes and
  event handling take turns, so a mute is never compared with a newer expectation than the
  one it was read under. The new-stream guard holds mute changes back for the
  full 3 seconds, even after `ReleaseStream` clears the old volume and mute.
  Otherwise a server restore read before the new control writes its mute could
  change that control's saved mute. The mixer ignores mute changes on unassigned
  streams, and each new control writes its own mute. The adapter still filters
  echoes of its own writes, including the guard's last correction or cleanup.

  ```
  Apptrol mutes ──► want = muted (1 s)
  change: muted   ──► Apptrol's own, want used up
  change: unmuted ──► outside ──► mixer takes it over (hold-to-talk: muted again)
  ```
- Volume is set per stream, per input and per output device (`SetSinkVolume` by the
  sink's name, OUT-01); mute per stream, per input and per output (`SetSinkMute`). The percentage is the one desktop
  mixers (KDE, GNOME, pavucontrol) show, so a slider at 50 % shows 50 % there. The top of
  a control is the target's `max_volume` (default 100 %, up to 150 %). Apps and inputs
  set every channel equally. Outputs use the maximum-channel level and preserve
  their proportions (OUT-14, ADR 0039); other applets may summarize them differently.
  The adapter caches each sink's positions, usable ratios, last read vector and
  last accepted write, separately from its scalar guard. Missing cache information
  requires a server read; failure never guesses a layout or writes equal channels.
  Full snapshots and overflow resyncs reset that cache under `wire` then `mu`,
  without keeping ratios from potentially removed devices.
- Monitors of outputs ("Monitor of GoXLR…") are not capture devices and are never
  matched. A monitor is a source, never a sink, so it is listed neither as an input nor
  as an output (OUT-12). The config validator warns about monitor fragments before the
  audio adapter is needed (CFG-21).
- WirePlumber restores an app's remembered volume shortly after the app starts, and an
  output's when it appears. When that lands after Apptrol has set the control's position,
  Apptrol sets it again: for 3 seconds after a stream, input or output appears, changes
  to what Apptrol set are undone (PRIO-03, OUT-05).
  For playback streams, `ReleaseStream` clears the old volume and mute under the
  same lock as guard corrections and, if the stream becomes unassigned, can undo
  an active mute under that lock. An unassigned stream's outside changes
  stay. If the stream changed controls, only the new owner's writes can be
  defended for the remainder of the original window (CTRL-06, PRIO-04).
  For an output, the guard defends
  the maximum-channel level and the mute the owning control set, accepting the
  server's balance (OUT-16, ADR 0039; mute: #177). Within its window, a mute
  change other than the echo of Apptrol's write is never reported to the mixer: the
  server's restore and an outside change look the same, so the guard sets the mute
  again, as for streams and inputs. It holds the mute once a control set one, while
  the mixer has not answered a new identity yet, and once the mixer released the
  device; `SetOutputMute` replaces it, so an M press within the window wins.
  `ReleaseOutput` clears the defended volume and mute but keeps holding changes until
  the window ends (`released`, defending nothing): a new device that becomes the
  default appears with no owner, and a server restore read just before the mixer
  hears of the new default would otherwise reach the mixer after the default control
  took the device over, and flip that control's saved mute (ADR 0038 point 6). The
  mixer ignores changes on a device no control holds, so holding them loses nothing.
  `ForgetOutputVolume` clears only the defended volume. Removal drops the guard; a
  device plugged in again gets a new one. After the window, outside mute
  changes are taken over (MUTE-07). As for the volume, each accepted mute write within
  the window is read back after 200 ms, and `KeepOutput` checks the last mute read.
  Whether the guard holds a change is decided when it is read (`heldMute`), before the
  guard writes, so a window ending during that write cannot turn the restore into an
  outside change. A held change that differs from the control's mute is owed
  (`owedMute`): the guard outlives its window until it has settled it, by the read's
  own defense or, while ownership is pending, by the mixer's answer (`KeepOutput` sets
  the mute once); a matching read, a release, a removal or an outside change after the
  window cancels it. A guard kept past its window holds no new change, defends no
  volume and is not read back, so every change after the window is checked as an
  outside one first. Within the window, a read-back goes through `sinkEvent` like a
  change notification, so the tracker, the guard's hold and debt and the outside
  check all see it, and `session` sends its events to the mixer.

  ```
  rename + unmuted (held, window open) ─ window ends ─ KeepOutput ─► muted again, guard dropped
  ```

  ```
  appears ─ write muted ─ echo ─ server: unmuted ─► not reported; muted again
                                  ┤ 3 s ├─ applet: unmuted ─► OutputMuteChanged ─► taken over
  ```

  ```
  headphones appear ─ ReleaseOutput ─ server: muted (held, released) ─ default: slider1 ─ SetOutputMute ─► defended
  ```

  Output identity changes pause defense across notifications until the mixer answers
  the newest reported generation; see [Output volume](#output-volume).
  Input notifications use the same ownership protocol through `sourceEvent`:
  `DeviceAdded`, `KeepDevice` / `ReleaseDevice`, and monotonically increasing input
  generations. Pending and released new-input mute restores are held away from the
  mixer, and a pending mute debt is settled after the window when ownership is
  answered. Input guard writes go through the same `wire` then `mu` lock order.
  An accepted input write updates the value `KeepDevice` checks. A refused mute leaves the previous echo intact.
  The guard reports an unconfirmed mute and leaves further attempts to the mixer.
  The service returns mute results after each action batch, including successful
  early reload mutes. The owning column keeps M lit until confirmation. Retries
  start after 500 ms and double up to 8 s. A pending resync or lost connection
  defers recovery to the next snapshot. Shutdown drains queued reports and
  retries a failed final mute once before cancelling the adapters (ADR 0049).
  A later notification supplies a fresh read. A mute change matching Apptrol's
  expected echo uses up that expectation. The held-mute message in the debug log
  records other mute changes that the guard holds (INPUT-09, MUTE-07, ADR 0038).

  ```text
  appears ─ accepted volume/mute writes ─ KeepDevice ─► no repeat
  later notification ─ reports restored volume/mute ─► correct them
  ```

  `ForgetDeviceVolume` clears an earlier owner's volume defense on a default
  takeover. Input read-back for silently lost writes remains #174; reported
  restores are defended here (INPUT-09, ADR 0038).
  Volume writes and the guard take turns (`wire`, as mute writes do), so the guard never
  writes a position the control has moved away from in the meantime (#158, OUT-05):

  ```
  guard: reads 50 %, writes 100 % ─┐
  slider: 10 % ──── waits ─────────┴─► writes 10 % ─► guard defends 10 %
  ```
- On connection loss the backend reconnects and the service re-applies the current state.
  Each connection attempt (for both reconnects and `apptrol list`) resolves the server
  string (`PULSE_SERVER` or `$XDG_RUNTIME_DIR/pulse/native`, matching upstream
  `jfreymuth/pulse/proto`) and tries each candidate in order with its own 5 s setup
  deadline (`net.Dialer.DialContext` plus the authentication and `SetClientName`
  handshake) and a 2 s limit per handshake request (`requestTimeout`). A candidate
  timeout or error moves on to the next candidate; caller cancellation or expiry stops
  the loop at once and closes the raw socket before handing an established connection to
  `jfreymuth/pulse/proto` (SVC-04, CFG-10, ADR 0003, ADR 0055, #338).
- After connection setup and the initial snapshot succeed, only real socket or connection
  errors end the session, with one exception for a silent server (next point).
  Every post-setup socket write is bounded by `requestTimeout` (2 s), and any write error (including a write timeout or short write) or read error
  tears down the socket so a server that stops reading cannot block `Backend.wire` or
  service shutdown; cancelling `session`'s context also closes the socket immediately
  (SVC-04, SVC-05, #339). A single request that exceeds `requestTimeout` while the socket
  stays healthy fails only that request and keeps the connection up: a timed-out write is
  never remembered as done (no echo expectation, guard read update, output balance write
  record or read-back is stored), and both timed-out reads and timed-out `Apply` writes
  schedule a full resync with backoff (500 ms doubling up to 5 s). During the wait
  the adapter drains notifications and rejects writes with `ErrNotConnected`.
  The read itself holds `wire` across four requests, each with its own deadline.
  An M press can wait behind those reads. The microphone can stay live until the
  mute reaches the server. The adapter releases `wire` before sending the snapshot.
- **Silent server:** a server can keep the socket open and never answer again. When four
  resyncs in a row (`silentResyncs`) end in a timeout, the session ends like any other
  connection loss: the adapter closes the connection, sends `AudioLost` and reconnects.
  A good resync or a refusal is an answer and starts the count again. Timed-out writes
  and event reads only schedule a resync; they do not count. There is no regular check,
  so an idle Apptrol notices the silence only with its next request. From that request
  on, a server that answers nothing counts as lost after about 18 s (five timeouts of
  2 s and waits of 0.5, 1, 2 and 4 s), or up to about 30 s when earlier timeouts had
  already raised the waits to 5 s. The silence does not count towards `stableAfter`, so
  a server that answers only right after each connect gets growing reconnect waits and
  one ERROR (SVC-04).
- A resync sends a fresh `AudioSnapshot` without `AudioLost` or a reconnect. It resets
  output balance (OUT-15), reapplies mutes and sets known volumes on fixed inputs
  and outputs. A control following the default input or output sets volume only
  on a move (INPUT-09, OUT-03, ADR 0038). A missed move needs another move.
  For streams still present, the read replaces old echo expectations and keeps
  unexpired new-stream guards for the rest of their original 3 s window (no new
  full window); if a guard was still active when the stall began and its window
  ends before the first successful resync finishes, that first resync still
  restores the wanted level once without extending the window, and a timed-out
  guard write is also recorded as missed. `ReleaseStream` disarms any surviving
  guard, clears the old assignment's missed-write claim while keeping the
  possible server levels for a new owner during the same stall, and advances
  `ReleaseThrough`, so a released guard or earlier missed write never returns
  through a pending or queued resync (CTRL-06, PRIO-01, PRIO-04, #292). If a
  stream's matching properties changed during the stall, the resync keeps the
  remaining window disarmed and releases the old assignment's guard and any
  active mute. A `ReleaseStream{Unmute: true}` that times out schedules
  a resync without recording an echo expectation, and fails fast while a resync
  is pending; as for inputs and outputs, a missed unmute of a stream that is no
  longer assigned when the resync runs (after a reload, or a solo/mute release
  missed before a property change) is not retried. Volume reconciliation after
  a resync
  follows one priority rule: **control move > guard > outside change > talk-over
  step**. If a missed write is not a control move and the stream is not guarded,
  either the previous level or the first sent level can be on the server; in
  either case the mixer retries only the latest missed talk-over step,
  preserving the volume to restore after talk-over, while any other level counts
  as an outside change (if an outside change raised a stream above an active
  talk-over limit during a stall, the resync ducks it back to the limit and
  restores that outside level on release). A write made after the read takes
  precedence over that queued snapshot (PRIO-01, PRIO-02, PRIO-03, INPUT-04,
  INPUT-06, ADR 0020).
- A server refusal during event handling or resync also schedules a resync, as
  does an inconsistent output channel layout during guard defense. The first
  such failure or timeout logs one WARN (`audio_change_failed` or
  `audio_request_timed_out` respectively). Repeats log at DEBUG. Backoff and WARN
  suppression reset after 5 s without another failure following a successful
  resync. A timed-out `Apply` write is
  logged by the service as `audio_change_failed` at WARN (and `audio write timed out;
  scheduling resync` at DEBUG in the adapter). Late replies are matched by sequence tag by `jfreymuth/pulse/proto`
  and never delivered to a newer request; every reply struct stays local to its request
  so a late reply cannot race with callers. A timeout during connection setup or the
  initial snapshot ends that attempt and retries. Reconnect waits grow from 500 ms to 5 s
  and reset to 500 ms (with `audio_connection_lost` returning from DEBUG to ERROR) only
  after a session has stayed established for `stableAfter` (5 s) after its initial
  snapshot (SVC-04, #339).
- PipeWire (WirePlumber) remembers each app's volume and mute and restores them when the
  app starts again — also when Apptrol is not running. Apptrol therefore sets the mute of
  every stream it controls explicitly, and ends solo on shutdown (SVC-07).
  **Known limit:** if Apptrol quits with solo or talk-over active while the audio server
  is slow, the final unmute or volume restore can fail and leave apps muted or at the
  talk-over level.

## Desktop access

The D-Bus session bus, through `godbus` (ADR 0017, ADR 0018):

- **Connecting:** the address from `DBUS_SESSION_BUS_ADDRESS`, or the standard socket
  `$XDG_RUNTIME_DIR/bus`. Apptrol never starts a bus, and calls players with
  `FlagNoAutoStart`, so it never starts a service by accident (DESK-03). Without a bus,
  everything except media players keeps working; Apptrol reconnects (DESK-02).
  The reconnect wait starts at 500 ms and doubles with each failure up to 30 s; it
  resets to 500 ms only after a session has stayed up for `stableAfter` (5 s) after its
  scan, not on every successful connect. The first loss of an outage is logged at ERROR
  (`desktop_bus_lost`); repeated losses are logged at debug after the first error,
  `session bus connection lost again; reconnecting`, until a stable session makes the
  next loss an ERROR again (DESK-02, #328).
  When a connection breaks, the adapter reports it at once and the mixer forgets every
  player until the reconnect's snapshot. The playback LEDs (R and ▶) go dark, also while
  a stream still plays, and the solo Status line counts only uncorked streams as playing
  during the outage. Pause timers keep their sequence, so a late one cannot touch a
  player that returns under the same name (DESK-02, MEDIA-09, SVC-13, #297).
- **Media players:** every running `org.mpris.MediaPlayer2.*` name, followed through
  `NameOwnerChanged` and `PropertiesChanged` (`PlaybackStatus`). The adapter only reports
  them; the mixer ignores players on other devices, proxies and duplicates, and matches
  the rest to controls through the apps' `match` lists and the outputs' `player` lists
  (MEDIA-02, MEDIA-03, MEDIA-12).
  `PropertiesChanged` names only the sending connection, not the player, and one
  connection can own several player names on the same object: the adapter keeps every
  name per connection, so a change reaches all of them and one name going leaves the
  others followed. Signals reach the session in the order they arrive, also when it
  falls behind: the adapter uses its own ordered `dbus.SignalHandler` (`signalQueue`)
  that appends directly on godbus's reader goroutine (`inWorker`) without blocking it
  and without a second delivery goroutine, so every signal received before a scan reply
  is immediately visible before the startup snapshot is built (MEDIA-01, MEDIA-07,
  ADR 0018, #254, #277, #278).

  ```
  connection :1.7 owns  org.mpris.MediaPlayer2.a  and  org.mpris.MediaPlayer2.b
  PropertiesChanged from :1.7 (Playing)  →  a: Playing,  b: Playing
  b released (NameOwnerChanged b, :1.7 → "")  →  b removed; a still followed
  PropertiesChanged from :1.7 (Paused)   →  a: Paused
  ```
  After the startup scan, a name that joins a followed connection is published with the
  status the connection's other names hold, not the status its read returned: the read
  is newer than the connection's changes still queued, and those then reach every name
  in order, so the media keys and R still see which player started last (MEDIA-06,
  MEDIA-07, #278). During the scan each name keeps its own read, as the other names were
  read before the queued changes too; of two players started while the scan runs, the
  order can be off until one of them changes again (ADR 0018, known limits).

  ```
  a paused;  queued: other player Playing, :1.7 Playing;  b taken by :1.7, read: Playing
  b published Paused (as a)  →  other player Playing  →  a: Playing, b: Playing
  ```
  At connect, the players already running are listed (`ListNames`, then `GetNameOwner`
  and their properties for each). Each startup `GetNameOwner` and each player's
  property-read batch (`Identity`, `DesktopEntry` and `PlaybackStatus`) has its own full
  2-second timeout (`callTimeout`), and once `Identity` answers, the post-read
  `GetNameOwner` confirmation runs on its own fresh 250 ms timeout (`confirmTimeout`),
  so a player whose `Identity` does not answer is left out (a warning) after 2 seconds
  without using up the time of the players after it, and one publish's combined
  reply-wait budget is 2.25 seconds (`callTimeout + confirmTimeout`) (MEDIA-01, #119).
  The read goes to the owner's unique name, not the player name, so a name that moved
  to another program before the read cannot bring that program's status (MEDIA-01,
  #278). A name belongs to one connection at a time, and a signal only changes the
  names whose player is on the sender's connection (MEDIA-01, ADR 0018, #278).
  The adapter subscribes to `NameOwnerChanged` before the scan, so changes from before
  the scan are still queued when it ends. godbus numbers every signal and answer of a
  connection in arrival order, and the bus sends them in the order it handled them, so
  a change that arrived before one of the scan's answers is already in that answer.
  Each name gets a fence: the number of the bus's answer to its `GetNameOwner`, also
  `NameHasNoOwner`, or the `ListNames` answer's for any other name. A change numbered below its name's fence
  is a replay and is skipped whole (debug `media player name change already seen;
  skipped`): no removal, no read, no event, and a wait of the known owner goes on. This
  also covers a name taken and released before the scan answered, whether `ListNames`
  missed it or `GetNameOwner` answered `NameHasNoOwner`: its former owner is never
  published, even while it still answers. After the fence the adapter remembers each
  name's owner (the scan's answer, then the new owner of every change it applies, also
  for a player that waits or does not answer; no owner for a name it does not hold),
  and a change applies only when its old owner is that owner, as a second line. Only a
  name whose owner the scan could not get (`GetNameOwner` failed otherwise) takes its first
  change from any old owner, so that owner is not lost. Only the bus's own
  `NameOwnerChanged`, with the sender `org.freedesktop.DBus`, counts: a client can send
  one straight to Apptrol, which the bus delivers whatever the match rules say, and
  such a copy is ignored (debug `media player name change not sent by the bus;
  ignored`). No bus call is made for any of this (MEDIA-01, MEDIA-07, ADR 0018, #277,
  #278).
  The fence covers what happened before an answer. A change the adapter has not
  handled yet, still queued behind the turn that reads a player, is caught by one more
  `GetNameOwner` after each successful read, before the player is published: the
  startup scan's, a new owner's and a retry's. It is asked after the read, so a
  handover during the read is caught too. Property reads (`Identity`, `DesktopEntry`,
  `PlaybackStatus`) keep their full 2-second timeout (`callTimeout`) on their own
  context so replies arriving near the 2-second mark are not dropped, and `GetNameOwner`
  then runs on its own fresh 250 ms timeout (`confirmTimeout`) created right before the
  call is sent (the bus daemon itself answers `GetNameOwner` in well under a millisecond
  on a healthy bus). Because confirmation starts fresh right before sending, neither a
  slow player nor process descheduling during the property read can starve or skip
  `GetNameOwner`, while keeping the combined reply-wait budget of one publish at 2.25
  seconds (`callTimeout + confirmTimeout`) instead of ~4 seconds (two full 2-second
  timeouts). These deadlines (2 seconds for reads, 250 ms for confirmation; 2.25
  seconds combined) bound the reply waits of one publish — not the total time a queued
  signal can wait, because process descheduling, a blocked send of an event to the
  mixer, or a socket write blocked because the bus daemon stops reading the socket
  (godbus sends messages synchronously under its output lock, so in that case the whole
  session bus is stalled and every D-Bus client is affected) can extend how long a
  queued signal waits. The bus handles one request at a time and sends its messages in
  that order, so a change it handled before this answer is already queued, with a lower
  number:
  - the same owner: the player is published, and the answer becomes the name's fence,
    so a handover and back during the read is skipped; once an accepted release of
    that name is later processed on the ordered signal stream, its fence is dropped so
    per-process names do not grow the fence table without bound (every signal older
    than the fence has already passed on the ordered stream);
  - another owner, or `NameHasNoOwner`: the player is not published (debug `media
    player not published; its name has another owner now`); the known owner and the
    fence stay, so the queued change from that owner still applies next and reads the
    new owner, or ends the name;
  - session ending — shutting down (the tracker's lifetime context is cancelled) or the
    connection closed (its context is cancelled, which godbus does before it fails the
    waiting calls): the player is not published, so an unconfirmed player is never
    emitted during shutdown or from a closed connection before `DesktopDisconnected`
    (DESK-02);
  - the call failed on the connection itself (an error that is neither the bus's answer
    nor a timeout, such as a failed write, which godbus reports without closing the
    connection): the player is not published (debug `media player skipped; its owner is
    unknown`) and the session ends, so Apptrol reconnects and its new scan finds the
    player again (DESK-02). A failed owner question during the startup scan ends the
    session the same way. A property read in `add` (`Identity`, `DesktopEntry`,
    `PlaybackStatus`) that fails on the connection itself ends the session the same way
    (debug `media player read failed on the session bus connection`), so the reconnect's
    scan finds the player again; a reply decode error, where the call itself succeeded
    but its answer did not store, stays with that one player and never ends the session
    (DESK-02, #328, #344). Player events still waiting for room in the event channel are
    dropped when the connection closes, so a full channel does not hold a closed
    connection's event back for later. A close already seen always wins; one that
    happens at the very moment the channel takes the event may let it go out, as one
    sent an instant earlier would, and `DesktopDisconnected` follows it and resets the
    players;
  - an error the bus answered, or no answer within `confirmTimeout` (250 ms), while the
    session is alive: the player is published (fail-open; debug `media player owner check
    failed; publishing it`). Because confirmation creates its own fresh 250 ms context
    right before sending `GetNameOwner`, neither a slow player nor descheduling during
    the read can force fail-open on a healthy bus; fail-open remains only when the
    session is alive and the bus daemon itself fails or does not answer `GetNameOwner`
    within 250 ms, so player discovery does not die when the bus answers badly.

  Before publishing the startup `PlayerSnapshot`, the scan also inspects the signals
  already queued in `signalQueue` without blocking or removing them. Because
  `signalQueue` appends synchronously on `inWorker` before later replies reach
  `Call.Done`, every `NameOwnerChanged` the bus sent before the scan's last reply (as
  well as any that arrived while a slow final read timed out) is already queued. Any
  earlier-confirmed player whose queued bus-sent `NameOwnerChanged` passes `follows` is
  dropped from the snapshot (debug `media player not published; its name has another
  owner now`) while its known owner, fence, and queued signal remain untouched; the
  session loop immediately processes the signal after the snapshot, emitting no
  spurious `PlayerRemoved` and reading the new owner without delaying startup or
  opening a new read window during snapshot construction (MEDIA-01, MEDIA-07, ADR 0018,
  #277, #278).

  ```text
  bus:      "" → A,  A → B  (both queued)    scan: GetNameOwner(x) = B → x on B, fence after them
  replay:   "" → A   before the fence → skipped    A is never published again
            A → B    before the fence → skipped    B kept, not read twice
  live:     B → C    old B  = B → applied          x removed from B, C read, x on C
  forged:   B → D    sender :1.66, not the bus → ignored
  ```
  ```text
  queued:  x "" → A,  x A → B     (A still answers through its unique name)
  "" → A   applied: A read, GetNameOwner(x) = B → A not published
  A → B    old A = known A → applied: x removed (no event, A was never published),
           B read, GetNameOwner(x) = B → B published
  ```
  The session loop handles one signal or one due retry per turn and sends its events
  before the next turn, so a release reaches the mixer as soon as it is handled. Within
  a handover's turn, the old owner's `PlayerRemoved` goes out before the new owner is
  read, so while that read and its owner check wait up to 2.25 seconds
  (`callTimeout + confirmTimeout`), R cannot reach the old owner through the name it
  lost; the new owner's `PlayerAdded` follows after its read and confirmation. A retry
  reads only while its owner is still the known one, so a handover already handled ends
  the wait; one still queued, also when the loop takes the retry first, is caught by the
  owner check unless the bus daemon itself fails or stalls.
  Three limits remain:
  - **Changes made after confirmation** (as for every D-Bus client): a change the bus
    handles after its answer to the owner check cannot be known yet. A player confirmed
    by that answer is published, and until the change's signal is handled R's command
    goes to that owner's connection; the change applies when its signal arrives. Nothing
    on the client side can know a change the bus has not made yet.
  - **Confirmation failure (fail-open):** when the session is still alive and the bus
    daemon itself fails `GetNameOwner` (any error other than `NameHasNoOwner`) or does
    not answer within its 250 ms timeout (`confirmTimeout`) — which the session bus
    daemon normally never does, and neither a slow player read nor descheduling during
    the read can cause on a healthy bus (and shutdown skips publishing instead) — the
    adapter still publishes the player so discovery never breaks. With a handover
    `A → B` (or release) already queued (for example when a retry or earlier acquisition
    reads `A` first), `A` is published briefly and removed as soon as the queued handover
    is processed; an R press in that brief window goes to `A`'s connection.
  - **Blocked socket write, mixer send, or descheduling:** the context deadlines (2
    seconds for reads, 250 ms for confirmation; 2.25 seconds combined) bound only the
    reply waits of one publish. Process descheduling, a blocked send of an event to the
    mixer, or a socket write blocked because the bus daemon stopped reading the socket
    (godbus sends D-Bus calls synchronously under its output lock; in that case the whole
    session bus is stalled and every D-Bus client is affected) can extend how long a
    queued signal waits.
  A player can take its name a moment before it exports its object. When its
  `Identity` read answers that the object, interface or property is not there yet,
  the name waits in `pending` and is read again after 50, 100, 250 and 500 ms; then it
  is given up with the usual warning. The reads run on the session's own loop, between
  signals, driven by one timer, so a read and a signal never overlap; one waiting player
  per turn, so a ready player's event goes out before the next read starts. An
  `Identity` read that times out has a 2-second reply-wait budget (`callTimeout`,
  skipping confirmation), and a publish whose optional reads and owner check both stall
  has a combined 2.25-second reply-wait budget (`callTimeout + confirmTimeout`), as a
  first read does.
  A name that goes or changes owner meanwhile ends its wait quietly (MEDIA-01,
  ADR 0018, #254).

  ```
  NameOwnerChanged x ("" → :1.9)  →  read x: UnknownObject  →  pending, retry in 50 ms
  (other players' signals keep being handled)
  timer  →  read x: Identity, DesktopEntry, PlaybackStatus  →  PlayerAdded x
  ```
- **Commands** (`Play`, `Pause`, `Stop`, `Next`, `Previous`) are sent without waiting;
  a player that refuses is logged when its answer arrives. A `PlayerCommand` carries the
  bus name and the unique name of the connection that owned it when the mixer chose the
  command; the adapter sends it to the connection, and to the bus name only for a
  player without one. R sends one command per program, so a name that moved to another
  program before the mixer handled the handover must not take the command with it
  (MEDIA-04, MEDIA-07, ADR 0018, #278). Unique names are unique only on one bus: Run
  numbers each connection, every player and its commands carry that number, and
  `Apply` drops a command from an earlier connection with a debug log. After a bus
  restart a button press can still be queued before `DesktopDisconnected`, and the
  new bus may have given the old unique name to another program (DESK-02, MEDIA-04,
  ADR 0018, #278).

  ```text
  bus 1: player P is :1.5  →  restart  →  bus 2: another program is :1.5
  R chosen for P (session 1), applied while session 2 runs  →  dropped
  ```
- **LEDs from players:** R and ▶ follow the players' `PlaybackStatus`, which arrives
  milliseconds after a command, not the audio stream, which apps pause only seconds
  later (ADR 0018, notes). They go dark only after a player has stayed `Paused` for
  500 ms, so the 60–100 ms pauses a browser makes while you seek with the mouse do not
  blink them (MEDIA-09, ADR 0033). The mixer has no clock: a pause it did not ask for
  requests an `After{Reason, Key, Seq}` wait with reason `WaitPlayerPause` and
  the program's key: its D-Bus connection, or the bus name of a player without
  one. The service runs a timer and returns `Elapsed` with the same fields. The
  mixer accepts only the pending sequence for that reason and key. Sequences come
  from one counter for all waits, so a player that comes back never matches its
  predecessor's timer (ADR 0051). Player names on one D-Bus connection are one
  program: they share one status and one wait, which still ends the hold if the
  name it started under is removed meanwhile (#278). A pause started by R or ▶
  darkens the LEDs at once. A `PlayerAdded` for a name the mixer already knows is a
  reread, and a reread can observe a real short pause, such as a seek at that moment.
  For a program with only that name the status shows at once, with no wait, as before
  names were grouped. For a program with more names it goes through the pause wait like
  any change, because the queued `Paused` of the other names finds the status already
  `Paused` and could no longer start it (MEDIA-09, ADR 0033, #278). The desktop adapter
  no longer sends rereads: the startup scan's own queued acquisition, which used to
  cause them, is skipped (see the adapter above). Buttons always act on the player's
  actual status.
- **Status tray icon** (TRAY-01, TRAY-04 to TRAY-07, ADR 0053): a StatusNotifierItem at
  `/StatusNotifierItem`, without a menu. `Bus.SetTray(TrayStatus)` stores the level and
  texts and wakes the tray goroutine through a one-slot channel; it never blocks, and of
  several values set in a row only the last counts. Without a first call there is no item
  and no D-Bus traffic for it. The service calls it after every event batch, on every
  configuration change, when the controller grace expires, when an LED write fault
  becomes due and after every LED draw, only when the status changed; the first status
  goes out once at start, and nothing is sent during shutdown.

  The service builds the status from the same read-only facts as the Status line
  (SVC-13, ADR 0015): the mixer's `AudioOutageDue` and `Waiting`, plus its own
  controller state, grace channel, LED write fault and rejected-reload flag, through the
  pure rule in `internal/service/tray.go` — Problem (audio outage due, no valid
  configuration) wins over Warning (controller missing, LED output failing, reload
  rejected), and the first current condition names the title and the log record's reason.

  The **controller grace** (5 s, `Options.ControllerGrace`, zero: the default) runs from
  the service's start and from every `TakeController`. Only a real `ControllerConnected`
  ends it early — not the LED resend's `Resync` event, not while released, and not one
  whose release count is not the service's own: the controller adapter stamps how many
  times the controller had been let go into every connect, and a connect of an already
  released session can still be waiting in the queue, where it must count for nothing.
  A release cancels the grace, and when it expires the level is evaluated again without
  any other event,
  so a controller missing from the start warns after 5 s and a later unplug at once. The
  service keeps one timer channel in the event loop, like the LED resync, and only the
  newest one is selected: a still-pending older timer can never end a newer grace. No
  extra goroutine and no mutex; a released controller (SVC-09) is no warning. A failed
  reload — the file removed, unreadable or invalid — warns only while a valid
  configuration still runs, until a reload succeeds. A level change is logged at info
  (`tray icon level changed`, `apptrol.component=desktop`, `apptrol.tray.level`,
  `apptrol.tray.reason`); the first level at startup and a second condition joining the
  same level are not (TRAY-07).

  ```text
  SetTray ─► latest status ─► tray goroutine ─► published snapshot ─► NewStatus, NewIcon, …
                                    │                   ▲
                                    │                   └── Get / GetAll from hosts
                                    └─► export ─► match ─► GetNameOwner ─► register
  ```
  One goroutine per connection makes every tray call and sends every signal. It waits
  for the watcher's answer in its `select`, so new levels, owner changes and the end of
  the session are handled meanwhile. Hosts read only what the goroutine has published,
  never a value still waiting: with OK → Problem → OK set quickly nothing is announced,
  and a host that had read Problem in between would keep showing it. The accessible
  descriptions carry the title and have no signal of their own, so a new title is also
  announced with `NewIcon` and `NewAttentionIcon`.

  Owner changes of `org.kde.StatusNotifierWatcher` come through the same `signalQueue`,
  but into a slot of their own that keeps the newest one, so they do not wait while the
  players' loop reads a slow player. The arrival numbers order them against the
  `GetNameOwner` answer, and only the newest word on the owner counts:

  ```text
  answer: owner A   number 5
  change: A → B     number 7   →  register with B; A is never called
  ```
  Before an answer to a registration counts, the slot is looked at: a success from a
  former owner is dropped. A failed registration is logged at debug and tried again only
  on the next owner change or reconnect. A failed announcement or a failed watcher
  discovery is repaired while the connection lives, by one 30 s retry timer in the tray
  goroutine: the timer runs while an announcement or discovery is open. While an
  announcement is open, every status change — an unchanged status included — sends all
  signals of the item for the current status, because a host may have read one in
  between, and one that fails does not hold back the others. The failed match is
  repeated first, with the owner question asked again on every tick, whatever the match gave — also while it keeps
  failing, for a watcher that already runs can still show the icon. A real
  owner-change signal newer than what the tray knew always counts, also to the same
  owner — a watcher that released and re-took its name has lost the item — and
  registers again, exactly once; only a repeated owner answer that names the known
  owner, with no newer signal among the words taken with it, changes nothing and drops
  no registration that still waits for its answer, and a failed lookup never counts as
  "no watcher". A failure that
  repeats logs its record once until it succeeds or the connection ends, and the timer
  stops when nothing is open and at the end of the session (TRAY-05, TRAY-06).
  No tray failure ends the session. **Known
  limit:** godbus sends under one lock, so a stalled bus socket blocks a tray write and
  every other write behind it, media commands and shutdown included (TRAY-06, ADR 0053).

### On-screen display

The sender for desktop notifications (`org.freedesktop.Notifications`, ADR 0052, simple
version) uses the same connection. The service tells it what happened (#31).

```text
session watcher ── SetScreen ────────────────┐
service, launchers ── Show, AudioOutage, … ──┤ under a lock, memory only
                                             ▼
session bus ── answers, signals ────────► osdState ── records ──► log writer
            ◄── one command at a time ── osdSession               (own goroutine)
                                         (one goroutine per connection)
```

**What is shown.** The mixer decides what a press or an outside change led to, and
returns it as a `Feedback` action after the changes that it needs. The service carries
those out first and sends the mixer an `ActionFailed` for each one that was not taken.
Then it asks for the outcome as it is by now (`Mixer.Outcome`), and `feedbackMessage`, a
pure function, makes the text:

```text
M pressed ──► mixer ──► SetStreamMute, Feedback{muted, confirmed}
                              │               │
              audio server ◄──┘               ▼
              takes it          ──────►  "Spotify: muted"
              refuses it        ──────►  "Spotify: muting…"
```

- **An outcome that waits must stay true (OSD-12):** the mixer checks the last one after
  every event. When it is over (`Mixer.OutcomeOver`), the service calls the display's
  `WithdrawQueued` before it carries out anything, because a write can take seconds.

- **Only outcomes (OSD-11):** a volume that the audio server refused, a refused unmute,
  an unmute of something that is not there, and a command that was not sent show nothing
  (`desktop.ErrCommandDropped` tells the service about the last one). Starting, stopping,
  a reload and new streams show nothing either: nobody asked for them at that moment.
- **Play and pause** show the first "playing" or "paused" that the player itself reports.
  The answer window starts when the D-Bus `GoWithContext` call that sends the command
  returns and lasts 2 s: the start is included and the end excluded
  (`[sentAt, sentAt + 2 s)`). The report's receipt time counts, so a timely report that
  reaches the mixer late still answers, while one received at or after the end never does
  (`WaitAnswer`, one of the service's timers). A command that was not sent, a player that
  goes, a new session bus and a reload end the wait. A refusal is only logged.
  Stop, Next and Previous are shown as sent, because a player may have nothing to report
  after them (OSD-12).
- **A mute is shown as it is heard:** an app that solo keeps silent stays "muted" when
  its own mute ends. Apps and outputs count as confirmed when they are there and the
  server took the change. An `ActionFailed` changes no audio, but the mixer remembers it:
  the next press then still shows "muting…", although nothing new is written. A stream
  that had just ended counts as gone, not as failed.
- **Talk-over:** the percentage is the lowered one that was applied (OSD-13).
- **Microphones never show "muted" yet.** That needs the confirmation of ADR 0051 §3.1,
  which comes in a later version. Until then a muted microphone shows "muting…"
  (OSD-15). Each read that shows a microphone live already reaches the display
  (`MicrophoneLive`).
- **Launchers** report how the start ended on their own goroutine, straight to the
  display. It knows the screen's state at that moment, so a program that takes long to
  start still shows no name on a screen that was locked meanwhile (OSD-07, OSD-09).
- **Order:** the session watcher gives a new screen state to the display before it logs
  it or queues it for the mixer, so neither a busy event loop nor a slow log keeps a name
  on a locked screen (OSD-09, OSD-17). A signal about the session, or a lost connection,
  makes it "unknown" for the display at that moment, until the watcher has read the state
  again. The display gets it from nowhere else. `Quit` runs
  first when the service stops, before anything is logged and before the session bus ends
  (OSD-28).
- **The audio warning** follows the mixer's `AudioOutageDue`, the same 2 s wait as the
  running light (LED-12, OSD-22). The display has no clock of its own for it.
- **The LED warning** follows the service's LED write fault, in the same pass of the
  event loop as the tray line (LED-13, OSD-31, [below](#led-write-fault-and-microphone-open-gate)).
  Every rejected microphone open (LED-14) reports `MicOpenRejected` before the warning
  is logged (OSD-28), so once the warning was shown and gone the first rejected open
  shows it once more.
- **The shared problem notification** (`No valid configuration`, `Controller not
  connected`, `Configuration reload rejected; previous configuration active`) comes from
  the tray's own table and facts (`trayConditions`, `sharedProblems`) in the same
  `updateTray()` pass, before the level-change log, and even without a tray icon
  (OSD-20, OSD-27, OSD-28). A rejected reload reaches the display before its log record,
  and a valid reload clears a rejected reload before `configuration reloaded`. One exception
  is `No valid configuration` on the first valid reload after a start without one: it clears
  only when the mixer handles `ConfigChanged`, so its closing leaves after that record.
  Each rejected reload increments a counter so the display sees it as a new occurrence
  even when the tray status stays unchanged.

Not connected:

- **Menu pages** (OSD-12) and a **held Cycle** (OSD-10): neither exists yet.

**How it is sent:**

- **State:** `osdState` has four boxes: feedback, audio warning, LED warning, and the
  shared problem box. Each holds what it should show, what it shows, and at most one open
  `Notify`. The shared problem box tracks each active problem by occurrence number. While a
  replacement is open, a close of the replaced id counts for the occurrence that was shown,
  and if the answer returns that same id, the replacement counts as visible (ADR 0052
  fourth box, rule 4); after the answer, a close of that id counts for the new occurrence;
  a close of an id that is still unknown (such as a new id the open Notify later returns)
  is remembered and decided when the answer arrives (OSD-23). `next` compares them and
  returns one command: show, replace
  or close. It does no I/O (OSD-19, OSD-23, OSD-27).
- **Checked twice:** the session chooses a command, prepares the whole call, and then
  chooses again. If the command is no longer the same, the call is not sent. After this
  check nothing but the call follows. A lock or a live microphone in between therefore
  stops it (OSD-15, OSD-17).
- **Order without a queue:** `godbus` reads the connection on one goroutine. That one
  puts each answer (through an interceptor, which leaves the call open if somebody else
  sent it) and each of the display's signals straight into the state. So nothing piles up
  while a write hangs, and no owner change is lost. While a warning's or the shared
  problem box's `Notify` is open, the newest 64 closes are remembered; if the user's close
  is an older one, that notification counts as visible (OSD-19, OSD-23, OSD-27).
- **Nobody waits:** a report from the service only takes the lock for work in memory. Log
  records go to a goroutine of their own, which runs only while there are some. At most 64
  wait; the rest is counted (`on-screen log records dropped`). `Quit` closes all four
  boxes and waits at most 200 ms (OSD-28).
- **Nothing grows:** a call that no longer matters is given up, a close asks for no
  answer, and the connection numbers its messages with a plain counter. The generator
  of `godbus` would remember each number until its answer comes (OSD-19).
- **Whose id:** an id counts only for the unique bus name that gave it, and belongs to one
  notification for good, as the specification says. So a lock closes the last feedback of
  the present service, even if it seems to be gone, and so do Quit and an answer that gives
  the box another id (OSD-17, OSD-28). Closes from an earlier owner
  are ignored. If the present service answers a call that was given up, that
  notification is closed (OSD-18).
- **Starting a service:** only a `Notify` while no service runs may start one. This is
  the one exception to DESK-03. When the service goes, the wanted warnings wait 30 s, so
  one that fails on a warning is not started again and again (OSD-26).
- **Failures stay here:** no error of the display ends the connection that the media
  players use.

## LED frames

```text
mixer ── pattern changes, answers, resend requests ──► LED driver (service loop)
                                                                  │
                              100 ms grid, answer ticks, retries ──┤
                                                                  ▼
                                                      changed LED levels via MIDI
```

The mixer decides one underlying pattern per LED. The pattern code in
`internal/leds` is pure, so the frame depends only on the patterns and tick,
and `Driver` owns the timer and device writes, keeping the mixer clockless
(LED-10, ADR 0051, ADR 0015). The driver shares one 100 ms
grid across endless patterns and gives each short answer its own first tick. It
times the 300 ms Record flash (LAUNCH-08) and Marker Set's three 400 ms cycles,
each 200 ms on and 200 ms off (MEDIA-13). A short answer covers one LED, replaces
any running answer, and shows the latest underlying pattern when it ends. Other
LEDs, including a blinking solo S, keep their patterns and phase (LED-11).
Re-sends clear the driver's record of successful writes,
including on delayed re-sends and when configuration is applied (LED-07,
LED-09). A failed write ends the draw and schedules a retry even when the frame
is steady. Retries start at 100 ms and double up to 3.2 s to keep repeated
failures from holding up the service loop. Only a draw that sends its whole
frame resets the delay, so a controller that takes one write and stalls on the
next keeps backing off (SVC-05, ADR 0051). The driver stops waking when there
is no animation or write to retry, and suspends while the controller is
disconnected or released (LED-10, ADR 0051).

### LED write fault and microphone open gate

`Driver.Draw` returns a `Frame`: complete, failed with an error, or neither, when it was
skipped until the next retry. From this the service learns whether the controller still
takes LED writes (`drawLEDs`, LED-13, ADR 0054):

```text
no fault ── a frame fails ──▶ open ── 2 s ──▶ due: tray line and on-screen warning
    ▲                          │                    │
    └── a complete frame, a disconnect, a release or the end of Apptrol
```

- One timer channel in the event loop measures the 2 s. More failures do not restart it.
- A skipped frame, a frame that fails halfway or a single good write on its own changes
  nothing. A `Draw()` that finds every light's wanted state already accepted — e.g.
  after a direct M-on write supplied the missing light — is a complete frame and clears
  the fault even when it writes nothing (owner's decision of 2026-12-28, ADR 0054
  section 1).
- An error that means "unplugged" (`rawmidi.IsUnplug`) opens no fault, because
  `ControllerDisconnected` follows. A disconnect ends a fault at once, so the tray changes
  from one warning to the other without the 5 s grace.
- The driver keeps its retry times. A controller that takes writes again after the retry
  at about 1.5 s is noticed only at the next one, about 3.1 s after the first failure;
  until then the warning shows.

While the controller is connected and owned, deliberate microphone opens (`mode = "mute"`
M unmute, `hold_to_talk` M press, `cough` S release, and `ConfigChanged` reloads that
would make a muted or previously unowned microphone live on a slider column) are gated
immediately before `Mixer.Handle` (LED-14, ADR 0054 section 4):

```text
event ──► Mixer.MicOpensAndReloadMutes(ev) ──► (reload: early closing mutes first)
                    │                          ──► Driver.WriteOn(M) per column
                    │                                ├── nil       ──► Mixer.Handle(ev)
                    │                                ├── IsUnplug  ──► stop direct writes;
                    │                                │     opening M press: dropped entirely
                    │                                │     (mic stays muted, no latch/warn/fault,
                    │                                │      press never reaches the mixer)
                    │                                │     cough S release / reload columns
                    │                                │     without rejection: as for disconnected
                    │                                └── error     ──► Mixer.HandleRejectedMicOpens
                    │                                                  + Display.MicOpenRejected
                    │                                                  + WARN log + one Draw()
                    └── no opens ──► Mixer.Handle(ev)
```

- For a gated reload the service issues the reload's closing device mutes before the
  first direct M-on write, so a blocked write on one column cannot delay the mute another
  column needs (ADR 0054 section 4). Only closing mutes go early: never an unmute, never
  a removed or unmanaged device.
- `Driver.WriteOn` writes M-on directly ahead of the frame (even during backoff), caches a
  success, deletes the cache entry on failure so the follow-up `Draw()` writes M again and
  opens the LED-13 fault on an idle controller, and leaves the retry schedule unchanged.
- After an unplug error no further direct write is made in that attempt, and ordinary
  rejections collected before it are kept (owner's decision of 2026-12-28, ADR 0054
  section 4).
- Rejected M presses leave no held state; rejected cough S releases (model A1) and
  reloads latch a saved user mute (`m.muted[c] = true`) without transiently unmuting or
  starting talk-over.
- Muting, app and output controls, volume moves, solo, standalone S `talk_over`, guard
  defence, `AudioSnapshot` recovery, and coughs ended by disconnect, release, device
  switch or stop never wait on MIDI.

Apptrol only knows whether the system accepted a write. It cannot see a broken LED, the
LED mode "Internal", or a controller that takes the writes and ignores them.

### Show the media-key player

For Marker Set in `show_player` mode (the default), the mixer uses the same
selection as ▶. It looks at the selected player's first control match (MEDIA-12)
and sends `StartLEDAnswer` with `leds.Triple` to R on that slider if it is in
`play_pause`, or to ▶ otherwise. The pinned target can differ from the matched
control. The driver draws `●●○○●●○○●●○○` once from the press and leaves the
underlying playback state live. A repeat press starts a new answer at tick zero
(MEDIA-13, LED-10, LED-11, ADR 0051).

### Problem patterns

Two faults show a running light across non-microphone columns (`leds.Running(col)`
on the shared 100 ms grid: columns 1–8 for one tick each, then four dark ticks;
LED-11, LED-12, ADR 0051 sections 2–4):

- **`config_invalid`** (`running_light_smr`, S+M+R): starts at once while the mixer
  waits for a valid configuration (`NewWithoutConfig`) and wins over
  `audio_server_lost`.
- **`audio_server_lost`** (`running_light_mr`, M+R, S dark): starts once an audio
  outage opened by the first `AudioLost` has lasted 2 seconds (`WaitAudio`) without
  an `AudioSnapshot`. `Mixer.AudioOutageDue()` exposes that fact for the service
  even when hidden by `config_invalid` or when all eight sliders hold microphones.

Both end at once when the problem ends, followed by `ResendLEDs` (LED-07). A short
answer shows above a problem pattern without being cut short; a reload that turns a
column into a microphone column emits `EndLEDAnswer{Column}` so the column shows
LED-04 immediately. Microphone columns are never covered by a problem pattern; with
inputs on all eight sliders, the audio pattern has no column and the mixer logs
`problem pattern not visible` at debug (ADR 0051 section 9).

### Silent solo

The mixer uses current stream cork state and actual player status for the solo S
LED (SOLO-08, ADR 0051). One uncorked stream or playing MPRIS player matched to the
app is enough to show steady S. Silence needs both lists: `AudioSnapshot` makes
streams known until `AudioLost`, and `PlayerSnapshot` makes players known until
`DesktopDisconnected`. With both lists known, a matched app that has no playback
is `paused`. An app with no matches is `not_running`.

The mixer sends `After` with reason `WaitSolo` and the soloed slider as the key.
When the service returns the matching `Elapsed` after two seconds, S takes the
blink pattern. Playback or unknown state ends the wait or restores steady S.
Moving or ending solo discards its pending wait. A press that activates solo and a
saved solo restoration each log the first known state if it is silent.

## Sleep and wake-up

While the computer sleeps (suspend or hibernation), its USB ports lose power. The
controller starts again on wake-up with every LED off, but the kernel keeps the device and
Apptrol's open raw MIDI file: no disconnect is seen, so the re-send after a connect
(LED-07) does not run. The LED driver needs a wake-up event to resend the frame.

- **Hearing the wake-up:** `internal/session` connects to the system bus
  (`DBUS_SYSTEM_BUS_ADDRESS`, or `/run/dbus/system_bus_socket`) and subscribes to
  `org.freedesktop.login1.Manager.PrepareForSleep` from logind: `true` before sleep,
  `false` after waking. It arrives whether or not the screen is locked; a wake-up continues
  the same login session (ADR 0023).
- **Sending the LEDs:** after a wake-up the adapter sends `mixer.SystemResumed` at once and
  after 0.5, 2 and 5 seconds, while the controller starts; going to sleep again stops the
  repeats. The mixer requests a fresh frame for each one (LED-09).
- **Its own connection:** separate from the session bus connection, so either can be lost
  without the other. Without a system bus Apptrol logs a warning and reconnects;
  everything else works. The reconnect wait starts at 500 ms and doubles with each failure
  up to 30 s; it resets to 500 ms only after a session has subscribed, completed its first
  read of the state and then stayed up for `stableAfter` (5 s), not on every successful
  connect. The first loss of an outage is logged at warn (`system_bus_lost`); repeated
  losses are logged at debug, `system bus connection lost again; reconnecting`, with
  `apptrol.retry.delay_s`, until a stable session makes the next loss a warning again.
  One exception: after `system_bus_unreachable` has already warned, a connection that drops
  before it is stable logs only at debug.
  After every loss the screen and the seat are reported unknown before the wait, so
  launchers stay blocked and the controller is held as before (LAUNCH-13, SVC-12, #344).

## The lock screen

The lock screen guards the screen and the keyboard, not the controller: Apptrol keeps
receiving it. Launchers therefore start apps only while the screen is unlocked
(LAUNCH-13 to LAUNCH-15, [ADR 0024](adr/0024-launchers-only-when-unlocked.md)). After
*Switch user* (`inactive`), the session has also lost the speakers, so the media buttons
send nothing either (MEDIA-11, [ADR 0030](adr/0030-three-screen-states.md)):

```text
                 sliders, knobs, M, S, mic   ▶ ■ ◀◀ ▶▶, R (play_pause)   launchers
unlocked         work                        work                        start
locked           work                        work                        only when_locked
inactive         work                        send nothing (warning)      only when_locked
unknown          work                        work                        never
```

- **Lock state:** `internal/session` asks logind for the user (`GetUser`), follows the
  user's `Display` (the graphical session) and that session's `LockedHint` and `Active`
  through `PropertiesChanged`, and reads everything again when logind (re)starts
  (`NameOwnerChanged`, clearing cached user, seat and session state) or, while a read
  fails, every 5 seconds (the warning is logged once until a read succeeds or the
  connection to the system bus is lost). It reports `unlocked`, `locked`, `inactive`
  (another session in front) or `unknown` as `mixer.ScreenChanged`, only on a change.
- **Fail closed:** the mixer starts in `unknown`. Without a system bus, without a
  graphical session, after a lost connection or a failed read, the state is `unknown`,
  and no launcher starts, whatever the configuration.
- **Deciding:** every launcher press goes through one place in the mixer (`launch`). It
  starts the app when the screen is `unlocked`, or when it is `locked` or `inactive` and
  the launcher has `when_locked = true`.
- **Media buttons:** while `inactive`, `transportPressed` and `rPressed` check the state
  (`mediaBlocked`) before looking for a player, so a press sends nothing and is warned
  about even without a player. `locked` and `unknown` do not block them: the lock screen
  keeps the speakers, and playing into nothing is harmless. The mixer logs at info once
  when the state turns `inactive` and once when it leaves it (`mediaScreenChanged`).
  The ▶ and R LEDs still follow the players underneath any short answer (LED-11).
- **Marker Set:** the `show_player` answer works in all four screen states while
  Apptrol holds the controller. It only changes a display, so it uses the usual
  warning in `locked` and `inactive` (LAUNCH-15) and skips the media command gate.
  A launcher configured on Marker Set goes through `launch`.
- **Audit:** while `locked` or `inactive`, every button press is one warning: launchers
  with what they did, media buttons while `inactive` with MEDIA-11's warning (so
  `lockedPress` skips them), other buttons with their name. Sliders and knobs are not
  reported; nothing is reported while `unknown`.

## Several users

A raw MIDI device has one reader at a time, and every user may run their own Apptrol. The
controller follows the person in front of the computer
([ADR 0029](adr/0029-controller-follows-the-user-in-front.md), SVC-08 to SVC-12):

- **Who is in front:** `internal/session` also reads logind's `seat0` (`GetSeat`), its
  `ActiveSession`, and that session's `User` and `Class`, on the same connection and
  signals as the lock state. It reports `this_user`, `other_user`, `login_screen` (class
  `greeter`), `nobody` or `unknown` as `mixer.SeatChanged`, only on a change. Reading the
  seat, not only the user's own session, keeps an SSH-only login from taking the
  controller and lets a session without a display manager (`startx`) keep it.
- **Deciding:** the mixer (`decideController`) lets go for `other_user`, and for
  `login_screen` with `[controller] at_login_screen = "release"`. With `keep`, the login
  screen changes nothing: whoever had the controller keeps it, so coming back from another
  user, it is taken only once this user is in front. Otherwise, also while `unknown`, it
  holds the controller. It decides again on every `SeatChanged` and after
  every configuration reload, and acts only on a change: it ends held states
  (`controller_released`), then returns `ReleaseController`, or `TakeController` when it
  ends.
- **Carrying it out:** the service turns every LED off first (`ledsOff`, as on shutdown),
  then calls the controller's `Release`, which closes the device and stops looking for
  it; a `Release` that overtakes a session before it connects is seen under the
  device's lock. Each release advances the mixer's epoch. Presses stay blocked
  until a plain connect for the new epoch arrives. The adapter drops a file opened
  across a release, even if the controller was taken back during the open.
  `Take` looks again at once; the connect brings the LEDs back (LED-07).
  For 5 seconds after `Take`, "busy" (the other user's Apptrol has not let go yet) and
  "permission denied" (the system has not given this user the rights yet) are logged at
  debug and retried every 100 ms, as for permissions after plugging in (HW-08). The same
  holds for 5 seconds after Apptrol starts, as a second user's Apptrol starts with their
  login. The debug record names the moment in `apptrol.controller.grace` (`started`,
  `plugged_in`, `taken_back`); "busy" is not retried quietly after plugging in, as no
  other session can hold a controller just plugged in.

## Starting apps

Launcher buttons (ADR 0019, LAUNCH-*):

- **Finding apps:** desktop files in `applications/` under `$XDG_DATA_HOME` and each
  `$XDG_DATA_DIRS` entry, read on every press, so an app installed later is found. Their
  `Exec` line is parsed as the Desktop Entry specification says. A file whose read fails
  (or that is over the 4 MiB read cap) is rejected and logged (`desktop file could not be
  read; the app counts as not installed`, `error.type=desktop_file_unreadable`) and
  counts as not installed; the first folder still wins (LAUNCH-02, #260).
- **Starting:** the systemd user manager (`go-systemd`, over the existing session bus)
  starts each app in a transient unit `app-apptrol-<id>@<random>.service`, with
  `Type=exec` (a program that cannot run fails the start), `ExitType=cgroup` (a wrapper
  that exits does not end the app) and `CollectMode=inactive-or-failed` (finished units
  are removed). The app is never a child of Apptrol and outlives it. An app with only
  D-Bus activation is started through `org.freedesktop.Application.Activate`.
- **Commands** are argument lists run without a shell; `~/` is expanded.
- **Already running** (`if_running = "skip"`), checked on the press: active units with
  the desktop ID in their name, in both spellings (as written and escaped), then the
  user's processes in `/proc` by program name. Steam games are passed to Steam
  unchecked; wrappers (`flatpak`, shells, …) are looked for only by unit.
  A check that fails is not "not running": if no check found the app and one failed,
  the app is not started and a warning (`error.type=running_check_failed`) says why;
  an app found by one check counts as running although another failed (LAUNCH-07, #296).
- **The name on screen** (`launcher.DisplayName`, part of the `Outcome` that each start reports): a launcher's feedback shows its
  configured `name`, else an app launcher's desktop-file `Name`, else a command's
  program file name — never the folder, the arguments or the command line — and the
  fixed "Command started" when that program is a wrapper (OSD-06, OSD-08, ADR 0052).
  A command's first word shows no default name when it holds whitespace, `=` or `://`,
  because then it is a command line, an assignment or a link rather than a program. An
  app's `Name` that looks like a path or a command line is not shown either; this check is best effort (OSD-13), and
  a shown name is cut to 64 characters with `…` at the end.
  Wrapper means the union of the two lists that already exist, the running check's
  (`isWrapper`) and the blocked-command check's (`config.WrapperPrograms`), read through
  the one helper `isWrapperProgram`; each check keeps its own list, so neither check's
  behaviour changes.
- **The connection** to the systemd user manager is opened on the first press. The
  10-second press timeout includes dialing, authenticating, saying `Hello` and registering
  for job signals. Other presses share the setup attempt and can stop waiting when
  their own deadlines pass. A press replaces a connection that broke while idle before
  using it. If it breaks during a call, Apptrol closes it and connects the next time it
  needs systemd. Debug records show connections opening and why they are dropped
  (LAUNCH-04, LAUNCH-11).

  ```text
  first press or idle disconnect → open both bus sockets → cache connection
                                         └─ deadline → close setup sockets
  start job ─┬─ app fails → keep healthy connection
             └─ transport fails → close connection
  ```

## Safety of launcher commands

A launcher `command` runs exactly what the user configured, with the user's rights; the
README and docs/config.md say it is the user's responsibility. Validation refuses a short
list of catastrophic commands (LAUNCH-12, [ADR 0022](adr/0022-launcher-command-safety.md), "Blocked commands" in docs/config.md): deleting
everything, wiping a disk, fork bombs, running a download, changing rights on everything,
and `sudo`, `su` or `doas`, which need a terminal. This is a safety net against
copy-paste accidents, not a security boundary: plain argument lists are checked
reliably, but text for a shell (`sh -c`) can always be disguised. Desktop IDs come from
installed packages and are not checked; apps that need root ask for the password in a
dialog.

## The Status line

`systemctl --user status apptrol` shows a line that Apptrol keeps up to date (SVC-13,
[ADR 0007](adr/0007-systemd-user-service.md)). The service builds the text from its
controller state and the mixer's read-only `SoloStatus` accessor; the `systemd`
adapter sends it. The mixer supplies facts and stays free of formatting and I/O
(ADR 0015).

```
 controller events ─┐
 release / take ────┤
 config (re)loaded ─┼──► service ──► text changed? ──► systemd adapter
 solo / playback ──┤     version first                  │ hands over, never waits
 shutdown ─────────┘                                    ▼
                                                 sender goroutine
                                                        │ newest text wins
                                                        ▼
                                                 sd_notify STATUS=
                                                        │
                                                        ▼
                                      systemctl status: "v0.3.0 · …"
```

| State | Text after the version |
|---|---|
| No controller yet, or it was unplugged | `controller not found` |
| Controller connected | `controller connected · N controls assigned` |
| Another user's session in front | `controller released (another user in front)` |
| No valid configuration | `waiting for a valid configuration` |
| Shutdown has begun | `stopping` |

```
solo off       controller connected · 8 controls assigned
solo playing   controller connected · solo on slider 5 (VLC)
solo silent    controller connected · solo on slider 5 (VLC not playing)
unplugged      controller not found · solo on slider 5 (VLC not playing)
```

An active app solo replaces the assignment count and is also appended to the
controller-not-found or controller-released text. The name comes from configuration,
not a media title or a player's identity. Playing means at least one matched stream
is uncorked **or** at least one matched MPRIS player reports `Playing`. Otherwise the
name is followed by `not playing`; this does not distinguish a
paused app from a closed one or promise that a playing app is audible. User mute and
output mute do not change this fact. Raw player status is used, without the LEDs'
pause delay. The Status text uses the lists already reported, including retained
streams during an audio outage, and updates without the solo LED's two-second wait.
Solo, stream, player and configuration events all lead to a fresh text
after the event batch, including restoration of a saved solo. Waiting for valid
configuration and stopping keep their short texts.

The first row that applies, from the bottom up, is shown: stopping beats everything,
then a released controller, then a missing configuration, then the controller.
A connect counts only when it carries the epoch of the last `Take` (zero at startup).
The adapter stamps that epoch on the connect and its LED resends, so a
queued connect of an already released session — the seat can change twice before it
arrives, and after a release no disconnect would correct it — counts for nothing, for
the Status line and the tray's grace alike (TRAY-02, SVC-09). Repeated `Resync` events
of the LED resend count for nothing either.
Only a changed text is sent, so repeated "controller connected" events of the LED resend
cost nothing. Writing to systemd's socket has no time limit and blocks when systemd stops
reading, so the loop never writes: `SetStatus` hands the text to a sender goroutine and
returns at once, and if an earlier text has not gone out yet, only the newest does. At
shutdown the service calls `Flush`, which waits at most 200 ms for the last text
(`stopping`). Without `NOTIFY_SOCKET` (started in a terminal) the adapter sends nothing
and logs that once at debug, with `apptrol.component=systemd`. A failed send is a
warning (`error.type=status_not_sent`); Apptrol runs on. The unit has
`NotifyAccess=main` and stays `Type=simple`: systemd does not wait for a ready message.

## Files at runtime

| Path | Contents |
|---|---|
| `~/.config/apptrol/config.toml` | Configuration (watched for changes) |
| `~/.local/state/apptrol/state.json` | Positions and user mutes |
| `~/.local/state/apptrol/apptrol.log` | Log file, when the file output is on |

## Testing

- Default-input tests cover CFG-20 parsing, setup and CLI display; mixer switches,
  snapshots, missing devices, held M/cough/talk-over resets, saved mute and overlap
  ownership; service routing; and deterministic adapter restores, release, stale
  ownership answers and mute debt (INPUT-09, ADR 0038). The gated
  `TestIntegration_INPUT09_DefaultInputFollowsASwitch` switches silent microphones
  with both mute-toggle and hold-to-talk, restoring the original default afterwards.
  Manual controller checks are in [input cases](testing/cases/input.md).

- The portable Windows build runs in `make check` and CI's Build job (NFR-11).
  Config tests exercise the fallback metadata comparison on Linux as well, and
  verify Linux still detects an inode change with equal size and modification time.
- `mixer`: table-driven tests per requirement ID against a simulated audio server and
  controller, plus a fuzz test over random event sequences — the bulk of the tests. The
  simulated server keeps output volumes too; the fuzz test has outputs on slider 7 and
  knob 7 and checks that an output is set only while a target holds it, and
  that an output control changes no stream or input; a kept output is held by a target,
  a released one by none. Ownership tests check that reported generations are echoed
  unchanged in snapshot, change and reload answers. The fuzz test also puts a
  default-following output before or after the fixed ones, changes the default, and
  checks that only a move sets the default output's volume, and that
  `ForgetOutputVolume` names only a device a default control holds. Default-output
  tests cover following a change, no default or one not reported yet, an outside mute
  on it, the overlap with a fixed output in both control orders, and when a takeover
  sends `ForgetOutputVolume` (OUT-03, OUT-04, ADR 0038 point 6). Player-output tests
  cover R and its LED on an output with `player`, an output without it, a player that
  matches an app and an output in both control orders, a control whose device an
  earlier one owns, a reload that removes the list, and the `[media] player` pin on an
  output on a control or not (MEDIA-12, MEDIA-06, ADR 0045).
- `service`: the whole loop against fake adapters: config reload, state, shutdown, a
  slider on an output reaching the audio adapter as `SetOutputVolume` and M as
  `SetOutputMute`, a `device = "default"` slider following a default change; the Status line
  through every state, active solo and both playback signals, only changes sent,
  and the flush at shutdown (SVC-13).
  The tray icon's timing rules run under a fake clock (`testing/synctest`, with a short
  injected grace): the first status at start, also without any other event, the start
  grace and its expiry alone, a connect during the grace, a `Resync` that must
  not end it, release and take with only the newest grace timer counting, the unplug at
  once, the default grace of 5 s, a stale connect after a release, a failed reload
  during each grace, the audio outage when due and its snapshot, the
  level-change records, and a nil Desktop. Two reload tests use real time instead of a
  fake clock, with the harness's short watcher and save delays and `eventually`
  polling: every failed reload (invalid, removed, unreadable) and the good one that
  clears it, and the no-configuration Problem that a failed reload adds nothing to and
  a valid file clears; their tray history is checked only after a later reload event is
  fully handled, so no check races the loop (TRAY-02, TRAY-07).
  The LED write fault and microphone open gate run under the same fake clocks with a
  controller that refuses chosen writes: due at 2 s on both surfaces, recovery before and
  after, partial and skipped frames, unplug errors, disconnect, release and stop,
  immediate per-press/reload gating, A1 cough and reload saved-mute latching, backoff
  writes, `MicOpenRejected` before a hanging warning log, and random plays against state
  oracles (`led_fault_test.go`, `led_mic_gate_test.go`, LED-13, LED-14, OSD-31).
  Output mute tests also cover persistence, outside mute on sliders and knobs,
  re-plug, conflicting matches and ownership transfer.
- `systemd`: the Status line reaches a unix datagram socket given as `NOTIFY_SOCKET`
  as `STATUS=…`; nothing is sent without one; a missing socket is a warning; a send that
  blocks, also on a real socket whose queue is full and unread, never holds up the
  caller, the newest text wins and `Flush` gives up after its time (SVC-13).
- `controller`: MIDI decoding and the CC map with byte-level tests and fuzzing.
  `controller/rawmidi`: discovery, plug/unplug and busy devices against fake devices; the
  real controller is checked by hand (`apptrol test`, docs/testing.md).
- `audio/pulse`: output-balance unit tests cover mono, stereo, surround, zero,
  silent channels, boost, rounding echoes, snapshots, reconnect, overflow resync,
  layouts, outside edits, failures and ownership/guard ordering (OUT-14 to OUT-16).
  Integration tests inspect balanced vectors, zero recovery and level-only guard
  corrections on active silent stereo and six-channel outputs.
  Other integration tests against a headless PipeWire in CI: streams, a test
  input and a silent test output that appear and go, the test output's volume set to
  30 % and read back, the new-output guard setting it back within its 3 seconds and
  leaving it after them, a first write the server accepts but loses being set again
  by the guard's read-back (#166), an outside unmute set back within the window and
  taken over after it (#177), the real default output switched between two silent test
  outputs and restored afterwards, with a default-following control moving along
  (OUT-03), a new test output that becomes the default inside its guard's window,
  its mute defended and an earlier owner's volume no longer (ADR 0038 point 6),
  `apptrol list`'s data, and a reconnect. `serverChange` is unit-tested on its
  own: only changed default inputs and outputs are reported. The
  read-back's cases that must not write (no guard, gone, new description, pending
  ownership, released, expired) are unit-tested through the `outputRead` hook. Turning sink
  notifications into events, and the new-output guard (a slider move during a guard
  write, release, keep after a new description), are unit-tested on their own, and so
  is a slider move during a new-stream or new-input guard's write (#158). Tests
  also force a second notification before a pending release, and stale ownership
  answers across renames and removal/reappearance, without sleeps (CTRL-06, QA-11).
  Stream release tests exercise a guard correction echoed after release, mute
  cleanup, and a new owner's writes within the original window (#292).
  The guard's mute defense is unit-tested through the `outputMuteWrite` hook and
  `sinkEvent`, fed the reads a notification would give: a late server restore after
  the echo, an outside change after the window, an M press, release and a stale
  release, ownership moving to another control (with the real mixer),
  removal and reappearance, a lost mute write, pending ownership, the window
  ending before the guard's defense or during its write, and an ownership answer
  after the window (#177).
- `desktop`: integration tests in a private session bus with fake media players, locally
  (`make test-desktop`) and in CI; a bus restart and a missing bus included, one
  connection with two player names, and a backlog of changes that must keep its order
  ([TC-MEDIA-004](testing/cases/media.md#tc-media-004--a-program-with-several-player-names-is-followed-under-each)),
  and players that are ready only after taking their name, never, or go first
  ([TC-MEDIA-005](testing/cases/media.md#tc-media-005--a-player-that-is-ready-a-moment-after-taking-its-name-is-found));
  the tray icon with a fake watcher: late, replaced, silent and refusing watchers, a bus
  restart, and reads while the status changes (TRAY-01, TRAY-05 to TRAY-07). The order of
  owner changes and answers is unit-tested on a fake bus that sends them in a fixed
  order, without sleeps (QA-11); the tray's reply deadlines and its 30 s retry timer
  are injected hooks, so those unit tests also run without real waits, on a fake clock
  only for the deadlines the test fires itself. The running tray goroutine is tested
  with its real 30 s timer under `testing/synctest`. The on-screen display runs against
  a fake bus in simulated time (`testing/synctest` too), which can stop the session
  between choosing and calling, hold a write or the log, and send answers and signals in
  any order. `TestOSD19_RandomPlays` and `FuzzOSD` compare random plays with a simple
  model of a desktop. A few cases also run on the private bus.
- `session`: the same private bus stands in for the system bus, with a fake logind that
  sends the sleep signal and offers a user and a graphical session: wake-ups and their
  repeats, a signal from another program, lock, unlock, another session in front, no
  graphical session, an unknown user, an unreadable session (warned once across retries
  and again only after recovery), logind starting late and restarting (clearing cached
  session state), a bus restart. Without a bus: a missing bus, unreadable-screen
  deduplication and recovery, and resetting cached session state. The mixer's fuzz test
  checks that no launcher ever starts in a state that does not allow it.
- `launcher`: desktop files and `Exec` parsing against temporary folders, with fuzzing;
  starting apps against a fake systemd, and private sockets for setup cancellation and
  reuse after the press ends. The real user manager tests start harmless units
  (`make test-launcher`, outside CI's Status-line container check).
- `packaging`: a test keeps the MIT text of the .deb's DEP-5 copyright file equal to
  `LICENSE` (NFR-09), and the unit's `Description=` equal to the AppStream summary, with
  `Type=simple` and `NotifyAccess=main` kept (SVC-13). CI's Packaging job builds the release as a snapshot and runs
  `lintian` on the .deb (NFR-05, NFR-08, NFR-09, #146); it is the only place CI runs
  GoReleaser before a release candidate is tagged.
- `test/container`: the developer-tool runner checks the shipped binary and service
  unit against real systemd in rootless Ubuntu and Fedora. Its fixed mounts, limits,
  environment isolation and audit records are separate from the application service
  loop. CI's required Systemd in containers job runs the same `make test-systemd`
  command with `AGENT=ci` after preparing rootless Podman and a delegated user
  manager, and uploads `.audit/` even on failure (#171). A runner-side helper outside
  `test/container` writes a per-distro result/time table from only the audit records
  appended during this attempt; missing results remain explicit, and the complete
  audit artifact is retained (#196). `make test-systemd RUNS=<n>` repeats the check
  n times per distro in one call, under the one lock: the binary and each distro's
  image are built once, then up to 8 containers run at once (fewer when memory is short;
  per-user inotify instances set the 8),
  each with its own run id and audit line; no new run starts after the first failure
  (#172). On INT/TERM the dispatcher stops and drains Bash's complete job table;
  separate worker process groups finish cleanup and auditing before the cancellation
  summary and lock release (QA-16, ADR 0034). `make test-install` runs
  the same containers a second way: `status.sh` installs the `.deb` with apt or the
  `.rpm` with dnf from `dist/` (read through the read-only checkout; the runner never
  builds packages) and checks the Status line of the installed files, under its own
  audit names `install-ubuntu` and `install-fedora` (QA-17). `make test-clean` is the
  runner's fourth mode (`@clean`): it starts no container, takes the same shared lock
  (so a run in progress is never cleaned), and removes only exact `run-<8>` names
  directly inside this checkout's `.tmp/` and `.audit/logs/`, with `podman unshare rm`
  for folders that may hold files of other user IDs. It looks at the folders again
  after the lock (a link swapped in while it waited is refused) and leaves a run
  folder that has a mount in it. One function, `write_audit`,
  writes the `runs.log` line for runs and clean-ups alike; the clean-up's is
  `recipe=@clean` (QA-18). `internal/repocheck`
  tests the runner with a fake Podman, the summary with synthetic audit records,
  and the workflow's boundary and failure handling. It also keeps the agents'
  permission files in step: Claude Code's and Codex's lists equal, Vibe's the same
  commands plus its own readers, and the asks and blocks shared (QA-15, QA-16, QA-17,
  QA-18, ADR 0034, ADR 0040). See
  [rootless container checks](testing.md#rootless-container-checks),
  [package installs](testing.md#package-installs) and
  [clean-up](testing.md#clean-up-of-kept-failed-runs).
- `config`, `state`: unit tests and fuzzing on malformed input; the blocked-command check
  is fuzzed too. Inputs are tested in both forms, `[inputs.<id>]` and the old `type`
  (CFG-18, CFG-19). Output tests cover selector presence, values, cross-table rules,
  layout references, CLI display and what `Setup` passes to the mixer (CFG-20, OUT-01). Monitor warnings are checked on load,
  in the CLI and on service startup/reload (CFG-21); documentation checks cover device
  discovery instructions (CFG-22). See [configuration cases](testing/cases/cfg.md).
- `logging`: outputs, formats and levels per requirement ID against temporary files and
  buffers; rotation by size, also after the log file or its folder was removed and
  after a rotation that failed (retried once the file has grown by another `max_size`,
  without removing archives on each try); reloads that keep, reopen or replace the file;
  a record that is still being written while a reload moves the file and back, a stuck
  write, reloads at the same time, and a value that reloads while it is formatted
  (LOG-06, LOG-07, LOG-08, #250). See
  [logging cases](testing/cases/log.md).
