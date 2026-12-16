#!/usr/bin/env bash
# Puts a test fixture in place for the manual test cases (ADR 0031):
#
#   docs/testing/apply-fixture.sh <fixture> [--tone a|b|both|off]
#       e.g. two-apps; see docs/testing/fixtures/. Silent by default: no test
#       tone is started unless --tone asks for one (#226). Any run first stops
#       the tones of an earlier run, starts the virtual microphone and Apptrol.
#   docs/testing/apply-fixture.sh --tone a|b|both|off
#       Switches the test tones only. It refuses to run unless a fixture is
#       applied, so it can never start tones against your own configuration.
#   docs/testing/apply-fixture.sh --restore
#       Puts your own configuration back.
#
# The first time, your config.toml and state.json are moved aside (*.before-test); they
# are never overwritten by a later run. Each fixture starts with an empty saved state.
# A virtual microphone (apptrol-test-mic) is always created; the optional test tones
# (mpv, as apptrol-test-a and apptrol-test-b) are the owner-approved gentle ones.
# --restore stops them, removes the fixture's test log file and puts both files back.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
conf_dir=${XDG_CONFIG_HOME:-$HOME/.config}/apptrol
state_dir=${XDG_STATE_HOME:-$HOME/.local/state}/apptrol
run_dir=${XDG_RUNTIME_DIR:?XDG_RUNTIME_DIR is not set; run this in your desktop session}/apptrol-test
config=$conf_dir/config.toml
state=$state_dir/state.json
backup_suffix=.before-test
none_marker=.none # the backup of a file that did not exist
tone_a=apptrol-test-a
tone_b=apptrol-test-b
tone_wait=${APPTROL_TEST_TONE_WAIT:-1} # seconds to wait for mpv to come alive
case $tone_wait in ''|*[!0-9]*) tone_wait=1 ;; esac # only whole numbers, never a command

say() { printf '==> %s\n' "$*"; }
die() { printf 'apply-fixture: %s\n' "$*" >&2; exit 1; }

usage() {
	echo "usage: $0 <fixture> [--tone a|b|both|off]"
	echo "       $0 --tone a|b|both|off"
	echo "       $0 --restore"
	echo "fixtures:"
	for f in "$here"/fixtures/*.toml; do echo "  $(basename "$f" .toml)"; done
	echo "tones: a = soft rain, b = gentle hum, both, off (default; --restore takes no --tone)"
	exit 2
}

# backup moves a file aside, once; a missing file gets a marker instead.
backup() {
	local file=$1
	if [[ -e $file$backup_suffix || -e $file$backup_suffix$none_marker ]]; then
		return # already saved by an earlier run: never overwrite it
	fi
	if [[ -e $file ]]; then
		mv -- "$file" "$file$backup_suffix"
		say "saved your $(basename "$file") as $(basename "$file$backup_suffix")"
	else
		mkdir -p -- "$(dirname "$file")"
		touch -- "$file$backup_suffix$none_marker"
	fi
}

# restore puts a file back from its backup, or removes it if there was none.
restore() {
	local file=$1
	if [[ -e $file$backup_suffix ]]; then
		mv -f -- "$file$backup_suffix" "$file"
		say "put your $(basename "$file") back"
	elif [[ -e $file$backup_suffix$none_marker ]]; then
		rm -f -- "$file" "$file$backup_suffix$none_marker"
		say "removed the test $(basename "$file") (you had none)"
	fi
}

# A pidfile only counts while its PID is still our own tone's mpv: both its
# process name and its command line must name the tone. A number that some
# other process has taken over since (or your own mpv) is never touched.
is_our_mpv() {
	local pid=$1 name=$2 args
	[[ $pid =~ ^[0-9]+$ ]] || return 1
	[[ $(ps -p "$pid" -o comm= 2>/dev/null) == mpv ]] || return 1
	args=$(ps -p "$pid" -o args= 2>/dev/null) || return 1
	case $args in
	*" --audio-client-name=$name" | *" --audio-client-name=$name "*) return 0 ;;
	*) return 1 ;;
	esac
}

# start_tone starts one tone's mpv and records its PID. It fails when the
# process does not come up as ours within the wait, so a broken tone can never
# look started. No user config and no scripts: no media player (MPRIS) for the
# tone, the same on every computer.
start_tone() {
	local name=$1 pidfile=$run_dir/$1.pid
	if [[ -e $pidfile ]] && is_our_mpv "$(cat "$pidfile")" "$name"; then
		return 0 # already running from an earlier call
	fi
	rm -f -- "$pidfile" # a stale PID (exited tone, or a recycled one) is not reused
	case $name in
	$tone_a)
		# Soft rain: pink noise, low-passed so only a quiet rumble is left
		# (owner-approved by ear, 2026-12-15, #226).
		setsid mpv --no-config --load-scripts=no --no-video --really-quiet --volume=65 \
			--af='lavfi=[lowpass=f=600]' --audio-client-name="$name" \
			"av://lavfi:anoisesrc=color=pink" >/dev/null 2>&1 &
		;;
	$tone_b)
		# Gentle breathing hum: a 330 Hz sine with a slow, soft tremolo
		# (owner-approved by ear, 2026-12-15, #226).
		setsid mpv --no-config --load-scripts=no --no-video --really-quiet --volume=88 \
			--af='lavfi=[tremolo=f=1.5:d=0.5]' --audio-client-name="$name" \
			"av://lavfi:sine=frequency=330" >/dev/null 2>&1 &
		;;
	*) die "unknown test tone $name" ;;
	esac
	echo $! >"$pidfile"
	# mpv can need a moment before it is visible to ps; poll briefly instead of
	# sleeping a fixed second, so a dead tone is noticed at once (and tests
	# stay fast). APPTROL_TEST_TONE_WAIT shortens the wait; it is a number.
	local waited=$((10#$tone_wait * 10))
	until is_our_mpv "$!" "$name"; do
		if ((waited-- == 0)); then
			kill "$!" 2>/dev/null || true # ours, but not alive as our tone
			rm -f -- "$pidfile"
			return 1
		fi
		sleep 0.1
	done
	say "started test tone $name"
}

# stop_tone stops one tone, but only if its pidfile really holds our own mpv;
# a PID that another process has taken over is left alone and just forgotten.
stop_tone() {
	local name=$1 pidfile=$run_dir/$1.pid pid
	[[ -e $pidfile ]] || return 0
	if pid=$(cat "$pidfile") && is_our_mpv "$pid" "$name"; then
		kill "$pid" || true # the tone can exit between the check and the kill
		say "stopped test tone $name"
	fi
	rm -f -- "$pidfile"
}

stop_tones() {
	stop_tone "$tone_a"
	stop_tone "$tone_b"
}

# apply_tones makes exactly the given set of tones run, starting what is
# missing and stopping what is not wanted. If a tone fails to start, the tones
# this call started are stopped again (atomic rollback), so a half-applied
# set never survives.
apply_tones() {
	local want=$1 had_a=0
	case $want in
	off)
		stop_tones
		return 0
		;;
	a)
		stop_tone "$tone_b"
		start_tone "$tone_a" || die "$tone_a did not start (is mpv installed?)"
		;;
	b)
		stop_tone "$tone_a"
		start_tone "$tone_b" || die "$tone_b did not start (is mpv installed?)"
		say "hearing safety: keep the system volume around 20 %"
		;;
	both)
		if [[ -e $run_dir/$tone_a.pid ]] && is_our_mpv "$(cat "$run_dir/$tone_a.pid")" "$tone_a"; then
			had_a=1 # A was already running; a failure of B must not stop it
		fi
		if ! start_tone "$tone_a"; then
			die "$tone_a did not start (is mpv installed?)"
		fi
		if ! start_tone "$tone_b"; then
			((had_a)) || stop_tone "$tone_a" # undo what this call started
			die "$tone_b did not start (is mpv installed?)"
		fi
		say "hearing safety: keep the system volume around 20 %"
		;;
	*) usage ;;
	esac
}

# The virtual microphone is made as `make test-audio` makes its inputs: a null sink,
# and a source that remaps its monitor (monitors are never matched as inputs).
start_mic() {
	local modules=$run_dir/modules
	[[ -s $modules ]] && return
	{
		pactl load-module module-null-sink sink_name=apptrol-test-mic-sink
		pactl load-module module-remap-source master=apptrol-test-mic-sink.monitor source_name=apptrol-test-mic
	} >"$modules"
	say "created the virtual microphone apptrol-test-mic"
}

stop_mic() {
	local modules=$run_dir/modules id
	[[ -s $modules ]] || return 0
	# Unload in reverse order: the source before the sink it remaps.
	for id in $(tac "$modules"); do pactl unload-module "$id" || true; done
	rm -f -- "$modules"
	say "removed the virtual microphone"
}

fixture_backup_exists() {
	[[ -e $config$backup_suffix || -e $config$backup_suffix$none_marker ]]
}

# mpv is needed only when a tone is actually going to be started (#226).
need() { command -v "$1" >/dev/null || die "$1 is needed but not installed"; }

# ---- argument parsing ------------------------------------------------------

fixture=
tone_set=off
[[ $# -ge 1 ]] || usage
case $1 in
--restore)
	[[ $# -eq 1 ]] || usage # --restore takes nothing else, not even --tone
	mode=restore
	;;
--tone)
	[[ $# -eq 2 ]] || usage
	tone_set=$2
	mode=tone
	;;
-*) usage ;;
*)
	fixture=$1
	mode=fixture
	shift
	if [[ $# -eq 2 && $1 == --tone ]]; then
		shift
		[[ $# -eq 1 ]] || usage
		tone_set=$1
	elif [[ $# -ne 0 ]]; then
		usage
	fi
	;;
esac
case $tone_set in a | b | both | off) ;; *) usage ;; esac

# ---- --restore: put the tester's own setup back ----------------------------

if [[ $mode == restore ]]; then
	fixture_backup_exists || die "nothing to restore: no fixture was applied"
	need systemctl
	need pactl
	systemctl --user stop apptrol
	stop_tones
	stop_mic
	restore "$config"
	restore "$state"
	# The test log files of the full-layout and log-file fixtures (max_files = 2), by
	# name, where the fixtures write them: their path is fixed (~ is expanded,
	# $XDG_STATE_HOME is not). A file that cannot be removed does not stop the restore.
	for name in apptrol-test.log apptrol-test.log.1 apptrol-test.log.2; do
		log_file=$HOME/.local/state/apptrol/$name
		if [[ -L $log_file || ( -e $log_file && ! -f $log_file ) ]]; then
			say "skipped ~/.local/state/apptrol/$name because it is not a regular file" >&2
		elif [[ -f $log_file ]] && ! rm -f -- "$log_file"; then
			say "could not remove ~/.local/state/apptrol/$name; remove it by hand" >&2
		fi
	done
	systemctl --user start apptrol
	say "done: Apptrol runs with your own configuration again"
	exit 0
fi

# ---- --tone without a fixture: switch the tones of the applied fixture ------

if [[ $mode == tone ]]; then
	fixture_backup_exists ||
		die "no fixture is applied; run '$0 <fixture>' first. --tone alone never touches your own configuration"
	[[ $tone_set == off ]] || need mpv
	mkdir -p -- "$run_dir"
	apply_tones "$tone_set"
	case $tone_set in
	a | b | both) say "done: test tone(s) $tone_set of the applied fixture" ;;
	off) say "done: test tones stopped" ;;
	esac
	exit 0
fi

# ---- apply a fixture --------------------------------------------------------

fixture=$here/fixtures/$fixture.toml
[[ -e $fixture ]] || usage
need pactl
need systemctl
[[ $tone_set == off ]] || need mpv # silent fixtures never need mpv (#226)
mkdir -p -- "$run_dir"

stop_tones # always, so tones of an earlier run never leak into the new fixture
systemctl --user stop apptrol # it saves its state when it stops; that goes aside too
backup "$config"
backup "$state"
cp -- "$fixture" "$config"
rm -f -- "$state"
say "applied fixture ${fixture##*/} (tones: $tone_set), with an empty saved state"

start_mic
apply_tones "$tone_set"
systemctl --user start apptrol
say "done: Apptrol runs with fixture ${fixture##*/}; --restore puts your configuration back"
