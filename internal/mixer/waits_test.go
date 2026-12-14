package mixer

import "testing"

// Two players can start waits together. An event with the wrong reason, wrong
// key or a consumed sequence cannot settle a pause (LED-10, MEDIA-09, ADR 0051,
// ADR 0015).
func TestLED10_PauseWaitsKeepIndependentSequences(t *testing.T) {
	w := started(t)
	tab := player("firefox", "Firefox", "")
	w.do(PlayerSnapshot{Players: []Player{tab, spotifyPlayer}})
	w.do(PlayerStatusChanged{BusName: tab.BusName, Status: StatusPaused})
	w.do(PlayerStatusChanged{BusName: spotifyPlayer.BusName, Status: StatusPaused})
	if len(w.holds) != 2 {
		t.Fatalf("pause waits = %v, want two", w.holds)
	}
	first, second := w.holds[0], w.holds[1]
	if first.Reason != WaitPlayerPause || first.Key != tab.BusName ||
		second.Reason != WaitPlayerPause || second.Key != spotifyPlayer.BusName || first.Seq >= second.Seq {
		t.Fatalf("pause waits = %v, want a rising sequence for each player's key", w.holds)
	}

	w.do(Elapsed{Key: first.Key, Seq: first.Seq}, Elapsed{Reason: first.Reason, Key: second.Key, Seq: first.Seq})
	if len(w.last) != 0 {
		t.Errorf("stale expiries produced %v", w.last)
	}
	w.wantLEDs(1, false, false, true)
	w.wantLEDs(2, false, false, true)
	w.do(Elapsed(first))
	w.wantLEDs(1, false, false, true)
	w.wantLEDs(2, false, false, false)
	w.do(Elapsed(first))
	if len(w.last) != 0 {
		t.Errorf("repeated expiry produced %v", w.last)
	}
	w.do(Elapsed(second))
	w.wantLEDs(1, false, false, false)
}

// A pause expiry has nothing to apply if the player is gone (LED-10, ADR 0051).
func TestLED10_PauseExpiryWithoutAPlayer(t *testing.T) {
	m := New(testSetup(), State{})
	var a actions
	m.after(&a, waitKey{WaitPlayerPause, "example.player"})
	if got := m.Handle(Elapsed(a[0].(After))); len(got) != 0 {
		t.Errorf("pause expiry for a missing player produced %v", got)
	}
}
