package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func goreleaserPin(t *testing.T, makefile string) string {
	t.Helper()
	pins := regexp.MustCompile(`(?m)^override GORELEASER_VERSION := (v[0-9]+\.[0-9]+\.[0-9]+)$`).FindAllStringSubmatch(makefile, -1)
	if len(pins) != 1 {
		t.Fatal("Makefile must declare one exact stable GORELEASER_VERSION")
	}
	return pins[0][1]
}

// TestQA01_GoReleaserPinsMatch keeps the release workflow and the developer
// targets on the exact GoReleaser version exercised by Packaging (QA-01, ADR 0013).
func TestQA01_GoReleaserPinsMatch(t *testing.T) {
	makefile := commentFree(string(readRepoFile(t, "Makefile")))
	want := goreleaserPin(t, makefile)
	for _, target := range []string{"snapshot", "release-check"} {
		if !strings.Contains(makefile, "\n"+target+": check-goreleaser-version ## ") {
			t.Errorf("%s must depend on check-goreleaser-version", target)
		}
	}

	// Require the version on the action's own with: block in the expected job.
	// A version elsewhere in the workflow cannot satisfy the guard (NFR-05, ADR 0013).
	actionPin := regexp.MustCompile(`(?m)^(?:      - uses:|        uses:) goreleaser/goreleaser-action@\S+\n` +
		`        with:\n          distribution: goreleaser\n          version: (\S+)$`)
	for _, workflow := range []struct{ file, job string }{
		{"ci.yml", "packaging"},
		{"release.yml", "release"},
	} {
		data := commentFree(string(readRepoFile(t, ".github", "workflows", workflow.file)))
		pins := actionPin.FindAllStringSubmatch(jobBlock(t, data, workflow.job), -1)
		if len(pins) != 1 {
			t.Errorf("%s job %s must have one GoReleaser action with an explicit version", workflow.file, workflow.job)
			continue
		}
		if got := pins[0][1]; got != want {
			t.Errorf("%s job %s pins %s, Makefile requires %s", workflow.file, workflow.job, got, want)
		}
	}
}

// TestQA01_CheckGoReleaserVersion checks the real Make prerequisite with an
// isolated PATH so a developer's GoReleaser cannot affect the test (QA-01, ADR 0013).
func TestQA01_CheckGoReleaserVersion(t *testing.T) {
	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Fatal(err)
	}
	awkPath, err := exec.LookPath("awk")
	if err != nil {
		t.Fatal(err)
	}
	pin := goreleaserPin(t, commentFree(string(readRepoFile(t, "Makefile"))))
	// banner is what `goreleaser --version` really prints: ASCII art first,
	// then fields padded with spaces, so the parser must pick the GitVersion
	// line out of it (QA-01, ADR 0013).
	banner := "  ____       ____      _\n / ___| ___ |  _ \\ ___| | ___  __ _ ___  ___ _ __\n" +
		"goreleaser: Release engineering, simplified.\nhttps://goreleaser.com\n\n" +
		"GitVersion:    " + pin + "\nGitCommit:     unknown\nGitTreeState:  unknown\n" +
		"BuildDate:     unknown\nGoVersion:     go1.27.5\nPlatform:      linux/amd64\n"
	for _, tc := range []struct {
		name    string
		version string
		output  string // the whole --version output, when not just the GitVersion line
		wantErr string
	}{
		{name: "go install reports module tag", version: pin},
		{name: "real output with banner and padded fields", version: pin, output: banner},
		{name: "official release reports version without v", version: strings.TrimPrefix(pin, "v")},
		{name: "stale", version: "v0.0.0", wantErr: "Found: v0.0.0"},
		{name: "prerelease", version: pin + "-rc.1", wantErr: "Found: " + pin + "-rc.1"},
		{name: "missing", wantErr: "Found: goreleaser not found on PATH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if err := os.Symlink(awkPath, filepath.Join(bin, "awk")); err != nil {
				t.Fatal(err)
			}
			if tc.version != "" {
				fake := "#!/bin/sh\n[ \"$*\" = --version ] || exit 1\nprintf 'GitVersion:\\t%s\\n' '" + tc.version + "'\n"
				if tc.output != "" {
					// printf is a shell builtin: PATH holds only awk here.
					fake = "#!/bin/sh\n[ \"$*\" = --version ] || exit 1\nprintf '%s' '" + tc.output + "'\n"
				}
				if err := os.WriteFile(filepath.Join(bin, "goreleaser"), []byte(fake), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(makePath, "check-goreleaser-version")
			cmd.Dir = filepath.Join("..", "..")
			cmd.Env = []string{"PATH=" + bin}
			out, err := cmd.CombinedOutput()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("matching GoReleaser refused: %v\n%s", err, out)
				}
				return
			}
			if err == nil {
				t.Fatalf("version check passed unexpectedly:\n%s", out)
			}
			for _, want := range []string{
				tc.wantErr, "GoReleaser required: " + pin,
				"go install github.com/goreleaser/goreleaser/v2@" + pin,
				"docs/releasing.md#trying-it-locally-first",
			} {
				if !strings.Contains(string(out), want) {
					t.Errorf("missing %q in:\n%s", want, out)
				}
			}
		})
	}
}
