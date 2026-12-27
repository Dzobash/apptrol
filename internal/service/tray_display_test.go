package service

// Tests that need the tray icon and the on-screen display at once: the same
// state change must reach both, from the same event and the same timer
// (TRAY-02, OSD-22, ADR 0051 section 4, ADR 0053 sections 2 and 5).

import (
	"log/slog"
	"os"
	"reflect"
	"sync/atomic"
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

// The problems of the shared notification, as the display gets them.
type problems = []desktop.OSDProblem

var controllerProblem = desktop.OSDProblem{Text: trayLineController}

func configProblem(reload uint64) desktop.OSDProblem {
	return desktop.OSDProblem{Text: trayLineConfig, Reload: reload}
}

func reloadProblem(reload uint64) desktop.OSDProblem {
	return desktop.OSDProblem{Text: trayLineReload, Reload: reload}
}

const invalidConfig = "[apps.x]\nname = 1\n"

// reload writes cfg and lets the service read it.
func (e *env) reload(cfg string) {
	e.t.Helper()
	e.write(cfg)
	<-time.After(time.Second)
	synctest.Wait()
}

// The shared notification has three rows of the tray's own table, with their texts and in
// their order. The audio outage and LED write fault each have a notification of their own
// (OSD-20, OSD-31).
func TestOSD20_SharedProblemsAreTheTraysRows(t *testing.T) {
	all := trayFacts{noConfig: true, audioOutageDue: true, controllerMissing: true, ledFaultDue: true, reloadRejected: true, rejectedReloads: 3}
	running := all
	running.noConfig = false
	for name, tc := range map[string]struct {
		f    trayFacts
		want problems
	}{
		"none":                    {trayFacts{rejectedReloads: 3}, nil},
		"all":                     {all, problems{configProblem(3), controllerProblem}},
		"a configuration runs":    {running, problems{controllerProblem, reloadProblem(3)}},
		"ones with their own":     {trayFacts{audioOutageDue: true, ledFaultDue: true}, nil},
		"no configuration, start": {trayFacts{noConfig: true}, problems{configProblem(0)}},
	} {
		if got := sharedProblems(tc.f); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: problems = %+v, want %+v", name, got, tc.want)
		}
	}
}

// At a start without a valid configuration the display hears of it with the first tray
// status. Each further rejected reload is reported, although the tray says the same, and
// the first good one ends it (OSD-20, OSD-27, CFG-07).
func TestOSD20_OSD27_StartWithoutAValidConfiguration(t *testing.T) {
	displayTest(t, invalidConfig, nil, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		d.wantProblems(e.t, "start", problems{configProblem(0)})
		first := bus.lastTray()
		if first.Reason != "no_config" {
			t.Fatalf("tray status = %+v, want no_config", first)
		}
		e.reload(invalidConfig + "# 1\n")
		d.wantProblems(e.t, "the first rejected reload", problems{configProblem(1)})
		e.reload(invalidConfig + "# 2\n")
		d.wantProblems(e.t, "the second", problems{configProblem(2)})
		if st := bus.lastTray(); st != first {
			t.Errorf("tray status = %+v, want it unchanged: %+v", st, first)
		}
		e.reload(testConfig)
		d.wantProblems(e.t, "a good reload", nil)
	})
}

// Two rejected reloads in a row are two events for the display, but one status of the
// tray. A removed file counts, too (OSD-20, OSD-27).
func TestOSD27_EachRejectedReloadReachesTheDisplay(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		d.wantProblems(e.t, "start")
		e.reload(invalidConfig)
		d.wantProblems(e.t, "the first", problems{reloadProblem(1)})
		first := bus.lastTray()
		if first.Reason != "reload_rejected" {
			t.Fatalf("tray status = %+v, want reload_rejected", first)
		}
		e.reload(invalidConfig + "# 2\n")
		d.wantProblems(e.t, "the second", problems{reloadProblem(2)})
		if err := os.Remove(e.cfg); err != nil {
			t.Fatal(err)
		}
		<-time.After(time.Second)
		d.wantProblems(e.t, "removed", problems{reloadProblem(3)})
		if st := bus.lastTray(); st != first {
			t.Errorf("tray status = %+v, want it unchanged: %+v", st, first)
		}
		e.reload(testConfig)
		d.wantProblems(e.t, "a good reload", nil)
	})
}

// A controller that is missing at the start is a problem after the tray's 5 s, in the
// same moment (OSD-20, TRAY-02).
func TestOSD20_TheGraceIsTheTrays(t *testing.T) {
	displayTest(t, testConfig, func(e *env) { e.ctl.noStartConnect = true }, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		<-time.After(5*time.Second - 21*time.Millisecond) // displayTest has waited 20 ms
		d.wantProblems(e.t, "before 5 s")
		if st := bus.lastTray(); st.Level != desktop.TrayOK {
			t.Errorf("tray status before 5 s = %+v, want OK", st)
		}
		<-time.After(time.Millisecond)
		d.wantProblems(e.t, "at 5 s", problems{controllerProblem})
		if st := bus.lastTray(); st.Reason != "controller_missing" {
			t.Errorf("tray status at 5 s = %+v, want controller_missing", st)
		}
		e.send(mixer.ControllerConnected{})
		d.wantProblems(e.t, "connected", nil)
	})
}

// Unplugged while Apptrol runs, it is a problem at once. While another user has it, it is
// none, and after that the grace starts again (OSD-20, TRAY-02).
func TestOSD20_AReleasedControllerIsNoProblem(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		e.send(mixer.ControllerDisconnected{})
		d.wantProblems(e.t, "unplugged", problems{controllerProblem})
		e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		d.wantProblems(e.t, "released", nil)
		<-time.After(time.Minute)
		d.wantProblems(e.t, "still released")
		e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
		d.wantProblems(e.t, "taken back")
		<-time.After(5 * time.Second)
		d.wantProblems(e.t, "5 s later", problems{controllerProblem})
	})
}

// Without a tray the display is told all the same (OSD-20).
func TestOSD20_ProblemsWithoutATray(t *testing.T) {
	displayTest(t, testConfig, func(e *env) {
		e.bus = nil
		e.display.(*fakeDisplay).quit = func() {}
	}, func(e *env, d *fakeDisplay) {
		e.send(mixer.ControllerDisconnected{})
		d.wantProblems(e.t, "unplugged", problems{controllerProblem})
	})
}

// A hanging log does not delay reporting a rejected reload or closing it on a valid
// reload (OSD-20, OSD-28).
func TestOSD28_AHangingLogDelaysNoReloadProblem(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before func(*env, *fakeDisplay)
		cfg    string
		want   problems
	}{
		{"rejected reload", func(*env, *fakeDisplay) {}, invalidConfig, problems{reloadProblem(1)}},
		{"valid reload closes rejected reload", func(e *env, d *fakeDisplay) {
			e.reload(invalidConfig)
			d.wantProblems(e.t, "before hang", problems{reloadProblem(1)})
		}, testConfig, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var free chan struct{}
			var stuck, hit atomic.Bool
			prepare := func(e *env) {
				free = make(chan struct{})
				e.wrapLog = func(h slog.Handler) slog.Handler { return hangingLog{h, &stuck, &hit, free} }
			}
			displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
				defer close(free)
				tc.before(e, d)
				stuck.Store(true)
				e.write(tc.cfg)
				<-time.After(time.Second)
				d.wantProblems(e.t, "while the log hangs", tc.want)
				if !hit.Load() {
					t.Error("nothing was logged: the log did not hang")
				}
			})
		})
	}
}
