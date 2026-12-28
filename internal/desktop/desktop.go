// Package desktop is the adapter for the D-Bus session bus (ADR 0017): it
// finds the media players (MPRIS, ADR 0018) and follows them, as events for
// the mixer. Which player belongs to which control is the mixer's decision.
// It also exports the status tray icon (ADR 0053); what the icon shows is the
// service's decision.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// MPRIS names (https://specifications.freedesktop.org/mpris-spec/latest/).
const (
	mprisPrefix = "org.mpris.MediaPlayer2."
	mprisPath   = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	ifaceRoot   = "org.mpris.MediaPlayer2"
	ifacePlayer = "org.mpris.MediaPlayer2.Player"
	ifaceProps  = "org.freedesktop.DBus.Properties"
	busName     = "org.freedesktop.DBus"
)

// callTimeout bounds the wait for replies to a player's property-read batch or
// a bus call, so a hanging player cannot stop Apptrol from following the
// others. A socket write blocked because the bus daemon stops reading is not
// bounded by godbus's context (in that case the whole session bus is stalled
// and every D-Bus client is affected).
const callTimeout = 2 * time.Second

// confirmTimeout bounds add's post-read GetNameOwner confirmation on its own
// fresh context created right before the call is sent. On a healthy session
// bus the bus daemon itself answers GetNameOwner in well under a millisecond,
// so 250 ms leaves wide headroom against scheduling jitter while keeping the
// combined reply-wait budget of one publish (property reads plus confirm) to
// callTimeout + confirmTimeout (2.25 s) instead of ~4 s (two full
// callTimeouts). Because property reads keep their full callTimeout and
// confirm starts fresh right before sending, neither a slow player nor
// descheduling during the read can starve or skip confirmation; shutdown
// (t.ctx canceled) skips publishing rather than failing open, so fail-open
// remains only when the session is alive and the bus daemon itself fails or
// does not answer GetNameOwner within confirmTimeout (MEDIA-01, MEDIA-07,
// ADR 0018, #277, #278).
const confirmTimeout = 250 * time.Millisecond

// notReadyRetry is how long Apptrol waits before each new read of a player
// that owns its name but has not exported its object yet: about a second in
// all (MEDIA-01, ADR 0018, #254).
var notReadyRetry = []time.Duration{50 * time.Millisecond, 100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond}

// notReadyErrors are the answers of a player whose object, interface or
// property is not exported yet: godbus answers NoSuchObject, GDBus and Qt
// UnknownObject or UnknownMethod, godbus's prop package InterfaceNotFound or
// PropertyNotFound, GDBus InvalidArgs, and others the standard UnknownProperty.
// Only these are read again; a timeout or any other error is not, so a hanging
// player still costs one callTimeout (MEDIA-01, ADR 0018, #119, #254).
var notReadyErrors = map[string]bool{
	"org.freedesktop.DBus.Error.NoSuchObject":                 true,
	"org.freedesktop.DBus.Error.UnknownObject":                true,
	"org.freedesktop.DBus.Error.UnknownInterface":             true,
	"org.freedesktop.DBus.Error.UnknownMethod":                true,
	"org.freedesktop.DBus.Error.InvalidArgs":                  true,
	"org.freedesktop.DBus.Error.UnknownProperty":              true,
	"org.freedesktop.DBus.Properties.Error.InterfaceNotFound": true,
	"org.freedesktop.DBus.Properties.Error.PropertyNotFound":  true,
}

// goneErrors are the bus's answers for a name that nobody owns any more: the
// player went between two reads, and its NameOwnerChanged is still queued
// (MEDIA-01, ADR 0018, #254).
var goneErrors = map[string]bool{
	"org.freedesktop.DBus.Error.NameHasNoOwner": true,
	"org.freedesktop.DBus.Error.ServiceUnknown": true,
}

// errorName returns the D-Bus error name in err, or "" for any other error;
// godbus returns its error as a value or a pointer (MEDIA-01, ADR 0018, #254).
func errorName(err error) string {
	var v dbus.Error
	if errors.As(err, &v) {
		return v.Name
	}
	var p *dbus.Error
	if errors.As(err, &p) {
		return p.Name
	}
	return ""
}

// notReady reports whether err means the player's object is not there yet
// (MEDIA-01, ADR 0018, #254).
func notReady(err error) bool { return notReadyErrors[errorName(err)] }

// Bus keeps a connection to the session bus and reports media players.
type Bus struct {
	log     *slog.Logger
	address string // "" = from the environment (busAddress)
	// Wait before reconnecting: starts at retryMin, doubles up to retryMax.
	// A session must stay established for stableAfter before a disconnect
	// resets the wait and re-enables error-level desktop_bus_lost logging
	// (DESK-02, #328).
	retryMin, retryMax, stableAfter time.Duration

	// Overridable in unit tests so Bus.Run's reconnect/disconnect lifecycle
	// can be exercised without a D-Bus daemon or wall-clock sleeps (DESK-02).
	connect    func(ctx context.Context, addr string) (*dbus.Conn, error)
	runSession func(ctx context.Context, conn *dbus.Conn, out chan<- mixer.Event) error
	now        func() time.Time
	after      func(time.Duration) <-chan time.Time

	// tray is what the tray icon shows, nil until the first SetTray, and
	// trayWake the one-slot channel that tells the tray goroutine about a new
	// value (TRAY-06, ADR 0053).
	tray     atomic.Pointer[TrayStatus]
	trayWake chan struct{}

	mu   sync.Mutex
	conn *dbus.Conn // the current connection, nil while there is none
	// sessionNum numbers the connections, from 1: Run starts the next number
	// with each new connection, and players found on it carry it (DESK-02,
	// MEDIA-04, ADR 0018, #278).
	sessionNum uint64
	osd        *OSD // nil until OSD is called
}

// ErrNotConnected is returned by Apply while there is no session bus.
var ErrNotConnected = errors.New("not connected to the session bus")

// ErrCommandDropped is returned by Apply for a command that it did not send, because
// its player was found on an earlier connection. Apply has logged it: the caller only
// must not call it sent (OSD-12).
var ErrCommandDropped = errors.New("the player was found before the session bus reconnected")

// startSession makes c the current connection, with the next session number.
func (b *Bus) startSession(c *dbus.Conn) {
	b.mu.Lock()
	b.conn = c
	b.sessionNum++
	b.mu.Unlock()
}

// endSession forgets the current connection; Apply refuses every command
// until the next one.
func (b *Bus) endSession() {
	b.mu.Lock()
	b.conn = nil
	b.mu.Unlock()
}

// current returns the current connection, nil while there is none, and its
// session number.
func (b *Bus) current() (*dbus.Conn, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.conn, b.sessionNum
}

// commandDest is where a command goes: the unique name of the connection the
// mixer chose it for, else the well-known bus name. A well-known name can move
// to another program before the mixer handles the handover, and a command
// sent through the name would then reach the wrong program, while the chosen
// one keeps playing (MEDIA-04, MEDIA-07, ADR 0018, #278).
func commandDest(cmd mixer.PlayerCommand) string {
	if cmd.Connection != "" {
		return cmd.Connection
	}
	return cmd.BusName
}

// Apply carries out a mixer action: a PlayerCommand is sent to its player
// without waiting for the answer, so a slow or hanging player cannot hold up
// the controller. A player that refuses is logged when its answer arrives. A command
// that could not be sent returns its error instead (OSD-12).
//
// A command for a player found on an earlier connection is dropped, with a
// debug log and ErrCommandDropped. After a bus restart, Run installs the new
// connection while the service may still handle a button press from before its
// DesktopDisconnected, and the new bus can have given the command's unique name to
// another program
// (DESK-02, MEDIA-04, MEDIA-07, ADR 0018, #278).
//
//	bus 1: player P is :1.5  ── restart ──  bus 2: another program is :1.5
//	R pressed, chosen for P on bus 1 → dropped, not sent to bus 2's :1.5
func (b *Bus) Apply(a mixer.Action) error {
	_, err := b.ApplyWithSendTime(a)
	return err
}

// ApplyWithSendTime carries out a mixer action like Apply and returns the
// timestamp (carrying Go's monotonic clock reading) recorded immediately after
// GoWithContext returns, before inspecting or logging any synchronous named
// refusal (OSD-12, #396). A genuinely fast player report received while
// GoWithContext is still executing can therefore be ignored for on-screen
// feedback; a delayed synchronous refusal log does not shift the returned send
// timestamp. Unsent, dropped, and closed-connection errors return a zero time.
func (b *Bus) ApplyWithSendTime(a mixer.Action) (time.Time, error) {
	cmd, ok := a.(mixer.PlayerCommand)
	if !ok {
		return time.Time{}, fmt.Errorf("desktop: unsupported action %T", a)
	}
	conn, session := b.current()
	if conn == nil {
		return time.Time{}, ErrNotConnected
	}
	if cmd.BusSession != session {
		b.log.Debug("media player command dropped; the player was found before the session bus reconnected",
			logattr.KeyPlayerBusName, cmd.BusName, logattr.KeyPlayerCommand, cmd.Command)
		return time.Time{}, ErrCommandDropped
	}
	ctx, cancel := context.WithTimeout(conn.Context(), callTimeout)
	done := make(chan *dbus.Call, 1)
	obj := conn.Object(commandDest(cmd), mprisPath)
	method := ifacePlayer + "." + cmd.Command
	// FlagNoAutoStart: a player that has just gone is not started (DESK-03).
	obj.GoWithContext(ctx, method, dbus.FlagNoAutoStart, done)
	var sentAt time.Time
	if b.now != nil {
		sentAt = b.now()
	} else {
		sentAt = time.Now()
	}
	if err := b.followCommand(cmd, done, cancel); err != nil {
		return time.Time{}, err
	}
	return sentAt, nil
}

// followCommand returns the error of a command that could not be sent, which is
// known by now, and nil for one that was sent. The player's answer is only logged,
// also when it is so fast that it is here already: a refusal is an answer, so that
// command was sent (OSD-12, MEDIA-04, ADR 0052).
//
//	done: connection closed      → returned, the screen shows nothing
//	done: error from the bus     → logged, "Spotify: next" stays
//	nothing yet                  → logged when the answer arrives
func (b *Bus) followCommand(cmd mixer.PlayerCommand, done <-chan *dbus.Call, cancel context.CancelFunc) error {
	answered := func(err error) {
		if err != nil {
			b.log.Error("media player command failed", logattr.KeyPlayerBusName, cmd.BusName,
				logattr.KeyPlayerCommand, cmd.Command, logattr.Error(logattr.ErrMediaCommand, err))
		}
	}
	select {
	case call := <-done:
		cancel()
		if call.Err != nil && errorName(call.Err) == "" {
			return call.Err
		}
		answered(call.Err)
	default:
		go func() {
			defer cancel()
			answered((<-done).Err)
		}()
	}
	return nil
}

// New returns a Bus. address is the session bus address; "" finds it as a
// desktop session does (busAddress).
func New(log *slog.Logger, address string) *Bus {
	return &Bus{log: log.With(logattr.Component(logattr.Desktop)), address: address,
		trayWake: make(chan struct{}, 1),
		retryMin: 500 * time.Millisecond, retryMax: 30 * time.Second, stableAfter: 5 * time.Second}
}

// busAddress returns the address given to New, or SessionBusAddress.
func (b *Bus) busAddress() (string, error) {
	if b.address != "" {
		return b.address, nil
	}
	return SessionBusAddress()
}

// SessionBusAddress returns the session bus address: DBUS_SESSION_BUS_ADDRESS,
// or the standard socket in XDG_RUNTIME_DIR. It never starts a bus, unlike
// godbus's SessionBus helpers (ADR 0017).
func SessionBusAddress() (string, error) {
	if a := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); a != "" {
		return a, nil
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		socket := filepath.Join(dir, "bus")
		if _, err := os.Stat(socket); err == nil {
			return "unix:path=" + socket, nil
		}
	}
	return "", errors.New("no session bus: DBUS_SESSION_BUS_ADDRESS is not set and $XDG_RUNTIME_DIR/bus does not exist")
}

// Run connects and keeps the connection until ctx is canceled. After each
// (re)connect it sends a mixer.PlayerSnapshot, then single changes:
// PlayerAdded, PlayerRemoved, PlayerStatusChanged. Without a bus, or when the
// connection breaks, it clears stale players via mixer.DesktopDisconnected,
// logs it and reconnects (DESK-02). It returns ctx's error.
func (b *Bus) Run(ctx context.Context, out chan<- mixer.Event) error {
	runSession := b.runSession
	now := b.now
	if now == nil {
		now = time.Now
	}
	after := b.after
	if after == nil {
		after = time.After
	}
	wait := b.retryMin
	failed := false // the last attempt failed; don't repeat the error log
	for {
		addr, err := b.busAddress()
		var conn *dbus.Conn
		var signals *signalQueue
		var osd *osdSession // the on-screen display on this connection, if it is used
		if err == nil {
			if b.connect != nil {
				conn, err = b.connect(ctx, addr)
			} else {
				// Signals in the order they arrive, without blocking godbus's
				// reader goroutine or introducing a delivery-goroutine lag
				// between a signal and a later call reply (MEDIA-01, MEDIA-07,
				// ADR 0018, #254, #277, #278).
				signals = newSignalQueue()
				signals.now = now
				options := []dbus.ConnOption{dbus.WithContext(ctx), dbus.WithSignalHandler(signals)}
				if osd = b.osdSession(signals); osd != nil {
					options = append(options, osd.options()...)
				}
				conn, err = dbus.Connect(addr, options...)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !failed {
				b.log.Error("cannot connect to the session bus; media players are not available, retrying",
					logattr.Error(logattr.ErrDesktopUnreachable, err))
				failed = true
			} else {
				b.log.Debug("session bus still unreachable", logattr.Error(logattr.ErrDesktopUnreachable, err),
					logattr.KeyRetryDelay, wait.Seconds())
			}
		} else {
			b.startSession(conn)
			osdCtx, stopOSD := context.WithCancel(ctx)
			var osdStopped <-chan struct{}
			if osd != nil {
				osdStopped = osd.start(osdCtx, conn)
			}
			stopTray, trayStopped := b.startTray(ctx, conn, signals)
			established := false
			var establishedAt time.Time
			markEstablished := func() {
				established = true
				establishedAt = now()
			}
			if runSession != nil {
				b.log.Info("connected to the session bus", logattr.KeyBusAddress, addr)
				markEstablished()
				err = runSession(ctx, conn, out)
			} else {
				err = b.session(ctx, conn, addr, signals, out, markEstablished)
			}
			stopOSD()
			b.endSession()
			stopTray()
			if conn != nil {
				_ = conn.Close()
			}
			if osdStopped != nil {
				<-osdStopped
			}
			// A write that hangs is not ended by Close: in godbus it
			// holds the connection's read lock, which Close needs, so
			// this wait can last until the service's outer limit
			// (3 s) — the known limit of the shared session-bus
			// socket, which blocks every writer behind one stalled
			// write, media commands and shutdown included (TRAY-06,
			// ADR 0017, ADR 0018).
			<-trayStopped
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if established && now().Sub(establishedAt) >= b.stableAfter {
				wait = b.retryMin
				failed = false
			}
			if !failed {
				b.log.Error("lost the connection to the session bus; reconnecting", logattr.Error(logattr.ErrDesktopLost, err))
				failed = true
			} else {
				b.log.Debug("session bus connection lost again; reconnecting", logattr.Error(logattr.ErrDesktopLost, err),
					logattr.KeyRetryDelay, wait.Seconds())
			}
			if !send(ctx, out, mixer.DesktopDisconnected{}) {
				return ctx.Err()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-after(wait):
		}
		wait = min(wait*2, b.retryMax)
	}
}

// signalQueue is a dbus.SignalHandler that queues signals in exact arrival
// order without ever blocking godbus's reader goroutine (inWorker).
//
// Unlike dbus.NewSequentialSignalHandler(), which copies signals into the
// caller's channel from a second goroutine, DeliverSignal appends directly
// under q.mu on inWorker before inWorker reads the next wire message or
// delivers any later call reply to Call.Done. By Go's memory model, once any
// call with ResponseSequence R returns, every signal with Sequence < R is
// already visible in q.snapshot() with no goroutine scheduling gap (MEDIA-01,
// MEDIA-07, ADR 0018, #254, #277, #278).
//
// It does not implement dbus.SignalRegistrar, so conn.Signal and
// conn.RemoveSignal must not be used on this connection: any other reader of
// its signals must be a handler in front of this queue, as the on-screen
// display's osdSession is (ADR 0052), or take them from this queue instead.
//
// The tray's owner changes do not wait in buf, whose reader can be busy with a
// hanging player for seconds: they go to a slot of their own, which the tray
// goroutine reads (TRAY-06, ADR 0053). The slot keeps only the newest change,
// as an older one no longer matters, so it never grows. It is filled under
// q.mu on inWorker too, so the ordering above holds for it as well.
type signalQueue struct {
	mu          sync.Mutex
	buf         []*dbus.Signal
	receivedAts []time.Time // arrival timestamp (with Go's monotonic reading) per entry in buf (OSD-12)
	head        int
	ready       chan struct{}    // buffered 1; signaled whenever head < len(buf)
	now         func() time.Time // nil defaults to time.Now

	watcher      watcherOwner  // newest unread owner change of the tray watcher; zero = none
	watcherReady chan struct{} // buffered 1; signaled whenever watcher is set
}

func newSignalQueue() *signalQueue {
	return &signalQueue{ready: make(chan struct{}, 1), watcherReady: make(chan struct{}, 1)}
}

// DeliverSignal implements dbus.SignalHandler.
func (q *signalQueue) DeliverSignal(_, _ string, sig *dbus.Signal) {
	watcher, isWatcher := watcherChange(sig)
	var receivedAt time.Time
	if !isWatcher {
		// Record the arrival timestamp (carrying Go's monotonic clock reading)
		// before the signal can queue behind player discovery or channel
		// backpressure (OSD-12, #396).
		if q.now != nil {
			receivedAt = q.now()
		} else {
			receivedAt = time.Now()
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	ready := q.ready
	if isWatcher {
		q.watcher, ready = watcher, q.watcherReady
	} else {
		q.buf = append(q.buf, sig)
		q.receivedAts = append(q.receivedAts, receivedAt)
	}
	select {
	case ready <- struct{}{}:
	default:
	}
}

// takeWatcher returns the newest owner change of the tray's watcher that was
// not taken yet, or the zero watcherOwner (TRAY-05, ADR 0053).
func (q *signalQueue) takeWatcher() watcherOwner {
	q.mu.Lock()
	defer q.mu.Unlock()
	w := q.watcher
	q.watcher = watcherOwner{}
	return w
}

// pop removes and returns the oldest queued signal, or (nil, false) if empty.
func (q *signalQueue) pop() (*dbus.Signal, bool) {
	sig, _, ok := q.popWithTime()
	return sig, ok
}

// popWithTime removes and returns the oldest queued signal and the arrival
// timestamp (carrying Go's monotonic clock reading) recorded when DeliverSignal
// received it (OSD-12, #396).
func (q *signalQueue) popWithTime() (*dbus.Signal, time.Time, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.head >= len(q.buf) {
		return nil, time.Time{}, false
	}
	sig := q.buf[q.head]
	var receivedAt time.Time
	if q.head < len(q.receivedAts) {
		receivedAt = q.receivedAts[q.head]
	}
	q.buf[q.head] = nil
	q.head++
	if q.head == len(q.buf) {
		q.buf = nil
		q.receivedAts = nil
		q.head = 0
	} else if q.head >= 64 && q.head*2 >= len(q.buf) {
		q.buf = append([]*dbus.Signal(nil), q.buf[q.head:]...)
		if q.head < len(q.receivedAts) {
			q.receivedAts = append([]time.Time(nil), q.receivedAts[q.head:]...)
		} else {
			q.receivedAts = nil
		}
		q.head = 0
	}
	if q.head < len(q.buf) {
		select {
		case q.ready <- struct{}{}:
		default:
		}
	}
	return sig, receivedAt, true
}

// snapshot returns a shallow copy of the signals currently queued, in arrival
// order, without removing them or blocking.
func (q *signalQueue) snapshot() []*dbus.Signal {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.buf[q.head:])
}

// session follows the players on one connection until it breaks or ctx ends.
func (b *Bus) session(ctx context.Context, conn *dbus.Conn, addr string, signals *signalQueue, out chan<- mixer.Event, onReady func()) error {
	// Subscribe before listing, so nothing that happens in between is missed.
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(busName), dbus.WithMatchInterface(busName), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg0Namespace(strings.TrimSuffix(mprisPrefix, "."))); err != nil {
		return fmt.Errorf("subscribe to players appearing: %w", err)
	}
	if err := conn.AddMatchSignalContext(ctx,
		dbus.WithMatchObjectPath(mprisPath), dbus.WithMatchInterface(ifaceProps), dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchArg(0, ifacePlayer)); err != nil {
		return fmt.Errorf("subscribe to playback changes: %w", err)
	}
	// Logged once subscribed: from here on, no player change is missed.
	b.log.Info("connected to the session bus", logattr.KeyBusAddress, addr)

	t := newTracker(ctx, b, conn)
	snapshot, err := t.list(signals)
	if err != nil {
		return err
	}
	b.log.Info("media players found", logattr.KeyPlayers, len(snapshot))
	if !sendLive(ctx, conn.Context().Done(), out, mixer.PlayerSnapshot{Players: snapshot}) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errConnClosed
	}
	if onReady != nil {
		onReady()
	}

	return t.follow(ctx, conn.Context().Done(), signals, out)
}

// follow handles the connection's signals and the reads of waiting players
// until ctx ends or closed is closed. Players that are not ready yet are read
// again on this loop, between signals, so a read and a signal never run at the
// same time (MEDIA-01, ADR 0018, #254).
//
// Each turn handles one signal or one due retry, and its events go out before
// the next turn starts, so a release reaches the mixer as soon as it is
// handled, never held behind reads that come after it. Within a handover's
// turn, the old owner's PlayerRemoved goes out before the new owner is read,
// so R cannot reach the old owner through a name it has lost while that read
// and its owner check wait up to their combined reply-wait budget of
// callTimeout + confirmTimeout (2.25 s). When a signal and a retry are both
// ready, Go's select takes either; before publishing a player, confirm asks
// the bus for its owner on its own fresh confirmTimeout (250 ms) context
// created right before the call is sent, so neither a slow player nor
// descheduling during the read can starve or skip confirmation, and a retry
// taken before a queued handover of its name does not publish the former owner
// unless the bus itself fails or stalls (MEDIA-01, MEDIA-07, ADR 0018, #277,
// #278).
//
//	queued: x released by A,  y "" → B (B slow to answer)
//	turn 1: x released → PlayerRemoved x sent      turn 2: y read from B
//	queued: z A → B (B slow to answer)
//	turn 3: PlayerRemoved z sent, then z read from B → PlayerAdded z sent
func (t *tracker) follow(ctx context.Context, closed <-chan struct{}, signals *signalQueue, out chan<- mixer.Event) error {
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	defer retry.Stop()
	emit := func(evs ...mixer.Event) bool {
		for _, ev := range evs {
			if !sendLive(ctx, closed, out, ev) {
				return false
			}
		}
		return true
	}
	var ready <-chan struct{} // nil, never ready, when signals is nil (#328)
	if signals != nil {
		ready = signals.ready
	}
	for {
		var due <-chan time.Time // nil, never ready, while no player waits
		next, at, ok := t.nextRetry()
		if ok {
			retry.Reset(time.Until(at))
			due = retry.C
		}
		var sent bool
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-closed:
			return errors.New("the session bus closed the connection")
		case <-ready:
			sig, receivedAt, ok := signals.popWithTime()
			if !ok {
				continue
			}
			sent = t.signalAt(sig, receivedAt, emit)
		case <-due:
			sent = emit(t.retry(next)...)
		}
		// The session ends at once when it is shutting down, the connection
		// closed, or a call failed on the connection itself; Run then
		// reconnects and scans again (DESK-02, MEDIA-01).
		if err := t.ending(); err != nil {
			return err
		}
		if !sent {
			return ctx.Err()
		}
	}
}

// sendLive sends ev unless ctx ends or the connection closes first, so a full
// event channel does not hold a closed connection's player event back for
// later: it is dropped, and DesktopDisconnected follows (DESK-02, MEDIA-01).
// A close seen before the send starts always wins. A close that happens while
// the channel takes ev races the send, as Go's select picks among ready cases
// at random; ev may then go out, exactly as one sent an instant before the
// close would. It is the session's last event either way: session returns,
// and Run sends DesktopDisconnected after it, which resets the players.
func sendLive(ctx context.Context, closed <-chan struct{}, out chan<- mixer.Event, ev mixer.Event) bool {
	select {
	case <-closed:
		return false
	default:
	}
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	case <-closed:
		return false
	}
}

func send(ctx context.Context, out chan<- mixer.Event, ev mixer.Event) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// tracker remembers the players of one connection, so signals become events.
//
// One D-Bus connection can own several player names, e.g. a daemon that
// serves more than one player. They share the object /org/mpris/MediaPlayer2,
// so its PropertiesChanged carries no player name, only the connection's:
// owners keeps every name of a connection, and a change reaches all of them
// (MEDIA-01, ADR 0018, #254).
//
// A player can also own its name a moment before it exports its object:
// pending keeps such a name until it is read again (MEDIA-01, ADR 0018, #254).
//
// The tracker subscribes to NameOwnerChanged before its startup scan, so the
// changes from before the scan are still queued when it ends, and replaying
// them would publish a former owner. godbus numbers every signal and reply of
// a connection in arrival order (dbus.Sequence), and the bus sends them in the
// order it handled them, so a change that arrived before an answer of the scan
// is already in that answer. scanSeq is the number of the ListNames answer,
// nameSeq that of each listed or confirmed name's GetNameOwner answer: a
// change numbered below its name's fence is skipped. An accepted release of a
// name drops its nameSeq entry once the ordered signal stream has passed that
// fence, so per-process names do not grow nameSeq without bound (MEDIA-01,
// MEDIA-07, ADR 0018, #277, #278).
//
// nameOwner is the owner the tracker knows for each player name: first the
// startup scan's GetNameOwner answer, then the new owner of every
// NameOwnerChanged it applies. It also holds names whose player is waiting or
// does not answer, so that their owner is still known. A name it does not hold
// has no owner: the scan did not list it, the bus answered NameHasNoOwner, or
// its owner released it. A change after the fence is applied only when its old
// owner is this owner; the bus sends one name's changes in order, so any other
// is out of step and is skipped too (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
//
// unknown holds the names the scan listed but whose owner it could not get
// (the GetNameOwner call failed): their first change after the fence applies
// from any old owner, so the new owner is not lost (#278).
//
// The fence covers the changes from before an answer only. A change that the
// tracker has not handled yet, queued behind the turn that reads a player,
// is caught by confirm: before a player is published, the bus is asked for
// its name's owner once more, and a former owner is not published (MEDIA-01,
// MEDIA-07, ADR 0018, #277, #278).
type tracker struct {
	b         *Bus
	conn      *dbus.Conn
	session   uint64 // the Bus's session number of conn; every player carries it (DESK-02, #278)
	ctx       context.Context
	broken    error                          // a call failed on the connection itself; the session ends (DESK-02)
	owners    map[string]map[string]struct{} // unique connection name -> its player bus names
	players   map[string]mixer.Player        // by bus name
	pending   map[string]waiting             // by bus name; players not ready yet
	nameOwner map[string]string              // bus name -> its owner's unique name; none = no owner
	scanSeq   dbus.Sequence                  // the ListNames answer's arrival number
	scanning  bool                           // list is reading the players already running
	nameSeq   map[string]dbus.Sequence       // bus name -> its GetNameOwner answer's arrival number
	unknown   map[string]bool                // listed names whose owner the scan could not get

	// withTimeout bounds one call (or one player's property-read batch under
	// callTimeout and its owner check under confirmTimeout); defaults to
	// context.WithTimeout. Overridable in unit tests so read and confirm
	// deadlines, as well as gated ordering tests, are verified without relying
	// on elapsed wall-clock time (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
	withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	// callProperty executes one org.freedesktop.DBus.Properties.Get call for
	// add; defaults to obj.CallWithContext on t.conn. Overridable in unit
	// tests to return a synthetic *dbus.Call (e.g. Call.Err == nil with a
	// Body that fails Call.Store locally, or a transport Call.Err) without
	// crafting malformed wire frames (DESK-02, MEDIA-01, ADR 0018, #328, #344).
	callProperty func(ctx context.Context, dest, iface, prop string) *dbus.Call
}

// waiting is a player that owns its name but did not answer yet: who owns
// it, how many reads it had, and when it is read again (MEDIA-01, ADR 0018,
// #254).
type waiting struct {
	owner string
	reads int
	due   time.Time
}

// newTracker returns an empty tracker for one connection, the Bus's current
// one, whose session number its players carry (MEDIA-01, DESK-02, ADR 0018,
// #278).
func newTracker(ctx context.Context, b *Bus, conn *dbus.Conn) *tracker {
	_, session := b.current()
	return &tracker{b: b, conn: conn, session: session, ctx: ctx, owners: map[string]map[string]struct{}{},
		players: map[string]mixer.Player{}, pending: map[string]waiting{}, nameOwner: map[string]string{},
		nameSeq: map[string]dbus.Sequence{}, unknown: map[string]bool{}}
}

// errConnClosed ends a session whose connection closed while the tracker was
// still working (DESK-02).
var errConnClosed = errors.New("the session bus connection closed")

// ending reports why the tracker must stop now: the session's context ended
// (shutdown), or the connection closed. godbus cancels the connection's context
// in Close before it fails the calls still waiting for an answer, so a call that
// failed because the connection closed always finds ending set, and no player
// is published from a closed connection before DesktopDisconnected (MEDIA-01,
// DESK-02, ADR 0017, ADR 0018).
func (t *tracker) ending() error {
	if err := t.ctx.Err(); err != nil {
		return err
	}
	if t.conn != nil && t.conn.Context().Err() != nil {
		return errConnClosed
	}
	return t.broken
}

// failRead records a property read that failed on the connection itself (e.g.
// a failed write) so the session ends and Run reconnects and scans the player
// again (DESK-02, MEDIA-01, ADR 0018, #328, #344).
func (t *tracker) failRead(name string, err error) {
	t.b.log.Debug("media player read failed on the session bus connection", logattr.KeyPlayerBusName, name,
		logattr.Error(logattr.ErrPlayerUnreadable, err))
	t.broken = fmt.Errorf("a call failed on the session bus connection: %w", err)
}

// decodeError marks a local reply-decoding failure from godbus Call.Store
// after the D-Bus call itself succeeded (Call.Err == nil). Only call-stage
// transport errors indicate a broken session bus connection; decode failures
// stay per-player/per-call and never end the session (DESK-02, MEDIA-01,
// ADR 0018, #328, #344).
type decodeError struct{ err error }

func (e decodeError) Error() string { return e.err.Error() }
func (e decodeError) Unwrap() error { return e.err }

func isDecodeError(err error) bool {
	var de decodeError
	return errors.As(err, &de)
}

// readPropResult unpacks one completed Properties.Get call into a string value,
// separating Call.Err (D-Bus, context, or transport failures) from local
// Call.Store decode failures after a successful reply (Call.Err == nil)
// (DESK-02, MEDIA-01, ADR 0018, #328, #344).
func readPropResult(call *dbus.Call) (string, error) {
	if call == nil {
		return "", decodeError{err: errors.New("nil D-Bus call")}
	}
	if call.Err != nil {
		return "", call.Err
	}
	var v dbus.Variant
	if err := call.Store(&v); err != nil {
		return "", decodeError{err: err}
	}
	s, _ := v.Value().(string)
	return s, nil
}

// failedOnConnection reports whether a call-stage error (Call.Err) is neither
// an answer from the bus (a D-Bus error) nor the end of the call's own context
// (a timeout): the call failed on the connection itself, e.g. a write that
// godbus reports without closing the connection. Local reply decode errors
// (decodeError, produced after Call.Err == nil) are never connection failures
// (DESK-02, MEDIA-01, ADR 0018, #328, #344).
func failedOnConnection(err error) bool {
	return err != nil && !isDecodeError(err) && errorName(err) == "" &&
		!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
}

// nextRetry returns the waiting player that is read again first, by name
// when two are due at once, and when; false while none waits (MEDIA-01,
// ADR 0018, #254).
func (t *tracker) nextRetry() (string, time.Time, bool) {
	var name string
	var at time.Time
	for n, w := range t.pending {
		if name == "" || w.due.Before(at) || (w.due.Equal(at) && n < name) {
			name, at = n, w.due
		}
	}
	return name, at, name != ""
}

// retry reads a waiting player again, one per turn of the session loop: a
// ready player's event goes out before the next read starts, and the reads
// that are due are not done in one batch. An Identity read that times out has
// a callTimeout (2 s) reply-wait budget, and a publish whose optional reads
// and owner check both stall has a combined reply-wait budget of
// callTimeout + confirmTimeout (2.25 s), as a first read does, so while
// several waiting players hang, a signal or a later player waits behind each
// of them (MEDIA-01, MEDIA-07, ADR 0018, #254, #277, #278).
//
// A wait whose owner is no longer the name's known owner ends without a read:
// that owner has handed the name on, and publishing it would rewind the name.
// A handover still queued, or one that lands during the read, is caught by
// add's confirm (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func (t *tracker) retry(name string) []mixer.Event {
	w, waits := t.pending[name]
	if !waits {
		return nil
	}
	if known := t.nameOwner[name]; known != w.owner {
		delete(t.pending, name)
		t.b.log.Debug("media player wait ended; its name has another owner now", logattr.KeyPlayerBusName, name,
			logattr.KeyPlayerOwnerOld, w.owner, logattr.KeyPlayerOwnerKnown, known)
		return nil
	}
	if p, ok := t.add(name, w.owner, w.reads); ok {
		return []mixer.Event{mixer.PlayerAdded{Player: p}}
	}
	return nil
}

// timeout returns a child context of parent bounded by limit.
func (t *tracker) timeout(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	if t.withTimeout != nil {
		return t.withTimeout(parent, limit)
	}
	return context.WithTimeout(parent, limit)
}

// list finds every player with a running owner (MEDIA-01). Names that are
// only activatable are not listed by ListNames, so none is started (DESK-03).
// Every call has its own timeout: one player that does not answer must not
// use up the time of the players listed after it (MEDIA-01, #119).
//
// The answers' arrival numbers become the fences of the queued changes
// (tracker): every name gets the ListNames answer's, and a name whose owner
// the bus answered, also NameHasNoOwner, its GetNameOwner answer's. Before
// returning the snapshot, pruneSnapshot drops any scanned player whose name
// already moved or was released in a queued NameOwnerChanged while later
// players were scanned (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func (t *tracker) list(signals *signalQueue) ([]mixer.Player, error) {
	var names []string
	ctx, cancel := t.timeout(t.ctx, callTimeout)
	call := t.conn.BusObject().CallWithContext(ctx, busName+".ListNames", 0)
	err := call.Store(&names)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("list bus names: %w", err)
	}
	t.scanSeq = call.ResponseSequence
	t.scanning = true
	defer func() { t.scanning = false }()
	sort.Strings(names)
	for _, name := range names {
		if !strings.HasPrefix(name, mprisPrefix) {
			continue
		}
		if err := t.ending(); err != nil {
			return nil, err
		}
		octx, ocancel := t.timeout(t.ctx, callTimeout)
		owner, seq, err := t.owner(octx, name)
		ocancel()
		if err != nil {
			if err := t.ending(); err != nil {
				return nil, err
			}
			if failedOnConnection(err) {
				return nil, fmt.Errorf("a call failed on the session bus connection: %w", err)
			}
			if errorName(err) == "org.freedesktop.DBus.Error.NameHasNoOwner" && seq != dbus.NoSequence {
				// Gone in the meantime: no owner from this answer on, so its
				// queued acquisition and release are both skipped (#277, #278).
				t.nameSeq[name] = seq
			} else {
				t.unknown[name] = true
			}
			t.b.log.Debug("media player skipped; its owner is unknown", logattr.KeyPlayerBusName, name,
				logattr.Error(logattr.ErrPlayerUnreadable, err))
			continue
		}
		// Known from now on, whether or not the player answers, so a queued
		// change from before this answer cannot rewind the name (#277, #278).
		t.nameOwner[name] = owner
		t.nameSeq[name] = seq
		t.add(name, owner, 0)
	}
	if err := t.ending(); err != nil {
		return nil, err
	}
	t.pruneSnapshot(signals)
	var out []mixer.Player
	for _, name := range slices.Sorted(maps.Keys(t.players)) {
		out = append(out, t.players[name])
	}
	return out, nil
}

// pruneSnapshot drops any scanned player whose name has already moved or been
// released in a NameOwnerChanged queued while the scan read later players.
//
// Ordering argument (MEDIA-01, MEDIA-07, ADR 0018, #277, #278):
// The session bus serializes requests and broadcasts in wire order, and
// godbus's reader goroutine (inWorker) assigns Signal.Sequence and
// Call.ResponseSequence from one monotonic per-connection counter. Because
// signalQueue.DeliverSignal appends synchronously on inWorker before inWorker
// reads the next message or delivers any later reply to Call.Done, every
// NameOwnerChanged the bus sent before the scan's last reply (as well as any
// signal that arrived while a slow final read timed out) is already visible in
// signals.snapshot() by the time list finishes.
//
// For each queued bus-sent NameOwnerChanged that passes follows (seq >= the
// name's fence and oldOwner == t.nameOwner[name]), the earlier-confirmed
// player is no longer the owner: it is removed from t.players and t.owners so
// PlayerSnapshot never publishes a former owner. t.nameOwner[name],
// t.nameSeq[name], and the signal itself stay untouched in signals so follow
// processes the handover or release in order right after the snapshot —
// emitting no spurious PlayerRemoved (the player was never in the snapshot)
// and reading the new owner without delaying startup or opening a new read
// window during snapshot construction.
func (t *tracker) pruneSnapshot(signals *signalQueue) {
	if signals == nil || len(t.players) == 0 {
		return
	}
	for _, sig := range signals.snapshot() {
		if sig.Name != busName+".NameOwnerChanged" || sig.Sender != busName {
			continue
		}
		var name, oldOwner, newOwner string
		if dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil || !strings.HasPrefix(name, mprisPrefix) {
			continue
		}
		if _, listed := t.players[name]; !listed {
			continue
		}
		if !t.follows(name, oldOwner, sig.Sequence) {
			continue
		}
		delete(t.players, name)
		t.untrack(name)
		t.b.log.Debug("media player not published; its name has another owner now", logattr.KeyPlayerBusName, name,
			logattr.KeyPlayerOwnerKnown, oldOwner, logattr.KeyPlayerOwnerNew, newOwner)
	}
}

// owner asks the bus which connection owns name under ctx, and returns the
// answer's arrival number, also for an error the bus sent (dbus.NoSequence
// when no answer arrived) (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func (t *tracker) owner(ctx context.Context, name string) (string, dbus.Sequence, error) {
	return askOwner(ctx, t.conn, name)
}

// askOwner is tracker.owner for any name: the tray asks for its watcher's
// owner the same way (TRAY-05, ADR 0053).
func askOwner(ctx context.Context, conn *dbus.Conn, name string) (string, dbus.Sequence, error) {
	var owner string
	call := conn.BusObject().CallWithContext(ctx, busName+".GetNameOwner", 0, name)
	if call.Err != nil {
		return "", call.ResponseSequence, call.Err
	}
	if err := call.Store(&owner); err != nil {
		return "", call.ResponseSequence, decodeError{err: err}
	}
	return owner, call.ResponseSequence, nil
}

// add reads a player's properties from owner, the unique name of the
// connection that owns name, and remembers it; reads counts the reads before
// this one. A player whose object is not exported yet waits in pending
// and is read again after notReadyRetry; one that still does not answer, or
// does not answer at all, is logged and left out (MEDIA-01, ADR 0018, #119,
// #254). A player that answered is remembered only when the bus confirms
// that owner still owns name, after the read, so a handover that lands
// during the read is caught too. The property reads get their full callTimeout
// (2 s) on their own context, and confirm then sends GetNameOwner on its own
// fresh confirmTimeout (250 ms) context created right before the call is sent,
// so neither a slow player nor descheduling during the read can starve or skip
// confirmation while keeping the combined reply-wait budget of one publish at
// callTimeout + confirmTimeout (2.25 s) instead of ~4 s. If Identity itself
// times out, confirm is skipped and the read's reply-wait budget is
// callTimeout (2 s). The deadlines bound the reply waits of one publish;
// process descheduling, a blocked event send to the mixer, or a socket write
// blocked because the bus daemon stops reading can extend how long a queued
// signal waits (confirm; MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
func (t *tracker) add(name, owner string, reads int) (mixer.Player, bool) {
	delete(t.pending, name)
	p := mixer.Player{BusName: name, Connection: owner, BusSession: t.session}
	// Read through the owner's unique name: the well-known name can move to
	// another program before this read, whose status would then land in this
	// connection's player (MEDIA-01, ADR 0018, #278).
	dest := owner
	if dest == "" {
		dest = name
	}
	callProp := t.callProperty
	if callProp == nil {
		obj := t.conn.Object(dest, mprisPath)
		callProp = func(ctx context.Context, _, iface, prop string) *dbus.Call {
			return obj.CallWithContext(ctx, ifaceProps+".Get", dbus.FlagNoAutoStart, iface, prop)
		}
	}
	ctx, cancel := t.timeout(t.ctx, callTimeout)
	defer cancel()
	get := func(iface, prop string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return readPropResult(callProp(ctx, dest, iface, prop))
	}
	var err error
	if p.Identity, err = get(ifaceRoot, "Identity"); err != nil {
		switch {
		case t.ending() != nil:
			// Shutting down or the connection closed: do not warn or retry.
		case failedOnConnection(err):
			t.failRead(name, err)
		case notReady(err) && reads < len(notReadyRetry):
			wait := notReadyRetry[reads]
			t.pending[name] = waiting{owner: owner, reads: reads + 1, due: time.Now().Add(wait)}
			t.b.log.Debug("media player not ready; retrying", logattr.KeyPlayerBusName, name,
				logattr.KeyRetryDelay, wait.Seconds(), logattr.Error(logattr.ErrPlayerUnreadable, err))
		case reads > 0 && goneErrors[errorName(err)]:
			// It went while it waited; its NameOwnerChanged is still queued.
			t.b.log.Debug("media player gone before it was ready", logattr.KeyPlayerBusName, name,
				logattr.Error(logattr.ErrPlayerUnreadable, err))
		default:
			t.b.log.Warn("media player does not answer; ignoring it", logattr.KeyPlayerBusName, name,
				logattr.Error(logattr.ErrPlayerUnreadable, err))
		}
		return p, false
	}
	if p.DesktopEntry, err = get(ifaceRoot, "DesktopEntry"); err != nil { // optional in MPRIS
		if t.ending() != nil {
			return p, false
		}
		if failedOnConnection(err) {
			t.failRead(name, err)
			return p, false
		}
	}
	if p.Status, err = get(ifacePlayer, "PlaybackStatus"); err != nil {
		if t.ending() != nil {
			return p, false
		}
		if failedOnConnection(err) {
			t.failRead(name, err)
			return p, false
		}
		// Keep publishing the player without a status (until its first
		// PropertiesChanged, ADR 0018), but log why the read failed (#344).
		t.b.log.Debug("media player playback status unreadable", logattr.KeyPlayerBusName, name,
			logattr.Error(logattr.ErrPlayerUnreadable, err))
	}
	cancel()
	if owner != "" && !t.confirm(name, owner) {
		return p, false
	}
	if s := t.peerStatus(name, owner); s != "" && !t.scanning {
		p.Status = s
	}
	t.track(p)
	attrs := []any{logattr.KeyPlayerBusName, name, logattr.KeyPlayerIdentity, p.Identity}
	if p.DesktopEntry != "" {
		attrs = append(attrs, logattr.KeyPlayerDesktopEntry, p.DesktopEntry)
	}
	t.b.log.Debug("media player found", append(attrs, logattr.KeyPlayerStatus, p.Status)...)
	return p, true
}

// confirm asks the bus, after a player's read, whether owner still owns name,
// on its own fresh confirmTimeout (250 ms) context created right before the
// call is sent. Neither a slow player nor descheduling during the read can
// starve or skip confirmation, and the combined reply-wait budget of one
// publish (property reads plus confirm) is callTimeout + confirmTimeout
// (2.25 s) instead of ~4 s. The deadlines bound the reply waits of one
// publish; process descheduling, a blocked event send to the mixer, or a
// socket write blocked because the bus daemon stops reading can extend how
// long a queued signal waits. The bus handles one request at a time and sends
// its messages in that order, so a change of name it handled before this answer
// reached Apptrol first, with a lower arrival number, and waits in the signal
// queue behind the turn that reads (MEDIA-01, MEDIA-07, ADR 0018, #277, #278):
//
//   - The same owner: name is published. The answer is the name's new fence,
//     as a scan answer is: every change of name before it is in it, e.g. a
//     handover and back during the read.
//   - Another owner, or NameHasNoOwner: name is not published. The known
//     owner and the fence stay, so the queued change from that owner still
//     applies next, and reads the new owner or ends the name.
//   - Session ending (shutdown, or the connection closed — see ending): name
//     is not published, so an unconfirmed player is never emitted during
//     shutdown or from a closed connection before DesktopDisconnected.
//   - The call failed on the connection itself (an error that is neither the
//     bus's answer nor a timeout, e.g. a failed write): name is not
//     published, and the session ends, so Run reconnects and its new scan
//     finds the player again; nothing is left undiscovered.
//   - An error the bus answered, or no answer within confirmTimeout (250 ms),
//     while the session is alive: name is published (fail-open), so player
//     discovery does not die when the bus daemon itself fails or stalls.
//     Because confirm creates its own fresh context right before sending
//     GetNameOwner, neither a slow player nor descheduling during the read can
//     trigger this path on a healthy bus; fail-open remains only when the bus
//     daemon fails or does not answer within confirmTimeout. When that happens
//     with a handover A → B already queued (e.g. a retry or earlier
//     acquisition reading A first), A is published briefly and removed as soon
//     as the queued handover is processed, and an R press in that window goes
//     to A's connection.
//
// A change the bus handles after its answer cannot be known yet; it applies
// when its signal arrives, as any change on its way.
//
//	queued:  x "" → A,  x A → B          A still answers through its unique name
//	"" → A   applied: A read, GetNameOwner(x) = B → A not published
//	A → B    old A = known A → applied: B read, GetNameOwner(x) = B → B published
func (t *tracker) confirm(name, owner string) bool {
	ctx, cancel := t.timeout(t.ctx, confirmTimeout)
	defer cancel()
	current, seq, err := t.owner(ctx, name)
	switch {
	case err == nil && current == owner:
		if seq > t.nameSeq[name] {
			t.nameSeq[name] = seq
		}
		return true
	case err == nil, errorName(err) == "org.freedesktop.DBus.Error.NameHasNoOwner" && seq != dbus.NoSequence:
		t.b.log.Debug("media player not published; its name has another owner now", logattr.KeyPlayerBusName, name,
			logattr.KeyPlayerOwnerKnown, owner, logattr.KeyPlayerOwnerNew, current)
		return false
	case t.ending() != nil:
		// Shutting down, or the connection closed: do not fail-open and publish
		// an unconfirmed player; the session ends and DesktopDisconnected
		// follows (MEDIA-01, MEDIA-07, DESK-02, ADR 0018, #277, #278).
		return false
	case failedOnConnection(err):
		// The call failed on the connection itself (a failed write), which
		// godbus reports without closing the connection. This is not the bus
		// failing to answer: nothing is published, and the session ends, so
		// Run reconnects and the new scan finds the player again (DESK-02,
		// MEDIA-01).
		t.b.log.Debug("media player skipped; its owner is unknown", logattr.KeyPlayerBusName, name,
			logattr.Error(logattr.ErrPlayerUnreadable, err))
		t.broken = fmt.Errorf("a call failed on the session bus connection: %w", err)
		return false
	default:
		t.b.log.Debug("media player owner check failed; publishing it", logattr.KeyPlayerBusName, name,
			logattr.KeyPlayerOwnerKnown, owner, logattr.Error(logattr.ErrPlayerUnreadable, err))
		return true
	}
}

// peerStatus returns the status that owner's other tracked names hold, or ""
// when it has none with a known status. One program's names share one
// status, and every PropertiesChanged from the program updates all of them. A
// new name's read is newer than the program's changes still queued: its status
// would apply a change before the changes queued ahead of it, e.g. another
// player's start, and reverse which player started last. The new name takes
// its program's status instead, and the queued changes bring it along with
// the other names, in order (MEDIA-06, MEDIA-07, MEDIA-09, ADR 0018, #278).
// This holds only once the session follows the signals: during the startup
// scan the other names' statuses are reads too, made before the queued changes
// as well, so each scanned name keeps its own read there. A name left waiting
// by the startup scan (not ready yet) is published later by a retry, after the
// scan, and therefore takes its program's status too (#328).
//
//	A (x) and B paused.  queued: B Playing, A Playing.  y "" → A read: Playing
//	y published Paused, as x;  B Playing;  A Playing → x and y   A started last
func (t *tracker) peerStatus(name, owner string) string {
	for _, peer := range slices.Sorted(maps.Keys(t.owners[owner])) {
		if p := t.players[peer]; peer != name && p.Connection == owner && p.Status != "" {
			return p.Status
		}
	}
	return ""
}

// track remembers p under its name and its connection. A name that is already
// tracked first leaves its old connection's set, so a name belongs to one
// connection only and no other connection's status reaches it. follows already
// keeps a queued, older acquisition from reaching add; this is the second line
// (MEDIA-01, ADR 0018, #278).
func (t *tracker) track(p mixer.Player) {
	t.untrack(p.BusName)
	if t.owners[p.Connection] == nil {
		t.owners[p.Connection] = map[string]struct{}{}
	}
	t.owners[p.Connection][p.BusName] = struct{}{}
	t.players[p.BusName] = p
}

// untrack takes name out of every connection's set of names, and drops a set
// that is left empty (MEDIA-01, ADR 0018, #278).
func (t *tracker) untrack(name string) {
	for owner, names := range t.owners {
		delete(names, name)
		if len(names) == 0 {
			delete(t.owners, owner)
		}
	}
}

// remove forgets a player and returns the event for it. Only this name
// leaves its connection's set: the connection's other players stay followed.
// Its wait ends too. A player that was only waiting was never added, so it
// ends without an event; one that is both added and waiting still gets its
// PlayerRemoved (MEDIA-01, ADR 0018, #254). signal calls it only for a change
// that starts from the name's known owner (follows, #278).
func (t *tracker) remove(name string) []mixer.Event {
	_, waits := t.pending[name]
	delete(t.pending, name)
	if _, known := t.players[name]; !known {
		if waits {
			t.b.log.Debug("media player gone before it was ready", logattr.KeyPlayerBusName, name)
		}
		return nil
	}
	delete(t.players, name)
	t.untrack(name)
	t.b.log.Debug("media player gone", logattr.KeyPlayerBusName, name)
	return []mixer.Event{mixer.PlayerRemoved{BusName: name}}
}

// follows reports whether a NameOwnerChanged of name from oldOwner, with the
// arrival number seq, continues what the tracker knows. A change that arrived
// before its name's fence (tracker) is already in the scan's answer: a queued
// replay. After the fence, the bus sends one name's changes in order, so the
// old owner must be the name's known owner, "" for a name the tracker holds no
// owner for; only a name whose owner the scan could not get takes its first
// change from any old owner. Any other change is skipped whole: the known
// owner is not removed, its wait goes on, and nothing is read. No bus call is
// made (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
//
//	queued at the scan:  "" → A,  A → B     scan: GetNameOwner(x) = B
//	"" → A: before the fence → skipped     A is never published again
//	A → B:  before the fence → skipped     B stays, without a second read
//	later:  B → C: old B = B → applied     B is removed, C is read
//
//	taken and released before the scan: ListNames has no x, or GetNameOwner(x) = NameHasNoOwner
//	"" → A, A → "": before the fence → skipped    A is never published
func (t *tracker) follows(name, oldOwner string, seq dbus.Sequence) bool {
	fence, answered := t.nameSeq[name]
	if !answered {
		fence = t.scanSeq
	}
	if seq < fence {
		return false
	}
	return t.unknown[name] || oldOwner == t.nameOwner[name]
}

// signal turns one D-Bus signal into mixer events and hands them to emit, in
// batches: a handover's PlayerRemoved goes out before the new owner is read,
// so the mixer never sends R's command to a program that has lost the name
// while that read and its owner check take up to callTimeout + confirmTimeout
// (2.25 s) (MEDIA-01, MEDIA-07, ADR 0018, #278). It returns false when emit
// does, as the session ends.
func (t *tracker) signal(sig *dbus.Signal, emit func(...mixer.Event) bool) bool {
	return t.signalAt(sig, time.Time{}, emit)
}

func (t *tracker) signalAt(sig *dbus.Signal, receivedAt time.Time, emit func(...mixer.Event) bool) bool {
	switch sig.Name {
	case busName + ".NameOwnerChanged":
		var name, oldOwner, newOwner string
		if dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil || !strings.HasPrefix(name, mprisPrefix) {
			return true
		}
		// Only the bus sends the real one, as org.freedesktop.DBus: it sets
		// every message's sender, and godbus passes that header on unchanged.
		// The match rule does not stop a client's copy, as the bus delivers a
		// signal addressed to Apptrol whatever its match rules say (MEDIA-01,
		// MEDIA-07, ADR 0018, #278).
		if sig.Sender != busName {
			t.b.log.Debug("media player name change not sent by the bus; ignored", logattr.KeyPlayerBusName, name,
				logattr.KeyPlayerOwnerOld, oldOwner, logattr.KeyPlayerOwnerNew, newOwner)
			return true
		}
		if !t.follows(name, oldOwner, sig.Sequence) {
			t.b.log.Debug("media player name change already seen; skipped", logattr.KeyPlayerBusName, name,
				logattr.KeyPlayerOwnerOld, oldOwner, logattr.KeyPlayerOwnerNew, newOwner,
				logattr.KeyPlayerOwnerKnown, t.nameOwner[name])
			return true
		}
		delete(t.unknown, name)
		if newOwner == "" {
			delete(t.nameOwner, name)
			// Drop the per-name fence once an accepted release is processed,
			// so long sessions with per-process names do not grow nameSeq
			// without bound. No ordering the fence still needs is lost: godbus
			// numbers every signal and reply from one monotonic per-connection
			// counter and signalQueue delivers signals in arrival order, and
			// follows already proved sig.Sequence >= fence.
			// Every signal older than the scan or confirm reply that set
			// nameSeq[name] therefore arrived and was skipped before this
			// release, and every later signal has a sequence strictly above
			// both; scanSeq still fences anything older than ListNames, and
			// clearing nameOwner rejects any out-of-step change whose oldOwner
			// is non-empty (MEDIA-01, MEDIA-07, ADR 0018, #277, #278).
			delete(t.nameSeq, name)
		} else {
			t.nameOwner[name] = newOwner
		}
		if oldOwner != "" && !emit(t.remove(name)...) {
			return false
		}
		if newOwner != "" {
			if p, ok := t.add(name, newOwner, 0); ok {
				return emit(mixer.PlayerAdded{Player: p})
			}
		}
		return true
	case ifaceProps + ".PropertiesChanged":
		// The match rule asks for the MPRIS object, but a signal addressed to
		// Apptrol reaches it whatever its match rules say: a change from
		// another object of a tracked connection is not its player's (MEDIA-01,
		// ADR 0018, #278).
		if sig.Path != mprisPath {
			return true
		}
		owned := t.owners[sig.Sender]
		if len(owned) == 0 {
			return true
		}
		var iface string
		var changed map[string]dbus.Variant
		var invalidated []string
		if dbus.Store(sig.Body, &iface, &changed, &invalidated) != nil || iface != ifacePlayer {
			return true
		}
		v, ok := changed["PlaybackStatus"]
		if !ok {
			return true
		}
		status, _ := v.Value().(string)
		// Every name of the sender shares the object that sent the change
		// (MEDIA-01, ADR 0018, #254); sorted, so the events keep one order.
		// Each emitted PlayerStatusChanged carries the signal's original
		// arrival timestamp (receivedAt) unchanged through delivery (OSD-12).
		var evs []mixer.Event
		repeated := false
		for _, name := range slices.Sorted(maps.Keys(owned)) {
			p := t.players[name]
			if p.Connection != sig.Sender { // not this sender's name any more (#278)
				continue
			}
			if status == p.Status {
				// A report that repeats the known status can still be the
				// player's first report after Apptrol's own Play or Pause,
				// which is the answer the screen waits for (OSD-12,
				// ADR 0052). One event per connection carries it: every
				// name of the sender shares one player state (MEDIA-01,
				// ADR 0018).
				if repeated {
					continue
				}
				repeated = true
				evs = append(evs, mixer.PlayerStatusChanged{BusName: name, Status: status, ReceivedAt: receivedAt})
				continue
			}
			p.Status = status
			t.players[name] = p
			t.b.log.Debug("playback status changed", logattr.KeyPlayerBusName, name,
				logattr.KeyPlayerIdentity, p.Identity, logattr.KeyPlayerStatus, status)
			evs = append(evs, mixer.PlayerStatusChanged{BusName: name, Status: status, ReceivedAt: receivedAt})
		}
		return emit(evs...)
	}
	return true
}
