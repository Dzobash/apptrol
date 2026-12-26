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
	for _, tt := range []struct {
		name  string
		setup func(*world)
	}{
		{"outside mute only", func(w *world) {
			w.do(StreamAdded{Stream: firefox}, StreamMuteChanged{ID: firefox.ID, Muted: true})
		}},
		{"outside unmute and re-mute clears Apptrol ownership", func(w *world) {
			w.do(StreamAdded{Stream: firefox}).
				press(ButtonM, 2).
				do(StreamMuteChanged{ID: firefox.ID, Muted: false}, StreamMuteChanged{ID: firefox.ID, Muted: true})
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, testSetup(), State{})
			tt.setup(w)
			reloaded := testSetup()
			delete(reloaded.Assignments, Control{Slider, 2})
			w.do(ConfigChanged{reloaded})
			if !slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID})) {
				t.Fatalf("want a release without an unmute: %v", w.last)
			}
			w.wantMuted(true, firefox.ID)
		})
	}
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

// A property change that happens during a stall is observed on the resync
// snapshot itself. On the same session, the mixer must release the old
// assignment's guard and any mute Apptrol owned, leave an unknown-position
// new owner's volume untouched, and keep the assignment when the new
// properties still match the same target (CTRL-06, PRIO-03, PRIO-04, SVC-04, #292).
func TestCTRL06_ResyncAfterPropertyChangeReleasesOwnedMute(t *testing.T) {
	t.Run("unassigned on resync releases Apptrol mute", func(t *testing.T) {
		w := newWorld(t, testSetup(), State{})
		w.move(Slider, 2, MaxValue).
			do(StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}).
			press(ButtonS, 1) // solo spotify -> mutes firefox
		w.wantMuted(true, firefox.ID)

		renamed := Stream{ID: firefox.ID, AppName: "Unmatched app"}
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify, renamed},
			StreamVolumes: map[uint32]float64{spotify.ID: 1, renamed.ID: 0.4},
			Resync:        &StreamResync{Through: ^uint64(0), ReleaseThrough: ^uint64(0)},
		})
		if !slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID, Unmute: true})) {
			t.Fatalf("missing ReleaseStream{Unmute:true} on resync: %v", w.last)
		}
		w.noVolumeFor(firefox.ID)
		w.wantMuted(false, firefox.ID)
	})

	t.Run("reassigned to unknown position on resync keeps volume and applies new mute", func(t *testing.T) {
		w := newWorld(t, testSetup(), State{})
		w.move(Slider, 2, MaxValue).
			do(StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}).
			press(ButtonS, 1) // solo spotify -> mutes firefox
		w.wantMuted(true, firefox.ID)

		// Rename to Discord (slider 3, unknown position, also silenced by solo).
		renamed := Stream{ID: firefox.ID, AppName: "Discord"}
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify, renamed},
			StreamVolumes: map[uint32]float64{spotify.ID: 1, renamed.ID: 0.35},
			Resync:        &StreamResync{Through: ^uint64(0), ReleaseThrough: ^uint64(0)},
		})
		release := slices.Index(w.last, Action(ReleaseStream{StreamID: firefox.ID}))
		mute := slices.Index(w.last, Action(SetStreamMute{StreamID: firefox.ID, Muted: true}))
		if release < 0 || mute <= release {
			t.Fatalf("want ReleaseStream before new owner's SetStreamMute: %v", w.last)
		}
		w.noVolumeFor(firefox.ID)
		w.wantMuted(true, firefox.ID)
	})

	t.Run("same target on resync keeps assignment and reapplies mute", func(t *testing.T) {
		w := newWorld(t, testSetup(), State{})
		w.move(Slider, 2, 51).
			do(StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}).
			press(ButtonM, 2)
		w.wantMuted(true, firefox.ID)

		renamed := firefox
		renamed.AppName = "Browser tab"
		w.do(AudioSnapshot{
			Streams:       []Stream{renamed},
			StreamVolumes: map[uint32]float64{renamed.ID: 0.4},
			Resync:        &StreamResync{Through: ^uint64(0), ReleaseThrough: ^uint64(0)},
		})
		if slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID})) ||
			slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID, Unmute: true})) {
			t.Fatalf("unchanged target released on resync rename: %v", w.last)
		}
		if !slices.Contains(w.last, Action(SetStreamMute{StreamID: firefox.ID, Muted: true})) {
			t.Fatalf("same target did not reapply mute on resync rename: %v", w.last)
		}
	})
}

// A queued resync snapshot built before a ReleaseStream may still carry the
// previous assignment's Guarded or Missed flags. Once ReleaseStream advances
// releaseSeq past ReleaseThrough, the queued snapshot must restore nothing
// when the stream moved to an unknown-position control (CTRL-06, PRIO-04, SVC-04, #292).
func TestPRIO04_QueuedResyncAfterReleaseDoesNotRestoreOldOwner(t *testing.T) {
	setup := testSetup()
	moved := testSetup()
	delete(moved.Assignments, Control{Slider, 2})
	moved.Assignments[Control{Slider, 4}] = "browser"

	w := newWorld(t, setup, State{})
	w.move(Slider, 2, MaxValue).
		do(StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}).
		move(Slider, 2, 100)
	missedSeq := w.m.volumeSeq
	beforeRelease := w.m.releaseSeq

	// Reload moves browser to slider 4 (unknown position) after the resync
	// read already ran and queued its snapshot.
	w.do(ConfigChanged{moved})
	if !slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID})) {
		t.Fatalf("missing ReleaseStream on reload: %v", w.last)
	}
	w.noVolumeFor(firefox.ID)

	// Deliver the queued snapshot from before the release.
	w.do(AudioSnapshot{
		Streams:       []Stream{firefox},
		StreamVolumes: map[uint32]float64{firefox.ID: 0.4},
		Resync: &StreamResync{
			Through:        missedSeq,
			ReleaseThrough: beforeRelease,
			Streams: map[uint32]ResyncStream{
				firefox.ID: {Guarded: true, Missed: true, MissedSince: missedSeq, Retry: true},
			},
		},
	})
	w.noVolumeFor(firefox.ID)
}

// Releasing an assignment clears the previous control's controlSeq so a later
// resync with a missed write cannot mistake the earlier owner's move for a
// move by the new owner (CTRL-06, PRIO-01, PRIO-04, SVC-04, #292).
func TestCTRL06_ReleaseClearsOldControlSeq(t *testing.T) {
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	moved := testSetup()
	moved.Buttons = setup.Buttons
	delete(moved.Assignments, Control{Slider, 2})
	moved.Assignments[Control{Slider, 4}] = "browser"

	w := newWorld(t, setup, State{})
	w.do(DeviceAdded{Device: goxlr}).
		move(Slider, 4, 64).
		move(Slider, 2, MaxValue).
		do(StreamAdded{Stream: firefox, Volume: 1, VolumeKnown: true}).
		press(ButtonS, 8).
		move(Slider, 2, 100)
	w.do(ConfigChanged{moved})
	w.wantVolume(firefox.ID, 0.25)

	// An outside raise to 0.70 during the stall must not be overridden by
	// slider 2's earlier controlSeq.
	w.do(AudioSnapshot{
		Streams:       []Stream{firefox},
		StreamVolumes: map[uint32]float64{firefox.ID: 0.70},
		Devices:       []Device{goxlr},
		Resync: &StreamResync{
			Through:        ^uint64(0),
			ReleaseThrough: ^uint64(0),
			Streams: map[uint32]ResyncStream{
				firefox.ID: {Missed: true, MissedSince: 1, Retry: false},
			},
		},
	})
	w.wantVolume(firefox.ID, 0.25)
	w.release(ButtonS, 8)
	w.wantVolume(firefox.ID, 0.70)
}

// Reassigning a stream whose volume is Apptrol's own talk-over duck to a known
// control re-emits the ducked goal after ReleaseStream so the new owner's
// guard is armed, without raising a lower level or touching a user-set quiet
// level (PRIO-03, INPUT-04, CTRL-06, #292).
func TestPRIO03_ReassignDuringTalkOverRearmsGuard(t *testing.T) {
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	moved := testSetup()
	moved.Buttons = setup.Buttons
	delete(moved.Assignments, Control{Slider, 2})
	moved.Assignments[Control{Slider, 4}] = "browser"

	for _, tt := range []struct {
		name     string
		reassign Event
	}{
		{"config reload", ConfigChanged{moved}},
		{"property change", StreamAdded{Stream: Stream{ID: firefox.ID, AppName: "Discord"}, Volume: 0.25, VolumeKnown: true}},
	} {
		t.Run(tt.name+" re-arms Apptrol duck", func(t *testing.T) {
			w := newWorld(t, setup, State{})
			w.do(DeviceAdded{Device: goxlr}).
				move(Slider, 2, MaxValue).
				move(Slider, 3, 64).
				move(Slider, 4, 64).
				press(ButtonS, 8).
				do(StreamAdded{Stream: firefox, Volume: 1, VolumeKnown: true})
			w.wantVolume(firefox.ID, 0.25)

			w.do(tt.reassign)
			release := slices.Index(w.last, Action(ReleaseStream{StreamID: firefox.ID}))
			rearm := slices.Index(w.last, Action(SetStreamVolume{StreamID: firefox.ID, Volume: 0.25}))
			if release < 0 || rearm <= release {
				t.Fatalf("want ReleaseStream before re-arm SetStreamVolume(0.25): %v", w.last)
			}
		})
	}

	t.Run("property change carrying outside level does not re-arm", func(t *testing.T) {
		w := newWorld(t, setup, State{})
		w.do(DeviceAdded{Device: goxlr}).
			move(Slider, 2, MaxValue).
			move(Slider, 3, 64).
			press(ButtonS, 8).
			do(StreamAdded{Stream: firefox, Volume: 1, VolumeKnown: true})
		w.do(StreamAdded{Stream: Stream{ID: firefox.ID, AppName: "Discord"}, Volume: 0.15, VolumeKnown: true})
		w.noVolumeFor(firefox.ID)
	})

	t.Run("lower Apptrol level during talk-over re-arms without raising", func(t *testing.T) {
		w := newWorld(t, setup, State{})
		w.do(DeviceAdded{Device: goxlr}).
			move(Slider, 2, 13).
			move(Slider, 4, 64).
			press(ButtonS, 8).
			do(StreamAdded{Stream: firefox, Volume: 1, VolumeKnown: true})
		low := Volume(13)
		w.wantVolume(firefox.ID, low)

		w.do(ConfigChanged{moved})
		release := slices.Index(w.last, Action(ReleaseStream{StreamID: firefox.ID}))
		rearm := slices.Index(w.last, Action(SetStreamVolume{StreamID: firefox.ID, Volume: low}))
		if release < 0 || rearm <= release {
			t.Fatalf("want ReleaseStream before non-raising re-arm SetStreamVolume(%v): %v", low, w.last)
		}
	})
}

// A slider move during a stall must still win when talk-over ends even if the
// stream renamed in place while staying on the same target, whether the
// talk-over duck missed or landed (PRIO-01, INPUT-04, SVC-04).
func TestPRIO01_ResyncRenameDuringTalkOverKeepsSliderMove(t *testing.T) {
	for _, tt := range []struct {
		name        string
		serverLevel float64
	}{
		{"missed talk-over duck", Volume(51)},
		{"landed talk-over duck", 0.25},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setup := testSetup()
			setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
			w := newWorld(t, setup, State{})
			w.do(DeviceAdded{Device: goxlr}).
				move(Slider, 2, 51).
				do(StreamAdded{Stream: firefox, Volume: Volume(51), VolumeKnown: true}).
				press(ButtonS, 8).
				move(Slider, 2, MaxValue)

			renamed := firefox
			renamed.AppName = "Browser tab"
			w.do(AudioSnapshot{
				Streams:       []Stream{renamed},
				StreamVolumes: map[uint32]float64{renamed.ID: tt.serverLevel},
				Devices:       []Device{goxlr},
				Resync:        &StreamResync{Through: ^uint64(0), ReleaseThrough: ^uint64(0)},
			})
			w.wantVolume(firefox.ID, 0.25)
			w.release(ButtonS, 8)
			w.wantVolume(firefox.ID, 1)
		})
	}
}

// A same-session resync reapplies mutes without turning an outside mute into
// an Apptrol-owned mute, so a later unassignment leaves the user's mute alone
// (CTRL-06, MUTE-07, SVC-04, #292).
func TestCTRL06_ResyncPreservesOutsideMuteOwnership(t *testing.T) {
	for _, tt := range []struct {
		name   string
		stream Stream
	}{
		{"same identity", firefox},
		{"renamed same target", Stream{ID: firefox.ID, AppName: "Browser tab", Binary: firefox.Binary}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, testSetup(), State{})
			w.do(StreamAdded{Stream: firefox}, StreamMuteChanged{ID: firefox.ID, Muted: true})
			w.do(AudioSnapshot{
				Streams:       []Stream{tt.stream},
				StreamVolumes: map[uint32]float64{firefox.ID: 0.5},
				Resync:        &StreamResync{Through: ^uint64(0), ReleaseThrough: ^uint64(0)},
			})
			reloaded := testSetup()
			delete(reloaded.Assignments, Control{Slider, 2})
			w.do(ConfigChanged{reloaded})
			if !slices.Contains(w.last, Action(ReleaseStream{StreamID: firefox.ID})) {
				t.Fatalf("outside mute turned into owned mute across resync: %v", w.last)
			}
			w.wantMuted(true, firefox.ID)
		})
	}
}
