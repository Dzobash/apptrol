package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRun(t *testing.T) {
	// Make `list` fail the same way everywhere, with or without a running server.
	t.Setenv("PULSE_SERVER", "unix:"+filepath.Join(t.TempDir(), "no-such-socket"))
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version flag", []string{"--version"}, 0, "apptrol ", ""},
		{"version command", []string{"version"}, 0, "apptrol ", ""},
		{"help", []string{"-h"}, 0, "", "Usage: apptrol"},
		{"list without audio server", []string{"list"}, 1, "", "Is PipeWire"},
		// LAUNCH-16: every section can be asked for alone, and the word after
		// `list` is checked before the audio server is contacted.
		{"list playing without audio server", []string{"list", "playing"}, 1, "", "Is PipeWire"},
		{"list inputs without audio server", []string{"list", "inputs"}, 1, "", "Is PipeWire"},
		{"list outputs without audio server", []string{"list", "outputs"}, 1, "", "Is PipeWire"},
		{"unknown command", []string{"frobnicate"}, 2, "", `unknown command "frobnicate"`},
		// LAUNCH-16: an unknown word names the valid ones.
		{"unknown word after list", []string{"list", "output"}, 2, "", "(apps, outputs, inputs or playing)"},
		{"extra arguments after a section", []string{"list", "outputs", "extra"}, 2, "", `unexpected arguments after "list outputs"`},
		{"extra arguments after another command", []string{"check", "extra"}, 2, "", `unexpected arguments after "check"`},
		{"unknown flag", []string{"--nope"}, 2, "", "flag provided but not defined"},
		// LOG-16: an invalid --log-level stops before anything starts.
		{"log level invalid", []string{"--log-level", "verbose", "run"}, 2, "", `--log-level "verbose" is not valid`},
		{"log level valid", []string{"--log-level", "debug", "version"}, 0, "apptrol ", ""},
		{"log level in help", []string{"-h"}, 0, "", "-log-level"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d (stderr: %q)", code, tt.wantCode, stderr.String())
			}
			if !strings.Contains(stdout.String(), tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantStdout)
			}
			if !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCFG11_Check(t *testing.T) {
	// No apps installed, whatever the machine has (LAUNCH-10).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	valid := writeConfig(t, `
[apps.spotify]
name  = "Spotify"
match = ["spotify"]
max_volume = 150

[inputs.mic]
match = ["GoXLR"]

[apps.spare]
match = ["spare"]

[layouts.default]
slider1 = "spotify"
slider8 = "mic"

[layouts.default.buttons]
record     = { app = "com.obsproject.Studio", if_running = "skip" }
m8         = { mode = "hold_to_talk", talk_over = true }
marker_set = { mode = "show_player" }
`)
	invalid := writeConfig(t, "[layouts.default]\nslider9 = \"ghost\"\n")
	missing := filepath.Join(t.TempDir(), "none.toml")

	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout []string
		wantStderr []string
	}{
		{"valid", []string{"--config", valid, "check"}, 0,
			[]string{": OK", "Controller: nanoKONTROL2", "slider1  Spotify", "app: spotify  max 150 %", "slider8  mic", "input: GoXLR",
				"Buttons:", "m8          hold_to_talk, talk_over", "marker_set  show_player",
				"record      starts com.obsproject.Studio, unless it runs",
				"Logging: warn to journald", "warning: apps.spare: not assigned",
				`warning: layouts.default.buttons.record: desktop ID "com.obsproject.Studio" is not installed`}, nil},
		{"invalid", []string{"--config", invalid, "check"}, 1,
			nil, []string{"apptrol check:", "slider9: unknown control", `app "ghost" is not defined`}},
		{"missing", []string{"--config", missing, "check"}, 1,
			nil, []string{"no configuration file at " + missing, "examples/config.toml"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d\nstdout: %s\nstderr: %s", code, tt.wantCode, stdout.String(), stderr.String())
			}
			for _, want := range tt.wantStdout {
				if !strings.Contains(stdout.String(), want) {
					t.Errorf("stdout missing %q:\n%s", want, stdout.String())
				}
			}
			for _, want := range tt.wantStderr {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr missing %q:\n%s", want, stderr.String())
				}
			}
		})
	}
}

// OSD-05: `apptrol check` shows the on-screen display setting and its route
// (ADR 0052); enabled = false never switches off the problem warnings.
func TestOSD05_CheckShowsTheOnScreenDisplay(t *testing.T) {
	// No apps installed, whatever the machine has (LAUNCH-10).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	const base = "[apps.spotify]\nmatch = [\"spotify\"]\n[layouts.default]\nslider1 = \"spotify\"\n"
	tests := []struct {
		name, osd, want string
	}{
		{"default", "", "On-screen display: on (desktop notification)"},
		{"enabled false", "[osd]\nenabled = false\n", "On-screen display: off (problem warnings still show)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{"--config", writeConfig(t, base+tt.osd), "check"}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("code = %d, stderr: %s", code, &stderr)
			}
			if !strings.Contains(stdout.String(), tt.want) {
				t.Errorf("stdout missing %q:\n%s", tt.want, &stdout)
			}
		})
	}
}

// OSD-05: `native` is gone until KDE's own popup returns in a later release,
// so [osd] refuses it like any other unknown key (CFG-07, #31).
func TestOSD05_CheckRefusesNative(t *testing.T) {
	// No apps installed, whatever the machine has (LAUNCH-10).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	const base = "[apps.spotify]\nmatch = [\"spotify\"]\n[layouts.default]\nslider1 = \"spotify\"\n"
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", writeConfig(t, base+"[osd]\nnative = true\n"), "check"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("code = %d, want 1 (stderr: %s)", code, &stderr)
	}
	if want := "osd.native: unknown setting"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr missing %q:\n%s", want, &stderr)
	}
}

// OSD-06: `apptrol check` shows a launcher's optional name where the launcher
// is listed (ADR 0052); a launcher without one shows none.
func TestOSD06_CheckShowsALauncherName(t *testing.T) {
	// No apps installed, whatever the machine has (LAUNCH-10).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	path := writeConfig(t, `
[apps.spotify]
match = ["spotify"]

[layouts.default]
slider1 = "spotify"

[layouts.default.buttons]
record      = { app = "com.obsproject.Studio", name = "OBS" }
marker_prev = { command = ["konsole", "-e", "htop"], name = "Htop" }
r1          = { app = "discord" }
`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--config", path, "check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d\nstdout: %s\nstderr: %s", code, &stdout, &stderr)
	}
	for _, want := range []string{`starts com.obsproject.Studio, name "OBS"`, `runs konsole -e htop, name "Htop"`} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout missing %q:\n%s", want, &stdout)
		}
	}
	if n := strings.Count(stdout.String(), ", name "); n != 2 {
		t.Errorf("stdout has %d launcher names, want 2 (r1 has none):\n%s", n, &stdout)
	}
}

// OSD-06: %q keeps a launcher name with a line break on one output line in
// `apptrol check`; plain quotes would break it in two.
func TestOSD06_CheckKeepsALauncherNameWithLineBreakOnOneLine(t *testing.T) {
	// No apps installed, whatever the machine has (LAUNCH-10).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	path := writeConfig(t, `
[apps.spotify]
match = ["spotify"]

[layouts.default]
slider1 = "spotify"

[layouts.default.buttons]
record = { app = "com.obsproject.Studio", name = "Line\nBreak" }
`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--config", path, "check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d\nstdout: %s\nstderr: %s", code, &stdout, &stderr)
	}
	// The name appears escaped on one line, not split across two.
	if want := `name "Line\nBreak"`; !strings.Contains(stdout.String(), want) {
		t.Errorf("stdout missing %q:\n%s", want, &stdout)
	}
	if strings.Contains(stdout.String(), "name \"Line\nBreak\"") {
		t.Errorf("stdout has the name split across two lines:\n%s", &stdout)
	}
}

// TestLAUNCH10_CheckWarnsAboutSkippedFilesOnStderr: every desktop file that
// cannot be read is one warning line on stderr, while stdout keeps its own
// warnings about desktop IDs that are not installed (LAUNCH-10, LAUNCH-02,
// ADR 0019, #269).
func TestLAUNCH10_CheckWarnsAboutSkippedFilesOnStderr(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	dir := filepath.Join(data, "applications")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Two rejected files: a dangling symlink and an oversized one (#260).
	if err := os.Symlink(filepath.Join(dir, "gone.desktop"), filepath.Join(dir, "ghost.desktop")); err != nil {
		t.Fatal(err)
	}
	big := "[Desktop Entry]\nType=Application\nName=Big\nExec=big\n" + strings.Repeat("#", 5<<20)
	if err := os.WriteFile(filepath.Join(dir, "big.desktop"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	path := writeConfig(t, "[layouts.default.buttons]\nrecord = { app = \"ghost\" }\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--config", path, "check"}, &stdout, &stderr); code != 0 {
		t.Fatalf("code = %d\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	out, errs := stdout.String(), stderr.String()
	// The launcher's own warning stays on stdout, where it is today (LAUNCH-10).
	if want := `warning: layouts.default.buttons.record: desktop ID "ghost" is not installed`; !strings.Contains(out, want) {
		t.Errorf("stdout = %q; want it to keep %q", out, want)
	}
	if strings.Contains(out, "warning: skipped") {
		t.Errorf("stdout = %q; want the skipped-file warnings on stderr only", out)
	}
	for _, want := range []string{
		"warning: skipped " + filepath.Join(dir, "ghost.desktop") + ":",
		"warning: skipped " + filepath.Join(dir, "big.desktop") + ": desktop file is larger than 4 MiB",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("stderr = %q; want it to contain %q", errs, want)
		}
	}
	if n := strings.Count(errs, "warning: skipped"); n != 2 {
		t.Errorf("stderr has %d warning lines, want one per rejected file:\n%s", n, errs)
	}
}

// apptrol check prints the old form of an input as a warning naming the
// table to move it to; the file is valid (CFG-19, ADR 0026).
func TestCFG19_CheckWarnsAboutTheOldForm(t *testing.T) {
	path := writeConfig(t, "[apps.mic]\ntype = \"input\"\nmatch = [\"Headset\"]\n[layouts.default]\nslider8 = \"mic\"\n")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", path, "check"}, &stdout, &stderr)
	want := `warning: apps.mic: type = "input" is the old form; move it to [inputs.mic]`
	if code != 0 || !strings.Contains(stdout.String(), want) || !strings.Contains(stdout.String(), "input: Headset") {
		t.Fatalf("code = %d, stdout = %q, stderr = %q; want code 0, the input and %q", code, stdout.String(), stderr.String(), want)
	}
}

func TestCFG11_AppSettingUnderLayoutSaysWhereItBelongs(t *testing.T) {
	path := writeConfig(t, "[apps.tone-a]\nmatch = [\"tone-a\"]\n[layouts.default]\nslider1 = \"tone-a\"\nmax_volume = 150\n")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", path, "check"}, &stdout, &stderr)
	want := "apptrol check: " + path + ": 1 problem\n  - layouts.default.max_volume: max_volume is an app, input or output setting, not a control; put it under [apps.<id>], [inputs.<id>] or [outputs.<id>]\n"
	if code != 1 || stdout.Len() != 0 || stderr.String() != want {
		t.Fatalf("code = %d, stdout = %q, stderr = %q; want code 1 and stderr %q", code, stdout.String(), stderr.String(), want)
	}
}

func TestCheck_DefaultPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"check"}, &stdout, &stderr); code != 1 ||
		!strings.Contains(stderr.String(), filepath.Join(dir, "apptrol", "config.toml")) {
		t.Errorf("code %d, stderr %q: want the default path in the message", code, stderr.String())
	}
}

// Both output selectors are visible without connecting to audio; invalid selectors
// fail through the same validator as service loads (CFG-20, ADR 0026, ADR 0027).
func TestCFG20_CheckShowsOutputSelectors(t *testing.T) {
	// The real XDG folders are out: a stale desktop file on this machine
	// would add a skipped-file warning to stderr, which the valid case
	// reads whole (#269).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	const src = `[outputs.main]
device = "default"
[outputs.speakers]
match = ["Test speaker"]
max_volume = 80
[layouts.default]
slider1 = "main"
knob2 = "speakers"
`
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", writeConfig(t, src), "check"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("code=%d, stderr=%s", code, &stderr)
	}
	for _, want := range []string{`output: device = "default"`, "output: Test speaker", "max 80 %"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing %q in %s", want, &stdout)
		}
	}
	if strings.Contains(stdout.String(), "warning:") { // both work (OUT-01, OUT-03, ADR 0038)
		t.Errorf("an output got a warning: %s", &stdout)
	}
	stdout.Reset()
	stderr.Reset()
	code = run([]string{"--config", writeConfig(t, strings.Replace(src, `device = "default"`, "device = \"default\"\nmatch = [\"speaker\"]", 1)), "check"}, &stdout, &stderr)
	if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "outputs.main: set exactly one of match and device") {
		t.Fatalf("invalid selectors: code=%d, stdout=%s, stderr=%s", code, &stdout, &stderr)
	}
}

func TestCFG20_CheckShowsDefaultInput(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", writeConfig(t, "[inputs.mic]\ndevice = \"default\"\n[layouts.default]\nslider8 = \"mic\"\n"), "check"}, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), `input: device = "default"`) {
		t.Fatalf("code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
}

// A monitor warning must reach the CLI without making the file invalid
// (CFG-21, ADR 0026 point 6).
func TestCFG21_CheckWarnsAboutInputAndOutputMonitors(t *testing.T) {
	// The real XDG folders are out: a stale desktop file on this machine
	// would add a skipped-file warning to stderr, which this test reads
	// whole (#269).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	const src = `[inputs.mic]
match = ["test-input.monitor"]
[outputs.speakers]
match = ["test-output.monitor"]
[layouts.default]
slider1 = "mic"
slider2 = "speakers"
`
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", writeConfig(t, src), "check"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("code=%d, stderr=%s", code, &stderr)
	}
	for _, want := range []string{`warning: inputs.mic.match: "test-input.monitor"`, `warning: outputs.speakers.match: "test-output.monitor"`} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing %q in %s", want, &stdout)
		}
	}
	if n := strings.Count(stdout.String(), "records an output and is never matched"); n != 2 {
		t.Errorf("monitor explanations=%d, want 2", n)
	}
}

// An output's player list shows next to its match, so `apptrol check` tells
// which players R plays and pauses (MEDIA-12, ADR 0045).
func TestMEDIA12_CheckShowsAnOutputsPlayers(t *testing.T) {
	// The real XDG folders are out: a stale desktop file on this machine
	// would add a skipped-file warning to stderr, which this test reads
	// whole (#269).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	const src = `[outputs.speakers]
match  = ["test-sink"]
player = ["test-player", "other-player"]
[layouts.default]
slider1 = "speakers"
`
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--config", writeConfig(t, src), "check"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("code=%d, stderr=%s", code, &stderr)
	}
	if want := "output: test-sink; player: test-player, other-player"; !strings.Contains(stdout.String(), want) {
		t.Errorf("missing %q in %s", want, &stdout)
	}
}

// Two controls of one kind that both follow the default device always collide,
// unlike a default and a fixed target, so `apptrol check` warns and still
// succeeds (CFG-12, OUT-04, INPUT-09, ADR 0038).
func TestCFG12_CheckWarnsAboutDuplicateDefaults(t *testing.T) {
	const src = `[inputs.mic]
device = "default"
[inputs.mic2]
device = "default"
[outputs.main]
device = "default"
[outputs.headphones]
match = ["test-headphones"]
[layouts.default]
slider1 = "main"
knob1   = "headphones"
slider7 = "mic"
slider8 = "mic2"
`
	var stdout, stderr bytes.Buffer
	code := run([]string{"--config", writeConfig(t, src), "check"}, &stdout, &stderr)
	if code != 0 || stderr.Len() != 0 {
		t.Fatalf("code=%d, stderr=%s", code, &stderr)
	}
	want := `warning: inputs "mic" (slider7) and "mic2" (slider8) both follow the default input device; an earlier control always owns it, so "mic2" on slider8 never controls anything`
	if !strings.Contains(stdout.String(), want) {
		t.Errorf("missing %q in %s", want, &stdout)
	}
	if strings.Contains(stdout.String(), "the default output device") {
		t.Errorf("a default and a fixed output warned: %s", &stdout)
	}
}

// Overlapping match lists in the active layout warn in `apptrol check` too,
// naming both apps and the one that gets the streams (CFG-12, TC-CFG-010).
func TestCFG12_CheckWarnsAboutOverlappingMatchLists(t *testing.T) {
	// No apps installed, whatever the machine has (LAUNCH-10).
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	path := writeConfig(t, `
[apps.browser]
match = ["firefox"]

[apps.fire]
match = ["fire"]

[layouts.default]
slider2 = "browser"
knob1   = "fire"
`)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--config", path, "check"}, &stdout, &stderr); code != 0 || stderr.Len() != 0 {
		t.Fatalf("code = %d, stderr = %s; want a valid file with no error", code, &stderr)
	}
	want := `warning: apps "browser" (slider2) and "fire" (knob1) can match the same streams ("fire" is part of "firefox"); those go to "browser" on slider2`
	if got := strings.Count(stdout.String(), want); got != 1 {
		t.Errorf("stdout has %d overlap warnings, want 1:\n%s", got, &stdout)
	}
}

// Ctrl-C during `apptrol list` (or a list section) exits quietly with status
// 130 on context.Canceled without printing an error (CFG-10, #338).
func TestCFG10_ListCanceledExitsQuietlyWith130(t *testing.T) {
	t.Run("pre-canceled", func(t *testing.T) {
		for _, args := range [][]string{{"list"}, {"list", "outputs"}} {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			var stdout, stderr bytes.Buffer
			code := runWith(ctx, args, &stdout, &stderr)
			if code != 130 {
				t.Errorf("runWith(%v) exit code = %d, want 130 (stderr: %q)", args, code, stderr.String())
			}
			if stdout.Len() != 0 || stderr.Len() != 0 {
				t.Errorf("runWith(%v) printed stdout=%q stderr=%q, want quiet exit", args, stdout.String(), stderr.String())
			}
		}
	})

	t.Run("canceled mid-handshake", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		t.Setenv("PULSE_SERVER", "tcp:"+ln.Addr().String())
		t.Setenv("PULSE_COOKIE", "")

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		var stdout, stderr bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- runWith(ctx, []string{"list"}, &stdout, &stderr)
		}()

		conn, err := ln.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		cancel()

		select {
		case code := <-done:
			if code != 130 {
				t.Errorf("exit code = %d, want 130 (stderr: %q)", code, stderr.String())
			}
			if stdout.Len() != 0 || stderr.Len() != 0 {
				t.Errorf("printed stdout=%q stderr=%q, want quiet exit", stdout.String(), stderr.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("apptrol list did not exit promptly on cancellation")
		}
	})
}

func TestOSD06_CheckNamesTheButtonOfAHiddenName(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // not the desktop files of this computer
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	for _, tc := range []struct {
		name, setting string
		wantWarnings  int
	}{
		{"line break", `, name = "name\n"`, 1},
		{"empty", `, name = ""`, 1},
		{"spaces only", `, name = "   "`, 1},
		{"omitted", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeConfig(t, "[layouts.default.buttons]\nr1 = { command = [\"konsole\"] "+tc.setting+"}\n")
			var stdout, stderr bytes.Buffer
			if code := run([]string{"--config", path, "check"}, &stdout, &stderr); code != 0 { // still valid
				t.Fatalf("code = %d\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
			}
			want := "warning: layouts.default.buttons.r1: the name cannot be shown on screen"
			if got := strings.Count(stdout.String(), want); got != tc.wantWarnings {
				t.Errorf("stdout = %q; want warning count %d, got %d", stdout.String(), tc.wantWarnings, got)
			}
		})
	}
}
