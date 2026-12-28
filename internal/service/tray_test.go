package service

import (
	"testing"

	"github.com/Dzobash/apptrol/internal/desktop"
)

// The fixed tray lines of ADR 0053 section 3, typed out here so that a change
// to the code alone cannot make these tests agree with it (TRAY-03).
const (
	trayLineAudio      = "Audio server not reachable"
	trayLineConfig     = "No valid configuration"
	trayLineController = "Controller not connected"
	trayLineLEDs       = "Controller LED output is failing"
	trayLineReload     = "Configuration reload rejected; previous configuration active"
)

// trayCase is one hand-written row of the tray rule: the five status facts and
// the level, text, title and reason that ADR 0053 sections 2, 3 and 6 and ADR 0054
// section 3 require for them. The expectations are spelled out, never derived from trayStatus's
// own rule (TRAY-02, TRAY-03).
type trayCase struct {
	name   string
	facts  trayFacts
	level  desktop.TrayLevel
	text   string
	title  string
	reason string
}

var trayCases = []trayCase{
	{
		name:   "ok",
		level:  desktop.TrayOK,
		text:   "Running",
		title:  "Apptrol",
		reason: "none",
	},
	{
		name:   "reload_rejected",
		facts:  trayFacts{reloadRejected: true},
		level:  desktop.TrayWarning,
		text:   trayLineReload,
		title:  "Apptrol: " + trayLineReload,
		reason: "reload_rejected",
	},
	{
		name:   "controller_missing",
		facts:  trayFacts{controllerMissing: true},
		level:  desktop.TrayWarning,
		text:   trayLineController,
		title:  "Apptrol: " + trayLineController,
		reason: "controller_missing",
	},
	{
		name:   "controller_missing+reload_rejected",
		facts:  trayFacts{controllerMissing: true, reloadRejected: true},
		level:  desktop.TrayWarning,
		text:   trayLineController + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineController,
		reason: "controller_missing",
	},
	{
		name:   "no_config",
		facts:  trayFacts{noConfig: true},
		level:  desktop.TrayProblem,
		text:   trayLineConfig,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		// A rejected reload adds nothing while no valid configuration is
		// loaded (TRAY-02, ADR 0053 section 2).
		name:   "no_config+reload_rejected",
		facts:  trayFacts{noConfig: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineConfig,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "no_config+controller_missing",
		facts:  trayFacts{noConfig: true, controllerMissing: true},
		level:  desktop.TrayProblem,
		text:   trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "no_config+controller_missing+reload_rejected",
		facts:  trayFacts{noConfig: true, controllerMissing: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "audio_outage",
		facts:  trayFacts{audioOutageDue: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+reload_rejected",
		facts:  trayFacts{audioOutageDue: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+controller_missing",
		facts:  trayFacts{audioOutageDue: true, controllerMissing: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+controller_missing+reload_rejected",
		facts:  trayFacts{audioOutageDue: true, controllerMissing: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineController + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config",
		facts:  trayFacts{audioOutageDue: true, noConfig: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config+reload_rejected",
		facts:  trayFacts{audioOutageDue: true, noConfig: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config+controller_missing",
		facts:  trayFacts{audioOutageDue: true, noConfig: true, controllerMissing: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name: "audio_outage+no_config+controller_missing+reload_rejected",
		facts: trayFacts{
			audioOutageDue:    true,
			noConfig:          true,
			controllerMissing: true,
			reloadRejected:    true,
		},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	// The LED write fault with everything but a missing controller (LED-13, ADR 0054
	// section 3).
	{
		name:   "led_output_failing",
		facts:  trayFacts{ledFaultDue: true},
		level:  desktop.TrayWarning,
		text:   trayLineLEDs,
		title:  "Apptrol: " + trayLineLEDs,
		reason: "led_output_failing",
	},
	{
		name:   "led_output_failing+reload_rejected",
		facts:  trayFacts{ledFaultDue: true, reloadRejected: true},
		level:  desktop.TrayWarning,
		text:   trayLineLEDs + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineLEDs,
		reason: "led_output_failing",
	},
	{
		name:   "no_config+led_output_failing",
		facts:  trayFacts{noConfig: true, ledFaultDue: true},
		level:  desktop.TrayProblem,
		text:   trayLineConfig + "\n" + trayLineLEDs,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "no_config+led_output_failing+reload_rejected",
		facts:  trayFacts{noConfig: true, ledFaultDue: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineConfig + "\n" + trayLineLEDs,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "audio_outage+led_output_failing",
		facts:  trayFacts{audioOutageDue: true, ledFaultDue: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineLEDs,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+led_output_failing+reload_rejected",
		facts:  trayFacts{audioOutageDue: true, ledFaultDue: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineLEDs + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config+led_output_failing",
		facts:  trayFacts{audioOutageDue: true, noConfig: true, ledFaultDue: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig + "\n" + trayLineLEDs,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config+led_output_failing+reload_rejected",
		facts:  trayFacts{audioOutageDue: true, noConfig: true, ledFaultDue: true, reloadRejected: true},
		level:  desktop.TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig + "\n" + trayLineLEDs,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
}

// TestTRAY02_CasesCoverEveryCombination keeps trayCases complete: every row
// has its own facts, so 24 rows are all combinations of the five facts but the
// eight that cannot happen: a missing controller ends the LED write fault (LED-13). A
// repeated row cannot hide a missing one (TRAY-02, TRAY-03).
func TestTRAY02_CasesCoverEveryCombination(t *testing.T) {
	seen := map[trayFacts]string{}
	for _, c := range trayCases {
		if other, repeated := seen[c.facts]; repeated {
			t.Errorf("rows %q and %q have the same facts", other, c.name)
		}
		seen[c.facts] = c.name
		if c.facts.controllerMissing && c.facts.ledFaultDue {
			t.Errorf("row %q cannot happen", c.name)
		}
	}
	if len(seen) != 24 {
		t.Errorf("the table holds %d different fact combinations, want all 24", len(seen))
	}
}

// Problem wins over Warning, and the reason is the first current condition's
// (TRAY-02, ADR 0053 sections 2 and 6).
func TestTRAY02_LevelForFacts(t *testing.T) {
	for _, c := range trayCases {
		t.Run(c.name, func(t *testing.T) {
			got := trayStatus(c.facts)
			if got.Level != c.level {
				t.Errorf("Level = %v, want %v", got.Level, c.level)
			}
			if got.Reason != c.reason {
				t.Errorf("Reason = %q, want %q", got.Reason, c.reason)
			}
		})
	}
}

// Every current line once, in priority order, or "Running"; the title names
// the first line when the level is not OK (TRAY-03, ADR 0053 section 3).
func TestTRAY03_TextForFacts(t *testing.T) {
	for _, c := range trayCases {
		t.Run(c.name, func(t *testing.T) {
			got := trayStatus(c.facts)
			if got.Text != c.text {
				t.Errorf("Text = %q, want %q", got.Text, c.text)
			}
			if got.Title != c.title {
				t.Errorf("Title = %q, want %q", got.Title, c.title)
			}
		})
	}
}
