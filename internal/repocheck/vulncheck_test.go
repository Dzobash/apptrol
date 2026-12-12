package repocheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestQA01_VulncheckUsesPinnedScanner keeps the vulnerability scanner pinned: no
// Makefile or workflow may run govulncheck with a version suffix (STD-32 forbids
// unpinned @latest), the scanner version comes from the nested tools module and
// stays visible to Dependabot, CI and the weekly schedule run the same target,
// and a non-zero scanner exit keeps failing the check (QA-01, QA-05, ADR 0050,
// #303).
func TestQA01_VulncheckUsesPinnedScanner(t *testing.T) {
	// The version is selected by the tools module alone; no file may name one.
	files := map[string]string{"Makefile": string(readRepoFile(t, "Makefile"))}
	entries, err := os.ReadDir(filepath.Join("..", "..", ".github", "workflows"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".yml") {
			files[filepath.Join(".github", "workflows", entry.Name())] =
				string(readRepoFile(t, ".github", "workflows", entry.Name()))
		}
	}
	versioned := regexp.MustCompile(`govulncheck@\S+`)
	for name, text := range files {
		if suffix := versioned.FindString(text); suffix != "" {
			t.Errorf("%s runs %s: only the tools module may select the scanner version (STD-32)", name, suffix)
		}
	}

	// The Makefile target runs the scanner from the tools module, over the
	// root module, and a non-zero exit stays a failure.
	makefile := files["Makefile"]
	_, target, ok := strings.Cut(makefile, "\nvulncheck:")
	if !ok {
		t.Fatal("missing vulncheck target")
	}
	if target, _, ok = strings.Cut(target, "\n\n"); !ok {
		t.Fatal("missing vulncheck recipe")
	}
	for _, want := range []string{"go -C tools run", "golang.org/x/vuln/cmd/govulncheck", "-C .."} {
		if !strings.Contains(target, want) {
			t.Errorf("the vulncheck recipe must run the scanner from the tools module (missing %q)", want)
		}
	}
	if strings.Contains(target, "|| true") {
		t.Error("a non-zero scanner exit must fail the vulncheck target")
	}

	// The tools module pins an exact scanner version as a direct requirement,
	// so Dependabot can open update pull requests for it.
	direct := regexp.MustCompile(`(?m)^[ \t]*(?:require )?golang\.org/x/vuln v(\d+)\.(\d+)\.(\d+)[ \t]*(// indirect)?$`)
	match := direct.FindStringSubmatch(string(readRepoFile(t, "tools", "go.mod")))
	if match == nil || match[4] != "" {
		t.Error("tools/go.mod must require golang.org/x/vuln at an exact vX.Y.Z version as a direct requirement")
	}
	tools := string(readRepoFile(t, "tools", "tools.go"))
	for _, want := range []string{"//go:build tools", `_ "golang.org/x/vuln/cmd/govulncheck"`} {
		if !strings.Contains(tools, want) {
			t.Errorf("tools/tools.go is missing %q", want)
		}
	}

	// CI keeps the required check and runs the same target as developers do.
	ci := string(readRepoFile(t, ".github", "workflows", "ci.yml"))
	_, job, ok := strings.Cut(ci, "\n  vulncheck:\n")
	if !ok {
		t.Fatal("missing vulncheck job")
	}
	job, _, _ = strings.Cut(job, "\n  build:\n")
	if !strings.Contains(job, "name: Vulnerability check\n") {
		t.Error("the required check must keep its name: Vulnerability check")
	}
	if !strings.Contains(job, "run: make vulncheck") {
		t.Error("the vulncheck job must run make vulncheck")
	}

	// The weekly schedule runs the target even in weeks without changes.
	schedule := string(readRepoFile(t, ".github", "workflows", "vulncheck-schedule.yml"))
	for _, want := range []string{"schedule:", "cron:", "workflow_dispatch:", "contents: read", "make vulncheck"} {
		if !strings.Contains(schedule, want) {
			t.Errorf("vulncheck-schedule.yml is missing %q", want)
		}
	}

	// Dependabot watches the tools module as its own update stream.
	if !regexp.MustCompile(`(?s)package-ecosystem: gomod[^\n]*\n[ \t]*directory: /tools`).MatchString(string(readRepoFile(t, ".github", "dependabot.yml"))) {
		t.Error("dependabot.yml must keep a gomod entry for /tools")
	}
}
