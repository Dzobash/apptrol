// Package service runs Apptrol: one event loop that owns the mixer, feeds it
// events from the controller, the audio server and the configuration file,
// and carries out the actions it returns (ADR 0015).
package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Dzobash/apptrol/examples"
	"github.com/Dzobash/apptrol/internal/audio/pulse"
	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/controller/rawmidi"
	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/state"
	"github.com/Dzobash/apptrol/internal/version"
)

// DefaultPort is the controller's sound card id when there is no valid configuration.
const DefaultPort = "nanoKONTROL2"

// Audio is the audio server (internal/audio/pulse).
type Audio interface {
	Run(ctx context.Context, out chan<- mixer.Event) error
	Apply(a mixer.Action) error
}

// Desktop is the session bus: media players and the status tray icon
// (internal/desktop, ADR 0017, ADR 0053).
type Desktop interface {
	Run(ctx context.Context, out chan<- mixer.Event) error
	Apply(a mixer.Action) error // does not wait for the player's answer
	// SetTray hands the tray icon its next status. It stores the status and
	// returns at once; of several calls in a row only the last one counts
	// (TRAY-06, ADR 0053 section 5).
	SetTray(st desktop.TrayStatus)
}

// Session is logind on the system bus: it reports wake-ups (internal/session, ADR 0023).
type Session interface {
	Run(ctx context.Context, out chan<- mixer.Event) error
}

// Launcher starts apps for launcher buttons (internal/launcher, ADR 0019);
// it does not wait for them. report gets the outcome later, on another goroutine
// (OSD-07).
type Launcher interface {
	Launch(l mixer.LaunchApp, report func(launcher.Outcome))
}

// Controller is the MIDI controller (internal/controller/rawmidi).
type Controller interface {
	Run(ctx context.Context, out chan<- mixer.Event) error
	SetLED(l mixer.LED, on bool) error
	HasLED(l mixer.LED) bool
	// Release lets go of the controller while another user is in front, and
	// Take looks for it again at once (SVC-09, ADR 0029). Every session
	// opened after Take reports epoch in its plain ControllerConnected, so
	// the mixer can tell it from a session opened before the release.
	Release()
	Take(epoch uint64)
}

// Status shows the state on the unit's Status line, which
// `systemctl --user status apptrol` prints (SVC-13, ADR 0007). Like the other
// adapters it never makes the loop wait: SetStatus hands the text over and
// returns at once, and logs what became of it itself (ADR 0015).
type Status interface {
	SetStatus(text string)
	// Flush waits at most wait for what was handed over to be sent. It is called
	// once, for the last text at shutdown.
	Flush(wait time.Duration)
}

// Logs applies the logging part of the configuration (LOG-08).
type Logs interface {
	Reconfigure(cfg config.Log) error
}

// Options configures Run.
type Options struct {
	ConfigPath string
	StatePath  string
	Log        *slog.Logger
	Logs       Logs // may be nil
	// LogLevelFlag is the level given with --log-level, "" if none; it is
	// named on the start record (LOG-16).
	LogLevelFlag string

	Audio         Audio
	NewController func(port string) Controller
	Desktop       Desktop // may be nil: no media players
	Session       Session // may be nil: LEDs are not sent again after sleep
	// InstalledApps lists the installed apps, for the launchers' warnings
	// (LAUNCH-10); nil means launcher.InstalledLogged with the launcher
	// component's logger, so a rejected desktop file is logged (LAUNCH-02,
	// ADR 0019, #260).
	InstalledApps func() launcher.Apps
	Launcher      Launcher // may be nil: launcher buttons do nothing
	Status        Status   // may be nil: no Status line
	Display       Display  // may be nil: nothing is shown on screen

	// Zero values mean the defaults: the file is checked every second, and the
	// state is saved at most once per second.
	WatchInterval time.Duration
	SaveDelay     time.Duration
	LEDResync     time.Duration // zero: audioLEDResync
	PauseDelay    time.Duration // zero: playerPauseDelay
	// ControllerGrace is how long a missing controller is no tray warning
	// after start and after taking the controller back. Zero means
	// controllerGraceDelay (TRAY-02, ADR 0053 section 2).
	ControllerGrace time.Duration
	// DeviceMuteAfterFunc schedules a mute retry and returns a function that
	// stops it. Nil uses time.AfterFunc (INPUT-03, ADR 0049).
	DeviceMuteAfterFunc func(time.Duration, func()) func() bool
}

// statusFlushWait is how long shutdown waits for the Status line's last text
// ("stopping") to reach systemd. A systemd that has stopped reading must not
// hold up the shutdown (SVC-13).
const statusFlushWait = 200 * time.Millisecond

// maxBatch bounds how many queued events are read before handling them.
const maxBatch = 256

// audioLEDResync is how long after the audio server (re)connects the LEDs are
// sent once more. A restart of PipeWire can reset the controller's LEDs while
// its MIDI support starts up, which may end after the audio server accepts
// connections (LED-07).
const audioLEDResync = 2 * time.Second

// playerPauseDelay is how long a media player must stay paused before R and ▶
// go dark. Browsers pause a video for 60–100 ms while you seek with the mouse,
// and for 0.7–1.2 s while it buffers; only the second leaves nothing playing
// (MEDIA-09, ADR 0033).
const playerPauseDelay = 500 * time.Millisecond

const (
	deviceMuteRetryInitial = 500 * time.Millisecond
	deviceMuteRetryMax     = 8 * time.Second
)

type deviceMuteTimer struct {
	seq   uint64
	delay time.Duration
	stop  func() bool
}

// soloPauseDelay is how long the soloed app must be silent before S blinks
// (SOLO-08, ADR 0051).
const soloPauseDelay = 2 * time.Second

// audioOutageDelay is how long an audio outage lasts, from its first
// AudioLost, before the audio-server pattern starts, so a PipeWire restart
// shows nothing (LED-12, ADR 0051 section 4).
const audioOutageDelay = 2 * time.Second

// ledFaultDelay is how long LED writes to the connected controller must fail,
// without one complete frame in between, before the tray icon and the display say so
// (LED-13, ADR 0054 section 1).
const ledFaultDelay = 2 * time.Second

// controllerGraceDelay is how long the tray icon does not warn about a
// missing controller after Apptrol starts and after it takes the controller
// back: a controller that is missing from the start warns after 5 s, and one
// that connects within 5 s after being taken back never warns (TRAY-02,
// ADR 0053 section 2).
const controllerGraceDelay = 5 * time.Second

// playerAnswerDelay is how long a player's new state counts as its answer to a button
// (OSD-12, ADR 0052). It is as long as the desktop adapter waits for a reply.
const playerAnswerDelay = 2 * time.Second

type service struct {
	o     Options
	log   *slog.Logger // apptrol.component=service; see logFor for the others
	logs  map[string]*slog.Logger
	m     *mixer.Mixer
	ctl   Controller
	port  string
	leds  *leds.Driver[mixer.LED]
	saver *state.Saver
	// Wait timers hand Elapsed events back to the loop until actx ends with
	// the adapters (ADR 0051). answerDeadlines hands the absolute deadline of
	// a sent Play/Pause command from do(PlayerCommand) to the immediately
	// following after(WaitAnswer) in the same service turn (OSD-12, #396).
	events          chan<- mixer.Event
	actx            context.Context
	answerDeadlines map[string]time.Time
	// Only the loop changes retry state. Callbacks post their sequence so a
	// stopped timer's queued event cannot fire a newer timer (ADR 0049).
	deviceMuteTimers map[string]deviceMuteTimer
	deviceMuteSeq    uint64
	// The parts of the Status line (SVC-13): what the controller is doing, how
	// many controls the configuration assigns, whether Apptrol is stopping, and
	// the text sent last, so only a change is sent.
	connected, released, stopping bool
	controls                      int
	status                        string
	outage                        bool // what the display was told last
	// The tray icon (TRAY-02, ADR 0053 sections 2, 5 and 6): the status sent
	// last, so only a change goes out, whether any was sent yet, the one
	// timer channel of the running controller grace (nil: none runs) and the
	// rejected-reload flag. Only the event loop touches them.
	tray           desktop.TrayStatus
	traySent       bool
	grace          <-chan time.Time
	reloadRejected bool
	epoch          uint64
	// All rejected reloads, and the problems that the display was told last (OSD-20).
	rejectedReloads uint64
	problems        []desktop.OSDProblem
	// The LED write fault (LED-13, ADR 0054 section 1): ledFaultWait is its one timer
	// while the fault is open but not due yet, then ledFaultDue is set. Neither: there
	// is no fault. drawLEDs, gateMicOpenLEDs, endLEDFault, the event loop and writeLED
	// touch them; writeLED also waits on the timer while the one raw write is out, and
	// keeps an elapsed deadline on ledFaultWait across a tie until a complete frame
	// clears it or another write, incomplete frame, direct M-on write or the loop
	// publishes it.
	ledFaultWait <-chan time.Time
	ledFaultDue  bool
}

// Run runs Apptrol until ctx is canceled (SIGTERM or Ctrl+C), then saves the
// state, ends solo, turns the LEDs off and returns (SVC-05, SVC-07).
func Run(ctx context.Context, o Options) error {
	if o.WatchInterval == 0 {
		o.WatchInterval = time.Second
	}
	if o.SaveDelay == 0 {
		o.SaveDelay = state.DefaultDelay
	}
	if o.LEDResync == 0 {
		o.LEDResync = audioLEDResync
	}
	if o.PauseDelay == 0 {
		o.PauseDelay = playerPauseDelay
	}
	if o.Display == nil {
		o.Display = noDisplay{}
	}
	if o.ControllerGrace == 0 {
		o.ControllerGrace = controllerGraceDelay
	}
	s := &service{o: o, logs: map[string]*slog.Logger{}}
	s.log = s.logFor(logattr.Service)
	ver, _, _ := version.Info()
	start := []any{logattr.KeyServiceName, "apptrol", logattr.KeyServiceVersion, ver}
	if o.LogLevelFlag != "" {
		start = append(start, logattr.KeyLogLevel, o.LogLevelFlag, logattr.KeyLogLevelSource, "flag")
	} else {
		start = append(start, logattr.KeyLogLevelSource, "config")
	}
	s.log.Info("Apptrol starting", start...)

	cfg, cfgData := s.loadConfig()
	setup := mixer.Setup{}
	s.port = DefaultPort
	if cfg != nil {
		setup = cfg.Setup()
		s.port = cfg.Controller.Port
		s.controls = len(cfg.Layout().Assignments)
		o.Display.SetEnabled(cfg.OSD.Enabled) // OSD-05
	}

	saved := s.loadState()
	if cfg != nil {
		s.m = mixer.New(setup, saved)
	} else {
		// No valid configuration: keep the saved state as it is, and apply it
		// with the first valid one (STATE-08, ADR 0025).
		s.m = mixer.NewWithoutConfig(saved)
		s.logFor(logattr.State).Info("saved state kept until a valid configuration is loaded",
			logattr.KeyFilePath, o.StatePath, logattr.KeyPositions, len(saved.Positions), logattr.KeyMutes, len(saved.Muted))
	}
	// Resolve the state logger before creating the saver: its error callback
	// runs from a timer goroutine and must not touch s.logs while the event
	// loop populates other component loggers (STATE-02, LOG-10, ADR 0015).
	stateLog := s.logFor(logattr.State)
	s.saver = state.NewSaver(o.StatePath, o.SaveDelay, func(err error) {
		stateLog.Warn("could not save the state",
			logattr.KeyFilePath, o.StatePath, logattr.Error(logattr.ErrStateNotSaved, err))
	})
	s.saver.Loaded(saved)
	s.ctl = o.NewController(s.port)
	s.leds = leds.NewDriver(s.sendLED)

	// The adapters get their own context: on shutdown they must keep running
	// until solo has been ended and the LEDs are off.
	actx, stopAdapters := context.WithCancel(context.Background())
	defer stopAdapters()
	events := make(chan mixer.Event, maxBatch)
	s.events, s.actx = events, actx
	changes := make(chan config.Change, 4)
	var wg sync.WaitGroup
	runs := []func(){
		func() { _ = o.Audio.Run(actx, events) },
		func() { _ = s.ctl.Run(actx, events) },
		func() {
			config.Watch(actx, o.ConfigPath, cfgData, o.WatchInterval, o.WatchInterval/4, changes)
		},
	}
	if o.Desktop != nil {
		// Hand the service event queue directly to the desktop adapter so its
		// own sendLive sees a full queue and drops queued player reports when
		// the session bus connection ends (DESK-02, OSD-12, ADR 0018).
		runs = append(runs, func() { _ = o.Desktop.Run(actx, events) })
	}
	if o.Session != nil {
		runs = append(runs, func() { _ = o.Session.Run(actx, events) })
	}
	for _, run := range runs {
		wg.Add(1)
		go func() { defer wg.Done(); run() }()
	}

	// The controller grace starts with the service, so a controller that is
	// missing from the first moment warns only once the grace has expired
	// (TRAY-02, ADR 0053 section 2). The first tray status goes out once,
	// before the loop.
	s.grace = time.After(o.ControllerGrace)
	s.updateStatus()
	s.updateTray()
	s.log.Info("Apptrol running")
	var ledResync <-chan time.Time // see audioLEDResync
	for {
		select {
		case <-ctx.Done():
			// First of all, as everything below can wait for a log that hangs. The
			// session bus that it needs lasts until stopAdapters (OSD-28).
			o.Display.Quit()
			s.stopping = true
			s.updateStatus()
			s.finish(events)
			stopAdapters()
			waitTimeout(&wg, 3*time.Second)
			if o.Status != nil {
				o.Status.Flush(statusFlushWait)
			}
			s.log.Info("Apptrol stopped")
			return nil
		case ch := <-changes:
			s.configChanged(ch)
		case <-s.grace:
			// The grace expired on its own: the level is evaluated again
			// even without any other event (TRAY-02, ADR 0053 section 2).
			s.grace = nil
			s.updateTray()
		case <-s.ledFaultWait:
			// The one moment for both the display and the tray icon (LED-13).
			s.ledFaultIsDue()
		case <-ledResync:
			ledResync = nil
			s.handle(mixer.ControllerConnected{Resync: true, Epoch: s.epoch})
			s.drawLEDs()
			s.updateTray() // a complete frame ends an LED write fault
		case <-s.leds.Wake():
			s.drawLEDs()
			s.updateTray() // a complete frame ends an LED write fault
		case ev := <-events:
			batch := []mixer.Event{ev}
		more:
			for len(batch) < maxBatch {
				select {
				case e := <-events:
					batch = append(batch, e)
				default:
					break more
				}
			}
			draw := false
			for _, e := range Coalesce(batch) {
				if _, ok := e.(mixer.AudioSnapshot); ok {
					ledResync = time.After(o.LEDResync)
				}
				if s.handle(e) {
					draw = true
				}
			}
			if draw {
				s.drawLEDs()
			}
			s.updateStatus()
			s.updateTray()
		}
	}
}

// loadConfig loads the configuration at start. Without a file it creates the
// example (CFG-09). An invalid file is logged, and Apptrol runs without
// assignments until the file is fixed (CFG-07). It returns the configuration
// (nil if none is valid) and the file contents it read.
func (s *service) loadConfig() (*config.Config, []byte) {
	log := s.logFor(logattr.Config)
	path := s.o.ConfigPath
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if werr := writeExample(path); werr != nil {
			log.Error("no configuration file, and the example could not be created",
				logattr.KeyFilePath, path, logattr.Error(logattr.ErrExampleNotCreated, werr))
			return nil, nil
		}
		log.Info("created an example configuration; edit it to assign your apps", logattr.KeyFilePath, path)
		data, err = os.ReadFile(path)
	}
	if err != nil {
		log.Error("cannot read the configuration", logattr.KeyFilePath, path, logattr.Error(logattr.ErrConfigUnreadable, err))
		return nil, nil
	}
	cfg, warnings, err := s.parseConfig(data)
	if err != nil {
		s.invalidConfig("invalid configuration; waiting for a valid one (run `apptrol check`)", path, err)
		return nil, data
	}
	log.Info("configuration loaded", logattr.KeyFilePath, path, logattr.KeyControls, len(cfg.Layout().Assignments))
	s.applyLogging(cfg)
	s.configWarnings(path, warnings)
	s.logButtons(cfg)
	s.launcherWarnings(cfg)
	return cfg, data
}

// parseConfig checks the log destination before startup or reload can apply
// any settings (CFG-07, LOG-06).
func (s *service) parseConfig(data []byte) (*config.Config, []config.Warning, error) {
	cfg, warnings, err := config.Parse(s.o.ConfigPath, data)
	if err != nil {
		return nil, nil, err
	}
	if err := cfg.Log.ValidateFilePath(s.o.ConfigPath, s.o.StatePath); err != nil {
		return nil, nil, err
	}
	return cfg, warnings, nil
}

// logFor returns the logger for a component: every record says which part of
// Apptrol it comes from (LOG-10). Call only from the event loop goroutine;
// background callbacks capture their logger up front (ADR 0015).
func (s *service) logFor(component string) *slog.Logger {
	l, ok := s.logs[component]
	if !ok {
		l = s.o.Log.With(logattr.Component(component))
		s.logs[component] = l
	}
	return l
}

// invalidConfig logs one record per problem of an invalid configuration, so
// each stays on one line and can be read on its own (LOG-13). The message is
// fixed (ADR 0016); a problem with attributes, such as the id defined in two
// tables, adds them to its record (CFG-18, ADR 0026 point 7).
func (s *service) invalidConfig(msg, path string, err error) {
	log := s.logFor(logattr.Config)
	var ve *config.ValidationError
	if !errors.As(err, &ve) {
		log.Error(msg, logattr.KeyFilePath, path, logattr.Error(logattr.ErrConfigInvalid, err))
		return
	}
	for _, p := range ve.Problems {
		args := []any{logattr.KeyFilePath, path}
		for _, a := range p.Attrs {
			args = append(args, a)
		}
		args = append(args, logattr.Error(logattr.ErrConfigInvalid, errors.New(p.Text)))
		log.Error(msg, args...)
	}
}

// configWarnings logs the warnings of a loaded configuration, one record
// each. A warning with its own message keeps it and its attributes, such as
// the old form of an input (CFG-19, ADR 0026 point 7); the others are logged
// by their text (ADR 0016).
func (s *service) configWarnings(path string, warnings []config.Warning) {
	log := s.logFor(logattr.Config)
	for _, w := range warnings {
		if w.Message == "" {
			log.Warn("configuration warning", logattr.KeyFilePath, path, logattr.KeyWarning, w.Text)
			continue
		}
		args := []any{logattr.KeyFilePath, path}
		for _, a := range w.Attrs {
			args = append(args, a)
		}
		log.Warn(w.Message, args...)
	}
}

// launcherWarnings warns about launchers whose desktop ID is not installed;
// the configuration stays valid, as the app may be installed later (LAUNCH-10).
// It also warns about a configured name that cannot be shown on screen (OSD-06).
// The installed apps are found with the launcher component's logger, so a
// desktop file rejected as unreadable is logged and a missing app can be
// explained from the logs (LAUNCH-02, ADR 0019, #260).
func (s *service) launcherWarnings(cfg *config.Config) {
	installed := s.o.InstalledApps
	if installed == nil {
		installed = func() launcher.Apps { return launcher.InstalledLogged(s.logFor(logattr.Launcher)) }
	}
	for _, m := range installed().Missing(cfg.LauncherApps()) {
		s.logFor(logattr.Config).Warn("desktop ID not installed; the button will not start anything (`apptrol list apps` shows the installed ones)",
			logattr.KeyLayout, m.Layout, logattr.KeyButton, buttonLabel(m.Button), logattr.KeyLauncherDesktopID, m.DesktopID)
	}
	for _, n := range launcher.HiddenNames(cfg) {
		s.logFor(logattr.Config).Warn("the launcher's name cannot be shown on screen; a text without a name is shown instead",
			logattr.KeyLayout, n.Layout, logattr.KeyButton, buttonLabel(n.Button)) // never the name itself (OSD-06)
	}
}

// buttonLabel names a button from the configuration as the mixer's log does:
// "R3", or "●" for record.
func buttonLabel(name string) string {
	if l := transportLabels[name]; l != "" {
		return l
	}
	return strings.ToUpper(name)
}

// writeExample creates the example configuration, but never overwrites a file.
func writeExample(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(examples.Config); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func (s *service) applyLogging(cfg *config.Config) {
	if s.o.Logs == nil {
		return
	}
	if err := s.o.Logs.Reconfigure(cfg.Log); err != nil {
		s.logFor(logattr.Config).Error("could not apply the log settings", logattr.Error(logattr.ErrLogSetup, err))
	}
}

// loadState restores positions and mutes (STATE-03); a missing or damaged
// file means starting without them (STATE-05).
func (s *service) loadState() mixer.State {
	log := s.logFor(logattr.State)
	path := s.o.StatePath
	st, warnings, err := state.Load(path)
	switch {
	case state.IsFirstStart(err):
		log.Debug("no saved state yet", logattr.KeyFilePath, path)
	case err != nil:
		log.Warn("cannot use the saved state; starting without it",
			logattr.KeyFilePath, path, logattr.Error(logattr.ErrStateUnreadable, err))
	default:
		solo := ""
		if st.Solo != 0 {
			solo = mixer.Control{Kind: mixer.Slider, Column: st.Solo}.String()
		}
		log.Info("state restored", logattr.KeyFilePath, path,
			logattr.KeyPositions, len(st.Positions), logattr.KeyMutes, len(st.Muted), logattr.KeySolo, solo)
	}
	for _, w := range warnings {
		log.Warn("saved state warning", logattr.KeyFilePath, path, logattr.KeyWarning, w)
	}
	return st
}

// configChanged handles a change of the configuration file (CFG-06, CFG-07).
func (s *service) configChanged(ch config.Change) {
	log := s.logFor(logattr.Config)
	path := s.o.ConfigPath
	switch {
	case ch.Removed:
		s.rejectReload()
		s.sendProblems(s.trayFacts()) // before the log, which can hang (OSD-20, OSD-28)
		log.Warn("the configuration file was removed; keeping the current settings",
			logattr.KeyFilePath, path, logattr.Error(logattr.ErrConfigRemoved, nil))
		s.updateTray()
		return
	case ch.Err != nil:
		s.rejectReload()
		s.sendProblems(s.trayFacts()) // before the log, which can hang (OSD-20, OSD-28)
		log.Error("cannot read the changed configuration; keeping the current settings",
			logattr.KeyFilePath, path, logattr.Error(logattr.ErrConfigUnreadable, ch.Err))
		s.updateTray()
		return
	}
	cfg, warnings, err := s.parseConfig(ch.Data)
	if err != nil {
		s.rejectReload()
		s.sendProblems(s.trayFacts()) // before the log, which can hang (OSD-20, OSD-28)
		s.invalidConfig("the changed configuration is invalid; keeping the current settings", path, err)
		s.updateTray()
		return
	}
	s.o.Display.SetEnabled(cfg.OSD.Enabled) // OSD-05, before the log (OSD-28)
	// A successful reload ends the rejected-reload warning (TRAY-02); close its
	// notification before logging, which can hang (OSD-20, OSD-28).
	s.reloadRejected = false
	s.sendProblems(s.trayFacts())
	log.Info("configuration reloaded", logattr.KeyFilePath, path, logattr.KeyControls, len(cfg.Layout().Assignments))
	s.applyLogging(cfg)
	s.configWarnings(path, warnings)
	s.logButtons(cfg)
	s.launcherWarnings(cfg)
	if cfg.Controller.Port != s.port {
		log.Warn("the controller setting changed; restart Apptrol to use it",
			logattr.KeyPort, cfg.Controller.Port, logattr.KeyPortInUse, s.port)
	}
	waiting := s.m.Waiting()
	s.controls = len(cfg.Layout().Assignments)
	s.handle(mixer.ConfigChanged{Setup: cfg.Setup()})
	s.drawLEDs()
	s.updateStatus()
	s.updateTray()
	if waiting {
		st := s.m.Snapshot()
		s.logFor(logattr.State).Info("saved state applied",
			logattr.KeyFilePath, s.o.StatePath, logattr.KeyPositions, len(st.Positions), logattr.KeyMutes, len(st.Muted))
	}
}

// trackController notes whether the controller is there, for the Status line
// (SVC-13). It only looks at events from the controller itself: the service's
// own resend of the LEDs is not one, so it cannot say the controller is back.
// Only a plain connect counts: the controller's LED resends (Resync) come from
// their own goroutine and can arrive after the disconnect, and nothing would
// correct the Status line afterwards. A connect also counts only when it names
// the epoch passed to the adapter at the last Take: a connect of an already released
// session can still wait in the queue — the seat can change twice before it
// arrives — and it would otherwise say the controller is there, with nothing
// to correct it: after a release the adapter sends no disconnect (TRAY-02,
// SVC-09). While the controller is let go, a late event from it does not
// change that either (SVC-09).
func (s *service) trackController(ev mixer.Event) {
	switch e := ev.(type) {
	case mixer.ControllerConnected:
		// A session opened before the last release reports an older epoch.
		if !e.Resync && e.Epoch == s.epoch {
			s.connected = !s.released
			// Only a real connect ends the controller grace early: not the
			// LED resend's own event, and not while the controller is
			// released, where nobody looks at the icon (TRAY-02, ADR 0053
			// section 2).
			if !s.released {
				s.grace = nil
			}
		}
	case mixer.ControllerDisconnected:
		s.connected = false
	}
}

// statusText builds the state and active solo from the mixer's facts
// (SVC-13, ADR 0007, ADR 0015).
func (s *service) statusText() string {
	var text string
	switch {
	case s.stopping:
		return "stopping"
	case s.released:
		text = "controller released (another user in front)"
	case s.m.Waiting():
		return "waiting for a valid configuration"
	case s.connected:
		text = "controller connected"
	default:
		text = "controller not found"
	}
	if column, name, playing := s.m.SoloStatus(); column != 0 {
		name = oneLineName(name)
		if !playing {
			name += " not playing"
		}
		return fmt.Sprintf("%s · solo on slider %d (%s)", text, column, name)
	}
	if s.connected && !s.released {
		text += fmt.Sprintf(" · %d controls assigned", s.controls)
	}
	return text
}

// oneLineName keeps a configured display name on one line for systemd's
// STATUS= message without altering the name stored in config or mixer (SVC-13,
// ADR 0007). Any run of control characters or Unicode line/paragraph separators
// becomes a single space, and surrounding spaces are trimmed.
func oneLineName(s string) string {
	var b strings.Builder
	inControl := false
	for _, r := range s {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			if !inControl && b.Len() > 0 {
				b.WriteByte(' ')
			}
			inControl = true
			continue
		}
		inControl = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

// updateStatus sends the Status line when its text changed. It always starts
// with the version, so `systemctl status` says which Apptrol runs (SVC-13).
// Sending is the adapter's job and never waits (SVC-13, ADR 0015).
func (s *service) updateStatus() {
	if s.o.Status == nil {
		return
	}
	ver, _, _ := version.Info()
	text := ver + " · " + s.statusText()
	if text == s.status {
		return
	}
	s.status = text
	s.o.Status.SetStatus(text)
}

// rejectReload notes a failed reload — the file removed, unreadable or
// invalid — for the tray icon: a warning only while a valid configuration
// still runs, until a reload succeeds (TRAY-02, ADR 0053 section 2). While
// Apptrol waits for a valid configuration, the failure adds nothing: the
// icon already shows that Problem (CFG-07). The display is told of each one (OSD-27).
func (s *service) rejectReload() {
	s.rejectedReloads++
	if !s.m.Waiting() {
		s.reloadRejected = true
	}
}

func (s *service) scheduleDeviceMuteRetry(dev string) {
	timer := s.deviceMuteTimers[dev]
	if timer.stop != nil {
		return
	}
	s.deviceMuteSeq++
	timer.seq = s.deviceMuteSeq
	timer.delay = min(deviceMuteRetryMax, max(deviceMuteRetryInitial, 2*timer.delay))
	event := mixer.DeviceMuteRetry{Device: dev, Seq: timer.seq}
	fire := func() {
		select {
		case s.events <- event:
		case <-s.actx.Done():
		}
	}
	if s.o.DeviceMuteAfterFunc != nil {
		timer.stop = s.o.DeviceMuteAfterFunc(timer.delay, fire)
	} else {
		timer.stop = time.AfterFunc(timer.delay, fire).Stop
	}
	if s.deviceMuteTimers == nil {
		s.deviceMuteTimers = map[string]deviceMuteTimer{}
	}
	s.deviceMuteTimers[dev] = timer
}

func (s *service) cancelDeviceMuteRetry(dev string) {
	if stop := s.deviceMuteTimers[dev].stop; stop != nil {
		stop()
	}
	delete(s.deviceMuteTimers, dev)
}

// awaitAudio reports a mute failure settled by device removal, a resync
// after a reply timeout, or a reconnect snapshot (SVC-04, ADR 0049).
func awaitAudio(err error) bool {
	return pulse.IsGone(err) || errors.Is(err, pulse.ErrNotConnected) || errors.Is(err, context.DeadlineExceeded)
}

// applyAudio carries out one audio action and logs a failure.
func (s *service) applyAudio(a mixer.Action) error {
	err := s.o.Audio.Apply(a)
	switch {
	case err == nil:
	case pulse.IsGone(err), errors.Is(err, pulse.ErrNotConnected):
		// The app just ended, or the audio server is away; everything is
		// applied again when it returns (SVC-04).
		s.logFor(logattr.Audio).Debug("audio change not applied",
			logattr.KeyAction, fmt.Sprintf("%+v", a), logattr.Error(logattr.ErrAudioApply, err))
	default:
		s.logFor(logattr.Audio).Warn("could not change the audio setting",
			logattr.KeyAction, fmt.Sprintf("%+v", a), logattr.Error(logattr.ErrAudioApply, err))
	}
	return err
}

// trayFacts gathers the status facts the tray rule decides on (TRAY-02,
// TRAY-03): the mixer's read-only facts and the service's own controller
// state and reload flag (ADR 0015).
func (s *service) trayFacts() trayFacts {
	return trayFacts{
		audioOutageDue:    s.m.AudioOutageDue(),
		noConfig:          s.m.Waiting(),
		controllerMissing: !s.connected && !s.released && s.grace == nil,
		ledFaultDue:       s.ledFaultDue,
		reloadRejected:    s.reloadRejected,
		rejectedReloads:   s.rejectedReloads,
	}
}

// sendProblems hands the shared notification's current problems to the display whenever
// they changed, from these tray facts and table (OSD-20, OSD-27).
func (s *service) sendProblems(facts trayFacts) {
	if s.stopping {
		return
	}
	if problems := sharedProblems(facts); !slices.Equal(problems, s.problems) {
		s.problems = problems
		s.o.Display.Problems(problems)
	}
}

// updateTray hands the tray icon its next status when it changed (TRAY-02,
// TRAY-06, ADR 0053 sections 2, 5 and 6). The first status goes out once at
// start; from then on only a change is sent, so repeated events cost nothing.
// A changed level is logged at info with the level and the first current
// condition — never the first level, and never a second condition that joins
// the same level (TRAY-07). During shutdown nothing is sent.
//
// The display gets its problems here too, from the same facts, also if the tray's status
// stays the same. Before the tray's level-change log, which can hang (OSD-20, OSD-28).
func (s *service) updateTray() {
	if s.stopping {
		return
	}
	facts := s.trayFacts()
	s.sendProblems(facts)
	if s.o.Desktop == nil {
		return
	}
	st := trayStatus(facts)
	if s.traySent && st == s.tray {
		return
	}
	if s.traySent && s.tray.Level != st.Level {
		s.logFor(logattr.Desktop).Info("tray icon level changed",
			logattr.KeyTrayLevel, st.Level.String(),
			logattr.KeyTrayReason, st.Reason)
	}
	s.tray, s.traySent = st, true
	s.o.Desktop.SetTray(st)
}

// rejectedOpen is one microphone column whose direct M-on write failed with a
// non-unplug error (LED-14, ADR 0054 section 4).
type rejectedOpen struct {
	led mixer.LED
	err error
}

// gateMicOpens gates deliberate microphone opens on a direct M-on write ahead of
// the frame while the controller is connected and owned (LED-14, ADR 0054 section 4).
// It reports the columns whose write failed with an ordinary error, and whether a
// write reported the controller unplugged. An unplug error is no LED fault: once
// one is seen, no further direct write is made in this attempt and the ordinary
// rejections collected before it are kept — the caller drops a deliberate opening
// M press, while a cough S release and the unplugged columns of a reload proceed
// as for a disconnected controller.
//
// For a gated reload it first issues the reload's closing device mutes, from the
// same MicOpensAndReloadMutes answer as the opens, before the first direct M-on
// write can block the event loop on another column (#371, LED-14, ADR 0054
// section 4), and reports per device which of those early writes succeeded so
// the reload's own pass does not write the same mute twice. Only closing mutes
// are ever early: the answer carries no unmute, and no removed or unmanaged
// device, because it keeps only the mutes of devices still bound to an input.
func (s *service) gateMicOpens(ev mixer.Event) (earlyMuted map[string]bool, rejected []rejectedOpen, unplug bool) {
	if !s.connected || s.released {
		return nil, nil, false
	}
	opens, mutes := s.m.MicOpensAndReloadMutes(ev)
	if len(opens) == 0 {
		return nil, nil, false
	}
	earlyMuted = s.applyReloadMutesEarly(mutes)
	rejected, unplug = s.gateMicOpenLEDs(opens)
	return earlyMuted, rejected, unplug
}

// gateMicOpenLEDs writes the direct M-on LED of every open, ahead of the frame
// (LED-14, ADR 0054 section 4), and reports the columns whose write failed with
// an ordinary error and whether a write reported the controller unplugged.
func (s *service) gateMicOpenLEDs(opens []mixer.LED) (rejected []rejectedOpen, unplug bool) {
	for _, led := range opens {
		err := s.leds.WriteOn(led)
		switch {
		case err == nil:
			// A single direct M-on write is not a complete frame and cannot clear an
			// open fault; if the 2 s deadline elapsed with it, publish now (LED-13).
			s.checkLEDFaultDue()
		case rawmidi.IsUnplug(err):
			// The controller is gone; a ControllerDisconnected is on its way.
			return rejected, true
		default:
			// Publish before MicOpenRejected if the deadline elapsed with this write.
			s.checkLEDFaultDue()
			rejected = append(rejected, rejectedOpen{led: led, err: err})
		}
	}
	return rejected, false
}

// applyReloadMutesEarly issues a reload's closing device mutes ahead of the
// gate's first direct M-on write, so a write that blocks the single-threaded
// event loop on one column does not delay the mute another column needs
// (#371, LED-14, ADR 0054 section 4). It reports per device whether the write
// succeeded. A failed early write is not booked here: the reload's own action
// for the device follows in the same turn and carries the normal error
// bookkeeping and retry (SVC-04), so only a successful early mute is one the
// reload's pass must not write again.
func (s *service) applyReloadMutesEarly(mutes []mixer.SetDeviceMute) map[string]bool {
	applied := map[string]bool{}
	for _, mute := range mutes {
		if !mute.Muted || applied[mute.Device] {
			continue // never an early unmute; one write per device is enough
		}
		if err := s.o.Audio.Apply(mute); err == nil {
			applied[mute.Device] = true
		}
	}
	return applied
}

// logRejectedMicOpen logs one warning for a microphone open that was rejected because
// M-on could not be written, using LOG-14's attributes and error.type=led_failed
// (LED-14, LOG-12, ADR 0054 section 4 rule 3). Call after HandleRejectedMicOpens so
// a ConfigChanged reload has the new layout and target attributes.
func (s *service) logRejectedMicOpen(ev mixer.Event, led mixer.LED, err error) {
	about := s.m.About(led)
	attrs := []any{
		logattr.KeyLayout, about.Layout,
		logattr.KeyControl, about.Control,
	}
	if about.TargetID != "" {
		attrs = append(attrs,
			logattr.KeyAppID, about.TargetID,
			logattr.KeyApp, about.Name,
			logattr.KeyAppType, about.Type,
		)
	}
	switch e := ev.(type) {
	case mixer.ButtonPressed:
		attrs = append(attrs, logattr.KeyButton, mixer.LED{Button: e.Button, Column: e.Column}.String())
	case mixer.ButtonReleased:
		attrs = append(attrs, logattr.KeyButton, mixer.LED{Button: e.Button, Column: e.Column}.String())
	}
	attrs = append(attrs, logattr.Error(logattr.ErrLEDFailed, err))
	s.log.Warn("microphone open rejected; LED output is failing", attrs...)
}

// handle passes one event to the mixer and carries out its actions. It reports
// whether the LED frame needs drawing once the batch is handled (LED-10, ADR 0051).
func (s *service) handle(ev mixer.Event) bool {
	if e, ok := ev.(mixer.DeviceMuteRetry); ok {
		timer := s.deviceMuteTimers[e.Device]
		if timer.stop == nil || timer.seq != e.Seq {
			return false
		}
		timer.stop = nil
		s.deviceMuteTimers[e.Device] = timer
	}
	if e, ok := ev.(mixer.ControllerConnected); ok && (s.released || e.Epoch != s.epoch) {
		return false
	}
	s.trackController(ev)
	if _, disconnected := ev.(mixer.ControllerDisconnected); disconnected {
		s.suspendLEDs()
	}
	earlyMuted, rejected, unplug := s.gateMicOpens(ev)
	// An unplug error on the direct M-on write of a deliberate opening M press
	// drops the press and keeps the microphone muted: the controller is gone, so
	// the press must not reach the mixer — no saved mute, no LED write fault, no
	// warning and no rejection feedback. The mixer's state is untouched, so
	// nothing else of this turn changes either (LED-14, ADR 0054 section 4).
	if _, press := ev.(mixer.ButtonPressed); press && unplug {
		return false
	}
	var actions []mixer.Action
	if len(rejected) > 0 {
		rejectedLEDs := make([]mixer.LED, len(rejected))
		for i, r := range rejected {
			rejectedLEDs[i] = r.led
		}
		actions = s.m.HandleRejectedMicOpens(ev, rejectedLEDs)
	} else {
		actions = s.m.Handle(ev)
	}
	// Before the actions and rejection warnings, which write the log (OSD-28).
	if due := s.m.AudioOutageDue(); due != s.outage {
		s.outage = due
		s.o.Display.AudioOutage(due) // the mixer's wait is the 2 s of OSD-22
	}
	if len(rejected) > 0 {
		s.o.Display.MicOpenRejected()
	}
	s.withdrawOutcome()
	for _, r := range rejected {
		s.logRejectedMicOpen(ev, r.led, r.err)
	}
	// A rejected open triggers one normal Draw() in the same turn so an idle
	// controller opens the LED write fault (LED-14, ADR 0054 section 4 rule 2).
	var results []mixer.Event
	draw := len(rejected) > 0
	for _, a := range actions {
		switch a := a.(type) {
		case mixer.SetLED:
			s.leds.Set(a.LED, a.Pattern)
		case mixer.ResendLEDs:
			s.leds.Resend()
		case mixer.StartLEDAnswer:
			if s.connected {
				s.leds.StartAnswer(a.LED, a.Answer)
			}
		case mixer.EndLEDAnswer:
			if a.Column == 0 {
				s.leds.EndAnswer()
			} else {
				s.leds.EndAnswerOn(func(l mixer.LED) bool { return l.Transport == 0 && l.Column == a.Column })
			}
		case mixer.SetDeviceMute:
			if a.Muted && earlyMuted[a.Device] {
				// The same closing mute was already applied before the
				// gate's first direct M-on write, so write it once
				// (#371, LED-14, ADR 0054 section 4).
				results = append(results, mixer.DeviceMuteResult{Device: a.Device, Muted: true})
				continue
			}
			if !a.Muted {
				// An unmute of the device makes any early mute stale:
				// a later mute of the same batch is written again, never
				// suppressed by the early write.
				delete(earlyMuted, a.Device)
			}
			err := s.o.Audio.Apply(a)
			if err != nil {
				s.actionFailed(a, err) // withdraw a refused opening before Feedback (OSD-12)
			}
			results = append(results, mixer.DeviceMuteResult{Device: a.Device, Muted: a.Muted, Err: err, AwaitAudio: awaitAudio(err)})
			continue
		case mixer.KeepDevice:
			var volumeOnly pulse.VolumeRestoreError
			if err := s.applyAudio(a); err != nil && !pulse.IsGone(err) && !errors.As(err, &volumeOnly) {
				results = append(results, mixer.DeviceMuteUnconfirmed{Device: a.Device, Err: err, AwaitAudio: awaitAudio(err)})
			}
			continue
		default:
			s.do(a)
			continue
		}
		draw = true
	}
	// Settle writes after the complete batch, before the next adapter event (ADR 0049).
	for _, result := range results {
		draw = s.handle(result) || draw
	}
	return draw
}

// drawLEDs draws the current frame, and learns from it whether the controller still
// takes LED writes. Only a frame opens or clears a fault, never a single write; one
// that the driver skips until its next retry does neither (LED-13, ADR 0054
// section 1). The caller updates the tray icon afterwards.
func (s *service) drawLEDs() {
	if !s.connected {
		s.suspendLEDs()
		return
	}
	frame := s.leds.Draw()
	switch {
	case frame.Complete:
		s.endLEDFault()
	case frame.Err == nil, rawmidi.IsUnplug(frame.Err):
		// Skipped; or unplugged, and ControllerDisconnected is on its way.
	case s.ledFaultWait == nil && !s.ledFaultDue:
		s.ledFaultWait = time.After(ledFaultDelay) // further failures do not restart it
	default:
		// The frame ended incomplete with a non-unplug error while a fault was already
		// open: if the 2 s deadline elapsed together with the write, publish it now.
		s.checkLEDFaultDue()
	}
}

// suspendLEDs stops drawing: the controller is gone or let go, or Apptrol stops. That
// ends an LED write fault too (LED-13, ADR 0054 section 1).
func (s *service) suspendLEDs() {
	s.leds.Suspend()
	s.endLEDFault()
}

// endLEDFault ends the LED write fault, if there is one, and takes its warning off the
// screen. The tray icon follows at the end of the same pass of the event loop. During
// shutdown Quit has already closed every box (OSD-28).
func (s *service) endLEDFault() {
	s.ledFaultWait = nil
	if s.ledFaultDue {
		s.ledFaultDue = false
		if !s.stopping {
			s.o.Display.LEDFault(false)
		}
	}
}

// sendLED writes one LED for the driver and logs a failed write at debug level,
// as ADR 0051 §9 and docs/log-attributes.md promise. The driver stops each draw
// at the first failure and backs off, so this logs at most once per retry
// (SVC-05, LED-10, ADR 0051).
func (s *service) sendLED(led mixer.LED, on bool) error {
	err := s.writeLED(led, on)
	if err != nil && !errors.Is(err, rawmidi.ErrNotConnected) {
		s.logFor(logattr.Controller).Debug("could not set an LED",
			logattr.KeyLED, led.String(), logattr.Error(logattr.ErrLEDFailed, err))
	}
	return err
}

// beforeLEDWait is a test-only synchronization hook run after the raw LED write
// goroutine starts and before writeLED selects on done and the fault deadline.
// Always nil in production.
var beforeLEDWait func()

// writeLED makes the one raw MIDI write of a frame LED, or of a direct M-on gate, and
// lets the LED write fault become due while that write is still out (LED-13, LED-14,
// OSD-31, TRAY-02, ADR 0054 section 1). A controller may take as long as it likes to
// answer; without this, the event loop would sit inside the driver's Draw for that
// whole time, the fault's one timer would fire unseen, and a frame that completes
// afterwards would take the due warning away with it instead of letting it be sent.
//
// Only the raw write leaves the service goroutine, and at most one is ever in flight:
// this goroutine waits here until that write answers, so the driver, the fault, the tray
// icon and the log stay its own. The due transition runs on the service goroutine before
// the write answers, and the single result is joined before the driver carries on, so
// frame writes, direct M-on writes, retries, disconnect, release and shutdown keep their
// strict order.
//
// When a write result and the deadline are ready together, writeLED does not publish yet
// because that write might be the last one of a complete frame; instead it keeps the
// elapsed tick on s.ledFaultWait. Only a complete active Draw() frame (through
// endLEDFault) clears it without warning; any following write in the same frame, an
// incomplete non-unplug frame, a direct M-on write, or the event loop still publishes it.
func (s *service) writeLED(led mixer.LED, on bool) error {
	deadline := s.ledFaultWait
	if deadline == nil {
		return s.ctl.SetLED(led, on) // no fault waits for its deadline: the ordinary path
	}
	select {
	case <-deadline:
		// The deadline already elapsed before this write began (for example during an
		// earlier write of the same frame): another write is still needed, so the fault
		// is due now, also if this write then stalls.
		s.ledFaultIsDue()
		return s.ctl.SetLED(led, on)
	default:
	}
	ctl := s.ctl // the worker touches nothing else: not the driver, the fault, the tray or the log
	done := make(chan error, 1)
	go func() { done <- ctl.SetLED(led, on) }()
	if beforeLEDWait != nil {
		beforeLEDWait()
	}
	select {
	case err := <-done:
		return err // the write answered before, or together with, the deadline
	case tick := <-deadline:
		select {
		case err := <-done:
			// Both were ready together: do not publish yet because this write might
			// complete the full frame, and put the tick back so the elapsed deadline
			// is never lost if more writes follow, the frame fails, or it was a direct
			// M-on write. endLEDFault still clears it on a complete frame or disconnect.
			rearmed := make(chan time.Time, 1)
			rearmed <- tick
			s.ledFaultWait = rearmed
			return err
		default:
		}
		s.ledFaultIsDue()
		return <-done // join the one write before the driver draws on
	}
}

// checkLEDFaultDue publishes the LED write fault if its 2 s deadline has already
// elapsed without blocking on an unexpired timer (LED-13, OSD-31, TRAY-02).
func (s *service) checkLEDFaultDue() {
	select {
	case <-s.ledFaultWait:
		s.ledFaultIsDue()
	default:
	}
}

// ledFaultIsDue publishes the due moment of an LED write fault, the one moment both
// surfaces read from the service, so the desktop warning and the tray line never
// disagree (LED-13, OSD-31, TRAY-02). The event loop publishes it when the fault's timer
// fires there; the one write that is still out publishes it from writeLED, so a warning
// that is already due reaches both surfaces while the frame is incomplete instead of
// being lost when that frame ends up complete.
func (s *service) ledFaultIsDue() {
	s.ledFaultWait, s.ledFaultDue = nil, true
	s.o.Display.LEDFault(true)
	s.updateTray()
}

func (s *service) after(a mixer.After) {
	var delay time.Duration
	switch a.Reason {
	case mixer.WaitPlayerPause:
		delay = s.o.PauseDelay
	case mixer.WaitSolo:
		delay = soloPauseDelay
	case mixer.WaitAudio:
		delay = audioOutageDelay
	case mixer.WaitAnswer:
		delay = playerAnswerDelay
		if deadline, ok := s.answerDeadlines[a.Key]; ok {
			delete(s.answerDeadlines, a.Key)
			delay = max(time.Until(deadline), 0)
		}
	default:
		return
	}
	time.AfterFunc(delay, func() {
		select {
		case s.events <- mixer.Elapsed(a):
		case <-s.actx.Done():
		}
	})
}

func (s *service) do(a mixer.Action) {
	switch a := a.(type) {
	case mixer.ScheduleDeviceMuteRetry:
		s.scheduleDeviceMuteRetry(a.Device)
	case mixer.CancelDeviceMuteRetry:
		s.cancelDeviceMuteRetry(a.Device)
	case mixer.SetStreamVolume, mixer.SetStreamMute, mixer.ReleaseStream, mixer.SetDeviceVolume, mixer.SetDeviceMute,
		mixer.SetOutputVolume, mixer.SetOutputMute, mixer.ReleaseOutput, mixer.KeepOutput, // output volume, mute and ownership (OUT-01, OUT-05, OUT-06, CTRL-06, ADR 0027)
		mixer.ForgetOutputVolume, mixer.KeepDevice, mixer.ReleaseDevice, mixer.ForgetDeviceVolume: // default ownership (INPUT-09, OUT-03, ADR 0038)
		err := s.applyAudio(a)
		if err != nil {
			s.actionFailed(a, err)
		}
	case mixer.LaunchApp:
		if s.o.Launcher != nil {
			// It logs what it starts, and failures. The outcome goes straight to the
			// display, which knows the screen's state at that moment (OSD-07, OSD-09).
			about := aboutFeedback(s.m.About(a.Button)) // here: the mixer belongs to this loop
			s.o.Launcher.Launch(a, func(o launcher.Outcome) { s.o.Display.Show(launchMessage(about, o)) })
		}
	case mixer.After:
		s.after(a)
	case mixer.PlayerCommand:
		var sentAt time.Time
		err := desktop.ErrCommandDropped // without a desktop, nothing is sent
		if s.o.Desktop != nil {
			// Refusals are logged by the adapter when the answer arrives.
			if d, ok := s.o.Desktop.(interface {
				ApplyWithSendTime(mixer.Action) (time.Time, error)
			}); ok {
				sentAt, err = d.ApplyWithSendTime(a)
			} else {
				err = s.o.Desktop.Apply(a)
			}
		}
		key := a.Connection
		if key == "" {
			key = a.BusName
		}
		if err != nil {
			delete(s.answerDeadlines, key)
			s.actionFailed(a, err)
		} else if a.Command == mixer.CommandPlay || a.Command == mixer.CommandPause {
			if !sentAt.IsZero() {
				deadline := sentAt.Add(playerAnswerDelay)
				s.m.PlayerCommandWindow(a, sentAt, deadline)
				if s.answerDeadlines == nil {
					s.answerDeadlines = map[string]time.Time{}
				}
				s.answerDeadlines[key] = deadline
			} else {
				delete(s.answerDeadlines, key)
			}
		}
		if err != nil && !errors.Is(err, desktop.ErrCommandDropped) { // a drop is in the log already
			s.logFor(logattr.Desktop).Debug("media player command not sent", logattr.KeyPlayerBusName, a.BusName,
				logattr.KeyPlayerCommand, a.Command, logattr.Error(logattr.ErrMediaCommand, err))
		}
	case mixer.ReleaseController:
		// LEDs first: once let go, the other user's Apptrol owns them (SVC-09).
		s.ledsOff()
		s.ctl.Release()
		s.released, s.connected = true, false
		// A released controller is no warning, and its grace is over
		// (TRAY-02, ADR 0053 section 2).
		s.grace = nil
		s.updateStatus()
	case mixer.TakeController:
		s.ctl.Take(a.Epoch) // ControllerConnected follows, and with it the LEDs (LED-07)
		s.released, s.epoch = false, a.Epoch
		// Taking the controller back starts a new grace: until it ends or the
		// controller really connects, the icon shows no warning (TRAY-02,
		// ADR 0053 section 2). The replaced timer is dropped, so an older
		// grace that is still pending cannot end this one.
		s.grace = time.After(s.o.ControllerGrace)
		s.updateStatus()
	case mixer.StateChanged:
		s.saver.Request(s.m.Snapshot())
	case mixer.Feedback:
		// As it is now, after the actions before it.
		if f, ok := s.m.Outcome(); ok {
			s.o.Display.Show(feedbackMessage(f))
		} else {
			s.o.Display.WithdrawQueued() // nothing would watch over an older one any more
		}
	case mixer.MicrophoneLive:
		s.o.Display.WithdrawMute(a.TargetID) // OSD-15
	case mixer.Notice:
		s.logFor(logattr.Mixer).Log(context.Background(), a.Level, a.Msg, a.Attrs...)
	}
}

// actionFailed tells the mixer what was not carried out: the outcome that follows would
// otherwise call it done (OSD-12).
func (s *service) actionFailed(a mixer.Action, err error) {
	s.m.Handle(mixer.ActionFailed{Action: a, Gone: pulse.IsGone(err)})
	s.withdrawOutcome()
}

// withdrawOutcome drops the last outcome from the display's queue once it is not true any
// more (OSD-12).
func (s *service) withdrawOutcome() {
	if s.m.OutcomeOver() {
		s.o.Display.WithdrawQueued()
	}
}

// transportLabels name the launcher buttons as the mixer's log does.
var transportLabels = map[string]string{
	"record":      mixer.Record.String(),
	"marker_set":  mixer.MarkerSet.String(),
	"marker_prev": mixer.MarkerPrev.String(),
	"marker_next": mixer.MarkerNext.String(),
}

// logButtons logs every button set in the active layout, so the log shows why
// a button acts as it does (CFG-13, LOG-15).
func (s *service) logButtons(cfg *config.Config) {
	log := s.logFor(logattr.Config)
	layout := cfg.Layout()
	names := make([]string, 0, len(layout.Buttons))
	for n := range layout.Buttons {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		b := layout.Buttons[n]
		attrs := []any{logattr.KeyLayout, layout.Name, logattr.KeyButton, buttonLabel(n)}
		switch {
		case b.App != "":
			attrs = append(attrs, logattr.KeyButtonMode, "launcher", logattr.KeyLauncherDesktopID, b.App)
		case len(b.Command) > 0:
			attrs = append(attrs, logattr.KeyButtonMode, "launcher", logattr.KeyLauncherCommand, strings.Join(b.Command, " "))
		default:
			attrs = append(attrs, logattr.KeyButtonMode, b.Mode)
		}
		if b.TalkOver {
			attrs = append(attrs, logattr.KeyButtonTalkOver, true)
		}
		log.Info("button configured", attrs...)
	}
}

// finish handles the events already queued when the service stops, then
// shuts down. The stop can win the main loop's select over a queued
// DeviceMuteUnconfirmed: unhandled, its device would miss the final mute
// and the microphone could stay live (INPUT-03, SVC-07, ADR 0049). Only
// what is queued now is taken, so adapters that keep sending cannot hold
// the stop up.
func (s *service) finish(queued <-chan mixer.Event) {
	var batch []mixer.Event
drain:
	for range len(queued) {
		select {
		case e := <-queued:
			batch = append(batch, e)
		default:
			break drain
		}
	}
	for _, e := range Coalesce(batch) {
		s.handle(e)
	}
	s.shutdown()
}

// shutdown saves the state (SVC-05), ends solo so no app stays silenced by it
// while Apptrol is not running (SVC-07) and turns every LED off (LED-08).
func (s *service) shutdown() {
	s.log.Info("Apptrol stopping")
	for dev := range s.deviceMuteTimers {
		s.cancelDeviceMuteRetry(dev)
	}
	// Save before ending solo: the next start restores it (STATE-04).
	s.saver.Request(s.m.Snapshot())
	// Execute the shutdown actions that restore audio. Any mixer LED updates
	// give way to the all-off frame in ledsOff (LED-10, ADR 0051).
	for _, a := range s.m.Shutdown() {
		switch a := a.(type) {
		case mixer.SetDeviceMute:
			s.applyFinalDeviceMute(a)
		case mixer.StateChanged:
		default:
			s.do(a)
		}
	}
	if err := s.saver.Flush(); err != nil {
		s.logFor(logattr.State).Error("could not save the state",
			logattr.KeyFilePath, s.o.StatePath, logattr.Error(logattr.ErrStateNotSaved, err))
	}
	s.ledsOff()
}

func (s *service) applyFinalDeviceMute(a mixer.SetDeviceMute) {
	log := s.logFor(logattr.Audio)
	if err := s.o.Audio.Apply(a); err != nil {
		log.Debug("retrying final microphone mute", logattr.KeyDeviceName, a.Device, logattr.KeyMuted, a.Muted,
			logattr.Error(logattr.ErrAudioApply, err))
		if err := s.o.Audio.Apply(a); err != nil {
			if a.Muted {
				log.Error("final microphone mute failed; the microphone may still be live", logattr.KeyDeviceName, a.Device,
					logattr.KeyMuted, a.Muted, logattr.Error(logattr.ErrAudioApply, err))
			} else {
				// Ending a held cough at stop: the safe direction failed (ADR 0049).
				log.Warn("final microphone unmute failed; the microphone may stay muted", logattr.KeyDeviceName, a.Device,
					logattr.KeyMuted, a.Muted, logattr.Error(logattr.ErrAudioApply, err))
			}
			return
		}
	}
	if a.Muted {
		log.Info("final microphone mute applied", logattr.KeyDeviceName, a.Device)
	}
}

// ledsOff turns every LED off, so none shows a state that no longer applies:
// when Apptrol stops (LED-08), and before it lets go of the controller (SVC-09).
func (s *service) ledsOff() {
	s.suspendLEDs()
	// While released, the other user's session owns the controller (SVC-09).
	// Otherwise write even if the connect event is still queued: a closed device
	// just answers ErrNotConnected, and LED-08 wants the all-off frame.
	if s.released {
		return
	}
	for col := 1; col <= mixer.NumColumns; col++ {
		for _, b := range []mixer.ButtonKind{mixer.ButtonS, mixer.ButtonM, mixer.ButtonR} {
			_ = s.ctl.SetLED(mixer.LED{Button: b, Column: col}, false)
		}
	}
	for _, t := range mixer.AllTransport {
		if l := (mixer.LED{Transport: t}); s.ctl.HasLED(l) {
			_ = s.ctl.SetLED(l, false)
		}
	}
}

// Coalesce drops every slider or knob position that a later event in the same
// batch replaces, so a fast slider move does not flood the audio server. The
// last position of each control is always kept (CTRL-07); all other events are
// kept in order.
func Coalesce(batch []mixer.Event) []mixer.Event {
	last := map[mixer.Control]int{}
	for i, ev := range batch {
		if e, ok := ev.(mixer.ControlMoved); ok {
			last[e.Control] = i
		}
	}
	out := batch[:0:0]
	for i, ev := range batch {
		if e, ok := ev.(mixer.ControlMoved); ok && last[e.Control] != i {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func waitTimeout(wg *sync.WaitGroup, d time.Duration) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
	}
}
