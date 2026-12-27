package desktop

// Integration tests that need the tray item and the on-screen display on one
// connection at once (ADR 0052, ADR 0053, QA-13, `make test-desktop`).

import (
	"testing"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// The bus restarts while both run on it. On the new connection the tray item
// registers again — through the display's signal handler, which must pass the
// watcher's owner change on to the queue's watcher slot — and a notification
// reaches the new daemon (TRAY-05, OSD-18, DESK-02).
func TestIntegration_TRAY05_OSD18_TrayAndNotificationsAfterAReconnect(t *testing.T) {
	bus := newOSDPrivateBus(t)
	w := newWatcher(t, connectAt(t, bus.address), 0, nil, nil)
	d := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h := runOSDBus(t, bus.address)
	h.snapshot() // the first connection's, before the restart's
	o := h.bus.OSD()
	o.SetScreen(mixer.ScreenUnlocked)
	d.waitSeen(h)
	h.bus.SetTray(trayRunning)
	checkItem(t, w.registered(h), trayRunning)
	o.Show(appLevel(11))
	d.waitFor(h, "App: 11 %")
	h.waitForSent(1)

	bus.kill()
	if ev := h.next(); ev != (mixer.DesktopDisconnected{}) {
		t.Fatalf("after disconnect: %v, want DesktopDisconnected", ev)
	}
	// What the status already is when the bus returns: the icon on the new
	// connection shows it without another SetTray.
	h.bus.SetTray(trayOutage)
	bus.start()
	h.snapshot()
	h.waitForLog("no status notifier watcher; tray icon waits")

	// A watcher that appears now: its owner change must pass the display's
	// handler and reach the tray goroutine's own slot.
	w2 := newWatcher(t, connectAt(t, bus.address), 0, nil, nil)
	checkItem(t, w2.registered(h), trayOutage)

	d2 := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h.waitConnected()
	d2.waitSeen(h)
	o.Show(appLevel(12))
	d2.waitFor(h, "App: 12 %")
	h.waitForSent(2)
}
