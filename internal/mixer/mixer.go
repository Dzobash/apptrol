package mixer

import (
	"log/slog"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
)

// Mixer is Apptrol's state machine. It is not safe for concurrent use: the
// service's single event loop owns it (ADR 0015).
type Mixer struct {
	setup     Setup
	controlOf map[string]Control  // target id -> its control
	fragments map[string][]string // target id -> lower-case match fragments
	// playerFragments holds, by target id, the lower-case fragments media
	// players are matched against: an app's match list, an output's player
	// list; none for inputs and outputs without one (MEDIA-03, MEDIA-12,
	// ADR 0045).
	playerFragments map[string][]string

	positions map[Control]int  // known physical positions (PRIO-04: absent = unknown)
	muted     map[Control]bool // user mutes: M (MUTE-01) or from outside Apptrol (MUTE-07)
	solo      int              // soloed column, 0 = none (SOLO-*)
	held      map[LED]bool     // M and S buttons held in a held mode (INPUT-*); never saved
	stopping  bool             // Shutdown ran: talk-over is over (INPUT-07)

	soloFeedback soloFeedback   // wait and log state for the current solo (SOLO-08)
	audioState   audioKnowledge // whether the stream list is current (ADR 0051)
	// audioSession numbers the audio server's connection periods: it grows at
	// every loss and at every reconnect. The devices of another period keep
	// their own volumes, which nobody reported in this one, so volume
	// feedback told in one period is not true in another (OSD-12, OSD-13,
	// ADR 0038).
	audioSession int
	playersKnown bool // whether the player list is current (ADR 0051)

	streams          map[uint32]*streamInfo
	volumeSeq        uint64             // orders volume actions against queued resyncs (SVC-04)
	releaseSeq       uint64             // orders ReleaseStream actions against queued resyncs (CTRL-06, SVC-04)
	devices          map[string]Device  // by name
	deviceFor        map[string]string  // input target id -> chosen device name
	defaultInput     string             // server's default capture device (INPUT-09, ADR 0038)
	blockedInputs    map[string]string  // first control owns overlaps (INPUT-09, ADR 0038)
	defaultInputHeld map[string]Control // previous default owners (INPUT-09, ADR 0038)
	outputs          map[string]Device  // output devices by name (OUT-12, ADR 0027)
	outputFor        map[string]string  // output target id -> chosen device name (OUT-02)
	// blockedOutputs records targets whose chosen device belongs to an earlier
	// control, to ignore their buttons and log conflicts once (OUT-04, ADR 0035).
	blockedOutputs map[string]string
	outputMuteSent map[string]bool // last output mute sent (OUT-06, ADR 0027)
	// The devices whose last mute was refused, for the screen only (OSD-12).
	deviceMuteFailed, outputMuteFailed map[string]bool
	told                               *told // nil: nothing that still holds
	toldOver                           bool
	defaultOutput                      string // the server's default output, "" = none (OUT-03, ADR 0038)
	// defaultHeld records, for each device a default-output target held at the
	// last choice, that target's control. Any other owner before (a fixed
	// target, the same target before a reload made it follow the default, or
	// another default control) may still have its volume defended by the
	// adapter (ForgetOutputVolume, ADR 0038 point 6, #191 review).
	defaultHeld map[string]Control

	players        map[string]*playerInfo // media players by bus name (MEDIA-01, MEDIA-03)
	playSeq        int                    // counts players starting to play (lastPlaying)
	waitSeq        uint64                 // counts waits over the whole mixer (ADR 0051)
	waits          map[waitKey]uint64     // pending sequence by reason and key
	deviceMuteSent map[string]bool        // last mute sent per device
	ledPatterns    map[LED]leds.Pattern   // last pattern requested for each LED
	screen         ScreenState            // launchers start only while unlocked (LAUNCH-13, ADR 0024); media buttons send nothing while inactive (MEDIA-11, ADR 0030)
	front          SeatChanged            // whose session is in front at the seat (SVC-08, ADR 0029)
	released       bool                   // the controller was let go for another user (SVC-09)
	keptAtLogin    bool                   // the login screen is in front with "keep": nothing changes (SVC-10)
	// outageDue: the audio outage opened by the first AudioLost has lasted
	// 2 s without an AudioSnapshot (LED-12, ADR 0051 section 4).
	outageDue bool
	// problemShown is the problem pattern the column LEDs show (LED-11,
	// LED-12, ADR 0051 section 3); problemLogged is the problem whose start
	// record is still open, and hiddenCovered and hiddenNoColumn say the
	// not-visible record of that reason was already written for the current
	// outage (ADR 0051 section 9).
	problemShown   problem
	problemLogged  problem
	hiddenCovered  bool
	hiddenNoColumn bool

	deviceMutePending map[string]bool // writes awaiting the service's result in this batch (ADR 0049)
	inputMuteFailures map[string]inputMuteFailure
	// inputClosed is set when the controller is let go and cleared by the
	// plain ControllerConnected of a session opened after the take-back
	// (epoch): presses in between are an older session's, and their releases
	// will never be read (SVC-09, INPUT-07).
	inputClosed bool
	epoch       uint64 // counts releases; sent with TakeController (SVC-09)
	// waiting is the saved state, kept unchanged while no valid configuration
	// is loaded and applied with the first one; nil once applied (STATE-08,
	// ADR 0025).
	waiting *State
}

type streamInfo struct {
	Stream
	target    string // assigned target id, "" if none
	muteSent  bool
	muteKnown bool
	// muteFailed says that muteSent was refused, and gone that the stream had ended
	// before it, for the screen only (OSD-12).
	muteFailed, gone bool
	// level is the stream's volume as last set or read, 0–1 (above 1 when
	// boosted); levelKnown says whether it is known. Talk-over keeps a stream
	// that is already at or below its volume where it is (INPUT-04, #291).
	level      float64
	levelKnown bool
	volumeSeq  uint64
	controlSeq uint64 // sequence of the last control move (or its retry) on this stream (SVC-04, PRIO-01)
	releaseSeq uint64 // sequence of the last ReleaseStream on this stream (CTRL-06, SVC-04)
	// restore is the volume to return the stream to when talk-over ends (or
	// its level rises), and restoreSet says whether talk-over owns that
	// return. It is set only when talk-over ducks the stream or when its
	// control is moved during talk-over, and cleared when talk-over ends or
	// the volume is changed outside Apptrol (INPUT-04, INPUT-06, PRIO-02, #291).
	restore    float64
	restoreSet bool
}

// New creates a mixer for setup, restoring saved state (STATE-03, STATE-04).
// Saved positions and mutes of controls that are no longer assigned are
// dropped (STATE-07), and so is a solo whose column no longer holds an app.
func New(setup Setup, saved State) *Mixer {
	m := &Mixer{
		positions:        map[Control]int{},
		muted:            map[Control]bool{},
		held:             map[LED]bool{},
		streams:          map[uint32]*streamInfo{},
		devices:          map[string]Device{},
		deviceFor:        map[string]string{},
		blockedInputs:    map[string]string{},
		defaultInputHeld: map[string]Control{},
		outputs:          map[string]Device{},
		outputFor:        map[string]string{},
		blockedOutputs:   map[string]string{},
		outputMuteSent:   map[string]bool{},
		deviceMuteFailed: map[string]bool{},
		outputMuteFailed: map[string]bool{},
		defaultHeld:      map[string]Control{},
		players:          map[string]*playerInfo{},
		waits:            map[waitKey]uint64{},
		deviceMuteSent:   map[string]bool{},
		ledPatterns:      map[LED]leds.Pattern{},
		screen:           ScreenUnknown,                    // until the session adapter knows: fail closed (LAUNCH-13, ADR 0024)
		front:            SeatChanged{Front: FrontUnknown}, // until it knows: hold the controller as before (SVC-12)

		deviceMutePending: map[string]bool{},
		inputMuteFailures: map[string]inputMuteFailure{},
	}
	m.setSetup(setup)
	m.restore(saved)
	return m
}

// NewWithoutConfig creates a mixer for a start without a valid configuration
// (CFG-07). It controls nothing, and it keeps saved as it is: Snapshot returns
// it, so nothing is lost by saving, and the first ConfigChanged applies it as
// New would. An invalid input must never cause a write (STATE-08, ADR 0025).
func NewWithoutConfig(saved State) *Mixer {
	m := New(Setup{}, State{})
	w := State{Positions: map[Control]int{}, Muted: map[Control]bool{}, Solo: saved.Solo}
	for c, v := range saved.Positions {
		w.Positions[c] = v
	}
	for c, on := range saved.Muted {
		w.Muted[c] = on
	}
	m.waiting = &w
	return m
}

// Waiting reports whether the mixer still waits for a valid configuration
// and keeps the saved state for it (STATE-08, ADR 0025).
func (m *Mixer) Waiting() bool { return m.waiting != nil }

// SoloStatus reports the soloed column, its configured app name and whether
// any matched stream is uncorked or any matched player reports Playing.
// Column zero means no solo. It exposes facts for the service's Status text
// without formatting or I/O (SVC-13, ADR 0007, ADR 0015).
func (m *Mixer) SoloStatus() (column int, name string, playing bool) {
	if m.solo == 0 {
		return 0, "", false
	}
	id := m.setup.Assignments[Control{Slider, m.solo}]
	name = m.setup.Targets[id].Name
	// The Status text uses the lists we have, including streams retained
	// during an outage. Only the LED and its logs use source knowledge.
	return m.solo, name, m.soloPlayback(id, true, true) == soloPlaying
}

// restore applies a saved state to the current setup: positions and user mutes
// of assigned controls (STATE-03, STATE-07) and the soloed column (STATE-04).
// A position already known, because the control was moved since the start,
// is newer and is kept.
func (m *Mixer) restore(saved State) {
	for c, v := range saved.Positions {
		if _, known := m.positions[c]; known {
			continue
		}
		if _, ok := m.setup.Assignments[c]; ok && c.Valid() {
			m.positions[c] = clamp(v)
		}
	}
	for c, on := range saved.Muted {
		if _, ok := m.setup.Assignments[c]; ok && on && c.Valid() {
			m.muted[c] = true
		}
	}
	if id, ok := m.setup.Assignments[Control{Slider, saved.Solo}]; ok && m.setup.Targets[id].Kind == App {
		m.solo = saved.Solo
		m.soloFeedback.noticePending = true
	}
	m.dropHoldToTalkMutes()
}

func (m *Mixer) setSetup(s Setup) {
	m.setup = Setup{Layout: s.Layout, Targets: map[string]Target{}, Assignments: map[Control]string{}, Buttons: map[LED]Button{},
		MediaPlayer: s.MediaPlayer, Launchers: map[LED]Launch{}, ReleaseAtLoginScreen: s.ReleaseAtLoginScreen}
	for l, b := range s.Buttons {
		m.setup.Buttons[l] = b
	}
	for l, launch := range s.Launchers {
		m.setup.Launchers[l] = launch
	}
	m.controlOf = map[string]Control{}
	m.fragments = map[string][]string{}
	m.playerFragments = map[string][]string{}
	for id, t := range s.Targets {
		m.setup.Targets[id] = t
		m.fragments[id] = lowerFragments(t.Match)
		switch t.Kind {
		case App:
			m.playerFragments[id] = m.fragments[id] // MEDIA-03
		case Output:
			m.playerFragments[id] = lowerFragments(t.Player) // MEDIA-12, ADR 0045
		}
	}
	for c, id := range s.Assignments {
		if _, ok := s.Targets[id]; ok && c.Valid() {
			m.setup.Assignments[c] = id
			m.controlOf[id] = c
		}
	}
}

// lowerFragments returns the nonempty fragments, trimmed and in lower case,
// so matching is case-insensitive (CFG-04, MEDIA-03).
func lowerFragments(list []string) []string {
	var out []string
	for _, f := range list {
		if f = strings.ToLower(strings.TrimSpace(f)); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// Snapshot returns the state to persist (STATE-01): positions and user mutes of
// assigned controls only (STATE-07), and the soloed column (STATE-04).
func (m *Mixer) Snapshot() State {
	if m.waiting != nil {
		// The saved state, unchanged, except for controls moved since the
		// start: their position is newer (STATE-08, ADR 0025).
		s := State{Positions: map[Control]int{}, Muted: map[Control]bool{}, Solo: m.waiting.Solo}
		for c, v := range m.waiting.Positions {
			s.Positions[c] = v
		}
		for c, v := range m.positions {
			s.Positions[c] = v
		}
		for c, on := range m.waiting.Muted {
			s.Muted[c] = on
		}
		return s
	}
	s := State{Positions: map[Control]int{}, Muted: map[Control]bool{}, Solo: m.solo}
	for c, v := range m.positions {
		if _, ok := m.setup.Assignments[c]; ok {
			s.Positions[c] = v
		}
	}
	for c, on := range m.muted {
		if _, ok := m.setup.Assignments[c]; ok && on {
			s.Muted[c] = true
		}
	}
	return s
}

// StreamTarget returns the id of the target a known stream is matched to, or
// "" if the stream is unknown or matches nothing.
func (m *Mixer) StreamTarget(id uint32) string {
	if s, ok := m.streams[id]; ok {
		return s.target
	}
	return ""
}

// InputDevice returns the name of the capture device chosen for an input
// target, or "" if none matches.
func (m *Mixer) InputDevice(targetID string) string { return m.deviceFor[targetID] }

// ControlOf returns the control a target is assigned to.
func (m *Mixer) ControlOf(targetID string) (Control, bool) {
	c, ok := m.controlOf[targetID]
	return c, ok
}

// Shutdown ends solo and held states and returns the actions that undo them,
// so no app stays muted or turned down while Apptrol is not running (SVC-07,
// INPUT-07). The audio server remembers mutes per app, so without this an app
// silenced by solo would stay muted even after Apptrol exits. Take the
// Snapshot before calling Shutdown: the saved state keeps the solo, and the
// next start restores it (STATE-04).
//
// A hold-to-talk input stays muted: a microphone that turns live by itself
// would send what the user says without them knowing (ADR 0020).
func (m *Mixer) Shutdown() []Action {
	var a actions
	before := m.talkOver()
	undo := m.solo != 0 || len(m.held) > 0 || before.on
	m.endSoloFeedback()
	m.solo = 0
	m.endHeld(&a, "stopping", func(LED) bool { return true })
	m.stopping = true
	for _, b := range m.holdToTalkButtons() {
		id := m.setup.Assignments[Control{Slider, b.Column}]
		if dev := m.deviceFor[id]; dev != "" {
			// Confirm the final mute even if it matches the last request (ADR 0049).
			m.sendDeviceMute(&a, dev, true)
		}
	}
	// A user's mute the audio server has not confirmed gets one last request,
	// so a failure is logged as an error instead of passing in silence. Only
	// while the input still wants it: a held cough just ended wants the
	// microphone live again (INPUT-03, INPUT-07, SVC-07, ADR 0049).
	for _, dev := range slices.Sorted(maps.Keys(m.inputMuteFailures)) {
		if _, pending := m.deviceMutePending[dev]; pending || !m.inputMuteFailures[dev].muted {
			continue
		}
		for _, id := range m.inputTargets() {
			if m.deviceFor[id] == dev && m.effectiveMute(id) {
				m.sendDeviceMute(&a, dev, true)
				break
			}
		}
	}
	if undo {
		m.applyChange(&a, before, Control{})
	}
	return a
}

// Handle applies one event and returns the actions to carry out.
func (m *Mixer) Handle(ev Event) []Action {
	var a actions
	last := m.told
	switch e := ev.(type) {
	case ControlMoved:
		m.controlMoved(&a, e)
	case ButtonPressed:
		if m.pressIgnored(&a, LED{Button: e.Button, Column: e.Column}) {
			break
		}
		m.lockedPress(&a, LED{Button: e.Button, Column: e.Column})
		m.buttonPressed(&a, e)
	case ButtonReleased:
		m.buttonReleased(&a, e)
	case TransportPressed:
		if m.pressIgnored(&a, LED{Transport: e.Button}) {
			break
		}
		m.lockedPress(&a, LED{Transport: e.Button})
		m.transportPressed(&a, e.Button)
	case ControllerConnected:
		if !e.Resync && !m.released && e.Epoch == m.epoch {
			// A session opened after the take-back: only its own events
			// follow. A resend of the LEDs (Resync), and the connect of a
			// session opened before the release, can still be queued
			// behind it (SVC-09, INPUT-07).
			m.inputClosed = false
		}
		m.syncLEDs(&a, true) // LED-07
	case SystemResumed:
		m.syncLEDs(&a, true) // LED-09
	case ScreenChanged:
		before := m.screen
		m.screen = e.State
		if m.screen == "" {
			m.screen = ScreenUnknown
		}
		m.mediaScreenChanged(&a, before) // MEDIA-11, ADR 0030
	case SeatChanged:
		if e.Front == "" {
			e.Front = FrontUnknown
		}
		m.front = e
		m.decideController(&a)
	case ControllerDisconnected:
		// The releases of held buttons will never arrive (INPUT-07).
		before := m.talkOver()
		m.endHeld(&a, "controller_disconnected", func(LED) bool { return true })
		m.applyChange(&a, before, Control{})
	case AudioSnapshot:
		// Any snapshot means connected: it ends the outage, its wait and its
		// pattern (LED-12, ADR 0051 section 4).
		m.endWait(audioWait)
		m.outageDue = false
		if m.audioState != audioKnown {
			m.audioSession++ // a new connection period begins (OSD-12, ADR 0038)
		}
		m.audioSnapshot(&a, e)
		m.audioState = audioKnown
		m.updateSoloFeedback(&a)
		// A restart of PipeWire can reset the controller's LEDs: the audio
		// server may open the controller's MIDI port too (LED-07).
		m.syncLEDs(&a, true)
	case AudioLost:
		if m.audioState != audioLost {
			// The first AudioLost opens the outage; later ones before a
			// snapshot change nothing (LED-12, ADR 0051 section 4).
			m.audioSession++ // this period's volumes are no longer known (OSD-12, ADR 0038)
			m.audioState = audioLost
			m.after(&a, audioWait)
			m.updateSoloFeedback(&a)
			m.syncLEDs(&a, false)
		}
	case StreamAdded:
		m.streamAdded(&a, e.Stream, e.Volume, e.VolumeKnown, false, nil)
		m.updateSoloFeedback(&a)
	case StreamRemoved:
		delete(m.streams, e.ID)
		m.updateSoloFeedback(&a)
	case DeviceAdded:
		m.devices[e.Device.Name] = e.Device
		from := len(a)
		m.chooseDevices(&a, chooseChange)
		m.answerDevice(&a, e.Device, from)
	case StreamMuteChanged:
		m.streamMuteChanged(&a, e)
	case StreamVolumeChanged:
		m.streamVolumeChanged(e)
	case StreamCorkChanged:
		m.streamCorkChanged(&a, e)
		m.updateSoloFeedback(&a)
	case DeviceMuteChanged:
		m.deviceMuteChanged(&a, e)
	case DeviceMuteResult:
		m.deviceMuteResult(&a, e)
	case DeviceMuteUnconfirmed:
		m.deviceMuteUnconfirmed(&a, e)
	case DeviceMuteRetry:
		m.retryDeviceMute(&a, e.Device)
	case DeviceRemoved:
		delete(m.devices, e.Name)
		m.forgetDeviceMute(&a, e.Name)
		m.chooseDevices(&a, chooseChange)
	case OutputAdded:
		m.outputAdded(&a, e.Device)
	case OutputRemoved:
		m.outputRemoved(&a, e.Name)
	case OutputMuteChanged:
		m.outputMuteChanged(&a, e)
	case DefaultOutputChanged:
		m.defaultOutputChanged(&a, e.Name)
	case DefaultInputChanged:
		m.defaultInputChanged(&a, e.Name)
	case ConfigChanged:
		m.configChanged(&a, e.Setup, nil)
	case PlayerSnapshot, DesktopDisconnected, PlayerAdded, PlayerRemoved, PlayerStatusChanged:
		m.playersChanged(&a, e)
	case ActionFailed:
		m.actionFailed(e)
	case Elapsed:
		m.elapsed(&a, e)
	}
	m.recheck(last)
	return a
}

// actions collects the result of one Handle call.
type actions []Action

func (a *actions) add(x Action) { *a = append(*a, x) }

func (a *actions) notice(level slog.Level, msg string, attrs ...any) {
	a.add(Notice{Level: level, Msg: msg, Attrs: attrs})
}

// ---- controls ----------------------------------------------------------------

func (m *Mixer) controlMoved(a *actions, e ControlMoved) {
	if !e.Control.Valid() {
		return
	}
	v := clamp(e.Value)
	m.positions[e.Control] = v
	id, ok := m.setup.Assignments[e.Control]
	if !ok {
		// While no valid configuration is loaded, no control has an
		// assignment, but the moved position is newer than the saved one
		// and must be saved (STATE-08, ADR 0025). With one, unassigned
		// controls do nothing (CTRL-01).
		if m.waiting != nil {
			a.add(StateChanged{})
		}
		return
	}
	vol := m.volume(id, v)
	applied := m.appliedVolume(id, v) // what the target gets now, for the screen (OSD-13)
	t := m.setup.Targets[id]
	switch t.Kind {
	case App:
		for _, s := range m.sortedStreams() {
			if s.target == id {
				// The control decides on its own from now on, also over a level
				// the app had when talk-over started (INPUT-06, #291).
				if m.talkingOver() {
					s.restore, s.restoreSet = vol, true
					m.setStreamVolume(a, s, applied)
				} else {
					s.restore, s.restoreSet = 0, false
					m.setStreamVolume(a, s, vol) // CTRL-02, CTRL-04
				}
				s.controlSeq = s.volumeSeq
			}
		}
		if m.talkingOver() {
			m.applyMutes(a) // a first move ends talk-over's mute of an unknown position (INPUT-04)
		}
	case Input:
		if dev := m.blockedInputs[id]; dev != "" {
			a.notice(slog.LevelDebug, "position saved without changing volume: input belongs to an earlier control",
				m.about(e.Control, logattr.KeyDeviceName, dev)...)
			a.add(StateChanged{})
			return
		}
		if dev, ok := m.deviceFor[id]; ok {
			a.add(SetDeviceVolume{Device: dev, Volume: vol}) // CTRL-05
		}
	case Output:
		// The device's volume only: streams keep theirs, and talk-over and
		// solo never change an output (OUT-01, OUT-07, OUT-11, ADR 0027, ADR 0036).
		if dev := m.blockedOutputs[id]; dev != "" {
			a.notice(slog.LevelDebug, "position saved without changing volume: output belongs to an earlier control",
				m.about(e.Control, logattr.KeyDeviceName, dev)...)
			a.add(StateChanged{})
			return
		}
		if dev, ok := m.outputFor[id]; ok {
			a.add(SetOutputVolume{Device: dev, Volume: vol})
		}
	}
	attrs := []any{logattr.KeyVolume, int(math.Round(vol * 100))}
	if t.Kind == App && m.talkingOver() {
		attrs = append(attrs, logattr.KeyTalkOver, m.talkOverPercent())
	}
	a.notice(slog.LevelDebug, "volume changed", m.about(e.Control, attrs...)...)
	// A device that is not there took no level, so there is none to show. An app that
	// does not play gets it as soon as it does (CTRL-02, OSD-11).
	if t.Kind == App || m.deviceFor[id] != "" || m.outputFor[id] != "" {
		f := m.feedback(FeedbackVolume, e.Control, "")
		f.Percent = percent(applied)
		m.tell(a, f)
	}
	a.add(StateChanged{})
}

// appliedVolume is the volume that target id gets for control value v now: talk-over caps
// apps (INPUT-04).
func (m *Mixer) appliedVolume(id string, v int) float64 {
	vol := m.volume(id, v)
	if m.setup.Targets[id].Kind == App && m.talkingOver() {
		vol = math.Min(vol, float64(m.talkOverPercent())/100)
	}
	return vol
}

// Volume maps a control value (0–127) linearly to 0–1 (CTRL-02).
func Volume(v int) float64 { return float64(clamp(v)) / MaxValue }

// volume is the volume for a control value on the control of target id: 0 at
// the bottom, the target's MaxVolume at the top (CTRL-02, CTRL-03).
func (m *Mixer) volume(id string, v int) float64 { return Volume(v) * m.maxVolume(id) }

// maxVolume returns a target's MaxVolume, 1 if unset, never above MaxBoost.
func (m *Mixer) maxVolume(id string) float64 {
	mv := m.setup.Targets[id].MaxVolume
	switch {
	case mv <= 0:
		return 1
	case mv > MaxBoost:
		return MaxBoost
	}
	return mv
}

// Percent is Volume as a rounded percentage, for logs and display.
func Percent(v int) int { return (clamp(v)*100 + MaxValue/2) / MaxValue }

func clamp(v int) int {
	switch {
	case v < 0:
		return 0
	case v > MaxValue:
		return MaxValue
	}
	return v
}

// ---- buttons -----------------------------------------------------------------

func (m *Mixer) buttonPressed(a *actions, e ButtonPressed) {
	if e.Column < 1 || e.Column > NumColumns {
		return
	}
	button := LED{Button: e.Button, Column: e.Column}.String()
	if m.isOutputColumn(e.Column) && e.Button == ButtonS {
		// Outputs have no solo: next to app solo it made everything too
		// complicated (OUT-07, ADR 0036). R is not blocked here: it is off or
		// a launcher (OUT-09), or with a player list plays and pauses the
		// output's players as on an app column (MEDIA-12, ADR 0045).
		a.notice(slog.LevelDebug, "button has no function on an output column", m.about(Control{Slider, e.Column}, logattr.KeyButton, button)...)
		return
	}
	if m.isInputColumn(e.Column) {
		id := m.setup.Assignments[Control{Slider, e.Column}]
		if dev := m.blockedInputs[id]; dev != "" && (e.Button == ButtonM || e.Button == ButtonS) {
			a.notice(slog.LevelDebug, "button ignored: input belongs to an earlier control",
				m.about(Control{Slider, e.Column}, logattr.KeyButton, button, logattr.KeyDeviceName, dev)...)
			return
		}
		switch b := (LED{Button: e.Button, Column: e.Column}); {
		case e.Button == ButtonS, e.Button == ButtonM && m.holdToTalk(e.Column):
			m.holdPressed(a, b) // INPUT-01, SOLO-07
			return
		}
	}
	switch e.Button {
	case ButtonM:
		m.toggleMute(a, e.Column, button)
	case ButtonS:
		m.toggleSolo(a, e.Column, button)
	case ButtonR:
		m.rPressed(a, e.Column, button) // MEDIA-07
	}
}

// about returns the log attributes that say which control a record is about:
// the layout, the control and, if the control is assigned, the app on it
// (LOG-14). extra attributes follow.
func (m *Mixer) about(c Control, extra ...any) []any {
	attrs := []any{logattr.KeyLayout, m.layoutName(), logattr.KeyControl, c.String()}
	if id, ok := m.setup.Assignments[c]; ok {
		t := m.setup.Targets[id]
		attrs = append(attrs, logattr.KeyAppID, id, logattr.KeyApp, t.Name, logattr.KeyAppType, t.Kind.String())
	}
	return append(attrs, extra...)
}

func (m *Mixer) layoutName() string {
	if m.setup.Layout == "" {
		return "default"
	}
	return m.setup.Layout
}

// aboutTarget is about for the control target id is on.
func (m *Mixer) aboutTarget(id string, extra ...any) []any {
	return m.about(m.controlOf[id], extra...)
}

// toggleMute flips the user mute of the slider column's target (MUTE-01).
func (m *Mixer) toggleMute(a *actions, col int, button string) {
	c := Control{Slider, col}
	id, ok := m.setup.Assignments[c]
	if !ok {
		a.notice(slog.LevelDebug, "button has no function: no app on this column", m.about(c, logattr.KeyButton, button)...)
		return // MUTE-03
	}
	if dev := m.blockedOutputs[id]; dev != "" {
		a.notice(slog.LevelDebug, "button ignored: output belongs to an earlier control",
			m.about(c, logattr.KeyButton, button, logattr.KeyDeviceName, dev)...)
		return
	}
	before := m.talkOver()
	m.muted[c] = !m.muted[c]
	if !m.muted[c] {
		delete(m.muted, c)
	}
	msg := "unmuted"
	if m.muted[c] {
		msg = "muted"
	}
	a.notice(slog.LevelInfo, msg, m.about(c, logattr.KeyButton, button)...)
	m.applyChange(a, before, c) // MUTE-04, MUTE-05; talk-over may follow M (INPUT-04)
	m.muteFeedback(a, FeedbackMute, c, button)
	a.add(StateChanged{})
}

// toggleSolo implements the exclusive solo toggle (SOLO-01 … SOLO-08).
func (m *Mixer) toggleSolo(a *actions, col int, button string) {
	c := Control{Slider, col}
	id, ok := m.setup.Assignments[c]
	if !ok || m.setup.Targets[id].Kind != App {
		// S on an empty column does nothing; on an input column it is a held mode (SOLO-07)
		a.notice(slog.LevelDebug, "button has no function: solo needs an app on this column", m.about(c, logattr.KeyButton, button)...)
		return
	}
	m.endSoloFeedback()
	switch {
	case m.solo == col:
		m.solo = 0 // SOLO-05
		a.notice(slog.LevelInfo, "solo off", m.about(c, logattr.KeyButton, button)...)
	case m.solo != 0:
		prev := Control{Slider, m.solo}
		m.solo = col // SOLO-04
		a.notice(slog.LevelInfo, "solo moved", m.about(c, logattr.KeyButton, button,
			logattr.KeySoloFrom, prev.String(), logattr.KeySoloFromApp, m.setup.Targets[m.setup.Assignments[prev]].Name)...)
	default:
		m.solo = col // SOLO-01
		a.notice(slog.LevelInfo, "solo on", m.about(c, logattr.KeyButton, button)...)
	}
	if m.solo != 0 {
		m.soloFeedback = soloFeedback{noticePending: true, button: button}
		m.updateSoloFeedback(a)
	}
	m.applyMutes(a)
	m.syncLEDs(a, false)
	f := m.feedback(FeedbackSolo, c, button)
	f.On = m.solo != 0
	m.tell(a, f)
	a.add(StateChanged{})
}

// streamMuteChanged follows a mute change made outside Apptrol (MUTE-07): on
// a slider column it becomes the column's user mute, for every stream of the
// app. Solo still silences other apps: an app unmuted outside Apptrol while
// another is soloed is muted again.
func (m *Mixer) streamMuteChanged(a *actions, e StreamMuteChanged) {
	s, ok := m.streams[e.ID]
	if !ok || s.target == "" {
		return // not ours (CTRL-06)
	}
	s.muteFailed, s.gone = false, false // a read says what it is (OSD-12)
	m.contradictMute(s.target, e.Muted)
	if s.muteKnown && s.muteSent == e.Muted {
		return // already so
	}
	s.muteSent, s.muteKnown = e.Muted, true
	m.followMute(a, s.target, e.Muted, streamAttrs(s.Stream)...)
}

// streamVolumeChanged follows a volume change made outside Apptrol. It writes
// nothing back (PRIO-02) and drops any volume talk-over meant to restore for
// this stream, so ending or changing talk-over leaves the user's level alone
// (INPUT-04, #291).
func (m *Mixer) streamVolumeChanged(e StreamVolumeChanged) {
	s, known := m.streams[e.ID]
	if !known {
		return // not ours (CTRL-06)
	}
	s.level, s.levelKnown = e.Volume, true
	s.restore, s.restoreSet = 0, false
}

// streamCorkChanged keeps track of whether a stream's app has paused it
// (MEDIA-10), and logs it.
func (m *Mixer) streamCorkChanged(a *actions, e StreamCorkChanged) {
	s, known := m.streams[e.ID]
	if !known {
		return
	}
	s.Corked = e.Corked
	msg := "stream uncorked"
	if e.Corked {
		msg = "stream corked"
	}
	// Every stream is logged, also those on no control: the log then shows
	// that Apptrol sees a stream even when it matches no app (LOG-15).
	if s.target == "" {
		a.notice(slog.LevelDebug, msg, streamAttrs(s.Stream)...)
		return
	}
	a.notice(slog.LevelDebug, msg, m.about(m.controlOf[s.target], streamAttrs(s.Stream)...)...)
}

// deviceMuteChanged is streamMuteChanged for input devices.
func (m *Mixer) deviceMuteChanged(a *actions, e DeviceMuteChanged) {
	for _, id := range m.inputTargets() {
		if m.deviceFor[id] != e.Name {
			continue
		}
		if !e.Muted {
			a.add(MicrophoneLive{TargetID: id}) // whatever follows from it (OSD-15)
		}
		delete(m.deviceMuteFailed, e.Name)
		m.contradictMute(id, e.Muted)
		if sent, ok := m.deviceMuteSent[e.Name]; ok && sent == e.Muted {
			return
		}
		m.deviceMuteSent[e.Name] = e.Muted
		if c := m.controlOf[id]; c.Kind == Slider && m.holdToTalk(c.Column) {
			// Apptrol alone decides in hold-to-talk: undo the change (INPUT-03).
			// A change to what Apptrol wants anyway, after an unconfirmed
			// write, only confirms it (ADR 0049).
			if e.Muted != m.effectiveMute(id) {
				a.notice(slog.LevelInfo, "changed outside Apptrol, but hold-to-talk decides",
					m.aboutTarget(id, logattr.KeyDeviceName, e.Name, logattr.KeyMuted, e.Muted)...)
				m.applyDeviceMute(a, e.Name, m.effectiveMute(id))
			}
			if m.effectiveMute(id) == e.Muted && m.confirmDeviceMute(a, e.Name, e.Muted) {
				m.syncLEDs(a, false)
			}
		} else {
			m.followMute(a, id, e.Muted, logattr.KeyDeviceName, e.Name)
		}
		return
	}
}

// followMute takes over a mute state set outside Apptrol for target id.
func (m *Mixer) followMute(a *actions, id string, muted bool, attrs ...any) {
	c := m.controlOf[id]
	before := m.talkOver()
	changed := false
	if m.muted[c] != muted { // on a knob too: it has no M button, but can be muted outside (MUTE-07)
		if muted {
			m.muted[c] = true
		} else {
			delete(m.muted, c)
		}
		changed = true
	}
	msg := "unmuted outside Apptrol"
	if muted {
		msg = "muted outside Apptrol"
	}
	if !muted && m.effectiveMute(id) {
		msg = "unmuted outside Apptrol, but solo keeps it silent"
	}
	a.notice(slog.LevelInfo, msg, m.aboutTarget(id, attrs...)...)
	// Settle an outside microphone change before computing the LEDs and
	// feedback. A held cough can still override the read (MUTE-07, ADR 0049).
	if dev := m.deviceFor[id]; dev != "" && m.effectiveMute(id) == muted {
		m.confirmDeviceMute(a, dev, muted)
	}
	m.applyChange(a, before, c) // the app's other streams follow; solo silences again
	m.muteFeedback(a, FeedbackMute, c, "")
	if changed {
		a.add(StateChanged{})
	}
}

// effectiveMute: a target is muted when user-muted, or when solo is on and it is
// another app (SOLO-02, SOLO-03, SOLO-06, MUTE-04).
// An input is also muted while coughing, and in push-to-talk while its
// button is not held (INPUT-05). An app whose control has not been moved yet
// is muted during talk-over, as its volume is unknown (INPUT-04).
func (m *Mixer) effectiveMute(id string) bool {
	c := m.controlOf[id]
	if m.muted[c] { // M on a slider column, or a mute from outside Apptrol (MUTE-07)
		return true
	}
	switch m.setup.Targets[id].Kind {
	case App:
		if m.solo != 0 && c != (Control{Slider, m.solo}) {
			return true
		}
		if _, known := m.positions[c]; !known && m.talkingOver() {
			return true
		}
	case Input:
		if c.Kind == Slider && m.heldMute(c.Column) {
			return true
		}
	}
	return false
}

// applyMutes sends every mute that differs from what was last sent.
func (m *Mixer) applyMutes(a *actions) {
	for _, s := range m.sortedStreams() {
		m.applyStreamMute(a, s)
	}
	for _, id := range m.inputTargets() {
		if dev, ok := m.deviceFor[id]; ok {
			m.applyDeviceMute(a, dev, m.effectiveMute(id))
		}
	}
	for _, id := range m.outputTargets() {
		if dev, ok := m.outputFor[id]; ok {
			m.applyOutputMute(a, dev, m.effectiveMute(id))
		}
	}
}

func (m *Mixer) applyStreamMute(a *actions, s *streamInfo) {
	if s.target == "" {
		return // unassigned streams are left alone (CTRL-06)
	}
	want := m.effectiveMute(s.target)
	if s.muteKnown && s.muteSent == want {
		return
	}
	m.invalidatePendingMute(s.target)
	s.muteSent, s.muteKnown, s.muteFailed, s.gone = want, true, false, false
	a.add(SetStreamMute{StreamID: s.ID, Muted: want})
}

// ---- microphone buttons and held states (INPUT-*, ADR 0020) -----------------

// isInputColumn reports whether the column's slider holds an input.
func (m *Mixer) isInputColumn(col int) bool {
	id, ok := m.setup.Assignments[Control{Slider, col}]
	return ok && m.setup.Targets[id].Kind == Input
}

// mode returns what M or S does on an input column: the configured mode or
// the default (M: mute; S: cough, or off when M is in hold-to-talk). Other
// buttons and columns have no mode (ModeOff).
func (m *Mixer) mode(b LED) Mode {
	if b.Transport != 0 || !m.isInputColumn(b.Column) {
		return ModeOff
	}
	mode := m.setup.Buttons[b].Mode
	switch {
	case mode != ModeDefault:
		return mode
	case b.Button == ButtonM:
		return ModeMute
	case b.Button == ButtonS && m.mode(LED{Button: ButtonM, Column: b.Column}) == ModeMute:
		return ModeCough
	}
	return ModeOff
}

// holdToTalk reports whether M on the column is in hold-to-talk mode.
func (m *Mixer) holdToTalk(col int) bool {
	return m.mode(LED{Button: ButtonM, Column: col}) == ModeHoldToTalk
}

// heldMute reports whether the input column is muted by a held state: S held
// in cough mode, or hold-to-talk with M not held (INPUT-02, INPUT-03).
func (m *Mixer) heldMute(col int) bool {
	s := LED{Button: ButtonS, Column: col}
	if m.held[s] && m.mode(s) == ModeCough {
		return true
	}
	return m.holdToTalk(col) && !m.held[LED{Button: ButtonM, Column: col}]
}

// talkOverState is whether talk-over is active, its volume in percent, and
// the input column it comes from (for the log).
type talkOverState struct {
	on      bool
	percent int
	col     int
}

// same reports whether talk-over is unchanged for the apps.
func (t talkOverState) same(u talkOverState) bool { return t.on == u.on && t.percent == u.percent }

// talkOver returns the talk-over state (INPUT-04): active while S in
// talk-over mode is held, or, with talk_over on M, while the input is live
// through M. A cough does not end it. With talk-over active from several
// inputs, the lowest volume applies. It is never active once Apptrol stops.
func (m *Mixer) talkOver() talkOverState {
	var st talkOverState
	if m.stopping {
		return st
	}
	for col := 1; col <= NumColumns; col++ {
		if !m.isInputColumn(col) {
			continue
		}
		c := Control{Slider, col}
		if m.blockedInputs[m.setup.Assignments[c]] != "" {
			continue
		}
		mb, sb := LED{Button: ButtonM, Column: col}, LED{Button: ButtonS, Column: col}
		active := m.held[sb] && m.mode(sb) == ModeTalkOver
		if m.setup.Buttons[mb].TalkOver {
			if m.holdToTalk(col) {
				active = active || m.held[mb]
			} else {
				active = active || !m.muted[c]
			}
		}
		if !active {
			continue
		}
		p := m.setup.Targets[m.setup.Assignments[c]].TalkOverVolume
		if !st.on || p < st.percent {
			st = talkOverState{on: true, percent: p, col: col}
		}
	}
	return st
}

func (m *Mixer) talkingOver() bool    { return m.talkOver().on }
func (m *Mixer) talkOverPercent() int { return m.talkOver().percent }

// holdToTalkButtons lists every M button in hold-to-talk mode, in column order.
func (m *Mixer) holdToTalkButtons() []LED {
	var out []LED
	for col := 1; col <= NumColumns; col++ {
		if m.holdToTalk(col) {
			out = append(out, LED{Button: ButtonM, Column: col})
		}
	}
	return out
}

// dropHoldToTalkMutes drops the M mute of columns in hold-to-talk mode: the
// button no longer toggles there, so the mute could never be undone (INPUT-03).
func (m *Mixer) dropHoldToTalkMutes() {
	for _, b := range m.holdToTalkButtons() {
		delete(m.muted, Control{Slider, b.Column})
	}
}

// holdPressed starts a held state: M in hold-to-talk, S in cough or
// talk-over (INPUT-01).
func (m *Mixer) holdPressed(a *actions, b LED) {
	c := Control{Slider, b.Column}
	mode := m.mode(b)
	if mode == ModeOff {
		a.notice(slog.LevelDebug, "button has no function: its mode is off", m.about(c, logattr.KeyButton, b.String())...)
		return
	}
	if m.held[b] {
		return // a repeated press without a release in between
	}
	before := m.talkOver()
	m.held[b] = true
	switch mode {
	case ModeHoldToTalk:
		a.notice(slog.LevelInfo, "hold-to-talk live", m.about(c, logattr.KeyButton, b.String())...)
	case ModeCough:
		a.notice(slog.LevelInfo, "cough on", m.about(c, logattr.KeyButton, b.String())...)
	}
	m.applyChange(a, before, c)
	m.heldFeedback(a, b)
}

// buttonReleased ends a held state (INPUT-07, INPUT-08). Releases of other
// buttons mean nothing.
func (m *Mixer) buttonReleased(a *actions, e ButtonReleased) {
	b := LED{Button: e.Button, Column: e.Column}
	if !m.held[b] {
		return
	}
	before := m.talkOver()
	delete(m.held, b)
	c := Control{Slider, b.Column}
	switch m.mode(b) {
	case ModeHoldToTalk:
		a.notice(slog.LevelInfo, "hold-to-talk muted", m.about(c, logattr.KeyButton, b.String())...)
	case ModeCough:
		a.notice(slog.LevelInfo, "cough off", m.about(c, logattr.KeyButton, b.String())...)
	}
	m.applyChange(a, before, c)
	m.heldFeedback(a, b)
}

// endHeld ends the held states for which end is true, without their release
// (INPUT-07). The caller applies the result.
func (m *Mixer) endHeld(a *actions, reason string, end func(LED) bool) {
	for _, b := range sortedLEDs(m.held) {
		if end(b) {
			delete(m.held, b)
			a.notice(slog.LevelInfo, "held state ended",
				m.about(Control{Slider, b.Column}, logattr.KeyButton, b.String(), logattr.KeyHeldReason, reason)...)
		}
	}
}

// applyChange carries out a change of mutes or held states: mutes, LEDs and,
// when talk-over started, ended or changed its volume, every app's volume.
// c is the control the change came from, for the log; without one (a
// disconnect, a reload, stopping) the log names the input column of talk-over.
func (m *Mixer) applyChange(a *actions, before talkOverState, c Control) {
	m.applyChangeButton(a, before, c, "")
}

func (m *Mixer) applyChangeButton(a *actions, before talkOverState, c Control, button string) {
	after := m.talkOver()
	logAt := func(st talkOverState) Control {
		if c.Valid() {
			return c
		}
		return Control{Slider, st.col}
	}
	extra := []any{logattr.KeyTalkOver, before.percent}
	if button != "" {
		extra = append(extra, logattr.KeyButton, button)
	}
	switch {
	case after.same(before):
	case !after.on:
		a.notice(slog.LevelInfo, "talk-over off", m.about(logAt(before), extra...)...)
	default:
		onExtra := []any{logattr.KeyTalkOver, after.percent}
		if button != "" {
			onExtra = append(onExtra, logattr.KeyButton, button)
		}
		a.notice(slog.LevelInfo, "talk-over on", m.about(logAt(after), onExtra...)...)
		if !before.on {
			m.logUnknownPositions(a)
		}
	}
	m.applyMutes(a)
	if !after.same(before) {
		m.applyVolumes(a, after)
	}
	m.syncLEDs(a, false)
}

// logUnknownPositions names each app that talk-over mutes because its control
// has not been moved yet (INPUT-04).
func (m *Mixer) logUnknownPositions(a *actions) {
	for _, c := range m.assignedControls() {
		id := m.setup.Assignments[c]
		if _, known := m.positions[c]; !known && m.setup.Targets[id].Kind == App {
			a.notice(slog.LevelInfo, "talk-over mutes app: its control has not been moved yet", m.about(c)...)
		}
	}
}

func sortedLEDs(set map[LED]bool) []LED {
	out := make([]LED, 0, len(set))
	for l := range set {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Column != out[j].Column {
			return out[i].Column < out[j].Column
		}
		return out[i].Button < out[j].Button
	})
	return out
}

// ---- LEDs --------------------------------------------------------------------

// ledStates computes the one pattern of every LED (LED-01 … LED-06), with a
// problem pattern over the columns that are not microphone columns (LED-11,
// LED-12, ADR 0051 section 3). Short answers lie above these; the LED driver
// draws them.
func (m *Mixer) ledStates() []SetLED {
	var out []SetLED
	for col := 1; col <= NumColumns; col++ {
		s := leds.Off
		mu, r := false, false
		if id, ok := m.setup.Assignments[Control{Slider, col}]; ok {
			switch m.setup.Targets[id].Kind {
			case App:
				if m.solo == col {
					s = leds.On // LED-01
					if m.soloFeedback.blink {
						s = leds.Blink // SOLO-08
					}
				}
				mu = m.muted[Control{Slider, col}] // LED-02
				r = m.rLit(col, id)                // LED-03, MEDIA-09
			case Input:
				s, r = leds.On, true                                   // LED-04: input columns are lit…
				mu = !m.effectiveMute(id) && m.blockedInputs[id] == "" // INPUT-09, ADR 0038
				dev := m.deviceFor[id]
				_, unconfirmed := m.inputMuteFailures[dev]
				mu = mu || unconfirmed || m.deviceMutePending[dev] // may still be live (ADR 0049)
			case Output:
				// M as on an app column; S stays off, as outputs have no solo.
				// A control whose device an earlier control owns shows no
				// mute: it does not decide it (OUT-10, OUT-04, ADR 0035,
				// ADR 0036). R as on an app column when the output has a
				// player list, also on such a control, as R never touches the
				// device; off without one (MEDIA-09, MEDIA-12, ADR 0045).
				mu = m.muted[Control{Slider, col}] && m.blockedOutputs[id] == ""
				r = m.rLit(col, id)
			}
		}
		mp, rp := leds.Steady(mu), leds.Steady(r) // LED-03
		if !m.isInputColumn(col) {
			// Microphone columns are never covered (LED-04, ADR 0051 section 3).
			switch m.problemShown {
			case problemConfig:
				s, mp, rp = leds.Running(col), leds.Running(col), leds.Running(col)
			case problemAudio:
				s, mp, rp = leds.Off, leds.Running(col), leds.Running(col)
			}
		}
		out = append(out,
			SetLED{LED{Button: ButtonS, Column: col}, s},
			SetLED{LED{Button: ButtonM, Column: col}, mp},
			SetLED{LED{Button: ButtonR, Column: col}, rp}) // LED-03
	}
	for _, t := range AllTransport {
		on := t == Play && m.mediaKeyPlaying()                        // ▶ lit while the media-key player plays
		out = append(out, SetLED{LED{Transport: t}, leds.Steady(on)}) // LED-06
	}
	return out
}

// syncLEDs sends changes to the underlying patterns and requests a fresh
// write of the whole rendered frame on a re-send (LED-07, LED-09).
func (m *Mixer) syncLEDs(a *actions, resend bool) {
	m.updateProblem(a)
	for _, l := range m.ledStates() {
		if prev, ok := m.ledPatterns[l.LED]; ok && prev == l.Pattern {
			continue
		}
		m.ledPatterns[l.LED] = l.Pattern
		a.add(l)
	}
	if resend {
		a.add(ResendLEDs{})
	}
}

// ---- streams -----------------------------------------------------------------

// matchStream returns the assigned app target a stream belongs to. Several
// matches are resolved by control order: sliders 1–8, then knobs 1–8.
func (m *Mixer) matchStream(s Stream) string {
	name, bin := strings.ToLower(s.AppName), strings.ToLower(s.Binary)
	for _, c := range m.assignedControls() {
		id := m.setup.Assignments[c]
		if m.setup.Targets[id].Kind != App {
			continue
		}
		for _, f := range m.fragments[id] {
			if strings.Contains(name, f) || strings.Contains(bin, f) { // CFG-04
				return id
			}
		}
	}
	return ""
}

// levelSlack absorbs PulseAudio's volume rounding (1/65536 ≈ 1.5e-5) when
// deciding whether a stream is already at or below a talk-over level (#291).
const levelSlack = 1e-4

func (m *Mixer) setStreamVolume(a *actions, s *streamInfo, vol float64) {
	// The service applies each action in order, even during an outage.
	// Count exactly the same actions as Backend.Apply (SVC-04, ADR 0015).
	m.invalidatePendingVolume(s.target)
	m.volumeSeq++
	s.volumeSeq = m.volumeSeq
	s.level, s.levelKnown = vol, true
	a.add(SetStreamVolume{StreamID: s.ID, Volume: vol})
}

// carryTalkOver initializes info's volume and pending talk-over restore from
// prev when the same stream survives a resync or in-place rename while
// talk-over is active and its server volume still matches what Apptrol wrote
// (INPUT-04, PRIO-02, #291).
func (m *Mixer) carryTalkOver(info, prev *streamInfo, vol float64, volKnown bool) {
	if !m.talkingOver() || prev == nil || !prev.restoreSet {
		info.level, info.levelKnown = vol, volKnown
		info.restore, info.restoreSet = 0, false
		return
	}
	if volKnown && prev.levelKnown && math.Abs(vol-prev.level) > levelSlack {
		// Changed outside Apptrol while untracked (PRIO-02): keep the new level.
		info.level, info.levelKnown = vol, true
		info.restore, info.restoreSet = 0, false
		return
	}
	if volKnown {
		info.level, info.levelKnown = vol, true
	} else {
		info.level, info.levelKnown = prev.level, prev.levelKnown
	}
	info.restore, info.restoreSet = prev.restore, true
}

func (m *Mixer) streamAdded(a *actions, s Stream, vol float64, volKnown, keepLevel bool, prev *streamInfo) {
	info, known := m.streams[s.ID]
	if !known {
		info = &streamInfo{}
		m.streams[s.ID] = info
	}
	newIdentity := !known || !SameStream(info.Stream, s)
	oldTarget := info.target
	newTarget := m.matchStream(s)
	oldRestoreSet := info.restoreSet
	oldLevel, oldLevelKnown := info.level, info.levelKnown
	if newIdentity {
		info.controlSeq = 0
		// Another stream has the id now: carry over talk-over's pending
		// restore only for a resync or in-place rename of the same target
		// whose volume still matches what Apptrol wrote (INPUT-04, #291).
		carry := prev
		if carry == nil && known && oldTarget != "" && oldTarget == newTarget {
			carry = info
		}
		if carry != nil && carry.target != newTarget {
			carry = nil
		}
		m.carryTalkOver(info, carry, vol, volKnown)
	}
	info.Stream = s
	info.target = newTarget
	rearmDuck := false
	if oldTarget != "" && oldTarget != newTarget {
		rearmDuck = m.talkingOver() && oldRestoreSet && (!volKnown || !oldLevelKnown || math.Abs(vol-oldLevel) <= levelSlack)
		m.releaseStream(a, info)
	}
	if !newIdentity && oldTarget == info.target {
		return // property change without effect
	}
	if info.target != "" {
		c := m.controlOf[info.target]
		a.notice(slog.LevelInfo, "stream matched", m.about(c, append(streamAttrs(s), logattr.KeyStreamCorked, s.Corked)...)...)
	}
	m.applyStream(a, info, keepLevel || (known && oldTarget != "" && oldTarget == newTarget), rearmDuck)
}

// releaseStream runs after changing the assignment and before any writes by
// the new owner. A pending talk-over restore can only carry over to a
// known position, which bounds it when applied (CTRL-06, PRIO-04, INPUT-04).
func (m *Mixer) releaseStream(a *actions, s *streamInfo) {
	m.releaseSeq++
	s.releaseSeq = m.releaseSeq
	s.controlSeq = 0
	a.add(ReleaseStream{StreamID: s.ID, Unmute: s.target == "" && s.muteKnown && s.muteSent})
	s.muteKnown = false
	if _, known := m.positions[m.controlOf[s.target]]; s.target == "" || !known {
		s.restore, s.restoreSet = 0, false
	}
}

// applyStream gives a stream its control's position (PRIO-03, or leaves the
// volume alone when unknown, PRIO-04) and its mute (PRIO-05).
// During talk-over it never raises a stream: if its level is already at or
// below what talk-over allows, it is left untouched on both entry and exit.
// Otherwise keepLevel remembers its earlier level (snapshots and rematches),
// while brand-new streams return to their control's position (INPUT-04,
// INPUT-06, PRIO-02, PRIO-03, #291).
func (m *Mixer) applyStream(a *actions, s *streamInfo, keepLevel, rearmDuck bool) {
	m.applyStreamVolume(a, s, keepLevel, rearmDuck)
	m.applyStreamMute(a, s)
}

func (m *Mixer) applyStreamVolume(a *actions, s *streamInfo, keepLevel, rearmDuck bool) {
	if s.target == "" {
		return
	}
	v, ok := m.positions[m.controlOf[s.target]]
	if !ok {
		return
	}
	controlVol := m.volume(s.target, v)
	if !m.talkingOver() {
		s.restore, s.restoreSet = 0, false
		m.setStreamVolume(a, s, controlVol)
		return
	}
	goal := math.Min(controlVol, float64(m.talkOverPercent())/100)
	if s.restoreSet {
		// Bound any pending restore by the current control and max_volume cap,
		// and never overwrite it with the ducked level (INPUT-04, #291).
		s.restore = math.Min(s.restore, controlVol)
	}
	if s.levelKnown && s.level <= goal+levelSlack {
		if rearmDuck {
			// ReleaseStream cleared the old guard; re-arm it at Apptrol's
			// own ducked level without raising the stream (PRIO-03, INPUT-04, #292).
			target := goal
			if s.level < goal-levelSlack {
				target = s.level
			}
			m.setStreamVolume(a, s, target)
		}
		// Already at or below what talk-over allows: leave it alone so it is
		// neither raised nor rewritten on exit (INPUT-04, #291).
		return
	}
	if !s.restoreSet {
		if keepLevel && s.levelKnown {
			s.restore, s.restoreSet = math.Min(s.level, controlVol), true
		} else {
			s.restore, s.restoreSet = controlVol, true
		}
	}
	m.setStreamVolume(a, s, goal)
}

// applyVolumes updates every stream when talk-over starts, changes its level
// or ends. Streams talk-over never wrote to are left alone on exit; streams it
// ducked return to the level they had before talk-over started, unless their
// control moved (INPUT-06) or an outside change replaced it (PRIO-02, #291).
func (m *Mixer) applyVolumes(a *actions, after talkOverState) {
	for _, s := range m.sortedStreams() {
		if !after.on {
			restore, ok := s.restore, s.restoreSet
			s.restore, s.restoreSet = 0, false
			if !ok || s.target == "" {
				continue
			}
			if s.levelKnown && math.Abs(s.level-restore) <= levelSlack {
				continue
			}
			m.setStreamVolume(a, s, restore)
			continue
		}
		if s.target == "" {
			continue
		}
		v, ok := m.positions[m.controlOf[s.target]]
		if !ok {
			continue
		}
		limit := float64(after.percent) / 100
		if s.restoreSet {
			goal := math.Min(s.restore, limit)
			if s.levelKnown && math.Abs(s.level-goal) <= levelSlack {
				continue
			}
			m.setStreamVolume(a, s, goal)
			continue
		}
		if s.levelKnown {
			if s.level <= limit+levelSlack {
				continue
			}
			s.restore, s.restoreSet = s.level, true
			m.setStreamVolume(a, s, limit)
			continue
		}
		// Earlier level unknown: fall back to the control's position (INPUT-04).
		controlVol := m.volume(s.target, v)
		s.restore, s.restoreSet = controlVol, true
		m.setStreamVolume(a, s, math.Min(controlVol, limit))
	}
}

// resyncStream reconciles a surviving stream on the same connection using
// one priority rule: control move > guard > outside change > talk-over step.
// The mixer has already handled any controls moved during the stall; later
// writes overtake a queued snapshot (SVC-04, PRIO-01, PRIO-02, PRIO-03,
// INPUT-04, INPUT-06, ADR 0020).
func (m *Mixer) resyncStream(a *actions, s *streamInfo, e AudioSnapshot, before talkOverState) {
	actual, known := e.StreamVolumes[s.ID]
	goal, wanted := s.level, s.levelKnown
	controlWon := false
	if s.volumeSeq <= e.Resync.Through && known {
		// If a write overtook this snapshot, its older read cannot tell us
		// anything about the result. If a release overtook it, old guard and
		// missed-write facts belonged to the previous assignment (CTRL-06, #292).
		var rs ResyncStream
		if s.releaseSeq <= e.Resync.ReleaseThrough {
			rs = e.Resync.Streams[s.ID]
		}
		controlMove := rs.MissedSince > 0 && s.controlSeq >= rs.MissedSince
		outside := !rs.Retry && (rs.Missed || !wanted || math.Abs(actual-goal) > levelSlack)
		_, hasPos := m.positions[m.controlOf[s.target]]
		switch {
		case s.target == "", !hasPos:
			goal, wanted = actual, true
			s.restore, s.restoreSet = 0, false
		case controlMove:
			controlWon = true
		case rs.Guarded:
			// Inside the new-stream guard window: keep the wanted level and
			// any talk-over restore instead of taking over the server restore.
		case outside:
			goal, wanted = actual, true
			s.restore, s.restoreSet = 0, false
		}
		s.level, s.levelKnown = actual, true
	}
	after := m.talkOver()
	if s.restoreSet && !before.same(after) {
		// Choosing microphones during the snapshot can itself release a
		// held button, ending talk-over or raising its limit (INPUT-09).
		goal, wanted = s.restore, true
		if after.on {
			goal = math.Min(goal, float64(after.percent)/100)
		} else {
			s.restore, s.restoreSet = 0, false
		}
	}
	if after.on && !s.restoreSet && wanted && goal > float64(after.percent)/100+levelSlack {
		if _, ok := m.positions[m.controlOf[s.target]]; ok && s.target != "" {
			s.restore, s.restoreSet = goal, true
			goal = float64(after.percent) / 100
		}
	}
	if wanted && (!s.levelKnown || math.Abs(s.level-goal) > levelSlack) {
		m.setStreamVolume(a, s, goal)
		if controlWon {
			s.controlSeq = s.volumeSeq
		}
	}
	s.muteKnown = false
	m.applyStreamMute(a, s)
}

func (m *Mixer) audioSnapshot(a *actions, e AudioSnapshot) {
	before := m.talkOver()
	held := m.deviceFor
	prevStreams := m.streams
	m.streams = map[uint32]*streamInfo{}
	m.devices = map[string]Device{}
	m.deviceMuteSent, m.deviceMuteFailed = map[string]bool{}, map[string]bool{}
	for _, d := range e.Devices {
		m.devices[d.Name] = d
	}
	for _, dev := range slices.Sorted(maps.Keys(m.inputMuteFailures)) {
		if _, present := m.devices[dev]; !present {
			m.forgetDeviceMute(a, dev)
		}
	}
	m.outputsSnapshot(a, e.Outputs, e.DefaultOutput)
	m.defaultInput = e.DefaultInput
	// Keep previous bindings until selection so a resync can end held states
	// and release the old microphone too (INPUT-09, ADR 0038).
	from := len(*a)
	m.chooseDevices(a, chooseConnect)
	for _, id := range m.inputTargets() {
		dev := m.deviceFor[id]
		if dev == "" || held[id] != dev {
			continue
		}
		if !m.setup.Targets[id].FollowsDefault {
			m.applyInputVolume(a, id, dev)
		}
		if _, failed := m.inputMuteFailures[dev]; failed {
			// A fresh connection can confirm a mute even during backoff (SVC-04).
			if _, pending := m.deviceMutePending[dev]; !pending {
				m.sendDeviceMute(a, dev, m.effectiveMute(id))
			}
		}
	}
	for _, dev := range sortedDeviceNames(m.devices) {
		m.answerDevice(a, m.devices[dev], from)
	}
	for _, id := range m.inputTargets() {
		if _, ok := m.deviceFor[id]; !ok && !m.setup.Targets[id].FollowsDefault && m.blockedInputs[id] == "" {
			a.notice(slog.LevelWarn, "no input device matches", m.aboutTarget(id,
				logattr.KeyMatch, strings.Join(m.setup.Targets[id].Match, ", "))...)
		}
	}
	if st := m.talkOver(); st.on {
		// talk_over on M in mute mode: live since the start (INPUT-04)
		a.notice(slog.LevelInfo, "talk-over on", m.about(Control{Slider, st.col}, logattr.KeyTalkOver, st.percent)...)
	}
	for _, s := range e.Streams {
		vol, volKnown := e.StreamVolumes[s.ID]
		old := prevStreams[s.ID]
		if e.Resync != nil && old != nil {
			if SameStream(old.Stream, s) {
				old.Stream = s
				m.streams[s.ID] = old
				m.resyncStream(a, old, e, before)
				continue
			}
			if old.target != "" && m.matchStream(s) != old.target {
				// Same session, same stream ID, changed properties during the stall
				// ended or moved its assignment: keep the old entry so streamAdded
				// releases its guard and any active mute (CTRL-06, PRIO-04,
				// SVC-04, #292).
				m.streams[s.ID] = old
				m.streamAdded(a, s, vol, volKnown, false, nil)
				continue
			}
			// Same target (or still unassigned) after a rename during the stall:
			// pass old as prev with keepLevel=false so a landed talk-over duck
			// keeps a slider move's restore while a missed duck falls back to
			// the new control position (PRIO-01, INPUT-04, CTRL-06, SVC-04).
			m.streamAdded(a, s, vol, volKnown, false, old)
			continue
		}
		var prev *streamInfo
		if old != nil && SameStream(old.Stream, s) {
			prev = old
		}
		m.streamAdded(a, s, vol, volKnown, e.Resync == nil, prev)
	}
}

// ---- devices -----------------------------------------------------------------

func (m *Mixer) inputTargets() []string {
	var ids []string
	for _, c := range m.assignedControls() {
		id := m.setup.Assignments[c]
		if m.setup.Targets[id].Kind == Input {
			ids = append(ids, id)
		}
	}
	return ids
}

func (m *Mixer) deviceMatches(id string, d Device) bool {
	name, desc := strings.ToLower(d.Name), strings.ToLower(d.Description)
	for _, f := range m.fragments[id] {
		if strings.Contains(name, f) || strings.Contains(desc, f) { // CFG-05
			return true
		}
	}
	return false
}

func contains(m map[string]string, v string) bool {
	for _, x := range m {
		if x == v {
			return true
		}
	}
	return false
}

// ---- configuration -----------------------------------------------------------

// setReloadSetup drops retries superseded by the new assignment or button
// mode in both the LED gate preview and the actual reload (LED-14, ADR 0049).
func (m *Mixer) setReloadSetup(a *actions, s Setup) {
	old := m.setup.Assignments
	var oldMuteModes [NumColumns + 1][2]Mode
	for col := 1; col <= NumColumns; col++ {
		oldMuteModes[col] = m.inputMuteModes(col)
	}
	m.setSetup(s)
	for col := 1; col <= NumColumns; col++ {
		// An input can sit on a knob too; moving it is a new request (INPUT-09, ADR 0049).
		for _, c := range []Control{{Slider, col}, {Knob, col}} {
			// M and S belong to the slider; a knob has no buttons.
			modes := c.Kind == Slider && oldMuteModes[col] != m.inputMuteModes(col)
			if dev := m.deviceFor[old[c]]; dev != "" && (old[c] != m.setup.Assignments[c] || modes) {
				m.dropDeviceMuteFailure(a, dev)
			}
		}
	}
}

// configChanged applies a new setup (CFG-06). Positions stay (they are
// physical). A user mute stays only if the control keeps the same target; solo
// ends if its column changes.
func (m *Mixer) configChanged(a *actions, s Setup, latchCols map[int]bool) {
	old := m.setup.Assignments
	oldControlOf := m.controlOf
	var wasInput [NumColumns + 1]bool
	for col := 1; col <= NumColumns; col++ {
		wasInput[col] = m.isInputColumn(col)
	}
	talkBefore := m.talkOver()
	oldModes := m.heldModes() // modes of held buttons
	oldMax := map[string]float64{}
	for id := range m.setup.Targets {
		oldMax[id] = m.maxVolume(id)
	}
	m.setReloadSetup(a, s)
	m.forgetAnswers()
	m.told = nil // it names what the controls had before (CFG-06)
	for col := 1; col <= NumColumns; col++ {
		if !wasInput[col] && m.isInputColumn(col) {
			// No short answer on a microphone column; the mixer cannot know
			// whether one still runs there (LED-11, ADR 0051 section 1).
			a.add(EndLEDAnswer{Column: col})
		}
	}
	m.applyReloadHeldAndMutes(a, old, oldModes)
	// maxChanged: the target's max_volume changed, so its volume must be set again.
	maxChanged := func(id string) bool { return id != "" && oldMax[id] != m.maxVolume(id) }
	if m.solo != 0 {
		c := Control{Slider, m.solo}
		id, ok := m.setup.Assignments[c]
		if !ok || old[c] != id || m.setup.Targets[id].Kind != App {
			m.endSoloFeedback()
			m.solo = 0
		}
	}
	if m.waiting != nil {
		// The first valid configuration: apply the state kept since the
		// start, before the streams and inputs get their volumes (STATE-08, ADR 0025).
		m.restore(*m.waiting)
		m.waiting = nil
	}
	// Latch rejected reload opens as saved user mutes before stream, device,
	// and talk-over updates run so they never unmute or duck apps (LED-14, ADR 0054).
	for col := 1; col <= NumColumns; col++ {
		if latchCols[col] {
			c := Control{Slider, col}
			m.muted[c] = true
			a.notice(slog.LevelInfo, "muted", m.about(c)...)
		}
	}
	for _, info := range m.sortedStreams() {
		before, beforeControl := info.target, oldControlOf[info.target]
		info.target = m.matchStream(info.Stream)
		assignmentChanged := info.target != before || (info.target != "" && m.controlOf[info.target] != beforeControl)
		rearmDuck := false
		if before != "" && assignmentChanged {
			rearmDuck = m.talkingOver() && info.restoreSet
			m.releaseStream(a, info)
		}
		// Re-apply when the stream's app, the app's control or its max_volume changed.
		if assignmentChanged || maxChanged(info.target) {
			if info.target != "" {
				a.notice(slog.LevelInfo, "stream matched", m.aboutTarget(info.target, streamAttrs(info.Stream)...)...)
			}
			m.applyStream(a, info, true, rearmDuck)
		}
	}
	m.rematchPlayers(a) // a player may belong to another control now (MEDIA-03)
	devBefore := map[string]string{}
	for id, dev := range m.deviceFor {
		devBefore[id] = dev
	}
	m.chooseDevices(a, chooseReload)
	// An input that kept its device but moved to another control, or got
	// another max_volume, gets its volume set again.
	for id, dev := range m.deviceFor {
		c := m.controlOf[id]
		if !m.setup.Targets[id].FollowsDefault && devBefore[id] == dev && (oldControlOf[id] != c || maxChanged(id)) {
			if v, ok := m.positions[c]; ok {
				a.add(SetDeviceVolume{Device: dev, Volume: m.volume(id, v)})
			}
		}
	}
	// Outputs likewise; a reload that leaves one without a device warns (OUT-02, OUT-13, ADR 0027).
	outBefore := map[string]string{}
	for id, dev := range m.outputFor {
		outBefore[id] = dev
	}
	m.chooseOutputs(a, chooseReload)
	m.reapplyOutputs(a, outBefore, oldControlOf, maxChanged)
	m.updateSoloFeedback(a)
	m.applyChange(a, talkBefore, Control{}) // talk-over may have ended, or changed its volume
	m.decideController(a)                   // at_login_screen may have changed (CFG-24)
	a.add(ResendLEDs{})                     // reload also applies any saved state from startup (LED-07)
	a.add(StateChanged{})
}

// ---- the user in front (ADR 0029) --------------------------------------------

// decideController lets go of the controller while another user's session is
// in front at the seat, or the login screen with at_login_screen = "release",
// and takes it back when this user, or nobody, is in front again (SVC-08 to
// SVC-10). With "keep", the login screen changes nothing: the controller
// stays with whoever had it last, so coming back from another user through
// the login screen, this Apptrol takes it only once this user is in front.
// When it cannot be told, the controller is held as before (SVC-12). Only a
// change is acted on and logged, with whose session is in front as the
// reason.
func (m *Mixer) decideController(a *actions) {
	front := m.front.Front
	if front == FrontLoginScreen && !m.setup.ReleaseAtLoginScreen {
		if !m.keptAtLogin {
			msg := "login screen in front; keeping the controller"
			if m.released {
				msg = "login screen in front; the controller stays with the other user"
			}
			a.notice(slog.LevelInfo, msg, logattr.KeySeatFront, string(front), logattr.KeyAtLoginScreen, "keep")
		}
		m.keptAtLogin = true
		return
	}
	m.keptAtLogin = false
	release := front == FrontOtherUser || front == FrontLoginScreen
	if release == m.released {
		return
	}
	m.released = release
	if !release {
		a.notice(slog.LevelInfo, "this user is in front again; taking the controller", logattr.KeySeatFront, string(front))
		a.add(TakeController{Epoch: m.epoch}) // the LEDs follow with ControllerConnected (LED-07)
		return
	}
	attrs := []any{logattr.KeySeatFront, string(front)}
	if m.front.SessionID != "" {
		attrs = append(attrs, logattr.KeySessionID, m.front.SessionID)
	}
	a.notice(slog.LevelInfo, "another user is in front; releasing the controller", attrs...)
	// The releases of held buttons will never arrive (INPUT-07), and presses
	// still queued behind this change must not start new held states.
	before := m.talkOver()
	m.endHeld(a, "controller_released", func(LED) bool { return true })
	m.inputClosed = true
	m.epoch++ // sessions opened before this release keep the old epoch
	m.applyChange(a, before, Control{})
	a.add(ReleaseController{}) // the service turns every LED off first (SVC-09)
}

// pressIgnored drops a press made before the controller was let go that
// arrives after it, until the controller's next session connects. The events
// of one session arrive in order, but the seat change comes from another
// adapter: a press can wait in the queue behind it. Its release is never
// read once the controller is closed, so a held state it started, such as
// hold-to-talk, would never end (SVC-09, INPUT-07, INPUT-03). Releases and
// moves are not dropped: they cannot start anything.
func (m *Mixer) pressIgnored(a *actions, b LED) bool {
	if !m.inputClosed {
		return false
	}
	a.notice(slog.LevelDebug, "button ignored: the controller is let go", logattr.KeyButton, b.String())
	return true
}

// ---- helpers -----------------------------------------------------------------

// assignedControls lists assigned controls in a fixed order: sliders 1–8, then knobs 1–8.
func (m *Mixer) assignedControls() []Control {
	var out []Control
	for _, k := range []ControlKind{Slider, Knob} {
		for col := 1; col <= NumColumns; col++ {
			c := Control{k, col}
			if _, ok := m.setup.Assignments[c]; ok {
				out = append(out, c)
			}
		}
	}
	return out
}

func (m *Mixer) sortedStreams() []*streamInfo {
	out := make([]*streamInfo, 0, len(m.streams))
	for _, s := range m.streams {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// streamAttrs are the log attributes of a stream; the binary only when the
// app reports one.
func streamAttrs(s Stream) []any {
	attrs := []any{logattr.KeyStreamID, s.ID, logattr.KeyStreamName, s.AppName}
	if s.Binary != "" {
		attrs = append(attrs, logattr.KeyExecutableName, s.Binary)
	}
	return attrs
}
