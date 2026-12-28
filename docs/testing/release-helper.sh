#!/usr/bin/env bash
# The automated part of the manual release tests (ADR 0031): a zero-hardware
# pre-flight over the installed package, and the two live steps that need the
# tester's own session — marking where Apptrol's journal stands, and checking
# what it logged since. Pure Bash, no dependencies beyond Apptrol's own.
#
#   docs/testing/release-helper.sh preflight [--deb <path>] [--no-service] [--skip-check]
#   docs/testing/release-helper.sh mark
#   docs/testing/release-helper.sh check [--since <cursor>] [--expect-log <regex>]...
#        [--forbid-log <regex>]... [--allow-errors] [--stream <name>]...
#        [--sink <name>]... [--source <name>]... [--status]
#        [--expect-status <text>] [--expect-order <regex>]...
#        [--expect-stream-volume <name=percent%[±points>]...] [--expect-stream-mute <name=yes|no>]...
#        [--expect-sink-volume <name=percent%[±points>]...] [--expect-sink-mute <name=yes|no>]...
#        [--expect-source-volume <name=percent%[±points>]...] [--expect-source-mute <name=yes|no>]...
#
# Every result is one line — PASS, FAIL or SKIP, then the check, then the
# detail — so a run record can quote them as they are. The exit status is
# non-zero when any check failed.
#
# The --expect-* assertions go beyond printing evidence: each checks exactly
# the synthetic target it names and fails on wrong, missing, malformed or
# ambiguous evidence, printing the expected and the observed value only —
# never a live log. The volume tolerance is in percentage points of the
# volume pactl shows: apptrol-test-a=65%±5 accepts 60% through 70%.
# --expect-order's regexes must match records in the given order, each
# strictly after the record its predecessor matched — one record can never
# satisfy two steps.
set -euo pipefail

passed=0
failed=0
skipped=0

pass() { printf 'PASS %s: %s\n' "$1" "$2"; passed=$((passed + 1)); }
fail() { printf 'FAIL %s: %s\n' "$1" "$2"; failed=$((failed + 1)); }
skip() { printf 'SKIP %s: %s\n' "$1" "$2"; skipped=$((skipped + 1)); }

# summary ends a subcommand: one line to quote in the run record, and a
# non-zero exit when anything failed. Written as an if, because
# `(( failed > 0 )) && exit 1` would fail the whole script under set -e.
summary() {
	printf 'SUMMARY: %d passed, %d failed, %d skipped\n' "$passed" "$failed" "$skipped"
	if ((failed > 0)); then
		exit 1
	fi
	exit 0
}

die() { printf 'release-helper: %s\n' "$*" >&2; exit 1; }

usage() {
	{
		echo "usage: $0 preflight [--deb <path>] [--no-service] [--skip-check]"
		echo "       $0 mark"
		echo "       $0 check [--since <cursor>] [--expect-log <regex>]..."
		echo "              [--forbid-log <regex>]... [--allow-errors]"
		echo "              [--stream <name>]... [--sink <name>]... [--source <name>]..."
		echo "              [--status] [--expect-status <text>] [--expect-order <regex>]..."
		echo "              [--expect-stream-volume <name=percent%[±points>]...]"
		echo "              [--expect-stream-mute <name=yes|no>]..."
		echo "              [--expect-sink-volume <name=percent%[±points>]...]"
		echo "              [--expect-sink-mute <name=yes|no>]..."
		echo "              [--expect-source-volume <name=percent%[±points>]...]"
		echo "              [--expect-source-mute <name=yes|no>]..."
	} >&2
	exit 2
}

# need takes the next argument, with a value, off the front of "$@".
need_value() {
	[[ $# -ge 2 ]] || usage
	printf '%s' "$2"
}

# The --expect-*-volume and --expect-*-mute value patterns, kept in one
# place so the argument check and the assertion driver cannot disagree
# about what a valid value is: a name without spaces or '=', then a percent
# with an optional tolerance in percentage points, or a yes/no.
volume_value_re='^([^-[:space:]=][^[:space:]=]*)=([0-9]+([.][0-9]+)?)%(±([0-9]+([.][0-9]+)?))?$'
mute_value_re='^([^-[:space:]=][^[:space:]=]*)=(yes|no)$'

# bad_value reports one rejected flag value and then the usage, as a usage
# error: a mistyped assertion must fail the run, never silently mean
# something else.
bad_value() { # $1 the flag, $2 the value, $3 what was wanted
	printf 'release-helper: %s %s: %s\n' "$1" "$2" "$3" >&2
	usage
}

volume_arg_check() { # $1 the flag, $2 the value
	if ! [[ $2 =~ $volume_value_re ]]; then
		bad_value "$1" "$2" "want name=percent% with an optional ±tolerance in percentage points, e.g. apptrol-test-a=65%±5"
	fi
}

mute_arg_check() { # $1 the flag, $2 the value
	if ! [[ $2 =~ $mute_value_re ]]; then
		bad_value "$1" "$2" "want name=yes or name=no, e.g. apptrol-test-a=no"
	fi
}

regex_arg_check() { # $1 flag, $2 expression
	local rc=0
	grep -E -- "$2" /dev/null >/dev/null 2>&1 || rc=$?
	if ((rc > 1)); then
		bad_value "$1" "$2" "want a valid extended regular expression"
	fi
}

# read_status prints the StatusText the service shows, asking systemd for
# the machine-readable property first and then for the Status line of
# systemctl's status output (SVC-13). It returns 1 when the service shows no
# status and 2 when systemctl cannot show the service at all.
read_status() {
	local text
	if text=$(systemctl --user show -p StatusText --value apptrol 2>/dev/null) && [[ -n $text ]]; then
		printf '%s\n' "$text"
		return 0
	fi
	if ! text=$(systemctl --user status apptrol 2>/dev/null); then
		return 2
	fi
	text=$(sed -n 's/^[[:space:]]*Status: "\(.*\)"[[:space:]]*$/\1/p; T; q' <<<"$text")
	[[ -n $text ]] || return 1
	printf '%s\n' "$text"
}

# pactl's answers are memoized per question: the evidence flags and the
# assertions share one reading of the live audio state, so they cannot
# disagree about it, and PipeWire is never asked the same question twice.
# The answers travel in a global, not the function's stdout, because both
# helpers run outside $(): a command substitution would lose the
# memoization to its subshell, and swallow a FAIL line printed on the way.
declare -A pactl_answers=() pactl_answer_rcs=()
pactl_out=
target_text=

# ask_pactl answers one pactl question in the global pactl_out and returns
# pactl's exit status, running each question at most once per run
# (LC_MESSAGES forced, so the labels stay English). It prints no verdict
# line itself.
ask_pactl() {
	local key="$*" out rc=0
	if [[ -z ${pactl_answers["$key"]+x} ]]; then
		out=$(LC_MESSAGES=C pactl "$@" 2>/dev/null) || rc=$?
		pactl_answers["$key"]=$out
		pactl_answer_rcs["$key"]=$rc
	fi
	pactl_out=${pactl_answers["$key"]}
	[[ ${pactl_answer_rcs["$key"]} == 0 ]]
}

# The evidence flag prints the first matching block. Assertions require one
# exact application.name, so a second match cannot hide an unexpected state.
stream_block() { # $1 name, $2 pactl answer, $3 whether to require a unique match
	APPTROL_RELEASE_STREAM="$1" awk -v unique="${3:-0}" '
		BEGIN { RS = ""; name = "application.name = \"" ENVIRON["APPTROL_RELEASE_STREAM"] "\"" }
		!unique && index($0, name) { print; exit }
		unique {
			n = split($0, lines, "\n")
			for (i = 1; i <= n; i++) {
				sub(/^[[:space:]]+/, "", lines[i])
				if (lines[i] == name) {
					block = $0
					count++
				}
			}
		}
		END {
			if (count > 1) exit 2
			if (count == 1) print block
		}
	' <<<"$2"
}

stream_text() { # $1 assertion label, $2 stream name
	if ! ask_pactl list sink-inputs; then
		fail "$1" "pactl could not list sink inputs"
		return 1
	fi
	if ! target_text=$(stream_block "$2" "$pactl_out" 1); then
		fail "$1" "more than one sink input with this application.name"
		return 1
	fi
	if [[ -z $target_text ]]; then
		fail "$1" "no sink input with application.name = \"$2\""
		return 1
	fi
}

# Read only the Volume field. Each comma-separated channel must report a
# percent, even if a different field or channel has the expected number.
distinct_percents() {
	LC_ALL=C awk -F, '
		/^[[:space:]]*Volume:/ {
			if (++volumes > 1) exit 1
			for (i = 1; i <= NF; i++) {
				if ($i !~ /%[[:space:]]*(\/[[:space:]]*-?([0-9]+([.][0-9]+)?|inf)[[:space:]]+dB)?[[:space:]]*$/ ||
				    !match($i, /\/[[:space:]]*[0-9]+([.][0-9]+)?[[:space:]]*%/)) exit 1
				percent = substr($i, RSTART, RLENGTH)
				gsub(/[\/[:space:]%]/, "", percent)
				if (!seen[percent + 0]++) print percent
			}
		}
	' <<<"$1"
}

# in_range says whether an observed percent lies within the tolerance in
# percentage points around the expected one ("" tolerance = exact).
in_range() { # $1 observed, $2 expected, $3 tolerance
	LC_ALL=C awk -v got="$1" -v want="$2" -v tol="${3:-0}" 'BEGIN {
		d = got - want
		if (d < 0) {
			d = -d
		}
		# Subtraction can round a decimal boundary just above its tolerance.
		exit !(d <= tol || (tol > 0 && d - tol < 1e-9))
	}'
}

# assert_volume checks one named target's volume against the expected
# percent: every channel must agree (ambiguous evidence fails), and the
# observed value must lie within the optional ±tolerance in percentage
# points. Only the named target's own numbers are printed, never a log.
assert_volume() { # $1 kind, $2 name, $3 expected percent, $4 tolerance ("" = exact)
	local kind=$1 name=$2 want=$3 tol=$4
	local label="expect-volume $kind $name" text percents got listed
	if [[ $kind == stream ]]; then
		if ! stream_text "$label" "$name"; then
			return
		fi
		text=$target_text
	elif ! ask_pactl "get-$kind-volume" "$name"; then
		fail "$label" "pactl get-$kind-volume failed"
		return
	else
		text=$pactl_out
	fi
	if ! percents=$(distinct_percents "$text") || [[ -z $percents ]]; then
		fail "$label" "expected one Volume line with a percent for each channel"
		return
	fi
	if [[ $(grep -c '' <<<"$percents") -gt 1 ]]; then
		listed=$(sed 's/$/%/' <<<"$percents" | awk 'NR>1{printf ", "} {printf "%s", $0}')
		fail "$label" "the channels disagree: $listed"
		return
	fi
	got=$percents
	local shown="$want%${tol:+±$tol}"
	if in_range "$got" "$want" "$tol"; then
		pass "$label" "got ${got}%, expected $shown"
	else
		fail "$label" "got ${got}%, expected $shown"
	fi
}

# assert_mute checks one named target's mute state: the Mute line must be
# there and be yes or no — anything else is malformed evidence.
assert_mute() { # $1 kind, $2 name, $3 expected (yes or no)
	local kind=$1 name=$2 want=$3
	local label="expect-mute $kind $name" text line value
	if [[ $kind == stream ]]; then
		if ! stream_text "$label" "$name"; then
			return
		fi
		text=$target_text
	elif ! ask_pactl "get-$kind-mute" "$name"; then
		fail "$label" "pactl get-$kind-mute failed"
		return
	else
		text=$pactl_out
	fi
	line=$(grep '^[[:space:]]*Mute:' <<<"$text" || true)
	if [[ -z $line ]]; then
		fail "$label" "there is no Mute line"
		return
	fi
	if [[ $line == *$'\n'* ]]; then
		fail "$label" "more than one Mute line"
		return
	fi
	value=$(sed 's/^[[:space:]]*Mute:[[:space:]]*//; s/[[:space:]]*$//' <<<"$line")
	if [[ $value != yes && $value != no ]]; then
		fail "$label" "the Mute line is neither yes nor no: $value"
		return
	fi
	if [[ $value == "$want" ]]; then
		pass "$label" "got $value, expected $want"
	else
		fail "$label" "got $value, expected $want"
	fi
}

# preflight runs the checks that need no hardware and no session: only the
# installed apptrol, the user service and the shipped package files (#226).
preflight() {
	local deb= no_service=0 skip_check=0 bin= version= installed_version=
	while [[ $# -gt 0 ]]; do
		case $1 in
		--deb) deb=$(need_value "$@"); shift 2 ;;
		--no-service) no_service=1; shift ;;
		--skip-check) skip_check=1; shift ;;
		*) usage ;;
		esac
	done

	# The binary itself: where it resolved from, and which version it is. The
	# version's first token (e.g. v0.2.1, or dev from a plain go build) is what
	# the Status line starts with (SVC-13), so keep it for that check.
	if bin=$(command -v apptrol 2>/dev/null); then
		pass apptrol-path "resolved $bin"
		if version=$(apptrol --version 2>/dev/null); then
			pass apptrol-version "$version"
			installed_version=$(printf '%s\n' "$version" | awk '{print $2}')
		else
			fail apptrol-version "apptrol --version failed"
		fi
	else
		fail apptrol-path "apptrol is not on PATH"
		skip apptrol-version "no apptrol to ask"
	fi

	# The shipped unit, as systemd sees it. Type=notify would make systemd wait
	# for READY=1 that Apptrol never sends (SVC-13, ADR 0007); the Status line
	# needs NotifyAccess=main (SVC-13). --no-service leaves this to the tester.
	local unit= description=
	if ((no_service)); then
		skip unit "not checked (--no-service)"
		skip service "not checked (--no-service)"
	else
		if unit=$(systemctl --user cat apptrol 2>/dev/null); then
			description=$(sed -n 's/^Description=Apptrol: //p' <<<"$unit")
			if [[ -n $description ]]; then
				pass unit-description "Apptrol: $description"
			else
				fail unit-description "the unit has no Description=Apptrol: ... line"
			fi
			if grep -qx 'Type=simple' <<<"$unit" && ! grep -qx 'Type=notify' <<<"$unit"; then
				pass unit-type "Type=simple (not Type=notify)"
			else
				fail unit-type "the unit must have Type=simple and no Type=notify (ADR 0007)"
			fi
			if grep -qx 'NotifyAccess=main' <<<"$unit"; then
				pass unit-notify-access "NotifyAccess=main (the Status line, SVC-13)"
			else
				fail unit-notify-access "the unit has no NotifyAccess=main (SVC-13)"
			fi
		else
			fail unit "systemctl --user cat apptrol failed"
			description=
		fi

		local status_text
		if status_text=$(systemctl --user status apptrol 2>/dev/null); then
			if grep -Eq '^[[:space:]]*Active: active' <<<"$status_text"; then
				pass service-active "the service is active"
			else
				fail service-active "the service is not active"
			fi
			local shown
			shown=$(sed -n 's/^[[:space:]]*Status: "\(.*\)"[[:space:]]*$/\1/p; T; q' <<<"$status_text")
			if [[ -n $shown ]]; then
				if [[ -n $installed_version && $shown == "$installed_version "* ]]; then
					pass service-status "Status: $shown"
				else
					fail service-status "Status: $shown does not start with the installed version ($installed_version)"
				fi
			else
				fail service-status "the service shows no Status line (is Apptrol running?)"
			fi
		else
			fail service "systemctl --user status apptrol failed"
		fi
	fi

	# AppStream and the package doc files: what a software center and a
	# repackager see. Their paths are the .deb's install paths; the tests
	# override them, a source build just does not have them (SKIP). The
	# summary and the unit's Description may differ only in the first letter's
	# case, like the unit's own test (TestSVC13_UnitTitleIsTheAppStreamSummary,
	# #99).
	local metainfo=${APPTROL_METAINFO_PATH:-/usr/share/metainfo/io.github.dzobash.apptrol.metainfo.xml}
	if [[ -e $metainfo ]]; then
		local appstream_summary
		appstream_summary=$(sed -n 's/^[[:space:]]*<summary>\(.*\)<\/summary>[[:space:]]*$/\1/p; T; q' "$metainfo")
		if [[ -z $description ]]; then
			skip appstream-summary "no unit Description to compare against"
		elif [[ -z $appstream_summary ]]; then
			fail appstream-summary "the AppStream data has no <summary>"
		elif [[ ${appstream_summary^} == "${description^}" ]]; then
			pass appstream-summary "matches the unit's Description ($appstream_summary)"
		else
			fail appstream-summary "the summary ($appstream_summary) differs from the unit's Description ($description)"
		fi
	else
		skip appstream-summary "$metainfo is not installed (source build?)"
	fi

	local doc_dir=${APPTROL_DOC_DIR:-/usr/share/doc/apptrol}
	if [[ -e $doc_dir/copyright ]]; then
		if grep -q '^Format:' "$doc_dir/copyright" &&
			grep -q '^Files: \*' "$doc_dir/copyright" &&
			grep -q '^License: MIT' "$doc_dir/copyright"; then
			pass copyright "DEP-5: Format:, Files: * and License: MIT are there (NFR-09)"
		else
			fail copyright "$doc_dir/copyright is not a DEP-5 file with License: MIT"
		fi
	else
		skip copyright "$doc_dir/copyright is not installed (source build?)"
	fi
	if [[ -e $doc_dir/THIRD_PARTY_LICENSES ]]; then
		if [[ -s $doc_dir/THIRD_PARTY_LICENSES ]] && grep -q 'License:' "$doc_dir/THIRD_PARTY_LICENSES"; then
			pass third-party-licenses "present and names licenses"
		else
			fail third-party-licenses "$doc_dir/THIRD_PARTY_LICENSES is empty or names no license"
		fi
	else
		skip third-party-licenses "$doc_dir/THIRD_PARTY_LICENSES is not installed (source build?)"
	fi

	# The package itself, when a .deb is at hand. E: is an error and I: an
	# info tag worth reading; a missing or malformed copyright file would be
	# a licensing hole (NFR-09), so its tags fail the pre-flight too. Suppress
	# the two tags CI suppresses (ci.yml) and inspect output regardless of
	# lintian's exit code (modern lintian exits 0 on I:/W: and E:, while any
	# non-zero exit fails closed so an error exit is never reported as PASS).
	if [[ -n $deb ]]; then
		if [[ ! -e $deb ]]; then
			fail lintian "$deb does not exist"
		elif command -v lintian >/dev/null; then
			local lintian_out lintian_rc=0 hits
			lintian_out=$(lintian --info --display-info --suppress-tags no-changelog,statically-linked-binary "$deb" 2>&1) || lintian_rc=$?
			hits=$(grep -E '^(E:|I:)|^[EWIPOX]: [^:]+: (no-copyright-file|[^ ]*-dep5-copyright|copyright-)' <<<"$lintian_out" | awk 'NR>1{printf "; "} {printf "%s", $0}' || true)
			if ((lintian_rc > 1)); then
				local err_line
				err_line=$(awk 'NR>1{printf "; "} {printf "%s", $0}' <<<"$lintian_out")
				fail lintian "lintian failed (exit $lintian_rc): ${err_line:-no output}"
			elif [[ -n $hits ]]; then
				fail lintian "$hits"
			elif ((lintian_rc != 0)); then
				local err_line
				err_line=$(awk 'NR>1{printf "; "} {printf "%s", $0}' <<<"$lintian_out")
				fail lintian "lintian exited $lintian_rc: ${err_line:-no output}"
			elif [[ -z $lintian_out ]]; then
				pass lintian "no tags for $deb"
			elif grep -Eq '^[EWIPOX]: ' <<<"$lintian_out"; then
				pass lintian "only non-gating tags for $deb"
			else
				local err_line
				err_line=$(awk 'NR>1{printf "; "} {printf "%s", $0}' <<<"$lintian_out")
				fail lintian "unexpected lintian output without tags: ${err_line:-no output}"
			fi
		else
			skip lintian "lintian is not installed"
		fi
	fi

	# Apptrol's own checks: the configuration as installed, and the list words
	# the test cases rely on, including the refusal an unknown word gets (#226).
	if ((skip_check)); then
		skip check "skipped by --skip-check"
	elif [[ -z $bin ]]; then
		skip check "no apptrol to run"
	elif apptrol check >/dev/null 2>&1; then
		pass check "apptrol check accepts the installed configuration"
	else
		fail check "apptrol check reported problems (run it for the detail)"
	fi
	if [[ -z $bin ]]; then
		skip list "no apptrol to run"
	else
		local word
		for word in '' outputs inputs playing; do
			if apptrol list $word >/dev/null 2>&1; then
				pass "list${word:+-$word}" "apptrol list${word:+ $word} ran"
			else
				fail "list${word:+-$word}" "apptrol list $word failed"
			fi
		done
		local refused
		if refused=$(apptrol list output 2>&1 1>/dev/null); then
			fail list-output "apptrol list output unexpectedly succeeded"
		elif [[ $refused == *"(apps, outputs, inputs or playing)"* ]]; then
			pass list-output "refused with the expected words"
		else
			fail list-output "refused, but not with the expected words: $refused"
		fi
	fi

	summary
}

# mark notes where Apptrol's journal stands right now, so a later `check` can
# look at exactly the lines the step under test produced.
mark() {
	local out cursor
	if ! out=$(journalctl --user -u apptrol -n 1 --show-cursor 2>/dev/null); then
		die "journalctl --user -u apptrol failed"
	fi
	cursor=$(sed -n 's/^-- cursor: //p' <<<"$out" | tail -n 1)
	[[ -n $cursor ]] || die "journalctl gave no cursor (is the service running?)"
	local dir=${XDG_RUNTIME_DIR:?XDG_RUNTIME_DIR is not set}/apptrol-test
	mkdir -p -- "$dir"
	printf '%s\n' "$cursor" >"$dir/cursor"
	printf '%s\n' "$cursor"
}

# check reads Apptrol's journal since a cursor, and the live audio state of
# the streams, sinks and sources a test step is about. It verifies only the
# names it is given, never the tester's other streams. The opt-in
# --expect-* assertions also fail the step themselves when a named target's
# volume or mute, the service's StatusText or the order of the journal
# records is not what the case expects.
check() {
	local cursor= allow_errors=0 want_status=0 expect_status=
	local expect_logs=() forbid_logs=() streams=() sinks=() sources=()
	local order_logs=() expected_volumes=() expected_mutes=()
	local val kind
	while [[ $# -gt 0 ]]; do
		case $1 in
		--since) cursor=$(need_value "$@"); shift 2 ;;
		--expect-log|--forbid-log|--expect-order)
		val=$(need_value "$@")
		regex_arg_check "$1" "$val"
		case $1 in
		--expect-log) expect_logs+=("$val") ;;
		--forbid-log) forbid_logs+=("$val") ;;
		--expect-order)
			[[ -n $val ]] || bad_value "$1" '""' "the expected journal expression is empty"
			order_logs+=("$val")
			;;
		esac
		shift 2
		;;
	--expect-status)
		[[ -z $expect_status ]] || bad_value "$1" "" "supply one expected Status text per check"
		val=$(need_value "$@"); shift 2
		[[ -n $val ]] || bad_value --expect-status '""' "the expected Status text is empty"
		expect_status=$val
		;;
	--expect-stream-volume|--expect-sink-volume|--expect-source-volume)
		val=$(need_value "$@")
		volume_arg_check "$1" "$val"
		kind=${1#--expect-}
		expected_volumes+=("${kind%-volume}" "$val")
		shift 2
		;;
	--expect-stream-mute|--expect-sink-mute|--expect-source-mute)
		val=$(need_value "$@")
		mute_arg_check "$1" "$val"
		kind=${1#--expect-}
		expected_mutes+=("${kind%-mute}" "$val")
		shift 2
		;;
	--stream) streams+=("$(need_value "$@")"); shift 2 ;;
		--sink) sinks+=("$(need_value "$@")"); shift 2 ;;
		--source) sources+=("$(need_value "$@")"); shift 2 ;;
		--allow-errors) allow_errors=1; shift ;;
		--status) want_status=1; shift ;;
		*) usage ;;
		esac
	done
	if [[ -z $cursor ]]; then
		local cursor_file=${XDG_RUNTIME_DIR:?XDG_RUNTIME_DIR is not set}/apptrol-test/cursor
		[[ -e $cursor_file ]] || die "no --since and no cursor saved by mark; run mark first"
		cursor=$(<"$cursor_file")
	fi

	local journal journal_ok=0
	journal=$(mktemp)
	trap 'rm -f -- "$journal"' EXIT
	if journalctl --user -u apptrol --after-cursor "$cursor" >"$journal" 2>/dev/null; then
		pass journal "read the journal after the marked cursor"
		journal_ok=1
	else
		fail journal "journalctl could not read after the cursor"
	fi

	# An ERROR line in the step's window is a bug in that step, unless the
	# step is out to provoke one (--allow-errors). Match Apptrol's own
	# journald prefix in both default text ("ERROR ") and logfmt ("level=error").
	if ((journal_ok)); then
		local errors
		errors=$(grep -Ec 'apptrol(\[[0-9]+\])?: (ERROR |(time=[^ ]+ )?level=error( |$))' "$journal" || true)
		if ((allow_errors)); then
			skip errors "ERROR lines allowed for this step"
		elif [[ $errors -eq 0 ]]; then
			pass errors "no ERROR lines"
		else
			fail errors "$errors ERROR line(s) in the window"
		fi

		# --expect-log is a raw regex matched anywhere in the journal line, so
		# a check for one message must anchor on the full message field, or an
		# opposite message that contains the expected words (an "unmuted" for
		# a "muted", the "not connected" error text for a "connected"), or a
		# message-like value inside a record's textual attribute,
		# false-passes (#342). journalctl prefixes each record with a
		# timestamp and a host and then `apptrol[<pid>]: `; after that the
		# text format carries `LEVEL message apptrol.attr=…` (LOG-04), so an
		# anchored pattern starts at the beginning of the line and stops
		# before the first quoted attribute value, and logfmt carries the
		# message as a complete `msg="…"` field — like the error prefix
		# matched above.
		local re
		for re in "${expect_logs[@]}"; do
			if grep -Eq -- "$re" "$journal"; then
				pass "expect-log" "matched: $re"
			else
				fail "expect-log" "not in the journal: $re"
			fi
		done
		for re in "${forbid_logs[@]}"; do
			if grep -Eq -- "$re" "$journal"; then
				fail "forbid-log" "in the journal: $re"
			else
				pass "forbid-log" "not in the journal: $re"
			fi
		done

		# Each expression must match a different record in sequence. Later
		# matches cannot establish order after an earlier step has failed.
		if ((${#order_logs[@]} > 0)); then
			local total=${#order_logs[@]} step=0 last=0 rest hit prev_ok=1
			for re in "${order_logs[@]}"; do
				step=$((step + 1))
				if ((!prev_ok)); then
					skip "expect-order" "step $step of $total needs the preceding record: $re"
					continue
				fi
				rest=$(tail -n +"$((last + 1))" "$journal")
				if [[ -n $rest ]] && hit=$(grep -nE -m1 -- "$re" <<<"$rest"); then
					last=$((last + ${hit%%:*}))
					if ((step == 1)); then
						pass "expect-order" "step 1 of $total matched: $re"
					else
						pass "expect-order" "step $step of $total matched after step $((step - 1)): $re"
					fi
				else
					if ((step == 1)); then
						fail "expect-order" "step 1 of $total is not in the journal: $re"
					else
						fail "expect-order" "step $step of $total has no record after the one for step $((step - 1)): $re"
					fi
					prev_ok=0
				fi
			done
		fi
	else
		skip errors "journal was not read"
		local re
		for re in "${expect_logs[@]}"; do
			skip "expect-log" "journal was not read: $re"
		done
		for re in "${forbid_logs[@]}"; do
			skip "forbid-log" "journal was not read: $re"
		done
		for re in "${order_logs[@]}"; do
			skip "expect-order" "journal was not read: $re"
		done
	fi

	# One named test stream: its volume, mute and corked state, and nothing
	# of the tester's other streams. Force C messages so pactl's labels stay
	# in English under localized desktops.
	local name out block line
	for name in "${streams[@]}"; do
		if ! ask_pactl list sink-inputs; then
			fail "stream $name" "pactl could not list sink inputs"
			continue
		fi
		out=$pactl_out
		block=$(stream_block "$name" "$out")
		if [[ -z $block ]]; then
			fail "stream $name" "no sink input with application.name = \"$name\""
			continue
		fi
		local missing=0 detail= field=
		for line in Volume: Mute: Corked:; do
			if field=$(grep -E -m1 "^[[:space:]]*$line" <<<"$block"); then
				detail+="$(sed 's/^[[:space:]]*//' <<<"$field"); "
			else
				missing=1
			fi
		done
		if ((missing)); then
			fail "stream $name" "found, but without Volume/Mute/Corked"
		else
			pass "stream $name" "${detail%; }"
		fi
	done

	# A sink (or source): its volume and mute, and whether it is the default.
	local kind
	for kind in sink source; do
		local names
		case $kind in
		sink) names=("${sinks[@]}") ;;
		source) names=("${sources[@]}") ;;
		esac
		for name in "${names[@]}"; do
			local volume mute default detail
			if ! ask_pactl "get-$kind-volume" "$name"; then
				fail "$kind $name" "pactl get-$kind-volume failed"
				continue
			fi
			volume=$(tr '\n' ' ' <<<"$pactl_out" | sed 's/[[:space:]]\+/ /g; s/ $//')
			if ! ask_pactl "get-$kind-mute" "$name"; then
				fail "$kind $name" "pactl get-$kind-mute failed"
				continue
			fi
			mute=$(tr '\n' ' ' <<<"$pactl_out" | sed 's/[[:space:]]\+/ /g; s/ $//')
			detail="volume: $volume; mute: $mute"
			if default=$(LC_MESSAGES=C pactl "get-default-$kind" 2>/dev/null) && [[ $default == "$name" ]]; then
				detail+="; it is the default $kind"
			fi
			pass "$kind $name" "$detail"
		done
	done

	# The opt-in assertions (ADR 0031): each --expect-* flag checks exactly
	# the synthetic target it names, over the same pactl answers the
	# evidence above read, and fails on wrong, missing, malformed or
	# ambiguous evidence — printing the expected and the observed value,
	# never a live log, so a run record can quote the verdict as it is. The
	# value was validated at the argument check, so the rematch cannot fail;
	# if it ever does, that is an internal error worth dying for.
	local i
	for ((i = 0; i < ${#expected_volumes[@]}; i += 2)); do
		[[ ${expected_volumes[i + 1]} =~ $volume_value_re ]] || die "internal: unvalidated volume assertion"
		assert_volume "${expected_volumes[i]}" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[5]}"
	done
	for ((i = 0; i < ${#expected_mutes[@]}; i += 2)); do
		[[ ${expected_mutes[i + 1]} =~ $mute_value_re ]] || die "internal: unvalidated mute assertion"
		assert_mute "${expected_mutes[i]}" "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}"
	done

	if ((want_status)) || [[ -n $expect_status ]]; then
		local text rc=0 detail
		text=$(read_status) || rc=$?
		case $rc in
		1) detail="the service shows no Status line" ;;
		2) detail="systemctl cannot show the service" ;;
		esac
		if ((want_status)); then
			if ((rc == 0)); then
				pass status "$text"
			else
				fail status "$detail"
			fi
		fi
		if [[ -n $expect_status ]]; then
			if ((rc != 0)); then
				fail "expect-status" "$detail"
			elif [[ $text == "$expect_status" ]]; then
				pass "expect-status" "matches: $text"
			else
				fail "expect-status" "got \"$text\", expected \"$expect_status\""
			fi
		fi
	fi

	summary
}

[[ $# -ge 1 ]] || usage
case $1 in
preflight) shift; preflight "$@" ;;
mark) [[ $# -eq 1 ]] || usage; mark ;;
check) shift; check "$@" ;;
*) usage ;;
esac
