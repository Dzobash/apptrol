package mixer

import (
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
)

// Tests for the pure microphone-open question and the rejected-open handling
// (LED-14, ADR 0054 section 4). The microphone of the example layout is on
// slider 8 (m8, s8 from input_test.go); these are its column-7 counterparts.
var m7 = LED{Button: ButtonM, Column: 7}

// doRejected feeds ev to HandleRejectedMicOpens with rejected, like the
// service does when the direct M-on write for those LEDs failed, and applies
// the returned actions to the world.
func (w *world) doRejected(ev Event, rejected []LED) {
	w.t.Helper()
	w.last = nil
	w.init()
	w.forgetGone(ev)
	shown := len(w.feedback)
	acts := w.m.HandleRejectedMicOpens(ev, rejected)
	w.apply(acts)
	w.queue(w.feedback[shown:])
}

// noOpenWrites fails when acts contains a write that would open a microphone:
// a device unmute, or the M-on LED write for led that the gate protects.
func noOpenWrites(t *testing.T, acts []Action, led LED) {
	t.Helper()
	for _, a := range acts {
		switch a := a.(type) {
		case SetDeviceMute:
			if !a.Muted {
				t.Errorf("unexpected device unmute: %v", a)
			}
		case SetLED:
			if a.LED == led && a.Pattern == leds.On {
				t.Errorf("unexpected M-on write: %v", a)
			}
		}
	}
}

// noStateChanged fails when acts asks the service to save the state.
func noStateChanged(t *testing.T, acts []Action) {
	t.Helper()
	for _, a := range acts {
		if _, ok := a.(StateChanged); ok {
			t.Errorf("unexpected StateChanged in %v", acts)
		}
	}
}

// noFeedback fails when acts tells the on-screen display anything.
func noFeedback(t *testing.T, acts []Action) {
	t.Helper()
	for _, a := range acts {
		if _, ok := a.(Feedback); ok {
			t.Errorf("unexpected feedback in %v", acts)
		}
	}
}

// mixerState is every piece of mixer state that MicOpens must leave untouched
// (LED-14, ADR 0054 section 4: the question is pure; the service owns the gate).
type mixerState struct {
	setup       Setup
	snapshot    State
	positions   map[Control]int
	muted       map[Control]bool
	held        map[LED]bool
	solo        int
	deviceFor   map[string]string
	blocked     map[string]string
	muteSent    map[string]bool
	muteFailed  map[string]bool
	ledPatterns map[LED]leds.Pattern
	front       SeatChanged
	released    bool
	waiting     *State
}

// cloneSetup deep-copies the maps of s so a capture cannot alias the mixer.
func cloneSetup(s Setup) Setup {
	return Setup{
		Layout:               s.Layout,
		Targets:              maps.Clone(s.Targets),
		Assignments:          maps.Clone(s.Assignments),
		Buttons:              maps.Clone(s.Buttons),
		MediaPlayer:          s.MediaPlayer,
		Launchers:            maps.Clone(s.Launchers),
		ReleaseAtLoginScreen: s.ReleaseAtLoginScreen,
	}
}

func captureState(m *Mixer) mixerState {
	s := mixerState{
		setup:       cloneSetup(m.setup),
		snapshot:    m.Snapshot(),
		positions:   maps.Clone(m.positions),
		muted:       maps.Clone(m.muted),
		held:        maps.Clone(m.held),
		solo:        m.solo,
		deviceFor:   maps.Clone(m.deviceFor),
		blocked:     maps.Clone(m.blockedInputs),
		muteSent:    maps.Clone(m.deviceMuteSent),
		muteFailed:  maps.Clone(m.deviceMuteFailed),
		ledPatterns: maps.Clone(m.ledPatterns),
		front:       m.front,
		released:    m.released,
	}
	if m.waiting != nil {
		w := State{
			Positions: maps.Clone(m.waiting.Positions),
			Muted:     maps.Clone(m.waiting.Muted),
			Solo:      m.waiting.Solo,
		}
		s.waiting = &w
	}
	return s
}

// TestLED14_MicOpensIsPure proves the side-effect-free guarantee of the open
// question and of the reload's closing mutes (LED-14, ADR 0054 section 4):
// asking which M LEDs an event would open, and which capture-device mutes a
// reload would issue, must not mutate the mixer, not even for events that do
// open a microphone, and not while a cough is held, a mute is saved, an input
// is blocked, or no valid configuration is loaded yet (m.waiting != nil).
func TestLED14_MicOpensIsPure(t *testing.T) {
	// reloadOpens would make a held-to-talk-muted microphone live (M back to
	// mode mute), so the reload simulation runs its full path in these worlds.
	reloadOpens := testSetup()
	reloadSwitchDevice := testSetup()
	switchMic := reloadSwitchDevice.Targets["mic"]
	switchMic.Match = []string{"webcam"}
	reloadSwitchDevice.Targets["mic"] = switchMic

	battery := []Event{
		ButtonPressed{ButtonM, 8},
		ButtonPressed{ButtonS, 8},
		ButtonPressed{ButtonR, 8},
		ButtonPressed{ButtonM, 1},
		ButtonPressed{ButtonM, 0},
		ButtonReleased{ButtonS, 8},
		ButtonReleased{ButtonM, 8},
		ButtonReleased{ButtonR, 8},
		ConfigChanged{reloadOpens},
		ConfigChanged{reloadSwitchDevice},
		ConfigChanged{testSetup()},
		ControllerDisconnected{},
		DeviceRemoved{Name: goxlr.Name},
		DefaultInputChanged{Name: webcam.Name},
		DeviceAdded{Device: webcam},
		SeatChanged{Front: FrontOtherUser},
		AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}},
		AudioLost{},
		ControlMoved{Control: Control{Slider, 1}, Value: 64},
		DeviceMuteChanged{Name: goxlr.Name, Muted: false},
		StreamAdded{Stream: spotify},
		TransportPressed{Button: Play},
		ScreenChanged{State: ScreenLocked},
	}

	worlds := []struct {
		name  string
		build func(t *testing.T) *Mixer
	}{
		{"mic live with failed mute", func(t *testing.T) *Mixer {
			w := started(t)
			w.m.deviceMuteFailed[goxlr.Name] = true
			return w.m
		}},
		{"cough held and M muted", func(t *testing.T) *Mixer {
			w := started(t)
			w.press(ButtonS, 8)
			w.press(ButtonM, 8)
			w.m.deviceMuteFailed[goxlr.Name] = true
			return w.m
		}},
		{"hold-to-talk with M held", func(t *testing.T) *Mixer {
			w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
			w.press(ButtonM, 8)
			return w.m
		}},
		{"blocked input, muted", func(t *testing.T) *Mixer {
			setup := testSetup()
			setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"goxlr"}}
			setup.Assignments[Control{Slider, 7}] = "mic7"
			w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 8}: true}})
			w.do(ControllerConnected{})
			w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
			return w.m
		}},
		{"waiting for the first config", func(_ *testing.T) *Mixer {
			return NewWithoutConfig(State{
				Positions: map[Control]int{{Slider, 1}: 100},
				Muted:     map[Control]bool{{Slider, 8}: true},
			})
		}},
	}
	for _, wc := range worlds {
		t.Run(wc.name, func(t *testing.T) {
			m := wc.build(t)
			before := captureState(m)
			for _, ev := range battery {
				opens := m.MicOpens(ev)
				other, mutes := m.MicOpensAndReloadMutes(ev)
				if !slices.Equal(opens, other) {
					t.Errorf("MicOpensAndReloadMutes(%T) opens = %v, but MicOpens reports %v", ev, other, opens)
				}
				for _, mute := range mutes {
					if !mute.Muted {
						t.Errorf("MicOpensAndReloadMutes(%T) reported an unmute: %v", ev, mute)
					}
				}
				if after := captureState(m); !reflect.DeepEqual(before, after) {
					t.Errorf("MicOpens/MicOpensAndReloadMutes(%T) mutated the mixer:\nbefore: %+v\nafter:  %+v", ev, before, after)
				}
			}
		})
	}
}

// TestLED14_MicOpensButtonPressedMuteMode covers M presses in mode mute
// (LED-14, ADR 0054 section 4): only a microphone muted by M alone opens; a
// live microphone (the press would mute), and a microphone a cough still
// holds muted, do not open.
func TestLED14_MicOpensButtonPressedMuteMode(t *testing.T) {
	t.Run("muted by M opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("already live does not open (the press mutes)", func(t *testing.T) {
		w := started(t)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("muted while coughing does not open yet", func(t *testing.T) {
		// M pressed during the cough clears m.muted, but effectiveMute stays
		// true through held[S]: nothing opens (ADR 0054 section 4).
		w := started(t)
		w.press(ButtonS, 8)
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing while coughing", got)
		}
	})
	t.Run("coughing with M not muted does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing while coughing", got)
		}
	})
}

// TestLED14_MicOpensButtonPressedHoldToTalk covers M presses in mode
// hold_to_talk (LED-14, ADR 0054 section 4): a press that starts a hold opens
// the microphone; a repeated press without a release in between does not.
func TestLED14_MicOpensButtonPressedHoldToTalk(t *testing.T) {
	t.Run("not held opens", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("already held does not open again", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for a repeated press", got)
		}
	})
}

// TestLED14_MicOpensButtonPressedIgnoresNonMicColumns covers the columns and
// buttons that never open a microphone (LED-14, ADR 0054 section 4): app,
// output, unassigned and out-of-range columns, a microphone that lives on a
// knob only (its column has no input slider and no M LED question), and an
// input column whose device an earlier control owns (INPUT-09, ADR 0038).
func TestLED14_MicOpensButtonPressedIgnoresNonMicColumns(t *testing.T) {
	w := started(t)
	w.press(ButtonS, 1) // solo an app column, so it is not an idle state
	for _, ev := range []Event{
		ButtonPressed{ButtonM, 1}, // app column
		ButtonPressed{ButtonM, 5}, // unassigned column
		ButtonPressed{ButtonM, 0}, // out of range
		ButtonPressed{ButtonM, 9}, // out of range
	} {
		if got := w.m.MicOpens(ev); len(got) != 0 {
			t.Errorf("MicOpens(%v) = %v, want nothing", ev, got)
		}
	}

	t.Run("output column", func(t *testing.T) {
		setup := testSetup()
		setup.Targets["spk"] = Target{ID: "spk", Name: "Speakers", Kind: Output, Match: []string{"speakers"}}
		setup.Assignments[Control{Slider, 4}] = "spk"
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 4}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 4}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing on an output column", got)
		}
	})

	t.Run("microphone on a knob only", func(t *testing.T) {
		setup := testSetup()
		setup.Assignments[Control{Knob, 1}] = "mic"
		delete(setup.Assignments, Control{Slider, 8})
		delete(setup.Assignments, Control{Slider, 1})
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Knob, 1}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 1}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for a knob microphone", got)
		}
	})

	t.Run("blocked input column", func(t *testing.T) {
		// Slider 7's microphone matches the same device and, as the earlier
		// control, owns it; slider 8's microphone is blocked (INPUT-09).
		setup := testSetup()
		setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"goxlr"}}
		setup.Assignments[Control{Slider, 7}] = "mic7"
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 8}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if w.m.blockedInputs["mic"] == "" {
			t.Fatal("test setup: the slider 8 microphone is not blocked")
		}
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing on a blocked column", got)
		}
		// The owning column still answers the question normally.
		w.press(ButtonM, 7)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 7}); !slices.Equal(got, []LED{m7}) {
			t.Errorf("MicOpens on the owning column = %v, want [M7]", got)
		}
	})
}

// TestLED14_MicOpensButtonPressedOtherButtons covers S and R presses
// (LED-14, ADR 0054 section 4): only M in mode mute or hold_to_talk opens a
// microphone; S (cough, talk_over, off, or app solo) and R never do.
func TestLED14_MicOpensButtonPressedOtherButtons(t *testing.T) {
	for _, buttons := range []map[LED]Button{
		nil,                          // defaults: S = cough
		{s8: {Mode: ModeTalkOver}},   // S = talk_over
		{s8: {Mode: ModeOff}},        // S = off
		{m8: {Mode: ModeHoldToTalk}}, // S resolves to off next to hold-to-talk
	} {
		w := startedWith(t, buttons, State{})
		for _, ev := range []Event{
			ButtonPressed{ButtonS, 8},
			ButtonPressed{ButtonR, 8},
			ButtonPressed{ButtonS, 1}, // app solo
			ButtonPressed{ButtonR, 1},
		} {
			if got := w.m.MicOpens(ev); len(got) != 0 {
				t.Errorf("buttons %v: MicOpens(%v) = %v, want nothing", buttons, ev, got)
			}
		}
	}
}

// TestLED14_MicOpensButtonPressedNoDevice covers an input column whose
// capture device is currently not attached (LED-14, ADR 0054 section 4; matches
// LED-04): the open question is about the column's intent, so a muted
// microphone without a device still reports its M LED.
func TestLED14_MicOpensButtonPressedNoDevice(t *testing.T) {
	w := started(t)
	w.press(ButtonM, 8)
	w.do(DeviceRemoved{Name: goxlr.Name})
	if dev := w.m.InputDevice("mic"); dev != "" {
		t.Fatalf("test setup: the microphone still has device %q", dev)
	}
	if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
		t.Errorf("MicOpens = %v, want [M8] without a capture device", got)
	}
}

// TestLED14_MicOpensButtonReleasedCough covers S releases in mode cough
// (LED-14, ADR 0054 section 4, cough model A1): releasing S while the cough is
// still held and M is not muted opens the microphone — and the answer names
// the M LED, not S, because it is M-on that the gate must write.
func TestLED14_MicOpensButtonReleasedCough(t *testing.T) {
	t.Run("held cough with M not muted opens M", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		got := w.m.MicOpens(ButtonReleased{ButtonS, 8})
		if !slices.Equal(got, []LED{m8}) {
			t.Fatalf("MicOpens = %v, want [M8]", got)
		}
		if got[0].Button != ButtonM {
			t.Errorf("the open LED is %v, want the M LED", got[0])
		}
	})
	t.Run("S held, M pressed twice, S released opens", func(t *testing.T) {
		// M toggles m.muted true and back to false while the cough keeps the
		// microphone muted throughout; the S release still opens it.
		w := started(t)
		w.press(ButtonS, 8)
		w.press(ButtonM, 8)
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("held cough with M muted does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		w.press(ButtonS, 8)
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing while M is muted", got)
		}
	})
}

// TestLED14_MicOpensButtonReleasedCoughNotHeld covers S releases after the
// cough already ended (LED-14, ADR 0054 section 4): a cough ended by
// disconnect, release, device switch or stop is ungated and reopens as
// today (INPUT-07), so the late release is not an open and changes nothing.
func TestLED14_MicOpensButtonReleasedCoughNotHeld(t *testing.T) {
	t.Run("never pressed", func(t *testing.T) {
		w := started(t)
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("ended by ControllerDisconnected", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		w.do(ControllerDisconnected{})
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("ended by DeviceRemoved", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		w.do(DeviceRemoved{Name: goxlr.Name})
		if w.m.held[s8] {
			t.Fatal("test setup: the cough is still held after the device switch")
		}
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("ended by DefaultInputChanged", func(t *testing.T) {
		setup := testSetup()
		mic := setup.Targets["mic"]
		mic.FollowsDefault = true
		mic.Match = nil
		setup.Targets["mic"] = mic
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}, DefaultInput: goxlr.Name})
		w.press(ButtonS, 8)
		if !w.m.held[s8] {
			t.Fatal("test setup: the cough is not held")
		}
		w.do(DefaultInputChanged{Name: webcam.Name})
		if w.m.held[s8] {
			t.Fatal("test setup: the cough is still held after the default input changed")
		}
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("ended by SeatChanged to another user", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		w.do(SeatChanged{Front: FrontOtherUser})
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("ended by Shutdown", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		w.shutdown()
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
}

// TestLED14_MicOpensButtonReleasedNonCough covers S releases that are not
// cough endings and other buttons' releases (LED-14, ADR 0054 section 4):
// talk_over and off modes, S resolving to off next to hold_to_talk, non-input
// and blocked columns, and M or R releases never open a microphone.
func TestLED14_MicOpensButtonReleasedNonCough(t *testing.T) {
	t.Run("talk_over mode", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{s8: {Mode: ModeTalkOver}}, State{})
		w.press(ButtonS, 8)
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing in talk_over mode", got)
		}
	})
	t.Run("off mode", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{s8: {Mode: ModeOff}}, State{})
		w.press(ButtonS, 8)
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing in off mode", got)
		}
	})
	t.Run("cough resolves to off next to hold_to_talk", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
		if w.m.mode(s8) != ModeOff {
			t.Fatalf("test setup: S8 mode = %v, want off", w.m.mode(s8))
		}
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("explicit cough and hold_to_talk combination", func(t *testing.T) {
		// Direct Setup callers can bypass config validation and combine cough
		// with hold_to_talk; neither pressing M during an active cough nor
		// releasing S while M is up opens the microphone (LED-14, ADR 0054).
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}, s8: {Mode: ModeCough}}, State{})
		w.press(ButtonS, 8)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens(M press during cough) = %v, want nothing", got)
		}
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens(S release with M up) = %v, want nothing", got)
		}
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens(S release with M held) = %v, want [M8]", got)
		}
	})
	t.Run("app, unassigned and out-of-range columns", func(t *testing.T) {
		w := started(t)
		for _, ev := range []Event{
			ButtonReleased{ButtonS, 1},
			ButtonReleased{ButtonS, 5},
			ButtonReleased{ButtonS, 0},
			ButtonReleased{ButtonS, 9},
		} {
			if got := w.m.MicOpens(ev); len(got) != 0 {
				t.Errorf("MicOpens(%v) = %v, want nothing", ev, got)
			}
		}
	})
	t.Run("output column", func(t *testing.T) {
		setup := testSetup()
		setup.Targets["spk"] = Target{ID: "spk", Name: "Speakers", Kind: Output, Match: []string{"speakers"}}
		setup.Assignments[Control{Slider, 4}] = "spk"
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 4}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing on an output column", got)
		}
	})
	t.Run("blocked input column", func(t *testing.T) {
		setup := testSetup()
		setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"goxlr"}}
		setup.Assignments[Control{Slider, 7}] = "mic7"
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if w.m.blockedInputs["mic"] == "" {
			t.Fatal("test setup: the slider 8 microphone is not blocked")
		}
		// Even a held state on the blocked column must not open: the block
		// check comes first (INPUT-09, ADR 0038).
		w.m.held[s8] = true
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing on a blocked column", got)
		}
	})
	t.Run("M release in mute mode", func(t *testing.T) {
		w := started(t)
		if got := w.m.MicOpens(ButtonReleased{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("M release in hold_to_talk mode", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ButtonReleased{ButtonM, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("R release", func(t *testing.T) {
		w := started(t)
		if got := w.m.MicOpens(ButtonReleased{ButtonR, 8}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
}

// TestLED14_MicOpensOtherEvents covers every non-button, non-reload event
// (LED-14, ADR 0054 section 4): none of them is a deliberate open, so the
// answer is always nothing — even while a cough is held and M is muted.
func TestLED14_MicOpensOtherEvents(t *testing.T) {
	w := started(t)
	w.press(ButtonS, 8)
	w.press(ButtonM, 8)
	for _, ev := range []Event{
		ControllerDisconnected{},
		DeviceRemoved{Name: goxlr.Name},
		DefaultInputChanged{Name: webcam.Name},
		DeviceAdded{Device: webcam},
		SeatChanged{Front: FrontOtherUser},
		AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}},
		AudioLost{},
		ControlMoved{Control: Control{Slider, 8}, Value: 64},
		DeviceMuteChanged{Name: goxlr.Name, Muted: false},
		StreamAdded{Stream: spotify},
		StreamRemoved{ID: spotify.ID},
		TransportPressed{Button: Play},
		ScreenChanged{State: ScreenLocked},
	} {
		if got := w.m.MicOpens(ev); len(got) != 0 {
			t.Errorf("MicOpens(%T) = %v, want nothing", ev, got)
		}
	}
}

// TestLED14_MicOpensConfigChangedModeSwitch covers reloads that change a
// button's mode (LED-14, ADR 0054 section 4 rule 4): a reload that would make
// a muted microphone live on its slider column opens it; one that leaves the
// microphone muted (or already live) does not.
func TestLED14_MicOpensConfigChangedModeSwitch(t *testing.T) {
	t.Run("hold_to_talk not held to mute opens", func(t *testing.T) {
		// dropHoldToTalkMutes cleared the saved mute on entry, so the reload
		// to mode mute would make the microphone live (ADR 0054 rule 4).
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("hold_to_talk held to mute does not open (already live)", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for an already live microphone", got)
		}
	})
	t.Run("cough held to off opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeOff}}
		if got := w.m.MicOpens(ConfigChanged{setup}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("cough held to talk_over opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
		if got := w.m.MicOpens(ConfigChanged{setup}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("cough held with M muted to off does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeOff}}
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing while M stays muted", got)
		}
	})
	t.Run("cough held to hold_to_talk does not open (still muted)", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing: hold_to_talk keeps the microphone muted", got)
		}
	})
	t.Run("mute to mute unchanged does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for an unchanged reload", got)
		}
	})
	t.Run("mute to hold_to_talk does not open (still muted)", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing: hold_to_talk drops the mute but stays muted", got)
		}
	})
}

// TestLED14_MicOpensConfigChangedMoved covers reloads that move a microphone
// between controls (LED-14, ADR 0054 section 4): a muted microphone moved
// onto a slider column opens there; one moved to a knob or removed from the
// layout has no M LED and follows INPUT-09 as today; an unmuted microphone
// never opens by moving.
func TestLED14_MicOpensConfigChangedMoved(t *testing.T) {
	t.Run("muted microphone from slider 8 to slider 7 opens M7", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		setup := testSetup()
		setup.Assignments[Control{Slider, 7}] = "mic"
		delete(setup.Assignments, Control{Slider, 8})
		if got := w.m.MicOpens(ConfigChanged{setup}); !slices.Equal(got, []LED{m7}) {
			t.Errorf("MicOpens = %v, want [M7]", got)
		}
	})
	t.Run("muted microphone from slider 8 to knob1 does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		setup := testSetup()
		setup.Assignments[Control{Knob, 1}] = "mic"
		delete(setup.Assignments, Control{Slider, 8})
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing: a knob has no M LED", got)
		}
	})
	t.Run("muted microphone removed from the layout does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		setup := testSetup()
		delete(setup.Assignments, Control{Slider, 8})
		delete(setup.Targets, "mic")
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("muted microphone from knob1 to slider 8 opens M8", func(t *testing.T) {
		setup := testSetup()
		setup.Assignments[Control{Knob, 1}] = "mic"
		delete(setup.Assignments, Control{Slider, 8})
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Knob, 1}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("unmuted microphone staying does not open", func(t *testing.T) {
		w := started(t)
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("unmuted microphone moving to another slider does not open", func(t *testing.T) {
		w := started(t)
		setup := testSetup()
		setup.Assignments[Control{Slider, 7}] = "mic"
		delete(setup.Assignments, Control{Slider, 8})
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for an unmuted microphone", got)
		}
	})
}

// TestLED14_MicOpensConfigChangedRenamed covers reloads that rename a target
// or change its match (LED-14, ADR 0054 section 4): the microphone is the same
// physical device, so a muted one still counts as opening — with a device
// attached, without one, and across a device switch during a held cough.
func TestLED14_MicOpensConfigChangedRenamed(t *testing.T) {
	rename := func(s Setup) Setup {
		s.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"goxlr"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(s.Targets, "mic")
		s.Assignments[Control{Slider, 8}] = "voice"
		return s
	}
	t.Run("muted target renamed on the same device opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		if got := w.m.MicOpens(ConfigChanged{rename(testSetup())}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("disconnected muted target renamed opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		w.do(DeviceRemoved{Name: goxlr.Name})
		if dev := w.m.InputDevice("mic"); dev != "" {
			t.Fatalf("test setup: the microphone still has device %q", dev)
		}
		if got := w.m.MicOpens(ConfigChanged{rename(testSetup())}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("disconnected muted target renamed and moved with same match opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		w.do(DeviceRemoved{Name: goxlr.Name})
		setup := testSetup()
		setup.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"GoXLR"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(setup.Targets, "mic")
		delete(setup.Assignments, Control{Slider, 8})
		setup.Assignments[Control{Slider, 7}] = "voice"
		if got := w.m.MicOpens(ConfigChanged{setup}); !slices.Equal(got, []LED{m7}) {
			t.Errorf("MicOpens = %v, want [M7]", got)
		}
	})
	t.Run("disconnected muted target renamed with reordered match opens", func(t *testing.T) {
		setup := testSetup()
		mic := setup.Targets["mic"]
		mic.Match = []string{"GoXLR", "Mini"}
		setup.Targets["mic"] = mic
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber}, Devices: []Device{goxlr, webcam}})
		w.press(ButtonM, 8)
		w.do(DeviceRemoved{Name: goxlr.Name})
		next := testSetup()
		next.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"Mini", "GoXLR"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(next.Targets, "mic")
		next.Assignments[Control{Slider, 8}] = "voice"
		if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8] for a rename that only reorders the match", got)
		}
	})
	t.Run("disconnected muted target renamed with a different match does not open", func(t *testing.T) {
		setup := testSetup()
		mic := setup.Targets["mic"]
		mic.Match = []string{"GoXLR", "Mini"}
		setup.Targets["mic"] = mic
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber}, Devices: []Device{goxlr, webcam}})
		w.press(ButtonM, 8)
		w.do(DeviceRemoved{Name: goxlr.Name})
		next := testSetup()
		next.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"GoXLR", "Headset"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(next.Targets, "mic")
		next.Assignments[Control{Slider, 8}] = "voice"
		if got := w.m.MicOpens(ConfigChanged{next}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for a genuinely different match", got)
		}
	})
	t.Run("disconnected muted target replaced by unrelated unavailable input does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		w.do(DeviceRemoved{Name: goxlr.Name})
		w.do(DeviceRemoved{Name: webcam.Name})
		setup := testSetup()
		setup.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"webcam"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(setup.Targets, "mic")
		setup.Assignments[Control{Slider, 8}] = "voice"
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing for an unrelated unavailable input", got)
		}
	})
	t.Run("disconnected default muted target renamed and moved opens", func(t *testing.T) {
		setup := testSetup()
		mic := setup.Targets["mic"]
		mic.FollowsDefault = true
		mic.Match = nil
		setup.Targets["mic"] = mic
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}})
		w.press(ButtonM, 8)
		next := testSetup()
		next.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, FollowsDefault: true, TalkOverVolume: DefaultTalkOverVolume}
		delete(next.Targets, "mic")
		delete(next.Assignments, Control{Slider, 8})
		next.Assignments[Control{Slider, 7}] = "voice"
		if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m7}) {
			t.Errorf("MicOpens = %v, want [M7]", got)
		}
	})
	t.Run("held cough whose match changes device opens", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		setup := testSetup()
		mic := setup.Targets["mic"]
		mic.Match = []string{"webcam"}
		setup.Targets["mic"] = mic
		if got := w.m.MicOpens(ConfigChanged{setup}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
}

// TestLED14_MicOpensConfigChangedBlocked covers reloads around blocked and
// newly assigned inputs (LED-14, ADR 0054 section 4, INPUT-09 ADR 0038): a
// blocked microphone that takes over a muted device opens; one that stays
// blocked does not; an app or output column never opens.
func TestLED14_MicOpensConfigChangedBlocked(t *testing.T) {
	// twoMicSetup puts a second microphone matching the same device on
	// slider 7, which owns it as the earlier control.
	twoMicSetup := func() Setup {
		setup := testSetup()
		setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"goxlr"}}
		setup.Assignments[Control{Slider, 7}] = "mic7"
		return setup
	}
	t.Run("blocked microphone takes over the muted device opens", func(t *testing.T) {
		w := newWorld(t, twoMicSetup(), State{Muted: map[Control]bool{{Slider, 7}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if w.m.blockedInputs["mic"] == "" {
			t.Fatal("test setup: the slider 8 microphone is not blocked")
		}
		// The reload removes slider 7's microphone; slider 8's takes over the
		// device, which was muted.
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]", got)
		}
	})
	t.Run("blocked hold_to_talk takes over live device and changes to mute does not open", func(t *testing.T) {
		setup := twoMicSetup()
		setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		w := newWorld(t, setup, State{}) // slider 7 owns goxlr live
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		if w.micMuted() || w.m.blockedInputs["mic"] == "" {
			t.Fatal("test setup: expected live slider 7 owner blocking slider 8")
		}
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing when taking over an already-live device", got)
		}
	})
	t.Run("hold_to_talk to mute while still blocked does not open", func(t *testing.T) {
		setup := twoMicSetup()
		setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		next := twoMicSetup() // M8 back to mode mute, still blocked by slider 7
		if got := w.m.MicOpens(ConfigChanged{next}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing while blocked", got)
		}
	})
	t.Run("muted app replaced by input matching previously unowned device opens", func(t *testing.T) {
		setup := testSetup()
		setup.Assignments[Control{Slider, 8}] = "spare"
		delete(setup.Targets, "mic")
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 8}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		// goxlr is already discovered and unowned, so its server mute state is
		// unknown and chooseDevices queues SetDeviceMute(false) (LED-14).
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8] for a previously unowned capture device", got)
		}
	})
	t.Run("muted app replaced by input with no matching device does not open", func(t *testing.T) {
		setup := testSetup()
		setup.Assignments[Control{Slider, 8}] = "spare"
		delete(setup.Targets, "mic")
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 8}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}})
		if got := w.m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing when no capture device matches", got)
		}
	})
	t.Run("muted app unmuted by a reload does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 1)
		setup := testSetup()
		setup.Assignments[Control{Slider, 1}] = "browser"
		setup.Assignments[Control{Slider, 2}] = "spotify"
		if got := w.m.MicOpens(ConfigChanged{setup}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
	t.Run("muted output changed by a reload does not open", func(t *testing.T) {
		setup := testSetup()
		setup.Targets["spk"] = Target{ID: "spk", Name: "Speakers", Kind: Output, Match: []string{"speakers"}}
		setup.Assignments[Control{Slider, 4}] = "spk"
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 4}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		next := testSetup()
		next.Targets["spk"] = setup.Targets["spk"]
		next.Assignments[Control{Slider, 5}] = "spk"
		if got := w.m.MicOpens(ConfigChanged{next}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing", got)
		}
	})
}

// TestLED14_MicOpensConfigChangedMultiColumn covers a reload that opens
// several microphone columns (LED-14, ADR 0054 section 4 rule 2): every
// opening column is reported, in ascending column order, so the service can
// write one direct M-on per gated column.
func TestLED14_MicOpensConfigChangedMultiColumn(t *testing.T) {
	setup := testSetup()
	setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"webcam"}, TalkOverVolume: DefaultTalkOverVolume}
	setup.Assignments[Control{Slider, 7}] = "mic7"
	setup.Buttons = map[LED]Button{m7: {Mode: ModeHoldToTalk}, m8: {Mode: ModeHoldToTalk}}
	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
	// Both microphones are muted by hold-to-talk; the reload returns both M
	// buttons to mode mute.
	next := testSetup()
	next.Targets["mic7"] = setup.Targets["mic7"]
	next.Assignments[Control{Slider, 7}] = "mic7"
	got := w.m.MicOpens(ConfigChanged{next})
	if !slices.Equal(got, []LED{m7, m8}) {
		t.Errorf("MicOpens = %v, want [M7 M8] in ascending column order", got)
	}
}

// TestLED14_MicOpensConfigChangedLoginScreen covers reloads changing
// at_login_screen from keep to release while the login screen is in front
// (LED-14, ADR 0054 section 4): configChanged runs applyChange before
// decideController, so a concurrent hold_to_talk -> mute change still unmutes
// while owned and must be gated; a cough ended only by the release is not.
func TestLED14_MicOpensConfigChangedLoginScreen(t *testing.T) {
	t.Run("keep to release with hold_to_talk to mute opens", func(t *testing.T) {
		setup := testSetup()
		setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		w.do(SeatChanged{Front: FrontLoginScreen}) // "keep": the controller stays
		if w.m.released {
			t.Fatal("test setup: the controller was released")
		}
		next := testSetup()
		next.ReleaseAtLoginScreen = true // "release"
		if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8]: applyChange runs before ReleaseController", got)
		}
	})
	t.Run("keep to release during cough without mode change does not open", func(t *testing.T) {
		w := started(t)
		w.press(ButtonS, 8)
		w.do(SeatChanged{Front: FrontLoginScreen}) // "keep": cough stays held
		next := testSetup()
		next.ReleaseAtLoginScreen = true // "release": ends cough via release only
		if got := w.m.MicOpens(ConfigChanged{next}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing: only release ends the cough", got)
		}
	})
}

// TestLED14_MicOpensConfigChangedFirstLoad covers the first valid
// configuration after a start without one (LED-14, ADR 0054 section 4,
// STATE-08 ADR 0025): without a discovered device or with a saved mute,
// nothing opens; with a discovered unowned device and no saved mute,
// chooseDevices queues SetDeviceMute(false) so the column must be gated.
func TestLED14_MicOpensConfigChangedFirstLoad(t *testing.T) {
	t.Run("with a saved mute", func(t *testing.T) {
		m := NewWithoutConfig(State{Muted: map[Control]bool{{Slider, 8}: true}})
		if got := m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing on the first config load", got)
		}
	})
	t.Run("without a saved mute and no discovered device", func(t *testing.T) {
		m := NewWithoutConfig(State{})
		if got := m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing on the first config load", got)
		}
	})
	t.Run("with a discovered unowned device and no saved mute opens", func(t *testing.T) {
		m := NewWithoutConfig(State{})
		m.Handle(AudioSnapshot{Devices: []Device{goxlr}})
		if got := m.MicOpens(ConfigChanged{testSetup()}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens = %v, want [M8] for discovered unowned device", got)
		}
	})
	t.Run("with a discovered unowned device and saved mute does not open", func(t *testing.T) {
		m := NewWithoutConfig(State{Muted: map[Control]bool{{Slider, 8}: true}})
		m.Handle(AudioSnapshot{Devices: []Device{goxlr}})
		if got := m.MicOpens(ConfigChanged{testSetup()}); len(got) != 0 {
			t.Errorf("MicOpens = %v, want nothing when saved mute keeps the mic muted", got)
		}
	})
}

// TestLED14_RejectedButtonPressedMuteMode covers a rejected M press in mode
// mute (LED-14, ADR 0054 section 4): the microphone stays muted and saved, no
// device unmute, no M-on write, no save and no screen outcome happen, and
// talk-over does not start; the locked-screen warning still records the press
// (LAUNCH-15).
func TestLED14_RejectedButtonPressedMuteMode(t *testing.T) {
	t.Run("stays muted without any open write", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {TalkOver: true}}, State{})
		w.move(Slider, 1, 127)
		w.press(ButtonM, 8) // muted; talk-over ends, Spotify back to 100 %
		w.wantVolume(spotify.ID, 1)
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
			t.Fatalf("test setup: MicOpens = %v, want [M8]", got)
		}
		saves := w.saves
		w.doRejected(ButtonPressed{ButtonM, 8}, []LED{m8})
		if !w.m.Snapshot().Muted[Control{Slider, 8}] {
			t.Error("the mute is no longer saved")
		}
		if !w.micMuted() {
			t.Error("the microphone went live although the open was rejected")
		}
		noOpenWrites(t, w.last, m8)
		noStateChanged(t, w.last)
		noFeedback(t, w.last)
		if w.saves != saves {
			t.Error("the rejected press saved the state")
		}
		if w.m.talkOver().on {
			t.Error("talk-over started although the open was rejected")
		}
		w.wantVolume(spotify.ID, 1)
		if w.led(ButtonM, 8) {
			t.Error("M8 lit although the open was rejected")
		}
		// The same press without a rejection opens the microphone and starts
		// talk-over, which proves the gate changed the outcome.
		w.press(ButtonM, 8)
		if w.micMuted() {
			t.Error("a normal press after the rejection did not open the microphone")
		}
		w.wantVolume(spotify.ID, 0.25)
	})
	t.Run("locked-screen warning still emitted", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {TalkOver: true}}, State{})
		w.press(ButtonM, 8)
		w.do(ScreenChanged{State: ScreenLocked})
		w.doRejected(ButtonPressed{ButtonM, 8}, []LED{m8})
		w.wantNotice(slog.LevelWarn, "button pressed while the screen is locked")
		if !w.micMuted() {
			t.Error("the microphone went live although the open was rejected")
		}
	})
}

// TestLED14_RejectedButtonPressedHoldToTalk covers a rejected M press in mode
// hold_to_talk (LED-14, ADR 0054 section 4): held[M] must not stay set
// (otherwise the next applyChange would open the microphone), the microphone
// stays muted, talk-over does not start, and the subsequent release does
// nothing.
func TestLED14_RejectedButtonPressedHoldToTalk(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk, TalkOver: true}}, State{})
	w.move(Slider, 1, 127)
	if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
		t.Fatalf("test setup: MicOpens = %v, want [M8]", got)
	}
	w.doRejected(ButtonPressed{ButtonM, 8}, []LED{m8})
	if w.m.held[m8] {
		t.Error("held[M] was left set by the rejected press")
	}
	if !w.micMuted() {
		t.Error("the microphone went live although the open was rejected")
	}
	noOpenWrites(t, w.last, m8)
	noStateChanged(t, w.last)
	noFeedback(t, w.last)
	if w.m.talkOver().on {
		t.Error("talk-over started although the open was rejected")
	}
	w.wantVolume(spotify.ID, 1)
	if w.led(ButtonM, 8) {
		t.Error("M8 lit although the open was rejected")
	}
	// The release of a press that never started a hold does nothing (INPUT-08).
	w.release(ButtonM, 8)
	if len(effects(w.last)) != 0 {
		t.Errorf("the release after a rejected press produced %v", w.last)
	}
	// A normal press opens the microphone and starts talk-over.
	w.press(ButtonM, 8)
	if w.micMuted() {
		t.Error("a normal press after the rejection did not open the microphone")
	}
	w.wantVolume(spotify.ID, 0.25)
}

// TestLED14_RejectedButtonReleasedCough covers a rejected S release at the end
// of a cough (LED-14, ADR 0054 section 4, cough model A1): the cough still
// ends, the column is latched muted as a saved user mute, M talk-over ends and
// the ducked apps restore, and no device unmute or M-on write happens; the
// screen is told the held outcome as muted, not confirmed.
func TestLED14_RejectedButtonReleasedCough(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {TalkOver: true}}, State{})
	w.move(Slider, 1, 127)
	w.wantVolume(spotify.ID, 0.25) // M talk-over is on while the microphone is live
	w.press(ButtonS, 8)            // cough: the microphone mutes, talk-over continues
	w.wantVolume(spotify.ID, 0.25)
	if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); !slices.Equal(got, []LED{m8}) {
		t.Fatalf("test setup: MicOpens = %v, want [M8]", got)
	}
	saves := w.saves
	w.doRejected(ButtonReleased{ButtonS, 8}, []LED{m8})
	if w.m.held[s8] {
		t.Error("held[S] was not cleared by the rejected release")
	}
	if !w.m.muted[Control{Slider, 8}] {
		t.Error("the cough end did not latch the mute")
	}
	if !w.m.Snapshot().Muted[Control{Slider, 8}] {
		t.Error("the latched mute is not saved (STATE-01, STATE-03)")
	}
	if w.saves == saves {
		t.Error("no StateChanged for the latched mute")
	}
	noOpenWrites(t, w.last, m8)
	var held *Feedback
	for _, a := range w.last {
		if f, ok := a.(Feedback); ok && f.Kind == FeedbackHeld {
			held = &f
		}
	}
	if held == nil {
		t.Fatal("no FeedbackHeld for the cough end")
	}
	if !held.Muted || held.Confirmed {
		t.Errorf("FeedbackHeld = %+v, want Muted true, Confirmed false", *held)
	}
	// M talk-over ends and the ducked app returns to its own level (INPUT-04).
	if w.m.talkOver().on {
		t.Error("M talk-over is still on after the latched mute")
	}
	w.wantVolume(spotify.ID, 1)
	w.wantNotice(slog.LevelInfo, "talk-over off")
	if got := w.noticeAttr("talk-over off", logattr.KeyButton); got != "S8" {
		t.Errorf("talk-over off button = %v, want S8 (LOG-14)", got)
	}
	if !w.micMuted() {
		t.Error("the microphone went live although the open was rejected")
	}
	if w.led(ButtonM, 8) {
		t.Error("M8 lit although the open was rejected")
	}
	// A late S release is a no-op now that the cough has ended (INPUT-08).
	w.release(ButtonS, 8)
	if len(effects(w.last)) != 0 {
		t.Errorf("the late S release produced %v", w.last)
	}
	// One fresh M press whose M-on write succeeds reopens the microphone.
	if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
		t.Errorf("MicOpens after the latch = %v, want [M8]", got)
	}
	t.Run("explicit cough and hold_to_talk releases M instead of latching mute", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk, TalkOver: true}, s8: {Mode: ModeCough}}, State{})
		w.move(Slider, 1, 127)
		w.press(ButtonS, 8)
		w.press(ButtonM, 8) // M held while coughing
		if got := w.m.MicOpens(ButtonReleased{ButtonS, 8}); !slices.Equal(got, []LED{m8}) {
			t.Fatalf("test setup: MicOpens = %v, want [M8]", got)
		}
		saves := w.saves
		w.doRejected(ButtonReleased{ButtonS, 8}, []LED{m8})
		if w.m.held[s8] || w.m.held[m8] {
			t.Errorf("held states after rejected release = S:%v M:%v, want both false", w.m.held[s8], w.m.held[m8])
		}
		if w.m.muted[Control{Slider, 8}] || w.m.Snapshot().Muted[Control{Slider, 8}] {
			t.Error("hold_to_talk column latched an unreachable user mute")
		}
		if w.saves != saves {
			t.Error("unexpected StateChanged when releasing hold_to_talk M")
		}
		noOpenWrites(t, w.last, m8)
		noStateChanged(t, w.last)
		if !w.micMuted() || w.led(ButtonM, 8) {
			t.Errorf("mic muted=%v M8=%v, want true/false", w.micMuted(), w.led(ButtonM, 8))
		}
		if w.m.talkOver().on {
			t.Error("talk-over stayed on after releasing hold_to_talk M")
		}
		w.wantVolume(spotify.ID, 1)
		if got := w.noticeAttr("talk-over off", logattr.KeyButton); got != "S8" {
			t.Errorf("talk-over off button = %v, want S8 (LOG-14)", got)
		}
		if got := w.m.MicOpens(ButtonPressed{ButtonM, 8}); !slices.Equal(got, []LED{m8}) {
			t.Errorf("MicOpens on fresh M press = %v, want [M8]", got)
		}
		w.press(ButtonM, 8)
		if w.micMuted() {
			t.Error("fresh M press did not reopen the microphone")
		}
	})
}

// TestLED14_RejectedConfigChanged covers rejected reload opens (LED-14,
// ADR 0054 section 4 rule 4): the reload applies, the rejected column latches
// m.muted as a saved user mute before the device and talk-over updates run, so
// it never unmutes, never lights M and never starts talk-over ducking — and an
// existing M talk-over ends with the apps restored.
func TestLED14_RejectedConfigChanged(t *testing.T) {
	t.Run("hold_to_talk to mute with talk_over on M", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk, TalkOver: true}}, State{})
		w.move(Slider, 1, 127)
		next := testSetup()
		next.Buttons = map[LED]Button{m8: {TalkOver: true}} // mode mute
		if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m8}) {
			t.Fatalf("test setup: MicOpens = %v, want [M8]", got)
		}
		saves := w.saves
		w.doRejected(ConfigChanged{next}, []LED{m8})
		if !w.m.muted[Control{Slider, 8}] {
			t.Error("the rejected column did not latch the mute")
		}
		if !w.m.Snapshot().Muted[Control{Slider, 8}] {
			t.Error("the latched mute is not saved")
		}
		if w.saves == saves {
			t.Error("no StateChanged for the latched mute")
		}
		noOpenWrites(t, w.last, m8)
		if w.m.talkOver().on {
			t.Error("talk-over started although the open was rejected")
		}
		w.wantVolume(spotify.ID, 1)
		if !w.micMuted() {
			t.Error("the microphone went live although the open was rejected")
		}
		if w.led(ButtonM, 8) {
			t.Error("M8 lit although the open was rejected")
		}
	})
	t.Run("cough to off with active M talk_over", func(t *testing.T) {
		w := startedWith(t, map[LED]Button{m8: {TalkOver: true}}, State{})
		w.move(Slider, 1, 127)
		w.wantVolume(spotify.ID, 0.25)
		w.press(ButtonS, 8) // cough; M talk-over continues
		next := testSetup()
		next.Buttons = map[LED]Button{m8: {TalkOver: true}, s8: {Mode: ModeOff}}
		if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m8}) {
			t.Fatalf("test setup: MicOpens = %v, want [M8]", got)
		}
		w.doRejected(ConfigChanged{next}, []LED{m8})
		if !w.m.Snapshot().Muted[Control{Slider, 8}] {
			t.Error("the latched mute is not saved")
		}
		noOpenWrites(t, w.last, m8)
		if w.m.talkOver().on {
			t.Error("M talk-over is still on after the latched mute")
		}
		w.wantVolume(spotify.ID, 1)
		w.wantNotice(slog.LevelInfo, "talk-over off")
		if !w.micMuted() {
			t.Error("the microphone went live although the open was rejected")
		}
	})
}

// TestLED14_RejectedConfigChangedMultiColumn covers a reload that opens two
// microphone columns with only one rejected (LED-14, ADR 0054 section 4
// rule 2): the rejected column latches muted and stays dark while the other
// column opens normally.
func TestLED14_RejectedConfigChangedMultiColumn(t *testing.T) {
	setup := testSetup()
	setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"webcam"}, TalkOverVolume: DefaultTalkOverVolume}
	setup.Assignments[Control{Slider, 7}] = "mic7"
	setup.Buttons = map[LED]Button{m7: {Mode: ModeHoldToTalk}, m8: {Mode: ModeHoldToTalk}}
	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
	next := testSetup()
	next.Targets["mic7"] = setup.Targets["mic7"]
	next.Assignments[Control{Slider, 7}] = "mic7"
	if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m7, m8}) {
		t.Fatalf("test setup: MicOpens = %v, want [M7 M8]", got)
	}
	// Only M7's direct write failed: slider 7 (mic7, the webcam) is rejected.
	w.doRejected(ConfigChanged{next}, []LED{m7})
	if !w.m.Snapshot().Muted[Control{Slider, 7}] {
		t.Error("slider 7 did not latch the mute")
	}
	if w.m.Snapshot().Muted[Control{Slider, 8}] {
		t.Error("slider 8 latched a mute although its open was accepted")
	}
	for _, a := range w.last {
		if d, ok := a.(SetDeviceMute); ok && d.Device == webcam.Name && !d.Muted {
			t.Errorf("the rejected column's device was unmuted: %v", a)
		}
	}
	if !w.devMute[webcam.Name] {
		t.Error("the rejected column's microphone went live")
	}
	if w.devMute[goxlr.Name] {
		t.Error("the accepted column's microphone stayed muted")
	}
	if w.led(ButtonM, 7) {
		t.Error("M7 lit although its open was rejected")
	}
	if !w.led(ButtonM, 8) {
		t.Error("M8 is dark although its open was accepted")
	}
}

// TestLED14_RejectedConfigChangedRenamedUnavailable covers the LED-14 gate for
// a reload that renames a muted input while its device is unavailable and
// reorders the match selectors (ADR 0054 section 4): reordered selectors still
// select the same input, so the open is reported and a rejected one latches
// the mute; when the device returns, the microphone stays muted and dark.
func TestLED14_RejectedConfigChangedRenamedUnavailable(t *testing.T) {
	rename := func() Setup {
		next := testSetup()
		next.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"Mini", "GoXLR"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(next.Targets, "mic")
		next.Assignments[Control{Slider, 8}] = "voice"
		return next
	}
	setup := testSetup()
	mic := setup.Targets["mic"]
	mic.Match = []string{"GoXLR", "Mini"}
	setup.Targets["mic"] = mic
	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber}, Devices: []Device{goxlr, webcam}})
	w.press(ButtonM, 8)
	w.do(DeviceRemoved{Name: goxlr.Name})
	if got := w.m.MicOpens(ConfigChanged{rename()}); !slices.Equal(got, []LED{m8}) {
		t.Fatalf("test setup: MicOpens = %v, want [M8] for a rename that only reorders the match", got)
	}
	w.doRejected(ConfigChanged{rename()}, []LED{m8})
	if !w.m.muted[Control{Slider, 8}] {
		t.Error("the rejected column did not latch the mute")
	}
	if !w.m.Snapshot().Muted[Control{Slider, 8}] {
		t.Error("the latched mute is not saved")
	}
	noOpenWrites(t, w.last, m8)
	// The device returns: the rejected open stays suppressed.
	w.do(DeviceAdded{Device: goxlr})
	// Pending mute sets the frame's desired M on until the acknowledgement
	// turns it off again before Draw (LED-04, ADR 0049). No unmute is allowed.
	for _, a := range w.last {
		if d, ok := a.(SetDeviceMute); ok && !d.Muted {
			t.Errorf("unexpected device unmute: %v", d)
		}
	}
	if !w.micMuted() {
		t.Error("the microphone went live when its device returned although the open was rejected")
	}
	if w.led(ButtonM, 8) {
		t.Error("M8 lit when the device returned although the open was rejected")
	}
}

// TestLED14_RejectedIgnoredEntries covers rejected lists that do not match
// the open question (LED-14, ADR 0054 section 4): an empty list, entries
// MicOpens does not report (another button, a non-opening column, a transport
// LED, an out-of-range column) behave exactly like Handle, and duplicates or
// unsorted matching entries are deduplicated.
func TestLED14_RejectedIgnoredEntries(t *testing.T) {
	t.Run("empty rejected behaves like Handle", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		saves := w.saves
		w.doRejected(ButtonPressed{ButtonM, 8}, nil)
		if w.micMuted() {
			t.Error("an empty rejected list did not behave like Handle: the microphone stayed muted")
		}
		if w.saves == saves {
			t.Error("no StateChanged, want the normal toggle's save")
		}
	})
	t.Run("unrelated entries are ignored", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		bogus := []LED{
			{Button: ButtonR, Column: 8}, // another button
			{Button: ButtonM, Column: 3}, // a non-opening column
			{Button: ButtonM, Column: 7}, // a column MicOpens does not report
			{Button: ButtonM, Column: 9}, // out of range
			{Transport: Play},            // a transport LED
		}
		w.doRejected(ButtonPressed{ButtonM, 8}, bogus)
		if w.micMuted() {
			t.Error("unrelated rejected entries were not ignored: the microphone stayed muted")
		}
	})
	t.Run("duplicates are deduplicated", func(t *testing.T) {
		w := started(t)
		w.press(ButtonM, 8)
		w.doRejected(ButtonPressed{ButtonM, 8}, []LED{m8, m8})
		if !w.micMuted() {
			t.Error("the duplicated rejection was not applied")
		}
		if !w.m.Snapshot().Muted[Control{Slider, 8}] {
			t.Error("the mute is not saved")
		}
	})
	t.Run("unsorted matching entries all apply", func(t *testing.T) {
		setup := testSetup()
		setup.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"webcam"}, TalkOverVolume: DefaultTalkOverVolume}
		setup.Assignments[Control{Slider, 7}] = "mic7"
		setup.Buttons = map[LED]Button{m7: {Mode: ModeHoldToTalk}, m8: {Mode: ModeHoldToTalk}}
		w := newWorld(t, setup, State{})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		next := testSetup()
		next.Targets["mic7"] = setup.Targets["mic7"]
		next.Assignments[Control{Slider, 7}] = "mic7"
		if got := w.m.MicOpens(ConfigChanged{next}); !slices.Equal(got, []LED{m7, m8}) {
			t.Fatalf("test setup: MicOpens = %v, want [M7 M8]", got)
		}
		w.doRejected(ConfigChanged{next}, []LED{m8, m7}) // unsorted
		if !w.m.Snapshot().Muted[Control{Slider, 7}] || !w.m.Snapshot().Muted[Control{Slider, 8}] {
			t.Error("not every rejected column latched its mute")
		}
		if !w.devMute[webcam.Name] || !w.devMute[goxlr.Name] {
			t.Error("a rejected microphone went live")
		}
	})
}
