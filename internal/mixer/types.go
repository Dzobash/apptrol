// Package mixer holds Apptrol's behavior: which control drives which app,
// volume, mute, solo, LED states and what new streams get.
//
// The mixer does no I/O. The service feeds it events (Handle) and carries out
// the actions it returns, so every rule here is tested without hardware or
// PipeWire (QA-06, ADR 0015).
package mixer

import (
	"fmt"
	"strings"
)

// NumColumns is the number of controller columns (slider, knob, S/M/R).
const NumColumns = 8

// MaxValue is the highest MIDI control value; it maps to the target's
// MaxVolume (100 % unless configured otherwise).
const MaxValue = 127

// MaxBoost is the highest volume a target may reach: 1.5 = 150 % (CTRL-03).
const MaxBoost = 1.5

// ControlKind is a kind of continuous control.
type ControlKind int

// Control kinds.
const (
	Slider ControlKind = iota
	Knob
)

func (k ControlKind) String() string {
	if k == Knob {
		return "knob"
	}
	return "slider"
}

// Control is a slider or knob in column 1–8.
type Control struct {
	Kind   ControlKind
	Column int
}

func (c Control) String() string { return fmt.Sprintf("%s%d", c.Kind, c.Column) }

// Valid reports whether the column is in range.
func (c Control) Valid() bool { return c.Column >= 1 && c.Column <= NumColumns }

// ParseControl parses a control name such as "slider3" or "knob8".
func ParseControl(s string) (Control, bool) {
	var c Control
	var rest string
	switch {
	case strings.HasPrefix(s, "slider"):
		c.Kind, rest = Slider, s[len("slider"):]
	case strings.HasPrefix(s, "knob"):
		c.Kind, rest = Knob, s[len("knob"):]
	default:
		return Control{}, false
	}
	if len(rest) != 1 || rest[0] < '1' || rest[0] > '0'+NumColumns {
		return Control{}, false
	}
	c.Column = int(rest[0] - '0')
	return c, true
}

// ButtonKind is a column button.
type ButtonKind int

// Column buttons.
const (
	ButtonS ButtonKind = iota // solo
	ButtonM                   // mute
	ButtonR                   // reserved (BTN-01)
)

var buttonNames = [...]string{"S", "M", "R"}

func (b ButtonKind) String() string {
	if b >= 0 && int(b) < len(buttonNames) {
		return buttonNames[b]
	}
	return fmt.Sprintf("button%d", int(b))
}

// LED identifies one LED: a column button (S/M/R in column 1–8) or a
// transport button (Transport set, Column 0).
type LED struct {
	Button    ButtonKind
	Column    int
	Transport TransportButton // non-zero for transport LEDs
}

func (l LED) String() string {
	if l.Transport != 0 {
		return l.Transport.String()
	}
	return fmt.Sprintf("%s%d", l.Button, l.Column)
}

// TransportButton identifies a non-column button (BTN-01, LED-06).
type TransportButton int

// Transport buttons of the nanoKONTROL2.
const (
	NoTransport TransportButton = iota
	TrackPrev
	TrackNext
	Cycle
	MarkerSet
	MarkerPrev
	MarkerNext
	Rewind
	FastForward
	Stop
	Play
	Record
)

var transportNames = [...]string{"none", "track◀", "track▶", "cycle", "marker set", "marker◀", "marker▶", "◀◀", "▶▶", "■", "▶", "●"}

func (t TransportButton) String() string {
	if t >= 0 && int(t) < len(transportNames) {
		return transportNames[t]
	}
	return fmt.Sprintf("transport%d", int(t))
}

// AllTransport lists every transport button.
var AllTransport = []TransportButton{TrackPrev, TrackNext, Cycle, MarkerSet, MarkerPrev, MarkerNext, Rewind, FastForward, Stop, Play, Record}

// TargetKind says what a target controls.
type TargetKind int

// Target kinds.
const (
	App    TargetKind = iota // playback streams of an application
	Input                    // one capture device
	Output                   // one output device, chosen by match (OUT-01, ADR 0027)
)

// String is the name the configuration uses: "app", "input" or "output".
func (k TargetKind) String() string {
	switch k {
	case Input:
		return "input"
	case Output:
		return "output"
	}
	return "app"
}

// Target is something a control acts on (config: [apps.<id>]).
type Target struct {
	ID    string
	Name  string
	Kind  TargetKind
	Match []string // case-insensitive fragments
	// Player holds, on a fixed output, case-insensitive fragments of the media
	// players whose sound goes there. They are matched as an app's Match is,
	// so R on the output's column plays and pauses them (MEDIA-12, ADR 0045).
	// Apps find their players through Match; inputs have none.
	Player []string
	// FollowsDefault selects the server's default for this device kind rather
	// than matching (INPUT-09, OUT-03, ADR 0038).
	FollowsDefault bool
	// MaxVolume is the volume at the top of the control: 1 = 100 %, up to
	// MaxBoost. 0 means 1.
	MaxVolume float64
	// TalkOverVolume is, on an input, the volume in percent (0–100) that apps
	// go down to during talk-over (INPUT-04, CFG-16). The configuration sets
	// it, DefaultTalkOverVolume unless the file says otherwise.
	TalkOverVolume int
}

// DefaultTalkOverVolume is the talk-over volume of an input that sets none (CFG-16).
const DefaultTalkOverVolume = 25

// Mode is what a button does: M and S on an input column (INPUT-01, ADR 0020),
// R on any column (MEDIA-07), or Marker Set (MEDIA-13).
type Mode int

// Button modes. ModeDefault is the button's default: on an input column mute
// for M, cough for S (off when M is in hold-to-talk) and off for R; on an app
// column, and on an output column with a player list, play_pause for R
// (MEDIA-07, MEDIA-12, ADR 0045). Marker Set defaults to show_player (CFG-25).
const (
	ModeDefault    Mode = iota
	ModeOff             // the button does nothing
	ModeMute            // M: press to mute, press again to go live
	ModeHoldToTalk      // M: live only while held
	ModeCough           // S: muted while held
	ModeTalkOver        // S: apps go down while held
	ModePlayPause       // R: play or pause the column's app, or its output's players
	ModeLauncher        // R: starts an app (LAUNCH-01)
	ModeShowPlayer      // Marker Set: shows which player the media keys control
)

var modeNames = [...]string{"default", "off", "mute", "hold_to_talk", "cough", "talk_over", "play_pause", "launcher", "show_player"}

// String is the name the configuration uses, e.g. "hold_to_talk".
func (m Mode) String() string {
	if m >= 0 && int(m) < len(modeNames) {
		return modeNames[m]
	}
	return fmt.Sprintf("mode%d", int(m))
}

// Setup is the part of the configuration the mixer needs.
type Setup struct {
	Layout      string             // name of the active layout, for the log; "" = "default"
	Targets     map[string]Target  // by id
	Assignments map[Control]string // control -> target id
	// Buttons sets the column buttons (Column 1–8) and Marker Set's mode
	// (Transport: MarkerSet). A missing entry is the default.
	Buttons map[LED]Button
	// MediaPlayer is the id of the app, or of an output with a player list,
	// the media keys are pinned to, "" for the player that most recently
	// started playing (MEDIA-06, CFG-15, ADR 0045).
	MediaPlayer string
	// Launchers are the buttons that start apps: Record, the Marker buttons
	// (LED{Transport: …}) and R buttons (LED{Button: ButtonR, …}) (LAUNCH-01).
	Launchers map[LED]Launch
	// ReleaseAtLoginScreen lets go of the controller while the login screen
	// is in front: [controller] at_login_screen = "release" (SVC-10, CFG-24).
	ReleaseAtLoginScreen bool
}

// Launch is what a launcher button starts: an installed app by its desktop
// ID, or a command (a program and its arguments).
type Launch struct {
	DesktopID     string
	Command       []string
	SkipIfRunning bool // if_running = "skip" (LAUNCH-06)
	WhenLocked    bool // when_locked = true: also while locked (LAUNCH-14, ADR 0024)
	// Name is the configured `name`. Nil means the key was omitted; a non-nil
	// empty or blank name is an explicit override that cannot be shown. It is
	// only shown: it changes nothing about how the launcher runs (OSD-06).
	Name *string
}

// Button is the configured mode of a button and its options.
type Button struct {
	Mode Mode
	// TalkOver, on M: apps go down while the input is live through M (INPUT-04).
	TalkOver bool
}

// Stream is a playback stream (a PulseAudio "sink input").
type Stream struct {
	ID      uint32
	AppName string // application.name
	Binary  string // application.process.binary
	Corked  bool   // paused by the app itself (MEDIA-10); changes come as StreamCorkChanged
}

// SameStream reports whether a and b are the same stream with the same
// identity, ignoring state such as Corked. A changed identity (e.g. a new
// application.name) makes the stream count as new; a changed state does not.
func SameStream(a, b Stream) bool {
	return a.ID == b.ID && a.AppName == b.AppName && a.Binary == b.Binary
}

// Player is a media player on the session bus (MPRIS, ADR 0018).
type Player struct {
	BusName string // org.mpris.MediaPlayer2.<name>
	// Connection is the unique D-Bus connection name that owns BusName, e.g.
	// ":1.7". Names with the same non-empty Connection belong to one program
	// and share one MPRIS object (MEDIA-01, MEDIA-09, ADR 0018, #278).
	Connection string
	// BusSession numbers the session bus connection on which the desktop
	// adapter found the player; a new connection after a bus restart gets a
	// new number. Connection names are unique only within one bus, so a new
	// bus can give a used one to another program (DESK-02, MEDIA-04, ADR 0018,
	// #278).
	BusSession   uint64
	Identity     string // a name for people, e.g. "Spotify"
	DesktopEntry string // its desktop ID, if it reports one
	Status       string // PlaybackStatus: Playing, Paused or Stopped
}

// Device is a capture device (a PulseAudio "source") or an output device (a
// "sink", OUT-12, ADR 0027).
type Device struct {
	Name        string // unique name, e.g. alsa_input.usb-… or alsa_output.usb-…
	Description string // human-readable, e.g. "GoXLR Mini Mic"
	// Generation identifies a device read reported by the adapter. The mixer
	// only echoes it in ownership answers (INPUT-09, CTRL-06, ADR 0015, ADR 0038).
	Generation uint64
}

// State is what the mixer persists (STATE-01): known control positions, the
// mutes (M, or taken over from outside Apptrol, MUTE-07) and the soloed
// column (STATE-04).
type State struct {
	Positions map[Control]int
	Muted     map[Control]bool
	Solo      int // soloed slider column, 0 = none
}
