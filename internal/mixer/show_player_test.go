package mixer

import (
	"log/slog"
	"testing"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
)

const (
	shownPlayerMsg = "media keys control this player"
	noPlayerMsg    = "no media player for the media keys; nothing shown"
)

// Marker Set answers on the media-key player's own slider, including when a
// different target pinned the selection (MEDIA-13, ADR 0051).
func TestMEDIA13_ShowsTheMediaKeyPlayer(t *testing.T) {
	play := LED{Transport: Play}
	r1 := LED{Button: ButtonR, Column: 1}
	r2 := LED{Button: ButtonR, Column: 2}
	for _, tc := range []struct {
		name        string
		player      Player
		pinned      string
		r1Mode      Mode
		wantLED     LED
		wantControl string
		wantTarget  string
		wantType    string
	}{
		{"app slider", withStatus(spotifyPlayer, StatusPaused), "", ModeDefault, r1, "slider1", "spotify", "app"},
		{"pinned elsewhere", spotifyPlayer, "speakers", ModeDefault, r1, "slider1", "spotify", "app"},
		{"output with player", toneA, "", ModeDefault, r2, "slider2", "speakers", "output"},
		{"R off", spotifyPlayer, "", ModeOff, play, "slider1", "spotify", "app"},
		{"R launcher", spotifyPlayer, "", ModeLauncher, play, "slider1", "spotify", "app"},
		{"knob", player("steam", "Games", ""), "", ModeDefault, play, "knob1", "games", "app"},
		{"unassigned", wavebox, "", ModeDefault, play, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup := testSetup()
			setup.Targets["speakers"] = Target{ID: "speakers", Name: "Speakers", Kind: Output, Player: []string{"tone-a", "spotify"}}
			setup.Assignments[Control{Slider, 2}] = "speakers"
			setup.Buttons = map[LED]Button{r1: {Mode: tc.r1Mode}}
			setup.Launchers = map[LED]Launch{}
			if tc.r1Mode == ModeLauncher {
				setup.Launchers[r1] = Launch{Command: []string{"true"}}
			}
			setup.MediaPlayer = tc.pinned
			w := newWorld(t, setup, State{})
			w.do(PlayerSnapshot{Players: []Player{tc.player}})
			if tc.pinned != "" {
				w.do(PlayerAdded{Player: vlcPlayer}) // newer, but outside the pin
			}
			w.key(MarkerSet) // unset uses show_player (CFG-25, D5 A)
			wantMarkerAnswer(t, w.last, tc.wantLED)
			w.wantNotice(slog.LevelInfo, shownPlayerMsg)
			selection := "most_recent"
			if tc.pinned != "" {
				selection = "pinned"
			}
			attrs := map[string]string{
				logattr.KeyButton:          "marker set",
				logattr.KeyPlayerBusName:   tc.player.BusName,
				logattr.KeyPlayerIdentity:  tc.player.Identity,
				logattr.KeyPlayerSelection: selection,
				logattr.KeyLED:             tc.wantLED.String(),
			}
			if tc.wantControl != "" {
				attrs[logattr.KeyLayout] = "default"
				attrs[logattr.KeyControl] = tc.wantControl
				attrs[logattr.KeyAppID] = tc.wantTarget
				attrs[logattr.KeyApp] = setup.Targets[tc.wantTarget].Name
				attrs[logattr.KeyAppType] = tc.wantType
			}
			for key, want := range attrs {
				if got := w.noticeAttr(shownPlayerMsg, key); got != want {
					t.Errorf("%s = %v, want %q", key, got, want)
				}
			}
			if tc.wantControl == "" {
				// A player on no control names no layout, control or target (LOG-15).
				got := w.noticeAttrs(shownPlayerMsg)
				for _, key := range []string{logattr.KeyLayout, logattr.KeyControl, logattr.KeyAppID, logattr.KeyApp, logattr.KeyAppType} {
					if v, ok := got[key]; ok {
						t.Errorf("%s = %v on a player with no control, want no such attribute", key, v)
					}
				}
			}
		})
	}
}

func TestMEDIA13_NoPlayerShowsNothing(t *testing.T) {
	for _, tc := range []struct {
		pinned, selection string
		players           []Player
	}{
		{"", "most_recent", []Player{phonePlayer}},
		{"spare", "pinned", []Player{spotifyPlayer}},
	} {
		t.Run(tc.selection, func(t *testing.T) {
			setup := testSetup()
			setup.MediaPlayer = tc.pinned
			w := newWorld(t, setup, State{})
			w.do(PlayerSnapshot{Players: tc.players})
			w.key(MarkerSet)
			wantMarkerAnswer(t, w.last, LED{})
			if got := w.noticesWith(slog.LevelDebug, noPlayerMsg, logattr.KeyPlayerSelection, tc.selection); got != 1 {
				t.Errorf("no-player records = %d, want 1", got)
			}
		})
	}
}

func TestMEDIA13_ScreenStatesAndMediaGate(t *testing.T) {
	for _, state := range []ScreenState{ScreenUnlocked, ScreenLocked, ScreenInactive, ScreenUnknown} {
		t.Run(string(state), func(t *testing.T) {
			w := started(t)
			w.do(PlayerSnapshot{Players: []Player{spotifyPlayer}}, ScreenChanged{State: state})
			w.key(MarkerSet)
			wantMarkerAnswer(t, w.last, LED{Button: ButtonR, Column: 1})
			warnings := 0
			if state == ScreenLocked || state == ScreenInactive {
				warnings = 1
			}
			const warning = "button pressed while the screen is locked"
			if got := w.noticesWith(slog.LevelWarn, warning, logattr.KeyButton, "marker set"); got != warnings {
				t.Errorf("Marker Set warnings = %d, want %d", got, warnings)
			}
			if warnings == 1 && w.noticeAttr(warning, logattr.KeyScreenState) != string(state) {
				t.Errorf("Marker Set warning lacks screen state %q", state)
			}
			if state == ScreenInactive {
				w.key(Play)
				w.press(ButtonR, 1)
				w.wantCommands()
				w.wantNotice(slog.LevelWarn, mediaBlockedMsg)
			}
		})
	}
}

func wantMarkerAnswer(t *testing.T, acts []Action, led LED) {
	t.Helper()
	var got []StartLEDAnswer
	for _, a := range acts {
		switch a := a.(type) {
		case StartLEDAnswer:
			got = append(got, a)
		case Notice:
		default:
			t.Errorf("unexpected Marker Set action %v", a)
		}
	}
	if led == (LED{}) {
		if len(got) > 0 {
			t.Errorf("unexpected Marker Set answers %v", got)
		}
	} else if want := (StartLEDAnswer{LED: led, Answer: leds.Triple}); len(got) != 1 || got[0] != want {
		t.Errorf("Marker Set answers = %v, want [%v]", got, want)
	}
}
