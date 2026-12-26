package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// signalReads makes statAfterRead announce every read the watcher finished, so
// a test waits for that read instead of guessing how long a tick takes (QA-11).
// Call it before startWatch, which is what starts the goroutine that calls it.
func signalReads(t *testing.T) chan struct{} {
	t.Helper()
	sig := make(chan struct{}, 10)
	statAfterRead = func(name string) stamp {
		select {
		case sig <- struct{}{}:
		default:
		}
		return statFile(name)
	}
	t.Cleanup(func() { statAfterRead = statFile })
	return sig
}

// waitRead blocks until the watcher has finished one more read.
func waitRead(t *testing.T, sig chan struct{}, want string) {
	t.Helper()
	select {
	case <-sig:
	case <-time.After(5 * time.Second):
		t.Fatalf("the watcher never read the file for %s", want)
	}
}

// changeCtimeOnly changes the file's status-change time and leaves every other
// field of its stamp alone. A hard link raises the link count, which sets the
// ctime only: size, modification time, inode and mode bits stay as they are,
// just like an ACL change that leaves the mode bits unchanged (CFG-06,
// ADR 0013, #344).
func changeCtimeOnly(t *testing.T, path string) {
	t.Helper()
	before := statFile(path)
	if before.ctime.IsZero() {
		t.Fatalf("the Linux stamp carries no status-change time: %+v", before)
	}
	// The caller waited for a read and a quiet tick first, more than one coarse
	// clock step after the write that set before.ctime.
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	after := statFile(path)
	if before.ctime.Equal(after.ctime) {
		t.Fatalf("the link did not change the status-change time: %+v", after)
	}
	before.ctime, after.ctime = time.Time{}, time.Time{}
	if before != after {
		t.Fatalf("the link changed more than the status-change time: %+v → %+v", before, after)
	}
}

// TestCFG06_LinuxStampTracksCtime changes only the status-change time of a real
// file: a chmod to the mode it already has sets it and nothing else. Without it
// in the stamp, such a change, like an ACL change that keeps the mode bits, is
// invisible to the watcher (CFG-06, NFR-11, ADR 0013, #344).
func TestCFG06_LinuxStampTracksCtime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := statFile(path)
	if before.ctime.IsZero() {
		t.Fatalf("the Linux stamp carries no status-change time: %+v", before)
	}
	// Linux takes the ctime from a coarse clock, so a chmod in the same clock
	// step as the write leaves it equal. Retry onto the next step rather than
	// sleeping, and fail on the deadline (QA-11).
	var after stamp
	deadline := time.Now().Add(5 * time.Second)
	for {
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
		if after = statFile(path); !before.ctime.Equal(after.ctime) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("chmod to the same mode never changed the status-change time")
		}
	}
	before.ctime, after.ctime = time.Time{}, time.Time{}
	if before != after {
		t.Fatalf("chmod to the same mode changed more than the status-change time: %+v → %+v", before, after)
	}
}

// A chmod, chown or ACL change can make a loaded file unreadable while its
// mode bits stay as they are, and only the status-change time catches it. The
// error is reported once, not on every tick (CFG-06, ADR 0013, #344).
func TestCFG06_WatchReportsACtimeOnlyChangeThatFailsTheReadOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The first read works, so the watcher starts on the contents in use; every
	// later read fails, as it would after an ACL change.
	var reads atomic.Int64
	readWatched = func(name string) ([]byte, error) {
		if reads.Add(1) > 1 {
			return nil, fs.ErrPermission
		}
		return os.ReadFile(name)
	}
	t.Cleanup(func() { readWatched = os.ReadFile })
	sig := signalReads(t)
	out := startWatch(t, path, []byte("x"))
	// Wait for that read, then for one quiet tick, so the link below lands in a
	// later coarse clock step than the write that set the ctime.
	waitRead(t, sig, "the contents in use to be read")
	noChange(t, out)

	changeCtimeOnly(t, path)
	if c := nextChange(t, out); c.Err == nil {
		t.Fatalf("got %+v, want the read error", c)
	}
	// The error is reported once, not on every tick.
	noChange(t, out)
}

// A status-change time that moves while the contents stay the same costs one
// read and is reported as nothing: a chmod that keeps the file readable, a
// chown, a hard link or an ACL change that leaves the mode bits alone must not
// look like a save, and must not make the watcher read forever (CFG-06,
// ADR 0013, #344).
func TestCFG06_WatchReadsAgainOnACtimeOnlyChangeWithoutReporting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int64
	readWatched = func(name string) ([]byte, error) {
		reads.Add(1)
		return os.ReadFile(name)
	}
	t.Cleanup(func() { readWatched = os.ReadFile })
	sig := signalReads(t)
	out := startWatch(t, path, []byte("x"))
	// Wait for the first read, then for one quiet tick, so the link below lands
	// in a later coarse clock step than the write that set the ctime.
	waitRead(t, sig, "the contents in use to be read")
	noChange(t, out)
	if got := reads.Load(); got != 1 {
		t.Fatalf("the first tick read the file %d times, want 1", got)
	}

	changeCtimeOnly(t, path)
	// Wait for the read the change causes; it reports nothing, because the
	// contents are the same, and the watcher then leaves the file alone.
	waitRead(t, sig, "the change to be read")
	noChange(t, out)
	if got := reads.Load(); got != 2 {
		t.Fatalf("a status-change time alone led to %d reads, want 2", got)
	}
}
