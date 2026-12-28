package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// Integration tests of the on-screen display with a fake notification daemon
// (QA-13, `make test-desktop`). Each has a bus of its own that knows no installed
// service: a first Notify may start a daemon (OSD-18), and on the bus of
// dbus-run-session that would be the desktop's real one. Orders that a real bus
// cannot be held to are tested in osd_test.go.

const osdBusConfig = `<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>%s</listen>
  <servicedir>%s</servicedir>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`

// osdPrivateBus is a session bus of the test's own.
type osdPrivateBus struct {
	t                         *testing.T
	address, config, services string
	daemon                    *exec.Cmd
}

func newOSDPrivateBus(t *testing.T) *osdPrivateBus {
	t.Helper()
	requireBus(t)
	dir := t.TempDir()
	p := &osdPrivateBus{t: t, address: "unix:path=" + filepath.Join(dir, "bus"),
		config: filepath.Join(dir, "bus.conf"), services: filepath.Join(dir, "services")}
	if err := os.Mkdir(p.services, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.config, fmt.Appendf(nil, osdBusConfig, p.address, p.services), 0o600); err != nil {
		t.Fatal(err)
	}
	p.start()
	t.Cleanup(p.kill)
	return p
}

func (p *osdPrivateBus) start() {
	p.t.Helper()
	p.daemon = exec.Command("dbus-daemon", "--nofork", "--nopidfile", "--config-file="+p.config)
	p.daemon.Env = append(os.Environ(), osdHelperEnv+"=1")
	if err := p.daemon.Start(); err != nil {
		p.t.Skipf("dbus-daemon not available: %v", err)
	}
	osdEventually(p.t, "the bus to start", func() bool {
		c, err := dbus.Connect(p.address)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	})
}

func (p *osdPrivateBus) kill() {
	_ = p.daemon.Process.Kill()
	_ = p.daemon.Wait()
}

// install makes the test's own program the service for the daemon's name.
func (p *osdPrivateBus) install() {
	p.t.Helper()
	program, err := os.Executable()
	if err != nil {
		p.t.Fatal(err)
	}
	service := fmt.Sprintf("[D-BUS Service]\nName=%s\nExec=%q -test.run=^TestOSDHelperDaemon$\n", notificationsName, program)
	if err := os.WriteFile(filepath.Join(p.services, notificationsName+".service"), []byte(service), 0o600); err != nil {
		p.t.Fatal(err)
	}
}

// runOSDBus is runBus with the display in use.
func runOSDBus(t *testing.T, address string) *harness {
	t.Helper()
	return runBusWith(t, address, func(b *Bus) { b.OSD() })
}

func osdEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("waited 10 s for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// osdShown is a notification of the fake daemon, and Notify's arguments.
type osdShown struct {
	Replaces uint32
	Summary  string
	Hints    map[string]dbus.Variant
	Expire   int32
}

// osdDaemon is a notification daemon on its own connection.
type osdDaemon struct {
	conn *dbus.Conn
	hold <-chan struct{} // Notify answers once it is closed; nil = at once

	mu     sync.Mutex
	lastID uint32
	screen map[uint32]osdShown
	seen   []osdShown // every Notify, in order
}

// osdDaemonMethods is the daemon's object.
type osdDaemonMethods struct{ d *osdDaemon }

func (m osdDaemonMethods) Notify(_ string, replaces uint32, _, summary, _ string, _ []string,
	hints map[string]dbus.Variant, expire int32) (uint32, *dbus.Error) {
	m.d.mu.Lock()
	id := replaces
	if _, live := m.d.screen[id]; !live {
		m.d.lastID++
		id = m.d.lastID
	}
	n := osdShown{Replaces: replaces, Summary: summary, Hints: hints, Expire: expire}
	m.d.screen[id] = n
	m.d.seen = append(m.d.seen, n)
	m.d.mu.Unlock()
	if m.d.hold != nil {
		<-m.d.hold
	}
	return id, nil
}

// CloseNotification answers also when it is asked not to, as a careless service may do.
func (m osdDaemonMethods) CloseNotification(call dbus.Message, id uint32) *dbus.Error {
	if call.Flags&dbus.FlagNoReplyExpected != 0 {
		m.d.conn.Send(&dbus.Message{Type: dbus.TypeMethodReply, Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldDestination: call.Headers[dbus.FieldSender],
			dbus.FieldReplySerial: dbus.MakeVariant(call.Serial()),
		}}, nil)
	}
	if !m.d.close(id, closedByCall) {
		return dbus.NewError("org.freedesktop.Notifications.Error.Private", nil)
	}
	return nil
}

// newOSDDaemon starts a daemon that takes the name.
func newOSDDaemon(t *testing.T, conn *dbus.Conn, flags dbus.RequestNameFlags, hold <-chan struct{}) *osdDaemon {
	t.Helper()
	d := &osdDaemon{conn: conn, hold: hold, screen: map[uint32]osdShown{}}
	if err := conn.Export(osdDaemonMethods{d}, notificationsPath, notificationsName); err != nil {
		t.Fatal(err)
	}
	requestName(t, conn, notificationsName, flags)
	return d
}

func (d *osdDaemon) close(id uint32, reason closeReason) bool {
	d.mu.Lock()
	_, live := d.screen[id]
	delete(d.screen, id)
	d.mu.Unlock()
	if live {
		_ = d.conn.Emit(notificationsPath, notificationsName+".NotificationClosed", id, uint32(reason))
	}
	return live
}

// texts returns what is on screen, sorted.
func (d *osdDaemon) texts() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	texts := []string{}
	for _, n := range d.screen {
		texts = append(texts, n.Summary)
	}
	slices.Sort(texts)
	return texts
}

func (d *osdDaemon) idOf(summary string) uint32 {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, n := range d.screen {
		if n.Summary == summary {
			return id
		}
	}
	return 0
}

func (d *osdDaemon) waitFor(h *harness, texts ...string) {
	h.t.Helper()
	osdEventually(h.t, fmt.Sprintf("%q on screen", texts), func() bool { return slices.Equal(d.texts(), texts) })
}

// waitSeen waits until Apptrol knows that d is the daemon. What is reported before
// that can go to the one before, or nowhere.
func (d *osdDaemon) waitSeen(h *harness) {
	h.t.Helper()
	o := h.bus.OSD()
	osdEventually(h.t, "Apptrol to see the daemon", func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.state.owner == d.conn.Names()[0]
	})
}

func (d *osdDaemon) all() []osdShown {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.seen)
}

// waitConnected waits until the display knows whether there is a daemon.
func (h *harness) waitConnected() {
	h.t.Helper()
	o := h.bus.OSD()
	osdEventually(h.t, "the display to be connected", func() bool {
		o.mu.Lock()
		defer o.mu.Unlock()
		return o.state.connected
	})
}

// waitForSent waits until n notifications are acknowledged.
func (h *harness) waitForSent(n int) {
	h.t.Helper()
	osdEventually(h.t, fmt.Sprintf("%d acknowledged notifications", n), func() bool { return h.count("on-screen event sent") >= n })
}

// Shown, replaced, closed by the user, locked and withdrawn on a real bus, with
// every argument in the type that daemons read (OSD-13, OSD-17, OSD-18, OSD-21).
func TestIntegration_OSD13_ShowsReplacesAndCloses(t *testing.T) {
	bus := newOSDPrivateBus(t)
	d := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h := runOSDBus(t, bus.address)
	o := h.bus.OSD()
	o.SetScreen(mixer.ScreenUnlocked)

	d.waitSeen(h)
	o.Show(appLevel(150))
	d.waitFor(h, "App: 150 %")
	h.waitForSent(1)
	o.Show(appLevel(0))
	d.waitFor(h, "App: 0 %") // in place of the first
	h.waitForSent(2)

	d.close(d.idOf("App: 0 %"), closedDismissed)
	h.waitForLog("notification closed; replaces id forgotten", "apptrol.osd.close_reason=dismissed")
	o.Show(appLevel(7))
	d.waitFor(h, "App: 7 %")
	h.waitForSent(3)

	o.AudioOutage(true)
	d.waitFor(h, "App: 7 %", audioWarningText)
	h.waitForSent(4)
	o.SetScreen(mixer.ScreenLocked)
	o.Show(appLevel(8))
	d.waitFor(h, audioWarningText, "Volume: 8 %")
	h.waitForSent(5)
	o.AudioOutage(false)
	d.waitFor(h, "Volume: 8 %")

	hints := func(percent int32) map[string]dbus.Variant {
		return map[string]dbus.Variant{"value": dbus.MakeVariant(percent)}
	}
	for i, want := range []osdShown{
		{0, "App: 150 %", hints(150), -1},
		{1, "App: 0 %", hints(0), -1},
		{0, "App: 7 %", hints(7), -1},
		{0, audioWarningText, map[string]dbus.Variant{"urgency": dbus.MakeVariant(byte(2))}, 0},
	} {
		if got := d.all()[i]; fmt.Sprint(got) != fmt.Sprint(want) || !sameTypes(got.Hints, want.Hints) {
			t.Errorf("Notify %d = %+v, want %+v", i, got, want)
		}
	}
}

func sameTypes(a, b map[string]dbus.Variant) bool {
	for name, v := range a {
		if v.Signature() != b[name].Signature() {
			return false
		}
	}
	return len(a) == len(b)
}

// A daemon that leaves a Notify unanswered holds up only the display: a media player's
// change still arrives, and a command still reaches the player (OSD-28, MEDIA-01,
// MEDIA-04).
func TestIntegration_OSD28_PlayersWorkWhileTheDaemonIsSilent(t *testing.T) {
	bus := newOSDPrivateBus(t)
	player := exportPlayer(t, connectAt(t, bus.address), mprisPrefix+"apptroltest_osd", "Example", "", "Paused")
	requestName(t, player.conn, player.name, 0)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	silent := newOSDDaemon(t, connectAt(t, bus.address), 0, hold)
	h := runOSDBus(t, bus.address)
	h.snapshot()
	h.bus.OSD().AudioOutage(true)
	silent.waitFor(h, audioWarningText)

	player.setStatus("Playing")
	if ev := h.next(); ev != (mixer.PlayerStatusChanged{BusName: player.name, Status: "Playing"}) {
		t.Fatalf("after the player's own change: %v", ev)
	}
	if err := h.bus.Apply(mixer.PlayerCommand{BusName: player.name, BusSession: h.session(), Command: mixer.CommandPause}); err != nil {
		t.Fatal(err)
	}
	if ev := h.next(); ev != (mixer.PlayerStatusChanged{BusName: player.name, Status: "Paused"}) {
		t.Fatalf("after Pause: %v", ev)
	}
	if n := h.count("on-screen event sent"); n != 0 {
		t.Error("the Notify was answered, so this shows nothing")
	}
}

// During an outage another daemon takes over and gets the warning; a close that
// another program makes up changes nothing; closed by the user, it stays away
// from the next daemon (OSD-18, OSD-23, OSD-25).
func TestIntegration_OSD25_DaemonsComeAndGo(t *testing.T) {
	bus := newOSDPrivateBus(t)
	h := runOSDBus(t, bus.address)
	o := h.bus.OSD()
	o.AudioOutage(true)
	h.waitForLog("level=WARN", "no notification daemon")

	first := newOSDDaemon(t, connectAt(t, bus.address), dbus.NameFlagAllowReplacement, nil)
	first.waitFor(h, audioWarningText)
	h.waitForSent(1)
	stranger := connectAt(t, bus.address)
	if err := stranger.Emit(notificationsPath, notificationsName+".NotificationClosed", first.idOf(audioWarningText), uint32(2)); err != nil {
		t.Fatal(err)
	}
	second := newOSDDaemon(t, connectAt(t, bus.address), dbus.NameFlagReplaceExisting|dbus.NameFlagAllowReplacement, nil)
	second.waitFor(h, audioWarningText)
	h.waitForSent(2)

	second.close(second.idOf(audioWarningText), closedDismissed)
	h.waitForLog("level=INFO", "problem notification closed; not sent again this outage")
	third := newOSDDaemon(t, connectAt(t, bus.address), dbus.NameFlagReplaceExisting, nil)
	third.waitSeen(h)
	o.LEDFault(true) // comes after the audio warning, if that were sent
	third.waitFor(h, ledWarningText)
	if n := len(third.all()); n != 1 {
		t.Errorf("the third daemon got %d notifications, want only the LED warning: %+v", n, third.all())
	}
}

// The other problems share one notification: it changes in place, a close by the user
// counts until the next rejected reload, and an outage has its own beside it (OSD-20,
// OSD-25, OSD-27).
func TestIntegration_OSD20_SharedNotification(t *testing.T) {
	bus := newOSDPrivateBus(t)
	d := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h := runOSDBus(t, bus.address)
	o := h.bus.OSD()
	d.waitSeen(h)

	o.Problems([]OSDProblem{missing})
	d.waitFor(h, missingText)
	h.waitForSent(1)
	o.Problems([]OSDProblem{noConfig(1), missing})
	d.waitFor(h, noConfigText)
	h.waitForSent(2)
	d.close(d.idOf(noConfigText), closedDismissed)
	d.waitFor(h, missingText)
	h.waitForSent(3)
	o.Problems([]OSDProblem{noConfig(2), missing})
	d.waitFor(h, noConfigText)
	h.waitForSent(4)
	o.AudioOutage(true)
	d.waitFor(h, audioWarningText, noConfigText)
	h.waitForSent(5)
	o.Problems(nil)
	d.waitFor(h, audioWarningText)

	for i, want := range []osdShown{{Replaces: 0, Summary: missingText}, {Replaces: 1, Summary: noConfigText},
		{Replaces: 0, Summary: missingText}, {Replaces: 2, Summary: noConfigText}} {
		if got := d.all()[i]; got.Replaces != want.Replaces || got.Summary != want.Summary || len(got.Hints) != 0 || got.Expire != -1 {
			t.Errorf("Notify %d = %+v, want %q in place of %d, with no hints and default expiry", i, got, want.Summary, want.Replaces)
		}
	}
}

// The bus restarts during an outage: the warning comes again on the new one, as a
// new notification, and feedback goes on (OSD-18, DESK-02).
func TestIntegration_OSD18_TheBusRestarts(t *testing.T) {
	bus := newOSDPrivateBus(t)
	hold := make(chan struct{})
	t.Cleanup(func() { close(hold) })
	silent := newOSDDaemon(t, connectAt(t, bus.address), 0, hold)
	h := runOSDBus(t, bus.address)
	h.snapshot()
	o := h.bus.OSD()
	o.SetScreen(mixer.ScreenUnlocked)
	o.AudioOutage(true)
	silent.waitFor(h, audioWarningText)

	bus.kill()
	if ev := h.next(); ev != (mixer.DesktopDisconnected{}) {
		t.Fatalf("after disconnect: %v", ev)
	}
	o.Show(appLevel(1))
	o.Show(appLevel(2))
	bus.start()
	d := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h.snapshot()
	h.waitConnected()
	osdEventually(t, "the warning on the new bus", func() bool { return d.idOf(audioWarningText) != 0 })
	o.Show(appLevel(3))
	d.waitFor(h, "App: 3 %", audioWarningText)
	for _, n := range d.all() {
		if n.Replaces != 0 && n.Summary == audioWarningText {
			t.Errorf("%+v replaces an id of the old bus", n)
		}
	}
}

// The first Notify starts an installed daemon, and only that: neither finding it
// nor a warning's end does. One that is installed later is noticed (OSD-18,
// DESK-03).
func TestIntegration_OSD18_StartsTheDaemon(t *testing.T) {
	bus := newOSDPrivateBus(t)
	h := runOSDBus(t, bus.address)
	h.snapshot()
	o := h.bus.OSD()
	h.waitConnected()
	o.LEDFault(true)
	h.waitForLog("level=WARN", "no notification daemon")
	o.LEDFault(false)

	bus.install()
	conn := connectAt(t, bus.address)
	if err := conn.BusObject().Call(busName+".ReloadConfig", 0).Err; err != nil {
		t.Fatal(err)
	}
	owned := func() (owned bool) {
		if err := conn.BusObject().Call(busName+".NameHasOwner", 0, notificationsName).Store(&owned); err != nil {
			t.Fatal(err)
		}
		return owned
	}
	if owned() {
		t.Fatal("the daemon runs before anything was to be shown")
	}
	o.AudioOutage(true)
	h.waitForLog("on-screen event sent", "apptrol.osd.event=problem")
	if !owned() {
		t.Fatal("the daemon does not run")
	}
	o.AudioOutage(false)
	var texts []string
	osdEventually(t, "an empty screen", func() bool {
		if err := conn.Object(notificationsName, notificationsPath).Call(osdHelperTexts, 0).Store(&texts); err != nil {
			t.Fatal(err)
		}
		return len(texts) == 0
	})
	if n := h.count("on-screen event sent"); n != 1 {
		t.Errorf("%d notifications, want 1; log:\n%s", n, h.log)
	}
}

const (
	osdHelperEnv   = "APPTROL_OSD_TEST_DAEMON"
	osdHelperTexts = "org.example.Shown.Texts"
)

type osdHelperMethods struct{ d *osdDaemon }

func (m osdHelperMethods) Texts() ([]string, *dbus.Error) { return m.d.texts(), nil }

// TestOSDHelperDaemon is no test: the private bus starts it as the installed
// daemon of TestIntegration_OSD18_StartsTheDaemon, and it ends with that bus.
func TestOSDHelperDaemon(t *testing.T) {
	if os.Getenv(osdHelperEnv) != "1" {
		t.Skip("only for TestIntegration_OSD18_StartsTheDaemon")
	}
	conn := connectAt(t, os.Getenv("DBUS_STARTER_ADDRESS"))
	d := &osdDaemon{conn: conn, screen: map[uint32]osdShown{}}
	if err := conn.Export(osdHelperMethods{d}, notificationsPath, "org.example.Shown"); err != nil {
		t.Fatal(err)
	}
	if err := conn.Export(osdDaemonMethods{d}, notificationsPath, notificationsName); err != nil {
		t.Fatal(err)
	}
	requestName(t, conn, notificationsName, 0)
	select {
	case <-conn.Context().Done():
	case <-time.After(time.Minute):
	}
}

// A clean quit closes the warning although the connection ends right after it.
// Answers that are still on their way are tested in osd_test.go, where
// the 200 ms of OSD-28 do not depend on the computer's speed (OSD-25).
func TestIntegration_OSD25_Quit(t *testing.T) {
	bus := newOSDPrivateBus(t)
	d := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h := runOSDBus(t, bus.address)
	h.bus.OSD().AudioOutage(true)
	d.waitFor(h, audioWarningText)
	h.waitForSent(1)
	h.bus.OSD().Quit()
	h.cancel()
	<-h.done
	d.waitFor(h)
}

// The LED fault warning comes as a normal-urgency notification with the
// daemon's default expiry; once it was shown and dismissed, the first rejected
// microphone open repeats it once (Replaces: 0), a second rejected open sends
// nothing, and the end of the fault closes the repeat (OSD-31, LED-13, LED-14,
// ADR 0054 sections 2 and 4).
func TestIntegration_OSD31_LEDFaultAndRejectedMicRepeat(t *testing.T) {
	bus := newOSDPrivateBus(t)
	d := newOSDDaemon(t, connectAt(t, bus.address), 0, nil)
	h := runOSDBus(t, bus.address)
	o := h.bus.OSD()
	d.waitSeen(h)

	// The fault becomes due: one notification, normal urgency (no hints),
	// the daemon's default expiry, as a new notification (Replaces: 0).
	o.LEDFault(true)
	d.waitFor(h, ledWarningText)
	h.waitForSent(1)
	seen := d.all()
	if len(seen) != 1 || seen[0].Replaces != 0 || seen[0].Summary != ledWarningText ||
		len(seen[0].Hints) != 0 || seen[0].Expire != -1 {
		t.Errorf("Notify = %+v, want %q with no hints, default expiry, Replaces 0", seen, ledWarningText)
	}

	// The user dismisses the warning; the fault lasts.
	d.close(d.idOf(ledWarningText), closedDismissed)
	h.waitForLog("notification closed; replaces id forgotten", "apptrol.osd.close_reason=dismissed")
	d.waitFor(h)

	// The first rejected microphone open repeats the warning once, as a new
	// notification (Replaces: 0).
	o.MicOpenRejected()
	d.waitFor(h, ledWarningText)
	h.waitForSent(2)
	seen = d.all()
	if len(seen) != 2 || seen[1].Replaces != 0 || seen[1].Summary != ledWarningText ||
		len(seen[1].Hints) != 0 || seen[1].Expire != -1 {
		t.Errorf("repeat Notify = %+v, want a new %q with no hints and default expiry", seen[1], ledWarningText)
	}

	// A second rejected open in the same fault sends nothing: at most one
	// repeat per fault.
	o.MicOpenRejected()
	time.Sleep(200 * time.Millisecond)
	if n := len(d.all()); n != 2 {
		t.Errorf("%d notifications after the second MicOpenRejected, want 2: %+v", n, d.all())
	}
	if n := h.count("on-screen event sent"); n != 2 {
		t.Errorf("%d sent records after the second MicOpenRejected, want 2", n)
	}

	// The end of the fault closes the repeat.
	o.LEDFault(false)
	d.waitFor(h)
}
