package mixer

import (
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"testing"

	"github.com/Dzobash/apptrol/internal/leds"
)

// world is a fake audio server and controller: it applies the mixer's actions,
// so tests can assert on what a user would hear and see.
type world struct {
	t *testing.T
	m *Mixer

	streamVol    map[uint32]float64
	streamMute   map[uint32]bool
	devVol       map[string]float64
	devMute      map[string]bool
	outVol       map[string]float64 // output devices' volume (OUT-01)
	outMute      map[string]bool    // output devices' mute (OUT-06)
	released     []string           // output devices released (ReleaseOutput), in order
	kept         []string           // output devices kept (KeepOutput), in order
	forgot       []string           // output volumes no longer defended (ForgetOutputVolume), in order
	leds         map[LED]bool
	ledBase      map[LED]bool
	patterns     map[LED]leds.Pattern // the underlying pattern of each LED
	saves        int
	notices      []Notice
	commands     []PlayerCommand // media player commands sent
	launched     []LaunchApp     // apps started
	holds        []After         // pause delays the service was asked to run
	answers      []After         // waits for a player's answer it was asked to run (OSD-12)
	controller   []Action        // ReleaseController and TakeController, in order
	last         []Action        // actions of the most recent do call, all its events
	feedback     []Feedback      // outcomes for the screen (OSD-11)
	queued       *Feedback       // what the display would still have to send (OSD-12)
	live         []string        // microphones a read showed live (OSD-15)
	endedAnswers []EndLEDAnswer  // answer ends the mixer asked for, in order

	// The world's own simple outage model (LED-12): the server was lost and
	// no snapshot followed, and its newest timer elapsed.
	audioLost bool
	outageDue bool
}

// Standard test setup: the example layout.
//
//	slider1 = spotify   slider2 = browser (firefox, vivaldi)   slider3 = discord
//	slider8 = mic (input "goxlr")   knob1 = games (steam)
func testSetup() Setup {
	return Setup{
		Targets: map[string]Target{
			"spotify": {ID: "spotify", Name: "Spotify", Kind: App, Match: []string{"spotify"}},
			"browser": {ID: "browser", Name: "Browser", Kind: App, Match: []string{"firefox", "Vivaldi"}},
			"discord": {ID: "discord", Name: "Discord", Kind: App, Match: []string{"discord", "vesktop"}},
			"games":   {ID: "games", Name: "Games", Kind: App, Match: []string{"steam"}},
			"mic":     {ID: "mic", Name: "Microphone", Kind: Input, Match: []string{"goxlr"}, TalkOverVolume: DefaultTalkOverVolume},
			"spare":   {ID: "spare", Name: "Spare", Kind: App, Match: []string{"spare"}},
		},
		Assignments: map[Control]string{
			{Slider, 1}: "spotify",
			{Slider, 2}: "browser",
			{Slider, 3}: "discord",
			{Slider, 8}: "mic",
			{Knob, 1}:   "games",
		},
	}
}

// Streams and devices used throughout the tests.
var (
	spotify = Stream{ID: 10, AppName: "Spotify"}
	firefox = Stream{ID: 11, AppName: "Firefox", Binary: "firefox"}
	ffTab2  = Stream{ID: 12, AppName: "Firefox", Binary: "firefox"}
	discord = Stream{ID: 13, AppName: "WEBRTC VoiceEngine", Binary: "Discord"}
	steam   = Stream{ID: 14, AppName: "SDL Application", Binary: "steam_game"}
	viber   = Stream{ID: 15, AppName: "ViberPC", Binary: "Viber"}
	goxlr   = Device{Name: "alsa_input.usb-Vendor_GoXLR_Mini-00.HiFi__Mic__source", Description: "GoXLR Mini Mic"}
	webcam  = Device{Name: "alsa_input.usb-Brand_Webcam-02.analog-stereo", Description: "USB Webcam"}
)

func newWorld(t *testing.T, setup Setup, saved State) *world {
	t.Helper()
	w := &world{
		t: t, m: New(setup, saved),
		streamVol: map[uint32]float64{}, streamMute: map[uint32]bool{},
		devVol: map[string]float64{}, devMute: map[string]bool{}, outVol: map[string]float64{},
		leds: map[LED]bool{}, ledBase: map[LED]bool{}, outMute: map[string]bool{},
	}
	w.init()
	return w
}

// init makes the map every world needs besides the mixer's.
func (w *world) init() {
	if w.patterns == nil {
		w.patterns = map[LED]leds.Pattern{}
	}
}

// started: a world with the controller connected and the usual streams playing.
func started(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, testSetup(), State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber}, Devices: []Device{goxlr, webcam}})
	return w
}

func (w *world) do(evs ...Event) *world {
	w.t.Helper()
	w.last = nil
	w.init()
	for _, ev := range evs {
		wasLost := w.audioLost
		w.forgetGone(ev)
		shown := len(w.feedback)
		acts := w.m.Handle(ev)
		w.apply(acts)
		for _, a := range acts {
			if a, ok := a.(SetDeviceMute); ok {
				// Settle the successful write without starting another user
				// event that would erase this turn's OutcomeOver (OSD-12).
				var result actions
				w.m.deviceMuteResult(&result, DeviceMuteResult{Device: a.Device, Muted: a.Muted})
				w.apply(result)
			}
		}
		w.queue(w.feedback[shown:])
		if _, ok := ev.(AudioLost); ok && wasLost {
			// A further AudioLost in the same outage changes nothing: it
			// must not start another wait (LED-12, ADR 0051 section 4).
			// Only this event's own actions count: w.last collects the
			// actions of every event in the call, and an earlier event may
			// have started the outage's wait correctly.
			for _, a := range acts {
				if h, ok := a.(After); ok && h.Reason == WaitAudio {
					w.t.Fatalf("a further AudioLost in one outage started %v", h)
				}
			}
		}
	}
	return w
}

// queue does what the service and the display do with an outcome that nothing sends yet.
func (w *world) queue(told []Feedback) {
	w.t.Helper()
	if w.m.OutcomeOver() {
		w.queued = nil
	}
	if len(told) > 1 {
		w.t.Fatalf("one event told %+v", told)
	}
	if len(told) == 1 {
		w.queued = nil
		if f, ok := w.m.Outcome(); ok {
			w.queued = &f
		}
	}
}

// shutdown stops the mixer like the service does (SVC-07).
func (w *world) shutdown() {
	w.t.Helper()
	w.last = nil
	w.apply(w.m.Shutdown())
}

// apply carries out the mixer's actions.
func (w *world) apply(acts []Action) {
	w.t.Helper()
	w.last = append(w.last, acts...)
	for _, a := range acts {
		switch a := a.(type) {
		case SetStreamVolume:
			if a.Volume < 0 || a.Volume > MaxBoost {
				w.t.Fatalf("volume out of range: %v", a)
			}
			w.streamVol[a.StreamID] = a.Volume
		case SetStreamMute:
			w.streamMute[a.StreamID] = a.Muted
		case ReleaseStream:
			if a.Unmute {
				w.streamMute[a.StreamID] = false
			}
		case SetDeviceVolume:
			w.devVol[a.Device] = a.Volume
		case SetDeviceMute:
			w.devMute[a.Device] = a.Muted
		case SetOutputMute:
			w.outMute[a.Device] = a.Muted
		case SetOutputVolume:
			if a.Volume < 0 || a.Volume > MaxBoost {
				w.t.Fatalf("volume out of range: %v", a)
			}
			w.outVol[a.Device] = a.Volume
		case ReleaseOutput:
			w.released = append(w.released, a.Device)
		case KeepOutput:
			w.kept = append(w.kept, a.Device)
		case ForgetOutputVolume:
			w.forgot = append(w.forgot, a.Device)
		case ReleaseDevice, KeepDevice, ForgetDeviceVolume:
			// Adapter ownership answers have no simulated hardware effect (INPUT-09, ADR 0038).
		case ScheduleDeviceMuteRetry, CancelDeviceMuteRetry:
			// Tests deliver retry events themselves (ADR 0049).
		case SetLED:
			w.ledBase[a.LED] = a.Pattern == leds.On
			w.leds[a.LED] = w.ledBase[a.LED]
			w.patterns[a.LED] = a.Pattern
		case ResendLEDs:
			maps.Copy(w.leds, w.ledBase)
		case EndLEDAnswer:
			w.endedAnswers = append(w.endedAnswers, a)
		case StartLEDAnswer:
			// Answer frames are tested in the driver and service.
		case StateChanged:
			w.saves++
		case Notice:
			w.notices = append(w.notices, a)
		case PlayerCommand:
			w.commands = append(w.commands, a)
		case LaunchApp:
			w.launched = append(w.launched, a)
		case After:
			if a.Reason == WaitAnswer { // only the screen waits for it (OSD-12)
				w.answers = append(w.answers, a)
				continue
			}
			w.holds = append(w.holds, a)
		case ReleaseController, TakeController:
			w.controller = append(w.controller, a)
		case Feedback:
			if a.Confirmed && a.Type == Input.String() {
				w.t.Errorf("a microphone's mute called confirmed: %+v", a) // OSD-15, also while fuzzing
			}
			w.feedback = append(w.feedback, a)
		case MicrophoneLive:
			w.live = append(w.live, a.TargetID)
		default:
			w.t.Fatalf("unknown action %T", a)
		}
	}
}

// forgetGone models the audio server: a stream or device that disappears takes
// its volume and mute with it; one that reappears starts fresh.
func (w *world) forgetGone(ev Event) {
	switch e := ev.(type) {
	case StreamRemoved:
		delete(w.streamVol, e.ID)
		delete(w.streamMute, e.ID)
	case DeviceRemoved:
		delete(w.devVol, e.Name)
		delete(w.devMute, e.Name)
	case OutputRemoved:
		delete(w.outVol, e.Name)
		delete(w.outMute, e.Name)
	case OutputMuteChanged:
		w.outMute[e.Name] = e.Muted
	case AudioSnapshot:
		present := map[uint32]bool{}
		for _, s := range e.Streams {
			present[s.ID] = true
		}
		for id := range w.streamMute {
			if !present[id] {
				delete(w.streamMute, id)
				delete(w.streamVol, id)
			}
		}
		for id, v := range e.StreamVolumes {
			w.streamVol[id] = v
		}
		devs := map[string]bool{}
		for _, d := range e.Devices {
			devs[d.Name] = true
		}
		for n := range w.devMute {
			if !devs[n] {
				delete(w.devMute, n)
				delete(w.devVol, n)
			}
		}
		outs := map[string]bool{}
		for _, d := range e.Outputs {
			outs[d.Name] = true
		}
		for n := range w.outVol {
			if !outs[n] {
				delete(w.outVol, n)
			}
		}
		w.audioLost, w.outageDue = false, false // the snapshot closes the outage (LED-12)
	case StreamMuteChanged: // someone else changed it on the server (MUTE-07)
		w.streamMute[e.ID] = e.Muted
	case AudioLost: // the world's own outage model (LED-12)
		w.audioLost = true
	case Elapsed:
		// The outage is due once the newest audio timer elapsed while the
		// server was lost; an older timer never makes it due.
		if e.Reason == WaitAudio && w.audioLost {
			var seq uint64
			for _, h := range w.holds {
				if h.Reason == WaitAudio {
					seq = h.Seq
				}
			}
			if e.Seq == seq {
				w.outageDue = true
			}
		}
	case StreamVolumeChanged: // the stream now has this volume (PRIO-02, INPUT-04)
		w.streamVol[e.ID] = e.Volume
	case DeviceMuteChanged:
		w.devMute[e.Name] = e.Muted
	case StreamAdded:
		if info, known := w.m.streams[e.Stream.ID]; !known || !SameStream(info.Stream, e.Stream) {
			delete(w.streamVol, e.Stream.ID)
			delete(w.streamMute, e.Stream.ID)
			if e.VolumeKnown {
				w.streamVol[e.Stream.ID] = e.Volume
			}
		}
	}
}

func (w *world) move(k ControlKind, col, value int) *world {
	return w.do(ControlMoved{Control{k, col}, value})
}

func (w *world) press(b ButtonKind, col int) *world { return w.do(ButtonPressed{b, col}) }

func (w *world) release(b ButtonKind, col int) { w.do(ButtonReleased{b, col}) }

// elsewhere models a volume changed outside Apptrol, e.g. by the desktop's
// volume applet: the server has it now, and the mixer hears of it (PRIO-02).
func (w *world) elsewhere(id uint32, volume float64) {
	w.do(StreamVolumeChanged{ID: id, Volume: volume})
}

func (w *world) volume(id uint32) (float64, bool) {
	v, ok := w.streamVol[id]
	return v, ok
}

// muted reports what the user hears: true only if a mute was actually sent.
func (w *world) muted(id uint32) bool { return w.streamMute[id] }

func (w *world) led(b ButtonKind, col int) bool { return w.leds[LED{Button: b, Column: col}] }

func (w *world) wantVolume(id uint32, want float64) {
	w.t.Helper()
	got, ok := w.volume(id)
	if !ok || !near(got, want) {
		w.t.Errorf("stream %d volume = %v (set: %v), want %v", id, got, ok, want)
	}
}

func (w *world) wantMuted(want bool, ids ...uint32) {
	w.t.Helper()
	for _, id := range ids {
		if w.muted(id) != want {
			w.t.Errorf("stream %d muted = %v, want %v", id, w.muted(id), want)
		}
	}
}

func (w *world) wantLEDs(col int, s, m, r bool) {
	w.t.Helper()
	got := [3]bool{w.led(ButtonS, col), w.led(ButtonM, col), w.led(ButtonR, col)}
	if got != [3]bool{s, m, r} {
		w.t.Errorf("column %d LEDs S/M/R = %v, want %v", col, got, [3]bool{s, m, r})
	}
}

func (w *world) wantNotice(level slog.Level, msg string) {
	w.t.Helper()
	for _, n := range w.notices {
		if n.Level == level && strings.Contains(n.Msg, msg) {
			return
		}
	}
	w.t.Errorf("no %v notice containing %q in %v", level, msg, w.notices)
}

func (w *world) noActionFor(id uint32) {
	w.t.Helper()
	for _, a := range w.last {
		switch a := a.(type) {
		case SetStreamVolume:
			if a.StreamID == id {
				w.t.Errorf("unexpected %v", a)
			}
		case SetStreamMute:
			if a.StreamID == id {
				w.t.Errorf("unexpected %v", a)
			}
		case ReleaseStream:
			if a.StreamID == id {
				w.t.Errorf("unexpected %v", a)
			}
		}
	}
}

func (w *world) noVolumeFor(id uint32) {
	w.t.Helper()
	for _, a := range w.last {
		if v, ok := a.(SetStreamVolume); ok && v.StreamID == id {
			w.t.Errorf("unexpected %v", v)
		}
	}
}

func near(a, b float64) bool { d := a - b; return d < 1e-9 && d > -1e-9 }

func (a SetStreamVolume) String() string {
	return fmt.Sprintf("SetStreamVolume(%d, %.3f)", a.StreamID, a.Volume)
}
func (a SetStreamMute) String() string {
	return fmt.Sprintf("SetStreamMute(%d, %v)", a.StreamID, a.Muted)
}
