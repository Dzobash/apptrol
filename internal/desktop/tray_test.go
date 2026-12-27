package desktop

import (
	"context"
	"encoding/xml"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// Unit tests of the tray item on the fake bus (fakeBus), where the order of
// the bus's messages is fixed by the test. The tests on a real private bus are
// in tray_integration_test.go (ADR 0053 §8).

var (
	trayRunning = TrayStatus{Level: TrayOK, Title: "Apptrol", Text: "Running", Reason: "none"}
	trayMissing = TrayStatus{Level: TrayWarning, Title: "Apptrol: Controller not connected",
		Text: "Controller not connected", Reason: "controller_missing"}
	trayOutage = TrayStatus{Level: TrayProblem, Title: "Apptrol: Audio server not reachable",
		Text: "Audio server not reachable\nController not connected", Reason: "audio_outage"}
)

// The watchers' unique names on the fake bus.
const (
	watcherA = ":1.5"
	watcherB = ":1.6"

	askForWatcher = "GetNameOwner " + watcherName
	registerWithA = "RegisterStatusNotifierItem " + watcherA
	registerWithB = "RegisterStatusNotifierItem " + watcherB
)

// newFakeTray returns a tray on a fake bus as cfg says, with st set and calls
// that wait for the test, not for a clock (QA-11).
func newFakeTray(t *testing.T, cfg fakeConfig, st TrayStatus) (*tray, *fake, *syncBuffer) {
	return newFakeTrayIn(t.Context(), t, cfg, st)
}

// newFakeTrayIn is newFakeTray with the tray's own context, for tests that
// end the session themselves.
func newFakeTrayIn(ctx context.Context, t *testing.T, cfg fakeConfig, st TrayStatus) (*tray, *fake, *syncBuffer) {
	t.Helper()
	log := &syncBuffer{}
	f := fakeBus(t, cfg)
	b := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "")
	b.startSession(f.conn)
	b.SetTray(st)
	tr := newTray(ctx, b, f.conn, f.queue)
	tr.withTimeout = noTimeout
	t.Cleanup(tr.dropRegistration)
	return tr, f, log
}

// expectCall waits for the next message the fake bus sees from Apptrol.
func expectCall(t *testing.T, f *fake, want string) {
	t.Helper()
	select {
	case got := <-f.calls:
		if got != want {
			t.Fatalf("next message = %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no message, want %q", want)
	}
}

// expectNoAutoStart requires that the call the fake bus saw, named as
// expectCall names it, was made with NO_AUTO_START, so an unowned or exiting
// watcher is never activated (TRAY-05, DESK-03).
func expectNoAutoStart(t *testing.T, f *fake, call string) {
	t.Helper()
	f.mu.Lock()
	flags, ok := f.flags[call]
	f.mu.Unlock()
	if !ok || flags&dbus.FlagNoAutoStart == 0 {
		t.Errorf("the call %q was made without NO_AUTO_START (flags %v)", call, flags)
	}
}

// expectNoCall checks that the fake bus saw nothing more. It asks the bus one
// question itself: the bus sees messages in order, so anything Apptrol sent
// before would come first, without waiting to see whether something arrives.
func expectNoCall(t *testing.T, f *fake) {
	t.Helper()
	if _, _, err := askOwner(t.Context(), f.conn, "org.example.Fence"); errorName(err) != noOwner {
		t.Fatal(err)
	}
	expectCall(t, f, "GetNameOwner "+busName)
}

// answer waits for the answer to the tray's registration.
func answer(t *testing.T, tr *tray) *dbus.Call {
	t.Helper()
	select {
	case call := <-tr.reply:
		return call
	case <-time.After(5 * time.Second):
		t.Fatal("no answer to the registration")
		return nil
	}
}

func logged(log *syncBuffer, message string) int { return strings.Count(log.String(), message) }

// TRAY-07 fixes the words of the three levels for the log; any other value
// must not panic (ADR 0053 §6).
func TestTRAY07_LevelWords(t *testing.T) {
	for level, want := range map[TrayLevel]string{
		TrayOK: "ok", TrayWarning: "warning", TrayProblem: "problem", -1: "unknown", 3: "unknown",
	} {
		if got := level.String(); got != want {
			t.Errorf("TrayLevel(%d) = %q, want %q", int(level), got, want)
		}
	}
}

// Each change is announced with the signals of the properties it changes, and
// no others (TRAY-01, ADR 0053 §5).
func TestTRAY01_SignalsPerChange(t *testing.T) {
	second := trayMissing
	second.Text += "\nConfiguration reload rejected; previous configuration active"
	otherReason := trayMissing
	otherReason.Reason = "reload_rejected"
	otherTitle := trayMissing
	otherTitle.Title = "Apptrol: Configuration reload rejected; previous configuration active"
	otherTitle.Text = "Configuration reload rejected; previous configuration active"
	for name, c := range map[string]struct {
		from, to TrayStatus
		want     []string
	}{
		"nothing":                         {trayMissing, trayMissing, nil},
		"only the reason for the log":     {trayMissing, otherReason, nil},
		"a second line at the same level": {trayMissing, second, []string{"NewToolTip"}},
		// The accessible descriptions carry the title, and hosts read them
		// again with the icon.
		"another first line at the same level": {trayMissing, otherTitle, []string{"NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip"}},
		// Both levels are Active, so the status word stays.
		"OK to Warning":      {trayRunning, trayMissing, []string{"NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip"}},
		"Warning to Problem": {trayMissing, trayOutage, []string{"NewStatus", "NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip"}},
		"Problem to OK":      {trayOutage, trayRunning, []string{"NewStatus", "NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip"}},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, s := range traySignals(c.from, c.to) {
				got = append(got, s.name)
				var want []any
				if s.name == "NewStatus" {
					want = []any{c.to.Level.itemStatus()}
				}
				if !slices.Equal(s.args, want) {
					t.Errorf("%s carries %v, want %v", s.name, s.args, want)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("signals = %v, want %v", got, c.want)
			}
		})
	}
}

// The introspection data names exactly the properties GetAll returns, with
// their types, and the three interfaces, plus Peer, which godbus answers for
// every object (TRAY-01, ADR 0053 §1).
func TestTRAY01_IntrospectionMatchesTheProperties(t *testing.T) {
	images, err := trayImages()
	if err != nil {
		t.Fatal(err)
	}
	var node introspect.Node
	data, derr := trayIntrospection.Introspect()
	if derr != nil {
		t.Fatal(derr)
	}
	if err := xml.Unmarshal([]byte(data), &node); err != nil {
		t.Fatal(err)
	}
	var interfaces []string
	described := map[string]string{}
	for _, i := range node.Interfaces {
		interfaces = append(interfaces, i.Name)
		for _, p := range i.Properties {
			described[p.Name] = p.Type
			if p.Access != "read" {
				t.Errorf("%s is %q, want read", p.Name, p.Access)
			}
		}
	}
	slices.Sort(interfaces)
	if want := []string{ifaceIntrospect, "org.freedesktop.DBus.Peer", ifaceProps, ifaceTray}; !slices.Equal(interfaces, want) {
		t.Errorf("interfaces = %v, want %v", interfaces, want)
	}
	properties := trayProperties(trayOutage, images)
	for name, v := range properties {
		if got := v.Signature().String(); described[name] != got {
			t.Errorf("%s has type %q, described as %q", name, got, described[name])
		}
	}
	if len(described) != len(properties) {
		t.Errorf("%d properties described, want %d", len(described), len(properties))
	}
}

// An empty interface name asks for the item's properties like the item's own
// interface, as the D-Bus specification's org.freedesktop.DBus.Properties
// allows; an unknown property of the item and any other interface are still
// refused (TRAY-01).
func TestTRAY01_AnEmptyInterfaceNameIsAcceptedLikeTheItemInterface(t *testing.T) {
	tr, _, _ := newFakeTray(t, fakeConfig{}, trayRunning)
	if !tr.export() {
		t.Fatal("not exported")
	}
	p := trayProps{&tr.published}
	named, err := p.GetAll(ifaceTray)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := p.GetAll("")
	if err != nil {
		t.Fatalf(`GetAll("") = %v, want the item's properties`, err)
	}
	if !slices.Equal(slices.Sorted(maps.Keys(named)), slices.Sorted(maps.Keys(empty))) {
		t.Errorf(`GetAll("") returned %d properties, want the same as GetAll(%q)`, len(empty), ifaceTray)
	}
	for _, iface := range []string{ifaceTray, ""} {
		v, err := p.Get(iface, "Status")
		if err != nil {
			t.Errorf("Get(%q, Status) = %v, want no error", iface, err)
			continue
		}
		if got, want := v.Value(), trayRunning.Level.itemStatus(); got != want {
			t.Errorf("Get(%q, Status) = %v, want %v", iface, got, want)
		}
	}
	if _, err := p.Get("", "NoSuchProperty"); err == nil || err.Name != "org.freedesktop.DBus.Error.UnknownProperty" {
		t.Errorf(`Get("", "NoSuchProperty") = %v, want UnknownProperty`, err)
	}
	// The object's other interfaces are valid but have no properties: an
	// empty map, as the specification's Properties allows (TRAY-01).
	for _, iface := range []string{ifaceProps, ifaceIntrospect, "org.freedesktop.DBus.Peer"} {
		all, err := p.GetAll(iface)
		if err != nil {
			t.Errorf("GetAll(%q) = %v, want no error", iface, err)
			continue
		}
		if len(all) != 0 {
			t.Errorf("GetAll(%q) = %d properties, want none", iface, len(all))
		}
	}
	if _, err := p.GetAll("org.example.None"); err == nil || err.Name != "org.freedesktop.DBus.Error.UnknownInterface" {
		t.Errorf(`GetAll("org.example.None") = %v, want UnknownInterface`, err)
	}
	if _, err := p.Get("org.example.None", "Status"); err == nil || err.Name != "org.freedesktop.DBus.Error.UnknownInterface" {
		t.Errorf(`Get("org.example.None", "Status") = %v, want UnknownInterface`, err)
	}
}

// Nothing is exported, asked or registered before the service has said what
// the icon shows (TRAY-06).
func TestTRAY06_NoIconBeforeTheFirstStatus(t *testing.T) {
	f := fakeBus(t, fakeConfig{owners: map[string]string{watcherName: watcherA}})
	b := New(slog.New(slog.DiscardHandler), "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	newTray(ctx, b, f.conn, f.queue).run()
	expectNoCall(t, f)

	stop, stopped := b.startTray(t.Context(), f.conn, f.queue)
	b.SetTray(trayRunning)
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	stop()
	waitClosed(t, stopped)
}

func waitClosed(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("the tray goroutine did not end")
	}
}

// The item is on the connection before the tray even learns whom to register
// with, as the watcher checks that it answers (TRAY-05, ADR 0053 §5).
func TestTRAY05_ExportedBeforeItRegisters(t *testing.T) {
	gate := make(chan struct{})
	tr, f, _ := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA},
		gate:   map[string]chan struct{}{askForWatcher: gate},
	}, trayRunning)
	ctx, cancel := context.WithCancel(t.Context())
	tr.ctx = ctx
	stopped := make(chan struct{})
	go func() { defer close(stopped); tr.run() }()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	if tr.published.Load() == nil {
		t.Error("not exported when the watcher's owner is asked for")
	}
	close(gate)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	cancel()
	waitClosed(t, stopped)
}

// The watcher takes its name after the match and before the bus answers
// GetNameOwner: the change is received first and the answer names the same
// owner. It is registered with once (TRAY-05, ADR 0053 §5 and §8).
func TestTRAY05_AnOwnerAppearingBeforeTheAnswerIsRegisteredOnce(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{before: map[string][]*dbus.Signal{
		askForWatcher: {ownerSignal(watcherName, "", watcherA)},
	}}, trayRunning)
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	// The change itself is older than the answer; its wake finds nothing new.
	if tr.follow(tr.signals.takeWatcher()) {
		t.Error("the change from before the answer was acted on again")
	}
	tr.answered(answer(t, tr))
	expectNoCall(t, f)
	if n := logged(log, "tray icon registered"); n != 1 {
		t.Errorf("registered %d times, want 1; log:\n%s", n, log)
	}
}

// The newest word on the owner wins, by its arrival number, whichever of the
// answer and the change is looked at first: a former owner is never called
// (TRAY-05, ADR 0053 §5).
func TestTRAY05_TheNewestOwnerWinsInEitherOrder(t *testing.T) {
	older := watcherOwner{owner: watcherA, seq: 5}
	newer := watcherOwner{owner: watcherB, seq: 7}
	for name, told := range map[string][]watcherOwner{
		"older first": {older, newer},
		"newer first": {newer, older},
	} {
		t.Run(name, func(t *testing.T) {
			tr, f, _ := newFakeTray(t, fakeConfig{}, trayRunning)
			tr.follow(told...)
			expectCall(t, f, registerWithB)
			expectNoAutoStart(t, f, registerWithB)
			if tr.follow(older) {
				t.Error("an older word on the owner was acted on")
			}
			expectNoCall(t, f)
		})
	}
	t.Run("the newer owner is nobody", func(t *testing.T) {
		tr, f, log := newFakeTray(t, fakeConfig{}, trayRunning)
		tr.follow(watcherOwner{seq: 7}, older)
		expectNoCall(t, f)
		if logged(log, "no status notifier watcher; tray icon waits") != 1 {
			t.Errorf("log:\n%s", log)
		}
	})
}

// The watcher's name moves from A to B before A's success arrives. Both are
// waiting when the tray looks at the success first: it is from a former owner
// and must not count (TRAY-05, ADR 0053 §5).
func TestTRAY05_ASuccessFromAFormerOwnerDoesNotCount(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA},
		before: map[string][]*dbus.Signal{registerWithA: {ownerSignal(watcherName, watcherA, watcherB)}},
	}, trayRunning)
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	tr.answered(answer(t, tr))
	if n := logged(log, "tray icon registered"); n != 0 {
		t.Errorf("the former owner's answer counted; log:\n%s", log)
	}
	expectCall(t, f, registerWithB)
	expectNoAutoStart(t, f, registerWithB)
	tr.answered(answer(t, tr))
	if n := logged(log, "tray icon registered"); n != 1 {
		t.Errorf("registered %d times, want 1; log:\n%s", n, log)
	}
}

// The name moves on, or is left, while the old owner still withholds its
// answer. The new owner is registered with at once, and the old answer cannot
// be read any more when it comes (TRAY-05, ADR 0053 §8).
func TestTRAY05_AnOwnerChangeWithAnAnswerOutstanding(t *testing.T) {
	gate := make(chan struct{})
	tr, f, log := newFakeTray(t, fakeConfig{gate: map[string]chan struct{}{registerWithA: gate}}, trayRunning)
	tr.follow(watcherOwner{owner: watcherA, seq: 1})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	old := tr.reply

	tr.follow(watcherOwner{owner: watcherB, seq: 2})
	expectCall(t, f, registerWithB)
	expectNoAutoStart(t, f, registerWithB)
	if tr.reply == old {
		t.Fatal("the new registration shares the old one's answer")
	}
	close(gate)
	tr.answered(answer(t, tr))
	if n := logged(log, "tray icon registered"); n != 1 {
		t.Errorf("registered %d times, want 1; log:\n%s", n, log)
	}

	tr.follow(watcherOwner{owner: watcherA, seq: 3})
	tr.follow(watcherOwner{seq: 4})
	if tr.reply != nil {
		t.Error("an answer is still awaited from a watcher that left")
	}
	if n := logged(log, "registration failed"); n != 0 {
		t.Errorf("a dropped registration was logged as failed:\n%s", log)
	}
}

// Without a watcher nothing is called, and that is logged once per connection;
// one that appears later is registered with (TRAY-05, TRAY-07, DESK-03).
func TestTRAY05_NoWatcherThenALateOne(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{}, trayRunning)
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectNoCall(t, f)

	for _, sig := range []*dbus.Signal{
		ownerSignal(watcherName, "", watcherA), ownerSignal(watcherName, watcherA, ""),
	} {
		f.emit(sig)
		select {
		case <-f.queue.watcherReady:
		case <-time.After(5 * time.Second):
			t.Fatal("the owner change did not arrive")
		}
		tr.follow(tr.signals.takeWatcher())
	}
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	expectNoCall(t, f)
	if n := logged(log, "no status notifier watcher; tray icon waits"); n != 1 {
		t.Errorf("logged %d times, want once per connection:\n%s", n, log)
	}
}

// A copy of the owner change sent by another program is ignored, as for the
// media players, and stays out of the tray's slot (TRAY-05, ADR 0018).
func TestTRAY05_AnOwnerChangeNotSentByTheBusIsIgnored(t *testing.T) {
	copied := ownerSignal(watcherName, "", ":1.66")
	copied.Sender = ":1.66"
	if w, ok := watcherChange(copied); ok {
		t.Errorf("a program's copy told the tray %+v", w)
	}
	if _, ok := watcherChange(ownerSignal(mprisPrefix+"example", "", ":1.7")); ok {
		t.Error("a media player's owner change reached the tray")
	}
}

// The tray's owner changes do not wait behind the players' signals, and only
// the newest is kept (TRAY-06).
func TestTRAY06_OwnerChangesDoNotWaitBehindThePlayers(t *testing.T) {
	q := newSignalQueue()
	for i, sig := range []*dbus.Signal{
		ownerSignal(mprisPrefix+"example", "", ":1.7"),
		ownerSignal(watcherName, "", watcherA), ownerSignal(watcherName, watcherA, watcherB),
	} {
		sig.Sequence = dbus.Sequence(i + 1)
		q.DeliverSignal("", "", sig)
	}
	<-q.watcherReady
	if got, want := q.takeWatcher(), (watcherOwner{owner: watcherB, seq: 3}); got != want {
		t.Errorf("owner = %+v, want %+v", got, want)
	}
	if n := len(q.snapshot()); n != 1 {
		t.Errorf("%d signals for the players, want 1", n)
	}
}

// A registration that fails is logged with a fixed text, not the watcher's
// own, and not tried again until the owner changes (TRAY-05, TRAY-07, LOG-12).
func TestTRAY07_AFailedRegistrationIsLoggedAndNotRepeated(t *testing.T) {
	failWrite := &atomic.Pointer[string]{}
	tr, f, log := newFakeTray(t, fakeConfig{
		errs:      map[string]string{watcherA: "org.example.Error.Private"},
		failWrite: failWrite,
	}, trayRunning)
	tr.follow(watcherOwner{owner: watcherA, seq: 1})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	tr.answered(answer(t, tr))
	expectNoCall(t, f)
	for _, part := range []string{"level=DEBUG", "tray icon registration failed", "error.type=tray_register_failed",
		`exception.message="the status notifier watcher refused the tray icon"`} {
		if logged(log, part) != 1 {
			t.Errorf("the log lacks one %q:\n%s", part, log)
		}
	}
	if s := log.String(); strings.Contains(s, "org.example") || strings.Contains(s, "example error") {
		t.Errorf("the watcher's own error is in the log:\n%s", s)
	}

	// The call cannot be written while the connection stays open.
	member := "RegisterStatusNotifierItem"
	failWrite.Store(&member)
	tr.follow(watcherOwner{owner: watcherB, seq: 2})
	tr.answered(answer(t, tr))
	if logged(log, "the registration could not be sent") != 1 {
		t.Errorf("the failed write is not logged:\n%s", log)
	}
	failWrite.Store(nil)
	// The same owner's next change registers again: the watcher has lost
	// the item when it released and re-took its name (TRAY-05).
	tr.follow(watcherOwner{owner: watcherB, seq: 3})
	expectCall(t, f, registerWithB)
	expectNoAutoStart(t, f, registerWithB)
	tr.answered(answer(t, tr))
	if logged(log, "tray icon registered") != 1 {
		t.Errorf("not registered after the next owner change:\n%s", log)
	}
}

// soonExpired is a withTimeout hook whose deadline the test fires itself:
// the registration is made under it, and cancel — not a clock — ends the
// wait with DeadlineExceeded, so the test waits for no time of its own
// (QA-11).
func soonExpired(_ context.Context, _ time.Duration) (context.Context, context.CancelFunc) {
	ctx := &expiredContext{done: make(chan struct{})}
	return ctx, ctx.expire
}

// expiredContext is a context whose deadline has passed once expire was
// called: Done closes and Err reports DeadlineExceeded, as a timed-out
// context would.
type expiredContext struct {
	once sync.Once
	done chan struct{}
}

func (c *expiredContext) expire() { c.once.Do(func() { close(c.done) }) }

func (*expiredContext) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c *expiredContext) Done() <-chan struct{}     { return c.done }
func (c *expiredContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}
func (*expiredContext) Value(any) any { return nil }

// The watcher stays silent past the registration's deadline: the failure is
// recorded with the timeout's fixed text and not tried again until the owner
// changes; the new owner is registered with again (TRAY-05, TRAY-07, ADR
// 0053 §5).
func TestTRAY07_AnUnansweredRegistrationTimesOut(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA},
		gate:   map[string]chan struct{}{registerWithA: make(chan struct{})},
	}, trayRunning)
	tr.withTimeout = soonExpired
	tr.follow(watcherOwner{owner: watcherA, seq: 1})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	tr.cancel() // the deadline passes when the test says so, not by a clock
	call := answer(t, tr)
	if !errors.Is(call.Err, context.DeadlineExceeded) {
		t.Fatalf("the unanswered registration failed with %v, want the deadline", call.Err)
	}
	tr.answered(call)
	expectNoCall(t, f)
	for _, part := range []string{"level=DEBUG", "tray icon registration failed", "error.type=tray_register_failed",
		`exception.message="the status notifier watcher did not answer in time"`} {
		if logged(log, part) != 1 {
			t.Errorf("the log lacks one %q:\n%s", part, log)
		}
	}

	// What happens next: nothing is sent by itself, and the next owner
	// change is registered with again.
	tr.withTimeout = noTimeout
	tr.follow(watcherOwner{owner: watcherB, seq: 2})
	expectCall(t, f, registerWithB)
	expectNoAutoStart(t, f, registerWithB)
	tr.answered(answer(t, tr))
	if n := logged(log, "tray icon registered"); n != 1 {
		t.Errorf("registered %d times with the new owner, want 1:\n%s", n, log)
	}
}

// A successful reply that the tray takes only after the connection closed is
// not a registration: it is not logged, as failed() already says for the
// errors (TRAY-05, TRAY-07).
func TestTRAY05_AReplyTakenAfterTheConnectionClosedIsNotLogged(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{owners: map[string]string{watcherName: watcherA}}, trayRunning)
	tr.follow(watcherOwner{owner: watcherA, seq: 1})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	call := answer(t, tr)
	if call.Err != nil {
		t.Fatalf("the registration failed early: %v", call.Err)
	}
	if err := f.conn.Close(); err != nil {
		t.Fatal(err)
	}
	tr.answered(call)
	if n := logged(log, "tray icon registered"); n != 0 {
		t.Errorf("a reply taken after the connection closed was logged (%d records):\n%s", n, log)
	}
}

// The same for a reply the tray takes after its session ended, for example at
// shutdown (TRAY-05, TRAY-07).
func TestTRAY05_AReplyTakenAfterTheSessionEndedIsNotLogged(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	tr, f, log := newFakeTrayIn(ctx, t, fakeConfig{owners: map[string]string{watcherName: watcherA}}, trayRunning)
	tr.follow(watcherOwner{owner: watcherA, seq: 1})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	call := answer(t, tr)
	if call.Err != nil {
		t.Fatalf("the registration failed early: %v", call.Err)
	}
	cancel()
	tr.answered(call)
	if n := logged(log, "tray icon registered"); n != 0 {
		t.Errorf("a reply taken after the session ended was logged (%d records):\n%s", n, log)
	}
}

// A queued watcher-gone word handled after the session ended neither logs nor
// registers (TRAY-06).
func TestTRAY06_FollowAfterTheSessionEndedDoesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	tr, f, log := newFakeTrayIn(ctx, t, fakeConfig{}, trayRunning)
	cancel()
	before := log.String()
	if tr.follow(watcherOwner{seq: 1}) {
		t.Error("a watcher-gone word was acted on after the session ended")
	}
	if got := log.String(); got != before {
		t.Errorf("logged after the session ended:\n%s", got)
	}
	expectNoCall(t, f)
}

// One change signal cannot be written while the connection stays open: the
// hosts may be out of date, and the retry timer sends every change signal of
// the current status once the write goes through (TRAY-06, ADR 0053 §5).
func TestTRAY06_AFailedAnnouncementIsRepeatedWithEverything(t *testing.T) {
	failWrite := &atomic.Pointer[string]{}
	tr, f, _ := newFakeTray(t, fakeConfig{failWrite: failWrite}, trayRunning)
	if !tr.export() {
		t.Fatal("not exported")
	}
	member := "NewIcon"
	failWrite.Store(&member)
	tr.show(trayMissing) // the first signal, NewIcon, cannot be written; the others can
	for _, s := range []string{"NewAttentionIcon ", "NewTitle ", "NewToolTip "} {
		expectCall(t, f, s)
	}
	if tr.retry == nil {
		t.Fatal("no retry timer armed after a failed announcement")
	}

	// The timer's round sends everything of the current status, not the
	// difference: a host may have read anything in between.
	failWrite.Store(nil)
	tr.retryTick()
	for _, s := range []string{"NewStatus ", "NewIcon ", "NewAttentionIcon ", "NewTitle ", "NewToolTip "} {
		expectCall(t, f, s)
	}
	if tr.announceDue || tr.retry != nil {
		t.Errorf("announceDue=%v retry=%v after a whole round went through, want both clear", tr.announceDue, tr.retry)
	}
	expectNoCall(t, f)
}

// While the hosts may be out of date, the next status change announces
// everything of the new status — also a change with no difference, a return
// to the status that failed (OK → Problem fails → OK), and a tooltip-only
// change inside Warning (TRAY-06).
func TestTRAY06_WhileOutOfDateEveryChangeAnnouncesEverything(t *testing.T) {
	more := trayMissing
	more.Text += "\nConfiguration reload rejected; previous configuration active"
	for name, change := range map[string]struct{ from, to TrayStatus }{
		"back to the old status": {trayOutage, trayRunning},
		"a small difference":     {trayMissing, more},
		"the same status again":  {trayOutage, trayOutage},
	} {
		t.Run(name, func(t *testing.T) {
			failWrite := &atomic.Pointer[string]{}
			tr, f, _ := newFakeTray(t, fakeConfig{failWrite: failWrite}, trayRunning)
			if !tr.export() {
				t.Fatal("not exported")
			}
			member := "NewIcon"
			failWrite.Store(&member)
			// The failed publication leaves from published, so the next
			// change starts from the intended status. Consume every signal
			// except NewIcon, whose write fails.
			tr.show(change.from)
			for _, s := range traySignals(trayRunning, change.from) {
				if s.name != "NewIcon" {
					expectCall(t, f, s.name+" ")
				}
			}
			if !tr.announceDue {
				t.Fatal("the failed publication did not leave the announcement mark open")
			}
			failWrite.Store(nil)

			// The change announces everything of the current status, not
			// the difference to the one whose announcement failed: a host
			// may have read anything in between. Also the same status
			// again is announced, unchanged as it is (TRAY-06).
			tr.show(change.to)
			for _, s := range []string{"NewStatus ", "NewIcon ", "NewAttentionIcon ", "NewTitle ", "NewToolTip "} {
				expectCall(t, f, s)
			}
			if tr.announceDue || tr.retry != nil {
				t.Errorf("announceDue=%v retry=%v, want both clear", tr.announceDue, tr.retry)
			}
			expectNoCall(t, f)
		})
	}
}

// While one signal keeps failing, every round still sends all the others, the
// retry timer stays armed, and the failure is logged once. After a repair, the
// next failure is a record of its own (TRAY-06, TRAY-07).
func TestTRAY06_ASignalThatKeepsFailingHoldsNoOtherBack(t *testing.T) {
	failWrite := &atomic.Pointer[string]{}
	tr, f, log := newFakeTray(t, fakeConfig{failWrite: failWrite}, trayRunning)
	if !tr.export() {
		t.Fatal("not exported")
	}
	expectCalls := func(signals ...string) {
		t.Helper()
		for _, s := range signals {
			expectCall(t, f, s+" ")
		}
	}
	expectLogged := func(n int) {
		t.Helper()
		if got := logged(log, "tray icon update failed"); got != n {
			t.Errorf("the failed announcement was logged %d times, want %d:\n%s", got, n, log)
		}
	}
	member, none := "NewIcon", ""
	failWrite.Store(&member)
	tr.show(trayMissing) // Active stays Active: no NewStatus
	expectCalls("NewAttentionIcon", "NewTitle", "NewToolTip")
	for range 2 {
		tr.retryTick() // the write still fails
		expectCalls("NewStatus", "NewAttentionIcon", "NewTitle", "NewToolTip")
	}
	expectNoCall(t, f)
	if !tr.announceDue || tr.retry == nil {
		t.Error("the retry timer stopped while the announcement still fails")
	}
	expectLogged(1)

	failWrite.Store(&none)
	tr.retryTick()
	expectCalls("NewStatus", "NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip")
	expectLogged(1)
	failWrite.Store(&member)
	tr.show(trayRunning)
	expectCalls("NewAttentionIcon", "NewTitle", "NewToolTip")
	expectLogged(2)
}

// The running goroutine repairs a failed announcement after 30 seconds, tries
// again every 30 seconds while it fails, and then stops its timer (TRAY-06,
// ADR 0053 §5).
func TestTRAY06_TheGoroutineRepairsEvery30Seconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const delay = 30 * time.Second
		failWrite := &atomic.Pointer[string]{}
		tr, f, _ := newFakeTray(t, fakeConfig{failWrite: failWrite}, trayRunning)
		ctx, cancel := context.WithCancel(t.Context())
		tr.ctx = ctx
		stopped := make(chan struct{})
		go func() { defer close(stopped); tr.run() }()
		defer func() { cancel(); <-stopped }()
		// sent is what the bus has seen once everything is quiet.
		sent := func() []string {
			synctest.Wait()
			var out []string
			for len(f.calls) > 0 {
				out = append(out, strings.TrimSpace(<-f.calls))
			}
			return out
		}
		want := func(when string, signals ...string) {
			t.Helper()
			if got := sent(); !slices.Equal(got, signals) {
				t.Errorf("%s: sent %q, want %q", when, got, signals)
			}
		}
		sent() // the discovery
		member, none := "NewIcon", ""
		failWrite.Store(&member)
		tr.b.SetTray(trayMissing)
		want("the change", "NewAttentionIcon", "NewTitle", "NewToolTip")
		time.Sleep(delay - time.Nanosecond)
		want("before 30 seconds")
		time.Sleep(time.Nanosecond)
		want("the first repair", "NewStatus", "NewAttentionIcon", "NewTitle", "NewToolTip")
		failWrite.Store(&none)
		time.Sleep(delay - time.Nanosecond)
		want("before 60 seconds")
		time.Sleep(time.Nanosecond)
		want("the second repair", "NewStatus", "NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip")
		time.Sleep(10 * delay)
		want("after the repair")
	})
}

// The session ends at the moment the retry timer fires: both are ready when the
// goroutine comes to its select, which takes either, and neither way is
// anything repaired or logged. Many plays, as the choice is random (TRAY-06).
func TestTRAY06_NothingIsRepairedOnceTheSessionEnded(t *testing.T) {
	for range 50 {
		synctest.Test(t, func(t *testing.T) {
			tr, f, log := newFakeTray(t, fakeConfig{}, trayRunning)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			tr.ctx = ctx
			var before string
			// The failed match arms the timer, on the goroutine's own path to
			// its select.
			f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
			tr.retryAfter = func(time.Duration) <-chan time.Time {
				tr.announceDue = true
				before = log.String()
				cancel()
				fire := make(chan time.Time, 1)
				fire <- time.Time{}
				return fire
			}
			tr.run()
			synctest.Wait()
			matches := 0
			for len(f.calls) > 0 {
				call := <-f.calls
				if strings.HasPrefix(call, "New") {
					t.Errorf("%q sent after the session ended", call)
				}
				if strings.HasPrefix(call, "AddMatch") {
					matches++
				}
			}
			if matches != 1 {
				t.Errorf("the match was sent %d times, want once, before the end", matches)
			}
			if log.String() != before {
				t.Errorf("logged after the session ended:\n%s", log)
			}
		})
	}
}

// The owner-change match fails, a watcher that already runs still gets the
// item, and a match that succeeds late asks the owner again, so a watcher
// that took over meanwhile is registered with (TRAY-05, ADR 0053 §5).
func TestTRAY05_AMatchThatSucceedsLateAsksTheOwnerAgain(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA},
	}, trayRunning)
	f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	if tr.retry == nil {
		t.Fatal("no retry timer armed after a failed match")
	}

	// The match succeeds on the retry, and the owner is asked again: the
	// watcher has been replaced meanwhile.
	f.setOwner(watcherName, watcherB)
	f.setErr("AddMatch", "")
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithB)
	expectNoAutoStart(t, f, registerWithB)
	if tr.retry != nil {
		t.Error("the retry timer still runs with everything repaired")
	}
}

// An owner question that fails is repeated, logged once, and never counts as
// "no watcher" (TRAY-05, TRAY-07).
func TestTRAY05_AFailedOwnerQuestionIsRepeatedAndIsNoAbsentWatcher(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{}, trayRunning)
	f.setOwner(watcherName, "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	for _, part := range []string{
		"tray icon registration failed", "error.type=tray_register_failed",
		`exception.message="the owner of the status notifier watcher is unknown"`,
	} {
		if logged(log, part) != 1 {
			t.Errorf("the log lacks one %q:\n%s", part, log)
		}
	}
	if logged(log, "no status notifier watcher; tray icon waits") != 0 {
		t.Errorf("a failed lookup counted as no watcher:\n%s", log)
	}
	if tr.retry == nil {
		t.Fatal("no retry timer armed after a failed owner question")
	}

	// The repeat finds the watcher and registers; the failure record is
	// not repeated.
	f.setOwner(watcherName, watcherA)
	tr.retryTick()
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	if logged(log, "the owner of the status notifier watcher is unknown") != 1 {
		t.Errorf("the failure was logged again:\n%s", log)
	}
	if tr.retry != nil {
		t.Error("the retry timer still runs with everything repaired")
	}
}

// A repeat that finds the same owner registers nothing and drops no
// registration that still waits for its answer; a registration that was
// refused or did not answer is not tried again before the next owner change
// or reconnect (TRAY-05, ADR 0053 §5).
func TestTRAY05_ARepeatWithTheSameOwnerRegistersNothing(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA},
		gate:   map[string]chan struct{}{registerWithA: make(chan struct{})},
	}, trayRunning)
	f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA) // waiting for its answer

	// The match succeeds on the retry; the owner question finds the same
	// owner: nothing is registered again, and the pending registration is
	// not dropped.
	f.setErr("AddMatch", "")
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	f.mu.Lock()
	close(f.cfg.gate[registerWithA])
	f.mu.Unlock()
	expectNoCall(t, f)
	tr.answered(answer(t, tr))
	if n := logged(log, "tray icon registered"); n != 1 {
		t.Errorf("registered %d times, want once with the pending answer:\n%s", n, log)
	}
}

// A watcher that releases its name and takes it back while the tray goroutine
// is busy leaves only the newest change in the slot: "" → A, the same owner.
// The signal is newer than what the tray knew, so it still counts — the
// watcher has lost the item — and the item registers again (TRAY-05).
func TestTRAY05_AWatcherThatReleasesAndRetakesItsNameRegistersAgain(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{owners: map[string]string{watcherName: watcherA}}, trayRunning)
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	tr.answered(answer(t, tr))

	// Both changes arrive while the goroutine is busy: the slot keeps only
	// the newest one, back to the same owner.
	left := ownerSignal(watcherName, watcherA, "")
	left.Sequence = dbus.Sequence(1 << 20)
	back := ownerSignal(watcherName, "", watcherA)
	back.Sequence = dbus.Sequence(1<<20 + 1)
	tr.signals.DeliverSignal("", "", left)
	tr.signals.DeliverSignal("", "", back)
	w := tr.signals.takeWatcher()
	if w.owner != watcherA || w.seq != back.Sequence {
		t.Fatalf("the slot kept %+v, want only the newest change", w)
	}
	if !tr.follow(w) {
		t.Fatal("the collapsed change to the same owner counted for nothing")
	}
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
}

// A change signal and the answer to the owner question, both naming the owner
// the tray already knows, with the answer the newer word: the signal still
// means "register again", and the item registers exactly once more, never
// twice (TRAY-05).
func TestTRAY05_AChangeSignalAndAnAnswerToTheSameOwnerRegisterOnce(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{}, trayRunning)
	tr.follow(watcherOwner{owner: watcherA, seq: 5})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)

	// follow's words are the answer and the queued signal, as askOwner
	// takes them.
	tr.follow(watcherOwner{owner: watcherA, seq: 10, answer: true},
		watcherOwner{owner: watcherA, seq: 9})
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
	expectNoCall(t, f) // once, never twice
}

// The match keeps failing, but the owner question is asked on every tick
// anyway: a watcher that already runs can still show the icon once its owner
// answers (TRAY-05).
func TestTRAY05_WhileTheMatchKeepsFailingTheOwnerIsAskedAgain(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{}, trayRunning)
	f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	f.setOwner(watcherName, "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)

	// The match still fails: the owner is asked again, and fails again.
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)

	// The owner answers on the next tick: registered, without a match.
	f.setOwner(watcherName, watcherA)
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)
}

// While the match keeps failing, a watcher that is replaced is still found:
// the owner question on the tick answers with the new owner (TRAY-05).
func TestTRAY05_WhileTheMatchKeepsFailingANewOwnerIsRegistered(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{owners: map[string]string{watcherName: watcherA}}, trayRunning)
	f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)

	// The watcher is replaced while the match still fails: the next tick's
	// owner question names the new owner, and only that one is called.
	f.setOwner(watcherName, watcherB)
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithB)
	expectNoAutoStart(t, f, registerWithB)
}

// A failure that repeats is logged once until it succeeds or the connection
// ends; after a repair, the next failure is a record of its own (TRAY-07).
func TestTRAY07_AFailureThatRepeatsIsLoggedOnce(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{}, trayRunning)
	f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	f.setOwner(watcherName, "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	tr.retryTick() // the match still fails: the owner is asked anyway, and fails too
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	for _, text := range []string{
		"changes of the status notifier watcher cannot be followed",
		"the owner of the status notifier watcher is unknown",
	} {
		if n := logged(log, text); n != 1 {
			t.Errorf("the failure %q was logged %d times, want once:\n%s", text, n, log)
		}
	}

	// It succeeds; the next failure, if one comes, is a new record.
	f.setErr("AddMatch", "")
	f.setOwner(watcherName, watcherA)
	tr.retryTick()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	f.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	tr.findWatcher() // the match fails again, after the repair
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName) // the same owner registers nothing
	if n := logged(log, "changes of the status notifier watcher cannot be followed"); n != 2 {
		t.Errorf("after a repair the next failure was logged %d times in all, want 2:\n%s", n, log)
	}
}

// The retry timer stops when nothing is open, and at the end of the session
// the retry records and sends nothing (TRAY-05, TRAY-06).
func TestTRAY06_TheRetryStopsWhenAllIsWellAndAtTheEndOfTheSession(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{owners: map[string]string{watcherName: watcherA}}, trayRunning)
	tr.findWatcher()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	if tr.retry != nil {
		t.Error("the retry timer runs with everything working")
	}

	ctx, cancel := context.WithCancel(t.Context())
	tr2, f2, log2 := newFakeTrayIn(ctx, t, fakeConfig{}, trayRunning)
	f2.setErr("AddMatch", "org.freedesktop.DBus.Error.AccessDenied")
	tr2.findWatcher()
	expectCall(t, f2, "AddMatch "+busName)
	expectCall(t, f2, "GetNameOwner "+busName)
	before := logged(log2, "tray icon registration failed")
	cancel()
	tr2.retryTick() // the session has ended: nothing is recorded or sent
	if logged(log2, "tray icon registration failed") != before {
		t.Errorf("the retry recorded something after the session ended:\n%s", log2)
	}
	expectNoCall(t, f2)
}

// Values set faster than the tray goroutine runs: only the last one is ever
// published or announced. A host that could read the skipped Problem would
// keep showing it, as nothing would tell it to read again (TRAY-06).
func TestTRAY06_OnlyTheLatestStatusIsPublished(t *testing.T) {
	tr, f, _ := newFakeTray(t, fakeConfig{}, trayRunning)
	if !tr.export() {
		t.Fatal("not exported")
	}
	status := func() any {
		v, err := trayProps{&tr.published}.Get(ifaceTray, "Status")
		if err != nil {
			t.Fatal(err)
		}
		return v.Value()
	}
	for range 100 { // never blocks: nobody reads the wake
		tr.b.SetTray(trayOutage)
	}
	if got := status(); got != "Active" {
		t.Errorf("Status = %v before the tray goroutine announced it", got)
	}
	tr.b.SetTray(trayRunning)
	if n := len(tr.b.trayWake); n != 1 {
		t.Errorf("%d updates pending, want 1", n)
	}
	tr.show(*tr.b.tray.Load())
	expectNoCall(t, f)

	tr.b.SetTray(trayMissing)
	tr.b.SetTray(trayOutage)
	tr.show(*tr.b.tray.Load())
	for _, name := range []string{"NewStatus ", "NewIcon ", "NewAttentionIcon ", "NewTitle ", "NewToolTip "} {
		expectCall(t, f, name)
	}
	expectNoCall(t, f)
	if got := status(); got != "NeedsAttention" {
		t.Errorf("Status = %v, want NeedsAttention", got)
	}
}

// The watcher never answers, and no timeout helps: status changes are still
// announced, media commands sent, players followed, and the goroutine ends
// when the session does (TRAY-06, ADR 0053 §5 and §8).
func TestTRAY06_AWithheldAnswerHoldsNothingUp(t *testing.T) {
	player := mprisPrefix + "example.x"
	tr, f, log := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA, player: ":1.7"},
		gate:   map[string]chan struct{}{registerWithA: make(chan struct{})},
	}, trayRunning)
	players := newTracker(t.Context(), tr.b, f.conn)
	players.withTimeout = noTimeout
	if _, err := players.list(f.queue); err != nil {
		t.Fatal(err)
	}
	drain(f.calls)

	ctx, cancel := context.WithCancel(t.Context())
	tr.ctx = ctx
	stopped := make(chan struct{})
	go func() { defer close(stopped); tr.run() }()
	expectCall(t, f, "AddMatch "+busName)
	expectCall(t, f, "GetNameOwner "+busName)
	expectCall(t, f, registerWithA)
	expectNoAutoStart(t, f, registerWithA)

	tr.b.SetTray(trayOutage)
	for _, name := range []string{"NewStatus ", "NewIcon ", "NewAttentionIcon ", "NewTitle ", "NewToolTip "} {
		expectCall(t, f, name)
	}
	_, session := tr.b.current()
	if err := tr.b.Apply(mixer.PlayerCommand{BusName: player, Connection: ":1.7", BusSession: session, Command: mixer.CommandPause}); err != nil {
		t.Fatal(err)
	}
	expectCall(t, f, "Pause :1.7")
	want := []mixer.Event{mixer.PlayerStatusChanged{BusName: player, Status: mixer.StatusPaused}}
	if got := live(t, players, f, statusSignal(":1.7", mixer.StatusPaused)); !slices.Equal(got, want) {
		t.Errorf("player events = %v, want %v", got, want)
	}

	cancel()
	waitClosed(t, stopped)
	if s := log.String(); strings.Contains(s, "tray icon regist") {
		t.Errorf("the withheld answer was logged as an answer:\n%s", s)
	}
}

// The tray goroutine ends when the connection closes, and logs no failure for
// the call that the close ended (TRAY-06, DESK-02).
func TestTRAY06_TheGoroutineEndsWithTheConnection(t *testing.T) {
	tr, f, log := newFakeTray(t, fakeConfig{
		owners: map[string]string{watcherName: watcherA},
		gate:   map[string]chan struct{}{registerWithA: make(chan struct{})},
	}, trayRunning)
	stopped := make(chan struct{})
	go func() { defer close(stopped); tr.run() }()
	for _, call := range []string{"AddMatch " + busName, "GetNameOwner " + busName, registerWithA} {
		expectCall(t, f, call)
	}
	_ = f.conn.Close()
	waitClosed(t, stopped)
	if logged(log, "registration failed") != 0 {
		t.Errorf("the closed connection was logged as a refused icon:\n%s", log)
	}
}
