package desktop

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

// The on-screen display on the session bus: a client of org.freedesktop.Notifications on
// the shared connection (DESK-01, ADR 0052).
//
// One goroutine per connection repeats: choose one command from the state, prepare the
// call, check the command once more, send. It never waits for an answer.
//
// Answers and signals go right into the state, in the order in which the bus sent them
// (OSD-19). godbus reads the connection on one goroutine; that one calls incoming for
// an answer and DeliverSignal for a signal before it reads the next message. So there
// is no queue to bound, and nothing that has arrived is unknown to the next check.
//
//	bus sends:   answer 7 │ closed 7      │ answer 8
//	             incoming   DeliverSignal   incoming   ──► osdState

const (
	notificationsName = "org.freedesktop.Notifications"
	notificationsPath = dbus.ObjectPath("/org/freedesktop/Notifications")

	// osdFindRetry is the wait before asking again when the bus refused to subscribe or
	// to say who the service is.
	osdFindRetry = 30 * time.Second

	urgencyCritical = byte(2)
	expireNever     = int32(0)
	expireDefault   = int32(-1) // the service decides
)

// osdMatches are the signals to subscribe to.
var osdMatches = [...]string{
	"type='signal',sender='" + busName + "',interface='" + busName + "',member='NameOwnerChanged',arg0='" + notificationsName + "'",
	"type='signal',sender='" + notificationsName + "',interface='" + notificationsName + "',member='NotificationClosed',path='" +
		string(notificationsPath) + "'",
}

// osdCall is a call on its way.
type osdCall struct {
	msg    *dbus.Message
	ctx    context.Context
	cancel context.CancelFunc
	// answer takes in the answer; o.mu is held. nil = the answer changes nothing.
	answer func(st *osdState, msg *dbus.Message, now time.Time)

	notify callID      // for a Notify, once it starts
	late   *time.Timer // logs that there is no answer
}

func (c *osdCall) end() {
	c.cancel()
	if c.late != nil {
		c.late.Stop()
	}
}

// osdSession is the on-screen display on one connection, and that connection's
// dbus.SignalHandler.
type osdSession struct {
	o    *OSD
	next dbus.SignalHandler // for all other signals
	conn *dbus.Conn         // set by start

	// Guarded by o.mu.
	ended   bool
	sending *osdCall            // given to godbus, which has not numbered it yet
	calls   map[uint32]*osdCall // whose answer matters, by serial
	serial  uint32              // the last one given out

	// Finding the service.
	matched [len(osdMatches)]bool // subscribed; once per connection
	asking  int                   // answers to come
	refused bool                  // one of them was an error
	owner   string                // the service, by the bus's answer
	askAt   time.Time             // not before, after a refusal
}

// OSD returns the on-screen display on this connection to the session bus. Without a
// call before Run, nothing of it goes over the bus.
func (b *Bus) OSD() *OSD {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.osd == nil {
		b.osd = newOSD(b.log)
	}
	return b.osd
}

// osdSession returns the session for a new connection, or nil if nobody uses the
// display.
func (b *Bus) osdSession(next dbus.SignalHandler) *osdSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.osd == nil {
		return nil
	}
	return &osdSession{o: b.osd, next: next, calls: map[uint32]*osdCall{}}
}

// options are what the connection needs for the display.
func (s *osdSession) options() []dbus.ConnOption {
	return []dbus.ConnOption{
		dbus.WithSignalHandler(s),
		dbus.WithIncomingInterceptor(s.incoming),
		dbus.WithOutgoingInterceptor(s.outgoing),
		dbus.WithSerialGenerator(s),
	}
}

// GetSerial implements dbus.SerialGenerator. It numbers all messages of the connection.
// godbus's own generator remembers each number until its answer comes, so a service that
// never answers would make it grow without end. A number comes back after 2³² messages,
// but not while the display waits for its answer; the media players' calls have a time
// limit.
func (s *osdSession) GetSerial() uint32 {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	for {
		s.serial++
		if s.serial != 0 && s.calls[s.serial] == nil { // 0 is not allowed
			return s.serial
		}
	}
}

// RetireSerial implements dbus.SerialGenerator.
func (s *osdSession) RetireSerial(uint32) {}

// start runs the session on conn, until ctx or the connection ends. stopped is closed
// after that.
func (s *osdSession) start(ctx context.Context, conn *dbus.Conn) (stopped <-chan struct{}) {
	s.conn = conn
	s.o.mu.Lock()
	s.o.session = s
	s.o.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.run(ctx)
	}()
	return done
}

// run shows things. Nothing it does ends the connection: a failure here never reaches
// the media players.
func (s *osdSession) run(ctx context.Context) {
	defer s.end()
	for ctx.Err() == nil && s.conn.Context().Err() == nil {
		cmd, todo, wait := s.choose()
		switch todo {
		case osdFind:
			s.find()
		case osdSend:
			c := s.prepare(cmd)
			if s.o.beforeCall != nil {
				s.o.beforeCall()
			}
			if !s.starts(cmd, c) {
				c.end()
				continue
			}
			// Nothing may stand between the check and this call (OSD-17, OSD-28).
			s.conn.SendWithContext(c.ctx, c.msg, nil)
			if cmd.close {
				c.end() // no answer to wait for
			}
		case osdNothing:
			s.sleep(ctx, wait)
		}
	}
}

type osdTodo int

const (
	osdNothing osdTodo = iota
	osdFind
	osdSend
)

// choose returns what to do now, or when to look again.
func (s *osdSession) choose() (cmd osdCommand, todo osdTodo, wait time.Time) {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	now := time.Now()
	if !s.o.state.connected {
		if s.asking > 0 {
			return cmd, osdNothing, wait // an answer wakes the session
		}
		if now.Before(s.askAt) {
			return cmd, osdNothing, s.askAt
		}
		return cmd, osdFind, wait
	}
	if cmd, ok := s.o.state.next(now); ok {
		return cmd, osdSend, wait
	}
	s.o.settle()
	return cmd, osdNothing, s.o.state.retry(now)
}

// sleep waits until there is something new, at most until at, if that is set.
func (s *osdSession) sleep(ctx context.Context, at time.Time) {
	var due <-chan time.Time // never
	if !at.IsZero() {
		timer := time.NewTimer(time.Until(at))
		defer timer.Stop()
		due = timer.C
	}
	select {
	case <-ctx.Done():
	case <-s.conn.Context().Done():
	case <-s.o.wake:
	case <-due:
	}
}

// end forgets the connection. What arrived before is in the state already, such as the
// user closing a warning.
func (s *osdSession) end() {
	s.o.mu.Lock()
	defer s.o.unlock()
	s.ended = true
	for _, c := range s.calls {
		c.end()
	}
	if s.sending != nil {
		s.sending.end()
	}
	s.calls, s.sending = nil, nil
	s.o.session = nil
	s.o.state.disconnect(time.Now())
	s.o.settle()
}

// newCall prepares a method call completely, so that sending it takes no more work.
func newCall(ctx context.Context, cancel context.CancelFunc, dest string, path dbus.ObjectPath, iface, member string,
	flags dbus.Flags, args ...any,
) *osdCall {
	return &osdCall{ctx: ctx, cancel: cancel, msg: &dbus.Message{
		Type: dbus.TypeMethodCall, Flags: flags, Body: args,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldDestination: dbus.MakeVariant(dest),
			dbus.FieldPath:        dbus.MakeVariant(path),
			dbus.FieldInterface:   dbus.MakeVariant(iface),
			dbus.FieldMember:      dbus.MakeVariant(member),
			dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(args...)),
		},
	}}
}

// find subscribes, once per connection, and then asks who the service is. The bus
// answers in this order, so no change of the owner is missed. There is no time limit: a
// bus that answers late is still the right one to ask, and one that never answers shows
// nothing anyway.
func (s *osdSession) find() {
	ask := func(member, arg string, answer func(*dbus.Message) (ok bool)) *osdCall {
		ctx, cancel := context.WithCancel(s.conn.Context())
		c := newCall(ctx, cancel, busName, "/org/freedesktop/DBus", busName, member, 0, arg)
		c.answer = func(st *osdState, msg *dbus.Message, now time.Time) {
			s.refused = !answer(msg) || s.refused
			s.asking--
			if s.asking == 0 {
				s.found(st, now)
			}
		}
		return c
	}
	var calls []*osdCall
	s.o.mu.Lock()
	for i, match := range osdMatches {
		if !s.matched[i] {
			calls = append(calls, ask("AddMatch", match, func(msg *dbus.Message) bool {
				s.matched[i] = msg.Type == dbus.TypeMethodReply
				return s.matched[i]
			}))
		}
	}
	calls = append(calls, ask("GetNameOwner", notificationsName, func(msg *dbus.Message) (ok bool) {
		s.owner, ok = answerOf[string](msg)
		return ok || errorOf(msg) == "org.freedesktop.DBus.Error.NameHasNoOwner"
	}))
	s.asking, s.refused = len(calls), false
	s.o.mu.Unlock()
	for _, c := range calls {
		s.o.mu.Lock()
		s.sending = c
		s.o.mu.Unlock()
		s.conn.SendWithContext(c.ctx, c.msg, nil)
		s.o.mu.Lock()
		if s.sending == c {
			s.sending = nil
			c.end()
		}
		s.o.mu.Unlock()
	}
}

// found takes in that all of find's answers are there. o.mu is held.
func (s *osdSession) found(st *osdState, now time.Time) {
	if s.refused {
		s.askAt = now.Add(osdFindRetry)
		st.record(recordNotFound())
		return
	}
	st.connect(s.owner, now)
}

// prepare makes the call for cmd.
func (s *osdSession) prepare(cmd osdCommand) *osdCall {
	ctx, cancel := context.WithCancel(s.conn.Context())
	if cmd.close { // the service reports what it closes, so an answer would tell nothing new
		return newCall(ctx, cancel, cmd.owner, notificationsPath, notificationsName, "CloseNotification",
			dbus.FlagNoAutoStart|dbus.FlagNoReplyExpected, cmd.id)
	}
	// Only a Notify while there is no service may start one (OSD-18, the exception to
	// DESK-03).
	dest, flags := cmd.owner, dbus.FlagNoAutoStart
	if dest == "" {
		dest, flags = notificationsName, 0
	}
	hints, expire := map[string]dbus.Variant{}, expireDefault
	if cmd.content.event == OSDVolume {
		hints["value"] = dbus.MakeVariant(int32(cmd.content.percent)) // dunst reads only an INT32
	}
	if cmd.box == audioBox {
		hints["urgency"], expire = dbus.MakeVariant(urgencyCritical), expireNever
	}
	c := newCall(ctx, cancel, dest, notificationsPath, notificationsName, "Notify", flags,
		"Apptrol", cmd.id, "", cmd.content.text, "", []string{}, hints, expire)
	c.answer = func(st *osdState, msg *dbus.Message, now time.Time) {
		if msg.Type == dbus.TypeError {
			st.failed(c.notify, osdError(errorOf(msg)), now)
			return
		}
		id, _ := answerOf[uint32](msg) // 0 = no id
		st.answered(c.notify, id, now)
	}
	return c
}

// starts checks once more that cmd fits everything that is known, and notes that c goes
// out for it. A lock, a live reading or a quit after this check finds a call that has
// started, an accepted limit of ADR 0052.
func (s *osdSession) starts(cmd osdCommand, c *osdCall) bool {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	now := time.Now()
	if again, ok := s.o.state.next(now); !ok || again != cmd {
		return false
	}
	c.notify = s.o.state.start(cmd, now)
	if !cmd.close {
		s.sending = c
		// Not left to this goroutine: it may hang in a write by then (OSD-19).
		c.late = time.AfterFunc(callTimeout, func() { s.o.update(func(*osdState, time.Time) {}) })
	}
	return true
}

// outgoing sees each message of the connection right before it is written, when it has
// its serial.
func (s *osdSession) outgoing(msg *dbus.Message) {
	s.o.mu.Lock()
	defer s.o.mu.Unlock()
	c := s.sending
	if c == nil || c.msg != msg {
		return
	}
	s.sending = nil
	if c.notify == 0 || s.o.state.expects(c.notify) {
		s.calls[msg.Serial()] = c
		return
	}
	c.end()
}

// incoming sees each message to the connection, on godbus's reading goroutine.
func (s *osdSession) incoming(msg *dbus.Message) {
	if msg.Type != dbus.TypeMethodReply && msg.Type != dbus.TypeError {
		return
	}
	serial, _ := msg.Headers[dbus.FieldReplySerial].Value().(uint32)
	s.o.mu.Lock()
	c := s.calls[serial]
	if c == nil || !s.genuine(c, msg) { // a media player's, or the answer is still to come
		s.o.mu.Unlock()
		return
	}
	delete(s.calls, serial)
	s.o.mu.Unlock()
	s.update(func(st *osdState, now time.Time) { c.answer(st, msg, now) })
	c.end()
}

// genuine reports whether msg comes from the one that c went to: anybody on the bus can
// send an answer. For the service, the bus itself sends errors, such as that it is gone.
// A former service's answer means nothing any more (OSD-18). Only who gets a call to the
// well-known name is not known beforehand. o.mu is held.
func (s *osdSession) genuine(c *osdCall, msg *dbus.Message) bool {
	from, _ := msg.Headers[dbus.FieldSender].Value().(string)
	if from == busName {
		return c.notify == 0 || msg.Type == dbus.TypeError
	}
	to := c.msg.Headers[dbus.FieldDestination].Value()
	return c.notify != 0 && from != "" && from == s.o.state.owner && (to == from || to == notificationsName)
}

// update is OSD.update for what the bus sent. After the end of the session it does
// nothing.
func (s *osdSession) update(take func(*osdState, time.Time)) {
	s.o.update(func(st *osdState, now time.Time) {
		if !s.ended {
			take(st, now)
		}
	})
}

// prune gives up the calls whose answer does not matter any more, as the service has
// changed since. o.mu is held.
func (s *osdSession) prune() {
	for serial, c := range s.calls {
		if c.notify != 0 && !s.o.state.expects(c.notify) {
			c.end()
			delete(s.calls, serial)
		}
	}
}

// answerOf returns the one value of an answer, if it has exactly the type T: dbus.Store
// would convert others (OSD-18).
func answerOf[T any](msg *dbus.Message) (value T, ok bool) {
	if msg.Type == dbus.TypeMethodReply && len(msg.Body) == 1 {
		value, ok = msg.Body[0].(T)
	}
	return value, ok
}

// errorOf returns the name of an error answer, or "".
func errorOf(msg *dbus.Message) string {
	name, _ := msg.Headers[dbus.FieldErrorName].Value().(string)
	return name
}

// DeliverSignal implements dbus.SignalHandler. It takes the display's signals and passes
// all others on.
//
// A client can send Apptrol a copy of the bus's own signals, whatever the match rules
// say, so their sender is checked. A value of a wrong type is ignored (OSD-18).
func (s *osdSession) DeliverSignal(iface, member string, sig *dbus.Signal) {
	switch {
	case sig.Name == busName+".NameOwnerChanged" && len(sig.Body) == 3 && sig.Body[0] == notificationsName:
		if owner, ok := sig.Body[2].(string); ok && sig.Sender == busName {
			s.update(func(st *osdState, now time.Time) {
				if st.connected { // otherwise the answer to find has it already
					st.setOwner(owner, now)
				}
			})
		}
	case sig.Name == notificationsName+".NotificationClosed":
		if sig.Path != notificationsPath || len(sig.Body) != 2 {
			return
		}
		id, ok := sig.Body[0].(uint32)
		reason, ok2 := sig.Body[1].(uint32)
		if ok && ok2 {
			s.update(func(st *osdState, _ time.Time) { st.closed(sig.Sender, id, closeReason(reason)) })
		}
	default:
		s.next.DeliverSignal(iface, member, sig)
	}
}
