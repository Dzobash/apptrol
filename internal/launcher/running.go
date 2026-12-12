package launcher

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	sd "github.com/coreos/go-systemd/v22/dbus"
	"github.com/coreos/go-systemd/v22/unit"
)

// Whether an app already runs, for if_running = "skip" (LAUNCH-06,
// LAUNCH-07, ADR 0019 point 6 and its notes). Checked when the button is
// pressed, in two steps:
//
//  1. the systemd user manager's active units with the app's ID in their
//     name: KDE's app-<id>@….service and app-<id>-….scope, Flatpak's
//     app-flatpak-<id>-….scope, Snap's snap.<snap>.<app>-….scope;
//  2. the user's running processes, by the program name of Exec or command.
//
// Tested on the reference system (ADR 0019, note): a Steam game shortcut
// runs `steam steam://rungameid/<n>`, and Steam can live in the game's unit
// after the game has ended, so neither step works for it; Steam itself never
// starts a running game twice, so Steam games are passed on unchecked.
// Programs that only start another one (flatpak, a shell, …) say nothing
// about which app runs, so step 2 is skipped for them.
//
// Three answers, not two (LAUNCH-07, #296): the app runs; it does not run,
// because every check that applies ran and found nothing; or Apptrol cannot
// tell, because a check failed (systemd could not be asked, /proc could not be
// read) and no other check found the app. A failed check is never taken as
// "not running". A positive answer stands even when another check failed.
//
// When Apptrol cannot tell, the app is NOT started. The owner chose
// if_running = "skip" to avoid a second copy, and a wrong guess in one
// direction costs more than in the other: a press that did nothing is put
// right by pressing again (the warning says why it did nothing), while a
// second copy has to be found and closed by hand, and some apps cannot run
// twice. The cost is that a check that fails every time leaves the button
// idle, which is why the warning names the failed check and if_running =
// "start" is the way out. This also follows the other fail-closed rule for
// launchers, the lock screen (LAUNCH-13).

// Ways an app was found running (apptrol.launcher.running_found_by).
const (
	foundByUnit    = "unit"
	foundByProcess = "process"
)

// wrappers start another program; their name does not identify the app.
var wrappers = map[string]bool{
	"flatpak": true, "env": true, "sh": true, "bash": true, "dash": true, "zsh": true, "fish": true,
	"java": true, "xdg-open": true, "gtk-launch": true, "gio": true, "kioclient": true, "kioclient5": true,
	"kde-open": true, "kde-open5": true, "snap": true, "nohup": true, "pkexec": true,
}

func isWrapper(program string) bool {
	return wrappers[program] || strings.HasPrefix(program, "python") || strings.HasPrefix(program, "perl")
}

// isSteamURL reports whether the command hands a steam:// link to Steam,
// as Steam's game shortcuts do.
func isSteamURL(argv []string) bool {
	if len(argv) < 2 || filepath.Base(argv[0]) != "steam" {
		return false
	}
	for _, a := range argv[1:] {
		if strings.HasPrefix(a, "steam://") {
			return true
		}
	}
	return false
}

// unitPatterns are the unit names an app with this ID runs in. KDE writes
// the ID as systemd-escape does (a "-" becomes "\x2d"); Flatpak and Snap use
// it as it is, so both spellings are searched.
func unitPatterns(id string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, name := range []string{globEscape(unit.UnitNameEscape(id)), globEscape(id)} {
		add("app-" + name + "@*.service")   // KDE, Apptrol without a launcher prefix
		add("app-*-" + name + "@*.service") // with a launcher prefix: app-apptrol-…
		add("app-" + name + "-*.scope")
		add("app-*-" + name + "-*.scope") // app-flatpak-<id>-….scope
	}
	if snap, app, ok := strings.Cut(id, "_"); ok && snap != "" && app != "" {
		add("snap." + globEscape(snap) + "." + globEscape(app) + "-*.scope")
	}
	return out
}

// globEscape protects the characters systemd's unit patterns treat as
// special, so an escaped "\x2d" is matched as it is written.
func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}

// runningProcess returns the name of a program of the current user that
// runs under the name, or "". The error says that the process list, or a
// process in it, could not be read, which is not the same as nothing found;
// a match found elsewhere in the list still counts. A process that ends while
// it is looked at is not an error: its folder is gone, that is all.
func runningProcess(procDir, program string) (string, error) {
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return "", fmt.Errorf("reading the process list: %w", err)
	}
	uid, self := uint32(os.Getuid()), os.Getpid()
	var unreadable error // the first process that could not be read
	failed := 0
	skip := func(err error) {
		if !processGone(err) {
			if failed++; unreadable == nil {
				unreadable = err
			}
		}
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(procDir, e.Name())
		info, err := os.Stat(dir)
		if err != nil {
			skip(err)
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Uid != uid {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil {
			skip(err)
			continue
		}
		if len(cmdline) == 0 {
			continue // a kernel thread or a process that is ending
		}
		argv0, _, _ := strings.Cut(string(cmdline), "\x00")
		if filepath.Base(argv0) == program {
			return program, nil
		}
	}
	if unreadable != nil {
		return "", fmt.Errorf("could not read %d of the processes: %w", failed, unreadable)
	}
	return "", nil
}

// processGone reports an error of a process that ended while it was read.
func processGone(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// runningCheck is the outcome of checking whether an app runs.
type runningCheck struct {
	running bool
	foundBy string // foundByUnit or foundByProcess
	what    string // the unit or the program found
	checked string // what was looked at, for the log
	steam   bool   // a Steam game: not checked, Steam decides
	// failed says why checks could not be made, one error per check. With
	// running they are only logged; without it the app may still run
	// (inconclusive). Each is its own log record (LOG-13).
	failed []error
}

// inconclusive reports that Apptrol cannot tell whether the app runs: a check
// failed and no other check found it. Steam games are not checked at all.
func (c runningCheck) inconclusive() bool {
	return !c.running && !c.steam && len(c.failed) > 0
}

// checkRunning looks for an app with the desktop ID (or a command's unit
// name) and program.
func (s *Starter) checkRunning(ctx context.Context, id string, argv []string) runningCheck {
	if isSteamURL(argv) {
		return runningCheck{steam: true}
	}
	patterns := unitPatterns(id)
	c := runningCheck{checked: "units " + strings.Join(patterns, ", ")}
	sys, err := s.conn(ctx)
	var names []sd.UnitStatus
	if err == nil {
		names, err = sys.ListUnitsByPatternsContext(ctx, []string{"active"}, patterns)
	}
	switch {
	case err != nil:
		if sys != nil && systemdTransportError(sys, err) {
			s.dropConn(sys, err)
		}
		c.checked += " (could not ask systemd)"
		c.failed = append(c.failed, fmt.Errorf("asking systemd for the app's units: %w", err))
	case len(names) > 0:
		return runningCheck{running: true, foundBy: foundByUnit, what: names[0].Name}
	}
	if len(argv) == 0 {
		return c // started over D-Bus: no program to look for
	}
	program := filepath.Base(argv[0])
	if isWrapper(program) {
		c.checked += "; no process check: " + program + " only starts another program"
		return c
	}
	c.checked += "; processes named " + program
	p, err := runningProcess(s.procDir, program)
	if err != nil {
		c.checked += " (could not read the process list)"
		c.failed = append(c.failed, err)
		return c
	}
	if p != "" {
		// Found, whatever failed before: c.failed stays, to be logged.
		c.running, c.foundBy, c.what = true, foundByProcess, p
	}
	return c
}
