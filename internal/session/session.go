// Package session is the adapter for logind, the login manager, on the D-Bus
// system bus. It reports to the mixer when the computer wakes up from sleep
// or hibernation, so every LED is sent again (LED-09, ADR 0023), and whether
// the user's screen is unlocked, so launchers start apps only then
// (LAUNCH-13, ADR 0024), and whose session is in front at the seat, so the
// controller is let go while another user is there (SVC-08, ADR 0029).
package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// logind names (https://www.freedesktop.org/software/systemd/man/latest/org.freedesktop.login1.html).
const (
	login1Name   = "org.freedesktop.login1"
	login1Path   = dbus.ObjectPath("/org/freedesktop/login1")
	login1Iface  = "org.freedesktop.login1.Manager"
	userIface    = "org.freedesktop.login1.User"
	sessionIface = "org.freedesktop.login1.Session"
	seatIface    = "org.freedesktop.login1.Seat"
	propsIface   = "org.freedesktop.DBus.Properties"
	sleepSignal  = "PrepareForSleep"
	noSuchUser   = "org.freedesktop.login1.NoSuchUser"
	noSuchSeat   = "org.freedesktop.login1.NoSuchSeat"
	systemSocket = "unix:path=/run/dbus/system_bus_socket"
)

// seatName is the seat whose session in front is followed. Computers with
// several seats are out of scope (ADR 0029).
const seatName = "seat0"

// greeterClass is the session class of the login screen (SVC-10).
const greeterClass = "greeter"

// callTimeout bounds every call to logind.
const callTimeout = 2 * time.Second

// defaultUnreadableRetry is how long after a failed read of the screen or seat
// state it is read again; launchers stay blocked meanwhile (LAUNCH-13,
// ADR 0024; SVC-12, ADR 0029).
const defaultUnreadableRetry = 5 * time.Second

// Why the screen state is unknown (apptrol.screen.reason, ADR 0024).
const (
	reasonNoBus      = "no_system_bus"
	reasonBusLost    = "system_bus_lost"
	reasonNoSession  = "no_graphical_session"
	reasonUnreadable = "unreadable"
)

// defaultResend: after a wake-up, mixer.SystemResumed is sent at once and
// again after each of these delays. The controller starts again some seconds
// after the wake-up and ignores LED messages while it starts (LED-09, ADR 0023).
var defaultResend = []time.Duration{500 * time.Millisecond, 2 * time.Second, 5 * time.Second}

// Watcher keeps a connection to the system bus and reports wake-ups and the
// screen state.
type Watcher struct {
	log     *slog.Logger
	address string // "" = from the environment (SystemBusAddress)
	uid     uint32 // the user whose graphical session is followed
	// onScreen gets every screen state at once, before it is logged or queued
	// (OSD-09, ADR 0052). nil = nobody needs it.
	onScreen func(mixer.ScreenState)
	// Wait before reconnecting: starts at retryMin, doubles up to retryMax.
	// A session must stay established for stableAfter before a disconnect
	// resets the wait and re-enables warning-level system_bus_lost logging
	// (LAUNCH-13, ADR 0024; SVC-12, ADR 0029, #344).
	retryMin, retryMax, stableAfter time.Duration
	// Wait before re-reading an unreadable screen or seat state (LAUNCH-13, ADR 0024; SVC-12, ADR 0029).
	unreadableRetry time.Duration
	resend          []time.Duration // see defaultResend

	// Overridable in unit tests so Run's reconnect backoff can be exercised
	// without a D-Bus daemon or wall-clock sleeps (LAUNCH-13, SVC-12, #344).
	connect    func(ctx context.Context, addr string) (*dbus.Conn, error)
	runSession func(ctx context.Context, conn *dbus.Conn, signals *signalQueue, addr string, scr *screen, st *seat, onEstablished func()) error
	now        func() time.Time
	after      func(time.Duration) <-chan time.Time
}

// New returns a Watcher for the user running Apptrol. address is the system
// bus address; "" finds it as SystemBusAddress does.
//
// onScreen, if not nil, gets every screen state before it is logged and before its
// mixer.ScreenChanged is queued, and must return at once. The on-screen display takes
// it: an event waits behind everything that the service still has to do, and until
// then a launcher could show its app's name on a locked screen (OSD-09, OSD-17,
// ADR 0052).
func New(log *slog.Logger, address string, onScreen func(mixer.ScreenState)) *Watcher {
	return &Watcher{log: log.With(logattr.Component(logattr.Session)), address: address, onScreen: onScreen,
		uid: uint32(os.Getuid()), retryMin: 500 * time.Millisecond, retryMax: 30 * time.Second, stableAfter: 5 * time.Second,
		unreadableRetry: defaultUnreadableRetry, resend: defaultResend}
}

// SystemBusAddress returns DBUS_SYSTEM_BUS_ADDRESS, or the standard socket.
func SystemBusAddress() string {
	if a := os.Getenv("DBUS_SYSTEM_BUS_ADDRESS"); a != "" {
		return a
	}
	return systemSocket
}

func (w *Watcher) busAddress() string {
	if w.address != "" {
		return w.address
	}
	return SystemBusAddress()
}

// Run connects and keeps the connection until ctx is canceled. It sends
// mixer.SystemResumed after every wake-up, mixer.ScreenChanged whenever the
// screen state changes, and mixer.SeatChanged whenever another session comes
// to the front; without a connection both are unknown, so launchers are
// blocked (LAUNCH-13, ADR 0024) and the controller is held as before (SVC-12,
// ADR 0029). Without a bus, or when the connection breaks, it logs a warning
// and reconnects: the wait starts at retryMin, doubles up to retryMax, and
// resets only after a session has stayed established for stableAfter; repeated
// losses without a stable session in between are logged at debug
// (LAUNCH-13, ADR 0024; SVC-12, ADR 0029, #344). After every loss the screen
// and the seat are set to unknown before the wait, so launchers stay blocked
// and the controller is held as before. It returns ctx's error.
func (w *Watcher) Run(ctx context.Context, out chan<- mixer.Event) error {
	scr := &screen{log: w.log, out: out, onScreen: w.onScreen}
	st := &seat{log: w.log, out: out}
	now := w.now
	if now == nil {
		now = time.Now
	}
	after := w.after
	if after == nil {
		after = time.After
	}
	runSession := w.runSession
	if runSession == nil {
		runSession = w.session
	}
	wait := w.retryMin
	failed := false // the last attempt failed; don't repeat the warning
	for {
		addr := w.busAddress()
		// Queue signals in exact arrival order on godbus's reader goroutine so
		// a backlog while reread() or send() blocks cannot spawn per-signal
		// goroutines that reorder PrepareForSleep(true) after
		// PrepareForSleep(false) and clear the delayed LED resend repeats
		// (LED-09, ADR 0023, #340).
		signals := newSignalQueue()
		signals.arrived = scr.heard
		var conn *dbus.Conn
		var err error
		if w.connect != nil {
			conn, err = w.connect(ctx, addr)
		} else {
			conn, err = dbus.Connect(addr, dbus.WithContext(ctx), dbus.WithSignalHandler(signals))
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			scr.publish(mixer.ScreenUnknown)
			if !failed {
				w.log.Warn("cannot connect to the system bus; launchers are blocked and LEDs are not sent again after sleep, retrying",
					logattr.Error(logattr.ErrSystemBusUnreachable, err))
				failed = true
			} else {
				w.log.Debug("system bus still unreachable", logattr.Error(logattr.ErrSystemBusUnreachable, err),
					logattr.KeyRetryDelay, wait.Seconds())
			}
			if !scr.set(ctx, mixer.ScreenUnknown, reasonNoBus, "", nil) || !st.set(ctx, mixer.FrontUnknown, "", nil) {
				return ctx.Err()
			}
		} else {
			// A session is established once it has subscribed and completed its
			// first read of the state; only one that then stays up for
			// stableAfter resets the wait and re-enables the warning
			// (LAUNCH-13, ADR 0024; SVC-12, ADR 0029, #344).
			established := false
			var establishedAt time.Time
			markEstablished := func() {
				established = true
				establishedAt = now()
			}
			err = runSession(ctx, conn, signals, addr, scr, st, markEstablished)
			if conn != nil {
				_ = conn.Close()
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			scr.publish(mixer.ScreenUnknown)
			if established && now().Sub(establishedAt) >= w.stableAfter {
				wait = w.retryMin
				failed = false
			}
			if !failed {
				w.log.Warn("lost the connection to the system bus; reconnecting", logattr.Error(logattr.ErrSystemBusLost, err))
				failed = true
			} else {
				w.log.Debug("system bus connection lost again; reconnecting", logattr.Error(logattr.ErrSystemBusLost, err),
					logattr.KeyRetryDelay, wait.Seconds())
			}
			if !scr.set(ctx, mixer.ScreenUnknown, reasonBusLost, "", nil) || !st.set(ctx, mixer.FrontUnknown, "", nil) {
				return ctx.Err()
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-after(wait):
		}
		wait = min(wait*2, w.retryMax)
	}
}

// signalQueue is a dbus.SignalHandler that queues signals in exact arrival
// order without ever blocking godbus's reader goroutine (inWorker).
//
// godbus's default signal handler delivers non-blockingly to a channel and
// falls back to per-signal goroutines when the channel is full, which can
// reorder signals and pile up goroutines while session() is blocked in
// reread() or sending to the mixer. Appending directly under q.mu on inWorker
// keeps wire arrival order so a late PrepareForSleep(true) cannot follow its
// wake-up and cancel the delayed LED resend repeats (LED-09, ADR 0023, #340).
//
// It does not implement dbus.SignalRegistrar, so conn.Signal and
// conn.RemoveSignal must not be used on this connection.
type signalQueue struct {
	mu    sync.Mutex
	buf   []*dbus.Signal
	head  int
	ready chan struct{} // buffered 1; signaled whenever head < len(buf)
	// arrived, if set, gets every signal at once, also while the session is busy. It must
	// not block (OSD-09).
	arrived func(*dbus.Signal)
}

func newSignalQueue() *signalQueue {
	return &signalQueue{ready: make(chan struct{}, 1)}
}

// DeliverSignal implements dbus.SignalHandler.
func (q *signalQueue) DeliverSignal(_, _ string, sig *dbus.Signal) {
	if q.arrived != nil {
		q.arrived(sig)
	}
	q.mu.Lock()
	q.buf = append(q.buf, sig)
	select {
	case q.ready <- struct{}{}:
	default:
	}
	q.mu.Unlock()
}

// pop removes and returns the oldest queued signal, or (nil, false) if empty.
func (q *signalQueue) pop() (*dbus.Signal, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.head >= len(q.buf) {
		return nil, false
	}
	sig := q.buf[q.head]
	q.buf[q.head] = nil
	q.head++
	if q.head == len(q.buf) {
		q.buf = nil
		q.head = 0
	} else if q.head >= 64 && q.head*2 >= len(q.buf) {
		q.buf = append([]*dbus.Signal(nil), q.buf[q.head:]...)
		q.head = 0
	}
	if q.head < len(q.buf) {
		select {
		case q.ready <- struct{}{}:
		default:
		}
	}
	return sig, true
}

// session follows logind on one connection until it breaks or ctx ends: the
// sleep signal, the user's graphical session, and the session in front at
// the seat. onEstablished, if set, is called once the watcher has subscribed
// and completed its first read of the state; only a session that then stays up
// for stableAfter resets the reconnect wait (LAUNCH-13, ADR 0024; SVC-12,
// ADR 0029, #344).
func (w *Watcher) session(ctx context.Context, conn *dbus.Conn, signals *signalQueue, addr string, scr *screen, st *seat, onEstablished func()) error {
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(login1Name),
		dbus.WithMatchObjectPath(login1Path), dbus.WithMatchInterface(login1Iface),
		dbus.WithMatchMember(sleepSignal)); err != nil {
		return fmt.Errorf("subscribe to %s: %w", sleepSignal, err)
	}
	// Changes of the user's Display, of the session's LockedHint and Active,
	// and of the seat's ActiveSession (all emit changes). Subscribed before
	// reading, so none is missed.
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender(login1Name),
		dbus.WithMatchPathNamespace(login1Path), dbus.WithMatchInterface(propsIface),
		dbus.WithMatchMember("PropertiesChanged")); err != nil {
		return fmt.Errorf("subscribe to session changes: %w", err)
	}
	// logind starting (again): its objects are new, so everything is read again
	// (ADR 0024).
	if err := conn.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, login1Name)); err != nil {
		return fmt.Errorf("subscribe to logind starting: %w", err)
	}
	// A lost connection is noticed below only when this goroutine is not busy (OSD-09).
	// Wait for a started callback before returning, so it cannot mark the screen unknown
	// after a reconnect.
	doubtDone := make(chan struct{})
	stopDoubt := context.AfterFunc(conn.Context(), func() {
		defer close(doubtDone)
		scr.doubt()
	})
	defer func() {
		if !stopDoubt() {
			<-doubtDone
		}
	}()
	// Logged once subscribed: from here on, no wake-up is missed.
	w.log.Info("connected to the system bus", logattr.KeySessionBusAddress, addr)

	g := &graphical{w: w, conn: conn, ctx: ctx}
	var retry <-chan time.Time // the next read while a state is unreadable
	reread := func() bool {
		retry = nil
		if !g.update(scr) || !g.updateSeat(st) {
			return false
		}
		if scr.unreadable || st.unreadable {
			retry = time.After(w.unreadableRetry)
		}
		return true
	}
	if !reread() {
		return ctx.Err()
	}
	// Established: subscribed and the first read of the state has completed.
	if onEstablished != nil {
		onEstablished()
	}

	var resend <-chan time.Time // the next repeat of SystemResumed
	var next int                // index into w.resend of the repeat after that
	var resumedAt time.Time
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if conn.Context().Err() != nil {
			return errors.New("the system bus closed the connection")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-conn.Context().Done():
			return errors.New("the system bus closed the connection")
		case <-signals.ready:
			sig, ok := signals.pop()
			if !ok {
				continue
			}
			if sig.Name == "org.freedesktop.DBus.NameOwnerChanged" {
				// logind's objects may have changed; clear the cached session
				// path and ID too so concerns and scr.set never see stale ones
				// if the next read fails partway (LAUNCH-13, ADR 0024).
				g.reset()
				if !reread() {
					return ctx.Err()
				}
				continue
			}
			if g.concerns(sig) || touchesScreen(sig) {
				if !reread() {
					return ctx.Err()
				}
				continue
			}
			sleeping, ok := sleepState(sig)
			if !ok {
				continue
			}
			if sleeping {
				w.log.Debug("system going to sleep")
				resend = nil // a wake-up that was not over yet does not matter now
				continue
			}
			w.log.Info("system resumed; sending LEDs again")
			if !send(ctx, scr.out, mixer.SystemResumed{}) {
				return ctx.Err()
			}
			resumedAt, next, resend = time.Now(), 0, nil
			if len(w.resend) > 0 {
				resend = time.After(w.resend[0])
			}
		case <-retry:
			if !reread() {
				return ctx.Err()
			}
		case <-resend:
			// Each repeat is logged, so a log shows whether they ran when LEDs
			// come back late or not at all (LED-09, ADR 0023).
			w.log.Debug("LEDs sent again after waking up", logattr.KeySessionResend, next+1)
			if !send(ctx, scr.out, mixer.SystemResumed{}) {
				return ctx.Err()
			}
			resend = nil
			if next++; next < len(w.resend) {
				resend = time.After(time.Until(resumedAt.Add(w.resend[next])))
			}
		}
	}
}

// graphical finds the user's graphical session and reads its state.
type graphical struct {
	w    *Watcher
	conn *dbus.Conn
	ctx  context.Context

	user    dbus.ObjectPath // the user's object, "" until found
	session dbus.ObjectPath // the graphical session's object, "" if none
	id      string          // its id
	seat    dbus.ObjectPath // seat0's object, "" until found
}

// concerns reports whether a signal is a property change of the user, of
// their graphical session, or of the seat.
func (g *graphical) concerns(sig *dbus.Signal) bool {
	return sig.Name == propsIface+".PropertiesChanged" && sig.Path != "" &&
		(sig.Path == g.user || sig.Path == g.session || sig.Path == g.seat)
}

// update reads the screen state again and reports it. Launchers stay blocked
// whenever the state cannot be read (LAUNCH-13, ADR 0024). It returns false
// when ctx ends.
func (g *graphical) update(scr *screen) bool {
	before := g.id
	scr.reading()
	state, reason, err := g.read(func() { scr.publish(mixer.ScreenLocked) })
	scr.publish(state)
	if g.id != "" && g.id != before {
		g.w.log.Debug("graphical session found", logattr.KeySessionID, g.id)
	}
	return scr.set(g.ctx, state, reason, g.id, err)
}

// read finds the user's graphical session (the user's Display) and reads its
// LockedHint and Active. It calls locked as soon as LockedHint says so, because reading
// Active can take until the timeout (OSD-09).
func (g *graphical) read(locked func()) (mixer.ScreenState, string, error) {
	ctx, cancel := context.WithTimeout(g.ctx, callTimeout)
	defer cancel()
	if g.user == "" {
		var user dbus.ObjectPath
		err := g.conn.Object(login1Name, login1Path).CallWithContext(ctx, login1Iface+".GetUser", 0, g.w.uid).Store(&user)
		if errorName(err) == noSuchUser {
			g.forget()
			return mixer.ScreenUnknown, reasonNoSession, nil // no login session at all
		}
		if err != nil {
			return mixer.ScreenUnknown, reasonUnreadable, fmt.Errorf("find the user: %w", err)
		}
		g.user = user
	}
	var display struct {
		ID   string
		Path dbus.ObjectPath
	}
	if err := g.get(ctx, g.user, userIface, "Display", &display); err != nil {
		return mixer.ScreenUnknown, reasonUnreadable, fmt.Errorf("read the user's graphical session: %w", err)
	}
	if display.ID == "" || display.Path == "" || display.Path == "/" {
		g.forget()
		return mixer.ScreenUnknown, reasonNoSession, nil
	}
	g.session, g.id = display.Path, display.ID
	var hint, active bool
	if err := g.get(ctx, g.session, sessionIface, "LockedHint", &hint); err != nil {
		return mixer.ScreenUnknown, reasonUnreadable, fmt.Errorf("read LockedHint: %w", err)
	}
	if hint {
		locked()
	}
	if err := g.get(ctx, g.session, sessionIface, "Active", &active); err != nil {
		return mixer.ScreenUnknown, reasonUnreadable, fmt.Errorf("read Active: %w", err)
	}
	switch {
	case !active:
		return mixer.ScreenInactive, "", nil
	case hint:
		return mixer.ScreenLocked, "", nil
	}
	return mixer.ScreenUnlocked, "", nil
}

// forget drops the graphical session, keeping the user's object.
func (g *graphical) forget() { g.session, g.id = "", "" }

// reset drops every cached logind path and session ID on a logind restart so
// concerns and scr.set never act on stale objects if the next read fails
// partway (LAUNCH-13, ADR 0024).
func (g *graphical) reset() {
	g.user, g.seat = "", ""
	g.forget()
}

// updateSeat reads whose session is in front and reports it. It returns false
// when ctx ends.
func (g *graphical) updateSeat(st *seat) bool {
	front, id, err := g.readSeat()
	return st.set(g.ctx, front, id, err)
}

// readSeat finds seat0 and reads its ActiveSession, then that session's User
// and Class (SVC-08, SVC-10).
func (g *graphical) readSeat() (front mixer.SeatFront, id string, err error) {
	ctx, cancel := context.WithTimeout(g.ctx, callTimeout)
	defer cancel()
	if g.seat == "" {
		var seat dbus.ObjectPath
		err := g.conn.Object(login1Name, login1Path).CallWithContext(ctx, login1Iface+".GetSeat", 0, seatName).Store(&seat)
		if errorName(err) == noSuchSeat {
			return mixer.FrontNobody, "", nil // no seat, e.g. a server: nobody sits in front
		}
		if err != nil {
			return mixer.FrontUnknown, "", fmt.Errorf("find %s: %w", seatName, err)
		}
		g.seat = seat
	}
	var active struct {
		ID   string
		Path dbus.ObjectPath
	}
	if err := g.get(ctx, g.seat, seatIface, "ActiveSession", &active); err != nil {
		return mixer.FrontUnknown, "", fmt.Errorf("read the session in front: %w", err)
	}
	if active.ID == "" || active.Path == "" || active.Path == "/" {
		return mixer.FrontNobody, "", nil
	}
	var user struct {
		UID  uint32
		Path dbus.ObjectPath
	}
	if err := g.get(ctx, active.Path, sessionIface, "User", &user); err != nil {
		return mixer.FrontUnknown, active.ID, fmt.Errorf("read the user of the session in front: %w", err)
	}
	var class string
	if err := g.get(ctx, active.Path, sessionIface, "Class", &class); err != nil {
		return mixer.FrontUnknown, active.ID, fmt.Errorf("read the class of the session in front: %w", err)
	}
	switch {
	case user.UID == g.w.uid:
		// Any session of this user, graphical or not (e.g. startx), is theirs.
		return mixer.FrontThisUser, active.ID, nil
	case class == greeterClass:
		return mixer.FrontLoginScreen, active.ID, nil
	}
	return mixer.FrontOtherUser, active.ID, nil
}

// errorName returns the D-Bus error name of err, "" if it is none.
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

func (g *graphical) get(ctx context.Context, path dbus.ObjectPath, iface, prop string, v any) error {
	var variant dbus.Variant
	if err := g.conn.Object(login1Name, path).CallWithContext(ctx, propsIface+".Get", 0, iface, prop).Store(&variant); err != nil {
		return err
	}
	return variant.Store(v)
}

// screen remembers the last screen state reported, so that only changes are
// logged and sent, and tracks whether the last read failed so an unreadable
// outage warns once until recovery, matching seat (SVC-12, ADR 0029)
// (LAUNCH-13, ADR 0024).
type screen struct {
	log        *slog.Logger
	out        chan<- mixer.Event
	state      mixer.ScreenState // "" until the first report
	reason     string
	unreadable bool                    // the last read failed; warned once until it succeeds (LAUNCH-13, ADR 0024)
	onScreen   func(mixer.ScreenState) // see Watcher.onScreen

	mu     sync.Mutex // guards doubts, and keeps the calls of onScreen in order
	doubts bool       // something about the screen changed since the last read began
}

// touchesScreen reports whether sig can mean that the screen is not unlocked any more:
// another lock state, another session in front (the session's Active or the seat's
// ActiveSession, whichever is heard first), or logind starting again.
func touchesScreen(sig *dbus.Signal) bool {
	if sig.Name == "org.freedesktop.DBus.NameOwnerChanged" {
		return true
	}
	if sig.Name != propsIface+".PropertiesChanged" || len(sig.Body) != 3 {
		return false
	}
	changed, _ := sig.Body[1].(map[string]dbus.Variant)
	invalidated, _ := sig.Body[2].([]string)
	for _, prop := range []string{"LockedHint", "Active", "Display", "ActiveSession"} {
		if _, ok := changed[prop]; ok || slices.Contains(invalidated, prop) {
			return true
		}
	}
	return false
}

// heard gets every signal when it arrives, on godbus's reader goroutine. From then until
// the next read, which the same signal causes, the display does not take the screen for
// unlocked: the session can still be busy with an earlier read, a log or a full event
// queue (OSD-09, ADR 0052). Launchers follow the read alone (LAUNCH-13).
func (s *screen) heard(sig *dbus.Signal) {
	if touchesScreen(sig) {
		s.doubt()
	}
}

func (s *screen) doubt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doubts = true
	if s.onScreen != nil {
		s.onScreen(mixer.ScreenUnknown)
	}
}

// reading says that a read begins: it knows about everything heard before.
func (s *screen) reading() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doubts = false
}

// publish hands a state to the display. Call it as soon as the state is known: a log
// that hangs, or a full event queue, must not keep a name on a locked screen (OSD-09).
// An "unlocked" that something has overtaken is left out: the next read decides.
func (s *screen) publish(state mixer.ScreenState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.onScreen != nil && (state != mixer.ScreenUnlocked || !s.doubts) {
		s.onScreen(state)
	}
}

// set logs and sends a new state, which publish has already handed on; err is why it
// could not be read. Launchers stay blocked (fail closed) whenever the state is
// unreadable, while the warning is logged once per outage until a read succeeds,
// matching seat (SVC-12, ADR 0029) (LAUNCH-13, ADR 0024). It returns false when ctx
// ends.
func (s *screen) set(ctx context.Context, state mixer.ScreenState, reason, id string, err error) bool {
	if err != nil && !s.unreadable {
		s.log.Warn("cannot read the screen lock state; launchers are blocked",
			logattr.Error(logattr.ErrScreenUnreadable, err))
	}
	s.unreadable = err != nil
	if state == s.state && reason == s.reason {
		return true
	}
	s.state, s.reason = state, reason
	switch {
	case state == mixer.ScreenUnlocked:
		s.log.Info("launchers allowed: the screen is unlocked", logattr.KeySessionID, id)
	case reason != "":
		s.log.Info("launchers blocked: the screen is not known to be unlocked",
			logattr.KeyScreenState, string(state), logattr.KeyScreenReason, reason)
	default:
		s.log.Info("launchers blocked: the screen is not known to be unlocked", logattr.KeyScreenState, string(state))
	}
	return send(ctx, s.out, mixer.ScreenChanged{State: state})
}

// seat remembers whose session was last reported in front, so that only
// changes are logged and sent.
type seat struct {
	log        *slog.Logger
	out        chan<- mixer.Event
	front      mixer.SeatFront // "" until the first report
	id         string
	unreadable bool // the last read failed; warned once until it succeeds
}

// set reports who is in front; err is why it could not be read. It returns
// false when ctx ends.
func (s *seat) set(ctx context.Context, front mixer.SeatFront, id string, err error) bool {
	if err != nil && !s.unreadable {
		s.log.Warn("cannot read who is in front; holding the controller as before",
			logattr.Error(logattr.ErrSeatUnreadable, err))
	}
	s.unreadable = err != nil
	if front == s.front && id == s.id {
		return true
	}
	s.front, s.id = front, id
	s.log.Debug("session in front changed", logattr.KeySeatFront, string(front), logattr.KeySessionID, id)
	return send(ctx, s.out, mixer.SeatChanged{Front: front, SessionID: id})
}

// sleepState reads a PrepareForSleep signal: true before sleep, false after
// waking up. ok is false for any other signal.
func sleepState(sig *dbus.Signal) (sleeping, ok bool) {
	if sig.Name != login1Iface+"."+sleepSignal || sig.Path != login1Path || len(sig.Body) != 1 {
		return false, false
	}
	sleeping, ok = sig.Body[0].(bool)
	return sleeping, ok
}

func send(ctx context.Context, out chan<- mixer.Event, ev mixer.Event) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}
