package service

import (
	"strings"
	"testing"
	"unicode"

	"github.com/Dzobash/apptrol/internal/mixer"
)

func TestSVC13_StatusNamesActiveSolo(t *testing.T) {
	e := newEnv(t, testConfig)
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
	e.waitStatus(statusLine("controller connected · solo on slider 1 (Spotify)"))
	e.send(mixer.StreamCorkChanged{ID: spotify.ID, Corked: true})
	e.waitStatus(statusLine("controller connected · solo on slider 1 (Spotify not playing)"))
	e.send(mixer.StreamCorkChanged{ID: spotify.ID, Corked: false})
	e.waitStatus(statusLine("controller connected · solo on slider 1 (Spotify)"))
	e.send(mixer.StreamRemoved{ID: spotify.ID})
	e.waitStatus(statusLine("controller connected · solo on slider 1 (Spotify not playing)"))
	e.send(mixer.StreamAdded{Stream: spotify})
	e.waitStatus(statusLine("controller connected · solo on slider 1 (Spotify)"))

	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 2})
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser)"))
	e.send(mixer.ControllerDisconnected{})
	e.waitStatus(statusLine("controller not found · solo on slider 2 (Browser)"))
	e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "test-session"})
	e.waitStatus(statusLine("controller released (another user in front) · solo on slider 2 (Browser)"))
	e.send(mixer.SeatChanged{Front: mixer.FrontThisUser})
	e.waitStatus(statusLine("controller not found · solo on slider 2 (Browser)"))
	e.send(mixer.ControllerConnected{Releases: 1}) // the new session's connect, after the release (TRAY-02)
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser)"))
	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 2})
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))
}

func TestSVC13_StatusSoloFollowsMediaPlayer(t *testing.T) {
	e := newEnv(t, testConfig)
	e.audio.snapshot.Streams = nil
	e.desktop = &fakeDesktop{in: make(chan mixer.Event, 4)}
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))
	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 2})
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser not playing)"))

	p := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox", Identity: "Firefox", Status: mixer.StatusPlaying}
	e.desktop.in <- mixer.PlayerAdded{Player: p}
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser)"))
	e.desktop.in <- mixer.PlayerStatusChanged{BusName: p.BusName, Status: mixer.StatusPaused}
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser not playing)"))
	e.desktop.in <- mixer.PlayerStatusChanged{BusName: p.BusName, Status: mixer.StatusPlaying}
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser)"))
	e.desktop.in <- mixer.PlayerRemoved{BusName: p.BusName}
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser not playing)"))
}

func TestSVC13_StatusSoloUsesEitherPlayingSignalAndOnlySendsChanges(t *testing.T) {
	setup := mixer.Setup{
		Targets: map[string]mixer.Target{
			"app": {Name: "Example app", Match: []string{"example"}},
		},
		Assignments: map[mixer.Control]string{{Kind: mixer.Slider, Column: 5}: "app"},
	}
	f := &fakeStatus{}
	s := &service{m: mixer.New(setup, mixer.State{Solo: 5}), connected: true, controls: 1, o: Options{Status: f}}
	p := mixer.Player{BusName: "org.mpris.MediaPlayer2.example", Status: mixer.StatusPlaying}
	for i, step := range []struct {
		event mixer.Event
		name  string
	}{
		{mixer.PlayerAdded{Player: p}, "Example app"},
		{mixer.StreamAdded{Stream: mixer.Stream{ID: 1, AppName: "example"}}, "Example app"},
		{mixer.PlayerStatusChanged{BusName: p.BusName, Status: mixer.StatusPaused}, "Example app"},
		{mixer.StreamCorkChanged{ID: 1, Corked: true}, "Example app not playing"},
		{mixer.StreamAdded{Stream: mixer.Stream{ID: 2, AppName: "example"}}, "Example app"},
		{mixer.StreamRemoved{ID: 1}, "Example app"},
		{mixer.StreamRemoved{ID: 2}, "Example app not playing"},
		{mixer.StreamAdded{Stream: mixer.Stream{ID: 3, AppName: "unrelated"}}, "Example app not playing"},
		{mixer.PlayerAdded{Player: mixer.Player{BusName: "org.mpris.MediaPlayer2.unrelated", Status: mixer.StatusPlaying}}, "Example app not playing"},
	} {
		before, count := f.last(), len(f.list())
		s.m.Handle(step.event)
		s.updateStatus()
		want := statusLine("controller connected · solo on slider 5 (" + step.name + ")")
		if got := f.last(); got != want {
			t.Fatalf("step %d: status = %q, want %q", i, got, want)
		}
		if before != want {
			count++
		}
		if got := len(f.list()); got != count {
			t.Fatalf("step %d: sent %d lines, want %d", i, got, count)
		}
	}
	setup.Targets["app"] = mixer.Target{Name: "Renamed app", Match: []string{"example"}}
	s.m.Handle(mixer.ConfigChanged{Setup: setup})
	s.updateStatus()
	if got, want := f.last(), statusLine("controller connected · solo on slider 5 (Renamed app not playing)"); got != want {
		t.Fatalf("reloaded status = %q, want %q", got, want)
	}
	s.stopping = true
	s.updateStatus()
	if got := f.last(); got != statusLine("stopping") {
		t.Fatalf("shutdown status = %q", got)
	}
	s.stopping = false
	delete(setup.Assignments, mixer.Control{Kind: mixer.Slider, Column: 5})
	s.m.Handle(mixer.ConfigChanged{Setup: setup})
	s.controls = 0
	s.updateStatus()
	if got, want := f.last(), statusLine("controller connected · 0 controls assigned"); got != want {
		t.Fatalf("removed assignment status = %q, want %q", got, want)
	}
}

func TestSVC13_StatusSoloWaitsForValidConfiguration(t *testing.T) {
	s := &service{m: mixer.NewWithoutConfig(mixer.State{Solo: 5}), connected: true}
	if got := s.statusText(); got != "waiting for a valid configuration" {
		t.Fatalf("waiting status = %q", got)
	}
	s.m.Handle(mixer.ConfigChanged{Setup: mixer.Setup{
		Targets:     map[string]mixer.Target{"app": {Name: "Example app"}},
		Assignments: map[mixer.Control]string{{Kind: mixer.Slider, Column: 5}: "app"},
	}})
	if got, want := s.statusText(), "controller connected · solo on slider 5 (Example app not playing)"; got != want {
		t.Fatalf("restored status = %q, want %q", got, want)
	}
}

func TestSVC13_StatusRestoresSoloWithPlayback(t *testing.T) {
	setup := mixer.Setup{
		Targets:     map[string]mixer.Target{"app": {Name: "Example app", Match: []string{"example"}}},
		Assignments: map[mixer.Control]string{{Kind: mixer.Slider, Column: 5}: "app"},
	}
	for _, tc := range []struct {
		name  string
		event mixer.Event
	}{
		{"stream", mixer.AudioSnapshot{Streams: []mixer.Stream{{ID: 1, AppName: "example"}}}},
		{"player", mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: "org.mpris.MediaPlayer2.example", Status: mixer.StatusPlaying}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &service{m: mixer.New(setup, mixer.State{Solo: 5}), connected: true}
			s.m.Handle(tc.event)
			if got, want := s.statusText(), "controller connected · solo on slider 5 (Example app)"; got != want {
				t.Fatalf("restored status = %q, want %q", got, want)
			}
		})
	}
}

// Losing the session bus clears stale player indicators on R, transport ▶ and
// the solo Status line, while keeping solo active if an uncorked audio stream
// is still playing and keeping audio controls working (DESK-02, MEDIA-09,
// SVC-13, ADR 0033).
func TestSVC13_DESK02_StatusSoloClearsStalePlayerOnBusDisconnect(t *testing.T) {
	e := newEnv(t, testConfig)
	// Spotify has an uncorked stream; Browser has none.
	e.audio.snapshot.Streams = []mixer.Stream{spotify}
	e.desktop = &fakeDesktop{in: make(chan mixer.Event, 8)}
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	r1 := mixer.LED{Button: mixer.ButtonR, Column: 1}
	r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
	play := mixer.LED{Transport: mixer.Play}

	spotifyP := mixer.Player{BusName: "org.mpris.MediaPlayer2.spotify", Identity: "Spotify", Status: mixer.StatusPlaying}
	browserP := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox", Identity: "Firefox", Status: mixer.StatusPlaying}
	e.desktop.in <- mixer.PlayerSnapshot{Players: []mixer.Player{spotifyP, browserP}}
	e.eventually("R and ▶ lit before disconnect", func() bool {
		return e.ctl.led(r1) && e.ctl.led(r2) && e.ctl.led(play)
	})

	// Solo Browser (no uncorked stream): active solely because of browserP.
	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 2})
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser)"))

	// Session bus disconnects: R and ▶ turn off, Browser solo becomes not playing.
	e.desktop.in <- mixer.DesktopDisconnected{}
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser not playing)"))
	e.eventually("R and ▶ dark during outage", func() bool {
		return !e.ctl.led(r1) && !e.ctl.led(r2) && !e.ctl.led(play)
	})

	// Audio controls keep working during the outage, and soloing Spotify (which
	// has a still-playing uncorked stream) still reports Spotify as playing.
	e.send(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 64})
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: mixer.Volume(64)})
	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
	e.waitStatus(statusLine("controller connected · solo on slider 1 (Spotify)"))

	// Reconnect restores the new snapshot (browserP disappeared while disconnected).
	e.desktop.in <- mixer.PlayerSnapshot{Players: []mixer.Player{spotifyP}}
	e.eventually("R1 and ▶ restored after reconnect", func() bool {
		return e.ctl.led(r1) && !e.ctl.led(r2) && e.ctl.led(play)
	})
	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 2})
	e.waitStatus(statusLine("controller connected · solo on slider 2 (Browser not playing)"))
}

// A configured display name with embedded line breaks or control characters
// must still produce a single readable Status line without altering the name
// kept in the mixer or config (SVC-13, ADR 0007).
func TestSVC13_StatusSoloKeepsMultilineNamesOnOneLine(t *testing.T) {
	for _, tc := range []struct {
		name     string
		rawName  string
		wantName string
	}{
		{name: "line feed", rawName: "Player\nOne", wantName: "Player One"},
		{name: "carriage return and crlf", rawName: "Player\rTwo\r\n\nThree", wantName: "Player Two Three"},
		{name: "unicode with line break", rawName: "Café\nМузыка 🎵", wantName: "Café Музыка 🎵"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setup := mixer.Setup{
				Targets:     map[string]mixer.Target{"app": {Name: tc.rawName, Match: []string{"example"}}},
				Assignments: map[mixer.Control]string{{Kind: mixer.Slider, Column: 5}: "app"},
			}
			f := &fakeStatus{}
			s := &service{m: mixer.New(setup, mixer.State{Solo: 5}), connected: true, controls: 1, o: Options{Status: f}}

			s.updateStatus()
			wantPaused := statusLine("controller connected · solo on slider 5 (" + tc.wantName + " not playing)")
			if got := f.last(); got != wantPaused {
				t.Fatalf("paused status = %q, want %q", got, wantPaused)
			}
			if strings.ContainsFunc(f.last(), func(r rune) bool {
				return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
			}) {
				t.Fatalf("paused status contains a line break or control: %q", f.last())
			}

			// Duplicate suppression: a second update or unrelated stream must not resend.
			s.m.Handle(mixer.StreamAdded{Stream: mixer.Stream{ID: 9, AppName: "unrelated"}})
			s.updateStatus()
			if got := len(f.list()); got != 1 {
				t.Fatalf("after unchanged update: sent %d lines, want 1", got)
			}

			// Active playback drops the "not playing" suffix and sends once.
			s.m.Handle(mixer.StreamAdded{Stream: mixer.Stream{ID: 1, AppName: "example"}})
			s.updateStatus()
			wantPlaying := statusLine("controller connected · solo on slider 5 (" + tc.wantName + ")")
			if got := f.last(); got != wantPlaying {
				t.Fatalf("playing status = %q, want %q", got, wantPlaying)
			}
			if got := len(f.list()); got != 2 {
				t.Fatalf("after playback start: sent %d lines, want 2", got)
			}

			s.updateStatus()
			if got := len(f.list()); got != 2 {
				t.Fatalf("after duplicate playing update: sent %d lines, want 2", got)
			}

			if _, gotRaw, _ := s.m.SoloStatus(); gotRaw != tc.rawName {
				t.Fatalf("mixer SoloStatus name = %q, want unchanged %q", gotRaw, tc.rawName)
			}
		})
	}
}

// Every kind of line break and control becomes one space, and ordinary Unicode
// (combining marks, right-to-left text, joined emoji) is kept as it is
// (SVC-13, ADR 0007).
func TestSVC13_OneLineNameRules(t *testing.T) {
	for _, tc := range [][2]string{
		{"A\tB", "A B"},
		{"A\u0085B", "A B"}, // NEL is a C1 control
		{"A\u2028B\u2029C", "A B C"},
		{"A\v\fB", "A B"},
		{"\nA\n", "A"},
		{"e\u0301 \u05E9\u05DC\u05D5\u05DD 👩‍💻", "e\u0301 \u05E9\u05DC\u05D5\u05DD 👩‍💻"},
	} {
		if got := oneLineName(tc[0]); got != tc[1] {
			t.Errorf("oneLineName(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}
