package mixer

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"testing"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// Microphone column buttons (INPUT-*, ADR 0020). The test layout has the
// microphone on slider 8.

var (
	m8 = LED{Button: ButtonM, Column: 8}
	s8 = LED{Button: ButtonS, Column: 8}
)

// startedWith is started with the given M and S settings.
func startedWith(t *testing.T, buttons map[LED]Button, saved State) *world {
	t.Helper()
	setup := testSetup()
	setup.Buttons = buttons
	w := newWorld(t, setup, saved)
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber}, Devices: []Device{goxlr, webcam}})
	return w
}

func (w *world) micMuted() bool { return w.devMute[goxlr.Name] }

func (w *world) wantMic(muted bool) {
	w.t.Helper()
	if w.micMuted() != muted {
		w.t.Errorf("mic muted = %v, want %v", w.micMuted(), muted)
	}
	if w.led(ButtonM, 8) == muted { // LED-04: M lit while live
		w.t.Errorf("M8 LED = %v with the mic muted = %v", w.led(ButtonM, 8), muted)
	}
}

func (w *world) noticeAttr(msg, key string) any {
	w.t.Helper()
	for _, n := range w.notices {
		if n.Msg != msg {
			continue
		}
		for i := 0; i+1 < len(n.Attrs); i += 2 {
			if n.Attrs[i] == key {
				return n.Attrs[i+1]
			}
		}
	}
	w.t.Errorf("no %q notice with %s in %v", msg, key, w.notices)
	return nil
}

func TestINPUT01_Defaults(t *testing.T) {
	w := started(t)
	if w.m.mode(m8) != ModeMute || w.m.mode(s8) != ModeCough {
		t.Errorf("modes M8, S8 = %v, %v; want mute, cough", w.m.mode(m8), w.m.mode(s8))
	}
	w.press(ButtonM, 8)
	w.wantMic(true) // M toggles, as before
	w.press(ButtonM, 8)
	w.wantMic(false)
	w.press(ButtonR, 8)
	if len(effects(w.last)) != 0 {
		t.Errorf("R on the input column produced %v", w.last)
	}
}

func TestINPUT01_OffDoesNothing(t *testing.T) {
	w := startedWith(t, map[LED]Button{s8: {Mode: ModeOff}}, State{})
	w.press(ButtonS, 8)
	w.release(ButtonS, 8)
	if len(effects(w.last)) != 0 {
		t.Errorf("S in mode off produced %v", w.last)
	}
	w.wantNotice(slog.LevelDebug, "its mode is off")
}

func TestINPUT01_CoughIsOffWithHoldToTalk(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	if w.m.mode(s8) != ModeOff {
		t.Errorf("S8 = %v with hold-to-talk, want off", w.m.mode(s8))
	}
}

func TestINPUT02_CoughMutesWhileHeld(t *testing.T) {
	w := started(t)
	saves := w.saves
	w.press(ButtonS, 8)
	w.wantMic(true)
	w.wantNotice(slog.LevelInfo, "cough on")
	w.release(ButtonS, 8)
	w.wantMic(false)
	w.wantNotice(slog.LevelInfo, "cough off")
	if w.saves != saves {
		t.Error("a cough was saved")
	}
}

func TestINPUT03_HoldToTalkIsLiveOnlyWhileHeld(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.wantMic(true) // from the start
	w.press(ButtonM, 8)
	w.wantMic(false)
	w.wantNotice(slog.LevelInfo, "hold-to-talk live")
	w.release(ButtonM, 8)
	w.wantMic(true)
	w.wantNotice(slog.LevelInfo, "hold-to-talk muted")
}

func TestINPUT03_HoldToTalkDropsTheSavedMute(t *testing.T) {
	saved := State{Muted: map[Control]bool{{Slider, 8}: true}}
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, saved)
	w.press(ButtonM, 8)
	w.wantMic(false)
	if w.m.Snapshot().Muted[Control{Slider, 8}] {
		t.Error("the M mute is still saved")
	}
}

func TestINPUT03_HoldToTalkUndoesOutsideChanges(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: false}) // the desktop's mic key
	w.wantMic(true)
	w.wantNotice(slog.LevelInfo, "hold-to-talk decides")
	w.press(ButtonM, 8)
	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: true})
	w.wantMic(false)
}

func TestINPUT03_HoldToTalkStaysMutedWhenStopping(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.press(ButtonM, 8)
	w.shutdown()
	if !w.micMuted() {
		t.Error("the mic is live after Apptrol stopped")
	}
}

// talkOverWorld: Spotify at 100 %, the browser at 10/127 (below 25 %), the
// game knob at 100 %, Discord never moved; S8 in talk-over mode.
func talkOverWorld(t *testing.T, buttons map[LED]Button) *world {
	t.Helper()
	w := startedWith(t, buttons, State{})
	w.move(Slider, 1, 127).move(Slider, 2, 10).move(Knob, 1, 127)
	return w
}

func TestINPUT04_TalkOverTurnsAppsDownNeverUp(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	w.wantVolume(spotify.ID, 0.25)
	w.wantVolume(steam.ID, 0.25)       // knobs too
	w.wantVolume(firefox.ID, 10.0/127) // below: stays
	w.wantMic(false)                   // inputs are not changed
	if got := w.noticeAttr("talk-over on", logattr.KeyTalkOver); got != DefaultTalkOverVolume {
		t.Errorf("talk-over percent = %v", got)
	}
	w.release(ButtonS, 8)
	w.wantVolume(spotify.ID, 1)
	w.wantVolume(steam.ID, 1)
	w.wantVolume(firefox.ID, 10.0/127)
	w.wantNotice(slog.LevelInfo, "talk-over off")
	if _, set := w.volume(viber.ID); set {
		t.Error("an app on no control was changed")
	}
}

// (INPUT-04, INPUT-06, PRIO-02, ADR 0020)
//
// Two streams of one app turned down elsewhere before talk-over keep their own
// levels: one below the talk-over level is never written on entry or exit, and
// one above it ducks to the talk-over level and returns to what it had before.
func TestINPUT04_TalkOverLeavesAStreamTurnedDownElsewhere(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.do(StreamAdded{Stream: ffTab2}) // a second tab of the browser
	w.move(Slider, 2, 102)            // the browser at 80 %: both its streams
	w.elsewhere(firefox.ID, 0.50)     // above 25 %, below 80 %
	w.elsewhere(ffTab2.ID, 0.10)      // below 25 %
	w.press(ButtonS, 8)
	w.wantVolume(firefox.ID, 0.25) // held down to the talk-over level
	w.wantVolume(ffTab2.ID, 0.10)  // already below it: stays
	w.wantMuted(true, discord.ID)  // unknown position: muted instead
	// The tab is not written on entry: rewriting its level would round it up.
	w.noActionFor(ffTab2.ID)
	w.release(ButtonS, 8)
	w.wantVolume(firefox.ID, 0.50) // returns to its earlier level, not 80 %
	w.wantVolume(ffTab2.ID, 0.10)  // still at 10 %
	w.noActionFor(ffTab2.ID)       // never written on exit either
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// When the user raises a quiet stream outside Apptrol during talk-over, a
// second input lowering the talk-over level ducks it from the user's new level
// and returns to that level afterwards instead of the old one (#291).
func TestINPUT04_OutsideRaiseDuringTalkOverIsKeptWhenSecondInputStarts(t *testing.T) {
	w := twoTalkOverInputs(t, 15)
	w.elsewhere(ffTab2.ID, 0.05)
	w.press(ButtonS, 8) // 25 %: ffTab2 stays at 5 %
	w.wantVolume(ffTab2.ID, 0.05)
	w.noActionFor(ffTab2.ID)
	w.elsewhere(ffTab2.ID, 0.50) // user raises it during talk-over
	w.press(ButtonS, 7)          // 15 %: ducks from 50 %, not 5 %
	w.wantVolume(ffTab2.ID, 0.15)
	w.release(ButtonS, 7) // back to 25 %
	w.wantVolume(ffTab2.ID, 0.25)
	w.release(ButtonS, 8) // returns to the user's 50 %
	w.wantVolume(ffTab2.ID, 0.50)
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// A volume changed outside Apptrol during talk-over is not reverted when
// talk-over ends (#291).
func TestINPUT04_OutsideChangeDuringTalkOverIsNotRevertedOnExit(t *testing.T) {
	for _, outside := range []float64{0.10, 0.50} {
		t.Run(fmt.Sprintf("outside %.0f %%", outside*100), func(t *testing.T) {
			w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
			w.press(ButtonS, 8)
			w.wantVolume(spotify.ID, 0.25)
			w.elsewhere(spotify.ID, outside)
			w.release(ButtonS, 8)
			w.wantVolume(spotify.ID, outside)
			w.noActionFor(spotify.ID)
		})
	}
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// Snapshots carry stream volumes so starting with live talk_over on M, or
// resyncing during talk-over, keeps a quiet stream untouched on both entry and
// exit and returns a ducked stream to its earlier level (#291).
func TestINPUT04_SnapshotAndStartWithLiveTalkOverKeepQuietStream(t *testing.T) {
	t.Run("start with live talk_over M", func(t *testing.T) {
		setup := testSetup()
		setup.Buttons = map[LED]Button{m8: {TalkOver: true}}
		saved := State{Positions: map[Control]int{{Slider, 1}: 102, {Slider, 2}: 102}}
		w := newWorld(t, setup, saved)
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify, firefox},
			StreamVolumes: map[uint32]float64{spotify.ID: 0.10, firefox.ID: 0.50},
			Devices:       []Device{goxlr},
		})
		w.wantVolume(spotify.ID, 0.10)
		w.noVolumeFor(spotify.ID) // PRIO-05 still states mute on a new snapshot
		w.wantVolume(firefox.ID, 0.25)
		w.press(ButtonM, 8) // mute mic: talk-over ends
		w.wantVolume(spotify.ID, 0.10)
		w.noActionFor(spotify.ID)
		w.wantVolume(firefox.ID, 0.50)
	})

	t.Run("resync during talk-over", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.press(ButtonS, 8)
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify},
			StreamVolumes: map[uint32]float64{spotify.ID: 0.10},
			Devices:       []Device{goxlr},
		})
		w.wantVolume(spotify.ID, 0.10)
		w.noVolumeFor(spotify.ID)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.10)
		w.noActionFor(spotify.ID)
	})
}

// (INPUT-04, INPUT-06, PRIO-02, ADR 0020)
//
// New streams carry their volume so a quiet stream appearing during talk-over,
// or an unassigned quiet stream assigned by a reload during talk-over, stays
// untouched. A new stream above talk-over returns to its control's position
// (#291).
func TestINPUT04_NewQuietStreamAndReloadAssignmentDuringTalkOver(t *testing.T) {
	t.Run("reload assigns a quiet unassigned stream", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 4, 102) // unassigned until reload
		quiet := Stream{ID: 99, AppName: "Spare"}
		w.do(StreamAdded{Stream: quiet, Volume: 0.10, VolumeKnown: true})
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
		setup.Assignments[Control{Slider, 4}] = "spare"
		w.do(ConfigChanged{setup})
		w.wantVolume(quiet.ID, 0.10)
		w.noVolumeFor(quiet.ID)
		w.release(ButtonS, 8)
		w.wantVolume(quiet.ID, 0.10)
		w.noActionFor(quiet.ID)
	})

	t.Run("brand-new quiet stream stays quiet", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 2, 102)
		w.press(ButtonS, 8)
		w.do(StreamAdded{Stream: ffTab2, Volume: 0.10, VolumeKnown: true})
		w.wantVolume(ffTab2.ID, 0.10)
		w.noVolumeFor(ffTab2.ID)
		w.release(ButtonS, 8)
		w.wantVolume(ffTab2.ID, 0.10)
		w.noActionFor(ffTab2.ID)
	})

	t.Run("brand-new loud stream returns to its control", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 2, 102)
		w.press(ButtonS, 8)
		w.do(StreamAdded{Stream: ffTab2, Volume: 0.50, VolumeKnown: true})
		w.wantVolume(ffTab2.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(ffTab2.ID, 102.0/127)
	})
}

// (INPUT-04, #291)
//
// Ending talk-over clears the remembered restore volume on every stream,
// including one that is no longer assigned when talk-over ends.
func TestINPUT04_TalkOverEndClearsRestore(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	if !w.m.streams[spotify.ID].restoreSet {
		t.Fatal("spotify should have a pending restore volume during talk-over")
	}
	w.release(ButtonS, 8)
	if w.m.streams[spotify.ID].restoreSet {
		t.Fatal("spotify kept restoreSet after talk-over ended")
	}
}

// (INPUT-04, PRIO-02, #291)
//
// A resync snapshot or in-place stream rename during talk-over keeps the
// pending restore volume while the stream is still at the ducked level, and
// drops it if the server reports a different volume.
func TestINPUT04_ResyncAndRenameDuringTalkOverKeepRestore(t *testing.T) {
	t.Run("resync keeps ducked stream restore", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102)
		w.press(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.25)
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify},
			StreamVolumes: map[uint32]float64{spotify.ID: 0.25},
			Devices:       []Device{goxlr},
		})
		w.wantVolume(spotify.ID, 0.25)
		w.noVolumeFor(spotify.ID)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 102.0/127)
	})

	t.Run("resync keeps control move made during talk-over", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.press(ButtonS, 8)
		w.move(Slider, 1, 64)
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify},
			StreamVolumes: map[uint32]float64{spotify.ID: 0.25},
			Devices:       []Device{goxlr},
		})
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 64.0/127)
	})

	t.Run("resync after outside change uses new level", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102)
		w.press(ButtonS, 8)
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify},
			StreamVolumes: map[uint32]float64{spotify.ID: 0.50},
			Devices:       []Device{goxlr},
		})
		w.wantVolume(spotify.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.50)
	})

	t.Run("in-place rename keeps ducked stream restore", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102)
		w.press(ButtonS, 8)
		renamed := Stream{ID: spotify.ID, AppName: "Spotify Premium"}
		w.do(StreamAdded{Stream: renamed, Volume: 0.25, VolumeKnown: true})
		w.wantVolume(spotify.ID, 0.25)
		w.noVolumeFor(spotify.ID)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 102.0/127)
	})

	t.Run("in-place rename with different volume drops old restore", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102)
		w.press(ButtonS, 8)
		renamed := Stream{ID: spotify.ID, AppName: "Spotify Premium"}
		w.do(StreamAdded{Stream: renamed, Volume: 0.50, VolumeKnown: true})
		w.wantVolume(spotify.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.50)
	})
}

// (INPUT-04, INPUT-06, #291)
//
// Swapping control assignments during talk-over keeps ducked streams returning
// to their earlier level instead of sticking at the talk-over volume.
func TestINPUT04_ReloadSwappingControlsDuringTalkOverKeepsRestore(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.move(Slider, 1, 102).move(Slider, 2, 102)
	w.press(ButtonS, 8)
	w.wantVolume(spotify.ID, 0.25)
	w.wantVolume(firefox.ID, 0.25)
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	setup.Assignments[Control{Slider, 1}] = "browser"
	setup.Assignments[Control{Slider, 2}] = "spotify"
	w.do(ConfigChanged{setup})
	w.release(ButtonS, 8)
	w.wantVolume(spotify.ID, 102.0/127)
	w.wantVolume(firefox.ID, 102.0/127)
}

// (INPUT-04, INPUT-06, #291)
//
// Lowering max_volume or reassigning a stream to a quieter control during
// talk-over never leaves talk-over raising the stream above the new cap or
// control position on release.
func TestINPUT04_ReloadLoweringCapOrControlDuringTalkOverNeverRaises(t *testing.T) {
	t.Run("max_volume lowered below talk-over", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
		t1 := setup.Targets["spotify"]
		t1.MaxVolume = 0.20
		setup.Targets["spotify"] = t1
		w.do(ConfigChanged{setup})
		want := (102.0 / 127) * 0.20
		w.wantVolume(spotify.ID, want)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, want)
	})

	t.Run("max_volume lowered above talk-over", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
		t1 := setup.Targets["spotify"]
		t1.MaxVolume = 0.50
		setup.Targets["spotify"] = t1
		w.do(ConfigChanged{setup})
		w.wantVolume(spotify.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, (102.0/127)*0.50)
	})

	t.Run("reassigned to a quieter control", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 1, 102).move(Slider, 2, 13)
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
		setup.Assignments[Control{Slider, 1}] = "browser"
		setup.Assignments[Control{Slider, 2}] = "spotify"
		w.do(ConfigChanged{setup})
		w.wantVolume(spotify.ID, 13.0/127)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 13.0/127)
	})

	t.Run("unassigned stream at 50 % assigned to a quieter control", func(t *testing.T) {
		w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
		w.move(Slider, 4, 13)
		quiet := Stream{ID: 99, AppName: "Spare"}
		w.do(StreamAdded{Stream: quiet, Volume: 0.50, VolumeKnown: true})
		w.press(ButtonS, 8)
		setup := testSetup()
		setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
		setup.Assignments[Control{Slider, 4}] = "spare"
		w.do(ConfigChanged{setup})
		w.wantVolume(quiet.ID, 13.0/127)
		w.release(ButtonS, 8)
		w.wantVolume(quiet.ID, 13.0/127)
	})
}

// (INPUT-04, INPUT-06, PRIO-02, ADR 0020)
//
// A control moved during talk-over wins over a level changed elsewhere, is held
// down to the talk-over level, and applies when talk-over ends.
func TestINPUT06_ControlMovedDuringTalkOverWinsOverAnOutsideLevel(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.do(StreamAdded{Stream: ffTab2})
	w.move(Slider, 2, 102)
	w.elsewhere(ffTab2.ID, 0.10)
	w.press(ButtonS, 8)
	w.wantVolume(ffTab2.ID, 0.10) // below the talk-over level: stays
	w.move(Slider, 2, 25)         // the user asks for less than the tab has
	w.wantVolume(ffTab2.ID, 25.0/127)
	w.move(Slider, 2, 51) // more, but still held down to the talk-over level
	w.wantVolume(ffTab2.ID, 0.25)
	w.release(ButtonS, 8)
	w.wantVolume(ffTab2.ID, 51.0/127)
}

func TestINPUT04_TalkOverMutesAppsWithUnknownPosition(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	w.wantMuted(true, discord.ID)
	w.wantNotice(slog.LevelInfo, "its control has not been moved yet")
	w.release(ButtonS, 8)
	w.wantMuted(false, discord.ID)
	if _, set := w.volume(discord.ID); set {
		t.Error("Discord's volume was set although its position is unknown")
	}
}

func TestINPUT04_TalkOverKeepsAnMMute(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonM, 3) // Discord muted with M
	w.press(ButtonS, 8)
	w.release(ButtonS, 8)
	w.wantMuted(true, discord.ID)
}

func TestINPUT04_TalkOverFollowsMInMuteMode(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{m8: {TalkOver: true}})
	w.wantVolume(spotify.ID, 0.25) // the mic is live: talk-over is on
	w.press(ButtonM, 8)            // muted
	w.wantVolume(spotify.ID, 1)
	w.press(ButtonM, 8) // live again
	w.wantVolume(spotify.ID, 0.25)
}

func TestINPUT04_TalkOverIsLoggedAtTheStart(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {TalkOver: true}}, State{})
	w.wantNotice(slog.LevelInfo, "talk-over on")
}

func TestINPUT04_TalkOverWithHoldToTalk(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{m8: {Mode: ModeHoldToTalk, TalkOver: true}})
	w.wantVolume(spotify.ID, 1)
	w.press(ButtonM, 8)
	w.wantMic(false)
	w.wantVolume(spotify.ID, 0.25)
	w.release(ButtonM, 8)
	w.wantMic(true)
	w.wantVolume(spotify.ID, 1)
}

func TestINPUT04_CoughDoesNotEndTalkOver(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{m8: {TalkOver: true}})
	w.press(ButtonS, 8) // cough
	w.wantMic(true)
	w.wantVolume(spotify.ID, 0.25)
}

func TestINPUT04_LowestTalkOverVolumeApplies(t *testing.T) {
	setup := testSetup()
	setup.Targets["cam"] = Target{ID: "cam", Name: "Webcam", Kind: Input, Match: []string{"webcam"}, TalkOverVolume: 10}
	setup.Assignments[Control{Slider, 7}] = "cam"
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}, {Button: ButtonS, Column: 7}: {Mode: ModeTalkOver}}
	w := newWorld(t, setup, State{})
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr, webcam}})
	w.move(Slider, 1, 127)
	w.press(ButtonS, 8)
	w.wantVolume(spotify.ID, 0.25)
	w.press(ButtonS, 7)
	w.wantVolume(spotify.ID, 0.10)
	w.release(ButtonS, 7)
	w.wantVolume(spotify.ID, 0.25)
}

// twoTalkOverInputs: the microphone on slider 8 (25 %) and a webcam on slider 7
// with the given talk-over volume, both in talk-over mode. Spotify is at 100 %,
// the browser at 80 %.
func twoTalkOverInputs(t *testing.T, cam int) *world {
	t.Helper()
	setup := testSetup()
	setup.Targets["cam"] = Target{ID: "cam", Name: "Webcam", Kind: Input, Match: []string{"webcam"}, TalkOverVolume: cam}
	setup.Assignments[Control{Slider, 7}] = "cam"
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}, {Button: ButtonS, Column: 7}: {Mode: ModeTalkOver}}
	w := newWorld(t, setup, State{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, ffTab2}, Devices: []Device{goxlr, webcam}})
	w.move(Slider, 1, 127).move(Slider, 2, 102)
	return w
}

// A resync may see an earlier step of a talk-over transition or a user's
// newer adjustment (SVC-04, INPUT-04, INPUT-06, PRIO-02, ADR 0020).
func TestSVC04_TalkOverResync(t *testing.T) {
	start := func(t *testing.T) *world {
		w := twoTalkOverInputs(t, 10)
		w.elsewhere(spotify.ID, 0.50)
		w.press(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.25)
		return w
	}
	snapshot := func(level float64, rs ResyncStream) AudioSnapshot {
		streams := map[uint32]ResyncStream{}
		if rs.Missed || rs.Guarded {
			streams[spotify.ID] = rs
		}
		return AudioSnapshot{
			Streams:       []Stream{spotify},
			StreamVolumes: map[uint32]float64{spotify.ID: level},
			Devices:       []Device{goxlr, webcam},
			Resync:        &StreamResync{Through: ^uint64(0), Streams: streams},
		}
	}
	t.Run("release while stalled", func(t *testing.T) {
		w := start(t)
		w.release(ButtonS, 8)
		w.do(snapshot(0.25, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: true}))
		w.wantVolume(spotify.ID, 0.50)
	})
	t.Run("release already applied", func(t *testing.T) {
		w := start(t)
		w.release(ButtonS, 8)
		w.do(snapshot(0.50, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: true}))
		w.noVolumeFor(spotify.ID)
	})
	t.Run("outside adjustment beats missed release", func(t *testing.T) {
		w := start(t)
		w.release(ButtonS, 8)
		w.do(snapshot(0.07, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: false}))
		w.noVolumeFor(spotify.ID)
		w.press(ButtonS, 8)
		w.noVolumeFor(spotify.ID)
	})
	t.Run("resync loses microphone", func(t *testing.T) {
		w := start(t)
		snap := snapshot(0.25, ResyncStream{}) // the duck succeeded before the stall
		snap.Devices = nil
		w.do(snap)
		w.wantVolume(spotify.ID, 0.50)
	})
	t.Run("outside adjustment matches skipped duck", func(t *testing.T) {
		w := start(t)
		w.do(snapshot(0.25, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: false})) // no duck was sent, the user set 25 %
		w.release(ButtonS, 8)
		w.noVolumeFor(spotify.ID)
	})
	t.Run("missed lower level", func(t *testing.T) {
		w := start(t)
		w.press(ButtonS, 7)
		w.do(snapshot(0.25, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: true}))
		w.wantVolume(spotify.ID, 0.10)
		w.release(ButtonS, 7)
		w.wantVolume(spotify.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.50)
	})
	t.Run("missed higher level", func(t *testing.T) {
		w := start(t)
		w.press(ButtonS, 7)
		first := w.m.volumeSeq
		w.release(ButtonS, 7)
		w.do(snapshot(0.10, ResyncStream{Missed: true, MissedSince: first, Retry: true}))
		w.wantVolume(spotify.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.50)
	})
	t.Run("move during stall", func(t *testing.T) {
		w := start(t)
		w.move(Slider, 1, 13)
		w.do(snapshot(0.25, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: true}))
		w.wantVolume(spotify.ID, 13.0/127)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 13.0/127)
	})
	t.Run("move during stall beats outside level", func(t *testing.T) {
		w := start(t)
		w.move(Slider, 1, 13)
		w.do(snapshot(1.0, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: false}))
		w.wantVolume(spotify.ID, 13.0/127)
		w.release(ButtonS, 8)
		w.noVolumeFor(spotify.ID)
	})
	t.Run("guarded new stream beats restored level during talk-over", func(t *testing.T) {
		w := twoTalkOverInputs(t, 10)
		w.move(Slider, 1, 76) // ~60 %
		w.press(ButtonS, 8)   // talk-over 25 %
		newStream := Stream{ID: 99, AppName: spotify.AppName}
		w.do(StreamAdded{Stream: newStream, Volume: 0.50, VolumeKnown: true})
		w.wantVolume(newStream.ID, 0.25)
		w.do(AudioSnapshot{
			Streams:       []Stream{spotify, newStream},
			StreamVolumes: map[uint32]float64{spotify.ID: 0.25, newStream.ID: 0.80},
			Devices:       []Device{goxlr, webcam},
			Resync:        &StreamResync{Through: ^uint64(0), Streams: map[uint32]ResyncStream{newStream.ID: {Guarded: true}}},
		})
		w.wantVolume(newStream.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(newStream.ID, 76.0/127)
	})
	t.Run("start overtakes queued read", func(t *testing.T) {
		w := start(t)
		snap := snapshot(0.50, ResyncStream{Missed: true, MissedSince: w.m.volumeSeq, Retry: false})
		snap.Resync.Through = 0
		w.do(snap)
		w.noVolumeFor(spotify.ID)
		w.release(ButtonS, 8)
		w.wantVolume(spotify.ID, 0.50)
	})
	t.Run("new stream during stall", func(t *testing.T) {
		w := start(t)
		newStream := Stream{ID: 45, AppName: spotify.AppName}
		snap := snapshot(0.25, ResyncStream{})
		snap.Streams = append(snap.Streams, newStream)
		snap.StreamVolumes[newStream.ID] = 0.45
		w.do(snap)
		w.wantVolume(newStream.ID, 0.25)
		w.release(ButtonS, 8)
		w.wantVolume(newStream.ID, 1)
	})
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// A lower talk-over level is no reason to raise a stream that a desktop turned
// down below it: the tab stays at 5 % when the second input takes over with
// 10 % or 15 % (#291).
func TestINPUT04_LowerTalkOverLevelNeverRaisesAStream(t *testing.T) {
	for _, cam := range []int{10, 15} {
		t.Run(fmt.Sprintf("second input at %d %%", cam), func(t *testing.T) {
			w := twoTalkOverInputs(t, cam)
			w.elsewhere(ffTab2.ID, 0.05) // turned down before talk-over
			w.press(ButtonS, 8)
			w.wantVolume(ffTab2.ID, 0.05)
			w.press(ButtonS, 7) // the lower level takes over
			w.wantVolume(ffTab2.ID, 0.05)
			w.release(ButtonS, 7)
			w.wantVolume(ffTab2.ID, 0.05)
		})
	}
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// Releasing the second input raises the talk-over level back to 25 %: a stream
// ducked further by it comes back to the level it had before talk-over, and one
// that was already below both levels stays where it is (#291).
func TestINPUT04_HigherTalkOverLevelNeverRaisesAStream(t *testing.T) {
	for _, cam := range []int{5, 15} {
		t.Run(fmt.Sprintf("second input at %d %%", cam), func(t *testing.T) {
			w := twoTalkOverInputs(t, cam)
			w.elsewhere(ffTab2.ID, 0.10) // turned down before talk-over
			w.press(ButtonS, 8)          // 25 %: above the tab, which stays
			w.wantVolume(ffTab2.ID, 0.10)
			w.press(ButtonS, 7) // ducks it further, or is still above it
			w.wantVolume(ffTab2.ID, math.Min(0.10, float64(cam)/100))
			w.release(ButtonS, 7) // back to 25 %: still above the tab
			w.wantVolume(ffTab2.ID, 0.10)
		})
	}
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// A level the desktop lowers while talk-over runs is kept, also after a control
// move cleared what the mixer knew: changing the talk-over level does not raise
// it again (#291).
func TestINPUT04_LevelLoweredDuringTalkOverIsKept(t *testing.T) {
	w := twoTalkOverInputs(t, 15)
	w.press(ButtonS, 8)
	// The tab follows its control, still ducked; then it is turned down.
	w.move(Slider, 2, 102)
	w.elsewhere(ffTab2.ID, 0.05)
	w.press(ButtonS, 7) // 15 %: above the tab, which stays
	w.wantVolume(ffTab2.ID, 0.05)
	w.release(ButtonS, 7) // back to 25 %: still above the tab
	w.wantVolume(ffTab2.ID, 0.05)
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// A reload that lowers talk_over_volume is no reason to raise a stream turned
// down below it, while the apps talk-over holds down follow the new level
// (#291).
func TestINPUT04_ReloadLoweringTheLevelNeverRaisesAStream(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.do(StreamAdded{Stream: ffTab2})
	w.move(Slider, 2, 102)
	w.elsewhere(ffTab2.ID, 0.05)
	w.press(ButtonS, 8)
	w.wantVolume(spotify.ID, 0.25)
	w.wantVolume(ffTab2.ID, 0.05)
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	mic := setup.Targets["mic"]
	mic.TalkOverVolume = 10
	setup.Targets["mic"] = mic
	w.do(ConfigChanged{setup})
	// The apps talk-over holds down follow the new level; the tab stays where
	// the desktop left it.
	w.wantVolume(spotify.ID, 0.10)
	w.wantVolume(ffTab2.ID, 0.05)
}

// (INPUT-04, PRIO-02, ADR 0020)
//
// A stream that goes, and a new one that reuses its id, leave the level the
// mixer kept for the old one behind: talk-over must not duck a stream to a
// level it never had (#291).
func TestINPUT04_RemovedAndReusedStreamsForgetTheirLevel(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	w.elsewhere(spotify.ID, 0.05) // turned down while talk-over runs
	w.do(StreamRemoved{ID: spotify.ID})
	w.do(StreamAdded{Stream: spotify}) // the same app again: a new stream
	w.wantVolume(spotify.ID, 0.25)
	w.elsewhere(spotify.ID, 0.05)
	// The same app id reused with a different identity forgets the old level
	// and applies the control's position even when the target is unchanged.
	w.do(StreamAdded{Stream: Stream{ID: spotify.ID, AppName: "Spotify", Binary: "spotify-new"}, Volume: 0.50, VolumeKnown: true})
	w.wantVolume(spotify.ID, 0.25)
	// The id belongs to another app now: the browser's position applies.
	w.do(StreamAdded{Stream: Stream{ID: spotify.ID, AppName: "Vivaldi"}})
	w.wantVolume(spotify.ID, 10.0/127)
}

func TestINPUT05_MMuteAndCoughAreSeparate(t *testing.T) {
	w := started(t)
	w.press(ButtonM, 8)
	w.press(ButtonS, 8)
	w.release(ButtonS, 8)
	w.wantMic(true) // still muted with M
	w.press(ButtonS, 8).press(ButtonM, 8)
	w.wantMic(true) // M unmuted, but still coughing
	w.release(ButtonS, 8)
	w.wantMic(false)
}

func TestINPUT06_ControlMovedDuringTalkOver(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	w.move(Slider, 1, 64)
	w.wantVolume(spotify.ID, 0.25)
	w.move(Slider, 1, 20)
	w.wantVolume(spotify.ID, 20.0/127)
	w.move(Slider, 1, 64)
	w.move(Slider, 3, 100) // Discord's first move ends its talk-over mute
	w.wantMuted(false, discord.ID)
	w.wantVolume(discord.ID, 0.25)
	w.release(ButtonS, 8)
	w.wantVolume(spotify.ID, 64.0/127)
	w.wantVolume(discord.ID, 100.0/127)
}

func TestINPUT06_NewStreamDuringTalkOver(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	w.do(StreamAdded{Stream: ffTab2}) // browser at 10/127: below
	w.wantVolume(ffTab2.ID, 10.0/127)
	spotify2 := Stream{ID: 20, AppName: "Spotify"}
	w.do(StreamAdded{Stream: spotify2})
	w.wantVolume(spotify2.ID, 0.25)
}

func TestINPUT07_ControllerDisconnectEndsHeldStates(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.press(ButtonS, 8)
	w.do(ControllerDisconnected{})
	w.wantVolume(spotify.ID, 1)
	if got := w.noticeAttr("held state ended", logattr.KeyHeldReason); got != "controller_disconnected" {
		t.Errorf("reason = %v", got)
	}
	w.release(ButtonS, 8) // a late release does nothing
	if len(effects(w.last)) != 0 {
		t.Errorf("late release produced %v", w.last)
	}
}

func TestINPUT07_ConfigChangeEndsHeldState(t *testing.T) {
	w := started(t)
	w.press(ButtonS, 8) // cough
	setup := testSetup()
	setup.Buttons = map[LED]Button{s8: {Mode: ModeTalkOver}}
	w.do(ConfigChanged{setup})
	w.wantMic(false)
	if got := w.noticeAttr("held state ended", logattr.KeyHeldReason); got != "config_changed" {
		t.Errorf("reason = %v", got)
	}
}

func TestINPUT07_ConfigChangeKeepsAnUnchangedHeldState(t *testing.T) {
	w := started(t)
	w.press(ButtonS, 8)
	w.do(ConfigChanged{testSetup()})
	w.wantMic(true)
}

func TestINPUT07_StoppingEndsTalkOver(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{m8: {TalkOver: true}})
	w.shutdown()
	w.wantVolume(spotify.ID, 1)
	w.wantMuted(false, discord.ID)
}

func TestINPUT07_HeldStatesAreNotSaved(t *testing.T) {
	w := started(t)
	w.press(ButtonS, 8)
	if w.m.Snapshot().Muted[Control{Slider, 8}] {
		t.Error("a cough was saved as a mute")
	}
}

func TestINPUT08_OtherReleasesDoNothing(t *testing.T) {
	w := started(t)
	w.press(ButtonM, 1)
	for _, b := range []ButtonKind{ButtonS, ButtonM, ButtonR} {
		w.release(b, 1)
		if len(w.last) != 0 {
			t.Errorf("release of %v1 produced %v", b, w.last)
		}
	}
	w.wantMuted(true, spotify.ID)
}

func TestLED04_InputColumnLEDs(t *testing.T) {
	w := startedWith(t, map[LED]Button{s8: {Mode: ModeTalkOver}}, State{})
	w.wantLEDs(8, true, true, true)
	w.press(ButtonM, 8)
	w.wantLEDs(8, true, false, true)
	w = startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.wantLEDs(8, true, false, true) // S and R stay lit in any mode
}

func (w *world) refuseDeviceMute(ev Event) DeviceMuteResult {
	w.t.Helper()
	w.last = nil
	result := DeviceMuteResult{Device: goxlr.Name, Muted: true, Err: errors.New("test server refused the mute")}
	found := false
	for _, a := range w.m.Handle(ev) {
		if a == (SetDeviceMute{Device: result.Device, Muted: result.Muted}) {
			found = true
			continue
		}
		w.apply([]Action{a})
	}
	if !found {
		w.t.Fatal("no microphone mute to refuse")
	}
	w.do(result)
	return result
}

func TestLED04_UnconfirmedMuteShowsTheMicrophoneMayBeLive(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.press(ButtonM, 8)
	w.refuseDeviceMute(ButtonReleased{Button: ButtonM, Column: 8})
	// Each failed attempt leaves M8 lit. Only a confirmation clears it (LED-04, ADR 0049).
	w.wantLEDs(8, true, true, true)
	retry := DeviceMuteRetry{Device: goxlr.Name}
	w.refuseDeviceMute(retry)
	w.wantLEDs(8, true, true, true)
	w.do(retry)
	w.wantMic(true)
	var warned, recovered int
	for _, n := range w.notices {
		switch n.Msg {
		case "microphone mute unconfirmed":
			if n.Level == slog.LevelWarn {
				warned++
			}
		case "microphone mute confirmed":
			if n.Level == slog.LevelInfo {
				recovered++
			}
		}
	}
	if warned != 1 || recovered != 1 {
		t.Errorf("outage notices = %d WARN, %d INFO, want one of each", warned, recovered)
	}
}

func TestINPUT03_StaleMuteResultDoesNotScheduleAWrite(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.press(ButtonM, 8)
	stale := w.refuseDeviceMute(ButtonReleased{Button: ButtonM, Column: 8})
	// A new press changes the wish before any old retry can run (INPUT-03, ADR 0049).
	w.press(ButtonM, 8)
	w.do(stale)
	if len(w.last) != 0 {
		t.Errorf("stale result produced %v", w.last)
	}
	w.do(DeviceMuteRetry{Device: goxlr.Name})
	for _, a := range w.last {
		if _, ok := a.(SetDeviceMute); ok {
			t.Errorf("stale retry wrote %v", a)
		}
	}
	w.wantMic(false)
}

func TestINPUT09_AnOldMuteRetryDoesNotSurviveOwnershipOrModeChanges(t *testing.T) {
	for _, change := range []string{"released", "removed", "mode", "snapshot"} {
		t.Run(change, func(t *testing.T) {
			setup := testSetup()
			setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
			w := newWorld(t, setup, State{})
			w.do(ControllerConnected{}, AudioSnapshot{Devices: []Device{goxlr}})
			w.press(ButtonM, 8)
			w.refuseDeviceMute(ButtonReleased{Button: ButtonM, Column: 8})
			if !w.led(ButtonM, 8) {
				t.Error("failed mute should leave M8 lit before ownership changes")
			}
			// A stale retry must follow current ownership and mode (INPUT-09, ADR 0049).
			switch change {
			case "released":
				delete(setup.Assignments, Control{Kind: Slider, Column: 8})
				w.do(ConfigChanged{Setup: setup})
			case "removed":
				w.do(DeviceRemoved{Name: goxlr.Name})
			case "mode":
				w.do(ConfigChanged{Setup: testSetup()})
			case "snapshot":
				w.do(AudioSnapshot{})
			}
			w.do(DeviceMuteRetry{Device: goxlr.Name})
			for _, a := range w.last {
				if _, ok := a.(SetDeviceMute); ok {
					t.Errorf("retry after %s wrote %v", change, a)
				}
			}
		})
	}
}

func TestINPUT09_MovingAKnobInputEndsItsOldMuteRetry(t *testing.T) {
	setup := testSetup()
	delete(setup.Assignments, Control{Slider, 8})
	setup.Assignments[Control{Knob, 8}] = "mic"
	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{}, AudioSnapshot{Devices: []Device{goxlr}})
	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: true}) // muted outside Apptrol (MUTE-07)
	w.do(DeviceMuteUnconfirmed{Device: goxlr.Name, Err: errors.New("test server refused the mute")})
	// The input moves from its knob to a hold-to-talk slider: a new request,
	// not the old backoff (INPUT-09, ADR 0049).
	moved := testSetup()
	moved.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
	w.do(ConfigChanged{Setup: moved})
	var canceled, wrote bool
	for _, a := range w.last {
		switch a {
		case CancelDeviceMuteRetry{Device: goxlr.Name}:
			canceled = true
		case SetDeviceMute{Device: goxlr.Name, Muted: true}:
			wrote = true
		}
	}
	if !canceled || !wrote {
		t.Errorf("after moving the input: retry canceled=%v, mute written=%v; actions %v", canceled, wrote, w.last)
	}
}

func TestINPUT03_ShutdownAsksAgainForAnUnconfirmedUserMute(t *testing.T) {
	w := startedWith(t, nil, State{})
	w.refuseDeviceMute(ButtonPressed{Button: ButtonM, Column: 8})
	// The user muted the input and the server refused; stopping must not
	// leave that in silence (INPUT-03, SVC-07, ADR 0049).
	found := false
	for _, a := range w.m.Shutdown() {
		if a == (SetDeviceMute{Device: goxlr.Name, Muted: true}) {
			found = true
		}
	}
	if !found {
		t.Error("shutdown did not ask again for the unconfirmed microphone mute")
	}
}

func TestINPUT07_ShutdownDuringARefusedCoughOnlyUnmutes(t *testing.T) {
	w := startedWith(t, nil, State{})
	w.refuseDeviceMute(ButtonPressed{Button: ButtonS, Column: 8}) // cough held, its mute refused
	// Stopping ends the cough, so the input wants to be live: one unmute, no
	// last mute request before it (INPUT-07, SVC-07, ADR 0049).
	var writes []bool
	for _, a := range w.m.Shutdown() {
		if d, ok := a.(SetDeviceMute); ok && d.Device == goxlr.Name {
			writes = append(writes, d.Muted)
		}
	}
	if len(writes) != 1 || writes[0] {
		t.Errorf("microphone writes at shutdown = %v, want one unmute", writes)
	}
}
