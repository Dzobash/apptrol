package launcher

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/coreos/go-systemd/v22/unit"
	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// startTimeout bounds the systemd connection and start job (LAUNCH-04, LAUNCH-11, ADR 0019).
const startTimeout = 10 * time.Second

// Starter starts the apps of launcher buttons. systemd starts each one in a
// transient unit of its own, so it is never a child of Apptrol and keeps
// running when Apptrol stops or restarts (LAUNCH-04, ADR 0019).
type Starter struct {
	log  *slog.Logger
	apps func(desktopID string) Apps // the installed apps, read on every press: an app may be installed later

	mu         sync.Mutex
	systemd    systemd       // shared by presses until the transport fails (LAUNCH-04, ADR 0019)
	connecting chan struct{} // closed when the in-flight connection attempt finishes
	connect    func(ctx context.Context) (systemd, error)
	// activate starts a DBusActivatable app without Exec (LAUNCH-03).
	activate func(ctx context.Context, desktopID string) error
	procDir  string // where the running processes are listed: /proc
}

// NewStarter returns a Starter for the user's systemd and session bus. The
// installed apps are read with the starter's logger on every press, so a
// press whose desktop file broke after the start logs the same
// desktop_file_unreadable warning as at startup and on a reload, explaining
// the app_start_failed that follows (LAUNCH-02, ADR 0019, #269). A press
// logs about the pressed app's own desktop file only; every other rejected
// file stays with the startup and reload records, so presses do not repeat
// those warnings on every press.
func NewStarter(log *slog.Logger) *Starter {
	log = log.With(logattr.Component(logattr.Launcher))
	return &Starter{log: log,
		apps: func(desktopID string) Apps {
			return find(log, DataDirs(), func(id string) bool { return id == desktopID })
		},
		connect: connectSystemd, activate: activateDBus, procDir: "/proc"}
}

// Result is what became of a launcher press (OSD-07).
type Result uint8

const (
	// Started says that systemd or the app's D-Bus service took the start.
	Started Result = iota + 1
	// AlreadyRunning says that the app was found running and is skipped (LAUNCH-07).
	AlreadyRunning
	// Inconclusive says that it is not known whether the app runs, so it is not started
	// (LAUNCH-07).
	Inconclusive
	// Failed says that the app could not be started (LAUNCH-11).
	Failed
)

// Outcome is the result of a launcher press with the name that the screen may show
// for it (OSD-07, OSD-08).
type Outcome struct {
	Result  Result
	Name    ShownName
	Command bool // a command launcher, not an app
}

// Launch starts the app of a launcher button without waiting for it; what
// happens is logged (LAUNCH-01, LAUNCH-11). report, if not nil, gets the one
// outcome of the press, on another goroutine (OSD-07).
func (s *Starter) Launch(l mixer.LaunchApp, report func(Outcome)) {
	go func() {
		o := s.start(l)
		if report != nil {
			report(o)
		}
	}()
}

// start does the work of Launch; tests call it directly.
func (s *Starter) start(l mixer.LaunchApp) Outcome {
	// The limit covers finding the desktop file too (LAUNCH-11).
	ctx, cancel := context.WithTimeout(context.Background(), startTimeout)
	defer cancel()
	var apps Apps // read once per press: also for the name (LAUNCH-02)
	if l.Launch.DesktopID != "" {
		apps = s.apps(l.Launch.DesktopID)
	}
	return Outcome{Result: s.run(ctx, l, apps), Name: DisplayName(l.Launch, l.Launch.Name, apps),
		Command: l.Launch.DesktopID == ""}
}

func (s *Starter) run(ctx context.Context, l mixer.LaunchApp, apps Apps) Result {
	attrs := []any{logattr.KeyButton, l.Button.String()}
	if l.Launch.DesktopID != "" {
		attrs = append(attrs, logattr.KeyLauncherDesktopID, l.Launch.DesktopID)
	} else {
		attrs = append(attrs, logattr.KeyLauncherCommand, strings.Join(l.Launch.Command, " "))
	}
	fail := func(err error) Result {
		s.log.Error("app could not be started", append(attrs, logattr.Error(logattr.ErrAppStart, err))...)
		return Failed
	}

	argv, name, err := command(l.Launch, apps)
	if (err == nil || errors.Is(err, errActivate)) && l.Launch.SkipIfRunning {
		if r := s.alreadyRunning(ctx, name, argv, attrs); r != 0 {
			return r
		}
	}
	if errors.Is(err, errActivate) {
		s.log.Info("starting app", append(attrs, logattr.KeyLauncherUnit, "dbus-activation")...)
		if err := s.activate(ctx, l.Launch.DesktopID); err != nil {
			return fail(err)
		}
		return Started
	}
	if err != nil {
		return fail(err)
	}
	unitName := UnitName(name)
	s.log.Info("starting app", append(attrs, logattr.KeyLauncherUnit, unitName)...)
	if err := s.startUnit(ctx, unitName, name, argv); err != nil {
		return fail(err)
	}
	return Started
}

// alreadyRunning checks whether the app runs, for if_running = "skip", and
// logs the outcome with how it was found or what was checked (LAUNCH-07). It
// returns 0 when the app is to be started, AlreadyRunning when it runs, and
// Inconclusive when a failed check leaves it unknown whether it runs (see
// running.go for why unknown means "do not start"). A failed check is logged with error.type and
// exception.message even when another check found the app (LOG-12).
func (s *Starter) alreadyRunning(ctx context.Context, name string, argv []string, attrs []any) Result {
	c := s.checkRunning(ctx, name, argv)
	for _, err := range c.failed {
		// One record per failed check (LOG-13). If another check found the
		// app, the answer stands.
		s.log.Warn("a check whether the app runs failed", append(attrs,
			logattr.KeyLauncherChecked, c.checked, logattr.Error(logattr.ErrRunningCheck, err))...)
	}
	switch {
	case c.steam:
		s.log.Debug("not checked whether the app runs: Steam itself does not start a running game twice", attrs...)
		return 0
	case c.inconclusive():
		s.log.Warn("could not tell whether the app runs; not started (if_running = \"start\" always starts it)",
			append(attrs, logattr.KeyLauncherChecked, c.checked)...)
		return Inconclusive
	case !c.running:
		s.log.Debug("app not running", append(attrs, logattr.KeyLauncherChecked, c.checked)...)
		return 0
	case c.foundBy == foundByUnit:
		s.log.Info("app already running; not started", append(attrs,
			logattr.KeyLauncherRunningFoundBy, c.foundBy, logattr.KeyLauncherRunningUnit, c.what)...)
	default:
		s.log.Info("app already running; not started", append(attrs,
			logattr.KeyLauncherRunningFoundBy, c.foundBy, logattr.KeyExecutableName, c.what)...)
	}
	return AlreadyRunning
}

// errActivate says that the app is started over D-Bus, not by a command.
var errActivate = errors.New("start by D-Bus activation")

// command returns the program and arguments to run and the name for the
// unit: the desktop ID, or a command's program name.
func command(l mixer.Launch, apps Apps) (argv []string, name string, err error) {
	if l.DesktopID == "" {
		if len(l.Command) == 0 {
			return nil, "", errors.New("the launcher has neither app nor command")
		}
		argv = make([]string, len(l.Command))
		for i, a := range l.Command {
			argv[i] = expandHome(a) // LAUNCH-05
		}
		return argv, filepath.Base(argv[0]), nil
	}
	app, ok := apps[l.DesktopID]
	if !ok {
		return nil, "", fmt.Errorf("desktop ID %q is not installed (`apptrol list apps` shows the installed ones)", l.DesktopID)
	}
	if app.Exec == "" {
		if app.DBusActivatable {
			return nil, l.DesktopID, errActivate // the ID still names its units
		}
		return nil, "", fmt.Errorf("%s has no Exec line", app.Path)
	}
	argv, err = ParseExec(app.Exec, app.Name)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", app.Path, err)
	}
	return argv, l.DesktopID, nil
}

// expandHome expands "~/" at the start of an argument, as in the
// configuration's paths.
func expandHome(a string) string {
	if !strings.HasPrefix(a, "~/") {
		return a
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return a
	}
	return filepath.Join(home, a[2:])
}

// UnitName is the transient unit an app runs in, following systemd's
// convention for desktop apps: app-apptrol-<id>@<random>.service. The id is
// escaped as systemd-escape does, so desktop IDs with spaces work too.
func UnitName(id string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "app-apptrol-" + unit.UnitNameEscape(id) + "@" + hex.EncodeToString(b) + ".service"
}

// unitProperties describe the unit. Type=exec makes a program that cannot be
// run fail the start (LAUNCH-11); ExitType=cgroup keeps the unit while any of
// its processes runs, so an app started through a wrapper that exits is not
// stopped with it; finished units are removed (CollectMode).
func unitProperties(desc string, argv []string, modern bool) []sd.Property {
	props := []sd.Property{
		sd.PropDescription(desc),
		sd.PropExecStart(argv, false),
		{Name: "CollectMode", Value: dbus.MakeVariant("inactive-or-failed")},
	}
	if modern {
		props = append(props,
			sd.Property{Name: "Type", Value: dbus.MakeVariant("exec")},
			sd.Property{Name: "ExitType", Value: dbus.MakeVariant("cgroup")})
	}
	return props
}

// startUnit asks systemd to start the unit and waits for the job to report
// whether the app could run (LAUNCH-04, LAUNCH-11, ADR 0019).
func (s *Starter) startUnit(ctx context.Context, unitName, desc string, argv []string) error {
	sys, err := s.conn(ctx)
	if err != nil {
		return err
	}
	err = startJob(ctx, sys, unitName, "Apptrol: "+desc, argv)
	if systemdTransportError(sys, err) {
		s.dropConn(sys, err)
	}
	return err
}

// systemd < 250 answers a transient unit with this D-Bus error when it does not
// know ExitType: the error name and the exact message of systemd 245 to 249
// (src/core/dbus-unit.c at those tags).
const (
	errPropertyReadOnly = "org.freedesktop.DBus.Error.PropertyReadOnly"
	errExitTypeUnknown  = "Cannot set property ExitType, or unknown property."
)

// refusesExitType reports whether systemd refused the request only because it
// does not know ExitType. A refusal that merely mentions ExitType is another
// error and gets no second try (LAUNCH-04, ADR 0019).
func refusesExitType(err error) bool {
	var dbusErr dbus.Error
	return errors.As(err, &dbusErr) && dbusErr.Name == errPropertyReadOnly && dbusErr.Error() == errExitTypeUnknown
}

func startJob(ctx context.Context, sys systemd, unitName, desc string, argv []string) error {
	done := make(chan string, 1)
	_, err := sys.StartTransientUnitContext(ctx, unitName, "fail", unitProperties(desc, argv, true), done)
	// systemd older than 250 rejects ExitType. Retry the request without the
	// newer properties only when systemd itself refused that property (LAUNCH-04, ADR 0019).
	if err != nil && refusesExitType(err) && !systemdTransportError(sys, err) {
		_, err = sys.StartTransientUnitContext(ctx, unitName, "fail", unitProperties(desc, argv, false), done)
	}
	if err != nil {
		return err
	}
	select {
	case result := <-done:
		if result != "done" {
			return fmt.Errorf("systemd start job %s: %s (journalctl --user -u %s shows why)", unitName, result, unitName)
		}
		return nil
	case <-ctx.Done():
		return fmt.Errorf("systemd did not start %s in time", unitName)
	}
}

// activateDBus starts an app through org.freedesktop.Application.Activate:
// its bus name is the desktop ID, its object path the ID with "." as "/" and
// "-" as "_" (Desktop Entry specification, D-Bus activation).
func activateDBus(ctx context.Context, desktopID string) error {
	addr, err := desktop.SessionBusAddress()
	if err != nil {
		return err
	}
	c, err := dbus.Connect(addr, dbus.WithContext(ctx))
	if err != nil {
		return err
	}
	defer c.Close()
	path := dbus.ObjectPath("/" + strings.NewReplacer(".", "/", "-", "_").Replace(desktopID))
	return c.Object(desktopID, path).CallWithContext(ctx, "org.freedesktop.Application.Activate", 0,
		map[string]dbus.Variant{}).Err
}
