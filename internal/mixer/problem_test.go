package mixer

import (
	"fmt"
	"slices"
	"testing"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
)

// named returns the notices with message msg.
func (w *world) named(msg string) []Notice {
	var out []Notice
	for _, n := range w.notices {
		if n.Msg == msg {
			out = append(out, n)
		}
	}
	return out
}

// outageWorld: the usual world, with the audio server gone for 2 s.
func outageWorld(t *testing.T, s Setup) *world {
	t.Helper()
	w := newWorld(t, s, State{})
	w.do(ControllerConnected{}, AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	w.holds = nil
	w.do(AudioLost{})
	if len(w.holds) != 1 || w.holds[0].Reason != WaitAudio || w.holds[0].Key != "" {
		t.Fatalf("waits = %v, want the audio wait", w.holds)
	}
	return w
}

func (w *world) wantPatterns(col int, s, m, r leds.Pattern) {
	w.t.Helper()
	got := [3]leds.Pattern{w.patterns[LED{Button: ButtonS, Column: col}], w.patterns[LED{Button: ButtonM, Column: col}], w.patterns[LED{Button: ButtonR, Column: col}]}
	if got != [3]leds.Pattern{s, m, r} {
		w.t.Errorf("column %d patterns S/M/R = %v, want %v", col, got, [3]leds.Pattern{s, m, r})
	}
}

// After 2 s without a snapshot, M and R of every column that is not a
// microphone column run; S stays dark; the microphone shows LED-04 (LED-12,
// LED-05, ADR 0051 sections 2 to 4).
func TestLED12_AudioOutageRunsMAndRAfterTheWait(t *testing.T) {
	w := outageWorld(t, testSetup())
	w.press(ButtonS, 1)
	w.press(ButtonM, 2)
	if w.m.AudioOutageDue() {
		t.Fatal("outage due before its wait elapsed")
	}
	w.wantLEDs(1, true, false, false) // nothing shown within the 2 s
	w.do(AudioLost{})                 // counts once per outage
	if len(w.holds) != 1 {
		t.Fatalf("a further AudioLost restarted the wait: %v", w.holds)
	}
	w.do(Elapsed(w.holds[0]))
	if !w.m.AudioOutageDue() {
		t.Fatal("outage not due after its wait")
	}
	for col := 1; col <= 7; col++ {
		w.wantPatterns(col, leds.Off, leds.Running(col), leds.Running(col))
	}
	w.wantPatterns(8, leds.On, leds.On, leds.On) // the microphone keeps LED-04: live, so M lit
	if n := w.named("problem pattern started"); len(n) != 1 || attrs(n[0])[logattr.KeyProblem] != "audio_server_lost" ||
		attrs(n[0])[logattr.KeyLEDPattern] != "running_light_mr" {
		t.Fatalf("start records = %v", n)
	}
	w.do(AudioLost{}, Elapsed(w.holds[0]))
	if len(w.named("problem pattern started")) != 1 {
		t.Fatal("pattern started twice in one outage")
	}

	w.last = nil
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	if w.m.AudioOutageDue() {
		t.Fatal("outage still due after a snapshot")
	}
	w.wantPatterns(1, leds.On, leds.Off, leds.Off) // solo and mute kept, back at once
	w.wantPatterns(2, leds.Off, leds.On, leds.Off)
	if !slices.ContainsFunc(w.last, func(a Action) bool { return a == ResendLEDs{} }) {
		t.Error("pattern end was not followed by a re-send (LED-07)")
	}
	if n := w.named("problem pattern ended"); len(n) != 1 || attrs(n[0])[logattr.KeyProblem] != "audio_server_lost" {
		t.Fatalf("end records = %v", n)
	}
	w.do(Elapsed(w.holds[0])) // the old outage's wait comes late
	if w.m.AudioOutageDue() {
		t.Fatal("a stale wait made a new outage due")
	}
}

// A first and a second AudioLost in one do call pass: the harness checks only
// the actions of the event it is handling, so the first event's correct wait
// does not fail the second event's check (LED-12, ADR 0051 section 4).
func TestLED12_AFirstAndASecondAudioLostInOneCall(t *testing.T) {
	w := newWorld(t, testSetup(), State{})
	w.do(ControllerConnected{}, AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	w.holds = nil
	w.do(AudioLost{}, AudioLost{})
	if len(w.holds) != 1 || w.holds[0].Reason != WaitAudio {
		t.Fatalf("waits = %v, want only the first AudioLost's wait", w.holds)
	}
}

// A snapshot within 2 s shows nothing; a stale Elapsed never starts it.
func TestLED12_SnapshotWithinTheWaitShowsNothing(t *testing.T) {
	w := outageWorld(t, testSetup())
	wait := w.holds[0]
	w.do(AudioSnapshot{Devices: []Device{goxlr}}, Elapsed(wait))
	if w.m.AudioOutageDue() || len(w.named("problem pattern started")) != 0 {
		t.Fatal("a stale wait started the pattern after the snapshot")
	}
	w.wantPatterns(1, leds.Off, leds.Off, leds.Off)
}

// A pattern that loses its last column and comes back within one outage logs
// nothing extra: `started` and `ended` once per occurrence of the problem,
// and each `not visible` reason once per outage; a new outage after a
// snapshot logs again (LED-12, ADR 0051 section 9).
func TestLED12_RecordsOncePerOutageDespiteColumnChanges(t *testing.T) {
	w := outageWorld(t, testSetup())
	w.do(Elapsed(w.holds[0])) // the outage is due: started
	allMics := Setup{Targets: map[string]Target{}, Assignments: map[Control]string{}}
	for col := 1; col <= NumColumns; col++ {
		id := fmt.Sprintf("mic%d", col)
		allMics.Targets[id] = Target{ID: id, Kind: Input, Match: []string{id}}
		allMics.Assignments[Control{Slider, col}] = id
	}
	w.do(ConfigChanged{Setup: allMics}) // the pattern loses every column
	w.wantPatterns(1, leds.On, leds.On, leds.On)
	w.do(ConfigChanged{Setup: testSetup()}) // …and comes back
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1))
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}}) // the outage ends
	if n := w.named("problem pattern started"); len(n) != 1 ||
		attrs(n[0])[logattr.KeyProblem] != "audio_server_lost" {
		t.Fatalf("start records = %v", n)
	}
	if n := w.named("problem pattern ended"); len(n) != 1 ||
		attrs(n[0])[logattr.KeyProblem] != "audio_server_lost" {
		t.Fatalf("end records = %v", n)
	}
	if n := w.named("problem pattern not visible; every slider holds a microphone"); len(n) != 1 {
		t.Fatalf("not-visible records = %v", n)
	}

	// A second outage after the snapshot starts fresh.
	w.do(AudioLost{})
	w.do(Elapsed(w.holds[len(w.holds)-1]))
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1))
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	if n := w.named("problem pattern started"); len(n) != 2 {
		t.Fatalf("start records after the second outage = %v", n)
	}
	if n := w.named("problem pattern ended"); len(n) != 2 {
		t.Fatalf("end records after the second outage = %v", n)
	}
}

// The timer of an outage that already ended changes nothing while a newer
// outage waits: only the open outage's own wait can make it due (LED-12).
func TestLED12_StaleOutageTimerNeverStartsTheNewerOutage(t *testing.T) {
	w := outageWorld(t, testSetup())
	stale := w.holds[0]
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}}) // the first outage ends
	w.do(AudioLost{})                                                         // a new one opens
	w.do(Elapsed(stale))                                                      // the old timer comes late
	if w.m.AudioOutageDue() || len(w.named("problem pattern started")) != 0 {
		t.Fatal("a stale timer made the newer outage due")
	}
	w.wantPatterns(1, leds.Off, leds.Off, leds.Off)
	w.do(Elapsed(w.holds[len(w.holds)-1])) // the new outage's own timer
	if !w.m.AudioOutageDue() {
		t.Fatal("the new outage's own wait did not make it due")
	}
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1))
}

// M on a microphone column keeps today's LED-04 rule through an outage and
// while the problem pattern runs on the other columns: lit while the input is
// live, dark once the mixer wants it muted (LED-04, LED-12).
func TestLED04_MicrophoneMKeepsMainRuleDuringOutage(t *testing.T) {
	w := outageWorld(t, testSetup())
	w.do(Elapsed(w.holds[0]))
	w.wantLEDs(8, true, true, true) // live: M lit while the pattern runs elsewhere
	w.press(ButtonM, 8)             // mute it during the outage
	if !w.devMute[goxlr.Name] {
		t.Fatal("M8 did not mute the microphone")
	}
	w.wantLEDs(8, true, false, true) // muted: M dark at once, as on main
	w.do(AudioSnapshot{Devices: []Device{goxlr}})
	w.wantLEDs(8, true, false, true) // still muted after the outage
	w.press(ButtonM, 8)              // live again
	w.wantLEDs(8, true, true, true)
}

// Without a valid configuration S, M and R run at once on every column, and
// the audio outage under it is not visible; the first valid configuration
// ends it, with a re-send (LED-12, LED-05, LED-11, ADR 0051 section 3).
func TestLED12_NoConfigurationWinsAndEndsWithAValidOne(t *testing.T) {
	w := &world{t: t, m: NewWithoutConfig(State{}), streamVol: map[uint32]float64{}, streamMute: map[uint32]bool{},
		devVol: map[string]float64{}, devMute: map[string]bool{}, outVol: map[string]float64{},
		leds: map[LED]bool{}, ledBase: map[LED]bool{}, outMute: map[string]bool{}}
	w.do(AudioLost{})
	if n := w.named("problem pattern started"); len(n) != 1 || attrs(n[0])[logattr.KeyProblem] != "config_invalid" ||
		attrs(n[0])[logattr.KeyLEDPattern] != "running_light_smr" {
		t.Fatalf("start records = %v", n)
	}
	w.do(ControllerConnected{})
	for col := 1; col <= NumColumns; col++ {
		w.wantPatterns(col, leds.Running(col), leds.Running(col), leds.Running(col))
	}
	if p := w.patterns[LED{Transport: Play}]; p != leds.Off {
		t.Errorf("▶ = %v, want its own steady state", p)
	}
	w.do(Elapsed(w.holds[0]))
	if !w.m.AudioOutageDue() {
		t.Fatal("the outage is due even while hidden")
	}
	if n := w.named("problem pattern not visible; a higher problem shows"); len(n) != 1 ||
		attrs(n[0])[logattr.KeyProblem] != "audio_server_lost" || attrs(n[0])[logattr.KeyLEDPattern] != "running_light_smr" {
		t.Fatalf("not-visible records = %v", n)
	}
	w.wantPatterns(1, leds.Running(1), leds.Running(1), leds.Running(1))

	w.last = nil
	w.do(ConfigChanged{Setup: testSetup()})
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1)) // the outage shows now
	w.wantPatterns(8, leds.On, leds.On, leds.On)
	if !slices.ContainsFunc(w.last, func(a Action) bool { return a == ResendLEDs{} }) {
		t.Error("no re-send after the configuration pattern ended")
	}
	ended := w.named("problem pattern ended")
	if len(ended) != 1 || attrs(ended[0])[logattr.KeyProblem] != "config_invalid" {
		t.Fatalf("end records = %v", ended)
	}
}

// With microphones on all eight sliders the audio pattern has no column: the
// controller looks as before, and a debug record says why (LED-12).
func TestLED12_NoColumnWithInputsOnEverySlider(t *testing.T) {
	s := Setup{Targets: map[string]Target{}, Assignments: map[Control]string{}}
	for col := 1; col <= NumColumns; col++ {
		id := fmt.Sprintf("mic%d", col)
		s.Targets[id] = Target{ID: id, Kind: Input, Match: []string{id}}
		s.Assignments[Control{Slider, col}] = id
	}
	w := outageWorld(t, s)
	w.do(Elapsed(w.holds[0]))
	for col := 1; col <= NumColumns; col++ {
		w.wantPatterns(col, leds.On, leds.On, leds.On)
	}
	if len(w.named("problem pattern started")) != 0 ||
		len(w.named("problem pattern not visible; every slider holds a microphone")) != 1 {
		t.Fatalf("records = %v", w.notices)
	}
	if !w.m.AudioOutageDue() {
		t.Fatal("hidden outage not due")
	}
	s2 := testSetup()
	w.do(ConfigChanged{Setup: s2}) // apps again: the pattern shows
	if len(w.named("problem pattern started")) != 1 {
		t.Fatalf("records = %v", w.notices)
	}
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1))
}

// A reload that makes a column a microphone column ends a short answer on
// its LEDs, and only there; a problem pattern ends no answer (LED-11).
func TestLED11_ColumnBecomingAMicrophoneEndsItsAnswer(t *testing.T) {
	w := outageWorld(t, testSetup())
	w.do(Elapsed(w.holds[0]))
	if len(w.endedAnswers) != 0 {
		t.Fatalf("a problem pattern ended an answer: %v", w.endedAnswers)
	}
	s := testSetup()
	s.Assignments[Control{Slider, 2}] = "mic"
	delete(s.Assignments, Control{Slider, 8})
	w.do(ConfigChanged{Setup: s})
	if want := []EndLEDAnswer{{Column: 2}}; !slices.Equal(w.endedAnswers, want) {
		t.Fatalf("answers ended = %v, want %v", w.endedAnswers, want)
	}
	w.wantPatterns(2, leds.On, leds.On, leds.On)
	w.wantPatterns(8, leds.Off, leds.Running(8), leds.Running(8)) // an empty column takes part (LED-05)
}

// The records describe the problem, not the controller: they are written
// while the controller is released, once per outage, and taking it back
// during a still-due outage adds no second start; the pattern is in the
// wanted LED picture all along (LED-12, SVC-09, ADR 0051 section 9).
func TestLED12_RecordsFollowTheWantedPictureWhileReleased(t *testing.T) {
	w := outageWorld(t, testSetup())
	w.do(SeatChanged{Front: FrontOtherUser, SessionID: "c2"}) // SVC-09
	w.wantController(ReleaseController{})
	w.do(Elapsed(w.holds[0]))                                     // the outage becomes due while released
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1)) // the wanted picture
	if n := w.named("problem pattern started"); len(n) != 1 {
		t.Fatalf("start records while released = %v", n)
	}
	w.do(AudioSnapshot{Streams: []Stream{spotify}, Devices: []Device{goxlr}})
	if n := w.named("problem pattern ended"); len(n) != 1 {
		t.Fatalf("end records while released = %v", n)
	}

	// The next outage is still due when the controller is taken back and
	// connects again: no second start, and the pattern is in the picture.
	w.do(AudioLost{})
	w.do(Elapsed(w.holds[len(w.holds)-1]))
	w.do(SeatChanged{Front: FrontThisUser, SessionID: "c1"})
	w.do(ControllerConnected{}) // follows the take-back in the real program (LED-07)
	if n := w.named("problem pattern started"); len(n) != 2 {
		t.Fatalf("start records = %v, want one per outage, none for the take-back", n)
	}
	w.wantPatterns(1, leds.Off, leds.Running(1), leds.Running(1))
}
