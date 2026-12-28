package mixer

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// Output devices used in the tests (placeholders, not real hardware).
var (
	speakers   = Device{Name: "alsa_output.platform-test_speakers.analog-stereo", Description: "Built-in Audio Analog Stereo"}
	headphones = Device{Name: "alsa_output.usb-Brand_Headset-00.analog-stereo", Description: "USB Headset"}
)

// idleOutputs returns the "output device not on a control" records among
// notices, in order, as device name → description; each must be at debug.
func idleOutputs(t *testing.T, notices []Notice) (names, descriptions []string) {
	t.Helper()
	for _, n := range notices {
		if n.Msg != "output device not on a control" {
			continue
		}
		if n.Level != slog.LevelDebug {
			t.Errorf("%q logged at %v, want debug", n.Msg, n.Level)
		}
		attrs := map[any]any{}
		for i := 0; i+1 < len(n.Attrs); i += 2 {
			attrs[n.Attrs[i]] = n.Attrs[i+1]
		}
		name, _ := attrs[logattr.KeyDeviceName].(string)
		desc, _ := attrs[logattr.KeyDeviceDescription].(string)
		names, descriptions = append(names, name), append(descriptions, desc)
	}
	return names, descriptions
}

// Every output device Apptrol sees is logged at debug with its unique name
// and description, so the log shows what a match list can use (OUT-13,
// LOG-15, ADR 0027).
func TestOUT13_OutputDevicesOnNoControlAreLoggedAtDebug(t *testing.T) {
	w := newWorld(t, testSetup(), State{})
	w.do(AudioSnapshot{Outputs: []Device{headphones, speakers}})
	names, descs := idleOutputs(t, w.notices)
	if len(names) != 2 || names[0] != speakers.Name || names[1] != headphones.Name {
		t.Errorf("logged %v, want both outputs sorted by name", names)
	}
	if len(descs) == 2 && (descs[0] != speakers.Description || descs[1] != headphones.Description) {
		t.Errorf("descriptions = %v", descs)
	}

	w.notices = nil
	dock := Device{Name: "alsa_output.usb-Brand_Dock-00.analog-stereo", Description: "USB Dock"}
	w.do(OutputAdded{Device: dock})
	if names, _ := idleOutputs(t, w.notices); len(names) != 1 || names[0] != dock.Name {
		t.Errorf("a new output logged as %v", names)
	}

	w.notices = nil
	w.do(OutputRemoved{Name: dock.Name})
	if names, _ := idleOutputs(t, w.notices); len(names) != 0 {
		t.Errorf("a removed output logged as %v", names)
	}
}

// The mixer keeps the output devices the audio server reports, and replaces
// them all on a snapshot after a reconnect (OUT-12, SVC-04).
func TestOUT12_MixerKeepsOutputDevices(t *testing.T) {
	w := newWorld(t, testSetup(), State{})
	w.do(AudioSnapshot{Outputs: []Device{speakers}})
	w.do(OutputAdded{Device: headphones})
	if len(w.m.outputs) != 2 {
		t.Fatalf("outputs = %v", w.m.outputs)
	}
	renamed := Device{Name: headphones.Name, Description: "Headset (renamed)"}
	w.do(OutputAdded{Device: renamed})
	if w.m.outputs[headphones.Name] != renamed {
		t.Errorf("renamed output = %v", w.m.outputs[headphones.Name])
	}
	w.do(OutputRemoved{Name: speakers.Name})
	if _, still := w.m.outputs[speakers.Name]; still || len(w.m.outputs) != 1 {
		t.Errorf("after removal: %v", w.m.outputs)
	}
	w.do(AudioSnapshot{Outputs: []Device{speakers}})
	if len(w.m.outputs) != 1 || w.m.outputs[speakers.Name] != speakers {
		t.Errorf("after a snapshot: %v", w.m.outputs)
	}
}

// outputSetup is testSetup with two fixed outputs (placeholders):
//
//	slider7 = main   (output, match "speakers": the built-in speakers)
//	knob7   = phones (output, match "headset": the USB headset)
func outputSetup() Setup {
	s := testSetup()
	s.Targets["main"] = Target{ID: "main", Name: "Speakers", Kind: Output, Match: []string{"speakers"}}
	s.Targets["phones"] = Target{ID: "phones", Name: "Headphones", Kind: Output, Match: []string{"headset"}}
	s.Assignments[Control{Slider, 7}] = "main"
	s.Assignments[Control{Knob, 7}] = "phones"
	return s
}

// outputWorld: outputSetup with the usual streams and inputs, and both outputs present.
func outputWorld(t *testing.T, setup Setup) *world {
	t.Helper()
	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber}, Devices: []Device{goxlr, webcam},
		Outputs: []Device{speakers, headphones}})
	w.kept, w.released = nil, nil
	return w
}

// noticesNamed returns the notices with message msg.
func (w *world) noticesNamed(msg string) []Notice {
	var out []Notice
	for _, n := range w.notices {
		if n.Msg == msg {
			out = append(out, n)
		}
	}
	return out
}

// outputActions returns the SetOutputVolume actions of the most recent event.
func (w *world) outputActions() []SetOutputVolume {
	var out []SetOutputVolume
	for _, a := range w.last {
		if o, ok := a.(SetOutputVolume); ok {
			out = append(out, o)
		}
	}
	return out
}

// noStreamOrInputActions fails if the most recent event changed a stream or an input.
func (w *world) noStreamOrInputActions() {
	w.t.Helper()
	for _, a := range w.last {
		switch a.(type) {
		case SetStreamVolume, SetStreamMute, SetDeviceVolume, SetDeviceMute:
			w.t.Errorf("an output control caused %T: %+v", a, a)
		}
	}
}

func (w *world) wantOutputVolume(dev string, want float64) {
	w.t.Helper()
	got, ok := w.outVol[dev]
	if !ok || !near(got, want) {
		w.t.Errorf("output %s volume = %v (set: %v), want %v", dev, got, ok, want)
	}
}

// A slider on an output sets the output device's volume, up to max_volume,
// and no stream's volume (OUT-01, CTRL-02, CTRL-03).
func TestOUT01_SliderSetsOutputVolume(t *testing.T) {
	setup := outputSetup()
	main := setup.Targets["main"]
	main.MaxVolume = 0.8
	setup.Targets["main"] = main
	w := outputWorld(t, setup)
	w.move(Slider, 7, 64)
	w.wantOutputVolume(speakers.Name, 64.0/127*0.8)
	w.noStreamOrInputActions()
	if _, set := w.outVol[headphones.Name]; set {
		t.Error("the other output's volume was changed")
	}
	w.move(Slider, 7, 127)
	w.wantOutputVolume(speakers.Name, 0.8)
	n := w.noticesNamed("volume changed")
	if a := attrs(n[len(n)-1]); a[logattr.KeyAppType] != "output" || a[logattr.KeyControl] != "slider7" || a[logattr.KeyVolume] != 80 {
		t.Errorf("volume changed record = %v", a)
	}
}

func TestOUT01_KnobSetsOutputVolume(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.move(Knob, 7, 127)
	w.wantOutputVolume(headphones.Name, 1)
	w.move(Knob, 7, 0)
	w.wantOutputVolume(headphones.Name, 0)
	w.noStreamOrInputActions()
	if _, set := w.outVol[speakers.Name]; set {
		t.Error("the other output's volume was changed")
	}
}

// An output device that no control holds is never touched, even when an
// output target on no control matches it (OUT-01, CTRL-06).
func TestOUT01_OutputsOnNoControlAreNotTouched(t *testing.T) {
	setup := outputSetup()
	dock := Device{Name: "alsa_output.usb-Brand_Dock-00.analog-stereo", Description: "USB Dock"}
	setup.Targets["dock"] = Target{ID: "dock", Name: "Dock", Kind: Output, Match: []string{"dock"}}
	w := outputWorld(t, setup)
	w.do(OutputAdded{Device: dock})
	for col := 1; col <= NumColumns; col++ {
		w.move(Slider, col, 100).move(Knob, col, 100)
	}
	w.do(ConfigChanged{Setup: setup})
	if _, set := w.outVol[dock.Name]; set {
		t.Errorf("an output on no control was set to %v", w.outVol[dock.Name])
	}
	if w.m.OutputDevice("dock") != "" {
		t.Errorf("a target on no control holds %q", w.m.OutputDevice("dock"))
	}
}

// A control that is moved to another target, or a target moved to another
// control, gets its volume set again on a reload, as inputs do (OUT-01, CFG-06).
func TestOUT01_OutputMovedToAnotherControlIsSetAgain(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.move(Slider, 6, 127).move(Slider, 7, 64)
	s := outputSetup()
	delete(s.Assignments, Control{Slider, 7})
	s.Assignments[Control{Slider, 6}] = "main"
	w.do(ConfigChanged{Setup: s})
	w.wantOutputVolume(speakers.Name, 1)

	main := s.Targets["main"]
	main.MaxVolume = 0.5
	s.Targets["main"] = main
	w.do(ConfigChanged{Setup: s})
	w.wantOutputVolume(speakers.Name, 0.5)

	w.do(ConfigChanged{Setup: s}) // nothing changed: nothing is set
	if got := w.outputActions(); len(got) != 0 {
		t.Errorf("an unchanged reload set %v", got)
	}
}

// match is a case-insensitive part of the device's name or description
// (OUT-02, CFG-05).
func TestOUT02_MatchIsCaseInsensitiveOnNameOrDescription(t *testing.T) {
	for _, tt := range []struct{ match, want string }{
		{"BUILT-IN audio", speakers.Name},  // description
		{"PLATFORM-test", speakers.Name},   // name
		{"brand_HEADSET", headphones.Name}, // name
		{"usb headset", headphones.Name},   // description
		{"no such device", ""},             // nothing
		{"analog-stereo.monitor", ""},      // a monitor is never an output
		{"  speakers ", speakers.Name},     // trimmed, as every fragment
		{"Built-in Audio Analog Stereo", speakers.Name},
	} {
		s := outputSetup()
		main := s.Targets["main"]
		main.Match = []string{tt.match}
		s.Targets["main"] = main
		w := outputWorld(t, s)
		if got := w.m.OutputDevice("main"); got != tt.want {
			t.Errorf("match %q chose %q, want %q", tt.match, got, tt.want)
		}
	}
}

// Several matching devices: the first by name is used, and a warning names
// all of them (OUT-02, OUT-13).
func TestOUT02_SeveralMatchesUseFirstByNameAndWarn(t *testing.T) {
	s := outputSetup()
	main := s.Targets["main"]
	main.Match = []string{"alsa_output"}
	s.Targets["main"] = main
	w := outputWorld(t, s)
	if got := w.m.OutputDevice("main"); got != speakers.Name {
		t.Fatalf("chose %q, want the first by name %q", got, speakers.Name)
	}
	warn := w.noticesNamed("several output devices match; using the first (make the match more specific: apptrol list shows each device's unique name)")
	if len(warn) != 1 || warn[0].Level != slog.LevelWarn {
		t.Fatalf("warnings = %v", warn)
	}
	a := attrs(warn[0])
	if a[logattr.KeyDeviceName] != speakers.Name || a[logattr.KeyDeviceMatches] != speakers.Name+", "+headphones.Name ||
		a[logattr.KeyControl] != "slider7" || a[logattr.KeyAppType] != "output" {
		t.Errorf("warning attributes = %v", a)
	}
	w.notices = nil
	w.do(OutputAdded{Device: Device{Name: headphones.Name, Description: "Renamed"}})
	if len(w.noticesNamed(warn[0].Msg)) != 0 {
		t.Error("warned again without a new pick")
	}
}

// The chosen device is kept while it still matches, even when a device that
// comes first by name appears; when it goes, the next match takes over and
// gets the control's known position (OUT-02, OUT-05).
func TestOUT02_ChosenDeviceIsKeptWhileItMatches(t *testing.T) {
	s := outputSetup()
	main := s.Targets["main"]
	main.Match = []string{"alsa_output"}
	s.Targets["main"] = main
	delete(s.Assignments, Control{Knob, 7})
	w := newWorld(t, s, State{})
	w.do(AudioSnapshot{Outputs: []Device{headphones}})
	w.move(Slider, 7, 127)
	w.wantOutputVolume(headphones.Name, 1)
	w.do(OutputAdded{Device: speakers})
	if got := w.m.OutputDevice("main"); got != headphones.Name {
		t.Errorf("switched to %q while the chosen device still matches", got)
	}
	if _, set := w.outVol[speakers.Name]; set {
		t.Error("the new device was set although the chosen one is kept")
	}
	w.do(OutputRemoved{Name: headphones.Name})
	if got := w.m.OutputDevice("main"); got != speakers.Name {
		t.Errorf("after removal chose %q", got)
	}
	w.wantOutputVolume(speakers.Name, 1)
}

// A snapshot keeps a still-matching device by name and reapplies saved state
// using the new snapshot's ownership generation (OUT-02, OUT-05, SVC-04,
// CTRL-06, ADR 0027, ADR 0035).
func TestOUT02_SnapshotKeepsMatchingOutputAndReappliesState(t *testing.T) {
	first := Device{Name: "a-output", Description: "Test audio", Generation: 42}
	held := Device{Name: "z-output", Description: "Test audio", Generation: 43}
	renamed := held
	renamed.Description = "Other audio"
	for _, tt := range []struct {
		name        string
		outputs     []Device
		want        Device
		released    Device
		releaseMute bool
		matches     int
	}{
		{name: "still matches", outputs: []Device{held, first}, want: held, released: first},
		{name: "gone", outputs: []Device{first}, want: first, matches: 1},
		{name: "no longer matches", outputs: []Device{renamed, first}, want: first, released: renamed, releaseMute: true, matches: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := outputSetup()
			s.Targets["main"] = Target{ID: "main", Name: "Main", Kind: Output, Match: []string{"test audio"}}
			control := Control{Slider, 7}
			w := newWorld(t, s, State{Positions: map[Control]int{control: 64}, Muted: map[Control]bool{control: true}})
			old := held
			old.Generation = 41
			w.do(AudioSnapshot{Outputs: []Device{old}})
			if got := w.m.OutputDevice("main"); got != old.Name {
				t.Fatalf("initial device = %q, want %q", got, old.Name)
			}

			w.notices = nil
			w.do(AudioSnapshot{Outputs: tt.outputs})
			if got := w.m.OutputDevice("main"); got != tt.want.Name {
				t.Errorf("snapshot chose %q, want %q", got, tt.want.Name)
			}
			want := []Action{
				SetOutputVolume{Device: tt.want.Name, Volume: Volume(64)},
				SetOutputMute{Device: tt.want.Name, Muted: true},
			}
			if tt.releaseMute {
				want = append(want, SetOutputMute{Device: tt.released.Name, Muted: false})
			}
			if tt.released.Name != "" {
				want = append(want, ReleaseOutput{Device: tt.released.Name, Generation: tt.released.Generation})
			}
			want = append(want, KeepOutput{Device: tt.want.Name, Generation: tt.want.Generation})
			var got []Action
			for _, a := range w.last {
				switch a.(type) {
				case SetOutputVolume, SetOutputMute, KeepOutput, ReleaseOutput, ForgetOutputVolume:
					got = append(got, a)
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("snapshot output actions = %+v, want %+v", got, want)
			}
			if matches := w.noticesNamed("output matched"); len(matches) != tt.matches {
				t.Errorf("snapshot logged %d matches, want %d", len(matches), tt.matches)
			}
		})
	}
}

// Until the control is moved, an output's volume is left alone: at connect,
// when its device appears, and on a reload (OUT-05, PRIO-04).
func TestOUT05_UnknownPositionLeavesVolumeAlone(t *testing.T) {
	w := outputWorld(t, outputSetup())
	if len(w.outVol) != 0 {
		t.Fatalf("outputs set before any control moved: %v", w.outVol)
	}
	w.do(OutputRemoved{Name: speakers.Name}, OutputAdded{Device: speakers})
	w.do(ConfigChanged{Setup: outputSetup()})
	w.do(AudioSnapshot{Outputs: []Device{speakers, headphones}})
	if len(w.outVol) != 0 {
		t.Fatalf("outputs set before any control moved: %v", w.outVol)
	}
	// A saved position is known: it is set when the device is there (OUT-05).
	w = newWorld(t, outputSetup(), State{Positions: map[Control]int{{Slider, 7}: 127}})
	w.do(AudioSnapshot{Outputs: []Device{speakers, headphones}})
	w.wantOutputVolume(speakers.Name, 1)
	if _, set := w.outVol[headphones.Name]; set {
		t.Error("the knob's output was set without a known position")
	}
}

// A volume changed outside Apptrol (volume keys, the desktop's applet) is not
// reverted; the next move of the control sets its position (OUT-05, PRIO-01,
// PRIO-02).
func TestOUT05_OutsideVolumeIsNotReverted(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.move(Slider, 7, 127)
	w.outVol[speakers.Name] = 0.2 // the volume keys
	w.do(StreamAdded{Stream: Stream{ID: 30, AppName: "Spotify"}}, StreamRemoved{ID: 30})
	w.do(OutputAdded{Device: Device{Name: speakers.Name, Description: "Speakers (renamed)"}})
	w.do(OutputAdded{Device: Device{Name: "alsa_output.other_speakers", Description: "Other"}})
	w.do(ConfigChanged{Setup: outputSetup()})
	w.press(ButtonM, 1).press(ButtonS, 1).press(ButtonS, 1)
	w.do(ControllerConnected{}, SystemResumed{})
	w.wantOutputVolume(speakers.Name, 0.2)
	w.move(Slider, 7, 127)
	w.wantOutputVolume(speakers.Name, 1)
}

// Outputs have no solo: S does nothing and says so at debug (OUT-07, ADR 0036).
func TestOUT07_SOnAnOutputColumnDoesNothing(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.move(Slider, 7, 64)
	for _, b := range []ButtonKind{ButtonS} {
		w.notices = nil
		w.press(b, 7)
		n := notice(t, w.last)
		if n.Level != slog.LevelDebug || n.Msg != "button has no function on an output column" {
			t.Errorf("%v7: %v", b, n)
		}
		if a := attrs(n); a[logattr.KeyButton] != b.String()+"7" || a[logattr.KeyAppType] != "output" {
			t.Errorf("%v7 attributes = %v", b, a)
		}
		for _, a := range w.last {
			if _, ok := a.(Notice); !ok {
				t.Errorf("%v7 caused %T %+v", b, a, a)
			}
		}
	}
	if w.m.solo != 0 || len(w.m.muted) != 0 {
		t.Errorf("solo = %d, muted = %v", w.m.solo, w.m.muted)
	}
	w.wantLEDs(7, false, false, false)
}

// App solo silences other apps, never an output; ending it does not touch
// outputs either (OUT-07, SOLO-02, ADR 0036).
func TestOUT07_AppSoloDoesNotMuteOutputs(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.move(Slider, 7, 100).move(Knob, 7, 100)
	before := map[string]float64{speakers.Name: w.outVol[speakers.Name], headphones.Name: w.outVol[headphones.Name]}
	for _, step := range []func(){
		func() { w.press(ButtonS, 1) }, // solo on
		func() { w.press(ButtonS, 2) }, // moved
		func() { w.press(ButtonS, 2) }, // off
		func() { w.press(ButtonS, 1); w.shutdown() },
	} {
		step()
		if got := w.outputActions(); len(got) != 0 {
			t.Errorf("solo changed outputs: %v", got)
		}
		for _, a := range w.last {
			if d, ok := a.(SetOutputMute); ok {
				t.Errorf("solo muted an output: %v", d)
			}
		}
	}
	for dev, v := range before {
		w.wantOutputVolume(dev, v)
	}
	w.wantLEDs(7, false, false, false)
}

// Talk-over turns apps down, never outputs, and an output whose control has
// not been moved is not muted for it (OUT-11, INPUT-04).
func TestOUT11_TalkOverDoesNotChangeOutputs(t *testing.T) {
	s := outputSetup()
	s.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	w := outputWorld(t, s)
	w.move(Slider, 1, 127).move(Slider, 7, 127) // knob7 never moved
	w.press(ButtonS, 8)
	w.wantVolume(spotify.ID, 0.25) // apps go down…
	if got := w.outputActions(); len(got) != 0 {
		t.Errorf("talk-over changed outputs: %v", got)
	}
	w.release(ButtonS, 8)
	if got := w.outputActions(); len(got) != 0 {
		t.Errorf("the end of talk-over changed outputs: %v", got)
	}
	w.wantOutputVolume(speakers.Name, 1) // …outputs stay
	if _, set := w.outVol[headphones.Name]; set {
		t.Error("talk-over set an output whose control was never moved")
	}
	for _, n := range w.noticesNamed("talk-over mutes app: its control has not been moved yet") {
		if attrs(n)[logattr.KeyAppType] == "output" {
			t.Errorf("talk-over named an output: %v", n)
		}
	}
}

// Distinct match strings can resolve to the same physical device. Its first
// control owns both volume and mute (OUT-04, ADR 0035).
func TestOUT04_FirstMatchingControlOwnsDevice(t *testing.T) {
	s := outputSetup()
	s.Targets["also"] = Target{ID: "also", Name: "Speakers too", Kind: Output, Match: []string{"built-in"}}
	s.Assignments[Control{Slider, 6}] = "also"
	w := outputWorld(t, s)
	const conflict = "output match ignored: an earlier control owns the device"
	shared := w.noticesNamed(conflict)
	if len(shared) != 1 || shared[0].Level != slog.LevelWarn {
		t.Fatalf("records = %v", shared)
	}
	if a := attrs(shared[0]); a[logattr.KeyDeviceName] != speakers.Name || a[logattr.KeyDeviceControls] != "slider6, slider7" ||
		a[logattr.KeyControl] != "slider7" {
		t.Errorf("attributes = %v", a)
	}
	w.move(Slider, 6, 127)
	w.wantOutputVolume(speakers.Name, 1)
	w.move(Slider, 7, 0)
	w.wantOutputVolume(speakers.Name, 1)
	w.press(ButtonM, 7)
	if w.outMute[speakers.Name] || w.m.muted[Control{Slider, 7}] {
		t.Fatal("ignored control muted the output or changed saved mute")
	}
	w.press(ButtonM, 6)
	if !w.outMute[speakers.Name] {
		t.Fatal("owner did not mute the output")
	}

	w.do(OutputAdded{Device: Device{Name: "alsa_output.other", Description: "Other"}})
	if got := w.noticesNamed(conflict); len(got) != 1 {
		t.Errorf("logged again while it went on: %v", got)
	}
	w.do(AudioSnapshot{Outputs: []Device{speakers, headphones}})
	if got := w.noticesNamed(conflict); len(got) != 1 {
		t.Errorf("snapshot logged an unchanged conflict again: %v", got)
	}
	// It ends, and begins again: logged again.
	w.do(OutputRemoved{Name: speakers.Name}, OutputAdded{Device: speakers})
	if got := w.noticesNamed(conflict); len(got) != 2 {
		t.Errorf("a new beginning was not logged: %d records", len(got))
	}
}

// TC-OUT-004's fixture has three controls and two sinks: slider6 catches every
// test sink, and slider7 and knob7 both name the same one.
//
//	new sink first by name, while slider6 holds the other ─► kept, sink idle (OUT-02)
//	fresh start with slider6's saved position     ─► the new sink, at once (OUT-05)
//	the new sink goes                             ─► slider6 takes the other back (OUT-02)
//
// Each handover logs the conflicts again, for every later control (OUT-04,
// OUT-13).
func TestOUT04_ThreeControlsFollowTwoSinks(t *testing.T) {
	const conflict = "output match ignored: an earlier control owns the device"
	const several = "several output devices match; using the first (make the match more specific: apptrol list shows each device's unique name)"
	extra := Device{Name: "alsa_output.platform-test_extra.analog-stereo", Description: "Test Extra"}
	setup := func() Setup {
		s := testSetup()
		s.Targets["any"] = Target{ID: "any", Name: "Any test sink", Kind: Output, Match: []string{"alsa_output"}, MaxVolume: 0.8}
		s.Targets["main"] = Target{ID: "main", Name: "Test sink", Kind: Output, Match: []string{"speakers"}}
		s.Targets["second"] = Target{ID: "second", Name: "Test sink too", Kind: Output, Match: []string{"speakers"}}
		s.Assignments[Control{Slider, 6}] = "any"
		s.Assignments[Control{Slider, 7}] = "main"
		s.Assignments[Control{Knob, 7}] = "second"
		return s
	}

	w := newWorld(t, setup(), State{})
	w.do(AudioSnapshot{Outputs: []Device{speakers}})
	if got := w.m.OutputDevice("any"); got != speakers.Name {
		t.Fatalf("slider6 chose %q, want the only sink %q", got, speakers.Name)
	}
	conflicts := w.noticesNamed(conflict)
	if len(conflicts) != 2 || conflicts[0].Level != slog.LevelWarn {
		t.Fatalf("conflicts = %v, want one warning per later control", conflicts)
	}
	if a := attrs(conflicts[0]); a[logattr.KeyControl] != "slider7" || a[logattr.KeyDeviceName] != speakers.Name ||
		a[logattr.KeyDeviceControls] != "slider6, slider7" {
		t.Errorf("slider7's record = %v", a)
	}
	if a := attrs(conflicts[1]); a[logattr.KeyControl] != "knob7" || a[logattr.KeyDeviceName] != speakers.Name ||
		a[logattr.KeyDeviceControls] != "slider6, knob7" {
		t.Errorf("knob7's record = %v", a)
	}

	// The second sink comes first by name, but slider6 keeps the sink it has
	// while that still matches (OUT-02): the new one is left alone.
	w.notices = nil
	w.do(OutputAdded{Device: extra})
	if got := w.m.OutputDevice("any"); got != speakers.Name {
		t.Errorf("switched to %q while the chosen sink still matches", got)
	}
	if _, set := w.outVol[extra.Name]; set {
		t.Errorf("the new sink was set to %v although the chosen one is kept", w.outVol[extra.Name])
	}
	if got := w.noticesNamed(conflict); len(got) != 0 {
		t.Errorf("a kept sink changed a conflict: %v", got)
	}
	if got := w.noticesNamed(several); len(got) != 0 {
		t.Errorf("warned about several matches while keeping the chosen sink: %v", got)
	}
	if names, _ := idleOutputs(t, w.notices); len(names) != 1 || names[0] != extra.Name {
		t.Errorf("the new sink logged as %v, want it on no control", names)
	}

	// A fresh start takes the first sink by name and its saved position at
	// once, which hands the other sink back to slider7 (OUT-02, OUT-05).
	fresh := newWorld(t, setup(), State{Positions: map[Control]int{{Slider, 6}: 64}})
	fresh.do(AudioSnapshot{Outputs: []Device{extra, speakers}})
	if got := fresh.m.OutputDevice("any"); got != extra.Name {
		t.Fatalf("a fresh start chose %q, want the first by name %q", got, extra.Name)
	}
	warns := fresh.noticesNamed(several)
	if len(warns) != 1 {
		t.Fatalf("several-match records = %v, want one", warns)
	}
	if a := attrs(warns[0]); a[logattr.KeyDeviceName] != extra.Name || a[logattr.KeyDeviceMatches] != extra.Name+", "+speakers.Name ||
		a[logattr.KeyControl] != "slider6" || a[logattr.KeyAppType] != "output" {
		t.Errorf("warning attributes = %v", a)
	}
	fresh.wantOutputVolume(extra.Name, 64.0/127*0.8)
	if got := fresh.m.OutputDevice("main"); got != speakers.Name {
		t.Errorf("slider7 chose %q, want %q once slider6 left it", got, speakers.Name)
	}
	conflicts = fresh.noticesNamed(conflict)
	if len(conflicts) != 1 || attrs(conflicts[0])[logattr.KeyControl] != "knob7" ||
		attrs(conflicts[0])[logattr.KeyDeviceControls] != "slider7, knob7" {
		t.Fatalf("conflicts = %v, want only knob7 behind slider7", conflicts)
	}

	// The new sink goes: slider6 takes the other one back, with its position,
	// and both later controls are behind it again (OUT-02, OUT-04).
	fresh.notices = nil
	fresh.do(OutputRemoved{Name: extra.Name})
	if got := fresh.m.OutputDevice("any"); got != speakers.Name {
		t.Errorf("after the sink went slider6 chose %q, want %q", got, speakers.Name)
	}
	fresh.wantOutputVolume(speakers.Name, 64.0/127*0.8)
	matched := fresh.noticesNamed("output matched")
	if len(matched) != 1 || attrs(matched[0])[logattr.KeyControl] != "slider6" ||
		attrs(matched[0])[logattr.KeyDeviceName] != speakers.Name {
		t.Errorf("match records = %v, want slider6 on %q", matched, speakers.Name)
	}
	conflicts = fresh.noticesNamed(conflict)
	if len(conflicts) != 2 {
		t.Fatalf("conflicts = %v, want one per later control again", conflicts)
	}
	if a := attrs(conflicts[0]); a[logattr.KeyControl] != "slider7" || a[logattr.KeyDeviceName] != speakers.Name ||
		a[logattr.KeyDeviceControls] != "slider6, slider7" {
		t.Errorf("slider7's record = %v", a)
	}
	if a := attrs(conflicts[1]); a[logattr.KeyControl] != "knob7" || a[logattr.KeyDeviceControls] != "slider6, knob7" {
		t.Errorf("knob7's record = %v", a)
	}
}

// A device no control holds any more after a reload is released, so the
// adapter stops defending the volume Apptrol set on it; one that another
// control still holds is kept, and one that is gone is not released (OUT-01,
// CTRL-06, ADR 0027).
//
//	slider6 + slider7 on Speakers ─ reload: slider7 off ─► kept (slider6 holds it)
//	slider6 off too               ─ reload             ─► ReleaseOutput Speakers
func TestOUT01_OutputNoControlHoldsIsReleased(t *testing.T) {
	s := outputSetup()
	s.Targets["also"] = Target{ID: "also", Name: "Speakers too", Kind: Output, Match: []string{"built-in"}}
	s.Assignments[Control{Slider, 6}] = "also"
	w := outputWorld(t, s)
	if len(w.released) != 0 {
		t.Fatalf("released at start: %v", w.released)
	}

	delete(s.Assignments, Control{Slider, 7})
	w.do(ConfigChanged{Setup: s})
	if len(w.released) != 0 {
		t.Errorf("released while slider6 still holds it: %v", w.released)
	}

	delete(s.Assignments, Control{Slider, 6})
	w.do(ConfigChanged{Setup: s})
	if len(w.released) != 1 || w.released[0] != speakers.Name {
		t.Errorf("released = %v, want the speakers once", w.released)
	}
	w.do(ConfigChanged{Setup: s}) // nothing held it: nothing more to release
	if len(w.released) != 1 {
		t.Errorf("released again: %v", w.released)
	}

	// A changed match releases the old device, as does a device gone only
	// when it is still there: a gone one has nothing left to release.
	w.released = nil
	phones := s.Targets["phones"]
	phones.Match = []string{"no such device"}
	s.Targets["phones"] = phones
	w.do(ConfigChanged{Setup: s})
	if len(w.released) != 1 || w.released[0] != headphones.Name {
		t.Errorf("released after a new match = %v, want the headset", w.released)
	}
	w2 := outputWorld(t, outputSetup())
	w2.do(OutputRemoved{Name: speakers.Name})
	if len(w2.released) != 0 {
		t.Errorf("a gone device was released: %v", w2.released)
	}
}

// A device whose description changes while a control still holds it is kept:
// the adapter then defends the volume Apptrol set against one the server
// restored with the change. A description change that ends the match
// releases it instead. A newly chosen device gets an ownership answer even
// when it also gets a volume (OUT-05, OUT-01, CTRL-06, ADR 0027).
//
//	"Built-in Audio" → "Built-in Audio Pro"  still matches "built-in" ─► KeepOutput
//	"Built-in Audio Pro" → "Lautsprecher"    no longer matches        ─► ReleaseOutput
func TestOUT05_OutputThatStillMatchesAfterARenameIsKept(t *testing.T) {
	s := outputSetup()
	s.Targets["main"] = Target{ID: "main", Name: "Speakers", Kind: Output, Match: []string{"built-in"}}
	w := outputWorld(t, s)
	w.move(Slider, 7, 64)
	w.wantOutputVolume(speakers.Name, Volume(64))

	renamed := speakers
	renamed.Description = "Built-in Audio Pro"
	w.do(OutputAdded{Device: renamed})
	if len(w.kept) != 1 || w.kept[0] != speakers.Name {
		t.Errorf("kept = %v, want the speakers once", w.kept)
	}
	if got := w.outputActions(); len(got) != 0 || len(w.released) != 0 {
		t.Errorf("a kept device got %v, released %v", got, w.released)
	}

	w.kept = nil
	renamed.Description = "Lautsprecher"
	w.do(OutputAdded{Device: renamed})
	if len(w.kept) != 0 {
		t.Errorf("a released device was kept: %v", w.kept)
	}
	if len(w.released) != 1 || w.released[0] != speakers.Name {
		t.Errorf("released = %v, want the speakers", w.released)
	}

	// The headset gets both its volume and an ownership answer (OUT-05,
	// CTRL-06, ADR 0027).
	w.move(Knob, 7, 100)
	w.do(OutputRemoved{Name: headphones.Name})
	w.do(OutputAdded{Device: headphones})
	w.wantOutputVolume(headphones.Name, Volume(100))
	if len(w.kept) != 1 || w.kept[0] != headphones.Name {
		t.Errorf("a device that got its volume needs an ownership answer: %v", w.kept)
	}
}

// The core echoes the reported generation for snapshots, changed identities,
// unassigned devices and reload releases, without interpreting the token
// (CTRL-06, OUT-05, ADR 0015, ADR 0027).
func TestCTRL06_OutputOwnershipEchoesReportedGeneration(t *testing.T) {
	s := outputSetup()
	w := newWorld(t, s, State{})
	d := speakers
	d.Generation = 41
	w.do(AudioSnapshot{Outputs: []Device{d}})
	want := func(keep bool) {
		t.Helper()
		count := 0
		for _, a := range w.last {
			switch a := a.(type) {
			case KeepOutput:
				if a.Device == d.Name {
					count++
					if !keep || a.Generation != d.Generation {
						t.Errorf("keep = %+v, want generation %d, keep=%v", a, d.Generation, keep)
					}
				}
			case ReleaseOutput:
				if a.Device == d.Name {
					count++
					if keep || a.Generation != d.Generation {
						t.Errorf("release = %+v, want generation %d, keep=%v", a, d.Generation, keep)
					}
				}
			}
		}
		if count != 1 {
			t.Errorf("got %d ownership answers, want one", count)
		}
	}
	want(true)
	d.Generation = 42
	w.do(OutputAdded{Device: d})
	want(true)
	delete(s.Assignments, Control{Slider, 7})
	w.do(ConfigChanged{Setup: s})
	want(false)
	d.Generation = 43
	w.do(OutputAdded{Device: d})
	want(false)
}

// A device no control holds any more is logged at info, once per release,
// so the log explains why a volume set elsewhere now stays (OUT-13, CTRL-06,
// ADR 0027 note of 2026-10-20).
func TestOUT13_OutputReleasedIsLogged(t *testing.T) {
	const msg = "output released; no control holds the device"
	s := outputSetup()
	w := outputWorld(t, s)
	if got := w.noticesNamed(msg); len(got) != 0 {
		t.Fatalf("logged at start: %v", got)
	}

	delete(s.Assignments, Control{Slider, 7})
	w.do(ConfigChanged{Setup: s})
	got := w.noticesNamed(msg)
	if len(got) != 1 || got[0].Level != slog.LevelInfo {
		t.Fatalf("records = %v, want one at info", got)
	}
	if a := attrs(got[0]); a[logattr.KeyDeviceName] != speakers.Name || len(a) != 1 {
		t.Errorf("attributes = %v, want only the device name", a)
	}

	w.do(ConfigChanged{Setup: s}) // nothing more to release
	if got := w.noticesNamed(msg); len(got) != 1 {
		t.Errorf("logged again without a release: %d records", len(got))
	}
}

// Each output decision is logged with its reason (OUT-13, LOG-15).
func TestOUT13_OutputMatchedIsLogged(t *testing.T) {
	w := outputWorld(t, outputSetup())
	matched := w.noticesNamed("output matched")
	if len(matched) != 2 {
		t.Fatalf("records = %v", matched)
	}
	a := attrs(matched[0])
	want := map[string]any{logattr.KeyLayout: "default", logattr.KeyControl: "slider7", logattr.KeyAppID: "main",
		logattr.KeyApp: "Speakers", logattr.KeyAppType: "output", logattr.KeyDeviceName: speakers.Name,
		logattr.KeyDeviceDescription: speakers.Description, logattr.KeyDeviceSelectedBy: "match"}
	for k, v := range want {
		if a[k] != v {
			t.Errorf("%s = %v, want %v", k, a[k], v)
		}
	}
	if matched[0].Level != slog.LevelInfo || attrs(matched[1])[logattr.KeyControl] != "knob7" {
		t.Errorf("records = %v", matched)
	}
	// Devices that a target holds are not logged as on no control.
	if names, _ := idleOutputs(t, w.notices); len(names) != 0 {
		t.Errorf("held outputs logged as idle: %v", names)
	}
}

func TestOUT13_NoOutputDeviceMatchesAtConnectAndReload(t *testing.T) {
	w := newWorld(t, outputSetup(), State{})
	w.do(AudioSnapshot{Outputs: []Device{speakers}})
	warn := w.noticesNamed("no output device matches")
	if len(warn) != 1 || warn[0].Level != slog.LevelWarn {
		t.Fatalf("at connect: %v", warn)
	}
	if a := attrs(warn[0]); a[logattr.KeyMatch] != "headset" || a[logattr.KeyControl] != "knob7" {
		t.Errorf("attributes = %v", a)
	}
	w.notices = nil
	w.do(OutputAdded{Device: Device{Name: "alsa_output.other", Description: "Other"}})
	if got := w.noticesNamed("no output device matches"); len(got) != 0 {
		t.Errorf("warned on an unrelated device: %v", got)
	}
	w.do(ConfigChanged{Setup: outputSetup()})
	if got := w.noticesNamed("no output device matches"); len(got) != 1 {
		t.Errorf("after a reload: %v", got)
	}
}

func TestOUT13_OutputDeviceGoneIsLogged(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.notices = nil
	w.do(OutputRemoved{Name: headphones.Name})
	gone := w.noticesNamed("output device gone; the control does nothing until a device matches")
	if len(gone) != 1 || gone[0].Level != slog.LevelInfo {
		t.Fatalf("records = %v", gone)
	}
	if a := attrs(gone[0]); a[logattr.KeyDeviceName] != headphones.Name || a[logattr.KeyControl] != "knob7" {
		t.Errorf("attributes = %v", a)
	}
	if w.m.OutputDevice("phones") != "" {
		t.Error("the target still holds a removed device")
	}
	w.move(Knob, 7, 100)
	if got := w.outputActions(); len(got) != 0 {
		t.Errorf("a control without a device set %v", got)
	}
	w.notices = nil
	w.do(OutputAdded{Device: headphones})
	if len(w.noticesNamed("output matched")) != 1 {
		t.Error("the device that came back was not matched")
	}
	w.wantOutputVolume(headphones.Name, Volume(100))
}
