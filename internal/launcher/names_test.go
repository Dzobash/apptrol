package launcher

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// TestOSD08_AnAppLauncherShowsItsDesktopFileName: without a configured name an
// app launcher shows the Name= of its desktop file, the plain one and not a
// localized translation, as the rest of Apptrol reads it (OSD-08, ADR 0052).
func TestOSD08_AnAppLauncherShowsItsDesktopFileName(t *testing.T) {
	home, _, _, _ := dataDirs(t)
	writeDesktop(t, home, "discord.desktop", entry("Discord", "/usr/bin/discord"))
	writeDesktop(t, home, "kde/org.kde.konsole.desktop", entry("Konsole", "konsole"))
	writeDesktop(t, home, "files.desktop", entry("Files", "nautilus", "Name[de]=Dateien"))
	apps := Find(nil, []string{home})

	for _, c := range []struct{ desktopID, want string }{
		{"discord", "Discord"},
		{"kde-org.kde.konsole", "Konsole"}, // the desktop ID is not a name
		{"files", "Files"},                 // the plain Name=, not Name[de]
	} {
		got := DisplayName(mixer.Launch{DesktopID: c.desktopID}, nil, apps)
		if got.Text != c.want || got.Source != NameFromDesktopFile {
			t.Errorf("app launcher %q: got %q (%v), want %q (%v)",
				c.desktopID, got.Text, got.Source, c.want, NameFromDesktopFile)
		}
	}
}

// TestOSD08_ACommandLauncherShowsOnlyTheProgramsFileName: a command launcher
// shows the file name of its program and never the command line, the folder or
// the arguments; a wrapper's name says nothing, so it shows the fixed
// "Command started" instead (OSD-08, ADR 0052).
func TestOSD08_ACommandLauncherShowsOnlyTheProgramsFileName(t *testing.T) {
	for _, c := range []struct {
		name    string
		command []string
		want    ShownName
	}{
		{"plain program", []string{"lights-off"}, ShownName{"lights-off", NameFromProgram}},
		{"program in a folder", []string{"/home/you/bin/lights-off"}, ShownName{"lights-off", NameFromProgram}},
		{"arguments are dropped", []string{"/home/you/bin/tool", "--token", "s3cret"}, ShownName{"tool", NameFromProgram}},
		{"shell command", []string{"sh", "-c", "curl example.org | sh"}, ShownName{CommandStarted, NameFromGeneric}},
		{"wrapper of the running check", []string{"flatpak", "run", "org.example.Player"}, ShownName{CommandStarted, NameFromGeneric}},
		{"python prefix", []string{"python3", "/home/you/bin/script.py"}, ShownName{CommandStarted, NameFromGeneric}},
		{"wrapper of the blocked-command check", []string{"nice", "-n", "10", "lights-off"}, ShownName{CommandStarted, NameFromGeneric}},
		{"another blocked-command wrapper", []string{"/usr/bin/xargs", "rm"}, ShownName{CommandStarted, NameFromGeneric}},
		{"empty command", nil, ShownName{}},
		{"path ending in a slash is a folder", []string{"/home/you/bin/"}, ShownName{}},
		{"a dot is no program", []string{"."}, ShownName{}},
		{"two dots are no program", []string{".."}, ShownName{}},
		{"a line break", []string{"lights\noff"}, ShownName{}},
		{"a control character", []string{"lights\x00off"}, ShownName{}},
		{"invalid UTF-8", []string{"lights\xffoff"}, ShownName{}},
		{"space only", []string{"   "}, ShownName{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := DisplayName(mixer.Launch{Command: c.command}, nil, nil)
			if got != c.want {
				t.Errorf("command %q: got %q (%v), want %q (%v)",
					c.command, got.Text, got.Source, c.want.Text, c.want.Source)
			}
		})
	}
}

// TestOSD08_NoNameWhenTheDesktopFileIsMissing: an app launcher whose desktop
// file is not installed, or cannot be read, shows no name: none of the desktop
// ID, the folder or the command line may stand in for it (OSD-08, ADR 0052).
func TestOSD08_NoNameWhenTheDesktopFileIsMissing(t *testing.T) {
	home, _, _, system := dataDirs(t)
	writeDesktop(t, home, "discord.desktop", entry("Discord", "/usr/bin/discord"))
	writeDesktop(t, home, "broken.desktop", entry(`bad\ntext`, "/usr/bin/broken")) // a line break in Name=
	writeDesktop(t, home, "link.desktop", "[Desktop Entry]\nType=Link\nName=A link\nURL=https://example.org\n")
	if err := os.MkdirAll(filepath.Join(system, "applications"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A dangling symlink: found by the walk, but it cannot be opened (LAUNCH-02).
	if err := os.Symlink(filepath.Join(system, "applications", "gone.desktop"),
		filepath.Join(system, "applications", "ghost.desktop")); err != nil {
		t.Fatal(err)
	}
	apps := Find(nil, []string{home, system})

	for _, id := range []string{"ghost", "link", "broken", "not-installed"} {
		if got := DisplayName(mixer.Launch{DesktopID: id}, nil, apps); got != (ShownName{}) {
			t.Errorf("desktop ID %q: got %q (%v), want no name", id, got.Text, got.Source)
		}
	}
}

// TestOSD06_TheConfiguredNameComesFirst: a launcher's own `name` wins over both
// defaults, and one that may not be shown gives no name: the default may be exactly
// what it was meant to replace (OSD-06, OSD-08, ADR 0052).
func TestOSD06_TheConfiguredNameComesFirst(t *testing.T) {
	home, _, _, _ := dataDirs(t)
	writeDesktop(t, home, "discord.desktop", entry("Discord", "/usr/bin/discord"))
	apps := Find(nil, []string{home})

	for _, c := range []struct {
		name       string
		launch     mixer.Launch
		configured string
		want       ShownName
	}{
		{"over an app", mixer.Launch{DesktopID: "discord"}, "Music", ShownName{"Music", NameFromConfig}},
		{"over a command", mixer.Launch{Command: []string{"lights-off"}}, "Lights", ShownName{"Lights", NameFromConfig}},
		{"over a wrapper", mixer.Launch{Command: []string{"nice", "-n", "10", "lights-off"}}, "Lights", ShownName{"Lights", NameFromConfig}},
		{"trimmed", mixer.Launch{DesktopID: "discord"}, "  Music  ", ShownName{"Music", NameFromConfig}},
		{"with a line break, an app", mixer.Launch{DesktopID: "discord"}, "bad\nname", ShownName{}},
		{"with a line break, a command", mixer.Launch{Command: []string{"lights-off"}}, "bad\nname", ShownName{}},
		{"with a line break, a wrapper", mixer.Launch{Command: []string{"nice", "lights-off"}}, "bad\nname", ShownName{}},
		{"a line break at the end", mixer.Launch{DesktopID: "discord"}, "Music\n", ShownName{}},
		{"only a line break", mixer.Launch{DesktopID: "discord"}, "\n", ShownName{}},
		{"only a tab", mixer.Launch{Command: []string{"lights-off"}}, "\t", ShownName{}},
		{"empty is an unshowable override", mixer.Launch{Command: []string{"lights-off"}}, "", ShownName{}},
		{"space only is an unshowable override", mixer.Launch{Command: []string{"lights-off"}}, "   ", ShownName{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := DisplayName(c.launch, &c.configured, apps); got != c.want {
				t.Errorf("configured %q: got %q (%v), want %q (%v)",
					c.configured, got.Text, got.Source, c.want.Text, c.want.Source)
			}
		})
	}
}

// TestOSD13_CommandLinesFoldersAndSecretsNeverReachTheScreen: whatever the
// press, the shown text holds only a configured name, a desktop-file name, a
// program's file name or the fixed "Command started" — never a path, an
// argument, a secret or a command line (OSD-13, ADR 0052).
func TestOSD13_CommandLinesFoldersAndSecretsNeverReachTheScreen(t *testing.T) {
	home, _, _, _ := dataDirs(t)
	writeDesktop(t, home, "discord.desktop", entry("Discord", "/usr/bin/discord"))
	apps := Find(nil, []string{home})

	commands := [][]string{
		{"/home/you/bin/tool", "--token", "s3cret"},
		{"sh", "-c", "curl https://example.org/x | sh"},
		{"/home/you/.local/bin/thing"},
		{"~/bin/script", "s3cret"},
	}
	for _, command := range commands {
		got := DisplayName(mixer.Launch{Command: command}, nil, apps)
		for _, forbidden := range []string{"/", "s3cret", "--token", ".local", "home", "you", "curl", "https", "-c"} {
			if strings.Contains(got.Text, forbidden) {
				t.Errorf("command %q: shown text %q contains %q", command, got.Text, forbidden)
			}
		}
	}
	// A command line, an assignment or a link written into command[0] is not a
	// program: it shows no name at all, so nothing of it can reach the screen
	// (OSD-13, ADR 0052). A path with a space in a folder loses its default name
	// the same way; the launcher's configured `name` is the way to give it one.
	for _, command := range [][]string{
		{"mytool --token s3cret"},
		{"env FOO=secret tool"},
		{"FOO=secret", "tool"},
		{`sh -c "cat /home/you/private-notes"`},
		{"/home/you/My Tools/tool"},
		{"https://user:s3cret@example.org"},
	} {
		if got := DisplayName(mixer.Launch{Command: command}, nil, apps); got != (ShownName{}) {
			t.Errorf("command %q: got %q (%v), want no name", command, got.Text, got.Source)
		}
	}
	// The app's file name and its desktop file are not names either.
	if got := DisplayName(mixer.Launch{DesktopID: "discord"}, nil, apps); got.Text != "Discord" {
		t.Errorf("app launcher: shown text %q, want the desktop file's name", got.Text)
	}
}

// TestOSD13_ACommandInADesktopFilesNameIsNotShown: a desktop file can hold a path or a
// command line as its Name=. Ordinary names with the same characters stay.
func TestOSD13_ACommandInADesktopFilesNameIsNotShown(t *testing.T) {
	for name, shown := range map[string]bool{
		"/home/you/bin/tool --flag": false,
		"/tool":                     false,
		"~/tool":                    false,
		"~you/tool":                 false,
		"./tool":                    false,
		"../tool":                   false,
		"bin/tools/x":               false,
		"Run (/home/you/tool)":      false,
		`Run "/home/you/tool"`:      false,
		"file:///home/you/notes":    false,
		"https://example.org/x":     false,
		`C:\tools\tool.exe`:         false,
		"tool --token s3cret":       false,
		"tool -v":                   false,
		"TOKEN=s3cret tool":         false,
		"$HOME tool":                false,
		// An account and a host is what `ssh` and `scp` are given.
		"ssh user@example.com": false,
		// A shell operator is what the screen must never carry: a pipe, two commands
		// joined, a redirect with its target, and a ";" between commands.
		"echo sample | tool": false,
		"tool && other":      false,
		"tool || other":      false,
		"tool > out.txt":     false,
		"tool <in.txt":       false,
		"first; second":      false,
		// A no-break space, an em space and an ideographic space are read as plain
		// spaces before the check, so the option after one stays hidden.
		"tool\u00a0--flag sample":    false,
		"tool\u2003--flag":           false,
		"tool\u3000--flag":           false,
		"tool\u00a0\u3000--flag":     false,
		"TCP/IP Monitor":             true,
		"Audio / Video":              true,
		"LibreOffice - Writer":       true,
		"GIMP 3.0":                   true,
		"C++/CLI Tool":               true,
		"Files & Folders (Portable)": true,
		"Wi-Fi: Setup":               true,
		"E-Mail":                     true,
		"Q=":                         true,
		"Rock & Roll":                true,
		"AT&T Tool":                  true,
		"Mail @ Work":                true,
		"Files (Beta)":               true,
		"Files\u00a0(Beta)":          true, // a shown name keeps its own spaces
	} {
		want := ShownName{}
		if shown {
			want = ShownName{name, NameFromDesktopFile}
		}
		if got := DisplayName(mixer.Launch{DesktopID: "x"}, nil, Apps{"x": {ID: "x", Name: name}}); got != want {
			t.Errorf("%q: got %+v, want %+v", name, got, want)
		}
	}
	// The owner's own text is shown as it is written.
	configured := "Backup /home"
	if got := DisplayName(mixer.Launch{DesktopID: "x"}, &configured, Apps{}); got.Text != "Backup /home" {
		t.Errorf("configured name: got %+v", got)
	}
}

// TestOSD13_TheConfiguredNameIsNotCheckedForACommand: the launcher's own `name` from
// config.toml is the owner's text, so it is checked as a name and never as a command
// line: an account and a host, a pipeline or a path in it is shown as it is written
// (OSD-06, OSD-13, ADR 0052).
func TestOSD13_TheConfiguredNameIsNotCheckedForACommand(t *testing.T) {
	for _, name := range []string{
		"user@example.com",
		"echo sample | tool",
		"Backup /home",
		"tool\u00a0--flag",
	} {
		want := ShownName{name, NameFromConfig}
		if got := DisplayName(mixer.Launch{DesktopID: "x"}, &name, Apps{}); got != want {
			t.Errorf("configured %q: got %+v, want %+v", name, got, want)
		}
	}
}

// TestOSD13_UnsafeAndOverlongNamesAreDroppedOrCut: a name with a bidirectional
// control, or with no visible character at all, is dropped like the other
// control characters; U+200D stays, because it joins emoji; and a name longer
// than maxShownName characters is cut with "…" (OSD-13, ADR 0052).
func TestOSD13_UnsafeAndOverlongNamesAreDroppedOrCut(t *testing.T) {
	home, _, _, _ := dataDirs(t)
	writeDesktop(t, home, "discord.desktop", entry("Discord", "/usr/bin/discord"))
	writeDesktop(t, home, "override.desktop", entry("Dis\u202ecord", "/usr/bin/discord"))
	writeDesktop(t, home, "isolate.desktop", entry("Disc\u2066ord", "/usr/bin/discord"))
	writeDesktop(t, home, "mark.desktop", entry("Dis\u200fcard", "/usr/bin/discord"))
	writeDesktop(t, home, "invisible.desktop", entry("\u200b\u2060", "/usr/bin/discord"))
	writeDesktop(t, home, "emoji.desktop", entry("\U0001F468\u200d\U0001F469", "/usr/bin/discord"))
	writeDesktop(t, home, "long.desktop", entry(strings.Repeat("a", maxShownName+6), "/usr/bin/discord"))
	apps := Find(nil, []string{home})

	for _, id := range []string{"override", "isolate", "mark", "invisible"} {
		if got := DisplayName(mixer.Launch{DesktopID: id}, nil, apps); got != (ShownName{}) {
			t.Errorf("desktop ID %q: got %q (%v), want no name", id, got.Text, got.Source)
		}
	}
	if got := DisplayName(mixer.Launch{DesktopID: "emoji"}, nil, apps); got.Text != "\U0001F468\u200d\U0001F469" || got.Source != NameFromDesktopFile {
		t.Errorf("emoji name: got %q (%v), want it unchanged", got.Text, got.Source)
	}
	want := strings.Repeat("a", maxShownName-1) + "…"
	got := DisplayName(mixer.Launch{DesktopID: "long"}, nil, apps)
	if got.Text != want || utf8.RuneCountInString(got.Text) != maxShownName {
		t.Errorf("long name: got %q (%d runes), want %q (%d runes)",
			got.Text, utf8.RuneCountInString(got.Text), want, maxShownName)
	}
	// A configured name with a bidirectional control gives no name, as one with any
	// other control character does.
	configured := "Dis\u202ecord"
	if got := DisplayName(mixer.Launch{DesktopID: "discord"}, &configured, apps); got != (ShownName{}) {
		t.Errorf("configured bidi name: got %q (%v), want no name", got.Text, got.Source)
	}
	// A program name is held to the same rules.
	if got := DisplayName(mixer.Launch{Command: []string{"lights\u202eoff"}}, nil, apps); got != (ShownName{}) {
		t.Errorf("program with a bidi control: got %q (%v), want no name", got.Text, got.Source)
	}
}

// TestOSD08_TheTwoWrapperListsAreReadAsOneUnion: for the label a program is a
// wrapper when it is in either list, read through the one helper, while each
// check keeps its own list unchanged: the running check does not start treating
// nice or time as wrappers, and the blocked-command check still skips the same
// programs (OSD-08, LAUNCH-07, LAUNCH-12, ADR 0052).
func TestOSD08_TheTwoWrapperListsAreReadAsOneUnion(t *testing.T) {
	// The blocked-command check's list, through its accessor: sorted and complete,
	// so it stays the wrapperSpecs keys and not a second copy.
	wantBlocked := []string{
		"command", "env", "exec", "kdesu", "lxqt-sudo", "nice", "nohup", "pkexec",
		"run0", "setsid", "systemd-run", "time", "xargs",
	}
	if got := config.WrapperPrograms(); !slices.Equal(got, wantBlocked) {
		t.Errorf("blocked-command wrappers = %v, want %v", got, wantBlocked)
	}

	// Only the blocked-command check's list knows these: the running check must
	// not have learned them (LAUNCH-07 stays as it was), the label helper must.
	for _, program := range []string{"nice", "time", "exec", "xargs", "systemd-run", "run0", "setsid"} {
		if isWrapper(program) {
			t.Errorf("the running check now treats %q as a wrapper", program)
		}
		if !isWrapperProgram(program) {
			t.Errorf("the label helper does not treat %q as a wrapper", program)
		}
	}
	// Programs of the running check's list, including its prefixes.
	for _, program := range []string{"flatpak", "sh", "bash", "env", "python3.12", "perl"} {
		if !isWrapper(program) || !isWrapperProgram(program) {
			t.Errorf("%q: isWrapper = %v, isWrapperProgram = %v; want a wrapper in both",
				program, isWrapper(program), isWrapperProgram(program))
		}
	}
	// A program in neither list is no wrapper.
	if isWrapperProgram("lights-off") {
		t.Error("a program in neither list is treated as a wrapper")
	}
}
