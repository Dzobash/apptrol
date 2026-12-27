package mixer

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
)

const silentSoloMessage = "solo on an app that is not playing; every other app is silent"

func soloAfter(acts []Action) After {
	for _, act := range acts {
		if wait, ok := act.(After); ok && wait.Reason == WaitSolo {
			return wait
		}
	}
	return After{}
}

func soloNotice(acts []Action) Notice {
	for _, act := range acts {
		if n, ok := act.(Notice); ok && n.Msg == silentSoloMessage {
			return n
		}
	}
	return Notice{}
}

func noticeAttr(n Notice, key string) any {
	for i := 0; i+1 < len(n.Attrs); i += 2 {
		if n.Attrs[i] == key {
			return n.Attrs[i+1]
		}
	}
	return nil
}

// Both sources must report before a missing or paused app is known. A
// restored solo has no button attribution, and waiting for the first valid
// configuration also restores it (SOLO-08, ADR 0051).
func TestSOLO08_RestoredSoloWaitsForKnownState(t *testing.T) {
	for _, tc := range []struct {
		name        string
		start       func() *Mixer
		first, last Event
	}{
		{"audio first", func() *Mixer { return New(testSetup(), State{Solo: 1}) },
			AudioSnapshot{}, PlayerSnapshot{}},
		{"players first", func() *Mixer { return New(testSetup(), State{Solo: 1}) },
			PlayerSnapshot{}, AudioSnapshot{}},
		{"configuration last", func() *Mixer { return NewWithoutConfig(State{Solo: 1}) },
			PlayerSnapshot{}, ConfigChanged{Setup: testSetup()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.start()
			m.Handle(ControllerConnected{})
			m.Handle(AudioLost{})
			if tc.name == "configuration last" {
				m.Handle(AudioSnapshot{})
			}
			acts := m.Handle(tc.first)
			if soloAfter(acts).Seq != 0 || soloNotice(acts).Msg != "" {
				t.Fatalf("first observation decided a silent solo: %v", acts)
			}
			acts = m.Handle(tc.last)
			n, wait := soloNotice(acts), soloAfter(acts)
			if n.Msg != silentSoloMessage || n.Level != slog.LevelInfo ||
				noticeAttr(n, logattr.KeySoloAppState) != "not_running" || noticeAttr(n, logattr.KeyButton) != nil ||
				noticeAttr(n, logattr.KeySoloPlayerEvidence) != "no matching player reported" {
				t.Fatalf("restored solo notice = %+v", n)
			}
			led := LED{Button: ButtonS, Column: 1}
			if wait.Seq == 0 || wait.Key != "slider1" || m.ledPatterns[led] != leds.On {
				t.Fatalf("before expiry, wait = %+v, S = %v", wait, m.ledPatterns[led])
			}
			acts = m.Handle(Elapsed(wait))
			if !slices.Contains(acts, Action(SetLED{led, leds.Blink})) || m.Snapshot().Solo != 1 {
				t.Fatalf("expected blink without changing solo: %v", acts)
			}
			if acts := m.Handle(PlayerSnapshot{}); soloNotice(acts).Msg != "" || soloAfter(acts).Seq != 0 {
				t.Fatalf("same silent state started another notice or wait: %v", acts)
			}
		})
	}
}

// A matched source can prove playback by itself. That first known state
// decides the press log even if the second source arrives later (SOLO-08, ADR 0051).
func TestSOLO08_PlayingFromEitherKnownSource(t *testing.T) {
	for _, tc := range []struct {
		name           string
		playing, empty Event
		stop           Event
	}{
		{"stream", AudioSnapshot{Streams: []Stream{spotify}}, PlayerSnapshot{}, StreamRemoved{ID: spotify.ID}},
		{"player", PlayerSnapshot{Players: []Player{spotifyPlayer}}, AudioSnapshot{}, PlayerRemoved{BusName: spotifyPlayer.BusName}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(testSetup(), State{})
			m.Handle(tc.playing)
			acts := m.Handle(ButtonPressed{ButtonS, 1})
			if soloAfter(acts).Seq != 0 || soloNotice(acts).Msg != "" {
				t.Fatalf("playing with one known source decided silence: %v", acts)
			}
			m.Handle(tc.empty)
			acts = m.Handle(tc.stop)
			if soloAfter(acts).Seq == 0 || soloNotice(acts).Msg != "" {
				t.Fatalf("later silence should start a wait without another info record: %v", acts)
			}
		})
	}
}

// Loss of either source ends a wait or blink, and only its next snapshot
// restores knowledge. Absence of playback must be observed again for 2 s
// (SOLO-08, ADR 0051).
func TestSOLO08_SourceLossInvalidatesWaitAndBlink(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		lost, incremental, resume Event
	}{
		{"audio", AudioLost{}, StreamAdded{Stream: spotify}, AudioSnapshot{}},
		{"players", DesktopDisconnected{}, PlayerAdded{Player: spotifyPlayer}, PlayerSnapshot{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := New(testSetup(), State{})
			m.Handle(AudioSnapshot{})
			m.Handle(PlayerSnapshot{})
			first := soloAfter(m.Handle(ButtonPressed{ButtonS, 1}))
			if first.Seq == 0 {
				t.Fatal("expected wait before loss")
			}
			led := LED{Button: ButtonS, Column: 1}
			m.Handle(tc.lost)
			if acts := m.Handle(tc.lost); len(acts) != 0 {
				t.Fatalf("duplicate loss produced actions: %v", acts)
			}
			m.Handle(tc.incremental)
			if acts := m.Handle(Elapsed(first)); len(acts) != 0 || m.ledPatterns[led] != leds.On {
				t.Fatalf("stale expiry changed steady S during the outage: %v", acts)
			}
			second := soloAfter(m.Handle(tc.resume))
			if second.Seq <= first.Seq {
				t.Fatalf("reconnect wait = %+v, want a new sequence after %+v", second, first)
			}
			m.Handle(Elapsed(second))
			if m.ledPatterns[led] != leds.Blink {
				t.Fatal("S did not blink after the full post-reconnect wait")
			}
			// The outage's own 2 s wait starts too (LED-12, ADR 0051).
			acts := slices.DeleteFunc(m.Handle(tc.lost), func(a Action) bool { return a == After{Reason: WaitAudio, Seq: m.waitSeq} })
			if !slices.Equal(acts, []Action{SetLED{led, leds.On}}) {
				t.Fatalf("loss should restore steady S without a solo log: %v", acts)
			}
		})
	}
}

// Playback uses current sources while Status still reads retained streams.
// Losing audio cannot let a stale playing stream settle a new press's info
// record before the real state is known (SOLO-08, ADR 0051).
func TestSOLO08_AudioOutageKeepsStatusStreamButDefersSoloNotice(t *testing.T) {
	m := New(testSetup(), State{})
	m.Handle(AudioSnapshot{Streams: []Stream{spotify}})
	m.Handle(AudioLost{})
	acts := m.Handle(ButtonPressed{ButtonS, 1})
	if _, _, playing := m.SoloStatus(); !playing || soloNotice(acts).Msg != "" || soloAfter(acts).Seq != 0 {
		t.Fatalf("retained stream should affect Status only: %v", acts)
	}
	acts = m.Handle(PlayerSnapshot{})
	if soloNotice(acts).Msg != "" || soloAfter(acts).Seq != 0 {
		t.Fatalf("player list alone settled the silent solo: %v", acts)
	}
	paused := spotify
	paused.Corked = true
	acts = m.Handle(AudioSnapshot{Streams: []Stream{paused}})
	n := soloNotice(acts)
	if n.Msg != silentSoloMessage || noticeAttr(n, logattr.KeySoloAppState) != "paused" ||
		noticeAttr(n, logattr.KeyButton) != "S1" || soloAfter(acts).Seq == 0 {
		t.Fatalf("first known silence should log with the original button and start a wait: %v", acts)
	}
}

// S starts its own wait as soon as the player reports Paused, while R still
// shows playback during its separate hold (SOLO-08, ADR 0051).
func TestSOLO08_UsesThePlayersActualStatus(t *testing.T) {
	m := New(testSetup(), State{})
	m.Handle(AudioSnapshot{})
	m.Handle(PlayerSnapshot{Players: []Player{spotifyPlayer}})
	m.Handle(ButtonPressed{ButtonS, 1})
	acts := m.Handle(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPaused})
	r := LED{Button: ButtonR, Column: 1}
	if soloAfter(acts).Seq == 0 || m.ledPatterns[r] != leds.On {
		t.Fatalf("solo wait should start while R is still held on: %v", acts)
	}
}

// An S press restarts the feedback for a new solo. A stale expiry from before
// moving away cannot blink the same column after returning (SOLO-08, ADR 0051).
func TestSOLO08_NewPressStartsOver(t *testing.T) {
	m := New(testSetup(), State{})
	m.Handle(AudioSnapshot{})
	m.Handle(PlayerSnapshot{})
	first := soloAfter(m.Handle(ButtonPressed{ButtonS, 1}))
	second := soloAfter(m.Handle(ButtonPressed{ButtonS, 2}))
	acts := m.Handle(ButtonPressed{ButtonS, 1})
	third, notice := soloAfter(acts), soloNotice(acts)
	if first.Seq == 0 || second.Seq <= first.Seq || third.Seq <= second.Seq || third.Key != first.Key ||
		noticeAttr(notice, logattr.KeyButton) != "S1" {
		t.Fatalf("each new solo needs its own wait and attribution: %v, %v, %v, %+v", first, second, third, notice)
	}
	for _, wait := range []After{first, second} {
		if acts := m.Handle(Elapsed(wait)); len(acts) != 0 {
			t.Fatalf("replaced wait changed the new solo: %v", acts)
		}
	}
	led := LED{Button: ButtonS, Column: 1}
	m.Handle(Elapsed(third))
	if m.ledPatterns[led] != leds.Blink {
		t.Fatal("current wait did not start blink")
	}
	m.Handle(ButtonPressed{ButtonS, 1})
	if m.ledPatterns[led] != leds.Off || m.Snapshot().Solo != 0 {
		t.Fatal("ending solo did not turn S off")
	}
}

// The 2 s expiry checks the state again, so a later event that forgets to end
// the wait cannot make S blink while the soloed app plays (SOLO-08, ADR 0051).
func TestSOLO08_ExpiryWhilePlayingDoesNotBlink(t *testing.T) {
	m := New(testSetup(), State{})
	m.Handle(ControllerConnected{})
	m.Handle(AudioSnapshot{Streams: []Stream{spotify}})
	m.Handle(PlayerSnapshot{})
	m.Handle(ButtonPressed{ButtonS, 1})
	var a actions
	m.soloElapsed(&a) // as if a stale wait had survived while the app plays
	if m.soloFeedback.blink {
		t.Fatal("S blinks for an app that plays")
	}
	m.solo = 0
	m.soloElapsed(&a) // no solo: nothing to do
	if m.soloFeedback.blink {
		t.Fatal("S blinks with no solo")
	}
}

// The S blink and the Status line follow the program, not one name's record:
// the names on one D-Bus connection are one player, and soloPlayback reads
// their shared status (SOLO-08, MEDIA-09, ADR 0051, ADR 0033, #278). The
// mixer keeps each name's Status in step today; the test puts one out of step
// on purpose, so a read of the per-name field fails it.
func TestSOLO08_MEDIA09_SoloFollowsTheProgramNotOneName(t *testing.T) {
	a := withConn(player("spotify", "Spotify", "spotify"), ":1.7")
	b := withConn(player("spotify.second", "Spotify", "spotify"), ":1.7")
	led := LED{Button: ButtonS, Column: 1}
	start := func(t *testing.T) *Mixer {
		t.Helper()
		m := New(testSetup(), State{})
		m.Handle(ControllerConnected{})
		m.Handle(AudioSnapshot{})
		m.Handle(PlayerSnapshot{Players: []Player{a, b}})
		if acts := m.Handle(ButtonPressed{ButtonS, 1}); soloAfter(acts).Seq != 0 {
			t.Fatalf("a playing program started the silent-solo wait: %v", acts)
		}
		return m
	}

	t.Run("a paused program blinks although one name's record says Playing", func(t *testing.T) {
		m := start(t)
		wait := soloAfter(m.Handle(PlayerStatusChanged{BusName: a.BusName, Status: StatusPaused}))
		if wait.Seq == 0 {
			t.Fatal("the program's pause did not start the silent-solo wait")
		}
		m.players[b.BusName].Status = StatusPlaying // out of step with the program
		m.Handle(Elapsed(wait))
		if m.ledPatterns[led] != leds.Blink {
			t.Errorf("S = %v, want it blinking for the paused program", m.ledPatterns[led])
		}
		if _, _, playing := m.SoloStatus(); playing {
			t.Error("Status says the paused program plays")
		}
	})

	t.Run("a playing program stays steady although every name's record says Paused", func(t *testing.T) {
		m := start(t)
		for _, p := range m.players {
			p.Status = StatusPaused // out of step with the program
		}
		var acts actions
		m.soloElapsed(&acts) // as if a stale wait had survived
		if m.soloFeedback.blink {
			t.Error("S blinks for a program that plays")
		}
		if _, _, playing := m.SoloStatus(); !playing {
			t.Error("Status says the playing program does not play")
		}
	})
}
