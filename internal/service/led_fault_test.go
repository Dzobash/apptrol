package service

// The LED write fault: the controller is connected, but the system no longer takes LED
// writes for it (LED-13, ADR 0054 sections 1 to 3). The tests run the whole loop on a
// fake clock. After writes that fail at once, the driver tries again 0.1, 0.3, 0.7, 1.5
// and 3.1 s after the first failure.

import (
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/controller/rawmidi"
	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/mixer"
)

var errRefused = errors.New("write refused")

func refuse(mixer.LED) error { return errRefused }

// faultTest is a service with a tray icon and a display, whose controller is connected
// and shows its first frames.
type faultTest struct {
	*env
	d *fakeDisplay
}

func ledFaultTest(t *testing.T, test func(*faultTest)) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		d.take()
		test(&faultTest{e, d})
	})
}

func (f *faultTest) tray() desktop.TrayStatus { return f.bus.(*aliveDesktop).lastTray() }

// draw has every LED sent again, unless the driver waits for its next retry.
func (f *faultTest) draw() {
	f.send(mixer.ControllerConnected{Resync: true})
	synctest.Wait()
}

func (f *faultTest) wait(d time.Duration) {
	<-time.After(d)
	synctest.Wait()
}

// want checks what the display was told since the last time, and the tray's reason now.
func (f *faultTest) want(what, reason string, calls ...string) {
	f.t.Helper()
	f.d.want(f.t, what, calls...)
	if st := f.tray(); st.Reason != reason {
		f.t.Errorf("%s: tray = %+v, want the reason %s", what, st, reason)
	}
}

// Both surfaces warn exactly 2 s after the first failure, however often a write fails
// meanwhile, and both stop with the first complete frame (LED-13, OSD-31, TRAY-02,
// TRAY-03, TRAY-07).
func TestLED13_OSD31_TRAY02_BothWarnAfterTwoSecondsAndStopTogether(t *testing.T) {
	ledFaultTest(t, func(f *faultTest) {
		f.ctl.failWrites(refuse)
		f.draw()
		f.wait(1999 * time.Millisecond) // four retries have failed too
		f.want("before 2 s", "none")
		f.wait(time.Millisecond)
		f.want("at 2 s", "led_output_failing", "led fault true")
		if st := f.tray(); st.Level != desktop.TrayWarning || st.Text != trayLineLEDs || st.Title != "Apptrol: "+trayLineLEDs {
			f.t.Errorf("tray = %+v, want the LED warning", st)
		}
		if !levelRecord(f.out.String(), "warning", "led_output_failing") {
			f.t.Errorf("no record of the level (TRAY-07):\n%s", f.out.String())
		}
		f.wait(time.Minute)
		f.want("still the same fault", "led_output_failing")

		f.ctl.failWrites(nil)
		f.wait(3200 * time.Millisecond) // the longest wait of the driver
		f.want("a complete frame", "none", "led fault false")
		if st := f.tray(); st.Level != desktop.TrayOK || st.Text != "Running" {
			f.t.Errorf("tray = %+v, want OK", st)
		}
		f.wait(time.Minute)
		f.want("afterwards", "none")
	})
}

// A complete frame 1.9 s after the first failure ends the fault without a word, and the
// next fault gets its own 2 s (LED-13).
func TestLED13_RecoveryBeforeTwoSecondsShowsNothing(t *testing.T) {
	ledFaultTest(t, func(f *faultTest) {
		// Each write reaches its deadline of 100 ms, as with a controller that hangs:
		// the retries start 0.1, 0.4, 0.9 and 1.8 s after the first failure.
		stall := func(mixer.LED) error { time.Sleep(100 * time.Millisecond); return errRefused }
		start := func() {
			f.ctl.failWrites(stall)
			f.draw()
			f.wait(100 * time.Millisecond) // now the first write has failed
		}
		start()
		f.wait(1700 * time.Millisecond)
		var done time.Time
		first := true
		began := time.Now()
		f.ctl.failWrites(func(mixer.LED) error {
			if first {
				first = false
				time.Sleep(100 * time.Millisecond)
			}
			done = time.Now()
			return nil
		})
		f.wait(200 * time.Millisecond)
		if got := done.Sub(began); got != 200*time.Millisecond {
			f.t.Fatalf("the frame was complete %v after the first 1.7 s, want 200ms", got)
		}
		f.wait(3 * time.Second)
		f.want("a short fault", "none")

		start()
		f.wait(1999 * time.Millisecond)
		f.want("the next fault, before its own 2 s", "none")
		f.wait(time.Millisecond)
		f.want("the next fault", "led_output_failing", "led fault true")
	})
}

// The other side of the same edge: a retry that begins before the 2 s and only finishes
// after them. When its frame starts, no complete frame has been delivered for 2 s, so at
// that moment the fault is due and both surfaces owe the warning; the frame that then
// completes is the recovery, and that is what takes the warning away. A frame in flight
// therefore keeps the warning it was due instead of erasing it (LED-13, OSD-31, TRAY-02,
// ADR 0054 section 1: "a controller that recovers after the fourth retry (e.g. at 1.6 s
// or 1.9 s) still triggers the warning at 2 s until a later retry delivers a complete
// frame and clears it").
//
// The service draws inside its event loop, so a write that answers late holds the loop
// where the due fault lives. That is exactly the window this test pins: both surfaces
// have to show the due warning while the write is still out, and clear it only when the
// frame completes, so the warning is really sent rather than lost.
func TestLED13_OSD31_AFrameCrossingTwoSecondsKeepsItsWarning(t *testing.T) {
	ledFaultTest(t, func(f *faultTest) {
		// The loop goroutine stamps what the other goroutines must not read bare, so the
		// test can show that the frame really crosses the 2 s.
		stamps := make(chan time.Time, 3)
		stamped := false // only the service goroutine writes this
		f.ctl.failWrites(func(mixer.LED) error {
			if !stamped {
				stamped = true
				stamps <- time.Now() // the instant the fault's 2 s starts
			}
			return errRefused
		})
		f.draw()                        // the first frame fails at once: the fault opens and gets its 2 s
		f.wait(1499 * time.Millisecond) // the retries at 0.1, 0.3 and 0.7 s have failed too
		f.want("before the retry at 1.5 s", "none")

		// The retry at 1.5 s takes the first write and then stalls on it, as a controller
		// that accepts writes but answers very late does.
		began, release := make(chan struct{}, 1), make(chan struct{})
		first := true // only the writing goroutine of that write touches this
		f.ctl.failWrites(func(mixer.LED) error {
			if first {
				first = false
				stamps <- time.Now() // the frame begins, still before the 2 s
				began <- struct{}{}
				<-release
				stamps <- time.Now() // the write answers, after them
			}
			return nil
		})
		f.wait(time.Millisecond) // the retry begins
		select {
		case <-began:
		default:
			f.t.Fatalf("the retry at 1.5 s did not begin, so no frame crosses the 2 s")
		}
		f.wait(600 * time.Millisecond) // now 2.1 s: the deadline passes while that write is out

		// Both surfaces are due now, although no frame has completed: the one moment is
		// the fault's, not the frame's (LED-13, OSD-31, TRAY-02).
		f.want("due while the frame is still out", "led_output_failing", "led fault true")
		if st := f.tray(); st.Level != desktop.TrayWarning || st.Text != trayLineLEDs {
			f.t.Errorf("tray = %+v, want the LED warning while the frame is still out", st)
		}

		close(release)  // the controller answers at last
		synctest.Wait() // the frame completes: this is the recovery
		start, beganAt, answeredAt := <-stamps, <-stamps, <-stamps
		if beganAt.Sub(start) >= 2*time.Second {
			f.t.Fatalf("the frame began %v after the first failure, want it within the 2 s", beganAt.Sub(start))
		}
		if answeredAt.Sub(start) < 2*time.Second {
			f.t.Fatalf("the write answered %v after the first failure, want it across the 2 s", answeredAt.Sub(start))
		}
		// The complete frame is the recovery, and only that takes the warning away.
		f.want("the frame that crossed the 2 s", "none", "led fault false")
		if st := f.tray(); st.Level != desktop.TrayOK || st.Text != "Running" {
			f.t.Errorf("tray = %+v, want OK: the recovered fault leaves no line behind", st)
		}
		f.wait(time.Minute) // no second warning, and nothing comes back
		f.want("afterwards", "none")
	})
}

// While the driver waits for its next retry, an event draws nothing. That is no sign of
// recovery: neither before the 2 s nor after them (LED-13).
func TestLED13_ASkippedDrawClearsNothing(t *testing.T) {
	ledFaultTest(t, func(f *faultTest) {
		f.ctl.failWrites(refuse)
		f.draw()
		f.wait(1600 * time.Millisecond) // the next retry comes at 3.1 s
		f.ctl.failWrites(nil)
		f.draw()
		f.want("skipped before 2 s", "none")
		f.wait(400 * time.Millisecond)
		f.want("at 2 s", "led_output_failing", "led fault true")
		f.draw()
		f.wait(1099 * time.Millisecond)
		f.want("skipped after 2 s", "led_output_failing")
		f.wait(time.Millisecond)
		f.want("the retry at 3.1 s", "none", "led fault false")
	})
}

// A frame in which some LEDs are taken and a later one is refused clears nothing and
// starts no second timer. It need not be a mute LED (LED-13).
func TestLED13_APartialFrameClearsNothing(t *testing.T) {
	ledFaultTest(t, func(f *faultTest) {
		refused := mixer.LED{Button: mixer.ButtonS, Column: 1}
		taken := 0 // since the last look
		f.ctl.failWrites(func(l mixer.LED) error {
			if l == refused {
				return errRefused
			}
			taken++
			return nil
		})
		partial := func(what string, column int) {
			f.t.Helper()
			refused.Column = column
			taken = 0
			f.draw() // forgets what was sent, so that the next retry sends all LEDs
			f.wait(800 * time.Millisecond)
			if taken == 0 {
				f.t.Fatalf("%s: no LED was taken, so this frame is not partial", what)
			}
		}
		f.draw()
		f.wait(701 * time.Millisecond)
		partial("before 2 s", 4) // the retry at 1.5 s
		f.want("a partial frame before 2 s", "none")
		f.wait(498 * time.Millisecond)
		f.want("just before 2 s", "none")
		f.wait(time.Millisecond)
		f.want("at 2 s", "led_output_failing", "led fault true")
		f.wait(500 * time.Millisecond)
		partial("after 2 s", 5) // the retry at 3.1 s
		f.want("a partial frame after 2 s", "led_output_failing")
	})
}

// An error of a controller that is gone is no fault: the disconnect that follows says
// what happened (LED-13).
func TestLED13_AnUnplugErrorOpensNoFault(t *testing.T) {
	for _, err := range []error{
		rawmidi.ErrNotConnected,
		&os.PathError{Op: "write", Path: "midi", Err: syscall.ENODEV},
		io.EOF,
	} {
		t.Run(err.Error(), func(t *testing.T) {
			ledFaultTest(t, func(f *faultTest) {
				f.ctl.failWrites(func(mixer.LED) error { return err })
				f.draw()
				f.wait(10 * time.Second)
				f.want("still no disconnect", "none")
				f.send(mixer.ControllerDisconnected{})
				f.want("the disconnect", "controller_missing")
			})
		})
	}
}

// A disconnect, a release for another user and the end of Apptrol all end the fault,
// before and after its 2 s. After a disconnect the tray changes straight from the one
// warning to the other, without the 5 s of the start (LED-13, OSD-31, TRAY-02, SVC-09).
func TestLED13_DisconnectReleaseAndStopEndTheFault(t *testing.T) {
	for _, lasted := range []time.Duration{time.Second, 2500 * time.Millisecond} {
		start := func(f *faultTest) (closed []string) {
			f.ctl.failWrites(refuse)
			f.draw()
			f.wait(lasted)
			if lasted < 2*time.Second {
				f.want("open", "none")
				return nil
			}
			f.want("due", "led_output_failing", "led fault true")
			return []string{"led fault false"}
		}
		run := func(name string, test func(*faultTest)) {
			t.Run(fmt.Sprintf("%s after %v", name, lasted), func(t *testing.T) { ledFaultTest(t, test) })
		}
		// The controller comes back and still takes no writes: that is a new fault.
		again := func(f *faultTest, releases uint64) {
			f.t.Helper()
			f.send(mixer.ControllerConnected{Releases: releases})
			f.wait(1999 * time.Millisecond)
			f.want("back, before 2 s", "none")
			f.wait(time.Millisecond)
			f.want("back, at 2 s", "led_output_failing", "led fault true")
		}
		run("disconnect", func(f *faultTest) {
			closed := start(f)
			before := len(f.bus.(*aliveDesktop).trays())
			f.send(mixer.ControllerDisconnected{})
			f.want("the disconnect", "controller_missing", closed...)
			if got := f.bus.(*aliveDesktop).trays()[before:]; len(got) != 1 || got[0].Text != trayLineController {
				f.t.Errorf("tray after the disconnect = %+v, want one change, to the missing controller", got)
			}
			f.wait(10 * time.Second)
			f.want("unplugged", "controller_missing")
			again(f, 0)
		})
		run("release", func(f *faultTest) {
			closed := start(f)
			f.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
			f.want("the release", "none", closed...)
			f.wait(10 * time.Second)
			f.want("released", "none")
			f.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
			again(f, 1)
		})
		run("stop", func(f *faultTest) {
			// Quit closes all four boxes first, before shutdown turns the LEDs off (OSD-28).
			start(f)
			f.stop()
			f.d.want(f.t, "stop", "quit")
		})
	}
}

// The end of the fault and what follows it in the same batch of events cannot bring it
// back: a controller that is unplugged and back at once starts from nothing (LED-13).
func TestLED13_UnpluggedAndBackAtOnceIsANewStart(t *testing.T) {
	ledFaultTest(t, func(f *faultTest) {
		f.ctl.failWrites(refuse)
		f.draw()
		f.wait(1900 * time.Millisecond)
		f.send(mixer.ControllerDisconnected{})
		f.send(mixer.ControllerConnected{})
		f.wait(1999 * time.Millisecond)
		f.want("before the new 2 s", "none")
		f.wait(time.Millisecond)
		f.want("at the new 2 s", "led_output_failing", "led fault true")
	})
}

// Random failures, unplugs, releases and events, compared with a simple model: the
// fault is due exactly when 2 s have passed since the first refused write, and gone
// once writes have worked for longer than the driver ever waits for its next retry
// (LED-13, OSD-31, TRAY-02).
func TestLED13_RandomPlays(t *testing.T) {
	due := 0
	for seed := range uint64(60) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			ledFaultTest(t, func(f *faultTest) { due += playLEDFaults(f, rand.New(rand.NewPCG(seed, 0))) })
		})
	}
	if due < 60 {
		t.Errorf("only %d warnings in all plays: they test too little", due)
	}
}

// playLEDFaults returns how often the warning came.
func playLEDFaults(f *faultTest, rnd *rand.Rand) (due int) {
	var (
		failing             error     // what a write returns now
		since               time.Time // the first refused write of this fault; zero: none
		connected, released = true, false
		releases            uint64
		shown               = false // what the display was told last
	)
	write := func(mixer.LED) error {
		if errors.Is(failing, errRefused) && since.IsZero() {
			since = time.Now()
		}
		return failing
	}
	// The loop reads both variables when a timer wakes it, so every change goes through
	// the lock of failWrites.
	writes := func(err error) {
		failing = err
		f.ctl.failWrites(write)
	}
	faultEnds := func() {
		since = time.Time{}
		f.ctl.failWrites(write)
	}
	writes(nil)
	press := func() {
		if rnd.IntN(2) == 0 && connected {
			f.draw()
		} else {
			f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1 + rnd.IntN(2)})
		}
	}
	// pause waits at random, and then compares both surfaces. Its odd length keeps the
	// 2 s and the comparison apart.
	pause := func(what string, healing bool) time.Duration {
		f.t.Helper()
		d := time.Duration(1+rnd.IntN(1500))*time.Millisecond + 7*time.Microsecond
		f.wait(d)
		for _, call := range f.d.take() {
			if call != "led fault true" && call != "led fault false" {
				continue // the feedback of a press
			}
			if (call == "led fault true") == shown {
				f.t.Fatalf("%s: %q twice", what, call)
			}
			shown = !shown
			if shown {
				due++
			}
		}
		want := !since.IsZero() && time.Since(since) >= 2*time.Second
		// While healing, only the driver knows when its next frame comes.
		if shown != want && (!healing || shown) {
			f.t.Fatalf("%s: the display shows the fault: %v, want %v", what, shown, want)
		}
		if st := f.tray(); (st.Text == trayLineLEDs) != shown {
			f.t.Fatalf("%s: tray = %+v, but the display shows the fault: %v", what, st, shown)
		}
		return d
	}
	for step := range 100 {
		what := fmt.Sprintf("step %d: ", step)
		switch n := rnd.IntN(10); {
		case n < 2:
			writes(errRefused)
			what += "writes are refused"
		case n < 3:
			writes(rawmidi.ErrNotConnected)
			what += "writes find no controller"
		case n < 4:
			writes(nil)
			what += "writes work"
			for healthy := time.Duration(0); healthy <= 3200*time.Millisecond; {
				press()
				healthy += pause(what, true)
			}
			faultEnds()
		case n < 5 && !released:
			connected = !connected
			what += fmt.Sprintf("connected %v", connected)
			if connected {
				f.send(mixer.ControllerConnected{Releases: releases})
			} else {
				f.send(mixer.ControllerDisconnected{})
				synctest.Wait()
				faultEnds()
			}
		case n < 6:
			released = !released
			connected = !released
			what += fmt.Sprintf("released %v", released)
			if released {
				releases++
				f.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
				synctest.Wait()
				faultEnds() // also of the all-off frame, which is not judged
			} else {
				f.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
				f.send(mixer.ControllerConnected{Releases: releases})
			}
		default:
			press()
			what += "a press or a draw of all LEDs"
		}
		pause(what, false)
	}
	return due
}
