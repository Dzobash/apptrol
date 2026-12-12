package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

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
	}
	return nil
}

type fileIdentity struct {
	path string
	info os.FileInfo
}

// A resolved name also catches collisions before the state file exists.
// File identity catches hard links and other names for the same existing file.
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
