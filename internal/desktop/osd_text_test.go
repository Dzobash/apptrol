package desktop

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestOSD13_CleanText: every text on its way to the screen is one bounded line
// without control characters, and keeps its end.
func TestOSD13_CleanText(t *testing.T) {
	long := strings.Repeat("ä", 500)
	for _, tt := range []struct{ name, in, want string }{
		{"unchanged", "Müzik 🎵: 40 %", "Müzik 🎵: 40 %"},
		{"line breaks and controls", " a\r\nb\tc\x00d\x1b[31m\u0085e\u2028f\u2029g ", "a b c d [31m e f g"},
		{"reading direction", "a\u202eb\u2066c\u200f", "abc"},
		{"not UTF-8", "a\xffb", "a\ufffdb"},
		{"nothing left", "\n\x00\u202e", "Apptrol"},
		{"empty", "", "Apptrol"},
		{"too long keeps the end", long + ": 40 %", strings.Repeat("ä", 79) + "…" + strings.Repeat("ä", 34) + ": 40 %"},
		{"far too long", "é" + strings.Repeat("ä", 1<<20) + ": 40 %", "é" + strings.Repeat("ä", 78) + "…" + strings.Repeat("ä", 34) + ": 40 %"},
		{"far too long, and not UTF-8", strings.Repeat("\x80", 1<<20), strings.Repeat("\ufffd", 79) + "…" + strings.Repeat("\ufffd", 40)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := cleanText(tt.in)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if n := utf8.RuneCountInString(got); n > maxText {
				t.Errorf("%d characters, want at most %d", n, maxText)
			}
		})
	}
}
