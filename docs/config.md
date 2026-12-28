# Apptrol — Configuration reference

Apptrol reads a single [TOML](https://toml.io) file:

- Default location: `~/.config/apptrol/config.toml` (`$XDG_CONFIG_HOME/apptrol/config.toml`)
- Other location: `apptrol --config /path/to/config.toml`
- If there is no file, Apptrol creates it from the example on its first start.
- The file is **reloaded automatically** when saved. If the new version is invalid, the
  error is logged and the previous configuration stays active. The same holds for a file
  Apptrol may not read; it is loaded as soon as its permissions are fixed.
- `apptrol check` validates the file without starting the service and shows what is
  assigned where. It lists every problem at once, for example:

  ```
  apptrol check: ~/.config/apptrol/config.toml: 2 problems
    - layouts.default.slider9: unknown control (use slider1–slider8 or knob1–knob8)
    - log.levle: unknown setting
  ```

  Unknown settings are rejected on purpose: they are almost always typos. A setting
  may be spelled in any case, but only one way per table: `level` and `Level` in `[log]`
  are rejected as the same setting, because Apptrol cannot tell which of the two values
  you meant.

A complete example is in [`examples/config.toml`](https://github.com/Dzobash/apptrol/blob/main/examples/config.toml).

> This page describes the development branch. The latest stable release is v0.3.0;
> default input following, output `player` lists, section-specific `list` commands,
> the launcher button `name` setting, Marker Set's `show_player` and `off` modes and
> the `[osd]` section are unreleased and do not work in v0.3.0. Use an input `match`
> list and `apptrol list` there. Sections marked *(later)* are reserved for future work.

---

## `[controller]`

| Key | Type | Default | Description |
|---|---|---|---|
| `port` | string | `"nanoKONTROL2"` | ALSA card id of the controller (case-insensitive). It is the name in brackets in `cat /proc/asound/cards`. The card number can change between boots; the id does not. |
| `at_login_screen` | string | `"keep"` | What happens to the controller while the login screen is in front, e.g. after *Switch user* before anyone has logged in: `"keep"` (the controller stays with whoever had it last; if that is you, sliders and mute keep working, launchers start nothing) or `"release"` (Apptrol lets go of it and turns its LEDs off, so nobody at the login screen changes your audio). The lock screen of your own session is not the login screen. See [Several users](#several-users). |

### Several users

Each user can run their own Apptrol, with their own configuration and saved state:
`systemctl --user enable --now apptrol` once in their own login. The controller works for
whoever is in front of the computer. When another user's session comes to the front,
your Apptrol turns its LEDs off and lets go of the controller; when you come back, it
takes the controller again within a few seconds and sets its LEDs. An Apptrol in a login
without a screen (e.g. over SSH) never takes the controller from the person at the desk.

Apptrol does not react to the click on *Switch user* itself, but to who is in front of
the computer, as the system reports it: your session, the login screen, or another user.
`at_login_screen` decides what happens while the **login screen** is in front:

```text
In front:        you             login screen    other user      login screen    you
                                 (you switch)    (logged in)     (they switch)   (you log in)

keep (default):  yours           yours           theirs          theirs          yours
release:         yours           nobody's        theirs          nobody's        yours
```

- **`keep`:** the login screen changes nothing; the controller stays with whoever had it.
  Coming from you, your sliders and mute keep working there. Coming back from the other
  user, it stays with them until you have logged in.
- **`release`:** while the login screen is in front, the controller belongs to nobody: all
  LEDs are off and it does nothing.

When your session leaves the front, the system takes the speakers from it too, so music
you were playing pauses. It does not resume by itself when you come back: press ▶ or the
column's R.

---

## `[log]`

| Key | Type | Default | Description |
|---|---|---|---|
| `level` | string | `"warn"` | `debug`, `info`, `warn` or `error`. Use `info` to see what Apptrol does (mute, solo, apps found), e.g. when something does not work as expected. For one run in a terminal, `apptrol --log-level debug` overrides it without changing the file. |
| `outputs` | list | `["journald"]` | Where logs go: `"journald"`, `"file"`, or both. |

### `[log.journald]`

| Key | Type | Default | Description |
|---|---|---|---|
| `format` | string | `"text"` | `text` or `logfmt`. |

Under systemd, each line carries its severity, so `journalctl --user -u apptrol -p warning`
shows only warnings and errors. Started from a terminal, this output prints coloured text
to the terminal instead.

How to read the log lines is explained in
[Reading Apptrol's logs](logging.md).
Every attribute and error type is in [Log attributes](log-attributes.md).

### `[log.file]`

| Key | Type | Default | Description |
|---|---|---|---|
| `path` | string | `"~/.local/state/apptrol/apptrol.log"` | Log file. `~` is expanded. The directory is created if missing. |
| `format` | string | `"json"` | `text`, `json` or `logfmt`. |
| `max_size` | string | `"10MB"` | Rotate when the file reaches this size (`KB`, `MB`, `GB`). |
| `max_files` | integer | `5` | Number of rotated files to keep. |

When file output is enabled, choose a path separate from your configuration file
(including any path selected with `--config`) and `$XDG_STATE_HOME/apptrol/state.json`
(default `~/.local/state/apptrol/state.json`). A link to either file also conflicts, and
so does a configuration or state file that rotation could rename or remove: one in the
log's folder named like its numbered files (`apptrol.log.1` to `apptrol.log.100`), one
inside a folder with such a name, or one linked to such a name.
`apptrol check` reports the conflict, and a rejected reload keeps the previous settings.

**Logging to `/var/log`.** Apptrol runs as your user, and normal users cannot write to
`/var/log`. To use it, create a directory owned by your user once:

```bash
sudo install -d -o "$USER" -g "$USER" -m 0750 /var/log/apptrol
```

and set `path = "/var/log/apptrol/apptrol.log"`. Apptrol rotates the file itself, so no
`logrotate` rule is needed.

---

## `[apps.<id>]`, `[inputs.<id>]` and `[outputs.<id>]`

Define what a control can act on: an **app** (the sound an application plays) in
`[apps.<id>]`, an **input** (a capture device, such as a microphone) in `[inputs.<id>]`,
and an **output** (speakers or headphones) in `[outputs.<id>]`.
`<id>` is your own short name (letters, digits, `-`, `_`), used in layouts. Each one is
defined once and can be used in any layout. An id may be used in only one table, because
layouts name it without the table: `[apps.mic]` and `[inputs.mic]` together are rejected,
as are duplicates involving `[outputs]`.

```toml
[apps.spotify]
name  = "Spotify"
match = ["spotify"]

[inputs.mic]
name  = "Microphone"
match = ["Headset"]

[outputs.main]
name   = "Main volume"
device = "default"

[outputs.speakers]
name  = "Speakers"
match = ["Test speaker"]
```

| Key | Type | Default | Description |
|---|---|---|---|
| `name` | string | the id | Display name, used in logs and in the on-screen feedback (and later in `apptrol setup`). |
| `match` | list of strings | — | Required for apps; for inputs and outputs, choose either this or `device`. A nonempty list of case-insensitive name fragments. See below. |
| `device` | string | — | Outputs (since v0.3.0) and inputs (unreleased) only. `"default"` selects the audio server's default device of that kind; no other value is accepted. Set exactly one of `match` and `device`. |
| `player` | list of strings | — | Unreleased. `[outputs]` with `match` only. Name fragments of the media players whose sound goes to this output; R on its column then plays and pauses them. See [An output's media player](#an-outputs-media-player-player). |
| `max_volume` | integer | `100` | Volume in percent with the control at the top, from 1 to 150. The control spans 0 to this value: with `150`, the middle is 75 %. Below 100 it works as a cap, e.g. `80` for games that are always too loud. Above 100 the audio is amplified in software and can distort; read [Hearing safety](#hearing-safety) first. |
| `talk_over_volume` | integer | `25` | `[inputs]` only. The volume in percent (0–100) that apps go down to during talk-over (see [Buttons](#layoutsnamebuttons)). Streams already at or below it stay where they are, including after talk-over ends. |

### Output selectors

```text
match = ["Test speaker"]   ──► one fixed output device
device = "default"        ──► the audio server's current default output
both or neither           ──► configuration error
```

An output accepts `name`, `max_volume`, exactly one of `match` and `device`, and, with
`match`, `player`. `device` is rejected on apps; `player` is rejected on apps and inputs.
`type` and `talk_over_volume` are rejected in `[outputs]`. Layouts can refer to an
output's id. R on an output column can be `off` (the default) or a launcher; with
`player` it can also be `play_pause`, its default then, and `[media] player` may name
the output ([below](#an-outputs-media-player-player)).

### The default input (`device = "default"`)

**Unreleased:** v0.3.0 rejects `device` on inputs; use `match` there.

```toml
[inputs.mic]
name = "Microphone"
device = "default"       # replace match, rather than adding it beside match
```

```text
default: mic A ────────────┤ mic B ├──────────────────────
control: acts on A           acts on B; saved M mute follows
volume:  kept on A           B keeps its own volume until the control moves
held M:  live on A           B muted; release and press M again to talk
```

This follows the default input chosen in the desktop's sound settings (INPUT-09,
[ADR 0038](adr/0038-default-output-follows-the-server.md)). With no default, or until
its device appears, the control acts on nothing. `match = ["default"]` only matches
that literal word in a device name or description; the `(default)` marker in
`apptrol list` is not part of either.

A switch releases the previous microphone: its volume stays, Apptrol's mute is undone,
and its new-device guard stops writing. Held M, cough and S talk-over states end on a
switch. In `hold_to_talk` the new microphone is muted until a fresh M press; cough and
talk-over work again on the new microphone with a fresh press. A saved M mute in
`mute` mode moves with the control.

If inputs select the same microphone, the first control owns it: sliders 1–8, then
knobs 1–8. Later controls save positions but write nothing; M and S do nothing there,
and M's LED is off. When the overlap ends, each fixed input gets its own position and
mute back. For 3 seconds after a microphone appears, the adapter defends the owner's
volume and mute against the server's late restore; after that, outside mutes are taken
over normally (`hold_to_talk` still decides its own mute).

Two inputs that both use `device = "default"` always collide in the same way: an earlier
control owns the default microphone whenever there is one, so the later control never
controls anything, and `apptrol check` and the log warn about it, naming both controls.

### What an output control does

A slider or knob on a fixed output (`match`) sets that output device's volume, from 0
at the bottom to its `max_volume` at the top, as for apps. The apps keep their own
volumes: PipeWire multiplies each app's volume by its output's, so the output control
turns the whole mix up or down and keeps the balance between the apps.

```text
slider7 = "speakers"   (max_volume = 100)

slider  ▕▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▁▏ bottom ──► Speakers   0 %
        ▕██████████▁▁▁▁▁▁▁▁▁▁▏ middle ──► Speakers  50 %
        ▕████████████████████▏ top    ──► Speakers 100 %

what you hear:  Spotify 80 % × Speakers 50 %  ≈ 40 %
                Firefox 60 % × Speakers 50 %  ≈ 30 %
```

- **Until you move the control**, Apptrol leaves the output's volume as it is, also
  right after starting (the control's position is not known yet). Once you have moved
  it, its position is saved, and a matching output that appears later (headphones
  plugged in, the next start) gets it at once.
- **Volume keys and the desktop's volume applet** still change the output. Apptrol does
  not turn it back; the next move of the control sets its position again.
- **All channels get the same volume**: a left/right balance set elsewhere is lost
  ([known issue](known-issues.md)).
- **Matching decides ownership.** If two targets choose the same device, the first
  control wins: sliders 1–8, then knobs 1–8. Later conflicting controls do nothing to
  that device and the log warns. Display names do not decide this.
- **M toggles the owning slider's output mute**, saved per control. An outside mute
  is taken over on sliders and knobs. Re-plug restores the mute. For 3 seconds after
  a device appears, a mute change on it is set back to the control's, so a mute the
  audio server restores late does not undo it; a change made after that is taken over.

  ```text
  plug in ─ muted ─ unmuted elsewhere ─► muted again ─┤ 3 s ├─ unmuted elsewhere ─► taken over
  ```
- **M's LED is lit while the output is muted**, with M or from outside, as on an app
  column. S stays off, and so does R unless the output has `player`.
- **Outputs have no solo**: S on an output column does nothing, and app solo never
  mutes an output. Next to app solo, it made everything too complicated
  ([ADR 0036](adr/0036-no-solo-on-outputs.md)). To listen on one output only, mute the
  others with M. R can be `off` or a launcher, or play and pause a player
  ([below](#an-outputs-media-player-player)).

  ```text
  slider6 Speakers    S ○  M ●  R ○   muted with M
  slider7 Headphones  S ○  M ○  R ○   playing
  ```

### An output's media player (`player`)

**Unreleased:** v0.3.0 does not accept `player` on outputs.

Some players send their sound into an output of their own, a virtual sink, instead of to
a sound card, while their player keeps the name of the app it stands in for. A slider on
an app (`[apps]`) then finds no stream, and a slider on the output cannot play or pause.
`player` joins both on one column: the output's `match` chooses the device for the
volume, and `player` names the media player R plays and pauses.

```toml
[outputs.player-sink]
name   = "Music"
match  = ["<sink name>"]        # the output: slider and M
player = ["<player name>"]      # the player: R plays and pauses it, its LED follows
```

```text
slider5 = "player-sink"   slider  → the output's volume
                          M5      → mutes the output
                          R5  ●   → pauses <player name>; lit while it plays
```

- **Matched like an app's `match`**: a case-insensitive part of the player's bus name,
  the name it gives itself, or its desktop ID ([How matching works](#how-matching-works)).
  `apptrol list` does not show players; with `level = "debug"`, the log names each player
  Apptrol sees and why it matched or not.
- **R works as on an app column**: `play_pause` is its default, and `off` or a launcher
  can be set ([Buttons](#buttons-on-a-column-with-an-app)). Without `player`, R stays
  `off` or a launcher.
- **Only a fixed output** (`match`) can have `player`. Anything can play over the
  default output, so on `device = "default"` it is rejected; in `[apps]` (their `match`
  already finds the player) and in `[inputs]` (no players) too.
- **The first control gets the player**, sliders 1–8, then knobs 1–8, if an app's
  `match` or another output's `player` also fits it. The log line `media player matched`
  names the one that got it.
- **Another control owns the device?** When two outputs match the same device, the
  first control owns it and the later one's M does nothing; its R still plays and pauses
  its own players, because R never changes the device.
- **`[media] player`** may name such an output, on a control or not; the media keys then
  follow its players ([`[media]`](#media)).

### The default output (`device = "default"`)

An output with `device = "default"` acts on the output your system uses right now, as
the audio server reports it, and moves with it at once when you pick another output in
the desktop's sound settings or plug in headphones that become the default. It works
on any desktop with PipeWire or PulseAudio. `apptrol list` marks that output with `*`.

```toml
[outputs.main]
name   = "Main volume"
device = "default"

[layouts.default]
slider1 = "main"
```

```text
speakers default ────────┤ you pick headphones ├──────── headphones default
slider1 sets the speakers  speakers: keep their volume,   headphones: keep their own volume
                           unmuted if slider1 muted them   until slider1 moves; slider1's
                                                           mute applies at once
```

- **The new default keeps its own volume until you move the control.** Apptrol never
  puts the speakers' level on your headphones by itself. Moving the control sets its
  position at once, though: a slider left at the top for the speakers sets the
  headphones to the top the moment you touch it, so turn it down first.
- **For the same reason, the default output gets the control's saved position only
  from a move**, never at startup: after a restart it keeps its volume until you move
  the control.
- **M, mute and the mute key move with the control.** The control's mute applies to
  each new default; the keyboard's mute key mutes the default output, and M's LED
  follows.
- **Without a default output** (none reported), the control does nothing until there
  is one, and the log says so.
- **R never changes the default output**, and nothing in Apptrol does.

**The default can be the same device as a fixed output.** That is allowed. The first
control owns the device, as for two fixed outputs: sliders 1–8, then knobs 1–8. The
other one does nothing while they share it (M does not change its saved mute, a move
only saves its position, M's LED is off), and the log says so at info. It gets the
device back, with its own position and mute, when the default moves away.

```toml
[outputs.main]
device = "default"        # slider1

[outputs.headphones]
match = ["Headphones"]    # knob1
```

```text
speakers default ────────┤ headphones default ├────────┤ speakers default
slider1 → speakers         slider1 → headphones          slider1 → speakers
knob1   → headphones       knob1 does nothing            knob1 → headphones (its position)
```

Put the main volume on an earlier control than your fixed outputs if it should always
work; on a later one, it does nothing while the default is a device an earlier control
holds.

Two outputs that both use `device = "default"` are not this case: they want the same
device whenever there is one, so the later control never controls anything, and
`apptrol check` and the log warn about it, naming both controls.

Read [Hearing safety](#hearing-safety) before you put your speakers or headphones on a
control: the first move sets their volume at once.

### The old form with `type`

Up to version 0.2, an input was an `[apps.<id>]` entry with `type = "input"`. Until
version 1.0 Apptrol still reads it, and `type = "app"` too, but warns at every load and in
`apptrol check`, naming the table to move the entry to:

```
warning: apps.mic: type = "input" is the old form; move it to [inputs.mic]
```

To fix it, rename the table and delete the `type` line:

```
before                          after
[apps.mic]                      [inputs.mic]
name  = "Microphone"     ──►    name  = "Microphone"
type  = "input"                 match = ["Headset"]
match = ["Headset"]
```

For `type = "app"`, delete the line. Any other `type`, and `type` in `[inputs]` or
`[outputs]`, is rejected. Version 1.0 will no longer read the old form.

### Hearing safety

Apptrol sets volumes the moment a control moves. Keep this in mind before you raise
`max_volume`:

- **An output's volume is the last software level before the speakers or headphones.**
  Its `max_volume` limit needs particular care: no later app volume limits it.
- **Above 100 % the sound is amplified in software**, past the level the app or device
  normally reaches. Loud sound, above all on headphones, can damage your hearing.
- **The first move of a control sets its volume at once** (the controller has priority).
  If a slider sits at the top while the volume was turned down elsewhere, touching it
  jumps straight to its full level.
- **With `device = "default"`, one control serves every output.** After switching from
  speakers to headphones, the headphones keep their own volume, but the slider still
  sits where the speakers needed it; touching it sets that level on the headphones.
- **We recommend `max_volume` of 100 or less.** Use values above 100 only for a quiet
  source, and keep the slider low until you have heard the result.

You are responsible for the volumes you set. Apptrol is provided "as is", without
warranty of any kind ([LICENSE](https://github.com/Dzobash/apptrol/blob/main/LICENSE)).

### How matching works

- **Apps** — a playback stream belongs to the app if any fragment is found in its
  application name (`application.name`) or program name (`application.process.binary`).
  All matching streams are controlled together, so a browser with three playing tabs is
  one app. A match list can also cover several programs, e.g. `["vivaldi", "firefox"]`.
  Apptrol keeps the volume and mute it set against late audio server restores for
  the first 3 seconds after a stream appears. If a reload or a change to the
  stream's name or program ends its assignment, that protection ends immediately.
  A stream moved to a control whose position is unknown keeps its current volume.
- **Media players** (for R and the media keys) belong to an app the same way, or to an
  output by its `player` list ([An output's media player](#an-outputs-media-player-player)): a fragment
  found in the player's bus name (without `org.mpris.MediaPlayer2.` and `.instance…`), the
  name it gives itself, or its desktop ID. With `level = "debug"` the log shows every
  player and why it matched or not. Chromium-based apps often call their player
  `chromium`, so `"chromium"` in a match list catches every one of them (Chrome, but also
  e.g. Wavebox or Electron apps); `"chrome"` matches only Chrome, by its name. Players on
  other devices (KDE Connect) are never matched.
- **Inputs and fixed outputs** — a case-insensitive part of the device's name or
  description. If several devices match, the first by name is used and a warning is
  logged; use the full name when a short part fits several devices. The device chosen
  is kept while it still matches, even when another one that comes first appears.
- **Monitors** (`<output>.monitor`) record what an output plays. They are never matched
  as inputs or outputs. A device match fragment ending in `.monitor` (case-insensitive)
  gets a warning at every configuration load and in `apptrol check`; the configuration
  stays valid. Use the output's name without `.monitor` to select that output.

### Finding an app's name

An app's `match` looks at the names its **audio** reports, not at the name in the menu
or the window title. Often they are the same, but not always, games especially:

```text
you see          its audio reports                         a match that works
Spotify          NAME Spotify                              "spotify" (case does not matter)
Example Game     NAME Example Game.exe                     "Example Game"
Example Game 2   NAME ExampleGame2                         "ExampleGame", not "Example Game 2"
Example Quest    NAME FMOD Ex App, BINARY ExampleQuest.exe "ExampleQuest"
```

So don't guess the name, copy it: start the app, let it play a sound, run
`apptrol list` (or, in the unreleased development version, `apptrol list playing`,
which prints only this section, LAUNCH-16),
and put a part of its NAME or BINARY into `match`. Avoid parts that many
apps share: every game through Proton or Wine has the BINARY `wine64-preloader`, and
`FMOD Ex App` is an audio engine used by many games, not one game's name.

`apptrol list apps` shows something else: the desktop IDs a launcher needs
(`app = "…"`). An app's desktop ID and the names its audio reports can differ.

### Finding device names

Use `apptrol list` for device names and descriptions of inputs and outputs; `*` marks
the output the system uses right now. `apptrol list outputs` and `apptrol list inputs`
print only that section, `apptrol list playing` only the playing apps (LAUNCH-16).
These section-specific commands are unreleased; v0.3.0 uses `apptrol list`.
Without Apptrol, the audio server also lists the
names:

```bash
pactl list short sources  # inputs, including monitors: skip names ending in .monitor
pactl list short sinks    # outputs
```

Copy a device's full name into `match` when a shorter fragment is ambiguous. These names
come from the audio server, so no desktop-specific setting is needed.

### When several devices have the same description

Some audio interfaces offer several inputs that all carry the same description. A mixer
like the GoXLR Mini, for example, can show up as three capture devices, all described as
"USB Mixer" below. A match on `"Mixer"` then catches all three; Apptrol uses the first
one (by name) and logs a warning:

```
WARN several input devices match; using the first. Make the match more specific: …
```

Every device also has a **unique name**. `apptrol list` shows it in the NAME column:

```
Input devices. Put part of DESCRIPTION or NAME into an input's match list:
  DESCRIPTION  NAME                                                    VOLUME  CONTROL
  USB Mixer    alsa_input.usb-Vendor_USB_Mixer-00.HiFi__Mic__source    100%    slider8 (Microphone)
  USB Mixer    alsa_input.usb-Vendor_USB_Mixer-00.HiFi__Line1__source  100%    -
  USB Mixer    alsa_input.usb-Vendor_USB_Mixer-00.HiFi__Line2__source  100%    -
```

Put the part of the name that tells them apart into `match`:

```toml
[inputs.mic]
name  = "Microphone"
match = ["USB_Mixer-00.HiFi__Mic"]
```

To find out which input is your microphone, assign one, speak, and move its slider:
you hear the level change (or watch it in your desktop's volume settings). The same
approach works for apps: if two programs report the same name, use the BINARY column.

**One app per stream.** A stream (or input device) is controlled by only one app. If the
match lists of two apps in the layout both catch it, it goes to the app on the first
control, in the order slider1 to slider8, then knob1 to knob8; the other app's control does
nothing for it. `apptrol check` and the log warn when two match lists overlap in this way
(one fragment contains the other, such as `"fire"` and `"firefox"`).

**Two controls that follow the default device always collide.** Two outputs, or two inputs,
that both set `device = "default"` want the same device whenever the audio server has one,
and an earlier control owns it (in the order slider1–slider8, then knob1–knob8), so the
later control never controls anything. `apptrol check` and the log warn about that too,
naming both controls. A default and a fixed target may still share a device; the sections
on the default input and the default output above say how that behaves.

Run `apptrol list` to see the exact names of everything that is currently playing, every
input and every output device, and which control each one is on.

A browser is always **one** app: all tabs share the browser's stream name, so YouTube in one
tab cannot be controlled separately from another tab.

---

## `[layouts.<name>]`

Assigns apps, inputs and outputs to controls. Phase 1 uses only `[layouts.default]`;
other layouts are accepted and ignored until Phase 2.

| Key | Value | Description |
|---|---|---|
| `slider1` … `slider8` | app, input or output id | Sliders, left to right. The S and M buttons in the same column act on this target (on an output column only M; S does nothing, [ADR 0036](adr/0036-no-solo-on-outputs.md)). |
| `knob1` … `knob8` | app, input or output id | Knobs, left to right. Volume only. |

Rules checked on load:

- Every value must be an id defined in `[apps]`, `[inputs]` or `[outputs]`.
- A target may be assigned to only one control per layout.
- Unassigned controls do nothing.
- Apps whose match lists overlap get a warning (see "One app per stream" above).
- Two controls of one kind that both follow the default device get a warning too (see
  "One app per stream" above).

## `[layouts.<name>.buttons]`

What the buttons do in this layout. Every button has a default; set only the ones you
want to change. A value is either a **mode** or a **launcher** that starts an app.

```toml
[layouts.default.buttons]
m8     = { mode = "hold_to_talk", talk_over = true }   # hold M8: mic live, music down
s8     = { mode = "talk_over" }                        # hold S8: music down only
r3     = { app = "discord", if_running = "skip" }      # R3 opens Discord unless it runs
record = { app = "com.obsproject.Studio" }             # ● starts OBS
```

### Buttons on a column with an app

| Button | Default | Can be |
|---|---|---|
| `s1` … `s8` | solo | — (always solo) |
| `m1` … `m8` | mute | — (always mute) |
| `r1` … `r8` | `play_pause` | `play_pause` (play or pause this app), `off`, or a launcher |

R on an output column with `player` works the same way, for the output's players
([An output's media player](#an-outputs-media-player-player)).

**When the app matches several players**, `play_pause` pauses all of them but resumes
only one, the one that played most recently (MEDIA-07). This happens when `match` names
several programs, e.g. two browsers, or one with several windows that each show up as a
player:

```text
match = ["chrome", "vivaldi"]      both play a video
R1  →  Chrome paused, Vivaldi paused
R1  →  Chrome plays again (it played last); Vivaldi stays paused
```

To pause and resume each one on its own, give each program its own app and column.
Two tabs of one browser are a different case: the browser shows only one of them as a
player, so R pauses only that tab ([known issues](known-issues.md)).

### Buttons on a column with an input (microphone)

| Button | Default | Can be |
|---|---|---|
| `m1` … `m8` | `mute` | `mute`: press to mute, press again to go live. Use it as a push-to-talk toggle. <br> `hold_to_talk`: live only while you hold M, muted otherwise (also while Apptrol is stopped). <br> Add `talk_over = true` to turn the other apps down while the microphone is live through M. |
| `s1` … `s8` | `cough` (`off` with `hold_to_talk`) | `cough`: muted while you hold S. <br> `talk_over`: other apps go down while you hold S; the microphone stays as it is. <br> `off` |
| `r1` … `r8` | `off` | `off`, or a launcher |

The S and R LEDs of an input column stay lit, so you can see which column is the
microphone; the M LED is lit while the microphone is live.

**Talk-over** turns every app stream of the layout down to the input's `talk_over_volume`
(default 25 %), never up. A stream already at or below that level stays where it is both
during and after talk-over, and two streams of the same app can return to different
levels. When talk-over ends, each stream it turned down returns to the volume it had
before talk-over started (or to its control's position if its earlier level was unknown
or it appeared during talk-over). A volume changed outside Apptrol during talk-over is
not reverted. An app whose control you have not moved yet is muted instead, because
Apptrol does not know its volume. Moving a control during talk-over wins: its position is capped at the talk-over volume
while talk-over is active and applied in full when talk-over ends. An app may stay at
the talk-over level if the audio server restarts during talk-over, or if a configuration
reload removes the app or moves it to another control during talk-over. To restore it,
move its control, or set its volume on the desktop if it no longer has one.

### Marker Set

**Unreleased:** v0.3.0 rejects any `mode` on `marker_set` (`show_player` and `off` included); Marker Set did nothing there unless set up as a launcher.

Marker Set shows which player the media keys control. The R LED of that player's
slider blinks three times if R is in `play_pause`. Otherwise the ▶ LED blinks, for
example if the player matches a knob, has no control, or its R is off or a launcher.
The answer lasts up to 1.2 seconds. Pressing again restarts it, and afterward the LED
returns to its current playback state.

Marker Set also answers while the screen is locked, inactive or unknown. It never
sends a playback command. If the media keys have no player, the mixer records that
at debug level. With a player, the info record names the player, how it was selected
(`most_recent` or `pinned`), and the LED that answers.

```toml
[layouts.default.buttons]
# marker_set = { mode = "show_player" }   # default when unset
# marker_set = { mode = "off" }           # disable Marker Set
# marker_set = { app = "discord" }        # use Marker Set as a launcher
```

`show_player` is available only on `marker_set`. `apptrol check` lists the mode when
you set it explicitly. A Marker Set launcher follows the screen rules below.

### Launchers

`record`, `marker_set`, `marker_prev`, `marker_next` and any `r` button can start an app:

| Key | Description |
|---|---|
| `app` | A desktop ID, e.g. `"com.obsproject.Studio"` or `"firefox_firefox"` (`apptrol list apps` shows them). |
| `command` | A program and its arguments, run without a shell: `["konsole", "-e", "htop"]`. Use `["sh", "-c", "…"]` for pipes. |
| `if_running` | `"start"` (default): start it on every press. `"skip"`: not if it already runs, and not if Apptrol cannot tell (systemd or the process list could not be read); the log then has a warning. |
| `when_locked` | `false` (default): the button starts nothing while the screen is locked. `true`: it does, for anyone at the controller; see below. |
| `name` | Unreleased. Optional. The label this launcher's on-screen feedback shows instead of the default label; see below. Shown text only: it changes nothing about how the launcher runs or is matched. |

Set `app` or `command`, not both.

**Unreleased:** v0.3.0 does not accept `name` on launcher buttons. A launcher's
`name` labels its on-screen feedback (OSD-06,
[ADR 0052](adr/0052-on-screen-display.md)). Without it, the default label applies: an
`app` launcher shows the app's name from its desktop file, a `command` launcher the
program's file name (the last part of `command[0]`, never the folder or the
arguments), or "Command started" when the program is a wrapper (OSD-08). Only an omitted
`name` uses that default. An explicitly empty or whitespace-only `name`, like one with a line
break (also at its end), is an override that cannot be shown: it gives a text without any name
(`Launcher started`), never the default label. The log and `apptrol check` then warn about
the button, and the configuration still works. An app whose own name looks like a path or
a command line gets that text too. Apptrol can miss some, for example `ssh example.com`,
so set `name` to choose the text yourself. While the
screen is locked, inactive or unknown, no name is shown; the feedback keeps generic
text (OSD-09).

```toml
[layouts.default.buttons]
record = { app = "com.obsproject.Studio", name = "OBS" }
r3     = { app = "discord", if_running = "skip", name = "Chat" }
```

**When a desktop file breaks** — a dangling symlink, or a file larger than the 4 MiB
read cap — the app counts as not installed. `apptrol list apps` and `apptrol check`
print one line per skipped file on stderr, `warning: skipped <file>: <reason>`,
leaving what they print on stdout unchanged; Apptrol itself logs the
`desktop file could not be read` warning wherever it reads the installed apps: at
startup and on a reload for every rejected file, and when a launcher button is
pressed only about the pressed app's own desktop file, where the warning explains
the `app could not be started` record that follows. A button with `command` instead
of `app` never reads desktop files.

**At the lock screen** launchers start nothing: the lock screen does not stop the
controller, and an app or command started there runs unseen, by whoever pressed the
button. Everything else (sliders, knobs, M, S, the media keys, the microphone buttons)
keeps working. Every button pressed while the screen is locked is written to the log as a
warning, so you can see afterwards what was touched:

```text
WARN button pressed while the screen is locked apptrol.component=mixer apptrol.button=M2 apptrol.screen.state=locked
```

For a launcher that is useful while you are away, such as a script that turns the lights
off, set `when_locked = true` on that button only:

```toml
record = { command = ["~/bin/lights-off"], when_locked = true }
```

Each such button is a warning on every configuration load and in `apptrol check`, and
each of its presses at the lock screen is a warning in the log. When Apptrol cannot tell
whether the screen is locked (see [Known issues](known-issues.md#the-lock-screen)), no launcher starts,
`when_locked` or not.

**How `"skip"` knows an app runs:** when you press the button, Apptrol looks for a running
systemd unit with the app's desktop ID in its name (apps started from the menu, by
Apptrol, Flatpak and Snap apps all have one), then for a process of yours with the app's
program name (apps started from a terminal). Two exceptions:

- **Steam games** (`steam steam://rungameid/…`) are always passed to Steam, which never
  starts a running game twice. Steam itself can stay in a game's unit after the game has
  ended, so a unit says nothing about the game.
- **Apps started through a wrapper** (`flatpak`, `sh`, `env`, `python`, …) are only looked
  for by their unit: the wrapper's name does not say which app runs.

An app whose wrapper hides its program name can still be missed and start twice. With
`level = "debug"`, the log says what was checked.

Each app runs in a systemd unit of its own, `app-apptrol-<desktop ID>@<random>.service`:
it is not a child of Apptrol and keeps running when Apptrol stops or restarts.
`journalctl --user -u 'app-apptrol-*'` shows what an app printed. The Record LED flashes
briefly on a press. Apps that need root (e.g. Synaptic) work through their desktop ID:
they ask for your password in a dialog.

### A button as a key or shortcut

To your desktop, the controller is not a keyboard. It sends MIDI messages through ALSA,
Linux's sound system, and only Apptrol reads them. Keyboard shortcuts and apps that wait
for a key never see a button press. A launcher can still do what a key would do, in three
ways:

```toml
[layouts.default.buttons]
# A desktop shortcut, called by its name (KDE): no fake key press needed
marker_set = { command = ["qdbus6", "org.kde.kglobalaccel", "/component/kwin",
                          "invokeShortcut", "Overview"] }
# A key press (here Ctrl+T) through ydotool
r6 = { command = ["ydotool", "key", "29:1", "20:1", "20:0", "29:0"] }
# An app's own command-line switch, e.g. voice typing with Handy
r8 = { command = ["handy", "--toggle-transcription"] }
```

- **Prefer a shortcut's name or an app's own switch** over a fake key press. They do not
  depend on your keyboard layout or on which window is in front. On KDE,
  `qdbus6 org.kde.kglobalaccel /component/kwin shortcutNames` lists the names; other
  programs have their own `/component/…`. Some systems call the tool `qdbus` or
  `qdbus-qt6`.
- **ydotool** works on Wayland and X11, but only while its service `ydotoold` runs and is
  allowed to use `/dev/uinput`; see ydotool's own guide. The numbers are Linux key codes
  (29 = left Ctrl, 20 = T; `:1` presses, `:0` releases).
- **One press, one command.** A launcher runs when you press the button and does nothing
  when you let go, so it cannot hold a key down. Each press starts a small program, which
  is fine for shortcuts but too slow for fast repeated presses.
- Like every launcher, these do nothing while the screen is locked, unless you set
  `when_locked = true`.

**No hold-to-talk for apps.** Handy's own shortcut records while you hold a key, but it
cannot see the controller. From outside, Handy only offers "toggle": start if stopped,
stop if recording. Holding a button would need two toggles, one on press and one on
release. If a release were ever lost (the cable unplugged, Apptrol restarted, the screen
locked during the hold), Handy would keep recording with nobody holding the button. So
Apptrol offers press-to-start, press-again-to-stop only. The microphone's own
`hold_to_talk` is different: Apptrol mutes the microphone itself and keeps it muted
whenever it is not sure.

> **Your commands are your responsibility.** A `command` runs exactly what you write,
> with your user's rights. The authors accept no liability for what a command you
> configure does. The list below is a safety net against accidents, not protection.

Rules checked on load (each problem is reported on its own line):

- Unknown button names and modes are rejected.
- `m` and `s` settings need an input on that column's slider; they cannot start apps.
- `play_pause` needs an app on the column's slider, or an output with `player`.
- `show_player` is only for `marker_set`.
- `talk_over = true` is only for M buttons; `if_running` only for launchers.
- `cough` together with `hold_to_talk` is rejected: release M to mute.
- A `command` from the list of blocked commands below is rejected.

A problem makes the whole file invalid: Apptrol keeps the previous valid configuration,
or waits for a valid one at start, and logs which line and why.

### Blocked commands

Some commands are refused in a `command`, because they cannot be undone or wreck the
system. They are the ones security guides and the guardrails of AI coding agents agree
on. The check looks at the program and its arguments, after `env`, `nohup`, `pkexec` and
similar wrappers, and inside `sh -c "…"` text:

| Group | Examples | Why |
|---|---|---|
| Delete everything | `rm -rf /`, `rm -rf ~`, `rm -rf /*`, `rm -r -f $HOME`, `rm -rf ${HOME}/`, `rm -rf /home`, `rm -rf /home/<user>` | All your files are gone |
| Wipe a disk | `mkfs…`, `wipefs`, `dd … of=/dev/sda`, `… > /dev/nvme0n1` | The disk's data is destroyed |
| Fork bomb | `:(){ :\|:& };:` | Freezes the computer |
| Download and run | `curl … \| sh`, `wget -qO- … \| bash` | Runs unknown code from the internet |
| Rights on everything | `chmod -R … /`, `chown -R … /` (or `~`, `$HOME`, `/home/<user>`) | Breaks the system's security |
| Root in a terminal | `sudo …`, `su …`, `doas …` | They ask for the password in a terminal, which a launcher does not have. Use `pkexec` (it asks in a dialog) or the app's desktop ID |

Everything else is allowed, e.g. `rm -rf /tmp/cache`, `pkexec synaptic` or
`["sh", "-c", "pgrep spotify || spotify --audio-api=pulseaudio"]` (the option keeps
Spotify's volume after a track change, see [Known issues](known-issues.md#spotify-resets-its-volume-when-the-track-changes)).
The error names the group:

```text
layouts.default.buttons.r4.command: blocked: deletes all your files ("rm -rf /" or "rm -rf ~"); see "Blocked commands" in docs/config.md
```

This is not security: text inside `sh -c` can always be written so that no check
recognises it (research in 2026 found most such lists can be bypassed). It catches
copy-paste accidents. A plain command, without `sh -c`, is checked reliably, because no
shell rewrites it.

## `[media]`

| Key | Type | Default | Description |
|---|---|---|---|
| `player` | string | — | An app id from `[apps]`, or an output id from `[outputs]` that has `player` ([An output's media player](#an-outputs-media-player-player)), on a control or not; not an input, nor an output without `player`. The media keys (◀◀ ▶▶ ■ ▶) then control that app's or output's player only, and do nothing while it is not running; without it, the player that most recently started playing. |

---

## `[osd]`

**Unreleased:** v0.3.0 rejects the `[osd]` section as an unknown setting.

On-screen feedback: what Apptrol shows on screen when a control changes something —
volume, mute, solo, transport, and button and launcher results. On every desktop the
default route is the desktop notification (OSD-01,
[ADR 0052](adr/0052-on-screen-display.md)).

```toml
[osd]
enabled = true     # ordinary on-screen feedback on/off
```

| Key | Type | Default | Description |
|---|---|---|---|
| `enabled` | boolean | `true` | `false` switches off the ordinary feedback only — volume, mute, solo, transport, button and launcher results. Problem notifications for an unreachable audio server (LED-12), failing controller LED output (LED-13), a rejected reload, no valid configuration, and an unplugged controller are never switched off (OSD-05, OSD-20). The audio warning and the LED write-fault warning each have a notification of their own; a rejected reload, no valid configuration and an unplugged controller share one, which shows the most important of them. |

A change of `enabled` works on the next reload, without a restart. Examples of what is
shown:

| You do | On screen | While the screen is locked |
|---|---|---|
| move a slider or knob | `Spotify: 40 %` | `Volume: 40 %` |
| press M | `Spotify: muted`, then `Spotify: unmuted` | `Muted`, `Unmuted` |
| mute a microphone | `Microphone: muting…` | `Muting…` |
| press S | `Solo: Spotify`, then `Solo off` | `Solo on`, `Solo off` |
| press R or ▶ | `Spotify: paused`, once the player says so (answer window below) | `Player: paused` |
| press a launcher | `Starting OBS` | `Launcher blocked`, or `Launcher started` with `when_locked` |

For Play and Pause, the answer window starts when Apptrol's D-Bus call that sends the
command returns. It includes that starting moment and ends two seconds later, excluding
that exact final moment. A player report received in this window answers even if Apptrol
processes it later.

A microphone shows `muting…` and not `muted`, because Apptrol cannot yet confirm that it
is silent (OSD-15). An app without a stream shows `muting…` too: there is nothing yet that
could be muted. During talk-over a slider shows the lowered percentage. A button without a
function shows nothing.

---

## Reserved sections *(later)*

| Section | Phase | Purpose |
|---|---|---|
| `[layouts.<name>]` switch options | 2 | Behaviour on layout switch, fixed values, per-control overrides. |
