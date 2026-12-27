// Package logattr names the attributes of Apptrol's log records (ADR 0016).
//
// Names follow the OpenTelemetry semantic conventions: an attribute the
// conventions define is used with its name and meaning (error.type,
// exception.message, file.path, url.full, service.*, process.executable.name);
// everything specific to Apptrol lives in the apptrol.* namespace. Names are
// lower case, dot-separated namespaces, words within a part joined by
// underscores (LOG-11).
//
// Every record carries apptrol.component (LOG-10); every record about an error
// carries error.type and, when there is an error value, exception.message
// (LOG-12).
package logattr

import (
	"log/slog"
	"strings"
)

// Components: the part of Apptrol a record comes from (apptrol.component).
const (
	Service    = "service"    // start, stop, wiring
	Config     = "config"     // configuration file
	State      = "state"      // saved state
	Audio      = "audio"      // audio server connection
	Controller = "controller" // MIDI controller
	Desktop    = "desktop"    // session bus: media players (ADR 0017), the tray icon (ADR 0053)
	Session    = "session"    // logind on the system bus: sleep, wake-up (ADR 0023)
	Launcher   = "launcher"   // starting apps (ADR 0019)
	Systemd    = "systemd"    // the unit's Status line (SVC-13, ADR 0007)
	Mixer      = "mixer"      // volume, mute, solo, matching
)

// Attribute names from the OpenTelemetry semantic conventions.
const (
	KeyErrorType        = "error.type"              // class of error, low cardinality
	KeyExceptionMessage = "exception.message"       // the error's text
	KeyFilePath         = "file.path"               // a file Apptrol reads or writes
	KeyURL              = "url.full"                // a link to help
	KeyServiceName      = "service.name"            // "apptrol"
	KeyServiceVersion   = "service.version"         // Apptrol's version
	KeyExecutableName   = "process.executable.name" // an app's binary
)

// Attribute names specific to Apptrol.
const (
	KeyComponent = "apptrol.component" // see the component constants

	KeyApp         = "apptrol.app.name"              // the app's name from the configuration
	KeyAppID       = "apptrol.app.id"                // the app's id from the configuration
	KeyMatch       = "apptrol.app.match"             // the app's match list, comma-separated
	KeyLayout      = "apptrol.layout"                // the active layout, e.g. default
	KeyControl     = "apptrol.control"               // slider1 … knob8
	KeyAppType     = "apptrol.app.type"              // app, input or output (CFG-20, ADR 0026)
	KeyButton      = "apptrol.button"                // a pressed button, e.g. M3 or Cycle
	KeySoloFrom    = "apptrol.solo.previous_control" // where solo was before it moved
	KeySoloFromApp = "apptrol.solo.previous_app"     // the app solo moved away from
	KeyVolume      = "apptrol.volume_percent"        // a volume, in percent of normal
	KeyWanted      = "apptrol.wanted_percent"        // the volume Apptrol set, in percent
	KeyMuted       = "apptrol.muted"                 // a mute state
	KeyWantMut     = "apptrol.wanted_muted"          // the mute state Apptrol set
	KeyAction      = "apptrol.action"                // an action that could not be carried out
	KeyLED         = "apptrol.led"                   // an LED, e.g. S1

	KeySoloAppState       = "apptrol.solo.app_state"       // paused or not_running
	KeySoloPlayerEvidence = "apptrol.solo.player_evidence" // what was reported about a missing player

	KeyProblem    = "apptrol.problem"     // a problem the LEDs show: config_invalid or audio_server_lost (LED-12, ADR 0051)
	KeyLEDPattern = "apptrol.led_pattern" // the problem's pattern: running_light_smr or running_light_mr (ADR 0051)

	KeyStreamID   = "apptrol.stream.id"       // the audio server's stream index
	KeyStreamName = "apptrol.stream.app_name" // the stream's application.name

	KeyDeviceName         = "apptrol.device.name"          // an input or output device's unique name (ADR 0027)
	KeyDeviceDescription  = "apptrol.device.description"   // an input or output device's description
	KeyDeviceMatches      = "apptrol.device.matches"       // devices that match, comma-separated
	KeyDeviceSelectedBy   = "apptrol.device.selected_by"   // how an output's device was chosen: match or default (OUT-13, ADR 0027)
	KeyDeviceControls     = "apptrol.device.controls"      // output controls on one device: owner, then the control that yields (OUT-04, ADR 0035, ADR 0038)
	KeyDevicePreviousName = "apptrol.device.previous_name" // the default output before a change, "" if none (OUT-03, ADR 0038)

	// What the audio adapter read from and wrote to an output device, and
	// what its new-output guard decided (OUT-05, OUT-13, ADR 0027).
	KeyDeviceIndex          = "apptrol.device.index"   // the audio server's index of an output device
	KeyAudioChannels        = "apptrol.audio.channels" // channels read or written
	KeyChannelPositions     = "apptrol.audio.channel_positions"
	KeyChannelVolumes       = "apptrol.audio.channel_volumes_percent"
	KeyWantedChannelVolumes = "apptrol.audio.wanted_channel_volumes_percent"
	KeyBalanceRatios        = "apptrol.audio.balance.ratios"
	KeyBalanceSource        = "apptrol.audio.balance.source"
	KeyBalanceReason        = "apptrol.audio.balance.reason"
	KeyAudioResult          = "apptrol.audio.result"             // the server's answer to a request: success or failed
	KeyGuardState           = "apptrol.audio.guard.state"        // why the new-output guard set a volume again or not
	KeyGuardRemaining       = "apptrol.audio.guard.remaining_ms" // milliseconds left in the new-output guard

	// Why the adapter ignored an ownership answer for an older identity of an
	// output (CTRL-06, ADR 0027).
	KeyOwnerAnswerGeneration = "apptrol.audio.ownership.answer_generation" // the identity the mixer answered for
	KeyOwnerGeneration       = "apptrol.audio.ownership.generation"        // the newest identity the adapter reported

	KeyAudioServer  = "apptrol.audio.server"  // audio server name and version
	KeyRetryDelay   = "apptrol.retry.delay_s" // seconds until the next attempt
	KeyPort         = "apptrol.controller.port"
	KeyPortInUse    = "apptrol.controller.port_in_use"
	KeyMIDIDevice   = "apptrol.controller.device" // e.g. /dev/snd/midiC1D0
	KeySoundCards   = "apptrol.controller.sound_cards"
	KeyMIDICC       = "apptrol.midi.controller"
	KeyMIDIValue    = "apptrol.midi.value"
	KeyMIDIChannel  = "apptrol.midi.channel"
	KeyControls     = "apptrol.config.controls" // number of assigned controls
	KeyConfigTable  = "apptrol.config.table"    // a configuration table, e.g. inputs (ADR 0026)
	KeyWarning      = "apptrol.warning"         // a warning about a file's contents
	KeyPositions    = "apptrol.state.positions" // number of restored positions
	KeyMutes        = "apptrol.state.mutes"     // number of restored mutes
	KeySolo         = "apptrol.state.solo"      // restored soloed control, "" = none
	KeyDisconnected = "apptrol.controller.reason"
	KeyGrace        = "apptrol.controller.grace" // why a failed open is retried quietly: started, plugged_in or taken_back

	KeyStreamCorked   = "apptrol.stream.corked"     // the stream is paused by its app
	KeyLogLevel       = "apptrol.log.level"         // the log level in use
	KeyLogLevelSource = "apptrol.log.level_source"  // where it comes from: flag or config
	KeyHeldReason     = "apptrol.held.reason"       // why a held state ended without a release
	KeyTalkOver       = "apptrol.talk_over_percent" // the volume apps go down to during talk-over

	KeyButtonMode        = "apptrol.button_mode"         // what a configured button does: a mode, or launcher
	KeyButtonTalkOver    = "apptrol.button_talk_over"    // talk_over = true on an M button
	KeyLauncherDesktopID = "apptrol.launcher.desktop_id" // the app a launcher starts
	KeyLauncherCommand   = "apptrol.launcher.command"    // the command a launcher runs
	KeyLauncherUnit      = "apptrol.launcher.unit"       // the systemd unit an app was started in

	KeyLauncherRunningFoundBy = "apptrol.launcher.running_found_by" // how a running app was found: unit or process
	KeyLauncherRunningUnit    = "apptrol.launcher.running_unit"     // the unit it was found in
	KeyLauncherChecked        = "apptrol.launcher.checked"          // what was looked at when the app was not found

	KeyBusAddress          = "apptrol.desktop.bus_address" // the session bus address in use
	KeyPlayerBusName       = "apptrol.player.bus_name"     // a media player's bus name
	KeyPlayerIdentity      = "apptrol.player.identity"     // its Identity, a name for people
	KeyPlayerDesktopEntry  = "apptrol.player.desktop_entry"
	KeyPlayerStatus        = "apptrol.player.status"         // Playing, Paused or Stopped
	KeyPlayers             = "apptrol.desktop.players"       // number of media players found
	KeyPlayerMatchedBy     = "apptrol.player.matched_by"     // bus_name, identity or desktop_entry
	KeyPlayerIgnoredReason = "apptrol.player.ignored_reason" // other_device, proxy or duplicate
	KeyPlayerCommand       = "apptrol.player.command"        // Play, Pause, Stop, Next or Previous, sent to a player
	KeyPlayerSelection     = "apptrol.player.selection"      // how the media keys chose their player: most_recent or pinned
	KeyPlayerOwnerOld      = "apptrol.player.owner_old"      // a name change's former owner, a unique connection name
	KeyPlayerOwnerNew      = "apptrol.player.owner_new"      // a name change's new owner
	KeyPlayerOwnerKnown    = "apptrol.player.owner_known"    // the owner Apptrol knew for the name

	KeyOSDEvent          = "apptrol.osd.event"           // what an on-screen event is about: volume, mute, …
	KeyOSDValue          = "apptrol.osd.value"           // the percentage it showed
	KeyOSDNotificationID = "apptrol.osd.notification_id" // the notification service's number for it
	KeyOSDCloseReason    = "apptrol.osd.close_reason"    // why it closed: expired, dismissed, closed or undefined
	KeyOSDDropped        = "apptrol.osd.dropped"         // how many of its log records did not fit, as the log was too slow

	KeyTrayLevel  = "apptrol.tray.level"  // the tray icon's level on "tray icon level changed": ok, warning or problem (TRAY-07, ADR 0053 section 6)
	KeyTrayReason = "apptrol.tray.reason" // the first current tray condition on that record: audio_outage, no_config, controller_missing or reload_rejected, none when OK; led_output_failing joins with the LED write fault (#371, ADR 0054)

	KeySessionBusAddress = "apptrol.session.bus_address"        // the system bus address in use
	KeySessionResend     = "apptrol.session.resend"             // which repeat of the LEDs after a wake-up: 1, 2, 3
	KeySessionID         = "apptrol.session.id"                 // logind's id of the user's graphical session
	KeyScreenState       = "apptrol.screen.state"               // unlocked, locked, inactive or unknown
	KeyScreenReason      = "apptrol.screen.reason"              // why the state is unknown
	KeySeatFront         = "apptrol.seat.front"                 // whose session is in front at the seat (ADR 0029)
	KeyAtLoginScreen     = "apptrol.controller.at_login_screen" // keep or release (CFG-24)

	KeyStatus = "apptrol.status" // the text of the unit's Status line (SVC-13)
)

// Error types (error.type): what went wrong, in a few fixed words, so records
// can be filtered by it.
const (
	ErrConfigInvalid         = "config_invalid"
	ErrConfigUnreadable      = "config_unreadable"
	ErrConfigRemoved         = "config_removed"
	ErrExampleNotCreated     = "example_not_created"
	ErrLogSetup              = "log_setup_failed"
	ErrStateUnreadable       = "state_unreadable"
	ErrStateNotSaved         = "state_not_saved"
	ErrAudioUnreachable      = "audio_server_unreachable"
	ErrAudioLost             = "audio_connection_lost"
	ErrAudioTimeout          = "audio_request_timed_out"
	ErrAudioApply            = "audio_change_failed"
	ErrControllerBusy        = "controller_busy"
	ErrControllerDenied      = "controller_permission_denied"
	ErrControllerOpen        = "controller_open_failed"
	ErrLEDFailed             = "led_failed"
	ErrDesktopUnreachable    = "desktop_bus_unreachable"
	ErrDesktopLost           = "desktop_bus_lost"
	ErrPlayerUnreadable      = "media_player_unreadable"
	ErrMediaCommand          = "media_command_failed"
	ErrTrayRegister          = "tray_register_failed"
	ErrTrayUpdate            = "tray_update_failed"
	ErrAppStart              = "app_start_failed"
	ErrRunningCheck          = "running_check_failed"
	ErrDesktopFileUnreadable = "desktop_file_unreadable"
	ErrSystemBusUnreachable  = "system_bus_unreachable"
	ErrSystemBusLost         = "system_bus_lost"
	ErrScreenUnreadable      = "screen_state_unreadable"
	ErrSeatUnreadable        = "seat_unreadable"
	ErrStatusNotSent         = "status_not_sent"
	ErrNoNotificationDaemon  = "notification_daemon_missing"
	ErrNotificationNotSent   = "notification_send_failed"
)

// Component returns the apptrol.component attribute.
func Component(name string) slog.Attr { return slog.String(KeyComponent, name) }

// Error returns the attributes of an error: its type and, if err is not nil,
// its text as exception.message.
func Error(errType string, err error) slog.Attr {
	attrs := []slog.Attr{slog.String(KeyErrorType, errType)}
	if err != nil {
		attrs = append(attrs, slog.String(KeyExceptionMessage, OneLine(err.Error())))
	}
	// An empty group key inlines the attributes into the record (log/slog).
	return slog.Attr{Key: "", Value: slog.GroupValue(attrs...)}
}

// OneLine joins the lines of s with "; " so that every record stays on one
// line (LOG-13). Leading list markers such as "  - " are dropped.
func OneLine(s string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var parts []string
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }) {
		l = strings.TrimSpace(l)
		l = strings.TrimSpace(strings.TrimPrefix(l, "- "))
		if l != "" {
			parts = append(parts, l)
		}
	}
	return strings.Join(parts, "; ")
}

// ValidKey reports whether name follows the naming rules (LOG-11): lower-case
// letters, digits and underscores, in dot-separated parts.
func ValidKey(name string) bool {
	if name == "" {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if part == "" || part[0] == '_' || part[len(part)-1] == '_' {
			return false
		}
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '_' {
				return false
			}
		}
	}
	return true
}
