package repocheck

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// fuzzTargets returns the Fuzz functions a package's test files define, so the
// discovery tests run against the repository's real, current targets (QA-08).
func fuzzTargets(t *testing.T, pkg string) []string {
	t.Helper()
	dir := filepath.Join(append([]string{"..", ".."}, filepath.FromSlash(pkg))...)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^func (Fuzz\w+)\(`)
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, match := range re.FindAllStringSubmatch(string(data), -1) {
			names = append(names, match[1])
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		t.Fatalf("no fuzz targets in %s; QA-08 requires them", pkg)
	}
	return names
}

// runFuzzScript copies the shipped script into root, puts a fake go that logs
// every invocation on PATH and runs the script once with that PATH (QA-16).
func runFuzzScript(t *testing.T, root, body string) (string, error) {
	t.Helper()
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FAKE_GO_LOG\"\n" + body
	if err := os.WriteFile(filepath.Join(root, "go"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fuzz-targets.sh"), readRepoFile(t, ".github", "scripts", "fuzz-targets.sh"), 0o600); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(root, "go.log")
	cmd := exec.Command("bash", filepath.Join(root, "fuzz-targets.sh"), "20s")
	cmd.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"), "FAKE_GO_LOG="+log)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("fuzz script: %w\n%s", err, out)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), nil
}

// TestQA08_FuzzDiscoveryFailClosed runs the Fuzz job's script against a fake go
// that fails a listing, lists an empty package, or lists and runs real targets.
// A listing error must fail the run; only a successful listing without fuzz
// functions may run nothing; a failing fuzz run must fail the job (QA-01,
// QA-08, QA-16, #302).
func TestQA08_FuzzDiscoveryFailClosed(t *testing.T) {
	const configPkg = "github.com/Dzobash/apptrol/internal/config"
	const controllerPkg = "github.com/Dzobash/apptrol/internal/controller"
	configTargets := fuzzTargets(t, "internal/config")
	controllerTargets := fuzzTargets(t, "internal/controller")
	listCases := ""
	for pkg, targets := range map[string][]string{configPkg: configTargets, controllerPkg: controllerTargets} {
		quoted := make([]string, len(targets))
		for i, name := range targets {
			quoted[i] = "'" + name + "'"
		}
		listCases += fmt.Sprintf("    %s) printf '%%s\\n' %s ;;\n", pkg, strings.Join(quoted, " "))
	}
	discoveryBody := fmt.Sprintf(`case $1 in
list) printf '%%s\n' '%s' '%s' ;;
test) case $2 in
-list) case $4 in
%sesac
exit 0 ;;
*) exit 0 ;;
esac ;;
esac
exit 0`, configPkg, controllerPkg, listCases)
	// The expected log: every package is listed, every target runs once.
	var want []string
	want = append(want, "list ./...")
	for _, pkg := range []string{configPkg, controllerPkg} {
		want = append(want, "test -list ^Fuzz "+pkg)
		for _, name := range map[string][]string{configPkg: configTargets, controllerPkg: controllerTargets}[pkg] {
			want = append(want, fmt.Sprintf("test -run ^$ -fuzz ^%s$ -fuzztime 20s %s", name, pkg))
		}
	}
	fuzzRunFails := strings.Replace(discoveryBody, "*) exit 0 ;;\nesac ;;\nesac", "*) exit 1 ;;\nesac ;;\nesac", 1)
	for _, tc := range []struct {
		name     string
		body     string
		wantFail bool
		wantLog  []string
	}{
		{name: "package listing fails", body: "case $1 in\nlist) echo 'go: no Go files' >&2; exit 1 ;;\n*) exit 0 ;;\nesac", wantFail: true},
		{name: "empty package listing fails", body: "case $1 in\nlist) exit 0 ;;\n*) exit 0 ;;\nesac", wantFail: true},
		{name: "test listing fails", body: "case $1 in\nlist) printf '%s\\n' '" + configPkg + "' ;;\ntest) case $2 in\n-list) echo 'build failed' >&2; exit 1 ;;\n*) exit 0 ;;\nesac ;;\nesac", wantFail: true},
		{name: "later package's test listing fails", body: "case $1 in\nlist) printf '%s\\n' '" + configPkg + "' '" + controllerPkg + "' ;;\ntest) case $2 in\n-list) case $4 in\n" + configPkg + ") printf '%s\\n' " + quoted(configTargets) + " ;;\n*) exit 1 ;;\nesac ;;\n*) exit 0 ;;\nesac ;;\nesac", wantFail: true},
		{name: "empty package runs nothing", body: "case $1 in\nlist) printf '%s\\n' '" + configPkg + "' ;;\ntest) case $2 in\n-list) printf '?   %s [no test files]\\n' \"$4\"; exit 0 ;;\n*) echo 'unexpected fuzz run' >&2; exit 1 ;;\nesac ;;\nesac", wantLog: []string{"list ./...", "test -list ^Fuzz " + configPkg}},
		{name: "targets are discovered and run", body: discoveryBody, wantLog: want},
		{name: "failing fuzz run fails", body: fuzzRunFails, wantFail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			log, err := runFuzzScript(t, root, tc.body)
			if tc.wantFail {
				if err == nil {
					t.Fatalf("must fail; go log:\n%s", log)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Split(strings.TrimRight(log, "\n"), "\n"); !equalStrings(got, tc.wantLog) {
				t.Fatalf("go log:\n%s\nwant:\n%s", log, strings.Join(tc.wantLog, "\n"))
			}
		})
	}
}

func quoted(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "'" + name + "'"
	}
	return strings.Join(quoted, " ")
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestQA08_FuzzWorkflowShape keeps the Fuzz job on the fail-closed script: no
// shell substitution that hides a failed package listing and no `|| true` that
// hides a failed test listing (QA-01, QA-08, QA-16, #302). Required check
// names stay exactly as CONTRIBUTING.md lists them.
func TestQA08_FuzzWorkflowShape(t *testing.T) {
	workflow := string(readRepoFile(t, ".github", "workflows", "ci.yml"))
	_, fuzz, ok := strings.Cut(workflow, "\n  fuzz:\n")
	if !ok {
		t.Fatal("missing fuzz job")
	}
	fuzz, _, _ = strings.Cut(fuzz, "\n  vulncheck:\n")
	if !strings.Contains(fuzz, "name: Fuzz\n") {
		t.Error("the required check must keep its name: Fuzz")
	}
	if !strings.Contains(fuzz, "run: bash .github/scripts/fuzz-targets.sh 20s") {
		t.Error("the fuzz step must run the fail-closed script")
	}
	if strings.Contains(fuzz, "|| true") || strings.Contains(fuzz, "$(go list ./...)") {
		t.Error("the fuzz step must not hide a failed listing")
	}
	_, systemd, ok := strings.Cut(workflow, "\n  systemd:\n")
	if !ok {
		t.Fatal("missing systemd job")
	}
	if !strings.Contains(systemd, "name: Systemd in containers\n") {
		t.Error("the required check must keep its name: Systemd in containers")
	}
	for _, stale := range []string{"Advisory", "advisory"} {
		if strings.Contains(systemd, stale) {
			t.Errorf("the systemd job is required since #172; the comment must not call it %q", stale)
		}
	}
	if !strings.Contains(workflow, "# Required since the per-distro evidence gate in #172 was met (QA-16, ADR 0034).") {
		t.Error("the systemd job's comment must state that it is required (#172)")
	}
}
