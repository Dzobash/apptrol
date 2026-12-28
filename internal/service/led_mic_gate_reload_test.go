// A reload that must mute one live input while it would open a separate gated
// input applies the required mute without waiting on the gated column's direct
// M-on write, and the gated microphone still opens only once that write
// succeeds (#371, LED-14, ADR 0054 section 4). The tests run the whole loop on
// a fake clock, like the LED gate tests in led_mic_gate_test.go, but keep their
// own helpers so this file stays independent of that one.

package service

import (
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// lastDeviceMute reports the last mute applied to the device, and whether any
// was applied at all.
func lastDeviceMute(e *env, device string) (muted, seen bool) {
	e.audio.mu.Lock()
	defer e.audio.mu.Unlock()
	for _, a := range e.audio.applied {
		if m, ok := a.(mixer.SetDeviceMute); ok && m.Device == device {
			muted, seen = m.Muted, true
		}
	}
	return
}

// A reload that mutes one live input and would open a separate gated input
// must not delay the required mute behind the gated column's direct M-on
// write: while that write is still blocked, the live input is already muted,
// and the gated one has not opened yet (#371, LED-14, ADR 0054 section 4).
func TestLED14_ReloadMuteDoesNotWaitOnAnotherColumnsMOnWrite(t *testing.T) {
	webcam := mixer.Device{Name: "alsa_input.webcam", Description: "Webcam Mic"}
	twoMics := strings.Replace(testConfig, "slider8 = \"mic\"\n", "slider7 = \"mic7\"\nslider8 = \"mic\"\n", 1) +
		"\n[inputs.mic7]\nname = \"Webcam\"\nmatch = [\"webcam\"]\n"
	if twoMics == testConfig {
		t.Fatal("the test configuration did not change: slider8 line not found")
	}
	// Start: slider7 (webcam) is hold_to_talk and muted, slider8 (goxlr) is in
	// mode mute and live. The reload swaps the modes: it must mute slider8's
	// live microphone and would open slider7's muted one — a gated open.
	start := twoMics + "\n[layouts.default.buttons]\nm7 = { mode = \"hold_to_talk\" }\n"
	reload := twoMics + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"

	displayTest(t, start, func(e *env) {
		e.audio.snapshot.Devices = []mixer.Device{goxlr, webcam}
	}, func(e *env, d *fakeDisplay) {
		// Both inputs are in their starting mute state (INPUT-03).
		if muted, seen := lastDeviceMute(e, goxlr.Name); !seen || muted {
			t.Fatal("slider8's microphone is not live at the start")
		}
		if muted, seen := lastDeviceMute(e, webcam.Name); !seen || !muted {
			t.Fatal("slider7's microphone is not muted at the start")
		}
		d.take()

		// The write barrier: slider7's direct M-on write blocks inside the
		// fake controller until the test releases it, however long the
		// service would wait for that column (LED-14, ADR 0054 section 4).
		m7 := mixer.LED{Button: mixer.ButtonM, Column: 7}
		var writeEntered atomic.Bool
		free := make(chan struct{})
		freed := false
		freeBarrier := func() {
			if !freed {
				freed = true
				close(free)
			}
		}
		defer freeBarrier()
		e.ctl.failWrites(func(l mixer.LED) error {
			if l == m7 {
				writeEntered.Store(true)
				<-free
			}
			return nil
		})

		e.write(reload)
		<-time.After(100 * time.Millisecond) // the watcher polls every 10 ms
		synctest.Wait()

		if !writeEntered.Load() {
			t.Fatal("the reload never reached slider7's gated M-on write")
		}

		// While the gated M-on write is still blocked, the reload's required
		// mute of slider8's live microphone has already been applied, and
		// slider7's microphone has not opened before its write succeeds
		// (#371, LED-14, ADR 0054 section 4).
		if muted, seen := lastDeviceMute(e, goxlr.Name); !seen || !muted {
			t.Errorf("the reload's required mute of slider8's live microphone waits on slider7's blocked M-on write (#371)")
		}
		if muted, _ := lastDeviceMute(e, webcam.Name); !muted {
			t.Errorf("slider7's microphone opened before its gated M-on write succeeded")
		}

		// Release the barrier: the write succeeds, the reload finishes.
		// Slider7 opens now, slider8 stays muted, and no open was rejected.
		freeBarrier()
		synctest.Wait()
		e.ctl.failWrites(nil)

		if muted, _ := lastDeviceMute(e, goxlr.Name); !muted {
			t.Errorf("slider8's microphone is not muted after the reload")
		}
		if muted, _ := lastDeviceMute(e, webcam.Name); muted {
			t.Errorf("slider7's microphone did not open once its M-on write succeeded")
		}
		if got := strings.Count(e.out.String(), "microphone open rejected; LED output is failing"); got != 0 {
			t.Errorf("rejected-open warnings = %d, want 0: the gated write succeeded", got)
		}
	})
}
