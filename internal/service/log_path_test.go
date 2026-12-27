package service

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dzobash/apptrol/internal/config"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/logging"
	"github.com/Dzobash/apptrol/internal/mixer"
	"github.com/Dzobash/apptrol/internal/state"
)

// Reject the settings before the real logger can append to or rotate either
// protected file. A rejected reload must keep the previous setup and its log
// output active (CFG-07, LOG-06, LOG-07, STATE-06).
func TestLOG06_ServiceRejectsLogPathCollisions(t *testing.T) {
	for _, tt := range []struct {
		name, target, problem string
		link                  func(string, string) error
		reload                bool
	}{
		{"startup config", "custom.toml", "configuration file", nil, false},
		{"startup state", "state.json", "state file", nil, false},
		{"reload config symlink", "custom.toml", "configuration file", os.Symlink, true},
		{"reload state hard link", "state.json", "state file", os.Link, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			configPath := filepath.Join(dir, "custom.toml")
			statePath := filepath.Join(dir, "state.json")
			logPath := filepath.Join(dir, "apptrol.log")
			// A full file would rotate on the first write.
			stateData := []byte("{\"version\":1}\n" + strings.Repeat(" ", 1024))
			if err := os.WriteFile(statePath, stateData, 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			journal := true
			logs, err := logging.New(config.Log{Level: "debug", Outputs: []string{config.OutputJournald},
				Journald: config.JournaldOutput{Format: "text"}}, logging.Options{Stdout: &out, Journal: &journal})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = logs.Close() })
			s := &service{
				o: Options{ConfigPath: configPath, StatePath: statePath, Log: logs.Logger(), Logs: logs,
					InstalledApps: func() launcher.Apps { return nil }, Audio: &fakeAudio{}, Display: noDisplay{}},
				logs: map[string]*slog.Logger{},
				ctl:  &fakeController{leds: map[mixer.LED]bool{}},
			}
			if tt.reload {
				valid := strings.Replace(testConfig, "[log]", "[log]\noutputs = [\"file\"]", 1) +
					fmt.Sprintf("\n[log.file]\npath = %q\n", logPath)
				if err := os.WriteFile(configPath, []byte(valid), 0o600); err != nil {
					t.Fatal(err)
				}
				cfg, _ := s.loadConfig()
				if cfg == nil {
					t.Fatal("ordinary log path was rejected")
				}
				s.port, s.controls = cfg.Controller.Port, len(cfg.Layout().Assignments)
				s.m = mixer.New(cfg.Setup(), mixer.State{})
				s.saver = state.NewSaver(statePath, state.DefaultDelay, nil)
				s.saver.Loaded(s.m.Snapshot())
				t.Cleanup(func() { _ = s.saver.Flush() })
			}

			target := filepath.Join(dir, tt.target)
			candidate := target
			if tt.link != nil {
				candidate = filepath.Join(dir, "alias.log")
				if err := tt.link(target, candidate); err != nil {
					t.Fatal(err)
				}
			}
			src := fmt.Sprintf("[log]\nlevel = \"debug\"\noutputs = [\"file\"]\n[log.file]\npath = %q\nmax_size = \"1KB\"\n[layouts.default]\n#%s\n",
				candidate, strings.Repeat(" ", 1024))
			configData := []byte(src)
			if err := os.WriteFile(configPath, configData, 0o600); err != nil {
				t.Fatal(err)
			}

			diagnostics := out.String
			want := "waiting for a valid one"
			if tt.reload {
				s.configChanged(config.Change{Data: configData})
				if s.controls != 3 {
					t.Errorf("reload changed the active layout: %d controls, want 3", s.controls)
				}
				diagnostics = func() string {
					data, err := os.ReadFile(logPath)
					if err != nil {
						t.Error(err)
					}
					return string(data)
				}
				want = "keeping the current settings"
			} else if cfg, _ := s.loadConfig(); cfg != nil {
				t.Error("startup accepted a log path collision")
			}
			// Force a write after log settings would have been applied.
			s.logFor(logattr.Service).Info("log after loading settings")
			if got := diagnostics(); !strings.Contains(got, want) ||
				!strings.Contains(got, "log.file.path:") || !strings.Contains(got, tt.problem) ||
				!strings.Contains(got, "log after loading settings") {
				t.Errorf("expected a collision diagnostic and continued logging to the previous output, got %q", got)
			}
			for path, before := range map[string][]byte{configPath: configData, statePath: stateData} {
				got, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(got, before) {
					t.Errorf("%s was modified or moved by logging (read error %v)", filepath.Base(path), err)
				}
			}
			if _, err := os.Lstat(candidate + ".1"); !os.IsNotExist(err) {
				t.Errorf("collision created an archive or lstat failed: %v", err)
			}
		})
	}
}

// A configuration file named like one of the log's numbered files would be
// renamed or removed by the first rotation (LOG-07, CFG-07, #298).
func TestLOG07_ServiceRejectsAConfigAtALogArchiveName(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "apptrol.log")
	configPath := logPath + ".1"
	var out bytes.Buffer
	journal := true
	logs, err := logging.New(config.Log{Level: "debug", Outputs: []string{config.OutputJournald},
		Journald: config.JournaldOutput{Format: "text"}}, logging.Options{Stdout: &out, Journal: &journal})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })
	s := &service{
		o: Options{ConfigPath: configPath, StatePath: filepath.Join(dir, "state.json"), Log: logs.Logger(), Logs: logs,
			InstalledApps: func() launcher.Apps { return nil }, Audio: &fakeAudio{}},
		logs: map[string]*slog.Logger{},
		ctl:  &fakeController{leds: map[mixer.LED]bool{}},
	}
	src := []byte(fmt.Sprintf("[log]\noutputs = [\"file\"]\n[log.file]\npath = %q\nmax_size = \"1KB\"\n[layouts.default]\n#%s\n",
		logPath, strings.Repeat(" ", 1024)))
	if err := os.WriteFile(configPath, src, 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := s.loadConfig(); cfg != nil {
		t.Error("startup accepted a configuration at a log archive name")
	}
	s.logFor(logattr.Service).Info("log after loading settings")
	if got := out.String(); !strings.Contains(got, "would rename or remove Apptrol's configuration file") {
		t.Errorf("no archive collision diagnostic: %q", got)
	}
	if got, err := os.ReadFile(configPath); err != nil || !bytes.Equal(got, src) {
		t.Errorf("configuration was modified or moved (read error %v)", err)
	}
	if _, err := os.Lstat(logPath); !os.IsNotExist(err) {
		t.Errorf("the log file was opened although the settings were rejected: %v", err)
	}
}

// Deleting the active log file while Apptrol is running must not require a
// restart or reload: once enough records are written to rotate again, the log
// file reappears and receives new slider records with no WARN/ERROR entries
// (LOG-06, LOG-07, ADR 0008).
func TestLOG06_LOG07_DeletedLogFileRecoversWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config", "config.toml")
	statePath := filepath.Join(dir, "state", "state.json")
	logPath := filepath.Join(dir, "apptrol.log")

	cfgSrc := strings.Replace(testConfig, "[log]\nlevel = \"debug\"",
		fmt.Sprintf("[log]\nlevel = \"debug\"\noutputs = [\"journald\", \"file\"]\n\n[log.file]\npath = %q\nformat = \"text\"\nmax_size = \"1KB\"\nmax_files = 2", logPath), 1)
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(cfgSrc), 0o600); err != nil {
		t.Fatal(err)
	}

	journalOut := &syncBuf{}
	journal := true
	logs, err := logging.New(config.Log{
		Level:    "debug",
		Outputs:  []string{config.OutputJournald},
		Journald: config.JournaldOutput{Format: "text"},
	}, logging.Options{Stdout: journalOut, Journal: &journal})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logs.Close() })

	audio := &fakeAudio{snapshot: mixer.AudioSnapshot{Streams: []mixer.Stream{spotify, firefox}, Devices: []mixer.Device{goxlr}}}
	ctl := &fakeController{in: make(chan mixer.Event, 64), leds: map[mixer.LED]bool{}}
	sess := fakeSession{in: make(chan mixer.Event, 4), ready: make(chan struct{})}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			ConfigPath:    cfgPath,
			StatePath:     statePath,
			Log:           logs.Logger(),
			Logs:          logs,
			Audio:         audio,
			NewController: func(port string) Controller { ctl.port = port; return ctl },
			WatchInterval: 10 * time.Millisecond,
			SaveDelay:     10 * time.Millisecond,
			LEDResync:     20 * time.Millisecond,
			PauseDelay:    150 * time.Millisecond,
			Launcher:      &fakeLauncher{},
			Session:       &sess,
			InstalledApps: func() launcher.Apps { return nil },
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run = %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not stop")
		}
	})

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if cond() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s\njournal:\n%s", desc, journalOut.String())
	}

	waitUntil("service running", func() bool { return strings.Contains(journalOut.String(), "Apptrol running") })
	<-sess.ready

	// Drive slider1 moves until size-based rotation produces <log>.1.
	val := 1
	stepSlider := func() {
		next := (val % 126) + 1
		select {
		case ctl.in <- slider(1, next):
			val = next
		default:
		}
	}
	waitUntil("first rotation archive", func() bool {
		stepSlider()
		_, err := os.Stat(logPath + ".1")
		return err == nil
	})
	waitUntil("volume changed in log file before delete", func() bool {
		stepSlider()
		data, err := os.ReadFile(logPath)
		return err == nil && strings.Contains(string(data), "volume changed") && strings.Contains(string(data), "apptrol.control=slider1")
	})

	// Mark the journal cursor, then remove the active log file.
	cursor := len(journalOut.String())
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(logPath); !os.IsNotExist(err) {
		t.Fatalf("log file still present after remove: %v", err)
	}

	// Drive more slider1 moves until rotation recreates <log> with new volume records.
	waitUntil("recreated log file with volume changed", func() bool {
		stepSlider()
		data, err := os.ReadFile(logPath)
		if err != nil {
			return false
		}
		s := string(data)
		return strings.Contains(s, "volume changed") && strings.Contains(s, "apptrol.control=slider1")
	})

	// No restart, no reload, and no WARN/ERROR since the file was deleted.
	after := journalOut.String()[cursor:]
	for _, unwanted := range []string{"Apptrol starting", "configuration reloaded", ": WARN ", ": ERROR ", "<4>", "<3>"} {
		if strings.Contains(after, unwanted) {
			t.Errorf("journal after delete contains %q:\n%s", unwanted, after)
		}
	}
	recreated, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	// Check both the charm text labels ("WARN "/"ERROR ") and key/value forms
	// so no warning or error record goes unnoticed in the recreated log file.
	for _, unwanted := range []string{"WARN ", "ERROR ", "level=WARN", "level=ERROR"} {
		if strings.Contains(string(recreated), unwanted) {
			t.Errorf("recreated log file contains %q:\n%s", unwanted, string(recreated))
		}
	}
}
