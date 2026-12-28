package launcher

import (
	"cmp"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// CommandStarted is the fixed text a command launcher's feedback shows when its
// program only starts another one; the command line is never shown (OSD-08,
// OSD-13, ADR 0052).
const CommandStarted = "Command started"

// NameFrom says where the name of a launcher's on-screen feedback comes from
// (OSD-08, OSD-13, ADR 0052).
type NameFrom uint8

const (
	// NameFromNone means that nothing may be shown for the press, so the
	// caller keeps its generic text with no name: "launcher started" and its
	// siblings while the screen is locked, inactive or unknown (OSD-09), the
	// same wording otherwise.
	NameFromNone NameFrom = iota
	// NameFromConfig is the launcher's `name` from config.toml, which the
	// screen shows instead of the defaults (OSD-06).
	NameFromConfig
	// NameFromDesktopFile is an app launcher's Name= from its desktop file.
	NameFromDesktopFile
	// NameFromProgram is a command launcher's program: its file name only.
	NameFromProgram
	// NameFromGeneric is the fixed CommandStarted of a command launcher whose
	// program is a wrapper.
	NameFromGeneric
)

// ShownName is the name a launcher's on-screen feedback may show. Source tells
// a name from the generic text, so the caller never compares strings to tell
// what it has.
type ShownName struct {
	Text   string
	Source NameFrom
}

// DisplayName answers which name the screen may show for a launcher press
// (OSD-08, OSD-13, ADR 0052), in this order. A nil configured name means the
// key was omitted; a non-nil name is an explicit override, including an empty
// or blank one:
//
//   - the launcher's own `name` from config.toml, when it is set: the owner
//     chose it, and it is the safe override when even a file name says too much.
//     One that may not be shown gives no name at all, never a default that the
//     owner meant to replace (OSD-06);
//   - for an `app` launcher, the app's Name= from its desktop file, as the
//     desktop-file reader already reads it (the plain Name=, not a localized
//     translation, like the rest of Apptrol), unless it looks like a path or a
//     command line (see looksLikeCommand);
//   - for a `command` launcher, the file name of its program, meaning the last
//     part of command[0] — never the folder, never the other arguments, and
//     never the command line: command[0] "/home/you/bin/lights-off" shows
//     "lights-off", and its arguments are not shown at all;
//   - the fixed CommandStarted (NameFromGeneric) instead of a program name when
//     the program is a wrapper, a program in either wrapper list (see
//     isWrapperProgram).
//
// NameFromNone means that no name may be shown, and the caller falls back to
// its generic text: an empty command; a command[0] that names no program (a
// folder, "." or "..", or a word holding whitespace or "=", as a command line
// written into command[0] or an assignment such as FOO=bar does — the cost of
// that rule is that a program whose real path holds a space or "=" shows no
// name either, and the launcher's configured `name` is the way to give it one);
// a desktop ID that is not installed — a desktop file that is missing or cannot
// be read is rejected by the reader and is therefore not in apps (LAUNCH-02);
// and a name that may not be shown as it stands (see shownName).
//
// Two things are deliberately not done here. Hiding names while the screen is
// locked, inactive or unknown is the display's job (OSD-09): this function does
// not know the screen's state. And Text is the name alone,
// not a sentence: the caller composes "Starting <name>" or "Started: <name>"
// from it (OSD-07, ADR 0052).
//
// It is pure: it reads the installed apps it is given and nothing else, so a
// press whose desktop file was already read (startup, reload or press) shows
// the same name without touching the disk again.
func DisplayName(l mixer.Launch, configured *string, apps Apps) ShownName {
	if configured != nil {
		if name := shownName(*configured); name != "" {
			return ShownName{Text: name, Source: NameFromConfig}
		}
		return ShownName{}
	}
	if l.DesktopID != "" {
		if name := apps[l.DesktopID].Name; !looksLikeCommand(name) && shownName(name) != "" {
			return ShownName{Text: shownName(name), Source: NameFromDesktopFile}
		}
		return ShownName{}
	}
	if len(l.Command) == 0 {
		return ShownName{}
	}
	program := shownName(programOf(l.Command[0]))
	switch {
	case program == "":
		return ShownName{}
	case isWrapperProgram(program):
		return ShownName{Text: CommandStarted, Source: NameFromGeneric}
	}
	return ShownName{Text: program, Source: NameFromProgram}
}

// HiddenName is a launcher button whose configured `name` cannot be shown on screen.
type HiddenName struct{ Layout, Button string }

// HiddenNames returns the launcher buttons of every layout whose configured `name` may
// not be shown (see shownName), by layout and button (OSD-06). It never returns the name
// itself, which can hold characters that would change a log or a terminal.
func HiddenNames(cfg *config.Config) []HiddenName {
	var out []HiddenName
	for layout, l := range cfg.Layouts {
		for button, b := range l.Buttons {
			if b.Launcher() && b.Label != nil && shownName(*b.Label) == "" {
				out = append(out, HiddenName{layout, button})
			}
		}
	}
	slices.SortFunc(out, func(a, b HiddenName) int {
		return cmp.Or(strings.Compare(a.Layout, b.Layout), strings.Compare(a.Button, b.Button))
	})
	return out
}

// commandLike finds what makes an app's Name= look like a path or a command line; the
// screen then shows the generic text (OSD-13, ADR 0052). A desktop file made by a script or
// a tool can have its command there. This is best effort: it can miss a command line, for
// example "ssh example.com". That is accepted: the desktop's own app menu shows the same
// Name=, Apptrol shows it only on an unlocked screen, and the launcher's `name` replaces
// it. The check of a program's file name (see programOf) is best effort too. Ordinary names
// pass:
//
//	hidden   /home/you/bin/tool --flag   ~/tool   bin/tools/x   C:\tool   tool -v   KEY=value
//	         tool<U+00A0>--flag   ssh user@example.com   echo sample | tool   tool > out
//	         first; second
//	shown    TCP/IP Monitor   Audio / Video   LibreOffice - Writer   C++/CLI Tool   GIMP 3.0
//	         Rock & Roll   AT&T Tool   Mail @ Work   Files (Beta)
//
// Its \s and \S are ASCII, so looksLikeCommand reads the name through it with every
// Unicode space turned into a plain one first. It rather hides too much: a name with two
// slashes in one word, a bare "|" or a ";" followed by a word gives the generic text, and
// the launcher's configured `name` is the way to show one.
var commandLike = regexp.MustCompile(strings.Join([]string{
	`(^|[\s"'(\[{<>=:~,;|&])/\S`, // a path from the root or the home folder
	`(^|\s)(\.{1,2}/|~)`,         // a path from here, or a home folder
	`/\S*/`,                      // a path with a folder in it
	`\\`,                         // a Windows path or an escape
	`\$[\w{(]`,                   // a variable
	`(^|\s)["']?--?\w`,           // an option
	`\S=\S`,                      // an assignment
	`\S@\S`,                      // an account and a host, as ssh and scp are given one
	`\|`,                         // a shell pipe
	`&&`,                         // two commands joined
	`[<>]\s*\S`,                  // a redirect and its target
	`;\s*\S`,                     // a command after a ";"
}, "|"))

// looksLikeCommand reports whether name looks like a path or a command line (see
// commandLike) once every Unicode space in it is read as a plain one: the check's \s and
// \S are ASCII, so a no-break or an ideographic space would otherwise hide a command line
// from it (OSD-13, ADR 0052). Only the copy that is checked is changed; a name that is
// shown keeps its own spaces.
func looksLikeCommand(name string) bool {
	return commandLike.MatchString(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, name))
}

// programOf is the file name of a launcher command's program: the last part of
// its first word, never a folder or an argument (OSD-08, ADR 0052). It is ""
// when the word names no program: an empty word; a word holding whitespace or
// "=", because the configuration accepts ["mytool --token x"],
// ["env FOO=secret tool"], ["FOO=secret", "tool"] and
// ["sh -c \"cat /home/you/notes\""], where the first word is a command line or
// an assignment and not a program; a word holding "://", which is a link and
// can carry a password; a path ending in "/" (a folder, not a program); "." or
// "..". A folder written without the trailing "/" cannot be told from a program
// without touching the disk, so it is shown as the program it looks like.
func programOf(word string) string {
	if word == "" || strings.Contains(word, "=") || strings.Contains(word, "://") ||
		strings.ContainsFunc(word, unicode.IsSpace) {
		return ""
	}
	if strings.HasSuffix(word, "/") {
		return ""
	}
	switch base := filepath.Base(word); base {
	case "", ".", "..", "/":
		return ""
	default:
		return base
	}
}

// maxShownName is the longest name the screen shows, in characters: a desktop
// file's Name= can be a paragraph, and a cut name is still readable in a
// notification's title (OSD-13, ADR 0052).
const maxShownName = 64

// shownName returns name when it may be shown on screen, and "" when it may not
// (OSD-08, OSD-13, ADR 0052):
//
//   - a name that is invalid UTF-8, or holds a control character, a line break,
//     a paragraph or line separator, or a bidirectional control (Unicode's
//     Bidi_Control: they reorder the text around them, so a notification could
//     show something other than the name it holds), is dropped as a whole — not
//     cleaned up character by character — and the caller shows its generic text
//     instead;
//   - a name with no visible character at all (zero-width space, joiner or
//     non-joiner alone) is dropped the same way;
//   - U+200D is kept: it joins emoji, it does not reorder text;
//   - then space around the name is trimmed; a name that is only space is no name;
//   - a name longer than maxShownName characters is cut to maxShownName,
//     ending in "…", never inside a character.
func shownName(name string) string {
	if !utf8.ValidString(name) {
		return ""
	}
	visible := false
	for _, r := range name {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r) {
			return ""
		}
		if unicode.IsGraphic(r) && !unicode.IsSpace(r) && r != '\u200d' &&
			!unicode.Is(unicode.Mn, r) && !unicode.Is(unicode.Me, r) {
			visible = true
		}
	}
	if !visible {
		return ""
	}
	name = strings.TrimSpace(name) // after the check: a line break at the end counts too
	if r := []rune(name); len(r) > maxShownName {
		name = string(r[:maxShownName-1]) + "…"
	}
	return name
}

// blockedWrappers is the blocked-command check's wrapper list, asked once
// through its exported accessor rather than copied (OSD-08, ADR 0052).
var blockedWrappers = sync.OnceValue(func() map[string]bool {
	programs := config.WrapperPrograms()
	set := make(map[string]bool, len(programs))
	for _, p := range programs {
		set[p] = true
	}
	return set
})

// isWrapperProgram reports whether a program only starts another one, which
// makes its name say nothing about the app that runs (OSD-08, ADR 0052). A
// program is a wrapper when it is in either list that already exists: the
// running check's (isWrapper in running.go, which also knows the python* and
// perl* prefixes) or the blocked-command check's (config.WrapperPrograms, e.g.
// nice, exec, time, setsid, run0). This one helper reads both, so a program
// added to either list is a wrapper here too; each check keeps its own list
// unchanged, so neither check behaves differently.
func isWrapperProgram(program string) bool {
	return isWrapper(program) || blockedWrappers()[program]
}
