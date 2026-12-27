package config

import (
	"bytes"
	"context"
	"os"
	"time"
)

// Change is a change of the configuration file seen by Watch.
type Change struct {
	Data    []byte // new contents; nil when Removed
	Removed bool
	Err     error // the file exists but could not be read
}

// stamp identifies a version of the file without reading it (CFG-06, NFR-11,
// ADR 0013). The mode bits catch a chmod, or an ACL change that alters the
// mode bits: size, modification time and inode all stay the same, so
// without them the transition would never be detected (CFG-06, ADR 0013, #344).
// On Linux the status-change time catches what the mode bits miss: a chmod,
// chown or ACL change that leaves them as they are still sets it, so a file
// that became unreadable that way is read again and its error is logged
// (CFG-06, ADR 0013, #344).
type stamp struct {
	exists  bool
	size    int64
	modTime time.Time
	ctime   time.Time // zero where the system has no status-change time
	ino     uint64
	mode    os.FileMode
}

// readWatched reads the watched file and statAfterRead checks it after the
// read; tests replace them to change the file around a read (#294).
var (
	readWatched   = os.ReadFile
	statAfterRead = statFile
)

func statFile(path string) stamp {
	fi, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	s := metadataStamp(fi)
	s.ctime = ctime(fi)
	s.ino = inode(fi)
	return s
}

// metadataStamp is the portable fallback: size, modification time and mode
// bits identify ordinary saves and permission changes without OS-specific file
// identity (CFG-06, NFR-11, ADR 0013, #344). statFile adds the inode and the
// status-change time on the systems that have them.
func metadataStamp(fi os.FileInfo) stamp {
	return stamp{exists: true, size: fi.Size(), modTime: fi.ModTime(), mode: fi.Mode()}
}

// Watch reports changes of the file at path until ctx ends (CFG-06). It looks
// at the file every interval; that costs one stat call and no measurable CPU,
// and it works with every editor, including those that save by writing a new
// file and renaming it over the old one. After a change it waits until the
// file has stayed the same for settle, so a half-written file is not read;
// a read during which the stamp changed is dropped and read again.
// Saving without changing the contents is not reported.
//
// The first tick reads the file even when its stamp did not change: current was
// read before this call, so a save made in between is on disk under the stamp
// Watch records, and trusting that stamp alone would never read it. It settles
// first, like any change. The new contents are reported once, and only if they
// differ from current (CFG-06, CFG-07, ADR 0025, #294).
//
// After a failed read it reads the file again on every tick, even if the
// stamp stays the same, because some permission fixes (a directory's search
// bit) change no stamp field. A chmod, chown or ACL change on the file itself
// does change its stamp, so the watcher notices it on the next tick and
// reports the error once (CFG-06, ADR 0013, #344). The first successful read
// is reported even if the contents are unchanged, so the recovery shows in the
// log. A file that was already unreadable at startup (given as nil contents)
// failed its first read the same way, so it is retried too (CFG-06, CFG-07,
// ADR 0025, #120).
//
// A stamp change that leaves the contents as they are costs one read and is
// reported as nothing: saving without a change, a chmod that keeps the file
// readable, a chown and a hard link all end there. The stamp recorded is the
// one the read saw, so the next tick finds it unchanged and the file is not
// read again until something moves the stamp (CFG-06, ADR 0013, #344).
//
// current is the contents already in use (nil if there is no file).
func Watch(ctx context.Context, path string, current []byte, interval, settle time.Duration, out chan<- Change) {
	last := statFile(path)
	lastData := current
	lastRemoved := current == nil && !last.exists
	// A startup read that failed reports nil contents while os.Stat still
	// sees the file, and the error was logged at start, so Watch retries the
	// read without reporting it again, even when the fix changes no stamp
	// field (CFG-06, CFG-07, ADR 0025, #120).
	unreadable := current == nil && last.exists
	// current was read before this call, so a save made in between sits on
	// disk under the stamp last just took. The first tick reads the file
	// whether or not the stamp changed, and reports the new contents once if
	// they differ. A read dropped later keeps it pending the same way, so a
	// file that returns under the stamp last holds is still read
	// (CFG-06, CFG-07, ADR 0025, #294).
	mustRead := true
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := statFile(path)
		changed := now != last
		if !changed && !unreadable && !mustRead {
			continue
		}
		pending := mustRead
		mustRead = false
		// Wait until the editor is done. A pending read waits too, even with
		// an unchanged stamp: a save can be under way while it reads, and a
		// valid prefix of the file must not be loaded (#294). A retry of an
		// unreadable file that did not change needs no wait.
		if changed || pending {
			for {
				select {
				case <-ctx.Done():
					return
				case <-time.After(settle):
				}
				again := statFile(path)
				if again == now {
					break
				}
				now = again
			}
		}
		last = now

		var ch Change
		switch {
		case !now.exists:
			if lastRemoved {
				continue
			}
			lastRemoved, lastData, unreadable = true, nil, false
			ch = Change{Removed: true}
		default:
			data, err := readWatched(path)
			// A save that started after the last stat may have been read
			// half-written, and a prefix can be a valid configuration. A
			// changed stamp means so: drop the read, and read on the next
			// tick after settling, even if the stamp is back (CFG-06, #294).
			if err == nil && statAfterRead(path) != now {
				mustRead = true
				continue
			}
			if err != nil {
				if os.IsNotExist(err) {
					mustRead = true // gone again; read when it is back
					continue
				}
				if unreadable && !changed {
					continue // still unreadable; already reported
				}
				unreadable = true
				ch = Change{Err: err}
				break
			}
			if !lastRemoved && !unreadable && bytes.Equal(data, lastData) {
				continue
			}
			lastRemoved, lastData, unreadable = false, data, false
			ch = Change{Data: data}
		}
		select {
		case out <- ch:
		case <-ctx.Done():
			return
		}
	}
}
