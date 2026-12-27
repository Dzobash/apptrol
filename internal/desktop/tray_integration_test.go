package desktop

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// Integration tests of the tray item with a fake watcher on the private bus of
// `make test-desktop` (ADR 0053 §8, QA-13). Orders that a real bus cannot be
// held to are tested in tray_test.go.

// registration is one RegisterStatusNotifierItem call as the watcher sees it.
type registration struct {
	sender string
	path   string
	// item is the item's GetAll answer, read before the call is answered, as
	// Plasma's watcher checks the item; empty if it did not answer.
	item map[string]dbus.Variant
}

// fakeWatcher is a StatusNotifierWatcher on its own connection.
type fakeWatcher struct {
	conn  *dbus.Conn
	calls chan registration
	hold  <-chan struct{} // the answer waits until it is closed; nil answers at once
	fail  *dbus.Error
}

type watcherMethods struct{ w *fakeWatcher }

func (m watcherMethods) RegisterStatusNotifierItem(sender dbus.Sender, path string) *dbus.Error {
	r := registration{sender: string(sender), path: path}
	_ = m.w.conn.Object(r.sender, dbus.ObjectPath(path)).Call(ifaceProps+".GetAll", 0, ifaceTray).Store(&r.item)
	m.w.calls <- r
	if m.w.hold != nil {
		<-m.w.hold
	}
	return m.w.fail
}

// newWatcher exports a watcher on conn and takes the watcher's name; flags may
// allow or ask for a handover. The name is given back before the next test.
func newWatcher(t *testing.T, conn *dbus.Conn, flags dbus.RequestNameFlags, hold <-chan struct{}, fail *dbus.Error) *fakeWatcher {
	t.Helper()
	w := &fakeWatcher{conn: conn, calls: make(chan registration, 16), hold: hold, fail: fail}
	if err := conn.Export(watcherMethods{w}, watcherPath, watcherName); err != nil {
		t.Fatal(err)
	}
	requestName(t, conn, watcherName, flags)
	t.Cleanup(func() { _, _ = conn.ReleaseName(watcherName) })
	return w
}

// registered waits for the item's registration and returns the item as the
// watcher read it.
func (w *fakeWatcher) registered(h *harness) map[string]dbus.Variant {
	h.t.Helper()
	select {
	case r := <-w.calls:
		if r.sender != h.unique() || r.path != string(trayPath) {
			h.t.Fatalf("registered %s %s, want %s %s", r.sender, r.path, h.unique(), trayPath)
		}
		if len(r.item) == 0 {
			h.t.Fatal("the item did not answer the watcher during its registration")
		}
		return r.item
	case <-time.After(5 * time.Second):
		h.t.Fatalf("no registration; log:\n%s", h.log.String())
		return nil
	}
}

// item reads every property of the tray item over conn, as a host does.
func (h *harness) item(conn *dbus.Conn) map[string]dbus.Variant {
	h.t.Helper()
	var all map[string]dbus.Variant
	if err := conn.Object(h.unique(), trayPath).Call(ifaceProps+".GetAll", 0, ifaceTray).Store(&all); err != nil {
		h.t.Fatal(err)
	}
	return all
}

// The image each level of these tests' statuses must show, written out here
// so a swapped mapping or image fails in the integration tests too (TRAY-04).
var statusImages = map[TrayLevel]trayImage{
	TrayOK:      trayImageNormal,
	TrayWarning: trayImageWarning,
	TrayProblem: trayImageProblem,
}

// checkItem compares every property that depends on the status with st.
func checkItem(t *testing.T, all map[string]dbus.Variant, st TrayStatus) {
	t.Helper()
	for name, want := range map[string]string{
		"Title": st.Title, "IconAccessibleDesc": st.Title, "AttentionAccessibleDesc": st.Title,
		"Status": st.Level.itemStatus(),
	} {
		if got := all[name].Value(); got != want {
			t.Errorf("%s = %v, want %q", name, got, want)
		}
	}
	var tip trayToolTip
	if err := dbus.Store([]any{all["ToolTip"].Value()}, &tip); err != nil {
		t.Fatal(err)
	}
	if tip.Title != "Apptrol" || tip.Text != st.Text || tip.IconName != "" || len(tip.IconPixmap) != 0 {
		t.Errorf("ToolTip = %+v, want Apptrol: %q", tip, st.Text)
	}
	want, err := trayPixmaps(statusImages[st.Level])
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"IconPixmap", "AttentionIconPixmap"} {
		var got []trayPixmap
		if err := dbus.Store([]any{all[name].Value()}, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Fatalf("%s has %d sizes, want %d", name, len(got), len(want))
		}
		for i := range want {
			if got[i].Width != want[i].Width || got[i].Height != want[i].Height || string(got[i].Data) != string(want[i].Data) {
				t.Errorf("%s at %d px is not the image of %v", name, want[i].Width, st.Level)
			}
		}
	}
}

// The item is registered under its path, answers while it is being registered,
// has every fixed property, does nothing when clicked and has no menu
// (TRAY-01, TRAY-05, ADR 0053 §1).
func TestIntegration_TRAY01_TheItemIsExportedAndRegistered(t *testing.T) {
	requireBus(t)
	w := newWatcher(t, connect(t), 0, nil, nil)
	h := runBus(t, "")
	h.bus.SetTray(trayMissing)
	all := w.registered(h)
	checkItem(t, all, trayMissing)
	for name, want := range map[string]any{
		"Category": "ApplicationStatus", "Id": "apptrol", "WindowId": int32(0), "ItemIsMenu": false,
		"Menu": dbus.ObjectPath("/NO_DBUSMENU"), "IconName": "", "IconThemePath": "",
		"OverlayIconName": "", "AttentionIconName": "",
	} {
		if got := all[name].Value(); got != want {
			t.Errorf("%s = %#v, want %#v", name, got, want)
		}
	}
	var overlay []trayPixmap
	if err := dbus.Store([]any{all["OverlayIconPixmap"].Value()}, &overlay); err != nil || len(overlay) != 0 {
		t.Errorf("OverlayIconPixmap = %v, %v, want none", overlay, err)
	}
	h.waitForLog("tray icon registered", "level=DEBUG", "apptrol.component=desktop")

	host := connect(t)
	item := host.Object(h.unique(), trayPath)
	for method, args := range map[string][]any{
		"Activate": {int32(1), int32(2)}, "SecondaryActivate": {int32(1), int32(2)},
		"ContextMenu": {int32(1), int32(2)}, "Scroll": {int32(120), "vertical"},
	} {
		if err := item.Call(ifaceTray+"."+method, 0, args...).Err; err != nil {
			t.Errorf("%s: %v", method, err)
		}
	}
	var xml string
	if err := item.Call(ifaceIntrospect+".Introspect", 0).Store(&xml); err != nil || !strings.Contains(xml, ifaceTray) {
		t.Errorf("Introspect = %q, %v", xml, err)
	}
	if v, err := item.GetProperty(ifaceTray + ".Id"); err != nil || v.Value() != "apptrol" {
		t.Errorf("Get Id = %v, %v", v, err)
	}
	if _, err := item.GetProperty(ifaceTray + ".Missing"); errorName(err) != "org.freedesktop.DBus.Error.UnknownProperty" {
		t.Errorf("Get of an unknown property: %v", err)
	}
	if err := item.Call(ifaceProps+".GetAll", 0, "org.example.Other").Err; errorName(err) != "org.freedesktop.DBus.Error.UnknownInterface" {
		t.Errorf("GetAll of another interface: %v", err)
	}
	if err := host.Object(h.unique(), noMenu).Call("com.canonical.dbusmenu.GetLayout", 0, int32(0), int32(-1), []string{}).Err; err == nil {
		t.Error("something answers at the no-menu path")
	}
}

// A watcher that starts after Apptrol, and one that takes over later, get the
// item; no watcher is started for it (TRAY-05, DESK-03, ADR 0053 §8).
func TestIntegration_TRAY05_LateAndNewWatchers(t *testing.T) {
	requireBus(t)
	h := runBus(t, "")
	h.bus.SetTray(trayRunning)
	h.waitForLog("no status notifier watcher; tray icon waits")

	first := newWatcher(t, connect(t), dbus.NameFlagAllowReplacement, nil, nil)
	checkItem(t, first.registered(h), trayRunning)
	second := newWatcher(t, connect(t), dbus.NameFlagReplaceExisting, nil, nil)
	checkItem(t, second.registered(h), trayRunning)
}

// A watcher that never answers does not keep the next one waiting, and its
// late answer does not count as a registration (TRAY-05, ADR 0053 §8).
func TestIntegration_TRAY05_ANewWatcherWhileTheOldOneIsSilent(t *testing.T) {
	requireBus(t)
	hold := make(chan struct{})
	silent := newWatcher(t, connect(t), dbus.NameFlagAllowReplacement, hold, nil)
	h := runBus(t, "")
	h.bus.SetTray(trayRunning)
	silent.registered(h)
	next := newWatcher(t, connect(t), dbus.NameFlagReplaceExisting, nil, nil)
	next.registered(h)
	h.waitForLog("tray icon registered")
	close(hold)
	h.item(next.conn) // the connection still answers
	if n := h.count("tray icon registered"); n != 1 {
		t.Errorf("registered %d times, want 1; log:\n%s", n, h.log.String())
	}
}

// The bus restarts while the watcher still owes its answer. On the new
// connection the item is exported and registered again without another SetTray
// than the one made meanwhile (TRAY-05, DESK-02, ADR 0053 §5 and §8).
func TestIntegration_TRAY05_RegisteredAgainAfterAReconnect(t *testing.T) {
	requireBus(t)
	address := "unix:path=" + filepath.Join(t.TempDir(), "bus")
	daemon := startDaemon(t, address)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	silent := newWatcher(t, connectAt(t, address), 0, hold, nil)
	h := runBus(t, address)
	h.snapshot()
	h.bus.SetTray(trayRunning)
	silent.registered(h)

	_ = daemon.Process.Kill()
	_ = daemon.Wait()
	if ev := h.next(); ev != (mixer.DesktopDisconnected{}) {
		t.Fatalf("after disconnect: %v, want DesktopDisconnected", ev)
	}
	h.bus.SetTray(trayOutage)
	startDaemon(t, address)
	h.snapshot()
	w := newWatcher(t, connectAt(t, address), 0, nil, nil)
	checkItem(t, w.registered(h), trayOutage)
	h.waitForLog("tray icon registered")
	if n := h.count("tray icon registered"); n != 1 {
		t.Errorf("registered %d times, want only on the new connection; log:\n%s", n, h.log.String())
	}
}

// A watcher that refuses the item is logged with a fixed text, and media
// players are still followed (TRAY-06, TRAY-07, LOG-12).
func TestIntegration_TRAY07_ARefusedItemIsLogged(t *testing.T) {
	requireBus(t)
	player := newPlayer(t, "apptroltest_tray_refused", "Player", "", "Paused")
	w := newWatcher(t, connect(t), 0, nil, dbus.MakeFailedError(errors.New("private text of the watcher")))
	h := runBus(t, "")
	h.snapshot()
	h.bus.SetTray(trayRunning)
	w.registered(h)
	h.waitForLog("tray icon registration failed", "level=DEBUG", "error.type=tray_register_failed")
	if h.count("private text") != 0 {
		t.Errorf("the watcher's own text is in the log:\n%s", h.log.String())
	}
	player.setStatus("Playing")
	if ev := h.next(); ev != (mixer.PlayerStatusChanged{BusName: player.name, Status: "Playing"}) {
		t.Fatalf("after play: %v", ev)
	}
}

// While the watcher withholds its answer, a media command reaches its player,
// the player's change reaches the mixer, hosts hear of a new level and read
// it, and Run ends when it is asked to (TRAY-06, ADR 0053 §8).
func TestIntegration_TRAY06_AWithheldAnswerHoldsNothingUp(t *testing.T) {
	requireBus(t)
	player := newPlayer(t, "apptroltest_tray_withheld", "Player", "", "Playing")
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	w := newWatcher(t, connect(t), 0, hold, nil)
	h := runBus(t, "")
	h.snapshot()
	h.bus.SetTray(trayMissing)
	w.registered(h)

	host := connect(t)
	if err := host.AddMatchSignal(dbus.WithMatchSender(h.unique()), dbus.WithMatchInterface(ifaceTray)); err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 16)
	host.Signal(signals)
	h.bus.SetTray(trayOutage)
	for i, name := range []string{"NewStatus", "NewIcon", "NewAttentionIcon", "NewTitle", "NewToolTip"} {
		var sig *dbus.Signal
		select {
		case sig = <-signals:
		case <-time.After(5 * time.Second):
			t.Fatalf("no %s signal", name)
		}
		if sig.Name != ifaceTray+"."+name || sig.Path != trayPath {
			t.Fatalf("signal %d = %s %s, want %s", i, sig.Path, sig.Name, name)
		}
		if name == "NewStatus" {
			if len(sig.Body) != 1 || sig.Body[0] != "NeedsAttention" {
				t.Errorf("NewStatus carries %v", sig.Body)
			}
			checkItem(t, h.item(host), trayOutage)
		} else if len(sig.Body) != 0 {
			t.Errorf("%s carries %v, want nothing", name, sig.Body)
		}
	}

	if err := h.bus.Apply(mixer.PlayerCommand{BusName: player.name, Connection: player.conn.Names()[0],
		BusSession: h.session(), Command: mixer.CommandPause}); err != nil {
		t.Fatal(err)
	}
	if ev := h.next(); ev != (mixer.PlayerStatusChanged{BusName: player.name, Status: "Paused"}) {
		t.Fatalf("after pause: %v", ev)
	}
	h.cancel()
	waitClosed(t, h.done)
	if n := h.count("tray icon registered"); n != 0 {
		t.Errorf("a withheld answer was logged as a registration:\n%s", h.log.String())
	}
}

// GetAll never mixes two statuses while they change (TRAY-01, TRAY-06).
func TestIntegration_TRAY06_GetAllIsOneSnapshot(t *testing.T) {
	requireBus(t)
	w := newWatcher(t, connect(t), 0, nil, nil)
	h := runBus(t, "")
	h.bus.SetTray(trayRunning)
	w.registered(h)

	stop, stopped := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(stop); <-stopped })
	go func() {
		defer close(stopped)
		for {
			for _, st := range []TrayStatus{trayOutage, trayRunning} {
				select {
				case <-stop:
					return
				default:
					h.bus.SetTray(st)
				}
			}
		}
	}()
	seen := map[string]bool{}
	deadline := time.Now().Add(10 * time.Second)
	for reads := 0; reads < 40 || len(seen) < 2; reads++ {
		if time.Now().After(deadline) {
			t.Fatalf("read only %d of 2 statuses in %d reads", len(seen), reads)
		}
		all := h.item(w.conn)
		st := trayRunning
		if all["Status"].Value() == "NeedsAttention" {
			st = trayOutage
		}
		seen[st.Title] = true
		checkItem(t, all, st)
		if t.Failed() {
			break
		}
	}
}
