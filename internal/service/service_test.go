package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/examples"
	"github.com/Dzobash/apptrol/internal/audio/pulse"
	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/controller/rawmidi"
	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/state"
	"github.com/Dzobash/apptrol/internal/version"
)

// fakeAudio is an audio server that reports a fixed set of streams and
// devices and records what it was asked to do.
type fakeAudio struct {
	snapshot mixer.AudioSnapshot
	err      func(mixer.Action) error // nil: every change is taken
	// silent keeps Run from sending its snapshot, for tests of a world where
	// no adapter ever reports anything (TRAY-02).
	silent bool

	mu      sync.Mutex
	applied []mixer.Action
}

func (f *fakeAudio) Run(ctx context.Context, out chan<- mixer.Event) error {
	if !f.silent {
		out <- f.snapshot
	}
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeAudio) Apply(a mixer.Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applied = append(f.applied, a)
	if f.err != nil {
		return f.err(a)
	}
	return nil
}

// has reports whether the action was applied.
func (f *fakeAudio) has(a mixer.Action) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, x := range f.applied {
		if x == a {
			return true
		}
	}
	return false
}

// fakeController is a controller driven by the test through in.
type fakeController struct {
	port string
	in   chan mixer.Event

	mu    sync.Mutex
	leds  map[mixer.LED]bool
	sets  map[mixer.LED]int // how often each LED was set
	ons   map[mixer.LED]int // how often each LED was turned on
	offs  map[mixer.LED]int // how often each LED was turned off
	calls []string          // "release" (with "lit" if an LED was still on) and "take", in order
	fail  error             // returned by every SetLED, which then changes nothing
	// write is asked before every SetLED, outside the lock, so it may also take its
	// time; its error fails that write (LED-13).
	write func(mixer.LED) error
	// noStartConnect keeps the fake controller from reporting itself
	// connected at start, for tests of a missing controller (TRAY-02).
	noStartConnect bool
}

func (f *fakeController) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	call := "release"
	for _, on := range f.leds {
		if on {
			call = "release lit"
		}
	}
	f.calls = append(f.calls, call)
}

func (f *fakeController) Take(uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "take")
}

func (f *fakeController) callList() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, ", ")
}

func (f *fakeController) Run(ctx context.Context, out chan<- mixer.Event) error {
	if !f.noStartConnect {
		out <- mixer.ControllerConnected{}
	}
	for {
		select {
		case ev := <-f.in:
			out <- ev
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// failWrites sets what write is from now on; nil lets every write succeed.
func (f *fakeController) failWrites(write func(mixer.LED) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.write = write
}

func (f *fakeController) SetLED(l mixer.LED, on bool) error {
	f.mu.Lock()
	write := f.write
	f.mu.Unlock()
	if write != nil {
		if err := write(l); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.leds[l] = on
	if f.sets == nil {
		f.sets = map[mixer.LED]int{}
	}
	f.sets[l]++
	if on {
		if f.ons == nil {
			f.ons = map[mixer.LED]int{}
		}
		f.ons[l]++
	} else {
		if f.offs == nil {
			f.offs = map[mixer.LED]int{}
		}
		f.offs[l]++
	}
	return nil
}

func (f *fakeController) setCount(l mixer.LED) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sets[l]
}

// onCount is how often l was turned on. Unlike setCount, it does not change
// when the startup writes that set every LED off arrive late (#111).
func (f *fakeController) onCount(l mixer.LED) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ons[l]
}

// offCount is how often l was turned off.
func (f *fakeController) offCount(l mixer.LED) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.offs[l]
}

func (f *fakeController) HasLED(l mixer.LED) bool { return l.Transport != mixer.TrackPrev }

func (f *fakeController) led(l mixer.LED) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.leds[l]
}

func (f *fakeController) anyLit() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, on := range f.leds {
		if on {
			return true
		}
	}
	return false
}

type fakeLogs struct {
	mu     sync.Mutex
	levels []string
}

func (f *fakeLogs) Reconfigure(cfg config.Log) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.levels = append(f.levels, cfg.Level)
	return nil
}

func (f *fakeLogs) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.levels)
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// env is a running service with fakes around it.
type env struct {
	t      *testing.T
	dir    string
	cfg    string
	audio  *fakeAudio
	ctl    *fakeController
	logs   *fakeLogs
	out    *syncBuf
	cancel context.CancelFunc
	done   chan error

	logLevelFlag string // Options.LogLevelFlag
	launcher     fakeLauncher
	session      fakeSession
	desktop      *fakeDesktop                    // nil: no media players and no tray icon
	status       *fakeStatus                     // nil: no Status line
	display      Display                         // nil: nothing is shown
	bus          Desktop                         // instead of desktop, if set
	wrapLog      func(slog.Handler) slog.Handler // around the test's log handler, if set
	realApps     bool                            // leave Options.InstalledApps nil: use the real discovery (LAUNCH-02, ADR 0019, #260)
	realLauncher bool                            // use launcher.NewStarter instead of fakeLauncher (LAUNCH-02, ADR 0019)
	// controllerGrace is Options.ControllerGrace for tests that watch the
	// tray icon's grace (TRAY-02); zero keeps the service's default.
	controllerGrace time.Duration
	noSession       bool // run without the session adapter, for a world where nothing reports (TRAY-02)
}

// fakeStatus records the Status lines the service sends (SVC-13).
type fakeStatus struct {
	mu      sync.Mutex
	texts   []string
	flushed []string // the last text when Flush was called, and how long it may wait
}

func (f *fakeStatus) SetStatus(text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.texts = append(f.texts, text)
}

func (f *fakeStatus) Flush(wait time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	last := ""
	if len(f.texts) > 0 {
		last = f.texts[len(f.texts)-1]
	}
	f.flushed = append(f.flushed, fmt.Sprintf("%s (waiting at most %v)", last, wait))
}

func (f *fakeStatus) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.texts...)
}

func (f *fakeStatus) last() string {
	l := f.list()
	if len(l) == 0 {
		return ""
	}
	return l[len(l)-1]
}

// statusLine is the Status line with the running version in front.
func statusLine(state string) string {
	ver, _, _ := version.Info()
	return ver + " · " + state
}

// fakeDesktop reports the media players a test sends through in, and records
// the tray statuses the service sets.
type fakeDesktop struct {
	in chan mixer.Event

	mu   sync.Mutex
	tray []desktop.TrayStatus
}

func (f *fakeDesktop) Run(ctx context.Context, out chan<- mixer.Event) error {
	for {
		select {
		case ev := <-f.in:
			out <- ev
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (f *fakeDesktop) Apply(mixer.Action) error { return nil }

func (f *fakeDesktop) SetTray(st desktop.TrayStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tray = append(f.tray, st)
}

// trays lists the tray statuses the service has set, in order.
func (f *fakeDesktop) trays() []desktop.TrayStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]desktop.TrayStatus(nil), f.tray...)
}

func (f *fakeDesktop) lastTray() desktop.TrayStatus {
	t := f.trays()
	if len(t) == 0 {
		return desktop.TrayStatus{}
	}
	return t[len(t)-1]
}

// fakeSession reports an unlocked screen, as on a desktop, then passes on
// the events a test sends (internal/session). ready is closed once the
// unlocked screen is queued, ahead of anything the test sends.
type fakeSession struct {
	in    chan mixer.Event
	ready chan struct{}
}

func (f *fakeSession) Run(ctx context.Context, out chan<- mixer.Event) error {
	out <- mixer.ScreenChanged{State: mixer.ScreenUnlocked}
	close(f.ready)
	for {
		select {
		case ev := <-f.in:
			out <- ev
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// fakeLauncher records the apps it is asked to start.
type fakeLauncher struct {
	mu  sync.Mutex
	got []mixer.LaunchApp

	report func(launcher.Outcome) // of the last launch, for the test to call
}

func (f *fakeLauncher) Launch(l mixer.LaunchApp, report func(launcher.Outcome)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.report = report
	f.got = append(f.got, l)
}

func (f *fakeLauncher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

var (
	spotify = mixer.Stream{ID: 10, AppName: "Spotify"}
	firefox = mixer.Stream{ID: 11, AppName: "Firefox", Binary: "firefox"}
	goxlr   = mixer.Device{Name: "alsa_input.goxlr", Description: "GoXLR Mini Mic"}
)

const testConfig = `
[log]
level = "debug"

[apps.spotify]
name  = "Spotify"
match = ["spotify"]

[apps.browser]
name  = "Browser"
match = ["firefox"]

[inputs.mic]
name  = "Microphone"
match = ["goxlr"]

[layouts.default]
slider1 = "spotify"
slider2 = "browser"
slider8 = "mic"
`

// newEnv prepares a service; config is written unless it is empty.
func newEnv(t *testing.T, cfg string) *env {
	e := &env{t: t, dir: t.TempDir(), out: &syncBuf{}, logs: &fakeLogs{}, done: make(chan error, 1),
		session: fakeSession{in: make(chan mixer.Event, 4), ready: make(chan struct{})}}
	e.cfg = filepath.Join(e.dir, "config", "config.toml")
	if cfg != "" {
		e.write(cfg)
	}
	e.audio = &fakeAudio{snapshot: mixer.AudioSnapshot{Streams: []mixer.Stream{spotify, firefox}, Devices: []mixer.Device{goxlr}}}
	e.ctl = &fakeController{in: make(chan mixer.Event, 16), leds: map[mixer.LED]bool{}}
	return e
}

func (e *env) write(cfg string) {
	e.t.Helper()
	if err := os.MkdirAll(filepath.Dir(e.cfg), 0o755); err != nil {
		e.t.Fatal(err)
	}
	// Rename into place, as editors do, so the watcher never sees half a file.
	tmp := e.cfg + ".tmp"
	if err := os.WriteFile(tmp, []byte(cfg), 0o644); err != nil {
		e.t.Fatal(err)
	}
	if err := os.Rename(tmp, e.cfg); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) statePath() string { return filepath.Join(e.dir, "state", "state.json") }

func (e *env) start() *env {
	e.run()
	e.waitLog("Apptrol running")
	<-e.session.ready
	return e
}

func (e *env) run() *env {
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	o := Options{
		ConfigPath:    e.cfg,
		StatePath:     e.statePath(),
		Log:           slog.New(&checkHandler{t: e.t, inner: slog.NewTextHandler(e.out, &slog.HandlerOptions{Level: slog.LevelDebug})}),
		Logs:          e.logs,
		LogLevelFlag:  e.logLevelFlag,
		Audio:         e.audio,
		NewController: func(port string) Controller { e.ctl.port = port; return e.ctl },
		WatchInterval: 10 * time.Millisecond,
		SaveDelay:     10 * time.Millisecond,
		LEDResync:     20 * time.Millisecond,
		PauseDelay:    150 * time.Millisecond,
		Launcher:      &e.launcher,
	}
	if !e.noSession {
		o.Session = &e.session
	}
	if e.wrapLog != nil {
		o.Log = slog.New(e.wrapLog(o.Log.Handler()))
	}
	if !e.realApps {
		// Only Discord is installed in the tests, whatever the machine has.
		o.InstalledApps = func() launcher.Apps { return launcher.Apps{"discord": {ID: "discord", Name: "Discord"}} }
	}
	if e.realLauncher {
		o.Launcher = launcher.NewStarter(o.Log)
	}
	if e.desktop != nil {
		o.Desktop = e.desktop
	}
	if e.bus != nil {
		o.Desktop = e.bus
	}
	o.Display = e.display
	if e.controllerGrace > 0 {
		o.ControllerGrace = e.controllerGrace
	}
	if e.status != nil {
		o.Status = e.status
	}
	go func() { e.done <- Run(ctx, o) }()
	e.t.Cleanup(e.stop)
	return e
}

func (e *env) stop() {
	if e.cancel == nil {
		return
	}
	e.cancel()
	e.cancel = nil
	select {
	case err := <-e.done:
		if err != nil {
			e.t.Errorf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		e.t.Fatal("Run did not stop")
	}
}

func (e *env) send(ev mixer.Event) { e.ctl.in <- ev }

func (e *env) eventually(what string, cond func() bool) {
	e.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			e.t.Fatalf("timed out waiting for %s\nlog:\n%s", what, e.out.String())
		}
	}
}

func (e *env) waitLog(s string) {
	e.t.Helper()
	e.eventually(fmt.Sprintf("log %q", s), func() bool { return strings.Contains(e.out.String(), s) })
}

func (e *env) waitApplied(a mixer.Action) {
	e.t.Helper()
	e.eventually(fmt.Sprintf("%+v", a), func() bool { return e.audio.has(a) })
}

func slider(col, v int) mixer.ControlMoved {
	return mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: col}, Value: v}
}

func TestSliderMuteAndState(t *testing.T) {
	e := newEnv(t, testConfig).start()
	e.waitLog("stream matched")
	if e.logs.count() != 1 {
		t.Errorf("log settings applied %d times, want 1", e.logs.count())
	}
	if e.ctl.port != DefaultPort {
		t.Errorf("controller port %q", e.ctl.port)
	}

	e.send(slider(1, 127))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 1})

	e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
	e.waitApplied(mixer.SetStreamMute{StreamID: spotify.ID, Muted: true})
	e.eventually("M1 lit", func() bool { return e.ctl.led(mixer.LED{Button: mixer.ButtonM, Column: 1}) })
	e.waitLog("msg=muted")

	// The input column's LEDs are lit (LED-04).
	if !e.ctl.led(mixer.LED{Button: mixer.ButtonS, Column: 8}) {
		t.Error("input column LEDs not lit")
	}

	// State is saved (STATE-02).
	e.eventually("state saved", func() bool {
		st, _, err := state.Load(e.statePath())
		return err == nil && st.Positions[mixer.Control{Kind: mixer.Slider, Column: 1}] == 127 &&
			st.Muted[mixer.Control{Kind: mixer.Slider, Column: 1}]
	})
}

// A failed background state save runs on the saver's timer goroutine and must
// not race with the event loop inserting another component's logger. It logs
// its warning with the state component and error attributes, retries the saved
// state on a later change and on shutdown, and lets the service stop cleanly
// (STATE-02, SVC-05, LOG-10, LOG-12, ADR 0015).
func TestSTATE02_BackgroundSaveErrorDoesNotRaceWithComponentLogger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig).run()
		defer e.stop()
		synctest.Wait()
		time.Sleep(20 * time.Millisecond) // startup's delayed audio LED resync
		synctest.Wait()

		// Make state writes fail deterministically regardless of user permissions
		// by placing a non-empty directory at the state file path.
		blocker := filepath.Join(e.statePath(), "blocker")
		if err := os.MkdirAll(blocker, 0o700); err != nil {
			t.Fatal(err)
		}

		// Trigger a state change; the saver schedules its write for SaveDelay (10 ms).
		e.send(slider(1, 64))
		synctest.Wait()

		// Arm a first controller error to run at the exact virtual instant the
		// saver timer fires, with no synchronization between the timer callback
		// and the event loop creating the controller component logger.
		e.ctl.mu.Lock()
		e.ctl.fail = errors.New("controller write failed")
		e.ctl.mu.Unlock()
		time.AfterFunc(10*time.Millisecond, func() {
			e.send(mixer.ControllerConnected{Resync: true})
		})

		time.Sleep(10 * time.Millisecond)
		synctest.Wait()

		e.ctl.mu.Lock()
		e.ctl.fail = nil
		e.ctl.mu.Unlock()

		// Check the warning's component and error attributes (LOG-10, LOG-12),
		// and that the controller logger, first used by the failed LED write in
		// the same step, was created.
		logText := e.out.String()
		var warnLine string
		for _, line := range strings.Split(logText, "\n") {
			if strings.Contains(line, `msg="could not save the state"`) {
				warnLine = line
				break
			}
		}
		if warnLine == "" {
			t.Fatalf("missing state save warning\nlog:\n%s", logText)
		}
		for _, want := range []string{
			"level=WARN",
			"apptrol.component=state",
			"file.path=" + e.statePath(),
			"error.type=state_not_saved",
			"exception.message=",
			"saving state:",
		} {
			if !strings.Contains(warnLine, want) {
				t.Errorf("warning record missing %q:\n%s", want, warnLine)
			}
		}
		if !strings.Contains(logText, "apptrol.component=controller") {
			t.Fatalf("expected first controller log record\nlog:\n%s", logText)
		}

		// A later change writes the current state once the path is writable
		// again, including the move whose save failed (STATE-02). The saver
		// always writes the whole snapshot, so this does not tell a retry of
		// the failed data apart from a new write.
		if err := os.RemoveAll(e.statePath()); err != nil {
			t.Fatal(err)
		}
		e.send(slider(2, 90))
		synctest.Wait()
		time.Sleep(10 * time.Millisecond)
		synctest.Wait()

		st, warnings, err := state.Load(e.statePath())
		if err != nil || len(warnings) > 0 {
			t.Fatalf("state after retry: err=%v warnings=%q", err, warnings)
		}
		s1 := mixer.Control{Kind: mixer.Slider, Column: 1}
		s2 := mixer.Control{Kind: mixer.Slider, Column: 2}
		if st.Positions[s1] != 64 || st.Positions[s2] != 90 {
			t.Errorf("state positions after the later write = %v, want slider1=64 and slider2=90", st.Positions)
		}

		// After a second background write failure, shutdown saves the current
		// state once the path is writable and stops cleanly (STATE-02, SVC-05).
		if err := os.Remove(e.statePath()); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(blocker, 0o700); err != nil {
			t.Fatal(err)
		}
		e.send(slider(2, 100))
		synctest.Wait()
		time.Sleep(10 * time.Millisecond)
		synctest.Wait()
		if n := strings.Count(e.out.String(), `msg="could not save the state"`); n != 2 {
			t.Fatalf("state save warnings = %d, want 2\nlog:\n%s", n, e.out.String())
		}

		if err := os.RemoveAll(e.statePath()); err != nil {
			t.Fatal(err)
		}
		e.stop()

		st, warnings, err = state.Load(e.statePath())
		if err != nil || len(warnings) > 0 {
			t.Fatalf("state after shutdown retry: err=%v warnings=%q", err, warnings)
		}
		if st.Positions[s1] != 64 || st.Positions[s2] != 100 {
			t.Errorf("shutdown state positions = %v, want slider1=64 and slider2=100", st.Positions)
		}
		if e.ctl.anyLit() {
			t.Error("LEDs still lit after shutdown")
		}
		for _, want := range []string{"Apptrol stopping", "Apptrol stopped"} {
			if !strings.Contains(e.out.String(), want) {
				t.Errorf("log lacks %q", want)
			}
		}
	})
}

func TestSTATE03_StateRestoredOnStart(t *testing.T) {
	e := newEnv(t, testConfig)
	st := mixer.State{
		Positions: map[mixer.Control]int{{Kind: mixer.Slider, Column: 2}: 0},
		Muted:     map[mixer.Control]bool{{Kind: mixer.Slider, Column: 1}: true},
	}
	if err := state.Save(e.statePath(), st); err != nil {
		t.Fatal(err)
	}
	e.start()
	e.waitLog("state restored")
	e.waitApplied(mixer.SetStreamVolume{StreamID: firefox.ID, Volume: 0})
	e.waitApplied(mixer.SetStreamMute{StreamID: spotify.ID, Muted: true})
}

// TestSTATE08_InvalidConfigurationKeepsTheSavedState: two restarts with an
// invalid configuration, as seen in the v0.2.0-rc1 checklist (#77), leave the
// state file as it was; the first valid configuration applies it.
func TestSTATE08_InvalidConfigurationKeepsTheSavedState(t *testing.T) {
	const invalid = "[apps.x]\nname = 1\n"
	e := newEnv(t, invalid)
	st := mixer.State{
		Positions: map[mixer.Control]int{{Kind: mixer.Slider, Column: 2}: 0},
		Muted:     map[mixer.Control]bool{{Kind: mixer.Slider, Column: 1}: true},
	}
	if err := state.Save(e.statePath(), st); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(e.statePath())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		e.start()
		e.waitLog("saved state kept until a valid configuration is loaded")
		e.stop()
		after, err := os.ReadFile(e.statePath())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, before) {
			t.Fatalf("state file changed by a start with an invalid configuration:\nbefore %s\nafter  %s", before, after)
		}
		// A fresh run: its own log, and the fakes ready to start again.
		e.out = &syncBuf{}
		e.done = make(chan error, 1)
		e.session.ready = make(chan struct{})
	}
	e.start()
	e.waitLog("saved state kept")
	e.write(testConfig)
	e.waitLog("saved state applied")
	e.waitApplied(mixer.SetStreamVolume{StreamID: firefox.ID, Volume: 0})
	e.waitApplied(mixer.SetStreamMute{StreamID: spotify.ID, Muted: true})
}

// A control moved while Apptrol waits for a valid configuration is written
// to disk after the usual save delay, before any reload or shutdown, keeping
// the other saved values. An invalid configuration alone writes nothing,
// and an unassigned control stays inert once a valid configuration is active
// (STATE-02, STATE-08, CTRL-01, ADR 0025, #295).
func TestSTATE08_AControlMovedWhileWaitingIsSavedToDisk(t *testing.T) {
	e := newEnv(t, "[apps.x]\nname = 1\n") // invalid: Apptrol waits for a valid one
	saved := mixer.State{
		Positions: map[mixer.Control]int{{Kind: mixer.Slider, Column: 1}: 30, {Kind: mixer.Slider, Column: 2}: 40},
		Muted:     map[mixer.Control]bool{{Kind: mixer.Slider, Column: 2}: true},
		Solo:      1,
	}
	if err := state.Save(e.statePath(), saved); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(e.statePath())
	if err != nil {
		t.Fatal(err)
	}
	e.start()
	e.waitLog("saved state kept until a valid configuration is loaded")
	time.Sleep(100 * time.Millisecond) // far past the save delay
	if after, err := os.ReadFile(e.statePath()); err != nil || !bytes.Equal(after, before) {
		t.Errorf("an invalid configuration alone wrote the state: %v", err)
	}

	e.send(slider(1, 100))
	var st mixer.State
	e.eventually("the moved position written to disk", func() bool {
		s, _, err := state.Load(e.statePath())
		st = s
		return err == nil && s.Positions[mixer.Control{Kind: mixer.Slider, Column: 1}] == 100
	})
	if st.Positions[mixer.Control{Kind: mixer.Slider, Column: 2}] != 40 ||
		!st.Muted[mixer.Control{Kind: mixer.Slider, Column: 2}] || st.Solo != 1 {
		t.Errorf("the move lost the other saved values: %+v", st)
	}

	// Once a valid configuration is active, a control it leaves
	// unassigned does nothing (CTRL-01).
	e.write(testConfig)
	e.waitLog("saved state applied") // logged once waiting has ended
	onDisk, err := os.ReadFile(e.statePath())
	if err != nil {
		t.Fatal(err)
	}
	e.send(slider(5, 90)) // testConfig assigns slider1, slider2 and slider8 only
	time.Sleep(100 * time.Millisecond)
	if after, err := os.ReadFile(e.statePath()); err != nil || !bytes.Equal(after, onDisk) {
		t.Errorf("a move of an unassigned control wrote the state: %v", err)
	}
}

func TestSTATE05_DamagedState(t *testing.T) {
	e := newEnv(t, testConfig)
	if err := os.MkdirAll(filepath.Dir(e.statePath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.statePath(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.start()
	e.waitLog("cannot use the saved state")
	e.send(slider(1, 0))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0})
}

func TestCFG09_ExampleCreatedOnFirstStart(t *testing.T) {
	e := newEnv(t, "").start()
	e.waitLog("created an example configuration")
	got, err := os.ReadFile(e.cfg)
	if err != nil || !bytes.Equal(got, examples.Config) {
		t.Fatalf("example not written: %v", err)
	}
	e.waitLog("configuration loaded")
	// The example assigns Spotify to slider 1.
	e.send(slider(1, 0))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0})
}

func TestCFG09_ExampleCannotBeCreated(t *testing.T) {
	e := newEnv(t, "")
	// A dangling link: reading finds no file, and creating one must not
	// follow the link.
	if err := os.MkdirAll(filepath.Dir(e.cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(e.dir, "nowhere", "x.toml"), e.cfg); err != nil {
		t.Fatal(err)
	}
	e.start()
	e.waitLog("the example could not be created")
}

func TestCFG07_UnreadableConfig(t *testing.T) {
	e := newEnv(t, "")
	if err := os.WriteFile(filepath.Dir(e.cfg), nil, 0o644); err != nil { // a file where the directory should be
		t.Fatal(err)
	}
	e.start()
	e.waitLog("cannot read the configuration")
}

func TestCFG06_Reload(t *testing.T) {
	e := newEnv(t, testConfig).start()
	e.waitLog("stream matched")

	// Move Spotify to slider 3.
	e.write(strings.Replace(testConfig, "slider1 = \"spotify\"", "slider3 = \"spotify\"", 1))
	e.waitLog("configuration reloaded")
	e.waitApplied(mixer.ReleaseStream{StreamID: spotify.ID})
	e.send(slider(3, 0))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0})
	if e.logs.count() != 2 {
		t.Errorf("log settings applied %d times, want 2 (LOG-08)", e.logs.count())
	}
}

func TestCFG13_ButtonsFromTheConfiguration(t *testing.T) {
	e := newEnv(t, testConfig+`
[layouts.default.buttons]
record = { app = "com.obsproject.Studio" }
m8     = { mode = "hold_to_talk", talk_over = true }
`).start()
	// Each configured button is logged with what it does (LOG-15).
	e.waitLog("button configured")
	for _, want := range []string{"apptrol.button=M8", "apptrol.button_mode=hold_to_talk", "apptrol.button_talk_over=true",
		"apptrol.button=●", "apptrol.button_mode=launcher", "apptrol.launcher.desktop_id=com.obsproject.Studio"} {
		e.waitLog(want)
	}
	// Hold-to-talk reaches the mixer: muted from the start, live while M8 is held (INPUT-03).
	e.waitApplied(mixer.SetDeviceMute{Device: goxlr.Name, Muted: true})
	e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
	e.waitApplied(mixer.SetDeviceMute{Device: goxlr.Name, Muted: false})
}

// Record still lights immediately for 300 ms, and a second press restarts
// that interval without a dark pulse (LAUNCH-08, LED-10, ADR 0051, ADR 0015).
func TestLAUNCH08_RecordStartsItsAppAndFlashes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig+`
[layouts.default.buttons]
record = { app = "discord" }
`).run()
		defer e.stop()
		synctest.Wait()
		<-time.After(20 * time.Millisecond) // startup's delayed audio resend
		synctest.Wait()
		rec := mixer.LED{Transport: mixer.Record}
		if e.ctl.setCount(rec) == 0 || e.ctl.led(rec) {
			t.Fatal("Record LED must start off")
		}
		e.send(mixer.TransportPressed{Button: mixer.Record})
		synctest.Wait()
		if e.launcher.count() != 1 || !e.ctl.led(rec) {
			t.Fatal("Record press did not launch and immediately light its LED")
		}
		<-time.After(299 * time.Millisecond)
		synctest.Wait()
		if !e.ctl.led(rec) {
			t.Fatal("Record flash ended before 300 ms")
		}
		<-time.After(time.Millisecond)
		synctest.Wait()
		if e.ctl.led(rec) {
			t.Fatal("Record LED stayed lit past 300 ms")
		}

		e.send(mixer.TransportPressed{Button: mixer.Record})
		synctest.Wait()
		<-time.After(150 * time.Millisecond)
		synctest.Wait()
		on, off := e.ctl.onCount(rec), e.ctl.offCount(rec)
		e.send(mixer.TransportPressed{Button: mixer.Record})
		synctest.Wait()
		<-time.After(299 * time.Millisecond)
		synctest.Wait()
		if e.launcher.count() != 3 || !e.ctl.led(rec) || e.ctl.onCount(rec) != on || e.ctl.offCount(rec) != off {
			t.Fatal("second press during the flash did not extend it without flickering")
		}
		<-time.After(time.Millisecond)
		synctest.Wait()
		if e.ctl.led(rec) {
			t.Fatal("restarted Record flash did not end after 300 ms")
		}
	})
}

// The triple answer replaces the Record flash, restarts on a second press,
// and leaves the silent solo on its own phase (MEDIA-13, LED-11, ADR 0051).
func TestMEDIA13_TripleAnswerRestartsOverTheNormalFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig+`
[layouts.default.buttons]
record = { app = "discord" }
`)
		e.audio.snapshot.Streams = nil
		e.run()
		defer e.stop()
		synctest.Wait()
		tab := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox", Identity: "Firefox", Status: mixer.StatusPaused}
		e.send(mixer.PlayerSnapshot{Players: []mixer.Player{tab}})
		e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
		synctest.Wait()
		<-time.After(2 * time.Second)
		synctest.Wait()

		s1 := mixer.LED{Button: mixer.ButtonS, Column: 1}
		r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
		rec := mixer.LED{Transport: mixer.Record}
		wantLED := func(led mixer.LED, on bool) {
			t.Helper()
			if got := e.ctl.led(led); got != on {
				t.Errorf("%s lit = %v, want %v", led, got, on)
			}
		}
		wantLED(s1, true)
		wantLED(r2, false)
		e.send(mixer.TransportPressed{Button: mixer.Record})
		synctest.Wait()
		wantLED(rec, true)
		e.send(mixer.TransportPressed{Button: mixer.MarkerSet})
		synctest.Wait()
		wantLED(rec, false)
		wantLED(r2, true)
		<-time.After(200 * time.Millisecond)
		synctest.Wait()
		wantLED(r2, false)
		e.send(mixer.TransportPressed{Button: mixer.MarkerSet})
		synctest.Wait()

		const shape = "110011001100"
		for i, on := range shape {
			wantLED(r2, on == '1')
			wantLED(s1, (i+2)%10 < 5) // solo kept the phase from service startup
			if i == 2 {
				e.send(mixer.PlayerStatusChanged{BusName: tab.BusName, Status: mixer.StatusPlaying})
				synctest.Wait()
				wantLED(r2, false) // the new steady state is covered until the answer ends
			}
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
		}
		wantLED(r2, true)
		if got := e.launcher.count(); got != 1 {
			t.Errorf("launcher started %d apps, want only Record's app", got)
		}
	})
}

// A failed LED write is logged at debug level, as ADR 0051 §9 and
// docs/log-attributes.md promise, but only once per backed-off retry, so a
// wedged controller cannot flood the log. A closed device is not logged: the
// adapter reports the outage itself (SVC-05, LED-10, ADR 0051).
func TestSVC05_FailedLEDWriteLoggedOncePerRetry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		min, max int
	}{
		// 10 s of backoff: 100, 200, … 3200 ms, so about eight draws in all.
		{"write error", errors.New("write timed out"), 2, 10},
		{"not connected", rawmidi.ErrNotConnected, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, testConfig)
				e.ctl.fail = tc.err
				e.run()
				defer e.stop()
				time.Sleep(10 * time.Second)
				synctest.Wait()
				n := strings.Count(e.out.String(), "could not set an LED")
				if n < tc.min || n > tc.max {
					t.Errorf("%d debug records for failed LED writes in 10 s, want %d to %d\nlog:\n%s",
						n, tc.min, tc.max, e.out.String())
				}
			})
		})
	}
}

// Losing the controller or stopping during a Record flash stops LED writes
// while away. Reacquiring sends a full frame with Record off (LED-10, ADR 0051).
func TestLED10_RecordFlashStopsWhenControllerGoesAwayOrServiceStops(t *testing.T) {
	for _, action := range []string{"disconnect", "release", "stop"} {
		t.Run(action, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newEnv(t, testConfig+`
[layouts.default.buttons]
record = { app = "discord" }
`).run()
				defer e.stop()
				synctest.Wait()
				time.Sleep(20 * time.Millisecond) // startup's delayed audio resend
				synctest.Wait()

				rec := mixer.LED{Transport: mixer.Record}
				e.send(mixer.TransportPressed{Button: mixer.Record})
				synctest.Wait()
				if !e.ctl.led(rec) {
					t.Fatal("Record flash did not start")
				}
				time.Sleep(50 * time.Millisecond)
				switch action {
				case "disconnect":
					e.send(mixer.ControllerDisconnected{})
				case "release":
					e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser})
				case "stop":
					e.stop()
					if e.ctl.anyLit() {
						t.Error("shutdown left LEDs lit during a Record flash")
					}
				}
				synctest.Wait()
				if action == "release" && e.ctl.callList() != "release" {
					t.Fatalf("release calls = %q, want release with LEDs off", e.ctl.callList())
				}
				e.ctl.mu.Lock()
				clear(e.ctl.sets)
				e.ctl.mu.Unlock()

				if action != "stop" {
					e.send(mixer.ControllerConnected{Resync: true}) // a late adapter resend
				}
				time.Sleep(300 * time.Millisecond)
				synctest.Wait()
				if action == "release" {
					e.send(mixer.SeatChanged{Front: mixer.FrontThisUser})
					synctest.Wait()
					if e.ctl.callList() != "release, take" {
						t.Fatalf("take calls = %q, want release, take", e.ctl.callList())
					}
				}
				e.ctl.mu.Lock()
				writesWhileAway := len(e.ctl.sets)
				e.ctl.mu.Unlock()
				if writesWhileAway != 0 {
					t.Fatalf("%d LEDs were written while the controller was away", writesWhileAway)
				}
				if action == "stop" {
					return
				}

				// The disconnect case had no release; after the take, the
				// connect names the release the service carried out (TRAY-02).
				connect := mixer.ControllerConnected{}
				if action == "release" {
					connect = mixer.ControllerConnected{Epoch: 1}
				}
				e.send(connect)
				synctest.Wait()
				e.ctl.mu.Lock()
				defer e.ctl.mu.Unlock()
				want := mixer.NumColumns*3 + len(mixer.AllTransport)
				if len(e.ctl.sets) != want || e.ctl.leds[rec] {
					t.Errorf("reconnect sent %d LEDs with Record lit=%v, want %d with Record off",
						len(e.ctl.sets), e.ctl.leds[rec], want)
				}
				for led, count := range e.ctl.sets {
					if count != 1 {
						t.Errorf("%s was sent %d times after reconnect, want once", led, count)
					}
				}
			})
		})
	}
}

// Every mixer wait reason must return its Elapsed event after a positive
// delay (LED-10, ADR 0051).
func TestLED10_EveryWaitReasonHasADelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		events := make(chan mixer.Event, 1)
		s := service{events: events, actx: context.Background(), o: Options{PauseDelay: playerPauseDelay}}
		for reason := mixer.WaitReason(1); reason < mixer.WaitReasonCount; reason++ {
			a := mixer.After{Reason: reason, Key: "example.player", Seq: 1}
			start := time.Now()
			s.after(a)
			select {
			case got := <-events:
				if got != mixer.Elapsed(a) || time.Since(start) <= 0 {
					t.Errorf("wait reason %d returned %+v after %v, want %+v after a positive delay",
						reason, got, time.Since(start), mixer.Elapsed(a))
				}
			case <-time.After(time.Minute):
				t.Errorf("wait reason %d did not return an Elapsed event", reason)
			}
		}
	})
}

// On every wake-up resend, including repeats, the driver must forget
// successful writes from before the event (LED-09, LED-10, ADR 0051, ADR 0015).
func TestLED09_WakeUpSendsEveryLEDAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig).run()
		defer e.stop()
		synctest.Wait()
		<-time.After(20 * time.Millisecond)
		synctest.Wait()
		for i := range 2 {
			e.ctl.mu.Lock()
			clear(e.ctl.leds) // the controller reset its LEDs
			e.ctl.mu.Unlock()
			e.session.in <- mixer.SystemResumed{}
			synctest.Wait()
			e.ctl.mu.Lock()
			count := len(e.ctl.leds)
			e.ctl.mu.Unlock()
			if want := mixer.NumColumns*3 + len(mixer.AllTransport); count != want {
				t.Errorf("wake-up resend %d wrote %d LEDs, want %d", i+1, count, want)
			}
			for _, b := range []mixer.ButtonKind{mixer.ButtonS, mixer.ButtonM, mixer.ButtonR} {
				if l := (mixer.LED{Button: b, Column: 8}); !e.ctl.led(l) {
					t.Errorf("%s dark after wake-up resend %d", l, i+1)
				}
			}
		}
	})
}

func TestLAUNCH13_RecordAtTheLockScreenStartsNothing(t *testing.T) {
	e := newEnv(t, testConfig+`
[layouts.default.buttons]
record = { app = "discord" }
`).start()
	rec := mixer.LED{Transport: mixer.Record}
	e.eventually("Record LED off at start", func() bool { return e.ctl.setCount(rec) > 0 && !e.ctl.led(rec) })
	before := e.ctl.onCount(rec)
	// Through the controller fake, so they arrive in order with the presses.
	e.send(mixer.ScreenChanged{State: mixer.ScreenLocked})
	e.send(mixer.TransportPressed{Button: mixer.Record})
	e.waitLog("launcher pressed while the screen is locked; nothing started")
	if n := e.launcher.count(); n != 0 {
		t.Errorf("%d apps started at the lock screen", n)
	}
	if e.ctl.onCount(rec) != before {
		t.Error("the Record LED flashed although nothing started")
	}
	e.send(mixer.ScreenChanged{State: mixer.ScreenUnlocked})
	e.send(mixer.TransportPressed{Button: mixer.Record})
	e.eventually("launch after unlocking", func() bool { return e.launcher.count() == 1 })
}

func TestLAUNCH10_LaunchersOfMissingAppsAreWarnedAbout(t *testing.T) {
	e := newEnv(t, testConfig+`
[layouts.default.buttons]
record     = { app = "com.obsproject.Studio" }
marker_set = { app = "discord" }
r1         = { command = ["konsole"] }
`).start()
	e.waitLog("desktop ID not installed")
	for _, want := range []string{"apptrol.button=●", "apptrol.launcher.desktop_id=com.obsproject.Studio"} {
		e.waitLog(want)
	}
	if n := strings.Count(e.out.String(), "desktop ID not installed"); n != 1 {
		t.Errorf("warned %d times, want once (Discord is installed, commands are not checked)", n)
	}
}

// TestLAUNCH02_ARejectedDesktopFileIsLoggedOnStart: with the default
// discovery (Options.InstalledApps nil), a desktop file that cannot be read
// is logged by the launcher component, so a missing app can be explained from
// the logs (LAUNCH-02, ADR 0019, #260).
func TestLAUNCH02_ARejectedDesktopFileIsLoggedOnStart(t *testing.T) {
	home := filepath.Join(t.TempDir(), "data-home")
	if err := os.MkdirAll(filepath.Join(home, "applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A dangling symlink: the walk finds it, but it cannot be opened.
	link := filepath.Join(home, "applications", "ghost.desktop")
	if err := os.Symlink(filepath.Join(home, "applications", "gone.desktop"), link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_DATA_DIRS", filepath.Join(t.TempDir(), "empty-share")) // keep the real system folders out
	e := newEnv(t, testConfig+`
[layouts.default.buttons]
record = { app = "ghost" }
`)
	e.realApps = true
	e.start()
	e.waitLog("desktop file could not be read")
	for _, want := range []string{"apptrol.component=launcher", "error.type=desktop_file_unreadable", "ghost.desktop"} {
		e.waitLog(want)
	}
	e.waitLog("desktop ID not installed") // and the launcher still warns about the missing app (LAUNCH-10)
}

// TestLAUNCH02_ButtonPressLogsOnlyPressedRejectedDesktopFileAndRecovers:
// pressing a launcher button whose desktop file is unreadable logs
// desktop_file_unreadable for that file alone (ignoring unrelated unreadable
// files) followed by app_start_failed, and replacing the broken link with a
// regular desktop file lets discovery and a fresh start succeed with no
// unreadable-file record (LAUNCH-02, ADR 0019).
func TestLAUNCH02_ButtonPressLogsOnlyPressedRejectedDesktopFileAndRecovers(t *testing.T) {
	home := filepath.Join(t.TempDir(), "data-home")
	appsDir := filepath.Join(home, "applications")
	if err := os.MkdirAll(appsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ghostPath := filepath.Join(appsDir, "ghost.desktop")
	if err := os.Symlink(filepath.Join(appsDir, "gone.desktop"), ghostPath); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", home)
	t.Setenv("XDG_DATA_DIRS", filepath.Join(t.TempDir(), "empty-share")) // keep the real system folders out

	cfg := testConfig + `
[layouts.default.buttons]
record = { app = "ghost" }
`
	e := newEnv(t, cfg)
	e.realApps = true
	e.realLauncher = true
	e.start()
	e.waitLog("desktop file could not be read; the app counts as not installed")
	e.waitLog("ghost.desktop")

	// Add an unrelated dangling symlink after startup; pressing Record must
	// log only ghost.desktop, never stray.desktop (LAUNCH-02, #269).
	strayPath := filepath.Join(appsDir, "stray.desktop")
	if err := os.Symlink(filepath.Join(appsDir, "gone.desktop"), strayPath); err != nil {
		t.Fatal(err)
	}

	beforePress := len(e.out.String())
	e.send(mixer.TransportPressed{Button: mixer.Record})
	e.eventually("app start failure after pressing Record", func() bool {
		return strings.Contains(e.out.String()[beforePress:], "app could not be started")
	})

	afterPress := e.out.String()[beforePress:]
	for _, want := range []string{
		"desktop file could not be read; the app counts as not installed",
		"ghost.desktop",
		"error.type=desktop_file_unreadable",
		"app could not be started",
		"error.type=app_start_failed",
	} {
		if !strings.Contains(afterPress, want) {
			t.Errorf("press log lacks %q:\n%s", want, afterPress)
		}
	}
	if strings.Contains(afterPress, "stray.desktop") {
		t.Errorf("press log mentioned unrelated rejected file stray.desktop:\n%s", afterPress)
	}
	if strings.Index(afterPress, "desktop file could not be read") > strings.Index(afterPress, "app could not be started") {
		t.Errorf("expected unreadable-file warning before app_start_failed:\n%s", afterPress)
	}
	e.stop()

	// Replace the dangling symlinks with a regular ghost.desktop: discovery
	// finds ghost and a fresh service start logs no unreadable desktop file.
	if err := os.Remove(strayPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(ghostPath); err != nil {
		t.Fatal(err)
	}
	const desktop = "[Desktop Entry]\nType=Application\nName=Ghost\nExec=/bin/true\n"
	if err := os.WriteFile(ghostPath, []byte(desktop), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := launcher.Find(nil, launcher.DataDirs())["ghost"]; !ok {
		t.Fatal("launcher.Find did not find ghost after replacing the dangling symlink")
	}

	e2 := newEnv(t, cfg)
	e2.realApps = true
	e2.start()
	for _, unwanted := range []string{"desktop file could not be read", "desktop ID not installed"} {
		if strings.Contains(e2.out.String(), unwanted) {
			t.Errorf("fresh start after fixing ghost.desktop logged %q:\n%s", unwanted, e2.out.String())
		}
	}
}

// The old form of an input is logged with its own message and attributes, at
// the start and again at every reload (CFG-19, ADR 0026 point 7). Other
// warnings keep their text in apptrol.warning.
func TestCFG19_OldFormWarningIsLoggedWithItsAttributes(t *testing.T) {
	old := strings.Replace(testConfig, "[inputs.mic]", "[apps.mic]\ntype  = \"input\"", 1) + `
[apps.spare]
match = ["spare"]
`
	e := newEnv(t, old).start()
	const line = "msg=\"config uses an old form; move the entry to its own table\" apptrol.component=config file.path="
	e.waitLog(line)
	e.waitLog("apptrol.app.id=mic apptrol.config.table=inputs")
	e.waitLog(`msg="configuration warning" apptrol.component=config file.path=` + e.cfg + ` apptrol.warning="apps.spare: not assigned to any control"`)
	if n := strings.Count(e.out.String(), line); n != 1 {
		t.Errorf("logged %d times at the start, want once", n)
	}

	e.write(old + "\n# saved again\n")
	e.waitLog("configuration reloaded")
	e.eventually("the warning again after the reload", func() bool { return strings.Count(e.out.String(), line) == 2 })
}

// The id defined in two tables is logged with its id, at the start and on a
// reload, under the fixed message of an invalid configuration (CFG-18,
// ADR 0026 point 7, ADR 0016).
func TestCFG18_SameIDInTwoTablesIsLoggedWithItsID(t *testing.T) {
	dup := testConfig + "\n[apps.mic]\ntype = \"input\"\nmatch = [\"goxlr\"]\n"
	const record = ` apptrol.app.id=mic error.type=config_invalid exception.message="inputs.mic: the same id is defined in two tables ([apps] and [inputs])"`

	e := newEnv(t, dup).start()
	e.waitLog("msg=\"invalid configuration; waiting for a valid one (run `apptrol check`)\" apptrol.component=config file.path=" + e.cfg + record)

	e.write(testConfig)
	e.waitLog("configuration reloaded")
	e.write(dup + "# saved again\n")
	e.waitLog(`msg="the changed configuration is invalid; keeping the current settings" apptrol.component=config file.path=` + e.cfg + record)
}

func TestCFG07_InvalidReloadKeepsSettings(t *testing.T) {
	e := newEnv(t, testConfig).start()
	e.waitLog("stream matched")
	e.write(testConfig + "\n[layouts.default.extra]\n") // invalid
	e.waitLog("the changed configuration is invalid")
	e.send(slider(1, 0))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0})
	// Two problems: one record each, on one line, with the component and the
	// error type (LOG-10, LOG-12, LOG-13).
	e.write(testConfig + "\n[apps.y]\nname = \"Y\"\ntype = \"bogus\"\nmatch = [\"y\"]\n[apps.z]\nname = \"Z\"\ntype = \"app\"\n")
	e.eventually("two problem records", func() bool {
		return strings.Count(e.out.String(), "error.type=config_invalid") >= 3
	})
	for _, l := range strings.Split(e.out.String(), "\n") {
		if strings.Contains(l, "config_invalid") &&
			(!strings.Contains(l, "apptrol.component=config") || !strings.Contains(l, "exception.message=")) {
			t.Errorf("config problem record lacks component or message: %s", l)
		}
	}
	e.send(slider(1, 64))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 64.0 / 127})
	e.send(slider(1, 0))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0})

	if err := os.Remove(e.cfg); err != nil {
		t.Fatal(err)
	}
	e.waitLog("the configuration file was removed")
}

func TestCFG07_InvalidAtStartThenFixed(t *testing.T) {
	e := newEnv(t, "[apps.x]\nname = 1\n").start()
	e.waitLog("invalid configuration; waiting for a valid one")
	e.send(slider(1, 0))
	time.Sleep(30 * time.Millisecond)
	if e.audio.has(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0}) {
		t.Fatal("volume changed without a configuration")
	}
	e.write(testConfig)
	e.waitLog("configuration reloaded")
	e.send(slider(1, 0))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 0})
}

func TestPortChangeNeedsRestart(t *testing.T) {
	e := newEnv(t, "[controller]\nport = \"first\"\n"+testConfig).start()
	if e.ctl.port != "first" {
		t.Errorf("port = %q", e.ctl.port)
	}
	e.write("[controller]\nport = \"second\"\n" + testConfig)
	e.waitLog("restart Apptrol to use it")
}

func TestLOG16_StartRecordNamesLevelSource(t *testing.T) {
	tests := []struct {
		name string
		flag string
		want string
	}{
		{"from the configuration", "", "apptrol.log.level_source=config"},
		{"from --log-level", "debug", "apptrol.log.level=debug apptrol.log.level_source=flag"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEnv(t, testConfig)
			e.logLevelFlag = tt.flag
			e.start()
			first := strings.SplitN(e.out.String(), "\n", 2)[0]
			if !strings.Contains(first, "Apptrol starting") || !strings.Contains(first, tt.want) {
				t.Errorf("first record = %q, want the start record with %q", first, tt.want)
			}
		})
	}
}

func TestSVC05_SVC07_Shutdown(t *testing.T) {
	e := newEnv(t, testConfig).start()
	e.waitLog("stream matched")
	e.send(slider(2, 64))
	e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1}) // solo Spotify: Firefox is silenced
	e.waitApplied(mixer.SetStreamMute{StreamID: firefox.ID, Muted: true})

	e.stop()
	if !e.audio.has(mixer.SetStreamMute{StreamID: firefox.ID, Muted: false}) {
		t.Error("solo not ended on shutdown (SVC-07)")
	}
	if e.ctl.anyLit() {
		t.Error("LEDs still lit after shutdown (LED-08)")
	}
	st, _, err := state.Load(e.statePath())
	if err != nil || st.Positions[mixer.Control{Kind: mixer.Slider, Column: 2}] != 64 {
		t.Errorf("state not saved on shutdown: %v %+v", err, st)
	}
	if st.Solo != 1 {
		t.Errorf("saved solo = %d, want 1: the next start restores it (STATE-04)", st.Solo)
	}
	for _, want := range []string{"Apptrol stopping", "Apptrol stopped"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("log lacks %q", want)
		}
	}
}

func micTurn(s *service, ev mixer.Event) {
	if s.handle(ev) && s.connected {
		s.drawLEDs()
	}
}

// A delayed resend from a released session must not drive a new frame or
// start a fault on the current controller (SVC-09, LED-13, ADR 0054).
func TestSVC09_StaleResyncCannotStartLEDFault(t *testing.T) {
	s, _, _, _ := micService(t, mixer.ModeHoldToTalk)
	s.epoch = 1
	ctl := s.ctl.(*fakeController)
	ctl.fail = errors.New("test write refused")
	micTurn(s, mixer.ControllerConnected{Resync: true})
	if s.ledFaultWait != nil {
		t.Fatal("a stale resend started a write fault")
	}
	micTurn(s, mixer.ControllerConnected{Resync: true, Epoch: 1})
	if s.ledFaultWait == nil {
		t.Fatal("current resend did not attempt the frame")
	}
}

// A refused opening is not a live microphone (OSD-12, ADR 0049).
func TestOSD12_RefusedMicOpenIsNeverShownLive(t *testing.T) {
	s, _, audio, _ := micService(t, mixer.ModeHoldToTalk)
	display := &fakeDisplay{}
	s.o.Display = display
	audio.err = func(mixer.Action) error { return errors.New("refused") }
	micTurn(s, mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
	s.cancelDeviceMuteRetry("test-mic")
	if len(display.about) != 0 {
		t.Fatalf("showed a refused opening: %v", display.calls)
	}
}

// A newer write or an outside change can supersede a refused mute. Show
// the resulting live state only when it succeeded (OSD-12, MUTE-07, ADR 0049).
func TestOSD12_UnmuteAfterRefusedMicMute(t *testing.T) {
	for _, path := range []string{"button", "outside", "refused"} {
		t.Run(path, func(t *testing.T) {
			s, _, audio, _ := micService(t, mixer.ModeMute)
			defer s.cancelDeviceMuteRetry("test-mic")
			press := mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8}
			audio.err = func(mixer.Action) error { return errors.New("refused") }
			micTurn(s, press)
			display := &fakeDisplay{}
			s.o.Display = display
			if path != "refused" {
				audio.err = nil
			}
			if path == "outside" {
				micTurn(s, mixer.DeviceMuteChanged{Name: "test-mic", Muted: false})
			} else {
				micTurn(s, press)
			}
			if path == "refused" {
				if len(display.about) != 0 {
					t.Fatalf("showed failed opening: %v", display.calls)
				}
				return
			}
			if len(display.about) != 1 || !strings.HasSuffix(display.calls[len(display.calls)-1], ": unmuted") {
				t.Fatalf("missing unmute feedback: %v", display.calls)
			}
		})
	}
}

func TestSVC04_MicTimeoutWaitsForResync(t *testing.T) {
	s, _, audio, _ := holdToTalkService(t)
	defer s.cancelDeviceMuteRetry("test-mic")
	audio.err = func(mixer.Action) error { return context.DeadlineExceeded }
	micTurn(s, mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
	if len(s.deviceMuteTimers) != 0 {
		t.Fatal("scheduled a retry while waiting for resync")
	}
}

func holdToTalkService(t *testing.T) (s *service, events chan mixer.Event, audio *fakeAudio, logs *syncBuf) {
	t.Helper()
	s, events, audio, logs = micService(t, mixer.ModeHoldToTalk)
	micTurn(s, mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
	return s, events, audio, logs
}

// micService runs the mixer without the main loop for one microphone on
// column 8 whose M button has mode.
func micService(t *testing.T, mode mixer.Mode) (s *service, events chan mixer.Event, audio *fakeAudio, logs *syncBuf) {
	t.Helper()
	device := mixer.Device{Name: "test-mic"}
	setup := mixer.Setup{
		Assignments: map[mixer.Control]string{{Kind: mixer.Slider, Column: 8}: "mic"},
		Targets:     map[string]mixer.Target{"mic": {Kind: mixer.Input, Match: []string{device.Name}}},
		Buttons:     map[mixer.LED]mixer.Button{{Button: mixer.ButtonM, Column: 8}: {Mode: mode}},
	}
	audio, logs = &fakeAudio{}, &syncBuf{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	events = make(chan mixer.Event, 8)
	s = &service{
		o:      Options{Audio: audio, Log: logger},
		log:    logger,
		logs:   map[string]*slog.Logger{},
		m:      mixer.New(setup, mixer.State{}),
		ctl:    &fakeController{leds: map[mixer.LED]bool{}},
		saver:  state.NewSaver(filepath.Join(t.TempDir(), "state.json"), time.Hour, nil),
		events: events,
		actx:   t.Context(),
	}
	s.o.Display = noDisplay{}
	s.leds = leds.NewDriver(s.sendLED)
	micTurn(s, mixer.ControllerConnected{})
	micTurn(s, mixer.AudioSnapshot{Devices: []mixer.Device{device}})
	return s, events, audio, logs
}

func TestINPUT03_ReleaseRetriesARefusedMuteWithCappedBackoff(t *testing.T) {
	s, events, audio, _ := holdToTalkService(t)
	ctl := s.ctl.(*fakeController)
	m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
	offs := ctl.offCount(m8)
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 8 * time.Second}
	var delays []time.Duration
	var pending func()
	s.o.DeviceMuteAfterFunc = func(delay time.Duration, fire func()) func() bool {
		if pending != nil {
			t.Fatal("more than one timer pending for the microphone")
		}
		delays = append(delays, delay)
		pending = fire
		return func() bool {
			stopped := pending != nil
			pending = nil
			return stopped
		}
	}
	var attempts int
	var muted bool
	audio.err = func(a mixer.Action) error {
		if m, ok := a.(mixer.SetDeviceMute); ok && m.Muted {
			attempts++
			if attempts <= len(want) {
				return errors.New("test server refused the mute")
			}
			muted = true
		}
		return nil
	}
	// The server refuses M release while it remains connected (INPUT-03, ADR 0049).
	micTurn(s, mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
	for i, delay := range want {
		if !ctl.led(m8) || ctl.offCount(m8) != offs {
			t.Fatal("M8 showed muted before the microphone mute was accepted")
		}
		if pending == nil || len(delays) != i+1 {
			t.Fatalf("after %d failed attempts, pending timer missing or duplicated: delays %v", i+1, delays)
		}
		if delays[i] != delay {
			t.Errorf("delay %d = %v, want %v", i+1, delays[i], delay)
		}
		micTurn(s, mixer.ControllerDisconnected{})
		micTurn(s, mixer.ControllerConnected{})
		if attempts != i+1 {
			t.Fatalf("unrelated event bypassed backoff: attempts %d, want %d", attempts, i+1)
		}
		fire := pending
		pending = nil
		fire()
		select {
		case ev := <-events:
			micTurn(s, ev)
		default:
			t.Fatal("retry timer did not send an event")
		}
	}
	if !muted || pending != nil || attempts != len(want)+1 || ctl.led(m8) {
		t.Errorf("after retries: muted=%v, attempts=%d, timer pending=%v, M8 lit=%v", muted, attempts, pending != nil, ctl.led(m8))
	}
}

func TestINPUT03_RefusedGuardRestoreIsRetried(t *testing.T) {
	s, events, audio, _ := holdToTalkService(t)
	ctl := s.ctl.(*fakeController)
	m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
	var pending func()
	s.o.DeviceMuteAfterFunc = func(_ time.Duration, fire func()) func() bool {
		pending = fire
		return func() bool {
			stopped := pending != nil
			pending = nil
			return stopped
		}
	}
	micTurn(s, mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
	if ctl.led(m8) {
		t.Fatal("M8 lit after an accepted mute")
	}
	var writes []bool
	audio.err = func(a mixer.Action) error {
		switch a := a.(type) {
		case mixer.KeepDevice:
			return errors.New("test server refused the restored mute")
		case mixer.SetDeviceMute:
			writes = append(writes, a.Muted)
		}
		return nil
	}
	// A new identity of the device: the guard's restore of the mute is
	// refused, so the microphone may be live (INPUT-03, LED-04, ADR 0049).
	micTurn(s, mixer.DeviceAdded{Device: mixer.Device{Name: "test-mic", Generation: 2}})
	if !ctl.led(m8) {
		t.Error("M8 shows muted after the guard's restore was refused")
	}
	if pending == nil {
		t.Fatal("no retry after the guard's restore was refused")
	}
	fire := pending
	pending = nil
	fire()
	select {
	case ev := <-events:
		micTurn(s, ev)
	default:
		t.Fatal("retry timer did not send an event")
	}
	if len(writes) != 1 || !writes[0] || ctl.led(m8) {
		t.Errorf("after the retry: mute writes %v, M8 lit=%v; want one mute and M8 off", writes, ctl.led(m8))
	}
}

// A guard restore that failed only for the volume, its mute accepted, leaves
// no mute in doubt: it is logged, M stays dark and no mute is retried
// (INPUT-03, LED-04, ADR 0049).
func TestINPUT03_FailedGuardVolumeRestoreIsNotAnUnconfirmedMute(t *testing.T) {
	s, _, audio, _ := holdToTalkService(t)
	ctl := s.ctl.(*fakeController)
	m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
	s.o.DeviceMuteAfterFunc = func(time.Duration, func()) func() bool {
		t.Fatal("a failed volume restore scheduled a mute retry")
		return nil
	}
	micTurn(s, mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
	var writes []bool
	audio.err = func(a mixer.Action) error {
		switch a := a.(type) {
		case mixer.KeepDevice:
			return pulse.VolumeRestoreError{Err: errors.New("test server refused the restored volume")}
		case mixer.SetDeviceMute:
			writes = append(writes, a.Muted)
		}
		return nil
	}
	micTurn(s, mixer.DeviceAdded{Device: mixer.Device{Name: "test-mic", Generation: 2}})
	if ctl.led(m8) || len(writes) != 0 {
		t.Errorf("after a failed volume restore: M8 lit=%v, mute writes %v; want M8 off and no writes", ctl.led(m8), writes)
	}
}

func TestSVC04_ReconnectReappliesAnUnconfirmedMicMute(t *testing.T) {
	s, _, audio, _ := holdToTalkService(t)
	ctl := s.ctl.(*fakeController)
	m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
	s.o.DeviceMuteAfterFunc = func(time.Duration, func()) func() bool {
		t.Fatal("a disconnected server should recover through its snapshot")
		return nil
	}
	audio.err = func(mixer.Action) error { return pulse.ErrNotConnected }
	micTurn(s, mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
	if !ctl.led(m8) {
		t.Error("M8 showed muted while the server was disconnected")
	}
	// Reconnect reasserts the wish even when the microphone still has the same owner (SVC-04, ADR 0049).
	var muted bool
	audio.err = func(a mixer.Action) error {
		if m, ok := a.(mixer.SetDeviceMute); ok && m.Device == "test-mic" {
			muted = m.Muted
		}
		return nil
	}
	micTurn(s, mixer.AudioSnapshot{Devices: []mixer.Device{{Name: "test-mic"}}})
	if !muted || ctl.led(m8) {
		t.Errorf("after reconnect: muted=%v, M8 lit=%v", muted, ctl.led(m8))
	}
}

func TestSVC07_ShutdownRetriesARefusedFinalMicMute(t *testing.T) {
	for _, recover := range []bool{false, true} {
		t.Run(fmt.Sprint("recovers=", recover), func(t *testing.T) {
			s, _, audio, logs := holdToTalkService(t)
			var attempts int
			audio.err = func(a mixer.Action) error {
				if m, ok := a.(mixer.SetDeviceMute); ok && m.Muted {
					attempts++
					if attempts == 1 || !recover {
						return errors.New("test server refused the mute")
					}
				}
				return nil
			}
			// Shutdown tries once more while the adapter still runs (SVC-07, ADR 0049).
			s.shutdown()
			if attempts != 2 {
				t.Errorf("final microphone mute attempts = %d, want 2", attempts)
			}
			output := logs.String()
			warning := `level=ERROR msg="final microphone mute failed; the microphone may still be live"`
			if strings.Contains(output, warning) == recover || (!recover && !strings.Contains(output, "apptrol.device.name=test-mic")) {
				t.Errorf("unexpected shutdown log:\n%s", output)
			}
			if !recover && strings.Contains(output, "stays muted while Apptrol is stopped") {
				t.Error("shutdown claimed the microphone stays muted after both attempts failed")
			}
		})
	}
}

func TestSVC07_AFailedFinalUnmuteIsNotCalledLive(t *testing.T) {
	s, _, audio, logs := holdToTalkService(t)
	audio.err = func(mixer.Action) error { return errors.New("test server refused the unmute") }
	// Ending a held cough at stop asks for an unmute; failing leaves the
	// microphone muted, the safe direction (SVC-07, ADR 0049).
	s.applyFinalDeviceMute(mixer.SetDeviceMute{Device: "test-mic", Muted: false})
	output := logs.String()
	if !strings.Contains(output, `level=WARN msg="final microphone unmute failed; the microphone may stay muted"`) ||
		strings.Contains(output, "may still be live") {
		t.Errorf("unexpected log for a failed final unmute:\n%s", output)
	}
}

// The stop can win the main loop's select over a DeviceMuteUnconfirmed
// already queued. The final mute must still cover that microphone, or it
// could stay live after Apptrol stops (INPUT-03, SVC-07, ADR 0049).
func TestSVC07_ShutdownCoversAQueuedUnconfirmedMicMute(t *testing.T) {
	s, events, audio, _ := micService(t, mixer.ModeMute)
	s.o.DeviceMuteAfterFunc = func(time.Duration, func()) func() bool { return func() bool { return true } }
	mute := mixer.SetDeviceMute{Device: "test-mic", Muted: true}
	micTurn(s, mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
	if !audio.has(mute) {
		t.Fatal("M did not mute the microphone")
	}
	audio.mu.Lock()
	audio.applied = nil
	audio.mu.Unlock()
	events <- mixer.DeviceMuteUnconfirmed{Device: "test-mic", Err: errors.New("test server refused the restored mute")}
	s.finish(events)
	if !audio.has(mute) {
		t.Error("shutdown skipped the final mute of a microphone whose mute was reported unconfirmed")
	}
}

// A guard restore that broke the connection keeps M lit, and the reconnect
// snapshot applies the mute again; no retry runs on the backoff against a
// connection that is gone (INPUT-03, LED-04, SVC-04, ADR 0049).
func TestSVC04_LostGuardRestoreKeepsMLitUntilTheReconnect(t *testing.T) {
	s, _, audio, _ := holdToTalkService(t)
	ctl := s.ctl.(*fakeController)
	m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
	s.o.DeviceMuteAfterFunc = func(time.Duration, func()) func() bool {
		t.Fatal("a lost connection scheduled a mute retry")
		return nil
	}
	micTurn(s, mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
	if ctl.led(m8) {
		t.Fatal("M8 lit after an accepted mute")
	}
	audio.err = func(a mixer.Action) error {
		if _, ok := a.(mixer.KeepDevice); ok {
			return fmt.Errorf("%w: %w", pulse.ErrNotConnected, errors.New("test connection failure"))
		}
		return nil
	}
	micTurn(s, mixer.DeviceAdded{Device: mixer.Device{Name: "test-mic", Generation: 2}})
	if !ctl.led(m8) {
		t.Error("M8 shows muted after the guard's restore was lost with the connection")
	}
	var muted bool
	audio.err = func(a mixer.Action) error {
		if m, ok := a.(mixer.SetDeviceMute); ok && m.Device == "test-mic" {
			muted = m.Muted
		}
		return nil
	}
	micTurn(s, mixer.AudioSnapshot{Devices: []mixer.Device{{Name: "test-mic"}}})
	if !muted || ctl.led(m8) {
		t.Errorf("after reconnect: muted=%v, M8 lit=%v; want the mute applied and M8 off", muted, ctl.led(m8))
	}
}

func TestCTRL07_Coalesce(t *testing.T) {
	s1, s2 := mixer.Control{Kind: mixer.Slider, Column: 1}, mixer.Control{Kind: mixer.Slider, Column: 2}
	m := mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1}
	in := []mixer.Event{
		mixer.ControlMoved{Control: s1, Value: 1},
		mixer.ControlMoved{Control: s2, Value: 5},
		mixer.ControlMoved{Control: s1, Value: 2},
		m,
		mixer.ControlMoved{Control: s1, Value: 3},
	}
	want := []mixer.Event{
		mixer.ControlMoved{Control: s2, Value: 5},
		m,
		mixer.ControlMoved{Control: s1, Value: 3},
	}
	if got := Coalesce(in); !reflect.DeepEqual(got, want) {
		t.Errorf("Coalesce = %v, want %v", got, want)
	}
	if in[0] != (mixer.ControlMoved{Control: s1, Value: 1}) {
		t.Error("Coalesce changed its input")
	}
}

func TestLED07_LEDsResentAfterAudioReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig).run()
		defer e.stop()
		synctest.Wait()
		<-time.After(20 * time.Millisecond)
		synctest.Wait()
		s1 := mixer.LED{Button: mixer.ButtonS, Column: 1}
		e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
		synctest.Wait()
		before := e.ctl.setCount(s1)
		// The audio server comes back: the LEDs are sent at once and once more
		// later even though the driver's last successful frame is identical
		// (LED-07, LED-10, ADR 0051, ADR 0015).
		e.send(e.audio.snapshot)
		synctest.Wait()
		if got := e.ctl.setCount(s1) - before; got != 1 || !e.ctl.led(s1) {
			t.Errorf("immediate audio resend wrote S1 %d times, want one lit write", got)
		}
		<-time.After(20 * time.Millisecond)
		synctest.Wait()
		if got := e.ctl.setCount(s1) - before; got != 2 || !e.ctl.led(s1) {
			t.Errorf("delayed audio resend wrote S1 %d times in total, want two lit writes", got)
		}
	})
}

// checkHandler fails the test for any record that breaks ADR 0016: every
// record names its component (LOG-10), attribute names follow the naming rules
// (LOG-11), errors carry error.type (LOG-12), and the message is one line
// (LOG-13).
// kinds remembers the value type of every attribute name seen in any test.
var (
	kindsMu sync.Mutex
	kinds   = map[string]slog.Kind{}
)

type checkHandler struct {
	t     *testing.T
	inner slog.Handler
	attrs []slog.Attr
}

func (h *checkHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h *checkHandler) Handle(ctx context.Context, r slog.Record) error {
	keys := map[string]bool{}
	var walk func(a slog.Attr)
	walk = func(a slog.Attr) {
		if a.Key == "" && a.Value.Kind() == slog.KindGroup {
			for _, g := range a.Value.Group() {
				walk(g)
			}
			return
		}
		keys[a.Key] = true
		if !logattr.ValidKey(a.Key) {
			h.t.Errorf("record %q: attribute name %q breaks LOG-11", r.Message, a.Key)
		}
		// One type per name, so log stores such as Elasticsearch can map it (LOG-11).
		kindsMu.Lock()
		if k, seen := kinds[a.Key]; seen && k != a.Value.Kind() {
			h.t.Errorf("record %q: %s is %v here but %v elsewhere", r.Message, a.Key, a.Value.Kind(), k)
		}
		kinds[a.Key] = a.Value.Kind()
		kindsMu.Unlock()
	}
	for _, a := range h.attrs {
		walk(a)
	}
	r.Attrs(func(a slog.Attr) bool { walk(a); return true })
	if !keys[logattr.KeyComponent] {
		h.t.Errorf("record %q has no %s (LOG-10)", r.Message, logattr.KeyComponent)
	}
	if r.Level >= slog.LevelError && !keys[logattr.KeyErrorType] {
		h.t.Errorf("error record %q has no %s (LOG-12)", r.Message, logattr.KeyErrorType)
	}
	if strings.ContainsAny(r.Message, "\r\n") {
		h.t.Errorf("record %q is not one line (LOG-13)", r.Message)
	}
	return h.inner.Handle(ctx, r)
}

func (h *checkHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &checkHandler{t: h.t, inner: h.inner.WithAttrs(attrs), attrs: append(append([]slog.Attr(nil), h.attrs...), attrs...)}
}

func (h *checkHandler) WithGroup(name string) slog.Handler {
	h.t.Errorf("WithGroup(%q): groups would change attribute names", name)
	return h
}

func TestSVC09_LEDsGoOffBeforeTheControllerIsReleased(t *testing.T) {
	e := newEnv(t, testConfig).start()
	e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
	e.eventually("M1 lit", func() bool { return e.ctl.led(mixer.LED{Button: mixer.ButtonM, Column: 1}) })

	e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"}) // Switch user
	e.eventually("released", func() bool { return e.ctl.callList() != "" })
	if got := e.ctl.callList(); got != "release" {
		t.Fatalf("controller calls = %q, want a release with every LED off", got)
	}
	e.waitLog(`msg="another user is in front; releasing the controller" apptrol.component=mixer apptrol.seat.front=other_user apptrol.session.id=c2`)

	e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"}) // back
	e.eventually("taken", func() bool { return e.ctl.callList() == "release, take" })
	e.waitLog(`msg="this user is in front again; taking the controller" apptrol.component=mixer apptrol.seat.front=this_user`)
}

// Monitor warnings use ADR 0026's fixed message and identifying attributes on
// startup and every reload, including old-form inputs (CFG-21, ADR 0016).
func TestCFG21_MonitorWarningsAreLoggedOnStartAndReload(t *testing.T) {
	src := strings.Replace(testConfig, "[inputs.mic]", "[apps.mic]\ntype = \"input\"", 1)
	src = strings.Replace(src, `match = ["goxlr"]`, `match = ["test-input.monitor"]`, 1)
	src += "\n[outputs.speakers]\nmatch = [\"test-output.MONITOR\"]\n"
	e := newEnv(t, src).start()
	const message = `msg="match names a monitor, which records an output and is never matched; use the output's name without .monitor" apptrol.component=config file.path=`
	for _, attrs := range []string{"apptrol.app.id=mic apptrol.app.match=test-input.monitor", "apptrol.app.id=speakers apptrol.app.match=test-output.MONITOR"} {
		e.waitLog(message + e.cfg + " " + attrs)
	}
	if n := strings.Count(e.out.String(), message); n != 2 {
		t.Fatalf("startup warnings=%d, want 2", n)
	}
	e.write(src + "\n# reload\n")
	e.waitLog("configuration reloaded")
	e.eventually("monitor warnings repeated on reload", func() bool { return strings.Count(e.out.String(), message) == 4 })
}

// Two outputs that both follow the default output always collide, so the
// warning reaches the log at startup and on every reload (CFG-12, OUT-04,
// ADR 0038).
func TestCFG12_DuplicateDefaultWarningsAreLoggedOnStartAndReload(t *testing.T) {
	src := strings.Replace(testConfig, `slider8 = "mic"`, "slider8 = \"mic\"\nknob1   = \"main\"\nknob2   = \"aux\"", 1)
	src += "\n[outputs.main]\ndevice = \"default\"\n[outputs.aux]\ndevice = \"default\"\n"
	e := newEnv(t, src).start()
	const warning = "both follow the default output device"
	e.waitLog(`msg="configuration warning" apptrol.component=config file.path=` + e.cfg)
	e.eventually("the duplicate-default warning at startup", func() bool {
		return strings.Count(e.out.String(), warning) == 1
	})
	e.write(src + "\n# reload\n")
	e.waitLog("configuration reloaded")
	e.eventually("the duplicate-default warning repeated on reload", func() bool {
		return strings.Count(e.out.String(), warning) == 2
	})
}

// An invalid output selector cannot replace a working config; the shared
// validator logs its reason with config_invalid (CFG-20, CFG-07, ADR 0016).
func TestCFG20_InvalidOutputReloadKeepsConfiguration(t *testing.T) {
	e := newEnv(t, testConfig).start()
	e.waitLog("stream matched")
	e.write(testConfig + "\n[outputs.main]\ndevice = \"default\"\nmatch = [\"test-output\"]\n")
	e.waitLog(`msg="the changed configuration is invalid; keeping the current settings" apptrol.component=config file.path=` + e.cfg + ` error.type=config_invalid exception.message="outputs.main: set exactly one of match and device"`)
	e.write(testConfig + "\n[outputs.main]\ndevice = \"default\"\n")
	e.waitLog("configuration reloaded")
	e.waitLog(`apptrol.warning="outputs.main: not assigned to any control"`)
}

// A slider on a fixed output sets the output device's volume through the
// audio adapter; a fixed output no longer gets the inactive warning (OUT-01,
// CFG-20, ADR 0027).
func TestOUT01_SliderSetsOutputVolumeThroughTheAudioAdapter(t *testing.T) {
	src := testConfig + "\n[outputs.speakers]\nname = \"Speakers\"\nmatch = [\"test-speaker\"]\n"
	src = strings.Replace(src, `slider8 = "mic"`, "slider8 = \"mic\"\nslider7 = \"speakers\"", 1)
	e := newEnv(t, src)
	out := mixer.Device{Name: "alsa_output.test-speaker.analog-stereo", Description: "Test Speaker"}
	e.audio.snapshot.Outputs = []mixer.Device{out}
	e.start()
	e.waitLog(`msg="output matched" apptrol.component=mixer apptrol.layout=default apptrol.control=slider7 apptrol.app.id=speakers apptrol.app.name=Speakers apptrol.app.type=output apptrol.device.name=` + out.Name)
	e.send(slider(7, 127))
	e.waitApplied(mixer.SetOutputVolume{Device: out.Name, Volume: 1})
	e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 7})
	e.waitApplied(mixer.SetOutputMute{Device: out.Name, Muted: true})
	e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 7})
	e.waitApplied(mixer.SetOutputMute{Device: out.Name, Muted: false})
	if strings.Contains(e.out.String(), "is not implemented yet") {
		t.Errorf("a fixed output is still called inactive:\n%s", e.out.String())
	}
}

// An output with device = "default" acts on the default output the audio
// adapter reports, and follows a change of it; it is no longer called
// inactive (OUT-03, CFG-20, ADR 0038).
func TestOUT03_DefaultOutputFollowedThroughTheService(t *testing.T) {
	src := testConfig + "\n[outputs.main]\nname = \"Main volume\"\ndevice = \"default\"\n"
	src = strings.Replace(src, `slider8 = "mic"`, "slider8 = \"mic\"\nslider7 = \"main\"", 1)
	e := newEnv(t, src)
	speakers := mixer.Device{Name: "alsa_output.test-speaker.analog-stereo", Description: "Test Speaker"}
	phones := mixer.Device{Name: "alsa_output.test-headset.analog-stereo", Description: "Test Headset"}
	e.audio.snapshot.Outputs = []mixer.Device{speakers, phones}
	e.audio.snapshot.DefaultOutput = speakers.Name
	e.start()
	e.waitLog(`msg="output matched" apptrol.component=mixer apptrol.layout=default apptrol.control=slider7 apptrol.app.id=main apptrol.app.name="Main volume" apptrol.app.type=output apptrol.device.name=` + speakers.Name)
	e.send(slider(7, 127))
	e.waitApplied(mixer.SetOutputVolume{Device: speakers.Name, Volume: 1})
	e.send(mixer.DefaultOutputChanged{Name: phones.Name})
	e.waitLog(`msg="default output changed" apptrol.component=mixer apptrol.device.name=` + phones.Name + " apptrol.device.previous_name=" + speakers.Name)
	e.send(slider(7, 0))
	e.waitApplied(mixer.SetOutputVolume{Device: phones.Name, Volume: 0})
	if strings.Contains(e.out.String(), "is not implemented yet") {
		t.Errorf("the default output is still called inactive:\n%s", e.out.String())
	}
}

// A browser pauses for a moment while you seek with the mouse; R must not
// blink, and must go dark only once the pause has lasted (MEDIA-09, ADR 0033).
// The mixer writes an LED only for the state it computes, and a resync repeats
// that state, so a write turning R2 off after it lit means the mixer showed the
// pause; no sleep has to prove that none came.
func TestMEDIA09_APauseShowsOnTheLEDsOnlyAfterTheDelay(t *testing.T) {
	e := newEnv(t, testConfig)
	e.desktop = &fakeDesktop{in: make(chan mixer.Event, 8)}
	e.start()
	r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
	tab := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox.instance_1_1", Identity: "Firefox", Status: mixer.StatusPlaying}
	e.desktop.in <- mixer.PlayerAdded{Player: tab}
	e.eventually("R2 lit", func() bool { return e.ctl.led(r2) })
	offs := e.ctl.offCount(r2)

	// A short pause: skipped, and its timer comes later and does nothing.
	e.desktop.in <- mixer.PlayerStatusChanged{BusName: tab.BusName, Status: mixer.StatusPaused}
	e.desktop.in <- mixer.PlayerStatusChanged{BusName: tab.BusName, Status: mixer.StatusPlaying}
	e.waitLog("short pause not shown on the LEDs")
	time.Sleep(2 * 150 * time.Millisecond) // the test's PauseDelay has passed
	// A marker after the wait, so the timer's event has most likely been handled;
	// the stale-timer rules themselves are proved in the mixer's tests.
	e.desktop.in <- mixer.PlayerAdded{Player: mixer.Player{BusName: "org.mpris.MediaPlayer2.other", Identity: "Other"}}
	e.waitLog("media player not matched")
	if !e.ctl.led(r2) || e.ctl.offCount(r2) != offs {
		t.Errorf("R2 blinked during a short pause (lit %v, turned off %d times)", e.ctl.led(r2), e.ctl.offCount(r2)-offs)
	}

	// A pause that lasts: R2 goes dark, and not before the delay is over.
	start := time.Now()
	e.desktop.in <- mixer.PlayerStatusChanged{BusName: tab.BusName, Status: mixer.StatusPaused}
	e.eventually("R2 dark after the delay", func() bool { return !e.ctl.led(r2) })
	if waited := time.Since(start); waited < 150*time.Millisecond {
		t.Errorf("R2 went dark after %v, before the 150 ms delay", waited)
	}
	e.waitLog("pause shown on the LEDs")
}

// waitStatus waits until the last Status line sent is want.
func (e *env) waitStatus(want string) {
	e.t.Helper()
	e.eventually("status "+want, func() bool { return e.status.last() == want })
}

func TestSVC13_StatusLineFollowsTheController(t *testing.T) {
	e := newEnv(t, testConfig)
	e.status = &fakeStatus{}
	e.start()

	// The controller connects at once in the fake; testConfig assigns 3 controls.
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	e.send(mixer.ControllerDisconnected{})
	e.waitStatus(statusLine("controller not found"))

	e.send(mixer.ControllerConnected{})
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
	e.waitStatus(statusLine("controller released (another user in front)"))

	// A late event of the controller does not take it back (SVC-09).
	e.send(mixer.ControllerConnected{Resync: true})
	e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
	e.waitStatus(statusLine("controller not found")) // until the controller connects again
	// Nor does the connect of a session opened before the release: it has
	// the old epoch (SVC-09, SVC-13).
	e.send(mixer.ControllerConnected{})
	e.send(slider(1, 64)) // a later event, to know the connect was handled
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 64.0 / 127})
	// The status is set after the whole batch. An event sent only now lands
	// in a later batch, so once it is applied, that status is set.
	e.send(slider(1, 65))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 65.0 / 127})
	if got := e.status.last(); got != statusLine("controller not found") {
		t.Errorf("status after a stale connect = %q, want controller not found", got)
	}
	e.send(mixer.ControllerConnected{Epoch: 1})
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))
}

func TestSVC13_OnlyAChangeIsSent(t *testing.T) {
	e := newEnv(t, testConfig)
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	// The controller says it is there again (LED resync), and the service
	// resends the LEDs after the audio server's snapshot: nothing changes.
	e.send(mixer.ControllerConnected{Resync: true})
	e.send(slider(1, 64))
	e.waitApplied(mixer.SetStreamVolume{StreamID: spotify.ID, Volume: 64.0 / 127})

	want := []string{
		statusLine("controller not found"),
		statusLine("controller connected · 3 controls assigned"),
	}
	if got := e.status.list(); !reflect.DeepEqual(got, want) {
		t.Errorf("status lines = %q, want %q", got, want)
	}
}

func TestSVC13_WaitingForAValidConfiguration(t *testing.T) {
	e := newEnv(t, "[apps.broken]\n")
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("waiting for a valid configuration"))

	e.write(testConfig)
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))
}

func TestSVC13_TheNumberFollowsAReloadedConfiguration(t *testing.T) {
	e := newEnv(t, testConfig)
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	e.write(strings.Replace(testConfig, `slider8 = "mic"`, "", 1))
	e.waitStatus(statusLine("controller connected · 2 controls assigned"))
}

func TestSVC13_StatusSaysStoppingOnShutdown(t *testing.T) {
	e := newEnv(t, testConfig)
	e.status = &fakeStatus{}
	e.start()
	e.waitStatus(statusLine("controller connected · 3 controls assigned"))

	e.stop()
	if got, want := e.status.last(), statusLine("stopping"); got != want {
		t.Errorf("last status = %q, want %q", got, want)
	}
	// Shutdown waits for it to reach systemd, but only briefly (SVC-13).
	want := []string{statusLine("stopping") + " (waiting at most 200ms)"}
	e.status.mu.Lock()
	defer e.status.mu.Unlock()
	if !reflect.DeepEqual(e.status.flushed, want) {
		t.Errorf("Flush calls = %q, want %q", e.status.flushed, want)
	}
}

// The controller's LED resends come from their own goroutine, so one can arrive
// after the disconnect; it must not make a missing controller look connected,
// because no later event would correct the Status line (SVC-13).
func TestSVC13_ALateResyncDoesNotMakeTheControllerConnected(t *testing.T) {
	s := &service{}
	for _, step := range []struct {
		ev   mixer.Event
		want bool
	}{
		{mixer.ControllerConnected{}, true},
		{mixer.ControllerConnected{Resync: true}, true},
		{mixer.ControllerDisconnected{}, false},
		{mixer.ControllerConnected{Resync: true}, false}, // late
		{mixer.ControllerConnected{}, true},              // plugged in again
	} {
		s.trackController(step.ev)
		if s.connected != step.want {
			t.Fatalf("after %+v: connected = %v, want %v", step.ev, s.connected, step.want)
		}
	}

	// A connect while the controller is let go does not count either (SVC-09).
	s.connected, s.released = false, true
	s.trackController(mixer.ControllerConnected{})
	if s.connected {
		t.Error("a connect event while released made the controller connected")
	}
}
