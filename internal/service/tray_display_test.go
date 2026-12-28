package service

// Tests that need the tray icon and the on-screen display at once: the same
// state change must reach both, from the same event and the same timer
// (TRAY-02, OSD-22, ADR 0051 section 4, ADR 0053 sections 2 and 5).

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// The audio outage is the tray's Problem and the display's warning at the same
// moment — one 2 s timer, one Elapsed event, one pass of the loop — and both
// end with the snapshot (TRAY-02, OSD-22, LED-12, ADR 0051 section 4).
func TestTRAY02_OSD22_TheOutageReachesTheTrayAndTheDisplayTogether(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		d.take()
		e.send(mixer.AudioLost{})
		synctest.Wait()
		<-time.After(1999 * time.Millisecond)
		synctest.Wait()
		if st := bus.lastTray(); st.Level != desktop.TrayOK {
			t.Fatalf("tray level %v before the outage lasted 2 s, want OK", st.Level)
		}
		if got := d.take(); len(got) != 0 {
			t.Fatalf("display calls before 2 s = %q, want none", got)
		}

		<-time.After(time.Millisecond)
		synctest.Wait()
		// The same Elapsed event that tells the display must also set the
		// tray's Problem: neither may wait for an event of its own.
		d.want(e.t, "the display at 2 s", "outage true")
		st := bus.lastTray()
		if st.Level != desktop.TrayProblem || st.Text != trayLineAudio || st.Reason != "audio_outage" {
			t.Fatalf("tray status when the display warns = %+v, want the audio Problem", st)
		}

		e.send(e.audio.snapshot)
		d.want(e.t, "over (OSD-25)", "outage false")
		if st := bus.lastTray(); st.Level != desktop.TrayOK || st.Text != "Running" {
			t.Fatalf("tray status after the snapshot = %+v, want OK / Running", st)
		}
	})
}
