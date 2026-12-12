package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// MaxLogArchives is the highest numbered log file the rotating logger ever
// renames or removes (<log>.1 … <log>.100), whatever max_files is (LOG-07).
const MaxLogArchives = 100

// ValidateFilePath checks the enabled file output against the files used by
// this invocation before the logger can open or rotate it (LOG-06, LOG-07).
func (l Log) ValidateFilePath(configPath, statePath string) error {
	if l.File.Path == "" || !slices.Contains(l.Outputs, OutputFile) {
		return nil
	}
	logFile := identifyFile(l.File.Path)
	for _, protected := range []struct{ path, kind string }{
		{configPath, "configuration file"},
		{statePath, "saved state file"},
	} {
		if logFile.sameAs(identifyFile(protected.path)) {
			return &ValidationError{Path: configPath, Problems: []Problem{{
				Text: fmt.Sprintf("log.file.path: %q refers to Apptrol's %s (%q); choose a separate log file",
					l.File.Path, protected.kind, protected.path),
			}}}
		}
		if isLogArchive(l.File.Path, protected.path) {
			return &ValidationError{Path: configPath, Problems: []Problem{{
				Text: fmt.Sprintf("log.file.path: rotating %q would rename or remove Apptrol's %s (%q); choose a separate log file",
					l.File.Path, protected.kind, protected.path),
			}}}
		}
	}
	return nil
}

// isLogArchive reports whether rotation can rename or remove protected as one
// of the log's numbered files: the same folder, links resolved, and the name
// <log name>.<1…100>. Rotation renames and removes a link at such a name, not
// its target, so the last name is compared as it is written (LOG-07, #298).
func isLogArchive(logPath, protected string) bool {
	if protected == "" {
		return false
	}
	if !filepath.IsAbs(protected) {
		dir, err := os.Getwd()
		if err != nil {
			return false
		}
		protected = filepath.Join(dir, protected)
	}
	logDir, logName := filepath.Split(filepath.Clean(logPath))
	dir, name := filepath.Split(filepath.Clean(protected))
	n, ok := strings.CutPrefix(name, logName+".")
	if !ok {
		return false
	}
	i, err := strconv.Atoi(n)
	if err != nil || i < 1 || i > MaxLogArchives || strconv.Itoa(i) != n {
		return false
	}
	return filepath.Clean(resolveFilePath(logDir, 40)) == filepath.Clean(resolveFilePath(dir, 40))
}

type fileIdentity struct {
	path string
	info os.FileInfo
}

// A resolved name also catches collisions before the state file exists.
// File identity catches hard links and other names for the same existing file.
// For a file that does not exist yet only the names are compared, so a case
// variant on a case-insensitive mount (vfat, exFAT) is not caught.
func (f fileIdentity) sameAs(other fileIdentity) bool {
	return f.path != "" && f.path == other.path ||
		f.info != nil && other.info != nil && os.SameFile(f.info, other.info)
}

func identifyFile(path string) fileIdentity {
	if path == "" {
		return fileIdentity{}
	}
	info, _ := os.Stat(path)
	if !filepath.IsAbs(path) {
		dir, err := os.Getwd()
		if err != nil {
			return fileIdentity{info: info}
		}
		// Preserve any ".." after a symlink until the link is resolved.
		path = dir + string(filepath.Separator) + path
	}
	return fileIdentity{path: filepath.Clean(resolveFilePath(path, 40)), info: info}
}

// EvalSymlinks needs an existing target. For a missing file, follow a
// dangling link or resolve the parent so an alias still protects the path
// where the state file will be created. Bound manual link traversal as Linux
// does when opening a file. Other I/O errors are handled by the file users.
func resolveFilePath(path string, linksLeft int) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved
	}
	if !errors.Is(err, os.ErrNotExist) {
		return path
	}
	parent, name := filepath.Split(path)
	if name == "" {
		if len(path) <= len(filepath.VolumeName(path))+1 {
			return path
		}
		return resolveFilePath(path[:len(path)-1], linksLeft)
	}
	if target, err := os.Readlink(path); err == nil {
		if linksLeft == 0 {
			return path
		}
		if !filepath.IsAbs(target) {
			target = parent + target
		}
		return resolveFilePath(target, linksLeft-1)
	}
	return filepath.Join(resolveFilePath(parent, linksLeft), name)
}
