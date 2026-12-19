package launcher

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	sd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// fakeSystemd records the units it is asked to start.
type fakeSystemd struct {
	mu                 sync.Mutex
	units              []string
	props              [][]sd.Property
	result             string // the start job's result; "" = "done"
	refuse             string // a property name it does not know, like systemd < 250
	callErr            error
	listErr            error
	active             []string // names of active units, for the running check
	startWithoutResult func()   // accept the start request without delivering a job result
	disconnected       atomic.Bool
	closed             atomic.Int32
}

// ListUnitsByPatternsContext matches like systemd: globs, "\" escapes.
func (f *fakeSystemd) ListUnitsByPatternsContext(_ context.Context, _, patterns []string) ([]sd.UnitStatus, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	var out []sd.UnitStatus
	for _, name := range f.active {
		for _, p := range patterns {
			if ok, _ := path.Match(p, name); ok {
				out = append(out, sd.UnitStatus{Name: name, ActiveState: "active"})
				break
			}
		}
	}
	return out, nil
}

func (f *fakeSystemd) StartTransientUnitContext(_ context.Context, name, _ string, props []sd.Property, ch chan<- string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.units = append(f.units, name)
	f.props = append(f.props, props)
	if f.callErr != nil {
		return 0, f.callErr
	}
	for _, p := range props {
		if p.Name == f.refuse && f.refuse != "" {
			// The reply systemd 245 to 249 sends for a property it does not know (see the old-systemd test).
			return 0, dbus.Error{Name: "org.freedesktop.DBus.Error.PropertyReadOnly",
				Body: []any{"Cannot set property " + f.refuse + ", or unknown property."}}
		}
	}
	if f.startWithoutResult != nil {
		f.startWithoutResult()
		return 1, nil
	}
	result := f.result
	if result == "" {
		result = "done"
	}
	ch <- result
	return 1, nil
}

func (f *fakeSystemd) Connected() bool { return !f.disconnected.Load() && f.closed.Load() == 0 }
func (f *fakeSystemd) Close()          { f.closed.Add(1) }

func (f *fakeSystemd) prop(i int, name string) any {
	for _, p := range f.props[i] {
		if p.Name == name {
			return p.Value.Value()
		}
	}
	return nil
}

func newTestStarter(apps Apps, sys *fakeSystemd) (*Starter, *bytes.Buffer, *[]string) {
	var log bytes.Buffer
	var activated []string
	s := NewStarter(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	s.apps = func(string) Apps { return apps }
	s.connect = func(context.Context) (systemd, error) { return sys, nil }
	s.activate = func(_ context.Context, id string) error { activated = append(activated, id); return nil }
	return s, &log, &activated
}

var testApps = Apps{
	"firefox_firefox": {ID: "firefox_firefox", Name: "Firefox", Exec: "/snap/bin/firefox %u"},
	"My Game":         {ID: "My Game", Name: "My Game", Exec: `steam steam://rungameid/1`},
	"org.example.Bus": {ID: "org.example.Bus", Name: "Bus app", DBusActivatable: true},
	"broken":          {ID: "broken", Name: "Broken", Exec: `app "open`, Path: "/x/broken.desktop"},
}

func launchOf(id string, cmd ...string) mixer.LaunchApp {
	return mixer.LaunchApp{Button: mixer.LED{Transport: mixer.Record}, Launch: mixer.Launch{DesktopID: id, Command: cmd}}
}

// execArgs reads the arguments of go-systemd's ExecStart value, whose type
// is not exported.
func execArgs(v any) []string {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice || rv.Len() != 1 {
		return nil
	}
	args, _ := rv.Index(0).FieldByName("Args").Interface().([]string)
	return args
}

var unitPattern = regexp.MustCompile(`^app-apptrol-.+@[0-9a-f]{8}\.service$`)

func TestLAUNCH04_AnAppStartsInATransientUnit(t *testing.T) {
	sys := &fakeSystemd{}
	s, log, _ := newTestStarter(testApps, sys)
	s.start(launchOf("firefox_firefox"))
	if len(sys.units) != 1 || !unitPattern.MatchString(sys.units[0]) || !strings.Contains(sys.units[0], "firefox_firefox") {
		t.Fatalf("units = %v", sys.units)
	}
	if got := execArgs(sys.prop(0, "ExecStart")); strings.Join(got, " ") != "/snap/bin/firefox" {
		t.Errorf("ExecStart = %+v, want the parsed Exec line (LAUNCH-03)", sys.prop(0, "ExecStart"))
	}
	for name, want := range map[string]string{"CollectMode": "inactive-or-failed", "Type": "exec", "ExitType": "cgroup"} {
		if got := sys.prop(0, name); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	for _, want := range []string{"starting app", "apptrol.launcher.unit=app-apptrol-firefox_firefox@", "apptrol.component=launcher"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, log.String())
		}
	}
}

func TestLAUNCH04_UnitNamesAreEscaped(t *testing.T) {
	name := UnitName("My Game")
	if !unitPattern.MatchString(name) || strings.Contains(name, " ") || !strings.Contains(name, `My\x20Game`) {
		t.Errorf("UnitName(My Game) = %q", name)
	}
	if first, second := UnitName("x"), UnitName("x"); first == second {
		t.Error("two starts of one app got the same unit name")
	}
}

func TestLAUNCH05_CommandsRunWithoutAShellAndExpandHome(t *testing.T) {
	sys := &fakeSystemd{}
	s, _, _ := newTestStarter(testApps, sys)
	home, _ := os.UserHomeDir()
	s.start(launchOf("", "~/bin/tool", "--file", "~/x", "a~/b"))
	want := []string{home + "/bin/tool", "--file", home + "/x", "a~/b"}
	if got := execArgs(sys.prop(0, "ExecStart")); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("ExecStart = %q, want %q", got, want)
	}
	if !strings.Contains(sys.units[0], "app-apptrol-tool@") {
		t.Errorf("unit = %s, want the program's name", sys.units[0])
	}
}

func TestLAUNCH03_DBusActivatableAppsAreActivated(t *testing.T) {
	sys := &fakeSystemd{}
	s, _, activated := newTestStarter(testApps, sys)
	s.start(launchOf("org.example.Bus"))
	if len(*activated) != 1 || (*activated)[0] != "org.example.Bus" || len(sys.units) != 0 {
		t.Errorf("activated %v, units %v", *activated, sys.units)
	}
}

func TestLAUNCH11_FailuresAreLogged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		launch mixer.LaunchApp
		sys    *fakeSystemd
		want   string
	}{
		{"not installed", launchOf("com.example.Gone"), &fakeSystemd{}, "is not installed"},
		{"bad Exec", launchOf("broken"), &fakeSystemd{}, "a quote is not closed"},
		{"job failed", launchOf("firefox_firefox"), &fakeSystemd{result: "failed"}, "start job"},
		{"systemd refuses", launchOf("firefox_firefox"), &fakeSystemd{callErr: errors.New("access denied")}, "access denied"},
	} {
		s, log, _ := newTestStarter(testApps, tc.sys)
		s.start(tc.launch)
		for _, want := range []string{"app could not be started", "error.type=app_start_failed", tc.want} {
			if !strings.Contains(log.String(), want) {
				t.Errorf("%s: log lacks %q:\n%s", tc.name, want, log.String())
			}
		}
	}
}

// TestLAUNCH02_APressLogsOnlyItsOwnRejectedDesktopFile: a press for a
// desktop ID whose file broke after the start logs the desktop_file_unreadable
// warning that explains the later app_start_failed, the same record as the
// startup and reload discovery; a press for another app stays quiet about
// that file, so press logs keep to the pressed app instead of repeating the
// warnings of every rejected file on the system (LAUNCH-02, ADR 0019, #269).
func TestLAUNCH02_APressLogsOnlyItsOwnRejectedDesktopFile(t *testing.T) {
	// A desktop file that broke after the start: the walk finds the symlink,
	// but it cannot be opened. A healthy app is installed next to it.
	home, _, _, _ := dataDirs(t)
	t.Setenv("XDG_DATA_DIRS", t.TempDir()) // keep the real system folders out of the test
	if err := os.MkdirAll(filepath.Join(home, "applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "applications", "gone.desktop"),
		filepath.Join(home, "applications", "ghost.desktop")); err != nil {
		t.Fatal(err)
	}
	writeDesktop(t, home, "good.desktop", entry("Good", "true"))
	// NewStarter's own apps function runs the discovery, so the press warns
	// about the rejected file with the same record as at startup (ADR 0016:
	// the attributes keep their OpenTelemetry names). systemd and D-Bus stay
	// fake, so nothing reaches the host.
	var log bytes.Buffer
	s := NewStarter(slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	s.connect = func(context.Context) (systemd, error) { return &fakeSystemd{}, nil }
	s.activate = func(context.Context, string) error { return nil }

	// A press for the broken app logs its warning and its failure (LAUNCH-02).
	s.start(launchOf("ghost"))
	out := log.String()
	for _, want := range []string{
		"desktop file could not be read; the app counts as not installed",
		"ghost.desktop", "error.type=desktop_file_unreadable",
		"apptrol.component=launcher",
		// The press fails on the file the warning explains (LAUNCH-02).
		"app could not be started", "error.type=app_start_failed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("a press for the broken app: log lacks %q:\n%s", want, out)
		}
	}

	// A press for another app logs nothing about the unrelated broken file;
	// it starts, so press logs stay about the pressed app only (#269).
	log.Reset()
	s.start(launchOf("good"))
	out = log.String()
	if !strings.Contains(out, "starting app") {
		t.Errorf("a press for the healthy app: log lacks \"starting app\":\n%s", out)
	}
	for _, unwanted := range []string{
		"ghost", "desktop file could not be read", "desktop_file_unreadable",
		"app could not be started",
	} {
		if strings.Contains(out, unwanted) {
			t.Errorf("a press for the healthy app: log has %q:\n%s", unwanted, out)
		}
	}
}

func TestLAUNCH04_OldSystemdWithoutExitType(t *testing.T) {
	sys := &fakeSystemd{refuse: "ExitType"}
	s, log, _ := newTestStarter(testApps, sys)
	s.start(launchOf("firefox_firefox"))
	if len(sys.units) != 2 || sys.prop(1, "ExitType") != nil {
		t.Errorf("units %v; want a second try without ExitType", sys.units)
	}
	if strings.Contains(log.String(), "could not be started") {
		t.Errorf("the second try failed:\n%s", log.String())
	}
}

// TestLAUNCH04_OnlyTheOldSystemdRefusalRetriesWithoutExitType checks that the
// second try without ExitType follows only systemd's own refusal of that
// property: the D-Bus error name and the exact message of systemd 245 to 249
// (src/core/dbus-unit.c). A refusal that merely mentions ExitType gets no
// second try, so the press reports its real failure (LAUNCH-04, ADR 0019).
func TestLAUNCH04_OnlyTheOldSystemdRefusalRetriesWithoutExitType(t *testing.T) {
	for name, refusal := range map[string]error{
		"plain error with systemd's text": errors.New("Cannot set property ExitType, or unknown property."),
		"invalid argument naming ExitType": dbus.Error{Name: "org.freedesktop.DBus.Error.InvalidArgs",
			Body: []any{"Invalid value for ExitType"}},
		"read-only refusal of another property": dbus.Error{Name: "org.freedesktop.DBus.Error.PropertyReadOnly",
			Body: []any{"Cannot set property Description, or unknown property."}},
	} {
		t.Run(name, func(t *testing.T) {
			sys := &fakeSystemd{callErr: refusal}
			s, log, _ := newTestStarter(testApps, sys)
			s.start(launchOf("firefox_firefox"))
			if len(sys.units) != 1 {
				t.Errorf("units %v; want no second try", sys.units)
			}
			if !strings.Contains(log.String(), "could not be started") {
				t.Errorf("want the refusal logged as a failed start, got log:\n%s", log.String())
			}
		})
	}
}

func TestLAUNCH11_JobFailureKeepsConnection(t *testing.T) {
	sys := &fakeSystemd{result: "failed"}
	s, log, _ := newTestStarter(testApps, sys)
	dials := 0
	s.connect = func(context.Context) (systemd, error) {
		dials++
		return sys, nil
	}

	s.start(launchOf("", "missing-apptrol-test-program"))
	sys.result = "done"
	s.start(launchOf("", "true"))
	if dials != 1 || sys.closed.Load() != 0 || len(sys.units) != 2 {
		t.Fatalf("dials = %d, closes = %d, starts = %d; want 1, 0, 2", dials, sys.closed.Load(), len(sys.units))
	}
	if failures := strings.Count(log.String(), "app could not be started"); failures != 1 {
		t.Errorf("want exactly one failed start, got log:\n%s", log.String())
	}
}

func TestLAUNCH04_TransportFailureClosesOnlyFailedConnection(t *testing.T) {
	ctx := t.Context()
	failed := &fakeSystemd{callErr: dbus.ErrClosed}
	replacement := &fakeSystemd{}
	s, log, _ := newTestStarter(testApps, failed)

	if err := s.startUnit(ctx, "app-example.service", "example", []string{"true"}); !errors.Is(err, dbus.ErrClosed) {
		t.Fatalf("failed start = %v, want a closed connection error", err)
	}
	if n := failed.closed.Load(); n != 1 {
		t.Fatalf("closes of failed connection = %d, want 1", n)
	}
	s.connect = func(context.Context) (systemd, error) { return replacement, nil }
	if err := s.startUnit(ctx, "app-example.service", "example", []string{"true"}); err != nil {
		t.Fatalf("start with replacement: %v", err)
	}
	s.dropConn(failed, dbus.ErrClosed) // a second call on the old connection reports its failure late
	got, err := s.conn(ctx)
	if got != replacement || err != nil || failed.closed.Load() != 1 || replacement.closed.Load() != 0 {
		t.Fatalf("cached = %v, error = %v, closes = %d (old) / %d (new)",
			got, err, failed.closed.Load(), replacement.closed.Load())
	}
	if n := strings.Count(log.String(), "dropped the systemd user manager connection"); n != 1 ||
		!strings.Contains(log.String(), "error.type=desktop_bus_lost") ||
		!strings.Contains(log.String(), dbus.ErrClosed.Error()) {
		t.Errorf("want one drop record with its cause, got log:\n%s", log.String())
	}
}

func TestLAUNCH04_ReconnectsAfterDisconnectBetweenPresses(t *testing.T) {
	first := &fakeSystemd{}
	replacement := &fakeSystemd{}
	s, log, _ := newTestStarter(testApps, first)
	s.start(launchOf("", "true"))
	first.disconnected.Store(true)
	s.connect = func(context.Context) (systemd, error) { return replacement, nil }
	s.start(launchOf("", "true"))
	if n := first.closed.Load(); n != 1 || len(first.units) != 1 || len(replacement.units) != 1 {
		t.Fatalf("old closes = %d, starts = %d (old) / %d (new); want 1, 1, 1",
			n, len(first.units), len(replacement.units))
	}
	if strings.Contains(log.String(), "app could not be started") ||
		strings.Count(log.String(), "connected to the systemd user manager") != 2 {
		t.Errorf("want both presses to start after connecting, got log:\n%s", log.String())
	}
	if !strings.Contains(log.String(), `exception.message="cached systemd connection is already closed"`) {
		t.Errorf("want the drop record to report the closed cached connection, got log:\n%s", log.String())
	}
}

func TestLAUNCH11_LostJobSignalConnectionIsClosed(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	failed := &fakeSystemd{}
	failed.startWithoutResult = func() {
		failed.disconnected.Store(true)
		cancel()
	}
	s, _, _ := newTestStarter(testApps, failed)
	err := s.startUnit(ctx, "app-example.service", "example", []string{"true"})
	if err == nil || !strings.Contains(err.Error(), "did not start app-example.service in time") {
		t.Fatalf("start error = %v, want a job wait error", err)
	}
	if n := failed.closed.Load(); n != 1 {
		t.Fatalf("closes after the signal connection was lost = %d, want 1", n)
	}
	replacement := &fakeSystemd{}
	s.connect = func(context.Context) (systemd, error) { return replacement, nil }
	if err := s.startUnit(t.Context(), "app-example.service", "example", []string{"true"}); err != nil {
		t.Fatalf("start with replacement: %v", err)
	}
}
