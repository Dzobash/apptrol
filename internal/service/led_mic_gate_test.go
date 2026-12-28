package service

// The LED-14 microphone open gate: while the controller is connected and owned,
// a deliberate microphone open goes ahead only when that column's M-on write
// succeeds, ahead of the frame (ADR 0054 section 4). These tests run the whole
// loop on a fake clock, like the LED-13 tests in led_fault_test.go.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/controller/rawmidi"
	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/state"
)

// micGateTest runs the service with a display on a fake clock and the given
// configuration; the controller is connected and shows its first frames.
func micGateTest(t *testing.T, cfg string, test func(*faultTest)) {
	displayTest(t, cfg, nil, func(e *env, d *fakeDisplay) {
		d.take()
		test(&faultTest{e, d})
	})
}

// micMuteState returns the last SetDeviceMute state applied to the microphone,
// and whether any was applied at all.
func micMuteState(e *env) (muted, seen bool) {
	e.audio.mu.Lock()
	defer e.audio.mu.Unlock()
	for _, a := range e.audio.applied {
		if m, ok := a.(mixer.SetDeviceMute); ok && m.Device == goxlr.Name {
			muted, seen = m.Muted, true
		}
	}
	return
}

// micUnmuteCount counts how often an unmute of the microphone was applied.
func micUnmuteCount(e *env) int {
	e.audio.mu.Lock()
	defer e.audio.mu.Unlock()
	n := 0
	for _, a := range e.audio.applied {
		if m, ok := a.(mixer.SetDeviceMute); ok && m.Device == goxlr.Name && !m.Muted {
			n++
		}
	}
	return n
}

// tookMicRejected takes the display calls since the last look and reports
// whether MicOpenRejected was among them. Feedback messages that the mixer
// generates for the same event are ignored.
func tookMicRejected(f *faultTest) bool {
	f.t.Helper()
	for _, call := range f.d.take() {
		if call == "mic rejected" {
			return true
		}
	}
	return false
}

// wantRejectedLog checks that the log holds one warning for a rejected open
// with LOG-14's attributes and error.type=led_failed (LOG-12). button is the
// expected apptrol.button value, or "" when none must appear (ConfigChanged).
func wantRejectedLog(t *testing.T, log, button string) {
	t.Helper()
	for _, line := range strings.Split(log, "\n") {
		if !strings.Contains(line, "microphone open rejected; LED output is failing") {
			continue
		}
		for _, want := range []string{
			"level=WARN",
			"apptrol.component=service",
			"apptrol.layout=default",
			"apptrol.control=slider8",
			"apptrol.app.id=mic",
			"apptrol.app.name=Microphone",
			"apptrol.app.type=input",
			"error.type=led_failed",
			"exception.message=",
		} {
			if !strings.Contains(line, want) {
				t.Errorf("rejected-open record lacks %q:\n%s", want, line)
			}
		}
		if button != "" && !strings.Contains(line, "apptrol.button="+button) {
			t.Errorf("rejected-open record lacks apptrol.button=%s:\n%s", button, line)
		}
		if button == "" && strings.Contains(line, "apptrol.button=") {
			t.Errorf("rejected-open record has apptrol.button, want none:\n%s", line)
		}
		return
	}
	t.Errorf("no rejected-open warning in log:\n%s", log)
}

// countRejectedLogs counts the rejected-open warnings in the log.
func countRejectedLogs(log string) int {
	return strings.Count(log, "microphone open rejected; LED output is failing")
}

// The gate is immediate and per press: in mode mute an M press that would
// unmute is rejected on its own direct M-on write, even long before the 2 s
// of LED-13, and the microphone stays muted (LED-14, ADR 0054 section 4).
func TestLED14_MuteModeUnmuteRejectedImmediately(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		// The microphone starts live; M8 mutes it (a mute is never gated).
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, seen := micMuteState(f.env); !seen || !muted {
			t.Fatal("microphone not muted after the first M8 press")
		}
		f.d.take()

		// Writes fail; the next M8 press would open the microphone.
		f.ctl.failWrites(refuse)
		unmutes := micUnmuteCount(f.env)
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()

		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the microphone opened although the M-on write failed")
		}
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("an unmute was applied despite the gate: %d -> %d", unmutes, got)
		}
		wantRejectedLog(t, f.out.String(), "M8")
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for the rejected open")
		}

		// The gate does not wait for the 2 s of LED-13: no fault is due yet.
		f.want("no fault yet", "none")
	})
}

// A rejected hold_to_talk M press must not leave held[M] set: the microphone
// stays muted, the release reaches its normal mute job, and only a fresh press
// whose direct write succeeds opens the microphone (LED-14, ADR 0054 §4).
func TestLED14_HoldToTalkPressRejectedLeavesNoHeldState(t *testing.T) {
	const cfg = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"
	micGateTest(t, cfg, func(f *faultTest) {
		// Hold-to-talk starts muted (INPUT-03).
		if muted, seen := micMuteState(f.env); !seen || !muted {
			t.Fatal("microphone not muted at start in hold_to_talk mode")
		}
		f.d.take()

		// The M press that would go live is rejected.
		f.ctl.failWrites(refuse)
		unmutes := micUnmuteCount(f.env)
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Fatalf("the rejected press opened the microphone: %d -> %d", unmutes, got)
		}
		wantRejectedLog(t, f.out.String(), "M8")
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for the rejected press")
		}

		// The release reaches its normal mute job and opens nothing: held[M]
		// was never set, so there is no held state to end.
		f.send(mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("the release opened the microphone: %d -> %d", unmutes, got)
		}

		// Writes heal; nothing opens by itself — not even an audio snapshot
		// that makes the mixer recompute every mute.
		f.ctl.failWrites(nil)
		f.send(f.audio.snapshot)
		synctest.Wait()
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("the recovery opened the microphone spontaneously: %d -> %d", unmutes, got)
		}

		// A fresh M press whose direct write succeeds opens the microphone.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); muted {
			t.Error("a fresh M press with healthy writes did not open the microphone")
		}
	})
}

// Cough model A1: releasing S at the end of a cough cannot get M-on, so the
// cough still ends (held[S] clears) and the column is latched muted as a saved
// user mute, without transiently unmuting the device (LED-14, ADR 0054 §4).
func TestLED14_CoughSReleaseRejectedLatchesMute(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		// S8 starts a cough: the microphone is muted while S is held.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
		synctest.Wait()
		if muted, seen := micMuteState(f.env); !seen || !muted {
			t.Fatal("microphone not muted during the cough")
		}
		f.d.take()

		// The S release would end the cough and open the microphone.
		f.ctl.failWrites(refuse)
		unmutes := micUnmuteCount(f.env)
		f.send(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8})
		synctest.Wait()

		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("the rejected S release unmuted the microphone, if only transiently: %d -> %d", unmutes, got)
		}
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the microphone is not latched muted after the rejected S release")
		}
		wantRejectedLog(t, f.out.String(), "S8")
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for the rejected S release")
		}

		// The latch is a saved user mute: the state is written to disk (STATE-01, STATE-03).
		if !strings.Contains(f.out.String(), "msg=muted") {
			t.Errorf("no mute notice for the latched mute:\n%s", f.out.String())
		}
		f.wait(20 * time.Millisecond) // SaveDelay is 10 ms
		st, _, err := state.Load(f.statePath())
		if err != nil {
			t.Fatalf("state.Load = %v", err)
		}
		if !st.Muted[mixer.Control{Kind: mixer.Slider, Column: 8}] {
			t.Errorf("saved state did not persist the latched mute: %+v", st.Muted)
		}

		// Writes heal; the latched mute survives the recovery.
		f.ctl.failWrites(nil)
		f.send(f.audio.snapshot)
		synctest.Wait()
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the latched mute did not survive the recovery")
		}

		// One fresh M press whose direct write succeeds reopens the microphone.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); muted {
			t.Error("a fresh M press did not reopen the latched microphone")
		}
	})
}

// S held, then M pressed during the cough, then S released during the fault:
// the M press during the cough is no open (effectiveMute stays true) and is not
// gated, but the S release still is and latches the mute (LED-14, ADR 0054 §4
// rule 4).
func TestLED14_CoughWithMPressDuringFaultStillGatesSRelease(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		// Mute the microphone with M first, so the M press during the cough
		// clears a real m.muted entry.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); !muted {
			t.Fatal("microphone not muted after M8")
		}
		// Start the cough.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
		synctest.Wait()
		f.d.take()

		// Writes fail. The M press during the cough is no open: it clears
		// m.muted, but effectiveMute stays true through the held cough.
		f.ctl.failWrites(refuse)
		unmutes := micUnmuteCount(f.env)
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if got := countRejectedLogs(f.out.String()); got != 0 {
			t.Fatalf("the M press during the cough was gated (%d warnings), want none", got)
		}
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Fatalf("the M press during the cough opened the microphone: %d -> %d", unmutes, got)
		}

		// The S release now would open the microphone (m.muted was cleared).
		f.send(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8})
		synctest.Wait()
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("the rejected S release opened the microphone: %d -> %d", unmutes, got)
		}
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the S release did not latch the mute")
		}
		wantRejectedLog(t, f.out.String(), "S8")
	})
}

// warnHangingLog is a log handler that hangs only on warning and error
// records once stuck is set, until free is closed. Debug records — such as
// the one a failed LED write produces — pass through, so the test can watch
// what the service tells the display before its warning log blocks (OSD-28).
type warnHangingLog struct {
	slog.Handler
	stuck, hit *atomic.Bool
	free       <-chan struct{}
}

func (h warnHangingLog) Handle(ctx context.Context, r slog.Record) error {
	if h.stuck.Load() && r.Level >= slog.LevelWarn {
		h.hit.Store(true)
		<-h.free
	}
	return h.Handler.Handle(ctx, r)
}

func (h warnHangingLog) WithAttrs(as []slog.Attr) slog.Handler {
	h.Handler = h.Handler.WithAttrs(as)
	return h
}

// Every rejected open calls Display.MicOpenRejected before the warning is
// logged, so a hanging warning log delays neither the display nor the next
// event (OSD-28, LED-14).
func TestLED14_MicOpenRejectedComesBeforeTheLog(t *testing.T) {
	var free chan struct{}
	var stuck, hit atomic.Bool
	prepare := func(e *env) {
		free = make(chan struct{})
		e.wrapLog = func(h slog.Handler) slog.Handler { return warnHangingLog{h, &stuck, &hit, free} }
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		defer close(free)
		d.take()
		// Mute the microphone, then make writes fail.
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		d.take()
		e.ctl.failWrites(refuse)
		stuck.Store(true)
		// The rejected open: MicOpenRejected must reach the display even
		// though the warning log that follows it hangs.
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if !tookMicRejected(&faultTest{e, d}) {
			t.Error("MicOpenRejected did not reach the display while the warning log hangs")
		}
		if !hit.Load() {
			t.Error("nothing was logged at warning level: the log did not hang")
		}
	})
}

// Rule 2: on an idle controller with no fault open yet, a rejected open
// triggers one normal Draw() in the same turn, so the fault opens and the 2 s
// timer starts (LED-14, ADR 0054 section 4 rule 2; LED-13).
func TestLED14_RejectedOpenTriggersOneDrawAndOpensTheFault(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		// Mute the microphone first.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		f.d.take()

		// Writes fail; the unmute press is rejected. The follow-up Draw()
		// fails too, so the fault opens and its 2 s timer starts now.
		f.ctl.failWrites(refuse)
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for the rejected open")
		}
		f.want("the fault is open, not yet due", "none")

		// The warning and the tray line come 2 s after the rejected open.
		f.wait(1999 * time.Millisecond)
		f.want("before 2 s", "none")
		f.wait(time.Millisecond)
		f.want("at 2 s", "led_output_failing", "led fault true")
	})
}

// During the driver's backoff a direct M-on write succeeds at once, without
// waiting out or resetting the backoff, and does not clear an open fault; a
// failed direct write during backoff restarts neither the 2 s timer nor the
// backoff (LED-14, ADR 0054 section 4 rule 2).
func TestLED14_DirectWriteDuringBackoff(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		// Mute the microphone, then open the fault with a failed draw.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		f.d.take()
		f.ctl.failWrites(refuse)
		f.draw()
		f.wait(500 * time.Millisecond) // the fault is open, the driver backs off
		f.d.take()

		// A direct M-on write succeeds immediately, in the middle of the
		// backoff: the microphone opens at once.
		m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
		f.ctl.failWrites(func(l mixer.LED) error {
			if l == m8 {
				return nil
			}
			return errRefused
		})
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); muted {
			t.Error("a direct M-on write during backoff did not open the microphone")
		}
		f.d.take() // the unmute feedback
		// The successful direct write does not clear the open fault.
		f.want("the fault stays open", "none")
		f.wait(1500 * time.Millisecond)
		f.want("at 2 s", "led_output_failing", "led fault true")

		// Mute again, then a failed direct M-on write during backoff: it
		// restarts neither the 2 s timer nor the backoff.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		f.d.take()
		f.ctl.failWrites(refuse)
		before := countRejectedLogs(f.out.String())
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if got := countRejectedLogs(f.out.String()); got != before+1 {
			t.Errorf("rejected-open warnings = %d, want %d", got, before+1)
		}
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for the rejected open during backoff")
		}
		// The fault was already due; it stays due, and the timer was not
		// restarted (the warning came at 2 s from the first failure).
		f.want("still the same fault", "led_output_failing")
	})
}

// Recovery never opens a microphone spontaneously: after writes heal and a
// complete Draw() clears the fault, a previously rejected microphone stays
// muted until a fresh action whose direct M-on write succeeds (LED-14).
func TestLED14_RecoveryOpensNothingSpontaneously(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		// Mute, then reject an unmute press and let the fault become due.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		f.d.take()
		f.ctl.failWrites(refuse)
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		tookMicRejected(f) // the rejection's display call
		f.wait(2 * time.Second)
		f.want("the fault is due", "led_output_failing", "led fault true")
		unmutes := micUnmuteCount(f.env)

		// Writes heal; the next complete frame clears the fault.
		f.ctl.failWrites(nil)
		f.wait(3200 * time.Millisecond) // the longest backoff of the driver
		f.want("the fault is cleared", "none", "led fault false")

		// The microphone is still muted: clearing the fault opened nothing.
		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("the recovery opened the microphone: %d -> %d", unmutes, got)
		}
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the microphone did not stay muted after the recovery")
		}

		// Only a fresh M press whose direct write succeeds opens it.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); muted {
			t.Error("a fresh M press after the recovery did not open the microphone")
		}
	})
}

// Unplug errors on the direct M-on write are no LED fault: no mute latch, no
// rejected-open warning, no MicOpenRejected, no LED-13 fault (LED-14, ADR 0054
// section 4; rawmidi.IsUnplug).
func TestLED14_UnplugErrorsAreNoLEDFault(t *testing.T) {
	for _, err := range []error{
		rawmidi.ErrNotConnected,
		&os.PathError{Op: "write", Path: "midi", Err: syscall.ENODEV},
		io.EOF,
	} {
		t.Run(err.Error(), func(t *testing.T) {
			micGateTest(t, testConfig, func(f *faultTest) {
				// Start a cough, then fail writes with the unplug error.
				f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
				synctest.Wait()
				f.d.take()
				f.ctl.failWrites(func(mixer.LED) error { return err })

				// The S release is not gated: the cough ends as for a
				// disconnected controller and reopens the microphone (no latch).
				f.send(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8})
				synctest.Wait()
				if muted, _ := micMuteState(f.env); muted {
					t.Error("unplug error latched the microphone muted, want it reopened")
				}
				if got := countRejectedLogs(f.out.String()); got != 0 {
					t.Errorf("%d rejected-open warnings for an unplug error, want none", got)
				}
				if tookMicRejected(f) {
					t.Error("MicOpenRejected was called for an unplug error")
				}
				// No LED-13 fault opens from the unplug write.
				f.wait(3 * time.Second)
				f.want("no fault from an unplug error", "none")
			})
		})
	}
}

// An unplug error on the direct M-on write of a deliberate opening M press
// drops the press and keeps the microphone muted: the controller is gone, so
// the press never reaches the mixer — no saved mute, no rejected-open warning,
// no MicOpenRejected and no LED-13 fault, for every unplug classification
// (LED-14, ADR 0054 section 4; rawmidi.IsUnplug). The single attempted direct
// write proves the gate ran while the controller was still connected and
// owned, and the healthy press afterwards proves the same.
func TestLED14_UnplugOnDeliberateMPressDropsThePress(t *testing.T) {
	for _, err := range []error{
		rawmidi.ErrNotConnected,
		&os.PathError{Op: "write", Path: "midi", Err: syscall.ENODEV},
		io.EOF,
	} {
		t.Run(err.Error(), func(t *testing.T) {
			micGateTest(t, testConfig, func(f *faultTest) {
				// The microphone starts live; M8 mutes it (a mute is never gated).
				f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
				synctest.Wait()
				if muted, seen := micMuteState(f.env); !seen || !muted {
					t.Fatal("microphone not muted after the first M8 press")
				}
				f.d.take()

				// The next M8 press would open the microphone; its direct
				// M-on write reports the controller unplugged.
				var mu sync.Mutex
				var written []mixer.LED
				f.ctl.failWrites(func(l mixer.LED) error {
					mu.Lock()
					written = append(written, l)
					mu.Unlock()
					return err
				})
				unmutes := micUnmuteCount(f.env)
				f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
				synctest.Wait()

				// Connected and owned, the gate really ran: the press caused
				// exactly its one direct M-on write, and nothing beyond it.
				mu.Lock()
				gate := append([]mixer.LED(nil), written...)
				mu.Unlock()
				m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
				if len(gate) != 1 || gate[0] != m8 {
					t.Errorf("writes for the press = %v, want exactly one direct M-on write for M8", gate)
				}

				// The press is dropped: the microphone stays muted, with no
				// unmute, no warning, no feedback and no fault.
				if muted, _ := micMuteState(f.env); !muted {
					t.Error("the unplugged press opened the microphone")
				}
				if got := micUnmuteCount(f.env); got != unmutes {
					t.Errorf("an unmute was applied for the dropped press: %d -> %d", unmutes, got)
				}
				if got := countRejectedLogs(f.out.String()); got != 0 {
					t.Errorf("%d rejected-open warnings for an unplug error, want none", got)
				}
				if tookMicRejected(f) {
					t.Error("MicOpenRejected was called for an unplug error")
				}
				f.wait(3 * time.Second)
				f.want("no fault from the dropped press", "none")

				// The controller is still connected and owned: a fresh press
				// whose direct M-on write succeeds opens the microphone.
				f.ctl.failWrites(nil)
				f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
				synctest.Wait()
				if muted, _ := micMuteState(f.env); muted {
					t.Error("a fresh M press with healthy writes did not open the microphone")
				}
			})
		})
	}
}

// While the controller is connected and owned, a reload that would make a
// muted microphone live goes through the same M-on-first gate and latches the
// rejected columns as saved user mutes, logged with the new target attributes
// and no apptrol.button (LED-14, ADR 0054 section 4 rule 4).
func TestLED14_ReloadOpeningsAreGatedWhileConnected(t *testing.T) {
	const holdToTalk = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"
	micGateTest(t, holdToTalk, func(f *faultTest) {
		// Hold-to-talk starts muted. Writes fail.
		if muted, seen := micMuteState(f.env); !seen || !muted {
			t.Fatal("microphone not muted at start in hold_to_talk mode")
		}
		f.d.take()
		f.ctl.failWrites(refuse)
		unmutes := micUnmuteCount(f.env)

		// Reload to the default mode (mute): dropHoldToTalkMutes would make
		// the microphone live, so the reload is gated.
		f.write(testConfig)
		<-time.After(100 * time.Millisecond) // the watcher polls every 10 ms
		synctest.Wait()

		if got := micUnmuteCount(f.env); got != unmutes {
			t.Errorf("the reload opened the microphone despite the gate: %d -> %d", unmutes, got)
		}
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the rejected reload did not latch the mute")
		}
		wantRejectedLog(t, f.out.String(), "")
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for the rejected reload")
		}
		f.wait(20 * time.Millisecond) // SaveDelay is 10 ms
		st, _, err := state.Load(f.statePath())
		if err != nil {
			t.Fatalf("state.Load = %v", err)
		}
		if !st.Muted[mixer.Control{Kind: mixer.Slider, Column: 8}] {
			t.Errorf("saved state did not persist the reload-latched mute: %+v", st.Muted)
		}
	})
}

// Rejected opens never start talk-over ducking (LED-14, ADR 0054 section 4).
func TestLED14_RejectedOpenNeverStartsTalkOver(t *testing.T) {
	const cfg = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\", talk_over = true }\n"
	micGateTest(t, cfg, func(f *faultTest) {
		// Set Spotify volume to 100 % so any talk-over ducking is observable.
		f.send(slider(1, 127))
		synctest.Wait()
		f.d.take()
		f.ctl.failWrites(refuse)

		// Rejected hold_to_talk M8 press with talk_over = true must neither
		// unmute the mic nor duck Spotify.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("rejected hold_to_talk press opened the mic")
		}
		f.audio.mu.Lock()
		ducked := false
		for _, a := range f.audio.applied {
			if v, ok := a.(mixer.SetStreamVolume); ok && v.StreamID == spotify.ID && v.Volume < 0.99 {
				ducked = true
			}
		}
		f.audio.mu.Unlock()
		if ducked {
			t.Error("rejected hold_to_talk press ducked Spotify for talk-over")
		}
		wantRejectedLog(t, f.out.String(), "M8")
	})
}

// A multi-column reload where one column's direct M-on write succeeds and
// another fails opens the succeeding column and latches only the failing one
// (LED-14, ADR 0054 section 4 rules 2 and 4).
func TestLED14_MultiColumnReloadPartialRejection(t *testing.T) {
	webcam := mixer.Device{Name: "alsa_input.webcam", Description: "Webcam Mic"}
	const twoMicsBase = testConfig + `
[inputs.mic7]
name = "Webcam"
match = ["webcam"]
`
	twoMicsMute := strings.Replace(twoMicsBase, "slider8 = \"mic\"\n", "slider7 = \"mic7\"\nslider8 = \"mic\"\n", 1)
	twoMicsHTT := twoMicsMute + "\n[layouts.default.buttons]\nm7 = { mode = \"hold_to_talk\" }\nm8 = { mode = \"hold_to_talk\" }\n"

	displayTest(t, twoMicsHTT, func(e *env) {
		e.audio.snapshot.Devices = []mixer.Device{goxlr, webcam}
	}, func(e *env, d *fakeDisplay) {
		f := &faultTest{e, d}
		d.take()
		m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
		f.ctl.failWrites(func(l mixer.LED) error {
			if l == m8 {
				return errRefused
			}
			return nil
		})

		f.write(twoMicsMute)
		<-time.After(100 * time.Millisecond)
		synctest.Wait()

		// slider7 (webcam) succeeded and opened; slider8 (goxlr) failed and latched muted.
		e.audio.mu.Lock()
		var webcamMuted, goxlrMuted bool
		for _, a := range e.audio.applied {
			if m, ok := a.(mixer.SetDeviceMute); ok {
				switch m.Device {
				case webcam.Name:
					webcamMuted = m.Muted
				case goxlr.Name:
					goxlrMuted = m.Muted
				}
			}
		}
		e.audio.mu.Unlock()
		if webcamMuted {
			t.Error("slider7 stayed muted although its direct M-on write succeeded")
		}
		if !goxlrMuted {
			t.Error("slider8 opened although its direct M-on write failed")
		}
		if got := countRejectedLogs(f.out.String()); got != 1 {
			t.Errorf("rejected-open warnings = %d, want 1", got)
		}
		wantRejectedLog(t, f.out.String(), "")
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called")
		}
	})
}

// A mixed-error reload: slider7's direct M-on write fails with an ordinary
// error and slider8's reports the controller unplugged. The earlier rejection
// is kept — slider7 latches its saved mute and logs its warning — while no
// further direct write is made and slider8 keeps the ADR's disconnected reload
// behavior: it opens, with no latch and no warning of its own, and no LED-13
// fault opens (LED-14, ADR 0054 section 4 rule 4).
func TestLED14_MixedErrorReloadKeepsEarlierRejection(t *testing.T) {
	webcam := mixer.Device{Name: "alsa_input.webcam", Description: "Webcam Mic"}
	const twoMicsBase = testConfig + `
[inputs.mic7]
name = "Webcam"
match = ["webcam"]
`
	twoMicsMute := strings.Replace(twoMicsBase, "slider8 = \"mic\"\n", "slider7 = \"mic7\"\nslider8 = \"mic\"\n", 1)
	twoMicsHTT := twoMicsMute + "\n[layouts.default.buttons]\nm7 = { mode = \"hold_to_talk\" }\nm8 = { mode = \"hold_to_talk\" }\n"
	unplugged := &os.PathError{Op: "write", Path: "midi", Err: syscall.ENODEV}

	displayTest(t, twoMicsHTT, func(e *env) {
		e.audio.snapshot.Devices = []mixer.Device{goxlr, webcam}
	}, func(e *env, d *fakeDisplay) {
		f := &faultTest{e, d}
		d.take()
		m7 := mixer.LED{Button: mixer.ButtonM, Column: 7}
		m8 := mixer.LED{Button: mixer.ButtonM, Column: 8}
		var mu sync.Mutex
		var gate []mixer.LED
		m7Refused := true
		f.ctl.failWrites(func(l mixer.LED) error {
			mu.Lock()
			gate = append(gate, l)
			mu.Unlock()
			if m7Refused {
				m7Refused = false
				return errRefused // slider7's direct M-on write
			}
			return unplugged // slider8's direct write, and every write after it
		})

		f.write(twoMicsMute)
		<-time.After(100 * time.Millisecond) // the watcher polls every 10 ms
		synctest.Wait()

		// The gate wrote slider7, whose write failed ordinarily, and then
		// slider8, which reported the unplug — and nothing in between.
		mu.Lock()
		writes := append([]mixer.LED(nil), gate...)
		mu.Unlock()
		if len(writes) < 2 || writes[0] != m7 || writes[1] != m8 {
			t.Fatalf("direct writes = %v, want slider7's M-on and then slider8's", writes)
		}

		// Slider7's rejection is kept: its microphone stays muted. Slider8
		// keeps the disconnected reload behavior and opens.
		e.audio.mu.Lock()
		var webcamMuted, goxlrMuted bool
		for _, a := range e.audio.applied {
			if m, ok := a.(mixer.SetDeviceMute); ok {
				switch m.Device {
				case webcam.Name:
					webcamMuted = m.Muted
				case goxlr.Name:
					goxlrMuted = m.Muted
				}
			}
		}
		e.audio.mu.Unlock()
		if !webcamMuted {
			t.Error("slider7 opened although its direct M-on write failed with an ordinary error")
		}
		if goxlrMuted {
			t.Error("slider8 stayed muted; the unplugged column keeps the disconnected reload behavior")
		}

		// Exactly slider7's rejection is logged, and it alone is fed back.
		if got := countRejectedLogs(f.out.String()); got != 1 {
			t.Errorf("rejected-open warnings = %d, want 1 for slider7 only", got)
		}
		for _, line := range strings.Split(f.out.String(), "\n") {
			if !strings.Contains(line, "microphone open rejected; LED output is failing") {
				continue
			}
			for _, want := range []string{"apptrol.control=slider7", "apptrol.app.id=mic7"} {
				if !strings.Contains(line, want) {
					t.Errorf("slider7's rejected-open record lacks %q:\n%s", want, line)
				}
			}
			if strings.Contains(line, "apptrol.button=") {
				t.Errorf("the reload's rejected-open record has apptrol.button, want none:\n%s", line)
			}
		}
		if !tookMicRejected(f) {
			t.Error("MicOpenRejected was not called for slider7's rejection")
		}

		// Slider7's latch is a saved user mute (STATE-01, STATE-03); slider8,
		// which opened, is latched nowhere.
		f.wait(20 * time.Millisecond) // SaveDelay is 10 ms
		st, _, err := state.Load(f.statePath())
		if err != nil {
			t.Fatalf("state.Load = %v", err)
		}
		if !st.Muted[mixer.Control{Kind: mixer.Slider, Column: 7}] {
			t.Errorf("saved state did not persist slider7's latched mute: %+v", st.Muted)
		}
		if st.Muted[mixer.Control{Kind: mixer.Slider, Column: 8}] {
			t.Errorf("saved state latched slider8 muted, want the disconnected reload behavior: %+v", st.Muted)
		}

		// No LED-13 fault opens: the writes after the unplug fail as unplug
		// errors, which never latch a fault.
		f.wait(3 * time.Second)
		f.want("no fault from the mixed reload", "none")
	})
}

// A reload while the controller is disconnected or released is not gated: no
// latch, no rejected-open warning (LED-14, ADR 0054 section 4 rule 4).
func TestLED14_ReloadNotGatedWhileDisconnectedOrReleased(t *testing.T) {
	const holdToTalk = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"
	for _, tc := range []struct {
		name string
		away func(f *faultTest)
		back func(f *faultTest)
	}{
		{"disconnected", func(f *faultTest) {
			f.send(mixer.ControllerDisconnected{})
			synctest.Wait()
		}, func(f *faultTest) {
			f.send(mixer.ControllerConnected{})
			synctest.Wait()
		}},
		{"released", func(f *faultTest) {
			f.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
			synctest.Wait()
		}, func(f *faultTest) {
			f.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
			f.send(mixer.ControllerConnected{Epoch: 1})
			synctest.Wait()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			micGateTest(t, holdToTalk, func(f *faultTest) {
				if muted, seen := micMuteState(f.env); !seen || !muted {
					t.Fatal("microphone not muted at start in hold_to_talk mode")
				}
				f.d.take()
				f.ctl.failWrites(refuse)
				tc.away(f)
				f.d.take()

				// The reload to the default mode is not gated: no warning.
				f.write(testConfig)
				<-time.After(100 * time.Millisecond)
				synctest.Wait()
				if got := countRejectedLogs(f.out.String()); got != 0 {
					t.Errorf("%d rejected-open warnings while %s, want none", got, tc.name)
				}
				if tookMicRejected(f) {
					t.Errorf("MicOpenRejected was called while %s", tc.name)
				}
				tc.back(f)
			})
		})
	}
}

// A microphone removed from the layout by the reload has no M LED and is not
// gated (LED-14, ADR 0054 section 4 rule 4; INPUT-09).
func TestLED14_ReloadRemovingTheMicIsNotGated(t *testing.T) {
	const holdToTalk = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"
	micGateTest(t, holdToTalk, func(f *faultTest) {
		f.d.take()
		f.ctl.failWrites(refuse)

		// Reload without the microphone on any slider: no M LED, no gate.
		without := strings.Replace(testConfig, "slider8 = \"mic\"\n", "", 1)
		if without == testConfig {
			t.Fatal("the test configuration did not change: slider8 line not found")
		}
		f.write(without)
		<-time.After(100 * time.Millisecond)
		synctest.Wait()
		if got := countRejectedLogs(f.out.String()); got != 0 {
			t.Errorf("%d rejected-open warnings for a removed microphone, want none", got)
		}
		if tookMicRejected(f) {
			t.Error("MicOpenRejected was called for a removed microphone")
		}
	})
}

// What never waits on MIDI: muting in every form, app and output controls,
// volume moves, solo, and AudioSnapshot recovery all work while LED writes
// fail (LED-14, ADR 0054 section 4).
func TestLED14_NeverGatedActions(t *testing.T) {
	micGateTest(t, testConfig, func(f *faultTest) {
		f.d.take()
		f.ctl.failWrites(refuse)

		// M mute on an app column.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		synctest.Wait()
		if !f.audio.has(mixer.SetStreamMute{StreamID: spotify.ID, Muted: true}) {
			t.Error("the app mute did not go through while writes fail")
		}
		// M unmute on the app column is no microphone open: not gated.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		synctest.Wait()
		if !f.audio.has(mixer.SetStreamMute{StreamID: spotify.ID, Muted: false}) {
			t.Error("the app unmute did not go through while writes fail")
		}

		// S cough press on the microphone column (a mute).
		f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
		synctest.Wait()
		if muted, _ := micMuteState(f.env); !muted {
			t.Error("the cough press did not mute the microphone")
		}

		// A volume move on the microphone column.
		f.send(slider(8, 64))
		synctest.Wait()
		if !f.audio.has(mixer.SetDeviceVolume{Device: goxlr.Name, Volume: 64.0 / 127}) {
			t.Error("the microphone volume move did not go through")
		}

		// Solo on an app column.
		f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
		synctest.Wait()
		if !f.audio.has(mixer.SetStreamMute{StreamID: firefox.ID, Muted: true}) {
			t.Error("solo did not silence the other app while writes fail")
		}
		f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
		synctest.Wait()

		// AudioSnapshot recovery.
		f.send(mixer.AudioLost{})
		synctest.Wait()
		f.send(f.audio.snapshot)
		synctest.Wait()

		// No rejected-open warning for any of these.
		if got := countRejectedLogs(f.out.String()); got != 0 {
			t.Errorf("%d rejected-open warnings for never-gated actions, want none", got)
		}
	})
}

// A cough ended by disconnect, release or device switch stays ungated and
// reopens the microphone as today (INPUT-07, LED-14).
func TestLED14_NonReleaseCoughEndingsAreNotGated(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  func(f *faultTest)
	}{
		{"disconnect", func(f *faultTest) {
			f.send(mixer.ControllerDisconnected{})
		}},
		{"release", func(f *faultTest) {
			f.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		}},
		{"device switch", func(f *faultTest) {
			f.send(mixer.DeviceRemoved{Name: goxlr.Name})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			micGateTest(t, testConfig, func(f *faultTest) {
				// Start a cough, then fail writes.
				f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
				synctest.Wait()
				f.d.take()
				f.ctl.failWrites(refuse)

				// The cough ends without an S release: not gated.
				tc.end(f)
				synctest.Wait()
				if got := countRejectedLogs(f.out.String()); got != 0 {
					t.Errorf("%d rejected-open warnings for a cough ended by %s, want none", got, tc.name)
				}
			})
		})
	}
}

// Random writes, presses, releases, reloads, disconnects and seat changes,
// compared against an independent state oracle for slider 8 across mute,
// hold_to_talk and cough modes (LED-14, ADR 0054 section 4).
func TestLED14_RandomPlays(t *testing.T) {
	rejected := 0
	for seed := range uint64(40) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			micGateTest(t, testConfig, func(f *faultTest) {
				rejected += playMicGate(f, rand.New(rand.NewPCG(seed, 0)))
			})
		})
	}
	if rejected < 40 {
		t.Errorf("only %d rejected opens in all plays: they test too little", rejected)
	}
}

// playMicGate drives random operations against an independent oracle of slider 8's
// microphone state and returns how often an open was rejected.
func playMicGate(f *faultTest, rnd *rand.Rand) (rejected int) {
	const httConfig = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"
	s1 := mixer.LED{Button: mixer.ButtonS, Column: 1}

	type writeMode int
	const (
		writesOK writeMode = iota
		writesAllRefused
		writesOnlyS1Refused // M8 succeeds while another LED fails
		writesUnplug
	)

	var (
		wm                  = writesOK
		holdToTalk          = false
		userMuted           = false // m.muted[slider8] in mute mode
		coughHeld           = false // held[S8] in mute mode
		holdHeld            = false // held[M8] in hold_to_talk mode
		connected, released = true, false
		releases            uint64
	)

	setWrites := func(next writeMode) {
		wm = next
		switch next {
		case writesOK:
			f.ctl.failWrites(nil)
		case writesAllRefused:
			f.ctl.failWrites(refuse)
		case writesOnlyS1Refused:
			f.ctl.failWrites(func(l mixer.LED) error {
				if l == s1 {
					return errRefused
				}
				return nil
			})
		case writesUnplug:
			f.ctl.failWrites(func(mixer.LED) error { return rawmidi.ErrNotConnected })
		}
	}
	effectiveMuted := func() bool {
		if holdToTalk {
			return !holdHeld
		}
		return userMuted || coughHeld
	}
	// m8Refused reports whether a direct M8 write returns a non-unplug error.
	m8Refused := func() bool { return wm == writesAllRefused }
	// m8Unplugged reports whether it reports the controller unplugged; such a
	// press is dropped and changes nothing (LED-14, ADR 0054 section 4).
	m8Unplugged := func() bool { return wm == writesUnplug }

	for step := range 100 {
		what := fmt.Sprintf("step %d: ", step)
		unmutesBefore := micUnmuteCount(f.env)
		logsBefore := countRejectedLogs(f.out.String())
		wantReject := false
		wantDrop := false

		switch n := rnd.IntN(13); {
		case n < 2:
			setWrites(writesAllRefused)
			what += "all writes refused"
		case n == 2:
			setWrites(writesOnlyS1Refused)
			what += "only S1 refused (M8 succeeds)"
		case n == 3:
			setWrites(writesUnplug)
			what += "writes return ErrNotConnected"
		case n == 4:
			setWrites(writesOK)
			what += "writes healthy"
		case n == 5 || n == 6:
			what += "M8 press"
			// A queued press while released belongs to the previous session (SVC-09).
			if !released && holdToTalk {
				wouldOpen := !holdHeld
				if wouldOpen && connected && !released {
					switch {
					case m8Refused():
						wantReject = true
					case m8Unplugged():
						wantDrop = true // dropped: no held state, the mic stays muted
					default:
						holdHeld = true
					}
				} else {
					holdHeld = true
				}
			} else if !released {
				wouldOpen := userMuted && !coughHeld
				if wouldOpen && connected && !released {
					switch {
					case m8Refused():
						wantReject = true
					case m8Unplugged():
						wantDrop = true // dropped: the mic stays muted
					default:
						userMuted = !userMuted
					}
				} else {
					userMuted = !userMuted
				}
			}
			f.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		case n == 7:
			what += "M8 release"
			if holdToTalk && holdHeld {
				holdHeld = false
			}
			f.send(mixer.ButtonReleased{Button: mixer.ButtonM, Column: 8})
		case n == 8:
			what += "S8 press"
			if !released && !holdToTalk {
				coughHeld = true
			}
			f.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
		case n == 9:
			what += "S8 release"
			if !holdToTalk && coughHeld {
				wouldOpen := !userMuted
				coughHeld = false
				if wouldOpen && connected && !released && m8Refused() {
					wantReject = true
					userMuted = true // model A1 latch
				}
			}
			f.send(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8})
		case n == 10:
			// Config reload toggling between mute and hold_to_talk.
			wasMuted := effectiveMuted()
			holdToTalk = !holdToTalk
			coughHeld, holdHeld = false, false
			if holdToTalk {
				userMuted = false
				what += "reload to hold_to_talk"
				f.write(httConfig)
			} else {
				// Switching from hold_to_talk to mute drops hold_to_talk mute:
				// if the mic was muted, the reload would open it.
				if wasMuted && connected && !released && m8Refused() {
					wantReject = true
					userMuted = true
				}
				what += "reload to mute"
				f.write(testConfig)
			}
			<-time.After(100 * time.Millisecond)
		case n == 11:
			if connected {
				what += "disconnect"
				connected = false
				coughHeld, holdHeld = false, false
				f.send(mixer.ControllerDisconnected{})
			} else {
				what += "reconnect"
				connected = !released
				f.send(mixer.ControllerConnected{Epoch: releases})
			}
		default:
			if !released {
				what += "release"
				released = true
				connected = false
				coughHeld, holdHeld = false, false
				releases++
				f.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
			} else {
				what += "take back"
				released = false
				f.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
				f.send(mixer.ControllerConnected{Epoch: releases})
				connected = true
			}
		}
		synctest.Wait()

		logsAfter := countRejectedLogs(f.out.String())
		newWarnings := logsAfter - logsBefore
		micRejected := tookMicRejected(f)
		gotMuted, _ := micMuteState(f.env)

		switch {
		case wantReject:
			if newWarnings != 1 {
				f.t.Fatalf("%s: warnings = %d, want 1", what, newWarnings)
			}
			if !micRejected {
				f.t.Fatalf("%s: expected MicOpenRejected call", what)
			}
			if got := micUnmuteCount(f.env); got != unmutesBefore {
				f.t.Fatalf("%s: rejected open applied an unmute: %d -> %d", what, unmutesBefore, got)
			}
			rejected++
		case wantDrop:
			// The dropped press leaves no trace: no warning, no feedback, no
			// unmute, and the microphone keeps its muted state.
			if newWarnings != 0 {
				f.t.Fatalf("%s: unexpected rejected-open warnings = %d", what, newWarnings)
			}
			if micRejected {
				f.t.Fatalf("%s: unexpected MicOpenRejected call", what)
			}
			if got := micUnmuteCount(f.env); got != unmutesBefore {
				f.t.Fatalf("%s: dropped press applied an unmute: %d -> %d", what, unmutesBefore, got)
			}
		default:
			if newWarnings != 0 {
				f.t.Fatalf("%s: unexpected rejected-open warnings = %d", what, newWarnings)
			}
			if micRejected {
				f.t.Fatalf("%s: unexpected MicOpenRejected call", what)
			}
		}
		if gotMuted != effectiveMuted() {
			f.t.Fatalf("%s: mic muted = %v, oracle wants %v (htt=%v userMuted=%v cough=%v hold=%v conn=%v rel=%v wm=%v)",
				what, gotMuted, effectiveMuted(), holdToTalk, userMuted, coughHeld, holdHeld, connected, released, wm)
		}

		// Random waits, odd lengths to stay clear of the 2 s boundary.
		f.wait(time.Duration(1+rnd.IntN(700))*time.Millisecond + 3*time.Microsecond)
		f.d.take()
	}
	return rejected
}
