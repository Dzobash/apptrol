package config

import (
	"os"
	"syscall"
	"time"
)

// ctime returns the file's status-change time. The kernel updates it on every
// chmod, chown and hard link, and on every ACL change, even one that leaves the
// mode bits as they are, so it catches the changes size, modification time,
// inode and mode bits all miss (CFG-06, NFR-11, ADR 0013, #344).
func ctime(fi os.FileInfo) time.Time {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return time.Unix(st.Ctim.Unix()) // Sec and Nsec are int32 on 32-bit systems
	}
	return time.Time{}
}
