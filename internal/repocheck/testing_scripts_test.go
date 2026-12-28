package repocheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The two testing scripts are part of the manual test cases (ADR 0031), and
// they act on the tester's own session: the real config, the real systemd,
// the real PipeWire. These tests never touch any of that: every script runs
// against a private HOME, private XDG_* dirs and stub binaries on the PATH,
// inside t.TempDir() (#226, QA-16-style isolation: a stub PATH means the real
// systemctl, pactl, mpv and journalctl are never reached).
const toneA = "apptrol-test-a"
const toneB = "apptrol-test-b"

// scriptEnv is that private desktop: the temp directories the scripts write
// to, the files the stubs answer from, and the stubs themselves.
type scriptEnv struct {
	root          string
	home          string
	bin           string // the stub PATH
	core          string // symlinks to the host's core utilities, nothing else
	toneDir       string // $XDG_RUNTIME_DIR/apptrol-test
	fifo          string // keeps the stub tones alive without burning CPU
	config        string // the tester's config.toml
	state         string // the tester's state.json
	mpvLog        string // one "pid args" line per stub mpv call
	pactlLog      string
	systemctlLog  string
	unitFile      string
	serviceStatus string
	statusText    string
	journalFile   string
	sinkInputs    string
	lintianFile   string
	metainfo      string
	docDir        string
	overrides     map[string]string
	procs         []*exec.Cmd
}

// stubPS reads /proc like the real ps, but names a script after itself: a
// script's interpreter would show as sh, so a token named mpv counts as the
// real ps's mpv. That is exactly what apply-fixture's is_our_mpv double-check
// looks at (comm and command line, never a bare pidfile number).
const stubPS = `#!/bin/sh
set -eu
[ "$1" = -p ] && [ "$3" = -o ] || exit 1
pid=$2
cmdline=$(tr '\0' ' ' </proc/"$pid"/cmdline) || exit 1
case $4 in
comm=)
	for token in $cmdline; do
		case $token in
		*/mpv) printf 'mpv\n'; exit 0 ;;
		esac
	done
	first=${cmdline%% *}
	printf '%s\n' "${first##*/}"
	;;
args=) printf '%s\n' "$cmdline" ;;
esac
`

// stubMPV records how it was called ("pid args"), stays alive blocked on a
// FIFO nobody ever writes, and can be told to die at once, to test a tone
// that fails to come up.
const stubMPV = `#!/bin/sh
printf '%s %s\n' "$$" "$*" >>"${APPTROL_TEST_MPV_LOG:?}"
if [ "${APPTROL_TEST_TONE_B_FAIL:-0}" = 1 ]; then
	case " $* " in
	*" --audio-client-name=apptrol-test-b "*) exit 1 ;;
	esac
fi
exec 3<"${APPTROL_TEST_MPV_FIFO:?}"
`

// stubInnocent is a process that is neither mpv nor a tone: a pidfile holding
// its PID must never get it killed (the recycled-PID case).
const stubInnocent = `#!/bin/sh
exec 3<"${APPTROL_TEST_MPV_FIFO:?}"
`

// stubSleep does not really wait: the stub tones come up at once, so only a
// tiny host delay is needed to keep apply-fixture's start-retry loop polite.
const stubSleep = `#!/bin/sh
for s in /bin/sleep /usr/bin/sleep; do
	[ -x "$s" ] && exec "$s" 0.05
done
exit 0
`

const stubSetsid = `#!/bin/sh
exec "$@"
`

// stubPactl records what was asked of the real PipeWire and answers from
// fixed data, so no virtual microphone is ever really created. The four
// APPTROL_TEST_*_ANSWER overrides let the assertion tests feed wrong,
// malformed or missing evidence for exactly one question, and
// APPTROL_TEST_PACTL_FAIL makes one subcommand fail like a PipeWire that
// is gone; without them the defaults answer as before.
const stubPactl = `#!/bin/sh
set -eu
printf 'pactl %s\n' "$*" >>"${APPTROL_TEST_PACTL_LOG:?}"
if [ "${APPTROL_TEST_PACTL_FAIL:-}" = "$1" ]; then exit 1; fi
case $1 in
load-module)
	case $* in
	*module-null-sink*) echo 41 ;;
	*) echo 42 ;;
	esac
	;;
get-sink-volume)
	if [ -n "${APPTROL_TEST_SINK_VOLUME_ANSWER:-}" ]; then printf '%s' "$APPTROL_TEST_SINK_VOLUME_ANSWER"; else printf 'Volume: front-left: 65536 / 100%%\n        balance 0.00\n'; fi
	;;
get-sink-mute)
	if [ -n "${APPTROL_TEST_SINK_MUTE_ANSWER:-}" ]; then printf '%s' "$APPTROL_TEST_SINK_MUTE_ANSWER"; else echo "Mute: no"; fi
	;;
get-source-volume)
	if [ -n "${APPTROL_TEST_SOURCE_VOLUME_ANSWER:-}" ]; then printf '%s' "$APPTROL_TEST_SOURCE_VOLUME_ANSWER"; else echo "Volume: mono: 32768 / 50%"; fi
	;;
get-source-mute)
	if [ -n "${APPTROL_TEST_SOURCE_MUTE_ANSWER:-}" ]; then printf '%s' "$APPTROL_TEST_SOURCE_MUTE_ANSWER"; else echo "Mute: yes"; fi
	;;
get-default-sink) echo "apptrol-test-mic-sink" ;;
get-default-source) echo "apptrol-test-mic" ;;
list)
	if [ "$2" = sink-inputs ]; then cat "${APPTROL_TEST_SINK_INPUTS:?}"; fi
	;;
esac
`

// stubSystemctl records stop and start, and answers cat, status and show from
// the test's files, so nothing ever reaches the real systemd.
// APPTROL_TEST_SYSTEMCTL_FAIL makes the two status questions fail, to test
// what check reports when systemd cannot show the service at all.
const stubSystemctl = `#!/bin/sh
set -eu
printf 'systemctl %s\n' "$*" >>"${APPTROL_TEST_SYSTEMCTL_LOG:?}"
if [ "${APPTROL_TEST_SYSTEMCTL_FAIL:-0}" = 1 ]; then
	case "$*" in
	'--user show -p StatusText --value apptrol' | '--user status apptrol') exit 1 ;;
	esac
fi
case "$*" in
'--user stop apptrol' | '--user start apptrol') exit 0 ;;
'--user cat apptrol') cat "${APPTROL_TEST_UNIT_FILE:?}" ;;
'--user status apptrol') cat "${APPTROL_TEST_SERVICE_STATUS:?}" ;;
'--user show -p StatusText --value apptrol') cat "${APPTROL_TEST_STATUS_TEXT:?}" ;;
esac
`

// stubJournalctl gives mark a fixed cursor and check the window the test
// wrote, so no journal of the tester's own session is ever read.
const stubJournalctl = `#!/bin/sh
set -eu
case " $* " in
*--show-cursor*)
	echo 'one journal line'
	echo "-- cursor: ${APPTROL_TEST_CURSOR:-test-cursor-1}"
	;;
*--after-cursor*)
	if [ "${APPTROL_TEST_JOURNAL_FAIL:-0}" = 1 ]; then exit 1; fi
	cat "${APPTROL_TEST_JOURNAL_FILE:?}"
	;;
esac
`

// stubApptrol is the installed candidate: the version its Status line
// claims, the list words the release-helper relies on, and a check that can
// be made to fail. The refusal of an unknown word is the message the tests
// look for, unless the test overrides it.
const stubApptrol = `#!/bin/sh
set -eu
case "$*" in
--version)
	echo "apptrol v9.9.9-test (commit 0123456, built 2026-12-15, go test linux/amd64)"
	;;
check)
	if [ "${APPTROL_TEST_CHECK_FAIL:-0}" = 1 ]; then exit 1; fi
	;;
list | 'list outputs' | 'list inputs' | 'list playing')
	echo "(nothing to list)"
	;;
'list output')
	echo "${APPTROL_TEST_LIST_MSG:-apptrol: unknown word \"output\" after \"list\" (apps, outputs, inputs or playing)}" >&2
	exit 2
	;;
*)
	echo "apptrol: unexpected call: $*" >&2
	exit 2
	;;
esac
`

// stubLintian checks that the two CI-suppressed tags are passed and prints
// APPTROL_TEST_LINTIAN_FILE. By default it exits 0 even with tags, matching
// modern lintian --info --display-info without --fail-on.
const stubLintian = `#!/bin/sh
case " $* " in
*" --suppress-tags no-changelog,statically-linked-binary "*) ;;
*)
	echo "stubLintian: missing --suppress-tags no-changelog,statically-linked-binary: $*" >&2
	exit 2
	;;
esac
if [ -s "${APPTROL_TEST_LINTIAN_FILE:-/dev/null}" ]; then
	cat "${APPTROL_TEST_LINTIAN_FILE}"
	exit "${APPTROL_TEST_LINTIAN_EXIT:-0}"
fi
exit 0
`

func newScriptEnv(t *testing.T) *scriptEnv {
	t.Helper()
	root := t.TempDir()
	e := &scriptEnv{
		root:      root,
		home:      filepath.Join(root, "home"),
		bin:       filepath.Join(root, "bin"),
		toneDir:   filepath.Join(root, "run", "apptrol-test"),
		fifo:      filepath.Join(root, "alive.fifo"),
		config:    filepath.Join(root, "config", "apptrol", "config.toml"),
		state:     filepath.Join(root, "state", "apptrol", "state.json"),
		mpvLog:    filepath.Join(root, "mpv.log"),
		pactlLog:  filepath.Join(root, "pactl.log"),
		overrides: map[string]string{},
	}
	e.systemctlLog = filepath.Join(root, "systemctl.log")
	e.unitFile = filepath.Join(root, "apptrol.service")
	e.serviceStatus = filepath.Join(root, "service-status.txt")
	e.statusText = filepath.Join(root, "status-text.txt")
	e.journalFile = filepath.Join(root, "journal.log")
	e.sinkInputs = filepath.Join(root, "sink-inputs.txt")
	e.lintianFile = filepath.Join(root, "lintian.txt")
	e.metainfo = filepath.Join(root, "apptrol.metainfo.xml")
	e.docDir = filepath.Join(root, "doc", "apptrol")
	for _, dir := range []string{e.home, e.bin, filepath.Dir(e.config), filepath.Dir(e.state), e.docDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(e.fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// The stub PATH falls through to nothing else: it holds the stubs and one
	// directory of symlinks to the host's core utilities (cat, grep, ...), so
	// the real mpv, pactl, systemctl and journalctl of the tester's machine
	// are never reached — not even when a test removes a stub.
	core := filepath.Join(root, "core")
	if err := os.MkdirAll(core, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"awk", "basename", "cat", "cp", "dirname", "grep", "head", "mkdir", "mktemp", "mv", "rm", "sed", "tac", "tail", "touch", "tr"} {
		if path, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(path, filepath.Join(core, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.core = core

	for name, body := range map[string]string{
		"mpv":        stubMPV,
		"innocent":   stubInnocent,
		"ps":         stubPS,
		"sleep":      stubSleep,
		"setsid":     stubSetsid,
		"pactl":      stubPactl,
		"systemctl":  stubSystemctl,
		"journalctl": stubJournalctl,
		"apptrol":    stubApptrol,
		"lintian":    stubLintian,
	} {
		e.write(t, filepath.Join(e.bin, name), body, 0o755)
	}

	// The service and the AppStream data come from the repository's own files,
	// so the pre-flight is checked against the same unit and summary that
	// packaging's tests keep consistent (#99, SVC-13).
	e.write(t, e.unitFile, string(readRepoFile(t, "packaging", "systemd", "apptrol.service")), 0o644)
	e.write(t, e.metainfo, string(readRepoFile(t, "packaging", "appstream", "io.github.dzobash.apptrol.metainfo.xml")), 0o644)
	e.write(t, e.serviceStatus, "apptrol.service - Apptrol: control each app's volume with a hardware MIDI controller\n"+
		"     Loaded: loaded (/usr/lib/systemd/user/apptrol.service; enabled)\n"+
		"     Active: active (running) since 2026-12-15 10:00:00\n"+
		"   Main PID: 4242 (apptrol)\n"+
		"      Status: \"v9.9.9-test · 2 apps, 1 input, 1 controller\"\n", 0o644)
	e.write(t, e.statusText, "v9.9.9-test · 2 apps, 1 input, 1 controller\n", 0o644)
	e.write(t, e.journalFile, "2026-12-15T10:00:00Z apptrol[4242]: Apptrol starting service.version=v9.9.9-test\n"+
		"2026-12-15T10:00:01Z apptrol[4242]: slider moved\n", 0o644)
	e.write(t, e.sinkInputs, "Sink Input #97\n"+
		"\tDriver: PipeWire\n"+
		"\tVolume: front-left: 65536 / 100%\n"+
		"\tMute: no\n"+
		"\tCorked: no\n"+
		"\tapplication.name = \"apptrol-test-a\"\n"+
		"\n"+
		"Sink Input #98\n"+
		"\tDriver: PipeWire\n"+
		"\tVolume: front-left: 32768 / 50%\n"+
		"\tMute: yes\n"+
		"\tCorked: yes\n"+
		"\tapplication.name = \"personal-player\"\n", 0o644)
	e.write(t, e.lintianFile, "", 0o644)
	e.write(t, filepath.Join(e.docDir, "copyright"),
		"Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/\n"+
			"Upstream-Name: apptrol\n"+
			"\n"+
			"Files: *\n"+
			"Copyright: 2026 the Apptrol owners\n"+
			"License: MIT\n"+
			" Permission is hereby granted, free of charge.\n", 0o644)
	e.write(t, filepath.Join(e.docDir, "THIRD_PARTY_LICENSES"), "License: MIT\nGo's own license text follows.\n", 0o644)
	t.Cleanup(e.cleanup)
	return e
}

func (e *scriptEnv) write(t *testing.T, path, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
}

func (e *scriptEnv) read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		t.Fatal(err)
	}
	return string(data)
}

func (e *scriptEnv) set(key, value string) { e.overrides[key] = value }

func (e *scriptEnv) env() []string {
	env := []string{
		"PATH=" + e.bin + ":" + e.core,
		"HOME=" + e.home,
		"XDG_CONFIG_HOME=" + filepath.Join(e.root, "config"),
		"XDG_STATE_HOME=" + filepath.Join(e.root, "state"),
		"XDG_RUNTIME_DIR=" + filepath.Join(e.root, "run"),
		"APPTROL_TEST_MPV_LOG=" + e.mpvLog,
		"APPTROL_TEST_MPV_FIFO=" + e.fifo,
		"APPTROL_TEST_PACTL_LOG=" + e.pactlLog,
		"APPTROL_TEST_SYSTEMCTL_LOG=" + e.systemctlLog,
		"APPTROL_TEST_UNIT_FILE=" + e.unitFile,
		"APPTROL_TEST_SERVICE_STATUS=" + e.serviceStatus,
		"APPTROL_TEST_STATUS_TEXT=" + e.statusText,
		"APPTROL_TEST_JOURNAL_FILE=" + e.journalFile,
		"APPTROL_TEST_SINK_INPUTS=" + e.sinkInputs,
		"APPTROL_TEST_LINTIAN_FILE=" + e.lintianFile,
		"APPTROL_METAINFO_PATH=" + e.metainfo,
		"APPTROL_DOC_DIR=" + e.docDir,
	}
	for key, value := range e.overrides {
		env = append(env, key+"="+value)
	}
	return env
}

// run runs one of the two scripts through bash and returns everything it
// printed plus its exit status, like a tester quoting a run would see.
func (e *scriptEnv) run(t *testing.T, name string, args ...string) (string, int) {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{filepath.Join(repo, "docs", "testing", name)}, args...)...)
	cmd.Env = e.env()
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return string(out), exit.ExitCode()
}

// spawn starts a stub binary directly, as a process the scripts did not
// start, and that must stay under the test's control.
func (e *scriptEnv) spawn(t *testing.T, name string, args ...string) int {
	t.Helper()
	cmd := exec.Command(filepath.Join(e.bin, name), args...)
	cmd.Env = e.env()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	e.procs = append(e.procs, cmd)
	return cmd.Process.Pid
}

// cleanup stops every tone pidfile the scripts left behind and every process
// the test spawned itself, so no stub process outlives the test.
func (e *scriptEnv) cleanup() {
	for _, name := range []string{toneA, toneB} {
		if pid, ok := e.tonePID(name); ok {
			// Verify the process is still our stub tone before killing it,
			// so PID reuse can never hit an unrelated host process.
			if cmdline, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline"); err == nil &&
				strings.Contains(string(cmdline), "--audio-client-name="+name) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	}
	for _, cmd := range e.procs {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait() // reaps the killed stub process
	}
}

// tonePID reads one tone's pidfile; ok is false when there is none.
func (e *scriptEnv) tonePID(name string) (int, bool) {
	data, err := os.ReadFile(filepath.Join(e.toneDir, name+".pid"))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// mpvCalls returns the stub mpv's log: one "pid args" line per call.
func (e *scriptEnv) mpvCalls(t *testing.T) []string {
	t.Helper()
	text := strings.TrimSpace(e.read(t, e.mpvLog))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// mpvPID takes the PID the stub mpv recorded for the call naming the tone.
func mpvPID(t *testing.T, call string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.Fields(call)[0])
	if err != nil {
		t.Fatalf("the stub mpv did not record its PID first: %q", call)
	}
	return pid
}

func processAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

// waitDead polls briefly until a killed process is really gone; a killed tone
// is an orphan, so the reaping by init is not instant.
func waitDead(t *testing.T, pid int) {
	t.Helper()
	for i := 0; i < 100 && processAlive(pid); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if processAlive(pid) {
		t.Fatalf("process %d is still alive", pid)
	}
}

// installOwnSetup writes a configuration and a saved state as the tester's
// own, for the backup and restore cases.
func (e *scriptEnv) installOwnSetup(t *testing.T) (string, string) {
	t.Helper()
	const config = "# my own setup\n[controller]\nport = \"my-controller\"\n"
	const state = `{"apps":{"my-app":{"volume":42}}}` + "\n"
	e.write(t, e.config, config, 0o644)
	e.write(t, e.state, state, 0o644)
	return config, state
}

// TestTestingScriptsPassBashSyntaxCheck keeps both scripts parsable by the
// shell that runs them, in the same CI that runs this test (#226).
func TestTestingScriptsPassBashSyntaxCheck(t *testing.T) {
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"apply-fixture.sh", "release-helper.sh"} {
		cmd := exec.Command("bash", "-n", filepath.Join(repo, "docs", "testing", name))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("bash -n %s: %v\n%s", name, err, out)
		}
	}
}

// TestApplyFixtureIsSilentByDefault checks issue #226's core: applying a
// fixture starts no tone at all unless --tone asks for one, while the
// virtual microphone and Apptrol still start, the fixture lands in place and
// the tester's own config and state are saved aside.
func TestApplyFixtureIsSilentByDefault(t *testing.T) {
	e := newScriptEnv(t)
	ownConfig, _ := e.installOwnSetup(t)

	out, code := e.run(t, "apply-fixture.sh", "two-apps")
	if code != 0 {
		t.Fatalf("apply-fixture.sh two-apps exited %d:\n%s", code, out)
	}
	if calls := e.mpvCalls(t); len(calls) != 0 {
		t.Errorf("a silent fixture still started mpv: %v", calls)
	}
	if strings.Contains(out, "test tone") {
		t.Errorf("a silent fixture still talked about tones:\n%s", out)
	}
	if got, want := e.read(t, e.config), string(readRepoFile(t, "docs", "testing", "fixtures", "two-apps.toml")); got != want {
		t.Error("the fixture did not become config.toml")
	}
	if got := e.read(t, e.config+".before-test"); got != ownConfig {
		t.Errorf("the tester's config was not saved aside; the backup holds %q", got)
	}
	if _, err := os.Stat(e.state); !os.IsNotExist(err) {
		t.Error("the fixture's state.json was not cleared")
	}
	if e.read(t, e.state+".before-test") == "" {
		t.Error("the tester's state was not saved aside")
	}

	pactl := e.read(t, e.pactlLog)
	if !strings.Contains(pactl, "load-module module-null-sink sink_name=apptrol-test-mic-sink") ||
		!strings.Contains(pactl, "load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic") {
		t.Errorf("the virtual microphone was not created:\n%s", pactl)
	}
	systemctl := strings.Split(strings.TrimSpace(e.read(t, e.systemctlLog)), "\n")
	if len(systemctl) != 2 || systemctl[0] != "systemctl --user stop apptrol" || systemctl[1] != "systemctl --user start apptrol" {
		t.Errorf("Apptrol was not stopped and then started:\n%s", e.read(t, e.systemctlLog))
	}
}

// TestApplyFixtureStartsTheOwnerApprovedTones checks the --tone modes: each
// mode starts exactly its own tones, with the owner-approved gentle sound
// parameters (approved by ear 2026-12-15, #226), and tone B reminds the
// tester of hearing safety.
func TestApplyFixtureStartsTheOwnerApprovedTones(t *testing.T) {
	toneArgs := map[string][]string{
		toneA: {"--volume=65", "lavfi=[lowpass=f=600]", "anoisesrc=color=pink"},
		toneB: {"--volume=88", "lavfi=[tremolo=f=1.5:d=0.5]", "sine=frequency=330"},
	}
	for _, tc := range []struct {
		tone    string
		clients []string
	}{
		{tone: "a", clients: []string{toneA}},
		{tone: "b", clients: []string{toneB}},
		{tone: "both", clients: []string{toneA, toneB}},
	} {
		t.Run(tc.tone, func(t *testing.T) {
			e := newScriptEnv(t)
			e.installOwnSetup(t)
			out, code := e.run(t, "apply-fixture.sh", "two-apps", "--tone", tc.tone)
			if code != 0 {
				t.Fatalf("apply-fixture.sh two-apps --tone %s exited %d:\n%s", tc.tone, code, out)
			}
			calls := e.mpvCalls(t)
			if len(calls) != len(tc.clients) {
				t.Fatalf("--tone %s started %d tone(s), want %d:\n%s", tc.tone, len(calls), len(tc.clients), e.read(t, e.mpvLog))
			}
			for _, call := range calls {
				var matched bool
				for _, client := range tc.clients {
					if strings.Contains(call, "--audio-client-name="+client) {
						matched = true
						for _, arg := range toneArgs[client] {
							if !strings.Contains(call, arg) {
								t.Errorf("tone %s was not started with %s: %s", client, arg, call)
							}
						}
					}
				}
				if !matched {
					t.Errorf("a tone outside the requested set was started: %s", call)
				}
			}
			if len(tc.clients) == 1 {
				other := toneB
				if tc.tone == "b" {
					other = toneA
				}
				if strings.Contains(e.read(t, e.mpvLog), other) {
					t.Errorf("--tone %s also started %s", tc.tone, other)
				}
			}
			for _, client := range tc.clients {
				pid, ok := e.tonePID(client)
				if !ok || !processAlive(pid) {
					t.Errorf("tone %s is not running (pidfile: %v)", client, ok)
				}
			}
			if tc.tone != "a" && !strings.Contains(out, "20 %") {
				t.Errorf("tone B's hearing-safety reminder is missing:\n%s", out)
			}
			if tc.tone == "a" && strings.Contains(out, "20 %") {
				t.Errorf("tone A alone should not print tone B's reminder:\n%s", out)
			}
		})
	}
}

// TestApplyFixtureRollsBackToneAWhenToneBFails checks the atomic rollback:
// when both tones are asked for and B does not come up, the A this call
// started is stopped again, no pidfile survives and the script fails loudly.
func TestApplyFixtureRollsBackToneAWhenToneBFails(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)
	e.set("APPTROL_TEST_TONE_B_FAIL", "1")

	out, code := e.run(t, "apply-fixture.sh", "two-apps", "--tone", "both")
	if code == 0 {
		t.Fatalf("a failing tone B still reported success:\n%s", out)
	}
	if !strings.Contains(out, "apptrol-test-b did not start") {
		t.Errorf("the failure message does not name tone B:\n%s", out)
	}
	calls := e.mpvCalls(t)
	if len(calls) != 2 {
		t.Fatalf("expected calls for both tones, got:\n%s", e.read(t, e.mpvLog))
	}
	if !strings.Contains(calls[0], toneA) || !strings.Contains(calls[1], toneB) {
		t.Fatalf("tone A must be started before tone B:\n%s", e.read(t, e.mpvLog))
	}
	waitDead(t, mpvPID(t, calls[0])) // the A this call started was rolled back
	for _, name := range []string{toneA, toneB} {
		if _, ok := e.tonePID(name); ok {
			t.Errorf("tone %s still has a pidfile after the rollback", name)
		}
	}
	if strings.HasSuffix(strings.TrimSpace(e.read(t, e.systemctlLog)), "start apptrol") {
		t.Error("Apptrol was started although the tones failed")
	}
}

// TestApplyFixtureStandaloneToneSwitchesWithoutTouchingTheFixture checks the
// --tone mode without a fixture name: it only switches the tones, never the
// configuration, the state or the service.
func TestApplyFixtureStandaloneToneSwitchesWithoutTouchingTheFixture(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)
	if out, code := e.run(t, "apply-fixture.sh", "two-apps", "--tone", "a"); code != 0 {
		t.Fatalf("two-apps --tone a exited %d:\n%s", code, out)
	}
	configBefore := e.read(t, e.config)
	systemctlBefore := e.read(t, e.systemctlLog)

	out, code := e.run(t, "apply-fixture.sh", "--tone", "b")
	if code != 0 {
		t.Fatalf("standalone --tone b exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "20 %") {
		t.Errorf("tone B's hearing-safety reminder is missing:\n%s", out)
	}
	if got := e.read(t, e.config); got != configBefore {
		t.Error("standalone --tone replaced config.toml")
	}
	if _, err := os.Stat(e.state); !os.IsNotExist(err) {
		t.Error("standalone --tone touched state.json")
	}
	if got := e.read(t, e.systemctlLog); got != systemctlBefore {
		t.Errorf("standalone --tone restarted Apptrol:\n%s", got)
	}
	if _, ok := e.tonePID(toneA); ok {
		t.Error("tone A still has a pidfile after switching to B")
	}
	pidB, ok := e.tonePID(toneB)
	if !ok || !processAlive(pidB) {
		t.Fatal("tone B is not running")
	}
	calls := e.mpvCalls(t)
	if len(calls) != 2 || !strings.Contains(calls[0], toneA) || !strings.Contains(calls[1], toneB) {
		t.Fatalf("the tones were not switched A then B:\n%s", e.read(t, e.mpvLog))
	}
	waitDead(t, mpvPID(t, calls[0]))

	if out, code := e.run(t, "apply-fixture.sh", "--tone", "off"); code != 0 {
		t.Fatalf("standalone --tone off exited %d:\n%s", code, out)
	}
	if _, ok := e.tonePID(toneB); ok {
		t.Error("tone B still has a pidfile after --tone off")
	}
	waitDead(t, pidB)
	if got := e.read(t, e.config); got != configBefore {
		t.Error("--tone off replaced config.toml")
	}
}

// TestApplyFixtureStandaloneToneNeedsAnAppliedFixture checks the guard that
// keeps a bare --tone from ever starting tones against the tester's own
// configuration: without a fixture backup it refuses.
func TestApplyFixtureStandaloneToneNeedsAnAppliedFixture(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)

	out, code := e.run(t, "apply-fixture.sh", "--tone", "a")
	if code == 0 {
		t.Fatalf("standalone --tone without a fixture succeeded:\n%s", out)
	}
	if !strings.Contains(out, "no fixture is applied") {
		t.Errorf("the refusal does not say why:\n%s", out)
	}
	if calls := e.mpvCalls(t); len(calls) != 0 {
		t.Errorf("the refused call still started tones: %v", calls)
	}
}

// TestApplyFixtureStopsTheTonesOfThePreviousRun checks that applying a new
// fixture always stops the tones an earlier run started, even when the new
// run is silent (#226: no tone leaks from one case into the next).
func TestApplyFixtureStopsTheTonesOfThePreviousRun(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)
	if out, code := e.run(t, "apply-fixture.sh", "two-apps", "--tone", "both"); code != 0 {
		t.Fatalf("two-apps --tone both exited %d:\n%s", code, out)
	}
	calls := e.mpvCalls(t)
	pids := []int{mpvPID(t, calls[0]), mpvPID(t, calls[1])}
	if _, ok := e.tonePID(toneA); !ok {
		t.Fatal("tone A is not running")
	}

	out, code := e.run(t, "apply-fixture.sh", "two-apps")
	if code != 0 {
		t.Fatalf("applying a new fixture exited %d:\n%s", code, out)
	}
	if strings.Contains(out, "started test tone") {
		t.Errorf("the silent re-apply started a tone:\n%s", out)
	}
	for _, pid := range pids {
		waitDead(t, pid)
	}
	for _, name := range []string{toneA, toneB} {
		if _, ok := e.tonePID(name); ok {
			t.Errorf("tone %s survived the new fixture", name)
		}
	}
	if calls := e.mpvCalls(t); len(calls) != 2 {
		t.Errorf("the silent re-apply started new tones:\n%s", e.read(t, e.mpvLog))
	}
}

// TestApplyFixtureNeverKillsARecycledPid checks the Council's guard: a
// pidfile whose PID some other process has taken over — an innocent one, or
// an mpv playing the tester's own music — is never killed, only forgotten.
func TestApplyFixtureNeverKillsARecycledPid(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)
	if err := os.MkdirAll(e.toneDir, 0o755); err != nil {
		t.Fatal(err)
	}
	innocent := e.spawn(t, "innocent")
	ownPlayer := e.spawn(t, "mpv", "--audio-client-name=my-own-music")
	e.write(t, filepath.Join(e.toneDir, toneA+".pid"), strconv.Itoa(innocent), 0o644)
	e.write(t, filepath.Join(e.toneDir, toneB+".pid"), strconv.Itoa(ownPlayer), 0o644)

	out, code := e.run(t, "apply-fixture.sh", "two-apps")
	if code != 0 {
		t.Fatalf("applying a fixture over stale pidfiles exited %d:\n%s", code, out)
	}
	if strings.Contains(out, "stopped test tone") {
		t.Errorf("a recycled pidfile made the script stop something:\n%s", out)
	}
	for name, pid := range map[string]int{"innocent": innocent, "own mpv": ownPlayer} {
		if !processAlive(pid) {
			t.Errorf("the %s process (pid %d) was killed by a stale pidfile", name, pid)
		}
	}
	for _, name := range []string{toneA, toneB} {
		if _, ok := e.tonePID(name); ok {
			t.Errorf("the stale pidfile of %s was kept", name)
		}
	}
}

// TestApplyFixtureRestorePutsTheTesterBack checks --restore: tones stopped,
// the microphone's modules unloaded in reverse order, config and state back,
// the fixture's test log files removed (a symlink is never followed) and
// Apptrol started again.
func TestApplyFixtureRestorePutsTheTesterBack(t *testing.T) {
	e := newScriptEnv(t)
	ownConfig, ownState := e.installOwnSetup(t)
	if out, code := e.run(t, "apply-fixture.sh", "two-apps", "--tone", "both"); code != 0 {
		t.Fatalf("two-apps --tone both exited %d:\n%s", code, out)
	}
	calls := e.mpvCalls(t)
	pids := []int{mpvPID(t, calls[0]), mpvPID(t, calls[1])}

	// The fixture's test log: one regular file to remove, one symlink to skip.
	logDir := filepath.Join(e.home, ".local", "state", "apptrol")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	e.write(t, filepath.Join(logDir, "apptrol-test.log"), "fixture log\n", 0o644)
	precious := filepath.Join(e.root, "precious.txt")
	e.write(t, precious, "do not follow me\n", 0o644)
	if err := os.Symlink(precious, filepath.Join(logDir, "apptrol-test.log.1")); err != nil {
		t.Fatal(err)
	}

	out, code := e.run(t, "apply-fixture.sh", "--restore")
	if code != 0 {
		t.Fatalf("--restore exited %d:\n%s", code, out)
	}
	if got := e.read(t, e.config); got != ownConfig {
		t.Errorf("config.toml was not restored: %q", got)
	}
	if got := e.read(t, e.state); got != ownState {
		t.Errorf("state.json was not restored: %q", got)
	}
	for _, backup := range []string{e.config + ".before-test", e.state + ".before-test"} {
		if _, err := os.Stat(backup); !os.IsNotExist(err) {
			t.Errorf("the backup %s survived the restore", backup)
		}
	}
	for _, pid := range pids {
		waitDead(t, pid)
	}
	pactl := e.read(t, e.pactlLog)
	source := strings.Index(pactl, "pactl unload-module 42") // loaded second, unloaded first
	sink := strings.Index(pactl, "pactl unload-module 41")
	if source == -1 || sink == -1 || source > sink {
		t.Errorf("the microphone's modules were not unloaded in reverse order:\n%s", pactl)
	}
	if _, err := os.Stat(filepath.Join(logDir, "apptrol-test.log")); !os.IsNotExist(err) {
		t.Error("the fixture's test log file was not removed")
	}
	if got := e.read(t, precious); got != "do not follow me\n" {
		t.Errorf("the symlinked log target was touched: %q", got)
	}
	if !strings.Contains(out, "skipped") {
		t.Errorf("the skipped symlink was not reported:\n%s", out)
	}
	if lines := strings.Fields(e.read(t, e.systemctlLog)); len(lines) < 2 || lines[len(lines)-1] != "apptrol" || lines[len(lines)-2] != "start" {
		t.Errorf("Apptrol was not started last:\n%s", e.read(t, e.systemctlLog))
	}
}

// TestApplyFixtureRestoreTakesNothingElse checks --restore's argument rules:
// no --tone, no extra word, and nothing to restore is a failure, not a guess.
func TestApplyFixtureRestoreTakesNothingElse(t *testing.T) {
	e := newScriptEnv(t)
	ownConfig, _ := e.installOwnSetup(t)
	for _, args := range [][]string{{"--restore", "--tone", "a"}, {"--restore", "two-apps"}} {
		if out, code := e.run(t, "apply-fixture.sh", args...); code != 2 {
			t.Errorf("apply-fixture.sh %s exited %d, want usage (2):\n%s", strings.Join(args, " "), code, out)
		}
	}
	out, code := e.run(t, "apply-fixture.sh", "--restore")
	if code == 0 {
		t.Fatalf("--restore with nothing applied succeeded:\n%s", out)
	}
	if !strings.Contains(out, "nothing to restore") {
		t.Errorf("the refusal does not say why:\n%s", out)
	}
	if got := e.read(t, e.config); got != ownConfig {
		t.Error("--restore with nothing applied still touched config.toml")
	}
}

// TestReleaseHelperPreflightPassesAConsistentPackage checks the zero-hardware
// pre-flight over a fully consistent installed candidate: every check passes,
// a clean .deb passes lintian, and --no-service leaves the service checks out.
func TestReleaseHelperPreflightPassesAConsistentPackage(t *testing.T) {
	e := newScriptEnv(t)

	out, code := e.run(t, "release-helper.sh", "preflight")
	if code != 0 {
		t.Fatalf("preflight exited %d:\n%s", code, out)
	}
	for _, want := range []string{
		"PASS apptrol-path:", "PASS apptrol-version:", "PASS unit-description:",
		"PASS unit-type:", "PASS unit-notify-access:", "PASS service-active:",
		"PASS service-status:", "PASS appstream-summary:", "PASS copyright:",
		"PASS third-party-licenses:", "PASS check:", "PASS list:", "PASS list-outputs:",
		"PASS list-inputs:", "PASS list-playing:", "PASS list-output:",
		"SUMMARY: 16 passed, 0 failed, 0 skipped",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("preflight output lacks %q:\n%s", want, out)
		}
	}

	deb := filepath.Join(e.root, "apptrol_9.9.9_all.deb")
	e.write(t, deb, "a deb", 0o644)
	out, code = e.run(t, "release-helper.sh", "preflight", "--deb", deb)
	if code != 0 || !strings.Contains(out, "PASS lintian:") {
		t.Errorf("preflight --deb with a clean package failed (exit %d):\n%s", code, out)
	}

	// Non-gating W: warning plus N: info prose mentioning "copyright-" must not
	// false-fail lintian.
	e.write(t, e.lintianFile, "W: apptrol: no-manual-page [usr/bin/apptrol]\nN:   See copyright-format for details.\n", 0o644)
	out, code = e.run(t, "release-helper.sh", "preflight", "--deb", deb)
	if code != 0 || !strings.Contains(out, "PASS lintian: only non-gating tags") {
		t.Errorf("preflight --deb false-failed on W:/N: prose (exit %d):\n%s", code, out)
	}
	e.write(t, e.lintianFile, "", 0o644)

	out, code = e.run(t, "release-helper.sh", "preflight", "--no-service")
	if code != 0 {
		t.Fatalf("preflight --no-service exited %d:\n%s", code, out)
	}
	for _, want := range []string{"SKIP unit:", "SKIP service:", "SKIP appstream-summary:"} {
		if !strings.Contains(out, want) {
			t.Errorf("preflight --no-service still checked %q:\n%s", want, out)
		}
	}
}

// TestReleaseHelperPreflightCatchesProblems checks that each inconsistency a
// release candidate must not ship with makes the pre-flight fail, naming the
// check that caught it (#226, SVC-13, NFR-09).
func TestReleaseHelperPreflightCatchesProblems(t *testing.T) {
	metainfo := string(readRepoFile(t, "packaging", "appstream", "io.github.dzobash.apptrol.metainfo.xml"))
	unit := string(readRepoFile(t, "packaging", "systemd", "apptrol.service"))
	for _, tc := range []struct {
		name  string
		tweak func(t *testing.T, e *scriptEnv)
		args  []string
		check string
	}{
		{
			name: "appstream summary differs from the unit",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.metainfo, strings.Replace(metainfo,
					"Control each app's volume with a hardware MIDI controller",
					"Mix everything with one knob", 1), 0o644)
			},
			check: "appstream-summary",
		},
		{
			name: "unit waits for READY=1 (Type=notify)",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.unitFile, strings.Replace(unit, "Type=simple", "Type=notify", 1), 0o644)
			},
			check: "unit-type",
		},
		{
			name: "unit without NotifyAccess=main",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.unitFile, strings.Replace(unit, "NotifyAccess=main\n", "", 1), 0o644)
			},
			check: "unit-notify-access",
		},
		{
			name: "service shows another version",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.serviceStatus, strings.Replace(e.read(t, e.serviceStatus),
					"v9.9.9-test ·", "v0.0.1-old ·", 1), 0o644)
			},
			check: "service-status",
		},
		{
			name: "missing Status line with trailing quoted journal line",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.serviceStatus, "● apptrol.service\n   Active: active (running)\nDec 15 10:00:00 host apptrol[42]: INFO output matched apptrol.device.description=\"USB Headset\"\n", 0o644)
			},
			check: "service-status",
		},
		{
			name: "empty installed THIRD_PARTY_LICENSES fails rather than skips",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, filepath.Join(e.docDir, "THIRD_PARTY_LICENSES"), "", 0o644)
			},
			check: "third-party-licenses",
		},
		{
			name: "lintian info tag even when lintian exits 0",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.lintianFile, "I: apptrol: spelling-error-in-description testor tester\n", 0o644)
			},
			args:  []string{"--deb", "apptrol.deb"},
			check: "lintian",
		},
		{
			name: "lintian copyright tag on exit 0 and multiline collapsed",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.lintianFile, "E: apptrol: no-copyright-file\nW: apptrol: copyright-without-copyright-notice\n", 0o644)
			},
			args:  []string{"--deb", "apptrol.deb"},
			check: "lintian",
		},
		{
			name: "lintian fatal error exit 2 fails instead of false-passing",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.lintianFile, "Can't open corrupt.deb: not a debian format archive\n", 0o644)
				e.set("APPTROL_TEST_LINTIAN_EXIT", "2")
			},
			args:  []string{"--deb", "apptrol.deb"},
			check: "lintian",
		},
		{
			name: "lintian exit 1 with only W: tag still fails closed",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.lintianFile, "W: apptrol: no-manual-page [usr/bin/apptrol]\n", 0o644)
				e.set("APPTROL_TEST_LINTIAN_EXIT", "1")
			},
			args:  []string{"--deb", "apptrol.deb"},
			check: "lintian",
		},
		{
			name: "unknown list word refused with the wrong words",
			tweak: func(_ *testing.T, e *scriptEnv) {
				e.set("APPTROL_TEST_LIST_MSG", "apptrol: no such thing")
			},
			check: "list-output",
		},
		{
			name: "apptrol check reports problems",
			tweak: func(_ *testing.T, e *scriptEnv) {
				e.set("APPTROL_TEST_CHECK_FAIL", "1")
			},
			check: "check",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newScriptEnv(t)
			tc.tweak(t, e)
			args := make([]string, 0, len(tc.args))
			for _, arg := range tc.args {
				if arg == "apptrol.deb" {
					deb := filepath.Join(e.root, arg)
					e.write(t, deb, "a deb", 0o644)
					arg = deb
				}
				args = append(args, arg)
			}
			out, code := e.run(t, "release-helper.sh", append([]string{"preflight"}, args...)...)
			if code == 0 {
				t.Fatalf("preflight passed although %s", tc.name)
			}
			if !strings.Contains(out, "FAIL "+tc.check+":") {
				t.Errorf("the failing check %q is not named:\n%s", tc.check, out)
			}
			if tc.name == "lintian copyright tag on exit 0 and multiline collapsed" &&
				!strings.Contains(out, "FAIL lintian: E: apptrol: no-copyright-file; W: apptrol: copyright-without-copyright-notice\n") {
				t.Errorf("multiline lintian hits were not collapsed cleanly with '; ':\n%s", out)
			}
			if tc.name == "lintian fatal error exit 2 fails instead of false-passing" &&
				!strings.Contains(out, "FAIL lintian: lintian failed (exit 2): Can't open corrupt.deb: not a debian format archive\n") {
				t.Errorf("lintian exit-2 failure did not report the expected message:\n%s", out)
			}
			if tc.name == "lintian exit 1 with only W: tag still fails closed" &&
				!strings.Contains(out, "FAIL lintian: lintian exited 1: W: apptrol: no-manual-page [usr/bin/apptrol]\n") {
				t.Errorf("lintian exit-1 failure did not fail closed with the expected message:\n%s", out)
			}
			if !strings.Contains(out, "SUMMARY: ") {
				t.Errorf("no summary line:\n%s", out)
			}
		})
	}
}

// TestReleaseHelperPreflightSkipsUninstalledFiles checks what a source build
// looks like: the package's metainfo and doc files are not there, and those
// checks SKIP instead of failing.
func TestReleaseHelperPreflightSkipsUninstalledFiles(t *testing.T) {
	e := newScriptEnv(t)
	e.set("APPTROL_METAINFO_PATH", filepath.Join(e.root, "not-installed.metainfo.xml"))
	e.set("APPTROL_DOC_DIR", filepath.Join(e.root, "not-installed-doc"))

	out, code := e.run(t, "release-helper.sh", "preflight")
	if code != 0 {
		t.Fatalf("preflight failed on a source build (exit %d):\n%s", code, out)
	}
	for _, want := range []string{"SKIP appstream-summary:", "SKIP copyright:", "SKIP third-party-licenses:"} {
		if !strings.Contains(out, want) {
			t.Errorf("preflight output lacks %q:\n%s", want, out)
		}
	}
}

// TestReleaseHelperMarkSavesTheCursor checks mark: the cursor journalctl
// shows is saved under the runtime dir and printed, ready to be quoted.
func TestReleaseHelperMarkSavesTheCursor(t *testing.T) {
	e := newScriptEnv(t)
	e.set("APPTROL_TEST_CURSOR", "cursor-abc;123")

	out, code := e.run(t, "release-helper.sh", "mark")
	if code != 0 {
		t.Fatalf("mark exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "cursor-abc;123") {
		t.Errorf("mark did not print the cursor:\n%s", out)
	}
	saved := e.read(t, filepath.Join(e.root, "run", "apptrol-test", "cursor"))
	if saved != "cursor-abc;123\n" {
		t.Errorf("the saved cursor is %q", saved)
	}
}

// TestReleaseHelperCheckVerifiesTheJournalWindow checks check: what the
// service logged since the cursor, the ERROR lines of the window, and the
// live state of the named streams, sinks, sources and the Status line — only
// the names it was given, never the tester's other streams.
func TestReleaseHelperCheckVerifiesTheJournalWindow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		journal string // "" keeps the default window
		args    []string
		want    []string
		notWant []string
		code    int
	}{
		{
			name: "expected line present, forbidden absent",
			args: []string{"--since", "cursor-1", "--expect-log", "service.version=v9", "--forbid-log", "panic"},
			want: []string{"PASS journal:", "PASS errors:", "PASS expect-log: matched: service.version=v9", "PASS forbid-log: not in the journal: panic"},
		},
		{
			name: "expected line missing",
			args: []string{"--since", "cursor-1", "--expect-log", "never-logged"},
			want: []string{"FAIL expect-log: not in the journal: never-logged"},
			code: 1,
		},
		{
			name: "forbidden line present",
			args: []string{"--since", "cursor-1", "--forbid-log", "slider"},
			want: []string{"FAIL forbid-log: in the journal: slider"},
			code: 1,
		},
		{
			name:    "an ERROR line fails the step",
			journal: "2026-12-15T10:00:02Z host apptrol[4242]: ERROR the controller vanished apptrol.component=mixer\n",
			args:    []string{"--since", "cursor-1"},
			want:    []string{"FAIL errors: 1 ERROR line(s) in the window"},
			code:    1,
		},
		{
			name:    "a logfmt error line also fails the step",
			journal: "2026-12-15T10:00:02Z host apptrol[4242]: time=2026-12-15T10:00:02Z level=error msg=\"bus lost\"\n",
			args:    []string{"--since", "cursor-1"},
			want:    []string{"FAIL errors: 1 ERROR line(s) in the window"},
			code:    1,
		},
		{
			name:    "an INFO line containing ': ERROR ' or unquoted 'level=error' is not counted as an Apptrol error",
			journal: "2026-12-15T10:00:02Z host apptrol[4242]: INFO level=error seen in config detail=\"tool: ERROR ignored\"\n",
			args:    []string{"--since", "cursor-1"},
			want:    []string{"PASS errors: no ERROR lines"},
		},
		{
			name:    "an ERROR line is allowed when asked",
			journal: "2026-12-15T10:00:02Z host apptrol[4242]: ERROR provoked on purpose apptrol.component=mixer\n",
			args:    []string{"--since", "cursor-1", "--allow-errors"},
			want:    []string{"SKIP errors: ERROR lines allowed for this step"},
		},
		{
			name: "the cursor mark saved",
			args: []string{"--expect-log", "service.version=v9"},
			want: []string{"PASS journal: read the journal after the marked cursor"},
		},
		{
			name: "stream, sink, source and status",
			args: []string{"--since", "cursor-1", "--stream", toneA,
				"--sink", "apptrol-test-mic-sink", "--source", "apptrol-test-mic", "--status"},
			want: []string{
				"PASS stream apptrol-test-a: Volume: front-left: 65536 / 100%; Mute: no; Corked: no",
				"PASS sink apptrol-test-mic-sink: volume: Volume: front-left: 65536 / 100% balance 0.00; mute: Mute: no; it is the default sink",
				"PASS source apptrol-test-mic: volume: Volume: mono: 32768 / 50%; mute: Mute: yes; it is the default source",
				"PASS status: v9.9.9-test · 2 apps, 1 input, 1 controller",
			},
			notWant: []string{"personal-player"},
		},
		{
			name: "a stream that is not the named test stream",
			args: []string{"--since", "cursor-1", "--stream", "not-there"},
			want: []string{"FAIL stream not-there: no sink input with application.name = \"not-there\""},
			code: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newScriptEnv(t)
			if tc.journal != "" {
				e.write(t, e.journalFile, tc.journal, 0o644)
			}
			if tc.name == "the cursor mark saved" {
				e.set("APPTROL_TEST_CURSOR", "cursor-saved-by-mark")
				if out, code := e.run(t, "release-helper.sh", "mark"); code != 0 {
					t.Fatalf("mark exited %d:\n%s", code, out)
				}
			}
			out, code := e.run(t, "release-helper.sh", append([]string{"check"}, tc.args...)...)
			if code != tc.code {
				t.Errorf("check exited %d, want %d:\n%s", code, tc.code, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("check output lacks %q:\n%s", want, out)
				}
			}
			for _, notWant := range tc.notWant {
				if strings.Contains(out, notWant) {
					t.Errorf("check output shows %q:\n%s", notWant, out)
				}
			}
			if !strings.Contains(out, "SUMMARY: ") {
				t.Errorf("check output has no summary:\n%s", out)
			}
		})
	}
}

// TestReleaseHelperCheckAssertsValuesAndOrder checks the opt-in assertions
// of check (ADR 0031): --expect-stream/sink/source-volume and -mute,
// --expect-status and --expect-order let the helper fail a step itself
// instead of leaving the comparison to the tester's eye. Every assertion
// targets only the synthetic stream, sink or source it names, fails on
// wrong, missing, malformed or ambiguous evidence, and prints the expected
// and the observed value only — never a live log. The volume tolerance is
// in percentage points of the volume pactl shows; --expect-status compares
// the whole StatusText (SVC-13), not just the version prefix.
func TestReleaseHelperCheckAssertsValuesAndOrder(t *testing.T) {
	const status = "v9.9.9-test · 2 apps, 1 input, 1 controller"
	for _, tc := range []struct {
		name       string
		journal    string // "" keeps the default window
		sinkInputs string // "" keeps the stub's default stream data
		overrides  map[string]string
		tweak      func(t *testing.T, e *scriptEnv)
		args       []string
		want       []string
		code       int
	}{
		{
			name: "a stream volume inside the tolerance",
			args: []string{"--expect-stream-volume", toneA + "=95%±10"},
			want: []string{"PASS expect-volume stream " + toneA + ": got 100%, expected 95%±10"},
		},
		{
			name: "a wrong stream volume",
			args: []string{"--expect-stream-volume", toneA + "=50%"},
			want: []string{"FAIL expect-volume stream " + toneA + ": got 100%, expected 50%"},
			code: 1,
		},
		{
			name: "a stream volume just outside the tolerance",
			args: []string{"--expect-stream-volume", toneA + "=95%±4"},
			want: []string{"FAIL expect-volume stream " + toneA + ": got 100%, expected 95%±4"},
			code: 1,
		},
		{
			name: "a stream that is not playing",
			args: []string{"--expect-stream-volume", "not-there=50%"},
			want: []string{"FAIL expect-volume stream not-there: no sink input with application.name = \"not-there\""},
			code: 1,
		},
		{
			name: "the stream mute as expected",
			args: []string{"--expect-stream-mute", toneA + "=no"},
			want: []string{"PASS expect-mute stream " + toneA + ": got no, expected no"},
		},
		{
			name: "a wrong stream mute",
			args: []string{"--expect-stream-mute", toneA + "=yes"},
			want: []string{"FAIL expect-mute stream " + toneA + ": got no, expected yes"},
			code: 1,
		},
		{
			name: "the sink volume exactly",
			args: []string{"--expect-sink-volume", "apptrol-test-mic-sink=100%"},
			want: []string{"PASS expect-volume sink apptrol-test-mic-sink: got 100%, expected 100%"},
		},
		{
			name: "a wrong sink volume",
			args: []string{"--expect-sink-volume", "apptrol-test-mic-sink=50%"},
			want: []string{"FAIL expect-volume sink apptrol-test-mic-sink: got 100%, expected 50%"},
			code: 1,
		},
		{
			name: "a wrong sink mute",
			args: []string{"--expect-sink-mute", "apptrol-test-mic-sink=yes"},
			want: []string{"FAIL expect-mute sink apptrol-test-mic-sink: got no, expected yes"},
			code: 1,
		},
		{
			name: "the source volume exactly",
			args: []string{"--expect-source-volume", "apptrol-test-mic=50%"},
			want: []string{"PASS expect-volume source apptrol-test-mic: got 50%, expected 50%"},
		},
		{
			name: "a wrong source volume",
			args: []string{"--expect-source-volume", "apptrol-test-mic=100%"},
			want: []string{"FAIL expect-volume source apptrol-test-mic: got 50%, expected 100%"},
			code: 1,
		},
		{
			name: "the source mute as expected",
			args: []string{"--expect-source-mute", "apptrol-test-mic=yes"},
			want: []string{"PASS expect-mute source apptrol-test-mic: got yes, expected yes"},
		},
		{
			name: "a wrong source mute",
			args: []string{"--expect-source-mute", "apptrol-test-mic=no"},
			want: []string{"FAIL expect-mute source apptrol-test-mic: got yes, expected no"},
			code: 1,
		},
		{
			name: "the StatusText exactly",
			args: []string{"--expect-status", status},
			want: []string{"PASS expect-status: matches: " + status},
		},
		{
			name: "a wrong StatusText",
			args: []string{"--expect-status", "v9.9.9-test · 1 app, 0 inputs"},
			want: []string{"FAIL expect-status: got \"" + status + "\", expected \"v9.9.9-test · 1 app, 0 inputs\""},
			code: 1,
		},
		{
			name:  "the Status line fallback satisfies the exact assertion",
			tweak: func(t *testing.T, e *scriptEnv) { e.write(t, e.statusText, "", 0o644) },
			args:  []string{"--expect-status", status},
			want:  []string{"PASS expect-status: matches: " + status},
		},
		{
			name: "no Status line at all",
			tweak: func(t *testing.T, e *scriptEnv) {
				e.write(t, e.statusText, "", 0o644)
				e.write(t, e.serviceStatus, "● apptrol.service\n   Active: active (running)\nDec 15 10:00:00 host apptrol[42]: INFO output matched apptrol.device.description=\"USB Headset\"\n", 0o644)
			},
			args: []string{"--expect-status", status},
			want: []string{"FAIL expect-status: the service shows no Status line"},
			code: 1,
		},
		{
			name:      "systemctl cannot show the service",
			overrides: map[string]string{"APPTROL_TEST_SYSTEMCTL_FAIL": "1"},
			args:      []string{"--expect-status", status},
			want:      []string{"FAIL expect-status: systemctl cannot show the service"},
			code:      1,
		},
		{
			name: "records in the given order",
			args: []string{"--expect-order", "Apptrol starting", "--expect-order", "slider moved"},
			want: []string{
				"PASS expect-order: step 1 of 2 matched: Apptrol starting",
				"PASS expect-order: step 2 of 2 matched after step 1: slider moved",
			},
		},
		{
			name: "records in the wrong order",
			args: []string{"--expect-order", "slider moved", "--expect-order", "Apptrol starting"},
			want: []string{
				"PASS expect-order: step 1 of 2 matched: slider moved",
				"FAIL expect-order: step 2 of 2 has no record after the one for step 1: Apptrol starting",
			},
			code: 1,
		},
		{
			name: "a record missing altogether",
			args: []string{"--expect-order", "never-logged"},
			want: []string{"FAIL expect-order: step 1 of 1 is not in the journal: never-logged"},
			code: 1,
		},
		{
			name: "a later step is skipped after a failed one",
			args: []string{"--expect-order", "never-logged", "--expect-order", "slider moved"},
			want: []string{
				"FAIL expect-order: step 1 of 2 is not in the journal: never-logged",
				"SKIP expect-order: step 2 of 2 needs the preceding record: slider moved",
			},
			code: 1,
		},
		{
			name:    "one record cannot satisfy two steps",
			journal: "2026-12-15T10:00:01Z apptrol[4242]: slider moved\n",
			args:    []string{"--expect-order", "slider moved", "--expect-order", "slider moved"},
			want: []string{
				"PASS expect-order: step 1 of 2 matched: slider moved",
				"FAIL expect-order: step 2 of 2 has no record after the one for step 1: slider moved",
			},
			code: 1,
		},
		{
			name:    "end of journal is not a blank record",
			journal: "2026-12-15T10:00:01Z apptrol[4242]: slider moved\n",
			args:    []string{"--expect-order", "slider moved", "--expect-order", "^$"},
			want: []string{
				"PASS expect-order: step 1 of 2 matched: slider moved",
				"FAIL expect-order: step 2 of 2 has no record after the one for step 1: ^$",
			},
			code: 1,
		},
		{
			name: "channels that disagree fail rather than average",
			sinkInputs: "Sink Input #97\n" +
				"\tDriver: PipeWire\n" +
				"\tVolume: front-left: 39322 /  60%, front-right: 45875 /  70%\n" +
				"\tMute: no\n" +
				"\tCorked: no\n" +
				"\tapplication.name = \"" + toneA + "\"\n",
			args: []string{"--expect-stream-volume", toneA + "=65%±5"},
			want: []string{"FAIL expect-volume stream " + toneA + ": the channels disagree: 60%, 70%"},
			code: 1,
		},
		{
			name: "a volume without a percent",
			sinkInputs: "Sink Input #97\n" +
				"\tDriver: PipeWire\n" +
				"\tVolume: front-left: 65536\n" +
				"\tMute: no\n" +
				"\tCorked: no\n" +
				"\tapplication.name = \"" + toneA + "\"\n",
			args: []string{"--expect-stream-volume", toneA + "=100%"},
			want: []string{"FAIL expect-volume stream " + toneA + ": expected one Volume line with a percent for each channel"},
			code: 1,
		},
		{
			name: "a percent in stream metadata is not the volume",
			sinkInputs: "Sink Input #97\n" +
				"\tVolume: front-left: 65536\n" +
				"\tapplication.name = \"" + toneA + "\"\n" +
				"\tmedia.name = \"Test tone 100%\"\n",
			args: []string{"--expect-stream-volume", toneA + "=100%"},
			want: []string{"FAIL expect-volume stream " + toneA + ": expected one Volume line with a percent for each channel"},
			code: 1,
		},
		{
			name: "two streams with one name are ambiguous",
			sinkInputs: "Sink Input #97\n\tMute: no\n\tapplication.name = \"" + toneA + "\"\n\n" +
				"Sink Input #98\n\tMute: yes\n\tapplication.name = \"" + toneA + "\"\n",
			args: []string{"--expect-stream-mute", toneA + "=no"},
			want: []string{"FAIL expect-mute stream " + toneA + ": more than one sink input with this application.name"},
			code: 1,
		},
		{
			name: "a Mute line that is neither yes nor no",
			sinkInputs: "Sink Input #97\n" +
				"\tDriver: PipeWire\n" +
				"\tVolume: front-left: 65536 / 100%\n" +
				"\tMute: maybe\n" +
				"\tCorked: no\n" +
				"\tapplication.name = \"" + toneA + "\"\n",
			args: []string{"--expect-stream-mute", toneA + "=no"},
			want: []string{"FAIL expect-mute stream " + toneA + ": the Mute line is neither yes nor no: maybe"},
			code: 1,
		},
		{
			name:      "a sink volume without a percent",
			overrides: map[string]string{"APPTROL_TEST_SINK_VOLUME_ANSWER": "Volume: front-left: 65536\n"},
			args:      []string{"--expect-sink-volume", "apptrol-test-mic-sink=100%"},
			want:      []string{"FAIL expect-volume sink apptrol-test-mic-sink: expected one Volume line with a percent for each channel"},
			code:      1,
		},
		{
			name:      "a sink without any Mute line",
			overrides: map[string]string{"APPTROL_TEST_SINK_MUTE_ANSWER": "no Mute here\n"},
			args:      []string{"--expect-sink-mute", "apptrol-test-mic-sink=no"},
			want:      []string{"FAIL expect-mute sink apptrol-test-mic-sink: there is no Mute line"},
			code:      1,
		},
		{
			name:      "conflicting mute lines",
			overrides: map[string]string{"APPTROL_TEST_SINK_MUTE_ANSWER": "Mute: no\nMute: yes\n"},
			args:      []string{"--expect-sink-mute", "apptrol-test-mic-sink=no"},
			want:      []string{"FAIL expect-mute sink apptrol-test-mic-sink: more than one Mute line"},
			code:      1,
		},
		{
			name:      "a decimal at the tolerance boundary",
			overrides: map[string]string{"APPTROL_TEST_SINK_VOLUME_ANSWER": "Volume: front-left: 49349 / 75.3% / -7.39 dB\n"},
			args:      []string{"--expect-sink-volume", "apptrol-test-mic-sink=75.1%±0.2"},
			want:      []string{"PASS expect-volume sink apptrol-test-mic-sink: got 75.3%, expected 75.1%±0.2"},
		},
		{
			name:      "pactl cannot answer the volume",
			overrides: map[string]string{"APPTROL_TEST_PACTL_FAIL": "get-sink-volume"},
			args:      []string{"--expect-sink-volume", "apptrol-test-mic-sink=100%"},
			want:      []string{"FAIL expect-volume sink apptrol-test-mic-sink: pactl get-sink-volume failed"},
			code:      1,
		},
		{
			name:      "pactl cannot list the sink inputs",
			overrides: map[string]string{"APPTROL_TEST_PACTL_FAIL": "list"},
			args:      []string{"--expect-stream-volume", toneA + "=100%"},
			want:      []string{"FAIL expect-volume stream " + toneA + ": pactl could not list sink inputs"},
			code:      1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newScriptEnv(t)
			if tc.journal != "" {
				e.write(t, e.journalFile, tc.journal, 0o644)
			}
			if tc.sinkInputs != "" {
				e.write(t, e.sinkInputs, tc.sinkInputs, 0o644)
			}
			for key, value := range tc.overrides {
				e.set(key, value)
			}
			if tc.tweak != nil {
				tc.tweak(t, e)
			}
			out, code := e.run(t, "release-helper.sh", append([]string{"check", "--since", "cursor-1"}, tc.args...)...)
			if code != tc.code {
				t.Errorf("check exited %d, want %d:\n%s", code, tc.code, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out, want) {
					t.Errorf("check output lacks %q:\n%s", want, out)
				}
			}
			if !strings.Contains(out, "SUMMARY: ") {
				t.Errorf("check output has no summary:\n%s", out)
			}
		})
	}
}

// TestReleaseHelperCheckReusesTheEvidenceData proves the assertions share
// the pactl answers the evidence flags read: every question is asked once
// per run, so an assertion and the evidence line of the same target can
// never disagree about the live state.
func TestReleaseHelperCheckReusesTheEvidenceData(t *testing.T) {
	e := newScriptEnv(t)
	out, code := e.run(t, "release-helper.sh", "check", "--since", "cursor-1",
		"--stream", toneA,
		"--expect-stream-volume", toneA+"=100%",
		"--expect-stream-mute", toneA+"=no",
		"--sink", "apptrol-test-mic-sink",
		"--expect-sink-volume", "apptrol-test-mic-sink=100%",
		"--expect-sink-mute", "apptrol-test-mic-sink=no",
		"--source", "apptrol-test-mic",
		"--expect-source-volume", "apptrol-test-mic=50%",
		"--expect-source-mute", "apptrol-test-mic=yes")
	if code != 0 {
		t.Fatalf("check exited %d:\n%s", code, out)
	}
	for _, want := range []string{
		"PASS expect-volume stream " + toneA + ": got 100%, expected 100%",
		"PASS expect-mute stream " + toneA + ": got no, expected no",
		"PASS expect-volume sink apptrol-test-mic-sink: got 100%, expected 100%",
		"PASS expect-mute sink apptrol-test-mic-sink: got no, expected no",
		"PASS expect-volume source apptrol-test-mic: got 50%, expected 50%",
		"PASS expect-mute source apptrol-test-mic: got yes, expected yes",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check output lacks %q:\n%s", want, out)
		}
	}
	pactl := e.read(t, e.pactlLog)
	for _, question := range []string{
		"pactl list sink-inputs",
		"pactl get-sink-volume apptrol-test-mic-sink",
		"pactl get-sink-mute apptrol-test-mic-sink",
		"pactl get-default-sink",
		"pactl get-source-volume apptrol-test-mic",
		"pactl get-source-mute apptrol-test-mic",
		"pactl get-default-source",
	} {
		if n := strings.Count(pactl, question+"\n"); n != 1 {
			t.Errorf("pactl was asked %q %d times, want once:\n%s", question, n, pactl)
		}
	}
}

// TestHW08_ReleaseCheckRequiresRealControllerRecords (HW-08, ADR 0031)
// runs the case's exact patterns against both journald formats.
func TestHW08_ReleaseCheckRequiresRealControllerRecords(t *testing.T) {
	doc := string(readRepoFile(t, "docs", "testing", "cases", "hw.md"))
	patterns := regexp.MustCompile("--expect-order '([^']+)'").FindAllStringSubmatch(doc, -1)
	if len(patterns) != 2 {
		t.Fatalf("the case has %d ordered patterns, want 2", len(patterns))
	}
	const header = "2026-12-15T10:00:02Z host apptrol[4242]: "
	const device = " apptrol.controller.device=apptrol-test-controller\n"
	const disconnected = "controller disconnected"
	const connected = "controller connected"
	for _, tc := range []struct {
		name, journal string
		code          int
	}{
		{"text records", header + "INFO " + disconnected + device + header + "INFO " + connected + device, 0},
		{"logfmt records", header + "level=info msg=\"" + disconnected + "\"" + device +
			header + "time=2026-12-15T10:00:02Z level=info msg=\"" + connected + "\"" + device, 0},
		{"embedded text", header + "INFO configuration reloaded detail=\"" + header + "INFO " +
			disconnected + strings.TrimSuffix(device, "\n") + "\"\n" + header + "INFO " + connected + device, 1},
		{"message-like attribute", header + "level=info msg=\"configuration reloaded\" detail=msg=\"" +
			disconnected + "\"" + device + header + "INFO " + connected + device, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newScriptEnv(t)
			e.write(t, e.journalFile, tc.journal, 0o644)
			out, code := e.run(t, "release-helper.sh", "check", "--since", "cursor-1",
				"--expect-order", patterns[0][1], "--expect-order", patterns[1][1])
			if code != tc.code {
				t.Errorf("check exited %d, want %d:\n%s", code, tc.code, out)
			}
		})
	}
}

// TestReleaseHelperCaseChecksAnchorTheFullMessage runs the documented release
// checks of the three case files (#342, ADR 0031) — with the argument
// grouping their commands quote, --allow-errors included — against fake
// journals. The patterns anchor on the full message field of both journald
// formats (LOG-04): journalctl prefixes each record with a timestamp and a
// host and then `apptrol[<pid>]: `; after that the text format carries
// `LEVEL message apptrol.attr=…` — so the anchor starts at the beginning of
// the line and stops before the first quoted attribute value — and logfmt
// carries the message as a complete `msg="…"` field. Neither branch can
// start inside a record's textual attribute, and an opposite message that
// only contains the expected words — the "not connected to the audio
// server" error text, an "unmuted outside Apptrol" (and its solo variant),
// the "solo on an app that is not playing" warning — does not satisfy them
// either. Each case file's documented command is compared byte for byte,
// so a loosened pattern or grouping fails here too.
func TestReleaseHelperCaseChecksAnchorTheFullMessage(t *testing.T) {
	anchor := func(message string) string {
		return `^[^"]*apptrol(\[[0-9]+\])?: (DEBUG|INFO|WARN|ERROR) ` + message + `( [a-z.]+=|$)|(^| )msg="` + message + `"( |$)`
	}
	connected, muted := anchor("connected to the audio server"), anchor("muted outside Apptrol")
	unmuted, soloOn := anchor("unmuted outside Apptrol"), anchor("solo on")

	// One journal line as journalctl prints it: the prefix, then the record
	// in the text format (level, message, attributes) or the logfmt format.
	textLine := func(level, message, attrs string) string {
		return "2026-12-15T10:00:02Z host apptrol[4242]: " + level + " " + message + " " + attrs + "\n"
	}
	logfmtLine := func(level, message, attrs string) string {
		return "2026-12-15T10:00:02Z host apptrol[4242]: level=" + level + ` msg="` + message + `" ` + attrs + "\n"
	}
	// An unrelated record whose textual attribute carries a message-like
	// value: a whole record embedded in a quoted attribute (text), and an
	// attribute value that carries the message field's bytes without being
	// the message field (logfmt — malformed on purpose, to pin the field
	// boundary).
	embedded := func(message string) string {
		return textLine("INFO", "configuration reloaded",
			`apptrol.component=config exception.message="unreadable line: apptrol[4242]: INFO `+message+` apptrol.component=mixer"`)
	}
	msgShaped := func(message string) string {
		return logfmtLine("info", "configuration reloaded",
			`apptrol.component=config apptrol.player_evidence=msg="`+message+`"`)
	}

	const audioAttrs = `apptrol.component=audio error.type=audio_change_failed exception.message="not connected to the audio server"`
	const lostAttrs = `apptrol.component=audio error.type=audio_connection_lost exception.message="connection lost"`
	const serverAttrs = `apptrol.component=audio apptrol.audio.server="pulseaudio 17.0"`
	const mixerAttrs = "apptrol.component=mixer apptrol.layout=default apptrol.control=slider1 " +
		"apptrol.app.id=apptrol-test-a apptrol.app.name=apptrol-test-a apptrol.app.type=app"
	const soloAttrs = mixerAttrs + " apptrol.button=S1"
	const warningAttrs = mixerAttrs + " apptrol.solo.app_state=not_running"

	// The solo check names both test streams; the stub's default data holds
	// only tone A, so its scenarios get sink inputs with both.
	bothTones := "Sink Input #97\n" +
		"\tDriver: PipeWire\n" +
		"\tVolume: front-left: 65536 / 100%\n" +
		"\tMute: no\n" +
		"\tCorked: no\n" +
		"\tapplication.name = \"apptrol-test-a\"\n" +
		"\n" +
		"Sink Input #99\n" +
		"\tDriver: PipeWire\n" +
		"\tVolume: front-left: 32768 / 50%\n" +
		"\tMute: no\n" +
		"\tCorked: no\n" +
		"\tapplication.name = \"apptrol-test-b\"\n"

	// A window is one fake journal the stub journalctl answers with, and
	// what the documented check must report about it.
	type window struct {
		name       string
		journal    string
		sinkInputs string // "" keeps the stub's default stream data
		code       int
		want       []string
	}
	for _, ck := range []struct {
		name      string
		caseFile  string
		quoted    string // the documented arguments, byte for byte as the case file quotes them
		args      []string
		scenarios []window
	}{
		{
			name:     "state",
			caseFile: "state.md",
			quoted: "check --allow-errors --expect-log 'lost the connection to the audio server' " +
				"--expect-log '" + connected + "'",
			args: []string{
				"--allow-errors",
				"--expect-log", "lost the connection to the audio server",
				"--expect-log", connected,
			},
			scenarios: []window{
				{
					name: "the not-connected error text does not satisfy the reconnect (text)",
					journal: textLine("ERROR", "lost the connection to the audio server; reconnecting", lostAttrs) +
						textLine("DEBUG", "audio change not applied", audioAttrs),
					code: 1,
					want: []string{
						"SKIP errors: ERROR lines allowed for this step",
						"PASS expect-log: matched: lost the connection to the audio server",
						"FAIL expect-log: not in the journal: " + connected,
					},
				},
				{
					name: "the not-connected error text does not satisfy the reconnect (logfmt)",
					journal: logfmtLine("error", "lost the connection to the audio server; reconnecting", lostAttrs) +
						logfmtLine("debug", "audio change not applied", audioAttrs),
					code: 1,
					want: []string{
						"SKIP errors: ERROR lines allowed for this step",
						"PASS expect-log: matched: lost the connection to the audio server",
						"FAIL expect-log: not in the journal: " + connected,
					},
				},
				{
					name: "a reconnect satisfies it (text)",
					journal: textLine("ERROR", "lost the connection to the audio server; reconnecting", lostAttrs) +
						textLine("INFO", "connected to the audio server", serverAttrs),
					code: 0,
					want: []string{
						"SKIP errors: ERROR lines allowed for this step",
						"PASS expect-log: matched: lost the connection to the audio server",
						"PASS expect-log: matched: " + connected,
					},
				},
				{
					name: "a reconnect satisfies it (logfmt)",
					journal: logfmtLine("error", "lost the connection to the audio server; reconnecting", lostAttrs) +
						logfmtLine("info", "connected to the audio server", serverAttrs),
					code: 0,
					want: []string{
						"SKIP errors: ERROR lines allowed for this step",
						"PASS expect-log: matched: lost the connection to the audio server",
						"PASS expect-log: matched: " + connected,
					},
				},
				{
					name:    "a record embedded in a textual attribute does not satisfy it (text)",
					journal: embedded("connected to the audio server"),
					code:    1,
					want:    []string{"FAIL expect-log: not in the journal: " + connected},
				},
				{
					name:    "a msg-shaped attribute value does not satisfy it (logfmt)",
					journal: msgShaped("connected to the audio server"),
					code:    1,
					want:    []string{"FAIL expect-log: not in the journal: " + connected},
				},
			},
		},
		{
			name:     "mute",
			caseFile: "mute.md",
			quoted: "check --expect-log '" + muted + "' --expect-log '" + unmuted +
				"' --stream apptrol-test-a --source apptrol-test-mic",
			args: []string{
				"--expect-log", muted,
				"--expect-log", unmuted,
				"--stream", toneA,
				"--source", "apptrol-test-mic",
			},
			scenarios: []window{
				{
					name:    "an unmute alone does not satisfy the mute expectation (text)",
					journal: textLine("INFO", "unmuted outside Apptrol", mixerAttrs),
					code:    1,
					want: []string{
						"FAIL expect-log: not in the journal: " + muted,
						"PASS expect-log: matched: " + unmuted,
					},
				},
				{
					name:    "an unmute alone does not satisfy the mute expectation (logfmt)",
					journal: logfmtLine("info", "unmuted outside Apptrol", mixerAttrs),
					code:    1,
					want: []string{
						"FAIL expect-log: not in the journal: " + muted,
						"PASS expect-log: matched: " + unmuted,
					},
				},
				{
					name:    "the solo variant does not satisfy the unmute expectation (text)",
					journal: textLine("INFO", "unmuted outside Apptrol, but solo keeps it silent", mixerAttrs),
					code:    1,
					want: []string{
						"FAIL expect-log: not in the journal: " + muted,
						"FAIL expect-log: not in the journal: " + unmuted,
					},
				},
				{
					name:    "the solo variant does not satisfy the unmute expectation (logfmt)",
					journal: logfmtLine("info", "unmuted outside Apptrol, but solo keeps it silent", mixerAttrs),
					code:    1,
					want: []string{
						"FAIL expect-log: not in the journal: " + muted,
						"FAIL expect-log: not in the journal: " + unmuted,
					},
				},
				{
					name:    "an outside mute and unmute satisfy it (text)",
					journal: textLine("INFO", "muted outside Apptrol", mixerAttrs) + textLine("INFO", "unmuted outside Apptrol", mixerAttrs),
					code:    0,
					want: []string{
						"PASS expect-log: matched: " + muted,
						"PASS expect-log: matched: " + unmuted,
						"PASS stream apptrol-test-a:",
						"PASS source apptrol-test-mic:",
					},
				},
				{
					name:    "an outside mute and unmute satisfy it (logfmt)",
					journal: logfmtLine("info", "muted outside Apptrol", mixerAttrs) + logfmtLine("info", "unmuted outside Apptrol", mixerAttrs),
					code:    0,
					want: []string{
						"PASS expect-log: matched: " + muted,
						"PASS expect-log: matched: " + unmuted,
						"PASS stream apptrol-test-a:",
						"PASS source apptrol-test-mic:",
					},
				},
				{
					name:    "a record embedded in a textual attribute does not satisfy it (text)",
					journal: embedded("muted outside Apptrol"),
					code:    1,
					want:    []string{"FAIL expect-log: not in the journal: " + muted},
				},
				{
					name:    "a msg-shaped attribute value does not satisfy it (logfmt)",
					journal: msgShaped("muted outside Apptrol"),
					code:    1,
					want:    []string{"FAIL expect-log: not in the journal: " + muted},
				},
			},
		},
		{
			name:     "solo",
			caseFile: "solo.md",
			quoted: "check --expect-log '" + soloOn + "' --expect-log 'solo moved' --expect-log 'solo off' " +
				"--stream apptrol-test-a --stream apptrol-test-b",
			args: []string{
				"--expect-log", soloOn,
				"--expect-log", "solo moved",
				"--expect-log", "solo off",
				"--stream", toneA,
				"--stream", toneB,
			},
			scenarios: []window{
				{
					name:       "the inactive-app warning does not satisfy the solo-on expectation (text)",
					journal:    textLine("INFO", "solo on an app that is not playing; every other app is silent", warningAttrs),
					sinkInputs: bothTones,
					code:       1,
					want:       []string{"FAIL expect-log: not in the journal: " + soloOn},
				},
				{
					name:       "the inactive-app warning does not satisfy the solo-on expectation (logfmt)",
					journal:    logfmtLine("info", "solo on an app that is not playing; every other app is silent", warningAttrs),
					sinkInputs: bothTones,
					code:       1,
					want:       []string{"FAIL expect-log: not in the journal: " + soloOn},
				},
				{
					name: "all three transitions satisfy it (text)",
					journal: textLine("INFO", "solo on", soloAttrs) +
						textLine("INFO", "solo moved", soloAttrs) +
						textLine("INFO", "solo off", soloAttrs),
					sinkInputs: bothTones,
					code:       0,
					want: []string{
						"PASS expect-log: matched: " + soloOn,
						"PASS expect-log: matched: solo moved",
						"PASS expect-log: matched: solo off",
						"PASS stream apptrol-test-a:",
						"PASS stream apptrol-test-b:",
					},
				},
				{
					name: "all three transitions satisfy it (logfmt)",
					journal: logfmtLine("info", "solo on", soloAttrs) +
						logfmtLine("info", "solo moved", soloAttrs) +
						logfmtLine("info", "solo off", soloAttrs),
					sinkInputs: bothTones,
					code:       0,
					want: []string{
						"PASS expect-log: matched: " + soloOn,
						"PASS expect-log: matched: solo moved",
						"PASS expect-log: matched: solo off",
						"PASS stream apptrol-test-a:",
						"PASS stream apptrol-test-b:",
					},
				},
				{
					name:       "a record embedded in a textual attribute does not satisfy it (text)",
					journal:    embedded("solo on"),
					sinkInputs: bothTones,
					code:       1,
					want:       []string{"FAIL expect-log: not in the journal: " + soloOn},
				},
				{
					name:       "a msg-shaped attribute value does not satisfy it (logfmt)",
					journal:    msgShaped("solo on"),
					sinkInputs: bothTones,
					code:       1,
					want:       []string{"FAIL expect-log: not in the journal: " + soloOn},
				},
			},
		},
	} {
		if !strings.Contains(string(readRepoFile(t, "docs", "testing", "cases", ck.caseFile)), ck.quoted) {
			t.Errorf("%s does not quote its documented check as:\n%s", ck.caseFile, ck.quoted)
		}
		for _, sc := range ck.scenarios {
			t.Run(ck.name+"/"+sc.name, func(t *testing.T) {
				e := newScriptEnv(t)
				e.write(t, e.journalFile, sc.journal, 0o644)
				if sc.sinkInputs != "" {
					e.write(t, e.sinkInputs, sc.sinkInputs, 0o644)
				}
				out, code := e.run(t, "release-helper.sh", append([]string{"check", "--since", "cursor-1"}, ck.args...)...)
				if code != sc.code {
					t.Errorf("check exited %d, want %d:\n%s", code, sc.code, out)
				}
				for _, want := range sc.want {
					if !strings.Contains(out, want) {
						t.Errorf("check output lacks %q:\n%s", want, out)
					}
				}
			})
		}
	}
}

// TestReleaseHelperCheckNeedsACursor checks check's guard: with no --since and
// no cursor saved by mark, it refuses instead of reading the whole journal.
func TestReleaseHelperCheckNeedsACursor(t *testing.T) {
	e := newScriptEnv(t)

	out, code := e.run(t, "release-helper.sh", "check", "--expect-log", "anything")
	if code == 0 {
		t.Fatalf("check without a cursor succeeded:\n%s", out)
	}
	if !strings.Contains(out, "run mark first") {
		t.Errorf("the refusal does not point at mark:\n%s", out)
	}
}

// TestApplyFixtureUsage checks the CLI contract of #226: unknown words,
// --tone without a value and malformed combinations are usage errors (exit
// 2), never a guess.
func TestApplyFixtureUsage(t *testing.T) {
	e := newScriptEnv(t)
	for _, args := range [][]string{
		{},
		{"--tone"},
		{"--tone", "c"},
		{"two-apps", "--tone"},
		{"two-apps", "--tone", "c"},
		{"two-apps", "extra"},
		{"-x"},
		{"no-such-fixture"},
	} {
		if out, code := e.run(t, "apply-fixture.sh", args...); code != 2 {
			t.Errorf("apply-fixture.sh %s exited %d, want usage (2):\n%s", strings.Join(args, " "), code, out)
		}
	}
}

// TestApplyFixtureRequiresOnlyTheToolsItUses checks #226's dependency rule:
// a silent fixture needs pactl and systemctl but not mpv; mpv is demanded
// only when a tone is actually asked for.
func TestApplyFixtureRequiresOnlyTheToolsItUses(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)
	if err := os.Remove(filepath.Join(e.bin, "mpv")); err != nil {
		t.Fatal(err)
	}

	out, code := e.run(t, "apply-fixture.sh", "two-apps")
	if code != 0 {
		t.Errorf("a silent fixture still required mpv:\n%s", out)
	}
	out, code = e.run(t, "apply-fixture.sh", "two-apps", "--tone", "a")
	if code == 0 {
		t.Fatalf("--tone a without mpv succeeded:\n%s", out)
	}
	if !strings.Contains(out, "mpv is needed but not installed") {
		t.Errorf("the missing-tool message is wrong:\n%s", out)
	}
	if calls := e.mpvCalls(t); len(calls) != 0 {
		t.Errorf("mpv was still called: %v", calls)
	}
}

// TestReleaseHelperUsage checks missing flag values and unknown subcommands:
// exit 2 and visible usage text on stderr (never swallowed inside $()).
func TestReleaseHelperUsage(t *testing.T) {
	e := newScriptEnv(t)
	for _, args := range [][]string{
		{},
		{"unknown"},
		{"preflight", "--deb"},
		{"preflight", "--unknown"},
		{"mark", "extra"},
		{"check", "--since"},
		{"check", "--expect-log"},
		{"check", "--forbid-log"},
		{"check", "--stream"},
		{"check", "--sink"},
		{"check", "--source"},
		{"check", "--expect-status"},
		{"check", "--expect-status", ""},
		{"check", "--since", "cursor-1", "--expect-status", "wrong", "--expect-status", "v9.9.9-test · 2 apps, 1 input, 1 controller"},
		{"check", "--expect-order"},
		{"check", "--since", "cursor-1", "--expect-order", "["},
		{"check", "--since", "cursor-1", "--forbid-log", "["},
		{"check", "--expect-stream-volume"},
		{"check", "--expect-stream-volume", "apptrol-test-a=65"},
		{"check", "--expect-stream-volume", "apptrol-test-a=-5%"},
		{"check", "--expect-stream-volume", "=65%"},
		{"check", "--expect-stream-volume", "two words=65%"},
		{"check", "--expect-stream-volume", "apptrol-test-a=65%x"},
		{"check", "--expect-stream-volume", "apptrol-test-a=65%±"},
		{"check", "--expect-stream-mute", "apptrol-test-a=maybe"},
		{"check", "--expect-sink-volume", "apptrol-test-mic-sink=abc%"},
		{"check", "--expect-sink-mute"},
		{"check", "--expect-source-volume", "apptrol-test-mic"},
		{"check", "--expect-source-mute", "apptrol-test-mic"},
	} {
		out, code := e.run(t, "release-helper.sh", args...)
		if code != 2 {
			t.Errorf("release-helper.sh %s exited %d, want 2:\n%s", strings.Join(args, " "), code, out)
		}
		if !strings.Contains(out, "usage:") {
			t.Errorf("release-helper.sh %s printed no usage text:\n%s", strings.Join(args, " "), out)
		}
	}
}

// TestReleaseHelperCheckJournalFailureAndMissingStatus guards two subtle failure
// modes: journalctl failure skips journal-dependent checks instead of falsely
// passing them, and a trailing quoted journal line never masquerades as Status:.
func TestReleaseHelperCheckJournalFailureAndMissingStatus(t *testing.T) {
	e := newScriptEnv(t)
	e.set("APPTROL_TEST_JOURNAL_FAIL", "1")
	e.write(t, e.statusText, "", 0o644)
	e.write(t, e.serviceStatus, "● apptrol.service\n   Active: active (running)\nDec 15 10:00:00 host apptrol[42]: INFO output matched apptrol.device.description=\"USB Headset\"\n", 0o644)

	out, code := e.run(t, "release-helper.sh", "check", "--since", "cursor-1",
		"--expect-log", "anything", "--forbid-log", "bad",
		"--expect-order", "ordered", "--status")
	if code == 0 {
		t.Fatalf("expected failure when journalctl fails and Status line is missing:\n%s", out)
	}
	for _, want := range []string{
		"FAIL journal:",
		"SKIP errors:",
		"SKIP expect-log:",
		"SKIP forbid-log:",
		"SKIP expect-order: journal was not read: ordered",
		"FAIL status: the service shows no Status line",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, notWant := range []string{"PASS errors:", "PASS forbid-log:", "PASS status:", "USB Headset"} {
		if strings.Contains(out, notWant) {
			t.Errorf("output unexpectedly contains %q:\n%s", notWant, out)
		}
	}
}

// TestApplyFixtureLeadingZeroWaitIsDecimal ensures APPTROL_TEST_TONE_WAIT=08
// does not fail bash arithmetic as an invalid octal number.
func TestApplyFixtureLeadingZeroWaitIsDecimal(t *testing.T) {
	e := newScriptEnv(t)
	e.installOwnSetup(t)
	e.set("APPTROL_TEST_TONE_WAIT", "08")

	out, code := e.run(t, "apply-fixture.sh", "two-apps", "--tone", "a")
	if code != 0 {
		t.Fatalf("apply-fixture.sh with APPTROL_TEST_TONE_WAIT=08 exited %d:\n%s", code, out)
	}
}
