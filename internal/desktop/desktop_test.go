package desktop

import (
	"bufio"
	"bytes"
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
	"sync"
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
		Path:   mprisPath,
		Name:   ifaceProps + ".PropertiesChanged",
		Body:   []any{ifacePlayer, map[string]dbus.Variant{"PlaybackStatus": dbus.MakeVariant(status)}, []string{}},
	}
}

// events returns every event the tracker makes of sig, in the order it hands
// them on.
func events(tr *tracker, sig *dbus.Signal) []mixer.Event {
	var evs []mixer.Event
	tr.signal(sig, func(e ...mixer.Event) bool { evs = append(evs, e...); return true })
	return evs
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
	if evs := events(tr, statusSignal(second, mixer.StatusPaused)); len(evs) != 0 {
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
	if evs := events(tr, statusSignal(first, mixer.StatusPaused)); !slices.Equal(evs, want) {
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

	if evs := events(tr, statusSignal(first, mixer.StatusPaused)); len(evs) != 0 {
		t.Errorf("a status of %s reached the player of %s: %v", first, second, evs)
	}
	if got := tr.players[name].Status; got != mixer.StatusPlaying {
		t.Errorf("status = %q, want Playing", got)
	}
}

// A repeated PlaybackStatus report is forwarded once per connection: it can
// be the first report after Apptrol's own Play or Pause, which is the answer
// the screen waits for, also when it repeats the status the tracker already
// knows (OSD-12, ADR 0052).
func TestOSD12_ARepeatedStatusIsForwardedOncePerConnection(t *testing.T) {
	const sender = ":1.7"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	tr := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)
	tr.players[x] = mixer.Player{BusName: x, Connection: sender, Status: mixer.StatusPlaying}
	tr.players[y] = mixer.Player{BusName: y, Connection: sender, Status: mixer.StatusPlaying}
	tr.owners[sender] = map[string]struct{}{x: {}, y: {}}

	want := []mixer.Event{mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPlaying}}
	if evs := events(tr, statusSignal(sender, mixer.StatusPlaying)); !slices.Equal(evs, want) {
		t.Errorf("a repeated report of a two-name connection = %v, want %v", evs, want)
	}
	want = []mixer.Event{
		mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPaused},
		mixer.PlayerStatusChanged{BusName: y, Status: mixer.StatusPaused},
	}
	if evs := events(tr, statusSignal(sender, mixer.StatusPaused)); !slices.Equal(evs, want) {
		t.Errorf("a changed report still reaches every name: %v, want %v", evs, want)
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

// The connection has just broken, and Run has not noticed yet: the send fails at once, so
// Apply says so. The caller logs it, and nobody calls the command sent.
func TestOSD12_AFailedSendIsReturned(t *testing.T) {
	log := &syncBuffer{}
	b := New(slog.New(slog.NewTextHandler(log, nil)), "")
	apptrol, bus := net.Pipe()
	t.Cleanup(func() { _ = bus.Close() })
	conn, err := dbus.NewConn(apptrol)
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	b.conn = conn
	if err := b.Apply(mixer.PlayerCommand{BusName: mprisPrefix + "example", Command: mixer.CommandPlay}); err == nil {
		t.Error("Apply returned no error for a command that was not sent")
	}
	if log.String() != "" {
		t.Errorf("logged here too:\n%s", log.String())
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

	if err := b.Apply(stale); !errors.Is(err, ErrCommandDropped) { // so nobody calls it sent (OSD-12)
		t.Fatalf("stale command: %v, want ErrCommandDropped", err)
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
	// "org.freedesktop.DBus.Error." (noOwner); a name it does not hold has no
	// owner. Every NameOwnerChanged the bus itself sends changes it, as the
	// bus's own change does (fake.setOwner).
	owners map[string]string
	// errs: a property Get or a tray registration to this destination answers
	// this D-Bus error.
	errs map[string]string
	// before: the signals the bus sends, in order, just before its first
	// answer to the call with this key (callKey), e.g. "ListNames",
	// "GetNameOwner org.mpris.MediaPlayer2.example.x" or "Get :1.7".
	before map[string][]*dbus.Signal
	// gate: a call with this key (callKey) is answered only once the channel
	// is closed.
	gate map[string]chan struct{}
	// failGetNameOwner: once set, Apptrol's write of a GetNameOwner call fails
	// while the connection stays open, as a failed write does in godbus
	// (DESK-02).
	failGetNameOwner *atomic.Bool
	// failWrite: once set to a non-empty substring, Apptrol's write of any
	// D-Bus message whose wire bytes contain that substring fails while the
	// connection stays open (DESK-02, #328).
	failWrite *atomic.Pointer[string]
	// playback: each PlaybackStatus Get answers the next of these, then
	// Playing once they are used up, as a player that changes between reads.
	playback []string
}

// writeFailer fails the writes of matching D-Bus calls once armed, and passes
// everything else through, so the connection itself stays open (DESK-02).
type writeFailer struct {
	net.Conn
	failGetNameOwner *atomic.Bool
	failWrite        *atomic.Pointer[string]
}

func (w writeFailer) Write(p []byte) (int, error) {
	if w.failGetNameOwner != nil && w.failGetNameOwner.Load() && bytes.Contains(p, []byte("GetNameOwner")) {
		return 0, errors.New("example write failure")
	}
	if w.failWrite != nil {
		if match := w.failWrite.Load(); match != nil && *match != "" && bytes.Contains(p, []byte(*match)) {
			return 0, errors.New("example write failure")
		}
	}
	return w.Conn.Write(p)
}

// callKey is how fakeConfig names a call: "<member>", "<member> <first
// argument>", or "<member> <destination>" for a property Get, whose first
// argument is the interface (#277, #278), and for the tray's registration,
// whose first argument is always the same (TRAY-05).
func callKey(member, dest string, body []any) string {
	if member == "Get" || member == "RegisterStatusNotifierItem" {
		return member + " " + dest
	}
	if len(body) > 0 {
		if arg, ok := body[0].(string); ok {
			return member + " " + arg
		}
	}
	return member
}

// fake is a connection to the fake bus (#278).
type fake struct {
	conn *dbus.Conn
	// calls has every call the bus saw, as "<member> <destination>", sent
	// before its answer, so a test that drains it after a tracker method has
	// returned sees every call it made.
	calls <-chan string
	// queue has every signal conn received, with godbus's arrival number, in
	// exact arrival order via the same signalQueue used in production.
	queue *signalQueue
	// emit sends a signal as the bus would, with sig.Sender as its sender
	// header; only while no call is being answered. A NameOwnerChanged sent
	// as the bus changes the owner GetNameOwner answers.
	emit func(sig *dbus.Signal)

	mu  sync.Mutex
	cfg fakeConfig // owners, errs and before change while the test runs
	// flags has the D-Bus flags of the last call the bus saw for each call
	// key, so tests can require NO_AUTO_START on registrations (TRAY-05).
	flags map[string]dbus.Flags
}

// setOwner makes GetNameOwner answer owner for name; "" is no owner.
func (f *fake) setOwner(name, owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if owner == "" {
		delete(f.cfg.owners, name)
	} else {
		f.cfg.owners[name] = owner
	}
}

// setErr makes a property Get to dest answer the D-Bus error name; "" ends
// the error.
func (f *fake) setErr(dest, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if name == "" {
		delete(f.cfg.errs, dest)
	} else {
		f.cfg.errs[dest] = name
	}
}

// sendBefore has the bus send sigs just before its next answer to the call
// with key (callKey).
func (f *fake) sendBefore(key string, sigs ...*dbus.Signal) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfg.before[key] = append(f.cfg.before[key], sigs...)
}

// setGate holds answers to calls with key (callKey, or "Get <dest> <prop>"
// for one property) until ch is closed; nil clears the gate.
func (f *fake) setGate(key string, ch chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ch == nil {
		delete(f.cfg.gate, key)
	} else {
		f.cfg.gate[key] = ch
	}
}

// changed applies a NameOwnerChanged the bus itself sends to the owners it
// answers, as the bus's own change does.
func (f *fake) changed(sig *dbus.Signal) {
	var name, oldOwner, newOwner string
	if sig.Sender != busName || sig.Name != busName+".NameOwnerChanged" ||
		dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil {
		return
	}
	f.setOwner(name, newOwner)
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
// a gate, and closes both godbus connections, which stops their goroutines
// (#278).
func fakeBus(t *testing.T, cfg fakeConfig) *fake {
	t.Helper()
	for _, m := range []*map[string]string{&cfg.owners, &cfg.errs} {
		*m = maps.Clone(*m)
		if *m == nil {
			*m = map[string]string{}
		}
	}
	cfg.before = maps.Clone(cfg.before)
	if cfg.before == nil {
		cfg.before = map[string][]*dbus.Signal{}
	}
	cfg.gate = maps.Clone(cfg.gate)
	if cfg.gate == nil {
		cfg.gate = map[string]chan struct{}{}
	}
	f := &fake{cfg: cfg, flags: map[string]dbus.Flags{}}
	apptrol, bus := net.Pipe()
	done := make(chan struct{})
	var wg sync.WaitGroup
	var sendMu sync.Mutex
	t.Cleanup(func() { _ = apptrol.Close(); _ = bus.Close() })
	queue := newSignalQueue()
	client := apptrol
	if cfg.failGetNameOwner != nil || cfg.failWrite != nil {
		client = writeFailer{Conn: apptrol, failGetNameOwner: cfg.failGetNameOwner, failWrite: cfg.failWrite}
	}
	conn, err := dbus.NewConn(client, dbus.WithSignalHandler(queue))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	replies, err := dbus.NewConn(bus) // sends only; the reader below decodes the calls
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = replies.Close() })
	t.Cleanup(func() { close(done); _ = apptrol.Close(); _ = bus.Close(); wg.Wait() })
	calls := make(chan string, 64)
	answer := func(call *dbus.Message, key, member, dest string) {
		sendMu.Lock()
		defer sendMu.Unlock()
		select {
		case <-done:
			return
		default:
		}
		f.mu.Lock()
		before := f.cfg.before[key]
		delete(f.cfg.before, key)
		f.mu.Unlock()
		for _, sig := range before {
			f.changed(sig)
			replies.Send(signalMessage(sig), nil)
		}
		headers := map[dbus.HeaderField]dbus.Variant{dbus.FieldReplySerial: dbus.MakeVariant(call.Serial())}
		reply := &dbus.Message{Type: dbus.TypeMethodReply, Headers: headers}
		fail := func(name string) {
			reply.Type = dbus.TypeError
			headers[dbus.FieldErrorName] = dbus.MakeVariant(name)
			reply.Body = []any{"example error"}
		}
		f.mu.Lock()
		switch member {
		case "AddMatch":
			// The bus accepts a match rule with an empty reply, so the real
			// session's subscriptions complete (DESK-02, #328); errs can
			// still answer an error for the tray's own match (TRAY-05).
			if name, failing := f.cfg.errs["AddMatch"]; failing {
				fail(name)
			}
		case "RegisterStatusNotifierItem":
			if name, failing := f.cfg.errs[dest]; failing {
				fail(name)
			}
		case "ListNames":
			reply.Body = []any{slices.Sorted(maps.Keys(f.cfg.owners))}
		case "GetNameOwner":
			arg, _ := call.Body[0].(string)
			switch owner, owned := f.cfg.owners[arg]; {
			case !owned:
				fail(noOwner)
			case strings.HasPrefix(owner, "org.freedesktop.DBus.Error."):
				fail(owner)
			default:
				reply.Body = []any{owner}
			}
		case "Get":
			var iface, prop string
			_ = dbus.Store(call.Body, &iface, &prop)
			if name, failing := f.cfg.errs[dest+" "+prop]; failing {
				fail(name)
				break
			}
			if name, failing := f.cfg.errs[dest]; failing {
				fail(name)
				break
			}
			value := map[string]string{
				"Identity": "Example", "DesktopEntry": "example", "PlaybackStatus": mixer.StatusPlaying,
			}[prop]
			if prop == "PlaybackStatus" && len(f.cfg.playback) > 0 {
				value, f.cfg.playback = f.cfg.playback[0], f.cfg.playback[1:]
			}
			reply.Body = []any{dbus.MakeVariant(value)}
		case mixer.CommandPlay, mixer.CommandPause, mixer.CommandNext, mixer.CommandPrevious:
			if name, failing := f.cfg.errs[member+" "+dest]; failing {
				fail(name)
			} else {
				f.mu.Unlock()
				return
			}
		default:
			f.mu.Unlock()
			return
		}
		f.mu.Unlock()
		headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(reply.Body...))
		replies.Send(reply, nil)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r, err := serveAuth(bus)
		if err != nil {
			return
		}
		for {
			call, err := dbus.DecodeMessage(r)
			if err != nil {
				return
			}
			member, _ := call.Headers[dbus.FieldMember].Value().(string)
			dest, _ := call.Headers[dbus.FieldDestination].Value().(string)
			// The flags are recorded before the call is announced: a
			// test that waited for it may read them at once (TRAY-05).
			key := callKey(member, dest, call.Body)
			f.mu.Lock()
			f.flags[key] = call.Flags
			f.mu.Unlock()
			select {
			case calls <- member + " " + dest:
			case <-done:
				return
			}
			f.mu.Lock()
			gate, gated := f.cfg.gate[key]
			if !gated && member == "Get" && len(call.Body) >= 2 {
				if prop, ok := call.Body[1].(string); ok {
					gate, gated = f.cfg.gate[key+" "+prop]
				}
			}
			f.mu.Unlock()
			if gated {
				// Answer gated calls asynchronously so a hanging player does
				// not block the fake bus daemon from answering GetNameOwner,
				// matching a real session bus (#277, #278).
				wg.Add(1)
				go func(call *dbus.Message, key, member, dest string, gate <-chan struct{}) {
					defer wg.Done()
					select {
					case <-gate:
					case <-done:
						return
					}
					answer(call, key, member, dest)
				}(call, key, member, dest, gate)
				continue
			}
			answer(call, key, member, dest)
		}
	}()
	if err := conn.Auth([]dbus.Auth{dbus.AuthExternal("0")}); err != nil {
		t.Fatal(err)
	}
	f.conn, f.calls, f.queue = conn, calls, queue
	f.emit = func(sig *dbus.Signal) {
		sendMu.Lock()
		defer sendMu.Unlock()
		f.changed(sig)
		replies.Send(signalMessage(sig), nil)
	}
	return f
}

// serveAuth does the bus's side of the D-Bus handshake, "\x00AUTH", "AUTH
// EXTERNAL …", then "BEGIN", and returns the reader for the messages after it.
func serveAuth(bus net.Conn) (*bufio.Reader, error) {
	r := bufio.NewReader(bus)
	for _, answer := range []string{"REJECTED EXTERNAL\r\n", "OK 0123456789abcdef0123456789abcdef\r\n", ""} {
		if _, err := r.ReadString('\n'); err != nil {
			return nil, err
		}
		if answer == "" {
			break
		}
		if _, err := bus.Write([]byte(answer)); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// noTimeout disables wall-clock call deadlines on a tracker in tests whose
// ordering is driven by gates, so scheduling delays cannot make a gated read
// or owner check time out before the test opens its gate (MEDIA-01, MEDIA-07,
// ADR 0018, #277, #278).
func noTimeout(parent context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
	return context.WithCancel(parent)
}

// received returns the next signal conn received, with its arrival number.
func received(t *testing.T, f *fake) *dbus.Signal {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for {
		if sig, ok := f.queue.pop(); ok {
			return sig
		}
		select {
		case <-f.queue.ready:
		case <-timer.C:
			t.Fatal("no signal received")
			return nil
		}
	}
}

// waitQueued waits until f.queue holds at least n signals without removing them.
func waitQueued(t *testing.T, f *fake, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for len(f.queue.snapshot()) < n {
		if time.Now().After(deadline) {
			t.Fatalf("only %d signals queued, want at least %d", len(f.queue.snapshot()), n)
		}
		time.Sleep(time.Millisecond)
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

// readsOf is the three property reads of one player through owner, then the
// bus's answer to who owns its name now (confirm).
func readsOf(owner string) []string {
	return []string{"Get " + owner, "Get " + owner, "Get " + owner, "GetNameOwner " + busName}
}

// found is the player the fake bus reports for name through owner.
func found(name, owner string) mixer.Player {
	return mixer.Player{BusName: name, Connection: owner, Identity: "Example", DesktopEntry: "example", Status: mixer.StatusPlaying}
}

// scanned returns a tracker on a fake bus after its startup scan, which found
// the names in owners, and the bus (#278).
func scanned(t *testing.T, log *syncBuffer, owners, errs map[string]string) (*tracker, *fake) {
	t.Helper()
	tr, f, _ := scannedWith(t, log, fakeConfig{owners: owners, errs: errs})
	return tr, f
}

// live sends sig as the bus would, and returns what the tracker makes of it,
// with godbus's arrival number (#277, #278).
func live(t *testing.T, tr *tracker, f *fake, sig *dbus.Signal) []mixer.Event {
	t.Helper()
	f.emit(sig)
	return events(tr, received(t, f))
}

// scannedWith returns a tracker on a fake bus as cfg says after its startup
// scan, the bus, and the scan's snapshot. It installs noTimeout so ordering
// tests never depend on wall-clock call or confirm deadlines; virtual-clock
// tests override tr.withTimeout afterwards (MEDIA-01, MEDIA-07, ADR 0018,
// #277, #278).
func scannedWith(t *testing.T, log *syncBuffer, cfg fakeConfig) (*tracker, *fake, []mixer.Player) {
	t.Helper()
	f := fakeBus(t, cfg)
	tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
	tr.withTimeout = noTimeout
	snapshot, err := tr.list(f.queue)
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
		if evs := events(tr, sig); len(evs) != 0 {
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
	if evs := events(tr, statusSignal(current, "Stopped")); !slices.Equal(evs, want) {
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
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: c}, nil)

	if evs := events(tr, ownerSignal(x, a, b)); len(evs) != 0 {
		t.Errorf("older handover = %v, want no event", evs)
	}
	if got := tr.players[x].Connection; got != c {
		t.Errorf("x is on %q, want %s", got, c)
	}
	if got := drain(f.calls); len(got) != 0 {
		t.Errorf("bus calls for the older handover: %v, want none", got)
	}
}

// While Apptrol runs, a handover from the known owner replaces it, as before
// the guard: the old owner is removed, and the new one read and, once the bus
// confirms it, published (MEDIA-01, MEDIA-07, ADR 0018, #278).
func TestMEDIA07_AHandoverFromTheKnownOwnerReplacesIt(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: a}, nil)

	want := []mixer.Event{mixer.PlayerRemoved{BusName: x}, mixer.PlayerAdded{Player: found(x, b)}}
	if evs := live(t, tr, f, ownerSignal(x, a, b)); !slices.Equal(evs, want) {
		t.Errorf("handover = %v, want %v", evs, want)
	}
	if got := drain(f.calls); !slices.Equal(got, readsOf(b)) {
		t.Errorf("bus calls = %v, want only the reads of %s", got, b)
	}
}

// A program that gains a name is read after its own status changes that are
// still queued: the read already says Playing while the queued Playing waits,
// e.g. behind another player's start. The new name takes the status its
// program's other names hold, and the queued change reaches all of them in
// order, so the mixer sees this program start after the other one. Published
// with the read's Playing, the new name would make the queued change reach
// only the old name, whose program the mixer already counts as playing, and
// the other player would count as the last one started (MEDIA-06, MEDIA-07,
// ADR 0018, #278).
func TestMEDIA06_ANewNameTakesItsProgramsStatusUntilItsQueuedChanges(t *testing.T) {
	const a = ":1.7"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: a}, nil)
	if evs := events(tr, statusSignal(a, mixer.StatusPaused)); len(evs) != 1 {
		t.Fatalf("pause before the new name = %v, want one change", evs)
	}

	// The fake bus reads every player as Playing, as after the queued start.
	added := found(y, a)
	added.Status = mixer.StatusPaused
	want := []mixer.Event{mixer.PlayerAdded{Player: added}}
	if evs := live(t, tr, f, ownerSignal(y, "", a)); !slices.Equal(evs, want) {
		t.Errorf("new name = %v, want %v", evs, want)
	}

	// The queued start then reaches both names.
	want = []mixer.Event{
		mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPlaying},
		mixer.PlayerStatusChanged{BusName: y, Status: mixer.StatusPlaying},
	}
	if evs := events(tr, statusSignal(a, mixer.StatusPlaying)); !slices.Equal(evs, want) {
		t.Errorf("queued start = %v, want %v", evs, want)
	}
}

// At startup the program's other names were read too, before its queued
// changes as well, so they are not newer than this read: each scanned name
// keeps its own read. With the other name's Paused, a program read Paused and
// then Playing while another player was read Playing would be counted as
// starting after that player once the queued changes are handled, whatever
// the order the two started in (MEDIA-06, MEDIA-07, ADR 0018, #278).
func TestMEDIA06_AScannedNameKeepsItsOwnRead(t *testing.T) {
	const a = ":1.7"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	tr, _, snapshot := scannedWith(t, &syncBuffer{}, fakeConfig{
		owners: map[string]string{x: a, y: a}, playback: []string{mixer.StatusPaused}})
	paused := found(x, a)
	paused.Status = mixer.StatusPaused
	if want := []mixer.Player{paused, found(y, a)}; !slices.Equal(snapshot, want) {
		t.Errorf("snapshot = %v, want %v", snapshot, want)
	}
	if tr.scanning {
		t.Error("the tracker still counts as scanning after the scan")
	}
}

// The scan listed a name but could not get its owner (GetNameOwner failed).
// The first change after the scan then applies from any old owner, so its new
// owner is not lost; from then on the owner check applies again (MEDIA-01,
// ADR 0018, #278).
func TestMEDIA01_AHandoverSeenFirstAddsTheNewOwner(t *testing.T) {
	const a, b, c = ":1.7", ":1.8", ":1.9"
	unknown := mprisPrefix + "example.unknown"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{unknown: "org.freedesktop.DBus.Error.Failed"}, nil)

	want := []mixer.Event{mixer.PlayerAdded{Player: found(unknown, b)}}
	if evs := live(t, tr, f, ownerSignal(unknown, a, b)); !slices.Equal(evs, want) {
		t.Errorf("first handover = %v, want %v", evs, want)
	}
	if got := drain(f.calls); !slices.Equal(got, readsOf(b)) {
		t.Errorf("bus calls = %v, want only the reads of %s", got, b)
	}
	if evs := events(tr, ownerSignal(unknown, a, c)); len(evs) != 0 {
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
		if evs := events(tr, sig); len(evs) != 0 {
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
	if evs := events(tr, received(t, f)); !slices.Equal(evs, want) {
		t.Errorf("a new acquisition after the scan = %v, want %v", evs, want)
	}
	if evs := events(tr, ownerSignal(other, c, d)); len(evs) != 0 {
		t.Errorf("an out-of-step change of an unlisted name = %v, want no event", evs)
	}
}

// The scan found A, whose own acquisition is still queued; A then hands the
// name to B, and B back to A, each handled before the next one happens. Each
// step is applied or skipped from the known owner: the replay is skipped,
// both live handovers apply, and the name ends on A with no other event
// (MEDIA-01, MEDIA-07, ADR 0018, #278).
func TestMEDIA01_AHandoverAndBackEndsOnTheFirstOwner(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: a}, nil)

	evs := events(tr, ownerSignal(x, "", a))
	for _, sig := range []*dbus.Signal{ownerSignal(x, a, b), ownerSignal(x, b, a)} {
		evs = append(evs, live(t, tr, f, sig)...)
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
	if got, want := drain(f.calls), append(readsOf(b), readsOf(a)...); !slices.Equal(got, want) {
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
	tr, f := scanned(t, &syncBuffer{}, map[string]string{z: current},
		map[string]string{current: "org.freedesktop.DBus.Error.NoSuchObject"})
	if tr.pending[z].owner != current {
		t.Fatalf("after the scan z waits %+v, want a wait for %s", tr.pending[z], current)
	}

	for _, sig := range []*dbus.Signal{ownerSignal(z, "", former), ownerSignal(z, former, other)} {
		if evs := events(tr, sig); len(evs) != 0 {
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
	if got := drain(f.calls); len(got) != 0 {
		t.Errorf("bus calls = %v, want none", got)
	}
}

// A wait is due while a handover of its name is queued: the bus has handed
// the name on, and its signal waits. The session loop takes either first.
// Handover first: the waiting owner's wait ends, it is never read, and the new
// owner is published. Retry first: the waiting owner is read once more; still
// not ready, it waits again, and ready, it is not published, as the bus
// answers that the name has another owner now. Then the handover ends the wait
// and publishes the new owner. Each order is driven here, so every one runs
// (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_AHandoverAndADueRetryEndOnTheNewOwnerInEitherOrder(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	for _, tc := range []struct {
		name              string
		retryFirst, ready bool
	}{
		{"handover first", false, false},
		{"retry first, not ready", true, false},
		{"retry first, ready", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &syncBuffer{}
			tr, f := scanned(t, log, map[string]string{x: a},
				map[string]string{a: "org.freedesktop.DBus.Error.NoSuchObject"})
			if _, waits := tr.pending[x]; !waits {
				t.Fatal("x does not wait after the scan")
			}
			f.emit(ownerSignal(x, a, b)) // handed on; its signal is queued

			var evs []mixer.Event
			var wantCalls []string
			if tc.retryFirst {
				wantCalls = []string{"Get " + a} // the Identity read, not ready again
				if tc.ready {
					f.setErr(a, "")
					wantCalls = readsOf(a)
				}
				evs = append(evs, tr.retry(x)...)
			}
			evs = append(evs, events(tr, received(t, f))...)
			evs = append(evs, tr.retry(x)...) // ended: no read
			if want := []mixer.Event{mixer.PlayerAdded{Player: found(x, b)}}; !slices.Equal(evs, want) {
				t.Errorf("events = %v, want %v", evs, want)
			}
			if got, want := drain(f.calls), slices.Concat(wantCalls, readsOf(b)); !slices.Equal(got, want) {
				t.Errorf("bus calls = %v, want %v", got, want)
			}
			if _, waits := tr.pending[x]; waits {
				t.Errorf("x still waits: %+v", tr.pending[x])
			}
			if tc.ready && !strings.Contains(log.String(), "media player not published; its name has another owner now") {
				t.Errorf("no debug log for the former owner:\n%s", log.String())
			}
		})
	}
}

// Each turn of the session loop handles one signal or one retry and sends its
// events at once. A release queued before a slow read must reach the mixer
// while that read still hangs, whichever of the queued signals and a due
// retry the loop takes first. Each order is driven deterministically so both
// signals are guaranteed to be queued before the loop can consume the
// release: in the signal-first case, both signals are prefilled before the
// loop starts; in the retry-first case, the retry's reply is held back until
// both signals are queued (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
//
//	queued: x released by A,  z "" → D (D's answer held back)   due: y's retry
func TestMEDIA07_AReleaseIsNotHeldBehindASlowRead(t *testing.T) {
	const a, c, d = ":1.7", ":1.9", ":1.10"
	x, y, z := mprisPrefix+"example.x", mprisPrefix+"example.y", mprisPrefix+"example.z"
	for _, retryFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("retry first %v", retryFirst), func(t *testing.T) {
			gate := make(chan struct{})
			tr, f, _ := scannedWith(t, &syncBuffer{}, fakeConfig{
				owners: map[string]string{x: a, y: c},
				errs:   map[string]string{c: "org.freedesktop.DBus.Error.NoSuchObject"},
				gate:   map[string]chan struct{}{"Get " + d: gate},
			})
			w, waits := tr.pending[y]
			if !waits {
				t.Fatal("y does not wait after the scan")
			}
			w.due = time.Now().Add(time.Hour) // never due in this test
			if retryFirst {
				w.due = time.Now().Add(-time.Millisecond)
			}
			tr.pending[y] = w

			signals := newSignalQueue()
			var retryGate chan struct{}
			retryGateOpen := false
			if retryFirst {
				retryGate = make(chan struct{})
				retryGateOpen = true
				f.setGate("Get "+c, retryGate)
			} else {
				// Prefill both signals through the fake bus before the loop
				// starts so a loop that drained queued signals before emitting
				// would hang on z.
				f.emit(ownerSignal(x, a, ""))
				f.emit(ownerSignal(z, "", d))
				signals.DeliverSignal("", "", received(t, f))
				signals.DeliverSignal("", "", received(t, f))
			}

			out := make(chan mixer.Event, 8)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { _ = tr.follow(ctx, nil, signals, out); close(done) }()
			open := true
			stop := func() {
				if retryGateOpen {
					close(retryGate)
					retryGateOpen = false
				}
				if open {
					close(gate)
					open = false
				}
				cancel()
				<-done
			}
			defer stop()

			if retryFirst {
				select {
				case call := <-f.calls:
					if call != "Get "+c {
						t.Fatalf("first call = %q, want y's retry read through %s", call, c)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("y's due retry was not read")
				}
				// Hold y's retry reply until both signals are queued so the
				// next turn sees both signals already waiting.
				f.emit(ownerSignal(x, a, ""))
				f.emit(ownerSignal(z, "", d))
				signals.DeliverSignal("", "", received(t, f))
				signals.DeliverSignal("", "", received(t, f))
				close(retryGate)
				retryGateOpen = false
			}

			select {
			case ev := <-out:
				if want := (mixer.PlayerRemoved{BusName: x}); ev != mixer.Event(want) {
					t.Fatalf("first event = %v, want %v", ev, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("x's release did not reach the mixer while z's read hung")
			}
			close(gate)
			open = false
			select {
			case ev := <-out:
				if want := (mixer.PlayerAdded{Player: found(z, d)}); ev != mixer.Event(want) {
					t.Errorf("after the read = %v, want %v", ev, want)
				}
			case <-time.After(2 * time.Second):
				t.Error("z was not published after its read")
			}
		})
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
		if evs := events(tr, sig); len(evs) != 0 {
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
	if evs := events(tr, received(t, f)); !slices.Equal(evs, want) {
		t.Errorf("the bus's handover = %v, want %v", evs, want)
	}
}

// The known owner's release removes its name; a release that names another
// owner is older and is ignored (MEDIA-01, ADR 0018, #278).
func TestMEDIA01_OnlyTheKnownOwnersReleaseRemovesTheName(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	tr, _ := scanned(t, &syncBuffer{}, map[string]string{x: a, y: a}, nil)

	if evs, want := events(tr, ownerSignal(x, a, "")), []mixer.Event{mixer.PlayerRemoved{BusName: x}}; !slices.Equal(evs, want) {
		t.Errorf("the owner's release = %v, want %v", evs, want)
	}
	if _, known := tr.nameOwner[x]; known {
		t.Errorf("x still has the known owner %q after its release", tr.nameOwner[x])
	}
	if evs := events(tr, ownerSignal(y, b, "")); len(evs) != 0 {
		t.Errorf("another owner's release = %v, want no event", evs)
	}
	if got := tr.players[y].Connection; got != a {
		t.Errorf("y is on %q, want %s", got, a)
	}
}

// After the startup scan, x is taken by A and handed on to B before Apptrol
// handles either change, the live case of #277. A still answers through its
// unique name, so its read succeeds, but the bus's answer to who owns x now
// names B: A is never published, and R can never pause it. The queued
// handover then starts from A, the owner the tracker still knows, so it
// applies, and B is published (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_AQueuedAcquisitionAndHandoverNeverPublishTheFormerOwner(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	log := &syncBuffer{}
	tr, f := scanned(t, log, nil, nil)
	f.emit(ownerSignal(x, "", a))
	f.emit(ownerSignal(x, a, b))

	first := events(tr, received(t, f))
	if len(first) != 0 {
		t.Errorf("A's acquisition = %v, want no event: x is B's already", first)
	}
	if _, added := tr.players[x]; added || tr.nameOwner[x] != a {
		t.Errorf("after A's acquisition: player %+v, known owner %q; want no player, known owner %s", tr.players[x], tr.nameOwner[x], a)
	}
	want := []mixer.Event{mixer.PlayerAdded{Player: found(x, b)}}
	if evs := events(tr, received(t, f)); !slices.Equal(evs, want) {
		t.Errorf("the handover = %v, want %v", evs, want)
	}
	if got, want := drain(f.calls), append(readsOf(a), readsOf(b)...); !slices.Equal(got, want) {
		t.Errorf("bus calls = %v, want %v", got, want)
	}
	if !strings.Contains(log.String(), "media player not published; its name has another owner now") {
		t.Errorf("no debug log for the former owner:\n%s", log.String())
	}
}

// A waiting player becomes ready, and during its retry read the bus hands its
// name to B. The bus's answer after the read names B, so the former owner is
// not published; the queued handover then publishes B (MEDIA-01, MEDIA-07,
// ADR 0018, #277, #278).
func TestMEDIA07_ARetryIsNotPublishedWhenItsNameMovesDuringTheRead(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: a},
		map[string]string{a: "org.freedesktop.DBus.Error.NoSuchObject"})
	if _, waits := tr.pending[x]; !waits {
		t.Fatal("x does not wait after the scan")
	}
	f.setErr(a, "")
	f.sendBefore("Get "+a, ownerSignal(x, a, b))

	if evs := tr.retry(x); len(evs) != 0 {
		t.Errorf("retry = %v, want no event: x moved to B during the read", evs)
	}
	if _, added := tr.players[x]; added {
		t.Errorf("the former owner is published: %+v", tr.players[x])
	}
	want := []mixer.Event{mixer.PlayerAdded{Player: found(x, b)}}
	if evs := events(tr, received(t, f)); !slices.Equal(evs, want) {
		t.Errorf("the handover = %v, want %v", evs, want)
	}
	if got, want := drain(f.calls), append(readsOf(a), readsOf(b)...); !slices.Equal(got, want) {
		t.Errorf("bus calls = %v, want %v", got, want)
	}
}

// A handover and back, A → B → A, lands during A's read. The bus's answer
// names A, so A is published, and both changes are already in that answer:
// they are skipped, with no removal and no read of B (MEDIA-01, MEDIA-07,
// ADR 0018, #277, #278).
func TestMEDIA07_AHandoverAndBackDuringTheReadIsInTheOwnerAnswer(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	tr, f := scanned(t, &syncBuffer{}, nil, nil)
	f.sendBefore("Get "+a, ownerSignal(x, a, b), ownerSignal(x, b, a))

	want := []mixer.Event{mixer.PlayerAdded{Player: found(x, a)}}
	if evs := live(t, tr, f, ownerSignal(x, "", a)); !slices.Equal(evs, want) {
		t.Errorf("A's acquisition = %v, want %v", evs, want)
	}
	for range 2 {
		sig := received(t, f)
		if evs := events(tr, sig); len(evs) != 0 {
			t.Errorf("change %v = %v, want no event: already in the answer", sig.Body, evs)
		}
	}
	if got := drain(f.calls); !slices.Equal(got, readsOf(a)) {
		t.Errorf("bus calls = %v, want only the reads of %s", got, a)
	}
	if got := tr.players[x].Connection; got != a || tr.nameOwner[x] != a {
		t.Errorf("x is on %q, known owner %q; want %s", got, tr.nameOwner[x], a)
	}
}

// The bus does not answer who owns the name after a player's read: an error,
// or no answer before the call's context ends, as at its timeout. The player
// is still published, as before the check: a failed check never drops a
// player (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA01_AFailedOwnerCheckStillPublishesThePlayer(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"
	want := []mixer.Event{mixer.PlayerAdded{Player: found(x, a)}}

	t.Run("error", func(t *testing.T) {
		log := &syncBuffer{}
		tr, f := scanned(t, log, nil, nil)
		f.emit(ownerSignal(x, "", a))
		f.setOwner(x, "org.freedesktop.DBus.Error.Failed")
		if evs := events(tr, received(t, f)); !slices.Equal(evs, want) {
			t.Errorf("acquisition = %v, want %v", evs, want)
		}
		if !strings.Contains(log.String(), "media player owner check failed; publishing it") {
			t.Errorf("no debug log for the failed check:\n%s", log.String())
		}
	})

	t.Run("no answer", func(t *testing.T) {
		log := &syncBuffer{}
		confirmGate := make(chan struct{})
		defer close(confirmGate)
		f := fakeBus(t, fakeConfig{gate: map[string]chan struct{}{"GetNameOwner " + x: confirmGate}})
		tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
		clock := &fakeClock{}
		tr.withTimeout = clock.withTimeout
		f.emit(ownerSignal(x, "", a))
		sig := received(t, f)
		result := make(chan []mixer.Event, 1)
		go func() { result <- events(tr, sig) }()
		for call := ""; call != "GetNameOwner "+busName; {
			select {
			case call = <-f.calls:
			case <-time.After(2 * time.Second):
				t.Fatal("the owner check never reached the bus")
			}
		}
		if got := clock.advance(confirmTimeout); got != 1 {
			t.Fatalf("timers expired at confirmTimeout = %d, want 1", got)
		}
		select {
		case evs := <-result:
			if !slices.Equal(evs, want) {
				t.Errorf("acquisition = %v, want %v", evs, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the acquisition did not end after confirmTimeout expired")
		}
		if !strings.Contains(log.String(), "media player owner check failed; publishing it") {
			t.Errorf("no debug log for the timed-out check:\n%s", log.String())
		}
	})

	t.Run("shutdown", func(t *testing.T) {
		log := &syncBuffer{}
		confirmGate := make(chan struct{})
		defer close(confirmGate)
		f := fakeBus(t, fakeConfig{gate: map[string]chan struct{}{"GetNameOwner " + x: confirmGate}})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tr := newTracker(ctx, New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
		tr.withTimeout = noTimeout
		f.emit(ownerSignal(x, "", a))
		sig := received(t, f)
		result := make(chan []mixer.Event, 1)
		go func() { result <- events(tr, sig) }()
		for call := ""; call != "GetNameOwner "+busName; {
			select {
			case call = <-f.calls:
			case <-time.After(2 * time.Second):
				t.Fatal("the owner check never reached the bus")
			}
		}
		cancel() // lifetime context canceled (shutdown): must not fail-open
		select {
		case evs := <-result:
			if len(evs) != 0 {
				t.Errorf("acquisition during shutdown = %v, want no event", evs)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the acquisition did not end after shutdown")
		}
		if _, added := tr.players[x]; added {
			t.Errorf("unconfirmed player tracked during shutdown: %+v", tr.players[x])
		}
		if strings.Contains(log.String(), "media player owner check failed; publishing it") {
			t.Errorf("unexpected fail-open log during shutdown:\n%s", log.String())
		}
	})
}

// The connection closes while the tracker waits for the bus: during the owner
// check after a player's read, and during the startup scan. godbus fails the
// waiting call with a transport error, but it cancels the connection's context
// first, so the tracker sees the session ending. Nothing is published from the
// closed connection — no PlayerAdded, no snapshot — before the session ends
// and DesktopDisconnected follows; the session's own context is still alive,
// so this is not the shutdown case.
//
// In confirm, the ending() branch is guarded by:
//   - TestMEDIA01_AFailedOwnerCheckStillPublishesThePlayer/"shutdown" (t.ctx canceled)
//   - "during the owner check" below (closed conn: must take ending() with
//     broken == nil and no "skipped" log, rather than falling into
//     failedOnConnection)
//   - "during the owner check with expired timeout" below (closed conn whose
//     confirm context also timed out, so failedOnConnection is false and only
//     ending() stops fail-open)
//
// (DESK-02, MEDIA-01, ADR 0017, ADR 0018, #328).
func TestDESK02_AClosedConnectionPublishesNoPlayer(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"

	t.Run("during the owner check", func(t *testing.T) {
		log := &syncBuffer{}
		confirmGate := make(chan struct{})
		defer close(confirmGate)
		f := fakeBus(t, fakeConfig{gate: map[string]chan struct{}{"GetNameOwner " + x: confirmGate}})
		tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
		tr.withTimeout = noTimeout
		f.emit(ownerSignal(x, "", a))
		sig := received(t, f)
		result := make(chan []mixer.Event, 1)
		go func() { result <- events(tr, sig) }()
		for call := ""; call != "GetNameOwner "+busName; {
			select {
			case call = <-f.calls:
			case <-time.After(2 * time.Second):
				t.Fatal("the owner check never reached the bus")
			}
		}
		_ = f.conn.Close() // the connection closes; the session's context stays alive
		select {
		case evs := <-result:
			if len(evs) != 0 {
				t.Errorf("acquisition on a closed connection = %v, want no event", evs)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the acquisition did not end after the connection closed")
		}
		if _, added := tr.players[x]; added {
			t.Errorf("player tracked from a closed connection: %+v", tr.players[x])
		}
		if tr.broken != nil {
			t.Errorf("tr.broken = %v, want nil (closed connection must take ending(), not failedOnConnection)", tr.broken)
		}
		if !errors.Is(tr.ending(), errConnClosed) {
			t.Errorf("tr.ending() = %v, want errConnClosed", tr.ending())
		}
		if strings.Contains(log.String(), "media player skipped; its owner is unknown") {
			t.Errorf("closed connection took failedOnConnection instead of ending():\n%s", log.String())
		}
		if strings.Contains(log.String(), "media player owner check failed; publishing it") {
			t.Errorf("fail-open on a closed connection:\n%s", log.String())
		}
	})

	t.Run("during the owner check with expired timeout", func(t *testing.T) {
		log := &syncBuffer{}
		confirmGate := make(chan struct{})
		defer close(confirmGate)
		f := fakeBus(t, fakeConfig{gate: map[string]chan struct{}{"GetNameOwner " + x: confirmGate}})
		tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
		// Cancel confirm's context immediately while closing the connection
		// right before confirm sends, so GetNameOwner returns context.Canceled
		// (where failedOnConnection is false) while conn.Context() is already
		// canceled: only confirm's ending() branch prevents fail-open (#328).
		calls := 0
		tr.withTimeout = func(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
			calls++
			if calls == 2 { // confirm's timeout, after add's property reads succeeded
				_ = f.conn.Close()
				ctx, cancel := context.WithCancel(parent)
				cancel()
				return ctx, cancel
			}
			return noTimeout(parent, limit)
		}
		f.emit(ownerSignal(x, "", a))
		sig := received(t, f)
		if evs := events(tr, sig); len(evs) != 0 {
			t.Errorf("acquisition with closed connection and expired confirm timeout = %v, want no event", evs)
		}
		if _, added := tr.players[x]; added {
			t.Errorf("player tracked from a closed connection: %+v", tr.players[x])
		}
		if strings.Contains(log.String(), "media player owner check failed; publishing it") {
			t.Errorf("fail-open on a closed connection with expired confirm timeout:\n%s", log.String())
		}
	})

	t.Run("a failed write ends the session", func(t *testing.T) {
		log := &syncBuffer{}
		fail := &atomic.Bool{}
		tr, f, _ := scannedWith(t, log, fakeConfig{failGetNameOwner: fail})
		fail.Store(true) // the scan is done; the owner check's write fails, the connection stays open
		out := make(chan mixer.Event, 8)
		ended := make(chan error, 1)
		go func() { ended <- tr.follow(t.Context(), f.conn.Context().Done(), f.queue, out) }()
		f.emit(ownerSignal(x, "", a))
		select {
		case err := <-ended:
			if err == nil || errors.Is(err, context.Canceled) {
				t.Errorf("follow ended with %v, want the connection's failure", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the session did not end after a call failed on the connection")
		}
		select {
		case ev := <-out:
			t.Errorf("event from a failed owner check = %v, want none", ev)
		default:
		}
		if !f.conn.Connected() {
			t.Error("the connection closed; this case needs it open, as after a failed write")
		}
	})

	t.Run("a close seen before the send always wins", func(t *testing.T) {
		// The channel has room, so both the send and the close are ready.
		// A single select would pick either at random; sendLive checks the
		// close first, so nothing is ever sent (DESK-02).
		for range 200 {
			out := make(chan mixer.Event, 1)
			closed := make(chan struct{})
			close(closed)
			if sendLive(t.Context(), closed, out, mixer.PlayerAdded{Player: found(x, a)}) {
				t.Fatal("sent after the connection closed, want dropped")
			}
			if len(out) != 0 {
				t.Fatalf("event channel holds %v after the close, want nothing", <-out)
			}
		}
	})

	t.Run("a waiting event is dropped when the connection closes", func(t *testing.T) {
		// Nobody reads out, as when the event channel is full. Whether the
		// close comes before the send starts or while it waits (the test
		// cannot force which), nothing is sent and the send reports failure;
		// a send that waited only on the session's context would block here
		// for good (DESK-02).
		for _, early := range []bool{true, false} {
			out := make(chan mixer.Event)
			closed := make(chan struct{})
			if early {
				close(closed)
			}
			result := make(chan bool, 1)
			go func() { result <- sendLive(t.Context(), closed, out, mixer.PlayerAdded{Player: found(x, a)}) }()
			if !early {
				close(closed)
			}
			select {
			case ok := <-result:
				if ok {
					t.Errorf("closed before the send = %v: sent, want dropped", early)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("closed before the send = %v: the send kept waiting after the connection closed", early)
			}
		}
	})

	t.Run("during the startup scan", func(t *testing.T) {
		log := &syncBuffer{}
		scanGate := make(chan struct{})
		defer close(scanGate)
		f := fakeBus(t, fakeConfig{
			owners: map[string]string{x: a},
			gate:   map[string]chan struct{}{"GetNameOwner " + x: scanGate},
		})
		tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
		tr.withTimeout = noTimeout
		type scan struct {
			players []mixer.Player
			err     error
		}
		result := make(chan scan, 1)
		go func() {
			players, err := tr.list(f.queue)
			result <- scan{players, err}
		}()
		for call := ""; call != "GetNameOwner "+busName; {
			select {
			case call = <-f.calls:
			case <-time.After(2 * time.Second):
				t.Fatal("the scan's owner question never reached the bus")
			}
		}
		_ = f.conn.Close()
		select {
		case got := <-result:
			if got.err == nil {
				t.Errorf("scan on a closed connection = %v, nil error; want an error and no snapshot", got.players)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the scan did not end after the connection closed")
		}
	})
}

// A handover A → B of A's only name: A's PlayerRemoved reaches the mixer at
// once, while B's read is still held, so R cannot reach A through a name it
// has lost. B's PlayerAdded follows when its read returns (MEDIA-01,
// MEDIA-07, ADR 0018, #278).
func TestMEDIA07_AHandoverRemovesTheFormerOwnerBeforeTheNewOwnerIsRead(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"
	gate := make(chan struct{})
	tr, f, _ := scannedWith(t, &syncBuffer{}, fakeConfig{
		owners: map[string]string{x: a},
		gate:   map[string]chan struct{}{"Get " + b: gate},
	})
	f.emit(ownerSignal(x, a, b))
	signals := newSignalQueue()
	signals.DeliverSignal("", "", received(t, f))
	out := make(chan mixer.Event, 4)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { _ = tr.follow(ctx, nil, signals, out); close(done) }()
	open := true
	defer func() {
		if open {
			close(gate)
		}
		cancel()
		<-done
	}()

	select {
	case ev := <-out:
		if want := (mixer.PlayerRemoved{BusName: x}); ev != mixer.Event(want) {
			t.Fatalf("first event = %v, want %v", ev, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("A's removal did not reach the mixer while B's read was held")
	}
	close(gate)
	open = false
	select {
	case ev := <-out:
		if want := (mixer.PlayerAdded{Player: found(x, b)}); ev != mixer.Event(want) {
			t.Errorf("after B's read = %v, want %v", ev, want)
		}
	case <-time.After(2 * time.Second):
		t.Error("B was not published after its read")
	}
}

// A PropertiesChanged from a tracked connection on another object path is not
// its player's, even with the Player interface: it is ignored. A signal sent
// straight to Apptrol reaches it whatever its match rules say. The player's
// own object still counts (MEDIA-01, ADR 0018, #278).
func TestMEDIA01_APlaybackChangeFromAnotherObjectIsIgnored(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"
	tr := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)
	tr.track(mixer.Player{BusName: x, Connection: a, Status: mixer.StatusPlaying})

	other := statusSignal(a, mixer.StatusPaused)
	other.Path = "/org/example/Other"
	if evs := events(tr, other); len(evs) != 0 {
		t.Errorf("a change from %s = %v, want no event", other.Path, evs)
	}
	if got := tr.players[x].Status; got != mixer.StatusPlaying {
		t.Errorf("x = %q after a change from another object, want Playing", got)
	}
	want := []mixer.Event{mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPaused}}
	if evs := events(tr, statusSignal(a, mixer.StatusPaused)); !slices.Equal(evs, want) {
		t.Errorf("the player's own change = %v, want %v", evs, want)
	}
}

// Every confirmed live name adds a nameSeq fence; an accepted release clears
// it once the ordered signal stream has passed that fence, so a long session
// with per-process names does not grow nameSeq without bound, while a release
// from before the fence is still rejected and keeps its fence until a later
// release passes it (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_AnAcceptedReleaseDropsItsNameFence(t *testing.T) {
	t.Run("distinct names leave nameSeq empty", func(t *testing.T) {
		tr, f := scanned(t, &syncBuffer{}, nil, nil)
		for i := range 12 {
			name := fmt.Sprintf("%sexample.instance%d", mprisPrefix, i+1)
			conn := fmt.Sprintf(":1.%d", 100+i)
			if evs, want := live(t, tr, f, ownerSignal(name, "", conn)), []mixer.Event{mixer.PlayerAdded{Player: found(name, conn)}}; !slices.Equal(evs, want) {
				t.Fatalf("acquisition %d = %v, want %v", i, evs, want)
			}
			if tr.nameSeq[name] == 0 {
				t.Fatalf("confirmed %s has no nameSeq fence", name)
			}
			if evs, want := live(t, tr, f, ownerSignal(name, conn, "")), []mixer.Event{mixer.PlayerRemoved{BusName: name}}; !slices.Equal(evs, want) {
				t.Fatalf("release %d = %v, want %v", i, evs, want)
			}
		}
		if len(tr.nameSeq) != 0 || len(tr.nameOwner) != 0 || len(tr.players) != 0 || len(tr.owners) != 0 {
			t.Errorf("left behind after releases: nameSeq=%v nameOwner=%v players=%v owners=%v",
				tr.nameSeq, tr.nameOwner, tr.players, tr.owners)
		}
	})

	t.Run("pre-fence release keeps fence until post-fence release", func(t *testing.T) {
		const a, b = ":1.7", ":1.8"
		x := mprisPrefix + "example.x"
		tr, f := scanned(t, &syncBuffer{}, nil, nil)
		// A release and re-acquisition land before confirm's answer during A's read.
		f.sendBefore("Get "+a, ownerSignal(x, a, ""), ownerSignal(x, "", a))

		if evs, want := live(t, tr, f, ownerSignal(x, "", a)), []mixer.Event{mixer.PlayerAdded{Player: found(x, a)}}; !slices.Equal(evs, want) {
			t.Fatalf("A's acquisition = %v, want %v", evs, want)
		}
		fence := tr.nameSeq[x]
		if fence == 0 {
			t.Fatal("confirmed x has no nameSeq fence")
		}
		// The queued pre-fence release is rejected and must leave the fence intact
		// so the queued re-acquisition right behind it is also skipped.
		if evs := events(tr, received(t, f)); len(evs) != 0 {
			t.Errorf("pre-fence release = %v, want no event", evs)
		}
		if got := tr.nameSeq[x]; got != fence {
			t.Fatalf("nameSeq[x] after pre-fence release = %d, want %d", got, fence)
		}
		if evs := events(tr, received(t, f)); len(evs) != 0 {
			t.Errorf("pre-fence re-acquisition = %v, want no event", evs)
		}
		// A live post-fence release is accepted and drops the fence.
		if evs, want := live(t, tr, f, ownerSignal(x, a, "")), []mixer.Event{mixer.PlayerRemoved{BusName: x}}; !slices.Equal(evs, want) {
			t.Errorf("live release = %v, want %v", evs, want)
		}
		if _, fenced := tr.nameSeq[x]; fenced {
			t.Errorf("nameSeq still holds %s after accepted release: %v", x, tr.nameSeq)
		}
		// After dropping the fence, pre-scan and out-of-step changes are still
		// rejected, while a new live acquisition works.
		preScan := ownerSignal(x, "", b)
		preScan.Sequence = tr.scanSeq - 1
		if evs := events(tr, preScan); len(evs) != 0 {
			t.Errorf("pre-scan change after release = %v, want no event", evs)
		}
		if evs := events(tr, ownerSignal(x, a, b)); len(evs) != 0 {
			t.Errorf("out-of-step change after release = %v, want no event", evs)
		}
		if evs, want := live(t, tr, f, ownerSignal(x, "", b)), []mixer.Event{mixer.PlayerAdded{Player: found(x, b)}}; !slices.Equal(evs, want) {
			t.Errorf("new acquisition after release = %v, want %v", evs, want)
		}
	})
}

// fakeClock drives tracker.withTimeout deterministically without wall-clock
// sleeps, recording each timeout limit requested and canceling contexts whose
// virtual deadline has passed (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
type fakeClock struct {
	mu     sync.Mutex
	now    time.Duration
	limits []time.Duration
	timers []fakeTimer
}

type fakeTimer struct {
	deadline time.Duration
	ctx      context.Context
	cancel   context.CancelFunc
}

func (c *fakeClock) withTimeout(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	c.mu.Lock()
	c.limits = append(c.limits, limit)
	if limit <= 0 {
		c.mu.Unlock()
		cancel()
		return ctx, cancel
	}
	c.timers = append(c.timers, fakeTimer{deadline: c.now + limit, ctx: ctx, cancel: cancel})
	c.mu.Unlock()
	return ctx, cancel
}

// advance moves the virtual clock forward by d and cancels every still-active
// timer whose deadline is reached, returning how many timers expired.
func (c *fakeClock) advance(d time.Duration) int {
	c.mu.Lock()
	c.now += d
	var expired []context.CancelFunc
	kept := c.timers[:0]
	for _, tm := range c.timers {
		if tm.ctx.Err() != nil {
			continue
		}
		if tm.deadline <= c.now {
			expired = append(expired, tm.cancel)
		} else {
			kept = append(kept, tm)
		}
	}
	c.timers = kept
	c.mu.Unlock()
	for _, cancel := range expired {
		cancel()
	}
	return len(expired)
}

func (c *fakeClock) recordedLimits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.limits)
}

// A player's property read gets its full callTimeout (2 s) and its post-read
// GetNameOwner confirmation gets its own fresh confirmTimeout (250 ms) context
// created right before sending. Even when both stall, one publish ends after
// callTimeout + confirmTimeout (2.25 s) — not two full callTimeouts (~4 s) —
// publishing the player fail-open and processing an unrelated release queued
// behind it right away (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA07_ReadAndConfirmUseSeparateBoundedTimeouts(t *testing.T) {
	const a, d = ":1.7", ":1.10"
	x, z := mprisPrefix+"example.x", mprisPrefix+"example.z"

	for _, tc := range []struct {
		name          string
		exhaustOnRead bool
		wantStatus    string
	}{
		{"slow read then stalled confirm", false, mixer.StatusPlaying},
		{"read times out then stalled confirm", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &syncBuffer{}
			readGate := make(chan struct{})
			confirmGate := make(chan struct{})
			gates := map[string]chan struct{}{"GetNameOwner " + z: confirmGate}
			if tc.exhaustOnRead {
				gates["Get "+d+" PlaybackStatus"] = readGate
			} else {
				gates["Get "+d] = readGate
			}
			tr, f, _ := scannedWith(t, log, fakeConfig{
				owners: map[string]string{x: a},
				gate:   gates,
			})

			clock := &fakeClock{}
			tr.withTimeout = clock.withTimeout

			// Send both signals through the fake bus so they share its
			// monotonic sequence counter and keep its owner table consistent.
			f.emit(ownerSignal(z, "", d))
			f.emit(ownerSignal(x, a, ""))
			signals := newSignalQueue()
			signals.DeliverSignal("", "", received(t, f))
			signals.DeliverSignal("", "", received(t, f))
			out := make(chan mixer.Event, 4)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { _ = tr.follow(ctx, nil, signals, out); close(done) }()
			readGateOpen := true
			defer func() {
				if readGateOpen {
					close(readGate)
				}
				close(confirmGate)
				cancel()
				<-done
			}()

			waitCall := func(want string) {
				t.Helper()
				select {
				case got := <-f.calls:
					if got != want {
						t.Fatalf("bus call = %q, want %q", got, want)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("timed out waiting for bus call %q", want)
				}
			}

			if tc.exhaustOnRead {
				// Identity, DesktopEntry, then PlaybackStatus (stalled on readGate).
				waitCall("Get " + d)
				waitCall("Get " + d)
				waitCall("Get " + d)
				// Expire the full callTimeout read budget; confirm must still start
				// on its own fresh confirmTimeout context and reach the bus.
				if got := clock.advance(callTimeout); got != 1 {
					t.Fatalf("timers expired at callTimeout = %d, want 1", got)
				}
				waitCall("GetNameOwner " + busName)
			} else {
				// Identity starts and blocks on readGate; advancing almost to
				// callTimeout keeps the read alive, then releasing readGate lets
				// all three Gets finish and leaves confirm stalled on confirmGate.
				waitCall("Get " + d)
				if got := clock.advance(callTimeout - 100*time.Millisecond); got != 0 {
					t.Fatalf("timers expired before callTimeout = %d, want 0", got)
				}
				close(readGate)
				readGateOpen = false
				waitCall("Get " + d)
				waitCall("Get " + d)
				waitCall("GetNameOwner " + busName)
			}

			// Confirm must time out after confirmTimeout (250 ms), not a second
			// callTimeout (2 s).
			if got := clock.advance(confirmTimeout); got != 1 {
				t.Fatalf("timers expired at confirmTimeout = %d, want 1", got)
			}

			wantZ := found(z, d)
			wantZ.Status = tc.wantStatus
			select {
			case ev := <-out:
				if want := (mixer.PlayerAdded{Player: wantZ}); ev != mixer.Event(want) {
					t.Fatalf("first event = %v, want %v", ev, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("z was not published (fail-open) when confirmTimeout expired")
			}
			select {
			case ev := <-out:
				if want := (mixer.PlayerRemoved{BusName: x}); ev != mixer.Event(want) {
					t.Fatalf("second event = %v, want %v", ev, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("x's queued release was not processed after callTimeout + confirmTimeout")
			}
			if got, want := clock.recordedLimits(), []time.Duration{callTimeout, confirmTimeout}; !slices.Equal(got, want) {
				t.Errorf("timeout limits = %v, want %v", got, want)
			}
			if !strings.Contains(log.String(), "media player owner check failed; publishing it") {
				t.Errorf("no debug log for the failed owner check:\n%s", log.String())
			}
		})
	}
}

// A slow player whose optional property read hangs until its callTimeout
// deadline (even if Apptrol is descheduled well past callTimeout +
// confirmTimeout while waiting for the reply) must never prevent post-read
// GetNameOwner confirmation from being sent on a healthy bus: confirm creates
// its own fresh confirmTimeout context right before sending, sees B, and
// refuses to publish A (closing the #277 fail-open window on a healthy bus).
// The queued handover then publishes B (MEDIA-01, MEDIA-07, ADR 0018, #277,
// #278).
func TestMEDIA07_ASlowReadDoesNotStarveOwnerConfirmation(t *testing.T) {
	const a, b = ":1.7", ":1.8"
	x := mprisPrefix + "example.x"

	for _, tc := range []struct {
		name     string
		hangProp string
		gets     int // number of Get calls up to and including the hanging one
	}{
		{"DesktopEntry hangs", "DesktopEntry", 2},
		{"PlaybackStatus hangs", "PlaybackStatus", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &syncBuffer{}
			readGate := make(chan struct{})
			tr, f, _ := scannedWith(t, log, fakeConfig{
				gate: map[string]chan struct{}{"Get " + a + " " + tc.hangProp: readGate},
			})
			defer close(readGate)

			clock := &fakeClock{}
			tr.withTimeout = clock.withTimeout

			// Queue A's acquisition and A → B on the healthy fake bus before
			// handling either signal.
			f.emit(ownerSignal(x, "", a))
			f.emit(ownerSignal(x, a, b))
			sigA := received(t, f)
			sigB := received(t, f)

			result := make(chan []mixer.Event, 1)
			go func() { result <- events(tr, sigA) }()

			for range tc.gets {
				select {
				case got := <-f.calls:
					if got != "Get "+a {
						t.Fatalf("bus call = %q, want Get %s", got, a)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("timed out waiting for %s Get on %s", tc.hangProp, a)
				}
			}

			// Advance well past callTimeout + confirmTimeout while readGate
			// stays held (simulating both a read timeout and descheduling
			// across both durations). Confirm must still create a fresh
			// confirmTimeout context, send GetNameOwner, and see B.
			if got := clock.advance(callTimeout + confirmTimeout + time.Second); got != 1 {
				t.Fatalf("timers expired on read hang = %d, want 1", got)
			}

			select {
			case evs := <-result:
				if len(evs) != 0 {
					t.Errorf("A's acquisition = %v, want no event: confirm must still run and see B", evs)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("A's acquisition did not finish after its read deadline expired")
			}
			aLimits := clock.recordedLimits()
			if _, added := tr.players[x]; added || tr.nameOwner[x] != a {
				t.Errorf("after A's acquisition: player %+v, known owner %q; want no player, known owner %s",
					tr.players[x], tr.nameOwner[x], a)
			}
			if got, want := drain(f.calls), []string{"GetNameOwner " + busName}; !slices.Equal(got, want) {
				t.Errorf("bus calls after read timeout = %v, want %v", got, want)
			}
			if want := []time.Duration{callTimeout, confirmTimeout}; !slices.Equal(aLimits, want) {
				t.Errorf("timeout limits during A's acquisition = %v, want %v", aLimits, want)
			}
			if !strings.Contains(log.String(), "media player not published; its name has another owner now") {
				t.Errorf("no debug log for confirm rejecting A:\n%s", log.String())
			}

			// The queued handover then publishes B.
			want := []mixer.Event{mixer.PlayerAdded{Player: found(x, b)}}
			if evs := events(tr, sigB); !slices.Equal(evs, want) {
				t.Errorf("handover A → B = %v, want %v", evs, want)
			}
			if got := tr.players[x].Connection; got != b {
				t.Errorf("x is on %q after handover, want %s", got, b)
			}
		})
	}
}

// Property reads keep their full callTimeout (2 s) rather than losing
// confirmTimeout (250 ms) from their budget: a reply arriving after
// callTimeout - confirmTimeout (1.75 s) and before callTimeout (2 s) is still
// used, so a late Identity does not drop discovery (MEDIA-01), a late
// DesktopEntry does not lose an app/output match (MEDIA-12), and a late
// PlaybackStatus=Playing still publishes the player as Playing so R lights up
// and pauses it (MEDIA-07, MEDIA-09, MEDIA-12, ADR 0018, #277, #278).
func TestMEDIA09_ALatePropertyReplyWithinCallTimeoutIsStillUsed(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"
	lateReply := callTimeout - confirmTimeout + 50*time.Millisecond // 1.8 s

	for _, tc := range []struct {
		name string
		prop string
		gets int
	}{
		{"Identity at 1.8 s", "Identity", 1},
		{"DesktopEntry at 1.8 s", "DesktopEntry", 2},
		{"PlaybackStatus at 1.8 s", "PlaybackStatus", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := make(chan struct{})
			tr, f, _ := scannedWith(t, &syncBuffer{}, fakeConfig{
				gate: map[string]chan struct{}{"Get " + a + " " + tc.prop: gate},
			})
			gateOpen := true
			defer func() {
				if gateOpen {
					close(gate)
				}
			}()

			clock := &fakeClock{}
			tr.withTimeout = clock.withTimeout

			f.emit(ownerSignal(x, "", a))
			sig := received(t, f)

			result := make(chan []mixer.Event, 1)
			go func() { result <- events(tr, sig) }()

			for range tc.gets {
				select {
				case got := <-f.calls:
					if got != "Get "+a {
						t.Fatalf("bus call = %q, want Get %s", got, a)
					}
				case <-time.After(2 * time.Second):
					t.Fatalf("timed out waiting for %s Get on %s", tc.prop, a)
				}
			}

			// Advance virtual time to 1.8 s (past 1.75 s, before 2.0 s). Only
			// open the gate if the read context is still alive, so an
			// erroneously shortened read deadline fails deterministically
			// without racing the reply.
			if clock.advance(lateReply) == 0 {
				close(gate)
				gateOpen = false
			}

			select {
			case evs := <-result:
				want := []mixer.Event{mixer.PlayerAdded{Player: found(x, a)}}
				if !slices.Equal(evs, want) {
					t.Errorf("acquisition with %s arriving at %v = %v, want %v", tc.prop, lateReply, evs, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("acquisition did not finish after %s arrived at %v", tc.prop, lateReply)
			}
			if got, want := clock.recordedLimits(), []time.Duration{callTimeout, confirmTimeout}; !slices.Equal(got, want) {
				t.Errorf("timeout limits = %v, want %v", got, want)
			}
		})
	}
}

// Production timeout construction (without a mock clock) sets a real
// callTimeout (2 s) deadline for property reads and a separate, fresh
// confirmTimeout (250 ms) deadline rooted at tracker.ctx for GetNameOwner
// confirmation (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func TestMEDIA01_ProductionTimeoutsGiveFullReadAndShortConfirmBudgets(t *testing.T) {
	// Verify tracker.timeout's production nil-override path directly.
	base := newTracker(context.Background(), New(slog.New(slog.DiscardHandler), ""), nil)
	for _, limit := range []time.Duration{callTimeout, confirmTimeout} {
		before := time.Now()
		ctx, cancel := base.timeout(base.ctx, limit)
		after := time.Now()
		d, ok := ctx.Deadline()
		cancel()
		if !ok {
			t.Fatalf("timeout(%v) returned a context without a deadline", limit)
		}
		if d.Before(before.Add(limit)) || d.After(after.Add(limit)) {
			t.Errorf("timeout(%v) deadline = %v, want within [%v, %v]", limit, d, before.Add(limit), after.Add(limit))
		}
	}

	// Verify add and confirm pass callTimeout and confirmTimeout on tracker.ctx
	// using the real context.WithTimeout constructor.
	const a = ":1.7"
	x := mprisPrefix + "example.x"
	tr, f := scanned(t, &syncBuffer{}, nil, nil)

	type callRecord struct {
		parent        context.Context
		limit         time.Duration
		before, after time.Time
		deadline      time.Time
		hasDeadline   bool
	}
	var records []callRecord
	tr.withTimeout = func(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
		before := time.Now()
		realCtx, realCancel := context.WithTimeout(parent, limit)
		after := time.Now()
		d, ok := realCtx.Deadline()
		realCancel()
		records = append(records, callRecord{
			parent:      parent,
			limit:       limit,
			before:      before,
			after:       after,
			deadline:    d,
			hasDeadline: ok,
		})
		return noTimeout(parent, limit)
	}

	want := []mixer.Event{mixer.PlayerAdded{Player: found(x, a)}}
	if evs := live(t, tr, f, ownerSignal(x, "", a)); !slices.Equal(evs, want) {
		t.Fatalf("acquisition = %v, want %v", evs, want)
	}
	wantLimits := []time.Duration{callTimeout, confirmTimeout}
	if len(records) != len(wantLimits) {
		t.Fatalf("recorded %d timeouts, want %d (%v)", len(records), len(wantLimits), wantLimits)
	}
	for i, wantLimit := range wantLimits {
		rec := records[i]
		if rec.parent != tr.ctx {
			t.Errorf("timeout[%d] parent = %v, want tracker.ctx (independent context)", i, rec.parent)
		}
		if rec.limit != wantLimit {
			t.Errorf("timeout[%d] limit = %v, want %v", i, rec.limit, wantLimit)
		}
		if !rec.hasDeadline {
			t.Errorf("timeout[%d] has no deadline", i)
			continue
		}
		if rec.deadline.Before(rec.before.Add(wantLimit)) || rec.deadline.After(rec.after.Add(wantLimit)) {
			t.Errorf("timeout[%d] deadline = %v, want within [%v, %v]",
				i, rec.deadline, rec.before.Add(wantLimit), rec.after.Add(wantLimit))
		}
	}
}

// During the startup scan, x can be confirmed on A and then move to B (or be
// released) while the scan is still reading a later player y. That handover
// signal is already queued before the snapshot is published: pruneSnapshot
// must drop x on A from the snapshot so R can never pause A in the window
// before follow processes the queue, and follow then publishes B (or finishes
// the release) without a spurious PlayerRemoved. Pre-fence replays and forged
// signals keep A in the snapshot, and a handover queued while a later player's
// read times out (no reply sequence) is caught too (MEDIA-01, MEDIA-07,
// ADR 0018, #277, #278).
func TestMEDIA07_StartupSnapshotNeverPublishesAFormerOwnerMovedDuringTheScan(t *testing.T) {
	const a, b, c, forger = ":1.7", ":1.8", ":1.9", ":1.66"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"

	waitCall := func(t *testing.T, calls <-chan string, want string) {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case got := <-calls:
				if got == want {
					return
				}
			case <-timer.C:
				t.Fatalf("timed out waiting for bus call %q", want)
			}
		}
	}

	t.Run("handover during later player's read", func(t *testing.T) {
		log := &syncBuffer{}
		yGate := make(chan struct{})
		yGateOpen := true
		defer func() {
			if yGateOpen {
				close(yGate)
			}
		}()
		f := fakeBus(t, fakeConfig{
			owners: map[string]string{x: a, y: c},
			gate:   map[string]chan struct{}{"Get " + c: yGate},
		})
		tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
		tr.withTimeout = noTimeout

		type scanResult struct {
			players []mixer.Player
			err     error
		}
		doneScan := make(chan scanResult, 1)
		go func() {
			players, err := tr.list(f.queue)
			doneScan <- scanResult{players: players, err: err}
		}()

		// Wait until x is already confirmed on A and the scan is reading y.
		waitCall(t, f.calls, "Get "+c)
		// Hand x from A to B through the fake bus (real monotonic sequence)
		// before releasing y's read gate.
		f.emit(ownerSignal(x, a, b))
		close(yGate)
		yGateOpen = false

		var res scanResult
		select {
		case res = <-doneScan:
		case <-time.After(2 * time.Second):
			t.Fatal("startup scan did not finish")
		}
		if res.err != nil {
			t.Fatalf("startup scan failed: %v", res.err)
		}
		if want := []mixer.Player{found(y, c)}; !slices.Equal(res.players, want) {
			t.Fatalf("snapshot = %v, want %v (must never contain x on former owner %s)", res.players, want, a)
		}
		if _, listed := tr.players[x]; listed {
			t.Errorf("x is still tracked in players: %+v", tr.players[x])
		}
		if len(tr.owners[a]) != 0 {
			t.Errorf("former owner %s still tracks names: %v", a, tr.owners[a])
		}
		if tr.nameOwner[x] != a {
			t.Errorf("nameOwner[x] = %q, want %s so the queued handover applies", tr.nameOwner[x], a)
		}
		if !strings.Contains(log.String(), "media player not published; its name has another owner now") {
			t.Errorf("no debug log for dropping former owner from snapshot:\n%s", log.String())
		}

		// follow processes the queued handover and publishes B with no spurious
		// PlayerRemoved (x was never in the snapshot).
		out := make(chan mixer.Event, 4)
		ctx, cancel := context.WithCancel(t.Context())
		doneFollow := make(chan struct{})
		go func() { _ = tr.follow(ctx, nil, f.queue, out); close(doneFollow) }()
		defer func() { cancel(); <-doneFollow }()

		select {
		case ev := <-out:
			if want := (mixer.PlayerAdded{Player: found(x, b)}); ev != mixer.Event(want) {
				t.Fatalf("first event after snapshot = %v, want %v", ev, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("follow did not publish x's new owner B")
		}
	})

	t.Run("release during later player's read", func(t *testing.T) {
		yGate := make(chan struct{})
		yGateOpen := true
		defer func() {
			if yGateOpen {
				close(yGate)
			}
		}()
		f := fakeBus(t, fakeConfig{
			owners: map[string]string{x: a, y: c},
			gate:   map[string]chan struct{}{"Get " + c: yGate},
		})
		tr := newTracker(t.Context(), New(slog.New(slog.DiscardHandler), ""), f.conn)
		tr.withTimeout = noTimeout

		type scanResult struct {
			players []mixer.Player
			err     error
		}
		doneScan := make(chan scanResult, 1)
		go func() {
			players, err := tr.list(f.queue)
			doneScan <- scanResult{players: players, err: err}
		}()

		waitCall(t, f.calls, "Get "+c)
		f.emit(ownerSignal(x, a, ""))
		close(yGate)
		yGateOpen = false

		var res scanResult
		select {
		case res = <-doneScan:
		case <-time.After(2 * time.Second):
			t.Fatal("startup scan did not finish")
		}
		if res.err != nil {
			t.Fatalf("startup scan failed: %v", res.err)
		}
		if want := []mixer.Player{found(y, c)}; !slices.Equal(res.players, want) {
			t.Fatalf("snapshot = %v, want %v (must never contain released x)", res.players, want)
		}
		// Processing the queued release emits no spurious PlayerRemoved and
		// clears x's owner and fence.
		if evs := events(tr, received(t, f)); len(evs) != 0 {
			t.Errorf("queued release after pruned snapshot = %v, want no event", evs)
		}
		if _, known := tr.nameOwner[x]; known {
			t.Errorf("nameOwner still holds %s after release", x)
		}
		if _, fenced := tr.nameSeq[x]; fenced {
			t.Errorf("nameSeq still holds %s after release", x)
		}
	})

	t.Run("pre-fence replay and forged signal keep owner in snapshot", func(t *testing.T) {
		yGate := make(chan struct{})
		yGateOpen := true
		defer func() {
			if yGateOpen {
				close(yGate)
			}
		}()
		f := fakeBus(t, fakeConfig{
			owners: map[string]string{x: a, y: c},
			before: map[string][]*dbus.Signal{
				"GetNameOwner " + x: {ownerSignal(x, a, b), ownerSignal(x, b, a)},
			},
			gate: map[string]chan struct{}{"Get " + c: yGate},
		})
		tr := newTracker(t.Context(), New(slog.New(slog.DiscardHandler), ""), f.conn)
		tr.withTimeout = noTimeout

		type scanResult struct {
			players []mixer.Player
			err     error
		}
		doneScan := make(chan scanResult, 1)
		go func() {
			players, err := tr.list(f.queue)
			doneScan <- scanResult{players: players, err: err}
		}()

		waitCall(t, f.calls, "Get "+c)
		forged := ownerSignal(x, a, forger)
		forged.Sender = forger
		f.emit(forged)
		close(yGate)
		yGateOpen = false

		var res scanResult
		select {
		case res = <-doneScan:
		case <-time.After(2 * time.Second):
			t.Fatal("startup scan did not finish")
		}
		if res.err != nil {
			t.Fatalf("startup scan failed: %v", res.err)
		}
		want := []mixer.Player{found(x, a), found(y, c)}
		if !slices.Equal(res.players, want) {
			t.Errorf("snapshot = %v, want %v (pre-fence replay and forged signal must not drop x)", res.players, want)
		}
	})

	t.Run("handover during timed-out later player read", func(t *testing.T) {
		yGate := make(chan struct{})
		defer close(yGate)
		f := fakeBus(t, fakeConfig{
			owners: map[string]string{x: a, y: c},
			gate:   map[string]chan struct{}{"Get " + c: yGate},
		})
		tr := newTracker(t.Context(), New(slog.New(slog.DiscardHandler), ""), f.conn)
		clock := &fakeClock{}
		tr.withTimeout = clock.withTimeout

		type scanResult struct {
			players []mixer.Player
			err     error
		}
		doneScan := make(chan scanResult, 1)
		go func() {
			players, err := tr.list(f.queue)
			doneScan <- scanResult{players: players, err: err}
		}()

		waitCall(t, f.calls, "Get "+c)
		f.emit(ownerSignal(x, a, b))
		waitQueued(t, f, 1)
		// Expire y's read without any reply sequence from y; x's queued
		// handover must still prune x on A from the snapshot.
		if got := clock.advance(callTimeout); got != 1 {
			t.Fatalf("timers expired at callTimeout = %d, want 1", got)
		}

		var res scanResult
		select {
		case res = <-doneScan:
		case <-time.After(2 * time.Second):
			t.Fatal("startup scan did not finish after y timed out")
		}
		if res.err != nil {
			t.Fatalf("startup scan failed: %v", res.err)
		}
		if len(res.players) != 0 {
			t.Fatalf("snapshot = %v, want empty (must never contain x on former owner %s)", res.players, a)
		}

		out := make(chan mixer.Event, 4)
		ctx, cancel := context.WithCancel(t.Context())
		doneFollow := make(chan struct{})
		go func() { _ = tr.follow(ctx, nil, f.queue, out); close(doneFollow) }()
		defer func() { cancel(); <-doneFollow }()

		select {
		case ev := <-out:
			if want := (mixer.PlayerAdded{Player: found(x, b)}); ev != mixer.Event(want) {
				t.Fatalf("first event after snapshot = %v, want %v", ev, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("follow did not publish x's new owner B")
		}
	})
}

// A property read in add that fails on the connection itself (a failed write,
// neither a D-Bus error nor a timeout) ends the session instead of logging
// "media player does not answer; ignoring it" or publishing a player with
// missing properties, so Bus.Run reconnects and scans the player again
// (DESK-02, MEDIA-01, ADR 0018, #328, #344).
func TestDESK02_AFailedPropertyReadWriteEndsTheSession(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"

	for _, prop := range []string{"Identity", "DesktopEntry", "PlaybackStatus"} {
		t.Run("during follow/"+prop, func(t *testing.T) {
			log := &syncBuffer{}
			failWrite := &atomic.Pointer[string]{}
			tr, f, _ := scannedWith(t, log, fakeConfig{failWrite: failWrite})
			target := prop
			failWrite.Store(&target)

			out := make(chan mixer.Event, 8)
			ctx, cancel := context.WithCancel(t.Context())
			var followErr error
			done := make(chan struct{})
			go func() {
				followErr = tr.follow(ctx, f.conn.Context().Done(), f.queue, out)
				close(done)
			}()
			defer func() { cancel(); <-done }()
			f.emit(ownerSignal(x, "", a))

			select {
			case <-done:
				if followErr == nil || errors.Is(followErr, context.Canceled) {
					t.Errorf("follow ended with %v, want the connection's failure", followErr)
				}
			case <-time.After(500 * time.Millisecond):
				t.Fatalf("the session did not end after %s write failed; log:\n%s", prop, log.String())
			}
			select {
			case ev := <-out:
				t.Errorf("event after failed %s write = %v, want none", prop, ev)
			default:
			}
			if strings.Contains(log.String(), "media player does not answer; ignoring it") {
				t.Errorf("failed %s write logged as player not answering:\n%s", prop, log.String())
			}
			if !f.conn.Connected() {
				t.Error("the connection closed; this case needs it open, as after a failed write")
			}
		})
	}

	for _, prop := range []string{"Identity", "PlaybackStatus"} {
		t.Run("during scan/"+prop, func(t *testing.T) {
			log := &syncBuffer{}
			failWrite := &atomic.Pointer[string]{}
			target := prop
			failWrite.Store(&target)
			f := fakeBus(t, fakeConfig{
				owners:    map[string]string{x: a},
				failWrite: failWrite,
			})
			tr := newTracker(t.Context(), New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), ""), f.conn)
			tr.withTimeout = noTimeout
			players, err := tr.list(f.queue)
			if err == nil || errors.Is(err, context.Canceled) {
				t.Fatalf("list = (%v, %v), want connection failure error", players, err)
			}
			if strings.Contains(log.String(), "media player does not answer; ignoring it") {
				t.Errorf("failed %s write logged as player not answering:\n%s", prop, log.String())
			}
		})
	}
}

// A non-connection D-Bus error reading PlaybackStatus is logged at debug
// instead of being silently swallowed, while still publishing the player
// without a status until its first PropertiesChanged (MEDIA-01, ADR 0018,
// #344).
func TestMEDIA01_APlaybackStatusReadErrorIsLogged(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"
	log := &syncBuffer{}
	tr, f := scanned(t, log, nil, nil)
	f.setErr(a+" PlaybackStatus", "org.freedesktop.DBus.Error.Failed")

	want := found(x, a)
	want.Status = ""
	if evs := live(t, tr, f, ownerSignal(x, "", a)); !slices.Equal(evs, []mixer.Event{mixer.PlayerAdded{Player: want}}) {
		t.Fatalf("acquisition = %v, want %v", evs, []mixer.Event{mixer.PlayerAdded{Player: want}})
	}
	if !strings.Contains(log.String(), "media player playback status unreadable") ||
		!strings.Contains(log.String(), "media_player_unreadable") {
		t.Errorf("PlaybackStatus read error was not logged:\n%s", log.String())
	}
	if evs := events(tr, statusSignal(a, mixer.StatusPlaying)); !slices.Equal(evs, []mixer.Event{mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPlaying}}) {
		t.Errorf("subsequent status change = %v, want Playing", evs)
	}
}

// follow handles a nil signalQueue without panicking, matching pruneSnapshot's
// nil guard, and still runs due retries and exits on ctx/closed (MEDIA-01,
// #328).
func TestMEDIA01_FollowToleratesNilSignalQueue(t *testing.T) {
	const a = ":1.7"
	x := mprisPrefix + "example.x"

	t.Run("due retry then cancel", func(t *testing.T) {
		tr, f := scanned(t, &syncBuffer{}, map[string]string{x: a},
			map[string]string{a: "org.freedesktop.DBus.Error.NoSuchObject"})
		w, waits := tr.pending[x]
		if !waits {
			t.Fatal("x does not wait after the scan")
		}
		w.due = time.Now().Add(-time.Millisecond)
		tr.pending[x] = w
		f.setErr(a, "")

		out := make(chan mixer.Event, 4)
		ctx, cancel := context.WithCancel(t.Context())
		var followErr error
		done := make(chan struct{})
		go func() {
			followErr = tr.follow(ctx, nil, nil, out)
			close(done)
		}()
		defer func() { cancel(); <-done }()

		select {
		case ev := <-out:
			if want := (mixer.PlayerAdded{Player: found(x, a)}); ev != mixer.Event(want) {
				t.Fatalf("retry event = %v, want %v", ev, want)
			}
		case <-done:
			t.Fatalf("follow exited early with %v", followErr)
		case <-time.After(2 * time.Second):
			t.Fatal("follow with nil signals did not run the due retry")
		}
		cancel()
		select {
		case <-done:
			if !errors.Is(followErr, context.Canceled) {
				t.Errorf("follow exit = %v, want context.Canceled", followErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("follow with nil signals did not exit on cancel")
		}
	})

	t.Run("connection closed", func(t *testing.T) {
		tr, _ := scanned(t, &syncBuffer{}, nil, nil)
		closed := make(chan struct{})
		close(closed)
		if err := tr.follow(t.Context(), closed, nil, make(chan mixer.Event, 1)); err == nil {
			t.Error("follow on closed connection with nil signals returned nil, want error")
		}
	})
}

// reconnectClock is Bus.Run's fake clock for the reconnect subtests: it records
// every reconnect wait and advances virtual time by that wait, so the backoff is
// verified without wall-clock sleeps. A helper goroutine may advance virtual time
// while Run runs (DESK-02, #328).
type reconnectClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
}

func newReconnectClock(start time.Time) *reconnectClock {
	return &reconnectClock{now: start}
}

// install puts the clock's now and after into b.
func (c *reconnectClock) install(b *Bus) {
	b.now = func() time.Time {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.now
	}
	b.after = func(d time.Duration) <-chan time.Time {
		c.mu.Lock()
		c.now = c.now.Add(d)
		c.waits = append(c.waits, d)
		t := c.now
		c.mu.Unlock()
		ch := make(chan time.Time, 1)
		ch <- t
		return ch
	}
}

// advance moves virtual time forward, also while Run runs.
func (c *reconnectClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// recordedWaits returns every reconnect wait Run used, in order.
func (c *reconnectClock) recordedWaits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.waits)
}

// When the session bus keeps accepting connections but every session fails
// immediately, Bus.Run backs off up to retryMax and logs desktop_bus_lost at
// ERROR only once per outage, with repeated losses at DEBUG. Once a session
// stays established for stableAfter, the next disconnect resets the backoff
// and logs desktop_bus_lost at ERROR again. A session that fails before
// establishing never resets backoff even if stableAfter elapsed (DESK-02,
// #328).
func TestDESK02_ReconnectBacksOffAndLogsRepeatedLossesAtDebug(t *testing.T) {
	countLost := func(s string) (errorCount, debugCount int) {
		for line := range strings.Lines(s) {
			if !strings.Contains(line, "desktop_bus_lost") {
				continue
			}
			if strings.Contains(line, "level=ERROR") {
				errorCount++
			}
			if strings.Contains(line, "level=DEBUG") {
				debugCount++
			}
		}
		return errorCount, debugCount
	}

	t.Run("repeated immediate failures back off and log at debug after first error", func(t *testing.T) {
		log := &syncBuffer{}
		b := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "unix:path=/fake/bus")
		b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 4*time.Second, 5*time.Second

		clock := newReconnectClock(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
		clock.install(b)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var attempts atomic.Int32
		b.connect = func(context.Context, string) (*dbus.Conn, error) { return nil, nil }
		b.runSession = func(context.Context, *dbus.Conn, chan<- mixer.Event) error {
			if attempts.Add(1) >= 6 {
				cancel()
			}
			return errors.New("example write failure")
		}
		_ = b.Run(ctx, make(chan mixer.Event, 16))

		wantWaits := []time.Duration{
			500 * time.Millisecond,
			1 * time.Second,
			2 * time.Second,
			4 * time.Second,
			4 * time.Second,
		}
		if waits := clock.recordedWaits(); !slices.Equal(waits, wantWaits) {
			t.Errorf("reconnect waits = %v, want %v", waits, wantWaits)
		}
		errCount, dbgCount := countLost(log.String())
		if errCount != 1 || dbgCount != 4 {
			t.Errorf("desktop_bus_lost counts = (%d ERROR, %d DEBUG), want (1, 4):\n%s", errCount, dbgCount, log.String())
		}
		if !strings.Contains(log.String(), "apptrol.retry.delay_s=1") {
			t.Errorf("debug retry record lacks retry delay:\n%s", log.String())
		}
	})

	t.Run("stable session resets backoff and error logging", func(t *testing.T) {
		log := &syncBuffer{}
		b := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "unix:path=/fake/bus")
		b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 4*time.Second, 5*time.Second

		clock := newReconnectClock(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
		clock.install(b)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var attempts atomic.Int32
		b.connect = func(context.Context, string) (*dbus.Conn, error) { return nil, nil }
		b.runSession = func(context.Context, *dbus.Conn, chan<- mixer.Event) error {
			switch attempts.Add(1) {
			case 1, 2:
				// Immediate failures: back off 500ms, 1s.
			case 3:
				// Healthy session lasting stableAfter: resets backoff & ERROR logging.
				clock.advance(b.stableAfter)
			case 4:
				// Immediate failure right after the healthy session's disconnect:
				// backs off to 1s and logs at DEBUG.
			default:
				cancel()
			}
			return errors.New("example write failure")
		}
		_ = b.Run(ctx, make(chan mixer.Event, 16))

		wantWaits := []time.Duration{
			500 * time.Millisecond,
			1 * time.Second,
			500 * time.Millisecond,
			1 * time.Second,
		}
		if waits := clock.recordedWaits(); !slices.Equal(waits, wantWaits) {
			t.Errorf("reconnect waits = %v, want %v", waits, wantWaits)
		}
		errCount, dbgCount := countLost(log.String())
		if errCount != 2 || dbgCount != 2 {
			t.Errorf("desktop_bus_lost counts = (%d ERROR, %d DEBUG), want (2, 2):\n%s", errCount, dbgCount, log.String())
		}
	})

	t.Run("unestablished session never resets backoff", func(t *testing.T) {
		log := &syncBuffer{}
		b := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "unix:path=/fake/bus")
		b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 4*time.Second, 5*time.Second

		clock := newReconnectClock(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
		clock.install(b)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var attempts atomic.Int32
		b.connect = func(context.Context, string) (*dbus.Conn, error) {
			if attempts.Add(1) >= 4 {
				cancel()
				return nil, context.Canceled
			}
			// Real session fails immediately on AddMatchSignal (write fails
			// before establishment), even though virtual time advances past
			// stableAfter on every attempt.
			failAll := &atomic.Pointer[string]{}
			match := "AddMatch"
			failAll.Store(&match)
			f := fakeBus(t, fakeConfig{failWrite: failAll})
			clock.advance(b.stableAfter + time.Second)
			return f.conn, nil
		}
		_ = b.Run(ctx, make(chan mixer.Event, 16))

		wantWaits := []time.Duration{
			500 * time.Millisecond,
			1 * time.Second,
			2 * time.Second,
		}
		if waits := clock.recordedWaits(); !slices.Equal(waits, wantWaits) {
			t.Errorf("reconnect waits = %v, want %v", waits, wantWaits)
		}
		errCount, dbgCount := countLost(log.String())
		if errCount != 1 || dbgCount != 2 {
			t.Errorf("desktop_bus_lost counts = (%d ERROR, %d DEBUG), want (1, 2):\n%s", errCount, dbgCount, log.String())
		}
	})

	// The reset above is also verified through the real session, not the
	// runSession hook: a session whose scan completed called onReady, so its
	// loss after stableAfter counts as stable and resets the backoff (DESK-02,
	// #328).
	t.Run("a stable real session resets the backoff and error logging", func(t *testing.T) {
		log := &syncBuffer{}
		b := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "unix:path=/fake/bus")
		b.retryMin, b.retryMax, b.stableAfter = 500*time.Millisecond, 4*time.Second, 5*time.Second

		clock := newReconnectClock(time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
		clock.install(b)

		// Attempt 1 dies before its scan (the AddMatch write fails), so the
		// first loss is an ERROR and the wait backs off to 1 s. Attempt 2 is a
		// healthy fake bus: the real session scans, publishes and calls
		// onReady, and a helper goroutine below keeps it alive past
		// stableAfter of virtual time before closing the connection.
		const a = ":1.9"
		x := mprisPrefix + "example.x"
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var attempts atomic.Int32
		failMatch := "AddMatch"
		healthy := make(chan *fake, 1)
		b.connect = func(ctx context.Context, _ string) (*dbus.Conn, error) {
			switch attempts.Add(1) {
			case 1:
				fail := &atomic.Pointer[string]{}
				fail.Store(&failMatch)
				return fakeBus(t, fakeConfig{failWrite: fail}).conn, nil
			case 2:
				// x owns its name but does not answer yet, so the scan leaves
				// it pending and follow reads it again ~50 ms later.
				f := fakeBus(t, fakeConfig{
					owners: map[string]string{x: a},
					errs:   map[string]string{a: "org.freedesktop.DBus.Error.NoSuchObject"},
				})
				select {
				case healthy <- f:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
				return f.conn, nil
			default:
				cancel()
				return nil, ctx.Err()
			}
		}
		out := make(chan mixer.Event, 16)
		go func() {
			var f *fake
			select {
			case f = <-healthy:
			case <-ctx.Done():
				return
			}
			// The startup snapshot goes out just before onReady marks the
			// session established; the first event is attempt 1's
			// DesktopDisconnected, so skip to the PlayerSnapshot.
		snapshot:
			for {
				select {
				case ev := <-out:
					if _, ok := ev.(mixer.PlayerSnapshot); ok {
						break snapshot
					}
				case <-ctx.Done():
					return
				}
			}
			// follow's retry of x (a second read of its owner) only runs once
			// onReady has marked the session established, so virtual time can
			// move past stableAfter without racing Run's timestamp of the
			// establishment.
			deadline := time.After(2 * time.Second)
			for gets := 0; gets < 2; {
				select {
				case call := <-f.calls:
					if call == "Get "+a {
						gets++
					}
				case <-deadline:
					// Close without advancing time, so the assertions fail
					// instead of the test hanging.
					_ = f.conn.Close()
					return
				case <-ctx.Done():
					return
				}
			}
			clock.advance(b.stableAfter)
			_ = f.conn.Close()
		}()
		_ = b.Run(ctx, out)

		wantWaits := []time.Duration{
			500 * time.Millisecond,
			500 * time.Millisecond,
		}
		if waits := clock.recordedWaits(); !slices.Equal(waits, wantWaits) {
			t.Errorf("reconnect waits = %v, want %v", waits, wantWaits)
		}
		errCount, dbgCount := countLost(log.String())
		if errCount != 2 || dbgCount != 0 {
			t.Errorf("desktop_bus_lost counts = (%d ERROR, %d DEBUG), want (2, 0):\n%s", errCount, dbgCount, log.String())
		}
	})
}

// A name the startup scan left waiting (not ready yet) is published later by
// a retry, after the scan has ended. Unlike names published during the scan,
// it takes its program's status from the connection's already-tracked names so
// queued status changes reach every name of the program in order (MEDIA-06,
// MEDIA-07, ADR 0018, #328).
func TestMEDIA06_ARetriedScanNameTakesItsProgramsStatus(t *testing.T) {
	const a = ":1.9"
	x, y := mprisPrefix+"example.x", mprisPrefix+"example.y"
	yGate := make(chan struct{})
	yGateOpen := true
	defer func() {
		if yGateOpen {
			close(yGate)
		}
	}()
	// Both x and y belong to connection a. When the scan reads x first, a has
	// not exported its object yet (NoSuchObject), so x stays pending. Before
	// the scan reads y, a exports its object with Paused, so the snapshot
	// publishes y as Paused and leaves x waiting.
	f := fakeBus(t, fakeConfig{
		owners:   map[string]string{x: a, y: a},
		errs:     map[string]string{a: "org.freedesktop.DBus.Error.NoSuchObject"},
		playback: []string{mixer.StatusPaused}, // y reads Paused; x's later retry reads Playing
		gate:     map[string]chan struct{}{"GetNameOwner " + y: yGate},
	})
	tr := newTracker(t.Context(), New(slog.New(slog.DiscardHandler), ""), f.conn)
	tr.withTimeout = noTimeout

	type scanResult struct {
		players []mixer.Player
		err     error
	}
	doneScan := make(chan scanResult, 1)
	go func() {
		players, err := tr.list(f.queue)
		doneScan <- scanResult{players: players, err: err}
	}()

	// Wait until x's read has failed and the scan reaches y's GetNameOwner.
	seen := 0
	deadline := time.After(2 * time.Second)
	for seen < 3 { // ListNames, GetNameOwner(x), Get(a), GetNameOwner(y)
		select {
		case call := <-f.calls:
			if call == "GetNameOwner "+busName || call == "Get "+a {
				seen++
			}
		case <-deadline:
			t.Fatal("scan did not reach y's GetNameOwner")
		}
	}
	f.setErr(a, "")
	close(yGate)
	yGateOpen = false

	var res scanResult
	select {
	case res = <-doneScan:
	case <-time.After(2 * time.Second):
		t.Fatal("startup scan did not finish")
	}
	if res.err != nil {
		t.Fatalf("startup scan failed: %v", res.err)
	}
	wantY := found(y, a)
	wantY.Status = mixer.StatusPaused
	if !slices.Equal(res.players, []mixer.Player{wantY}) {
		t.Fatalf("snapshot = %v, want %v", res.players, []mixer.Player{wantY})
	}
	if tr.scanning {
		t.Fatal("tracker still marked scanning after list")
	}
	if _, waits := tr.pending[x]; !waits {
		t.Fatal("x does not wait after the scan")
	}

	// After the scan, x's retry reads Playing (as after a queued start), yet
	// publishes x with y's Paused status so the queued Playing reaches both.
	wantX := found(x, a)
	wantX.Status = mixer.StatusPaused
	if evs := tr.retry(x); !slices.Equal(evs, []mixer.Event{mixer.PlayerAdded{Player: wantX}}) {
		t.Errorf("retried scan name = %v, want %v", evs, []mixer.Event{mixer.PlayerAdded{Player: wantX}})
	}
	wantChanges := []mixer.Event{
		mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPlaying},
		mixer.PlayerStatusChanged{BusName: y, Status: mixer.StatusPlaying},
	}
	if evs := events(tr, statusSignal(a, mixer.StatusPlaying)); !slices.Equal(evs, wantChanges) {
		t.Errorf("queued start = %v, want %v", evs, wantChanges)
	}
}

// Local godbus Call.Store decode errors (Call.Err == nil, malformed reply Body)
// are per-player unreadable-property failures and must never be classified as
// broken-bus transport errors or end the session, whereas call-stage transport
// errors (Call.Err != nil, neither D-Bus error nor ctx error) still end the
// session (DESK-02, MEDIA-01, ADR 0018, #328, #344).
func TestDESK02_PropertyDecodeErrorsDoNotEndTheSession(t *testing.T) {
	const badConn, healthyConn = ":1.7", ":1.8"
	badName, healthyName := mprisPrefix+"example.bad", mprisPrefix+"example.healthy"

	okReply := func(s string) *dbus.Call {
		return &dbus.Call{Body: []any{dbus.MakeVariant(s)}}
	}
	// Synthetic *dbus.Call values with Err == nil whose Body fails godbus's
	// real Call.Store(&v) locally (length mismatch / unrepresentable value)
	// without crafting malformed wire frames.
	extraValueReply := func() *dbus.Call {
		return &dbus.Call{Body: []any{dbus.MakeVariant("a"), dbus.MakeVariant("b")}}
	}
	emptyBodyReply := func() *dbus.Call {
		return &dbus.Call{Body: nil}
	}

	t.Run("decode error on Identity ignores only that player and keeps session alive", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			reply func() *dbus.Call
		}{
			{"extra body value", extraValueReply},
			{"empty body", emptyBodyReply},
		} {
			t.Run(tc.name, func(t *testing.T) {
				log := &syncBuffer{}
				tr, f := scanned(t, log, nil, nil)
				tr.callProperty = func(_ context.Context, dest, _, prop string) *dbus.Call {
					if dest == badConn && prop == "Identity" {
						return tc.reply()
					}
					return okReply(map[string]string{
						"Identity": "Healthy", "DesktopEntry": "healthy", "PlaybackStatus": mixer.StatusPlaying,
					}[prop])
				}

				if evs := live(t, tr, f, ownerSignal(badName, "", badConn)); len(evs) != 0 {
					t.Errorf("bad player acquisition = %v, want no event", evs)
				}
				if tr.broken != nil || tr.ending() != nil {
					t.Fatalf("session ended on Identity decode error: broken=%v ending=%v", tr.broken, tr.ending())
				}
				if !strings.Contains(log.String(), "media player does not answer; ignoring it") {
					t.Errorf("Identity decode error not logged as player not answering:\n%s", log.String())
				}
				if strings.Contains(log.String(), "media player read failed on the session bus connection") {
					t.Errorf("Identity decode error misclassified as connection failure:\n%s", log.String())
				}

				// A healthy player appearing next on the same session is still found.
				wantHealthy := mixer.Player{
					BusName: healthyName, Connection: healthyConn,
					Identity: "Healthy", DesktopEntry: "healthy", Status: mixer.StatusPlaying,
				}
				if evs := live(t, tr, f, ownerSignal(healthyName, "", healthyConn)); !slices.Equal(evs, []mixer.Event{mixer.PlayerAdded{Player: wantHealthy}}) {
					t.Errorf("healthy player after decode error = %v, want %v", evs, []mixer.Event{mixer.PlayerAdded{Player: wantHealthy}})
				}
			})
		}
	})

	t.Run("decode error on DesktopEntry leaves DesktopEntry empty and publishes player", func(t *testing.T) {
		log := &syncBuffer{}
		tr, f := scanned(t, log, nil, nil)
		tr.callProperty = func(_ context.Context, _, _, prop string) *dbus.Call {
			switch prop {
			case "Identity":
				return okReply("Example")
			case "DesktopEntry":
				return emptyBodyReply()
			case "PlaybackStatus":
				return okReply(mixer.StatusPlaying)
			default:
				return &dbus.Call{}
			}
		}

		want := found(badName, badConn)
		want.DesktopEntry = ""
		if evs := live(t, tr, f, ownerSignal(badName, "", badConn)); !slices.Equal(evs, []mixer.Event{mixer.PlayerAdded{Player: want}}) {
			t.Fatalf("acquisition = %v, want %v", evs, []mixer.Event{mixer.PlayerAdded{Player: want}})
		}
		if tr.broken != nil || tr.ending() != nil {
			t.Fatalf("session ended on DesktopEntry decode error: broken=%v ending=%v", tr.broken, tr.ending())
		}
		if strings.Contains(log.String(), "media player read failed on the session bus connection") {
			t.Errorf("DesktopEntry decode error misclassified as connection failure:\n%s", log.String())
		}
	})

	t.Run("decode error on PlaybackStatus logs at debug and publishes player without status", func(t *testing.T) {
		log := &syncBuffer{}
		tr, f := scanned(t, log, nil, nil)
		tr.callProperty = func(_ context.Context, _, _, prop string) *dbus.Call {
			switch prop {
			case "Identity":
				return okReply("Example")
			case "DesktopEntry":
				return okReply("example")
			case "PlaybackStatus":
				return extraValueReply()
			default:
				return &dbus.Call{}
			}
		}

		want := found(badName, badConn)
		want.Status = ""
		if evs := live(t, tr, f, ownerSignal(badName, "", badConn)); !slices.Equal(evs, []mixer.Event{mixer.PlayerAdded{Player: want}}) {
			t.Fatalf("acquisition = %v, want %v", evs, []mixer.Event{mixer.PlayerAdded{Player: want}})
		}
		if tr.broken != nil || tr.ending() != nil {
			t.Fatalf("session ended on PlaybackStatus decode error: broken=%v ending=%v", tr.broken, tr.ending())
		}
		if !strings.Contains(log.String(), "media player playback status unreadable") ||
			!strings.Contains(log.String(), "media_player_unreadable") {
			t.Errorf("PlaybackStatus decode error was not logged:\n%s", log.String())
		}
		if strings.Contains(log.String(), "media player read failed on the session bus connection") {
			t.Errorf("PlaybackStatus decode error misclassified as connection failure:\n%s", log.String())
		}
		if evs := events(tr, statusSignal(badConn, mixer.StatusPlaying)); !slices.Equal(evs, []mixer.Event{mixer.PlayerStatusChanged{BusName: badName, Status: mixer.StatusPlaying}}) {
			t.Errorf("subsequent status change = %v, want Playing", evs)
		}
	})

	t.Run("transport Call.Err still ends session for every property", func(t *testing.T) {
		for _, failProp := range []string{"Identity", "DesktopEntry", "PlaybackStatus"} {
			t.Run(failProp, func(t *testing.T) {
				log := &syncBuffer{}
				tr, f := scanned(t, log, nil, nil)
				tr.callProperty = func(_ context.Context, _, _, prop string) *dbus.Call {
					if prop == failProp {
						return &dbus.Call{Err: errors.New("example transport failure")}
					}
					return okReply(map[string]string{
						"Identity": "Example", "DesktopEntry": "example", "PlaybackStatus": mixer.StatusPlaying,
					}[prop])
				}

				if evs := live(t, tr, f, ownerSignal(badName, "", badConn)); len(evs) != 0 {
					t.Errorf("transport error on %s emitted %v, want none", failProp, evs)
				}
				if tr.broken == nil || tr.ending() == nil {
					t.Fatalf("transport Call.Err on %s did not end session: broken=%v ending=%v", failProp, tr.broken, tr.ending())
				}
				if !strings.Contains(log.String(), "media player read failed on the session bus connection") {
					t.Errorf("transport Call.Err on %s missing connection-failure debug log:\n%s", failProp, log.String())
				}
				if strings.Contains(log.String(), "media player does not answer; ignoring it") {
					t.Errorf("transport Call.Err on %s logged as player not answering:\n%s", failProp, log.String())
				}
			})
		}
	})
}

// A player can refuse a command before Apply looks for a failed send. That command was
// sent, so Apply must not report it as unsent: the screen would lose "Spotify: next",
// and the refusal would be missing from the log (OSD-12, MEDIA-04, ADR 0052).
func TestOSD12_AFastAnswerIsNotAFailedSend(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		unsent bool
		logged bool
	}{
		{"accepted", nil, false, false},
		{"refused", dbus.Error{Name: "org.freedesktop.DBus.Error.NameHasNoOwner"}, false, true},
		{"refused, as a pointer", &dbus.Error{Name: "org.freedesktop.DBus.Error.Failed"}, false, true},
		{"not sent", dbus.ErrClosed, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var log bytes.Buffer
			b := New(slog.New(slog.NewTextHandler(&log, nil)), "")
			done := make(chan *dbus.Call, 1)
			done <- &dbus.Call{Err: tc.err}
			canceled := false
			err := b.followCommand(mixer.PlayerCommand{BusName: "org.mpris.MediaPlayer2.example", Command: mixer.CommandNext},
				done, func() { canceled = true })
			if (err != nil) != tc.unsent || (tc.unsent && !errors.Is(err, tc.err)) {
				t.Errorf("followCommand = %v, want an error only for a command that was not sent (%v)", err, tc.unsent)
			}
			if got := strings.Contains(log.String(), "media_command_failed"); got != tc.logged {
				t.Errorf("refusal logged = %v, want %v; log:\n%s", got, tc.logged, log.String())
			}
			if !canceled {
				t.Error("the call's context was not released")
			}
		})
	}
}

// A PropertiesChanged signal records a timestamp (carrying Go's monotonic
// clock reading) on wire arrival in DeliverSignal and carries that original
// ReceivedAt unchanged through delivery — including across a blocked emit and
// shared bus names — so a later Play or Pause cannot be answered by an earlier
// signal (OSD-12, #396).
func TestOSD12_SignalCarriesOriginalReceivedAtThroughDelivery(t *testing.T) {
	b := New(slog.New(slog.DiscardHandler), "")
	const conn = ":1.7"
	const x, y = mprisPrefix + "alpha", mprisPrefix + "beta"
	tr := newTracker(context.Background(), b, nil)
	tr.track(mixer.Player{BusName: x, Connection: conn, Status: mixer.StatusPlaying})
	tr.track(mixer.Player{BusName: y, Connection: conn, Status: mixer.StatusPlaying})

	base := time.Now()
	now := base
	q := newSignalQueue()
	q.now = func() time.Time { return now }

	// Signal delivered at t0 keeps ReceivedAt == t0 even after clock advances.
	q.DeliverSignal("", "", statusSignal(conn, mixer.StatusPlaying))
	t1 := base.Add(10 * time.Millisecond)
	now = t1

	sig, receivedAt, ok := q.popWithTime()
	if !ok {
		t.Fatal("missing queued signal")
	}
	var got []mixer.Event
	tr.signalAt(sig, receivedAt, func(evs ...mixer.Event) bool { got = append(got, evs...); return true })
	wantPre := []mixer.Event{mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPlaying, ReceivedAt: base}}
	if !slices.Equal(got, wantPre) {
		t.Fatalf("pre-dispatch repeated signal = %+v, want %+v", got, wantPre)
	}

	// Signal arriving at t1 carries ReceivedAt == t1 for all shared names.
	q.DeliverSignal("", "", statusSignal(conn, mixer.StatusPaused))
	sig, receivedAt, ok = q.popWithTime()
	if !ok {
		t.Fatal("missing post-dispatch signal")
	}
	got = nil
	tr.signalAt(sig, receivedAt, func(evs ...mixer.Event) bool { got = append(got, evs...); return true })
	wantPost := []mixer.Event{
		mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPaused, ReceivedAt: t1},
		mixer.PlayerStatusChanged{BusName: y, Status: mixer.StatusPaused, ReceivedAt: t1},
	}
	if !slices.Equal(got, wantPost) {
		t.Fatalf("post-dispatch signal = %+v, want %+v", got, wantPost)
	}

	// Shared-name signal whose delivery blocks while time advances to t2 still
	// carries its original arrival timestamp (t1) for every bus name.
	q.DeliverSignal("", "", statusSignal(conn, mixer.StatusPlaying))
	sig, receivedAt, ok = q.popWithTime()
	if !ok {
		t.Fatal("missing shared-name signal")
	}
	got = nil
	tr.signalAt(sig, receivedAt, func(evs ...mixer.Event) bool {
		now = base.Add(time.Second) // send/delivery delay while emit was blocked
		got = append(got, evs...)
		return true
	})
	wantShared := []mixer.Event{
		mixer.PlayerStatusChanged{BusName: x, Status: mixer.StatusPlaying, ReceivedAt: t1},
		mixer.PlayerStatusChanged{BusName: y, Status: mixer.StatusPlaying, ReceivedAt: t1},
	}
	if !slices.Equal(got, wantShared) {
		t.Fatalf("shared-name signal blocked across delay = %+v, want %+v", got, wantShared)
	}
}

// ApplyWithSendTime records the timestamp (carrying Go's monotonic clock
// reading) right after GoWithContext returns, so a signal arriving while
// ApplyWithSendTime waits on the connection mutex before submission retains
// an earlier ReceivedAt than sentAt (OSD-12, #396).
func TestOSD12_ApplyWithSendTimeOrdersTimestampAtSubmission(t *testing.T) {
	const conn = ":1.7"
	const x = mprisPrefix + "spotify"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: conn}, nil)
	tr.b.startSession(f.conn)
	_, session := tr.b.current()

	// Hold b.mu to delay ApplyWithSendTime before it can acquire the connection
	// mutex, validate the session, and submit the D-Bus call.
	tr.b.mu.Lock()
	type res struct {
		sentAt time.Time
		err    error
	}
	done := make(chan res, 1)
	go func() {
		sentAt, err := tr.b.ApplyWithSendTime(mixer.PlayerCommand{
			BusName: x, Connection: conn, BusSession: session, Command: mixer.CommandPause,
		})
		done <- res{sentAt, err}
	}()

	// A repeated Playing signal arriving while ApplyWithSendTime waits before
	// submission must have ReceivedAt before sentAt.
	f.emit(statusSignal(conn, mixer.StatusPlaying))
	select {
	case <-f.queue.ready:
	case <-time.After(5 * time.Second):
		tr.b.mu.Unlock()
		t.Fatal("timed out waiting for pre-submission signal")
	}
	sig, preReceivedAt, ok := f.queue.popWithTime()
	if !ok || sig == nil || preReceivedAt.IsZero() {
		tr.b.mu.Unlock()
		t.Fatalf("pre-submission signal receivedAt = %v (ok=%v), want non-zero", preReceivedAt, ok)
	}

	// Release b.mu so ApplyWithSendTime submits the D-Bus call and captures sentAt.
	tr.b.mu.Unlock()
	var r res
	select {
	case r = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("ApplyWithSendTime did not complete")
	}
	if r.err != nil || r.sentAt.IsZero() {
		t.Fatalf("ApplyWithSendTime = (%v, %v), want non-zero time and nil err", r.sentAt, r.err)
	}
	if !preReceivedAt.Before(r.sentAt) {
		t.Fatalf("pre-submission receivedAt %v is not before sentAt %v", preReceivedAt, r.sentAt)
	}
	expectCall(t, f, "Pause "+conn)

	// A signal arriving after submission receives ReceivedAt >= sentAt.
	f.emit(statusSignal(conn, mixer.StatusPaused))
	select {
	case <-f.queue.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for post-submission signal")
	}
	_, postReceivedAt, ok := f.queue.popWithTime()
	if !ok || postReceivedAt.Before(r.sentAt) {
		t.Fatalf("post-submission receivedAt = %v (ok=%v), want >= sentAt %v", postReceivedAt, ok, r.sentAt)
	}
}

// A timely Paused signal arriving while the tracker is blocked discovering an
// unrelated slow player keeps the arrival timestamp recorded in DeliverSignal
// before the answer deadline, even when delivered after the deadline (OSD-12,
// ADR 0052, #396).
func TestOSD12_TimelySignalDuringSlowDiscoveryKeepsPreDeadlineTimestamp(t *testing.T) {
	const spConn, slowConn = ":1.7", ":1.8"
	const spName, slowName = mprisPrefix + "spotify", mprisPrefix + "slow"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{spName: spConn}, nil)

	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	tr.callProperty = func(_ context.Context, dest, _, prop string) *dbus.Call {
		if dest == slowConn && prop == "Identity" {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-gate
		}
		return &dbus.Call{Body: []any{dbus.MakeVariant(map[string]string{
			"Identity": "Slow", "DesktopEntry": "slow", "PlaybackStatus": mixer.StatusPaused,
		}[prop])}}
	}

	ctx, cancel := context.WithCancel(t.Context())
	out := make(chan mixer.Event, 8)
	followDone := make(chan struct{})
	go func() {
		defer close(followDone)
		_ = tr.follow(ctx, make(chan struct{}), f.queue, out)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-followDone:
		case <-time.After(5 * time.Second):
		}
	})

	// Trigger unrelated slow player discovery and wait until t.add blocks.
	f.emit(ownerSignal(slowName, "", slowConn))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(gate)
		t.Fatal("slow discovery did not enter property read")
	}

	sentAt := time.Now()
	// Spotify replies Paused while slow discovery is blocked.
	f.emit(statusSignal(spConn, mixer.StatusPaused))
	deadline := time.Now().Add(5 * time.Second)
	for len(f.queue.snapshot()) == 0 {
		if time.Now().After(deadline) {
			close(gate)
			t.Fatal("Paused signal was not queued during slow discovery")
		}
		time.Sleep(time.Millisecond)
	}
	cutoff := time.Now() // stands in for the deadline firing before discovery ends
	time.Sleep(5 * time.Millisecond)
	close(gate)

	// Wait for Spotify's Paused event and verify ReceivedAt stayed in [sentAt, cutoff).
	timeout := time.After(5 * time.Second)
	for {
		select {
		case ev := <-out:
			if p, ok := ev.(mixer.PlayerStatusChanged); ok && p.BusName == spName {
				if p.Status != mixer.StatusPaused || p.ReceivedAt.IsZero() || p.ReceivedAt.Before(sentAt) || !p.ReceivedAt.Before(cutoff) {
					t.Fatalf("delayed timely report = %+v, want Paused with ReceivedAt in [%v, %v)", p, sentAt, cutoff)
				}
				return
			}
		case <-timeout:
			t.Fatal("did not receive Spotify Paused event after slow discovery completed")
		}
	}
}

// ApplyWithSendTime returns the timestamp (carrying Go's monotonic clock
// reading) recorded directly after GoWithContext returns, and Apply shares the
// same path (OSD-12, #396).
func TestOSD12_ApplyWithSendTimeRecordsSubmitTime(t *testing.T) {
	const conn = ":1.7"
	const x = mprisPrefix + "spotify"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: conn}, nil)
	tr.b.startSession(f.conn)
	_, session := tr.b.current()

	before := time.Now()
	sentAt, err := tr.b.ApplyWithSendTime(mixer.PlayerCommand{
		BusName: x, Connection: conn, BusSession: session, Command: mixer.CommandPause,
	})
	after := time.Now()
	if err != nil {
		t.Fatalf("ApplyWithSendTime = %v, want nil", err)
	}
	if sentAt.IsZero() || sentAt.Before(before) || sentAt.After(after) {
		t.Fatalf("send time %v not within [%v, %v]", sentAt, before, after)
	}
	expectCall(t, f, "Pause "+conn)

	if err := tr.b.Apply(mixer.PlayerCommand{
		BusName: x, Connection: conn, BusSession: session, Command: mixer.CommandPlay,
	}); err != nil {
		t.Fatalf("Apply = %v, want nil", err)
	}
	expectCall(t, f, "Play "+conn)
}

// ApplyWithSendTime returns a zero time for every command that was not sent:
// no connection, an unsupported action, a stale session, or a closed
// connection (OSD-12, #396).
func TestOSD12_ApplyWithSendTimeReturnsZeroOnError(t *testing.T) {
	b := New(slog.New(slog.DiscardHandler), "")

	sentAt, err := b.ApplyWithSendTime(mixer.PlayerCommand{BusName: mprisPrefix + "x", Command: mixer.CommandPlay})
	if !errors.Is(err, ErrNotConnected) || !sentAt.IsZero() {
		t.Errorf("not connected: (%v, %v), want (zero, ErrNotConnected)", sentAt, err)
	}

	sentAt, err = b.ApplyWithSendTime(mixer.SetStreamVolume{StreamID: 1, Volume: 0.5})
	if err == nil || !sentAt.IsZero() {
		t.Errorf("unsupported action: (%v, %v), want (zero, error)", sentAt, err)
	}

	const conn = ":1.7"
	const x = mprisPrefix + "spotify"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: conn}, nil)
	tr.b.startSession(f.conn)
	_, session := tr.b.current()
	sentAt, err = tr.b.ApplyWithSendTime(mixer.PlayerCommand{
		BusName: x, Connection: conn, BusSession: session + 1, Command: mixer.CommandPlay,
	})
	if !errors.Is(err, ErrCommandDropped) || !sentAt.IsZero() {
		t.Errorf("stale session: (%v, %v), want (zero, ErrCommandDropped)", sentAt, err)
	}

	// Closed connection: GoWithContext fails synchronously with a transport error.
	_ = f.conn.Close()
	sentAt, err = tr.b.ApplyWithSendTime(mixer.PlayerCommand{
		BusName: x, Connection: conn, BusSession: session, Command: mixer.CommandPause,
	})
	if err == nil || !sentAt.IsZero() {
		t.Errorf("closed connection: (%v, %v), want (zero, transport error)", sentAt, err)
	}
}

// slowLogHandler delays every logged record to prove ApplyWithSendTime records
// sentAt immediately after GoWithContext returns, before inspecting or logging
// a synchronous completed named refusal (OSD-12, #396).
type slowLogHandler struct {
	slog.Handler
	delay time.Duration
	hit   *atomic.Bool
}

func (h *slowLogHandler) Handle(ctx context.Context, r slog.Record) error {
	h.hit.Store(true)
	time.Sleep(h.delay)
	return h.Handler.Handle(ctx, r)
}

func (h *slowLogHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &slowLogHandler{Handler: h.Handler.WithAttrs(as), delay: h.delay, hit: h.hit}
}

func (h *slowLogHandler) WithGroup(name string) slog.Handler {
	return &slowLogHandler{Handler: h.Handler.WithGroup(name), delay: h.delay, hit: h.hit}
}

func TestOSD12_ApplyWithSendTimePreDatesCompletedRefusal(t *testing.T) {
	const conn = ":1.7"
	const x = mprisPrefix + "spotify"
	tr, f := scanned(t, &syncBuffer{}, map[string]string{x: conn}, nil)
	f.setErr("Pause "+conn, "org.freedesktop.DBus.Error.Failed")
	slow := &slowLogHandler{
		Handler: slog.NewTextHandler(&syncBuffer{}, nil),
		delay:   50 * time.Millisecond,
		hit:     &atomic.Bool{},
	}
	tr.b.log = slog.New(slow)
	tr.b.startSession(f.conn)
	_, session := tr.b.current()

	// Synchronize in b.now (right after GoWithContext, before followCommand):
	// a ListNames round-trip on the same FIFO D-Bus connection finishes only
	// after fakeBus has answered Pause with the named refusal and godbus has
	// delivered it into done, deterministically exercising followCommand's
	// synchronous refusal branch.
	var recorded time.Time
	var loggedBeforeNow bool
	tr.b.now = func() time.Time {
		loggedBeforeNow = slow.hit.Load()
		var names []string
		if err := f.conn.BusObject().Call(busName+".ListNames", 0).Store(&names); err != nil {
			t.Errorf("ListNames fence failed: %v", err)
		}
		recorded = time.Now()
		return recorded
	}

	sentAt, err := tr.b.ApplyWithSendTime(mixer.PlayerCommand{
		BusName: x, Connection: conn, BusSession: session, Command: mixer.CommandPause,
	})
	after := time.Now()
	if err != nil {
		t.Fatalf("ApplyWithSendTime = %v, want nil (a named refusal is an answer, not an unsent command)", err)
	}
	if loggedBeforeNow {
		t.Fatal("refusal was logged before ApplyWithSendTime captured sentAt")
	}
	if !slow.hit.Load() {
		t.Fatal("synchronous refusal did not trigger followCommand's error log")
	}
	if sentAt.IsZero() || !sentAt.Equal(recorded) {
		t.Fatalf("send time = %v, want %v", sentAt, recorded)
	}
	if elapsed := after.Sub(sentAt); elapsed < 40*time.Millisecond {
		t.Errorf("after.Sub(sentAt) = %v, want >= 40ms (sentAt must pre-date delayed refusal logging)", elapsed)
	}
	expectCall(t, f, "Pause "+conn)
	expectCall(t, f, "ListNames "+busName)
}

// DeliverSignal records the arrival timestamp (carrying Go's monotonic clock
// reading) of each queued signal before it can queue behind a discovery, and
// popWithTime returns it in arrival order (OSD-12, #396).
func TestOSD12_SignalQueueRecordsReceivedAtAtArrival(t *testing.T) {
	q := newSignalQueue()

	before := time.Now()
	q.DeliverSignal("", "", statusSignal(":1.7", mixer.StatusPlaying))
	after := time.Now()

	sig, receivedAt, ok := q.popWithTime()
	if !ok || sig == nil {
		t.Fatal("popWithTime returned no signal")
	}
	if receivedAt.IsZero() || receivedAt.Before(before) || receivedAt.After(after) {
		t.Fatalf("receive time %v not within [%v, %v]", receivedAt, before, after)
	}
	if _, _, ok := q.popWithTime(); ok {
		t.Fatal("popWithTime returned a signal from an empty queue")
	}
}
