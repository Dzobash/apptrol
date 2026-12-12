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

// isLogArchive reports whether rotation can rename or remove protected, or a
// folder or link on its way, as one of the log's numbered files
// <log name>.<1…100> (LOG-07, #298). Rotation acts on such a name itself, so a
// link counts at its own name and, through its target, at every name the
// target passes too. Both paths are walked as the kernel opens them.
func isLogArchive(logPath, protected string) bool {
	if protected == "" {
		return false
	}
	logPath, err := absolutePath(logPath)
	if err != nil {
		return false
	}
	if protected, err = absolutePath(protected); err != nil {
		return false
	}
	cut := strings.LastIndexFunc(logPath, isSeparator) + 1
	logName := logPath[cut:]
	if logName == "" || logName == "." || logName == ".." {
		return false
	}
	logDir := walkPath(logPath[:cut], nil)
	found := false
	walkPath(protected, func(dir, name string) {
		found = found || dir == logDir && isArchiveName(name, logName)
	})
	return found
}

// isArchiveName reports whether name is one rotation writes or removes:
// <log name>.<N>, N 1…100 with no leading zero.
func isArchiveName(name, logName string) bool {
	n, ok := strings.CutPrefix(name, logName+".")
	if !ok {
		return false
	}
	i, err := strconv.Atoi(n)
	return err == nil && i >= 1 && i <= MaxLogArchives && strconv.Itoa(i) == n
}

// absolutePath keeps a relative path as written after the working folder, so
// a ".." after a link is still taken after the link is followed.
func absolutePath(path string) (string, error) {
	if filepath.IsAbs(path) {
		return path, nil
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return dir + string(filepath.Separator) + path, nil
}

// walkPath follows an absolute path name by name as the kernel does when it
// opens it: each link is replaced by its target, and ".." leaves the real
// folder reached so far. visit, if set, sees every name passed with the real
// folder holding it. Missing names are kept as written. It returns the
// resolved path, following at most 40 links as Linux does.
func walkPath(path string, visit func(dir, name string)) string {
	vol := filepath.VolumeName(path)
	dir := vol + string(filepath.Separator)
	names := strings.FieldsFunc(path[len(vol):], isSeparator)
	for linksLeft := 40; len(names) > 0; {
		name := names[0]
		names = names[1:]
		switch name {
		case ".":
			continue
		case "..":
			dir = filepath.Dir(dir)
			continue
		}
		if visit != nil {
			visit(dir, name)
		}
		next := filepath.Join(dir, name)
		if target, err := os.Readlink(next); err == nil && linksLeft > 0 {
			linksLeft--
			if filepath.IsAbs(target) {
				vol := filepath.VolumeName(target)
				dir, target = vol+string(filepath.Separator), target[len(vol):]
			}
			names = append(strings.FieldsFunc(target, isSeparator), names...)
			continue
		}
		dir = next
	}
	return dir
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

// isSeparator accepts '/' everywhere and the platform's own separator.
func isSeparator(r rune) bool {
	return r == '/' || r == filepath.Separator
}
