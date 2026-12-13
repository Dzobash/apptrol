package config

import (
	"strings"
	"testing"
)

// requireWarnings fails unless the configuration's warnings are exactly want,
// in order, so a case that must not warn proves that nothing else does.
func requireWarnings(t *testing.T, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("warnings:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// Two outputs that both follow the audio server's default output always want
// the same device, and the first control owns it, so the later control never
// controls anything; the configuration warns and names both (CFG-12, CFG-20,
// OUT-04, ADR 0038).
func TestCFG12_DuplicateDefaultOutputsWarn(t *testing.T) {
	_, warnings := mustParse(t, `
[outputs.main]
device = "default"
[outputs.aux]
device = "default"
[layouts.default]
slider1 = "main"
knob1   = "aux"
`)
	requireWarnings(t, warnings, []string{
		`outputs "main" (slider1) and "aux" (knob1) both follow the default output device; an earlier control always owns it, so "aux" on knob1 never controls anything`,
	})
}

// With three defaults every pair is warned about, and no message claims that
// the middle control owns the device: the first one does, so the wording only
// says an earlier control owns it (CFG-12, OUT-04, ADR 0038).
func TestCFG12_ThreeDefaultOutputsNameNoWrongOwner(t *testing.T) {
	_, warnings := mustParse(t, `
[outputs.a]
device = "default"
[outputs.b]
device = "default"
[outputs.c]
device = "default"
[layouts.default]
slider1 = "a"
slider2 = "b"
slider3 = "c"
`)
	requireWarnings(t, warnings, []string{
		`outputs "a" (slider1) and "b" (slider2) both follow the default output device; an earlier control always owns it, so "b" on slider2 never controls anything`,
		`outputs "a" (slider1) and "c" (slider3) both follow the default output device; an earlier control always owns it, so "c" on slider3 never controls anything`,
		`outputs "b" (slider2) and "c" (slider3) both follow the default output device; an earlier control always owns it, so "c" on slider3 never controls anything`,
	})
}

// The same holds for inputs, in their own table and message (CFG-12, CFG-20,
// INPUT-09, ADR 0038).
func TestCFG12_DuplicateDefaultInputsWarn(t *testing.T) {
	_, warnings := mustParse(t, `
[inputs.mic]
device = "default"
[inputs.mic2]
device = "default"
[layouts.default]
slider7 = "mic"
slider8 = "mic2"
`)
	requireWarnings(t, warnings, []string{
		`inputs "mic" (slider7) and "mic2" (slider8) both follow the default input device; an earlier control always owns it, so "mic2" on slider8 never controls anything`,
	})
}

// A default and a fixed target still overlap only while the default is that
// very device, which the mixer handles and logs, so the configuration stays
// quiet about them (CFG-12, OUT-04, INPUT-09, ADR 0038).
func TestCFG12_DefaultAndFixedDoNotWarn(t *testing.T) {
	cfg, warnings := mustParse(t, `
[outputs.main]
device = "default"
[outputs.headphones]
match = ["apptrol-test-headphones"]
[inputs.mic]
device = "default"
[inputs.line]
match = ["apptrol-test-line"]
[layouts.default]
slider1 = "main"
knob1   = "headphones"
slider7 = "mic"
slider8 = "line"
`)
	requireWarnings(t, warnings, nil)
	// Both default targets still follow the default at runtime (ADR 0038).
	s := cfg.Setup()
	for id, follows := range map[string]bool{"main": true, "headphones": false, "mic": true, "line": false} {
		if got := s.Targets[id].FollowsDefault; got != follows {
			t.Errorf("%s follows the default = %v, want %v", id, got, follows)
		}
	}
}

// First-control ownership applies within each kind, so a default output and a
// default input on their own controls do not collide (CFG-12, ADR 0038).
func TestCFG12_DefaultsOfDifferentKindsDoNotWarn(t *testing.T) {
	_, warnings := mustParse(t, `
[outputs.main]
device = "default"
[inputs.mic]
device = "default"
[layouts.default]
slider1 = "main"
slider7 = "mic"
`)
	requireWarnings(t, warnings, nil)
}

// Only the active layout decides who owns a device, and this version uses only
// [layouts.default], so defaults in two layouts never share one (CFG-12,
// ADR 0038).
func TestCFG12_DuplicateDefaultsInDifferentLayoutsDoNotWarn(t *testing.T) {
	_, warnings := mustParse(t, `
[outputs.main]
device = "default"
[outputs.aux]
device = "default"
[layouts.default]
slider1 = "main"
[layouts.other]
slider2 = "aux"
`)
	requireWarnings(t, warnings, []string{
		`layouts.other: only the "default" layout is used in this version; "other" is ignored`,
	})
}
