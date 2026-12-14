package desktop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/mixer"
)

func TestDESK01_BusAddress(t *testing.T) {
	b := New(slog.New(slog.DiscardHandler), "")
	dir := t.TempDir()

	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/run/user/example/bus")
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if a, err := b.busAddress(); err != nil || a != "unix:path=/run/user/example/bus" {
		t.Errorf("from the environment: %q, %v", a, err)
	}

	// Without the variable: the standard socket, if it exists.
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "")
	if _, err := b.busAddress(); err == nil {
		t.Error("no socket: want an error, never a bus started for us")
	}
	socket := filepath.Join(dir, "bus")
	if err := os.WriteFile(socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if a, err := b.busAddress(); err != nil || a != "unix:path="+socket {
		t.Errorf("from XDG_RUNTIME_DIR: %q, %v", a, err)
	}

	// An address given to New wins.
	if a, _ := New(slog.New(slog.DiscardHandler), "unix:path=/x").busAddress(); a != "unix:path=/x" {
		t.Errorf("given address: %q", a)
	}
}

// Only the answers of a player that is not ready yet lead to another read; a
// timeout, no reply or a name nobody owns does not (MEDIA-01, ADR 0018, #254).
func TestMEDIA01_OnlyNotReadyAnswersAreReadAgain(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{dbus.Error{Name: "org.freedesktop.DBus.Error.NoSuchObject"}, true},
		{&dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownObject"}, true},
		{fmt.Errorf("read: %w", dbus.Error{Name: "org.freedesktop.DBus.Error.InvalidArgs"}), true},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownInterface"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownMethod"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Properties.Error.InterfaceNotFound"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.UnknownProperty"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Properties.Error.PropertyNotFound"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply"}, false},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.NameHasNoOwner"}, false},
		{context.DeadlineExceeded, false},
	} {
		if got := notReady(tc.err); got != tc.want {
			t.Errorf("notReady(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// The next retry is the earliest one, by name when two are due at once; none
// while no player waits (MEDIA-01, ADR 0018, #254).
func TestMEDIA01_TheEarliestWaitingPlayerIsReadFirst(t *testing.T) {
	tr := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)
	if _, _, ok := tr.nextRetry(); ok {
		t.Error("a retry while no player waits")
	}
	now := time.Now()
	tr.pending["c"] = waiting{due: now.Add(time.Second)}
	tr.pending["b"] = waiting{due: now.Add(50 * time.Millisecond)}
	tr.pending["a"] = waiting{due: now.Add(50 * time.Millisecond)}
	if name, at, ok := tr.nextRetry(); !ok || name != "a" || !at.Equal(now.Add(50*time.Millisecond)) {
		t.Errorf("next retry %q at %v, %v; want a, the earliest", name, at, ok)
	}
	// A waiting player whose name goes is forgotten, without an event.
	if evs := tr.remove("a"); evs != nil || len(tr.pending) != 2 {
		t.Errorf("remove of a waiting player: %v, pending %v", evs, tr.pending)
	}
}

// A player that was added and then waits again, because its own queued
// acquisition read it once more after the startup scan, still gets its
// PlayerRemoved when it goes (MEDIA-01, ADR 0018, #254).
func TestMEDIA01_AnAddedPlayerThatWaitsAgainIsStillRemoved(t *testing.T) {
	const owner, name = ":1.7", mprisPrefix + "example"
	tr := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)
	tr.players[name] = mixer.Player{BusName: name, Connection: owner}
	tr.owners[owner] = map[string]struct{}{name: {}}
	tr.pending[name] = waiting{owner: owner, reads: 1, due: time.Now()}

	evs := tr.remove(name)
	if want := []mixer.Event{mixer.PlayerRemoved{BusName: name}}; !slices.Equal(evs, want) {
		t.Errorf("remove = %v, want %v", evs, want)
	}
	if len(tr.pending) != 0 || len(tr.players) != 0 || len(tr.owners) != 0 {
		t.Errorf("left behind: pending %v, players %v, owners %v", tr.pending, tr.players, tr.owners)
	}
}

// When the session bus disconnects, Bus.Run must invalidate stale player state
// during the outage before the next reconnect snapshot arrives, so R, ▶ and
// the solo Status line do not stay lit indefinitely (DESK-02, MEDIA-09, SVC-13,
// ADR 0033).
func TestDESK02_BusDisconnectClearsStalePlaybackIndicators(t *testing.T) {
	b := New(slog.New(slog.DiscardHandler), "unix:path=/fake/bus")
	b.retryMin, b.retryMax = 5*time.Millisecond, 10*time.Millisecond

	drop := make(chan struct{})
	allowReconnect := make(chan struct{})
	reconnecting := make(chan struct{}, 1)
	var sessionNum atomic.Int32

	spotify := mixer.Player{BusName: mprisPrefix + "spotify", Identity: "Spotify", Status: mixer.StatusPlaying}
	browser := mixer.Player{BusName: mprisPrefix + "firefox", Identity: "Firefox", Status: mixer.StatusPlaying}

	b.connect = func(ctx context.Context, _ string) (*dbus.Conn, error) {
		if sessionNum.Load() >= 1 {
			select {
			case reconnecting <- struct{}{}:
			default:
			}
			select {
			case <-allowReconnect:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return nil, nil
	}
	b.runSession = func(ctx context.Context, _ *dbus.Conn, out chan<- mixer.Event) error {
		switch sessionNum.Add(1) {
		case 1:
			if !send(ctx, out, mixer.PlayerSnapshot{Players: []mixer.Player{spotify, browser}}) {
				return ctx.Err()
			}
			select {
			case <-drop:
				return errors.New("the session bus closed the connection")
			case <-ctx.Done():
				return ctx.Err()
			}
		default:
			// On reconnect, spotify disappeared while disconnected; browser remains.
			if !send(ctx, out, mixer.PlayerSnapshot{Players: []mixer.Player{browser}}) {
				return ctx.Err()
			}
			<-ctx.Done()
			return ctx.Err()
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	events := make(chan mixer.Event, 16)
	done := make(chan struct{})
	go func() { _ = b.Run(ctx, events); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	setup := mixer.Setup{
		Targets: map[string]mixer.Target{
			"spotify": {ID: "spotify", Name: "Spotify", Kind: mixer.App, Match: []string{"spotify"}},
			"browser": {ID: "browser", Name: "Browser", Kind: mixer.App, Match: []string{"firefox"}},
		},
		Assignments: map[mixer.Control]string{
			{Kind: mixer.Slider, Column: 1}: "spotify",
			{Kind: mixer.Slider, Column: 2}: "browser",
		},
	}
	m := mixer.New(setup, mixer.State{Solo: 1})
	levels := map[mixer.LED]bool{}
	apply := func(ev mixer.Event) {
		for _, a := range m.Handle(ev) {
			if l, ok := a.(mixer.SetLED); ok {
				levels[l.LED] = l.Pattern == leds.On
			}
		}
	}
	apply(mixer.ControllerConnected{})

	// Wait for initial snapshot and verify indicators are lit.
	select {
	case ev := <-events:
		apply(ev)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial snapshot")
	}
	r1 := mixer.LED{Button: mixer.ButtonR, Column: 1}
	r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
	play := mixer.LED{Transport: mixer.Play}
	if !levels[r1] || !levels[r2] || !levels[play] {
		t.Fatalf("before disconnect: R1=%v R2=%v Play=%v, want all true", levels[r1], levels[r2], levels[play])
	}
	if _, _, playing := m.SoloStatus(); !playing {
		t.Fatal("before disconnect: SoloStatus playing = false, want true")
	}

	// Disconnect the bus and wait until Bus.Run enters reconnect backoff.
	close(drop)
	select {
	case <-reconnecting:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reconnect attempt after disconnect")
	}

	// Drain every event emitted during the outage.
drain:
	for {
		select {
		case ev := <-events:
			apply(ev)
		default:
			break drain
		}
	}

	// During the outage, stale indicators must be cleared.
	if levels[r1] || levels[r2] || levels[play] {
		t.Errorf("during outage: R1=%v R2=%v Play=%v, want all false", levels[r1], levels[r2], levels[play])
	}
	if _, _, playing := m.SoloStatus(); playing {
		t.Error("during outage: SoloStatus playing = true, want false")
	}

	// Reconnect restores the new snapshot (spotify disappeared; browser plays).
	close(allowReconnect)
	select {
	case ev := <-events:
		apply(ev)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for reconnect snapshot")
	}
	if levels[r1] {
		t.Error("after reconnect: R1 = true, want false (spotify disappeared while disconnected)")
	}
	if !levels[r2] || !levels[play] {
		t.Errorf("after reconnect: R2=%v Play=%v, want both true", levels[r2], levels[play])
	}
	if _, _, playing := m.SoloStatus(); playing {
		t.Error("after reconnect: SoloStatus playing = true for spotify, want false")
	}
}
