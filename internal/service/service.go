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
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Dzobash/apptrol/examples"
	"github.com/Dzobash/apptrol/internal/audio/pulse"
	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/controller/rawmidi"
	"github.com/Dzobash/apptrol/internal/launcher"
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

// Desktop is the session bus: media players (internal/desktop, ADR 0017).
type Desktop interface {
	Run(ctx context.Context, out chan<- mixer.Event) error
	Apply(a mixer.Action) error // does not wait for the player's answer
}

// Session is logind on the system bus: it reports wake-ups (internal/session, ADR 0023).
type Session interface {
	Run(ctx context.Context, out chan<- mixer.Event) error
}

// Launcher starts apps for launcher buttons (internal/launcher, ADR 0019);
// it does not wait for them.
type Launcher interface {
	Launch(l mixer.LaunchApp)
}

// recordFlash is how long the Record LED lights up when it starts an app (LAUNCH-08).
const recordFlash = 300 * time.Millisecond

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

	// Zero values mean the defaults: the file is checked every second, and the
	// state is saved at most once per second.
	WatchInterval time.Duration
	SaveDelay     time.Duration
	LEDResync     time.Duration // zero: audioLEDResync
	PauseDelay    time.Duration // zero: playerPauseDelay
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

type service struct {
	o    Options
	log  *slog.Logger // apptrol.component=service; see logFor for the others
	logs map[string]*slog.Logger
	m    *mixer.Mixer
	ctl  Controller
	port string
	// flashEnd fires when the Record LED's flash is over (LAUNCH-08).
	flashEnd <-chan time.Time
	saver    *state.Saver
	// events and actx let the pause delay's timers hand PlayerPauseSettled
	// back to the loop; actx ends with the adapters (MEDIA-09).
	events chan<- mixer.Event
	actx   context.Context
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
	// epoch is the mixer's epoch from the last TakeController: only a connect
	// of a session opened since counts as connected (SVC-09, SVC-13).
	epoch uint64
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
	s.saver = state.NewSaver(o.StatePath, o.SaveDelay, func(err error) {
		s.logFor(logattr.State).Warn("could not save the state",
			logattr.KeyFilePath, o.StatePath, logattr.Error(logattr.ErrStateNotSaved, err))
	})
	s.saver.Loaded(saved)
	s.ctl = o.NewController(s.port)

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
		runs = append(runs, func() { _ = o.Desktop.Run(actx, events) })
	}
	if o.Session != nil {
		runs = append(runs, func() { _ = o.Session.Run(actx, events) })
	}
	for _, run := range runs {
		wg.Add(1)
		go func() { defer wg.Done(); run() }()
	}

	s.updateStatus()
	s.log.Info("Apptrol running")
	var ledResync <-chan time.Time // see audioLEDResync
	for {
		select {
		case <-ctx.Done():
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
		case <-ledResync:
			ledResync = nil
			s.handle(mixer.ControllerConnected{Resync: true})
		case <-s.flashEnd:
			s.flashEnd = nil
			_ = s.ctl.SetLED(mixer.LED{Transport: mixer.Record}, false)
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
			for _, e := range Coalesce(batch) {
				if _, ok := e.(mixer.AudioSnapshot); ok {
					ledResync = time.After(o.LEDResync)
				}
				s.trackController(e)
				s.handle(e)
			}
			s.updateStatus()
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
// Apptrol it comes from (LOG-10).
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
		log.Warn("the configuration file was removed; keeping the current settings",
			logattr.KeyFilePath, path, logattr.Error(logattr.ErrConfigRemoved, nil))
		return
	case ch.Err != nil:
		log.Error("cannot read the changed configuration; keeping the current settings",
			logattr.KeyFilePath, path, logattr.Error(logattr.ErrConfigUnreadable, ch.Err))
		return
	}
	cfg, warnings, err := s.parseConfig(ch.Data)
	if err != nil {
		s.invalidConfig("the changed configuration is invalid; keeping the current settings", path, err)
		return
	}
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
	s.updateStatus()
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
// correct the Status line afterwards. While the controller is let go, a late
// event from it does not change that either (SVC-09).
func (s *service) trackController(ev mixer.Event) {
	switch e := ev.(type) {
	case mixer.ControllerConnected:
		// A session opened before the last release reports an older epoch.
		if !e.Resync && e.Epoch == s.epoch {
			s.connected = !s.released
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

// handle passes one event to the mixer and carries out its actions. Write
// results follow the full action batch, in order, before the next loop event.
func (s *service) handle(ev mixer.Event) {
	if e, ok := ev.(mixer.DeviceMuteRetry); ok {
		timer := s.deviceMuteTimers[e.Device]
		if timer.stop == nil || timer.seq != e.Seq {
			return
		}
		timer.stop = nil
		s.deviceMuteTimers[e.Device] = timer
	}
	queue := []mixer.Event{ev}
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		for _, a := range s.m.Handle(next) {
			switch a := a.(type) {
			case mixer.SetDeviceMute:
				err := s.o.Audio.Apply(a)
				queue = append(queue, mixer.DeviceMuteResult{Device: a.Device, Muted: a.Muted, Err: err, AwaitAudio: awaitAudio(err)})
			case mixer.KeepDevice:
				// A failed guard restore can leave the microphone live; the
				// mixer asks again for its own mute. A failed volume restore
				// whose mute was accepted is only logged. A lost connection
				// keeps M lit until the reconnect snapshot applies the mute
				// again, without a retry on the backoff (INPUT-03, SVC-04,
				// ADR 0049).
				var volumeOnly pulse.VolumeRestoreError
				if err := s.applyAudio(a); err != nil && !pulse.IsGone(err) && !errors.As(err, &volumeOnly) {
					queue = append(queue, mixer.DeviceMuteUnconfirmed{Device: a.Device, Err: err, AwaitAudio: awaitAudio(err)})
				}
			default:
				s.do(a)
			}
		}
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

// awaitAudio reports a failure that a device removal or a reconnect
// snapshot settles, so retrying it now does not help (SVC-04, ADR 0049).
func awaitAudio(err error) bool {
	return pulse.IsGone(err) || errors.Is(err, pulse.ErrNotConnected)
}

// applyAudio carries out one audio action and logs a failure.
func (s *service) applyAudio(a mixer.Action) error {
	err := s.o.Audio.Apply(a)
	switch {
	case err == nil:
	case awaitAudio(err):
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

func (s *service) do(a mixer.Action) {
	switch a := a.(type) {
	case mixer.ScheduleDeviceMuteRetry:
		s.scheduleDeviceMuteRetry(a.Device)
	case mixer.CancelDeviceMuteRetry:
		s.cancelDeviceMuteRetry(a.Device)
	case mixer.SetStreamVolume, mixer.SetStreamMute, mixer.SetDeviceVolume,
		mixer.SetOutputVolume, mixer.SetOutputMute, mixer.ReleaseOutput, mixer.KeepOutput, // output volume, mute and ownership (OUT-01, OUT-05, OUT-06, CTRL-06, ADR 0027)
		mixer.ForgetOutputVolume, mixer.KeepDevice, mixer.ReleaseDevice, mixer.ForgetDeviceVolume, // default ownership (INPUT-09, OUT-03, ADR 0038)
		mixer.SetDeviceMute: // handle and shutdown report its result; here it is at least applied and logged (ADR 0049)
		_ = s.applyAudio(a)
	case mixer.SetLED:
		if s.released {
			return // retry results can change LEDs after the controller was let go
		}
		if err := s.ctl.SetLED(a.LED, a.On); err != nil && !errors.Is(err, rawmidi.ErrNotConnected) {
			s.logFor(logattr.Controller).Debug("could not set an LED",
				logattr.KeyLED, a.LED.String(), logattr.Error(logattr.ErrLEDFailed, err))
		}
	case mixer.LaunchApp:
		if s.o.Launcher != nil {
			s.o.Launcher.Launch(a) // logs what it starts, and failures
		}
		if a.Button == (mixer.LED{Transport: mixer.Record}) {
			// The mixer has no clock: the service flashes the LED (LAUNCH-08).
			_ = s.ctl.SetLED(a.Button, true)
			s.flashEnd = time.After(recordFlash)
		}
	case mixer.HoldPauseLED:
		// The mixer has no clock: the event comes back after the delay, and
		// the mixer drops it if the player changed its status meanwhile
		// (MEDIA-09, ADR 0033).
		time.AfterFunc(s.o.PauseDelay, func() {
			select {
			case s.events <- mixer.PlayerPauseSettled(a):
			case <-s.actx.Done():
			}
		})
	case mixer.PlayerCommand:
		if s.o.Desktop == nil {
			return
		}
		// Refusals are logged by the adapter when the answer arrives.
		if err := s.o.Desktop.Apply(a); err != nil {
			s.logFor(logattr.Desktop).Debug("media player command not sent", logattr.KeyPlayerBusName, a.BusName,
				logattr.KeyPlayerCommand, a.Command, logattr.Error(logattr.ErrMediaCommand, err))
		}
	case mixer.ReleaseController:
		// LEDs first: once let go, the other user's Apptrol owns them (SVC-09).
		s.ledsOff()
		s.ctl.Release()
		s.released, s.connected = true, false
		s.updateStatus()
	case mixer.TakeController:
		s.ctl.Take(a.Epoch) // ControllerConnected follows, and with it the LEDs (LED-07)
		s.released, s.epoch = false, a.Epoch
		s.updateStatus()
	case mixer.StateChanged:
		s.saver.Request(s.m.Snapshot())
	case mixer.Notice:
		s.logFor(logattr.Mixer).Log(context.Background(), a.Level, a.Msg, a.Attrs...)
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
		s.trackController(e)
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
