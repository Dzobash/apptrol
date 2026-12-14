package desktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// statusSignal is the PropertiesChanged a player's connection sends when its
// PlaybackStatus changes.
func statusSignal(sender, status string) *dbus.Signal {
	return &dbus.Signal{
		Sender: sender,
		Name:   ifaceProps + ".PropertiesChanged",
		Body:   []any{ifacePlayer, map[string]dbus.Variant{"PlaybackStatus": dbus.MakeVariant(status)}, []string{}},
	}
}

// At startup the snapshot can see a name under one program, and the name's own
// queued acquisition, from before the scan, is handled afterwards under
// another. The name then belongs to the newer owner only: a status that the
// first program sends must not reach it, and the new owner's other names keep
// following their own program (MEDIA-01, MEDIA-07, MEDIA-09, ADR 0018,
// ADR 0033, #278).
func TestMEDIA01_ASnapshotAndAQueuedAcquisitionLeaveTheNameWithOneOwner(t *testing.T) {
	const first, second = ":1.7", ":1.8"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	tr := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)

	// The snapshot: the second program owns x, the first only y.
	tr.track(mixer.Player{BusName: y, Connection: first, Status: mixer.StatusPlaying})
	tr.track(mixer.Player{BusName: x, Connection: second, Status: mixer.StatusPlaying})
	// The replay of the first program's older acquisition of x.
	tr.track(mixer.Player{BusName: x, Connection: first, Status: mixer.StatusPlaying})

	if _, still := tr.owners[second][x]; still || len(tr.owners[second]) != 0 {
		t.Errorf("x is still in the second program's names: %v", tr.owners)
	}
	if got := slices.Sorted(maps.Keys(tr.owners[first])); !slices.Equal(got, []string{x, y}) {
		t.Errorf("the first program's names = %v, want x and y", got)
	}

	// The second program's queued pause reaches nobody.
	if evs := tr.signal(statusSignal(second, mixer.StatusPaused)); len(evs) != 0 {
		t.Errorf("a status of the second program reached %v", evs)
	}
	if got := tr.players[x].Status; got != mixer.StatusPlaying {
		t.Errorf("x = %q after the second program's pause, want Playing", got)
	}
	// The first program's own status still reaches both of its names.
	want := []mixer.Event{
		mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPaused},
		mixer.PlayerStatusChanged{BusName: y, Status: mixer.StatusPaused},
	}
	if evs := tr.signal(statusSignal(first, mixer.StatusPaused)); !slices.Equal(evs, want) {
		t.Errorf("first program's pause = %v, want %v", evs, want)
	}
}

// A signal only changes the names whose player is on the sender's connection,
// whatever the sets of names say (MEDIA-01, ADR 0018, #278).
func TestMEDIA01_ASignalNeverChangesAPlayerOfAnotherConnection(t *testing.T) {
	const first, second = ":1.7", ":1.8"
	name := mprisPrefix + "example.x"
	tr := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)
	tr.players[name] = mixer.Player{BusName: name, Connection: second, Status: mixer.StatusPlaying}
	tr.owners[first] = map[string]struct{}{name: {}} // out of step with the player

	if evs := tr.signal(statusSignal(first, mixer.StatusPaused)); len(evs) != 0 {
		t.Errorf("a status of %s reached the player of %s: %v", first, second, evs)
	}
	if got := tr.players[name].Status; got != mixer.StatusPlaying {
		t.Errorf("status = %q, want Playing", got)
	}
}

// A command goes to the connection the mixer chose it for, and to the bus name
// only without one (MEDIA-04, MEDIA-07, ADR 0018, #278).
func TestMEDIA04_ACommandGoesToTheChosenConnection(t *testing.T) {
	name := mprisPrefix + "example.x"
	if got := commandDest(mixer.PlayerCommand{BusName: name, Connection: ":1.7", Command: mixer.CommandPause}); got != ":1.7" {
		t.Errorf("destination with a connection = %q, want the connection", got)
	}
	if got := commandDest(mixer.PlayerCommand{BusName: name, Command: mixer.CommandPause}); got != name {
		t.Errorf("destination without a connection = %q, want the bus name", got)
	}
}

// The bus restarts, and the service handles a button press from before
// DesktopDisconnected after Run has installed the new connection. The new bus
// can have given the chosen player's unique name to another program, so the
// command is dropped, with a debug log, while a command chosen on the new
// connection still goes out. Each connection is a pipe here, whose far end the
// test reads as the bus (DESK-02, MEDIA-04, MEDIA-07, ADR 0018, #278).
func TestDESK02_ACommandChosenBeforeABusRestartIsNotSent(t *testing.T) {
	log := &syncBuffer{}
	b := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "unix:path=/fake/bus")
	b.retryMin, b.retryMax = time.Millisecond, time.Millisecond

	buses := make(chan net.Conn, 2) // the bus's end of each connection
	b.connect = func(context.Context, string) (*dbus.Conn, error) {
		apptrol, bus := net.Pipe()
		t.Cleanup(func() { _ = bus.Close() })
		buses <- bus
		return dbus.NewConn(apptrol)
	}
	sessions := make(chan uint64, 2)
	drop := make(chan struct{})
	var started atomic.Int32
	b.runSession = func(ctx context.Context, conn *dbus.Conn, _ chan<- mixer.Event) error {
		sessions <- newTracker(ctx, b, conn).session // the number its players carry
		if started.Add(1) == 1 {
			select {
			case <-drop:
				return errors.New("the session bus closed the connection")
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		<-ctx.Done()
		return ctx.Err()
	}
	// next waits for the next session and returns its number and its bus end.
	next := func() (uint64, net.Conn) {
		t.Helper()
		select {
		case s := <-sessions:
			return s, <-buses
		case <-time.After(2 * time.Second):
			t.Fatal("no session started")
			return 0, nil
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = b.Run(ctx, make(chan mixer.Event, 4)); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	first, _ := next()
	const unique = ":1.5" // the chosen player's connection on the first bus; another program's on the second
	stale := mixer.PlayerCommand{BusName: mprisPrefix + "example.chosen", Connection: unique, BusSession: first, Command: mixer.CommandPause}
	close(drop)
	second, bus := next()
	if second == first || first == 0 {
		t.Fatalf("session numbers %d then %d, want two different numbers from 1", first, second)
	}
	calls := make(chan *dbus.Message, 4)
	go func() {
		r := bufio.NewReader(bus)
		for {
			msg, err := dbus.DecodeMessage(r)
			if err != nil {
				return
			}
			calls <- msg
		}
	}()

	if err := b.Apply(stale); err != nil {
		t.Fatalf("stale command: %v, want nil (dropped)", err)
	}
	fresh := mixer.PlayerCommand{BusName: mprisPrefix + "example.other", Connection: unique, BusSession: second, Command: mixer.CommandPlay}
	if err := b.Apply(fresh); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-calls:
		member, dest := msg.Headers[dbus.FieldMember].Value(), msg.Headers[dbus.FieldDestination].Value()
		if member != mixer.CommandPlay || dest != unique {
			t.Errorf("first call on the new bus = %v to %v, want only the new bus's %s to %s", member, dest, mixer.CommandPlay, unique)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the new bus's command was not sent")
	}
	if !strings.Contains(log.String(), "media player command dropped") {
		t.Errorf("no debug log for the dropped command:\n%s", log.String())
	}
}

// afterScan is the arrival number of a signal a test builds by hand: above
// every answer of the fake bus, so the change arrived after the startup scan
// (#277, #278).
const afterScan = dbus.Sequence(1 << 40)

// noOwner, as a name's owner in fakeConfig.owners, lists the name but answers
// GetNameOwner with NameHasNoOwner: the name went between the two calls.
const noOwner = "org.freedesktop.DBus.Error.NameHasNoOwner"

// ownerSignal is the NameOwnerChanged the bus sends when name moves from
// oldOwner to newOwner; "" is no owner. It arrived after the scan.
func ownerSignal(name, oldOwner, newOwner string) *dbus.Signal {
	return &dbus.Signal{Sender: busName, Path: "/org/freedesktop/DBus", Name: busName + ".NameOwnerChanged",
		Body: []any{name, oldOwner, newOwner}, Sequence: afterScan}
}

// fakeConfig is what the fake bus answers (#277, #278).
type fakeConfig struct {
	// owners: ListNames lists its names, and GetNameOwner answers each one's
	// owner, or the D-Bus error named there when it starts with
	// "org.freedesktop.DBus.Error." (noOwner).
	owners map[string]string
	// errs: a property Get to this destination answers this D-Bus error.
	errs map[string]string
	// before: the signals the bus sends, in order, just before its answer to
	// the call "<member>", or "<member> <first argument>" for a call with
	// one, e.g. "ListNames" or "GetNameOwner org.mpris.MediaPlayer2.example.x".
	before map[string][]*dbus.Signal
	// gate: a property Get to this destination is answered only once the
	// channel is closed.
	gate map[string]chan struct{}
}

// fake is a connection to the fake bus (#278).
type fake struct {
	conn *dbus.Conn
	// calls has every call the bus saw, as "<member> <destination>", sent
	// before its answer, so a test that drains it after a tracker method has
	// returned sees every call it made.
	calls <-chan string
	// signals has every signal conn received, with godbus's arrival number.
	signals <-chan *dbus.Signal
	// emit sends a signal as the bus would, with sig.Sender as its sender
	// header; only while no call is being answered.
	emit func(sig *dbus.Signal)
}

// signalMessage is sig on the wire.
func signalMessage(sig *dbus.Signal) *dbus.Message {
	dot := strings.LastIndex(sig.Name, ".")
	return &dbus.Message{Type: dbus.TypeSignal, Body: sig.Body, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldPath:      dbus.MakeVariant(sig.Path),
		dbus.FieldInterface: dbus.MakeVariant(sig.Name[:dot]),
		dbus.FieldMember:    dbus.MakeVariant(sig.Name[dot+1:]),
		dbus.FieldSender:    dbus.MakeVariant(sig.Sender),
		dbus.FieldSignature: dbus.MakeVariant(dbus.SignatureOf(sig.Body...)),
	}}
}

// fakeBus returns a connection whose far end answers as the session bus and
// its players, as cfg says, and every property Get of a player with an
// example player. The connection is a pipe that does the D-Bus handshake; the
// test's cleanup stops the far end, also while it waits to send a call or on
// a gate (#278).
func fakeBus(t *testing.T, cfg fakeConfig) *fake {
	t.Helper()
	apptrol, bus := net.Pipe()
	done := make(chan struct{})
	t.Cleanup(func() { close(done); _ = apptrol.Close(); _ = bus.Close() })
	conn, err := dbus.NewConn(apptrol)
	if err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 64)
	conn.Signal(signals)
	replies, err := dbus.NewConn(bus) // sends only; the reader below decodes the calls
	if err != nil {
		t.Fatal(err)
	}
	calls := make(chan string, 64)
	go func() {
		// The handshake: "\x00AUTH", "AUTH EXTERNAL …", then "BEGIN".
		r := bufio.NewReader(bus)
		for _, answer := range []string{"REJECTED EXTERNAL\r\n", "OK 0123456789abcdef0123456789abcdef\r\n", ""} {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
			if answer == "" {
				break
			}
			if _, err := bus.Write([]byte(answer)); err != nil {
				return
			}
		}
		for {
			call, err := dbus.DecodeMessage(r)
			if err != nil {
				return
			}
			member, _ := call.Headers[dbus.FieldMember].Value().(string)
			dest, _ := call.Headers[dbus.FieldDestination].Value().(string)
			select {
			case calls <- member + " " + dest:
			case <-done:
				return
			}
			var arg string
			key := member
			if len(call.Body) > 0 {
				arg, _ = call.Body[0].(string)
				key += " " + arg
			}
			for _, sig := range cfg.before[key] {
				replies.Send(signalMessage(sig), nil)
			}
			headers := map[dbus.HeaderField]dbus.Variant{dbus.FieldReplySerial: dbus.MakeVariant(call.Serial())}
			reply := &dbus.Message{Type: dbus.TypeMethodReply, Headers: headers}
			fail := func(name string) {
				reply.Type = dbus.TypeError
				headers[dbus.FieldErrorName] = dbus.MakeVariant(name)
				reply.Body = []any{"example error"}
			}
			switch member {
			case "ListNames":
				reply.Body = []any{slices.Sorted(maps.Keys(cfg.owners))}
			case "GetNameOwner":
				if owner := cfg.owners[arg]; strings.HasPrefix(owner, "org.freedesktop.DBus.Error.") {
					fail(owner)
				} else {
					reply.Body = []any{owner}
				}
			case "Get":
				if gate, gated := cfg.gate[dest]; gated {
					select {
					case <-gate:
					case <-done:
						return
					}
				}
				if name, failing := cfg.errs[dest]; failing {
					fail(name)
					break
				}
				var iface, prop string
				_ = dbus.Store(call.Body, &iface, &prop)
				reply.Body = []any{dbus.MakeVariant(map[string]string{
					"Identity": "Example", "DesktopEntry": "example", "PlaybackStatus": mixer.StatusPlaying,
				}[prop])}
			default:
				continue
			}
			headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(reply.Body...))
			replies.Send(reply, nil)
		}
	}()
	if err := conn.Auth([]dbus.Auth{dbus.AuthExternal("0")}); err != nil {
		t.Fatal(err)
	}
	return &fake{conn: conn, calls: calls, signals: signals,
		emit: func(sig *dbus.Signal) { replies.Send(signalMessage(sig), nil) }}
}

// received returns the next signal conn received, with its arrival number.
func received(t *testing.T, f *fake) *dbus.Signal {
	t.Helper()
	select {
	case sig := <-f.signals:
		return sig
	case <-time.After(2 * time.Second):
		t.Fatal("no signal received")
		return nil
	}
}

// drain returns the calls the fake bus has seen since the last drain.
func drain(calls <-chan string) []string {
	var got []string
	for {
		select {
		case c := <-calls:
			got = append(got, c)
		default:
			return got
		}
	}
}

// readsOf is the three property reads of one player through owner.
func readsOf(owner string) []string {
	return []string{"Get " + owner, "Get " + owner, "Get " + owner}
}

// found is the player the fake bus reports for name through owner.
func found(name, owner string) mixer.Player {
	return mixer.Player{BusName: name, Connection: owner, Identity: "Example", DesktopEntry: "example", Status: mixer.StatusPlaying}
}

// scanned returns a tracker on a fake bus after its startup scan, which found
// the names in owners, and the calls the bus sees after the scan (#278).
func scanned(t *testing.T, log *syncBuffer, owners, errs map[string]string) (*tracker, <-chan string) {
	t.Helper()
	tr, f, _ := scannedWith(t, log, fakeConfig{owners: owners, errs: errs})
	return tr, f.calls
}

// scannedWith returns a tracker on a fake bus as cfg says after its startup
// scan, the bus, and the scan's snapshot (#277, #278).
func scannedWith(t *testing.T, log *syncBuffer, cfg fakeConfig) (*tracker, *fake, []mixer.Player) {
	t.Helper()
	f := fakeBus(t, cfg)
	tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
	snapshot, err := tr.list()
	if err != nil {
		t.Fatal(err)
	}
	drain(f.calls)
	return tr, f, snapshot
}

// At startup the scan read the name under its current owner, and the name's
// older changes, from before the scan, are still queued. Their replay must not
// publish the former owner again, even while it still answers through its
// unique name, or R would pause it while the current owner plays. The same
// holds for a name whose current owner does not answer: the scan still knows
// its owner. The changes reach Apptrol before the scan's answers, as on the
// bus, so godbus numbers them before those answers. Nothing reaches the mixer,
// and no bus call is made (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_AReplayFromBeforeTheScanNeverRewindsTheName(t *testing.T) {
	const former, current, silent = ":1.7", ":1.8", ":1.9"
	x, quiet := mprisPrefix+"example.x", mprisPrefix+"example.quiet"
	log := &syncBuffer{}
	queued := []*dbus.Signal{
		ownerSignal(x, "", former), ownerSignal(x, former, current),
		ownerSignal(quiet, "", former), ownerSignal(quiet, former, silent),
	}
	tr, f, _ := scannedWith(t, log, fakeConfig{
		owners: map[string]string{x: current, quiet: silent},
		errs:   map[string]string{silent: "org.freedesktop.DBus.Error.Failed"},
		before: map[string][]*dbus.Signal{"ListNames": queued},
	})
	calls := f.calls
	if got := tr.players[x].Connection; got != current {
		t.Fatalf("x is on %q after the scan, want %s", got, current)
	}

	for range queued {
		sig := received(t, f)
		if evs := tr.signal(sig); len(evs) != 0 {
			t.Errorf("replay %v = %v, want no event", sig.Body, evs)
		}
	}
	if got := tr.players[x].Connection; got != current {
		t.Errorf("x is on %q after the replay, want %s", got, current)
	}
	if _, added := tr.players[quiet]; added {
		t.Error("the replay published the quiet name's former owner")
	}
	if got := drain(calls); len(got) != 0 {
		t.Errorf("bus calls during the replay: %v, want none", got)
	}
	if !strings.Contains(log.String(), "media player name change already seen; skipped") {
		t.Errorf("no debug log for the skipped change:\n%s", log.String())
	}
	// The current owner's status still reaches its name.
	want := []mixer.Event{mixer.PlayerStatusChanged{BusName: x, Status: "Stopped"}}
	if evs := tr.signal(statusSignal(current, "Stopped")); !slices.Equal(evs, want) {
		t.Errorf("current owner's stop = %v, want %v", evs, want)
	}
}

// The scan found C; a handover A → B then arrives after the scan. It does not
// start from the known owner, so it is out of step and skipped by the second
// line, the owner check: C must stay, and B must not be read or published
// (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA01_AnOlderHandoverNeverRemovesTheKnownOwner(t *testing.T) {
	const a, b, c = ":1.6", ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, calls := scanned(t, &syncBuffer{}, map[string]string{x: c}, nil)

	if evs := tr.signal(ownerSignal(x, a, b)); len(evs) != 0 {
		t.Errorf("older handover = %v, want no event", evs)
	}
	if got := tr.players[x].Connection; got != c {
		t.Errorf("x is on %q, want %s", got, c)
	}
	if got := drain(calls); len(got) != 0 {
		t.Errorf("bus calls for the older handover: %v, want none", got)
	}
}

// While Apptrol runs, a handover from the known owner replaces it, as before
// the guard: the old owner is removed and the new one read (MEDIA-01,
// MEDIA-07, ADR 0018, #278).
func TestMEDIA07_AHandoverFromTheKnownOwnerReplacesIt(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, calls := scanned(t, &syncBuffer{}, map[string]string{x: a}, nil)

	want := []mixer.Event{mixer.PlayerRemoved{BusName: x}, mixer.PlayerAdded{Player: found(x, b)}}
	if evs := tr.signal(ownerSignal(x, a, b)); !slices.Equal(evs, want) {
		t.Errorf("handover = %v, want %v", evs, want)
	}
	if got := drain(calls); !slices.Equal(got, readsOf(b)) {
		t.Errorf("bus calls = %v, want only the reads of %s", got, b)
	}
}

// The scan listed a name but could not get its owner (GetNameOwner failed).
// The first change after the scan then applies from any old owner, so its new
// owner is not lost; from then on the owner check applies again (MEDIA-01,
// ADR 0018, #278).
func TestMEDIA01_AHandoverSeenFirstAddsTheNewOwner(t *testing.T) {
	const a, b, c = ":1.7", ":1.8", ":1.9"
	unknown := mprisPrefix + "example.unknown"
	tr, calls := scanned(t, &syncBuffer{}, map[string]string{unknown: "org.freedesktop.DBus.Error.Failed"}, nil)

	want := []mixer.Event{mixer.PlayerAdded{Player: found(unknown, b)}}
	if evs := tr.signal(ownerSignal(unknown, a, b)); !slices.Equal(evs, want) {
		t.Errorf("first handover = %v, want %v", evs, want)
	}
	if got := drain(calls); !slices.Equal(got, readsOf(b)) {
		t.Errorf("bus calls = %v, want only the reads of %s", got, b)
	}
	if evs := tr.signal(ownerSignal(unknown, a, c)); len(evs) != 0 {
		t.Errorf("a second change from another old owner = %v, want no event", evs)
	}
}

// A name taken by A and released before the scan answered: ListNames does not
// list it, or lists it and GetNameOwner then answers NameHasNoOwner. Its
// queued acquisition and release reach Apptrol before those answers, as on
// the bus. A still answers through its unique name, yet it is never published,
// and no bus call is made. A change after the scan still applies: a new
// acquisition is published, and a change of an unlisted name that does not
// start from "no owner" is out of step and skipped (MEDIA-01, MEDIA-07,
// ADR 0018, #277, #278).
func TestMEDIA07_ANameTakenAndReleasedBeforeTheScanIsNotPublished(t *testing.T) {
	const a, b, c, d = ":1.7", ":1.8", ":1.9", ":1.10"
	absent, gone, other := mprisPrefix+"example.absent", mprisPrefix+"example.gone", mprisPrefix+"example.other"
	log := &syncBuffer{}
	tr, f, snapshot := scannedWith(t, log, fakeConfig{
		owners: map[string]string{gone: noOwner},
		before: map[string][]*dbus.Signal{
			// absent comes and goes before ListNames; gone is listed and
			// released before GetNameOwner.
			"ListNames":            {ownerSignal(absent, "", a), ownerSignal(absent, a, ""), ownerSignal(gone, "", a)},
			"GetNameOwner " + gone: {ownerSignal(gone, a, "")},
		},
	})
	if len(snapshot) != 0 {
		t.Fatalf("snapshot = %v, want none", snapshot)
	}

	for range 4 {
		sig := received(t, f)
		if evs := tr.signal(sig); len(evs) != 0 {
			t.Errorf("replay %v = %v, want no event", sig.Body, evs)
		}
	}
	if len(tr.players) != 0 || len(tr.pending) != 0 || len(tr.nameOwner) != 0 {
		t.Errorf("after the replay: players %v, pending %v, owners %v; want none", tr.players, tr.pending, tr.nameOwner)
	}
	if got := drain(f.calls); len(got) != 0 {
		t.Errorf("bus calls during the replay: %v, want none", got)
	}

	f.emit(ownerSignal(absent, "", b))
	want := []mixer.Event{mixer.PlayerAdded{Player: found(absent, b)}}
	if evs := tr.signal(received(t, f)); !slices.Equal(evs, want) {
		t.Errorf("a new acquisition after the scan = %v, want %v", evs, want)
	}
	if evs := tr.signal(ownerSignal(other, c, d)); len(evs) != 0 {
		t.Errorf("an out-of-step change of an unlisted name = %v, want no event", evs)
	}
}

// The scan found A, whose own acquisition is still queued; A then hands the
// name to B, and B back to A. Each step is applied or skipped from the known
// owner: the replay is skipped, both live handovers apply, and the name ends
// on A with no other event (MEDIA-01, MEDIA-07, ADR 0018, #278).
func TestMEDIA01_AHandoverAndBackEndsOnTheFirstOwner(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, calls := scanned(t, &syncBuffer{}, map[string]string{x: a}, nil)

	var evs []mixer.Event
	for _, sig := range []*dbus.Signal{ownerSignal(x, "", a), ownerSignal(x, a, b), ownerSignal(x, b, a)} {
		evs = append(evs, tr.signal(sig)...)
	}
	want := []mixer.Event{
		mixer.PlayerRemoved{BusName: x}, mixer.PlayerAdded{Player: found(x, b)},
		mixer.PlayerRemoved{BusName: x}, mixer.PlayerAdded{Player: found(x, a)},
	}
	if !slices.Equal(evs, want) {
		t.Errorf("events = %v, want %v", evs, want)
	}
	if got := tr.players[x].Connection; got != a || tr.nameOwner[x] != a {
		t.Errorf("x is on %q, known owner %q; want %s", got, tr.nameOwner[x], a)
	}
	if got, want := drain(calls), append(readsOf(b), readsOf(a)...); !slices.Equal(got, want) {
		t.Errorf("bus calls = %v, want %v", got, want)
	}
}

// A wait for the name's current owner outlives a former owner's replayed
// changes. A wait for an owner that is no longer the known one ends without a
// read; follows keeps such a wait from arising, so this is the second line
// (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_AFormerOwnerNeitherEndsNorTakesAWait(t *testing.T) {
	const former, current, other = ":1.6", ":1.7", ":1.8"
	z, y := mprisPrefix+"example.z", mprisPrefix+"example.y"
	tr, calls := scanned(t, &syncBuffer{}, map[string]string{z: current},
		map[string]string{current: "org.freedesktop.DBus.Error.NoSuchObject"})
	if tr.pending[z].owner != current {
		t.Fatalf("after the scan z waits %+v, want a wait for %s", tr.pending[z], current)
	}

	for _, sig := range []*dbus.Signal{ownerSignal(z, "", former), ownerSignal(z, former, other)} {
		if evs := tr.signal(sig); len(evs) != 0 {
			t.Errorf("replay %v = %v, want no event", sig.Body, evs)
		}
		if w, waits := tr.pending[z]; !waits || w.owner != current {
			t.Errorf("after replay %v z waits %+v, %v; want the wait for %s", sig.Body, w, waits, current)
		}
	}

	tr.nameOwner[y] = current
	tr.pending[y] = waiting{owner: former, reads: 1, due: time.Now()}
	if evs := tr.retry(y); len(evs) != 0 {
		t.Errorf("retry of a former owner = %v, want no event", evs)
	}
	if _, waits := tr.pending[y]; waits {
		t.Error("the former owner's wait is still pending")
	}
	if got := drain(calls); len(got) != 0 {
		t.Errorf("bus calls = %v, want none", got)
	}
}

// A wait is due while a handover of its name is queued. The session loop takes
// either first. Handover first: the waiting owner's wait ends, it is never
// read, and the new owner is published. Retry first: the waiting owner is
// read once more (here still not ready; one that answered would be published
// until the handover, like any change on its way), then the handover ends the
// wait and publishes the new owner. Either way the name ends on the new owner
// (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_AHandoverAndADueRetryEndOnTheNewOwnerInEitherOrder(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	for _, retryFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry first %v", retryFirst), func(t *testing.T) {
			tr, calls := scanned(t, &syncBuffer{}, map[string]string{x: a},
				map[string]string{a: "org.freedesktop.DBus.Error.NoSuchObject"})
			if _, waits := tr.pending[x]; !waits {
				t.Fatal("x does not wait after the scan")
			}

			var evs []mixer.Event
			var wantCalls []string
			if retryFirst {
				evs = append(evs, tr.retry(x)...)
				wantCalls = append(wantCalls, "Get "+a) // the Identity read, not ready again
			}
			evs = append(evs, tr.signal(ownerSignal(x, a, b))...)
			evs = append(evs, tr.retry(x)...) // ended: no read
			if want := []mixer.Event{mixer.PlayerAdded{Player: found(x, b)}}; !slices.Equal(evs, want) {
				t.Errorf("events = %v, want %v", evs, want)
			}
			if got, want := drain(calls), slices.Concat(wantCalls, readsOf(b)); !slices.Equal(got, want) {
				t.Errorf("bus calls = %v, want %v", got, want)
			}
			if _, waits := tr.pending[x]; waits {
				t.Errorf("x still waits: %+v", tr.pending[x])
			}
		})
	}
}

// Without the drain each turn of the session loop handles one signal or one
// retry and sends its events at once. A release queued before a slow read must
// reach the mixer while that read still hangs, whichever of the queued signal
// and the due retry the loop takes first. Go's select chooses at random, so
// the test runs the case several times; it holds in every order (MEDIA-01,
// MEDIA-07, ADR 0018, #277, #278).
//
//	queued: x released by A,  z "" → D (D's answer held back)   due: y's retry
func TestMEDIA07_AReleaseIsNotHeldBehindASlowRead(t *testing.T) {
	const a, c, d = ":1.7", ":1.9", ":1.10"
	x, y, z := mprisPrefix+"example.x", mprisPrefix+"example.y", mprisPrefix+"example.z"
	for round := range 20 {
		gate := make(chan struct{})
		tr, _, _ := scannedWith(t, &syncBuffer{}, fakeConfig{
			owners: map[string]string{x: a, y: c},
			errs:   map[string]string{c: "org.freedesktop.DBus.Error.NoSuchObject"},
			gate:   map[string]chan struct{}{d: gate},
		})
		w, waits := tr.pending[y]
		if !waits {
			t.Fatal("y does not wait after the scan")
		}
		w.due = time.Now().Add(-time.Millisecond)
		tr.pending[y] = w

		signals := make(chan *dbus.Signal, 2)
		signals <- ownerSignal(x, a, "")
		signals <- ownerSignal(z, "", d)
		out := make(chan mixer.Event, 8)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { _ = tr.follow(ctx, nil, signals, out); close(done) }()
		open := true
		stop := func() {
			if open {
				close(gate)
				open = false
			}
			cancel()
			<-done
		}

		removed := false
		for !removed {
			select {
			case ev := <-out:
				removed = ev == mixer.Event(mixer.PlayerRemoved{BusName: x})
			case <-time.After(2 * time.Second):
				stop()
				t.Fatalf("round %d: x's release did not reach the mixer while z's read hung", round)
			}
		}
		close(gate)
		open = false
		select {
		case ev := <-out:
			if want := (mixer.PlayerAdded{Player: found(z, d)}); ev != mixer.Event(want) {
				t.Errorf("round %d: after the read = %v, want %v", round, ev, want)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("round %d: z was not published after its read", round)
		}
		stop()
	}
}

// A NameOwnerChanged that a client sends straight to Apptrol reaches it
// whatever its match rules say, with the client's unique name as its sender,
// which godbus passes on unchanged. It is ignored: the known owner stays and
// nothing is read. The bus's own, sent as org.freedesktop.DBus, still applies
// (MEDIA-01, MEDIA-07, ADR 0018, #278).
func TestMEDIA01_ANameChangeNotSentByTheBusIsIgnored(t *testing.T) {
	const a, b, forger = ":1.7", ":1.8", ":1.66"
	x, w := mprisPrefix+"example.x", mprisPrefix+"example.w"
	log := &syncBuffer{}
	tr, f, _ := scannedWith(t, log, fakeConfig{owners: map[string]string{x: a}})

	for _, forged := range []*dbus.Signal{ownerSignal(x, a, forger), ownerSignal(w, "", forger)} {
		forged.Sender = forger
		f.emit(forged)
		sig := received(t, f)
		if sig.Sender != forger {
			t.Fatalf("godbus gave the sender %q, want the header's %s", sig.Sender, forger)
		}
		if evs := tr.signal(sig); len(evs) != 0 {
			t.Errorf("forged change %v = %v, want no event", sig.Body, evs)
		}
	}
	if got := tr.nameOwner[x]; got != a || tr.players[x].Connection != a {
		t.Errorf("x: known owner %q, player on %q; want %s", got, tr.players[x].Connection, a)
	}
	if _, added := tr.players[w]; added {
		t.Error("a forged acquisition published w")
	}
	if got := drain(f.calls); len(got) != 0 {
		t.Errorf("bus calls for forged changes: %v, want none", got)
	}
	if !strings.Contains(log.String(), "media player name change not sent by the bus; ignored") {
		t.Errorf("no debug log for the forged change:\n%s", log.String())
	}

	f.emit(ownerSignal(x, a, b))
	want := []mixer.Event{mixer.PlayerRemoved{BusName: x}, mixer.PlayerAdded{Player: found(x, b)}}
	if evs := tr.signal(received(t, f)); !slices.Equal(evs, want) {
		t.Errorf("the bus's handover = %v, want %v", evs, want)
	}
}

// The known owner's release removes its name; a release that names another
// owner is older and is ignored (MEDIA-01, ADR 0018, #278).
func TestMEDIA01_OnlyTheKnownOwnersReleaseRemovesTheName(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	tr, _ := scanned(t, &syncBuffer{}, map[string]string{x: a, y: a}, nil)

	if evs, want := tr.signal(ownerSignal(x, a, "")), []mixer.Event{mixer.PlayerRemoved{BusName: x}}; !slices.Equal(evs, want) {
		t.Errorf("the owner's release = %v, want %v", evs, want)
	}
	if _, known := tr.nameOwner[x]; known {
		t.Errorf("x still has the known owner %q after its release", tr.nameOwner[x])
	}
	if evs := tr.signal(ownerSignal(y, b, "")); len(evs) != 0 {
		t.Errorf("another owner's release = %v, want no event", evs)
	}
	if got := tr.players[y].Connection; got != a {
		t.Errorf("y is on %q, want %s", got, a)
	}
}
