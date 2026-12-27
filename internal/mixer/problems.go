package mixer

import (
	"log/slog"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// problem is a fault the column LEDs show with a running light (LED-12,
// ADR 0051 section 4). A higher value wins: without a valid configuration
// nothing is assigned, so the audio server does not matter yet.
type problem uint8

const (
	noProblem     problem = iota
	problemAudio          // no connection to the audio server, for 2 s
	problemConfig         // no valid configuration is loaded
)

// String is the problem's value of apptrol.problem.
func (p problem) String() string {
	switch p {
	case problemAudio:
		return "audio_server_lost"
	case problemConfig:
		return "config_invalid"
	}
	return "none"
}

// pattern is the problem's value of apptrol.led_pattern.
func (p problem) pattern() string {
	if p == problemConfig {
		return "running_light_smr"
	}
	return "running_light_mr"
}

// audioWait is the 2 s wait from an outage's first AudioLost (LED-12).
var audioWait = waitKey{reason: WaitAudio}

// AudioOutageDue reports whether the audio outage is due: an outage opened
// by the first AudioLost has lasted 2 s without an AudioSnapshot. It is the
// moment the LED-12 pattern is due, also when no column shows it (a higher
// problem, or microphones on every slider). Only an AudioSnapshot ends it.
// It exposes a fact for the service, e.g. the status tray icon and the
// outage notification, without I/O (ADR 0051 section 4, ADR 0053).
func (m *Mixer) AudioOutageDue() bool { return m.outageDue }

// audioElapsed starts the audio-server pattern once the outage has lasted 2 s.
func (m *Mixer) audioElapsed(a *actions) {
	if m.audioState != audioLost {
		return
	}
	m.outageDue = true
	m.syncLEDs(a, false)
}

// topProblem returns the highest problem that is due.
func (m *Mixer) topProblem() problem {
	switch {
	case m.waiting != nil:
		return problemConfig
	case m.outageDue:
		return problemAudio
	}
	return noProblem
}

// hasColumnForPattern reports whether a column can show a problem pattern:
// one whose slider is not a microphone (LED-04, ADR 0051 section 4).
func (m *Mixer) hasColumnForPattern() bool {
	for col := 1; col <= NumColumns; col++ {
		if !m.isInputColumn(col) {
			return true
		}
	}
	return false
}

// updateProblem decides which problem pattern the column LEDs show and logs
// each problem once per occurrence: `started` when its pattern first becomes
// visible, `ended` when the problem itself ends or a different one takes
// over, and only if `started` was logged; a pattern that merely loses its
// last column and comes back logs nothing, and each `not visible` reason is
// logged at most once per outage (ADR 0051 section 9). The LEDs follow in
// ledStates.
//
// A pattern is visible when the column LEDs' wanted picture shows it: no
// higher problem covers it and at least one column can carry it. Whether a
// controller is connected or released at that moment does not matter: the
// records describe the problem, the picture is drawn as soon as a controller
// is back, and connection and release have their own records (ADR 0051
// section 9).
func (m *Mixer) updateProblem(a *actions) {
	top := m.topProblem()
	shown := top
	if !m.hasColumnForPattern() {
		shown = noProblem // with a configuration only: without one there are no inputs
	}
	// The occurrence of the logged problem ends when the problem itself ends
	// or a different one takes over; losing the last column does not end it,
	// so the pattern shows again without another record.
	if m.problemLogged != noProblem && m.problemLogged != top {
		a.notice(slog.LevelInfo, "problem pattern ended", logattr.KeyProblem, m.problemLogged.String())
		m.problemLogged = noProblem
	}
	if shown != noProblem && m.problemLogged == noProblem {
		a.notice(slog.LevelInfo, "problem pattern started",
			logattr.KeyProblem, shown.String(), logattr.KeyLEDPattern, shown.pattern())
		m.problemLogged = shown
	}
	m.problemShown = shown
	// A due pattern that cannot be seen is logged at most once per outage:
	// a snapshot starts a fresh audio outage, and a new top problem a fresh
	// no-column occurrence.
	if !m.outageDue {
		m.hiddenCovered = false
	}
	if top != problemAudio {
		m.hiddenNoColumn = false
	}
	if m.outageDue && shown == problemConfig && !m.hiddenCovered {
		m.hiddenCovered = true
		a.notice(slog.LevelDebug, "problem pattern not visible; a higher problem shows",
			logattr.KeyProblem, problemAudio.String(), logattr.KeyLEDPattern, shown.pattern())
	}
	if top != noProblem && shown == noProblem && !m.hiddenNoColumn {
		m.hiddenNoColumn = true
		a.notice(slog.LevelDebug, "problem pattern not visible; every slider holds a microphone",
			logattr.KeyProblem, top.String())
	}
}
