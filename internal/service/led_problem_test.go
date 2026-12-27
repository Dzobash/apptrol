package service

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// The audio outage shows nothing for 2 s, then a running light on M and R of
// every column that is not a microphone column, timed by the service; a
// snapshot ends it at once (LED-12, LED-10, ADR 0051 sections 2 and 4).
func TestLED12_AudioOutageRunsTheLightAfterTwoSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig)
		e.run()
		defer e.stop()
		synctest.Wait()
		m := func(col int) mixer.LED { return mixer.LED{Button: mixer.ButtonM, Column: col} }
		r := func(col int) mixer.LED { return mixer.LED{Button: mixer.ButtonR, Column: col} }
		e.send(mixer.AudioLost{})
		synctest.Wait()
		// A literal, not audioOutageDelay: a changed constant must fail here.
		// synctest's fake clock makes the 1 ms gap exact.
		<-time.After(2*time.Second - time.Millisecond)
		synctest.Wait()
		if strings.Contains(e.out.String(), "problem pattern started") || e.ctl.led(m(1)) {
			t.Fatal("the pattern started before the outage lasted 2 s")
		}
		<-time.After(time.Millisecond)
		synctest.Wait()
		if !strings.Contains(e.out.String(), `msg="problem pattern started" apptrol.component=mixer apptrol.problem=audio_server_lost apptrol.led_pattern=running_light_mr`) {
			t.Fatalf("no start record:\n%s", e.out.String())
		}
		lit := map[int]int{}
		for range 12 { // one whole cycle of 1.2 s
			on := 0
			for col := 1; col <= 7; col++ {
				if e.ctl.led(m(col)) {
					lit[col]++
					on++
				}
				if e.ctl.led(mixer.LED{Button: mixer.ButtonS, Column: col}) {
					t.Fatalf("S%d lit by the audio pattern", col)
				}
				if e.ctl.led(m(col)) != e.ctl.led(r(col)) {
					t.Fatalf("M%d and R%d do not run the light together", col, col)
				}
			}
			if on > 1 || !e.ctl.led(m(8)) {
				t.Fatalf("%d columns lit at once, M8 lit %v", on, e.ctl.led(m(8)))
			}
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
		}
		for col := 1; col <= 7; col++ {
			if lit[col] != 1 {
				t.Errorf("M%d lit for %d ticks of one cycle, want 1", col, lit[col])
			}
		}
		e.send(e.audio.snapshot)
		synctest.Wait()
		if !strings.Contains(e.out.String(), "problem pattern ended") {
			t.Fatal("no end record")
		}
		for range 12 {
			for col := 1; col <= 7; col++ {
				if e.ctl.led(m(col)) || e.ctl.led(r(col)) {
					t.Fatalf("M%d or R%d still lit after the snapshot", col, col)
				}
			}
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
		}
	})
}

// A reload that makes a column a microphone column ends a short answer on
// its R at once; the column then shows LED-04 (LED-11, ADR 0051 section 1).
func TestLED11_ReloadToAMicrophoneColumnEndsItsAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig)
		e.audio.snapshot.Streams = nil
		e.run()
		defer e.stop()
		synctest.Wait()
		tab := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox", Identity: "Firefox", Status: mixer.StatusPaused}
		e.send(mixer.PlayerSnapshot{Players: []mixer.Player{tab}})
		e.send(mixer.TransportPressed{Button: mixer.MarkerSet})
		synctest.Wait()
		r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
		if !e.ctl.led(r2) {
			t.Fatal("R2 does not answer")
		}
		cfg := strings.Replace(testConfig, `slider2 = "browser"`, `slider2 = "mic"`, 1)
		e.write(strings.Replace(cfg, `slider8 = "mic"`, "", 1))
		e.waitLog("configuration reloaded")
		synctest.Wait()
		for range 12 { // the answer would have gone dark on ticks 2, 3, 6, 7, 10 and 11
			if !e.ctl.led(r2) {
				t.Fatal("the answer still runs on a microphone column")
			}
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
		}
	})
}

// EndLEDAnswer with a column ends the answers of that column's LEDs only:
// the Record flash on the transport ● survives it (LED-11, ADR 0051 section 1).
func TestLED11_EndLEDAnswerColumnSpareTransportAnswers(t *testing.T) {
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
		e.send(mixer.TransportPressed{Button: mixer.Record})
		synctest.Wait()
		if !e.ctl.led(rec) {
			t.Fatal("Record LED does not flash")
		}
		// A reload that makes column 2 a microphone column ends the answers
		// of that column's LEDs only.
		cfg := strings.Replace(testConfig, `slider2 = "browser"`, `slider2 = "mic"`, 1)
		e.write(strings.Replace(cfg, `slider8 = "mic"`, "", 1) + `
[layouts.default.buttons]
record = { app = "discord" }
`)
		e.waitLog("configuration reloaded")
		synctest.Wait()
		<-time.After(100 * time.Millisecond)
		synctest.Wait()
		if !e.ctl.led(rec) {
			t.Fatal("the column answer end stopped the Record flash")
		}
		// The flash still ends by itself, 300 ms after its press.
		dark := false
		for range 40 { // at most 400 ms, in 10 ms steps
			<-time.After(10 * time.Millisecond)
			synctest.Wait()
			if !e.ctl.led(rec) {
				dark = true
				break
			}
		}
		if !dark {
			t.Fatal("the Record flash never ended")
		}
		<-time.After(20 * time.Millisecond)
		synctest.Wait()
		if e.ctl.led(rec) {
			t.Fatal("the Record flash stayed lit past its end")
		}
	})
}

// A short answer keeps running when the problem pattern starts under it; the
// LED joins the running light only when the answer ends (LED-11, LED-12,
// ADR 0051 section 2).
func TestLED11_AnswerRunsOverTheProblemPattern(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig)
		e.run()
		defer e.stop()
		synctest.Wait()
		tab := mixer.Player{BusName: "org.mpris.MediaPlayer2.firefox", Identity: "Firefox", Status: mixer.StatusPaused}
		e.send(mixer.PlayerSnapshot{Players: []mixer.Player{tab}})
		e.send(mixer.AudioLost{})
		synctest.Wait()
		<-time.After(1200 * time.Millisecond) // the answer outlasts the 2 s wait
		e.send(mixer.TransportPressed{Button: mixer.MarkerSet})
		synctest.Wait()
		r2 := mixer.LED{Button: mixer.ButtonR, Column: 2}
		if !e.ctl.led(r2) {
			t.Fatal("R2 does not answer")
		}
		<-time.After(800 * time.Millisecond) // the outage becomes due; the answer is on its ticks 8 and 9
		synctest.Wait()
		if !e.ctl.led(r2) {
			t.Fatal("the problem pattern ended the running answer")
		}
		if e.ctl.led(mixer.LED{Button: mixer.ButtonM, Column: 2}) {
			t.Fatal("M2 lit before the light reaches column 2")
		}
		<-time.After(500 * time.Millisecond) // the answer ends; R2 follows the running light
		synctest.Wait()
		lit := 0
		for range 12 { // one whole cycle of 1.2 s
			if e.ctl.led(r2) {
				lit++
			}
			if e.ctl.led(mixer.LED{Button: mixer.ButtonS, Column: 2}) {
				t.Fatal("S2 lit by the audio pattern")
			}
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
		}
		if lit != 1 {
			t.Fatalf("R2 lit %d times in one cycle of the running light, want 1", lit)
		}
	})
}
