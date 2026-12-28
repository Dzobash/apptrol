package desktop

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// The rules of the notification that a rejected reload, no valid configuration and a
// missing controller share (ADR 0052, "a fourth box for the other problems").

// The problems as the service reports them: the most important first, and with the number
// of rejected reloads if each of those is to be shown.
var missing = OSDProblem{Text: missingText}

func noConfig(reload uint64) OSDProblem { return OSDProblem{Text: noConfigText, Reload: reload} }
func rejected(reload uint64) OSDProblem { return OSDProblem{Text: rejectedText, Reload: reload} }

func (h *osdHarness) problems(current ...OSDProblem) { h.o.Problems(current) }

// answer checks that text is sent in place of replaces, and answers with id.
func (h *osdHarness) answer(replaces uint32, text string, id uint32) {
	h.t.Helper()
	h.reply(h.expect(textCall(serviceA, replaces, text))[0], id)
	synctest.Wait()
}

// Rules 1 to 3: the most important problem is shown, in one notification that changes
// with it, and is closed with the last one.
func TestOSD20_OneNotificationForTheOtherProblems(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.problems(missing)
		h.answer(0, missingText, 5)
		h.problems(missing, rejected(1))
		h.expect() // less important
		h.problems(noConfig(1), missing)
		h.answer(5, noConfigText, 5)
		h.problems(missing, rejected(2))
		h.answer(5, missingText, 5)
		h.problems(rejected(2))
		h.answer(5, rejectedText, 5)
		h.problems()
		h.expect(closeCall(serviceA, 5))
		h.closed(serviceA, 5, closedByCall)
		time.Sleep(time.Hour)
		h.expect()
	})
}

// Rule 9: the other boxes are neither replaced nor closed by it.
func TestOSD20_TheOtherWarningsStaySeparate(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.o.AudioOutage(true)
		h.o.LEDFault(true)
		calls := h.expect(audioCall(serviceA), ledCall(serviceA))
		h.reply(calls[0], uint32(5))
		h.reply(calls[1], uint32(6))
		h.problems(missing)
		h.answer(0, missingText, 7)
		h.closed(serviceA, 7, closedDismissed)
		h.o.AudioOutage(false)
		h.expect(closeCall(serviceA, 5))
		h.problems(noConfig(0), missing)
		h.answer(0, noConfigText, 8)
		h.expect(closeCall(serviceA, 7)) // the box has another id now
		h.problems()
		h.expect(closeCall(serviceA, 8))
	})
}

// Rules 1 and 3: while a Notify is open, only the newest wanted problem is remembered.
func TestOSD27_ProblemsWhileANotifyIsOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		meanwhile [][]OSDProblem
		then      []osdSeen
	}{
		"another":               {[][]OSDProblem{{noConfig(0), missing}, {rejected(1)}}, []osdSeen{textCall(serviceA, 5, rejectedText)}},
		"the same once more":    {[][]OSDProblem{{noConfig(0), missing}, {missing}}, nil},
		"over":                  {[][]OSDProblem{{}}, []osdSeen{closeCall(serviceA, 5)}},
		"over, and a new one":   {[][]OSDProblem{{}, {missing}}, []osdSeen{textCall(serviceA, 5, missingText)}},
		"two rejected reloads":  {[][]OSDProblem{{rejected(1)}, {rejected(2)}}, []osdSeen{textCall(serviceA, 5, rejectedText)}},
		"rejected, less urgent": {[][]OSDProblem{{missing, rejected(1)}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.problems(missing)
				open := h.expect(textCall(serviceA, 0, missingText))[0]
				for _, current := range tc.meanwhile {
					h.problems(current...)
					time.Sleep(time.Minute)
					h.expect()
				}
				h.reply(open, uint32(5))
				h.expect(tc.then...)
			})
		})
	}
}

// Rule 4: what was closed or has expired stays away while that problem lasts. It does not
// hold back another problem, or a later one of the same kind.
func TestOSD25_AClosedProblemStaysAway(t *testing.T) {
	for _, reason := range []closeReason{closedExpired, closedDismissed, closedByCall, closedUndefined} {
		t.Run(fmt.Sprint(reason), func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.problems(noConfig(0), missing)
				h.answer(0, noConfigText, 5)
				h.closed(serviceA, 5, reason)
				h.answer(0, missingText, 6) // the next one
				h.expect(closeCall(serviceA, 5))
				h.closed(serviceA, 6, reason)
				time.Sleep(time.Hour)
				h.setOwner(serviceB)
				h.setOwner(serviceA)
				h.expect()
				h.problems(missing, rejected(1))
				h.answer(0, rejectedText, 7)
				h.problems(rejected(1))
				h.expect()
				h.problems(missing, rejected(1)) // unplugged again
				h.answer(7, missingText, 7)
				h.problems(rejected(1))
				h.answer(7, rejectedText, 7) // replaced by Apptrol, so not closed
			})
		})
	}
}

// Rule 4's exception: each rejected reload is shown, also with the text that is on screen
// or was closed, and without a valid configuration as that problem.
func TestOSD27_EachRejectedReloadIsShown(t *testing.T) {
	for text, problem := range map[string]func(uint64) OSDProblem{rejectedText: rejected, noConfigText: noConfig} {
		t.Run(text, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.problems(problem(1))
				h.answer(0, text, 5)
				h.problems(problem(2))
				h.answer(5, text, 5)
				h.closed(serviceA, 5, closedDismissed)
				h.problems(problem(2))
				h.expect()
				h.problems(problem(3))
				open := h.expect(textCall(serviceA, 0, text))[0]
				h.problems(problem(4))
				h.problems(problem(5))
				h.expect() // no second copy
				h.reply(open, uint32(6))
				h.expect(closeCall(serviceA, 5), textCall(serviceA, 6, text))
				h.problems(problem(5))
				time.Sleep(time.Hour)
				h.expect()
			})
		})
	}
}

// Rule 4: a close or an answer that is about an earlier rejected reload does not hold
// back the newer one.
func TestOSD23_ReportsAboutAnEarlierReload(t *testing.T) {
	for name, test := range map[string]func(h *osdHarness){
		"the first copy closes before the answer": func(h *osdHarness) {
			h.problems(rejected(1))
			h.answer(0, rejectedText, 5)
			h.problems(rejected(2))
			open := h.expect(textCall(serviceA, 5, rejectedText))[0]
			h.closed(serviceA, 5, closedDismissed)
			h.reply(open, uint32(6))
			h.expect(closeCall(serviceA, 5))
			h.setOwner(serviceB)
			h.expect(textCall(serviceB, 0, rejectedText)) // it was not closed
		},
		"the first copy closes before its answer": func(h *osdHarness) {
			h.problems(rejected(1))
			open := h.expect(textCall(serviceA, 0, rejectedText))[0]
			h.closed(serviceA, 5, closedDismissed)
			h.problems(rejected(2))
			h.reply(open, uint32(5))
			h.expect(textCall(serviceA, 0, rejectedText))
		},
		"the first copy closes as the reload is rejected": func(h *osdHarness) {
			h.problems(rejected(1))
			h.answer(0, rejectedText, 5)
			h.between(func() { h.problems(rejected(2)) }, func() { h.closed(serviceA, 5, closedExpired) })
			h.expect(textCall(serviceA, 0, rejectedText))
		},
		"the new copy closes before the answer": func(h *osdHarness) {
			h.problems(rejected(1))
			h.answer(0, rejectedText, 5)
			h.problems(rejected(2))
			open := h.expect(textCall(serviceA, 5, rejectedText))[0]
			h.closed(serviceA, 6, closedDismissed)
			h.reply(open, uint32(6))
			h.expect(closeCall(serviceA, 5)) // still there, beside the new one
			time.Sleep(time.Hour)
			h.setOwner(serviceB)
			h.expect()
		},
		"a late close of older content does not stop the final close": func(h *osdHarness) {
			h.problems(missing)
			h.answer(0, missingText, 5)
			h.problems(noConfig(1))
			h.answer(5, noConfigText, 5)
			h.closed(serviceA, 5, closedDismissed) // a close reported after the replacement's answer
			synctest.Wait()
			h.problems()
			h.expect(closeCall(serviceA, 5))
		},
		"a late own close does not dismiss a newer occurrence": func(h *osdHarness) {
			h.problems(missing)
			h.answer(0, missingText, 5)
			h.problems(noConfig(1))
			open := h.expect(textCall(serviceA, 5, noConfigText))[0]
			h.problems()
			h.expect(closeCall(serviceA, 5)) // Apptrol's own close
			h.problems(noConfig(2), missing)
			h.reply(open, uint32(5)) // replacement reuses id 5 after Close(5) overtook it
			open2 := h.expect(textCall(serviceA, 5, noConfigText))[0]
			h.reply(open2, uint32(5))
			h.closed(serviceA, 5, closedByCall) // late report of Apptrol's own close
			h.answer(0, noConfigText, 6)        // re-shown, not dismissed
			h.expect(closeCall(serviceA, 5))
			h.closed(serviceA, 6, closedByCall) // unasked close counts as dismissal (OSD-23)
			h.answer(0, missingText, 7)
			h.expect(closeCall(serviceA, 6))
			h.problems()
			h.expect(closeCall(serviceA, 7))
		},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) { test(h) })
		})
	}
}

// Rule 7: after an error answer 30 s pass, whatever begins meanwhile. Then only a problem
// that still lasts is sent.
func TestOSD26_AProblemWaitsAfterAnError(t *testing.T) {
	const almost = osdWarningRetry - time.Second
	for name, tc := range map[string]struct {
		meanwhile []OSDProblem
		then      []osdSeen
	}{
		"it lasts":             {[]OSDProblem{missing}, []osdSeen{textCall(serviceA, 0, missingText)}},
		"over":                 {nil, nil},
		"another":              {[]OSDProblem{noConfig(1)}, []osdSeen{textCall(serviceA, 0, noConfigText)}},
		"more, less important": {[]OSDProblem{missing, rejected(1)}, []osdSeen{textCall(serviceA, 0, missingText)}},
	} {
		t.Run(name, func(t *testing.T) {
			osdTest(t, func(_ *testing.T, h *osdHarness) {
				h.problems(missing)
				h.fail(h.expect(textCall(serviceA, 0, missingText))[0], "org.example.Error")
				synctest.Wait()
				h.problems(tc.meanwhile...)
				time.Sleep(almost)
				h.expect()
				time.Sleep(time.Second)
				h.expect(tc.then...)
			})
		})
	}
	t.Run("a service that appears", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.problems(missing)
			h.fail(h.expect(textCall(serviceA, 0, missingText))[0], "org.example.Error")
			synctest.Wait()
			h.setOwner(serviceB)
			h.expect(textCall(serviceB, 0, missingText))
		})
	})
}

// Rules 3 and 7: a replacement that failed leaves the old text on screen, but not longer
// than that is true.
func TestOSD26_AnOldTextGoesDuringTheWait(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		h.problems(missing)
		h.answer(0, missingText, 5)
		h.problems(noConfig(1), missing)
		h.fail(h.expect(textCall(serviceA, 5, noConfigText))[0], "org.example.Error")
		h.expect()
		h.problems(noConfig(1))
		h.expect(closeCall(serviceA, 5))
		h.closed(serviceA, 5, closedByCall)
		time.Sleep(osdWarningRetry - time.Second)
		h.expect()
		time.Sleep(time.Second)
		h.expect(textCall(serviceA, 0, noConfigText))
	})
}

// Rule 7: the same wait when the service goes, whether the notification was visible, open
// or waiting. What was closed before stays away.
func TestOSD26_AProblemWaitsWhenTheServiceGoes(t *testing.T) {
	const almost = osdWarningRetry - time.Second
	befores := map[string]func(h *osdHarness, call *dbus.Message){
		"open":    func(*osdHarness, *dbus.Message) {},
		"visible": func(h *osdHarness, call *dbus.Message) { h.reply(call, uint32(5)) },
		"after an error": func(h *osdHarness, call *dbus.Message) {
			h.fail(call, "org.example.Error")
			time.Sleep(almost)
		},
	}
	thens := map[string]struct {
		current []OSDProblem
		want    []osdSeen
	}{
		"lasts":   {[]OSDProblem{missing}, []osdSeen{starting(textCall("", 0, missingText))}},
		"over":    {nil, nil},
		"another": {[]OSDProblem{rejected(1)}, []osdSeen{starting(textCall("", 0, rejectedText))}},
	}
	for name, before := range befores {
		for then, tc := range thens {
			t.Run(name+", "+then, func(t *testing.T) {
				osdTest(t, func(_ *testing.T, h *osdHarness) {
					h.problems(missing)
					before(h, h.expect(textCall(serviceA, 0, missingText))[0])
					synctest.Wait()
					h.setOwner("")
					synctest.Wait()
					h.problems(tc.current...)
					time.Sleep(almost)
					h.expect()
					time.Sleep(time.Second)
					h.expect(tc.want...)
				})
			})
		}
	}
	t.Run("closed before", func(t *testing.T) {
		osdTest(t, func(_ *testing.T, h *osdHarness) {
			h.problems(missing)
			h.answer(0, missingText, 5)
			h.closed(serviceA, 5, closedExpired)
			synctest.Wait()
			h.setOwner("")
			time.Sleep(time.Hour)
			h.setOwner(serviceB)
			h.expect()
		})
	})
	t.Run("with the bus", func(t *testing.T) {
		osdTest(t, func(t *testing.T, h *osdHarness) {
			h.problems(missing)
			h.answer(0, missingText, 5)
			h.disconnect()
			h.problems(missing, rejected(1))
			h.connect(t, "")
			time.Sleep(almost)
			h.expect()
			h.disconnect()
			h.connect(t, serviceA)
			h.expect(textCall(serviceA, 0, missingText)) // the old id is forgotten
		})
	})
}

// Rule 6: neither the screen nor `[osd] enabled` changes anything about it.
func TestOSD17_OSD05_ProblemsAreShownLockedAndSwitchedOff(t *testing.T) {
	osdTest(t, func(_ *testing.T, h *osdHarness) {
		change := func() {
			h.t.Helper()
			for _, screen := range []mixer.ScreenState{mixer.ScreenUnlocked, mixer.ScreenLocked, mixer.ScreenInactive, mixer.ScreenUnknown, mixer.ScreenLocked} {
				h.o.SetScreen(screen)
				h.expect()
			}
			for _, on := range []bool{true, false} {
				h.o.SetEnabled(on)
				h.expect()
			}
		}
		change()
		h.problems(missing)
		open := h.expect(textCall(serviceA, 0, missingText))[0]
		change()
		h.reply(open, uint32(5))
		change()
		h.problems(noConfig(0), missing)
		h.answer(5, noConfigText, 5)
		h.problems()
		h.expect(closeCall(serviceA, 5))
	})
}
