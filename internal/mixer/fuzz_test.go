package mixer

import (
	"math"
	"testing"

	"github.com/Dzobash/apptrol/internal/leds"
)

// FuzzMixer drives the mixer with random event sequences and checks, after
// every event, rules that must always hold (QA-08).
func FuzzMixer(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add([]byte{3, 0, 3, 1, 3, 0, 4, 2, 9, 9, 3, 0})
	f.Add([]byte{10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21})
	f.Add([]byte{14, 0, 15, 0, 14, 1, 15, 0, 14, 3, 15, 0})
	pool := []Stream{spotify, firefox, ffTab2, discord, steam, viber}
	devices := []Device{goxlr, webcam}
	outs := []Device{speakers, headphones}
	screens := []ScreenState{ScreenUnlocked, ScreenLocked, ScreenInactive, ScreenUnknown}
	f.Add([]byte{16, 0, 0, 7, 1, 7, 17, 0, 8, 1, 16, 0, 2, 7, 3, 7})
	f.Add([]byte{16, 0, 8, 7, 2, 7, 0, 7, 18, 0, 18, 2})
	f.Add([]byte{8, 1, 9, 1, 0, 5, 19, 2, 2, 5, 19, 1, 8, 2, 19, 2, 1, 8, 19, 0})
	f.Add([]byte{4, 0, 2, 1, 20, 0, 2, 1, 21, 0, 10, 1, 21, 2, 10, 1, 21, 1, 21, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		setup := outputSetup() // with outputs on slider7 and knob7 (OUT-01)
		setup.Launchers = map[LED]Launch{
			{Transport: Record}:    {DesktopID: "com.obsproject.Studio"},
			{Transport: MarkerSet}: {Command: []string{"lights-off"}, WhenLocked: true},
		}
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		for i := 0; i+1 < len(data); i += 2 {
			op, arg := data[i]%22, int(data[i+1])
			var ev Event
			switch op {
			case 0:
				ev = ControlMoved{Control{Slider, arg%10 - 0}, arg}
			case 1:
				ev = ControlMoved{Control{Knob, arg % 9}, arg}
			case 2:
				ev = ButtonPressed{ButtonM, arg % 10}
			case 3:
				ev = ButtonPressed{ButtonS, arg % 10}
			case 4:
				ev = StreamAdded{Stream: pool[arg%len(pool)]}
			case 5:
				ev = StreamRemoved{pool[arg%len(pool)].ID}
			case 6:
				ev = DeviceAdded{devices[arg%2]}
			case 7:
				ev = DeviceRemoved{devices[arg%2].Name}
			case 8:
				s := outputSetup()
				if arg%5 == 0 { // the outputs change controls
					s.Assignments[Control{Slider, 7}], s.Assignments[Control{Knob, 7}] = "phones", "main"
				}
				if arg%2 == 0 {
					s.Assignments[Control{Slider, 1}], s.Assignments[Control{Slider, 2}] = "browser", "spotify"
				}
				if arg%3 == 0 {
					delete(s.Assignments, Control{Slider, 3})
				}
				if arg%7 == 0 { // overlapping matches exercise ignored controls (OUT-04, ADR 0035)
					s.Targets["earlier"] = Target{ID: "earlier", Kind: Output, Match: []string{"built-in"}}
					s.Assignments[Control{Slider, 6}] = "earlier"
				}
				if arg%11 != 0 { // the default output, before or after the fixed ones (OUT-03, ADR 0038)
					s.Targets["follow"] = Target{ID: "follow", Kind: Output, FollowsDefault: true}
					s.Assignments[[]Control{{Slider, 5}, {Knob, 8}}[arg%2]] = "follow"
				}
				ev = ConfigChanged{s}
			case 9:
				ev = AudioSnapshot{Streams: pool[:arg%len(pool)], Devices: devices[:arg%3], Outputs: outs[:arg%3],
					DefaultOutput: []string{"", speakers.Name, headphones.Name}[arg%3]}
				switch arg % 7 {
				case 5: // the audio server goes away (LED-12)
					ev = AudioLost{}
				case 6: // any recorded audio timer elapses, the stale ones too
					var waits []After
					for i := range w.holds {
						if w.holds[i].Reason == WaitAudio {
							waits = append(waits, w.holds[i])
						}
					}
					if len(waits) == 0 {
						continue
					}
					ev = Elapsed(waits[arg%len(waits)])
				}
			case 10:
				ev = ButtonPressed{ButtonR, arg % 10}
			case 11:
				// Muted or unmuted outside Apptrol; the server only reports
				// streams it has, and Apptrol only cares about assigned ones.
				s := pool[arg%len(pool)]
				if info, ok := w.m.streams[s.ID]; !ok || info.target == "" {
					continue
				}
				ev = StreamMuteChanged{ID: s.ID, Muted: arg%2 == 0}
			case 12:
				ev = DeviceMuteChanged{Name: devices[arg%2].Name, Muted: arg%3 == 0}
			case 13:
				// Paused or resumed by its app (MEDIA-10), also for streams the
				// mixer does not know (yet).
				ev = StreamCorkChanged{ID: pool[arg%len(pool)].ID, Corked: arg%2 == 0}
			case 14:
				ev = ScreenChanged{State: screens[arg%len(screens)]}
			case 15:
				ev = TransportPressed{Button: []TransportButton{Record, MarkerSet}[arg%2]}
			case 16:
				ev = OutputAdded{outs[arg%2]}
			case 17:
				ev = OutputRemoved{outs[arg%2].Name}
			case 18:
				ev = OutputMuteChanged{Name: outs[arg%2].Name, Muted: arg%3 == 0}
			case 19:
				ev = DefaultOutputChanged{Name: []string{"", speakers.Name, headphones.Name}[arg%3]}
			case 20: // the server refused a mute, or answers late (OSD-12)
				ev = ActionFailed{Gone: arg%5 == 0, Action: []Action{
					SetStreamMute{StreamID: pool[arg%len(pool)].ID, Muted: arg%2 == 0},
					SetDeviceMute{Device: devices[arg%2].Name, Muted: arg%4 < 2},
					SetOutputMute{Device: outs[arg%2].Name, Muted: arg%4 < 2},
					SetStreamVolume{StreamID: pool[arg%len(pool)].ID},
					SetDeviceVolume{Device: devices[arg%2].Name},
					SetOutputVolume{Device: outs[arg%2].Name}}[arg%6]}
			case 21: // a player that is asked, answers, is not reached or stays silent (OSD-12)
				p := player("spotify", "Spotify", "spotify")
				switch arg % 5 {
				case 0:
					ev = PlayerSnapshot{Players: []Player{p}}
				case 1:
					ev = PlayerStatusChanged{BusName: p.BusName, Status: []string{StatusPlaying, StatusPaused, "Stopped"}[arg%3]}
				case 2:
					ev = ActionFailed{Action: PlayerCommand{BusName: p.BusName,
						Command: []string{CommandPlay, CommandPause, CommandNext}[arg%3]}}
				case 3: // any recorded answer timer elapses, the stale ones too
					if len(w.answers) == 0 {
						continue
					}
					ev = Elapsed(w.answers[arg%len(w.answers)])
				case 4:
					ev = DesktopDisconnected{}
				}
			}
			launched, shown := len(w.launched), len(w.feedback)
			w.do(ev)
			checkFeedback(t, w, ev, w.feedback[shown:])
			checkQueued(t, w, ev)
			checkInvariants(t, w)
			checkOutputs(t, w, ev)
			// Launchers start apps only while the screen is unlocked; with
			// when_locked also while locked, but never while unknown
			// (LAUNCH-13, LAUNCH-14).
			for _, l := range w.launched[launched:] {
				switch {
				case w.m.screen == ScreenUnlocked:
				case w.m.screenLocked() && l.Launch.WhenLocked:
				default:
					t.Fatalf("%s launched while the screen is %q", l.Button, w.m.screen)
				}
			}
		}
	})
}

// checkQueued checks that an outcome which waits to be sent is still true (OSD-12).
func checkQueued(t *testing.T, w *world, ev Event) {
	t.Helper()
	f := w.queued
	if f == nil {
		return
	}
	ok := true
	switch f.Kind {
	case FeedbackVolume:
		for id, s := range w.m.streams {
			if v, set := w.streamVol[id]; set && s.target == f.TargetID && s.levelKnown {
				ok = ok && int(math.Round(v*100)) == f.Percent
			}
		}
	case FeedbackMute, FeedbackHeld:
		ok = w.m.effectiveMute(f.TargetID) == f.Muted && (f.Muted && !f.Confirmed || w.m.audioState == audioKnown)
	case FeedbackTalkOver:
		ok = w.m.talkingOver() == f.On
	case FeedbackSolo:
		ok = f.On == (w.m.solo != 0) && (!f.On || w.m.setup.Assignments[Control{Slider, w.m.solo}] == f.TargetID)
	case FeedbackPlayer:
		p := w.m.players[mprisPrefix+"spotify"]
		ok = p != nil && f.On == (p.state.status == StatusPlaying)
	}
	if !ok {
		t.Fatalf("%T %+v left %+v to be shown", ev, ev, *f)
	}
}

// checkFeedback checks what the screen is told: "muted" is a fact only for something
// that is there and whose mute nothing refused, and never "unmuted" or "live" without
// it (OSD-12). What only the screen needs changes no audio.
func checkFeedback(t *testing.T, w *world, ev Event, shown []Feedback) {
	t.Helper()
	if _, ok := ev.(ActionFailed); ok && len(w.last) != 0 {
		t.Fatalf("%+v caused %+v", ev, w.last)
	}
	for _, f := range shown {
		if f.Kind != FeedbackMute && f.Kind != FeedbackHeld || f.Muted && !f.Confirmed {
			continue
		}
		there := false
		switch f.Type {
		case App.String():
			for _, s := range w.m.streams {
				there = there || s.target == f.TargetID
				if s.target == f.TargetID && s.muteFailed {
					t.Fatalf("%T: %+v, but the mute of stream %d was refused", ev, f, s.ID)
				}
			}
		case Input.String():
			there = w.m.deviceFor[f.TargetID] != ""
		case Output.String():
			there = w.m.outputFor[f.TargetID] != ""
		}
		if !there {
			t.Fatalf("%T: %+v, but it is not there", ev, f)
		}
	}
}

func checkInvariants(t *testing.T, w *world) {
	t.Helper()
	m := w.m
	// At most one solo LED, and it matches the solo column.
	lit := 0
	for col := 1; col <= NumColumns; col++ {
		id, ok := m.setup.Assignments[Control{Slider, col}]
		if ok && m.setup.Targets[id].Kind == Input {
			continue // input columns light S permanently
		}
		if w.led(ButtonS, col) {
			lit++
			if m.solo != col {
				t.Fatalf("S%d lit but solo = %d", col, m.solo)
			}
		}
	}
	if lit > 1 {
		t.Fatalf("%d solo LEDs lit", lit)
	}
	// A microphone column is never covered by a problem pattern, and its LEDs
	// keep LED-04: S and R lit, M lit while the mixer does not want the
	// microphone muted (LED-04, LED-11, ADR 0051 section 3).
	for col := 1; col <= NumColumns; col++ {
		if !m.isInputColumn(col) {
			continue
		}
		for _, b := range []ButtonKind{ButtonS, ButtonM, ButtonR} {
			if p := w.patterns[LED{Button: b, Column: col}]; p.RunningColumn() != 0 {
				t.Fatalf("%s%d covered by a problem pattern", b, col)
			}
		}
		id := m.setup.Assignments[Control{Slider, col}]
		if w.led(ButtonM, col) != (!m.effectiveMute(id) && m.blockedInputs[id] == "") {
			t.Fatalf("M%d does not follow LED-04 over input %q", col, id)
		}
	}
	// The running light follows the world's own outage model: due, every
	// column that is not a microphone column runs M and R with S dark; not
	// due, no column runs (LED-12, LED-11, ADR 0051 section 3).
	for col := 1; col <= NumColumns; col++ {
		if m.isInputColumn(col) {
			continue
		}
		s := w.patterns[LED{Button: ButtonS, Column: col}]
		mu := w.patterns[LED{Button: ButtonM, Column: col}]
		r := w.patterns[LED{Button: ButtonR, Column: col}]
		if w.outageDue {
			if s != leds.Off || mu != leds.Running(col) || r != leds.Running(col) {
				t.Fatalf("column %d does not run the audio pattern: S/M/R = %v/%v/%v", col, s, mu, r)
			}
		} else if s.RunningColumn() != 0 || mu.RunningColumn() != 0 || r.RunningColumn() != 0 {
			t.Fatalf("column %d runs a problem pattern without a due outage", col)
		}
	}
	// Every known stream's audible mute matches the model.
	for id, s := range m.streams {
		want := s.target != "" && m.effectiveMute(s.target)
		if w.muted(id) != want && (s.target != "" || w.muted(id)) {
			t.Fatalf("stream %d (%s) muted=%v, model says %v", id, s.AppName, w.muted(id), want)
		}
	}
	// Unassigned apps are never touched.
	if _, ok := w.streamVol[viber.ID]; ok {
		t.Fatal("viber's volume was changed")
	}
	if w.streamMute[viber.ID] {
		t.Fatal("viber was muted")
	}
	// Talk-over never leaves a pending restore volume behind after it ends.
	if !m.talkingOver() {
		for id, s := range m.streams {
			if s.restoreSet {
				t.Fatalf("stream %d kept restoreSet after talk-over ended", id)
			}
		}
	}
}

// outputOwner returns the target that holds output device dev, "" if none.
func (m *Mixer) outputOwner(dev string) string {
	for id, d := range m.outputFor {
		if d == dev {
			return id
		}
	}
	return ""
}

// checkOutputs checks the output rules after every event: an output device is
// set only while an output target on a control holds it (apart from releasing
// mute), and a control on an output changes no stream or input
// (OUT-01, OUT-06, OUT-07, OUT-11, ADR 0035, ADR 0036).
func checkOutputs(t *testing.T, w *world, ev Event) {
	t.Helper()
	var control Control
	switch e := ev.(type) {
	case ControlMoved:
		control = e.Control
	case ButtonPressed:
		control = Control{Slider, e.Column}
	}
	blocked := w.m.blockedOutputs[w.m.setup.Assignments[control]] != ""
	for _, a := range w.last {
		switch a := a.(type) {
		case SetOutputVolume:
			if blocked {
				t.Fatalf("blocked control changed output volume: %v", ev)
			}
			if !contains(w.m.outputFor, a.Device) {
				t.Fatalf("%T: output %s set but held by no target (%v)", ev, a.Device, w.m.outputFor)
			}
			// Only a move sets the default output's volume (OUT-03, ADR 0038).
			if _, moved := ev.(ControlMoved); !moved && w.m.setup.Targets[w.m.outputOwner(a.Device)].FollowsDefault {
				t.Fatalf("%T set the default output's volume: %v", ev, a)
			}
		case SetOutputMute:
			if blocked {
				t.Fatalf("blocked control changed output mute: %v", ev)
			}
			if a.Muted && !contains(w.m.outputFor, a.Device) {
				t.Fatalf("%T: output %s muted without an owner", ev, a.Device)
			}
		case ReleaseOutput:
			if contains(w.m.outputFor, a.Device) {
				t.Fatalf("%T: output %s released but still held (%v)", ev, a.Device, w.m.outputFor)
			}
		case KeepOutput:
			if !contains(w.m.outputFor, a.Device) {
				t.Fatalf("%T: output %s kept but held by no target (%v)", ev, a.Device, w.m.outputFor)
			}
		case ForgetOutputVolume:
			// Only a default control that took the device over (ADR 0038 point 6).
			if !w.m.setup.Targets[w.m.outputOwner(a.Device)].FollowsDefault {
				t.Fatalf("%T: output %s volume forgotten, but not held by a default control (%v)", ev, a.Device, w.m.outputFor)
			}
		case SetDeviceMute:
			if a.Device == speakers.Name || a.Device == headphones.Name {
				t.Fatalf("%T muted an output: %v", ev, a)
			}
		}
	}
	if e, ok := ev.(ControlMoved); ok && w.m.setup.Targets[w.m.setup.Assignments[e.Control]].Kind == Output {
		w.noStreamOrInputActions()
	}
}
