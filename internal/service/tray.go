package service

import (
	"strings"

	"github.com/Dzobash/apptrol/internal/desktop"
)

// trayFacts are the service's own status facts that decide the tray icon's
// level and text (TRAY-02, TRAY-03, ADR 0053 section 2). The service sets
// them from what the mixer exposes read-only (ADR 0015); the tray rule only
// reads them.
type trayFacts struct {
	// audioOutageDue is true once 2 s have passed after the first
	// mixer.AudioLost without an AudioSnapshot, the same moment as LED-12
	// (ADR 0051), until a snapshot arrives.
	audioOutageDue bool
	// noConfig is true while the mixer waits for a valid configuration,
	// SVC-13's "waiting for a valid configuration".
	noConfig bool
	// controllerMissing is true while no controller is connected and no grace
	// runs. It stays false during the service's 5 s grace after start and
	// after taking the controller back, and while the controller is released
	// for another user (SVC-09, ADR 0053 section 2).
	controllerMissing bool
	// ledFaultDue is true once an LED write fault has lasted 2 s, the same moment
	// as the display's warning (OSD-31), until the fault ends. Never together with
	// controllerMissing: a disconnect ends the fault (LED-13, ADR 0054 section 1).
	ledFaultDue bool
	// reloadRejected is true after a reload failed — removed, unreadable or
	// invalid — while the previous valid configuration still runs, until a
	// reload succeeds (CFG-07, ADR 0051 section 4).
	reloadRejected bool
	// rejectedReloads counts every rejected reload, also one that changes no fact
	// above, as each is shown on screen again (OSD-20, OSD-27).
	rejectedReloads uint64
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
	level  desktop.TrayLevel
	line   string
	reason string
	// shared: it is also shown in the notification that some problems share. again: each
	// rejected reload shows it there once more (OSD-20, OSD-27).
	shared, again bool
}

// trayConditions is the whole tray rule.
var trayConditions = []trayCondition{
	{
		active: func(f trayFacts) bool { return f.audioOutageDue },
		level:  desktop.TrayProblem,
		line:   "Audio server not reachable",
		reason: "audio_outage",
	},
	{
		active: func(f trayFacts) bool { return f.noConfig },
		level:  desktop.TrayProblem,
		line:   "No valid configuration",
		reason: "no_config",
		shared: true,
		again:  true,
	},
	{
		active: func(f trayFacts) bool { return f.controllerMissing },
		level:  desktop.TrayWarning,
		line:   "Controller not connected",
		reason: "controller_missing",
		shared: true,
	},
	{
		// Apptrol only knows that the system refuses the writes, not what the
		// LEDs show (LED-13, ADR 0054 section 3). Its desktop warning has a box
		// of its own (OSD-31, ADR 0052).
		active: func(f trayFacts) bool { return f.ledFaultDue },
		level:  desktop.TrayWarning,
		line:   "Controller LED output is failing",
		reason: "led_output_failing",
	},
	{
		// The service raises this only while a valid configuration runs;
		// checking noConfig here too keeps a rejected reload that outlives
		// its configuration out of the text (TRAY-02, ADR 0053 section 2).
		active: func(f trayFacts) bool { return f.reloadRejected && !f.noConfig },
		level:  desktop.TrayWarning,
		line:   "Configuration reload rejected; previous configuration active",
		reason: "reload_rejected",
		shared: true,
		again:  true,
	},
}

// sharedProblems are the current problems of the shared notification, with the tray's
// lines and in its order (OSD-20, ADR 0052).
func sharedProblems(f trayFacts) []desktop.OSDProblem {
	var problems []desktop.OSDProblem
	for _, c := range trayConditions {
		if !c.shared || !c.active(f) {
			continue
		}
		p := desktop.OSDProblem{Text: c.line}
		if c.again {
			p.Reload = f.rejectedReloads
		}
		problems = append(problems, p)
	}
	return problems
}

// trayStatus turns the service's status facts into the tray's level and text
// (TRAY-02, TRAY-03, ADR 0053 sections 2 and 3). Problem wins over Warning,
// and every current line is listed once, in priority order: Text has them all,
// for the tooltip's description, and Title only the first (desktop.TrayStatus).
func trayStatus(f trayFacts) desktop.TrayStatus {
	level := desktop.TrayOK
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
	st := desktop.TrayStatus{Level: level, Reason: reason}
	if len(lines) == 0 {
		st.Title = "Apptrol"
		st.Text = "Running"
		return st
	}
	st.Title = "Apptrol: " + lines[0]
	st.Text = strings.Join(lines, "\n")
	return st
}
