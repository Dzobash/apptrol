package desktop

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// The far end of the on-screen display's connection, for tests without a real bus: the
// test decides in which order answers and signals come. All run in a synctest bubble:
// time passes only while everything waits, and synctest.Wait shows when all that was
// sent is handled (QA-11).

const (
	serviceA = ":1.1"
	serviceB = ":1.2"
	stranger = ":1.99" // on the bus, but never the service
	noneErr  = "org.freedesktop.DBus.Error.ServiceUnknown"
)

// osdBus is the bus's end. It answers what is asked of the bus itself; the calls to the
// notification service wait for the test.
type osdBus struct {
	t    *testing.T
	pipe net.Conn
	send *dbus.Conn // the bus's messages to Apptrol

	mu     sync.Mutex
	owner  string          // of the service's name; "" = none
	silent bool            // answers nothing
	refuse int             // so many GetNameOwner calls get an error
	before []*dbus.Signal  // sent before the answer to GetNameOwner
	held   chan struct{}   // it reads one more message, then none until this is closed
	asked  map[string]int  // calls to the bus, by member
	kept   []*dbus.Message // calls to the bus while silent
	calls  []*dbus.Message // calls to the service
}

func (b *osdBus) serve() {
	r, err := serveAuth(b.pipe)
	if err != nil {
		return
	}
	for {
		b.mu.Lock()
		held := b.held
		b.mu.Unlock()
		if held != nil {
			<-held
		}
		msg, err := dbus.DecodeMessage(r)
		if err != nil {
			return
		}
		b.mu.Lock()
		if msg.Headers[dbus.FieldDestination].Value() != busName {
			b.calls = append(b.calls, msg)
			b.mu.Unlock()
			continue
		}
		b.asked[msg.Headers[dbus.FieldMember].Value().(string)]++
		if b.silent {
			b.kept = append(b.kept, msg)
			b.mu.Unlock()
			continue
		}
		b.mu.Unlock()
		b.answerAsBus(msg)
	}
}

func (b *osdBus) answerAsBus(msg *dbus.Message) {
	if msg.Headers[dbus.FieldMember].Value() != "GetNameOwner" {
		b.reply(msg)
		return
	}
	b.mu.Lock()
	owner, before, refuse := b.owner, b.before, b.refuse > 0
	b.refuse--
	b.mu.Unlock()
	for _, sig := range before {
		b.signal(sig)
	}
	switch {
	case refuse:
		b.fail(msg, "org.freedesktop.DBus.Error.Failed")
	case owner == "":
		b.fail(msg, noOwner)
	default:
		b.reply(msg, owner)
	}
}

func (b *osdBus) set(change func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change()
}

func (b *osdBus) signal(sig *dbus.Signal) { b.send.Send(signalMessage(sig), nil) }

// reply answers call as the one it was sent to.
func (b *osdBus) reply(call *dbus.Message, body ...any) {
	b.replyFrom(b.callee(call), call, body...)
}

// callee is who has got the call; the bus never names a sender by the well-known name.
func (b *osdBus) callee(call *dbus.Message) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if to := call.Headers[dbus.FieldDestination].Value().(string); to != notificationsName {
		return to
	}
	return b.owner
}

func (b *osdBus) replyFrom(from string, call *dbus.Message, body ...any) {
	b.send.Send(&dbus.Message{Type: dbus.TypeMethodReply, Body: body, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldSender:      dbus.MakeVariant(from),
		dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
		dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf(body...)),
	}}, nil)
}

// fail answers with an error: one of D-Bus's own comes from the bus, any other from the
// one that the call was sent to.
func (b *osdBus) fail(call *dbus.Message, name string) {
	from := b.callee(call)
	if strings.HasPrefix(name, busName+".") {
		from = busName
	}
	b.failFrom(from, call, name)
}

func (b *osdBus) failFrom(from string, call *dbus.Message, name string) {
	b.send.Send(&dbus.Message{Type: dbus.TypeError, Body: []any{"private text"}, Headers: map[dbus.HeaderField]dbus.Variant{
		dbus.FieldSender:      dbus.MakeVariant(from),
		dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
		dbus.FieldErrorName:   dbus.MakeVariant(name),
		dbus.FieldSignature:   dbus.MakeVariant(dbus.SignatureOf("")),
	}}, nil)
}

// setOwner gives the service's name to another connection, as the bus does.
func (b *osdBus) setOwner(owner string) {
	b.mu.Lock()
	old := b.owner
	b.owner = owner
	b.mu.Unlock()
	b.signal(ownerSignal(notificationsName, old, owner))
}

func (b *osdBus) closed(from string, id uint32, reason closeReason) {
	b.signal(&dbus.Signal{Sender: from, Path: notificationsPath, Name: notificationsName + ".NotificationClosed",
		Body: []any{id, uint32(reason)}})
}

// osdSeen is a call to the service in readable form.
type osdSeen struct {
	To       string // a unique name, or the well-known one
	Start    bool   // the call may start a service
	Close    uint32 // a CloseNotification of this id; the rest is a Notify's
	Replaces uint32
	Summary  string
	Value    any // the `value` hint
	Urgency  any
	Expire   int32
}

func readCall(t *testing.T, msg *dbus.Message) osdSeen {
	t.Helper()
	c := osdSeen{To: msg.Headers[dbus.FieldDestination].Value().(string), Start: msg.Flags&dbus.FlagNoAutoStart == 0}
	if msg.Headers[dbus.FieldMember].Value() == "CloseNotification" {
		c.Close = msg.Body[0].(uint32)
		if msg.Flags&dbus.FlagNoReplyExpected == 0 {
			t.Error("a close that asks for an answer: godbus would keep it until that comes")
		}
		return c
	}
	hints := msg.Body[6].(map[string]dbus.Variant)
	c.Replaces, c.Summary, c.Expire = msg.Body[1].(uint32), msg.Body[3].(string), msg.Body[7].(int32)
	c.Value, c.Urgency = hints["value"].Value(), hints["urgency"].Value()
	if msg.Body[0] != "Apptrol" || msg.Body[2] != "" || msg.Body[4] != "" || len(msg.Body[5].([]string)) != 0 {
		t.Errorf("Notify%v: want app Apptrol without icon, body and actions", msg.Body)
	}
	if got := dbus.SignatureOf(msg.Body...).String(); got != "susssasa{sv}i" {
		t.Errorf("Notify has signature %s", got)
	}
	return c
}

// received waits until Apptrol has nothing more to do, and returns its calls to the
// service since the last time.
func (b *osdBus) received() []*dbus.Message {
	synctest.Wait()
	b.mu.Lock()
	defer b.mu.Unlock()
	calls := b.calls
	b.calls = nil
	return calls
}

// expect checks Apptrol's next calls to the service and returns them.
func (b *osdBus) expect(want ...osdSeen) []*dbus.Message {
	b.t.Helper()
	calls := b.received()
	var seen []osdSeen
	for _, msg := range calls {
		seen = append(seen, readCall(b.t, msg))
	}
	if !reflect.DeepEqual(seen, want) {
		b.t.Fatalf("calls\n got  %+v\n want %+v", seen, want)
	}
	return calls
}

func levelCall(to string, replaces uint32, summary string, percent int) osdSeen {
	return osdSeen{To: to, Replaces: replaces, Summary: summary, Value: int32(percent), Expire: -1}
}

func textCall(to string, replaces uint32, summary string) osdSeen {
	return osdSeen{To: to, Replaces: replaces, Summary: summary, Expire: -1}
}

func audioCall(to string) osdSeen {
	return osdSeen{To: to, Summary: audioWarningText, Urgency: byte(2)}
}

func ledCall(to string) osdSeen { return textCall(to, 0, ledWarningText) }

func closeCall(to string, id uint32) osdSeen { return osdSeen{To: to, Close: id} }

// starting is a Notify that may start a service.
func starting(c osdSeen) osdSeen {
	c.To, c.Start = notificationsName, true
	return c
}

// osdHarness is a display on one bus after the other.
type osdHarness struct {
	*osdBus
	b   *Bus
	o   *OSD
	log *osdLog

	conn     *dbus.Conn // Apptrol's end
	stop     context.CancelFunc
	stopped  <-chan struct{}
	stopping sync.Once

	// When a call is prepared, right before the last check, the session waits while gate
	// is set, until resume gets a value.
	gateMu  sync.Mutex
	gate    bool
	waiting bool
	resume  chan struct{}
}

// osdLog can be slow: a write waits while held is set.
type osdLog struct {
	syncBuffer
	heldMu sync.Mutex
	held   chan struct{}
}

func (l *osdLog) hold(ch chan struct{}) {
	l.heldMu.Lock()
	defer l.heldMu.Unlock()
	l.held = ch
}

func (l *osdLog) Write(p []byte) (int, error) {
	l.heldMu.Lock()
	held := l.held
	l.heldMu.Unlock()
	if held != nil {
		<-held
	}
	return l.syncBuffer.Write(p)
}

func newOSDHarness(t *testing.T) *osdHarness {
	h := &osdHarness{log: &osdLog{}, resume: make(chan struct{})}
	h.b = New(slog.New(slog.NewTextHandler(io.Writer(h.log), &slog.HandlerOptions{Level: slog.LevelDebug})), "")
	h.o = h.b.OSD()
	h.o.beforeCall = func() {
		h.gateMu.Lock()
		h.waiting = h.gate
		wait := h.waiting
		h.gateMu.Unlock()
		if wait {
			<-h.resume
		}
	}
	t.Cleanup(func() {
		if h.osdBus != nil {
			h.disconnect()
		}
	})
	return h
}

// connect starts a session on a new bus, as Bus.Run does for each connection.
func (h *osdHarness) connect(t *testing.T, owner string, prepare ...func(*osdBus)) {
	t.Helper()
	near, far := net.Pipe()
	bus := &osdBus{t: t, owner: owner, pipe: far, asked: map[string]int{}}
	for _, p := range prepare {
		p(bus)
	}
	var err error
	s := h.b.osdSession(newSignalQueue())
	if h.conn, err = dbus.NewConn(near, s.options()...); err != nil {
		t.Fatal(err)
	}
	if bus.send, err = dbus.NewConn(far); err != nil {
		t.Fatal(err)
	}
	go bus.serve()
	if err := h.conn.Auth([]dbus.Auth{dbus.AuthExternal("0")}); err != nil {
		t.Fatal(err)
	}
	h.osdBus, h.stopping = bus, sync.Once{}
	ctx, cancel := context.WithCancel(context.Background())
	h.stop, h.stopped = cancel, s.start(ctx, h.conn)
	synctest.Wait()
}

// disconnect ends the connection from the bus's side.
func (h *osdHarness) disconnect() {
	h.stopping.Do(func() {
		_ = h.pipe.Close()
		_ = h.send.Close()
		h.setGate(false)
		<-h.stopped
		h.stop()
		_ = h.conn.Close()
	})
}

// setGate stops the session before its next call, or lets it go on.
func (h *osdHarness) setGate(on bool) {
	h.gateMu.Lock()
	h.gate = on
	waiting := h.waiting && !on
	if waiting {
		h.waiting = false
	}
	h.gateMu.Unlock()
	if waiting {
		h.resume <- struct{}{}
	}
}

// between stops the session after it has chosen a command, runs do, and lets it go on
// once everything of that has arrived.
func (h *osdHarness) between(choose, do func()) {
	h.t.Helper()
	h.setGate(true)
	choose()
	synctest.Wait()
	h.gateMu.Lock()
	waiting := h.waiting
	h.gateMu.Unlock()
	if !waiting {
		h.t.Fatal("no command was chosen")
	}
	do()
	synctest.Wait()
	h.setGate(false)
}

// stall lets the bus stop reading, with the session in a write. The returned function
// lets it go on.
func (h *osdHarness) stall(write func()) (resume func()) {
	synctest.Wait()
	held := make(chan struct{})
	h.set(func() { h.held = held })
	// The bus waits in a read already, so one more message still gets through.
	h.b.conn = h.conn
	_ = h.b.Apply(mixer.PlayerCommand{BusName: "org.mpris.MediaPlayer2.example", Command: "Play"})
	h.b.conn = nil
	synctest.Wait()
	write()
	synctest.Wait()
	return func() {
		h.set(func() { h.held = nil; h.calls = slices.DeleteFunc(h.calls, isPlay) })
		close(held)
		synctest.Wait()
		h.set(func() { h.calls = slices.DeleteFunc(h.calls, isPlay) })
	}
}

func isPlay(msg *dbus.Message) bool { return msg.Headers[dbus.FieldMember].Value() == "Play" }

// logged counts the records that contain all parts.
func (h *osdHarness) logged(parts ...string) int {
	n := 0
	for line := range strings.Lines(h.log.String()) {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			n++
		}
	}
	return n
}

func appLevel(percent int) OSDFeedback { return level("App", percent) }

func level(target string, percent int) OSDFeedback {
	return OSDFeedback{Target: target, Event: OSDVolume, Percent: percent,
		Named: fmt.Sprintf("%s: %d %%", target, percent), Generic: fmt.Sprintf("Volume: %d %%", percent)}
}

func micMuted() OSDFeedback {
	return OSDFeedback{Target: "Mic", Event: OSDMute, Named: "Mic: muted", Generic: "muted", Muted: true}
}

// osdTest runs a test with a service that owns its name and an unlocked screen.
func osdTest(t *testing.T, test func(t *testing.T, h *osdHarness)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		h := newOSDHarness(t)
		h.o.SetScreen(mixer.ScreenUnlocked)
		h.connect(t, serviceA)
		test(t, h)
	})
}
