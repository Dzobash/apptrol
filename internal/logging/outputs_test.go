package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

// Text output on file and journald handlers uses full level labels (DEBUG,
// INFO, WARN, ERROR), never emits ANSI escape sequences, and journald lines
// start with the syslog priority prefix (LOG-05, ADR 0008).
func TestLOG05_TextFullLabelsAndNoANSI(t *testing.T) {
	wantLabels := []struct {
		level  slog.Level
		label  string
		prefix string
		msg    string
	}{
		{slog.LevelDebug, "DEBUG", "<7>", "dbg msg"},
		{slog.LevelInfo, "INFO", "<6>", "inf msg"},
		{slog.LevelWarn, "WARN", "<4>", "wrn msg"},
		{slog.LevelError, "ERROR", "<3>", "err msg"},
	}

	t.Run("file handler", func(t *testing.T) {
		var buf bytes.Buffer
		h, err := newFileHandler(&buf, "text")
		if err != nil {
			t.Fatalf("newFileHandler: %v", err)
		}
		l := slog.New(h)
		for _, tt := range wantLabels {
			l.Log(t.Context(), tt.level, tt.msg)
		}
		raw := buf.String()
		if strings.Contains(raw, "\x1b[") {
			t.Errorf("file text output contains ANSI escape sequence: %q", raw)
		}
		got := lines(raw)
		if len(got) != len(wantLabels) {
			t.Fatalf("got %d lines, want %d:\n%s", len(got), len(wantLabels), raw)
		}
		for i, tt := range wantLabels {
			if !strings.Contains(got[i], tt.label) {
				t.Errorf("line %d = %q, want label %q", i, got[i], tt.label)
			}
			if !strings.Contains(got[i], tt.msg) {
				t.Errorf("line %d = %q, want message %q", i, got[i], tt.msg)
			}
		}
	})

	t.Run("journal handler", func(t *testing.T) {
		var buf bytes.Buffer
		h, err := newJournalHandler(&buf, "text")
		if err != nil {
			t.Fatalf("newJournalHandler: %v", err)
		}
		l := slog.New(h)
		for _, tt := range wantLabels {
			l.Log(t.Context(), tt.level, tt.msg)
		}
		raw := buf.String()
		if strings.Contains(raw, "\x1b[") {
			t.Errorf("journal text output contains ANSI escape sequence: %q", raw)
		}
		got := lines(raw)
		if len(got) != len(wantLabels) {
			t.Fatalf("got %d lines, want %d:\n%s", len(got), len(wantLabels), raw)
		}
		for i, tt := range wantLabels {
			if !strings.HasPrefix(got[i], tt.prefix) {
				t.Errorf("line %d = %q, want syslog prefix %q", i, got[i], tt.prefix)
			}
			if !strings.Contains(got[i], tt.label) {
				t.Errorf("line %d = %q, want label %q", i, got[i], tt.label)
			}
		}
	})
}

// JSON and logfmt outputs emit lowercase level values across all four levels
// (debug, info, warn, error) and never include ANSI escape sequences
// (LOG-04, LOG-05, ADR 0008).
func TestLOG04_JSONAndLogfmtLevelValues(t *testing.T) {
	levels := []struct {
		level slog.Level
		want  string
	}{
		{slog.LevelDebug, "debug"},
		{slog.LevelInfo, "info"},
		{slog.LevelWarn, "warn"},
		{slog.LevelError, "error"},
	}

	t.Run("json", func(t *testing.T) {
		var buf bytes.Buffer
		h, err := newFileHandler(&buf, "json")
		if err != nil {
			t.Fatalf("newFileHandler(json): %v", err)
		}
		l := slog.New(h)
		for _, tt := range levels {
			l.Log(t.Context(), tt.level, "msg-"+tt.want)
		}
		raw := buf.String()
		if strings.Contains(raw, "\x1b[") {
			t.Errorf("json output contains ANSI escape sequence: %q", raw)
		}
		got := lines(raw)
		if len(got) != len(levels) {
			t.Fatalf("got %d lines, want %d:\n%s", len(got), len(levels), raw)
		}
		for i, tt := range levels {
			var rec map[string]any
			if err := json.Unmarshal([]byte(got[i]), &rec); err != nil {
				t.Fatalf("line %d invalid JSON %q: %v", i, got[i], err)
			}
			if rec["level"] != tt.want {
				t.Errorf("line %d json level = %q, want %q", i, rec["level"], tt.want)
			}
		}
	})

	t.Run("logfmt", func(t *testing.T) {
		var buf bytes.Buffer
		h, err := newFileHandler(&buf, "logfmt")
		if err != nil {
			t.Fatalf("newFileHandler(logfmt): %v", err)
		}
		l := slog.New(h)
		for _, tt := range levels {
			l.Log(t.Context(), tt.level, "msg-"+tt.want)
		}
		raw := buf.String()
		if strings.Contains(raw, "\x1b[") {
			t.Errorf("logfmt output contains ANSI escape sequence: %q", raw)
		}
		got := lines(raw)
		if len(got) != len(levels) {
			t.Fatalf("got %d lines, want %d:\n%s", len(got), len(levels), raw)
		}
		for i, tt := range levels {
			wantField := "level=" + tt.want
			if !strings.Contains(got[i], wantField) {
				t.Errorf("line %d = %q, want %q", i, got[i], wantField)
			}
		}
	})
}
