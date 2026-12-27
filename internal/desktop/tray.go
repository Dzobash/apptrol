package desktop

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// The status tray icon: a StatusNotifierItem on the shared session-bus
// connection (TRAY-01, TRAY-05, TRAY-06, ADR 0053 §1 and §5).
//
//	service ── SetTray ──► latest status ──► tray goroutine ──► published snapshot ──► signals
//	                       + one-slot wake        │                      ▲
//	                                              │                      │ Get, GetAll
//	                                              └── register ──► watcher and hosts

// StatusNotifierItem names. org.kde. is what Plasma and the GNOME AppIndicator
// extension use, not the org.freedesktop. of the specification's page.
const (
	trayPath        = dbus.ObjectPath("/StatusNotifierItem")
	ifaceTray       = "org.kde.StatusNotifierItem"
	watcherName     = "org.kde.StatusNotifierWatcher"
	watcherPath     = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherRegister = watcherName + ".RegisterStatusNotifierItem"
	ifaceIntrospect = "org.freedesktop.DBus.Introspectable"

	// noMenu is the path both hosts take as "no menu"; no object is there.
	noMenu = dbus.ObjectPath("/NO_DBUSMENU")

	// retryDelay is how long the tray goroutine waits before it repeats a
	// failed announcement or a failed watcher discovery, for as long as the
	// connection lives (TRAY-05, TRAY-06, ADR 0053 §5).
	retryDelay = 30 * time.Second
)

// TrayLevel is the tray icon's level: what a glance tells the owner about
// whether Apptrol can still do its job (TRAY-02, ADR 0053 §2). The values are
// ordered by severity, so the service can pick the worst one.
type TrayLevel int

const (
	// TrayOK means no condition of ADR 0053 §2 holds.
	TrayOK TrayLevel = iota
	// TrayWarning means Apptrol runs, but something it needs is missing.
	TrayWarning
	// TrayProblem means Apptrol cannot do its job at all.
	TrayProblem
)

// String gives the level's word for logs. TRAY-07 fixes the words of the three
// levels; "unknown" for any other value only keeps a mistake from panicking.
func (l TrayLevel) String() string {
	switch l {
	case TrayOK:
		return "ok"
	case TrayWarning:
		return "warning"
	case TrayProblem:
		return "problem"
	default:
		return "unknown"
	}
}

// itemStatus is the item's Status: only Problem asks the host to pull the icon
// into view, as a warning can last for hours (TRAY-02, ADR 0053 §2).
func (l TrayLevel) itemStatus() string {
	if l == TrayProblem {
		return "NeedsAttention"
	}
	return "Active"
}

func (l TrayLevel) image() trayImage {
	switch l {
	case TrayWarning:
		return trayImageWarning
	case TrayProblem:
		return trayImageProblem
	default:
		return trayImageNormal
	}
}

// TrayStatus is what the tray icon shows: a plain value that the service
// builds and nobody changes afterwards (TRAY-02, TRAY-03, TRAY-06, ADR 0053 §2
// and §3).
type TrayStatus struct {
	Level TrayLevel
	// Title is the item's Title and both of its accessible descriptions.
	Title string
	// Text is the tooltip's description only; the tooltip's own title is
	// always "Apptrol".
	Text string
	// Reason is the first current condition, for the service's log record; the
	// item does not show it.
	Reason string
}

// SetTray sets what the tray icon shows. It only stores st and wakes the tray
// goroutine, so it never blocks, also without a session bus, before Run, or
// while the watcher does not answer; of several values set in a row only the
// last one counts (TRAY-06, ADR 0053 §5). There is no icon until the first
// call. The icon survives a reconnect without another one.
func (b *Bus) SetTray(st TrayStatus) {
	b.tray.Store(&st)
	select {
	case b.trayWake <- struct{}{}:
	default: // a wake is already waiting, and will find st
	}
}

// trayImages has the pixmaps of every image, decoded and drawn once.
var trayImages = sync.OnceValues(func() (map[trayImage][]trayPixmap, error) {
	images := map[trayImage][]trayPixmap{}
	for _, img := range []trayImage{trayImageNormal, trayImageWarning, trayImageProblem} {
		pixmaps, err := trayPixmaps(img)
		if err != nil {
			return nil, err
		}
		images[img] = pixmaps
	}
	return images, nil
})

// trayToolTip is the D-Bus ToolTip type (sa(iiay)ss).
type trayToolTip struct {
	IconName    string
	IconPixmap  []trayPixmap
	Title, Text string
}

// trayProperties returns every property of the item for st, as one snapshot
// that is never changed afterwards (TRAY-01, TRAY-03, TRAY-04, ADR 0053 §1).
func trayProperties(st TrayStatus, images map[trayImage][]trayPixmap) map[string]dbus.Variant {
	icon := images[st.Level.image()]
	return map[string]dbus.Variant{
		"Category":   dbus.MakeVariant("ApplicationStatus"),
		"Id":         dbus.MakeVariant("apptrol"),
		"Title":      dbus.MakeVariant(st.Title),
		"Status":     dbus.MakeVariant(st.Level.itemStatus()),
		"WindowId":   dbus.MakeVariant(int32(0)),
		"ItemIsMenu": dbus.MakeVariant(false),
		"Menu":       dbus.MakeVariant(noMenu),
		// No icon names: Plasma prefers one over the pixmap, which would hide
		// the tiles (TRAY-04).
		"IconName":          dbus.MakeVariant(""),
		"IconThemePath":     dbus.MakeVariant(""),
		"IconPixmap":        dbus.MakeVariant(icon),
		"OverlayIconName":   dbus.MakeVariant(""),
		"OverlayIconPixmap": dbus.MakeVariant([]trayPixmap{}),
		"AttentionIconName": dbus.MakeVariant(""),
		// The same image, so a host that ignores one of the two still shows
		// the level's image (TRAY-04).
		"AttentionIconPixmap":     dbus.MakeVariant(icon),
		"IconAccessibleDesc":      dbus.MakeVariant(st.Title),
		"AttentionAccessibleDesc": dbus.MakeVariant(st.Title),
		"ToolTip": dbus.MakeVariant(trayToolTip{IconPixmap: []trayPixmap{},
			Title: "Apptrol", Text: st.Text}),
	}
}

// traySignal is one signal of the item.
type traySignal struct {
	name string
	args []any
}

// traySignals returns the signals that tell hosts about the change from old to
// st: one for each group of properties that changed. The accessible
// descriptions have no signal of their own; they describe the icons, so a new
// one is announced as a new icon (TRAY-01, ADR 0053 §1 and §5).
func traySignals(old, st TrayStatus) []traySignal {
	var out []traySignal
	if s := st.Level.itemStatus(); s != old.Level.itemStatus() {
		out = append(out, traySignal{"NewStatus", []any{s}})
	}
	if st.Level != old.Level || st.Title != old.Title {
		out = append(out, traySignal{name: "NewIcon"}, traySignal{name: "NewAttentionIcon"})
	}
	if st.Title != old.Title {
		out = append(out, traySignal{name: "NewTitle"})
	}
	if st.Text != old.Text {
		out = append(out, traySignal{name: "NewToolTip"})
	}
	return out
}

// trayAllSignals is every change signal of the item for st, sent while the
// hosts may be out of date because an announcement failed: a host may have
// read anything in between, so the full set is sent, never a difference
// (TRAY-06, ADR 0053 §5).
func trayAllSignals(st TrayStatus) []traySignal {
	return []traySignal{
		{"NewStatus", []any{st.Level.itemStatus()}},
		{name: "NewIcon"}, {name: "NewAttentionIcon"},
		{name: "NewTitle"}, {name: "NewToolTip"},
	}
}

// trayMethods are the item's methods: hosts call them on a click or the wheel,
// and none does anything (TRAY-01, ADR 0053 §1).
type trayMethods struct{}

func (trayMethods) Activate(_, _ int32) *dbus.Error          { return nil }
func (trayMethods) SecondaryActivate(_, _ int32) *dbus.Error { return nil }
func (trayMethods) ContextMenu(_, _ int32) *dbus.Error       { return nil }
func (trayMethods) Scroll(_ int32, _ string) *dbus.Error     { return nil }

// trayProps is org.freedesktop.DBus.Properties of the item. godbus calls it on
// goroutines of its own; each call reads one published snapshot (TRAY-06).
type trayProps struct {
	published *atomic.Pointer[map[string]dbus.Variant]
}

// Get returns one property.
func (p trayProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	all, err := p.GetAll(iface)
	if err != nil {
		return dbus.Variant{}, err
	}
	v, ok := all[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{"unknown property"})
	}
	return v, nil
}

// GetAll returns every property, all of the same snapshot (TRAY-01). An
// empty interface name asks for the properties of the whole object, as the
// D-Bus specification's org.freedesktop.DBus.Properties allows, and the
// item's own interface is the only one that has any; the other interfaces
// the object really exports have none, so they return an empty map, and
// every other name is still unknown.
func (p trayProps) GetAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	switch iface {
	case ifaceTray, "":
		return *p.published.Load(), nil
	case ifaceProps, ifaceIntrospect, "org.freedesktop.DBus.Peer":
		return map[string]dbus.Variant{}, nil
	}
	return nil, dbus.NewError("org.freedesktop.DBus.Error.UnknownInterface", []any{"unknown interface"})
}

// noChangedSignal marks every property with the D-Bus annotation that says
// no PropertiesChanged signal follows a change: the item announces its own
// signals instead (TRAY-01, ADR 0053 §1 and §5). The attribute godbus's
// introspect package does not know is written as this annotation, which the
// specification defines as its equal.
var noChangedSignal = []introspect.Annotation{
	{Name: "org.freedesktop.DBus.Property.EmitsChangedSignal", Value: "false"},
}

// trayIntrospection describes the item's object; the watcher checks that the
// object answers (TRAY-01, ADR 0053 §1).
var trayIntrospection = introspect.NewIntrospectable(&introspect.Node{Interfaces: []introspect.Interface{
	{
		Name: ifaceTray,
		Methods: []introspect.Method{
			{Name: "Activate", Args: []introspect.Arg{{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"}}},
			{Name: "SecondaryActivate", Args: []introspect.Arg{{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"}}},
			{Name: "ContextMenu", Args: []introspect.Arg{{Name: "x", Type: "i", Direction: "in"}, {Name: "y", Type: "i", Direction: "in"}}},
			{Name: "Scroll", Args: []introspect.Arg{{Name: "delta", Type: "i", Direction: "in"}, {Name: "orientation", Type: "s", Direction: "in"}}},
		},
		Signals: []introspect.Signal{
			{Name: "NewStatus", Args: []introspect.Arg{{Name: "status", Type: "s"}}},
			{Name: "NewIcon"}, {Name: "NewAttentionIcon"}, {Name: "NewTitle"}, {Name: "NewToolTip"},
		},
		Properties: []introspect.Property{
			{Name: "Category", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "Id", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "Title", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "Status", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "WindowId", Type: "i", Access: "read", Annotations: noChangedSignal},
			{Name: "ItemIsMenu", Type: "b", Access: "read", Annotations: noChangedSignal},
			{Name: "Menu", Type: "o", Access: "read", Annotations: noChangedSignal},
			{Name: "IconName", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "IconThemePath", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "IconPixmap", Type: "a(iiay)", Access: "read", Annotations: noChangedSignal},
			{Name: "OverlayIconName", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "OverlayIconPixmap", Type: "a(iiay)", Access: "read", Annotations: noChangedSignal},
			{Name: "AttentionIconName", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "AttentionIconPixmap", Type: "a(iiay)", Access: "read", Annotations: noChangedSignal},
			{Name: "IconAccessibleDesc", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "AttentionAccessibleDesc", Type: "s", Access: "read", Annotations: noChangedSignal},
			{Name: "ToolTip", Type: "(sa(iiay)ss)", Access: "read", Annotations: noChangedSignal},
		},
	},
	{
		Name: ifaceProps,
		Methods: []introspect.Method{
			{Name: "Get", Args: []introspect.Arg{{Name: "interface", Type: "s", Direction: "in"},
				{Name: "property", Type: "s", Direction: "in"}, {Name: "value", Type: "v", Direction: "out"}}},
			{Name: "GetAll", Args: []introspect.Arg{{Name: "interface", Type: "s", Direction: "in"},
				{Name: "properties", Type: "a{sv}", Direction: "out"}}},
		},
	},
}})

// watcherOwner is who owned the watcher's name, by its unique name ("" for
// nobody), as told by the message with the arrival number seq: a
// NameOwnerChanged signal or the answer to GetNameOwner, with answer telling
// the two apart (TRAY-05, ADR 0053 §5). The zero value is a change signal, so
// the words the bus delivers need no marking.
type watcherOwner struct {
	owner  string
	seq    dbus.Sequence
	answer bool
}

// watcherChange returns what sig says about the watcher's owner; false when it
// is any other signal. Only the bus sends the real NameOwnerChanged: a client
// can send a copy straight to Apptrol, whatever the match rules say
// (TRAY-05, ADR 0018).
func watcherChange(sig *dbus.Signal) (watcherOwner, bool) {
	var name, oldOwner, newOwner string
	if sig.Name != busName+".NameOwnerChanged" || sig.Sender != busName ||
		dbus.Store(sig.Body, &name, &oldOwner, &newOwner) != nil || name != watcherName {
		return watcherOwner{}, false
	}
	return watcherOwner{owner: newOwner, seq: sig.Sequence}, true
}

// Why a registration failed: fixed texts, never the watcher's own (TRAY-07,
// LOG-12).
var (
	errTrayItem    = errors.New("the tray icon could not be prepared")
	errTrayMatch   = errors.New("changes of the status notifier watcher cannot be followed")
	errTrayOwner   = errors.New("the owner of the status notifier watcher is unknown")
	errTrayTimeout = errors.New("the status notifier watcher did not answer in time")
	errTrayRefused = errors.New("the status notifier watcher refused the tray icon")
	errTraySend    = errors.New("the registration could not be sent")
	errTrayUpdate  = errors.New("a change signal of the tray icon could not be sent")
)

// tray is the item on one connection. Only the tray goroutine uses it, except
// published, which property calls read (TRAY-06, ADR 0053 §5).
type tray struct {
	b       *Bus
	conn    *dbus.Conn
	signals *signalQueue
	ctx     context.Context // ends with the session

	images    map[trayImage][]trayPixmap
	shown     TrayStatus // what published has and the signals announced
	published atomic.Pointer[map[string]dbus.Variant]

	seen    watcherOwner // the newest word on the watcher's owner
	waiting bool         // "tray icon waits" was logged on this connection

	// The registration without an answer yet: reply is nil while there is
	// none. Dropping both makes a late answer unreadable, so it cannot count
	// for another owner (TRAY-05).
	reply  chan *dbus.Call
	cancel context.CancelFunc

	// withTimeout is context.WithTimeout; tests that hold back an answer
	// replace it, so their order does not depend on time (QA-11).
	withTimeout func(context.Context, time.Duration) (context.Context, context.CancelFunc)

	// What a failed retry repairs, all on one timer (TRAY-05, TRAY-06,
	// ADR 0053 §5): announceDue — a change signal could not be sent, so the
	// hosts may be out of date; matchFailed — the owner-change match is not
	// in place; ownerFailed — the owner question failed and must be asked
	// again. retry is the one timer's channel, nil while nothing is open;
	// retryAfter is time.After, replaced by the tests (QA-11).
	announceDue bool
	matchFailed bool
	ownerFailed bool
	retry       <-chan time.Time
	retryAfter  func(time.Duration) <-chan time.Time
}

// startTray starts the tray goroutine for one connection. stop asks it to end;
// stopped is closed once it has. Without a signal queue there is no tray, as
// its watcher could not be followed.
func (b *Bus) startTray(ctx context.Context, conn *dbus.Conn, signals *signalQueue) (stop func(), stopped <-chan struct{}) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	if signals == nil {
		close(done)
		return cancel, done
	}
	go func() {
		defer close(done)
		newTray(ctx, b, conn, signals).run()
	}()
	return cancel, done
}

func newTray(ctx context.Context, b *Bus, conn *dbus.Conn, signals *signalQueue) *tray {
	return &tray{b: b, conn: conn, signals: signals, ctx: ctx,
		withTimeout: context.WithTimeout, retryAfter: time.After}
}

// run exports and registers the item, then follows the status and the watcher
// until the session ends. Nothing it does ends the session: a tray failure
// never reaches the players (TRAY-06).
func (t *tray) run() {
	defer t.dropRegistration()
	closed := t.conn.Context().Done()
	for t.b.tray.Load() == nil { // no icon before the first SetTray
		select {
		case <-t.ctx.Done():
			return
		case <-closed:
			return
		case <-t.b.trayWake:
		}
	}
	// Exported before the registration: the watcher checks that the item
	// answers (TRAY-05).
	if !t.export() {
		return
	}
	t.findWatcher()
	for {
		select {
		case <-t.ctx.Done():
			return
		case <-closed:
			return
		case <-t.b.trayWake:
			t.show(*t.b.tray.Load())
		case <-t.signals.watcherReady:
			t.follow(t.signals.takeWatcher())
		case call := <-t.reply:
			t.answered(call)
		case <-t.retry:
			t.retryTick()
		}
	}
}

// export publishes the current status and puts the item on the connection. No
// signal is needed: hosts read the item once it is registered (TRAY-01).
func (t *tray) export() bool {
	images, err := trayImages()
	if err != nil {
		t.failed(errTrayItem)
		return false
	}
	t.images = images
	t.publish(*t.b.tray.Load())
	for iface, object := range map[string]any{
		ifaceTray:       trayMethods{},
		ifaceProps:      trayProps{&t.published},
		ifaceIntrospect: trayIntrospection,
	} {
		if err := t.conn.Export(object, trayPath, iface); err != nil {
			t.failed(errTrayItem)
			return false
		}
	}
	return true
}

func (t *tray) publish(st TrayStatus) {
	properties := trayProperties(st, t.images)
	t.published.Store(&properties)
	t.shown = st
}

// show publishes st and announces what changed. Property calls see only
// published values, never one still waiting: with OK → Problem → OK set in a
// row, only the last one is seen here and nothing changes, and a host that had
// read Problem in between would keep it, as no signal follows (TRAY-06).
//
// While an announcement failed, every change signal of the item is sent for
// the current status — also without a change — until one whole round of them
// went through: a host may have read anything in between, so a difference
// would be wrong (TRAY-06, ADR 0053 §5).
func (t *tray) show(st TrayStatus) {
	old := t.shown
	if st == old && !t.announceDue {
		return
	}
	if st != old {
		t.publish(st)
	}
	var signals []traySignal
	if t.announceDue {
		signals = trayAllSignals(st)
	} else {
		signals = traySignals(old, st)
	}
	t.sendSignals(signals)
}

// sendSignals sends the item's change signals and remembers, when one of
// them could not be sent, that the hosts may be out of date: the one retry
// timer then sends them all again. One that fails does not hold back the
// others, so hosts are told as much as can be sent. The failure is logged once
// until a whole round went through, and nothing is sent once the session has
// ended (TRAY-06, TRAY-07).
func (t *tray) sendSignals(signals []traySignal) {
	failed := false
	for _, s := range signals {
		if t.ended() {
			return
		}
		if t.conn.Emit(trayPath, ifaceTray+"."+s.name, s.args...) != nil {
			failed = true
		}
	}
	if failed && !t.announceDue && !t.ended() {
		t.b.log.Debug("tray icon update failed", logattr.Error(logattr.ErrTrayUpdate, errTrayUpdate))
	}
	t.announceDue = failed
	t.armRetry()
}

// ended reports whether the session or its connection has ended. The select in
// run takes any case that is ready, so one that sends or logs asks first
// (TRAY-06).
func (t *tray) ended() bool { return t.ctx.Err() != nil || t.conn.Context().Err() != nil }

// findWatcher asks who owns the watcher's name. The match comes first, so an
// owner that appears in between is not missed; the newer of the answer and the
// changes received meanwhile then counts (TRAY-05, ADR 0053 §5).
//
//	match added
//	"" → A   number 5  ─┐
//	answer A number 7  ─┴► 7 is newer: register with A once
//
//	answer A number 5  ─┐
//	A → B    number 7  ─┴► 7 is newer: register with B, never call A
func (t *tray) findWatcher() {
	t.addMatch()
	// Also when the match failed: a watcher that already runs can still
	// show the icon (TRAY-05).
	t.askOwner()
}

// addMatch adds the owner-change match. A failure is logged once and left to
// the one retry timer, which repeats it for as long as the connection lives
// (TRAY-05).
func (t *tray) addMatch() {
	ctx, cancel := t.withTimeout(t.ctx, callTimeout)
	err := t.conn.AddMatchSignalContext(ctx,
		dbus.WithMatchSender(busName), dbus.WithMatchInterface(busName), dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, watcherName))
	cancel()
	if err == nil {
		t.matchFailed = false
		t.armRetry()
		return
	}
	if !t.matchFailed { // once until it succeeds (TRAY-07)
		t.failed(errTrayMatch)
	}
	t.matchFailed = true
	t.armRetry()
}

// askOwner asks who owns the watcher's name. NameHasNoOwner is an answer —
// there is no watcher — not a failure; a real failure is logged once and
// left to the one retry timer, and never counts as "no watcher" (TRAY-05).
func (t *tray) askOwner() {
	ctx, cancel := t.withTimeout(t.ctx, callTimeout)
	owner, seq, err := askOwner(ctx, t.conn, watcherName)
	cancel()
	if err == nil || errorName(err) == "org.freedesktop.DBus.Error.NameHasNoOwner" {
		t.ownerFailed = false
		t.armRetry()
		t.follow(watcherOwner{owner: owner, seq: seq, answer: true}, t.signals.takeWatcher())
		return
	}
	if !t.ownerFailed { // once until it succeeds (TRAY-07)
		t.failed(errTrayOwner)
	}
	t.ownerFailed = true
	t.armRetry()
}

// armRetry arms the one retry timer while anything is open — a failed
// announcement, match or owner question — and stops it when nothing is
// (TRAY-05, TRAY-06).
func (t *tray) armRetry() {
	if t.announceDue || t.matchFailed || t.ownerFailed {
		if t.retry == nil {
			t.retry = t.retryAfter(retryDelay)
		}
		return
	}
	t.retry = nil
}

// retryTick repeats what failed on this connection, once the retry timer
// fired: the item's change signals, the owner-change match, the owner
// question. The match is repeated first, and the owner is asked again
// whatever the match gave — also while it keeps failing: a watcher that
// already runs can still show the icon, and the same owner changes nothing,
// so this is safe (TRAY-05). A registration that was refused or did not
// answer is not tried again before the next owner change or reconnect
// (TRAY-05, TRAY-06, ADR 0053 §5).
func (t *tray) retryTick() {
	t.retry = nil
	if t.ended() {
		return
	}
	if t.announceDue {
		t.sendSignals(trayAllSignals(t.shown))
	}
	ask := t.matchFailed || t.ownerFailed
	if t.matchFailed {
		t.addMatch()
	}
	if ask {
		t.askOwner()
	}
}

// follow acts on the words taken — a real owner-change signal, or the answer
// to the owner question — and reports whether it acted: it registers with the
// new owner, or waits for one. A change signal newer than anything the tray
// knew always counts, also to the same owner: a watcher that released and
// re-took its name has lost the item, so the waiting registration is dropped
// and the item registers again — however many words say so, exactly once.
// Only an answer that names the known owner, with no newer signal among the
// words taken with it, changes nothing and drops no registration that still
// waits for its answer (TRAY-05, ADR 0053 §5).
func (t *tray) follow(told ...watcherOwner) bool {
	// A queued word can be handled after the session ended; it must not
	// register or log anything then (TRAY-06).
	if t.ended() {
		return false
	}
	known := t.seen
	for _, w := range told {
		if w.seq > t.seen.seq {
			t.seen = w
		}
	}
	act := known.seq == 0 // the first word ever counts, also with no watcher
	for _, w := range told {
		if !w.answer && w.seq > known.seq {
			act = true // a newer signal: the same owner registers again
		}
	}
	if !act && t.seen.owner != known.owner {
		act = true
	}
	if !act {
		return false
	}
	t.dropRegistration()
	if t.seen.owner != "" {
		t.register(t.seen.owner)
	} else if !t.waiting {
		t.waiting = true
		t.b.log.Debug("no status notifier watcher; tray icon waits")
	}
	return true
}

// register asks the watcher's owner to show the item, through its unique name
// and without starting a service (TRAY-05, DESK-03). The answer arrives in the
// goroutine's select, so changes go on being announced while the watcher keeps
// it waiting (TRAY-06).
func (t *tray) register(owner string) {
	ctx, cancel := t.withTimeout(t.ctx, callTimeout)
	t.reply, t.cancel = make(chan *dbus.Call, 1), cancel
	t.conn.Object(owner, watcherPath).GoWithContext(ctx, watcherRegister, dbus.FlagNoAutoStart, t.reply, string(trayPath))
}

// dropRegistration forgets the registration without an answer, if there is one.
func (t *tray) dropRegistration() {
	if t.cancel != nil {
		t.cancel()
	}
	t.reply, t.cancel = nil, nil
}

// answered handles the watcher's answer. An owner change that arrived before
// it can still be waiting, as select takes either first; the answer is then
// from a former owner and does not count (TRAY-05). A failure is not tried
// again before the next owner change or reconnect.
func (t *tray) answered(call *dbus.Call) {
	if t.follow(t.signals.takeWatcher()) {
		return
	}
	t.dropRegistration()
	switch {
	case call.Err == nil:
		// The reply may be taken only after the connection closed or the
		// session ended: it does not count then, as failed() says (TRAY-05,
		// TRAY-07).
		if !t.ended() {
			t.b.log.Debug("tray icon registered")
		}
	case errors.Is(call.Err, context.DeadlineExceeded):
		t.failed(errTrayTimeout)
	case errorName(call.Err) != "":
		t.failed(errTrayRefused)
	default:
		t.failed(errTraySend)
	}
}

// failed logs that the icon could not be registered, unless the session is
// ending, which is why the call failed (TRAY-07, ADR 0053 §6).
func (t *tray) failed(err error) {
	if t.ended() {
		return
	}
	t.b.log.Debug("tray icon registration failed", logattr.Error(logattr.ErrTrayRegister, err))
}
