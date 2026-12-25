package mixer

import (
	"log/slog"
	"reflect"
	"testing"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// R on app columns (MEDIA-04, MEDIA-07 to MEDIA-09). Spotify is on slider1,
// the browser (firefox, vivaldi) on slider2, Discord on slider3.

func withStatus(p Player, status string) Player { p.Status = status; return p }

func (w *world) wantCommands(want ...PlayerCommand) {
	w.t.Helper()
	if len(w.commands)+len(want) > 0 && !reflect.DeepEqual(w.commands, want) {
		w.t.Errorf("commands = %v, want %v", w.commands, want)
	}
	w.commands = nil
}

func TestMEDIA07_RPausesEveryPlayingPlayerOfTheApp(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "firefox")
	other := player("vivaldi.instance42", "Vivaldi", "")
	w.do(PlayerSnapshot{Players: []Player{tab, other, spotifyPlayer}})
	w.press(ButtonR, 2)
	w.wantCommands(
		PlayerCommand{BusName: tab.BusName, Command: CommandPause},
		PlayerCommand{BusName: other.BusName, Command: CommandPause}) // not Spotify's
	w.wantNotice(slog.LevelInfo, "paused")
}

func TestMEDIA07_RResumesThePausedPlayerThatPlayedLast(t *testing.T) {
	w := started(t)
	a := player("firefox.instance_1_1", "Firefox", "")
	b := player("vivaldi.instance42", "Vivaldi", "")
	w.do(PlayerSnapshot{Players: []Player{withStatus(a, StatusPaused), withStatus(b, StatusPaused)}})
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPlaying})
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPlaying})
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
	// b started playing after a, so b is resumed: although a paused last, and
	// although a comes first by name.
	w.press(ButtonR, 2)
	w.wantCommands(PlayerCommand{BusName: b.BusName, Command: CommandPlay})
	w.wantNotice(slog.LevelInfo, "playing")
}

func TestMEDIA07_WithoutHistoryThePausedPlayerIsResumed(t *testing.T) {
	w := started(t)
	stopped := player("firefox.instance_1_1", "Firefox", "")
	paused := player("vivaldi.instance42", "Vivaldi", "")
	w.do(PlayerSnapshot{Players: []Player{withStatus(stopped, "Stopped"), withStatus(paused, StatusPaused)}})
	w.press(ButtonR, 2)
	w.wantCommands(PlayerCommand{BusName: paused.BusName, Command: CommandPlay})
}

func TestMEDIA07_AStoppedPlayerIsNeverStarted(t *testing.T) {
	w := started(t)
	w.do(PlayerSnapshot{Players: []Player{withStatus(spotifyPlayer, "Stopped")}})
	w.press(ButtonR, 1)
	w.wantCommands()
	w.wantNotice(slog.LevelDebug, "no paused media player")
}

func TestMEDIA04_CommandsArePlayOrPauseOnly(t *testing.T) {
	w := started(t)
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer}})
	w.press(ButtonR, 1)
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPaused})
	w.press(ButtonR, 1)
	w.wantCommands(
		PlayerCommand{BusName: spotifyPlayer.BusName, Command: CommandPause},
		PlayerCommand{BusName: spotifyPlayer.BusName, Command: CommandPlay})
}

func TestMEDIA08_AnAppWithoutPlayerDoesNothing(t *testing.T) {
	w := started(t)
	w.do(PlayerSnapshot{})
	w.press(ButtonR, 3) // Discord has no player
	w.wantCommands()
	w.wantNotice(slog.LevelDebug, "no media player for this app")
}

func TestMEDIA07_ROffAndLaunchersSendNothing(t *testing.T) {
	setup := testSetup()
	setup.Buttons = map[LED]Button{{Button: ButtonR, Column: 1}: {Mode: ModeOff}, {Button: ButtonR, Column: 2}: {Mode: ModeLauncher}}
	w := newWorld(t, setup, State{})
	w.do(AudioSnapshot{Streams: []Stream{spotify, firefox}})
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer, player("firefox", "Firefox", "")}})
	w.press(ButtonR, 1)
	w.press(ButtonR, 2)
	w.press(ButtonR, 5) // an empty column
	w.wantCommands()
	w.wantLEDs(1, false, false, false) // MEDIA-09: off in mode off…
	w.wantLEDs(2, false, false, false) // …and as a launcher
}

func TestMEDIA09_RLightsWhileAPlayerOfTheAppPlays(t *testing.T) {
	w := started(t)
	w.wantLEDs(1, false, false, false) // no player yet
	w.do(PlayerAdded{Player: spotifyPlayer})
	w.wantLEDs(1, false, false, true)
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPaused})
	w.pauseDelayOver(spotifyPlayer.BusName)
	w.wantLEDs(1, false, false, false) // after the delay, not when the app corks its stream
	w.do(StreamCorkChanged{ID: spotify.ID, Corked: true})
	w.wantLEDs(1, false, false, false)
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPlaying})
	w.wantLEDs(1, false, false, true)
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: "Stopped"})
	w.wantLEDs(1, false, false, false)
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPlaying})
	w.do(PlayerRemoved{BusName: spotifyPlayer.BusName})
	w.wantLEDs(1, false, false, false)
	w.wantLEDs(8, true, true, true) // the microphone's R stays lit (LED-04)
}

func TestMEDIA09_RLightsWhileAnyOfSeveralPlayersPlays(t *testing.T) {
	w := started(t)
	a := player("firefox.instance_1_1", "Firefox", "")
	b := player("vivaldi.instance42", "Vivaldi", "")
	w.do(PlayerSnapshot{Players: []Player{a, withStatus(b, StatusPaused)}})
	w.wantLEDs(2, false, false, true)
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
	w.pauseDelayOver(a.BusName)
	w.wantLEDs(2, false, false, false)
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPlaying})
	w.wantLEDs(2, false, false, true)
}

func TestMEDIA09_PhonePlayersDoNotLightR(t *testing.T) {
	w := started(t)
	w.do(PlayerAdded{Player: phonePlayer}) // "Spotify - <phone name>", ignored
	w.wantLEDs(1, false, false, false)
	w.press(ButtonR, 1)
	w.wantCommands()
}

// ---- a short pause does not blink R and ▶ (MEDIA-09, ADR 0033) ----------------

// pauseDelayOver models the service's timer: the delay of the player's latest
// The pause wait requested by After is over.
func (w *world) pauseDelayOver(busName string) {
	w.t.Helper()
	for i := len(w.holds) - 1; i >= 0; i-- {
		if w.holds[i].Reason == WaitPlayerPause && w.holds[i].Key == busName {
			w.do(Elapsed(w.holds[i]))
			return
		}
	}
	w.t.Fatalf("no pause delay was asked for %s", busName)
}

func (w *world) wantPlayLED(want bool) {
	w.t.Helper()
	if got := w.playLED(); got != want {
		w.t.Errorf("▶ LED = %v, want %v", got, want)
	}
}

func TestMEDIA09_AShortPauseDoesNotDarkenR(t *testing.T) {
	// A browser pauses for ~80 ms while you seek with the mouse.
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.wantLEDs(2, false, false, true)
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantLEDs(2, false, false, true) // still lit: the delay is running
	if len(w.holds) != 1 {
		t.Fatalf("pause delays asked for = %v, want 1", w.holds)
	}
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPlaying})
	w.wantLEDs(2, false, false, true)
	w.wantNotice(slog.LevelDebug, "short pause not shown on the LEDs")
	w.pauseDelayOver(tab.BusName) // the timer comes late: nothing to do
	w.wantLEDs(2, false, false, true)
}

func TestMEDIA09_APauseThatLastsDarkensR(t *testing.T) {
	// Buffering after a seek beyond the loaded part: nothing plays.
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.pauseDelayOver(tab.BusName)
	w.wantLEDs(2, false, false, false)
	w.wantNotice(slog.LevelDebug, "pause shown on the LEDs")
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPlaying})
	w.wantLEDs(2, false, false, true) // lighting up stays immediate
}

func TestMEDIA09_AnOldDelayDoesNotEndANewerPause(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	first := w.holds[0]
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPlaying})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused}) // a second seek
	w.do(Elapsed(first))                                                  // the first timer fires
	w.wantLEDs(2, false, false, true)                                     // the second pause has not lasted yet
	w.pauseDelayOver(tab.BusName)
	w.wantLEDs(2, false, false, false)
}

func TestMEDIA09_StoppedAndRemovedPlayersDarkenAtOnce(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: "Stopped"})
	w.wantLEDs(2, false, false, false)
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPlaying})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.do(PlayerRemoved{BusName: tab.BusName})
	w.wantLEDs(2, false, false, false)
	w.do(Elapsed(w.holds[0])) // a timer for a gone player
	w.wantLEDs(2, false, false, false)
}

func TestMEDIA09_ThePauseOfAPressShowsAtOnce(t *testing.T) {
	// R and ▶ pause on purpose: the LED must not lag behind the press.
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.press(ButtonR, 2)
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantLEDs(2, false, false, false)
	if len(w.holds) != 0 {
		t.Errorf("pause delays asked for = %v, want none", w.holds)
	}
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPlaying})
	w.key(Play) // ▶ pauses the media-key player
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(false)
}

func TestMEDIA09_PressesActOnTheRealStatusDuringTheDelay(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantLEDs(2, false, false, true) // R still looks lit…
	w.press(ButtonR, 2)
	w.wantCommands(PlayerCommand{BusName: tab.BusName, Command: CommandPlay}) // …but the player is paused: R resumes
}

func TestMEDIA09_APauseDoesNotBlinkTheMediaKeyLED(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.wantPlayLED(true)
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantPlayLED(true)
	w.pauseDelayOver(tab.BusName)
	w.wantPlayLED(false)
}

func TestMEDIA09_AConfigReloadDoesNotEndTheDelayEarly(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.do(ConfigChanged{Setup: testSetup()})
	w.wantLEDs(2, false, false, true)
	w.pauseDelayOver(tab.BusName)
	w.wantLEDs(2, false, false, false)
}

func TestMEDIA09_ATimerOfARemovedPlayerDoesNotEndTheHoldOfItsReplacement(t *testing.T) {
	// The browser restarts under the same bus name while a delay is running.
	for name, replace := range map[string]func(w *world, tab Player){
		"removed and added": func(w *world, tab Player) {
			w.do(PlayerRemoved{BusName: tab.BusName}, PlayerAdded{Player: tab})
		},
		"snapshot": func(w *world, tab Player) { w.do(PlayerSnapshot{Players: []Player{tab}}) },
	} {
		t.Run(name, func(t *testing.T) {
			w := started(t)
			tab := player("firefox.instance_1_1", "Firefox", "")
			w.do(PlayerSnapshot{Players: []Player{tab}})
			w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
			old := w.holds[0]
			replace(w, tab)
			w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused}) // the new player's first pause
			w.do(Elapsed(old))                                                    // the old timer fires
			w.wantLEDs(2, false, false, true)
			w.pauseDelayOver(tab.BusName)
			w.wantLEDs(2, false, false, false)
		})
	}
}

func TestMEDIA09_LOG15_AnIgnoredPlayersPauseLogsNoLEDMessage(t *testing.T) {
	// No LED follows an ignored player (MEDIA-02), so its pause runs no delay
	// and logs neither LED line (MEDIA-09, LOG-15, ADR 0033).
	w := started(t)
	w.do(PlayerSnapshot{Players: []Player{phonePlayer, spotifyPlayer}}) // the phone's player is ignored
	w.notices = nil
	w.do(PlayerStatusChanged{BusName: phonePlayer.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: phonePlayer.BusName, Status: StatusPlaying}) // a short pause
	w.do(PlayerStatusChanged{BusName: phonePlayer.BusName, Status: StatusPaused})
	// Without the fix the two pauses would log both LED messages, even
	// though neither pause can change an LED (MEDIA-09, LOG-15, ADR 0033).
	w.do(Elapsed{Reason: WaitPlayerPause, Key: phonePlayer.BusName, Seq: 2})
	if len(w.holds) != 0 {
		t.Errorf("pause delays asked for an ignored player = %v, want none", w.holds)
	}
	for _, msg := range []string{"pause shown on the LEDs", "short pause not shown on the LEDs"} {
		if got := w.noticesNamed(msg); len(got) != 0 {
			t.Errorf("the ignored player logged %q: %v", msg, got)
		}
	}

	// A matched player's pause still runs the delay and logs both lines.
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPlaying})
	w.wantNotice(slog.LevelDebug, "short pause not shown on the LEDs")
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPaused})
	w.pauseDelayOver(spotifyPlayer.BusName)
	w.wantNotice(slog.LevelDebug, "pause shown on the LEDs")
}

// ---- one program with several MPRIS names on one D-Bus connection (#278) ----

func withConn(p Player, conn string) Player { p.Connection = conn; return p }

// Symptom (a) of #278: when Apptrol pauses a program that owns several player
// names on one D-Bus connection, the pause of the other name must not start
// the 500 ms pause delay, so R and ▶ go dark at once (MEDIA-09, ADR 0033).
func TestMEDIA09_ApptrolPauseOnOneNameDarkensAllNamesOfTheProgramAtOnce(t *testing.T) {
	t.Run("media key pauses name a while name b is on R", func(t *testing.T) {
		w := started(t)
		a := withConn(player("alpha", "Alpha", ""), ":1.7")       // unmatched, sorts first -> chosen by ▶
		b := withConn(player("firefox.b", "Firefox", ""), ":1.7") // matched to slider2 (R2)
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.wantLEDs(2, false, false, true)
		w.wantPlayLED(true)

		w.key(Play)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})

		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.holds) != 0 {
			t.Errorf("pause delays asked for = %v, want none", w.holds)
		}
	})

	t.Run("media key pauses a multi-name app and darkens R and Play at once", func(t *testing.T) {
		w := started(t)
		a := withConn(player("firefox.a", "Multi", ""), ":1.7")
		b := withConn(player("firefox.b", "Multi", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.wantLEDs(2, false, false, true)
		w.wantPlayLED(true)

		w.key(Play)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})

		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.holds) != 0 {
			t.Errorf("pause delays asked for = %v, want none", w.holds)
		}
	})

	t.Run("R pauses a multi-name app once and darkens R and Play at once", func(t *testing.T) {
		w := started(t)
		a := withConn(player("firefox.a", "Multi", ""), ":1.7")
		b := withConn(player("firefox.b", "Multi", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.wantLEDs(2, false, false, true)
		w.wantPlayLED(true)

		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})

		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.holds) != 0 {
			t.Errorf("pause delays asked for = %v, want none", w.holds)
		}
	})

	t.Run("R pauses name b while unmatched name a drives Play", func(t *testing.T) {
		w := started(t)
		a := withConn(player("alpha", "Alpha", ""), ":1.7")
		b := withConn(player("firefox.b", "Firefox", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{a, b}})

		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: b.BusName, Connection: b.Connection, Command: CommandPause})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})

		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.holds) != 0 {
			t.Errorf("pause delays asked for = %v, want none", w.holds)
		}
	})
}

// Symptom (b) of #278: when a multi-name program is paused from outside
// Apptrol, a press of R or ▶ landing between the two names' updates must see
// the program as paused and send Play rather than Pause (MEDIA-07, MEDIA-09).
func TestMEDIA09_RAndPlayDecideFromTheProgramAsAWholeBetweenUpdates(t *testing.T) {
	w := started(t)
	a := withConn(player("firefox.a", "Multi", ""), ":1.7")
	b := withConn(player("firefox.b", "Multi", ""), ":1.7")
	w.do(PlayerSnapshot{Players: []Player{a, b}})

	// Player paused from outside: only name a's update has been handled so far.
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})

	// R lands before name b's update: the program is already paused -> Play.
	w.press(ButtonR, 2)
	w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPlay})

	// ▶ also sees the program as paused -> Play.
	w.key(Play)
	w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPlay})

	// Name b's Paused arrives afterwards: already paused, so no extra hold.
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})
	if len(w.holds) != 1 {
		t.Errorf("pause delays asked for = %v, want 1", w.holds)
	}
}

// An outside pause of a multi-name program runs one pause delay, logs once,
// and still settles its remaining names if the first name is removed mid-hold
// (MEDIA-09, ADR 0033, #278).
func TestMEDIA09_OneProgramRunsOnePauseDelayAndSettlesIfFirstNameLeaves(t *testing.T) {
	w := started(t)
	a := withConn(player("firefox.a", "Multi", ""), ":1.7")
	b := withConn(player("firefox.b", "Multi", ""), ":1.7")
	w.do(PlayerSnapshot{Players: []Player{a, b}})
	w.notices = nil

	// Short pause: one hold, one debug log on resume.
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})
	if len(w.holds) != 1 {
		t.Fatalf("pause delays asked for = %v, want 1", w.holds)
	}
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPlaying})
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPlaying})
	if got := w.noticesNamed("short pause not shown on the LEDs"); len(got) != 1 {
		t.Errorf("short pause notices = %d, want 1: %v", len(got), got)
	}

	// Lasting pause where name a leaves before the delay ends: name b must
	// still darken when the hold settles.
	w.holds = nil
	w.notices = nil
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})
	if len(w.holds) != 1 {
		t.Fatalf("pause delays asked for = %v, want 1", w.holds)
	}
	h := w.holds[0]
	w.do(PlayerRemoved{BusName: a.BusName})
	w.wantLEDs(2, false, false, true) // still holding for b
	w.wantPlayLED(true)

	w.do(Elapsed(h))
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(false)
	if got := w.noticesNamed("pause shown on the LEDs"); len(got) != 1 {
		t.Errorf("pause shown notices = %d, want 1: %v", len(got), got)
	}
}

// Names on different connections, or without a connection, stay independent
// players (MEDIA-07, MEDIA-09, #278).
func TestMEDIA09_SeparateConnectionsAndEmptyConnectionsStayIndependent(t *testing.T) {
	for name, conns := range map[string][2]string{
		"different connections": {":1.7", ":1.8"},
		"empty connections":     {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			w := started(t)
			a := withConn(player("firefox.a", "Firefox", ""), conns[0])
			b := withConn(player("firefox.b", "Firefox", ""), conns[1])
			w.do(PlayerSnapshot{Players: []Player{a, b}})

			// Outside pause on a leaves b playing -> R2 pauses b.
			w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
			w.press(ButtonR, 2)
			w.wantCommands(PlayerCommand{BusName: b.BusName, Connection: b.Connection, Command: CommandPause})

			// Both playing again -> R2 pauses both separate players.
			w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPlaying})
			w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPlaying})
			w.press(ButtonR, 2)
			w.wantCommands(
				PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause},
				PlayerCommand{BusName: b.BusName, Connection: b.Connection, Command: CommandPause})
		})
	}
}

// Two programs on different connections each run their own pause wait, keyed
// by connection, so one program's timer never darkens or cancels the other's
// (MEDIA-09, ADR 0033, ADR 0051, #278).
func TestMEDIA09_TwoProgramsRunTheirOwnPauseWaits(t *testing.T) {
	w := started(t)
	a := withConn(player("firefox.a", "Firefox", ""), ":1.7")
	b := withConn(player("firefox.b", "Firefox", ""), ":1.8")
	w.do(PlayerSnapshot{Players: []Player{a, b}})
	w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})
	if len(w.holds) != 2 || w.holds[0].Key != ":1.7" || w.holds[1].Key != ":1.8" {
		t.Fatalf("pause waits = %v, want one for :1.7 and one for :1.8", w.holds)
	}
	w.wantLEDs(2, false, false, true) // both still held lit

	w.pauseDelayOver(":1.7")
	w.wantLEDs(2, false, false, true) // :1.8 is still held

	w.pauseDelayOver(":1.8")
	w.wantLEDs(2, false, false, false)
}

// A second name added on the same connection joins the program's running state
// (pauseCommanded, pause hold); a handover to another connection starts fresh
// (MEDIA-09, ADR 0033, #278).
func TestMEDIA09_SecondNameAddedJoinsProgramStateAndHandoverDetaches(t *testing.T) {
	t.Run("added before commanded pause arrives", func(t *testing.T) {
		w := started(t)
		a := withConn(player("firefox.a", "Multi", ""), ":1.7")
		b := withConn(player("firefox.b", "Multi", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{a}})
		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause})

		// Second name arrives already reporting Paused before a's signal arrives.
		w.do(PlayerAdded{Player: withStatus(b, StatusPaused)})
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.holds) != 0 {
			t.Errorf("pause delays asked for = %v, want none", w.holds)
		}
		// Queued Paused for a is now a no-op.
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		if len(w.holds) != 0 {
			t.Errorf("pause delays after queued a Paused = %v, want none", w.holds)
		}
	})

	t.Run("added during an outside pause hold", func(t *testing.T) {
		w := started(t)
		a := withConn(player("firefox.a", "Multi", ""), ":1.7")
		b := withConn(player("firefox.b", "Multi", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{a}})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		w.do(PlayerAdded{Player: withStatus(b, StatusPaused)})
		// Even if a leaves, b joined the running hold and settles with it.
		w.do(PlayerRemoved{BusName: a.BusName})
		w.wantLEDs(2, false, false, true)
		w.pauseDelayOver(":1.7")
		w.wantLEDs(2, false, false, false)
	})

	t.Run("handover to a new connection detaches from old state", func(t *testing.T) {
		w := started(t)
		a := withConn(player("firefox.a", "Multi", ""), ":1.7")
		b := withConn(player("firefox.b", "Multi", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		// Name a is handed over to a new connection :1.9 that is Playing.
		w.do(PlayerAdded{Player: withConn(player("firefox.a", "Other", ""), ":1.9")})
		// Settling :1.7's hold must darken b without touching a on :1.9.
		w.pauseDelayOver(":1.7")
		w.wantLEDs(2, false, false, true) // a on :1.9 is still playing
		w.do(PlayerRemoved{BusName: a.BusName})
		w.wantLEDs(2, false, false, false) // b on :1.7 already settled dark
	})
}

// When a program owns both an ignored name (MEDIA-02) and a matched name on
// one D-Bus connection, an outside pause arriving on the ignored name first
// starts one hold for the program (keyed by its connection) and logs the
// matched player, never the ignored one (MEDIA-02, MEDIA-09, ADR 0033, #278).
func TestMEDIA02_MEDIA09_IgnoredNamePauseUsesMatchedPlayerForHold(t *testing.T) {
	w := started(t)
	ignored := withConn(player("kdeconnect.mpris_x", "Remote", ""), ":1.7")
	matched := withConn(player("firefox.a", "Firefox", ""), ":1.7")
	w.do(PlayerSnapshot{Players: []Player{ignored, matched}})
	w.wantLEDs(2, false, false, true)
	w.wantPlayLED(true)
	w.notices = nil

	// Outside pause arrives on the ignored name first, then on the matched name.
	w.do(PlayerStatusChanged{BusName: ignored.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: matched.BusName, Status: StatusPaused})
	if len(w.holds) != 1 || w.holds[0].Key != ":1.7" {
		t.Fatalf("pause delays asked for = %v, want 1 for the program (:1.7)", w.holds)
	}
	w.wantLEDs(2, false, false, true)
	w.wantPlayLED(true)

	// After the settle, R and ▶ go dark and the debug log names the matched player.
	w.do(Elapsed(w.holds[0]))
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(false)
	got := w.noticesNamed("pause shown on the LEDs")
	if len(got) != 1 {
		t.Fatalf("pause shown notices = %d, want 1: %v", len(got), got)
	}
	if got[0].Level != slog.LevelDebug || attrs(got[0])[logattr.KeyPlayerBusName] != matched.BusName ||
		attrs(got[0])[logattr.KeyPlayerIdentity] != matched.Identity {
		t.Errorf("pause shown notice = %v, want debug for %s", got[0], matched.BusName)
	}

	// A short pause ended by the ignored name's Playing also logs the matched player.
	w.do(PlayerStatusChanged{BusName: matched.BusName, Status: StatusPlaying})
	w.holds = nil
	w.notices = nil
	w.do(PlayerStatusChanged{BusName: ignored.BusName, Status: StatusPaused})
	if len(w.holds) != 1 || w.holds[0].Key != ":1.7" {
		t.Fatalf("short pause delays asked for = %v, want 1 for the program (:1.7)", w.holds)
	}
	w.do(PlayerStatusChanged{BusName: ignored.BusName, Status: StatusPlaying})
	short := w.noticesNamed("short pause not shown on the LEDs")
	if len(short) != 1 || short[0].Level != slog.LevelDebug ||
		attrs(short[0])[logattr.KeyPlayerBusName] != matched.BusName {
		t.Errorf("short pause notice = %v, want 1 debug notice for %s", short, matched.BusName)
	}
}

// When the matched name of a multi-name program is removed mid-hold while an
// ignored name stays on the same D-Bus connection, the hold is cleared at once
// so LEDs are dark and a later Elapsed does nothing and logs no
// "pause shown on the LEDs" line (MEDIA-02, MEDIA-09, ADR 0033, #278).
func TestMEDIA02_MEDIA09_RemovingMatchedNameClearsHoldWhileIgnoredStays(t *testing.T) {
	t.Run("ignored name stays alone after removal", func(t *testing.T) {
		w := started(t)
		ignored := withConn(player("kdeconnect.mpris_x", "Remote", ""), ":1.7")
		matched := withConn(player("firefox.a", "Firefox", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{ignored, matched}})
		w.do(PlayerStatusChanged{BusName: matched.BusName, Status: StatusPaused})
		if len(w.holds) != 1 {
			t.Fatalf("pause delays asked for = %v, want 1", w.holds)
		}
		h := w.holds[0]
		w.notices = nil

		w.do(PlayerRemoved{BusName: matched.BusName})
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if st := w.m.players[ignored.BusName].state; st.holdKey != "" || st.ledPlaying {
			t.Errorf("hold still active after matched name left: holdKey=%q ledPlaying=%v", st.holdKey, st.ledPlaying)
		}

		w.do(Elapsed(h))
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.last) != 0 {
			t.Errorf("settling cleared hold produced %v, want nothing", w.last)
		}
		if got := w.noticesNamed("pause shown on the LEDs"); len(got) != 0 {
			t.Errorf("cleared hold logged pause shown: %v", got)
		}
	})

	t.Run("later paused matched name does not inherit cleared hold", func(t *testing.T) {
		w := started(t)
		ignored := withConn(player("kdeconnect.mpris_x", "Remote", ""), ":1.7")
		matched := withConn(player("firefox.a", "Firefox", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{ignored, matched}})
		w.do(PlayerStatusChanged{BusName: matched.BusName, Status: StatusPaused})
		if len(w.holds) != 1 {
			t.Fatalf("pause delays asked for = %v, want 1", w.holds)
		}
		h := w.holds[0]

		w.do(PlayerRemoved{BusName: matched.BusName})
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)

		replacement := withStatus(withConn(player("firefox.b", "Firefox", ""), ":1.7"), StatusPaused)
		w.do(PlayerAdded{Player: replacement})
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)

		w.notices = nil
		w.do(Elapsed(h))
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
		if len(w.last) != 0 {
			t.Errorf("settling cleared hold produced %v, want nothing", w.last)
		}
		if got := w.noticesNamed("pause shown on the LEDs"); len(got) != 0 {
			t.Errorf("cleared hold logged pause shown: %v", got)
		}
	})
}

// A name whose PlaybackStatus the desktop adapter could not read arrives with
// an empty status. Joining a program whose other name already reported a
// status must not wipe it: R and ▶ stay lit and R still pauses the program,
// both for a name added later and for a snapshot (MEDIA-07, MEDIA-09, #278).
func TestMEDIA09_ANameWithUnknownStatusKeepsTheProgramsStatus(t *testing.T) {
	a := withConn(player("firefox.a", "Multi", ""), ":1.7")                 // Playing
	b := withStatus(withConn(player("firefox.b", "Multi", ""), ":1.7"), "") // unreadable
	for name, events := range map[string][]Event{
		"added":    {PlayerSnapshot{Players: []Player{a}}, PlayerAdded{Player: b}},
		"snapshot": {PlayerSnapshot{Players: []Player{a, b}}},
	} {
		t.Run(name, func(t *testing.T) {
			w := started(t)
			w.do(events...)
			w.wantLEDs(2, false, false, true)
			w.wantPlayLED(true)

			w.press(ButtonR, 2)
			w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: a.Connection, Command: CommandPause})
		})
	}
}

// The startup scan can publish a name as Playing, and the name's own queued
// first acquisition then reads it again, as Paused, and reports it as added
// without a removal. For a program with only this name, the LEDs follow that
// read at once, as they did before names were grouped, with no pause delay,
// even if the read caught a real short pause (MEDIA-01, MEDIA-09, ADR 0018,
// ADR 0033, #278). A program with more names: see
// TestMEDIA09_AKnownNameOfSeveralReadAgainWaitsForThePauseDelay.
func TestMEDIA09_AKnownNameReadAgainChangesTheLEDsAtOnce(t *testing.T) {
	for name, conn := range map[string]string{"with a connection": ":1.7", "without one": ""} {
		t.Run(name, func(t *testing.T) {
			w := started(t)
			tab := withConn(player("firefox.a", "Firefox", ""), conn)
			w.do(PlayerSnapshot{Players: []Player{tab}})
			w.wantLEDs(2, false, false, true)
			w.wantPlayLED(true)

			w.do(PlayerAdded{Player: withStatus(tab, StatusPaused)})
			w.wantLEDs(2, false, false, false)
			w.wantPlayLED(false)
			if len(w.holds) != 0 {
				t.Errorf("pause delays asked for = %v, want none", w.holds)
			}

			// And the other way round: Playing lights at once.
			w.do(PlayerAdded{Player: tab})
			w.wantLEDs(2, false, false, true)
			w.wantPlayLED(true)
			if len(w.holds) != 0 {
				t.Errorf("pause delays asked for = %v, want none", w.holds)
			}
		})
	}

	t.Run("a pause delay that is running ends", func(t *testing.T) {
		w := started(t)
		tab := withConn(player("firefox.a", "Firefox", ""), ":1.7")
		w.do(PlayerSnapshot{Players: []Player{tab}})
		w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
		if len(w.holds) != 1 {
			t.Fatalf("pause delays asked for = %v, want 1", w.holds)
		}
		held := w.holds[0]
		w.do(PlayerAdded{Player: withStatus(tab, StatusPaused)}) // the same status: nothing to refresh
		w.wantLEDs(2, false, false, true)

		w.do(PlayerAdded{Player: tab}) // read as Playing: lit, and the delay is over
		w.wantLEDs(2, false, false, true)
		w.do(Elapsed(held))
		w.wantLEDs(2, false, false, true) // the old timer does not darken it
	})
}

// A program with two names: the startup scan publishes both as Playing, and
// name a's queued first acquisition reads it again while a seek outside
// Apptrol briefly pauses the program. That read goes through the pause delay
// like any other pause: name b's queued Paused finds the status already
// Paused, so it could not start the delay afterwards, and R and ▶ would blink
// dark during the seek (MEDIA-01, MEDIA-09, ADR 0018, ADR 0033, #278).
//
//	snapshot a, b Playing → added a Paused → b Paused → a, b Playing
//	R, ▶:     lit             lit (delay)      lit        lit
func TestMEDIA09_AKnownNameOfSeveralReadAgainWaitsForThePauseDelay(t *testing.T) {
	a := withConn(player("firefox.a", "Multi", ""), ":1.7")
	b := withConn(player("firefox.b", "Multi", ""), ":1.7")

	t.Run("a short pause stays unshown", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.wantLEDs(2, false, false, true)
		w.wantPlayLED(true)

		w.do(PlayerAdded{Player: withStatus(a, StatusPaused)})
		w.wantLEDs(2, false, false, true)
		w.wantPlayLED(true)
		if len(w.holds) != 1 {
			t.Fatalf("pause delays asked for = %v, want 1", w.holds)
		}
		held := w.holds[0]

		w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused}) // the queued signal of the same pause
		w.wantLEDs(2, false, false, true)
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPlaying},
			PlayerStatusChanged{BusName: b.BusName, Status: StatusPlaying})
		w.do(Elapsed(held))
		w.wantLEDs(2, false, false, true)
		w.wantPlayLED(true)
	})

	t.Run("a pause that lasts shows after the delay", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.do(PlayerAdded{Player: withStatus(a, StatusPaused)})
		w.do(PlayerStatusChanged{BusName: b.BusName, Status: StatusPaused})
		if len(w.holds) != 1 {
			t.Fatalf("pause delays asked for = %v, want 1", w.holds)
		}
		w.wantLEDs(2, false, false, true)
		w.do(Elapsed(w.holds[0]))
		w.wantLEDs(2, false, false, false)
		w.wantPlayLED(false)
	})
}

// The desktop adapter sends a handover's PlayerRemoved at once, and the new
// owner's PlayerAdded only after the new owner's read, up to 2 s later. In
// between, R must not reach the former owner through the name it lost; a
// former owner that keeps another name keeps its program's state, pause hold
// included, and the new owner starts fresh (MEDIA-07, MEDIA-09, ADR 0018,
// ADR 0033, #278).
func TestMEDIA07_AHandoverRemovedBeforeTheNewOwnerIsAddedKeepsTheState(t *testing.T) {
	const program, other = ":1.7", ":1.9"
	a := withConn(player("firefox.a", "Multi", ""), program)
	b := withConn(player("firefox.b", "Multi", ""), program)

	t.Run("the program's only name", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{a}})
		w.do(PlayerRemoved{BusName: a.BusName})
		w.wantLEDs(2, false, false, false)
		w.press(ButtonR, 2)
		w.wantCommands() // nothing for the former owner
		w.do(PlayerAdded{Player: withConn(a, other)})
		w.wantLEDs(2, false, false, true)
		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: other, Command: CommandPause})
	})

	t.Run("the program keeps another name", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused}) // from outside: a pause delay for :1.7
		w.do(PlayerRemoved{BusName: a.BusName})
		w.wantLEDs(2, false, false, true) // b still holds the program's pause
		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: b.BusName, Connection: program, Command: CommandPlay})

		w.do(PlayerAdded{Player: withConn(a, other)})
		// The program's pause delay settles b only; a plays on :1.9.
		w.pauseDelayOver(program)
		w.wantLEDs(2, false, false, true)
		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: other, Command: CommandPause})
	})
}

// A command carries the connection of the program the mixer chose it for, so
// the adapter reaches that program even when the selected name has moved to
// another program that the mixer has not heard of yet. R sends one command per
// program, so a command sent through the moved name would pause the other
// program and leave the chosen one playing (MEDIA-04, MEDIA-07, ADR 0018,
// ADR 0033, #278). It carries the bus session too, so the adapter can drop it
// after a bus restart (DESK-02, #278).
func TestMEDIA07_ACommandCarriesTheConnectionOfTheProgramItWasChosenFor(t *testing.T) {
	const program, other = ":1.7", ":1.8"
	const session = 3 // the adapter's bus session the players were found on (DESK-02)
	a := withConn(player("firefox.a", "Multi", ""), program)
	b := withConn(player("firefox.b", "Multi", ""), program)
	a.BusSession, b.BusSession = session, session

	t.Run("R pauses", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		// Name a has moved to another program on the bus; the mixer has not
		// handled the handover yet, so it still sees the first program.
		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: program, BusSession: session, Command: CommandPause})

		// After the handover, the name belongs to the other program.
		w.do(PlayerRemoved{BusName: a.BusName}, PlayerAdded{Player: withConn(a, other)})
		w.press(ButtonR, 2) // the first program still plays through b
		w.wantCommands(
			PlayerCommand{BusName: a.BusName, Connection: other, BusSession: session, Command: CommandPause},
			PlayerCommand{BusName: b.BusName, Connection: program, BusSession: session, Command: CommandPause})
	})

	t.Run("R plays", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{withStatus(a, StatusPaused), withStatus(b, StatusPaused)}})
		w.press(ButtonR, 2)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: program, BusSession: session, Command: CommandPlay})
	})

	t.Run("the media keys", func(t *testing.T) {
		w := started(t)
		w.do(PlayerSnapshot{Players: []Player{a, b}})
		w.key(Play)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: program, BusSession: session, Command: CommandPause})
		w.do(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused})
		w.key(FastForward)
		w.wantCommands(PlayerCommand{BusName: a.BusName, Connection: program, BusSession: session, Command: CommandNext})
	})
}
