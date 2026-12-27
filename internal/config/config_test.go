package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// minimal is the smallest valid configuration.
const minimal = `
[apps.spotify]
match = ["spotify"]

[layouts.default]
slider1 = "spotify"
`

// mustParse parses a valid src and returns its warnings as text.
func mustParse(t *testing.T, src string) (*Config, []string) {
	t.Helper()
	cfg, warnings := mustParseWarnings(t, src)
	texts := make([]string, len(warnings))
	for i, w := range warnings {
		texts[i] = w.Text
	}
	return cfg, texts
}

func mustParseWarnings(t *testing.T, src string) (*Config, []Warning) {
	t.Helper()
	cfg, warnings, err := Parse("test.toml", []byte(src))
	if err != nil {
		t.Fatalf("Parse: unexpected error:\n%v", err)
	}
	return cfg, warnings
}

// problemsOf parses src, expects a *ValidationError and returns its problems.
func problemsOf(t *testing.T, src string) []string {
	t.Helper()
	_, _, err := Parse("test.toml", []byte(src))
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("Parse: want *ValidationError, got %v", err)
	}
	return ve.Texts()
}

func requireProblem(t *testing.T, problems []string, want string) {
	t.Helper()
	for _, p := range problems {
		if strings.Contains(p, want) {
			return
		}
	}
	t.Errorf("no problem containing %q in:\n  %s", want, strings.Join(problems, "\n  "))
}

// repeatParse parses src runs times and returns the problems, requiring every
// run to report the same ones. A setting written in two spellings used to give
// one of them the win by chance, so a single run cannot show that it is gone
// (CFG-07).
func repeatParse(t *testing.T, src string, runs int) []string {
	t.Helper()
	var first []string
	for i := 0; i < runs; i++ {
		ps := problemsOf(t, src)
		if i == 0 {
			first = ps
			continue
		}
		if !slices.Equal(ps, first) {
			t.Fatalf("run %d reports\n  %s\nrun 1 reported\n  %s",
				i+1, strings.Join(ps, "\n  "), strings.Join(first, "\n  "))
		}
	}
	return first
}

func TestExampleConfigIsValid(t *testing.T) {
	cfg, _, err := Load(filepath.Join("..", "..", "examples", "config.toml"))
	if err != nil {
		t.Fatalf("examples/config.toml must be valid:\n%v", err)
	}
	if len(cfg.Layout().Assignments) == 0 {
		t.Error("example layout has no assignments")
	}
	if cfg.Apps["mic"].Type != TypeInput {
		t.Errorf("example app mic: type = %q, want %q", cfg.Apps["mic"].Type, TypeInput)
	}
}

// The manual test cases run with these fixtures (ADR 0031), so they must keep up
// with the format: every one loads, except "broken", which must fail for its three
// problems and no others.
func TestFixturesAreValid(t *testing.T) {
	dir := filepath.Join("..", "..", "docs", "testing", "fixtures")
	paths, err := filepath.Glob(filepath.Join(dir, "*.toml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures in %s: %v", dir, err)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".toml")
		t.Run(name, func(t *testing.T) {
			_, _, err := Load(path)
			if name != "broken" {
				if err != nil {
					t.Fatalf("must be valid:\n%v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("want *ValidationError, got %v", err)
			}
			for _, want := range []string{"log.colour", "slider9", "tone-c"} {
				requireProblem(t, ve.Texts(), want)
			}
			if len(ve.Problems) != 3 {
				t.Errorf("%d problems, want 3:\n  %s", len(ve.Problems), strings.Join(ve.Texts(), "\n  "))
			}
		})
	}
}

func TestDefaults(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/xdg/state")
	cfg, _ := mustParse(t, minimal)

	if cfg.Controller.Port != "nanoKONTROL2" {
		t.Errorf("controller.port = %q, want nanoKONTROL2", cfg.Controller.Port)
	}
	l := cfg.Log
	if l.Level != "warn" || l.Journald.Format != "text" || l.File.Format != "json" {
		t.Errorf("log defaults = %+v", l)
	}
	if len(l.Outputs) != 1 || l.Outputs[0] != OutputJournald {
		t.Errorf("log.outputs = %v, want [journald]", l.Outputs)
	}
	if l.File.Path != "/xdg/state/apptrol/apptrol.log" {
		t.Errorf("log.file.path = %q (LOG-06)", l.File.Path)
	}
	if l.File.MaxSize != 10<<20 || l.File.MaxFiles != 5 {
		t.Errorf("rotation = %d bytes, %d files", l.File.MaxSize, l.File.MaxFiles)
	}
	app := cfg.Apps["spotify"]
	if app.Name != "spotify" || app.Type != TypeApp {
		t.Errorf("app defaults: name %q, type %q", app.Name, app.Type)
	}
}

func TestCFG01_DefaultPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg/config")
	p, err := DefaultPath()
	if err != nil || p != "/xdg/config/apptrol/config.toml" {
		t.Errorf("DefaultPath() = %q, %v", p, err)
	}

	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	p, err = DefaultPath()
	if err != nil || p != filepath.Join(home, ".config", "apptrol", "config.toml") {
		t.Errorf("DefaultPath() without XDG_CONFIG_HOME = %q, %v", p, err)
	}

	// A relative XDG_CONFIG_HOME is invalid per the XDG spec and must be ignored.
	t.Setenv("XDG_CONFIG_HOME", "relative/dir")
	p, _ = DefaultPath()
	if !strings.HasPrefix(p, home) {
		t.Errorf("relative XDG_CONFIG_HOME was used: %q", p)
	}
}

func TestSTATE06_DefaultStateDir(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "/xdg/state")
	if d, _ := DefaultStateDir(); d != "/xdg/state/apptrol" {
		t.Errorf("DefaultStateDir() = %q", d)
	}
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", home)
	if d, _ := DefaultStateDir(); d != filepath.Join(home, ".local", "state", "apptrol") {
		t.Errorf("DefaultStateDir() = %q", d)
	}
}

func TestLoad_MissingFile(t *testing.T) {
	_, _, err := Load(filepath.Join(t.TempDir(), "nope.toml"))
	if !errors.Is(err, ErrNotFound) {
		t.Errorf("Load(missing) error = %v, want ErrNotFound", err)
	}
}

func TestLoad_FromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(minimal), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := Load(path)
	if err != nil || cfg.Apps["spotify"].ID != "spotify" {
		t.Errorf("Load = %+v, %v", cfg, err)
	}
}

func TestCFG02_AppsDefinedOnceAndReferencedByID(t *testing.T) {
	cfg, _ := mustParse(t, `
[apps.discord]
name  = "Discord"
match = ["discord", "vesktop"]

[inputs.mic]
name  = "Microphone"
match = ["GoXLR"]

[layouts.default]
slider3 = "discord"
slider8 = "mic"
`)
	d := cfg.Apps["discord"]
	if d.Name != "Discord" || len(d.Match) != 2 || d.Match[1] != "vesktop" {
		t.Errorf("discord = %+v", d)
	}
	if got, ok := cfg.Layout().Assignment(Control{Slider, 8}); !ok || got != "mic" {
		t.Errorf("slider8 -> %q, %v", got, ok)
	}
	if cfg.Apps["mic"].Type != TypeInput {
		t.Errorf("mic type = %q", cfg.Apps["mic"].Type)
	}
}

func TestCFG02_InvalidAppIDAndType(t *testing.T) {
	ps := problemsOf(t, `
[apps."bad id"]
match = ["x"]

[apps.x]
type  = "speaker"
match = ["x"]

[layouts.default]
slider1 = "x"
`)
	requireProblem(t, ps, `apps.bad id: id may only contain`)
	requireProblem(t, ps, `apps.x.type: "speaker" is not valid`)
}

func TestCFG03_DefaultLayoutRequired(t *testing.T) {
	requireProblem(t, problemsOf(t, `
[apps.a]
match = ["a"]
`), "layouts.default: missing")

	requireProblem(t, problemsOf(t, `
[apps.a]
match = ["a"]
[layouts.gaming]
slider1 = "a"
`), "layouts.default: missing")
}

func TestCFG03_OtherLayoutsAreIgnoredWithWarning(t *testing.T) {
	cfg, warnings := mustParse(t, minimal+`
[layouts.gaming]
knob1 = "spotify"
`)
	if len(cfg.Layout().Assignments) != 1 {
		t.Errorf("default layout assignments = %v", cfg.Layout().Assignments)
	}
	requireProblem(t, warnings, `layouts.gaming: only the "default" layout is used`)
}

func TestCFG04_MatchFragments(t *testing.T) {
	cfg, _ := mustParse(t, `
[apps.b]
match = [" firefox ", "vivaldi"]
[layouts.default]
knob2 = "b"
`)
	if got := cfg.Apps["b"].Match; len(got) != 2 || got[0] != "firefox" {
		t.Errorf("match = %q, want trimmed fragments", got)
	}
	requireProblem(t, problemsOf(t, `
[apps.b]
match = ["ok", "  "]
[layouts.default]
knob2 = "b"
`), "apps.b.match[1]: empty fragment")
	requireProblem(t, problemsOf(t, `
[apps.b]
name = "B"
[layouts.default]
knob2 = "b"
`), "apps.b.match: missing")
}

func TestCFG07_SyntaxErrorReportsPosition(t *testing.T) {
	ps := problemsOf(t, "[apps.a]\nmatch = [\"a\"\n")
	requireProblem(t, ps, "line ")
}

func TestCFG07_WrongValueTypeIsRejected(t *testing.T) {
	ps := problemsOf(t, `
[apps.a]
match = "not a list"
[layouts.default]
slider1 = "a"
`)
	if len(ps) != 1 {
		t.Errorf("want one problem, got %q", ps)
	}
	requireProblem(t, ps, "apps.a.match: expected a list")

	requireProblem(t, problemsOf(t, "[log.file]\nmax_files = \"five\"\n"+minimal),
		"log.file.max_files: expected a whole number, found text")
}

func TestCFG07_UnknownSettingsAreRejected(t *testing.T) {
	ps := problemsOf(t, minimal+`
[log]
verbosity = "debug"
`)
	requireProblem(t, ps, "log.verbosity: unknown setting")
}

// One setting written in two spellings fills one field of the decoder, which
// then gives one of them the win by chance: the value in effect, and every
// message that value causes, would differ between two loads of the same file.
// Such a file is rejected instead, with the same message on every run
// (CFG-07).
func TestCFG07_SettingWrittenInTwoSpellingsIsRejected(t *testing.T) {
	tests := []struct {
		name, src string
		want      []string
	}{
		{"log level", minimal + `
[log]
level = "debug"
Level = "bogus"
`, []string{`log: "Level" and "level" are the same setting; keep one`}},
		{"three spellings", minimal + `
[log]
level = "debug"
Level = "error"
LEVEL = "info"
`, []string{`log: "LEVEL", "Level" and "level" are the same setting; keep one`}},
		{"top-level table", minimal + `
[Log]
level = "debug"
[log]
level = "error"
`, []string{`"Log" and "log" are the same setting; keep one`}},
		{"table and its setting", minimal + `
[Log]
Level = "debug"
[log]
level = "error"
`, []string{
			`"Log" and "log" are the same setting; keep one`,
			`log: "Level" and "level" are the same setting; keep one`,
		}},
		{"nested table", minimal + `
[log.File]
max_files = 3
[log.file]
Max_Files = 4
`, []string{
			`log.file: "Max_Files" and "max_files" are the same setting; keep one`,
			`log: "File" and "file" are the same setting; keep one`,
		}},
		{"nested setting", minimal + `
[log.file]
max_files = 3
Max_Files = 4
`, []string{`log.file: "Max_Files" and "max_files" are the same setting; keep one`}},
		{"journald", minimal + `
[log.journald]
format = "text"
Format = "logfmt"
`, []string{`log.journald: "Format" and "format" are the same setting; keep one`}},
		{"target", minimal + `
[apps.other]
name = "Other"
Name = "Another"
match = ["other"]
`, []string{`apps.other: "Name" and "name" are the same setting; keep one`}},
		{"launcher button", minimal + `
[layouts.default.buttons]
record = { app = "spotify", if_running = "skip", If_Running = "start" }
`, []string{`layouts.default.buttons.record: "If_Running" and "if_running" are the same setting; keep one`}},
		{"media", minimal + `
[media]
player = "spotify"
Player = "spotify"
`, []string{`media: "Player" and "player" are the same setting; keep one`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 100 runs: a random winner would show up in at least one of them.
			if ps := repeatParse(t, tt.src, 100); !slices.Equal(ps, tt.want) {
				t.Fatalf("problems = %q, want %q", ps, tt.want)
			}
		})
	}
}

// Several such settings are each reported once, in the same order every time
// (CFG-07, ADR 0016). None of the values below is valid, so a message about one
// of them would mean that value was still read.
func TestCFG07_EachDuplicateReportedOnceInTheSameOrder(t *testing.T) {
	src := minimal + `
[Log]
level = "loud"
[log.file]
max_files = 3
Max_Files = 4
[media]
player = "spotify"
Player = "ghost"
`
	want := []string{
		`"Log" and "log" are the same setting; keep one`,
		`log.file: "Max_Files" and "max_files" are the same setting; keep one`,
		`media: "Player" and "player" are the same setting; keep one`,
	}
	if ps := repeatParse(t, src, 100); !slices.Equal(ps, want) {
		t.Fatalf("problems = %q, want %q", ps, want)
	}
}

// A setting may be written in any case; only writing it two ways is rejected.
// No configuration that is valid today may start failing (CFG-07).
func TestCFG07_OneSpellingInAnyCaseStaysValid(t *testing.T) {
	src := `
[Log]
LEVEL = "debug"

[Log.FILE]
Max_Files = 3

[APPS.spotify]
NAME = "Spotify"
Match = ["spotify"]

[INPUTS.mic]
Match = ["mic"]

[MEDIA]
Player = "spotify"

[layouts.default]
slider1 = "mic"
slider2 = "spotify"

[layouts.default.buttons]
m1 = { MODE = "mute" }
`
	for i := 0; i < 100; i++ {
		cfg, _ := mustParse(t, src)
		switch {
		case cfg.Log.Level != "debug":
			t.Fatalf("log.level = %q, want debug", cfg.Log.Level)
		case cfg.Log.File.MaxFiles != 3:
			t.Fatalf("log.file.max_files = %d, want 3", cfg.Log.File.MaxFiles)
		case cfg.Apps["spotify"].Name != "Spotify":
			t.Fatalf("app name = %q, want Spotify", cfg.Apps["spotify"].Name)
		case cfg.Media.Player != "spotify":
			t.Fatalf("media.player = %q, want spotify", cfg.Media.Player)
		case cfg.Layout().Buttons["m1"].Mode != ModeMute:
			t.Fatalf("button m1 = %+v, want a mute", cfg.Layout().Buttons["m1"])
		}
	}
}

// Names the user chooses are not settings: a target id, a layout name, a
// control name and a button name keep their case, and two spellings of one are
// two different things, exactly as before (CFG-07, CFG-18).
func TestCFG07_NamesTheUserChoosesStayCaseSensitive(t *testing.T) {
	cfg, warnings := mustParse(t, `
[apps.Music]
match = ["music"]

[apps.music]
match = ["other music"]

[layouts.default]
slider1 = "Music"
slider2 = "music"

[layouts.Default]
slider1 = "Music"
`)
	if len(cfg.Apps) != 2 {
		t.Fatalf("apps = %v, want the two ids Music and music", cfg.AppIDs())
	}
	if len(cfg.Layouts) != 2 {
		t.Fatalf("layouts = %d, want the two layouts default and Default", len(cfg.Layouts))
	}
	requireProblem(t, warnings, `layouts.Default: only the "default" layout is used`)

	// A control or a button in another spelling is still unknown, as before.
	requireProblem(t, problemsOf(t, minimal+"\nSlider2 = \"spotify\"\n"),
		"layouts.default.Slider2: unknown control")
	requireProblem(t, problemsOf(t, minimal+"\n[layouts.default.buttons]\nM1 = { mode = \"mute\" }\n"),
		"layouts.default.buttons.M1: unknown button")
}

// A wrong value in one button used to end the decoding of the whole buttons
// table, so the buttons behind it were reported as unknown settings, in an
// order that changed from load to load. Only the wrong value is reported now
// (CFG-08).
func TestCFG08_WrongButtonValueLeavesItsNeighboursAlone(t *testing.T) {
	ps := repeatParse(t, `
[apps.spotify]
match = ["spotify"]

[inputs.mic]
match = ["mic"]

[layouts.default]
slider1 = "mic"
slider2 = "spotify"

[layouts.default.buttons]
record = { app = "spotify", mode = 3 }
m1 = { mode = "mute" }
`, 100)
	if len(ps) != 1 || !strings.Contains(ps[0], "layouts.default.buttons.record.mode: expected text in quotes, found a number") {
		t.Fatalf("problems = %q, want only the wrong button value", ps)
	}
}

// CFG-08: a wrong value must not hide an unrelated unknown key in its button.
func TestCFG08_UnknownKeyInsideBrokenButtonIsReported(t *testing.T) {
	ps := repeatParse(t, withButtons(`record = { app = "spotify", mode = 3, bogus = "x" }`), 50)
	if len(ps) != 2 {
		t.Fatalf("problems = %q, want the wrong mode and the unknown key", ps)
	}
	requireProblem(t, ps, "layouts.default.buttons.record.mode: expected text in quotes, found a number")
	requireProblem(t, ps, "layouts.default.buttons.record.bogus: unknown setting")
}

// CFG-08: fields the decoder did not reach are known rawButton settings, not
// unknown keys; deriving their names keeps this true when rawButton grows.
func TestCFG08_BrokenButtonKnownSettingsAreNotUnknown(t *testing.T) {
	ps := repeatParse(t, withButtons(`record = { app = "spotify", command = ["spotify"], mode = 3, if_running = "skip", when_locked = true, name = "Record", talk_over = true }`), 50)
	if len(ps) != 1 || !strings.Contains(ps[0], "layouts.default.buttons.record.mode: expected text in quotes, found a number") {
		t.Fatalf("problems = %q, want only the wrong mode", ps)
	}
}

// CFG-08: knownButtonSetting matches field names with EqualFold, as the
// decoder does. A broken button that also has "Name" (capital N) must not
// report it as unknown; == instead of EqualFold would.
func TestCFG08_BrokenButtonKnownSettingMatchesCaseInsensitively(t *testing.T) {
	ps := repeatParse(t, withButtons(`record = { app = "spotify", mode = 3, Name = "x" }`), 50)
	if len(ps) != 1 || !strings.Contains(ps[0], "layouts.default.buttons.record.mode: expected text in quotes, found a number") {
		t.Fatalf("problems = %q, want only the wrong mode", ps)
	}
}

// CFG-08: a nested key below a broken known setting is part of that setting's
// value error, not an additional unknown setting.
func TestCFG08_NestedKeyBelowBrokenButtonSettingIsNotReported(t *testing.T) {
	ps := repeatParse(t, withButtons(`record = { mode = { x = 1 } }`), 50)
	if len(ps) != 1 || !strings.Contains(ps[0], "layouts.default.buttons.record.mode") || strings.Contains(ps[0], "unknown setting") {
		t.Fatalf("problems = %q, want only the wrong mode", ps)
	}
}

// CFG-07: decodeLayouts recognizes only the literal word "buttons"; the
// duplicate check must not turn a wrong-case table into a duplicate setting.
func TestCFG07_ButtonsTableNameIsCaseSensitive(t *testing.T) {
	ps := repeatParse(t, minimal+`
[layouts.default.Buttons]
record = { mode = "off", Mode = "mute" }
`, 50)
	requireProblem(t, ps, "layouts.default.Buttons: expected an app id in quotes")
	for _, p := range ps {
		if strings.Contains(p, "same setting") {
			t.Errorf("wrong-case Buttons table reported as a duplicate: %q", p)
		}
	}

	ps = repeatParse(t, minimal+`
[layouts.x.Buttons]
record = { app = "spotify" }

[layouts.x.buttons]
record = { app = "spotify" }
`, 50)
	requireProblem(t, ps, "layouts.x.Buttons: expected an app id in quotes")
	for _, p := range ps {
		if strings.Contains(p, "same setting") {
			t.Errorf("Buttons and buttons in one file reported as a duplicate: %q", p)
		}
	}
}

// CFG-07: the decoder uses Unicode case folding, so long s and s are two
// spellings of one setting even though lowercasing alone would keep them apart.
func TestCFG07_SettingNamesUseEqualFold(t *testing.T) {
	ps := repeatParse(t, minimal+`
[log]
outputs = ["journald"]
"outputſ" = ["file"]
`, 50)
	want := []string{`log: "outputs" and "outputſ" are the same setting; keep one`}
	if !slices.Equal(ps, want) {
		t.Fatalf("problems = %q, want %q", ps, want)
	}
}

// CFG-07: the decoder matches the [apps] table name with Unicode case
// folding, so ["appſ".x] (long s) is [apps.x]. settingTable must agree via
// EqualFold, or two spellings of a setting inside it would not be rejected;
// ToLower would keep them apart.
func TestCFG07_LongSInAppsTableNameStillFoldsSettings(t *testing.T) {
	ps := repeatParse(t, "[\"appſ\".x]\nName = \"a\"\nname = \"b\"\nmatch = [\"x\"]\n", 50)
	want := []string{`apps.x: "Name" and "name" are the same setting; keep one`}
	if !slices.Equal(ps, want) {
		t.Fatalf("problems = %q, want %q", ps, want)
	}
}

// CFG-07: two runes must fold to the same text exactly when they share a
// SimpleFold cycle. Cycle membership and one text per multi-rune cycle prove
// that in one pass, without pairwise comparisons.
func TestCFG07_FoldNameMatchesEqualFold(t *testing.T) {
	cycleRepresentative := func(r rune) rune {
		first := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			first = min(first, f)
		}
		return first
	}
	foldedCycles := map[rune]string{}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		folded := foldName(string(r))
		if unicode.SimpleFold(r) == r {
			if folded != string(r) {
				t.Fatalf("foldName(%U) = %q, want the rune unchanged", r, folded)
			}
			continue
		}
		foldedRune, size := utf8.DecodeRuneInString(folded)
		if size == 0 || size != len(folded) || !utf8.ValidRune(foldedRune) {
			t.Fatalf("foldName(%U) = %q, want one valid rune", r, folded)
		}
		cycle := cycleRepresentative(r)
		if got := cycleRepresentative(foldedRune); got != cycle {
			t.Fatalf("foldName(%U) = %q, crossing SimpleFold cycle %U into %U", r, folded, cycle, got)
		}
		if previous, ok := foldedCycles[cycle]; ok && previous != folded {
			t.Fatalf("SimpleFold cycle %U folds to both %q and %q", cycle, previous, folded)
		}
		foldedCycles[cycle] = folded
	}
	if got := foldName("outputſ"); got != "outputs" {
		t.Errorf("foldName(long s) = %q, want outputs", got)
	}
	if got := foldName("\u212a"); got != "k" {
		t.Errorf("foldName(Kelvin sign) = %q, want k", got)
	}
}

func TestCFG07_AllProblemsReportedAtOnce(t *testing.T) {
	_, _, err := Parse("my.toml", []byte(`
[log]
level = "loud"
[apps.a]
match = []
[layouts.default]
slider9 = "a"
knob1 = "ghost"
`))
	var ve *ValidationError
	if !errors.As(err, &ve) || len(ve.Problems) < 4 {
		t.Fatalf("want at least 4 problems, got %v", err)
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "my.toml: ") || !strings.Contains(msg, "\n  - ") {
		t.Errorf("error message format:\n%s", msg)
	}
}

func TestCFG08_Validation(t *testing.T) {
	tests := []struct {
		name, layout, want string
	}{
		{"slider beyond 8", `slider9 = "a"`, "layouts.default.slider9: unknown control"},
		{"knob zero", `knob0 = "a"`, "layouts.default.knob0: unknown control"},
		{"unknown kind", `fader1 = "a"`, "layouts.default.fader1: unknown control"},
		{"undefined app", `slider1 = "ghost"`, `app "ghost" is not defined`},
		{"same app twice", "slider1 = \"a\"\nknob1 = \"a\"", `app "a" is already assigned to`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ps := problemsOf(t, "[apps.a]\nmatch = [\"a\"]\n[layouts.default]\n"+tt.layout+"\n")
			requireProblem(t, ps, tt.want)
		})
	}

	requireProblem(t, problemsOf(t, `
[apps.a]
match = []
[layouts.default]
slider1 = "a"
`), "apps.a.match: empty")
}

func TestCFG08_AppSettingUnderLayoutSaysWhereItBelongs(t *testing.T) {
	// Each setting names the tables it belongs in (CFG-18, ADR 0026).
	where := map[string]string{
		"max_volume":       "an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]",
		"match":            "an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]",
		"name":             "an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]",
		"device":           "an input or output setting, not a control; put it under [inputs.<id>] or [outputs.<id>]",
		"type":             "an app setting, not a control; put it under [apps.<id>]",
		"talk_over_volume": "an input setting, not a control; put it under [inputs.<id>]",
	}
	for key, hint := range where {
		for _, value := range []string{`150`, `["tone-a"]`, `"tone-a"`, `true`, `{ nested = "tone-a" }`} {
			t.Run(key+"/"+value, func(t *testing.T) {
				ps := problemsOf(t, minimal+key+" = "+value+"\n")
				want := "layouts.default." + key + ": " + key + " is " + hint
				if len(ps) != 1 || ps[0] != want {
					t.Fatalf("problems = %q, want only %q", ps, want)
				}
			})
		}
	}
}

func TestCFG08_UnknownLayoutKeyKeepsDiagnostic(t *testing.T) {
	for _, tt := range []struct{ value, want string }{
		{`150`, `layouts.default.fader1: expected an app id in quotes, e.g. fader1 = "spotify"`},
		{`"spotify"`, `layouts.default.fader1: unknown control (use slider1–slider8 or knob1–knob8)`},
	} {
		t.Run(tt.value, func(t *testing.T) {
			ps := problemsOf(t, minimal+"fader1 = "+tt.value+"\n")
			if len(ps) != 1 || ps[0] != tt.want {
				t.Fatalf("problems = %q, want only %q", ps, tt.want)
			}
		})
	}
}

func TestCFG08_TargetSettingInsideAButtonStaysUnknown(t *testing.T) {
	ps := problemsOf(t, `
[inputs.test_input]
match = ["test-input"]

[layouts.default]
slider1 = "test_input"

[layouts.default.buttons]
m1 = { mode = "mute", match = "x" }
`)
	want := "layouts.default.buttons.m1.match: unknown setting"
	if len(ps) != 1 || ps[0] != want {
		t.Fatalf("problems = %q, want only %q", ps, want)
	}
}

func TestAssignmentsAreSorted(t *testing.T) {
	cfg, _ := mustParse(t, `
[apps.a]
match = ["a"]
[apps.b]
match = ["b"]
[apps.c]
match = ["c"]
[layouts.default]
knob1 = "a"
slider8 = "b"
slider2 = "c"
`)
	var got []string
	for _, a := range cfg.Layout().Assignments {
		got = append(got, a.Control.String())
	}
	if strings.Join(got, ",") != "slider2,slider8,knob1" {
		t.Errorf("order = %v", got)
	}
	if _, ok := cfg.Layout().Assignment(Control{Knob, 5}); ok {
		t.Error("knob5 should be unassigned")
	}
}

func TestUnusedAppWarning(t *testing.T) {
	_, warnings := mustParse(t, minimal+`
[apps.spare]
match = ["spare"]
`)
	requireProblem(t, warnings, "apps.spare: not assigned to any control")
}

func TestLOG_Settings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cfg, _ := mustParse(t, minimal+`
[log]
level   = "debug"
outputs = ["file", "journald", "file"]
[log.journald]
format = "logfmt"
[log.file]
path      = "~/logs/apptrol.log"
format    = "text"
max_size  = "512KB"
max_files = 0
`)
	l := cfg.Log
	if l.Level != "debug" || l.Journald.Format != "logfmt" || l.File.Format != "text" {
		t.Errorf("log = %+v", l)
	}
	if strings.Join(l.Outputs, ",") != "file,journald" {
		t.Errorf("outputs = %v, want duplicates removed", l.Outputs)
	}
	if l.File.Path != filepath.Join(home, "logs", "apptrol.log") {
		t.Errorf("path = %q, want ~ expanded", l.File.Path)
	}
	if l.File.MaxSize != 512<<10 || l.File.MaxFiles != 0 {
		t.Errorf("rotation = %d, %d", l.File.MaxSize, l.File.MaxFiles)
	}
}

func TestLOG_InvalidSettings(t *testing.T) {
	tests := []struct{ log, want string }{
		{`level = "verbose"`, `log.level: "verbose" is not valid`},
		{`outputs = ["syslog"]`, `log.outputs: "syslog" is not valid`},
		{`outputs = []`, "log.outputs: empty"},
		{"[log.journald]\nformat = \"json\"", `log.journald.format: "json" is not valid`},
		{"[log.file]\nformat = \"xml\"", `log.file.format: "xml" is not valid`},
		{"[log.file]\npath = \"relative/app.log\"", "must be an absolute path"},
		{"[log.file]\nmax_size = \"lots\"", "log.file.max_size"},
		{"[log.file]\nmax_size = \"10\"", "too small"},
		{"[log.file]\nmax_size = \"99999GB\"", "too large"},
		{"[log.file]\nmax_files = -1", "log.file.max_files: -1 is out of range"},
		{"[controller]\nport = \"  \"", "controller.port: must not be empty"},
		{"[controller]\nat_login_screen = \"Release\"", `controller.at_login_screen: "Release" is not valid (use "keep" or "release")`}, // CFG-24
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			src := minimal + "\n[log]\n" + tt.log + "\n"
			if strings.HasPrefix(tt.log, "[controller]") {
				src = minimal + "\n" + tt.log + "\n"
			}
			requireProblem(t, problemsOf(t, src), tt.want)
		})
	}
}

func TestParseSize(t *testing.T) {
	tests := []struct {
		in   string
		want int64
	}{{"1KB", 1 << 10}, {"10mb", 10 << 20}, {" 2 GB ", 2 << 30}, {"4096", 4096}, {"2048B", 2048}}
	for _, tt := range tests {
		if got, err := parseSize(tt.in); err != nil || got != tt.want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", tt.in, got, err, tt.want)
		}
	}
}

func TestControlString(t *testing.T) {
	if s := (Control{Knob, 3}).String(); s != "knob3" {
		t.Errorf("got %q", s)
	}
	if s := (Control{Slider, 1}).String(); s != "slider1" {
		t.Errorf("got %q", s)
	}
}

// FuzzParse checks that no input, however broken, makes Parse panic, and that
// Parse returns either a config or an error, never both or neither (QA-08).
func FuzzParse(f *testing.F) {
	seeds := []string{
		minimal,
		"",
		"[apps.a]\nmatch=[\"a\"]\n[layouts.default]\nslider1=\"a\"\nknob8=\"a\"",
		"[log]\nlevel=1\n",
		"[[apps]]\n",
		"[layouts.default]\nslider99999999999999999999=\"x\"",
		"[log.file]\nmax_size=\"9223372036854775807GB\"",
		"\x00\xff[",
		minimal + "[osd]\nenabled = false\n",
		"[apps.a]\nmatch=[\"a\"]\n[layouts.default]\nslider1=\"a\"\n[layouts.default.buttons]\nrecord = { app = \"a\", name = \"A\" }\n",
	}
	if data, err := os.ReadFile(filepath.Join("..", "..", "examples", "config.toml")); err == nil {
		seeds = append(seeds, string(data))
	}
	for _, s := range seeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		cfg, _, err := Parse("fuzz.toml", []byte(src))
		if (cfg == nil) == (err == nil) {
			t.Fatalf("cfg=%v err=%v: exactly one must be set", cfg != nil, err)
		}
		if cfg != nil {
			if _, ok := cfg.Layouts[DefaultLayout]; !ok {
				t.Fatal("valid config without default layout")
			}
		}
	})
}

func TestCFG24_AtLoginScreen(t *testing.T) {
	for src, want := range map[string]bool{
		"": false, // default keep
		"[controller]\nat_login_screen = \"keep\"":    false,
		"[controller]\nat_login_screen = \"release\"": true,
	} {
		cfg, _, err := Parse("test.toml", []byte(minimal+"\n"+src+"\n"))
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		if got := cfg.Setup().ReleaseAtLoginScreen; got != want {
			t.Errorf("%q: ReleaseAtLoginScreen = %v, want %v", src, got, want)
		}
	}
}
