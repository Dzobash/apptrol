package service

import (
	"testing"
)

// The fixed tray lines of ADR 0053 section 3, typed out here so that a change
// to the code alone cannot make these tests agree with it (TRAY-03).
const (
	trayLineAudio      = "Audio server not reachable"
	trayLineConfig     = "No valid configuration"
	trayLineController = "Controller not connected"
	trayLineReload     = "Configuration reload rejected; previous configuration active"
)

// trayCase is one hand-written row of the tray rule: the four status facts and
// the level, text, title and reason that ADR 0053 sections 2, 3 and 6 require
// for them. The expectations are spelled out, never derived from trayStatus's
// own rule (TRAY-02, TRAY-03).
type trayCase struct {
	name   string
	facts  trayFacts
	level  TrayLevel
	text   string
	title  string
	reason string
}

var trayCases = []trayCase{
	{
		name:   "ok",
		level:  TrayOK,
		text:   "Running",
		title:  "Apptrol",
		reason: "none",
	},
	{
		name:   "reload_rejected",
		facts:  trayFacts{reloadRejected: true},
		level:  TrayWarning,
		text:   trayLineReload,
		title:  "Apptrol: " + trayLineReload,
		reason: "reload_rejected",
	},
	{
		name:   "controller_missing",
		facts:  trayFacts{controllerMissing: true},
		level:  TrayWarning,
		text:   trayLineController,
		title:  "Apptrol: " + trayLineController,
		reason: "controller_missing",
	},
	{
		name:   "controller_missing+reload_rejected",
		facts:  trayFacts{controllerMissing: true, reloadRejected: true},
		level:  TrayWarning,
		text:   trayLineController + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineController,
		reason: "controller_missing",
	},
	{
		name:   "no_config",
		facts:  trayFacts{noConfig: true},
		level:  TrayProblem,
		text:   trayLineConfig,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		// A rejected reload adds nothing while no valid configuration is
		// loaded (TRAY-02, ADR 0053 section 2).
		name:   "no_config+reload_rejected",
		facts:  trayFacts{noConfig: true, reloadRejected: true},
		level:  TrayProblem,
		text:   trayLineConfig,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "no_config+controller_missing",
		facts:  trayFacts{noConfig: true, controllerMissing: true},
		level:  TrayProblem,
		text:   trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "no_config+controller_missing+reload_rejected",
		facts:  trayFacts{noConfig: true, controllerMissing: true, reloadRejected: true},
		level:  TrayProblem,
		text:   trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineConfig,
		reason: "no_config",
	},
	{
		name:   "audio_outage",
		facts:  trayFacts{audioOutage: true},
		level:  TrayProblem,
		text:   trayLineAudio,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+reload_rejected",
		facts:  trayFacts{audioOutage: true, reloadRejected: true},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+controller_missing",
		facts:  trayFacts{audioOutage: true, controllerMissing: true},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+controller_missing+reload_rejected",
		facts:  trayFacts{audioOutage: true, controllerMissing: true, reloadRejected: true},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineController + "\n" + trayLineReload,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config",
		facts:  trayFacts{audioOutage: true, noConfig: true},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config+reload_rejected",
		facts:  trayFacts{audioOutage: true, noConfig: true, reloadRejected: true},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name:   "audio_outage+no_config+controller_missing",
		facts:  trayFacts{audioOutage: true, noConfig: true, controllerMissing: true},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
	{
		name: "audio_outage+no_config+controller_missing+reload_rejected",
		facts: trayFacts{
			audioOutage:       true,
			noConfig:          true,
			controllerMissing: true,
			reloadRejected:    true,
		},
		level:  TrayProblem,
		text:   trayLineAudio + "\n" + trayLineConfig + "\n" + trayLineController,
		title:  "Apptrol: " + trayLineAudio,
		reason: "audio_outage",
	},
}

// TestTRAY02_LevelForFacts covers all sixteen combinations of the four status
// facts: Problem wins over Warning, and the reason is the first current
// condition's (TRAY-02, ADR 0053 sections 2 and 6).
func TestTRAY02_LevelForFacts(t *testing.T) {
	if len(trayCases) != 16 {
		t.Fatalf("the table holds %d rows, want all 16 fact combinations", len(trayCases))
	}
	for _, c := range trayCases {
		t.Run(c.name, func(t *testing.T) {
			got := trayStatus(c.facts)
			if got.Level != c.level {
				t.Errorf("Level = %v (%d), want %v (%d)", got.Level, got.Level, c.level, c.level)
			}
			if got.Reason != c.reason {
				t.Errorf("Reason = %q, want %q", got.Reason, c.reason)
			}
		})
	}
}

// TestTRAY02_LevelString checks the fixed words of the level, including values
// outside the three levels, which must not panic (TRAY-07, ADR 0053 section 6).
func TestTRAY02_LevelString(t *testing.T) {
	cases := []struct {
		level TrayLevel
		want  string
	}{
		{TrayOK, "ok"},
		{TrayWarning, "warning"},
		{TrayProblem, "problem"},
		{TrayLevel(3), "unknown"},
		{TrayLevel(99), "unknown"},
		{TrayLevel(-1), "unknown"},
	}
	for _, c := range cases {
		if got := c.level.String(); got != c.want {
			t.Errorf("TrayLevel(%d).String() = %q, want %q", int(c.level), got, c.want)
		}
	}
}

// TestTRAY03_TextForFacts covers all sixteen combinations: every current line
// once, in priority order, or "Running"; the title names the first line when
// the level is not OK (TRAY-03, ADR 0053 section 3).
func TestTRAY03_TextForFacts(t *testing.T) {
	if len(trayCases) != 16 {
		t.Fatalf("the table holds %d rows, want all 16 fact combinations", len(trayCases))
	}
	for _, c := range trayCases {
		t.Run(c.name, func(t *testing.T) {
			got := trayStatus(c.facts)
			if got.Text != c.text {
				t.Errorf("Text = %q, want %q", got.Text, c.text)
			}
			if got.Title != c.title {
				t.Errorf("Title = %q, want %q", got.Title, c.title)
			}
			if got.Level == TrayOK && got.Text != "Running" {
				t.Errorf("OK text = %q, want %q", got.Text, "Running")
			}
		})
	}
}

// TestTRAY03_OnlyTheFixedLines checks that the tray text never carries
// anything but ADR 0053's fixed lines: no app, device or player name, no extra
// separator, no empty line (TRAY-03, ADR 0053 section 3).
func TestTRAY03_OnlyTheFixedLines(t *testing.T) {
	allowed := map[string]bool{
		"Audio server not reachable":                                   true,
		"No valid configuration":                                       true,
		"Controller not connected":                                     true,
		"Configuration reload rejected; previous configuration active": true,
		"Running": true,
	}
	for _, c := range trayCases {
		got := trayStatus(c.facts)
		if got.Text == "" {
			t.Errorf("%s: empty text", c.name)
		}
		start := 0
		for i := 0; i <= len(got.Text); i++ {
			if i < len(got.Text) && got.Text[i] != '\n' {
				continue
			}
			line := got.Text[start:i]
			if !allowed[line] {
				t.Errorf("%s: line %q is not one of the fixed texts", c.name, line)
			}
			start = i + 1
		}
		if got.Title != "Apptrol" && got.Title != "Apptrol: "+firstTrayLine(got.Text) {
			t.Errorf("%s: Title = %q does not name the first line", c.name, got.Title)
		}
	}
}

// firstTrayLine returns the text up to its first newline, for the test above.
func firstTrayLine(text string) string {
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			return text[:i]
		}
	}
	return text
}
