package rawmidi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// fakeSys builds a fake /proc/asound and /dev/snd.
func fakeSys(t *testing.T, cards map[int]string, devices ...string) (procDir, devDir string) {
	t.Helper()
	root := t.TempDir()
	procDir, devDir = filepath.Join(root, "proc"), filepath.Join(root, "dev")
	for n, id := range cards {
		dir := filepath.Join(procDir, "card"+itoa(n))
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "id"), []byte(id+"\n"), 0o644))
	}
	must(t, os.MkdirAll(devDir, 0o755))
	for _, d := range devices {
		must(t, os.WriteFile(filepath.Join(devDir, d), nil, 0o644))
	}
	return procDir, devDir
}

func itoa(n int) string { return string(rune('0' + n)) }

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestHW05_FindByCardID(t *testing.T) {
	proc, dev := fakeSys(t, map[int]string{0: "PCH", 1: "Webcam", 2: "nanoKONTROL2"},
		"midiC2D1", "midiC2D0", "midiC0D0", "pcmC1D0c", "midiC2Dx")
	got, err := Find(proc, dev, "nanokontrol2") // case does not matter
	if err != nil || got != filepath.Join(dev, "midiC2D0") {
		t.Errorf("Find = %q, %v", got, err)
	}
	if ids := Cards(proc); !reflect.DeepEqual(ids, []string{"PCH", "Webcam", "nanoKONTROL2"}) {
		t.Errorf("Cards = %v", ids)
	}
}

func TestHW05_NotFound(t *testing.T) {
	proc, dev := fakeSys(t, map[int]string{0: "PCH", 1: "nanoKONTROL2"}, "midiC0D0")
	for _, port := range []string{"nanoKONTROL2", "nano", "Other"} {
		if _, err := Find(proc, dev, port); !errors.Is(err, ErrNotFound) {
			t.Errorf("Find(%q) = %v, want ErrNotFound", port, err)
		}
	}
	if _, err := Find(filepath.Join(t.TempDir(), "none"), dev, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no /proc/asound: %v", err)
	}
}

// fakePort is a connected controller. Input written to feed is read by the
// device; what the device writes ends up in written.
type fakePort struct {
	r    *io.PipeReader
	feed *io.PipeWriter

	mu      sync.Mutex
	written bytes.Buffer
	onClose func() // run once, on the next Close
	closed  bool
}

func newFakePort() *fakePort {
	r, w := io.Pipe()
	return &fakePort{r: r, feed: w}
}

func (p *fakePort) Read(b []byte) (int, error) { return p.r.Read(b) }
func (p *fakePort) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.written.Write(b)
}
func (p *fakePort) Close() error {
	p.mu.Lock()
	p.closed = true
	hook := p.onClose
	p.onClose = nil
	p.mu.Unlock()
	if hook != nil {
		hook()
	}
	return p.r.Close()
}

// whenClosed runs f once, on the port's next Close.
func (p *fakePort) whenClosed(f func()) {
	p.mu.Lock()
	p.onClose = f
	p.mu.Unlock()
}

func (p *fakePort) isClosed() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closed
}
func (p *fakePort) out() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]byte(nil), p.written.Bytes()...)
}

// unplug makes the next Read fail like a removed USB device.
func (p *fakePort) unplug() { _ = p.feed.CloseWithError(syscall.ENODEV) }

// logBuf collects log output for assertions.
type logBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func (l *logBuf) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

// harness runs a Device whose find and open are controlled by the test.
type harness struct {
	t      *testing.T
	d      *Device
	log    *logBuf
	events chan mixer.Event
	cancel context.CancelFunc
	done   chan error

	mu      sync.Mutex
	present bool  // find succeeds
	openErr error // open fails with this
	ports   []*fakePort
	inFind  func() // run once, inside the next find, in Run's goroutine
	inOpen  func() // run once, inside the next open, in Run's goroutine
	// gate, if set, holds the next open after it signals entered: the test
	// can then act while Run is between opening the file and its session.
	gate    chan struct{}
	entered chan struct{}
}

func newHarness(t *testing.T) *harness { return newHarnessWith(t, make(chan mixer.Event, 64)) }

func newHarnessWith(t *testing.T, events chan mixer.Event) *harness {
	return newHarnessAt(t, events, false, nil, 0)
}

// newHarnessAt starts the adapter with the controller already present (or
// not), opening it failing with openErr, and the grace period after plugging
// in (0: 50 ms).
func newHarnessAt(t *testing.T, events chan mixer.Event, present bool, openErr error, grace time.Duration) *harness {
	h := buildHarness(t, events, present, openErr, grace)
	h.run()
	return h
}

// buildHarness is newHarnessAt without starting Run.
func buildHarness(t *testing.T, events chan mixer.Event, present bool, openErr error, grace time.Duration) *harness {
	h := &harness{t: t, log: &logBuf{}, events: events, done: make(chan error, 1), present: present, openErr: openErr}
	h.d = New(slog.New(slog.NewTextHandler(h.log, &slog.HandlerOptions{Level: slog.LevelDebug})), "nanoKONTROL2")
	h.d.poll = 5 * time.Millisecond
	h.d.procDir = t.TempDir()
	h.d.resync = nil // tested on its own
	h.d.ledGap = 0
	h.d.accessGrace = 50 * time.Millisecond
	if grace > 0 {
		h.d.accessGrace = grace
	}
	h.d.accessPoll = 5 * time.Millisecond
	h.d.find = func() (string, error) {
		present, _ := h.attempt(&h.inFind)
		if !present {
			return "", ErrNotFound
		}
		return "/dev/snd/midiC1D0", nil
	}
	h.d.open = func(string) (io.ReadWriteCloser, error) {
		if _, openErr := h.attempt(&h.inOpen); openErr != nil {
			return nil, openErr
		}
		h.mu.Lock()
		gate, entered := h.gate, h.entered
		h.gate = nil
		h.mu.Unlock()
		if gate != nil {
			entered <- struct{}{}
			<-gate
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		p := newFakePort()
		h.ports = append(h.ports, p)
		return p, nil
	}
	return h
}

// run starts Run.
func (h *harness) run() {
	var ctx context.Context
	ctx, h.cancel = context.WithCancel(context.Background())
	go func() { h.done <- h.d.Run(ctx, h.events) }()
	h.t.Cleanup(h.stop)
}

// attempt returns the present and openErr that one find or open works with, and
// first runs the one-shot function at f, if set. All three are read under one
// lock, so an attempt sees either all of a setDuring or nothing of it. The
// function runs outside h.mu: it may call setDuring itself.
func (h *harness) attempt(f *func()) (present bool, openErr error) {
	h.mu.Lock()
	present, openErr = h.present, h.openErr
	run := *f
	*f = nil
	h.mu.Unlock()
	if run != nil {
		run()
	}
	return present, openErr
}

// setDuring is set, and arms run to happen once inside the next find or open
// (at is &h.inFind or &h.inOpen). Both change together, so that find or open
// is the first to see the new present and openErr.
func (h *harness) setDuring(present bool, openErr error, at *func(), run func()) {
	h.mu.Lock()
	h.present, h.openErr, *at = present, openErr, run
	h.mu.Unlock()
}

func (h *harness) set(present bool, openErr error) {
	h.mu.Lock()
	h.present, h.openErr = present, openErr
	h.mu.Unlock()
}

func (h *harness) port() *fakePort {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.ports[len(h.ports)-1]
}

func (h *harness) next() mixer.Event {
	h.t.Helper()
	select {
	case ev := <-h.events:
		return ev
	case <-time.After(5 * time.Second):
		h.t.Fatal("no event")
		return nil
	}
}

func (h *harness) stop() {
	if h.cancel == nil {
		return
	}
	h.cancel()
	h.cancel = nil
	select {
	case err := <-h.done:
		if !errors.Is(err, context.Canceled) {
			h.t.Errorf("Run = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		h.t.Error("Run did not stop")
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func TestSVC03_ConnectReadUnplugReplug(t *testing.T) {
	h := newHarness(t)
	eventually(t, "not-found warning", func() bool { return h.log.count("controller not found") == 1 })
	time.Sleep(30 * time.Millisecond) // several more polls
	if n := h.log.count("controller not found"); n != 1 {
		t.Errorf("not-found warning logged %d times, want once", n)
	}
	if err := h.d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: 1}, true); !errors.Is(err, ErrNotConnected) {
		t.Errorf("SetLED while away = %v", err)
	}

	// Plugged in.
	h.set(true, nil)
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("first event %v, want ControllerConnected", ev)
	}
	if h.log.count("LED mode is set to External") != 1 {
		t.Error("HW-03 info message missing")
	}
	p := h.port()
	// Slider 3 to 100 on MIDI channel 2, then S1 pressed and released.
	go func() { _, _ = p.feed.Write([]byte{0xB1, 2, 100, 32, 127, 32, 0}) }()
	want := []mixer.Event{
		mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 3}, Value: 100},
		mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1},
		mixer.ButtonReleased{Button: mixer.ButtonS, Column: 1}, // INPUT-08
	}
	for _, w := range want {
		if ev := h.next(); ev != w {
			t.Errorf("event %v, want %v", ev, w)
		}
	}
	// LEDs go out on the channel the controller uses.
	eventually(t, "channel learned", func() bool { return h.d.channel.Load() == 1 })
	if err := h.d.SetLED(mixer.LED{Button: mixer.ButtonM, Column: 2}, true); err != nil {
		t.Fatal(err)
	}
	if got := p.out(); !bytes.Equal(got, []byte{0xB1, 49, 127}) {
		t.Errorf("LED bytes % x", got)
	}
	// Buttons without an LED get nothing.
	if err := h.d.SetLED(mixer.LED{Transport: mixer.TrackPrev}, true); err != nil || h.d.HasLED(mixer.LED{Transport: mixer.TrackPrev}) {
		t.Errorf("SetLED(track◀) = %v", err)
	}
	if got := p.out(); len(got) != 3 {
		t.Errorf("bytes sent for an LED that does not exist: % x", got)
	}

	// Unplugged.
	h.set(false, nil)
	p.unplug()
	eventually(t, "disconnect", func() bool { return h.log.count("controller disconnected") == 1 })
	if ev := h.next(); ev != (mixer.ControllerDisconnected{}) { // held states end (INPUT-07)
		t.Fatalf("after unplug: %v, want ControllerDisconnected", ev)
	}
	eventually(t, "SetLED fails", func() bool {
		return errors.Is(h.d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: 1}, true), ErrNotConnected)
	})

	// Plugged in again: connected once more, all LEDs will be re-sent (LED-07).
	h.set(true, nil)
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("after replug: %v, want ControllerConnected", ev)
	}
}

func TestHW06_BusyDevice(t *testing.T) {
	h := newHarness(t)
	h.set(true, &os.PathError{Op: "open", Path: "/dev/snd/midiC1D0", Err: syscall.EBUSY})
	eventually(t, "busy error", func() bool { return h.log.count("in use by another program") == 1 })
	time.Sleep(30 * time.Millisecond)
	if n := h.log.count("in use by another program"); n != 1 {
		t.Errorf("busy error logged %d times, want once", n)
	}
	if h.log.count("/dev/snd/midiC1D0") == 0 {
		t.Error("busy error does not name the device")
	}
	h.set(true, nil) // the other program let go
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
}

func TestOpenErrors(t *testing.T) {
	for name, err := range map[string]error{
		"permission": &os.PathError{Op: "open", Path: "x", Err: syscall.EACCES},
		"other":      &os.PathError{Op: "open", Path: "x", Err: syscall.EIO},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.set(true, err)
			want := map[string]string{"permission": "no permission", "other": "cannot open the controller"}[name]
			eventually(t, want, func() bool { return h.log.count(want) == 1 })
		})
	}
}

var denied = &os.PathError{Op: "open", Path: "/dev/snd/midiC1D0", Err: syscall.EACCES}

func TestHW08_PermissionRightAfterPluggingInIsRetriedQuietly(t *testing.T) {
	h := newHarnessAt(t, make(chan mixer.Event, 64), false, nil, time.Minute) // grace longer than the test
	eventually(t, "not-found warning", func() bool { return h.log.count("controller not found") == 1 })
	h.set(true, denied) // plugged in; access not granted yet
	eventually(t, "debug retry", func() bool { return h.log.count("controller not accessible yet") == 1 })
	h.set(true, nil) // access granted
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	if n := h.log.count("no permission"); n != 0 {
		t.Errorf("permission error logged %d times right after plugging in, want none:\n%s", n, h.log.String())
	}
	if h.log.count("level=DEBUG msg=\"controller not accessible yet") != 1 {
		t.Errorf("the retry is not logged once at debug:\n%s", h.log.String())
	}
}

func TestHW08_PermissionStillDeniedAfterTheGraceIsAnError(t *testing.T) {
	h := newHarness(t)
	eventually(t, "not-found warning", func() bool { return h.log.count("controller not found") == 1 })
	h.set(true, denied)
	eventually(t, "permission error", func() bool { return h.log.count("no permission") == 1 })
	time.Sleep(30 * time.Millisecond) // several more polls
	if n := h.log.count("no permission"); n != 1 {
		t.Errorf("permission error logged %d times, want once", n)
	}
}

// Found on the v0.2.1-rc3 hardware checklist (#104): a second user's Apptrol
// starts with their login, before the system gives them the rights to the
// controller.
func TestHW08_PermissionDeniedRightAfterStartIsRetriedQuietly(t *testing.T) {
	h := newHarnessAt(t, make(chan mixer.Event, 64), true, denied, time.Minute) // grace longer than the test
	eventually(t, "debug retry", func() bool { return h.log.count("controller not accessible yet") == 1 })
	h.set(true, nil) // granted
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	if n := h.log.count("no permission"); n != 0 {
		t.Errorf("permission error logged right after the start:\n%s", h.log.String())
	}
	if !strings.Contains(h.log.String(), `level=DEBUG msg="controller not accessible yet; retrying" apptrol.component=controller apptrol.controller.device=/dev/snd/midiC1D0 apptrol.controller.grace=started error.type=controller_permission_denied`) {
		t.Errorf("retry record:\n%s", h.log.String())
	}
}

func TestHW08_PermissionDeniedAfterTheStartGraceIsAnError(t *testing.T) {
	h := newHarnessAt(t, make(chan mixer.Event, 64), true, denied, 0) // grace 50 ms
	eventually(t, "permission error", func() bool { return h.log.count("no permission") == 1 })
	time.Sleep(30 * time.Millisecond) // several more polls
	if n := h.log.count("no permission"); n != 1 {
		t.Errorf("permission error logged %d times, want once", n)
	}
}

func TestSVC11_BusyRightAfterStartIsRetriedQuietly(t *testing.T) {
	h := newHarnessAt(t, make(chan mixer.Event, 64), true, busy, time.Minute) // grace longer than the test
	eventually(t, "debug retry", func() bool { return h.log.count("controller still held by the other session") == 1 })
	h.set(true, nil) // the other user's Apptrol let go
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	if n := h.log.count("in use by another program"); n != 0 {
		t.Errorf("busy logged as an error right after the start:\n%s", h.log.String())
	}
	if h.log.count("apptrol.controller.grace=started") != 1 {
		t.Errorf("the retry does not say it follows the start:\n%s", h.log.String())
	}
}

func TestHW06_BusyRightAfterPluggingInIsAnErrorAtOnce(t *testing.T) {
	// No other session can hold a controller that was just plugged in. The
	// plug-in is the latest moment, so it wins over the start's grace.
	h := newHarnessAt(t, make(chan mixer.Event, 64), false, nil, time.Minute)
	eventually(t, "not-found warning", func() bool { return h.log.count("controller not found") == 1 })
	h.set(true, busy)
	eventually(t, "busy error", func() bool { return h.log.count("in use by another program") == 1 })
}

func TestStopWhileConnected(t *testing.T) {
	h := newHarness(t)
	h.set(true, nil)
	h.next()
	h.stop() // must end the pending Read
}

func TestStopWhileSending(t *testing.T) {
	h := newHarnessWith(t, make(chan mixer.Event)) // unbuffered: Run blocks on every send
	h.set(true, nil)
	h.next() // ControllerConnected
	p := h.port()
	go func() { _, _ = p.feed.Write([]byte{0xB0, 0, 1}) }()
	time.Sleep(20 * time.Millisecond) // Run is now blocked sending the slider event
	h.stop()
}

func TestStopBeforeConnectedIsSent(t *testing.T) {
	h := newHarnessWith(t, make(chan mixer.Event))
	h.set(true, nil)
	eventually(t, "connected", func() bool { return h.log.count("controller connected") == 1 })
	h.stop() // Run is blocked sending ControllerConnected
}

func TestLED07_StateSentAgainAfterConnect(t *testing.T) {
	// The controller ignores LED messages while it starts up after being
	// plugged in, so the mixer is asked for all LEDs again a little later.
	h := newHarness(t)
	h.d.resync = []time.Duration{20 * time.Millisecond, 60 * time.Millisecond}
	start := time.Now()
	h.set(true, nil)
	for i, want := range []mixer.Event{
		mixer.ControllerConnected{},
		mixer.ControllerConnected{Resync: true},
		mixer.ControllerConnected{Resync: true},
	} {
		if ev := h.next(); ev != want {
			t.Fatalf("event %d: %v, want %v", i, ev, want)
		}
	}
	if d := time.Since(start); d < 60*time.Millisecond {
		t.Errorf("three ControllerConnected within %v, want the last after 60ms", d)
	}
	select {
	case ev := <-h.events:
		t.Errorf("unexpected fourth event %v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestLED07_ResyncStopsWithTheSession(t *testing.T) {
	h := newHarness(t)
	h.d.resync = []time.Duration{50 * time.Millisecond}
	h.set(true, nil)
	h.next() // ControllerConnected
	h.set(false, nil)
	h.port().unplug()
	eventually(t, "disconnect", func() bool { return h.log.count("controller disconnected") == 1 })
	if ev := h.next(); ev != (mixer.ControllerDisconnected{}) {
		t.Fatalf("after unplug: %v, want ControllerDisconnected", ev)
	}
	select {
	case ev := <-h.events:
		t.Errorf("event %v after the controller was unplugged", ev)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestLED07_LEDMessagesArePaced(t *testing.T) {
	h := newHarness(t)
	h.d.ledGap = 15 * time.Millisecond
	h.set(true, nil)
	h.next()
	start := time.Now()
	for col := 1; col <= 3; col++ {
		if err := h.d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: col}, true); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 30*time.Millisecond {
		t.Errorf("3 LED messages took %v, want at least 2 gaps of 15ms", d)
	}
	if got := len(h.port().out()); got != 9 {
		t.Errorf("%d bytes written, want 9", got)
	}
}

// A full pipe with nobody reading stands in for a wedged controller that never
// accepts writes: without a write deadline, SetLED would block in the write
// forever (SVC-05, #258). The pipe is made the way openRaw makes the device:
// non-blocking, wrapped with os.NewFile, so it supports SetWriteDeadline.
func TestSVC05_SetLEDReturnsOnWriteDeadline(t *testing.T) {
	var p [2]int
	must(t, syscall.Pipe2(p[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK))
	r := os.NewFile(uintptr(p[0]), "|0")
	w := os.NewFile(uintptr(p[1]), "|1")
	defer func() { _ = r.Close(); _ = w.Close() }()
	pipeCap, err := unix.FcntlInt(uintptr(p[1]), unix.F_GETPIPE_SZ, 0)
	if err != nil || pipeCap <= 0 {
		pipeCap = 64 * 1024
	}
	// Fill the pipe exactly: every one of these writes fits, so none blocks,
	// and the next write has no room left.
	chunk := make([]byte, 4096)
	for filled := 0; filled < pipeCap; {
		n, err := w.Write(chunk[:min(pipeCap-filled, len(chunk))])
		if err != nil {
			t.Fatal(err)
		}
		filled += n
	}

	log := &logBuf{}
	d := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "nanoKONTROL2")
	d.ledGap = 0
	d.ledWriteTimeout = 100 * time.Millisecond
	d.mu.Lock()
	d.cur, d.curPath = w, "/dev/snd/midiC1D0"
	d.mu.Unlock()

	start := time.Now()
	err = d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: 1}, true)
	if !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("SetLED = %v, want os.ErrDeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("SetLED returned after %v, want it bounded by the write deadline", elapsed)
	}
	// The failure is warned once per outage, not once per LED.
	_ = d.SetLED(mixer.LED{Button: mixer.ButtonM, Column: 1}, true)
	_ = d.SetLED(mixer.LED{Button: mixer.ButtonR, Column: 1}, true)
	if n := log.count("LED write failed"); n != 1 {
		t.Errorf("LED write failure logged %d times, want once per outage:\n%s", n, log.String())
	}
	if !strings.Contains(log.String(), "level=WARN") || !strings.Contains(log.String(), "error.type=led_failed") {
		t.Errorf("the warning does not carry level and error type:\n%s", log.String())
	}
}

var errStalled = errors.New("controller stalled")

// stallPort is a controller whose writes fail until it is told otherwise. It
// has no SetWriteDeadline, so its writes fail at once, as a device that
// errors does.
type stallPort struct{ fail bool }

func (p *stallPort) Read([]byte) (int, error) { return 0, io.EOF }
func (p *stallPort) Write(b []byte) (int, error) {
	if p.fail {
		return 0, errStalled
	}
	return len(b), nil
}
func (p *stallPort) Close() error { return nil }

func TestSVC05_LEDWriteFailureIsLoggedOncePerOutage(t *testing.T) {
	log := &logBuf{}
	d := New(slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})), "nanoKONTROL2")
	d.ledGap = 0
	p := &stallPort{fail: true}
	d.mu.Lock()
	d.cur, d.curPath = p, "/dev/snd/midiC1D0"
	d.mu.Unlock()

	for col := 1; col <= 3; col++ {
		if err := d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: col}, true); !errors.Is(err, errStalled) {
			t.Fatalf("SetLED = %v, want errStalled", err)
		}
	}
	if n := log.count("LED write failed"); n != 1 {
		t.Errorf("failure logged %d times during one outage, want once:\n%s", n, log.String())
	}
	p.fail = false // the controller accepts writes again
	if err := d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: 1}, true); err != nil {
		t.Fatal(err)
	}
	if n := log.count("LED write failed"); n != 1 {
		t.Errorf("a successful write was logged as a failure:\n%s", log.String())
	}
	p.fail = true // a new outage
	_ = d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: 1}, true)
	if n := log.count("LED write failed"); n != 2 {
		t.Errorf("a new outage was not logged again: %d warnings:\n%s", n, log.String())
	}
}

// Only errors that mean "the controller is gone" are an unplug; a refused or stalled
// write is not (LED-13, ADR 0054 section 1).
func TestLED13_IsUnplug(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{ErrNotConnected, true},
		{fmt.Errorf("wrapped: %w", ErrNotConnected), true},
		{&os.PathError{Op: "write", Path: "midi", Err: syscall.ENODEV}, true},
		{io.EOF, true},
		{nil, false},
		{&os.PathError{Op: "write", Path: "midi", Err: os.ErrDeadlineExceeded}, false},
		{&os.PathError{Op: "write", Path: "midi", Err: syscall.EIO}, false},
		{errStalled, false},
	} {
		if got := IsUnplug(tc.err); got != tc.want {
			t.Errorf("IsUnplug(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestOpenRawFIFO(t *testing.T) {
	// A FIFO stands in for the device: openRaw must give a file whose Read
	// returns when it is closed, as Run relies on.
	path := filepath.Join(t.TempDir(), "midi")
	must(t, syscall.Mkfifo(path, 0o600))
	f, err := openRaw(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{0xB0, 1, 2}); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 8)
	if n, err := f.Read(buf); err != nil || !bytes.Equal(buf[:n], []byte{0xB0, 1, 2}) {
		t.Fatalf("Read = % x, %v", buf[:n], err)
	}
	done := make(chan error, 1)
	go func() { _, err := f.Read(buf); done <- err }()
	time.Sleep(20 * time.Millisecond)
	_ = f.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Error("Read after Close returned no error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not end a pending Read")
	}

	if _, err := openRaw(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("openRaw(missing) = %v", err)
	}
}

// ---- another user in front (ADR 0029) -------------------------------------------

// connected starts a harness with the controller present and waits until it
// is connected.
func connected(t *testing.T, grace time.Duration) *harness {
	t.Helper()
	h := newHarnessAt(t, make(chan mixer.Event, 64), true, nil, grace)
	if ev := h.next(); ev != (mixer.ControllerConnected{}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	return h
}

func (h *harness) opened() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.ports)
}

func TestSVC09_ReleaseClosesTheControllerAndStopsLooking(t *testing.T) {
	h := connected(t, 0)
	h.d.Release()
	eventually(t, "released", func() bool { return h.log.count("controller released") == 1 })
	time.Sleep(30 * time.Millisecond) // several polls
	if n := h.opened(); n != 1 {
		t.Errorf("opened %d times while released, want only the first", n)
	}
	if n := h.log.count("controller disconnected"); n != 0 {
		t.Errorf("a release was logged as a disconnect:\n%s", h.log.String())
	}
	select {
	case ev := <-h.events:
		t.Errorf("event %v after a release; held states are ended by the mixer", ev)
	default:
	}
	if err := h.d.SetLED(mixer.LED{Button: mixer.ButtonS, Column: 1}, true); !errors.Is(err, ErrNotConnected) {
		t.Errorf("SetLED while released = %v, want ErrNotConnected", err)
	}
	if !strings.Contains(h.log.String(), `msg="controller released" apptrol.component=controller apptrol.controller.device=/dev/snd/midiC1D0`) {
		t.Errorf("release record:\n%s", h.log.String())
	}
}

// The connect names how many times the controller had been let go when its
// session began, and so does each of its LED resends, so the service can
// tell a queued connect of an already released session from its own release
// count (TRAY-02, SVC-09, SVC-11, ADR 0053 §2).
func TestSVC09_TheConnectNamesTheReleasesOfItsSession(t *testing.T) {
	h := newHarness(t)
	h.d.resync = []time.Duration{10 * time.Millisecond, 20 * time.Millisecond}
	h.set(true, nil)
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 0}) {
		t.Fatalf("first connect %v, want Releases 0", ev)
	}
	if ev := h.next(); ev != (mixer.ControllerConnected{Resync: true, Epoch: 0}) {
		t.Fatalf("first resync %v, want Releases 0", ev)
	}
	if ev := h.next(); ev != (mixer.ControllerConnected{Resync: true, Epoch: 0}) {
		t.Fatalf("second resync %v, want Releases 0", ev)
	}

	// Let go and taken back at once, before the session has noticed (#337):
	// the next session's connect and resends name the one release.
	h.d.Release()
	h.d.Take(1)
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("connect after the take %v, want Releases 1", ev)
	}
	if ev := h.next(); ev != (mixer.ControllerConnected{Resync: true, Epoch: 1}) {
		t.Fatalf("resync after the take %v, want Releases 1", ev)
	}
}

// A Release before Run starts is counted too: the first session's connect
// names it, so the counts still agree (SVC-09, SVC-11).
func TestSVC09_AReleaseBeforeRunIsNamedByTheFirstConnect(t *testing.T) {
	h := buildHarness(t, make(chan mixer.Event, 64), true, nil, 0)
	h.d.Release()
	h.d.Take(1)
	h.run()
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("first connect %v, want Releases 1", ev)
	}
}

func TestSVC09_TakeConnectsAtOnce(t *testing.T) {
	h := connected(t, 0)
	h.d.poll = time.Minute // only Take may make it look again
	h.d.Release()
	eventually(t, "released", func() bool { return h.log.count("controller released") == 1 })
	start := time.Now()
	h.d.Take(1)
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) { // the LEDs follow (LED-07)
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("connected %v after Take, want at once", d)
	}
}

func TestSVC09_ReleaseBeforeTheSessionStartsIsNotLost(t *testing.T) {
	h := newHarnessAt(t, make(chan mixer.Event, 64), false, nil, 0)
	h.d.Release() // before the controller is even found
	h.set(true, nil)
	time.Sleep(30 * time.Millisecond)
	if n := h.opened(); n != 0 {
		t.Errorf("opened %d times while released, want none", n)
	}
	h.d.Take(1)
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
}

var busy = &os.PathError{Op: "open", Path: "/dev/snd/midiC1D0", Err: syscall.EBUSY}

func TestSVC11_BusyRightAfterTakeIsRetriedQuietly(t *testing.T) {
	h := connected(t, time.Minute) // grace longer than the test
	h.d.Release()
	eventually(t, "released", func() bool { return h.log.count("controller released") == 1 })
	h.set(true, busy) // the other user's Apptrol still has it
	h.d.Take(1)
	eventually(t, "debug retry", func() bool { return h.log.count("controller still held by the other session") == 1 })
	h.set(true, nil) // it let go
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	if n := h.log.count("in use by another program"); n != 0 {
		t.Errorf("busy logged as an error right after Take:\n%s", h.log.String())
	}
	if !strings.Contains(h.log.String(), `level=DEBUG msg="controller still held by the other session; retrying" apptrol.component=controller apptrol.controller.device=/dev/snd/midiC1D0 apptrol.controller.grace=taken_back error.type=controller_busy`) {
		t.Errorf("retry record:\n%s", h.log.String())
	}
}

func TestSVC11_BusyAfterTheGraceIsAnError(t *testing.T) {
	h := connected(t, 0) // grace 50 ms
	h.d.Release()
	eventually(t, "released", func() bool { return h.log.count("controller released") == 1 })
	h.set(true, busy)
	h.d.Take(1)
	eventually(t, "busy error", func() bool { return h.log.count("in use by another program") == 1 }) // HW-06
}

// Found on the v0.2.1-rc2 hardware checklist: back from another user, the
// system gives this user the rights to the controller a moment after logind
// says they are in front.
func TestSVC11_PermissionDeniedRightAfterTakeIsRetriedQuietly(t *testing.T) {
	h := connected(t, time.Minute) // grace longer than the test
	h.d.Release()
	eventually(t, "released", func() bool { return h.log.count("controller released") == 1 })
	h.set(true, denied) // the rights are still with the other session
	h.d.Take(1)
	eventually(t, "debug retry", func() bool { return h.log.count("controller not accessible yet") == 1 })
	h.set(true, nil) // granted
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected", ev)
	}
	if n := h.log.count("no permission"); n != 0 {
		t.Errorf("permission error logged right after Take:\n%s", h.log.String())
	}
}

// releaseTakenBackAtOnce releases the connected controller and takes it back
// before Run can see the release (#337): Take runs inside the Close that
// Release makes while it holds d.mu, so it always lands before the session
// ends and Run looks at the released flag. No timing is involved.
func releaseTakenBackAtOnce(h *harness) {
	h.port().whenClosed(func() { h.d.Take(1) })
	h.d.Release()
}

func TestSVC09_ReleaseTakenBackAtOnceIsNoDisconnect(t *testing.T) {
	h := connected(t, 0)
	releaseTakenBackAtOnce(h)
	// Connects again as after Take (LED-07); a phantom ControllerDisconnected
	// would come first and reset held states and LEDs once more.
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected; a release is no disconnect (SVC-09):\n%s", ev, h.log.String())
	}
	if n := h.log.count("controller disconnected"); n != 0 {
		t.Errorf("a release was logged as a disconnect:\n%s", h.log.String())
	}
	if n := h.log.count("controller released"); n != 1 {
		t.Errorf("release logged %d times, want once:\n%s", n, h.log.String())
	}
}

func TestSVC11_ReleaseTakenBackAtOnceKeepsTheGrace(t *testing.T) {
	h := connected(t, time.Minute) // grace longer than the test
	h.set(true, busy)              // the other user's Apptrol still has it
	releaseTakenBackAtOnce(h)
	eventually(t, "debug retry", func() bool { return h.log.count("controller still held by the other session") == 1 })
	if !strings.Contains(h.log.String(), "apptrol.controller.grace=taken_back") {
		t.Errorf("the retry does not follow the Take (SVC-11):\n%s", h.log.String())
	}
	h.set(true, nil) // it let go
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected:\n%s", ev, h.log.String())
	}
}

// The service can let go of the controller before the adapter's Run starts:
// that Release's Take is still a take-back, with its grace (SVC-11, #337).
func TestSVC11_ReleaseBeforeRunStartsKeepsTheGrace(t *testing.T) {
	h := buildHarness(t, make(chan mixer.Event, 64), true, busy, time.Minute) // grace longer than the test
	h.d.Release()
	h.d.Take(1) // before Run, so that it can never see the release itself
	h.run()
	eventually(t, "debug retry", func() bool { return h.log.count("controller still held by the other session") == 1 })
	if log := h.log.String(); !strings.Contains(log, "apptrol.controller.grace=taken_back") || strings.Contains(log, "apptrol.controller.grace=started") {
		t.Errorf("the retry does not follow the Take:\n%s", log)
	}
	h.set(true, nil) // it let go
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected:\n%s", ev, h.log.String())
	}
}

// A Release and its Take that both come while Run looks for or opens the
// controller: the failed open is judged as one right after the Take, not with
// the grace from before it (SVC-11, #337). Busy right after plugging in is an
// error at once (HW-06), so without the Take's grace it would be logged as one.
func TestSVC11_TakeDuringAnAttemptKeepsTheGrace(t *testing.T) {
	for name, at := range map[string]func(*harness) *func(){
		"find": func(h *harness) *func() { return &h.inFind },
		"open": func(h *harness) *func() { return &h.inOpen },
	} {
		t.Run(name, func(t *testing.T) {
			h := connected(t, time.Minute) // grace longer than the test
			h.set(false, nil)
			h.port().unplug()
			if ev := h.next(); ev != (mixer.ControllerDisconnected{}) {
				t.Fatalf("after unplug: %v, want ControllerDisconnected", ev)
			}
			eventually(t, "not-found warning", func() bool { return h.log.count("controller not found") == 1 })
			// Plugged in again while the other user's Apptrol has it, and
			// the seat goes there and back during the attempt.
			h.setDuring(true, busy, at(h), func() { h.d.Release(); h.d.Take(1) })
			eventually(t, "debug retry", func() bool { return h.log.count("controller still held by the other session") == 1 })
			if n := h.log.count("in use by another program"); n != 0 {
				t.Errorf("busy right after the Take logged as an error:\n%s", h.log.String())
			}
			if !strings.Contains(h.log.String(), "apptrol.controller.grace=taken_back") {
				t.Errorf("the retry does not follow the Take:\n%s", h.log.String())
			}
			h.set(true, nil) // it let go
			if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
				t.Fatalf("got %v, want ControllerConnected:\n%s", ev, h.log.String())
			}
		})
	}
}

// A Release and its Take that both come while Run looks for a controller that is
// not there: it is reported once, after the Take, and not also for the attempt
// that the Release overtook (SVC-09, #337).
func TestSVC09_TakeDuringAFailedFindReportsMissingOnce(t *testing.T) {
	h := connected(t, 0)
	third := make(chan struct{})
	// The third find starts only after Run has dealt with the first two.
	h.setDuring(false, nil, &h.inFind, func() {
		h.setDuring(false, nil, &h.inFind, func() {
			h.setDuring(false, nil, &h.inFind, func() { close(third) })
		})
		h.d.Release()
		h.d.Take(1)
	})
	h.port().unplug()
	if ev := h.next(); ev != (mixer.ControllerDisconnected{}) {
		t.Fatalf("after unplug: %v, want ControllerDisconnected", ev)
	}
	select {
	case <-third:
	case <-time.After(5 * time.Second):
		t.Fatalf("Run stopped looking for the controller:\n%s", h.log.String())
	}
	if n := h.log.count("controller not found"); n != 1 {
		t.Errorf("missing controller logged %d times, want once:\n%s", n, h.log.String())
	}
}

// A file opened before a release and a take-back that both happened while
// Run was between opening it and starting its session belongs to neither: it
// may hold bytes from before the release or from the other user's session.
// It is closed unread, and the controller is opened again for the new epoch
// (SVC-09, INPUT-07).
func TestSVC09_AFileOpenedAcrossReleaseAndTakeIsDropped(t *testing.T) {
	h := newHarnessAt(t, make(chan mixer.Event, 64), false, nil, 0)
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	h.mu.Lock()
	h.gate, h.entered, h.present = gate, entered, true
	h.mu.Unlock()
	<-entered // Run is opening the file
	h.d.Release()
	h.d.Take(1)
	close(gate) // the open returns a file from before the release
	if ev := h.next(); ev != (mixer.ControllerConnected{Epoch: 1}) {
		t.Fatalf("got %v, want ControllerConnected{Epoch: 1}", ev)
	}
	if n := h.opened(); n != 2 {
		t.Fatalf("opened %d times, want the stale file and a new one", n)
	}
	h.mu.Lock()
	stale, fresh := h.ports[0], h.ports[1]
	h.mu.Unlock()
	if !stale.isClosed() || fresh.isClosed() {
		t.Errorf("stale closed = %v, new closed = %v; want only the stale one closed", stale.isClosed(), fresh.isClosed())
	}
	if n := h.log.count("controller disconnected"); n != 0 {
		t.Errorf("a release and take-back were logged as a disconnect:\n%s", h.log.String())
	}
}
