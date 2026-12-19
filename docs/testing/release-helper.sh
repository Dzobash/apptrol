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
#
# Every result is one line — PASS, FAIL or SKIP, then the check, then the
# detail — so a run record can quote them as they are. The exit status is
# non-zero when any check failed.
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
		echo "              [--status]"
	} >&2
	exit 2
}

# need takes the next argument, with a value, off the front of "$@".
need_value() {
	[[ $# -ge 2 ]] || usage
	printf '%s' "$2"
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
# names it is given, never the tester's other streams.
check() {
	local cursor= allow_errors=0 want_status=0
	local expect_logs=() forbid_logs=() streams=() sinks=() sources=()
	while [[ $# -gt 0 ]]; do
		case $1 in
		--since) cursor=$(need_value "$@"); shift 2 ;;
		--expect-log) expect_logs+=("$(need_value "$@")"); shift 2 ;;
		--forbid-log) forbid_logs+=("$(need_value "$@")"); shift 2 ;;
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
	trap 'rm -f "$journal"' EXIT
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
	else
		skip errors "journal was not read"
		local re
		for re in "${expect_logs[@]}"; do
			skip "expect-log" "journal was not read: $re"
		done
		for re in "${forbid_logs[@]}"; do
			skip "forbid-log" "journal was not read: $re"
		done
	fi

	# One named test stream: its volume, mute and corked state, and nothing
	# of the tester's other streams. Force C messages so pactl's labels stay
	# in English under localized desktops.
	local name out block line
	for name in "${streams[@]}"; do
		if ! out=$(LC_MESSAGES=C pactl list sink-inputs 2>/dev/null); then
			fail "stream $name" "pactl could not list sink inputs"
			continue
		fi
		block=$(printf '%s\n' "$out" | awk -v name="$name" '
			BEGIN { RS = "" }
			index($0, "application.name = \"" name "\"") { print; exit }
		')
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
			if ! volume=$(LC_MESSAGES=C pactl "get-$kind-volume" "$name" 2>/dev/null); then
				fail "$kind $name" "pactl get-$kind-volume failed"
				continue
			fi
			volume=$(tr '\n' ' ' <<<"$volume" | sed 's/[[:space:]]\+/ /g; s/ $//')
			if ! mute=$(LC_MESSAGES=C pactl "get-$kind-mute" "$name" 2>/dev/null); then
				fail "$kind $name" "pactl get-$kind-mute failed"
				continue
			fi
			mute=$(tr '\n' ' ' <<<"$mute" | sed 's/[[:space:]]\+/ /g; s/ $//')
			detail="volume: $volume; mute: $mute"
			if default=$(LC_MESSAGES=C pactl "get-default-$kind" 2>/dev/null) && [[ $default == "$name" ]]; then
				detail+="; it is the default $kind"
			fi
			pass "$kind $name" "$detail"
		done
	done

	if ((want_status)); then
		local text
		if text=$(systemctl --user show -p StatusText --value apptrol 2>/dev/null) && [[ -n $text ]]; then
			pass status "$text"
		elif text=$(systemctl --user status apptrol 2>/dev/null); then
			text=$(sed -n 's/^[[:space:]]*Status: "\(.*\)"[[:space:]]*$/\1/p; T; q' <<<"$text")
			if [[ -n $text ]]; then
				pass status "$text"
			else
				fail status "the service shows no Status line"
			fi
		else
			fail status "systemctl cannot show the service"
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
