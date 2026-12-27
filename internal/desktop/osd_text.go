package desktop

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// A text on screen has at most maxText characters. A longer one loses its
// middle, not its end: the percentage or "muted" stands there and must stay
// readable (OSD-13).
const (
	maxText  = 120
	keptTail = 40
)

// emptyText stands for a text with nothing visible in it: the summary is
// required (OSD-13), and a made-up action would be a guess.
const emptyText = "Apptrol"

// maxRawText bounds the work: of a longer text only this many bytes at each end count.
const maxRawText = 1 << 10

// cleanText makes a text safe to show: one line, without control characters and
// without the marks that change the reading direction, which could turn a name
// and its percentage around, and with a bounded length. Names from the
// configuration can hold any of these. Bytes that are not UTF-8 are replaced
// too: the bus would drop the connection for them.
func cleanText(s string) string {
	if len(s) > 2*maxRawText {
		head, tail := maxRawText, len(s)-maxRawText
		for range utf8.UTFMax - 1 { // not in the middle of a character
			if !utf8.RuneStart(s[head]) {
				head--
			}
			if !utf8.RuneStart(s[tail]) {
				tail++
			}
		}
		s = s[:head] + "…" + s[tail:]
	}
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r), unicode.IsControl(r), r == '\u2028', r == '\u2029':
			return ' '
		case unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return emptyText
	}
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText-keptTail-1]) + "…" + string(r[len(r)-keptTail:])
	}
	return s
}
