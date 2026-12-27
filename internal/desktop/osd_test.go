package desktop

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// The rules of ADR 0052's simple version, one by one, on a connection whose far end is
// the test. "Rule n" is its number there.

// The tray's lines for the shared notification, as the service reports them.
const (
	noConfigText = "No valid configuration"
	missingText  = "Controller not connected"
	rejectedText = "Configuration reload rejected; previous configuration active"
)

// TestOSD13_NotifyArguments: what goes over the bus for each box, and to whom.
func TestOSD13_NotifyArguments(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.Show(appLevel(150))
		h.reply(h.expect(levelCall(serviceA, 0, "App: 150 %", 150))[0], uint32(5))
		h.o.Show(appLevel(0))
		h.reply(h.expect(levelCall(serviceA, 5, "App: 0 %", 0))[0], uint32(5))
		h.o.Show(OSDFeedback{Target: "x", Event: OSDSolo, Named: "Solo:\nGame", Generic: "solo", Percent: 7})
		h.expect(textCall(serviceA, 5, "Solo: Game"))
		h.o.LEDFault(true)
		h.expect(ledCall(serviceA))
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(6))
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 6))
	})
}

// TestOSD27_OneBoxOneOpenNotify: rules 1 to 3. All targets share the feedback box, and
// only the newest waits; the warnings have boxes of their own.
func TestOSD27_OneBoxOneOpenNotify(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.Show(appLevel(1))
		call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
		for i := range 100 {
			h.o.Show(appLevel(i))
		}
		h.o.Show(level("Game", 9))
		h.o.Show(micMuted())
		h.expect()
		h.o.AudioOutage(true)
		h.expect(audioCall(serviceA))
		h.reply(call, uint32(5))
		h.expect(textCall(serviceA, 5, "Mic: muted"))
	})
}

// TestOSD12_AnUntrueOutcomeIsNotSent: feedback that waits is dropped once it is not true.
// What is already sent expires, and what a launcher did stays true.
func TestOSD12_AnUntrueOutcomeIsNotSent(t *testing.T) {
	launched := OSDFeedback{Event: OSDLauncher, Named: "Starting App", Generic: "Launcher started"}
	for _, tc := range []struct {
		name  string
		waits OSDFeedback
		want  []osdSeen
	}{
		{"an outcome", level("Game", 9), nil},
		{"a launcher", launched, []osdSeen{textCall(serviceA, 5, "Starting App")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.Show(appLevel(1))
				call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
				h.o.AudioOutage(true)
				h.expect(audioCall(serviceA))
				h.o.Show(tc.waits)
				h.o.WithdrawQueued()
				h.reply(call, uint32(5))
				h.expect(tc.want...)
			})
		})
	}
}

// TestOSD19_NoAnswer: rule 4. However long it takes, nothing more is sent for this box;
// a late answer counts; another service or connection ends the wait.
func TestOSD19_NoAnswer(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		audio := h.expect(audioCall(serviceA))[0]
		h.o.Show(appLevel(1))
		feedback := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
		time.Sleep(time.Hour)
		h.o.Show(appLevel(2))
		h.o.AudioOutage(false)
		h.o.AudioOutage(true) // another outage waits too
		h.expect()
		if n := h.logged("notification not sent", "no answer in time"); n != 2 {
			t.Errorf("%d records, want one per box; log:\n%s", n, h.log.String())
		}
		h.reply(feedback, uint32(5))
		h.expect(levelCall(serviceA, 5, "App: 2 %", 2))
		h.reply(audio, uint32(6)) // the first outage's
		h.expect(closeCall(serviceA, 6), audioCall(serviceA))

		h.o.Show(appLevel(3))
		h.expect()
		h.setOwner(serviceB)
		h.expect(audioCall(serviceB), levelCall(serviceB, 0, "App: 3 %", 3))

		h.disconnect()
		h.connect(t, serviceB)
		h.expect(audioCall(serviceB))
		h.o.Show(appLevel(4))
		h.expect(levelCall(serviceB, 0, "App: 4 %", 4))
	})
}

// TestOSD25_LateWarningStays: the owner's decision of 2026-12-26. A late answer of the
// same outage is as good as an early one.
func TestOSD25_LateWarningStays(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		time.Sleep(time.Minute)
		h.reply(call, uint32(5))
		h.expect()
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5))
	})
}

// TestOSD26_Errors: rule 5, for an error, an answer without an id and one of a wrong
// type, which is not converted (OSD-18).
func TestOSD26_Errors(t *testing.T) {
	for name, answer := range map[string]func(h *osdHarness, call *dbus.Message){
		"error":      func(h *osdHarness, call *dbus.Message) { h.fail(call, "org.example.Error") },
		"id 0":       func(h *osdHarness, call *dbus.Message) { h.reply(call, uint32(0)) },
		"no id":      func(h *osdHarness, call *dbus.Message) { h.reply(call) },
		"wrong type": func(h *osdHarness, call *dbus.Message) { h.reply(call, int32(5)) },
		"two values": func(h *osdHarness, call *dbus.Message) { h.reply(call, uint32(5), uint32(6)) },
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.Show(appLevel(1))
				call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
				h.o.Show(appLevel(2))
				answer(h, call)
				call = h.expect(levelCall(serviceA, 0, "App: 2 %", 2))[0]
				answer(h, call)
				h.expect() // dropped

				h.o.AudioOutage(true)
				answer(h, h.expect(audioCall(serviceA))[0])
				time.Sleep(osdWarningRetry - time.Second)
				h.expect()
				time.Sleep(time.Second)
				answer(h, h.expect(audioCall(serviceA))[0])
				h.setOwner(serviceB)
				h.expect(audioCall(serviceB)) // at once
			})
		})
	}
}

// TestOSD22_NewOutageIgnoresTheOldWait: an error in one outage does not hold back the
// next one's warning, nor does an error that comes only then.
func TestOSD22_NewOutageIgnoresTheOldWait(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.fail(h.expect(audioCall(serviceA))[0], "org.example.Error")
		h.expect()
		h.o.AudioOutage(false)
		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		h.o.AudioOutage(false)
		h.o.AudioOutage(true)
		h.fail(call, "org.example.Error")
		h.expect(audioCall(serviceA))
	})
}

// TestOSD18_NoService: rule 6. Apptrol just sends, only then may the call start a
// service, and the log says once per outage of the service that there is none.
func TestOSD18_NoService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newOSDHarness(t)
		h.connect(t, "")
		if h.asked["ListActivatableNames"] != 0 {
			t.Error("asked beforehand what can be started")
		}
		for i := range 3 {
			h.o.Show(appLevel(i))
			h.fail(h.expect(starting(levelCall("", 0, fmt.Sprintf("Volume: %d %%", i), i)))[0], noneErr)
		}
		h.o.AudioOutage(true)
		h.fail(h.expect(starting(audioCall("")))[0], noneErr)
		synctest.Wait()
		if n := h.logged("level=WARN", "no notification daemon",
			"exception.message=\"the service is not running and cannot be started\""); n != 1 { // LOG-12
			t.Errorf("%d warnings, want 1; log:\n%s", n, h.log.String())
		}
		h.setOwner(serviceA) // it appears: at once, without waiting for the 30 s
		h.expect(audioCall(serviceA))
		h.setOwner("")
		time.Sleep(osdWarningRetry)
		call := h.expect(starting(audioCall("")))[0]
		h.fail(call, noneErr)
		synctest.Wait()
		if n := h.logged("level=WARN", "no notification daemon"); n != 2 {
			t.Errorf("%d warnings, want 2, one per outage; log:\n%s", n, h.log.String())
		}
	})
}

// TestOSD28_DelayedClose: a close still goes out when the computer had no time for it, or
// slept, between its preparation and the call.
func TestOSD28_DelayedClose(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.Show(appLevel(1))
		h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
		synctest.Wait()
		h.between(func() { h.o.SetScreen(mixer.ScreenLocked) }, func() { time.Sleep(time.Hour) })
		h.expect(closeCall(serviceA, 5))
	})
}

// TestOSD18_FirstNotifyStartsTheService: the service that a Notify has started is the
// one that answers it, and nothing is sent twice.
func TestOSD18_FirstNotifyStartsTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newOSDHarness(t)
		h.connect(t, "")
		h.o.AudioOutage(true)
		call := h.expect(starting(audioCall("")))[0]
		h.setOwner(serviceA)
		h.expect()
		h.reply(call, uint32(5))
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5))
	})
}

// TestOSD25_ClosedStaysAway: rule 7. Closed or expired, the audio warning stays away
// for this outage, also from the next service or bus; otherwise it comes back there.
func TestOSD25_ClosedStaysAway(t *testing.T) {
	for _, reason := range []closeReason{closedExpired, closedDismissed, closedByCall, closedUndefined, 99} {
		osdTest(t, func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			synctest.Wait()
			h.setOwner(serviceB) // not closed: it comes back
			h.reply(h.expect(audioCall(serviceB))[0], uint32(5))
			h.disconnect()
			h.connect(t, serviceA)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			h.closed(serviceA, 5, reason)
			h.setOwner(serviceB)
			h.disconnect()
			h.connect(t, serviceA)
			h.expect()
			if n := h.logged("level=INFO", "not sent again this outage", "close_reason="+reason.word()); n != 1 {
				t.Errorf("%d records, want 1; log:\n%s", n, h.log.String())
			}
			h.o.AudioOutage(false)
			h.o.AudioOutage(true)
			h.expect(audioCall(serviceA))
		})
	}
}

// TestOSD23_ClosedBeforeTheAnswer: a close that comes before the answer that names its
// id counts, once that answer is there.
func TestOSD23_ClosedBeforeTheAnswer(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		h.closed(serviceA, 7, closedExpired) // another program's
		h.closed(serviceA, 5, closedDismissed)
		h.reply(call, uint32(5))
		h.setOwner(serviceB)
		h.expect()
		h.o.AudioOutage(false)
		h.expect()
	})
}

// TestOSD23_ClosesAreBounded: a service that closes without end but does not answer
// cannot fill the memory. That is no reason to take a warning for dismissed; the user's
// own close still counts.
func TestOSD23_ClosesAreBounded(t *testing.T) {
	flood := func(h *osdHarness) {
		h.t.Helper()
		for i := range uint32(1000) {
			h.closed(serviceA, 100+i, closedExpired)
		}
		synctest.Wait()
		h.o.mu.Lock()
		defer h.o.mu.Unlock()
		for i := range h.o.state.boxes {
			if o := h.o.state.boxes[i].open; o != nil && len(o.closed) > maxClosedIDs {
				h.t.Errorf("%d ids kept", len(o.closed))
			}
		}
	}
	for name, test := range map[string]func(h *osdHarness){
		"closed by the user": func(h *osdHarness) {
			h.o.AudioOutage(true)
			call := h.expect(audioCall(serviceA))[0]
			flood(h)
			h.closed(serviceA, 5, closedDismissed)
			h.reply(call, uint32(5))
			h.setOwner(serviceB)
			h.expect()
		},
		"not closed": func(h *osdHarness) {
			h.o.AudioOutage(true)
			h.o.LEDFault(true)
			calls := h.expect(audioCall(serviceA), ledCall(serviceA))
			flood(h)
			h.reply(calls[0], uint32(5))
			h.reply(calls[1], uint32(6))
			synctest.Wait()
			h.o.MicOpenRejected()
			h.expect() // the LED warning is still visible
			h.setOwner(serviceB)
			h.expect(audioCall(serviceB), ledCall(serviceB))
		},
	} {
		t.Run(name, func(t *testing.T) { osdTest(t, func(_ *testing.T, h *osdHarness) { test(h) }) })
	}
}

// TestOSD18_IDZero: 0 is never an id. A service that reports it closed changes nothing
// and cannot fill the memory.
func TestOSD18_IDZero(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		held := make(chan struct{})
		h.log.hold(held)
		h.o.AudioOutage(true)
		h.o.LEDFault(true)
		calls := h.expect(audioCall(serviceA), ledCall(serviceA))
		h.reply(calls[1], uint32(6))
		for range 1000 {
			h.closed(serviceA, 0, closedDismissed)
		}
		synctest.Wait()
		h.o.mu.Lock()
		if n := len(h.o.state.records); n > 2 {
			t.Errorf("%d records wait", n)
		}
		h.o.mu.Unlock()
		h.reply(calls[0], uint32(5))
		h.setOwner(serviceB)
		h.expect(audioCall(serviceB), ledCall(serviceB)) // neither was closed
		h.log.hold(nil)
		close(held)
	})
}

// TestOSD17_CloseReportedLate: Apptrol's close of a replaced name is reported only after
// another box's answer. The replacement may have come after that close, so it is closed
// once its answer names the same id.
func TestOSD17_CloseReportedLate(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.Show(appLevel(1))
		h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
		h.o.Show(appLevel(2))
		call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
		h.o.SetScreen(mixer.ScreenLocked)
		h.expect(closeCall(serviceA, 5))
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(6))
		h.closed(serviceA, 5, closedByCall)
		h.reply(call, uint32(5))
		h.expect(closeCall(serviceA, 5))
	})
}

// TestOSD17_LockClosesTheLastFeedback: every step into another state than unlocked closes the
// last feedback of the present service, also when it was reported closed or closed before. A
// report can be about the content before a replacement.
func TestOSD17_LockClosesTheLastFeedback(t *testing.T) {
	shown := func(h *osdHarness) {
		h.o.Show(appLevel(1))
		h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
		synctest.Wait()
	}
	// everyStep locks, and goes on to the other states.
	everyStep := func(h *osdHarness) {
		h.t.Helper()
		for _, state := range []mixer.ScreenState{mixer.ScreenLocked, mixer.ScreenInactive, mixer.ScreenUnknown} {
			h.o.SetScreen(state)
			h.expect(closeCall(serviceA, 5))
			h.closed(serviceA, 5, closedByCall)
			synctest.Wait()
		}
		h.o.SetScreen(mixer.ScreenUnlocked)
		h.expect()
	}
	for name, test := range map[string]func(h *osdHarness){
		"visible": func(h *osdHarness) {
			shown(h)
			everyStep(h)
		},
		"reported closed": func(h *osdHarness) {
			shown(h)
			h.closed(serviceA, 5, closedDismissed)
			synctest.Wait()
			everyStep(h)
			h.o.Show(appLevel(2))
			h.expect(levelCall(serviceA, 0, "App: 2 %", 2)) // but it is not replaced
		},
		"reported closed right after the lock": func(h *osdHarness) {
			shown(h)
			h.between(func() { h.o.SetScreen(mixer.ScreenLocked) }, func() { h.closed(serviceA, 5, closedDismissed) })
			h.expect(closeCall(serviceA, 5))
		},
		"two closes reported before the answer": func(h *osdHarness) {
			shown(h)
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.closed(serviceA, 5, closedExpired)
			h.closed(serviceA, 5, closedDismissed)
			h.reply(call, uint32(5))
			synctest.Wait()
			everyStep(h)
		},
		"closed by Apptrol and shown again": func(h *osdHarness) {
			shown(h)
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.o.SetScreen(mixer.ScreenUnknown)
			h.expect(closeCall(serviceA, 5))
			h.closed(serviceA, 5, closedDismissed) // by the user, just before
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
			everyStep(h)
		},
		"the replacement failed": func(h *osdHarness) {
			shown(h)
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.closed(serviceA, 5, closedExpired)
			h.fail(call, "org.example.Error")
			h.expect()
			everyStep(h)
		},
		// Finding of a review: an old warning's late report must not count for the name.
		"an old warning is dismissed late": func(h *osdHarness) {
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(4))
			synctest.Wait()
			h.o.AudioOutage(false)
			h.expect(closeCall(serviceA, 4))
			shown(h)
			h.closed(serviceA, 4, closedDismissed)
			synctest.Wait()
			everyStep(h)
		},
		"a former service's": func(h *osdHarness) {
			shown(h)
			h.setOwner(serviceB)
			synctest.Wait()
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect() // 5 is not B's (OSD-18)
		},
	} {
		t.Run(name, func(t *testing.T) { osdTest(t, func(_ *testing.T, h *osdHarness) { test(h) }) })
	}
}

// osdLateReport shows a replacement of f under the id 5 again. The close of f is reported only
// after the answer, so Apptrol takes 5 for closed although it is on screen.
func osdLateReport(h *osdHarness, f OSDFeedback, call osdSeen) {
	h.t.Helper()
	h.o.Show(appLevel(1))
	h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
	synctest.Wait()
	h.o.Show(f)
	h.reply(h.expect(call)[0], uint32(5))
	synctest.Wait()
	h.closed(serviceA, 5, closedExpired)
	synctest.Wait()
}

// TestOSD17_OldContentReportedAfterTheAnswer: the id 5 is still on screen, although a close
// of its old content was reported. New feedback gets the id 6. Whenever the lock comes, both
// are closed.
func TestOSD17_OldContentReportedAfterTheAnswer(t *testing.T) {
	for name, test := range map[string]func(h *osdHarness){
		"lock before the next Notify": func(h *osdHarness) {
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 5))
		},
		"lock while it is open": func(h *osdHarness) {
			h.o.Show(appLevel(3))
			call := h.expect(levelCall(serviceA, 0, "App: 3 %", 3))[0]
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 5))
			h.reply(call, uint32(6))
			h.expect(closeCall(serviceA, 6), closeCall(serviceA, 5))
		},
		"lock after its answer": func(h *osdHarness) {
			h.o.Show(appLevel(3))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 3 %", 3))[0], uint32(6))
			h.expect(closeCall(serviceA, 5)) // at once
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 6))
		},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				osdLateReport(h, appLevel(2), levelCall(serviceA, 5, "App: 2 %", 2))
				test(h)
			})
		})
	}
}

// TestOSD28_OldContentReportedAfterTheAnswer: Quit closes the last feedback too, although it
// seems gone.
func TestOSD28_OldContentReportedAfterTheAnswer(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		osdLateReport(h, appLevel(2), levelCall(serviceA, 5, "App: 2 %", 2))
		h.o.Quit()
		h.expect(closeCall(serviceA, 5))
	})
}

// TestOSD15_OldContentReportedAfterTheAnswer: a "muted" that seems gone may still be on
// screen, so it is closed when the microphone is live.
func TestOSD15_OldContentReportedAfterTheAnswer(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		osdLateReport(h, micMuted(), textCall(serviceA, 5, "Mic: muted"))
		h.o.WithdrawMute("Mic")
		h.expect(closeCall(serviceA, 5))
		h.o.WithdrawMute("Mic")
		h.expect() // once
	})
}

// TestOSD28_CloseOvertakesTheReplacement: also Quit closes a replacement that the service
// shows again after Apptrol's close.
func TestOSD28_CloseOvertakesTheReplacement(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.Show(appLevel(1))
		h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
		h.o.Show(appLevel(2))
		call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
		go h.o.Quit()
		h.expect(closeCall(serviceA, 5))
		h.reply(call, uint32(5))
		h.expect(closeCall(serviceA, 5))
	})
}

// TestOSD23_OtherCloses: closes of anything else, reported while the audio warning has no
// answer, are not a close of the warning: old feedback and an earlier outage's copy. Its id is
// new, so only a close of that id counts.
func TestOSD23_OtherCloses(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.Show(appLevel(1))
		h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(6))
		synctest.Wait()
		h.o.AudioOutage(false)
		h.o.SetScreen(mixer.ScreenLocked)
		h.o.AudioOutage(true)
		call := h.expect(closeCall(serviceA, 5), closeCall(serviceA, 6), audioCall(serviceA))[2]
		h.closed(serviceA, 5, closedExpired)
		h.closed(serviceA, 6, closedDismissed)
		h.reply(call, uint32(7))
		h.expect(closeCall(serviceA, 6)) // the box has another id now
		h.closed(serviceA, 5, closedByCall)
		h.closed(serviceA, 6, closedByCall)
		synctest.Wait()
		if n := h.logged("not sent again this outage"); n != 0 {
			t.Errorf("taken for dismissed; log:\n%s", h.log.String())
		}
		h.setOwner(serviceB)
		h.expect(audioCall(serviceB))
	})
}

// TestOSD18_GivenUpCallReachesTheNextService: a former service's close of the same id
// says nothing about the notification of the next one.
func TestOSD18_GivenUpCallReachesTheNextService(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.setOwner("")
		synctest.Wait()
		h.o.Show(appLevel(1))
		lost := h.expect(starting(levelCall(serviceA, 0, "App: 1 %", 1)))[0]
		h.setOwner(serviceA)
		h.closed(serviceA, 5, closedExpired)
		h.setOwner(serviceB)
		h.reply(lost, uint32(5))
		h.expect(closeCall(serviceB, 5))
	})
}

// TestDESK03_UnusedDisplay: without a call to OSD, nothing of it goes over the bus.
func TestDESK03_UnusedDisplay(t *testing.T) {
	b := New(slog.New(slog.DiscardHandler), "")
	if b.osdSession(newSignalQueue()) != nil {
		t.Error("the display runs although nobody uses it")
	}
}

// TestOSD25_ProblemOver: rule 8, with and without an answer.
func TestOSD25_ProblemOver(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.o.LEDFault(true)
		calls := h.expect(audioCall(serviceA), ledCall(serviceA))
		h.reply(calls[0], uint32(5))
		synctest.Wait()
		h.o.AudioOutage(false)
		h.o.LEDFault(false)
		h.expect(closeCall(serviceA, 5))
		h.reply(calls[1], uint32(6))
		h.expect(closeCall(serviceA, 6))
		h.o.AudioOutage(false)
		h.expect()
	})
}

// TestOSD17_Lock: rule 9. The box is closed, what waits is dropped, an open Notify is
// closed when its answer comes, and nothing is sent again.
func TestOSD17_Lock(t *testing.T) {
	for _, state := range []mixer.ScreenState{mixer.ScreenLocked, mixer.ScreenInactive, mixer.ScreenUnknown} {
		t.Run(string(state)+", shown", func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.AudioOutage(true)
				h.reply(h.expect(audioCall(serviceA))[0], uint32(4))
				h.o.Show(appLevel(1))
				h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
				synctest.Wait()
				h.o.SetScreen(state)
				h.expect(closeCall(serviceA, 5))
				h.o.Show(appLevel(2))
				h.reply(h.expect(levelCall(serviceA, 0, "Volume: 2 %", 2))[0], uint32(6))
				h.expect(closeCall(serviceA, 5)) // the box has another id now
				h.o.SetScreen(mixer.ScreenUnlocked)
				h.expect()
				h.o.Show(appLevel(3))
				h.expect(levelCall(serviceA, 6, "App: 3 %", 3))
			})
		})
		t.Run(string(state)+", open and waiting", func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.Show(appLevel(1))
				call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
				h.o.Show(appLevel(2))
				h.o.SetScreen(state)
				h.o.SetScreen(mixer.ScreenUnlocked)
				h.expect()
				h.reply(call, uint32(5))
				h.expect(closeCall(serviceA, 5))
				h.o.Show(appLevel(3))
				h.expect(levelCall(serviceA, 0, "App: 3 %", 3))
			})
		})
	}
	for _, step := range [][2]mixer.ScreenState{
		{mixer.ScreenUnknown, mixer.ScreenInactive}, {mixer.ScreenUnknown, mixer.ScreenLocked},
		{mixer.ScreenLocked, mixer.ScreenInactive}, {mixer.ScreenLocked, mixer.ScreenUnknown},
		{mixer.ScreenInactive, mixer.ScreenLocked}, {mixer.ScreenInactive, mixer.ScreenUnknown},
	} {
		t.Run(string(step[0])+" to "+string(step[1]), func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.SetScreen(step[0])
				h.o.Show(appLevel(1))
				h.reply(h.expect(levelCall(serviceA, 0, "Volume: 1 %", 1))[0], uint32(5))
				h.o.SetScreen(step[0])
				h.expect()
				h.o.SetScreen(step[1])
				h.expect(closeCall(serviceA, 5))
			})
		})
	}
	t.Run("unknown from the start", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.connect(t, serviceA)
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "Volume: 1 %", 1))[0], uint32(5))
			h.o.SetScreen(mixer.ScreenInactive)
			h.expect(closeCall(serviceA, 5))
		})
	})
	t.Run("Apptrol's close overtakes the replacement", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 5))
			h.closed(serviceA, 5, closedByCall) // the old content, as there is no answer yet
			h.reply(call, uint32(5))            // and now the new one
			h.expect(closeCall(serviceA, 5))
		})
	})
	t.Run("a replacement left the old one beside it", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			h.reply(h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0], uint32(6))
			h.expect(closeCall(serviceA, 5))
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 6))
		})
	})
	t.Run("a replacement is open", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 5)) // at once; the service can take it before the replacement
			h.o.Show(appLevel(3))
			h.expect()
			h.reply(call, uint32(5)) // so it can show the name again as 5
			h.expect(closeCall(serviceA, 5), levelCall(serviceA, 0, "Volume: 3 %", 3))
		})
	})
	t.Run("a replacement got another id", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 5))
			h.reply(call, uint32(6)) // 5 had expired on the way
			h.expect(closeCall(serviceA, 6), closeCall(serviceA, 5))
		})
	})
	t.Run("the replaced one expired on the way", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.closed(serviceA, 5, closedExpired)
			h.reply(call, uint32(5)) // KDE shows it again as 5
			synctest.Wait()
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 5))
		})
	})
}

// TestOSD15_MicrophoneLive: rule 10. A false "muted" is closed, whichever microphone it
// is about, and no text calls one live because of that.
func TestOSD15_MicrophoneLive(t *testing.T) {
	shown := func(h *osdHarness) {
		h.o.Show(micMuted())
		h.reply(h.expect(textCall(serviceA, 0, "Mic: muted"))[0], uint32(5))
		synctest.Wait()
	}
	// replacing has "muted" on screen, and a Notify open that replaces it.
	replacing := func(h *osdHarness) *dbus.Message {
		shown(h)
		h.o.Show(appLevel(1))
		return h.expect(levelCall(serviceA, 5, "App: 1 %", 1))[0]
	}
	second := OSDFeedback{Target: "Mic 2", Event: OSDMute, Named: "Mic 2: muted", Generic: "muted", Muted: true}
	for name, test := range map[string]func(h *osdHarness){
		"shown": func(h *osdHarness) {
			shown(h)
			h.o.WithdrawMute("Mic")
			h.o.WithdrawMute("Mic")
			h.expect(closeCall(serviceA, 5))
			h.o.Show(appLevel(1))
			h.expect(levelCall(serviceA, 0, "App: 1 %", 1))
		},
		"another microphone": func(h *osdHarness) {
			shown(h)
			h.o.WithdrawMute("Mic 2")
			h.expect()
		},
		"open": func(h *osdHarness) {
			h.o.Show(micMuted())
			call := h.expect(textCall(serviceA, 0, "Mic: muted"))[0]
			h.o.WithdrawMute("Mic")
			h.expect()
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
		},
		"open, then something else": func(h *osdHarness) {
			h.o.Show(micMuted())
			call := h.expect(textCall(serviceA, 0, "Mic: muted"))[0]
			h.o.WithdrawMute("Mic")
			h.o.Show(appLevel(1))
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5), levelCall(serviceA, 0, "App: 1 %", 1))
		},
		"open, then closed": func(h *osdHarness) {
			h.o.Show(micMuted())
			call := h.expect(textCall(serviceA, 0, "Mic: muted"))[0]
			h.o.WithdrawMute("Mic")
			h.closed(serviceA, 5, closedDismissed)
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5)) // the close may be about something before it
		},
		"waiting": func(h *osdHarness) {
			h.o.Show(appLevel(1))
			call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
			h.o.Show(micMuted())
			h.o.WithdrawMute("Mic")
			h.reply(call, uint32(5))
			h.expect()
		},
		"already replaced": func(h *osdHarness) {
			call := replacing(h)
			h.o.WithdrawMute("Mic")
			h.expect()
			h.reply(call, uint32(5))
			h.expect()
			h.o.Show(appLevel(2))
			h.fail(h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0], "org.example.Error")
			h.expect() // the volume is still there, and it is true
		},
		"the replacement failed": func(h *osdHarness) {
			call := replacing(h)
			h.o.WithdrawMute("Mic")
			h.fail(call, "org.example.Error")
			h.expect(closeCall(serviceA, 5))
		},
		"the replacement failed, and something else waits": func(h *osdHarness) {
			call := replacing(h)
			h.o.WithdrawMute("Mic")
			h.o.Show(appLevel(2))
			h.fail(call, "org.example.Error")
			h.expect(closeCall(serviceA, 5), levelCall(serviceA, 0, "App: 2 %", 2))
		},
		"live, quit, and the replacement fails": func(h *osdHarness) {
			call := replacing(h)
			h.o.WithdrawMute("Mic")
			h.o.Quit()
			h.expect(closeCall(serviceA, 5))
			h.fail(call, "org.example.Error")
			h.expect()
		},
		"feedback is off": func(h *osdHarness) {
			shown(h)
			h.o.SetEnabled(false)
			h.o.WithdrawMute("Mic")
			h.expect(closeCall(serviceA, 5))
		},
		"quitting": func(h *osdHarness) {
			h.o.Show(micMuted())
			call := h.expect(textCall(serviceA, 0, "Mic: muted"))[0]
			h.o.Quit()
			h.o.WithdrawMute("Mic")
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
		},
		"muted again": func(h *osdHarness) {
			call := replacing(h)
			h.o.WithdrawMute("Mic")
			h.o.Show(micMuted())
			h.reply(call, uint32(5))
			h.expect(textCall(serviceA, 5, "Mic: muted"))
		},
		"two microphones, the shown one is live": func(h *osdHarness) {
			shown(h)
			h.o.Show(second)
			call := h.expect(textCall(serviceA, 5, "Mic 2: muted"))[0]
			h.o.WithdrawMute("Mic")
			h.reply(call, uint32(5))
			h.expect() // the second one is muted
		},
		"two microphones, the shown one is live, the other fails": func(h *osdHarness) {
			shown(h)
			h.o.Show(second)
			call := h.expect(textCall(serviceA, 5, "Mic 2: muted"))[0]
			h.o.WithdrawMute("Mic")
			h.fail(call, "org.example.Error")
			h.expect(closeCall(serviceA, 5))
		},
		"two microphones, the open one is live": func(h *osdHarness) {
			shown(h)
			h.o.Show(second)
			call := h.expect(textCall(serviceA, 5, "Mic 2: muted"))[0]
			h.o.WithdrawMute("Mic 2")
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
		},
		"two microphones, the open one is live and fails": func(h *osdHarness) {
			shown(h)
			h.o.Show(second)
			call := h.expect(textCall(serviceA, 5, "Mic 2: muted"))[0]
			h.o.WithdrawMute("Mic 2")
			h.fail(call, "org.example.Error")
			h.expect() // the first one is still muted
		},
		"two microphones, both are live": func(h *osdHarness) {
			shown(h)
			h.o.Show(second)
			call := h.expect(textCall(serviceA, 5, "Mic 2: muted"))[0]
			h.o.WithdrawMute("Mic")
			h.o.WithdrawMute("Mic 2")
			h.fail(call, "org.example.Error")
			h.expect(closeCall(serviceA, 5))
		},
	} {
		t.Run(name, func(t *testing.T) { osdTest(t, func(_ *testing.T, h *osdHarness) { test(h) }) })
	}
}

// TestOSD05_SwitchedOff: rule 11.
func TestOSD05_SwitchedOff(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.Show(appLevel(1))
		call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
		h.o.Show(appLevel(2))
		h.o.SetEnabled(false)
		h.o.Show(appLevel(3))
		h.reply(call, uint32(5))
		h.expect()
		h.o.AudioOutage(true)
		h.o.LEDFault(true)
		h.expect(audioCall(serviceA), ledCall(serviceA))
		h.o.SetEnabled(true)
		h.expect()
		h.o.Show(appLevel(4))
		h.expect(levelCall(serviceA, 5, "App: 4 %", 4))
	})
}

// TestOSD05_ReloadDropsWhatWaits: a reload that leaves the display on drops the feedback
// that was not sent yet, also what a launcher did (ADR 0052, accepted limits).
func TestOSD05_ReloadDropsWhatWaits(t *testing.T) {
	for name, waits := range map[string]OSDFeedback{
		"a level":    appLevel(2),
		"a launcher": {Event: OSDLauncher, Named: "Starting App", Generic: "Launcher started"},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.Show(appLevel(1))
				call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
				h.o.Show(waits)
				h.o.SetEnabled(true)
				h.reply(call, uint32(5))
				h.expect()
			})
		})
	}
}

// TestOSD31_RejectedMicrophone: shown once more at most once per fault, and only when
// the earlier one was shown and is gone.
func TestOSD31_RejectedMicrophone(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.MicOpenRejected() // no fault is due
		h.o.LEDFault(true)
		call := h.expect(ledCall(serviceA))[0]
		h.o.MicOpenRejected() // not answered
		h.fail(call, "org.example.Error")
		synctest.Wait()
		h.o.MicOpenRejected() // never shown
		h.expect()
		time.Sleep(osdWarningRetry)
		h.reply(h.expect(ledCall(serviceA))[0], uint32(5))
		synctest.Wait()
		h.o.MicOpenRejected() // still visible
		h.expect()
		h.closed(serviceA, 5, closedExpired)
		h.setOwner(serviceB)
		h.expect() // gone, and it stays away until the next rejected open
		h.o.MicOpenRejected()
		h.fail(h.expect(ledCall(serviceB))[0], "org.example.Error")
		time.Sleep(osdWarningRetry)
		call = h.expect(ledCall(serviceB))[0]
		h.closed(serviceB, 6, closedExpired)
		h.reply(call, uint32(6))
		synctest.Wait()
		h.o.MicOpenRejected() // the second time
		h.expect()
		h.o.LEDFault(false)
		h.o.MicOpenRejected()
		h.o.LEDFault(true)
		h.reply(h.expect(ledCall(serviceB))[0], uint32(7))
		h.closed(serviceB, 7, closedExpired)
		synctest.Wait()
		h.o.MicOpenRejected()
		h.expect(ledCall(serviceB))
	})
}

// TestOSD28_Quit: rule 12.
func TestOSD28_Quit(t *testing.T) {
	const limit = 200 * time.Millisecond // not osdQuitWait, so that a change of that is seen
	quit := func(t *testing.T, h *osdHarness, want time.Duration) {
		t.Helper()
		begin := time.Now()
		h.o.Quit()
		if took := time.Since(begin); took != want {
			t.Errorf("Quit took %v, want %v", took, want)
		}
	}
	// silence checks that nothing but closes comes after Quit.
	silence := func(h *osdHarness, want ...osdSeen) {
		h.t.Helper()
		h.o.Show(appLevel(9))
		h.o.AudioOutage(true)
		h.o.LEDFault(true)
		h.o.MicOpenRejected()
		h.problems(noConfig(9))
		time.Sleep(time.Hour)
		h.expect(want...)
	}
	for name, test := range map[string]func(t *testing.T, h *osdHarness){
		"all four shown": func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			h.o.LEDFault(true)
			calls := h.expect(audioCall(serviceA), ledCall(serviceA))
			h.reply(calls[0], uint32(5))
			h.reply(calls[1], uint32(6))
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(7))
			h.problems(missing, rejected(1))
			h.answer(0, missingText, 8)
			quit(t, h, 0)
			silence(h, closeCall(serviceA, 7), closeCall(serviceA, 5), closeCall(serviceA, 6), closeCall(serviceA, 8))
		},
		"a problem answered in time": func(t *testing.T, h *osdHarness) {
			h.problems(missing)
			call := h.expect(textCall(serviceA, 0, missingText))[0]
			h.problems(noConfig(1), missing)
			go func() { time.Sleep(50 * time.Millisecond); h.reply(call, uint32(5)) }()
			quit(t, h, 50*time.Millisecond)
			silence(h, closeCall(serviceA, 5))
		},
		"answered in time": func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			call := h.expect(audioCall(serviceA))[0]
			go func() { time.Sleep(50 * time.Millisecond); h.reply(call, uint32(5)) }()
			quit(t, h, 50*time.Millisecond)
			silence(h, closeCall(serviceA, 5))
		},
		"feedback answered in time": func(t *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
			go func() { time.Sleep(50 * time.Millisecond); h.reply(call, uint32(5)) }()
			quit(t, h, 50*time.Millisecond)
			silence(h, closeCall(serviceA, 5))
		},
		"feedback fails in time": func(t *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			go func() { time.Sleep(50 * time.Millisecond); h.fail(call, "org.example.Error") }()
			quit(t, h, 50*time.Millisecond)
			silence(h, closeCall(serviceA, 5))
		},
		"silent bus": func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			h.o.Show(appLevel(1))
			calls := h.expect(audioCall(serviceA), levelCall(serviceA, 0, "App: 1 %", 1))
			h.o.Show(appLevel(2))
			quit(t, h, limit)
			silence(h)
			h.reply(calls[1], uint32(4))
			h.expect(closeCall(serviceA, 4))
			h.reply(calls[0], uint32(5))
			h.expect(closeCall(serviceA, 5))
			quit(t, h, 0) // again
		},
		"chosen, but not sent": func(t *testing.T, h *osdHarness) {
			h.between(func() { h.o.Show(appLevel(1)) }, func() { quit(t, h, limit) })
			silence(h)
		},
		"a warning chosen, but not sent": func(t *testing.T, h *osdHarness) {
			h.between(func() { h.o.AudioOutage(true) }, func() { quit(t, h, limit) })
			silence(h)
		},
		"a write hangs": func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			resume := h.stall(func() { h.o.Show(appLevel(1)); synctest.Wait(); h.o.Show(appLevel(2)) })
			quit(t, h, limit)
			resume()
			silence(h, levelCall(serviceA, 0, "App: 1 %", 1), closeCall(serviceA, 5))
		},
		"the log hangs": func(t *testing.T, h *osdHarness) {
			held := make(chan struct{})
			h.log.hold(held)
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			h.o.Show(appLevel(1)) // still shown, and closed again at a lock
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(6))
			synctest.Wait()
			h.o.SetScreen(mixer.ScreenLocked)
			h.expect(closeCall(serviceA, 6))
			quit(t, h, 0)
			h.stop() // the end of Run waits for no log either
			<-h.stopped
			h.expect(closeCall(serviceA, 6), closeCall(serviceA, 5))
			h.log.hold(nil)
			close(held)
		},
		"the connection breaks": func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			h.expect(audioCall(serviceA))
			go func() { time.Sleep(50 * time.Millisecond); _ = h.pipe.Close() }()
			quit(t, h, 50*time.Millisecond)
			h.disconnect()
			h.connect(t, serviceA)
			silence(h)
		},
		"a given-up call answered in time": func(t *testing.T, h *osdHarness) {
			h.setOwner("")
			synctest.Wait()
			h.o.Show(appLevel(1))
			call := h.expect(starting(levelCall("", 0, "App: 1 %", 1)))[0]
			h.setOwner(serviceA)
			h.setOwner(serviceB) // it is the one that got the call
			synctest.Wait()
			go func() { time.Sleep(50 * time.Millisecond); h.reply(call, uint32(5)) }()
			quit(t, h, 50*time.Millisecond)
			silence(h, closeCall(serviceB, 5))
		},
		"a given-up call that failed": func(t *testing.T, h *osdHarness) {
			h.setOwner("")
			synctest.Wait()
			h.o.Show(appLevel(1))
			call := h.expect(starting(levelCall("", 0, "App: 1 %", 1)))[0]
			h.setOwner(serviceA)
			h.setOwner(serviceB)
			h.fail(call, "org.freedesktop.DBus.Error.NoReply") // the former one had got it
			synctest.Wait()
			quit(t, h, 0)
			silence(h)
		},
		"a given-up call to a former service": func(t *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.expect(levelCall(serviceA, 0, "App: 1 %", 1))
			h.setOwner(serviceB)
			synctest.Wait()
			quit(t, h, 0) // the present one cannot have got it
			silence(h)
		},
		"no connection": func(t *testing.T, h *osdHarness) {
			h.disconnect()
			h.o.AudioOutage(true)
			quit(t, h, 0)
			h.connect(t, serviceA)
			silence(h)
		},
	} {
		t.Run(name, func(t *testing.T) { osdTest(t, test) })
	}
}

// TestOSD17_BetweenChoosingAndCalling: what comes after the choice of a command, but
// before its call, still counts.
func TestOSD17_BetweenChoosingAndCalling(t *testing.T) {
	for name, test := range map[string]func(h *osdHarness){
		"lock": func(h *osdHarness) {
			h.between(func() { h.o.Show(appLevel(1)) }, func() { h.o.SetScreen(mixer.ScreenLocked) })
			h.expect()
		},
		"lock and new feedback": func(h *osdHarness) {
			h.between(func() { h.o.Show(appLevel(1)) }, func() { h.o.SetScreen(mixer.ScreenLocked); h.o.Show(appLevel(2)) })
			h.expect(levelCall(serviceA, 0, "Volume: 2 %", 2))
		},
		"live": func(h *osdHarness) {
			h.between(func() { h.o.Show(micMuted()) }, func() { h.o.WithdrawMute("Mic") })
			h.expect()
		},
		"off": func(h *osdHarness) {
			h.between(func() { h.o.Show(appLevel(1)) }, func() { h.o.SetEnabled(false) })
			h.expect()
		},
		"the outage ends": func(h *osdHarness) {
			h.between(func() { h.o.AudioOutage(true) }, func() { h.o.AudioOutage(false) })
			h.expect()
		},
		"another service": func(h *osdHarness) {
			h.between(func() { h.o.AudioOutage(true) }, func() { h.setOwner(serviceB) })
			h.expect(audioCall(serviceB))
		},
		"the replaced one closes": func(h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.between(func() { h.o.Show(appLevel(2)) }, func() { h.closed(serviceA, 5, closedExpired) })
			h.expect(levelCall(serviceA, 0, "App: 2 %", 2))
		},
		"the one to close closes": func(h *osdHarness) {
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			synctest.Wait()
			h.between(func() { h.o.AudioOutage(false) }, func() { h.closed(serviceA, 5, closedDismissed) })
			h.expect()
		},
	} {
		t.Run(name, func(t *testing.T) { osdTest(t, func(_ *testing.T, h *osdHarness) { test(h) }) })
	}
}

// TestOSD28_StalledWrite: while a write hangs, reports return at once, and nothing that
// the bus sends is lost, however much it is.
func TestOSD28_StalledWrite(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
		h.o.LEDFault(true)
		led := h.expect(ledCall(serviceA))[0]
		resume := h.stall(func() { h.o.Show(appLevel(1)) })
		begin := time.Now()
		h.closed(serviceA, 5, closedDismissed)
		h.reply(led, uint32(6))
		for i := range uint32(1000) {
			h.closed(serviceA, 100+i, closedExpired)
			h.o.Show(appLevel(int(i % 100)))
		}
		h.setOwner(serviceB)
		synctest.Wait()
		h.o.SetScreen(mixer.ScreenLocked)
		if took := time.Since(begin); took != 0 {
			t.Errorf("reports took %v", took)
		}
		h.o.mu.Lock()
		if n := len(h.o.state.records); n > 10 {
			t.Errorf("%d log records wait", n)
		}
		h.o.mu.Unlock()
		resume()
		// Only the LED warning comes back on B: the audio warning was closed.
		h.expect(levelCall(serviceA, 0, "App: 1 %", 1), ledCall(serviceB))
	})
}

// TestOSD18_StrangersAndWrongTypes: only the service's own signals count, and only with
// the specification's types.
func TestOSD18_StrangersAndWrongTypes(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
		h.closed(serviceB, 5, closedDismissed)
		h.closed("", 5, closedDismissed)
		name := notificationsName + ".NotificationClosed"
		for _, sig := range []*dbus.Signal{
			{Sender: serviceA, Path: "/other", Name: name, Body: []any{uint32(5), uint32(2)}},
			{Sender: serviceA, Path: notificationsPath, Name: name, Body: []any{uint32(5)}},
			{Sender: serviceA, Path: notificationsPath, Name: name, Body: []any{int32(5), uint32(2)}},
			{Sender: serviceA, Path: notificationsPath, Name: name, Body: []any{uint32(5), "2"}},
			{Sender: serviceB, Path: "/org/freedesktop/DBus", Name: busName + ".NameOwnerChanged", Body: []any{notificationsName, serviceA, serviceB}},
			{Sender: busName, Path: "/org/freedesktop/DBus", Name: busName + ".NameOwnerChanged", Body: []any{notificationsName, serviceA, uint32(1)}},
			{Sender: busName, Path: "/org/freedesktop/DBus", Name: busName + ".NameOwnerChanged", Body: []any{"org.example.Other", serviceA, serviceB}},
		} {
			h.signal(sig)
		}
		h.expect()
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5)) // still known, and still A's
	})
}

// TestOSD18_FormerService: an answer from a service that has lost the name is
// discarded, also when the answer comes right after the change, or the name comes back.
func TestOSD18_FormerService(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		h.setOwner(serviceB)
		h.replyFrom(serviceA, call, uint32(5))
		h.expect(audioCall(serviceB)) // sent before the name goes back
		h.setOwner(serviceA)
		h.expect(audioCall(serviceA))
		h.o.AudioOutage(false)
		h.closed(serviceA, 5, closedExpired)
		h.expect()
	})
}

// TestOSD18_AnswerToAGivenUpCall: a call that was given up when the service changed is
// answered by the one that is there now. Its notification is closed, as the box has
// started again.
func TestOSD18_AnswerToAGivenUpCall(t *testing.T) {
	t.Run("the name comes back", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			call := h.expect(audioCall(serviceA))[0]
			h.setOwner("")
			time.Sleep(osdWarningRetry)
			again := h.expect(starting(audioCall("")))[0]
			h.setOwner(serviceA)
			h.replyFrom(serviceA, call, uint32(5))
			h.expect(closeCall(serviceA, 5))
			h.replyFrom(serviceA, again, uint32(6))
			h.o.AudioOutage(false)
			h.expect(closeCall(serviceA, 6))
		})
	})
	t.Run("the next service answers a call to the former one", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
			h.setOwner(serviceB)
			h.replyFrom(serviceB, call, uint32(5))
			h.expect() // B was never asked, so its 5 is another program's
			h.setOwner(serviceA)
			h.replyFrom(serviceA, call, uint32(5))
			h.expect(closeCall(serviceA, 5)) // the real answer still counts
		})
	})
	t.Run("the second service got the call", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.connect(t, "")
			h.o.AudioOutage(true)
			call := h.expect(starting(audioCall("")))[0]
			h.setOwner(serviceA)
			h.setOwner(serviceB)
			second := h.expect(audioCall(serviceB))[0]
			h.replyFrom(serviceB, call, uint32(1))
			h.expect(closeCall(serviceB, 1))
			h.replyFrom(serviceB, second, uint32(2))
			h.expect()
		})
	})
}

// TestOSD18_ForeignAnswers: an answer from a stranger changes nothing, and the genuine
// one still counts after it.
func TestOSD18_ForeignAnswers(t *testing.T) {
	foreign := func(h *osdHarness, call *dbus.Message) {
		h.replyFrom(stranger, call, uint32(9))
		h.replyFrom("", call, uint32(9))
		h.replyFrom(busName, call, uint32(9)) // the bus sends only errors for the service
		h.failFrom(stranger, call, noneErr)
		h.failFrom("", call, noneErr)
		synctest.Wait()
	}
	t.Run("Notify", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
			foreign(h, call)
			h.o.Show(appLevel(2))
			h.o.SetScreen(mixer.ScreenLocked)
			time.Sleep(osdWarningRetry)
			h.expect() // still open
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
		})
	})
	t.Run("Notify that starts the service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.connect(t, "")
			h.o.AudioOutage(true)
			call := h.expect(starting(audioCall("")))[0]
			foreign(h, call)
			h.setOwner(serviceA)
			foreign(h, call)
			h.reply(call, uint32(5))
			synctest.Wait()
			h.o.AudioOutage(false)
			h.expect(closeCall(serviceA, 5))
		})
	})
	t.Run("a call that was given up", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
			h.setOwner("")
			h.setOwner(serviceA)
			foreign(h, call)
			h.expect()
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
		})
	})
	t.Run("CloseNotification", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(5))
			h.o.Show(appLevel(2))
			call := h.expect(levelCall(serviceA, 5, "App: 2 %", 2))[0]
			h.o.SetScreen(mixer.ScreenLocked)
			own := h.expect(closeCall(serviceA, 5))[0]
			foreign(h, own)
			h.reply(own) // nobody asked for it
			h.fail(own, "org.example.Error")
			h.closed(serviceA, 5, closedByCall)
			h.reply(call, uint32(5))
			h.expect(closeCall(serviceA, 5))
		})
	})
	t.Run("finding the service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.o.AudioOutage(true)
			h.connect(t, serviceA, func(b *osdBus) { b.silent = true })
			for _, msg := range h.kept {
				h.replyFrom(stranger, msg, stranger)
				h.failFrom(stranger, msg, noOwner)
			}
			h.expect()
			for _, msg := range h.kept {
				h.answerAsBus(msg)
			}
			h.expect(audioCall(serviceA))
		})
	})
}

// TestOSD18_ErrorsFromTheBus: the bus answers for a service that cannot, and that
// counts like the service's own error.
func TestOSD18_ErrorsFromTheBus(t *testing.T) {
	for _, from := range []string{busName, serviceA} {
		t.Run(from, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.Show(appLevel(1))
				call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
				h.o.Show(appLevel(2))
				h.failFrom(from, call, "org.freedesktop.DBus.Error.NoReply")
				h.expect(levelCall(serviceA, 0, "App: 2 %", 2))
			})
		})
	}
}

// TestOSD26_ServiceGoes: a service that crashes on a warning, and is started by the next
// one, is not started again and again. Whatever state the warning was in, it waits from
// the moment that the service goes, and only a service that appears ends that wait.
func TestOSD26_ServiceGoes(t *testing.T) {
	const almost = osdWarningRetry - time.Second
	// waits checks that the warning waits 30 s from now, and returns the call after that.
	waits := func(h *osdHarness) *dbus.Message {
		h.t.Helper()
		h.expect()
		time.Sleep(almost)
		h.expect()
		time.Sleep(time.Second)
		return h.expect(starting(audioCall("")))[0]
	}
	for name, before := range map[string]func(h *osdHarness, call *dbus.Message){
		"open":    func(*osdHarness, *dbus.Message) {},
		"visible": func(h *osdHarness, call *dbus.Message) { h.reply(call, uint32(5)) },
		"after an error": func(h *osdHarness, call *dbus.Message) {
			h.fail(call, "org.example.Error")
			time.Sleep(almost)
		},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.AudioOutage(true)
				before(h, h.expect(audioCall(serviceA))[0])
				h.setOwner("")
				for range 3 {
					call := waits(h)
					h.setOwner(serviceB) // started by the call
					h.expect()
					h.fail(call, "org.example.Error")
					h.setOwner("")
				}
				time.Sleep(time.Second)
				h.setOwner(serviceA)
				h.expect(audioCall(serviceA))
			})
		})
	}
	t.Run("feedback does not wait", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(appLevel(1))
			h.expect(levelCall(serviceA, 0, "App: 1 %", 1))
			h.o.Show(appLevel(2))
			h.setOwner("")
			h.expect(starting(levelCall("", 0, "App: 2 %", 2)))
		})
	})
	t.Run("a rejected microphone does not wait", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.LEDFault(true)
			h.reply(h.expect(ledCall(serviceA))[0], uint32(5))
			h.closed(serviceA, 5, closedExpired)
			h.setOwner("")
			synctest.Wait()
			h.o.MicOpenRejected() // the warning was not wanted when the service went
			h.expect(starting(ledCall("")))
		})
	})
	t.Run("with the bus", func(t *testing.T) {
		osdTest(t, func(t *testing.T, h *osdHarness) {
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			h.disconnect()
			time.Sleep(10 * time.Second)
			h.connect(t, "")
			h.expect()
			time.Sleep(almost - 10*time.Second)
			h.expect() // the wait counts from the loss, not from the new bus
			time.Sleep(time.Second)
			h.expect(starting(audioCall("")))
			h.disconnect()
			h.connect(t, serviceA)
			h.expect(audioCall(serviceA))
		})
	})
	t.Run("a bus that never said who the service is", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.o.AudioOutage(true)
			h.connect(t, "", func(b *osdBus) { b.silent = true })
			h.disconnect()
			h.connect(t, "")
			h.expect(starting(audioCall(""))) // nothing was sent before, so nothing waits
		})
	})
}

// TestOSD23_DismissedBeforeANewService: the answer, the user's close and a new service all arrive before the session looks.
func TestOSD23_DismissedBeforeANewService(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		h.between(func() { h.o.Show(appLevel(1)) }, func() {
			h.reply(call, uint32(5))
			h.closed(serviceA, 5, closedDismissed)
			h.setOwner(serviceB)
		})
		h.expect(levelCall(serviceB, 0, "App: 1 %", 1))
	})
}

// TestOSD23_DismissedBeforeTheConnectionEnds: what had arrived still counts.
func TestOSD23_DismissedBeforeTheConnectionEnds(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		// The session cannot look at the answer before the connection is gone.
		h.between(func() { h.o.Show(appLevel(1)) }, func() {
			h.closed(serviceA, 5, closedDismissed)
			h.reply(call, uint32(5))
			synctest.Wait()
			_ = h.pipe.Close()
		})
		h.disconnect()
		h.connect(t, serviceA)
		h.expect()
	})
}

// TestOSD18_FindingTheService: changes around the answer to GetNameOwner, a bus that
// answers late, and one that refuses.
func TestOSD18_FindingTheService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newOSDHarness(t)
		h.o.AudioOutage(true)
		h.connect(t, serviceB, func(b *osdBus) {
			b.before = []*dbus.Signal{ownerSignal(notificationsName, "", serviceA), ownerSignal(notificationsName, serviceA, serviceB)}
		})
		h.expect(audioCall(serviceB))
		h.disconnect()

		h.connect(t, serviceA, func(b *osdBus) { b.silent = true })
		h.o.Show(appLevel(1)) // nobody knows yet whether there is anybody
		for i := range uint32(1000) {
			h.closed(serviceA, i, closedExpired)
		}
		time.Sleep(time.Hour)
		h.expect()
		if n := h.asked["GetNameOwner"]; n != 1 {
			t.Errorf("asked %d times", n)
		}
		h.set(func() { h.silent = false })
		for _, msg := range h.kept {
			h.answerAsBus(msg)
		}
		h.expect(audioCall(serviceA))
		h.disconnect()

		h.connect(t, serviceA, func(b *osdBus) { b.refuse = 1 })
		time.Sleep(osdFindRetry - time.Second)
		h.expect()
		time.Sleep(time.Second)
		h.expect(audioCall(serviceA))
		if n := h.logged("notification service not known"); n != 1 {
			t.Errorf("%d records, want 1", n)
		}
		if n := h.asked["AddMatch"]; n != len(osdMatches) {
			t.Errorf("subscribed %d times, want once to each of %d", n, len(osdMatches))
		}
	})
}

// TestOSD18_WaitingForTheBus: while the bus is silent at the second try, the session
// sleeps, although the time for that try has come.
func TestOSD18_WaitingForTheBus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newOSDHarness(t)
		h.connect(t, serviceA, func(b *osdBus) { b.refuse = 1 })
		h.set(func() { h.silent = true })
		time.Sleep(osdFindRetry)
		synctest.Wait() // would never return if the session kept waking up
		if _, _, wait := h.o.session.choose(); !wait.IsZero() {
			t.Errorf("wakes up at %v, want only for an answer", wait)
		}
	})
}

// TestOSD27_WithoutABus: reports before Run and between connections wait for nobody.
// Problems are shown once there is a bus; feedback is old news by then.
func TestOSD27_WithoutABus(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newOSDHarness(t)
		h.o.SetScreen(mixer.ScreenUnlocked)
		h.o.Show(appLevel(1))
		h.o.AudioOutage(true)
		h.o.AudioOutage(false)
		h.o.LEDFault(true)
		h.connect(t, serviceA)
		h.expect(ledCall(serviceA))
		h.disconnect()
		h.o.Show(appLevel(2))
		h.connect(t, serviceA)
		h.expect(ledCall(serviceA))
	})
}

// TestOSD19_NoAnswerIsLoggedInTime: also while the session hangs in a write, and with a
// service that is gone before the write ends.
func TestOSD19_NoAnswerIsLoggedInTime(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.expect(audioCall(serviceA))
		resume := h.stall(func() { h.o.Show(appLevel(1)) })
		time.Sleep(callTimeout)
		check := func() {
			synctest.Wait()
			for _, event := range []string{"problem", "volume"} {
				if n := h.logged("notification not sent", "no answer in time", "apptrol.osd.event="+event); n != 1 {
					t.Errorf("%s: %d records, want 1; log:\n%s", event, n, h.log.String())
				}
			}
		}
		check()
		h.setOwner("")
		resume()
		check()
	})
}

// TestOSD30_RecordsNameTheControl: each record names the control and the button of what
// this Notify carried, also when something newer was reported meanwhile. The warnings
// have neither (LOG-14).
func TestOSD30_RecordsNameTheControl(t *testing.T) {
	const (
		first = " apptrol.layout=default apptrol.control=slider1 apptrol.app.id=a1 apptrol.app.name=One apptrol.app.type=app apptrol.button=M1 "
		// A slider has no button.
		second = " apptrol.layout=default apptrol.control=slider2 apptrol.app.id=a2 apptrol.app.name=Two apptrol.app.type=output apptrol.osd.event="
	)
	one, two := appLevel(1), appLevel(1) // the same on screen
	one.About = OSDAbout{Layout: "default", Control: "slider1", AppID: "a1", AppName: "One", AppType: "app", Button: "M1"}
	two.About = OSDAbout{Layout: "default", Control: "slider2", AppID: "a2", AppName: "Two", AppType: "output"}
	// record checks that of all records with msg the last is about what is wanted.
	record := func(h *osdHarness, msg, about string, count int) {
		h.t.Helper()
		synctest.Wait()
		if h.logged(msg) != count || h.logged(msg, about) != 1 {
			h.t.Errorf("want %d records %q, one with%s; log:\n%s", count, msg, about, h.log.String())
		}
	}
	for name, test := range map[string]func(h *osdHarness, call *dbus.Message){
		"sent": func(h *osdHarness, call *dbus.Message) {
			h.reply(call, uint32(5))
			record(h, "on-screen event sent", first, 1)
			h.reply(h.expect(levelCall(serviceA, 5, "App: 1 %", 1))[0], uint32(5))
			record(h, "on-screen event sent", second, 2)
		},
		"failed": func(h *osdHarness, call *dbus.Message) {
			h.fail(call, "org.example.Error")
			record(h, "notification not sent", first, 1)
			h.fail(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], "org.example.Error")
			record(h, "notification not sent", second, 2)
		},
		"no answer": func(h *osdHarness, _ *dbus.Message) {
			time.Sleep(callTimeout)
			record(h, "no answer in time", first, 1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.o.Show(one)
				call := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0]
				h.o.Show(two)
				test(h, call)
			})
		})
	}
	t.Run("no service", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.connect(t, "")
			h.o.SetScreen(mixer.ScreenUnlocked)
			h.o.Show(one)
			call := h.expect(starting(levelCall("", 0, "App: 1 %", 1)))[0]
			h.o.Show(two)
			h.fail(call, noneErr)
			record(h, "no notification daemon", first, 1)
		})
	})
	t.Run("a warning", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.o.Show(one)
			h.received()
			h.o.AudioOutage(true)
			h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
			record(h, "on-screen event sent", "sent\" apptrol.component=desktop apptrol.osd.event=problem\n", 1)
		})
	})
}

// TestOSD30_CloseBeforeTheAnswer: such a close is logged once the answer tells whose it
// was.
func TestOSD30_CloseBeforeTheAnswer(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.LEDFault(true)
		call := h.expect(ledCall(serviceA))[0]
		h.closed(serviceA, 7, closedExpired) // another program's
		h.closed(serviceA, 5, closedDismissed)
		h.reply(call, uint32(5))
		synctest.Wait()
		if n := h.logged("notification closed", "apptrol.osd.notification_id=5", "close_reason=dismissed"); n != 1 || h.logged("notification closed") != 1 {
			t.Errorf("want one record, for 5; log:\n%s", h.log.String())
		}
	})
}

// TestOSD30_OwnClose: Apptrol withdraws what is shown, and the service's report of that
// is logged like any other.
func TestOSD30_OwnClose(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
		synctest.Wait()
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5))
		h.closed(serviceA, 5, closedByCall)
		h.closed(serviceA, 7, closedByCall) // another program's
		synctest.Wait()
		if h.logged("notification closed", "apptrol.osd.notification_id=5", "close_reason=closed") != 1 || h.logged("notification closed") != 1 {
			t.Errorf("want one record, for 5; log:\n%s", h.log.String())
		}
	})
}

// TestOSD28_SlowLog: while the log hangs, everything goes on, and only a bounded number
// of records waits. The rest is counted.
func TestOSD28_SlowLog(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		held := make(chan struct{})
		h.log.hold(held)
		for i := range 200 {
			h.o.Show(appLevel(1))
			h.reply(h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0], uint32(i+1))
			if i > 0 {
				h.expect(closeCall(serviceA, uint32(i))) // the box has another id now
			}
			synctest.Wait()
			h.closed(serviceA, uint32(i+1), closedExpired)
			synctest.Wait()
		}
		h.expect()
		h.o.mu.Lock()
		waiting := len(h.o.state.records)
		h.o.mu.Unlock()
		if waiting != maxRecords {
			t.Errorf("%d records wait, want %d", waiting, maxRecords)
		}
		h.log.hold(nil)
		close(held)
		synctest.Wait()
		written := h.logged("on-screen event sent") + h.logged("notification closed")
		if h.logged("level=WARN", "records dropped", fmt.Sprintf("apptrol.osd.dropped=%d", 400-written)) != 1 {
			t.Errorf("%d of 400 records written, and the rest not counted", written)
		}
	})
}

// TestOSD17_PreparedBeforeTheCheck: the texts are safe and short as soon as they are
// reported, so nothing slow stands between the last check and the call.
func TestOSD17_PreparedBeforeTheCheck(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		long := strings.Repeat("x\n", 1<<20)
		h.between(func() {
			h.o.Show(OSDFeedback{Target: "x", Event: OSDMenu, Named: long + "end", Generic: long})
		}, func() {
			h.o.mu.Lock()
			defer h.o.mu.Unlock()
			if text := h.o.state.boxes[feedbackBox].want.text; len(text) > maxText+len("…") || !strings.HasSuffix(text, "x x end") {
				t.Errorf("%d bytes are kept", len(text))
			}
		})
		h.received()
	})
}

// TestOSD19_ServiceNeverAnswers: neither calls nor their numbers pile up behind a
// service that comes and goes without an answer.
func TestOSD19_ServiceNeverAnswers(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.o.LEDFault(true)
		for i := range 500 {
			h.setOwner([]string{serviceB, serviceA}[i%2])
			synctest.Wait()
		}
		h.o.mu.Lock()
		defer h.o.mu.Unlock()
		if n := len(h.o.session.calls); n > 2*int(osdBoxes) {
			t.Errorf("%d calls kept", n)
		}
	})
}

// TestOSD19_Serials: after 2³² messages the numbers start again, but never with 0, nor
// with that of a Notify whose answer is still to come.
func TestOSD19_Serials(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		audio := h.expect(audioCall(serviceA))[0]
		h.o.mu.Lock()
		h.o.session.serial = audio.Serial() - 1
		h.o.mu.Unlock()
		h.o.LEDFault(true)
		led := h.expect(ledCall(serviceA))[0]
		if led.Serial() != audio.Serial()+1 {
			t.Errorf("the LED warning has number %d, the open audio warning %d", led.Serial(), audio.Serial())
		}
		h.reply(audio, uint32(5))
		synctest.Wait()
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5))

		h.o.mu.Lock()
		h.o.session.serial = 1<<32 - 1
		h.o.mu.Unlock()
		h.o.Show(appLevel(1))
		if n := h.expect(levelCall(serviceA, 0, "App: 1 %", 1))[0].Serial(); n != 1 {
			t.Errorf("number %d after the last one, want 1", n)
		}
	})
}

// TestOSD23_CloseBeforeAnswerClearsOldID: a NotificationClosed before Notify's
// answer clears the box's earlier id so a later warning does not close it twice.
func TestOSD23_CloseBeforeAnswerClearsOldID(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(5))
		synctest.Wait()
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5))

		h.o.AudioOutage(true)
		call := h.expect(audioCall(serviceA))[0]
		h.closed(serviceA, 6, closedDismissed)
		h.reply(call, uint32(6))
		h.expect(closeCall(serviceA, 5))

		h.o.AudioOutage(false)
		h.expect()
		h.o.AudioOutage(true)
		h.reply(h.expect(audioCall(serviceA))[0], uint32(7))
		h.expect() // 5 must not be closed a second time
	})
}

// TestOSD19_SessionEndsUnqueuedSendingCall: end() stops a call still held in
// s.sending, and outgoing() ends a call that the state no longer expects.
func TestOSD19_SessionEndsUnqueuedSendingCall(t *testing.T) {
	t.Run("end stops sending", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			o := newOSD(slog.New(slog.DiscardHandler))
			s := &osdSession{o: o, calls: map[uint32]*osdCall{}}
			ctx, cancel := context.WithCancel(context.Background())
			fired := false
			c := &osdCall{
				ctx:    ctx,
				cancel: cancel,
				late:   time.AfterFunc(callTimeout, func() { fired = true }),
			}
			s.sending = c
			s.end()
			if ctx.Err() == nil {
				t.Fatal("s.sending context was not canceled by end()")
			}
			time.Sleep(callTimeout + time.Second)
			synctest.Wait()
			if fired {
				t.Fatal("s.sending late timer was not stopped by end()")
			}
		})
	})
	t.Run("outgoing ends unexpected call", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			o := newOSD(slog.New(slog.DiscardHandler))
			s := &osdSession{o: o, calls: map[uint32]*osdCall{}}
			ctx, cancel := context.WithCancel(context.Background())
			fired := false
			msg := &dbus.Message{}
			c := &osdCall{
				msg:    msg,
				ctx:    ctx,
				cancel: cancel,
				notify: 99, // not expected by o.state
				late:   time.AfterFunc(callTimeout, func() { fired = true }),
			}
			s.sending = c
			s.outgoing(msg)
			if len(s.calls) != 0 {
				t.Fatalf("unexpected call stored in s.calls: %v", s.calls)
			}
			if ctx.Err() == nil {
				t.Fatal("unexpected call context was not canceled by outgoing()")
			}
			time.Sleep(callTimeout + time.Second)
			synctest.Wait()
			if fired {
				t.Fatal("unexpected call late timer was not stopped by outgoing()")
			}
		})
	})
	t.Run("find ends unsent calls on closed connection", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newOSDHarness(t)
			h.connect(t, serviceA)
			_ = h.conn.Close()
			<-h.stopped
			s := &osdSession{o: h.o, conn: h.conn, calls: map[uint32]*osdCall{}}
			s.find()
			if s.sending != nil {
				t.Fatal("find left an unsent call in s.sending after closed connection")
			}
			if len(s.calls) != 0 {
				t.Fatalf("find stored unsent calls: %v", s.calls)
			}
		})
	})
}

// TestOSD30_Records: the fixed texts. Neither a shown text nor anything that the
// service or the bus chose is logged.
func TestOSD30_Records(t *testing.T) {
	osdTest(t, func(t *testing.T, h *osdHarness) {
		for name, text := range map[string]string{
			noneErr: "the service is not running and cannot be started",
			"org.freedesktop.DBus.Error.AccessDenied":  "the bus does not allow the call",
			"org.freedesktop.DBus.Error.NoReply":       "no answer",
			"org.freedesktop.DBus.Error.UnknownMethod": "the service does not know the call",
			"org.example.Private":                      "other D-Bus error",
		} {
			h.o.Show(appLevel(1))
			h.fail(h.received()[0], name)
			synctest.Wait()
			if h.logged("level=DEBUG", "notification not sent", "apptrol.component=desktop", "apptrol.osd.event=volume",
				"error.type=notification_send_failed", text) != 1 {
				t.Errorf("no record for %s", name)
			}
		}
		h.o.Show(appLevel(40))
		h.reply(h.received()[0], uint32(5))
		h.closed(serviceA, 5, closedDismissed)
		synctest.Wait()
		if h.logged("on-screen event sent", "apptrol.osd.event=volume", "apptrol.osd.value=40") != 1 ||
			h.logged("notification closed", "apptrol.osd.notification_id=5", "apptrol.osd.close_reason=dismissed") != 1 {
			t.Error("records are missing")
		}
		for _, private := range []string{"private", "Private", "App"} {
			if strings.Contains(h.log.String(), private) {
				t.Errorf("the log has %q", private)
			}
		}
		if t.Failed() {
			t.Log(h.log.String())
		}
	})
}
