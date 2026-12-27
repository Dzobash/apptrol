package service

// The service's side of the status tray icon: the facts it gathers, the
// controller grace, the rejected-reload flag, and the level-change records
// (TRAY-02, TRAY-07, ADR 0053 sections 2, 5 and 6). The pure rule itself is
// tested in tray_test.go; these tests run the whole loop against the fake
// adapters, with fake clocks where timing decides.

import (
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// trayEnv is an env whose Desktop adapter records the tray statuses the
// service sets (TRAY-02). The fake controller reports itself connected at
// start, as the real one does once found.
func trayEnv(t *testing.T, cfg string) *env {
	e := newEnv(t, cfg)
	e.desktop = &fakeDesktop{in: make(chan mixer.Event, 8)}
	return e
}

// trayEnvAbsent is trayEnv with a controller that never appears: the start
// grace runs and only its expiry or a real connect can end it (TRAY-02).
func trayEnvAbsent(t *testing.T) *env {
	e := trayEnv(t, testConfig)
	e.ctl.noStartConnect = true
	return e
}

// levelRecord says whether the log holds a "tray icon level changed" record
// with the given level and reason, from the desktop component (TRAY-07).
func levelRecord(log, level, reason string) bool {
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, `msg="tray icon level changed"`) &&
			strings.Contains(l, "apptrol.component=desktop") &&
			strings.Contains(l, "apptrol.tray.level="+level) &&
			strings.Contains(l, "apptrol.tray.reason="+reason) {
			return true
		}
	}
	return false
}

// levelRecords counts the "tray icon level changed" records in the log
// (TRAY-07).
func levelRecords(log string) int {
	return strings.Count(log, `msg="tray icon level changed"`)
}

// The first tray status goes out once at start, and the first level is never
// logged (TRAY-02, TRAY-07).
func TestTRAY02_FirstTrayStatusGoesOutOnceAtStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnv(t, testConfig)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		// No controller is there yet, but the start grace runs, so the
		// first level is OK, not a warning (TRAY-02).
		got := e.desktop.trays()
		if len(got) != 1 {
			t.Fatalf("the service sent %d tray statuses at start, want 1: %+v", len(got), got)
		}
		st := got[0]
		if st.Level != desktop.TrayOK || st.Title != "Apptrol" || st.Text != "Running" || st.Reason != "none" {
			t.Errorf("first tray status = %+v, want OK / Apptrol / Running / none", st)
		}
		if levelRecords(e.out.String()) != 0 {
			t.Error("the first level was logged, want no record for it (TRAY-07)")
		}
	})
}

// The first status goes out at start, before any event: in a world where no
// adapter ever reports anything — no controller, a silent audio server, no
// session — the status must have arrived anyway, while the grace runs
// (TRAY-02).
func TestTRAY02_FirstTrayStatusArrivesWithoutAnyEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.audio.silent = true
		e.noSession = true
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		got := e.desktop.trays()
		if len(got) != 1 || got[0].Level != desktop.TrayOK || got[0].Text != "Running" {
			t.Fatalf("tray statuses = %+v, want exactly one OK / Running, sent at start", got)
		}
		if levelRecords(e.out.String()) != 0 {
			t.Error("the first level was logged, want no record for it (TRAY-07)")
		}
	})
}

// A controller that is missing from the start warns only once the grace has
// expired, and the expiry alone moves the icon, without any other event
// (TRAY-02, TRAY-07).
func TestTRAY02_MissingControllerWarnsOnlyAfterTheGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		// A literal share of the grace, not a fraction of a constant:
		// the grace is what is being tested (TRAY-02).
		<-time.After(300 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK {
			t.Fatalf("tray level %v before the grace expired, want OK", st.Level)
		}

		<-time.After(200 * time.Millisecond) // past the 400 ms grace
		synctest.Wait()
		st := e.desktop.lastTray()
		if st.Level != desktop.TrayWarning || st.Text != trayLineController ||
			st.Title != "Apptrol: "+trayLineController || st.Reason != "controller_missing" {
			t.Fatalf("tray status after the grace = %+v, want the controller warning", st)
		}
		if !levelRecord(e.out.String(), "warning", "controller_missing") {
			t.Errorf("no warning record:\n%s", e.out.String())
		}
	})
}

// A controller that connects during the grace ends it, and no warning is
// ever shown (TRAY-02).
func TestTRAY02_ConnectDuringTheGraceNeverWarns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		e.send(mixer.ControllerConnected{})
		synctest.Wait()
		<-time.After(600 * time.Millisecond) // well past the grace
		synctest.Wait()

		got := e.desktop.trays()
		for i, st := range got {
			if st.Level != desktop.TrayOK {
				t.Fatalf("tray status %d = %+v, want OK throughout", i, st)
			}
		}
		if len(got) != 1 {
			t.Errorf("the service sent %d tray statuses, want the one from start: %+v", len(got), got)
		}
		if levelRecords(e.out.String()) != 0 {
			t.Errorf("level records logged, want none — the level never left OK:\n%s", e.out.String())
		}
	})
}

// The LED resend's ControllerConnected{Resync: true} does not end the grace:
// the warning still comes only at the grace's end (TRAY-02).
func TestTRAY02_ResyncDoesNotEndTheGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		e.send(mixer.ControllerConnected{Resync: true})
		synctest.Wait()
		<-time.After(300 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK {
			t.Fatalf("tray level %v after the resync, want OK — the resync ended the grace", st.Level)
		}

		<-time.After(200 * time.Millisecond) // past the 400 ms grace
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayWarning || st.Reason != "controller_missing" {
			t.Fatalf("tray status after the grace = %+v, want the controller warning", st)
		}
		if !levelRecord(e.out.String(), "warning", "controller_missing") {
			t.Errorf("no warning record:\n%s", e.out.String())
		}
	})
}

// Releasing the controller cancels the grace and is no warning: another
// user's session is in front, so nobody looks at this icon (TRAY-02,
// SVC-09).
func TestTRAY02_ReleaseCancelsTheGraceAndIsNoWarning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		// The release arrives while the start grace runs, and cancels it:
		// nothing warns, neither before nor after the grace would have
		// ended (TRAY-02, SVC-09).
		e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		synctest.Wait()
		if e.ctl.callList() != "release" {
			t.Fatalf("controller calls = %q, want release", e.ctl.callList())
		}
		<-time.After(600 * time.Millisecond) // past any grace
		synctest.Wait()

		got := e.desktop.trays()
		for i, st := range got {
			if st.Level != desktop.TrayOK {
				t.Fatalf("tray status %d = %+v, want OK throughout — a released controller is no warning", i, st)
			}
		}
		if levelRecords(e.out.String()) != 0 {
			t.Errorf("level records logged, want none:\n%s", e.out.String())
		}
	})
}

// Taking the controller back starts a new grace, and the start grace's
// still-pending timer cannot end it: only the timer of the newest grace
// counts (TRAY-02).
func TestTRAY02_TakeStartsANewGraceThatAnOldTimerCannotEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		// Release and take while the start grace is still pending: the
		// start grace's timer fires at 400 ms, the take's grace ends at
		// 500 ms (TRAY-02).
		<-time.After(100 * time.Millisecond)
		e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		synctest.Wait()
		e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
		synctest.Wait()
		if e.ctl.callList() != "release, take" {
			t.Fatalf("controller calls = %q, want release, take", e.ctl.callList())
		}

		// At 450 ms the start grace's timer has fired at 400 ms and the
		// take's grace still runs: only the newest timer counts (TRAY-02).
		<-time.After(350 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK {
			t.Fatalf("tray level %v at 450 ms, want OK — an old grace timer ended the newer grace", st.Level)
		}

		<-time.After(200 * time.Millisecond) // past the take's grace, at 650 ms
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayWarning || st.Reason != "controller_missing" {
			t.Fatalf("tray status after the take's grace = %+v, want the controller warning", st)
		}
		if !levelRecord(e.out.String(), "warning", "controller_missing") {
			t.Errorf("no warning record:\n%s", e.out.String())
		}
	})
}

// Unplugging the controller while Apptrol runs warns at once: no grace runs
// after a real connect has ended the start grace (TRAY-02).
func TestTRAY02_UnplugWhileRunningWarnsAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnv(t, testConfig)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		e.send(mixer.ControllerConnected{})
		synctest.Wait()
		before := time.Now()
		e.send(mixer.ControllerDisconnected{})
		synctest.Wait()

		// No virtual time was advanced past the grace, so a warning that
		// is already here cannot have waited for one (TRAY-02).
		st := e.desktop.lastTray()
		if st.Level != desktop.TrayWarning || st.Text != trayLineController || st.Reason != "controller_missing" {
			t.Fatalf("tray status after the unplug = %+v, want the controller warning at once", st)
		}
		if elapsed := time.Since(before); elapsed >= e.controllerGrace {
			t.Errorf("the warning took %v, want it without any grace", elapsed)
		}
		if !levelRecord(e.out.String(), "warning", "controller_missing") {
			t.Errorf("no warning record:\n%s", e.out.String())
		}
	})
}

// Every failed reload — invalid, removed, unreadable — warns while a valid
// configuration runs, and a successful reload clears the warning (TRAY-02,
// CFG-07).
func TestTRAY02_EveryFailedReloadWarnsUntilAGoodReloadSucceeds(t *testing.T) {
	e := trayEnv(t, testConfig).start()
	e.waitLog("stream matched")
	// The fake controller reports itself connected at start, so the only
	// warning condition left is the rejected reload (TRAY-02).
	warned := func() bool {
		st := e.desktop.lastTray()
		return st.Level == desktop.TrayWarning && st.Text == trayLineReload &&
			st.Title == "Apptrol: "+trayLineReload && st.Reason == "reload_rejected"
	}
	ok := func() bool {
		st := e.desktop.lastTray()
		return st.Level == desktop.TrayOK && st.Text == "Running" && st.Reason == "none"
	}

	e.write(testConfig + "\n[layouts.default.extra]\n") // invalid
	e.waitLog("the changed configuration is invalid")
	e.eventually("warning after the invalid reload", warned)

	e.write(testConfig)
	e.waitLog("configuration reloaded")
	e.eventually("ok after the good reload", ok)

	if err := os.Remove(e.cfg); err != nil { // removed
		t.Fatal(err)
	}
	e.waitLog("the configuration file was removed")
	e.eventually("warning after the removal", warned)

	e.write(testConfig)
	e.waitLog("configuration reloaded")
	e.eventually("ok after the file is back", ok)

	if err := os.Remove(e.cfg); err != nil { // unreadable: a directory in its place
		t.Fatal(err)
	}
	if err := os.MkdirAll(e.cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	e.waitLog("cannot read the changed configuration")
	e.eventually("warning after the unreadable reload", warned)

	if err := os.Remove(e.cfg); err != nil { // the empty directory
		t.Fatal(err)
	}
	e.write(testConfig)
	e.waitLog("configuration reloaded")
	e.eventually("ok after the last good reload", ok)
}

// Starting without a valid configuration is a Problem, a failed reload adds
// nothing to it, and a valid file clears it (TRAY-02).
func TestTRAY02_NoValidConfigurationIsAProblemAClearReloadClears(t *testing.T) {
	e := trayEnv(t, "[apps.x]\nname = 1\n").start()
	e.waitLog("invalid configuration; waiting for a valid one")

	// The first level is Problem, and as the first level it is not logged
	// (TRAY-02, TRAY-07).
	e.eventually("problem at start", func() bool {
		st := e.desktop.lastTray()
		return st.Level == desktop.TrayProblem && st.Text == trayLineConfig &&
			st.Title == "Apptrol: "+trayLineConfig && st.Reason == "no_config"
	})
	if levelRecords(e.out.String()) != 0 {
		t.Errorf("level records logged, want none for the first level:\n%s", e.out.String())
	}

	// A failed reload while no valid configuration runs adds nothing: the
	// flag is not raised, and no second line joins the Problem (TRAY-02).
	// The check runs only after the valid reload below has been handled:
	// both reloads go through the same single event loop, so the failed
	// one is fully handled by then, and a status it wrongly added would
	// sit between the first Problem and the final OK. Checking right
	// after the invalid record would race: the loop logs it before it
	// touches the tray.
	e.write("[apps.y]\nname = 2\n")
	e.waitLog("the changed configuration is invalid")

	// A valid file clears the Problem (TRAY-02). The fake controller is
	// connected from the start, so the cleared level is OK.
	e.write(testConfig)
	e.waitLog("configuration reloaded")
	e.eventually("ok after the valid file", func() bool {
		st := e.desktop.lastTray()
		return st.Level == desktop.TrayOK && st.Text == "Running" && st.Reason == "none"
	})
	got := e.desktop.trays()
	if len(got) != 2 ||
		got[0].Level != desktop.TrayProblem || got[0].Text != trayLineConfig || got[0].Reason != "no_config" ||
		got[1].Level != desktop.TrayOK || got[1].Reason != "none" {
		t.Errorf("the service sent %d tray statuses, want only the first Problem and the OK after the valid file: %+v", len(got), got)
	}
	if got := levelRecords(e.out.String()); got != 1 || !levelRecord(e.out.String(), "ok", "none") {
		t.Errorf("level records = %d, want exactly one ok/none record:\n%s", got, e.out.String())
	}
}

// A connect of an already released session can still wait in the queue: the
// seat can change twice before it arrives. It must not say the controller is
// there — after a release the adapter sends no disconnect, so nothing would
// correct it. With the controller absent, the tray shows the missing
// controller after the grace, and the Status line never says connected
// (TRAY-02, SVC-09, SVC-13).
func TestTRAY02_AStaleConnectDoesNotSayTheControllerIsThere(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.status = &fakeStatus{}
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		// The queued order: release, take, and only then the connect of
		// the session that began before the release (TRAY-02).
		e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
		e.send(mixer.ControllerConnected{Releases: 0})
		synctest.Wait()
		if e.ctl.callList() != "release, take" {
			t.Fatalf("controller calls = %q, want release, take", e.ctl.callList())
		}
		if strings.Contains(e.status.last(), "controller connected") {
			t.Fatalf("the stale connect was counted, status = %q", e.status.last())
		}

		// After the grace the tray warns about the missing controller, and
		// the Status line says the controller was not found (TRAY-02,
		// SVC-13).
		<-time.After(500 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayWarning || st.Reason != "controller_missing" {
			t.Fatalf("tray status after the grace = %+v, want the controller warning", st)
		}
		if e.status.last() != statusLine("controller not found") {
			t.Errorf("status line = %q, want controller not found", e.status.last())
		}
		if !levelRecord(e.out.String(), "warning", "controller_missing") {
			t.Errorf("no warning record:\n%s", e.out.String())
		}
	})
}

// The same queue with the controller present: the stale connect counts for
// nothing, and the new session's connect — which names the release the
// service carried out — connects (TRAY-02, SVC-09).
func TestTRAY02_TheNewSessionsConnectCountsAfterATakeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.status = &fakeStatus{}
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
		e.send(mixer.ControllerConnected{Releases: 0}) // the old session's connect
		synctest.Wait()
		if strings.Contains(e.status.last(), "controller connected") {
			t.Fatalf("the stale connect was counted, status = %q", e.status.last())
		}

		e.send(mixer.ControllerConnected{Releases: 1}) // the new session's connect
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK || st.Text != "Running" {
			t.Fatalf("tray status after the new connect = %+v, want OK / Running", st)
		}
		if e.status.last() != statusLine("controller connected · 3 controls assigned") {
			t.Errorf("status line = %q, want controller connected", e.status.last())
		}

		// The connect ended the take's grace: no warning ever.
		<-time.After(500 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK {
			t.Errorf("tray level %v well after the connect, want OK", st.Level)
		}
		if levelRecords(e.out.String()) != 0 {
			t.Errorf("level records logged, want none:\n%s", e.out.String())
		}
	})
}

// The default grace is 5 s: with the Options default (zero), a controller
// that is missing from the start warns after five seconds of the fake clock,
// and not before (TRAY-02, ADR 0053 section 2). A literal, not
// controllerGraceDelay: a changed constant must fail here.
func TestTRAY02_TheDefaultGraceIsFiveSeconds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t) // e.controllerGrace stays zero: the default applies
		e.run()
		defer e.stop()
		synctest.Wait()
		<-time.After(5*time.Second - 100*time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK {
			t.Fatalf("tray level %v before the default 5 s grace ended, want OK", st.Level)
		}
		<-time.After(150 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayWarning || st.Reason != "controller_missing" {
			t.Fatalf("tray status after the default grace = %+v, want the controller warning", st)
		}
	})
}

// A failed reload warns during every controller grace — at start, while
// released, and after a take-back — with the reload's line alone, and a
// successful reload clears it again (TRAY-02, CFG-07).
func TestTRAY02_AFailedReloadWarnsDuringEveryGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnvAbsent(t)
		e.controllerGrace = 2 * time.Second // covers the whole walk
		e.run()
		defer e.stop()
		synctest.Wait()
		rejected := func(when string) {
			st := e.desktop.lastTray()
			if st.Level != desktop.TrayWarning || st.Text != trayLineReload || st.Reason != "reload_rejected" {
				t.Fatalf("%s: tray status = %+v, want the reload warning alone", when, st)
			}
		}
		ok := func(when string) {
			st := e.desktop.lastTray()
			if st.Level != desktop.TrayOK || st.Text != "Running" {
				t.Fatalf("%s: tray status = %+v, want OK / Running", when, st)
			}
		}
		fail := func() {
			if err := os.Remove(e.cfg); err != nil {
				t.Fatal(err)
			}
			<-time.After(100 * time.Millisecond) // the watcher polls every 10 ms
			synctest.Wait()
		}
		good := func() {
			e.write(testConfig)
			<-time.After(100 * time.Millisecond)
			synctest.Wait()
		}

		fail() // during the start grace
		rejected("during the start grace")
		good()
		ok("after the good reload, still in the start grace")

		e.send(mixer.SeatChanged{Front: mixer.FrontOtherUser, SessionID: "c2"})
		synctest.Wait()
		fail() // while released
		rejected("while released")
		good()
		ok("after the good reload, still released")

		e.send(mixer.SeatChanged{Front: mixer.FrontThisUser, SessionID: "c1"})
		synctest.Wait()
		fail() // during the take's grace
		rejected("during the take's grace")
		good()
		ok("after the good reload, still in the take's grace")
	})
}

// The audio outage becomes the tray's Problem when it is due — the same
// moment as LED-12 — and a snapshot clears it (TRAY-02, LED-12, ADR 0051).
func TestTRAY02_AudioOutageBecomesAProblemAndClearsOnASnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnv(t, testConfig)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()

		e.send(mixer.AudioLost{})
		synctest.Wait()
		// A literal, not audioOutageDelay: a changed constant must fail
		// here, as in the LED-12 tests (ADR 0051 section 4).
		<-time.After(2*time.Second - 100*time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK {
			t.Fatalf("tray level %v before the outage lasted 2 s, want OK", st.Level)
		}
		<-time.After(150 * time.Millisecond)
		synctest.Wait()
		st := e.desktop.lastTray()
		if st.Level != desktop.TrayProblem || st.Text != trayLineAudio ||
			st.Title != "Apptrol: "+trayLineAudio || st.Reason != "audio_outage" {
			t.Fatalf("tray status while the outage is due = %+v, want the audio Problem", st)
		}
		if !levelRecord(e.out.String(), "problem", "audio_outage") {
			t.Errorf("no problem record:\n%s", e.out.String())
		}

		e.send(mixer.AudioSnapshot{})
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK || st.Text != "Running" {
			t.Fatalf("tray status after the snapshot = %+v, want OK / Running", st)
		}
		if !levelRecord(e.out.String(), "ok", "none") {
			t.Errorf("no ok record:\n%s", e.out.String())
		}
		if got := levelRecords(e.out.String()); got != 2 {
			t.Errorf("level records = %d, want 2 (problem, ok):\n%s", got, e.out.String())
		}
	})
}

// The level-change record is logged only when the level changes: not for the
// first level, and not when a second condition joins the same level — but
// the tooltip then carries both lines, and a change of text alone is still
// sent to the icon (TRAY-06, TRAY-07).
func TestTRAY07_LevelRecordOnlyOnALevelChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := trayEnv(t, testConfig)
		e.controllerGrace = 400 * time.Millisecond
		e.run()
		defer e.stop()
		synctest.Wait()
		// The fake controller is connected from the start, so the level
		// begins at OK and is not logged (TRAY-07).

		// A rejected reload raises the level to Warning (TRAY-02).
		if err := os.Remove(e.cfg); err != nil {
			t.Fatal(err)
		}
		<-time.After(100 * time.Millisecond) // the watcher polls every 10 ms
		synctest.Wait()
		st := e.desktop.lastTray()
		if st.Level != desktop.TrayWarning || st.Reason != "reload_rejected" {
			t.Fatalf("tray status after the removal = %+v, want the reload warning", st)
		}
		if got := levelRecords(e.out.String()); got != 1 || !levelRecord(e.out.String(), "warning", "reload_rejected") {
			t.Fatalf("level records = %d, want one warning/reload_rejected:\n%s", got, e.out.String())
		}

		// The unplug joins the same level: no second record, but both
		// lines, in the table's order (TRAY-03, TRAY-07).
		e.send(mixer.ControllerDisconnected{})
		synctest.Wait()
		st = e.desktop.lastTray()
		if st.Level != desktop.TrayWarning ||
			st.Text != trayLineController+"\n"+trayLineReload ||
			st.Title != "Apptrol: "+trayLineController ||
			st.Reason != "controller_missing" {
			t.Fatalf("tray status with both warnings = %+v, want both lines, the controller first", st)
		}
		if got := levelRecords(e.out.String()); got != 1 {
			t.Fatalf("a second condition on the same level was logged (%d records, want 1):\n%s", got, e.out.String())
		}

		// The reconnect changes only the text: no record, but the icon
		// is updated (TRAY-06, TRAY-07).
		e.send(mixer.ControllerConnected{})
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Text != trayLineReload || st.Level != desktop.TrayWarning {
			t.Fatalf("tray status after the reconnect = %+v, want the reload warning alone", st)
		}
		if got := levelRecords(e.out.String()); got != 1 {
			t.Fatalf("level records = %d, want 1:\n%s", got, e.out.String())
		}

		// A good reload returns to OK: the second and last record.
		e.write(testConfig)
		<-time.After(100 * time.Millisecond)
		synctest.Wait()
		if st := e.desktop.lastTray(); st.Level != desktop.TrayOK || st.Text != "Running" {
			t.Fatalf("tray status after the good reload = %+v, want OK / Running", st)
		}
		if got := levelRecords(e.out.String()); got != 2 || !levelRecord(e.out.String(), "ok", "none") {
			t.Fatalf("level records = %d, want warning then ok:\n%s", got, e.out.String())
		}
	})
}

// Without a Desktop adapter there is no tray icon, and none of the tray
// paths — a failed reload, the grace, events — disturbs the service (TRAY-02:
// o.Desktop may be nil).
func TestTRAY02_NilDesktopChangesNothing(t *testing.T) {
	e := newEnv(t, testConfig)
	e.status = &fakeStatus{}
	e.start() // e.desktop stays nil
	e.waitLog("stream matched")

	if err := os.Remove(e.cfg); err != nil {
		t.Fatal(err)
	}
	e.waitLog("the configuration file was removed")
	e.send(mixer.ControllerDisconnected{})
	e.eventually("the service still runs", func() bool {
		return strings.Contains(e.status.last(), "controller not found")
	})
}
