package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Dzobash/apptrol/internal/mixer"
)

func launcherLabelText(b Button) string {
	if b.Label == nil {
		return ""
	}
	return *b.Label
}

// OSD-05: the [osd] table (ADR 0052). These tests pin the parsing and the defaults.

func TestOSD05_Defaults(t *testing.T) {
	// Absent table, empty table and the key alone give the right defaults.
	for _, tc := range []struct {
		name, src string
		want      OSD
	}{
		{"absent table", minimal, OSD{Enabled: true}},
		{"empty table", minimal + "[osd]\n", OSD{Enabled: true}},
		{"enabled alone", minimal + "[osd]\nenabled = false\n", OSD{Enabled: false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, _ := mustParse(t, tc.src)
			if cfg.OSD != tc.want {
				t.Errorf("OSD = %+v, want %+v", cfg.OSD, tc.want)
			}
		})
	}
}

func TestOSD05_UnknownKey(t *testing.T) {
	// Refused exactly as in the other tables (CFG-07).
	ps := problemsOf(t, minimal+"[osd]\npopup = true\n")
	requireProblem(t, ps, "osd.popup: unknown setting")
}

// CFG-07: the [osd] key is a decoder setting (OSD-05, ADR 0052), so two
// spellings must be rejected just as they are in [log].
func TestCFG07_OSDSettingsWrittenInTwoSpellingsAreRejected(t *testing.T) {
	for _, tc := range []struct{ name, settings, want string }{
		{"enabled", "enabled = true\nEnabled = false", `osd: "Enabled" and "enabled" are the same setting; keep one`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := repeatParse(t, minimal+"[osd]\n"+tc.settings+"\n", 50)
			if want := []string{tc.want}; !reflect.DeepEqual(ps, want) {
				t.Fatalf("problems = %q, want %q", ps, want)
			}
		})
	}
}

// CFG-07: the decoder matches the [osd] table name with Unicode case folding,
// so ["oſd"] (long s) is [osd]. settingTable must agree via EqualFold, or two
// spellings of a setting inside it would not be rejected; ToLower would keep
// them apart.
func TestCFG07_LongSInOSTableNameStillFoldsSettings(t *testing.T) {
	ps := repeatParse(t, minimal+"\n[\"oſd\"]\nEnabled = true\nenabled = false\n", 50)
	want := []string{`osd: "Enabled" and "enabled" are the same setting; keep one`}
	if !reflect.DeepEqual(ps, want) {
		t.Fatalf("problems = %q, want %q", ps, want)
	}
}

// CFG-07: U+0130 has no SimpleFold partner. Lowercasing it to i must not make
// İf_running another spelling of if_running; it is an unknown setting instead.
func TestCFG07_ButtonRejectsDottedIAsUnknown(t *testing.T) {
	ps := repeatParse(t, withButtons(`record = { app = "discord", if_running = "start", "İf_running" = "skip" }`), 50)
	want := []string{`layouts.default.buttons.record."İf_running": unknown setting`}
	if !reflect.DeepEqual(ps, want) {
		t.Fatalf("problems = %q, want %q", ps, want)
	}
}

// CFG-07: the launcher name key added for OSD-06 (ADR 0052) is a setting;
// the button name itself remains a case-sensitive name chosen by the user.
func TestCFG07_LauncherNameWrittenInTwoSpellingsIsRejected(t *testing.T) {
	ps := repeatParse(t, withButtons(`record = { app = "discord", name = "one", Name = "two" }`), 50)
	want := []string{`layouts.default.buttons.record: "Name" and "name" are the same setting; keep one`}
	if !reflect.DeepEqual(ps, want) {
		t.Fatalf("problems = %q, want %q", ps, want)
	}
}

func TestOSD05_WrongType(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{minimal + "[osd]\nenabled = \"yes\"\n", "osd.enabled: expected boolean, found text"},
	} {
		requireProblem(t, problemsOf(t, tc.src), tc.want)
	}
}

// OSD-05: "osd = false" is an easy mistake for an on/off setting. The decoder
// reports a type mismatch for the Go struct; the message must instead hint at
// the [osd] table, in any spelling of the key and for any value type.
func TestOSD05_OSDAsSingleValueHintsAtTheTable(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"osd = false\n", "line 1: osd: write a table [osd] with enabled = true or false"},
		{"osd = 1\n", "line 1: osd: write a table [osd] with enabled = true or false"},
		{"OSD = false\n", "line 1: OSD: write a table [osd] with enabled = true or false"},
		{"Osd = \"yes\"\n", "line 1: Osd: write a table [osd] with enabled = true or false"},
	} {
		ps := problemsOf(t, tc.src)
		if len(ps) != 1 || ps[0] != tc.want {
			t.Errorf("src %q: problems = %q, want only %q", tc.src, ps, tc.want)
		}
	}
}

// A configuration with [osd] set parses to a Config that differs from the
// same configuration without it only in the OSD field: the new key changes
// nothing else (OSD-05, ADR 0052).
func TestOSD05_ParsedConfigDiffersOnlyInOSD(t *testing.T) {
	before, _ := mustParse(t, minimal)
	after, _ := mustParse(t, minimal+"[osd]\nenabled = false\n")
	if after.OSD == before.OSD {
		t.Fatal("parsing with [osd] did not change OSD")
	}
	b, a := *before, *after
	b.OSD, a.OSD = OSD{}, OSD{}
	if !reflect.DeepEqual(b, a) {
		t.Errorf("parsing with [osd] changed more than the OSD field:\nbefore %+v\nafter  %+v", b, a)
	}
}

// OSD-06: the optional `name` of a launcher button (ADR 0052).

func TestOSD06_LauncherNameApp(t *testing.T) {
	cfg, _ := mustParse(t, withButtons(`
record = { app = "com.obsproject.Studio", name = "Studio" }
r2     = { app = "discord", name = "  Chat  " }
`))
	buttons := cfg.Layout().Buttons
	if got := launcherLabelText(buttons["record"]); got != "Studio" {
		t.Errorf("record label = %q, want %q", got, "Studio")
	}
	if got := launcherLabelText(buttons["r2"]); got != "Chat" { // trimmed, like a target's name
		t.Errorf("r2 label = %q, want %q", got, "Chat")
	}
	// Shown text only (OSD-06): the app and the launcher's running are
	// unchanged, and only Name tells the mixer setup from the one without it.
	if b := buttons["record"]; b.App != "com.obsproject.Studio" || !b.Launcher() || b.IfRunning != IfRunningStart {
		t.Errorf("record = %+v", b)
	}
	without, _ := mustParse(t, withButtons(`
record = { app = "com.obsproject.Studio" }
r2     = { app = "discord" }
`))
	setup := cfg.Setup()
	names := map[string]string{}
	for b, l := range setup.Launchers {
		if l.Name != nil {
			names[b.String()] = *l.Name
		}
		l.Name = nil
		setup.Launchers[b] = l
	}
	if len(names) != 2 || names[mixer.LED{Transport: mixer.Record}.String()] != "Studio" || names["R2"] != "Chat" {
		t.Errorf("names in the mixer setup = %v", names)
	}
	if !reflect.DeepEqual(setup, without.Setup()) {
		t.Error("the launcher name changed the mixer setup")
	}
}

func TestOSD06_LauncherNameCommand(t *testing.T) {
	cfg, _ := mustParse(t, withButtons(`
marker_prev = { command = ["konsole", "-e", "htop"], name = "Htop" }
`))
	b := cfg.Layout().Buttons["marker_prev"]
	if got := launcherLabelText(b); got != "Htop" {
		t.Errorf("label = %q, want %q", got, "Htop")
	}
	if !reflect.DeepEqual(b.Command, []string{"konsole", "-e", "htop"}) || !b.Launcher() {
		t.Errorf("marker_prev = %+v", b)
	}
}

func TestOSD06_InvalidNames(t *testing.T) {
	// A wrong type is refused like any other key.
	requireProblem(t, problemsOf(t, withButtons(`record = { app = "discord", name = 3 }`)),
		"buttons.record.name: expected text in quotes, found a number")
	// An explicitly empty or whitespace-only name is valid but cannot be
	// shown. Its presence stays distinct from an omitted name so the launcher
	// warns and uses generic feedback instead of the default label (OSD-06,
	// OSD-08, ADR 0052).
	for _, src := range []string{
		`record = { app = "discord", name = "" }`,
		`record = { app = "discord", name = "   " }`,
	} {
		cfg, _ := mustParse(t, withButtons(src))
		b := cfg.Layout().Buttons["record"]
		if b.Label == nil {
			t.Errorf("%s: label is omitted, want an explicit blank override", src)
			continue
		}
		if *b.Label != "" {
			t.Errorf("%s: label = %q, want empty", src, *b.Label)
		}
	}
	cfg, _ := mustParse(t, withButtons(`record = { app = "discord" }`))
	if b := cfg.Layout().Buttons["record"]; b.Label != nil {
		t.Errorf("omitted name: label = %q, want none", *b.Label)
	}
	// As with a target's name there is no length limit, and control
	// characters stay; the sender handles them where the text is shown.
	long := strings.Repeat("x", 200)
	cfg, _ = mustParse(t, withButtons(`record = { app = "discord", name = "`+long+`" }`))
	if got := launcherLabelText(cfg.Layout().Buttons["record"]); got != long {
		t.Errorf("long label kept %d characters, want %d", len(got), len(long))
	}
	// Also at the ends, where trimming would hide them from that check.
	for _, name := range []string{"Line\nBreak", "Chat\n", "\n", "\t"} {
		cfg, _ = mustParse(t, withButtons(fmt.Sprintf("record = { app = \"discord\", name = %q }", name)))
		if got := launcherLabelText(cfg.Layout().Buttons["record"]); got != name {
			t.Errorf("label = %q, want %q", got, name)
		}
	}
}

func TestOSD06_NameOnNonLauncher(t *testing.T) {
	// Like the other launcher-only keys (if_running, when_locked): the key
	// on a button that is not a launcher is refused, whatever its value.
	for _, src := range []string{
		`r1 = { mode = "off", name = "X" }`,
		`m8 = { mode = "mute", name = "X" }`,
		`r1 = { name = "X" }`,
		`r1 = { mode = "off", name = "" }`,
	} {
		requireProblem(t, problemsOf(t, withButtons(src)), "name: only a launcher (app or command) has it")
	}
}
