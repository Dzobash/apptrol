package mixer

import (
	"slices"
	"testing"
)

// Tests for the reload's closing capture-device mutes (LED-14, ADR 0054
// section 4): MicOpensAndReloadMutes derives them from the same simulation
// as the opens, and Handle(ConfigChanged) is the oracle — the reported mutes
// are exactly the SetDeviceMute{Muted: true} actions the reload issues.

// deviceMutes collects a Handle call's closing device mutes, in order.
func deviceMutes(acts []Action) []SetDeviceMute {
	var mutes []SetDeviceMute
	for _, a := range acts {
		if mute, ok := a.(SetDeviceMute); ok && mute.Muted {
			mutes = append(mutes, mute)
		}
	}
	return mutes
}

// TestLED14_ReloadMutesMatchHandle runs MicOpensAndReloadMutes before the
// reload it asks about and checks its mutes against the SetDeviceMute{Muted:
// true} actions Handle(ConfigChanged) then issues (LED-14, ADR 0054 section
// 4). The worlds cover the cases the brief names: a live device that keeps
// its binding while its column switches to hold_to_talk (chooseDevices alone
// misses that mute), reassigned controls, a held cough, saved state of a
// first configuration, device switches, a device an earlier control takes
// over, and removed or unavailable microphones.
func TestLED14_ReloadMutesMatchHandle(t *testing.T) {
	holdToTalk := func() Setup {
		s := testSetup()
		s.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		return s
	}
	moved := func() Setup {
		s := testSetup()
		s.Assignments[Control{Slider, 7}] = "mic"
		delete(s.Assignments, Control{Slider, 8})
		return s
	}
	switchDevice := func() Setup {
		s := testSetup()
		mic := s.Targets["mic"]
		mic.Match = []string{"webcam"}
		s.Targets["mic"] = mic
		return s
	}
	addOwner := func() Setup {
		s := testSetup()
		s.Targets["mic7"] = Target{ID: "mic7", Name: "Mic7", Kind: Input, Match: []string{"goxlr"}, TalkOverVolume: DefaultTalkOverVolume}
		s.Assignments[Control{Slider, 7}] = "mic7"
		return s
	}
	removed := func() Setup {
		s := testSetup()
		delete(s.Assignments, Control{Slider, 8})
		delete(s.Targets, "mic")
		return s
	}
	renamedUnavailable := func() Setup {
		s := testSetup()
		s.Targets["voice"] = Target{ID: "voice", Name: "Voice", Kind: Input, Match: []string{"thing", "strange"}, TalkOverVolume: DefaultTalkOverVolume}
		delete(s.Targets, "mic")
		s.Assignments[Control{Slider, 8}] = "voice"
		return s
	}
	unavailable := func(t *testing.T) *world {
		setup := testSetup()
		mic := setup.Targets["mic"]
		mic.Match = []string{"strange"}
		setup.Targets["mic"] = mic
		w := newWorld(t, setup, State{Muted: map[Control]bool{{Slider, 8}: true}})
		w.do(ControllerConnected{})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		return w
	}
	waiting := func(t *testing.T) *world {
		w := newWorld(t, Setup{}, State{})
		w.m = NewWithoutConfig(State{Muted: map[Control]bool{{Slider, 8}: true}})
		w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
		return w
	}

	cases := []struct {
		name   string
		build  func(t *testing.T) *world
		reload func() Setup
	}{
		{"unchanged reload of a live microphone", started, testSetup},
		{"live microphone switches to hold_to_talk", started, holdToTalk},
		{"mode change replaces a refused mute before the LED gate", func(t *testing.T) *world {
			w := started(t)
			w.refuseDeviceMute(ButtonPressed{Button: ButtonM, Column: 8})
			return w
		}, holdToTalk},
		{"muted microphone unchanged (mute already sent)", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonM, 8)
			return w
		}, testSetup},
		{"muted microphone moves to another column", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonM, 8)
			return w
		}, moved},
		{"muted microphone switches to hold_to_talk (mute already sent)", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonM, 8)
			return w
		}, holdToTalk},
		{"held cough ends by mode off", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonS, 8)
			return w
		}, func() Setup {
			s := testSetup()
			s.Buttons = map[LED]Button{s8: {Mode: ModeOff}}
			return s
		}},
		{"muted microphone switches device", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonM, 8)
			return w
		}, switchDevice},
		{"reload adds an earlier control owning the device", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonM, 8)
			return w
		}, addOwner},
		{"reload removes the microphone", func(t *testing.T) *world {
			w := started(t)
			w.press(ButtonM, 8)
			return w
		}, removed},
		{"renamed unavailable input with reordered match", unavailable, renamedUnavailable},
		{"first valid configuration restores a saved mute", waiting, testSetup},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.build(t)
			ev := ConfigChanged{tc.reload()}
			opens, mutes := w.m.MicOpensAndReloadMutes(ev)
			if other := w.m.MicOpens(ev); !slices.Equal(opens, other) {
				t.Errorf("MicOpensAndReloadMutes opens = %v, but MicOpens reports %v", opens, other)
			}
			for _, mute := range mutes {
				if !mute.Muted {
					t.Errorf("an unmute was reported: %v", mute)
				}
			}
			w.do(ev)
			if actual := deviceMutes(w.last); !slices.Equal(mutes, actual) {
				t.Errorf("MicOpensAndReloadMutes mutes = %v, but Handle issued %v", mutes, actual)
			}
		})
	}
}

// TestLED14_ReloadMutesHoldToTalkSwitch pins the one closing mute chooseDevices
// alone cannot produce (LED-14, ADR 0054 section 4): a live microphone that
// keeps its device while the reload switches its column to hold_to_talk is
// muted by the applyMutes pass of the reload's final applyChange, not by
// chooseDevices, and does not open.
func TestLED14_ReloadMutesHoldToTalkSwitch(t *testing.T) {
	w := started(t)
	setup := testSetup()
	setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
	opens, mutes := w.m.MicOpensAndReloadMutes(ConfigChanged{setup})
	if len(opens) != 0 {
		t.Errorf("opens = %v, want nothing: the microphone stays muted", opens)
	}
	want := []SetDeviceMute{{Device: goxlr.Name, Muted: true}}
	if !slices.Equal(mutes, want) {
		t.Errorf("mutes = %v, want %v", mutes, want)
	}
}

// TestLED14_ReloadMutesExcludeControllerRelease documents the one closing mute
// the calculation deliberately does not report (LED-14, ADR 0054 section 4):
// the mute only decideController's controller release would write (SVC-09).
// The release runs after the reload's own applyChange, which keeps the held
// microphone live, so the reload itself never writes that mute — pre-applying
// it would race the reload's own writes. MicOpens has the same boundary for a
// cough only the release ends.
func TestLED14_ReloadMutesExcludeControllerRelease(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.press(ButtonM, 8) // the microphone is live through the held M
	w.do(SeatChanged{Front: FrontLoginScreen})
	reload := testSetup()
	reload.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
	reload.ReleaseAtLoginScreen = true
	ev := ConfigChanged{reload}
	opens, mutes := w.m.MicOpensAndReloadMutes(ev)
	if len(opens) != 0 || len(mutes) != 0 {
		t.Errorf("MicOpensAndReloadMutes = opens %v, mutes %v, want nothing: the reload keeps the held microphone live", opens, mutes)
	}
	w.do(ev)
	// The release, not the reload, ends the hold and writes the mute.
	want := []SetDeviceMute{{Device: goxlr.Name, Muted: true}}
	if actual := deviceMutes(w.last); !slices.Equal(actual, want) {
		t.Errorf("Handle issued the closing mutes %v, want %v", actual, want)
	}
}

// TestLED14_MicOpensAndReloadMutesOtherEvents covers the events with no
// reload: the opens are exactly MicOpens' answer and no mute is reported.
func TestLED14_MicOpensAndReloadMutesOtherEvents(t *testing.T) {
	w := started(t)
	w.press(ButtonM, 8) // a muted microphone, so the open question has an answer
	for _, ev := range []Event{
		ButtonPressed{ButtonM, 8}, // an open
		ButtonPressed{ButtonS, 8}, // a cough starts; no open, no mute
		DeviceRemoved{Name: goxlr.Name},
		AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}},
		Elapsed{Reason: WaitAudio},
	} {
		opens, mutes := w.m.MicOpensAndReloadMutes(ev)
		if want := w.m.MicOpens(ev); !slices.Equal(opens, want) {
			t.Errorf("MicOpensAndReloadMutes(%T) opens = %v, but MicOpens reports %v", ev, opens, want)
		}
		if mutes != nil {
			t.Errorf("MicOpensAndReloadMutes(%T) = %v, want no mute", ev, mutes)
		}
	}
}
