package service

import "strings"

// TrayLevel is the tray icon's level: what a glance tells the owner about
// whether Apptrol can still do its job (TRAY-02, ADR 0053 section 2). The
// values are ordered by severity, which is how trayStatus picks the worst one.
type TrayLevel int

const (
	// TrayOK means none of the conditions below holds.
	TrayOK TrayLevel = iota
	// TrayWarning means Apptrol runs, but something it needs is missing.
	TrayWarning
	// TrayProblem means Apptrol cannot do its job at all.
	TrayProblem
)

// String gives the level's fixed word for logs and tests. An unknown value
// says "unknown" instead of panicking, so a level that a later part adds
// cannot crash the service (TRAY-07, ADR 0053 section 6).
func (l TrayLevel) String() string {
	switch l {
	case TrayOK:
		return "ok"
	case TrayWarning:
		return "warning"
	case TrayProblem:
		return "problem"
	default:
		return "unknown"
	}
}

// TrayStatus is one immutable snapshot of what the tray shows: the level and
// the texts that go with it (TRAY-02, TRAY-03, ADR 0053 sections 2 and 3).
// The event loop builds it and the tray goroutine only reads it, so it is a
// plain comparable value and never holds mixer state (TRAY-06).
type TrayStatus struct {
	Level  TrayLevel
	Title  string
	Text   string
	Reason string
}

// trayFacts are the service's own status facts that decide the tray icon's
// level and text (TRAY-02, TRAY-03, ADR 0053 section 2). The service sets
// them from what the mixer exposes read-only (ADR 0015); the tray rule only
// reads them.
type trayFacts struct {
	// audioOutage is true from the first audio.Lost until an audio snapshot
	// arrives, 2 s later for the tray as for LED-12 (ADR 0051) — false while
	// audio is fine.
	audioOutage bool
	// noConfig is true while the mixer waits for a valid configuration,
	// SVC-13's "waiting for a valid configuration".
	noConfig bool
	// controllerMissing is true while no controller is connected and no grace
	// runs. It stays false during the service's 5 s grace after start and
	// after taking the controller back, and while the controller is released
	// for another user (SVC-09, ADR 0053 section 2).
	controllerMissing bool
	// reloadRejected is true after a reload failed — removed, unreadable or
	// invalid — while the previous valid configuration still runs, until a
	// reload succeeds (CFG-07, ADR 0051 section 4).
	reloadRejected bool
}

// trayReasonNone is the reason of a status with no current condition, the
// fixed value the level-change log record carries (ADR 0053 section 6).
const trayReasonNone = "none"

// trayCondition is one row of the tray rule: the fact that raises it, its
// level, its fixed line and its reason (TRAY-02, TRAY-03, ADR 0053 sections
// 2, 3 and 6). The rows are in priority order, Problem first, so the first
// current row gives the title's line and the reason.
type trayCondition struct {
	active func(trayFacts) bool
	level  TrayLevel
	line   string
	reason string
}

// trayConditions is the whole tray rule. ADR 0054 adds one row for
// led_output_failing between controller_missing and reload_rejected; nothing
// else here changes (ADR 0054, issue #371).
var trayConditions = []trayCondition{
	{
		active: func(f trayFacts) bool { return f.audioOutage },
		level:  TrayProblem,
		line:   "Audio server not reachable",
		reason: "audio_outage",
	},
	{
		active: func(f trayFacts) bool { return f.noConfig },
		level:  TrayProblem,
		line:   "No valid configuration",
		reason: "no_config",
	},
	{
		active: func(f trayFacts) bool { return f.controllerMissing },
		level:  TrayWarning,
		line:   "Controller not connected",
		reason: "controller_missing",
	},
	{
		// The service raises this only while a valid configuration runs;
		// checking noConfig here too keeps a rejected reload that outlives
		// its configuration out of the text (TRAY-02, ADR 0053 section 2).
		active: func(f trayFacts) bool { return f.reloadRejected && !f.noConfig },
		level:  TrayWarning,
		line:   "Configuration reload rejected; previous configuration active",
		reason: "reload_rejected",
	},
}

// trayStatus turns the service's status facts into the tray's level and text
// (TRAY-02, TRAY-03, ADR 0053 sections 2 and 3). Problem wins over Warning,
// and every current line is listed once, in priority order.
func trayStatus(f trayFacts) TrayStatus {
	level := TrayOK
	reason := trayReasonNone
	var lines []string
	for _, c := range trayConditions {
		if !c.active(f) {
			continue
		}
		if c.level > level {
			level = c.level
		}
		// The table's first current row names the icon, so the title says
		// the most severe reason (ADR 0053 section 3).
		if len(lines) == 0 {
			reason = c.reason
		}
		lines = append(lines, c.line)
	}
	st := TrayStatus{Level: level, Reason: reason}
	if len(lines) == 0 {
		st.Title = "Apptrol"
		st.Text = "Running"
		return st
	}
	st.Title = "Apptrol: " + lines[0]
	st.Text = strings.Join(lines, "\n")
	return st
}
