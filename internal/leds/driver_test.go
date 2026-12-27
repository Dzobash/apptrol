package leds

import (
	"errors"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

type write struct {
	led string
	on  bool
}

func recordingDriver(writes *[]write) *Driver[string] {
	return NewDriver(func(led string, on bool) error {
		*writes = append(*writes, write{led, on})
		return nil
	})
}

func wantWrites(t *testing.T, writes *[]write, want ...write) {
	t.Helper()
	if !reflect.DeepEqual(*writes, want) {
		t.Errorf("writes = %v, want %v", *writes, want)
	}
	*writes = nil
}

func drawAfter(t *testing.T, d *Driver[string], delay time.Duration) {
	t.Helper()
	start := time.Now()
	select {
	case tick := <-d.Wake():
		if got := tick.Sub(start); got != delay {
			t.Errorf("wake after %v, want %v", got, delay)
		}
		d.Draw()
	case <-time.After(delay + time.Millisecond):
		t.Fatal("driver did not wake")
	}
}

// Blinkers use the same phase even when set at different times, and the last
// steady update stops the ticker (LED-10, ADR 0051, ADR 0015).
func TestLED10_BlinkSharesTheGridAndStopsWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("S1", Blink)
		d.Draw()
		wantWrites(t, &writes, write{"S1", true})
		for range 4 {
			drawAfter(t, d, step)
			wantWrites(t, &writes)
		}
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"S1", false})

		<-time.After(step / 2)
		d.Set("S2", Blink)
		d.Draw()
		wantWrites(t, &writes, write{"S2", false}) // already in the dark half
		drawAfter(t, d, step/2)
		for range 4 {
			drawAfter(t, d, step)
		}
		wantWrites(t, &writes, write{"S1", true}, write{"S2", true})

		d.Set("S1", On)
		d.Set("S2", On)
		d.Draw()
		wantWrites(t, &writes)
		if d.Wake() != nil {
			t.Error("unchanged steady LEDs left the ticker running")
		}
	})
}

// A new answer clears the old LED, starts at its own beginning, and uncovers
// changes made underneath it (LED-10, ADR 0051, ADR 0015).
func TestLED10_AnswerReplacementAndLatestPattern(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("R1", Off)
		d.Set("R2", Off)
		d.Draw()
		wantWrites(t, &writes, write{"R1", false}, write{"R2", false})
		d.StartAnswer("R1", Triple)
		d.Draw()
		wantWrites(t, &writes, write{"R1", true})
		drawAfter(t, d, step)
		wantWrites(t, &writes)

		<-time.After(step / 2)
		d.StartAnswer("R2", Triple)
		d.Draw()
		wantWrites(t, &writes, write{"R1", false}, write{"R2", true})
		d.Set("R2", On)
		d.Draw()
		wantWrites(t, &writes)
		for i := 1; i <= 12; i++ {
			drawAfter(t, d, step)
			switch i {
			case 2, 6, 10:
				wantWrites(t, &writes, write{"R2", false})
			case 4, 8, 12:
				wantWrites(t, &writes, write{"R2", true})
			default:
				wantWrites(t, &writes)
			}
		}
		if d.Wake() != nil {
			t.Error("ended answer left the ticker running")
		}
	})
}

// The mixer can end an answer without knowing whether it still exists
// (LED-10, ADR 0051, ADR 0015).
func TestLED10_EndAnswerIsUnconditional(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.StartAnswer("record", Flash)
		d.Draw()
		wantWrites(t, &writes, write{"record", true})
		d.EndAnswer()
		d.Draw()
		wantWrites(t, &writes, write{"record", false})
		d.EndAnswer()
		d.Draw()
		wantWrites(t, &writes)
		if d.Wake() != nil {
			t.Error("canceled answer left the ticker running")
		}
	})
}

// Suspend ends a running answer and stops its wake. Returning to the
// controller sends the whole base frame (LED-10, ADR 0051).
func TestLED10_SuspendEndsAnswerAndClearsWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("M1", On)
		d.StartAnswer("record", Flash)
		d.Draw()
		wantWrites(t, &writes, write{"M1", true}, write{"record", true})
		if d.Wake() == nil {
			t.Fatal("Record flash did not schedule a wake")
		}

		d.Suspend()
		if d.Wake() != nil {
			t.Fatal("suspend left the wake running")
		}
		wantWrites(t, &writes)
		d.Resend()
		d.Draw()
		wantWrites(t, &writes, write{"M1", true}, write{"record", false})
		if d.Wake() != nil {
			t.Error("resend resumed the canceled answer")
		}
	})
}

// A full resend clears the write cache even during an answer and preserves its
// phase (LED-07, LED-09, LED-10, ADR 0051, ADR 0015).
func TestLED10_ResendDrawsTheCurrentFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("R1", On)
		d.Set("M1", Off)
		d.StartAnswer("R1", Triple)
		d.Draw()
		wantWrites(t, &writes, write{"R1", true}, write{"M1", false})
		drawAfter(t, d, step)
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"R1", false})
		for range 2 {
			d.Resend()
			d.Draw()
			wantWrites(t, &writes, write{"R1", false}, write{"M1", false})
		}
		drawAfter(t, d, step)
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"R1", true})
	})
}

// A failed write is retried in an otherwise steady frame. The retry omits
// LEDs already sent successfully (LED-10, ADR 0051, ADR 0015).
func TestLED10_FailedSendRetriesWhileSteady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		fail := true
		d := NewDriver(func(led string, on bool) error {
			writes = append(writes, write{led, on})
			if led == "M1" && fail {
				fail = false
				return errors.New("temporary write failure")
			}
			return nil
		})
		d.Set("M2", Off)
		d.Set("M1", On)
		d.Set("M3", Off)
		d.Draw()
		wantWrites(t, &writes, write{"M2", false}, write{"M1", true})
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"M1", true}, write{"M3", false})
		if d.Wake() != nil {
			t.Error("successful retry left the ticker running")
		}
	})
}

// Failed draws make one attempt and back off even with animation or event
// draws. Only a whole frame resets the delay, not one successful write
// followed by a failure (SVC-05, ADR 0051).
func TestSVC05_FailedLEDWritesBackOff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		fail := "M1"
		d := NewDriver(func(led string, on bool) error {
			writes = append(writes, write{led, on})
			if led == fail {
				time.Sleep(100 * time.Millisecond) // the stalled write reaches its deadline
				return errors.New("write timed out")
			}
			return nil
		})
		d.Set("M1", On)
		d.Set("M2", Blink)
		d.StartAnswer("record", Flash)
		d.Draw()
		wantWrites(t, &writes, write{"M1", true})

		d.Resend()
		d.Draw() // an event during the backoff keeps the original retry deadline
		wantWrites(t, &writes)
		for _, delay := range []time.Duration{100, 200, 400, 800, 1600, 3200, 3200} {
			drawAfter(t, d, delay*time.Millisecond)
			wantWrites(t, &writes, write{"M1", true})
		}

		// M1 recovers but M2 stalls in the same draw: the backoff stays at the cap.
		fail = "M2"
		d.Set("M2", Off)
		drawAfter(t, d, 3200*time.Millisecond)
		wantWrites(t, &writes, write{"M1", true}, write{"M2", false})
		drawAfter(t, d, 3200*time.Millisecond)
		wantWrites(t, &writes, write{"M2", false})
		fail = ""
		drawAfter(t, d, 3200*time.Millisecond)
		wantWrites(t, &writes, write{"M2", false}, write{"record", false})
		if d.Wake() != nil {
			t.Error("steady frame kept waking after writes recovered")
		}

		// A whole frame reset the backoff. A success followed by a failure in
		// one draw still doubles it, so a slow controller cannot pin it at 100 ms.
		fail = "M2"
		d.Set("M1", Off)
		d.Set("M2", On)
		d.Draw()
		wantWrites(t, &writes, write{"M1", false}, write{"M2", true})
		d.Set("M1", On)
		drawAfter(t, d, 100*time.Millisecond)
		wantWrites(t, &writes, write{"M1", true}, write{"M2", true})
		drawAfter(t, d, 200*time.Millisecond)
		wantWrites(t, &writes, write{"M2", true})
		fail = ""
		drawAfter(t, d, 400*time.Millisecond)
		wantWrites(t, &writes, write{"M2", true})
		if d.Wake() != nil {
			t.Error("steady frame kept waking after the second recovery")
		}
	})
}

// The running light moves from column 1 to 8, one tick each, then stays dark
// for four ticks, on the shared grid; a microphone column's LEDs keep their
// own pattern (LED-10, LED-12, ADR 0051 section 2).
func TestLED12_RunningLightCrossesTheColumnsOnTheGrid(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		for col := 1; col <= 8; col++ {
			p := Running(col)
			if col == 3 {
				p = On // a microphone column shows LED-04
			}
			d.Set("M"+string(rune('0'+col)), p)
		}
		d.Draw()
		wantWrites(t, &writes, write{"M1", true}, write{"M2", false}, write{"M3", true}, write{"M4", false},
			write{"M5", false}, write{"M6", false}, write{"M7", false}, write{"M8", false})
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"M1", false}, write{"M2", true})
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"M2", false}) // column 3 is not part of it
		for col := 4; col <= 8; col++ {
			drawAfter(t, d, step)
			prev := "M" + string(rune('0'+col-1))
			if col == 4 {
				wantWrites(t, &writes, write{"M4", true})
				continue
			}
			wantWrites(t, &writes, write{prev, false}, write{"M" + string(rune('0'+col)), true})
		}
		drawAfter(t, d, step) // tick 8: the four dark ticks start
		wantWrites(t, &writes, write{"M8", false})
		for range 3 {
			drawAfter(t, d, step)
			wantWrites(t, &writes)
		}
		drawAfter(t, d, step) // tick 12: column 1 again
		wantWrites(t, &writes, write{"M1", true})
	})
}

func TestLED12_RunningPatternColumns(t *testing.T) {
	for col := 1; col <= 8; col++ {
		if got := Running(col).RunningColumn(); got != col {
			t.Errorf("Running(%d).RunningColumn() = %d", col, got)
		}
	}
	for _, p := range []Pattern{Off, On, Blink} {
		if p.RunningColumn() != 0 {
			t.Errorf("%v reported as a running step", p)
		}
	}
	if Running(0) != Off || Running(9) != Off {
		t.Error("a column outside 1–8 must not run")
	}
}

// A column that becomes a microphone column ends an answer on its LEDs only
// (LED-11, ADR 0051 section 1).
func TestLED11_EndAnswerOnEndsOnlyAMatchingAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("R2", Off)
		d.StartAnswer("R2", Triple)
		d.Draw()
		wantWrites(t, &writes, write{"R2", true})
		d.EndAnswerOn(func(led string) bool { return led == "R5" })
		d.Draw()
		wantWrites(t, &writes) // still answering on R2
		d.EndAnswerOn(func(led string) bool { return led == "R2" })
		d.Draw()
		wantWrites(t, &writes, write{"R2", false})
		d.EndAnswerOn(func(string) bool { t.Error("asked without an answer"); return true })
	})
}

// Draw says if the frame is complete, failed or was skipped: a partial frame and a
// skipped one are not complete, and a skipped one is no failure (LED-13, ADR 0054
// section 1).
func TestLED13_DrawReportsWhatBecameOfTheFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refused := errors.New("refused")
		fail := "M2"
		d := NewDriver(func(led string, _ bool) error {
			if led == fail {
				return refused
			}
			return nil
		})
		want := func(what string, want Frame) {
			t.Helper()
			if got := d.Draw(); got != want {
				t.Errorf("%s: Draw = %+v, want %+v", what, got, want)
			}
		}
		for _, led := range []string{"M1", "M2", "M3"} {
			d.Set(led, On)
		}
		want("M1 sent, M2 refused", Frame{Err: refused})
		fail = "M3"
		want("before the retry", Frame{})
		<-time.After(step)
		want("M2 sent, M3 refused", Frame{Err: refused})
		fail = ""
		<-time.After(2 * step)
		want("M3 sent", Frame{Complete: true})
		want("nothing changed", Frame{Complete: true})
	})
}

// A direct write ahead of the frame is remembered like a frame write: the next
// frame leaves that LED alone while it should be on, and the write does not add
// the LED to the frame (LED-14, ADR 0054 section 4 rule 1).
func TestLED14_WriteOnIsRememberedForTheFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("M1", On)
		d.Set("M2", Off)
		if err := d.WriteOn("M1"); err != nil {
			t.Fatalf("WriteOn = %v, want nil", err)
		}
		wantWrites(t, &writes, write{"M1", true})
		if err := d.WriteOn("M9"); err != nil { // never Set, so not part of the frame
			t.Fatalf("WriteOn on an LED outside the frame = %v, want nil", err)
		}
		wantWrites(t, &writes, write{"M9", true})
		if got := d.Draw(); got != (Frame{Complete: true}) {
			t.Errorf("Draw after a direct write = %+v, want a complete frame", got)
		}
		wantWrites(t, &writes, write{"M2", false}) // M1 was lit already, M9 has no pattern
		if d.Wake() != nil {
			t.Error("a direct write left the ticker running")
		}
	})
}

// The direct write goes out even when the frame has already sent that LED: the
// service asks for that one write, not for a screen update (LED-14, ADR 0054
// section 4 rule 1).
func TestLED14_WriteOnWritesAnAlreadySentLEDAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		d := recordingDriver(&writes)
		d.Set("M1", On)
		d.Draw()
		wantWrites(t, &writes, write{"M1", true})
		if err := d.WriteOn("M1"); err != nil {
			t.Fatalf("WriteOn on a lit LED = %v, want nil", err)
		}
		wantWrites(t, &writes, write{"M1", true})
		if got := d.Draw(); got != (Frame{Complete: true}) {
			t.Errorf("Draw = %+v, want a complete frame", got)
		}
		wantWrites(t, &writes) // the write is cached, so the frame leaves it alone
	})
}

// The service tells an unplug from any other failure with errors.Is on the
// direct write's error, so the driver hands the controller's own error back
// instead of one of its own, wrapped in nothing (LED-14, ADR 0054 section 4
// rule 1).
func TestLED14_WriteOnReturnsTheWriteErrorUnchanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refused := errors.New("M1: write failed")
		d := NewDriver(func(string, bool) error { return refused })
		d.Set("M1", On)
		err := d.WriteOn("M1")
		if !errors.Is(err, refused) {
			t.Errorf("WriteOn = %v, want the controller's error back", err)
		}
		if !reflect.DeepEqual(err, refused) {
			t.Errorf("WriteOn = %v, want that error unchanged, not wrapped in another", err)
		}
	})
}

// A refused direct write leaves nothing cached, for on or off: the service can
// call the one normal Draw that reports it, and that frame writes the LED again
// (LED-14, LED-13, ADR 0054 section 4 rule 2).
func TestLED14_WriteOnErrorWhileIdleIsForgotten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		refused := errors.New("write failed")
		var writes []write
		fail := false
		newDriver := func() *Driver[string] {
			return NewDriver(func(led string, on bool) error {
				writes = append(writes, write{led, on})
				if fail {
					return refused
				}
				return nil
			})
		}

		d := newDriver()
		d.Set("M1", On)
		d.Draw() // M1 is lit and cached
		wantWrites(t, &writes, write{"M1", true})
		fail = true // the controller stops taking writes
		if err := d.WriteOn("M1"); !errors.Is(err, refused) {
			t.Fatalf("WriteOn = %v, want the refusal back unchanged", err)
		}
		wantWrites(t, &writes, write{"M1", true})
		// The cache entry went with the refusal, so the frame in the same
		// event-loop turn writes M1 again and reports it (LED-13).
		if got := d.Draw(); got != (Frame{Err: refused}) {
			t.Errorf("Draw after a refused direct write = %+v, want the refusal", got)
		}
		wantWrites(t, &writes, write{"M1", true})
		fail = false
		drawAfter(t, d, step) // the retry keeps its normal deadline
		wantWrites(t, &writes, write{"M1", true})
		if d.Wake() != nil {
			t.Error("the successful retry left a wake behind")
		}

		// The entry is gone for the off direction too: a refused write says
		// nothing about what the LED shows, so a frame that wants it off writes it.
		fail = true
		e := newDriver()
		e.Set("M1", Off)
		if err := e.WriteOn("M1"); !errors.Is(err, refused) {
			t.Fatalf("WriteOn = %v, want the refusal back unchanged", err)
		}
		wantWrites(t, &writes, write{"M1", true})
		fail = false
		if got := e.Draw(); got != (Frame{Complete: true}) {
			t.Errorf("Draw after a refused direct write = %+v, want a complete frame", got)
		}
		wantWrites(t, &writes, write{"M1", false})
		if e.Wake() != nil {
			t.Error("the frame left a wake behind")
		}
	})
}

// A direct write during the backoff goes out at once and leaves the retry
// deadline and the wake exactly as they were, so the frame still comes at the
// same moment and then leaves that LED alone (LED-14, ADR 0054 section 4
// rule 2).
func TestLED14_WriteOnDuringBackoffKeepsTheRetryDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		fail := "M2"
		d := NewDriver(func(led string, on bool) error {
			writes = append(writes, write{led, on})
			if led == fail {
				return errors.New("write failed")
			}
			return nil
		})
		d.Set("M1", Off) // sent before the first failure, so the frame stops at M2
		d.Set("M2", On)
		d.Set("M3", Off)
		d.Draw()
		wantWrites(t, &writes, write{"M1", false}, write{"M2", true})

		// The bring-up's own M-on write does not wait out the 100 ms backoff.
		fail = "" // the controller takes writes again
		if err := d.WriteOn("M2"); err != nil {
			t.Fatalf("WriteOn during the backoff = %v, want nil", err)
		}
		wantWrites(t, &writes, write{"M2", true})

		// Neither the deadline nor the wake moved: the frame is still skipped.
		if got := d.Draw(); got != (Frame{}) {
			t.Errorf("Draw during the backoff = %+v, want a skipped frame", got)
		}
		wantWrites(t, &writes)

		// The wake is the original one, and the cached M2 is not written again.
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"M3", false})
		if d.Wake() != nil {
			t.Error("the frame left a wake behind")
		}
	})
}

// A refused direct write during the backoff is not a new retry: the deadline,
// the delay and the wake stay as they were, and the frame that follows writes
// that LED again (LED-14, ADR 0054 section 4 rule 2).
func TestLED14_WriteOnErrorDuringBackoffKeepsTheRetryDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var writes []write
		refused := errors.New("write failed")
		fail := "M2"
		d := NewDriver(func(led string, on bool) error {
			writes = append(writes, write{led, on})
			if led == fail {
				return refused
			}
			return nil
		})
		d.Set("M1", Off)
		d.Set("M2", On)
		d.Set("M3", Off)
		d.Draw()
		wantWrites(t, &writes, write{"M1", false}, write{"M2", true})

		if err := d.WriteOn("M2"); !errors.Is(err, refused) {
			t.Fatalf("WriteOn during the backoff = %v, want the refusal", err)
		}
		wantWrites(t, &writes, write{"M2", true})
		if got := d.Draw(); got != (Frame{}) {
			t.Errorf("Draw during the backoff = %+v, want a skipped frame", got)
		}
		wantWrites(t, &writes)

		// Still the original 100 ms retry, not a fresh one or a longer delay, and
		// the frame writes M2 again because the refusal left no cache entry.
		fail = ""
		drawAfter(t, d, step)
		wantWrites(t, &writes, write{"M2", true}, write{"M3", false})
		if d.Wake() != nil {
			t.Error("the successful retry left a wake behind")
		}
	})
}
