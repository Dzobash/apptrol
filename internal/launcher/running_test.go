package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// if_running = "skip" (LAUNCH-06, LAUNCH-07). The unit names below follow
// what the reference system showed for KDE, Flatpak, Snap and a Steam game;
// IDs and numbers are made up.

// fakeProc writes a /proc-like folder with one process of the current user.
func fakeProc(t *testing.T, argv0 string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, strconv.Itoa(os.Getpid()+1000))
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p, "cmdline"), []byte(argv0+"\x00--flag\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func skipLaunch(id string) mixer.LaunchApp {
	l := launchOf(id)
	l.Launch.SkipIfRunning = true
	return l
}

var skipApps = Apps{
	"discord":                {ID: "discord", Name: "Discord", Exec: "/usr/bin/discord"},
	"vivaldi_vivaldi-stable": {ID: "vivaldi_vivaldi-stable", Name: "Vivaldi", Exec: "/snap/bin/vivaldi_vivaldi-stable %U"},
	"org.example.Flat":       {ID: "org.example.Flat", Name: "Flat", Exec: "/usr/bin/flatpak run org.example.Flat"},
	"Some Game":              {ID: "Some Game", Name: "Some Game", Exec: "steam steam://rungameid/12345"},
	"org.example.Bus":        {ID: "org.example.Bus", Name: "Bus app", DBusActivatable: true},
}

func TestLAUNCH07_FoundByUnit(t *testing.T) {
	for id, unitName := range map[string]string{
		"discord":                `app-discord@0123abcd.service`,                   // KDE
		"vivaldi_vivaldi-stable": `app-vivaldi_vivaldi\x2dstable@0123abcd.service`, // KDE escapes "-"
		"org.example.Flat":       `app-flatpak-org.example.Flat-1234.scope`,        // Flatpak's scope
		"org.example.Bus":        `app-org.example.Bus-5678.scope`,                 // D-Bus activated
	} {
		sys := &fakeSystemd{active: []string{"app-other@1.service", unitName}}
		s, log, _ := newTestStarter(skipApps, sys)
		s.start(skipLaunch(id))
		if len(sys.units) != 0 {
			t.Errorf("%s: started although %s runs", id, unitName)
		}
		for _, want := range []string{"app already running; not started", "running_found_by=unit", "running_unit=" + unitName} {
			if !strings.Contains(log.String(), want) {
				t.Errorf("%s: log lacks %q:\n%s", id, want, log.String())
			}
		}
	}
}

func TestLAUNCH07_SnapScopesAreFound(t *testing.T) {
	sys := &fakeSystemd{active: []string{"snap.vivaldi.vivaldi-stable-0b1c2d3e-aaaa-bbbb-cccc-0123456789ab.scope"}}
	s, _, _ := newTestStarter(skipApps, sys)
	s.start(skipLaunch("vivaldi_vivaldi-stable"))
	if len(sys.units) != 0 {
		t.Error("started although Snap's scope runs")
	}
}

func TestLAUNCH07_FoundByProcess(t *testing.T) {
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = fakeProc(t, "/usr/bin/discord") // started from a terminal: no unit
	s.start(skipLaunch("discord"))
	if len(sys.units) != 0 || !strings.Contains(log.String(), "running_found_by=process") {
		t.Errorf("units %v; log:\n%s", sys.units, log.String())
	}
}

func TestLAUNCH06_NotRunningStarts(t *testing.T) {
	sys := &fakeSystemd{active: []string{"app-discordant@1.service", "app-org.example.discord@1.service"}} // other apps
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = fakeProc(t, "/usr/bin/other")
	s.start(skipLaunch("discord"))
	if len(sys.units) != 1 {
		t.Errorf("not started; log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "app not running") || !strings.Contains(log.String(), "processes named discord") {
		t.Errorf("log does not say what was checked:\n%s", log.String())
	}
}

func TestLAUNCH07_WrappersAreNotLookedForAsProcesses(t *testing.T) {
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = fakeProc(t, "/usr/bin/flatpak") // some other Flatpak app runs
	s.start(skipLaunch("org.example.Flat"))
	if len(sys.units) != 1 {
		t.Errorf("a running flatpak process stopped another Flatpak app; log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "no process check: flatpak only starts another program") {
		t.Errorf("log:\n%s", log.String())
	}
}

func TestLAUNCH07_SteamGamesArePassedToSteam(t *testing.T) {
	// Steam lives in the game's unit after the game has ended, and its own
	// process is called steam: neither says whether the game runs.
	sys := &fakeSystemd{active: []string{`app-Some\x20Game@0123abcd.service`}}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = fakeProc(t, "/home/you/.local/share/Steam/ubuntu12_32/steam")
	s.start(skipLaunch("Some Game"))
	if len(sys.units) != 1 {
		t.Errorf("a Steam game was not passed to Steam; log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), "Steam itself does not start a running game twice") {
		t.Errorf("log:\n%s", log.String())
	}
}

func TestLAUNCH06_StartIgnoresRunningApps(t *testing.T) {
	sys := &fakeSystemd{active: []string{"app-discord@0123abcd.service"}}
	s, _, _ := newTestStarter(skipApps, sys)
	s.start(launchOf("discord")) // if_running = "start" (default)
	if len(sys.units) != 1 {
		t.Error("if_running = start must always start")
	}
}

func TestLAUNCH07_UnitPatterns(t *testing.T) {
	got := strings.Join(unitPatterns("vivaldi_vivaldi-stable"), " ")
	for _, want := range []string{
		`app-vivaldi_vivaldi\\x2dstable@*.service`, // escaped, with the "\" protected for the glob
		`app-vivaldi_vivaldi-stable@*.service`,
		`app-*-vivaldi_vivaldi-stable-*.scope`,
		`snap.vivaldi.vivaldi-stable-*.scope`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("patterns lack %q: %s", want, got)
		}
	}
}

func TestLAUNCH07_OnlyTransportFailureClosesConnection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		wantClose int32
	}{
		{"connection lost", io.EOF, 1},
		{"method refused", dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{"denied"}), 0},
		{"deadline exceeded", context.DeadlineExceeded, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sys := &fakeSystemd{listErr: tc.err}
			s, _, _ := newTestStarter(skipApps, sys)
			s.procDir = fakeProc(t, "/usr/bin/example")
			check := s.checkRunning(t.Context(), "org.example.App", []string{"example"})
			if !check.running || check.foundBy != foundByProcess {
				t.Errorf("process check did not find the app after listing units failed: %+v", check)
			}
			if n := sys.closed.Load(); n != tc.wantClose {
				t.Errorf("closes = %d, want %d", n, tc.wantClose)
			}
		})
	}
}

// An answer that could not be found is not an answer "no" (LAUNCH-07, ADR 0019
// point 6). When no check finds the app and one failed, Apptrol cannot tell
// whether it runs: with if_running = "skip" it then starts nothing, because
// the owner asked for no second copy, and logs a warning with error.type and
// exception.message (LOG-12) instead of "app not running". A press that does
// nothing is repaired by pressing again or by if_running = "start"; a second
// copy has to be closed by hand.

var errUnitLookup = dbus.NewError("org.freedesktop.DBus.Error.AccessDenied", []any{"lookup refused"})

// wantInconclusive checks that nothing was started and that the log names the
// failed check, not an absent app.
func wantInconclusive(t *testing.T, name string, sys *fakeSystemd, log fmt.Stringer, wantMessage string) {
	t.Helper()
	if len(sys.units) != 0 {
		t.Errorf("%s: started an app although the check failed; log:\n%s", name, log.String())
	}
	if strings.Contains(log.String(), "app not running") {
		t.Errorf("%s: a failed check was logged as an absent app:\n%s", name, log.String())
	}
	for _, want := range []string{
		"could not tell whether the app runs; not started", "level=WARN",
		"error.type=running_check_failed", "exception.message=", wantMessage,
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("%s: log lacks %q:\n%s", name, want, log.String())
		}
	}
}

func TestLAUNCH07_FailedUnitLookupIsNotAnAbsentApp(t *testing.T) {
	// A wrapper and a D-Bus-only app have no process to look for: the units
	// are the only evidence there is.
	for _, id := range []string{"org.example.Flat", "org.example.Bus"} {
		sys := &fakeSystemd{listErr: errUnitLookup}
		s, log, activated := newTestStarter(skipApps, sys)
		s.procDir = fakeProc(t, "/usr/bin/flatpak") // must not count
		s.start(skipLaunch(id))
		wantInconclusive(t, id, sys, log, "lookup refused")
		if len(*activated) != 0 {
			t.Errorf("%s: activated over D-Bus although the check failed", id)
		}
	}
}

func TestLAUNCH07_NoConnectionToSystemdIsNotAnAbsentApp(t *testing.T) {
	sys := &fakeSystemd{}
	s, log, activated := newTestStarter(skipApps, sys)
	s.connect = func(context.Context) (systemd, error) { return nil, errors.New("no session bus") }
	s.start(skipLaunch("org.example.Bus"))
	wantInconclusive(t, "no connection", sys, log, "no session bus")
	if len(*activated) != 0 {
		t.Error("activated over D-Bus although the check failed")
	}
}

func TestLAUNCH07_UnreadableProcessDirectoryIsNotAnAbsentApp(t *testing.T) {
	// The units answered "none", but the process check could not run.
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = filepath.Join(t.TempDir(), "missing")
	s.start(skipLaunch("discord"))
	wantInconclusive(t, "unreadable process directory", sys, log, "missing")
}

func TestLAUNCH07_FailedUnitLookupWithCleanProcessListIsInconclusive(t *testing.T) {
	// Units are the only way to find an app whose wrapper hides its program
	// name, so a process list without a match does not make up for them.
	sys := &fakeSystemd{listErr: errUnitLookup}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = fakeProc(t, "/usr/bin/other")
	s.start(skipLaunch("discord"))
	wantInconclusive(t, "failed unit lookup, no process", sys, log, "lookup refused")
}

func TestLAUNCH07_FoundByProcessDespiteFailedUnitLookup(t *testing.T) {
	// A positive answer stands even when another check failed; the failure is
	// still logged (LOG-12).
	sys := &fakeSystemd{listErr: errUnitLookup}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = fakeProc(t, "/usr/bin/discord")
	s.start(skipLaunch("discord"))
	if len(sys.units) != 0 {
		t.Errorf("started although the process runs; log:\n%s", log.String())
	}
	for _, want := range []string{
		"app already running; not started", "running_found_by=process",
		"a check whether the app runs failed", "error.type=running_check_failed", "lookup refused",
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
}

func TestLAUNCH07_ConfirmedAbsenceStartsWithoutWarning(t *testing.T) {
	// Every check that applies ran and found nothing: that is an answer.
	for id, argv0 := range map[string]string{
		"discord":          "/usr/bin/other",   // units and processes
		"org.example.Flat": "/usr/bin/flatpak", // wrapper: units only
		"org.example.Bus":  "/usr/bin/other",   // D-Bus only: units only
	} {
		sys := &fakeSystemd{}
		s, log, activated := newTestStarter(skipApps, sys)
		s.procDir = fakeProc(t, argv0)
		s.start(skipLaunch(id))
		if len(sys.units)+len(*activated) != 1 {
			t.Errorf("%s: not started; log:\n%s", id, log.String())
		}
		if !strings.Contains(log.String(), "app not running") {
			t.Errorf("%s: log lacks \"app not running\":\n%s", id, log.String())
		}
		for _, bad := range []string{"level=WARN", "error.type"} {
			if strings.Contains(log.String(), bad) {
				t.Errorf("%s: confirmed absence logged %q:\n%s", id, bad, log.String())
			}
		}
	}
}

func TestLAUNCH06_StartDoesNotCheckAndIsNotBlockedByAFailedCheck(t *testing.T) {
	sys := &fakeSystemd{listErr: errUnitLookup}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = filepath.Join(t.TempDir(), "missing")
	s.start(launchOf("discord")) // if_running = "start" (default)
	if len(sys.units) != 1 {
		t.Errorf("if_running = start must always start; log:\n%s", log.String())
	}
	if strings.Contains(log.String(), "error.type=running_check_failed") {
		t.Errorf("checked although if_running = start:\n%s", log.String())
	}
}

// procWith writes a /proc-like folder: each entry is a process of the current
// user with that cmdline; "" is a process that ended (no cmdline any more) and
// "unreadable" a cmdline that cannot be read.
func procWith(t *testing.T, cmdlines ...string) string {
	t.Helper()
	dir := t.TempDir()
	for i, c := range cmdlines {
		p := filepath.Join(dir, strconv.Itoa(os.Getpid()+1000+i))
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		switch c {
		case "":
		case "unreadable":
			// A folder where the file should be fails to read, also as root.
			if err := os.Mkdir(filepath.Join(p, "cmdline"), 0o755); err != nil {
				t.Fatal(err)
			}
		default:
			if err := os.WriteFile(filepath.Join(p, "cmdline"), []byte(c+"\x00"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func TestLAUNCH07_UnreadableProcessIsNotAnAbsentApp(t *testing.T) {
	// The app's own process may be the one that could not be read (LAUNCH-07).
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = procWith(t, "/usr/bin/other", "unreadable")
	s.start(skipLaunch("discord"))
	wantInconclusive(t, "unreadable process", sys, log, "could not read 1 of the processes")
}

func TestLAUNCH07_AMatchStandsBesideAnUnreadableProcess(t *testing.T) {
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = procWith(t, "unreadable", "/usr/bin/discord")
	s.start(skipLaunch("discord"))
	if len(sys.units) != 0 || !strings.Contains(log.String(), "running_found_by=process") {
		t.Errorf("an unreadable process hid the running app; log:\n%s", log.String())
	}
}

func TestLAUNCH07_AProcessThatEndsDuringTheScanIsNoFailure(t *testing.T) {
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = procWith(t, "", "/usr/bin/other")
	s.start(skipLaunch("discord"))
	if len(sys.units) != 1 || !strings.Contains(log.String(), "app not running") || strings.Contains(log.String(), "level=WARN") {
		t.Errorf("a process that ended was taken as a failed check; log:\n%s", log.String())
	}
}

func TestLAUNCH07_EachFailedCheckIsItsOwnRecord(t *testing.T) {
	// Two problems, two records (LOG-13, ADR 0016).
	sys := &fakeSystemd{listErr: errUnitLookup}
	s, log, _ := newTestStarter(skipApps, sys)
	s.procDir = filepath.Join(t.TempDir(), "missing")
	s.start(skipLaunch("discord"))
	if n := strings.Count(log.String(), `msg="a check whether the app runs failed"`); n != 2 {
		t.Errorf("failed-check records = %d, want 2:\n%s", n, log.String())
	}
	for _, line := range strings.Split(strings.TrimSpace(log.String()), "\n") {
		if strings.Contains(line, "lookup refused") && strings.Contains(line, "reading the process list") {
			t.Errorf("one record holds both failures: %s", line)
		}
	}
}
