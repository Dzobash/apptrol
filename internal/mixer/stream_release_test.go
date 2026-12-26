package mixer

import (
	"slices"
	"testing"
)

// An assignment ending by reload or rematch releases the old guard and its
// solo mute. Neither a desktop change nor the held talk-over button's
// release may restore the old state (CTRL-06, CFG-06, MUTE-07, ADR 0006, ADR 0020).
func TestCTRL06_ReleaseStreamWhenAssignmentEnds(t *testing.T) {
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	reloaded := testSetup()
	delete(reloaded.Assignments, Control{Slider, 2})
	renamed := Stream{ID: firefox.ID, AppName: "Unmatched app"}
	for _, tt := range []struct {
		name string
		end  Event
	}{
		{"reload ends the held talk-over too", ConfigChanged{reloaded}},
		{"properties change while talk-over stays held", StreamAdded{Stream: renamed, Volume: 0.25, VolumeKnown: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, setup, State{})
			w.move(Slider, 2, MaxValue).
				do(StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}).
				press(ButtonS, 8).press(ButtonS, 1)
			w.wantVolume(firefox.ID, 0.25)
			w.wantMuted(true, firefox.ID)

			w.do(tt.end)
			if !slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID, Unmute: true})) {
				t.Fatalf("no release of the stream and its solo mute: %v", w.last)
			}
			w.noVolumeFor(firefox.ID)
			w.wantMuted(false, firefox.ID)
			w.elsewhere(firefox.ID, 0.9)
			w.noActionFor(firefox.ID)
			w.do(StreamMuteChanged{ID: firefox.ID, Muted: true})
			w.noActionFor(firefox.ID)
			w.release(ButtonS, 8)
			w.noActionFor(firefox.ID)
			w.wantVolume(firefox.ID, 0.9)
			w.wantMuted(true, firefox.ID)
		})
	}
}

// A stream transferred to an unknown position must keep its physical volume.
// In particular, ending talk-over must not restore the old control's position
// even when the target ID stays the same (PRIO-04, INPUT-04, ADR 0005, ADR 0020).
func TestPRIO04_TransferStreamToUnknownPosition(t *testing.T) {
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	moved := testSetup()
	moved.Buttons = setup.Buttons
	delete(moved.Assignments, Control{Slider, 2})
	moved.Assignments[Control{Slider, 4}] = "browser"
	renamed := Stream{ID: firefox.ID, AppName: "Discord"}
	for _, tt := range []struct {
		name     string
		transfer Event
	}{
		{"target moves to another control", ConfigChanged{moved}},
		{"stream matches another target", StreamAdded{Stream: renamed, Volume: 0.25, VolumeKnown: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, setup, State{})
			w.move(Slider, 2, MaxValue).
				do(StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}).
				press(ButtonS, 8)
			w.wantVolume(firefox.ID, 0.25)
			w.do(tt.transfer)
			release := slices.Index(w.last, Action(ReleaseStream{StreamID: firefox.ID}))
			mute := slices.Index(w.last, Action(SetStreamMute{StreamID: firefox.ID, Muted: true}))
			if release < 0 || mute <= release {
				t.Fatalf("want release before the new control's mute: %v", w.last)
			}
			w.noVolumeFor(firefox.ID)
			w.release(ButtonS, 8)
			w.noVolumeFor(firefox.ID)
			w.wantVolume(firefox.ID, 0.25)
			w.wantMuted(false, firefox.ID)
		})
	}
}

func TestCTRL06_ReleaseStreamLeavesAnOutsideMute(t *testing.T) {
	w := newWorld(t, testSetup(), State{})
	w.do(StreamAdded{Stream: firefox}, StreamMuteChanged{ID: firefox.ID, Muted: true})
	reloaded := testSetup()
	delete(reloaded.Assignments, Control{Slider, 2})
	w.do(ConfigChanged{reloaded})
	if !slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID})) {
		t.Fatalf("want a release without an unmute: %v", w.last)
	}
	w.wantMuted(true, firefox.ID)
}

// An unchanged assignment keeps the new-stream guard through a reload and
// a property change that still matches it (PRIO-03, ADR 0005).
func TestPRIO03_KeepStreamGuardWhileAssignmentStays(t *testing.T) {
	w := newWorld(t, testSetup(), State{})
	w.move(Slider, 2, 51).do(StreamAdded{Stream: firefox})
	renamed := firefox
	renamed.AppName = "Browser tab"
	for _, ev := range []Event{ConfigChanged{testSetup()}, StreamAdded{Stream: renamed}} {
		w.do(ev)
		if slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID})) {
			t.Fatalf("unchanged assignment released on %T: %v", ev, w.last)
		}
	}
	w.move(Slider, 2, 89)
	w.wantVolume(firefox.ID, Volume(89))
}
