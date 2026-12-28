// Command apptrol controls per-application volume on Linux with a MIDI controller.
//
// Usage:
//
//	apptrol [flags] [command]
//
// Commands:
//
//	run      run the service (default)
//	list     show playing apps and input and output devices with the names
//	         used for matching; playing, inputs or outputs shows only that section
//	list apps [search]
//	         show installed apps with the desktop IDs used by launchers
//	check    validate the configuration file and exit
//	test     show what the controller sends and light its buttons, to check it
//	version  print version information
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"text/tabwriter"

	"github.com/Dzobash/apptrol/internal/audio/pulse"
	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/controller/rawmidi"
	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/logging"
	"github.com/Dzobash/apptrol/internal/service"
	"github.com/Dzobash/apptrol/internal/session"
	"github.com/Dzobash/apptrol/internal/state"
	"github.com/Dzobash/apptrol/internal/systemd"
	"github.com/Dzobash/apptrol/internal/version"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run parses arguments and dispatches to a command. It returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	return runWith(context.Background(), args, stdout, stderr)
}

func runWith(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("apptrol", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "", "path to the configuration file (default: ~/.config/apptrol/config.toml)")
	showVersion := fs.Bool("version", false, "print version information and exit")
	logLevel := fs.String("log-level", "", "log level for this run only: debug, info, warn or error\n(default: [log] level in the configuration, which stays unchanged)")
	fs.Usage = func() {
		fmt.Fprint(stderr, `Usage: apptrol [flags] [command]

Commands:
  run      run the service (default)
  list     show playing apps and input and output devices with the names
           used for matching; playing, inputs or outputs shows only that section
  list apps [search]
           show installed apps with the desktop IDs used by launchers
  check    validate the configuration file and exit
  test     show what the controller sends and light its buttons, to check it
  version  print version information

Flags:
`)
		fs.PrintDefaults()
	}

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if *showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}

	// --log-level is checked before anything starts (LOG-16).
	var level *slog.Level
	if *logLevel != "" {
		l, err := logging.ParseLevel(*logLevel)
		if err != nil {
			fmt.Fprintf(stderr, "apptrol: --log-level %q is not valid (use debug, info, warn or error)\n", *logLevel)
			return 2
		}
		level = &l
	}

	cmd := "run"
	if fs.NArg() > 0 {
		cmd = fs.Arg(0)
	}
	// The word after `list` picks a section of the listing (LAUNCH-16); only
	// `list apps [search]` takes a further argument (LAUNCH-09).
	listApps := false
	search := ""
	section := sectionAll
	if cmd == "list" && fs.NArg() > 1 {
		word := fs.Arg(1)
		s, isSection := listSectionOf(word)
		switch {
		case word == "apps":
			listApps = true
			search = fs.Arg(2)
			if fs.NArg() > 3 {
				fmt.Fprintf(stderr, "apptrol: unexpected arguments after %q: %v\n", "list apps", fs.Args()[2:])
				return 2
			}
		case isSection:
			section = s
			if fs.NArg() > 2 {
				fmt.Fprintf(stderr, "apptrol: unexpected arguments after %q: %v\n", "list "+word, fs.Args()[2:])
				return 2
			}
		default:
			// Name the valid words, so a typo needs a one-word fix (LAUNCH-16).
			fmt.Fprintf(stderr, "apptrol: unknown word %q after \"list\" (apps, outputs, inputs or playing)\n", word)
			return 2
		}
	} else if fs.NArg() > 1 && cmd != "list" {
		// No other command takes arguments.
		fmt.Fprintf(stderr, "apptrol: unexpected arguments after %q: %v\n", cmd, fs.Args()[1:])
		return 2
	}

	var err error
	switch cmd {
	case "run":
		err = cmdRun(*configPath, level, *logLevel)
	case "list":
		if listApps {
			err = cmdListApps(stdout, search, appsInstalled(stderr))
			break
		}
		listCtx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stop()
		listFn := func() (*pulse.Listing, error) { return pulse.List(listCtx, "") }
		if section != sectionAll {
			// One section alone, e.g. `apptrol list outputs` (LAUNCH-16).
			err = cmdListSection(*configPath, stdout, listFn, section)
		} else {
			err = cmdList(*configPath, stdout, listFn)
		}
		if errors.Is(err, context.Canceled) {
			return 130
		}
	case "check":
		err = cmdCheck(*configPath, stdout, stderr)
	case "test":
		err = runTest(*configPath, level, stdout, stderr)
	case "version":
		fmt.Fprintln(stdout, version.String())
		return 0
	default:
		fmt.Fprintf(stderr, "apptrol: unknown command %q\n\n", cmd)
		fs.Usage()
		return 2
	}

	if err != nil {
		fmt.Fprintf(stderr, "apptrol %s: %v\n", cmd, err)
		return 1
	}
	return 0
}

// cmdRun runs the service until SIGTERM or Ctrl+C. level, if not nil, is the
// --log-level override; levelName is its name for the start record.
func cmdRun(configPath string, level *slog.Level, levelName string) error {
	path, err := resolveConfigPath(configPath)
	if err != nil {
		return err
	}
	statePath, err := defaultStatePath()
	if err != nil {
		return err
	}
	// Log to the journal (or the terminal) until the configuration says otherwise.
	logs, err := logging.New(defaultLog, logging.Options{Level: level})
	if err != nil {
		return err
	}
	defer func() { _ = logs.Close() }()
	log := logs.Logger()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	bus := desktop.New(log, "")
	return service.Run(ctx, service.Options{
		ConfigPath:   path,
		StatePath:    statePath,
		Log:          log,
		Logs:         logs,
		LogLevelFlag: levelName,
		Audio:        pulse.New(log, ""),
		Desktop:      bus,
		Display:      bus.OSD(),                                 // on the same connection (ADR 0052)
		Session:      session.New(log, "", bus.OSD().SetScreen), // before its events (OSD-09)
		Launcher:     launcher.NewStarter(log),
		Status:       systemd.New(log), // the Status line of `systemctl status` (SVC-13)
		NewController: func(port string) service.Controller {
			return rawmidi.New(log, port)
		},
	})
}

// defaultLog is used before a configuration is loaded, and by `apptrol test`.
var defaultLog = config.Log{Level: "info", Outputs: []string{config.OutputJournald},
	Journald: config.JournaldOutput{Format: "text"}}

// printButtons lists the buttons the layout sets (CFG-13); the others keep
// their defaults.
func printButtons(w io.Writer, l config.Layout) error {
	if len(l.Buttons) == 0 {
		return nil
	}
	names := make([]string, 0, len(l.Buttons))
	for n := range l.Buttons {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintln(w, "Buttons:")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, n := range names {
		b := l.Buttons[n]
		what := b.Mode
		switch {
		case b.App != "":
			what = "starts " + b.App
		case len(b.Command) > 0:
			what = "runs " + strings.Join(b.Command, " ")
		}
		if b.Launcher() && b.IfRunning == config.IfRunningSkip {
			what += ", unless it runs"
		}
		if b.Label != nil {
			// The launcher's optional name, shown in its on-screen feedback
			// (OSD-06, ADR 0052). %q keeps one button on one line even when
			// the name carries control characters.
			what += fmt.Sprintf(", name %q", *b.Label)
		}
		if b.TalkOver {
			what += ", talk_over"
		}
		fmt.Fprintf(tw, "  %s\t%s\n", n, what)
	}
	return tw.Flush()
}

// cmdCheck validates the configuration file and prints what it assigns (CFG-11).
func cmdCheck(configPath string, stdout, stderr io.Writer) error {
	path, err := resolveConfigPath(configPath)
	if err != nil {
		return err
	}
	cfg, warnings, err := config.Load(path)
	if errors.Is(err, config.ErrNotFound) {
		return fmt.Errorf("no configuration file at %s\n"+
			"  To start from the example:\n"+
			"    mkdir -p %s && cp /usr/share/doc/apptrol/examples/config.toml %s",
			path, filepath.Dir(path), path)
	}
	if err != nil {
		return err
	}
	if slices.Contains(cfg.Log.Outputs, config.OutputFile) {
		statePath, err := defaultStatePath()
		if err != nil {
			return err
		}
		if err := cfg.Log.ValidateFilePath(path, statePath); err != nil {
			return err
		}
	}

	fmt.Fprintf(stdout, "%s: OK\n\n", path)
	fmt.Fprintf(stdout, "Controller: %s\n", cfg.Controller.Port)
	// The on-screen display setting (OSD-05, ADR 0052): the ordinary feedback
	// and its route. Problem warnings are never switched off.
	osd := "on (desktop notification)"
	if !cfg.OSD.Enabled {
		osd = "off (problem warnings still show)"
	}
	fmt.Fprintf(stdout, "On-screen display: %s\n", osd)
	fmt.Fprintf(stdout, "Layout %q:\n", config.DefaultLayout)
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	for _, a := range cfg.Layout().Assignments {
		app := cfg.Apps[a.AppID]
		extra := ""
		if app.MaxVolume != 100 {
			extra = fmt.Sprintf("\tmax %d %%", app.MaxVolume)
		}
		// Show the selector even when there is no match list (CFG-20, ADR 0027).
		selector := strings.Join(app.Match, ", ")
		if app.Device == config.DeviceDefault {
			selector = "device = \"default\""
		}
		if len(app.Player) > 0 { // the players R plays and pauses (MEDIA-12, ADR 0045)
			selector += "; player: " + strings.Join(app.Player, ", ")
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s: %s%s\n", a.Control, app.Name, app.Type, selector, extra)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(cfg.Layout().Assignments) == 0 {
		fmt.Fprintln(stdout, "  (no controls assigned)")
	}
	if err := printButtons(stdout, cfg.Layout()); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Logging: %s to %s\n", cfg.Log.Level, strings.Join(cfg.Log.Outputs, " and "))
	// Launchers of apps that are not installed: a warning only, as the app
	// may be installed later (LAUNCH-10).
	for _, m := range appsInstalled(stderr).Missing(cfg.LauncherApps()) {
		warnings = append(warnings, config.Warning{Text: fmt.Sprintf("layouts.%s.buttons.%s: desktop ID %q is not installed (`apptrol list apps` shows the installed ones)",
			m.Layout, m.Button, m.DesktopID)})
	}
	for _, n := range launcher.HiddenNames(cfg) { // never the name itself (OSD-06)
		warnings = append(warnings, config.Warning{Text: fmt.Sprintf("layouts.%s.buttons.%s: the name cannot be shown on screen; a text without a name is shown instead",
			n.Layout, n.Button)})
	}
	for _, w := range warnings {
		fmt.Fprintf(stdout, "\nwarning: %s", w.Text)
	}
	if len(warnings) > 0 {
		fmt.Fprintln(stdout)
	}
	return nil
}

// appsInstalled returns the installed apps, printing one warning line on
// stderr for every desktop file that could not be read, so `apptrol list
// apps` and `apptrol check` say which files they skipped without changing
// what they print on stdout (LAUNCH-02, LAUNCH-09, LAUNCH-10, ADR 0019, #269).
func appsInstalled(stderr io.Writer) launcher.Apps {
	return launcher.InstalledLogged(slog.New(skippedHandler{w: stderr}))
}

// skippedHandler turns the launcher's warnings about desktop files that could
// not be read into one line per file on stderr. The record's attributes keep
// their OpenTelemetry names (file.path, exception.message; ADR 0016), so the
// line names the skipped file and why. Records of other levels are dropped:
// the launcher's debug records about hidden files are not warnings (LAUNCH-02,
// ADR 0019, #269). The handler needs no lock of its own: the CLI discovers
// the installed apps on one goroutine, and Find's walk logs from that
// goroutine only.
type skippedHandler struct{ w io.Writer }

func (h skippedHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h skippedHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level != slog.LevelWarn {
		return nil
	}
	path, reason := "", ""
	r.Attrs(func(a slog.Attr) bool {
		switch {
		case a.Key == logattr.KeyFilePath:
			path = a.Value.String()
		case a.Value.Kind() == slog.KindGroup:
			for _, sub := range a.Value.Group() {
				if sub.Key == logattr.KeyExceptionMessage {
					reason = sub.Value.String()
				}
			}
		}
		return true
	})
	if path == "" {
		return nil
	}
	if reason == "" {
		reason = r.Message
	}
	// The path and the reason stay one line: a Linux file name may contain
	// a newline or another control character (LAUNCH-09, LAUNCH-10, #269).
	_, err := fmt.Fprintf(h.w, "warning: skipped %s: %s\n",
		escapeControl(path), escapeControl(reason))
	return err
}

// escapeControl keeps one rejected file on one stderr line: a Linux file
// name may contain a newline or another control character, which would break
// the line in two or make it unreadable. Bytes below 0x20 and the 0x7f byte
// are escaped as in a Go string literal (\n, \r, \t and \xHH for the rest),
// and so is a backslash (\\), so a name with a newline and one with a real
// backslash and "n" never print the same; everything else, including UTF-8
// text, is kept as it is (LAUNCH-09, LAUNCH-10, #269).
func escapeControl(s string) string {
	clean := true
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x20 || c == 0x7f || c == '\\' {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if c < 0x20 || c == 0x7f {
				fmt.Fprintf(&b, `\x%02x`, c)
			} else {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// skippedHandler prints whole records only; a caller's WithAttrs and WithGroup
// have nothing to add to its one-line format.
func (h skippedHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h skippedHandler) WithGroup(string) slog.Handler      { return h }

// resolveConfigPath returns the --config value, or the default location.
func resolveConfigPath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	return config.DefaultPath()
}

func defaultStatePath() (string, error) {
	dir, err := config.DefaultStateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, state.FileName), nil
}

// runTest wires `apptrol test` to the real controller, a terminal logger and
// Ctrl+C.
func runTest(configPath string, level *slog.Level, stdout, stderr io.Writer) error {
	terminal := false
	logs, _ := logging.New(defaultLog, logging.Options{Stdout: stderr, Journal: &terminal, Level: level})
	defer func() { _ = logs.Close() }()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return cmdTest(ctx, testPort(configPath), stdout, logs.Logger(),
		func(log *slog.Logger, port string) device { return rawmidi.New(log, port) })
}
