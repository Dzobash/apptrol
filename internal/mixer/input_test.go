package mixer

import (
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
	w.wantNotice(slog.LevelInfo, "stays muted while Apptrol is stopped")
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
// A stream turned down elsewhere is not raised when talk-over starts: the
// control's position says 80 %, but one tab of the app is at 10 %.
func TestINPUT04_TalkOverLeavesAStreamTurnedDownElsewhere(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.do(StreamAdded{ffTab2})    // a second tab of the browser
	w.move(Slider, 2, 102)       // the browser at 80 %: both its streams
	w.elsewhere(ffTab2.ID, 0.10) // the desktop turns one tab down
	w.press(ButtonS, 8)
	w.wantVolume(firefox.ID, 0.25) // held down to the talk-over level
	w.wantVolume(ffTab2.ID, 0.10)  // already below it: stays
	w.wantMuted(true, discord.ID)  // unknown position: muted instead
	// The tab is not written again: rewriting its level would round it up.
	w.noActionFor(ffTab2.ID)
	w.release(ButtonS, 8)
	w.wantVolume(firefox.ID, 102.0/127) // back to the control's position
	w.wantVolume(ffTab2.ID, 102.0/127)
}

// (INPUT-04, INPUT-06, PRIO-02, ADR 0020)
//
// A control moved during talk-over wins over a level changed elsewhere, is held
// down to the talk-over level, and applies when talk-over ends.
func TestINPUT06_ControlMovedDuringTalkOverWinsOverAnOutsideLevel(t *testing.T) {
	w := talkOverWorld(t, map[LED]Button{s8: {Mode: ModeTalkOver}})
	w.do(StreamAdded{ffTab2})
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
	w.do(StreamAdded{ffTab2})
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
	w.do(StreamAdded{spotify}) // the same app again: a new stream
	w.wantVolume(spotify.ID, 0.25)
	w.elsewhere(spotify.ID, 0.05)
	// The id belongs to another app now: the browser's position applies.
	w.do(StreamAdded{Stream{ID: spotify.ID, AppName: "Vivaldi"}})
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
	w.do(StreamAdded{ffTab2}) // browser at 10/127: below
	w.wantVolume(ffTab2.ID, 10.0/127)
	spotify2 := Stream{ID: 20, AppName: "Spotify"}
	w.do(StreamAdded{spotify2})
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
