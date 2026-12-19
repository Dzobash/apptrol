package config

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func startWatch(t *testing.T, path string, current []byte) chan Change {
	t.Helper()
	out := make(chan Change, 10)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { Watch(ctx, path, current, 5*time.Millisecond, 10*time.Millisecond, out); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return out
}

func nextChange(t *testing.T, out chan Change) Change {
	t.Helper()
	select {
	case c := <-out:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no change reported")
		return Change{}
	}
}

func noChange(t *testing.T, out chan Change) {
	t.Helper()
	select {
	case c := <-out:
		t.Fatalf("unexpected change %+v", c)
	case <-time.After(80 * time.Millisecond):
	}
}

func TestCFG06_WatchReportsChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(path, []byte("a"), 0o600))
	out := startWatch(t, path, []byte("a"))
	noChange(t, out)

	// Plain write.
	must(os.WriteFile(path, []byte("bb"), 0o600))
	if c := nextChange(t, out); string(c.Data) != "bb" || c.Removed {
		t.Errorf("got %+v", c)
	}

	// Saved without changes: nothing to report.
	later := time.Now().Add(time.Second)
	must(os.Chtimes(path, later, later))
	noChange(t, out)

	// Editor-style save: write a new file and rename it over the old one.
	tmp := path + ".tmp"
	must(os.WriteFile(tmp, []byte("cc"), 0o600))
	must(os.Rename(tmp, path))
	if c := nextChange(t, out); string(c.Data) != "cc" {
		t.Errorf("got %+v", c)
	}

	// Removed, then created again with the same contents.
	must(os.Remove(path))
	if c := nextChange(t, out); !c.Removed {
		t.Errorf("got %+v, want Removed", c)
	}
	must(os.WriteFile(path, []byte("cc"), 0o600))
	if c := nextChange(t, out); string(c.Data) != "cc" {
		t.Errorf("got %+v", c)
	}
}

func TestCFG06_WatchFileCreatedLater(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	out := startWatch(t, path, nil)
	noChange(t, out)
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); string(c.Data) != "x" {
		t.Errorf("got %+v", c)
	}
}

// The caller reads the file and later starts Watch; an editor can save in
// between. The new contents then sit on disk under the stamp Watch remembers
// as already seen, so a watcher that trusts its first stamp never reads them.
// The first tick must deliver the save once, without another one (CFG-06,
// ADR 0025, #294).
func TestCFG06_WatchReportsSaveBeforeStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	// "a" was read at startup; "bb" was saved before Watch began.
	if err := os.WriteFile(path, []byte("bb"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := startWatch(t, path, []byte("a"))
	if c := nextChange(t, out); string(c.Data) != "bb" || c.Removed || c.Err != nil {
		t.Errorf("got %+v, want the saved contents", c)
	}
	// Once: later ticks see the stamp they recorded.
	noChange(t, out)
}

// An invalid configuration read at start and corrected before Watch begins
// must be loaded without another save, or the service keeps waiting for a
// valid file that is already there (CFG-07, CFG-06, ADR 0025, #294).
func TestCFG07_WatchReportsValidSaveAfterInvalidStart(t *testing.T) {
	const invalid = "[layouts.default]\nslider1 = \"missing\"\n"
	if _, _, err := Parse("config.toml", []byte(invalid)); err == nil {
		t.Fatal("the configuration meant to be invalid parses")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(minimal), 0o600); err != nil {
		t.Fatal(err)
	}
	out := startWatch(t, path, []byte(invalid))
	if c := nextChange(t, out); string(c.Data) != minimal {
		t.Errorf("got %+v, want the valid configuration", c)
	}
	noChange(t, out)
}

// The file can also be gone before Watch begins: with the old contents
// supplied and nothing on disk, the watcher must report the removal and forget
// those contents; the service logs it and keeps its last valid settings
// (CFG-06, ADR 0025, #294).
func TestCFG06_WatchReportsRemovalBeforeStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	out := startWatch(t, path, []byte("a"))
	if c := nextChange(t, out); !c.Removed {
		t.Errorf("got %+v, want Removed", c)
	}
	noChange(t, out)
}

// The first tick reads without a stamp change, so nothing tells it a save is
// under way. It must settle like any change, or a valid prefix of a file being
// written in place (only "[layouts.default]") could clear mutes and solo
// before the finished file loads (CFG-06, ADR 0025, #294).
func TestCFG06_WatchSettlesBeforeTheFirstRead(t *testing.T) {
	const settle = 300 * time.Millisecond
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("bb"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := make(chan Change, 10)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	// Measured from before Watch starts, a correct report is never early,
	// however the test or the watcher is scheduled.
	start := time.Now()
	go func() { Watch(ctx, path, []byte("a"), 5*time.Millisecond, settle, out); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	c := nextChange(t, out)
	if elapsed := time.Since(start); elapsed < settle {
		t.Errorf("reported after %v, before the file settled for %v", elapsed, settle)
	}
	if string(c.Data) != "bb" {
		t.Errorf("got %+v, want the saved contents", c)
	}
}

// An in-place save can start after the file settled and before it is read.
// The read then holds a prefix that can be valid on its own, and loading it
// would clear mutes and solo the finished file keeps. Such a read must be
// dropped and the finished file reported (CFG-06, ADR 0025, #294).
func TestCFG06_WatchDropsAReadDuringASave(t *testing.T) {
	const prefix = "[layouts.default]\n"
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	reads := 0
	readWatched = func(name string) ([]byte, error) {
		reads++
		if reads > 1 {
			return os.ReadFile(name)
		}
		// The editor has written the prefix and is still writing.
		if err := os.WriteFile(name, []byte(prefix), 0o600); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(name, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		_, err = f.WriteString(minimal)
		return []byte(prefix), err
	}
	t.Cleanup(func() { readWatched = os.ReadFile })
	out := startWatch(t, path, []byte("old"))
	if c := nextChange(t, out); string(c.Data) != prefix+minimal {
		t.Errorf("got %q, want the finished file", c.Data)
	}
	noChange(t, out)
}

// The file can be away when a read is checked and back before the next tick
// under the stamp the watcher took. The dropped read must stay pending, or a
// save made before Watch began is never loaded (CFG-06, CFG-07, #294).
func TestCFG06_WatchRereadsAFileBackUnderTheSameStamp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("bb"), 0o600); err != nil {
		t.Fatal(err)
	}
	checks := 0
	statAfterRead = func(name string) stamp {
		checks++
		if checks == 1 {
			return stamp{} // renamed away for this check, back unchanged later
		}
		return statFile(name)
	}
	t.Cleanup(func() { statAfterRead = statFile })
	out := startWatch(t, path, []byte("a"))
	if c := nextChange(t, out); string(c.Data) != "bb" {
		t.Errorf("got %+v, want the saved contents", c)
	}
	noChange(t, out)
}

func TestCFG06_WatchUnreadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := startWatch(t, path, []byte("x"))
	// Give the watcher time to look at the file first; otherwise, on a busy
	// machine, it may only start after the replacement and see nothing change.
	noChange(t, out)
	// Replace it in one step with a file nobody may read.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte("yy"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); c.Err == nil {
		t.Errorf("got %+v, want an error", c)
	}
}

// Fixing the permissions with chmod changes neither size, modification time
// nor inode, so the watcher must try the read again on its own (CFG-06, #120).
func TestCFG06_WatchRecoversAfterPermissionsAreFixed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := startWatch(t, path, []byte("x"))
	noChange(t, out)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte("yy"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); c.Err == nil {
		t.Fatalf("got %+v, want an error", c)
	}
	// The error is reported once, not on every tick.
	noChange(t, out)

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); string(c.Data) != "yy" || c.Err != nil || c.Removed {
		t.Errorf("got %+v, want the new data", c)
	}
}

// A chmod that makes a loaded file unreadable changes neither size, modification
// time nor inode; only the mode bits in the stamp catch it. Without them the
// watcher never sees the transition and never logs it (CFG-06, ADR 0013, #344).
func TestCFG06_WatchDetectsChmodUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := startWatch(t, path, []byte("x"))
	noChange(t, out)

	// chmod 000 on the same file: same inode, size and mtime; only the mode
	// changes. The watcher must notice on its next tick and report the error
	// once, keeping the previous configuration active.
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); c.Err == nil {
		t.Errorf("got %+v, want an error", c)
	}
	// The error is reported once, not on every tick.
	noChange(t, out)

	// chmod 600 makes it readable again; the existing recovery path reports
	// the contents even though they are unchanged.
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); string(c.Data) != "x" || c.Err != nil || c.Removed {
		t.Errorf("got %+v, want the data", c)
	}
	noChange(t, out)
}

// A chmod that only widens the mode bits (0600 to 0644) leaves the file
// readable: size, modification time and inode are unchanged and the contents
// are still readable, so no change is reported (CFG-06, #344).
func TestCFG06_WatchIgnoresModeOnlyChangeOnReadableFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := startWatch(t, path, []byte("x"))
	noChange(t, out)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	noChange(t, out)
}

// A file that could not be read at start (loadConfig passes nil contents; the
// error itself is already logged there) must be retried even though the stamp
// never changes, so fixing the permissions recovers without a restart
// (CFG-06, CFG-07, ADR 0025, #120).
func TestCFG06_WatchRecoversAfterUnreadableStart(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	// Start as after a failed startup read: the file exists, the contents
	// are nil. The error was reported at startup, so Watch reports nothing
	// until the file can be read.
	out := startWatch(t, path, nil)
	noChange(t, out)

	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if c := nextChange(t, out); string(c.Data) != "x" || c.Err != nil || c.Removed {
		t.Errorf("got %+v, want the data", c)
	}
}
