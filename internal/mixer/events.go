package mixer

import (
	"log/slog"
	"time"

	"github.com/Dzobash/apptrol/internal/leds"
)

// Event is something that happened. The service passes events to Handle.
type Event interface{ isEvent() }

// ControlMoved reports that a slider or knob moved to Value (0–127).
type ControlMoved struct {
	Control Control
	Value   int
}

// ButtonPressed reports a column button press.
type ButtonPressed struct {
	Button ButtonKind
	Column int
}

// ButtonReleased reports that a column button was let go. Only held states
// use it (INPUT-08); the controller's buttons must be Momentary (HW-01).
type ButtonReleased struct {
	Button ButtonKind
	Column int
}

// TransportPressed reports a transport button press.
type TransportPressed struct{ Button TransportButton }

// ControllerConnected reports that the controller (re)appeared; all LEDs are
// sent. Resync marks the repeats sent shortly after a connect, because the
// controller ignores LED messages while it starts up (LED-07).
//
// Epoch is the TakeController epoch the session was opened under (0 before
// any release). A session opened before a release can still have its connect
// queued behind it; the mixer reopens input only for the current epoch
// (SVC-09, INPUT-07).
type ControllerConnected struct {
	Resync bool
	Epoch  uint64
}

// ControllerDisconnected reports that the controller is gone. Held states
// end: their release would never arrive (INPUT-07).
type ControllerDisconnected struct{}

// SystemResumed reports that the computer woke up from sleep or hibernation;
// all LEDs are sent. The controller lost power while the computer slept and
// starts with its LEDs off, but stays connected, so ControllerConnected does
// not come (LED-09).
type SystemResumed struct{}

// ScreenChanged reports whether the user's screen is unlocked, locked, behind
// another user's session, or unknown. Launchers start apps only while it is
// unlocked (LAUNCH-13, ADR 0024).
type ScreenChanged struct{ State ScreenState }

// ScreenState is the state of the user's graphical session, as logind
// reports it.
type ScreenState string

// The screen states (ADR 0024).
const (
	ScreenUnlocked ScreenState = "unlocked" // unlocked and in front: launchers start
	ScreenLocked   ScreenState = "locked"   // LockedHint is true
	ScreenInactive ScreenState = "inactive" // another session is in front (Active is false)
	ScreenUnknown  ScreenState = "unknown"  // it cannot be told
)

// SeatChanged reports whose session is in front at the computer's seat, as
// logind reports it. Apptrol holds the controller unless another user's
// session is in front (SVC-08, ADR 0029). SessionID is logind's id of the
// session in front, "" if none.
type SeatChanged struct {
	Front     SeatFront
	SessionID string
}

// SeatFront says whose session is in front at the seat (apptrol.seat.front).
type SeatFront string

// Who can be in front (ADR 0029).
const (
	FrontThisUser    SeatFront = "this_user"    // a session of the user running Apptrol
	FrontOtherUser   SeatFront = "other_user"   // a session of another user
	FrontLoginScreen SeatFront = "login_screen" // the login screen (a greeter session)
	FrontNobody      SeatFront = "nobody"       // no session in front, or no seat
	FrontUnknown     SeatFront = "unknown"      // it cannot be told: hold the controller as before (SVC-12)
)

// AudioSnapshot carries the full list of streams and devices, sent on
// (re)connect or a full re-read on the same connection (SVC-04).
type AudioSnapshot struct {
	Streams []Stream
	// StreamVolumes carries each stream's current volume (0–1, above 1 when
	// boosted) by stream ID. Absent means unknown, so talk-over leaves a stream
	// already at or below its level alone even on startup or resync (INPUT-04, #291).
	StreamVolumes map[uint32]float64
	// Resync is present only for a fresh read on the same connection.
	Resync  *StreamResync
	Devices []Device
	Outputs []Device // output devices, PulseAudio "sinks" (OUT-12, ADR 0027)
	// DefaultOutput is the name of the server's default output, "" if none
	// (OUT-03, ADR 0038). It may name a device not reported yet.
	DefaultOutput string
	DefaultInput  string // server's default capture device (INPUT-09, ADR 0038)
}

// StreamResync reconciles surviving streams after a full re-read on the same
// connection. Through is the last stream volume action handled before the read;
// later actions can overtake a queued snapshot (SVC-04).
//
// After a resync, stream volume priority is:
//
//	control move > guard > outside change > talk-over step
type StreamResync struct {
	Through uint64
	// ReleaseThrough is the last ReleaseStream handled before the read.
	// A later release discards old guard and missed-write facts carried by
	// a queued snapshot (CTRL-06, PRIO-04, SVC-04, #292).
	ReleaseThrough uint64
	// Streams holds per-stream facts needed to reconcile surviving streams.
	// Streams without a missed write or an active guard are absent.
	Streams map[uint32]ResyncStream
}

// ResyncStream describes what the audio adapter observed for one surviving
// stream across a resync (SVC-04, PRIO-01, PRIO-02, PRIO-03, INPUT-04, INPUT-06).
type ResyncStream struct {
	// MissedSince is the sequence number of the first missed mixer
	// SetStreamVolume for this stream, or 0 if no mixer write was missed.
	MissedSince uint64
	// Guarded reports that the stream is still inside its new-stream guard
	// window with a wanted volume (PRIO-03).
	Guarded bool
	// Missed reports that a write for this stream (from the mixer or the
	// new-stream guard) was missed before the read.
	Missed bool
	// Retry reports that the read level matches either the pre-stall level or
	// the first sent write, so no outside change was proved (PRIO-02).
	Retry bool
}

// AudioLost reports that the audio adapter started or a connection ended.
// Only an AudioSnapshot makes stream observations current again, and ends
// the audio outage the first AudioLost opened (LED-12, ADR 0051).
type AudioLost struct{}

// StreamAdded reports a playback stream that appeared or changed its properties.
// Volume and VolumeKnown report its initial level when the adapter knows it, so
// talk-over never raises a quiet stream that appears or is assigned later
// (INPUT-04, INPUT-06, #291).
type StreamAdded struct {
	Stream      Stream
	Volume      float64
	VolumeKnown bool
}

// StreamRemoved reports that a playback stream is gone.
type StreamRemoved struct{ ID uint32 }

// DeviceAdded reports a capture device that appeared.
type DeviceAdded struct{ Device Device }

// DeviceRemoved reports that a capture device is gone.
type DeviceRemoved struct{ Name string }

// OutputAdded reports an output device (a PulseAudio "sink") that appeared,
// or whose description changed (OUT-12, ADR 0027).
type OutputAdded struct{ Device Device }

// OutputRemoved reports that an output device is gone (OUT-12, ADR 0027).
type OutputRemoved struct{ Name string }

// DefaultOutputChanged reports that the audio server's default output is now
// Name, "" if there is none, e.g. after another output was chosen in the
// desktop's sound settings (OUT-03, ADR 0038).
type DefaultOutputChanged struct{ Name string }

// DefaultInputChanged follows the server's default microphone (INPUT-09, ADR 0038).
type DefaultInputChanged struct{ Name string }

// OutputMuteChanged reports an outside output mute (OUT-05, MUTE-07, ADR 0027).
type OutputMuteChanged struct {
	Name  string
	Muted bool
}

// StreamMuteChanged reports that a playback stream was muted or unmuted by
// someone other than Apptrol, e.g. in the desktop's volume applet (MUTE-07).
type StreamMuteChanged struct {
	ID    uint32
	Muted bool
}

// StreamVolumeChanged reports that a playback stream's volume was changed by
// someone other than Apptrol, e.g. in the desktop's volume applet (0–1, above 1
// when boosted). Apptrol filters out echoes of its own writes and rejected
// new-stream restores in the adapter. The mixer never reverts an outside change
// (PRIO-02) and drops any volume talk-over meant to restore for that stream
// (INPUT-04, #291).
type StreamVolumeChanged struct {
	ID     uint32
	Volume float64
}

// StreamCorkChanged reports that a playback stream was paused (corked) or
// resumed by its app, e.g. a paused browser tab (MEDIA-10). Only the app can
// cork its stream; Apptrol only observes it.
type StreamCorkChanged struct {
	ID     uint32
	Corked bool
}

// DeviceMuteChanged reports that a capture device was muted or unmuted by
// someone other than Apptrol, e.g. with the desktop's microphone mute key (MUTE-07).
type DeviceMuteChanged struct {
	Name  string
	Muted bool
}

// DeviceMuteResult reports the outcome of a SetDeviceMute write (ADR 0049).
type DeviceMuteResult struct {
	Device     string
	Muted      bool
	Err        error
	AwaitAudio bool // recovery comes from device removal or a reconnect snapshot
}

// DeviceMuteUnconfirmed reports that a write the adapter made on its own for
// an owned device failed, such as restoring a mute the audio server changed
// on a new device (KeepDevice). The device may hold a mute Apptrol did not
// ask for (INPUT-03, ADR 0049).
type DeviceMuteUnconfirmed struct {
	Device     string
	Err        error
	AwaitAudio bool // the connection broke: a reconnect snapshot settles it (SVC-04)
}

// DeviceMuteRetry asks the mixer to reconsider an unconfirmed mute (ADR 0049).
type DeviceMuteRetry struct {
	Device string
	Seq    uint64 // identifies the service's timer
}

// PlayerSnapshot carries every media player on the session bus, sent on
// (re)connect to the bus. It replaces every player the mixer knew (DESK-02).
type PlayerSnapshot struct{ Players []Player }

// DesktopDisconnected reports that the connection to the session bus was lost.
// The mixer forgets every media player until the next PlayerSnapshot on
// reconnect, so stale playback indicators do not stay lit during an outage
// (DESK-02, MEDIA-09, SVC-13, ADR 0033).
type DesktopDisconnected struct{}

// PlayerAdded reports a media player that appeared (MEDIA-01).
type PlayerAdded struct{ Player Player }

// PlayerRemoved reports that a media player is gone.
type PlayerRemoved struct{ BusName string }

// PlayerStatusChanged reports a player's new PlaybackStatus.
//
// ReceivedAt is a timestamp carrying Go's monotonic clock reading recorded when
// the adapter received this report, before it could queue behind player
// discovery or channel backpressure. Once the mixer has a timestamped answer
// window for a Play or Pause command (PlayerCommandWindow), only a report with
// a non-zero ReceivedAt in [sentAt, deadline) answers that wait; an
// untimestamped report cannot answer a timestamped wait (OSD-12, #396).
type PlayerStatusChanged struct {
	BusName    string
	Status     string
	ReceivedAt time.Time
}

// ActionFailed reports that the audio server did not take Action, or that a player's
// command was not sent, so that the screen does not call it done (OSD-12). It returns no
// actions: nothing is repeated because of it.
type ActionFailed struct {
	Action Action
	Gone   bool // what it was for had just ended
}

// Elapsed reports that the service's wait requested by After has expired.
type Elapsed After

// ConfigChanged carries a new, valid configuration (CFG-06).
type ConfigChanged struct{ Setup Setup }

func (ControlMoved) isEvent()           {}
func (ButtonPressed) isEvent()          {}
func (ButtonReleased) isEvent()         {}
func (ControllerDisconnected) isEvent() {}
func (TransportPressed) isEvent()       {}
func (ControllerConnected) isEvent()    {}
func (SystemResumed) isEvent()          {}
func (ScreenChanged) isEvent()          {}
func (SeatChanged) isEvent()            {}
func (AudioSnapshot) isEvent()          {}
func (AudioLost) isEvent()              {}
func (StreamAdded) isEvent()            {}
func (StreamRemoved) isEvent()          {}
func (DeviceAdded) isEvent()            {}
func (DeviceRemoved) isEvent()          {}
func (OutputAdded) isEvent()            {}
func (OutputRemoved) isEvent()          {}
func (OutputMuteChanged) isEvent()      {}
func (DefaultOutputChanged) isEvent()   {}
func (DefaultInputChanged) isEvent()    {}
func (StreamMuteChanged) isEvent()      {}
func (StreamVolumeChanged) isEvent()    {}
func (StreamCorkChanged) isEvent()      {}
func (DeviceMuteChanged) isEvent()      {}
func (DeviceMuteResult) isEvent()       {}
func (DeviceMuteUnconfirmed) isEvent()  {}
func (DeviceMuteRetry) isEvent()        {}
func (ConfigChanged) isEvent()          {}
func (PlayerSnapshot) isEvent()         {}
func (DesktopDisconnected) isEvent()    {}
func (PlayerAdded) isEvent()            {}
func (PlayerRemoved) isEvent()          {}
func (PlayerStatusChanged) isEvent()    {}
func (ActionFailed) isEvent()           {}
func (Elapsed) isEvent()                {}

// Action is something the service must do.
type Action interface{ isAction() }

// SetStreamVolume sets a playback stream's volume; Volume is 0–1 (1 = 100 %).
type SetStreamVolume struct {
	StreamID uint32
	Volume   float64
}

// PlayerCommand sends a command to a media player. Play and pause are always
// one of the two, never the toggle PlayPause (MEDIA-04).
//
// Connection is the unique name of the D-Bus connection that owned BusName
// when the mixer chose it, "" for a player without one. The adapter sends the
// command there, so it still reaches the chosen program when BusName has moved
// to another one that the mixer has not heard of yet (MEDIA-04, MEDIA-07,
// ADR 0018, #278).
//
// BusSession is the player's Player.BusSession. The adapter drops a command
// whose bus session is not its current one: after a bus restart, the old
// Connection can belong to another program (DESK-02, MEDIA-04, ADR 0018,
// #278).
type PlayerCommand struct {
	BusName    string
	Connection string
	BusSession uint64
	Command    string // one of the Command constants
}

// LaunchApp starts an app for a launcher button (LAUNCH-01). The service
// passes it to the launcher, which does not wait for the app.
type LaunchApp struct {
	Button LED
	Launch Launch
}

// WaitReason identifies a waiting decision and its delay in the service.
type WaitReason uint8

const (
	// WaitPlayerPause holds the playback LEDs through short pauses (MEDIA-09, ADR 0033).
	WaitPlayerPause WaitReason = iota + 1
	// WaitSolo waits for sustained silence on the soloed app (SOLO-08, ADR 0051).
	WaitSolo
	// WaitAudio waits, from the first AudioLost of an outage, for an
	// AudioSnapshot before the audio-server pattern starts (LED-12, ADR 0051).
	WaitAudio
	// WaitAnswer waits for a player to report the state it was asked for. After it,
	// the state is not an answer any more (OSD-12, ADR 0052).
	WaitAnswer
	// WaitReasonCount marks the end of the range of valid reasons (ADR 0051).
	WaitReasonCount
)

// After asks the service to return Elapsed after the delay for Reason
// (ADR 0051, ADR 0015). Key identifies the subject within that reason.
type After struct {
	Reason WaitReason
	Key    string
	Seq    uint64
}

// Player commands (MPRIS method names).
const (
	CommandPlay     = "Play"
	CommandPause    = "Pause"
	CommandStop     = "Stop"
	CommandNext     = "Next"
	CommandPrevious = "Previous"
)

// SetStreamMute mutes or unmutes a playback stream.
type SetStreamMute struct {
	StreamID uint32
	Muted    bool
}

// ReleaseStream stops defending a playback stream's previous assignment.
// Unmute releases an active mute if the stream has no new owner (CTRL-06).
type ReleaseStream struct {
	StreamID uint32
	Unmute   bool
}

// SetDeviceVolume sets a capture device's volume; Volume is 0–1.
type SetDeviceVolume struct {
	Device string
	Volume float64
}

// SetOutputVolume sets an output device's volume; Volume is 0–1, up to
// MaxBoost with a raised max_volume (OUT-01, ADR 0027). It is its own type, not
// SetDeviceVolume: an input and an output may share a name prefix, and the
// audio server keeps them apart as sources and sinks.
type SetOutputVolume struct {
	Device string
	Volume float64
}

// SetOutputMute sets the owning control's output mute (OUT-06, ADR 0035).
type SetOutputMute struct {
	Device string
	Muted  bool
}

// ReleaseOutput tells the audio adapter that no control holds the output
// device any more, after a reload or a change of devices: whatever Apptrol
// set on it is no longer Apptrol's to defend, so a volume changed elsewhere
// stays (OUT-01, CTRL-06, ADR 0027). The adapter forgets the volume its
// new-output guard defends; the device's volume itself is left as it is.
type ReleaseOutput struct {
	Device     string
	Generation uint64 // the reported read being answered (CTRL-06, ADR 0027)
}

// KeepOutput tells the audio adapter that a control still holds the output
// device after it appeared, or after its name or description changed: the
// adapter waits for the newest generation's answer before defending the
// volume last read, and checks it now (OUT-05, CTRL-06, ADR 0027). A change
// that leaves the device to no control gives ReleaseOutput instead.
type KeepOutput struct {
	Device     string
	Generation uint64 // the reported read being answered (CTRL-06, ADR 0027)
}

// ForgetOutputVolume tells the audio adapter that the control now holding the
// output device sets no volume until it is moved: a default-output control
// took over a device another owner held: a fixed target, perhaps the same
// target before a reload, or another default control (OUT-03, ADR 0038
// point 6). The
// adapter's new-output guard stops defending that volume and keeps defending
// the mute. It never resumes defense, so it needs no generation (CTRL-06);
// the next SetOutputVolume, from a move, is defended again.
type ForgetOutputVolume struct {
	Device string
}

// SetDeviceMute mutes or unmutes a capture device.
type SetDeviceMute struct {
	Device string
	Muted  bool
}

// ScheduleDeviceMuteRetry asks the service to back off before another attempt.
type ScheduleDeviceMuteRetry struct{ Device string }

// CancelDeviceMuteRetry ends the service's retry timer and resets its backoff.
type CancelDeviceMuteRetry struct{ Device string }

// ReleaseDevice stops defending a microphone no control owns (INPUT-09, ADR 0038).
type ReleaseDevice struct {
	Device     string
	Generation uint64
}

// KeepDevice answers the newest input identity before defense resumes (INPUT-09, ADR 0038).
type KeepDevice struct {
	Device     string
	Generation uint64
}

// ForgetDeviceVolume ends an earlier owner's volume defense (INPUT-09, ADR 0038).
type ForgetDeviceVolume struct{ Device string }

// SetLED sets the underlying pattern of one LED (LED-10, ADR 0051).
type SetLED struct {
	LED     LED
	Pattern leds.Pattern
}

// ResendLEDs asks the driver to send the full current frame (LED-07, LED-09).
type ResendLEDs struct{}

// StartLEDAnswer briefly covers an LED, replacing any previous answer.
type StartLEDAnswer struct {
	LED    LED
	Answer leds.Answer
}

// EndLEDAnswer ends a running answer on the LEDs of Column (S, M and R), or
// any running answer when Column is 0. It is harmless when there is none
// (LED-11, ADR 0051 section 1).
type EndLEDAnswer struct{ Column int }

// ReleaseController tells the service to let go of the controller: another
// user's session is in front (SVC-09, ADR 0029). The service turns every LED
// off, then closes the controller and stops looking for it.
type ReleaseController struct{}

// TakeController tells the service to look for the controller again at once,
// after ReleaseController; it connects as after being plugged in (LED-07).
// Every release starts a new Epoch; the controller reports it back in the
// ControllerConnected of each session opened after this take (SVC-09).
type TakeController struct{ Epoch uint64 }

// StateChanged tells the service that the persistent state changed; it saves it (debounced).
type StateChanged struct{}

// Notice is a message for the log (LOG-09).
type Notice struct {
	Level slog.Level
	Msg   string
	Attrs []any
}

func (SetStreamVolume) isAction()    {}
func (SetStreamMute) isAction()      {}
func (ReleaseStream) isAction()      {}
func (SetDeviceVolume) isAction()    {}
func (SetDeviceMute) isAction()      {}
func (ReleaseDevice) isAction()      {}
func (KeepDevice) isAction()         {}
func (ForgetDeviceVolume) isAction() {}
func (SetOutputVolume) isAction()    {}
func (SetOutputMute) isAction()      {}
func (ReleaseOutput) isAction()      {}
func (KeepOutput) isAction()         {}
func (ForgetOutputVolume) isAction() {}
func (SetLED) isAction()             {}
func (ResendLEDs) isAction()         {}
func (StartLEDAnswer) isAction()     {}
func (EndLEDAnswer) isAction()       {}
func (StateChanged) isAction()       {}
func (Notice) isAction()             {}
func (PlayerCommand) isAction()      {}
func (LaunchApp) isAction()          {}
func (After) isAction()              {}
func (ReleaseController) isAction()  {}
func (TakeController) isAction()     {}

func (ScheduleDeviceMuteRetry) isAction() {}
func (CancelDeviceMuteRetry) isAction()   {}
