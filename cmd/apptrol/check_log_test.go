package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Check reports a protected file before telling the user the configuration
// is safe to use (CFG-11, LOG-06, STATE-06).
func TestLOG06_CheckLogPath(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	t.Setenv("XDG_DATA_HOME", dir)
	t.Setenv("XDG_DATA_DIRS", dir)
	dataDir := filepath.Join(dir, "apptrol")
	configPath := filepath.Join(dir, "custom.toml")
	defaultConfig := filepath.Join(dataDir, "config.toml")
	statePath := filepath.Join(dataDir, "state.json")
	stateLink := filepath.Join(dir, "state-link.log")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("apptrol", "state.json"), stateLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dataDir, filepath.Join(dir, "state-dir")); err != nil {
		t.Fatal(err)
	}
	// real/sub, other/link → real/sub, and a folder at an archive name.
	realDir := filepath.Join(dir, "real")
	for _, d := range []string{filepath.Join(realDir, "sub"), filepath.Join(dir, "other"), filepath.Join(dir, "apptrol.log.3")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(realDir, "sub"), filepath.Join(dir, "other", "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(realDir, "apptrol.log.5"), filepath.Join(dir, "linked.toml")); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name, configFlag, logPath, problem string
	}{
		{"default config", "", defaultConfig, "configuration file"},
		{"relative custom config", "custom.toml", dir + "//apptrol/../custom.toml", "configuration file"},
		{"default log path", filepath.Join(dataDir, "apptrol.log"), "", "configuration file"},
		{"missing state", configPath, statePath, "state file"},
		{"missing state through symlinked parent", configPath, filepath.Join(dir, "state-dir", "state.json"), "state file"},
		{"missing state through dangling symlink", configPath, stateLink, "state file"},
		{"separate log file", configPath, filepath.Join(dir, "apptrol.log"), ""},
		// Rotation renames <log>.1… and removes up to <log>.100 (LOG-07, #298).
		{"config at a log archive name", filepath.Join(dir, "apptrol.log.7"), filepath.Join(dir, "apptrol.log"), "configuration file"},
		{"config at an archive name through a symlinked folder", filepath.Join(dataDir, "x.log.100"), filepath.Join(dir, "state-dir", "x.log"), "configuration file"},
		{"config name rotation never writes", filepath.Join(dir, "apptrol.log.07"), filepath.Join(dir, "apptrol.log"), ""},
		{"config name beyond the archives", filepath.Join(dir, "apptrol.log.101"), filepath.Join(dir, "apptrol.log"), ""},
		// The kernel takes ".." after other/link, so this opens real/apptrol.log.1.
		{"config at an archive name with .. after a symlink", dir + "/other/link/../apptrol.log.1", filepath.Join(realDir, "apptrol.log"), "configuration file"},
		{"config linked to a log archive", filepath.Join(dir, "linked.toml"), filepath.Join(realDir, "apptrol.log"), "configuration file"},
		{"config in a folder at a log archive name", filepath.Join(dir, "apptrol.log.3", "config.toml"), filepath.Join(dir, "apptrol.log"), "configuration file"},
		{"archive-named folder beside another log", filepath.Join(dir, "apptrol.log.3", "config.toml"), filepath.Join(realDir, "apptrol.log"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := tt.configFlag
			args := []string{"check"}
			if path == "" {
				path = defaultConfig
			} else {
				args = []string{"--config", path, "check"}
			}
			src := fmt.Sprintf("[log]\noutputs = [\"file\"]\n[log.file]\npath = %q\n[layouts.default]\n", tt.logPath)
			if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
				t.Fatal(err)
			}

			var stdout, stderr bytes.Buffer
			code := run(args, &stdout, &stderr)
			if tt.problem == "" {
				if code != 0 || !strings.Contains(stdout.String(), ": OK") {
					t.Errorf("check exited %d, stdout %q, stderr %q; want OK", code, &stdout, &stderr)
				}
			} else if code != 1 || !strings.Contains(stderr.String(), "log.file.path:") ||
				!strings.Contains(stderr.String(), tt.problem) || stdout.Len() != 0 {
				t.Errorf("check exited %d, stdout %q, stderr %q; want log.file.path conflict with %s",
					code, &stdout, &stderr, tt.problem)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != src {
				t.Errorf("configuration changed: %q, %v", got, err)
			}
			if _, err := os.Stat(statePath); !os.IsNotExist(err) {
				t.Errorf("check created the state file or stat failed: %v", err)
			}
		})
	}
}
