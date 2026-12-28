package mixer

import (
	"log/slog"
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// The outcomes that the mixer reports for the on-screen display (OSD-11, ADR 0052).

// shows returns what the events since the last call reported, without the parts that
// only the log needs.
func (w *world) shows() []Feedback {
	got := w.feedback
	w.feedback = nil
	for i := range got {
		got[i].Layout, got[i].Control, got[i].TargetID, got[i].Type = "", "", "", ""
	}
	return got
}

func (w *world) wantShown(what string, want ...Feedback) {
	w.t.Helper()
	if got := w.shows(); len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		w.t.Errorf("%s: reported %+v, want %+v", what, got, want)
	}
}

func TestOSD13_AMovedControlReportsItsLevel(t *testing.T) {
	setup := testSetup()
	setup.Layout = "work"
	boosted := setup.Targets["spotify"]
	boosted.MaxVolume = 1.5
	setup.Targets["spotify"] = boosted
	w := newWorld(t, setup, State{})
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	w.move(Slider, 1, 127)
	want := Feedback{Kind: FeedbackVolume, Layout: "work", Control: Control{Slider, 1}.String(), TargetID: "spotify",
		Name: "Spotify", Type: "app", Percent: 150}
	if len(w.feedback) != 1 || w.feedback[0] != want {
		t.Errorf("reported %+v, want %+v", w.feedback, want)
	}
	w.shows()
	w.move(Slider, 1, 0)
	w.wantShown("0 % is a level, not a mute (OSD-14)", Feedback{Kind: FeedbackVolume, Name: "Spotify"})
	w.move(Slider, 8, 127)
	w.wantShown("the microphone", Feedback{Kind: FeedbackVolume, Name: "Microphone", Percent: 100})
	w.move(Slider, 5, 127)
	w.wantShown("a control without a target")
	w.do(DeviceRemoved{Name: goxlr.Name})
	w.move(Slider, 8, 10)
	w.wantShown("a microphone that is not there")
}

func TestOSD12_MutesReportTheResultingState(t *testing.T) {
	w := started(t)
	w.shows()
	w.press(ButtonM, 1)
	w.wantShown("M", Feedback{Kind: FeedbackMute, Button: "M1", Name: "Spotify", Muted: true, Confirmed: true})
	w.press(ButtonM, 1)
	w.wantShown("M again", Feedback{Kind: FeedbackMute, Button: "M1", Name: "Spotify", Confirmed: true})
	w.press(ButtonM, 8)
	w.wantShown("a microphone is never confirmed (OSD-15)",
		Feedback{Kind: FeedbackMute, Button: "M8", Name: "Microphone", Muted: true})
	w.press(ButtonM, 5)
	w.press(ButtonS, 5)
	w.press(ButtonR, 5)
	w.wantShown("buttons without a function")

	// MUTE-07: also what is done outside Apptrol, and solo decides over it.
	w.do(StreamMuteChanged{ID: spotify.ID, Muted: true})
	w.wantShown("outside mute", Feedback{Kind: FeedbackMute, Name: "Spotify", Muted: true, Confirmed: true})
	w.do(StreamMuteChanged{ID: spotify.ID, Muted: false})
	w.wantShown("outside unmute", Feedback{Kind: FeedbackMute, Name: "Spotify", Confirmed: true})
	w.press(ButtonS, 2)
	w.wantShown("solo", Feedback{Kind: FeedbackSolo, Button: "S2", Name: "Browser", On: true})
	w.do(StreamMuteChanged{ID: spotify.ID, Muted: false})
	w.wantShown("outside unmute while solo silences the app",
		Feedback{Kind: FeedbackMute, Name: "Spotify", Muted: true, Confirmed: true})
	w.press(ButtonS, 1)
	w.wantShown("solo moved", Feedback{Kind: FeedbackSolo, Button: "S1", Name: "Spotify", On: true})
	w.press(ButtonS, 1)
	w.wantShown("solo off", Feedback{Kind: FeedbackSolo, Button: "S1", Name: "Spotify"})

	w.do(AudioLost{})
	w.press(ButtonM, 1)
	w.wantShown("without the audio server", Feedback{Kind: FeedbackMute, Button: "M1", Name: "Spotify", Muted: true})
}

func TestOSD12_AnOutputsMuteNeedsItsDevice(t *testing.T) {
	w := newWorld(t, outputSetup(), State{})
	w.do(AudioSnapshot{})
	var c Control
	for ctl, id := range w.m.setup.Assignments {
		if w.m.setup.Targets[id].Kind == Output && ctl.Kind == Slider {
			c = ctl
		}
	}
	w.shows()
	w.press(ButtonM, c.Column)
	if got := w.shows(); len(got) != 1 || !got[0].Muted || got[0].Confirmed {
		t.Errorf("without the device: reported %+v, want one unconfirmed mute", got)
	}
}

func TestOSD12_HeldMicrophoneButtons(t *testing.T) {
	held := func(b LED, muted bool) Feedback {
		return Feedback{Kind: FeedbackHeld, Button: b.String(), Name: "Microphone", Muted: muted}
	}
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.shows()
	w.press(ButtonM, 8)
	w.wantShown("hold-to-talk pressed", held(m8, false))
	w.press(ButtonM, 8)
	w.wantShown("a repeated press")
	w.release(ButtonM, 8)
	w.wantShown("hold-to-talk released", held(m8, true))

	w = started(t)
	w.shows()
	w.press(ButtonS, 8)
	w.wantShown("cough", held(s8, true))
	w.release(ButtonS, 8)
	w.wantShown("cough over", held(s8, false))

	w = startedWith(t, map[LED]Button{s8: {Mode: ModeTalkOver}}, State{})
	w.shows()
	w.press(ButtonS, 8)
	w.wantShown("talk-over", Feedback{Kind: FeedbackTalkOver, Button: "S8", Name: "Microphone", On: true})
	w.release(ButtonS, 8)
	w.wantShown("talk-over off", Feedback{Kind: FeedbackTalkOver, Button: "S8", Name: "Microphone"})
}

// Every read that shows a microphone live is passed on, also one that hold-to-talk
// undoes and one that says nothing new to the mixer.
func TestOSD15_ALiveReadIsPassedOn(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.shows()
	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: false})
	w.wantShown("an undone change")
	if !reflect.DeepEqual(w.live, []string{"mic"}) {
		t.Errorf("live = %v, want mic", w.live)
	}
	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: true})
	w.do(DeviceMuteChanged{Name: webcam.Name, Muted: false}) // no control's microphone
	if len(w.live) != 1 {
		t.Errorf("live = %v, want one", w.live)
	}
}

func TestOSD12_PlayersShowWhatTheyReport(t *testing.T) {
	w := started(t)
	sp, other := player("spotify", "Spotify", "spotify"), player("other", "Some title", "")
	sp.Status, other.Status = StatusPlaying, "Stopped"
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	w.press(ButtonR, 1)
	w.wantShown("a command alone says nothing")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.wantShown("paused", Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying})
	w.wantShown("a change nobody asked Apptrol for")

	w.key(Play)
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: "Stopped"})
	w.wantShown("stopped is neither of the two")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying})
	w.wantShown("the first report of either, whatever was asked",
		Feedback{Kind: FeedbackPlayer, Button: Play.String(), Name: "Spotify", On: true})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.wantShown("the wait is over")

	w.key(FastForward)
	w.wantShown("next", Feedback{Kind: FeedbackCommand, Button: FastForward.String(), Name: "Spotify", Command: CommandNext})

	// A player on no control has no configured name, and its own is never used.
	w.do(PlayerSnapshot{Players: []Player{other}})
	w.key(Play)
	w.do(PlayerStatusChanged{BusName: other.BusName, Status: StatusPlaying})
	w.wantShown("no target", Feedback{Kind: FeedbackPlayer, Button: Play.String(), On: true})
	w.do(PlayerSnapshot{})
	w.key(Play)
	w.wantShown("no player")
}

func TestOSD11_BlockedPressesAreReported(t *testing.T) {
	blocked := Feedback{Kind: FeedbackLauncherBlocked, Button: LED{Transport: Record}.String()}
	for _, screen := range []ScreenState{ScreenLocked, ScreenInactive, ScreenUnknown} {
		w := newWorld(t, launchSetup(), State{}).do(ScreenChanged{State: screen})
		w.key(Record)
		w.wantShown("launcher, screen "+string(screen), blocked)
	}
	w := newWorld(t, launchSetup(), State{}).unlocked()
	w.key(Record)
	w.wantShown("a launch is the launcher's to report (OSD-07)")

	w = started(t)
	w.do(ScreenChanged{State: ScreenInactive})
	w.shows()
	w.key(Stop)
	w.press(ButtonR, 1)
	w.wantShown("media buttons while not in front", Feedback{Kind: FeedbackMediaBlocked, Button: Stop.String()},
		Feedback{Kind: FeedbackMediaBlocked, Button: "R1", Name: "Spotify"})
}

// Nothing the user did not do is reported: not the start, a reload or stopping.
func TestOSD11_OnlyOutcomesOfAPressAreReported(t *testing.T) {
	w := newWorld(t, testSetup(), State{Muted: map[Control]bool{{Slider, 1}: true}, Solo: 2})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, discord}, Devices: []Device{goxlr}})
	w.do(ConfigChanged{Setup: testSetup()})
	w.do(StreamAdded{Stream: steam})
	w.do(ControllerDisconnected{})
	w.wantShown("start, reload, new stream, unplugged")
	for _, a := range w.m.Shutdown() {
		if _, ok := a.(Feedback); ok {
			t.Errorf("stopping reported %+v", a)
		}
	}
}

func shownMute(button, name string, confirmed bool) Feedback {
	return Feedback{Kind: FeedbackMute, Button: button, Name: name, Muted: true, Confirmed: confirmed}
}

// Without anything on the audio server that could be muted, "muted" would claim too
// much, and "unmuted" or "live" too.
func TestOSD12_WhatIsNotThereIsNeverCalledMutedOrLive(t *testing.T) {
	w := newWorld(t, outputSetup(), State{})
	w.do(AudioSnapshot{})
	w.shows()
	w.press(ButtonM, 1)
	w.wantShown("an app without streams, muted", shownMute("M1", "Spotify", false))
	w.press(ButtonM, 1)
	w.wantShown("an app without streams, unmuted")
	w.press(ButtonM, 7)
	w.wantShown("an absent output, muted", shownMute("M7", "Speakers", false))
	w.press(ButtonM, 7)
	w.wantShown("an absent output, unmuted")
	w.press(ButtonM, 8)
	w.wantShown("an absent microphone, muted", shownMute("M8", "Microphone", false))
	w.press(ButtonM, 8)
	w.wantShown("an absent microphone, live")
	w.press(ButtonS, 8)
	w.wantShown("cough without the microphone",
		Feedback{Kind: FeedbackHeld, Button: "S8", Name: "Microphone", Muted: true})
	w.release(ButtonS, 8)
	w.wantShown("cough over without the microphone")

	w = newWorld(t, func() Setup {
		s := testSetup()
		s.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk}}
		return s
	}(), State{})
	w.do(AudioSnapshot{})
	w.shows()
	w.press(ButtonM, 8)
	w.wantShown("hold-to-talk without the microphone")
	w.release(ButtonM, 8)
	w.wantShown("hold-to-talk over", Feedback{Kind: FeedbackHeld, Button: "M8", Name: "Microphone", Muted: true})
}

// Under solo, M changes only what the app will be after it: nothing is written, so the
// mixer must remember that the last write failed.
func TestOSD12_ARefusedMuteIsNotCalledDoneLater(t *testing.T) {
	w := started(t)
	w.press(ButtonS, 2) // mutes Spotify
	w.do(ActionFailed{Action: SetStreamMute{StreamID: spotify.ID, Muted: true}})
	w.shows()
	w.press(ButtonM, 1)
	if len(w.last) == 0 || w.wrote() {
		t.Fatalf("M under solo: %+v, want no write", w.last)
	}
	w.wantShown("a later M", shownMute("M1", "Spotify", false))
	w.do(StreamMuteChanged{ID: spotify.ID, Muted: true})
	w.press(ButtonM, 1)
	w.wantShown("after a read that shows it muted", shownMute("M1", "Spotify", true))

	// A new write is a new chance, and a late refusal of the one before says nothing.
	w = started(t)
	w.press(ButtonM, 1)
	w.do(ActionFailed{Action: SetStreamMute{StreamID: spotify.ID, Muted: true}})
	w.press(ButtonM, 1)
	w.do(ActionFailed{Action: SetStreamMute{StreamID: spotify.ID, Muted: true}})
	w.shows()
	w.press(ButtonM, 1)
	w.wantShown("written again", shownMute("M1", "Spotify", true))

	// One refused stream is enough: the app can still be heard.
	w = newWorld(t, testSetup(), State{})
	w.do(AudioSnapshot{Streams: []Stream{firefox, ffTab2, spotify}})
	w.press(ButtonS, 1)
	w.do(ActionFailed{Action: SetStreamMute{StreamID: ffTab2.ID, Muted: true}})
	w.shows()
	w.press(ButtonM, 2)
	w.wantShown("one of two streams refused", shownMute("M2", "Browser", false))
	w.do(StreamRemoved{ID: ffTab2.ID})
	w.press(ButtonM, 2)
	w.wantShown("the refused stream is gone", shownMute("M2", "Browser", true))
}

// wrote reports whether the last event changed a mute.
func (w *world) wrote() bool {
	for _, a := range w.last {
		switch a.(type) {
		case SetStreamMute, SetDeviceMute, SetOutputMute:
			return true
		}
	}
	return false
}

func TestOSD12_ARefusedDeviceMuteIsNotSettled(t *testing.T) {
	w := outputWorld(t, outputSetup())
	settled := func(what string, id string, want bool) {
		t.Helper()
		if got := w.m.muteSettled(id); got != want {
			t.Errorf("%s: %s settled = %v, want %v", what, id, got, want)
		}
	}
	w.press(ButtonM, 7)
	w.press(ButtonM, 8)
	settled("taken", "main", true)
	settled("taken", "mic", true)
	w.do(ActionFailed{Action: SetOutputMute{Device: speakers.Name, Muted: true}})
	w.do(ActionFailed{Action: SetDeviceMute{Device: goxlr.Name, Muted: true}})
	settled("refused", "main", false)
	settled("refused", "mic", false)
	w.do(OutputMuteChanged{Name: speakers.Name, Muted: true})
	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: true})
	settled("read", "main", true)
	settled("read", "mic", true)
	w.do(ActionFailed{Action: SetOutputMute{Device: speakers.Name, Muted: true}})
	w.do(ActionFailed{Action: SetDeviceMute{Device: goxlr.Name, Muted: true}})
	w.press(ButtonM, 7)
	w.press(ButtonM, 8)
	settled("written again", "main", true)
	settled("written again", "mic", true)
}

func TestOSD13_TalkOverShowsTheAppliedLevel(t *testing.T) {
	w := startedWith(t, map[LED]Button{s8: {Mode: ModeTalkOver}}, State{})
	w.press(ButtonS, 8)
	w.shows()
	w.move(Slider, 1, 127)
	w.wantShown("over the talk-over volume",
		Feedback{Kind: FeedbackVolume, Name: "Spotify", Percent: DefaultTalkOverVolume})
	if got := w.streamVol[spotify.ID]; got != DefaultTalkOverVolume/100.0 {
		t.Errorf("volume = %v, want what the screen says", got)
	}
	w.move(Slider, 1, 0)
	w.wantShown("below it", Feedback{Kind: FeedbackVolume, Name: "Spotify"})
	w.move(Slider, 8, 127)
	w.wantShown("the microphone itself", Feedback{Kind: FeedbackVolume, Name: "Microphone", Percent: 100})
	w.release(ButtonS, 8)
	w.shows()
	w.move(Slider, 1, 127)
	w.wantShown("talk-over off", Feedback{Kind: FeedbackVolume, Name: "Spotify", Percent: 100})
}

// A state that comes after the wait has ended is no answer to the press.
func TestOSD12_TheWaitForAPlayersAnswerEnds(t *testing.T) {
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection, sp.BusSession = ":1.7", 3
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, BusSession: sp.BusSession, Command: CommandPause}
	next := pause
	next.Command = CommandNext
	paused := Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"}
	for _, tc := range []struct {
		name string
		do   func(w *world)
		want []Feedback
	}{
		{"nothing happens", func(*world) {}, []Feedback{paused}},
		{"not sent", func(w *world) { w.do(ActionFailed{Action: pause}) }, nil},
		{"another command not sent", func(w *world) { w.do(ActionFailed{Action: next}) }, []Feedback{paused}},
		{"no answer in time", func(w *world) { w.do(Elapsed(w.answers[0])) }, nil},
		{"the bus goes", func(w *world) {
			w.do(DesktopDisconnected{})
			w.do(PlayerSnapshot{Players: []Player{sp}})
		}, nil},
		{"the player goes", func(w *world) {
			w.do(PlayerRemoved{BusName: sp.BusName})
			w.do(PlayerAdded{Player: sp})
		}, nil},
		{"a reload", func(w *world) { w.do(ConfigChanged{Setup: testSetup()}) }, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := started(t)
			w.do(PlayerSnapshot{Players: []Player{sp}})
			w.press(ButtonR, 1)
			if len(w.answers) != 1 {
				t.Fatalf("waits = %+v, want one", w.answers)
			}
			w.shows()
			tc.do(w)
			w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
			w.wantShown("then the player pauses", tc.want...)
		})
	}

	// The timer of an older press never ends the wait of a newer one.
	w := started(t)
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.press(ButtonR, 1)
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.press(ButtonR, 1)
	w.shows()
	w.do(Elapsed(w.answers[0]))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying})
	w.wantShown("the old timer elapsed", Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify", On: true})
}

// A blocked R belongs to a control: the log keeps it, and the display's own record too.
func TestOSD30_ABlockedRKeepsItsControl(t *testing.T) {
	setup := launchSetup()
	setup.Layout = "work"
	for _, tc := range []struct {
		state     ScreenState
		col       int
		id, name  string
		wantKind  FeedbackKind
		wantLevel slog.Level
	}{
		{ScreenInactive, 1, "spotify", "Spotify", FeedbackMediaBlocked, slog.LevelWarn},
		{ScreenLocked, 3, "discord", "Discord", FeedbackLauncherBlocked, slog.LevelWarn},
		{ScreenUnknown, 3, "discord", "Discord", FeedbackLauncherBlocked, slog.LevelInfo},
	} {
		w := newWorld(t, setup, State{}).do(ScreenChanged{State: tc.state})
		w.press(ButtonR, tc.col)
		control := Control{Slider, tc.col}.String()
		want := Feedback{Kind: tc.wantKind, Layout: "work", Control: control, TargetID: tc.id, Name: tc.name,
			Type: "app", Button: LED{Button: ButtonR, Column: tc.col}.String()}
		if len(w.feedback) != 1 || w.feedback[0] != want {
			t.Errorf("screen %s: reported %+v, want %+v", tc.state, w.feedback, want)
		}
		got := noticesOf(w.last)
		attrs := []any{logattr.KeyLayout, "work", logattr.KeyControl, control, logattr.KeyAppID, tc.id,
			logattr.KeyApp, tc.name, logattr.KeyAppType, "app", logattr.KeyButton, want.Button}
		if len(got) != 1 || got[0].Level != tc.wantLevel || len(got[0].Attrs) < len(attrs) ||
			!reflect.DeepEqual(got[0].Attrs[:len(attrs)], attrs) {
			t.Errorf("screen %s: logged %v, want %v first", tc.state, got, attrs)
		}
	}
}

// A button of a column without an assignment still has its layout and control (LOG-14).
func TestOSD30_AnUnassignedColumnKeepsItsControl(t *testing.T) {
	setup := launchSetup()
	setup.Layout = "work"
	c := Control{Slider, 3}
	setup.Assignments = maps.Clone(setup.Assignments)
	delete(setup.Assignments, c)
	b := LED{Button: ButtonR, Column: 3}
	want := Feedback{Layout: "work", Control: c.String(), Button: b.String()}
	m := New(setup, State{})
	if got := m.About(b); got != want {
		t.Errorf("about %s: %+v, want %+v", b, got, want)
	}
	if got, want := m.About(LED{Transport: Record}), (Feedback{Button: LED{Transport: Record}.String()}); got != want {
		t.Errorf("a button of no column: %+v, want %+v", got, want)
	}
}

// What waits to be sent is dropped when it is not true any more, whatever made it untrue;
// and it stays while it is true.
func TestOSD12_AnOutcomeEndsWhenItIsNotTrueAnyMore(t *testing.T) {
	sp := player("spotify", "Spotify", "spotify")
	hold := map[LED]Button{m8: {Mode: ModeHoldToTalk}, s8: {Mode: ModeTalkOver}}
	moved := func(w *world) { w.move(Slider, 1, 127) }
	muted := func(w *world) { w.press(ButtonM, 1) }
	talk := func(w *world) { w.press(ButtonM, 8) }
	for _, tc := range []struct {
		name      string
		tell, end func(w *world)
		over      bool
	}{
		{"mute, unmuted again without streams", func(w *world) { w.do(StreamRemoved{ID: spotify.ID}); muted(w) }, muted, true},
		{"mute, unmuted outside", muted, func(w *world) { w.do(StreamMuteChanged{ID: spotify.ID}) }, true},
		{"mute, the app ends", muted, func(w *world) { w.do(StreamRemoved{ID: spotify.ID}) }, true},
		{"mute, the server goes", muted, func(w *world) { w.do(AudioLost{}) }, true},
		{"mute, another app is soloed", muted, func(w *world) { w.press(ButtonS, 2) }, false},
		{"mute under solo, unmuted outside", func(w *world) { w.press(ButtonS, 2); muted(w) },
			func(w *world) { w.do(StreamMuteChanged{ID: spotify.ID, Muted: false}) }, true},
		{"unmute, another app is soloed", func(w *world) { muted(w); muted(w) }, func(w *world) { w.press(ButtonS, 2) }, true},
		{"live, the controller goes", talk, func(w *world) { w.do(ControllerDisconnected{}) }, true},
		{"live, the microphone goes", talk, func(w *world) { w.do(DeviceRemoved{Name: goxlr.Name}) }, true},
		{"live, muted outside", talk, func(w *world) { w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: true}) }, true},
		{"talk-over, the controller goes", func(w *world) { w.press(ButtonS, 8) },
			func(w *world) { w.do(ControllerDisconnected{}) }, true},
		{"solo, a reload", func(w *world) { w.press(ButtonS, 1) }, func(w *world) { w.do(ConfigChanged{Setup: testSetup()}) }, true},
		{"volume, talk-over starts", moved, func(w *world) { w.press(ButtonS, 8) }, true},
		{"volume, talk-over ends", func(w *world) { w.press(ButtonS, 8); moved(w) }, func(w *world) { w.release(ButtonS, 8) }, true},
		{"volume, changed outside", moved, func(w *world) { w.do(StreamVolumeChanged{ID: spotify.ID, Volume: 0.4}) }, true},
		{"volume, the app ends", moved, func(w *world) { w.do(StreamRemoved{ID: spotify.ID}) }, false},
		{"volume, the microphone goes", func(w *world) { w.move(Slider, 8, 127) },
			func(w *world) { w.do(DeviceRemoved{Name: goxlr.Name}) }, true},
		{"playing, then paused elsewhere", func(w *world) {
			w.do(PlayerSnapshot{Players: []Player{sp}})
			w.key(Play)
			w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
		}, func(w *world) { w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying}) }, true},
		{"playing, then the player goes", func(w *world) {
			w.do(PlayerSnapshot{Players: []Player{sp}})
			w.key(Play)
			w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
		}, func(w *world) { w.do(PlayerRemoved{BusName: sp.BusName}) }, true},
		{"next, then the player goes", func(w *world) { w.do(PlayerSnapshot{Players: []Player{sp}}); w.key(FastForward) },
			func(w *world) { w.do(PlayerRemoved{BusName: sp.BusName}) }, false},
		{"a blocked launcher, then unlocked", func(w *world) { w.do(ScreenChanged{State: ScreenLocked}); w.key(Record) },
			func(w *world) { w.unlocked() }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup := launchSetup()
			setup.Buttons = hold
			w := newWorld(t, setup, State{})
			w.do(AudioSnapshot{Streams: []Stream{spotify, firefox}, Devices: []Device{goxlr}})
			w.unlocked()
			sp.Status = StatusPlaying
			tc.tell(w)
			if w.queued == nil {
				t.Fatalf("nothing told: %+v", w.last)
			}
			tc.end(w)
			if over := w.m.OutcomeOver(); over != tc.over {
				t.Errorf("over = %v, want %v", over, tc.over)
			}
			w.do(ScreenChanged{State: ScreenUnlocked})
			if w.m.OutcomeOver() {
				t.Error("over a second time")
			}
		})
	}
}

// Only a failure of what the outcome is about counts, and a stream that ended is none.
func TestOSD12_OnlyItsOwnFailuresChangeAnOutcome(t *testing.T) {
	stream := func(id uint32, muted bool) Action { return SetStreamMute{StreamID: id, Muted: muted} }
	mute, unmute := shownMute("M2", "Browser", true), Feedback{Kind: FeedbackMute, Button: "M2", Name: "Browser", Confirmed: true}
	volume := Feedback{Kind: FeedbackVolume, Name: "Browser", Percent: 100}
	live := Feedback{Kind: FeedbackHeld, Button: "M8", Name: "Microphone"}
	m := func(w *world) { w.press(ButtonM, 2) }
	again := func(w *world) { m(w); m(w) }
	move := func(w *world) { w.move(Slider, 2, 127) }
	talk := func(w *world) { w.press(ButtonM, 8) }
	for _, tc := range []struct {
		name string
		tell func(w *world)
		fail []ActionFailed
		want *Feedback
	}{
		{"mute, one of two ended", m, []ActionFailed{{stream(ffTab2.ID, true), true}}, &mute},
		{"unmute, one of two ended", again, []ActionFailed{{stream(ffTab2.ID, false), true}}, &unmute},
		{"mute, both ended", m, []ActionFailed{{stream(firefox.ID, true), true}, {stream(ffTab2.ID, true), true}},
			&Feedback{Kind: FeedbackMute, Button: "M2", Name: "Browser", Muted: true}},
		{"unmute, both ended", again, []ActionFailed{{stream(firefox.ID, false), true}, {stream(ffTab2.ID, false), true}}, nil},
		{"unmute, one refused", again, []ActionFailed{{stream(ffTab2.ID, false), false}}, nil},
		{"mute, a level refused", m, []ActionFailed{{SetStreamVolume{StreamID: firefox.ID}, false}}, &mute},
		{"volume, refused", move, []ActionFailed{{SetStreamVolume{StreamID: firefox.ID}, false}}, nil},
		{"volume, ended", move, []ActionFailed{{SetStreamVolume{StreamID: firefox.ID}, true}}, &volume},
		{"volume, another app's refused", move, []ActionFailed{{SetStreamVolume{StreamID: spotify.ID}, false}}, &volume},
		{"volume, a mute refused", move, []ActionFailed{{stream(firefox.ID, false), false}}, &volume},
		{"live, an app's level refused", talk, []ActionFailed{{SetStreamVolume{StreamID: spotify.ID}, false}}, &live},
		{"live, refused", talk, []ActionFailed{{SetDeviceMute{Device: goxlr.Name}, false}}, nil},
		{"microphone volume, gone", func(w *world) { w.move(Slider, 8, 127) },
			[]ActionFailed{{SetDeviceVolume{Device: goxlr.Name}, true}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, testSetup(), State{})
			setup := testSetup()
			setup.Buttons = map[LED]Button{m8: {Mode: ModeHoldToTalk, TalkOver: true}}
			w.do(ConfigChanged{Setup: setup})
			w.do(AudioSnapshot{Streams: []Stream{spotify, firefox, ffTab2}, Devices: []Device{goxlr}})
			tc.tell(w)
			for _, f := range tc.fail {
				w.do(f)
			}
			got, ok := w.m.Outcome()
			got.Layout, got.Control, got.TargetID, got.Type = "", "", "", ""
			switch {
			case ok != (tc.want != nil):
				t.Errorf("outcome %+v, %v, want %+v", got, ok, tc.want)
			case ok && got != *tc.want:
				t.Errorf("outcome %+v, want %+v", got, *tc.want)
			}
		})
	}
}

// A device that comes back is a new one: its earlier failed mute says nothing about it.
func TestOSD12_AFailedMuteEndsWithItsDevice(t *testing.T) {
	w := outputWorld(t, outputSetup())
	w.press(ButtonM, 7)
	w.press(ButtonM, 8)
	w.do(ActionFailed{Action: SetOutputMute{Device: speakers.Name, Muted: true}})
	w.do(ActionFailed{Action: SetDeviceMute{Device: goxlr.Name, Muted: true}})
	w.do(OutputRemoved{Name: speakers.Name})
	w.do(DeviceRemoved{Name: goxlr.Name})
	if n := len(w.m.outputMuteFailed) + len(w.m.deviceMuteFailed); n != 0 {
		t.Errorf("%d failed mutes kept, want none", n)
	}
}

// wantOutcome checks the outcome that the service would still send, without
// the parts that only the log needs.
func (w *world) wantOutcome(what string, want *Feedback) {
	w.t.Helper()
	got, ok := w.m.Outcome()
	got.Layout, got.Control, got.TargetID, got.Type = "", "", "", ""
	switch {
	case ok != (want != nil):
		w.t.Errorf("%s: outcome %+v, %v, want %+v", what, got, ok, want)
	case ok && got != *want:
		w.t.Errorf("%s: outcome %+v, want %+v", what, got, *want)
	}
}

// A repeated report of playing or paused is the answer to Apptrol's own Play or
// Pause: the first report after the question is the answer, whichever it is,
// also when it repeats the status the player already had (OSD-12, ADR 0052).
func TestOSD12_ARepeatedReportIsThePlayersAnswer(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Status = StatusPlaying
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	w.press(ButtonR, 1) // Pause is asked while the player plays
	w.wantShown("the command alone says nothing")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying})
	w.wantShown("the player repeats the playing report after the question",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify", On: true})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.wantShown("the wait is over")

	w.press(ButtonR, 1) // Play is asked while the player is paused
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.wantShown("the player repeats the paused report after the question",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying})
	w.wantShown("the wait is over")
}

// A repeated report changes nothing but the answer it may carry: not the LEDs
// and their timing, not which program played last, and no command (OSD-12).
func TestOSD12_ARepeatedReportChangesNothingElse(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantLEDs(2, false, false, true) // the short pause keeps R lit
	if len(w.holds) != 1 {
		w.t.Fatalf("pause delays = %v, want one", w.holds)
	}
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused}) // repeated
	w.wantLEDs(2, false, false, true)
	if len(w.holds) != 1 {
		w.t.Errorf("pause delays = %v, want still one", w.holds)
	}
	w.wantCommands()
	w.pauseDelayOver(tab.BusName)
	w.wantLEDs(2, false, false, false)

	// A repeated playing report does not make the program the one that played
	// last: R still resumes the program that really played last.
	w = started(t)
	vv := player("vivaldi.instance42", "Vivaldi", "")
	ff := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{vv, ff}})                       // both play; ff is the later one
	w.do(PlayerStatusChanged{BusName: vv.BusName, Status: StatusPlaying}) // repeated
	w.do(PlayerStatusChanged{BusName: vv.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: ff.BusName, Status: StatusPaused})
	w.press(ButtonR, 2)
	w.wantCommands(PlayerCommand{BusName: ff.BusName, Command: CommandPlay})
}

// A command that was not sent refuses only the outcome of that same command to
// that same program: another command's outcome, or another program's, keeps
// its place, and a failed Play or Pause ends only its own wait (OSD-12).
func TestOSD12_AFailedCommandRefusesOnlyItsOwnOutcome(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection, sp.Status = ":1.7", StatusPlaying
	w.do(PlayerSnapshot{Players: []Player{sp}})
	next := Feedback{Kind: FeedbackCommand, Button: FastForward.String(), Name: "Spotify", Command: CommandNext}
	w.key(FastForward) // its outcome waits behind an open notification
	w.wantShown("next", next)

	// Pause cannot be sent: only its own wait ends.
	w.press(ButtonR, 1)
	w.do(ActionFailed{Action: PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}})
	w.wantOutcome("a failed Pause refused the waiting Next outcome", &next)

	// Another program's Next cannot be sent.
	w.do(ActionFailed{Action: PlayerCommand{BusName: vlcPlayer.BusName, Command: CommandNext}})
	w.wantOutcome("another program's failed Next refused the outcome", &next)

	// Another command of the same program cannot be sent.
	w.do(ActionFailed{Action: PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandStop}})
	w.wantOutcome("a failed Stop refused the outcome", &next)

	// Its own Next cannot be sent: that outcome is refused.
	w.do(ActionFailed{Action: PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandNext}})
	w.wantOutcome("its own failed Next refused the outcome", nil)
}

// A volume that still waits to be sent is no longer true after an audio loss:
// the devices keep their own volumes across a reconnect, and nobody reported
// them (OSD-12, OSD-13, ADR 0038).
func TestOSD12_AQueuedVolumeDoesNotSurviveAnAudioLoss(t *testing.T) {
	w := outputWorld(t, outputSetup())
	snapshot := AudioSnapshot{Streams: []Stream{spotify, firefox, discord, steam, viber},
		Devices: []Device{goxlr, webcam}, Outputs: []Device{speakers, headphones}}
	w.move(Slider, 7, 127) // the speakers take 100 %
	volume := Feedback{Kind: FeedbackVolume, Name: "Speakers", Percent: 100}
	w.wantOutcome("the outcome waits", &volume)

	w.do(snapshot) // a resync without a loss keeps it
	w.wantOutcome("a resync keeps the outcome", &volume)

	w.do(AudioLost{})
	w.wantOutcome("the audio loss ended the outcome", nil)

	w.do(snapshot) // the server is back with the same devices
	w.wantOutcome("the reconnect keeps the outcome over", nil)

	// New feedback is told again, and the mute, solo and player feedback is
	// right after the reconnect.
	w.shows()
	w.move(Slider, 7, 64)
	w.wantOutcome("a new move is told", &Feedback{Kind: FeedbackVolume, Name: "Speakers", Percent: 50})
	w.shows()
	w.press(ButtonM, 7)
	w.wantShown("a mute is confirmed again", shownMute("M7", "Speakers", true))
	w.shows()
	w.press(ButtonS, 1)
	w.wantShown("solo", Feedback{Kind: FeedbackSolo, Button: "S1", Name: "Spotify", On: true})
	w.shows()
	w.press(ButtonS, 1)
	w.wantShown("solo off", Feedback{Kind: FeedbackSolo, Button: "S1", Name: "Spotify"})
	w.shows()
	sp := player("spotify", "Spotify", "spotify")
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.press(ButtonR, 1)
	w.wantShown("the command alone says nothing")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.wantShown("a player's answer shows again", Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
}

// A microphone and an output may share one device name: a failed volume of
// one kind must not withdraw the other kind's waiting percentage, only its own
// (OSD-12).
func TestOSD12_AFailedVolumeEndsOnlyItsOwnKindOfDevice(t *testing.T) {
	shared := Device{Name: "alsa_shared.one", Description: "Shared Name"}
	setup := testSetup()
	setup.Targets["sharedMic"] = Target{ID: "sharedMic", Name: "Shared Mic", Kind: Input, Match: []string{"shared"}}
	setup.Targets["sharedOut"] = Target{ID: "sharedOut", Name: "Shared Out", Kind: Output, Match: []string{"shared"}}
	setup.Assignments[Control{Slider, 4}] = "sharedMic"
	setup.Assignments[Control{Knob, 4}] = "sharedOut"
	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{Devices: []Device{shared}, Outputs: []Device{shared}})
	mic := Feedback{Kind: FeedbackVolume, Name: "Shared Mic", Percent: 100}
	out := Feedback{Kind: FeedbackVolume, Name: "Shared Out", Percent: 100}

	w.move(Slider, 4, 127)
	w.wantOutcome("the microphone's level waits", &mic)
	w.do(ActionFailed{Action: SetOutputVolume{Device: shared.Name}})
	w.wantOutcome("a failed output volume keeps the microphone's outcome", &mic)
	w.do(ActionFailed{Action: SetDeviceVolume{Device: shared.Name}})
	w.wantOutcome("the microphone's own failed volume withdraws it", nil)

	w.move(Knob, 4, 127)
	w.wantOutcome("the output's level waits", &out)
	w.do(ActionFailed{Action: SetDeviceVolume{Device: shared.Name}})
	w.wantOutcome("a failed microphone volume keeps the output's outcome", &out)
	w.do(ActionFailed{Action: SetOutputVolume{Device: shared.Name}})
	w.wantOutcome("the output's own failed volume withdraws it", nil)
}

// A status report received before Play or Pause's send call returned must not
// consume the wait: only the first report received within [sentAt, deadline)
// answers it, including across shared bus names on one D-Bus connection
// (OSD-12, #396).
func TestOSD12_PreQueuedStatusReportDoesNotConsumeWait(t *testing.T) {
	sent := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection, sp.Status = ":1.7", StatusPlaying
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	w.press(ButtonR, 1)
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(-time.Millisecond)})
	w.wantShown("a repeated report received before send returned")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Millisecond)})
	w.wantShown("the first report received after send returned answers", Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(2 * time.Millisecond)})
	w.wantShown("the wait is over")

	// Shared player names on one D-Bus connection share one wait: a pre-send
	// Playing report for a second bus name must not answer the Pause sent to
	// the first, while an in-window Paused report on either name does.
	w = started(t)
	a := player("spotify", "Spotify", "spotify")
	b := player("spotify.alias", "Spotify", "spotify")
	a.Connection, a.Status = ":1.9", StatusPaused
	b.Connection, b.Status = ":1.9", StatusPaused
	w.do(PlayerSnapshot{Players: []Player{a, b}})
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPlaying})
	w.shows()

	w.press(ButtonR, 1)
	w.m.PlayerCommandWindow(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause}, sent, sent.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(-time.Millisecond)})
	w.wantShown("pre-send peer name report does not consume wait")
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Millisecond)})
	w.wantShown("in-window peer name report answers", Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
}

// During hold-to-talk, an outside mute disproves a waiting "live" outcome even
// though the mixer immediately asks the audio server to unmute again (OSD-12).
func TestOSD12_HoldToTalkOutsideMuteWithdrawsLiveOutcome(t *testing.T) {
	w := startedWith(t, map[LED]Button{m8: {Mode: ModeHoldToTalk}}, State{})
	w.press(ButtonM, 8)
	live := Feedback{Kind: FeedbackHeld, Button: "M8", Name: "Microphone"}
	w.wantOutcome("hold-to-talk live waits", &live)

	w.do(DeviceMuteChanged{Name: goxlr.Name, Muted: true})
	if !w.m.OutcomeOver() {
		t.Error("OutcomeOver = false, want true so live is withdrawn before corrective unmute")
	}
	w.wantOutcome("live outcome is cleared until settled", nil)
	if w.devMute[goxlr.Name] {
		t.Error("corrective unmute was not issued")
	}
}

// Switching a default output or input to a replacement device invalidates any
// queued mute outcome confirmed on the previous device, before the replacement
// device's mute write runs (OSD-12).
func TestOSD12_DefaultDeviceSwitchInvalidatesSettledMuteOutcome(t *testing.T) {
	setup := outputSetup()
	mainOut := setup.Targets["main"]
	mainOut.FollowsDefault = true
	mainOut.Match = nil
	setup.Targets["main"] = mainOut
	mic := setup.Targets["mic"]
	mic.FollowsDefault = true
	mic.Match = nil
	setup.Targets["mic"] = mic

	w := newWorld(t, setup, State{})
	w.do(ControllerConnected{})
	w.do(AudioSnapshot{
		Devices:       []Device{goxlr, webcam},
		DefaultInput:  goxlr.Name,
		Outputs:       []Device{speakers, headphones},
		DefaultOutput: speakers.Name,
	})

	// Confirmed mute on default output A -> switch to default output B.
	w.press(ButtonM, 7)
	muted := shownMute("M7", "Speakers", true)
	w.wantOutcome("confirmed mute on speakers waits", &muted)
	w.do(DefaultOutputChanged{Name: headphones.Name})
	if !w.m.OutcomeOver() {
		t.Error("confirmed mute on replaced output: OutcomeOver = false, want true")
	}
	w.wantOutcome("confirmed mute on replaced output cleared", nil)

	// Unmuted on default output B -> switch back to default output A.
	w.press(ButtonM, 7)
	unmuted := Feedback{Kind: FeedbackMute, Button: "M7", Name: "Speakers", Confirmed: true}
	w.wantOutcome("unmuted on headphones waits", &unmuted)
	w.do(DefaultOutputChanged{Name: speakers.Name})
	if !w.m.OutcomeOver() {
		t.Error("unmuted on replaced output: OutcomeOver = false, want true")
	}
	w.wantOutcome("unmuted on replaced output cleared", nil)

	// Unmuted/live on default input A -> switch to default input B.
	w.press(ButtonM, 8)
	w.press(ButtonM, 8)
	micLive := Feedback{Kind: FeedbackMute, Button: "M8", Name: "Microphone"}
	w.wantOutcome("unmuted on default input waits", &micLive)
	w.do(DefaultInputChanged{Name: webcam.Name})
	if !w.m.OutcomeOver() {
		t.Error("unmuted on replaced input: OutcomeOver = false, want true")
	}
	w.wantOutcome("unmuted on replaced input cleared", nil)
}

// A new stream joining a muted (or unmuted) app needs its own mute write: any
// queued settled mute outcome for that app must be invalidated before Audio.Apply
// runs for the new stream (OSD-12).
func TestOSD12_NewAppStreamInvalidatesQueuedMuteConfirmation(t *testing.T) {
	w := started(t)
	w.press(ButtonM, 1)
	muted := shownMute("M1", "Spotify", true)
	w.wantOutcome("confirmed mute waits", &muted)

	w.do(StreamAdded{Stream: Stream{ID: 99, AppName: "Spotify"}})
	if !w.m.OutcomeOver() {
		t.Error("new stream on muted app: OutcomeOver = false, want true")
	}
	w.wantOutcome("confirmed mute cleared until new stream write succeeds", nil)

	w.press(ButtonM, 1)
	unmuted := Feedback{Kind: FeedbackMute, Button: "M1", Name: "Spotify", Confirmed: true}
	w.wantOutcome("unmuted waits", &unmuted)

	w.do(StreamAdded{Stream: Stream{ID: 100, AppName: "Spotify"}})
	if !w.m.OutcomeOver() {
		t.Error("new stream on unmuted app: OutcomeOver = false, want true")
	}
	w.wantOutcome("unmuted cleared until new stream write succeeds", nil)
}

// A new stream joining an app needs its own volume write: any queued percentage
// for that app must be invalidated before Audio.Apply runs (OSD-12).
func TestOSD12_NewAppStreamInvalidatesQueuedVolumeOutcome(t *testing.T) {
	w := started(t)
	w.move(Slider, 1, 127)
	vol := Feedback{Kind: FeedbackVolume, Name: "Spotify", Percent: 100}
	w.wantOutcome("volume waits", &vol)

	w.do(StreamAdded{Stream: Stream{ID: 101, AppName: "Spotify"}, Volume: 0.4, VolumeKnown: true})
	if !w.m.OutcomeOver() {
		t.Error("new stream on app with queued volume: OutcomeOver = false, want true")
	}
	w.wantOutcome("queued volume cleared until new stream write succeeds", nil)
}

// The timestamped answer window of a Play or Pause runs from when the D-Bus
// send call returned (OSD-12, #396): a report the adapter received while that
// call was still in progress does not answer the wait, and the first report
// received after it does, in whatever order the events reach the mixer.
func TestOSD12_WindowReportReceivedDuringTheSendDoesNotAnswer(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection = ":1.7"
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	sent := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.press(ButtonR, 1)
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(-time.Millisecond)})
	w.wantShown("a report received during the send call does not answer")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Millisecond)})
	w.wantShown("the first report received after the send returned answers",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
}

// The window is inclusive of the time the send returned and exclusive of its
// deadline (OSD-12, #396).
func TestOSD12_WindowBoundsAreInclusiveThenExclusive(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection = ":1.7"
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	sent := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.press(ButtonR, 1)
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent})
	w.wantShown("a report received exactly when the send returned answers",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})

	w.press(ButtonR, 1) // paused now: Play resumes it
	play := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPlay}
	w.m.PlayerCommandWindow(play, sent, sent.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(2 * time.Second)})
	w.wantShown("a report received at the deadline does not answer")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(2*time.Second - time.Millisecond)})
	w.wantShown("a report received before the deadline still answers",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify", On: true})
}

// A report without a timestamp cannot answer a timestamped wait; the first
// report received within the window still can (OSD-12, #396).
func TestOSD12_WindowNeedsATimestampedReport(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection = ":1.7"
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	sent := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.press(ButtonR, 1)
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused})
	w.wantShown("a report without a timestamp cannot answer the timestamped wait")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(time.Millisecond)})
	w.wantShown("the first timestamped in-window report answers",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify", On: true})
}

// A report received at or after the deadline cannot answer, also when it is
// delivered before Elapsed, and a report received within the window still
// answers once Elapsed has come and gone: the window ends only at its own
// deadline, never at the timer (OSD-12, #396).
func TestOSD12_WindowTimelyReportAnswersAfterElapsedAndLateReportDoesNot(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection = ":1.7"
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	sent := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.press(ButtonR, 1)
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	// Late, but delivered before the service's timer fires.
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent.Add(2*time.Second + time.Millisecond)})
	w.wantShown("a late report does not answer before Elapsed")
	w.do(Elapsed(w.answers[0]))
	w.wantShown("Elapsed alone shows nothing")
	// Received within the window, but delivered only after Elapsed.
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Millisecond)})
	w.wantShown("a timely report received in the window still answers after Elapsed",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
}

// A newer question replaces the window of the older one with its wait: a
// report stamped in the replaced window does not answer the new wait
// (OSD-12, #396).
func TestOSD12_WindowIsReplacedByANewQuestion(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	sp.Connection = ":1.7"
	w.do(PlayerSnapshot{Players: []Player{sp}})
	w.shows()

	first := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.press(ButtonR, 1)
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, first, first.Add(2*time.Second))
	w.press(ButtonR, 1) // still playing: Pause again replaces the wait and its window
	second := first.Add(time.Second)
	w.m.PlayerCommandWindow(pause, second, second.Add(2*time.Second))
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: first.Add(500 * time.Millisecond)})
	w.wantShown("a report of the replaced window does not answer")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: second.Add(time.Millisecond)})
	w.wantShown("a report of the new window answers",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})
}

// The window answers only its own player and lifecycle: another player's
// report in between neither consumes it nor answers it, and a reload or a
// command that was not sent ends it (OSD-12, #396).
func TestOSD12_WindowAnswersOnlyItsOwnPlayerAndLifecycle(t *testing.T) {
	w := started(t)
	sp := player("spotify", "Spotify", "spotify")
	vi := player("vivaldi", "Vivaldi", "vivaldi")
	sp.Connection = ":1.7"
	vi.Connection = ":1.8"
	w.do(PlayerSnapshot{Players: []Player{sp, vi}})
	w.shows()

	sent := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	w.press(ButtonR, 1) // pauses Spotify
	pause := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPause}
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	// The browser's player reports in between, received within Spotify's
	// window: it is not Spotify's answer.
	w.do(PlayerStatusChanged{BusName: vi.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Millisecond)})
	w.wantShown("another player's report does not answer")
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Second)})
	w.wantShown("the player's own timely report answers after another player's",
		Feedback{Kind: FeedbackPlayer, Button: "R1", Name: "Spotify"})

	// A reload ends the wait; a report of the old lifecycle cannot answer.
	w.press(ButtonR, 1) // paused now: Play resumes it
	play := PlayerCommand{BusName: sp.BusName, Connection: sp.Connection, Command: CommandPlay}
	w.m.PlayerCommandWindow(play, sent, sent.Add(2*time.Second))
	w.do(ConfigChanged{Setup: testSetup()})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPlaying, ReceivedAt: sent.Add(time.Second)})
	w.wantShown("a report after the reload does not answer")

	// A command that was not sent ends the wait as well.
	w.press(ButtonR, 1) // playing again: Pause
	w.m.PlayerCommandWindow(pause, sent, sent.Add(2*time.Second))
	w.do(ActionFailed{Action: pause})
	w.do(PlayerStatusChanged{BusName: sp.BusName, Status: StatusPaused, ReceivedAt: sent.Add(time.Second)})
	w.wantShown("a report after the command was not sent does not answer")
}
