package session

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/service"
)

// The on-screen display gets the screen's state from the watcher itself, before
// anything that can wait (OSD-09, OSD-28, ADR 0052).

// hangingLog hangs from the first record that contains from until free is closed.
type hangingLog struct {
	slog.Handler
	log *hangingState
}

type hangingState struct {
	free    chan struct{}
	release func() // closes free, once

	mu    sync.Mutex
	from  string // "" = write everything
	stuck bool
}

func newHangingLog(t *testing.T) (*slog.Logger, *hangingState) {
	s := &hangingState{free: make(chan struct{})}
	s.release = sync.OnceFunc(func() { close(s.free) })
	t.Cleanup(s.release)
	return slog.New(hangingLog{slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}), s}), s
}

func (s *hangingState) hangFrom(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.from = text
}

func (s *hangingState) isStuck() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stuck
}

func (h hangingLog) Handle(_ context.Context, r slog.Record) error {
	h.log.mu.Lock()
	if h.log.from != "" && strings.Contains(r.Message, h.log.from) {
		h.log.stuck = true
	}
	stuck := h.log.stuck
	h.log.mu.Unlock()
	if stuck {
		<-h.log.free
	}
	return nil
}

func (h hangingLog) WithAttrs(as []slog.Attr) slog.Handler {
	h.Handler = h.Handler.WithAttrs(as)
	return h
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited 10 s for %s", what)
		}
	}
}

func waitState(t *testing.T, states <-chan mixer.ScreenState, want mixer.ScreenState) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case got := <-states:
			if got == want {
				return
			}
		case <-timeout:
			t.Fatalf("the display was not told that the screen is %s", want)
		}
	}
}

func TestOSD09_TheDisplayKnowsTheScreenBeforeTheLogAndTheQueue(t *testing.T) {
	lock := func(b *fakeSystemBus) {
		b.locked.Store(true)
		b.emit(&dbus.Signal{Sender: ":1.0", Path: fakeSession, Name: propsIface + ".PropertiesChanged",
			Body: []any{sessionIface, map[string]dbus.Variant{}, []string{}}})
	}
	for _, tc := range []struct {
		name, hang string
		full       bool // nobody reads the events
		act        func(*fakeSystemBus)
		want       mixer.ScreenState
	}{
		{"locked, the log hangs", "launchers blocked", false, lock, mixer.ScreenLocked},
		{"locked, the queue is full", "", true, lock, mixer.ScreenLocked},
		{"the bus goes, the log hangs", "lost the connection to the system bus", false, (*fakeSystemBus).dropClient, mixer.ScreenUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bus := newFakeSystemBus(t)
			log, hanging := newHangingLog(t)
			hanging.hangFrom(tc.hang)
			states := make(chan mixer.ScreenState, 64)
			w := New(log, bus.address, func(s mixer.ScreenState) { states <- s })
			w.retryMin, w.retryMax = 20*time.Millisecond, 50*time.Millisecond
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			out := make(chan mixer.Event)
			go func() { _ = w.Run(ctx, out) }()
			seat := false
			timeout := time.After(5 * time.Second)
			for unlocked := false; !unlocked || !seat; {
				select {
				case ev := <-out:
					switch ev := ev.(type) {
					case mixer.ScreenChanged:
						unlocked = ev.State == mixer.ScreenUnlocked
					case mixer.SeatChanged:
						seat = ev.Front == mixer.FrontThisUser
					}
				case <-timeout:
					t.Fatalf("waited 5 s for startup screen/seat events (unlocked=%v, seat=%v)", unlocked, seat)
				}
			}
			if !tc.full {
				go func() {
					for {
						select {
						case <-out:
						case <-ctx.Done():
							return
						}
					}
				}()
			}
			tc.act(bus)
			waitState(t, states, tc.want)
			if tc.hang != "" {
				eventually(t, "the log to hang", hanging.isStuck)
			}
			if tc.want == mixer.ScreenLocked { // the session is busy now, so it cannot notice this
				bus.dropClient()
				waitState(t, states, mixer.ScreenUnknown)
			}
		})
	}
}

// The display must not wait for the rest of a read, or for the session to get to a signal
// (OSD-09): both can take until the timeout of a call.
func TestOSD09_TheDisplayDoesNotWaitForASlowRead(t *testing.T) {
	changed := func(b *fakeSystemBus, props ...string) {
		b.emit(&dbus.Signal{Sender: ":1.0", Path: fakeSession, Name: propsIface + ".PropertiesChanged",
			Body: []any{sessionIface, map[string]dbus.Variant{}, props}})
	}
	start := func(t *testing.T) (*fakeSystemBus, chan mixer.ScreenState) {
		bus := newFakeSystemBus(t)
		states := make(chan mixer.ScreenState, 64)
		w := New(slog.New(slog.DiscardHandler), bus.address, func(s mixer.ScreenState) { states <- s })
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		out := make(chan mixer.Event)
		go func() { _ = w.Run(ctx, out) }()
		go func() {
			for {
				select {
				case <-out:
				case <-ctx.Done():
					return
				}
			}
		}()
		waitState(t, states, mixer.ScreenUnlocked)
		return bus, states
	}
	reached := func(t *testing.T, hit <-chan struct{}) {
		t.Helper()
		select {
		case <-hit:
		case <-time.After(5 * time.Second):
			t.Fatal("Active was not read")
		}
	}

	t.Run("locked is known before Active", func(t *testing.T) {
		bus, states := start(t)
		hit, release := bus.setGate("Active")
		defer release()
		bus.locked.Store(true)
		changed(bus) // names nothing, so only the read can tell
		reached(t, hit)
		waitState(t, states, mixer.ScreenLocked)
	})
	for name, body := range map[string][]any{
		"changed":     {seatIface, map[string]dbus.Variant{"ActiveSession": dbus.MakeVariant(display{"c2", "/org/freedesktop/login1/session/c2"})}, []string{}},
		"invalidated": {seatIface, map[string]dbus.Variant{}, []string{"ActiveSession"}},
	} {
		t.Run("another session in front during a read, "+name, func(t *testing.T) {
			bus, states := start(t)
			hit, release := bus.setGate("Active")
			defer release()
			changed(bus)
			reached(t, hit)
			sent := time.Now()
			bus.emit(&dbus.Signal{Sender: ":1.0", Path: fakeSeat, Name: propsIface + ".PropertiesChanged", Body: body})
			waitState(t, states, mixer.ScreenUnknown)
			if d := time.Since(sent); d > callTimeout/2 { // else the timeout of the read told it
				t.Fatalf("the display learned of the switch only after %s", d)
			}
			release()
			waitState(t, states, mixer.ScreenUnlocked) // the seat's signal causes a read
		})
	}
	t.Run("a lock during a read", func(t *testing.T) {
		bus, states := start(t)
		hit, release := bus.setGate("Active")
		defer release()
		changed(bus)
		reached(t, hit) // LockedHint was false
		bus.locked.Store(true)
		sent := time.Now()
		changed(bus, "LockedHint")
		waitState(t, states, mixer.ScreenUnknown)
		if d := time.Since(sent); d > callTimeout/2 { // else the timeout of the read told it
			t.Fatalf("the display learned of the lock only after %s", d)
		}
		release()
		for {
			select {
			case s := <-states:
				if s == mixer.ScreenUnlocked {
					t.Fatal("the overtaken read called the screen unlocked")
				}
				if s == mixer.ScreenLocked {
					return
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the display was not told that the screen is locked")
			}
		}
	})
}

// A started context.AfterFunc callback from a lost connection must finish before
// session() returns, so it cannot mark the screen unknown after a reconnect
// (OSD-09, ADR 0052). The session may also stop the callback before it starts.
// Both orders are safe; a callback that outlives the session is not.
func TestOSD09_SessionWaitsForAfterFuncBeforeReturning(t *testing.T) {
	bus := newFakeSystemBus(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseCallback := func() { releaseOnce.Do(func() { close(release) }) }
	var holdUnknown sync.Once
	w := New(slog.New(slog.DiscardHandler), bus.address, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	signals := newSignalQueue()
	conn, err := dbus.Connect(bus.address, dbus.WithContext(ctx), dbus.WithSignalHandler(signals))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	t.Cleanup(releaseCallback)

	out := make(chan mixer.Event, 16)
	scr := &screen{
		log: w.log,
		out: out,
		onScreen: func(s mixer.ScreenState) {
			if s == mixer.ScreenUnknown {
				holdUnknown.Do(func() {
					close(entered)
					<-release
				})
			}
		},
	}
	st := &seat{log: w.log, out: out}
	established := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- w.session(ctx, conn, signals, bus.address, scr, st, func() { close(established) })
	}()
	select {
	case <-established:
	case <-time.After(5 * time.Second):
		t.Fatal("session did not establish")
	}

	// Both 50 ms waits below are best effort: they can miss a very late callback.
	// The guarantee that a started callback finishes before session() returns comes
	// from the wait in session.go (OSD-09, ADR 0052), not from these time limits.
	bus.dropClient()
	select {
	case <-entered:
		select {
		case err := <-done:
			t.Fatalf("session returned (%v) while AfterFunc was still running", err)
		case <-time.After(50 * time.Millisecond):
		}
		releaseCallback()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("session returned nil after connection drop")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("session did not return after AfterFunc finished")
		}
	case err := <-done:
		if err == nil {
			t.Fatal("session returned nil after connection drop")
		}
		releaseCallback()
		select {
		case <-entered:
			t.Fatal("AfterFunc called scr.doubt() after session returned")
		case <-time.After(50 * time.Millisecond):
		}
	case <-time.After(5 * time.Second):
		t.Fatal("neither the callback nor the session reacted to the connection drop")
	}
}

// ---- the real path: watcher, event loop, session bus and display -------------

// notifications is a notification service that remembers what it was asked to show.
type notifications struct {
	mu    sync.Mutex
	seen  []string
	open  map[uint32]string
	count uint32
}

func (n *notifications) Notify(_ string, replaces uint32, _, summary, _ string, _ []string,
	_ map[string]dbus.Variant, _ int32) (uint32, *dbus.Error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.open[replaces] == "" {
		n.count++
		replaces = n.count
	}
	n.open[replaces] = summary
	n.seen = append(n.seen, summary)
	return replaces, nil
}

func (n *notifications) CloseNotification(id uint32) *dbus.Error {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.open, id)
	return nil
}

func (n *notifications) has(text string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Contains(n.seen, text)
}

func (n *notifications) shows(text string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, s := range n.open {
		if s == text {
			return true
		}
	}
	return false
}

// slowAudio is an audio server with one app; Apply waits while busy is held.
type slowAudio struct {
	in      chan mixer.Event
	busy    sync.Mutex
	applies chan struct{} // gets a value before every wait
}

func (a *slowAudio) Run(ctx context.Context, out chan<- mixer.Event) error {
	for {
		select {
		case ev := <-a.in:
			out <- ev
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (a *slowAudio) Apply(mixer.Action) error {
	select {
	case a.applies <- struct{}{}:
	default: // full: nobody counts them
	}
	a.busy.Lock()
	defer a.busy.Unlock()
	return nil
}

type fakeController struct{ in chan mixer.Event }

func (c *fakeController) Run(ctx context.Context, out chan<- mixer.Event) error {
	out <- mixer.ControllerConnected{}
	for {
		select {
		case ev := <-c.in:
			out <- ev
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
func (*fakeController) SetLED(mixer.LED, bool) error { return nil }
func (*fakeController) HasLED(mixer.LED) bool        { return true }
func (*fakeController) Release()                     {}
func (*fakeController) Take(uint64)                  {}

// slowLauncher hands its report to the test.
type slowLauncher chan func(launcher.Outcome)

func (l slowLauncher) Launch(_ mixer.LaunchApp, report func(launcher.Outcome)) { l <- report }

// watchedSession forwards events from inner to the service and closes unlocked
// once ScreenChanged{State: ScreenUnlocked} has been handed into the service's
// event channel, so tests can synchronize with mixer readiness rather than only
// the display's direct screen callback (OSD-09).
type watchedSession struct {
	inner    service.Session
	unlocked chan struct{}
	once     sync.Once
}

func (w *watchedSession) Run(ctx context.Context, out chan<- mixer.Event) error {
	mid := make(chan mixer.Event)
	done := make(chan error, 1)
	go func() { done <- w.inner.Run(ctx, mid) }()
	for {
		select {
		case ev := <-mid:
			select {
			case out <- ev:
			case <-ctx.Done():
				return <-done
			}
			if sc, ok := ev.(mixer.ScreenChanged); ok && sc.State == mixer.ScreenUnlocked {
				w.once.Do(func() { close(w.unlocked) })
			}
		case err := <-done:
			return err
		case <-ctx.Done():
			return <-done
		}
	}
}

type realPath struct {
	logind  *fakeLogind
	screen  *notifications
	states  chan mixer.ScreenState
	log     *hangingState
	audio   *slowAudio
	ctl     *fakeController
	reports slowLauncher
	stop    context.CancelFunc
}

func (p *realPath) slider(value int) {
	p.ctl.in <- mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: value}
}

func startRealPath(t *testing.T) *realPath {
	t.Helper()
	requireBus(t)
	// A bus of its own: this Apptrol also has a tray icon and owns the
	// notification service's name, and the desktop package's tests, which run at
	// the same time on the shared bus, would take both for theirs.
	addr := "unix:path=" + filepath.Join(t.TempDir(), "bus")
	startDaemon(t, addr)
	p := &realPath{logind: newLogind(t, addr, true), screen: &notifications{open: map[uint32]string{}},
		states:  make(chan mixer.ScreenState, 64),
		audio:   &slowAudio{in: make(chan mixer.Event, 4), applies: make(chan struct{}, 64)},
		ctl:     &fakeController{in: make(chan mixer.Event, 4)},
		reports: make(slowLauncher, 1)}
	// The service takes its name before Apptrol connects, so that the bus never
	// starts the desktop's own.
	conn := newLogind(t, addr, false).conn
	const name, path = "org.freedesktop.Notifications", "/org/freedesktop/Notifications"
	if err := conn.Export(p.screen, path, name); err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("RequestName = %v, %v", reply, err)
	}

	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(cfg, []byte(`
[apps.music]
name  = "Music"
match = ["music"]
[layouts.default]
slider1 = "music"
[layouts.default.buttons]
record = { app = "chat", name = "Chat" }
`), 0o600); err != nil {
		t.Fatal(err)
	}
	log, hanging := newHangingLog(t)
	p.log = hanging
	bus := desktop.New(log, addr)
	osd := bus.OSD()
	sess := &watchedSession{
		inner:    New(log, addr, func(s mixer.ScreenState) { osd.SetScreen(s); p.states <- s }),
		unlocked: make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = service.Run(ctx, service.Options{
			ConfigPath: cfg, StatePath: filepath.Join(dir, "state.json"), Log: log,
			Audio: p.audio, Desktop: bus, Display: osd, Launcher: p.reports,
			Session:       sess,
			NewController: func(string) service.Controller { return p.ctl },
			InstalledApps: func() launcher.Apps { return launcher.Apps{"chat": {ID: "chat", Name: "Chat"}} },
		})
	}()
	t.Cleanup(func() {
		cancel()
		hanging.release() // or the service still writes its state while the folder is removed
		<-done
	})

	waitState(t, p.states, mixer.ScreenUnlocked)
	select {
	case <-sess.unlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the mixer was not sent ScreenUnlocked")
	}
	p.audio.in <- mixer.AudioSnapshot{Streams: []mixer.Stream{{ID: 1, AppName: "music"}}}
	value := 0
	eventually(t, "a name on the unlocked screen", func() bool { // until everything is connected
		value = 127 - value
		p.slider(value)
		time.Sleep(20 * time.Millisecond)
		return p.screen.has("Music: 100 %")
	})
	return p
}

// A launcher finishes after the lock, while the event loop is still busy with
// something from before it: its app's name must not be sent.
func TestIntegration_OSD09_ALauncherThatFinishesAfterTheLockShowsNoName(t *testing.T) {
	p := startRealPath(t)
	p.ctl.in <- mixer.TransportPressed{Button: mixer.Record}
	var report func(launcher.Outcome)
	select {
	case report = <-p.reports:
	case <-time.After(5 * time.Second):
		t.Fatal("the launcher was not started")
	}

	p.audio.busy.Lock()
	release := sync.OnceFunc(p.audio.busy.Unlock)
	t.Cleanup(release) // before the cleanup that waits for the service, also after a failure
	for len(p.audio.applies) > 0 {
		<-p.audio.applies
	}
	p.slider(64)
	select {
	case <-p.audio.applies: // the event loop waits in Apply
	case <-time.After(5 * time.Second):
		t.Fatal("the event loop did not enter Audio.Apply")
	}
	p.logind.lock(true)
	waitState(t, p.states, mixer.ScreenLocked)
	report(launcher.Outcome{Result: launcher.Started, Name: launcher.ShownName{Text: "Chat", Source: launcher.NameFromConfig}})
	eventually(t, "the text without a name", func() bool { return p.screen.has("Launcher started") })
	release()
	if p.screen.has("Starting Chat") {
		t.Error("the app's name was shown on the locked screen")
	}
}

func TestIntegration_OSD28_AHangingLogDoesNotKeepNotificationsOpen(t *testing.T) {
	t.Run("lock", func(t *testing.T) {
		p := startRealPath(t)
		p.slider(127)
		eventually(t, "the volume", func() bool { return p.screen.shows("Music: 100 %") })
		p.log.hangFrom("launchers blocked")
		p.logind.lock(true)
		eventually(t, "the name to go", func() bool { return !p.screen.shows("Music: 100 %") })
		eventually(t, "the log to hang", p.log.isStuck)
	})
	t.Run("shutdown", func(t *testing.T) {
		p := startRealPath(t)
		p.audio.in <- mixer.AudioLost{}
		const warning = "Audio server not reachable"
		eventually(t, "the warning", func() bool { return p.screen.shows(warning) })
		p.log.hangFrom("") // from the next record on
		p.log.mu.Lock()
		p.log.stuck = true
		p.log.mu.Unlock()
		p.stop()
		eventually(t, "the warning to go", func() bool { return !p.screen.shows(warning) })
	})
}
