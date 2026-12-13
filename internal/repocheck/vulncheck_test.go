package repocheck

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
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

// vulncheckRecipe returns the recipe lines of the Makefile's vulncheck target:
// the tab-indented lines directly below the target line, minus comment-only
// lines. The first line without a tab ends the recipe, so a scanner run placed
// under a different target cannot satisfy these checks (QA-11, ADR 0050).
func vulncheckRecipe(t *testing.T, makefile string) []string {
	t.Helper()
	lines := strings.Split(makefile, "\n")
	start := -1
	for i, line := range lines {
		if strings.HasPrefix(line, "vulncheck:") {
			start = i + 1
			break
		}
	}
	if start < 0 {
		t.Fatal("missing vulncheck target")
	}
	var recipe []string
	for _, line := range lines[start:] {
		if !strings.HasPrefix(line, "\t") {
			break
		}
		if body := strings.TrimSpace(line); !strings.HasPrefix(body, "#") {
			recipe = append(recipe, line)
		}
	}
	if len(recipe) == 0 {
		t.Fatal("missing vulncheck recipe")
	}
	return recipe
}

// jobBlock returns the body of the workflow job <name>: the lines after the
// "\n  <name>:\n" line, up to (not including) the next non-blank line
// indented by fewer than three spaces — the next job key, or a top-level key
// after jobs: — or the end of the file. A step moved into another job or
// section therefore cannot satisfy the checks (QA-01, ADR 0050). Call it
// with comment-free text (QA-11).
func jobBlock(t *testing.T, text, name string) string {
	t.Helper()
	_, job, ok := strings.Cut(text, "\n  "+name+":\n")
	if !ok {
		t.Fatal("missing " + name + " job")
	}
	lines := strings.Split(job, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "   ") {
			return strings.Join(lines[:i], "\n")
		}
	}
	return job
}

// checkNoGuardKeys fails the test if the block uses if: or continue-on-error:
// anywhere — on the job, on a step, as a step's first key ("- if:"), or with
// spaces before the colon, which YAML accepts — because a value could skip
// the scan or hide its failure. The ban is deliberately blanket: even a
// harmless "continue-on-error: false" fails, so no value needs judging. It
// matches plain keys at a line start, not quoted keys (QA-01, QA-05,
// ADR 0050).
func checkNoGuardKeys(t *testing.T, where, block string) {
	t.Helper()
	for _, key := range []string{"continue-on-error", "if"} {
		if regexp.MustCompile(`(?m)^[ \t]*(?:-[ \t]+)?` + key + `[ \t]*:`).MatchString(block) {
			t.Errorf("%s must not use %s: any value could let a failed scan stay invisible", where, key+":")
		}
	}
}

// checkMakeStep fails the test unless the block contains the line
// "run: make vulncheck" at a step key's indentation, as both workflows write
// it: "      - run: make vulncheck" or "        run: make vulncheck". The
// repository has no YAML parser, so the test requires that exact line: a
// deeper line (say, under the previous step's with:) is only an unknown
// input, and extra commands, "||", an echo or a block scalar fail loudly and
// must be changed back or the test updated deliberately (QA-01, QA-05,
// ADR 0050). Call it with comment-free text (QA-11).
func checkMakeStep(t *testing.T, where, block string) {
	t.Helper()
	for _, line := range strings.Split(block, "\n") {
		line = strings.TrimRight(line, " \t")
		if line == "      - run: make vulncheck" || line == "        run: make vulncheck" {
			return
		}
	}
	t.Errorf("%s must contain the step line %q exactly, at a step key's indentation", where, "run: make vulncheck")
}

// TestQA01_VulncheckUsesPinnedScanner keeps the vulnerability scanner pinned: no
// Makefile or workflow may run govulncheck with a version suffix (STD-32 forbids
// unpinned @latest), the scanner version comes from the nested tools module and
// stays visible to Dependabot, the Makefile recipe ignores saved and inherited
// Go settings, CI and the weekly schedule run the same target with nothing that
// could skip or soften a failure, and a non-zero scanner exit keeps failing the
// check (QA-01, QA-05, ADR 0050, #303).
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

	// The scanner must run from a recipe line of the vulncheck target itself.
	recipe := vulncheckRecipe(t, files["Makefile"])
	scanner := ""
	for _, line := range recipe {
		if strings.Contains(line, "golang.org/x/vuln/cmd/govulncheck") {
			scanner = line
			break
		}
	}
	if scanner == "" {
		t.Fatal("the vulncheck recipe has no line running the scanner")
	}
	// Make's '@', '+' and '-' prefixes may combine in any order; '-' would
	// turn the scanner's failure into success.
	body := strings.TrimPrefix(scanner, "\t")
	for strings.HasPrefix(body, "@") || strings.HasPrefix(body, "+") || strings.HasPrefix(body, "-") {
		if strings.HasPrefix(body, "-") {
			t.Error("the scanner recipe line must not start with '-': a non-zero scanner exit must fail the vulncheck target")
		}
		body = body[1:]
	}
	// Saved Go settings, a workspace and inherited GOFLAGS must not reach the
	// scan: GOENV=off ignores the user's `go env -w` configuration (including a
	// saved GOFLAGS), GOWORK=off ignores any workspace, and the non-empty
	// GOFLAGS overrides the caller's shell value.
	fields := strings.Fields(body)
	for _, want := range []string{"GOENV=off", "GOWORK=off", "GOFLAGS=-mod=readonly"} {
		if !slices.Contains(fields, want) {
			t.Errorf("the scanner recipe line must set %s: saved or inherited Go settings must not reach the scan", want)
		}
	}
	// The scanner itself runs from the tools module, over the root module.
	run := strings.Fields("go -C tools run golang.org/x/vuln/cmd/govulncheck -C .. ./...")
	inRecipe := false
	for i := 0; i+len(run) <= len(fields) && !inRecipe; i++ {
		inRecipe = slices.Equal(fields[i:i+len(run)], run)
	}
	if !inRecipe {
		t.Errorf("the scanner recipe line must run %q from the tools module over the root module", strings.Join(run, " "))
	}
	for _, line := range recipe {
		if strings.Contains(line, "||") {
			t.Errorf("the vulncheck recipe line %q must not contain \"||\": a non-zero scanner exit must fail the vulncheck target", strings.TrimSpace(line))
		}
	}
	for _, flag := range []string{"-format", "-json"} {
		if strings.Contains(scanner, flag) {
			t.Errorf("the scanner recipe line must not contain %q: the scanner must keep its default report", flag)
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

	// CI keeps the required check and runs the same target as developers do,
	// with nothing that could skip the job or soften a failure.
	ci := commentFree(files[filepath.Join(".github", "workflows", "ci.yml")])
	job := jobBlock(t, ci, "vulncheck")
	if !strings.Contains(job, "name: Vulnerability check\n") {
		t.Error("the required check must keep its name: Vulnerability check")
	}
	checkMakeStep(t, "the vulncheck job", job)
	checkNoGuardKeys(t, "the vulncheck job", job)

	// The weekly schedule runs the target even in weeks without changes.
	schedule := commentFree(files[filepath.Join(".github", "workflows", "vulncheck-schedule.yml")])
	for _, want := range []string{"schedule:", "cron:", "workflow_dispatch:", "contents: read"} {
		if !strings.Contains(schedule, want) {
			t.Errorf("vulncheck-schedule.yml is missing %q", want)
		}
	}
	schedJob := jobBlock(t, schedule, "vulncheck")
	checkMakeStep(t, "the scheduled vulncheck job", schedJob)
	checkNoGuardKeys(t, "the scheduled vulncheck job", schedJob)

	// Dependabot watches the tools module as its own update stream.
	if !regexp.MustCompile(`(?s)package-ecosystem: gomod[^\n]*\n[ \t]*directory: /tools`).MatchString(string(readRepoFile(t, ".github", "dependabot.yml"))) {
		t.Error("dependabot.yml must keep a gomod entry for /tools")
	}
}
