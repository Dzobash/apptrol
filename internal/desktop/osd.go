package desktop

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// OSD is the on-screen display: the service reports what happened, and a goroutine per
// connection shows it (ADR 0052, simple version). No method waits for the desktop or
// the log, also without a session bus or before Run (OSD-28); only Quit waits, for a
// moment.
//
//	session watcher ── SetScreen ────────────────┐
//	service, launchers ── Show, AudioOutage, … ──┤ under mu, never while sending
//	                                             ▼
//	session bus ── answers, signals ────────► osdState ── records ──► log, on a
//	            ◄── one command ── osdSession ──┘                     goroutine of its own
//
// The service calls it from its event loop, the session watcher and launchers from their
// own goroutines.
type OSD struct {
	log  *slog.Logger
	wake chan struct{} // one slot: there is something new

	mu      sync.Mutex // guards all below; held only for work in memory
	state   osdState
	session *osdSession   // the current connection's, or nil
	settled chan struct{} // closed once a quit has nothing left to wait for
	logging bool          // writeRecords runs

	// beforeCall runs when a call is prepared, right before the last check of it. Only
	// tests set it, before Run.
	beforeCall func()
}

// osdQuitWait is how long Quit waits for the four boxes to be closed, as the Status
// line does for its last text (OSD-28, SVC-13).
const osdQuitWait = 200 * time.Millisecond

const (
	audioWarningText = "Audio server not reachable"
	ledWarningText   = "Controller LED output is failing"
)

func newOSD(log *slog.Logger) *OSD {
	return &OSD{log: log, wake: make(chan struct{}, 1), settled: make(chan struct{}),
		state: osdState{screen: mixer.ScreenUnknown}}
}

// OSDEvent is the kind of an on-screen event, for the log (OSD-30).
type OSDEvent string

// The kinds of ordinary feedback (ADR 0052, Logging).
const (
	OSDVolume    OSDEvent = "volume"
	OSDMute      OSDEvent = "mute"
	OSDSolo      OSDEvent = "solo"
	OSDTransport OSDEvent = "transport"
	OSDLauncher  OSDEvent = "launcher"
	OSDMenu      OSDEvent = "menu"
)

// osdProblem is the kind of the warnings and of an OSDProblem.
const osdProblem OSDEvent = "problem"

// OSDFeedback is one outcome to show (OSD-11).
type OSDFeedback struct {
	// Target is the control that the outcome is about. All targets share one place on
	// screen; Target only tells which microphone Muted is about (OSD-15, OSD-27).
	Target string
	Event  OSDEvent
	// Named is the whole message while the screen is unlocked, such as "Discord: 40 %",
	// and Generic the one without any name for all other screen states (OSD-17).
	Named, Generic string
	// Percent is the level of an OSDVolume, which also goes out as the bar (OSD-13).
	Percent int
	// Muted says that the text claims a confirmed mute of the microphone Target.
	// "muting…" does not (OSD-12, OSD-15).
	Muted bool
	// About is for the log only.
	About OSDAbout
}

// OSDAbout is what an outcome is about, for the log records of its notification (LOG-14,
// OSD-30). Empty fields do not apply and are left out.
type OSDAbout struct {
	Layout, Control         string // the control, such as "slider3"
	AppID, AppName, AppType string // what is assigned to it
	Button                  string // the button that caused it, such as "M3"
}

// SetEnabled is `[osd] enabled` of a configuration that was just loaded. Feedback that still
// waits is dropped. Switched off, only the warnings are shown (OSD-05).
func (o *OSD) SetEnabled(enabled bool) {
	o.update(func(s *osdState, _ time.Time) { s.setEnabled(enabled) })
}

// Show shows an outcome in place of the one before.
func (o *OSD) Show(f OSDFeedback) {
	// Here, not when it is sent: nothing may delay a call after its last check.
	f.Named, f.Generic = cleanText(f.Named), cleanText(f.Generic)
	o.update(func(s *osdState, _ time.Time) { s.show(f) })
}

// WithdrawMute says that the microphone target is live: a "muted" about it is closed
// (OSD-15).
func (o *OSD) WithdrawMute(target string) {
	o.update(func(s *osdState, _ time.Time) { s.live(target) })
}

// WithdrawQueued says that the last outcome is not true any more: it is not sent if it
// still waits. One that was sent expires (OSD-12).
func (o *OSD) WithdrawQueued() {
	o.update(func(s *osdState, _ time.Time) { s.withdrawQueued() })
}

// SetScreen reports the screen's state. Only the session watcher calls it, so an older
// state never comes after a newer one. Until the first call no name is shown (OSD-09,
// OSD-17).
func (o *OSD) SetScreen(screen mixer.ScreenState) {
	o.update(func(s *osdState, _ time.Time) { s.setScreen(screen) })
}

// AudioOutage reports that an outage is due for its warning, 2 s after the first
// AudioLost, or that an AudioSnapshot ended it. The service keeps the 2 s (OSD-22,
// OSD-25).
func (o *OSD) AudioOutage(due bool) {
	o.update(func(s *osdState, _ time.Time) { s.problem(audioBox, due) })
}

// LEDFault reports that an LED write fault is due for its warning, 2 s after its start,
// or that it is cleared or superseded (LED-13, OSD-31).
func (o *OSD) LEDFault(due bool) {
	o.update(func(s *osdState, _ time.Time) { s.problem(ledBox, due) })
}

// MicOpenRejected reports a microphone that was not opened because of an LED write
// fault (LED-14, OSD-31).
func (o *OSD) MicOpenRejected() {
	o.update(func(s *osdState, _ time.Time) { s.micRejected() })
}

// OSDProblem is a current problem for the notification that a rejected reload, an invalid
// configuration and a missing controller share (OSD-20).
type OSDProblem struct {
	Text string // fixed, without any name
	// Reload tells one rejected reload from the next, which has the same text and is
	// shown again. It stays the same as long as there is no new one.
	Reload uint64
}

// Problems reports all current problems of the shared notification, the most important
// first. It shows the first one that was not closed since it came up.
func (o *OSD) Problems(current []OSDProblem) {
	o.update(func(s *osdState, _ time.Time) { s.setProblems(current) })
}

// Quit takes all four boxes off the screen. It returns when that is sent, at the latest
// after osdQuitWait. After that no Notify is sent any more, only closes (OSD-28). Call
// it before the context of Bus.Run ends, as that closes the connection.
func (o *OSD) Quit() {
	var connected bool
	o.update(func(s *osdState, _ time.Time) {
		s.quit()
		connected = s.connected
	})
	if !connected {
		return // nothing is on screen that could still be closed
	}
	limit := time.NewTimer(osdQuitWait)
	defer limit.Stop()
	select {
	case <-o.settled:
	case <-limit.C:
	}
}

// update takes something into the state.
func (o *OSD) update(take func(*osdState, time.Time)) {
	defer o.poke()
	o.mu.Lock()
	defer o.unlock()
	now := time.Now()
	o.state.noteLate(now)
	take(&o.state, now)
	if o.session != nil {
		o.session.prune()
	}
}

// unlock releases mu, and has new records written.
func (o *OSD) unlock() {
	if len(o.state.records) > 0 && !o.logging {
		o.logging = true
		go o.writeRecords()
	}
	o.mu.Unlock()
}

// poke wakes the session's goroutine.
func (o *OSD) poke() {
	select {
	case o.wake <- struct{}{}:
	default: // a wake is already waiting, and will find everything
	}
}

// settle ends Quit's wait. mu is held, and no call is on its way to the bus.
func (o *OSD) settle() {
	if !o.state.quitting || o.state.quitWaits() {
		return
	}
	select {
	case <-o.settled:
	default:
		close(o.settled)
	}
}

// writeRecords writes the log records until there are none. It has a goroutine of its
// own, so a log that hangs holds up nothing else: not a close, nor the end of Bus.Run,
// which does not wait for it (OSD-28). There is only one at a time.
func (o *OSD) writeRecords() {
	for {
		o.mu.Lock()
		if len(o.state.records) > 0 {
			r := o.state.records[0]
			o.state.records = o.state.records[1:]
			o.mu.Unlock()
			o.log.Log(context.Background(), r.level, r.msg, r.attrs...)
			continue
		}
		dropped := o.state.dropped
		o.state.records, o.state.dropped = nil, 0
		o.logging = dropped > 0
		o.mu.Unlock()
		if dropped == 0 {
			return
		}
		o.log.Warn("on-screen log records dropped", logattr.KeyOSDDropped, dropped)
	}
}
