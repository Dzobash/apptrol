# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- On-screen display: a desktop notification shows what a control did, such as
  `Spotify: 40 %`, `Spotify: muted`, `Solo: Spotify`, `Spotify: paused` or
  `Starting OBS`, and each new one replaces the one before. While the screen is locked it
  names no app. A warning appears when the audio server has been away for two seconds,
  and goes when it is back. A muted microphone shows `muting…` for now, because Apptrol
  cannot yet confirm that it is silent; so does an app without a stream.
  - `[osd] enabled = false` turns the feedback off; warnings stay.
  - `name` on a launcher button sets the name that is shown for it. If it cannot be shown,
    including when it is explicitly empty or whitespace-only, a text without a name appears,
    and the log and `apptrol check` warn about the button. Only an omitted `name` uses the
    default label.
  - `apptrol check` prints whether the feedback is on.
  - Play/pause feedback waits two seconds from when the D-Bus send call returns; a
    genuinely fast player report received before that call returns can be ignored for
    on-screen feedback (its LEDs and playback state still update).

  (OSD-05 to OSD-09, OSD-11 to OSD-15, OSD-17 to OSD-23, OSD-25 to OSD-28, OSD-30,
  [ADR 0052](docs/adr/0052-on-screen-display.md), #31).
- A status tray icon in the desktop's panel: a glance shows whether Apptrol is OK, has a
  warning (the controller has been missing for 5 seconds since Apptrol started or since it
  took the controller back — unplugging it while Apptrol runs warns at once — or a
  configuration reload was rejected and the previous one still runs) or a problem (the
  audio server is unreachable for 2 seconds, or no valid configuration is loaded), and the
  tooltip names every current reason. The icon needs a desktop whose panel hosts a
  StatusNotifierWatcher — GNOME needs the AppIndicator extension for it, and GNOME shows
  no tooltip for tray icons. No menu (TRAY-01, TRAY-02,
  [ADR 0053](docs/adr/0053-status-tray-icon.md), #346).
- A notification when Apptrol needs your attention: `Configuration reload rejected;
  previous configuration active`, `No valid configuration` or `Controller not connected`.
  The three share one notification, which shows the most important problem and goes when
  it is solved. If you close it, that problem stays quiet, but each new save of a
  configuration with a mistake shows it again. It also appears on a locked screen and with
  `[osd] enabled = false`, and names no app, device or file (OSD-05, OSD-17, OSD-20,
  OSD-26 to OSD-28, [ADR 0052](docs/adr/0052-on-screen-display.md), #31).
- Detected LED write-fault handling and microphone open gate: when the connected
  controller has not accepted LED writes for two seconds without a complete frame,
  `Controller LED output is failing` appears in the tray icon (Warning) and as a
  normal-urgency desktop notification, clearing once a full frame succeeds or the
  controller disconnects, is released or Apptrol stops. While the controller is connected
  and owned, every deliberate microphone open (`mode = "mute"` unmute, `hold_to_talk` M
  press, `cough` S release and configuration reloads that would open a muted microphone on
  a slider) is gated immediately on a direct M-on write ahead of the frame: if that write
  fails with a non-unplug error, the microphone stays muted (a rejected cough S release or
  reload latches a saved user mute), a warning is logged, and once the desktop warning was
  shown and gone the first rejected open repeats it once. Apptrol only knows whether the
  system accepted the write: LED mode `"Internal"`, a broken LED, or a controller that
  accepts writes and hangs give no warning and are not gated (LED-13, LED-14, OSD-31,
  TRAY-02, [ADR 0054](docs/adr/0054-led-write-fault-warning-and-tray-line.md), #371).
- Problem patterns on the controller's LEDs: a running light across S, M and R
  shows at once when no valid configuration is loaded, and a running light across
  M and R starts once an audio server outage has lasted two seconds (the missing
  configuration wins over the lost audio server, each pattern ends at once when
  its problem clears, and microphone columns are never covered) (LED-05, LED-11,
  LED-12, ADR 0051, #100).
- Marker Set blinks R three times to show the player the media keys control, or
  blinks ▶ when there is no R for that player. This is the new default for every
  configuration that does not set `marker_set`, where Marker Set did nothing before;
  `marker_set = { mode = "off" }` turns it off again. A configured Marker Set launcher
  still starts its app (MEDIA-13, ADR 0051, #103).
- S blinks when the soloed app has gone two seconds without playing and lights
  steadily again as soon as the app plays. If you solo an app that is paused or
  closed, the log says that the other apps are silent. This also applies when
  Apptrol restores a saved solo (SOLO-08, ADR 0051, #101).
- Inputs can follow the desktop's default microphone with `device = "default"`.
  Mute follows the control; volume stays with the microphone until the control moves.
  Switching microphones ends held button states, so hold-to-talk needs a fresh press.
  The first control owns overlapping input selections; late server restores on new
  microphones are defended without changing the saved mute (INPUT-09, CFG-20, #221).
- `player` on a fixed output (`[outputs.<id>]` with `match`): name fragments of the
  media players whose sound goes there, for a player that sends its sound into an
  output of its own. R on that column then plays and pauses them by default, and its
  LED follows them as on an app column; `[media] player` may name such an output.
  `player` is rejected in `[apps]`, in `[inputs]` and with `device = "default"`; a player
  that fits an app and an output goes to the first control. `apptrol check` shows the
  list (MEDIA-12, OUT-09, CFG-15,
  [ADR 0045](docs/adr/0045-a-player-list-on-outputs.md), #231).
- `apptrol list outputs`, `apptrol list inputs` and `apptrol list playing` print only
  that section of `apptrol list`, so a name for a match list can be found without
  scrolling through the whole listing. An unknown word after `list` now names the valid
  ones (#227).
- `apptrol check` and the log now warn when two controls of one kind in the layout both
  use `device = "default"` (two `[outputs]` or two `[inputs]` entries): an earlier
  control always owns the default device, so the later control never controls anything.
  The warning names both controls and ids. A default and a fixed target still overlap
  without a warning, as before (CFG-12, OUT-04, INPUT-09, #255).

### Changed
- The release-test helper checks expected volume, mute, service Status and the order of
  journal records for the selected test step (QA-14, ADR 0031).
- Text logs now use full level names: `DEBUG` and `ERROR` replace `DEBU` and
  `ERRO`. If you grep logs for `ERRO`, grep for `ERROR` instead. Filtering with
  `journalctl -p` is unchanged.
- Logging moved to `charm.land/log/v2` because the old module is deprecated.
- Building from source now needs Go 1.26 or newer, because `golang.org/x/sys` 0.49.0
  requires it; Ubuntu 26.04 ships it as `golang-go`. Release packages and binaries are
  unaffected (#222).
- The vulnerability check now runs the govulncheck pinned in the new `tools/`
  module instead of `@latest`, so Dependabot keeps the scanner current through
  pull requests, and a weekly scheduled workflow scans `main` even in weeks
  without changes (QA-01, QA-05,
  [ADR 0050](docs/adr/0050-pin-govulncheck-in-a-tools-module.md), #303).
- Release builds and local packaging targets now require GoReleaser v2.20.7,
  whose dependencies fix known vulnerabilities in those of v2.20.6. CI verifies
  snapshot checksums and checks that Debian and RPM snapshots sort before the
  matching stable packages (QA-01, NFR-05, ADR 0013, #312).
- Failed controller LED writes are retried at increasing intervals even when
  nothing else happens, and reloading the configuration sends every LED again
  (LED-10, ADR 0051).

### Documentation
- The README, the configuration reference and the example configuration now say which
  features are in the latest release (v0.3.0) and which only in the development
  version, so nobody looks for an unreleased setting in a released package (#300).
- Roadmap: new Phase 1.9, *Put Your Foot Down* (multiple devices and foot pedals,
  0.6.0); layouts move to 0.7.0, setup and tray to 0.8.0 (#245).
- Known issues: start Spotify with `--audio-api=pulseaudio` so it keeps the volume
  Apptrol sets after a track change (tested with the deb package, #67).

### Fixed
- An LED write fault that has lasted two seconds now shows its tray line and desktop
  warning even when the controller is slow to answer the retry that is already running:
  the warning is sent while that frame is still incomplete and goes only when a full
  frame succeeds, instead of being swallowed by the write that crossed the deadline. A
  write that lands together with the deadline warns nothing only when it completes the
  full frame; if another LED write follows, the frame fails, or it was a direct M-on
  write before a microphone opens, the warning is still shown (LED-13, LED-14, OSD-31,
  TRAY-02, [ADR 0054](docs/adr/0054-led-write-fault-warning-and-tray-line.md), #371).
- While the controller is connected and owned, a gated configuration reload now
  mutes the microphones it must mute before it waits on another column's direct
  M-on write, so a slow or blocked write on one microphone column no longer delays
  the mute another column needs. The reload still applies once: a mute already
  written early is not written again, a failed early write is written again by
  the reload's own pass with its normal error bookkeeping, and an intervening
  unmute of the same device is never
  suppressed (LED-14,
  [ADR 0054](docs/adr/0054-led-write-fault-warning-and-tray-line.md), #371).
- When a reload or a change to an app's stream ends its assignment, Apptrol
  stops defending the old volume and mute when the audio adapter receives
  the mixer's release. A stream moved to a
  control with an unknown position keeps its current volume
  (CTRL-06, PRIO-03, PRIO-04, #292).
- A configuration that writes one setting in two spellings, such as `level` and
  `Level` in `[log]`, is rejected with a message naming the table and both
  spellings. Before, both filled the same setting and one of the two values won
  by chance, so the value in effect, and the errors it caused, changed from load
  to load. Written one way, a setting may use any case as before (CFG-07).
- A wrong value in one button of a layout no longer makes the settings of the
  buttons beside it show up as unknown settings; which of them appeared changed
  with every load (CFG-08).
- When the audio server stays connected but stops answering, Apptrol no longer waits
  silently for ever while the sliders do nothing. After four failed tries in a row to
  read the audio state it logs that the connection is lost and reconnects. One slow
  answer still keeps the connection (SVC-04).
- Apptrol now logs an error when the access rights of the configuration file
  change so that it can no longer read it, instead of staying silent until the
  next save. The last valid configuration stays active, as before
  (CFG-06, ADR 0013, #344).
- A slow reply after the first audio snapshot no longer drops the connection.
  After 2 seconds Apptrol logs the timeout and reads the audio state again.
  It reapplies mutes and fixed-device volumes for currently assigned targets,
  and retries missed control moves and new-stream guards; a missed unmute of
  an app, input or output that is no longer assigned when the resync runs
  (after a reload, stream property change, or default-device change) is not
  retried, and a control that follows the default input or output sets its
  volume only when moved, so move it again if the change was missed. A blocked
  socket write still ends the connection after 2 seconds. Reconnect waits grow
  from 500 ms to 5 seconds and reset after 5 seconds of stable operation
  (SVC-04, PRIO-01, PRIO-03, INPUT-09, OUT-03, #339).
- Talk-over no longer makes an app louder when it starts, changes level, or ends.
  Each stream it turns down returns to its earlier volume unless its control moved
  or its volume changed outside Apptrol meanwhile, and quiet streams stay untouched.
  If an earlier level is unknown, the control's position is used
  (INPUT-04, INPUT-06, PRIO-02, ADR 0020, #291).
- Reconnecting to the audio server and running `apptrol list` no longer hang when
  a server in `PULSE_SERVER` drops packets or stops answering during setup: each
  candidate address is bounded to 5 seconds (with 2 seconds per handshake request)
  before moving on to the next one, and stopping Apptrol or pressing Ctrl-C during
  `apptrol list` cancels the attempt at once (`apptrol list` exits quietly with
  status 130) (SVC-04, CFG-10, ADR 0055, #338).
- Switching to another user and straight back no longer looks like an unplugged
  controller. Before, Apptrol could log `controller disconnected` for its own release,
  reset the LEDs and held buttons once more, and log an error instead of quietly
  retrying while the other user's Apptrol still held the controller. Now this always
  counts as a release, and the 5 seconds of quiet retries after taking the controller
  back always apply (SVC-09, SVC-11,
  [ADR 0029](docs/adr/0029-controller-follows-the-user-in-front.md), #337).
- A slider or knob moved while Apptrol waits for its first valid configuration is
  now saved after the usual short delay, so the move is not lost if Apptrol stops
  before the configuration is fixed (STATE-02, STATE-08, ADR 0025, #295).
- An app name with a line break or other control character no longer splits the
  systemd Status line while that app is soloed: the break shows as one space there,
  and the configured name stays unchanged everywhere else (SVC-13, #299).
- A failed background save of the state no longer races with the first log record
  of another part of Apptrol, which could stop the service (STATE-02, SVC-05,
  ADR 0015, #293).
- A launcher press for an app whose `.desktop` file cannot be read (a read error or more
  than the 4 MiB cap, #260) now logs the same `desktop file could not be read` warning
  as startup and a reload, so the `app could not be started` record that follows is
  explained. A press warns only about the pressed app's own file; startup and a reload
  still warn about every rejected file. `apptrol list apps` and `apptrol check` print
  one `warning: skipped <file>: <reason>` line per rejected file on stderr, with
  ASCII control characters and backslashes in a file name escaped, and leave their stdout
  unchanged (LAUNCH-02, LAUNCH-09, LAUNCH-10, ADR 0019, #269).
- Microphone mute changes refused by the audio server are retried. The owning input's
  M LED stays lit until the mute state is confirmed, also when the audio server
  refuses Apptrol's restore of a new microphone's mute. Shutdown asks once more for
  an unconfirmed mute and logs an error if it still fails after one retry (INPUT-03,
  LED-04, SVC-07, ADR 0049).
- A button press made just before another user's session came to the front could
  still be acted on after Apptrol let go of the controller. Its release is never read
  then, so a hold-to-talk microphone could stay live, and a launcher could start an app.
  Presses are now ignored from letting go of the controller until a session opened
  after taking it back connects
  (SVC-09, INPUT-07, INPUT-03).
- The package install check in containers now also compares the installed program's
  embedded commit with the checked-out source, so a stale package renamed to look like
  today's build fails instead of passing (QA-17, #301).
- A launcher with `if_running = "skip"` no longer starts a second copy of an app when
  Apptrol cannot tell whether it runs. A failed systemd unit lookup or an unreadable
  process used to count as "not running"; now Apptrol does not start the app and logs
  a warning for each failed check. An app that one check finds still counts as running
  (LAUNCH-06, LAUNCH-07, LOG-12, ADR 0019, #296).
- A `config.toml` saved while Apptrol starts, between its first read and the start
  of the file watcher, is now applied. Before, that save went unnoticed until the
  next one, and a broken file fixed in that moment left Apptrol waiting. When a save
  changes the file while Apptrol reads it, Apptrol drops that read and reads the
  file again once the save is done (CFG-06, CFG-07, ADR 0025, #294).
- When the desktop session bus breaks, the playback LEDs (R and ▶) go dark at once
  instead of showing the last players until the reconnect, the solo Status line
  counts only sound that still plays, and a late pause timer can no longer act on a
  player that returns under the same name (DESK-02, MEDIA-09, SVC-13, #297).
- CI's Fuzz job now fails when it cannot list the packages or their fuzz tests. Before,
  a failed listing looked like a package without fuzz tests, and the job passed
  without running them (QA-01, QA-08, QA-16, #302).
- An enabled file log can no longer overwrite, rename or remove Apptrol's own files.
  `log.file.path` is rejected when it is the configuration file or the saved state
  file, also through a link or another spelling, or when rotation could rename or
  remove either one: a file in the log's folder named like its numbered files
  (`apptrol.log.1` to `apptrol.log.100`), a folder with such a name on the way, or a
  link to one. `apptrol check` reports the conflict, and a rejected reload keeps the
  previous settings (LOG-06, LOG-07, STATE-06, #298).
- Blocked-command validation for launcher `command` entries now skips wrapper options
  and their arguments (such as `env -i`, `env -u VAR`, `nice -n 10`,
  `systemd-run --user` and `--`) before checking the wrapped program, while leaning
  toward blocking on unknown wrapper flags and leaving ordinary arguments of
  non-wrapper commands allowed (LAUNCH-12,
  [ADR 0022](docs/adr/0022-launcher-command-safety.md), #259).
- Blocked-command validation now also refuses launcher commands that target a user's
  home folder as `/home/<user>` (with an optional trailing `/` or `/*`), `${HOME}/` or
  `${HOME}/*`, for `rm -rf` and `chmod -R`/`chown -R` alike; deeper descendants such as
  `~/…` remain allowed, as the check stays a narrow copy-paste accident net, not
  security (LAUNCH-12,
  [ADR 0022](docs/adr/0022-launcher-command-safety.md), #341, #356).
- A controller that stops accepting LED writes no longer blocks Apptrol's event loop
  or its shutdown: every LED write is bounded by a 100 ms write deadline, so a stalled
  controller fails fast, and the failure is logged once per outage instead of once per
  LED (SVC-05, LED-08, HW-02, #258).
- A `config.toml` that existed at startup but could not be read (e.g. `chmod 000`)
  is now watched for fixed permissions like one that breaks later: Apptrol
  reloads it once `chmod` lets the file be read again, without a restart.
  Before, it never reloaded, because the size, modification time and inode do
  not change with the permissions (CFG-06, CFG-07, ADR 0025, #120, #251).
- Apptrol skips redundant volume and mute writes when a control takes ownership
  of a new microphone. The held-mute debug message identifies actual mute
  changes suppressed by the guard (INPUT-09, MUTE-07, #252).
- In the first 3 seconds after a microphone appears, a mute change that Apptrol
  does not take over is now recorded in the debug log in one more case where it
  was silent: ownership was answered, the guard is not released, and no control
  has set a mute. Pending and released guards keep the
  `input mute change not taken over: the new-input guard holds the mute` record
  (INPUT-09, LOG-15, #344).
- `apptrol list apps` no longer takes its launcher example from the first desktop ID
  of the whole list. An ID can contain `=`, and the line then read like a syntax
  error. With a search word the example is the first match; without one it is
  `record = { app = "<desktop ID>" }`. Two lines above the table say the IDs are for
  launchers (`app = "<desktop ID>"`) and that a `match` name can differ, so run
  `apptrol list` while the app plays (LAUNCH-09, #225).
- A state file with a negative version is no longer read as valid state: Apptrol
  rejects it with a clear error, as it already did for a missing version, and starts
  with an empty state. Warnings about invalid entries now always come out in the same
  order, sorted by control, instead of a random one (STATE-05, #257).
- An ignored media player's pause (MEDIA-02, e.g. a phone's player through KDE Connect)
  no longer runs the pause delay or logs `pause shown on the LEDs` / `short pause not
  shown on the LEDs`: no LED ever follows an ignored player (MEDIA-09, LOG-15,
  [ADR 0033](docs/adr/0033-r-and-play-ignore-short-pauses.md), #224).
- Launcher presses time out if the systemd connection stalls. If the connection breaks
  between presses, the next press opens a new one before starting the app. A failed
  app start keeps a healthy connection available for later presses (LAUNCH-04, LAUNCH-11, #249).
- An unreadable screen lock state now logs `cannot read the screen lock state; launchers
  are blocked` at `WARN` once per outage until recovery instead of repeating every 5
  seconds, while launchers stay blocked. After logind restarts, Apptrol looks up the
  graphical session from scratch instead of keeping the old session reference (LAUNCH-13,
  [ADR 0024](docs/adr/0024-launchers-only-when-unlocked.md), #253).
- A `.desktop` file is now read line by line, with lines of any length and a 4 MiB cap
  per file, so a long line such as `MimeType=` no longer truncates the read, and a file
  whose read fails is rejected and logged (`desktop file could not be read; the app
  counts as not installed`, `error.type=desktop_file_unreadable`) instead of being
  half-parsed: an app can no longer vanish or come back without its `Exec` or with
  `Hidden=true` unread. The first folder still wins over a rejected file (LAUNCH-02,
  LAUNCH-03, [ADR 0019](docs/adr/0019-launcher-and-column-buttons.md), #260).
- The log file no longer stops for good after a failed rotation. Deleting `apptrol.log`
  by hand used to make the next rotation fail, and from then on nothing reached the file
  until Apptrol was restarted, not even after a config reload. Now a removed file or
  folder is simply started again; when the old file cannot be moved, Apptrol keeps
  writing to `apptrol.log` and tries the rotation again later; when the new file cannot
  be created, each next line tries again; and a reload reopens the file or reports why
  it cannot. A record written while a reload moves the log file to another path is no
  longer lost (LOG-07, LOG-08, ADR 0008, #250).
- A program that owns several media player names on one D-Bus connection keeps all
  of them followed: a playback change now reaches every name, and when one name goes
  the others still get their changes. Before, only the last name found was followed,
  and after it went none of them was (MEDIA-01, #254).
- Playback changes that arrive while Apptrol is busy are handled in the order the
  players sent them; before, a burst could leave an older status last (MEDIA-01, #254).
- A media player that takes its name a moment before it is ready is found: Apptrol
  asks it again for about a second (`media player not ready; retrying` at debug).
  Before, R and the media keys ignored it until it restarted (MEDIA-01, #254).
- R and ▶ go dark at once when Apptrol pauses a program that has several media player
  names, and R or ▶ pressed between the names' updates sends `Play`. Before, a second
  name's `Paused` ran the 500 ms delay, and such a press sent `Pause` (MEDIA-09,
  [ADR 0033](docs/adr/0033-r-and-play-ignore-short-pauses.md), #278).
- A program with several media player names counts as one player: R sends it one
  command, to the program it chose, and the media keys still pick the player that
  started last. Before, each name counted separately (MEDIA-06, MEDIA-07, #278).
- Apptrol no longer finds a media player under the program that gave its name away:
  not when the name moves while Apptrol reads the player, and not when name changes
  queued while Apptrol connects are handled after its scan. Before, R could then pause
  that program while the name's new owner played. A name change Apptrol has already
  seen is skipped (`media player name change already seen; skipped` at debug), and a
  player whose name moved during its read is not published (MEDIA-01, MEDIA-07, #277).
- When the system bus accepts the connection and drops it at once, Apptrol no longer
  reconnects every 500 ms and warns on every loss: the reconnect wait starts at 500 ms,
  doubles with each failure up to 30 s, and resets only after a session has subscribed,
  completed its first read of the screen and seat state, and then stayed up for 5 s.
  The first loss of an outage is logged at warn as before; repeated losses without a
  stable session in between are logged at debug (`system bus connection lost again;
  reconnecting`) with `apptrol.retry.delay_s`. After every loss the screen and the seat
  are still reported unknown before the wait, so launchers stay blocked and the
  controller is held as before (LAUNCH-13,
  [ADR 0024](docs/adr/0024-launchers-only-when-unlocked.md); SVC-12,
  [ADR 0029](docs/adr/0029-controller-follows-the-user-in-front.md), #344).

## [0.3.0] - 2026-11-02

### Added
- Output controls keep each channel's balance: the loudest channel follows the
  requested level (80/60 at 50% becomes 50/37.5), including during new-output
  guard retries. Zero retains balance while the device and layout remain live;
  reconnect and overflow resync obtain it afresh. `apptrol list` shows the maximum
  output channel level. Apps and inputs are unchanged (OUT-14 to OUT-16,
  [ADR 0039](docs/adr/0039-output-volume-keeps-channel-balance.md), #156).
- `make test-systemd RUNS=<n>` repeats the Status line check n times per distro in one
  call, up to 8 containers at once, each run with its own `.audit/runs.log` line; it
  stops starting runs after the first failure and prints a per-distro summary, so the
  300 runs #172 asks for take one call instead of 300 (QA-16,
  [ADR 0034](docs/adr/0034-containers-through-one-script.md#repeated-runs--2026-10-28)).
- `make test-clean` removes the folders and logs that failed container runs keep
  (`.tmp/run-*`, `.audit/logs/`) through the container script, including files written
  as other user IDs, in this checkout only. It starts no container, never follows links,
  waits for any run in progress, keeps `.audit/runs.log` and adds one `recipe=@clean`
  line to it. Both agents' command lists allow it (QA-18,
  [TC-QA-006](docs/testing/cases/qa.md), #195).
- The `Systemd in containers` CI job summary shows this attempt's result and elapsed
  time for Ubuntu 26.04 and Fedora 44, including failures or missing results, without
  reusing committed audit history (QA-16, #196).
- `make test-install` installs the `.deb` from `make snapshot` with `apt` in the Ubuntu
  26.04 container and the `.rpm` with `dnf` in the Fedora 44 one, then runs the Status
  line checks on the installed program and unit. It uses the same image, mounts and
  limits as `make test-systemd`, with no network, so dependencies are not resolved. It
  refuses to run when `dist/` has no package built from the checked-out commit, and
  records `install-ubuntu` and `install-fedora` in `.audit/runs.log`, counted apart from
  the Status check (QA-17, [TC-QA-004](docs/testing/cases/qa.md), #172, #116).
- An advisory `Systemd in containers` CI job runs the Status line check on every
  pull request in rootless Ubuntu 26.04 and Fedora 44, with container audit artifacts
  (SVC-13, QA-16, #171). Making it required remains #172.
- The Status line names an active app solo in place of the control count, e.g.
  `v0.3.0 · controller connected · solo on slider 5 (VLC not playing)`. It shows the
  configured app name, with `not playing` when neither an uncorked stream nor a
  matched media player reports playback. The solo stays visible when the controller
  is unplugged or released to another user (SVC-13, #168).
- Rootless container checks through `make test-systemd` (Ubuntu 26.04 and Fedora 44)
  and `make container-run RECIPE=<name>`. The runner fixes mounts and resource limits,
  proves build limits in a delegated user scope and runtime limits from the host before
  image code starts, and shares its budget lock across worktrees,
  isolates the runtime network and records each attempt in `.audit/runs.log`.
  Both coding-agent command lists block typed `docker`, `podman` and `buildah`
  commands (QA-15, QA-16, ADR 0034, #170).
- `systemctl --user status apptrol` shows a Status line that Apptrol keeps up to date:
  the version first, then the state, e.g. `v0.3.0 · controller connected · 6 controls
  assigned`, `controller not found`, `controller released (another user in front)`,
  `waiting for a valid configuration` or `stopping`. It counts the controls the
  configuration assigns. Started in a terminal, nothing is sent. The unit stays
  `Type=simple` and gets `NotifyAccess=main`; with `level = "debug"` the log shows each
  line sent. After upgrading, `systemctl --user daemon-reload` and a restart make
  systemd read the new unit (SVC-13, [ADR 0007](docs/adr/0007-systemd-user-service.md), #99).
- A slider or knob can set the volume of a whole output device: speakers, headphones or
  one output of an audio interface. Put the output in `[outputs.<id>]` with a `match`
  list, a case-insensitive part of its name or description from `apptrol list`, and
  assign it like an app; `max_volume` works as for apps. The apps' own volumes stay as
  they are, so the output turns the whole mix up or down. Until the control is moved,
  Apptrol leaves the output's volume alone; volume keys and the desktop's applet still
  change it, until the control is moved again. When several outputs match, the first by
  name is used, with a warning; the chosen one is kept while it still matches.
  `apptrol list` shows the control each output is on. An output that no control holds
  any more is logged (`output released; no control holds the device`) and left as it
  is, including when another audio notification arrives before the mixer has answered
  a changed description (CTRL-06). Right after an output appears, Apptrol reads its
  volume back after setting it and sets it again if the audio server lost it, as
  PipeWire 1.0 can (#166); with `level = "debug"`, the log shows each read of
  an output, the volume Apptrol set on it, and each ownership answer it ignored because
  the output changed again (OUT-01, OUT-02, OUT-04, OUT-05, OUT-13,
  [ADR 0027](docs/adr/0027-output-volume.md), Refs #85).
- M toggles a fixed output's mute, saved per control. Outside mutes are taken over
  on sliders and knobs; re-plug applies the saved mute and known position. When two
  controls match the same device, only the first controls it (sliders before knobs),
  with a warning identifying the conflict. Labels do not decide ownership.
  When a device's description and mute change together, the outside mute is handled
  before rematching, so a newly matching control keeps its saved mute consistent
  with the device. For 3 seconds after a device appears, a mute the audio server
  restores on it is set back to the control's saved mute instead of being taken over,
  as for apps and inputs; a mute change made elsewhere in those 3 seconds is set back
  too, and one made after them is taken over (#177)
  (OUT-04, OUT-05, OUT-06, [ADR 0035](docs/adr/0035-first-control-owns-matched-output.md), Refs #85).
- M's LED on an output column is lit while the output is muted, with M or from outside
  Apptrol; S and R stay off. A control whose device an earlier control owns shows no
  mute. Outputs have no solo: S on an output column does nothing, as next to app solo
  it made everything too complicated; app solo never mutes an output (OUT-07, OUT-10,
  [ADR 0036](docs/adr/0036-no-solo-on-outputs.md), Refs #85).
- An output with `device = "default"` follows the output your system uses right now:
  pick headphones in the desktop's sound settings, and the control moves to them at
  once. The new default keeps its own volume until you move the control, also after a
  restart, so Apptrol never puts the speakers' level on your headphones by itself; the
  control's mute moves with it, and the previous default keeps its volume and is
  unmuted. The keyboard's mute key mutes the default output and lights M. When the
  default is also a fixed output's device, the earlier control owns it (sliders 1–8,
  then knobs 1–8) and the other does nothing meanwhile, logged at info; it gets the
  device back when the default moves away. The log names every change of the default
  output, with the previous one in `apptrol.device.previous_name`. The warning that
  such an output is inactive is gone (OUT-03, OUT-04, OUT-13,
  [ADR 0038](docs/adr/0038-default-output-follows-the-server.md), Refs #85).
  Plugging in headphones that become the default at once works like any new output:
  for 3 seconds, a mute the audio server restores on them is set back to the control's
  saved mute and never taken over as the control's, and a volume another control set
  on them first is no longer defended once the default control holds them, so they
  keep the volume they have until you move it (OUT-03, OUT-05, Fixes #85).
- `make check` and CI cross-compile the shared packages for Windows without cgo,
  catching accidental Linux dependencies early. The configuration watcher keeps its
  inode check on Linux and uses modification time and size elsewhere. This guards
  portability; Windows support remains separate (NFR-11, #93).
- `apptrol list` shows the output devices (speakers, headphones, each output of an
  audio interface) with their description, unique name and volume; `*` marks the one the
  system uses right now. Monitors are listed neither as inputs nor as outputs. With
  `level = "debug"`, the log names every output device Apptrol sees,
  `output device not on a control` (OUT-12, OUT-13,
  [ADR 0027](docs/adr/0027-output-volume.md), Refs #85).
- `[outputs.<id>]` configuration: either a fixed device's `match` list or
  `device = "default"`, with `name` and `max_volume`. Ids stay unique across all three
  target tables. `apptrol check` shows the selector and rejects misplaced or invalid
  settings (CFG-20, ADR 0026, ADR 0027, #86). A fixed output never controls a playback
  stream, even one named like its match (OUT-01).
- Input and output match fragments ending in `.monitor` warn at every load and in
  `apptrol check`, with the target id and fragment in the log; the file stays valid.
  The reference and example explain device names, matching and monitors (CFG-21, CFG-22).
- CI builds the whole release as a snapshot on every pull request (`goreleaser check`,
  then `goreleaser release --snapshot`) and runs `lintian` on the .deb: a broken
  `.goreleaser.yaml` or package no longer shows up first when a release candidate is
  tagged. Lintian errors fail the job, warnings and informational tags are printed; two tags are suppressed with a
  written reason (NFR-05, NFR-08, NFR-09, #146).
- A test keeps the MIT text in `packaging/debian/copyright` equal to `LICENSE`, so the
  package cannot carry a different license text than the repository (NFR-09, #146).

### Changed
- Log attributes and error types are listed on their own page,
  [Log attributes](docs/log-attributes.md). [Reading the logs](docs/logging.md) keeps
  where the logs are, how to search them, and how to collect them (#88).
- The service unit's title (`Description=`) is now `Apptrol: control each app's volume
  with a hardware MIDI controller`, the AppStream summary, so `systemctl status` and
  `journalctl` show the same line (SVC-13, #99).
- At the login screen after *Switch user* (with `at_login_screen = "keep"`), ▶, ■, ◀◀, ▶▶
  and R in mode `play_pause` send nothing: the session has lost the speakers there, so
  they started playback nobody heard. Each press is one warning,
  `media button pressed while this session is not in front; nothing sent`, also without a
  media player; sliders, knobs, M, S and the microphone buttons still work. The lock
  screen is unchanged (MEDIA-11, [ADR 0030](docs/adr/0030-three-screen-states.md),
  Refs #60).
- Inputs have their own table: a microphone is now `[inputs.mic]` instead of `[apps.mic]`
  with `type = "input"`, and `type` is no longer needed. An id may be used in only one
  of `[apps]`, `[inputs]` and `[outputs]`, `talk_over_volume` is only accepted in `[inputs]`, and
  `[media] player` must name an entry of `[apps]`
  (CFG-18, [ADR 0026](docs/adr/0026-separate-tables-for-apps-inputs-outputs.md), #86).
- A configuration warning can have a log message of its own; the old form below is
  logged as `config uses an old form; move the entry to its own table`, with
  `apptrol.app.id` and the new attribute `apptrol.config.table` (ADR 0016, ADR 0026).
  An id defined in two target tables is a configuration error logged with
  its `apptrol.app.id` (CFG-18, ADR 0026).

### Deprecated
- `[apps.<id>]` with `type = "input"` (or `type = "app"`) still loads until 1.0, with a
  warning at every load and in `apptrol check` that names the table to move it to, e.g.
  `apps.mic: type = "input" is the old form; move it to [inputs.mic]`. Version 1.0 will
  no longer read it (CFG-19).

### Documentation
- Roadmap: new Phase 1.8, *We'll Do It Live!* (OBS, 0.5.0); layouts move to 0.6.0, setup
  and tray to 0.7.0 (#216).

### Fixed
- Canceling container checks now stops dispatch and waits for started runs to finish
  cleanup and their audit records, even after repeated INT/TERM signals to the runner
  or its process group. Foreground commands keep terminal Ctrl-C routed to the
  dispatcher; workers cannot be stopped by terminal input/output. It prints their
  results before returning the signal status (QA-16, ADR 0034).
- R and ▶ no longer blink when you seek in a browser video with the mouse. Many web
  players pause the video for 60–100 ms while you scrub, and the LEDs followed every
  pause. They now go dark only after a player has stayed paused for 500 ms; buffering
  still darkens them, and a pause made with R or ▶ still shows at once. A debug line
  records each pause the LEDs skipped (MEDIA-09, LED-03, LED-06,
  [ADR 0033](docs/adr/0033-r-and-play-ignore-short-pauses.md), #163).
- A slider moved in the 3 seconds after an app's stream or an input appears can no
  longer be undone by the older volume: when WirePlumber restored a remembered volume at
  the same moment, Apptrol could set the slider's previous position after the new one.
  The slider's volume now waits for Apptrol's own correction to finish (CTRL-04,
  CTRL-05, PRIO-03, #158).
- The .deb and .rpm descriptions now explain the controller features, background
  service and audio requirements, with a short synopsis for software centres. This
  removes Lintian's two description hints (NFR-10, #152).
- The .deb now carries its copyright file in Debian's standard machine-readable format, which `lintian` expects (NFR-09, #97).
- App settings misplaced under a layout now point to the table they belong in,
  `[apps.<id>]`, `[inputs.<id>]` or `[outputs.<id>]`, in reload errors and `apptrol check` (CFG-08,
  CFG-11, #134).

## [0.2.2] - 2026-10-16

### Documentation
- How to use a button as a key or shortcut: a desktop shortcut by its name, a key press
  through ydotool, or an app's own switch such as Handy's `--toggle-transcription`, and
  why there is no hold-to-talk for apps
  ([config.md](docs/config.md#a-button-as-a-key-or-shortcut)).
- Roadmap: output volume comes first, in 0.3.0 (Phase 1.6, *These Go to Eleven*); the
  on-screen display and the LED language follow in 0.4.0 (Phase 1.7, *Show Me What You
  Got*). Layouts move to 0.5.0, setup and tray to 0.6.0.
- A bug fix must now come with a test that fails without the fix, or a manual test case
  where only hardware can show the bug (QA-11, was SHOULD).
- A fix release is tested by hand with a smoke set and the steps that check what changed,
  not the whole hardware checklist; a new phase still runs all of it (QA-12,
  [ADR 0032](docs/adr/0032-patch-releases-test-what-changed.md)).

### Fixed
- When a second user logs in through *Switch user*, their Apptrol no longer logs a false
  `no permission to open the controller` error before connecting. For 5 seconds after
  Apptrol starts, "permission denied" and "busy" are retried quietly (at debug), as after
  plugging in or taking the controller back; a real permission problem is reported after
  those 5 seconds. The debug record says which moment it follows
  (`apptrol.controller.grace`) (HW-08, SVC-11, #104).
- A hold-to-talk microphone unmuted outside Apptrol within a second of releasing M is
  muted again; before, the unmute was taken for Apptrol's own and the microphone stayed
  live. Likewise, an app or input muted or unmuted outside Apptrol right after Apptrol's
  own change is now taken over. Apptrol now tells its own change by the value it set,
  not by the time (MUTE-07, INPUT-03, #118).
- A configuration file that Apptrol could not read is loaded as soon as its permissions
  are fixed (for example with `chmod 600`). Before, Apptrol kept the old settings until
  the file was saved again or Apptrol restarted. The error is logged once, the recovery
  as `configuration reloaded` (CFG-06, #120).
- One media player that does not answer no longer hides the players listed after it
  when Apptrol connects to the session bus; before, they stayed out of reach of the
  media buttons until they restarted. A player that is skipped is now logged at debug
  (MEDIA-01, #119).

## [0.2.1] - 2026-10-07

### Added
- Software centers such as KDE Discover show Apptrol properly: its name, developer, icon,
  description and links, instead of the file name (`apptrol_0…`) and "unknown author".
  The packages install AppStream metadata and the app icon.
- Every release file has a signed build provenance attestation, so a download can be
  checked for tampering, not only for damage:
  `gh attestation verify <file> --repo Dzobash/apptrol` (NFR-05, #74). The
  [installation guide](docs/install.md#checking-a-download) shows how.
- `[controller] at_login_screen = "keep"` (default) or `"release"`: what happens to the
  controller while the login screen is in front, e.g. after *Switch user* before anyone
  has logged in. With `keep` it stays with whoever had it; with `release` it belongs to
  nobody there (CFG-24, SVC-10). The [configuration reference](docs/config.md#several-users)
  shows both as a timeline.

### Changed
- [Known issues](docs/known-issues.md#a-no-permission-error-when-a-second-user-logs-in):
  when a second user logs in through *Switch user*, their Apptrol may log one false
  "no permission to open the controller" error before it connects (#104, fixed in 0.2.2).
- [Known issues](docs/known-issues.md#discover-shows-a-downloaded-package-as-apptrol_0-and-does-not-list-it-once-installed):
  KDE Discover shows a downloaded package file as `apptrol_0` with "Unknown author", and
  does not list Apptrol once installed; the package is fine (#97).
- A new [documentation overview](docs/README.md) groups every page by what you want to
  do: how-to guides, reference, explanation and the project's plans. The docs are ready
  to be shown on a future website (ADR 0028).
- The [roadmap](docs/roadmap.md) gives every phase a name (Phase 1 is *Turn Down for
  What*), a goal and a "done when" line, and adds what is out of the roadmap, how the
  roadmap changes, and the project's scope.
- The example configuration and the [configuration reference](docs/config.md#hearing-safety)
  warn about hearing safety at `max_volume`: above 100 % the sound is amplified in
  software and can damage your hearing, and the first move of a control sets its volume
  at once. 100 or less is recommended; you are responsible for the volumes you set
  (CFG-23).
- Roadmap: `0.3.0` also plans **output volume**: a slider or knob for a whole output
  device, either a fixed one (e.g. the speakers) or whatever output the system uses
  right now (`device = "default"`), with mute and solo; `apptrol list` will show outputs
  too (ADR 0027, #85). Inputs and outputs get their own configuration tables,
  `[inputs.<id>]` and `[outputs.<id>]`; configurations with `type = "input"` keep
  working, with a warning, until 1.0 (ADR 0026, #86).
- The README is shorter: what Apptrol does, why it exists, how to install it and the first
  steps. The details moved to a new [installation guide](docs/install.md) (requirements,
  controller settings, permissions, upgrading, building, removing, and a fix for desktops
  where launched apps open no window) and a new page of [known issues](docs/known-issues.md)
  with their causes and workarounds, including those found in 0.2.0.

### Fixed
- Release candidates' packages are named like the tag (`apptrol_0.2.1-rc1_amd64.deb`), so
  `sha256sum -c checksums.txt` finds them. GitHub used to rename the `~` in their names,
  and the check found no file (#74).
- On a computer with several users, the controller follows the person in front of it.
  After *Switch user*, Apptrol turns its LEDs off and lets go of the controller, so the
  other user's own Apptrol can use it; when you come back, it takes the controller again
  within a few seconds. An Apptrol in a login without a screen (e.g. over SSH) never
  takes it from the person at the desk. Before, the first user's Apptrol kept it, and
  the second user's logged `controller_busy` every second (SVC-08 to SVC-12, ADR 0029,
  #78).
- A restart with an invalid configuration no longer erases the saved slider positions,
  mutes and solo. Apptrol keeps them unchanged while it waits for a valid configuration
  and applies them when one arrives; the log says `saved state kept until a valid
  configuration is loaded`, then `saved state applied` (STATE-08, ADR 0025, #77).
- Plugging in the controller no longer logs a false "no permission to open the
  controller" error. The system grants access a moment after the controller appears;
  within 5 seconds of that, Apptrol retries quietly every 100 ms (a debug line), so it
  also connects faster. A real permission problem is still reported (HW-08, #75).

## [0.2.0] - 2026-10-04

### Added
- **Launchers start nothing while the screen is locked.** The lock screen does not stop
  the controller, so a press there would start an app or command unseen, by anyone.
  Apptrol follows the lock state of your login session through logind and starts a
  launcher only while the screen is unlocked; when it cannot tell (no system bus, no
  graphical session), it starts nothing. `when_locked = true` on a launcher lets that one
  start anyway, with a warning on every configuration load. Everything else keeps
  working at the lock screen (LAUNCH-13, LAUNCH-14, ADR 0024).
- **Presses at the lock screen are logged:** every button pressed while the screen is
  locked, or another user's session is in front, is a warning in the log (shown at the
  default level), launchers with whether they started; sliders and knobs are not
  reported (LAUNCH-15).
- `if_running = "skip"`: a launcher does not start an app that already runs. Apptrol
  looks for the app's systemd unit (menu, Flatpak, Snap, Apptrol), then for its process
  (started from a terminal); Steam games are passed to Steam, which never starts a game
  twice; apps started through a wrapper are only looked for by unit. The log says how a
  running app was found, or what was checked (LAUNCH-06, LAUNCH-07).
- **Launcher buttons start apps:** Record (●), the three Marker buttons and any R set as
  a launcher start an installed app by its desktop ID, or a command (LAUNCH-01). systemd
  starts each in a unit of its own, so it keeps running when Apptrol stops (LAUNCH-04);
  a command runs without a shell, `~/` expanded (LAUNCH-05); an app without `Exec` is
  started over D-Bus (LAUNCH-03). The Record LED flashes on a press (LAUNCH-08); failures
  are logged (`app_start_failed`, LAUNCH-11). `make test-launcher` checks it against the
  real systemd user manager.
- **Blocked commands:** a launcher `command` that deletes everything, wipes a disk, is a
  fork bomb, runs a download, changes rights on everything, or uses `sudo`, `su` or
  `doas` makes the configuration invalid, with the reason (LAUNCH-12). It is a safety
  net against accidents, not security; docs/config.md lists the blocked commands. README,
  docs/config.md and the example configuration state that configured commands are the
  user's responsibility.
- `apptrol list apps [search]` lists the installed apps with the desktop IDs a launcher
  uses, their names and where they come from (system, Flatpak, Snap, user), found as the
  Desktop Entry specification says (LAUNCH-02, LAUNCH-09). `apptrol check` and every
  configuration load warn about a launcher whose app is not installed; the configuration
  stays valid (LAUNCH-10). Starting apps follows.
- **Media keys ◀◀ ▶▶ ■ ▶** control the player that most recently started playing, on a
  control or not; with `[media] player` set, only that app's player, and nothing while it
  is not running (MEDIA-05, MEDIA-06). ▶ plays or pauses, ■ stops, ◀◀ and ▶▶ go to the
  previous and next track. The ▶ LED is lit while that player plays (LED-06). README:
  *Known issues* notes that ■ only pauses Spotify.
- **R** on an app's column plays or pauses that app through its media player: it pauses
  every playing player of the app, or resumes the paused one that played last; a stopped
  player is never started, as with a keyboard's play / pause key (MEDIA-04, MEDIA-07,
  MEDIA-08). The R LED is lit while one of the app's players is playing, and goes off
  as soon as it pauses, also when it is paused in the app itself (MEDIA-09, LED-03).
  `r1 = { mode = "off" }` turns it off. README: *Known issues* explains why R pauses only
  one browser tab.
- Code of conduct (Contributor Covenant 2.0, GitHub's template), linked from the README
  and the contributing guide.
- Apptrol connects to the desktop's D-Bus session bus and finds the media players
  (MPRIS), following them as they start, stop and change between playing and paused
  (DESK-01 to DESK-03, MEDIA-01). Nothing uses them yet; the media buttons follow.
  Without a session bus everything else keeps working, and Apptrol reconnects.
- Each media player is matched to the app on a slider or knob through the app's `match`
  list: its bus name, its name or its desktop ID (MEDIA-03). Players on other devices
  (KDE Connect), `playerctld` and `plasma-browser-integration` are ignored (MEDIA-02).
  The log says which control a player belongs to and why (`media player matched`).
- On a microphone's slider, holding **S** mutes the microphone while you cough
  (INPUT-02). The M LED goes dark while it is muted; S and R stay lit to mark the
  column as an input (LED-04).
- Buttons are configured per layout in `[layouts.<name>.buttons]` (CFG-13): on a
  microphone's column, M can be `hold_to_talk` (live only while held) and turn the other
  apps down while you talk (`talk_over = true`); S can be `talk_over` or `off`. The
  input's `talk_over_volume` sets how far apps go down (default 25 %). Launchers,
  `play_pause` on R and `[media] player` are checked already and work later in 0.2.0.
- `apptrol check` rejects wrong button settings, one line per problem, and lists the
  buttons that are set (CFG-14). Every configured button is logged on load
  (`button configured`).
- Held buttons end when the controller is unplugged, the configuration changes their
  mode, or Apptrol stops; the log says why (`apptrol.held.reason`).
- `apptrol --log-level debug` (or `info`, `warn`, `error`) sets the log level for one run,
  without changing the configuration file; it also holds when the configuration is
  reloaded. The first log line says where the level comes from (LOG-16).
- README: building from source, and running a self-built Apptrol as a user service.
- README and roadmap: a picture of the controller showing which controls work now and
  which are planned (`docs/assets/photos/nanokontrol2-controls.png`, CC BY-NC-SA 3.0).
- README: mutes made with M stay set while Apptrol is stopped; ADR 0006 records why.

### Changed
- CONTRIBUTING: when to open an issue (bugs, ideas left for later, bugs in other apps);
  the roadmap's backlog and the README's *Known issues* link their issues (#62–#69).
- Dropped from the backlog: moving an app to another output with R. R now plays or
  pauses its column's app or starts an app, so it has no press left for it (#61); the
  reserved `outputs` setting and open questions Q-2 and Q-3 go with it.
- The default log level is `warn`: the journal stays quiet in daily use. Set
  `level = "info"`, or run `apptrol --log-level info`, to see every mute, solo and app
  found (LOG-02). Configuration files that set `level` keep their value.
- ADR 0020 replaces the input column part of ADR 0019: M is the microphone button
  (`mute` or `hold_to_talk`), S coughs or talks over, R on an input column is `off` or a
  launcher. The input's talk-over setting is named `talk_over_volume`.
- Roadmap: no desktop GUI (ADR 0021). Phase 3 becomes *Setup and tray*: `apptrol setup`
  in the terminal, editing `config.toml`, and a status icon in the tray. Notifications
  for problems join the on-screen display in Phase 1.6; a man page and shell completions
  are planned for later.
- Roadmap: the on-screen display gets its own release (Phase 1.6, `0.3.0`) after the
  media buttons (`0.2.0`); layouts move to `0.4.0`, the GUI to `0.5.0`.
- Roadmap: `0.2.0` also plans app launchers on Record and the Marker buttons, play /
  pause per slider on R, and a cough button and talk-over for the microphone. The
  microphone "bleep" is dropped: it would be an audio effect, which is out of scope.

### Fixed
- The packages and archives now contain `THIRD_PARTY_LICENSES`: the copyright notices
  and license texts of every library compiled into Apptrol, and of Go's standard library,
  as their licenses require. 0.1.0 shipped only Apptrol's own license (#33, NFR-08). It
  is generated on every release, and CI fails on a library with an unknown license.
- After the computer wakes from sleep or hibernation, the controller's LEDs are lit
  again. The controller loses power while the computer sleeps and starts with its LEDs
  off, but it stays connected, so Apptrol did not send them again; only LEDs that changed
  afterwards came back (e.g. M8, but not S8 and R8). Apptrol now hears the wake-up from
  systemd-logind on the D-Bus system bus and sends every LED, again while the controller
  starts (LED-09, ADR 0023). The log shows `system resumed; sending LEDs again`
  (component `session`), and at `debug` each of the three repeats while the controller
  starts up (`apptrol.session.resend`, #59); without a system bus it warns.

## [0.1.0] - 2026-09-30

First release: Phase 1, the core mixer.

### Added
- Project documentation: requirements, roadmap, configuration reference, decision records.
- Example configuration and systemd user unit.
- Go project skeleton: `apptrol` command with `--version`, `--config` and placeholder
  `run`, `list` and `check` commands; Makefile for building and testing.
- Testing strategy (ADR 0012), QA requirements and manual hardware checklist (`docs/testing.md`).
- CI workflow: lint, tests with race detector and coverage gate on two Go versions,
  vulnerability scan, build and smoke test.
- Release pipeline: GoReleaser builds binaries, .deb/.rpm packages and checksums for
  amd64 and arm64 on every version tag (ADR 0013, `docs/releasing.md`).
- Dependabot for Go modules and GitHub Actions; issue and pull request templates;
  security policy.
- Branch and pull request workflow in the contributing guide.
- Logo and brand guide (`docs/brand.md`, ADR 0014): SVG mark, wordmark and lockups,
  PNG sizes from 16 to 512 px, GitHub social preview.
- Architecture for Phase 1 (`docs/architecture.md`, ADR 0015); checklist for making the
  repository public in the release guide.
- Configuration loading and validation (`internal/config`): every problem in a file is
  reported at once with its setting name, unknown settings are rejected, and friendly
  messages explain wrong value types.
- `apptrol check` validates the configuration and shows which app is on which control.
- CI runs every fuzz test for 20 seconds on each push.
- README: prerequisites, controller settings (with SysEx Controls for Linux), first
  steps and a disclaimer.
- Logging (`internal/logging`): journald output with priorities (coloured text with
  timestamps when started from a terminal), log file with size-based rotation, separate
  formats per output (text, JSON, logfmt), level and outputs changeable at runtime; falls
  back to the journal if the log file cannot be opened.
- Mixer core (`internal/mixer`): matching streams and inputs to controls, volume, mute,
  exclusive solo, LED states, new streams getting the control's position, saved state,
  configuration changes. Tested per requirement against a simulated audio server and
  controller, plus a fuzz test over random event sequences.
- New requirement SVC-07: on shutdown, end solo so no app stays muted by it.
- Saved state (`internal/state`): positions and user mutes in
  `~/.local/state/apptrol/state.json`, written atomically and at most once per second;
  a missing or damaged file means starting fresh, single bad entries are skipped.
- Audio server connection (`internal/audio/pulse`): tracks playing apps and input devices,
  sets volume and mute, reconnects when PipeWire restarts. Volumes match the percentages
  desktop mixers show. When PipeWire restores an app's old volume just after Apptrol set
  it, Apptrol sets it again.
- `apptrol list` shows playing apps and input devices with the names used for matching,
  their volume, and which control each one is on.
- CI runs integration tests against a headless PipeWire; `make test-audio` runs them
  against your own.
- Controller (`internal/controller`): reads the nanoKONTROL2 through raw MIDI, finds it by
  its sound card id, waits for it and picks it up again after unplugging, drives the
  button LEDs, and names the device if another program holds it. The MIDI decoder is
  fuzz-tested.
- `apptrol test` shows what the controller sends and toggles each button's LED, to check
  the controller and its LED mode. It says which buttons have no LED (Track and Marker).
- `apptrol run` (the default command) runs the service: sliders and knobs set volumes,
  M mutes, S solos, LEDs show the state, positions, mutes and the solo survive restarts. It creates
  the example configuration on first start and reloads the configuration when the file
  is saved; an invalid file is reported and the previous settings stay active. On stop it
  saves the state, ends solo (so no app stays silent while Apptrol is stopped) and turns the
  LEDs off.
- New requirement LED-08: LEDs are turned off when Apptrol stops.
- `max_volume` per app (1–150 %, default 100): the control spans 0 to that value, for a
  boost above 100 % or a cap below it. Changing it in a running Apptrol applies at once.
- CI requires at least 75 % test coverage (was 70 %).
- README: known issues (Spotify resets its own volume on track changes).
- README: why Apptrol exists, and a photo of the controller (CC BY-NC-SA 3.0, from
  iFixit, credited in `docs/assets/photos/`).
- Brand guide: lockup proportions (mark and wordmark) with a drawing, and how to edit and
  remake the logo files; a README in the asset folder points to the guide.
- Warning when two apps' match lists overlap, naming the app that gets the streams
  (CFG-12); the matching rule is documented in the configuration reference.
- Log records follow the OpenTelemetry semantic conventions (ADR 0016, LOG-10 to LOG-13):
  every line names its component (`apptrol.component`), errors carry `error.type` and
  `exception.message`, attribute names are standard, and every record is one line. Lines
  about a control name the layout, the control and the app on it; every button press is
  logged (LOG-14). Tests check every log call against these rules.
- User guide for the logs (`docs/logging.md`): how to read a line, levels, components,
  error types, examples, how to find lines, how to collect them into Loki, Elasticsearch
  or the OpenTelemetry Collector, and every attribute.
- Log timestamps have milliseconds, so events within one second keep their order.
- README: Apptrol has been tested on one system only (Kubuntu, KDE Plasma, PipeWire,
  amd64); reports from other systems are welcome.

### Fixed
- Mute changes made outside Apptrol are followed: unmuting an app in the desktop's volume
  applet (or muting the mic with a mute key) now updates the M LED and the saved state
  (MUTE-07). Solo still keeps other apps silent. Found in testing v0.1.0-rc2.
- The solo survives a restart of Apptrol: it is saved with the state and restored on
  start (STATE-04 changed; solo was not saved before). Found in testing v0.1.0-rc2.
- LEDs show the right state again after PipeWire restarts: they are sent again when the
  audio server reconnects, and once more 2 seconds later (LED-07). Found in testing
  v0.1.0-rc2.
- An invalid configuration is logged as one line per problem instead of one record
  spanning several lines. Found in testing v0.1.0-rc2.
- The message after a package upgrade includes `systemctl --user daemon-reload`, and the
  README explains upgrading. Found in testing v0.1.0-rc2.
- LEDs show the right state again after the controller is unplugged and plugged back in:
  the controller ignores LED messages while it starts up, so the state is now sent again
  after 0.5 and 2 seconds, and LED messages are spaced out. Found in testing v0.1.0-rc1.
- The warning for several matching input devices says how to fix it; the configuration
  reference explains devices that share a description (such as the GoXLR Mini's inputs).
- Hardware checklist: clearer expectations for H-02 (LEDs after replugging) and H-03 (no
  on-screen popup before Phase 1.5).
- Documentation matches the Phase 1 code: architecture, contributing guide, testing,
  requirements (CTRL-02, NFR-03), configuration reference; release candidates described
  in the release guide; implementation notes added to ADR 0015.
- Example configuration and configuration reference: `[controller] port` is the ALSA
  card id from `/proc/asound/cards`, not a name from `aseqdump -l`.

[Unreleased]: https://github.com/Dzobash/apptrol/compare/v0.3.0...HEAD
[0.3.0]: https://github.com/Dzobash/apptrol/compare/v0.2.2...v0.3.0
[0.2.2]: https://github.com/Dzobash/apptrol/compare/v0.2.1...v0.2.2
[0.2.1]: https://github.com/Dzobash/apptrol/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/Dzobash/apptrol/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/Dzobash/apptrol/releases/tag/v0.1.0
