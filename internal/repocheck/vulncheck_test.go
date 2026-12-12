package repocheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// commentFree drops whole-line '#' comments, so a commented-out Makefile
// recipe line or workflow line cannot satisfy a check (QA-11, ADR 0050).
func commentFree(text string) string {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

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
		if strings.HasSuffix(entry.Name(), ".yml") || strings.HasSuffix(entry.Name(), ".yaml") {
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
	// root module, with the caller's Go flags cleared, and a non-zero scanner
	// exit stays a failure.
	makefile := commentFree(files["Makefile"])
	_, target, ok := strings.Cut(makefile, "\nvulncheck:")
	if !ok {
		t.Fatal("missing vulncheck target")
	}
	if target, _, ok = strings.Cut(target, "\n\n"); !ok {
		t.Fatal("missing vulncheck recipe")
	}
	scanner := ""
	for _, line := range strings.Split(target, "\n") {
		if strings.Contains(line, "golang.org/x/vuln/cmd/govulncheck") {
			scanner = line
			break
		}
	}
	if scanner == "" {
		t.Fatal("the vulncheck recipe has no line running the scanner")
	}
	// Make's '-' prefix would turn the scanner's failure into success; it may
	// sit before or after the '@' silence prefix.
	body := strings.TrimPrefix(scanner, "\t")
	ignored := false
	for strings.HasPrefix(body, "@") || strings.HasPrefix(body, "-") {
		ignored = ignored || strings.HasPrefix(body, "-")
		body = body[1:]
	}
	if ignored {
		t.Error("the scanner recipe line must not start with '-': a non-zero scanner exit must fail the vulncheck target")
	}
	for _, want := range []string{"GOWORK=off", "GOFLAGS=", "go -C tools run golang.org/x/vuln/cmd/govulncheck", "-C ..", "./..."} {
		if !strings.Contains(scanner, want) {
			t.Errorf("the vulncheck recipe must run the scanner from the tools module (missing %q)", want)
		}
	}
	for _, swallow := range []string{"|| true", "|| :"} {
		if strings.Contains(scanner, swallow) {
			t.Errorf("the scanner recipe line must not contain %q: a non-zero scanner exit must fail the vulncheck target", swallow)
		}
	}

	// The tools module pins an exact scanner version as a direct requirement,
	// so Dependabot can open update pull requests for it.
	direct := regexp.MustCompile(`(?m)^[ \t]*(?:require )?golang\.org/x/vuln v(\d+)\.(\d+)\.(\d+)[ \t]*(// indirect)?$`)
	match := direct.FindStringSubmatch(string(readRepoFile(t, "tools", "go.mod")))
	if match == nil {
		t.Fatal("tools/go.mod must require golang.org/x/vuln at an exact vX.Y.Z version")
	}
	if match[4] != "" {
		t.Error("tools/go.mod must require golang.org/x/vuln as a direct requirement, not // indirect")
	}
	// go.sum carries the module and go.mod checksums for exactly that version,
	// so `go -C tools run` verifies them instead of the caller's caches.
	version := "v" + match[1] + "." + match[2] + "." + match[3]
	sum := string(readRepoFile(t, "tools", "go.sum"))
	for _, line := range []string{
		"golang.org/x/vuln " + version + " h1:",
		"golang.org/x/vuln " + version + "/go.mod h1:",
	} {
		if !regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(line)).MatchString(sum) {
			t.Errorf("tools/go.sum is missing the checksum line %q for the pinned version", line)
		}
	}
	tools := string(readRepoFile(t, "tools", "tools.go"))
	for _, want := range []string{"//go:build tools", `_ "golang.org/x/vuln/cmd/govulncheck"`} {
		if !strings.Contains(tools, want) {
			t.Errorf("tools/tools.go is missing %q", want)
		}
	}

	// CI keeps the required check and runs the same target as developers do.
	ci := commentFree(files[filepath.Join(".github", "workflows", "ci.yml")])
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
	if strings.Contains(job, "|| true") {
		t.Error("the vulncheck job must not swallow a make vulncheck failure with || true")
	}
	if regexp.MustCompile(`continue-on-error:\s*true`).MatchString(job) {
		t.Error("the vulncheck job must not use continue-on-error: true: a failed scan must fail the check")
	}

	// The weekly schedule runs the target even in weeks without changes.
	schedule := commentFree(files[filepath.Join(".github", "workflows", "vulncheck-schedule.yml")])
	for _, want := range []string{"schedule:", "cron:", "workflow_dispatch:", "contents: read", "make vulncheck"} {
		if !strings.Contains(schedule, want) {
			t.Errorf("vulncheck-schedule.yml is missing %q", want)
		}
	}
	if strings.Contains(schedule, "|| true") {
		t.Error("the scheduled make vulncheck run must not be swallowed with || true")
	}
	if regexp.MustCompile(`continue-on-error:\s*true`).MatchString(schedule) {
		t.Error("vulncheck-schedule.yml must not use continue-on-error: true: a failed scan must be visible")
	}

	// Dependabot watches the tools module as its own update stream.
	if !regexp.MustCompile(`(?s)package-ecosystem: gomod[^\n]*\n[ \t]*directory: /tools`).MatchString(string(readRepoFile(t, ".github", "dependabot.yml"))) {
		t.Error("dependabot.yml must keep a gomod entry for /tools")
	}
}
