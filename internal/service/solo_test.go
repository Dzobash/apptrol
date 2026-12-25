package service

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// A paused app at the press logs immediately. A short pause never blinks,
// a later full pause animates S, and playback restores steady S immediately
// (SOLO-08, ADR 0051).
func TestSOLO08_SoloWaitAndBlinkOnTheServiceClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, testConfig)
		e.audio.snapshot.Streams[0].Corked = true
		e.desktop = &fakeDesktop{in: make(chan mixer.Event, 4)}
		e.run()
		defer e.stop()
		synctest.Wait()
		e.desktop.in <- mixer.PlayerSnapshot{}
		synctest.Wait()
		<-time.After(20 * time.Millisecond) // let the startup LED re-send finish
		synctest.Wait()

		s := mixer.LED{Button: mixer.ButtonS, Column: 1}
		off := e.ctl.offCount(s)
		e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})
		synctest.Wait()
		const info = "solo on an app that is not playing; every other app is silent"
		const blink = "S blinks: the soloed app has not played for 2 s"
		if log := e.out.String(); !e.ctl.led(s) || !strings.Contains(log, info) ||
			!strings.Contains(log, "apptrol.solo.app_state=paused") {
			t.Fatal("press on a paused app must light steady S and log immediately")
		}
		<-time.After(1999 * time.Millisecond)
		synctest.Wait()
		e.send(mixer.StreamCorkChanged{ID: spotify.ID, Corked: false})
		synctest.Wait()
		<-time.After(time.Millisecond)
		synctest.Wait()
		if e.ctl.offCount(s) != off || strings.Contains(e.out.String(), blink) {
			t.Fatal("short pause started a blink")
		}

		e.send(mixer.StreamCorkChanged{ID: spotify.ID, Corked: true})
		synctest.Wait()
		<-time.After(1999 * time.Millisecond)
		synctest.Wait()
		if !e.ctl.led(s) || strings.Contains(e.out.String(), blink) {
			t.Fatal("S started blinking before the full 2 seconds")
		}
		<-time.After(time.Millisecond)
		synctest.Wait()
		if log := e.out.String(); !strings.Contains(log, blink) || strings.Count(log, info) != 1 {
			t.Fatal("2 seconds of silence must start blinking without a new info record")
		}
		<-time.After(500 * time.Millisecond)
		synctest.Wait()
		if e.ctl.led(s) || e.ctl.offCount(s) == off {
			t.Fatal("driver did not draw the dark half of the blink")
		}
		e.send(mixer.StreamCorkChanged{ID: spotify.ID, Corked: false})
		synctest.Wait()
		if !e.ctl.led(s) || !strings.Contains(e.out.String(), "S steady: the soloed app plays") {
			t.Fatal("resumed playback did not immediately restore steady S")
		}
		off = e.ctl.offCount(s)
		<-time.After(time.Second)
		synctest.Wait()
		if !e.ctl.led(s) || e.ctl.offCount(s) != off {
			t.Fatal("S kept blinking after playback resumed")
		}
	})
}
