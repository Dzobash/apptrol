//go:build !linux

package config

import (
	"os"
	"time"
)

// ctime leaves the status-change time out of the stamp on other systems; the
// watcher compares size, modification time and mode instead (CFG-06, NFR-11,
// ADR 0013).
func ctime(os.FileInfo) time.Time {
	return time.Time{}
}
