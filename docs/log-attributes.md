# Log attributes

Every attribute and error type Apptrol writes. How to find and collect the logs is in
[Reading Apptrol's logs](logging.md).

## All attributes

Names follow the [OpenTelemetry semantic conventions](https://opentelemetry.io/docs/concepts/semantic-conventions/),
a common standard for log and monitoring data: where the standard has a name, Apptrol uses
it; everything else starts with `apptrol.`. The reasons are in
[ADR 0016](adr/0016-log-records-follow-opentelemetry.md).

From the OpenTelemetry conventions:

| Attribute | Meaning |
|---|---|
| `error.type` | The kind of error, see [Errors](#errors) |
| `exception.message` | The error's details |
| `file.path` | A file Apptrol reads or writes |
| `url.full` | A link to help |
| `service.name` | `apptrol` (on the start line) |
| `service.version` | Apptrol's version (on the start line) |
| `process.executable.name` | The program behind a stream, if the app reports it |

Apptrol's own:

| Attribute | Meaning |
|---|---|
| `apptrol.component` | Which part of Apptrol wrote the line |
| `apptrol.layout` | The active layout (`default`) |
| `apptrol.control` | A slider or knob: `slider1` … `knob8` |
| `apptrol.button` | A pressed button: `M3`, `S1`, `R2`, or a transport button such as `cycle`; on `the launcher's name cannot be shown on screen; a text without a name is shown instead` (warning at load), the button with that `name` |
| `apptrol.app.id` | The id of an app, input or output in the configuration (`[apps.<id>]`, `[inputs.<id>]`, `[outputs.<id>]`); also on the `config_invalid` record of an id defined in two tables, or of a `type` in `[apps]` that is not valid |
| `apptrol.app.name` | The app's `name` in the configuration |
| `apptrol.app.type` | `app`, `input` or `output` |
| `apptrol.app.match` | The target's `match` list; on a monitor warning, the offending fragment only |
| `apptrol.solo.previous_control` | Where solo was before it moved |
| `apptrol.solo.previous_app` | The app solo moved away from |
| `apptrol.solo.app_state` | `paused` when a matching stream or player exists but playback is idle, `not_running` when neither was reported (SOLO-08, ADR 0051) |
| `apptrol.solo.player_evidence` | `no matching player reported` on the `not_running` solo info record. The desktop adapter can still discover a player later. |
| `apptrol.problem` | A problem the controller's LEDs show with a running light: `config_invalid` (no valid configuration) or `audio_server_lost` (no audio server for 2 s), on the `problem pattern …` records. They follow the column LEDs' wanted picture, also while no controller is connected or the controller is released (LED-12, ADR 0051) |
| `apptrol.led_pattern` | The running light of a problem: `running_light_smr` (S, M and R) or `running_light_mr` (M and R); on `problem pattern not visible`, the pattern that covers it (LED-12, ADR 0051) |
| `apptrol.volume_percent` | A volume, in percent (100 = normal) |
| `apptrol.wanted_percent` | The volume Apptrol set, when PipeWire changed it back |
| `apptrol.muted` | A mute state |
| `apptrol.wanted_muted` | The mute state Apptrol set, when PipeWire changed it back |
| `apptrol.action` | A change that could not be made, or an ownership answer the audio adapter ignored (`KeepOutput`, `ReleaseOutput`, `KeepDevice`, `ReleaseDevice`) |
| `apptrol.led` | An LED, e.g. `S1` |
| `apptrol.stream.id` | PipeWire's number for a playing stream |
| `apptrol.stream.app_name` | The name the app gives its stream (what `match` compares) |
| `apptrol.stream.corked` | Whether the app has paused the stream (`true`) or it plays (`false`) |
| `apptrol.device.name` | An input or output device's unique name (what `match` compares, with the description) |
| `apptrol.device.description` | An input or output device's readable name |
| `apptrol.device.matches` | All input or output devices that match |
| `apptrol.device.selected_by` | How an input or output device was chosen: `match` (fixed) or `default` (`device = "default"`, the server's default of that kind; INPUT-09, OUT-03, ADR 0038) |
| `apptrol.device.controls` | Input or output controls on one device: owner first, then the control that yields, e.g. `slider7, knob7` (INPUT-09, OUT-04, ADR 0035, ADR 0038) |
| `apptrol.device.previous_name` | The default input or output before it changed; empty if there was none (INPUT-09, OUT-03, ADR 0038) |
| `apptrol.device.index` | The audio server's number for an output device (changes when it is added again) |
| `apptrol.audio.channels` | How many channels a device has, as read or written |
| `apptrol.audio.channel_positions` | Ordered PulseAudio channel-position codes for the accompanying output vectors (ADR 0039) |
| `apptrol.audio.channel_volumes_percent` | Output channel percentages read from the server, in position order |
| `apptrol.audio.wanted_channel_volumes_percent` | Requested output channel percentages, in position order |
| `apptrol.audio.balance.ratios` | Output channel proportions relative to the loudest channel, in position order |
| `apptrol.audio.balance.source` | Where the selected ratios came from: `server`, `remembered`, or `equal` fallback |
| `apptrol.audio.balance.reason` | Why balance was selected or retained: `snapshot`, `resync`, `new_device`, `outside_change`, `guard_read`, `zero`, `layout_changed`, `missing_cache`, `own_write`, or `consistent` (within one protocol unit of retained ratios; does not attribute the change) |
| `apptrol.audio.result` | The audio server's answer to a request: `success` or `failed` |
| `apptrol.audio.guard.state` | What the new-output guard made of a read: `restore_volume` (set again), `at_wanted_volume`, `no_volume_set` (no control set it, or it was released), `expired`, `no_guard` (not new), `identity_changed` (new, or a new name or description: the mixer decides first), `ownership_pending` (no answer for the newest reported identity yet; no guard write); for a mute change not taken over within the guard's window (#177): `restore_mute` (the other value: set again), `at_wanted_mute` (the value Apptrol set), `ownership_pending`, or `released` (no control holds the device: held, set nothing, ADR 0038) |
| `apptrol.audio.guard.remaining_ms` | Milliseconds left in the new-output guard's 3 seconds |
| `apptrol.audio.ownership.answer_generation` | The device identity an ignored `KeepOutput`, `ReleaseOutput`, `KeepDevice` or `ReleaseDevice` answered for |
| `apptrol.audio.ownership.generation` | The newest input or output identity the audio adapter reported, which the answer lost to |
| `apptrol.audio.server` | The audio server and its version |
| `apptrol.retry.delay_s` | Seconds until Apptrol tries again |
| `apptrol.controller.port` | The controller's sound card id from the configuration |
| `apptrol.controller.port_in_use` | The sound card id in use until restart |
| `apptrol.controller.device` | The controller's device file, e.g. `/dev/snd/midiC1D0` |
| `apptrol.controller.sound_cards` | The sound cards there are, when the controller is not found |
| `apptrol.controller.reason` | Why the controller disconnected, e.g. `unplugged` |
| `apptrol.controller.grace` | Why opening the controller is retried at debug, not reported as an error: `started` (Apptrol just started), `plugged_in` (just plugged in) or `taken_back` (just taken back from another user); for 5 seconds after that moment |
| `apptrol.midi.controller` | A MIDI message's controller number |
| `apptrol.midi.value` | A MIDI message's value |
| `apptrol.midi.channel` | A MIDI message's channel (1–16) |
| `apptrol.config.controls` | How many controls the configuration assigns |
| `apptrol.config.table` | The configuration table an entry belongs in: `apps` or `inputs` (on `config uses an old form`), `outputs` or `inputs` (on the `config_invalid` record of a `type` in `[apps]` that is not valid) |
| `apptrol.warning` | A warning about the configuration or the saved state |
| `apptrol.state.positions` | How many positions were restored |
| `apptrol.state.mutes` | How many mutes were restored |
| `apptrol.state.solo` | The restored solo, e.g. `slider1` |
| `apptrol.log.level` | The log level set with `--log-level` (on the start line) |
| `apptrol.log.level_source` | Where the log level comes from: `flag` (`--log-level`) or `config` (on the start line) |
| `apptrol.held.reason` | Why a held button (cough, talk-over, hold-to-talk) ended without being released: `controller_disconnected`, `controller_released` (another user came to the front), `config_changed`, `input_changed` (the microphone changed, INPUT-09, ADR 0038) or `stopping` |
| `apptrol.talk_over_percent` | The volume apps go down to during talk-over |
| `apptrol.button_mode` | What a button from the configuration does: its mode, or `launcher` (on `button configured`) |
| `apptrol.button_talk_over` | `true` when an M button also turns apps down (`talk_over = true`) |
| `apptrol.launcher.desktop_id` | The app a launcher starts |
| `apptrol.launcher.command` | The command a launcher runs |
| `apptrol.launcher.unit` | The systemd unit an app was started in, e.g. `app-apptrol-discord@1a2b3c4d.service` (`journalctl --user -u <unit>` shows the app's output) |
| `apptrol.launcher.running_found_by` | With `if_running = "skip"`: how a running app was found, `unit` or `process` |
| `apptrol.launcher.running_unit` | The unit a running app was found in |
| `apptrol.launcher.checked` | What was looked at when checking whether an app runs: with `app not running` (debug), and with the warnings `a check whether the app runs failed` and `could not tell whether the app runs; not started` |
| `apptrol.desktop.bus_address` | The session bus Apptrol connected to |
| `apptrol.desktop.players` | How many media players were found on connecting |
| `apptrol.player.bus_name` | A media player's name on the bus, e.g. `org.mpris.MediaPlayer2.spotify` |
| `apptrol.player.identity` | The name a media player gives itself, e.g. `Spotify` |
| `apptrol.player.desktop_entry` | The player's desktop ID, if it reports one |
| `apptrol.player.status` | `Playing`, `Paused` or `Stopped` |
| `apptrol.player.matched_by` | What made a media player belong to an app, or to an output by its `player` list (MEDIA-12): `bus_name`, `identity` or `desktop_entry` |
| `apptrol.player.ignored_reason` | Why a media player is never used: `other_device` (e.g. a phone through KDE Connect), `proxy` (`playerctld`) or `duplicate` (`plasma-browser-integration`) |
| `apptrol.player.command` | `Play`, `Pause`, `Stop`, `Next` or `Previous`, sent to a media player |
| `apptrol.player.selection` | How the media keys chose their player: `most_recent`, or `pinned` with `[media] player` |
| `apptrol.player.owner_old` | On `media player name change already seen; skipped` and `media player name change not sent by the bus; ignored` (debug): the owner the change names as former, a connection's unique name such as `:1.7` (`""` for none); on `media player wait ended; its name has another owner now`: the owner the wait was for (#278) |
| `apptrol.player.owner_new` | On `media player name change already seen; skipped` and `media player name change not sent by the bus; ignored`: the owner the change names as new (`""` for none); on `media player not published; its name has another owner now` (debug) it has two sources: after a player's read, the owner the bus answered (`""` for none); at the startup scan, the new owner named by the first queued name change that applies to the name — a later queued change can move it again (e.g. `A → B → A` logs `B`, and the name is then published on `A` when the queue is handled) (#277, #278) |
| `apptrol.player.owner_known` | The owner Apptrol knows for the player name, from the startup scan or the last change it applied (`""` for none); a change that arrived before the scan's answer, or that does not start from this owner, is skipped. On `media player not published; its name has another owner now` and `media player owner check failed; publishing it` (debug): the owner whose player was just read (#277, #278) |
| `apptrol.osd.event` | What an on-screen event is about: `volume`, `mute`, `solo`, `transport`, `launcher`, `menu` or `problem` (a warning) |
| `apptrol.osd.value` | The percentage it showed |
| `apptrol.osd.notification_id` | The notification service's number for a notification that closed |
| `apptrol.osd.close_reason` | Why a notification closed: `expired`, `dismissed` (by you), `closed` (by a program) or `undefined` |
| `apptrol.osd.dropped` | How many log records about on-screen events were left out, because writing the log took too long (warning, `on-screen log records dropped`) |
| `apptrol.tray.level` | The tray icon's level on `tray icon level changed` (info): `ok`, `warning` or `problem`; the record is written only when the level changes, never for the first level at startup nor when a second condition joins the same level (TRAY-07, ADR 0053) |
| `apptrol.tray.reason` | The first current tray condition on that record, the same condition the icon's title names: `audio_outage`, `no_config`, `controller_missing`, `led_output_failing` or `reload_rejected`, or `none` when the level is `ok` (ADR 0053, ADR 0054) |
| `apptrol.session.bus_address` | The system bus Apptrol connected to, to learn when the computer wakes up and whether the screen is locked |
| `apptrol.session.resend` | After a wake-up, which repeat of sending every LED this is: `1`, `2` or `3` (0.5, 2 and 5 seconds after waking up; debug) |
| `apptrol.session.id` | logind's id of your graphical login session, whose lock state Apptrol follows; on `apptrol.seat.front` records, the session in front |
| `apptrol.controller.at_login_screen` | `[controller] at_login_screen`: `keep` (the login screen changes nothing: the controller stays with whoever had it) or `release` (it belongs to nobody there) |
| `apptrol.status` | The text of the Status line that `systemctl --user status apptrol` shows, as Apptrol sent it: the version first, then the state and any active solo (including `not playing` when neither a matched uncorked stream nor a matched MPRIS player reports playback) |
| `apptrol.seat.front` | Whose session is in front of the computer: `this_user`; `other_user` (Apptrol lets go of the controller); `login_screen` (kept or let go, as `[controller] at_login_screen` says); `nobody`; `unknown` (it cannot be told: the controller is held as before) |
| `apptrol.screen.state` | `unlocked`; `locked`; `inactive` (another user's session is in front); `unknown` (it cannot be told). Launchers start apps only when `unlocked`, or with `when_locked` also when `locked` or `inactive`; the media buttons and R send nothing when `inactive` |
| `apptrol.screen.reason` | Why the state is `unknown`: `no_system_bus`, `system_bus_lost`, `no_graphical_session` (e.g. logged in only over SSH) or `unreadable` |

## Errors

| `error.type` | Meaning |
|---|---|
| `config_invalid` | The configuration has a problem; `exception.message` names the setting. |
| `config_unreadable` | The configuration file cannot be read (permissions?). |
| `config_removed` | The configuration file was deleted; Apptrol keeps the current settings. |
| `example_not_created` | On first start, the example configuration could not be written. |
| `log_setup_failed` | A log output could not be set up (for example the log file's folder). |
| `state_unreadable` | The saved state is damaged; Apptrol starts without it. |
| `state_not_saved` | The state could not be written. |
| `audio_server_unreachable` | PipeWire (`pipewire-pulse`) is not running or not reachable. |
| `audio_connection_lost` | The connection to PipeWire broke, or PipeWire stopped answering (four resyncs in a row timed out); Apptrol reconnects by itself. The first loss of an outage is logged at ERROR as `lost the connection to the audio server; reconnecting`; after that, every further loss is logged at DEBUG as `audio server connection lost again; reconnecting`, with `apptrol.retry.delay_s`, until a session has stayed up for `stableAfter` (5 s) after its initial snapshot, which resets the reconnect wait to 500 ms and makes the next loss an ERROR again (SVC-04, #339). |
| `audio_request_timed_out` | A read after the initial snapshot exceeded `requestTimeout` (2 s). The connection stays up, unless four resyncs in a row time out: then the server counts as lost (`audio_connection_lost`). The first failure logs at WARN as `audio server request timed out; scheduling resync` with `apptrol.retry.delay_s`. Repeated timeouts log at DEBUG until 5 s pass without another failure after a successful resync. For a timed-out `Apply` write the service logs `audio_change_failed` at WARN and the adapter logs `audio write timed out; scheduling resync` at DEBUG. Writes rejected during backoff log `ErrNotConnected` at DEBUG (SVC-04, #339). |
| `audio_change_failed` | PipeWire refused a volume or mute change, or did not answer in time. During event handling or resync a server refusal or inconsistent output layout also schedules a resync. The first failure logs at WARN and repeats at DEBUG, sharing the suppression window with `audio_request_timed_out`. |
| `controller_busy` | Another program holds the controller; `fuser <device>` names it. |
| `controller_permission_denied` | You may not open the controller (see [Permissions](install.md#permissions)). |
| `controller_open_failed` | The controller could not be opened for another reason. |
| `led_failed` | An LED could not be set: warned once per outage by the controller adapter when writes to the controller fail (SVC-05, #258), logged per LED at debug level by the service, and warned as `microphone open rejected; LED output is failing` whenever a deliberate microphone open is rejected because M-on could not be written (LED-14, ADR 0054). |
| `desktop_bus_unreachable` | No D-Bus session bus (is a desktop session running?); media players are not available, everything else works. |
| `desktop_bus_lost` | A connection to the session bus broke. The desktop adapter reconnects by itself. The launcher reconnects when it needs systemd. The first loss of an outage is logged at ERROR as `lost the connection to the session bus; reconnecting`; after that, every further loss is logged at DEBUG as `session bus connection lost again; reconnecting`, with `apptrol.retry.delay_s`, until a session has run for `stableAfter` (5 s) after its scan, which resets the reconnect wait to 500 ms and makes the next loss an ERROR again (DESK-02, #328). |
| `media_player_unreadable` | A media player did not answer when asked for its name; it is ignored. At debug with `media player not ready; retrying`: the player owns its name, but its object, interface or `Identity` property is not there yet, and it is asked again (#254). At debug with `media player gone before it was ready`: a new read found the name without an owner; its release is still queued (#254). At debug otherwise: the bus could not say who owns a player's name, usually because the player just closed; it is skipped. At debug with `media player owner check failed; publishing it`: after a player's read, the bus answered the owner check with an error or not within 250 ms; the player is published anyway (#277, #278). At debug with `media player read failed on the session bus connection`: a property read in `add` (`Identity`, `DesktopEntry` or `PlaybackStatus`) failed on the connection itself (e.g. a failed write); the session ends so the reconnect's scan finds the player again (DESK-02, #328, #344). At debug with `media player playback status unreadable`: the `PlaybackStatus` read failed, and the player is still published without a status, until its first `PropertiesChanged` (#344). A read or owner check failing on the connection itself is not only the owner check: the owner check logs `media player skipped; its owner is unknown`, a property read logs `media player read failed on the session bus connection`, and both publish nothing and end the session (DESK-02, #328). A reply decode error, where the call itself succeeded (`Call.Err` is nil) but storing the answer failed (`Call.Store`), never ends the session; it stays with that one player (DESK-02, #328). An owner check or property read cut short because the session is ending (shutdown or a closed connection) publishes nothing and logs no record of its own: a closed connection is then logged as `desktop_bus_lost`, and a shutdown logs nothing more (DESK-02). |
| `media_command_failed` | A media player refused *Play* or *Pause*, or did not answer in time. |
| `tray_register_failed` | The tray icon could not be registered with the desktop's tray (debug, `tray icon registration failed`); `exception.message` is one of a few fixed texts. A failed discovery (the watcher match or owner question) is tried again every 30 seconds; a refused or unanswered registration only when the tray restarts or the session bus reconnects; everything else works. |
| `tray_update_failed` | A change of the tray icon could not be announced to the desktop's tray, so the tray may show an old state (debug, `tray icon update failed`); `exception.message` is a fixed text. Logged once until an announcement goes through; Apptrol tries again every 30 seconds and with every change. |
| `app_start_failed` | A launcher's app could not be started: not installed, a broken `Exec` line, a program that does not exist, or systemd refused; `exception.message` says which. |
| `running_check_failed` | With `if_running = "skip"`, a check whether the app runs failed: the user manager's units could not be listed, or the process list or one of the user's processes could not be read (LAUNCH-07, #296). Each failed check is one warning `a check whether the app runs failed`, and `exception.message` says which check failed. If no other check found the app, the app is not started and the warning `could not tell whether the app runs; not started` follows; if another check found it, the app counts as running. |
| `desktop_file_unreadable` | A `.desktop` file could not be read completely (a read error, or more than the 4 MiB read cap; lines of any length are read); the app counts as not installed and a later folder's copy does not replace it (LAUNCH-02, #260). The warning is logged wherever the installed apps are read: at startup and on a reload for every rejected file, and when a launcher button is pressed only about the pressed app's own desktop file, where it explains the following `app_start_failed` record (a `command` launcher never reads desktop files); `apptrol list apps` and `apptrol check` print it as one `warning: skipped <file>: <reason>` line per file on stderr, with control characters in the file name escaped so one line still names one file (#269). |
| `system_bus_unreachable` | No D-Bus system bus (warning). Launchers are blocked, because Apptrol cannot tell whether the screen is locked, and after the computer wakes up the LEDs are not sent again until they change; everything else works. |
| `system_bus_lost` | The connection to the system bus broke; launchers are blocked until Apptrol has reconnected by itself. The first loss of an outage is logged at WARN as `lost the connection to the system bus; reconnecting`; after that, every further loss is logged at DEBUG as `system bus connection lost again; reconnecting`, with `apptrol.retry.delay_s`, until a session has subscribed, completed its first read of the state and stayed up for `stableAfter` (5 s), which resets the reconnect wait to 500 ms and makes the next loss a WARN again. One exception: after `system_bus_unreachable` has already warned, a connection that drops before it is stable logs only at DEBUG. After every loss the screen and the seat are reported unknown before the wait, so launchers stay blocked and the controller is held as before (LAUNCH-13, ADR 0024; SVC-12, ADR 0029, #344). |
| `screen_state_unreadable` | logind did not say whether the screen is locked (warning, logged once until it can be read again or the system bus connection is lost); launchers are blocked, and Apptrol asks again every 5 seconds. |
| `seat_unreadable` | logind did not say whose session is in front of the computer (warning, logged once until it can be read again or the system bus connection is lost). Apptrol holds the controller as before, and asks again every 5 seconds. |
| `notification_daemon_missing` | No program shows desktop notifications, and none can be started (warning, `no notification daemon`, once until there is one); `exception.message` is a fixed text. Volume changes and warnings are not shown; everything else works. |
| `notification_send_failed` | A desktop notification failed, or has no answer after 2 seconds (debug, `notification not sent`). Without an answer nothing more is shown in its place until there is one. Or the session bus did not say who shows notifications, and is asked again after 30 seconds (debug, `notification service not known`). `exception.message` is one of a few fixed texts, never the bus's own. |
| `status_not_sent` | The Status line could not be sent to systemd (warning); Apptrol keeps running, and the line shows the last text that arrived. |
