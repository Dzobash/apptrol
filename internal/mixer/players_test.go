package mixer

import (
	"log/slog"
	"testing"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// Media players (MEDIA-01 to MEDIA-03, DESK-02). The test layout has Spotify
// on slider1, the browser (firefox, vivaldi) on slider2, Discord on slider3,
// the microphone on slider8 and games (steam) on knob1.

func player(name, identity, desktopEntry string) Player {
	return Player{BusName: mprisPrefix + name, Identity: identity, DesktopEntry: desktopEntry, Status: "Playing"}
}

var (
	spotifyPlayer = player("spotify", "Spotify", "spotify")
	vlcPlayer     = player("vlc", "VLC media player", "vlc")
	phonePlayer   = player("kdeconnect.mpris_0123", "Spotify - <phone name>", "org.kde.kdeconnect.app")
)

// wantPlayer checks which target a player belongs to, and what matched.
func (w *world) wantPlayer(p Player, target, matchedBy string) {
	w.t.Helper()
	info, ok := w.m.players[p.BusName]
	if !ok {
		w.t.Fatalf("player %s unknown", p.BusName)
	}
	if info.target != target || info.matchedBy != matchedBy {
		w.t.Errorf("player %s: target %q by %q, want %q by %q", p.BusName, info.target, info.matchedBy, target, matchedBy)
	}
}

func TestMEDIA01_PlayersAreFollowed(t *testing.T) {
	w := started(t)
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer}})
	w.do(PlayerAdded{Player: vlcPlayer})
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: "Paused"})
	w.do(PlayerStatusChanged{BusName: mprisPrefix + "unknown", Status: "Playing"}) // never seen: ignored
	if got := w.m.players[spotifyPlayer.BusName].Status; got != "Paused" {
		t.Errorf("status = %q, want Paused", got)
	}
	w.do(PlayerRemoved{BusName: vlcPlayer.BusName})
	if _, still := w.m.players[vlcPlayer.BusName]; still {
		t.Error("removed player is still known")
	}
}

func TestDESK02_SnapshotReplacesPlayers(t *testing.T) {
	w := started(t)
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer, vlcPlayer}})
	w.wantLEDs(1, false, false, true)                  // Spotify plays and has a player
	w.do(PlayerSnapshot{Players: []Player{vlcPlayer}}) // after a reconnect
	if len(w.m.players) != 1 {
		t.Errorf("players = %v, want only VLC", w.m.players)
	}
	w.wantLEDs(1, false, false, false) // its player is gone: R can do nothing
}

func TestMEDIA02_OtherDevicesProxiesAndDuplicatesAreIgnored(t *testing.T) {
	w := started(t)
	proxy := player("playerctld", "playerctld", "")
	duplicate := player("plasma-browser-integration", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{phonePlayer, proxy, duplicate}})
	for _, p := range []Player{phonePlayer, proxy, duplicate} {
		w.wantPlayer(p, "", "") // the phone says "Spotify", but is never matched
	}
	if got := w.noticeAttr("media player ignored", logattr.KeyPlayerIgnoredReason); got != "other_device" {
		t.Errorf("first ignored reason = %v", got)
	}
	for _, n := range w.notices {
		if n.Msg == "media player ignored" && n.Level != slog.LevelDebug {
			t.Errorf("ignored players are logged at %v, want debug", n.Level)
		}
	}
}

func TestMEDIA03_PlayersMatchByNameIdentityOrDesktopEntry(t *testing.T) {
	w := started(t)
	firefox := player("firefox.instance_1_42", "Mozilla firefox_firefox", "firefox_firefox")
	chromeLike := player("chromium.instance1234", "Vivaldi", "") // a Chromium browser without DesktopEntry
	game := player("bigpicture", "Big Picture", "steam")
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer, firefox, chromeLike, game}})
	w.wantPlayer(spotifyPlayer, "spotify", "bus_name")
	w.wantPlayer(firefox, "browser", "bus_name") // without ".instance…"
	w.wantPlayer(chromeLike, "browser", "identity")
	w.wantPlayer(game, "games", "desktop_entry") // a knob's app too
	w.wantNotice(slog.LevelInfo, "media player matched")
}

func TestMEDIA03_UnmatchedPlayersAreLoggedAtDebug(t *testing.T) {
	w := started(t)
	other := player("chromium.instance5678", "Wavebox", "") // "chromium" is in no match list
	w.do(PlayerAdded{Player: other})
	w.wantPlayer(other, "", "")
	w.wantNotice(slog.LevelDebug, "media player not matched")
}

func TestMEDIA03_TheFirstControlWins(t *testing.T) {
	w := started(t)
	both := player("spotify", "Spotify", "firefox") // matches slider1 and slider2
	w.do(PlayerAdded{Player: both})
	w.wantPlayer(both, "spotify", "bus_name")
}

func TestMEDIA03_InputsHaveNoPlayers(t *testing.T) {
	w := started(t)
	p := player("goxlr", "GoXLR", "") // the microphone's match fragment
	w.do(PlayerAdded{Player: p})
	w.wantPlayer(p, "", "")
}

func TestMEDIA03_PlayerNameDropsTheInstance(t *testing.T) {
	for bus, want := range map[string]string{
		mprisPrefix + "chromium.instance1234": "chromium",
		mprisPrefix + "vivaldi.instance42":    "vivaldi",
		mprisPrefix + "spotify":               "spotify",
		mprisPrefix + "vlc.instance1":         "vlc",
	} {
		if got := playerName(bus); got != want {
			t.Errorf("playerName(%s) = %q, want %q", bus, got, want)
		}
	}
}

func TestMEDIA03_ConfigChangeMatchesAgain(t *testing.T) {
	w := started(t)
	w.do(PlayerAdded{Player: spotifyPlayer})
	setup := testSetup()
	delete(setup.Assignments, Control{Slider, 1})
	setup.Assignments[Control{Slider, 4}] = "spotify"
	w.notices = nil
	w.do(ConfigChanged{setup})
	w.wantPlayer(spotifyPlayer, "spotify", "bus_name")
	if got := w.noticeAttr("media player matched", logattr.KeyControl); got != "slider4" {
		t.Errorf("matched again on %v, want slider4", got)
	}

	// A reload that changes nothing for the player logs nothing about it.
	w.notices = nil
	w.do(ConfigChanged{setup})
	for _, n := range w.notices {
		if n.Msg == "media player matched" {
			t.Errorf("unchanged player logged again: %v", n)
		}
	}
}

// Losing the session bus clears stale player state during the outage so R,
// transport ▶ and the solo Status line do not stay lit without a bus, while
// an uncorked audio stream still keeps solo active and audio controls keep
// working (DESK-02, MEDIA-09, SVC-13, ADR 0033).
func TestDESK02_DisconnectClearsStalePlaybackIndicators(t *testing.T) {
	w := newWorld(t, testSetup(), State{})
	w.do(ControllerConnected{})
	// Only Spotify has an uncorked audio stream; Browser has none, so Browser's
	// playback status comes solely from its MPRIS player.
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	tab := player("firefox.instance_1_1", "Firefox", "firefox")
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer, tab}})

	// Solo Browser (no uncorked stream): active solely because of the player.
	w.press(ButtonS, 2)
	w.wantLEDs(1, false, false, true)
	w.wantLEDs(2, true, false, true)
	w.wantPlayLED(true)
	if col, name, playing := w.m.SoloStatus(); col != 2 || name != "Browser" || !playing {
		t.Fatalf("before disconnect: SoloStatus = (%d, %q, %v), want (2, Browser, true)", col, name, playing)
	}

	// Session bus disconnects: R and ▶ go dark immediately, and Browser's solo
	// drops to not playing because it has no uncorked audio stream.
	w.do(DesktopDisconnected{})
	if len(w.m.players) != 0 {
		t.Fatalf("during outage: players = %v, want empty", w.m.players)
	}
	w.wantLEDs(1, false, false, false)
	w.wantLEDs(2, true, false, false)
	w.wantLEDs(8, true, true, true) // microphone R stays lit (LED-04)
	w.wantPlayLED(false)
	if col, name, playing := w.m.SoloStatus(); col != 2 || name != "Browser" || playing {
		t.Fatalf("during outage (no stream): SoloStatus = (%d, %q, %v), want (2, Browser, false)", col, name, playing)
	}

	// Media buttons do nothing during the outage (DESK-02).
	w.commands = nil
	w.press(ButtonR, 1)
	w.press(ButtonR, 2)
	w.key(Play)
	w.wantCommands()

	// Audio controls keep working during the outage, and soloing Spotify (which
	// has a still-playing uncorked audio stream) still reports playing (DESK-02, SVC-13).
	w.move(Slider, 1, 64)
	if got := w.streamVol[spotify.ID]; got != Volume(64) {
		t.Errorf("during outage: spotify volume = %v, want %v", got, Volume(64))
	}
	w.press(ButtonS, 1)
	if col, name, playing := w.m.SoloStatus(); col != 1 || name != "Spotify" || !playing {
		t.Fatalf("during outage (with stream): SoloStatus = (%d, %q, %v), want (1, Spotify, true)", col, name, playing)
	}
	w.wantLEDs(1, true, false, false) // R stays dark without a bus (MEDIA-09)
	w.wantPlayLED(false)

	// Reconnect restores the new snapshot: tab disappeared while disconnected,
	// spotifyPlayer is still playing.
	w.do(PlayerSnapshot{Players: []Player{spotifyPlayer}})
	w.wantLEDs(1, true, false, true)
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(true)
	w.press(ButtonS, 2)
	if col, name, playing := w.m.SoloStatus(); col != 2 || name != "Browser" || playing {
		t.Fatalf("after reconnect (player disappeared): SoloStatus = (%d, %q, %v), want (2, Browser, false)", col, name, playing)
	}
}

// Disconnecting the session bus ends any running pause hold at once, and a
// stale pause timer from before the disconnect cannot end the hold of a
// replacement player under the same bus name after reconnect (DESK-02,
// MEDIA-09, ADR 0033).
func TestDESK02_MEDIA09_DisconnectEndsPauseHoldAndStaleTimerCannotAffectReplacement(t *testing.T) {
	w := started(t)
	tab := player("firefox.instance_1_1", "Firefox", "firefox")
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.wantLEDs(2, false, false, true) // still lit during the 500 ms pause hold
	w.wantPlayLED(true)
	if len(w.holds) != 1 {
		t.Fatalf("holds = %v, want 1", w.holds)
	}
	stale := w.holds[0]

	// Bus disconnects during the hold: LEDs darken immediately without waiting
	// for the pause timer.
	w.do(DesktopDisconnected{})
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(false)

	// Stale timer arriving during the outage is ignored and logs nothing.
	w.notices = nil
	w.do(PlayerPauseSettled(stale))
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(false)
	if got := w.noticesNamed("pause shown on the LEDs"); len(got) != 0 {
		t.Errorf("stale timer during outage logged: %v", got)
	}

	// Reconnect brings a replacement player under the same bus name, which then
	// pauses and starts a new hold. The stale timer must not end it.
	w.do(PlayerSnapshot{Players: []Player{tab}})
	w.wantLEDs(2, false, false, true)
	w.wantPlayLED(true)
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.do(PlayerPauseSettled(stale))
	w.wantLEDs(2, false, false, true)
	w.wantPlayLED(true)

	// The replacement player's own timer ends the hold normally.
	w.pauseDelayOver(tab.BusName)
	w.wantLEDs(2, false, false, false)
	w.wantPlayLED(false)
}
