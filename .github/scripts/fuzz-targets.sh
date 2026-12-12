#!/usr/bin/env bash
# Runs every fuzz test briefly (QA-08). Fail closed: a package listing error
# or a test listing error fails the run; only a listing that succeeds and
# finds no fuzz function is allowed to run nothing (QA-01, QA-16, #302).
set -euo pipefail

# How long each fuzz target runs; the workflow passes 20s.
fuzztime=${1:-20s}

# A failed package listing must not become an empty loop (#302); neither may
# a listing that succeeds but finds nothing to check.
packages=$(go list ./...)
if test -z "$packages"; then
    echo "::error::go list ./... found no packages" >&2
    exit 1
fi
for pkg in $packages; do
    # A failed listing looks like an empty one; capture it so the error
    # fails the run instead of the filter (#302). The grep guard covers
    # only the allowed case: a successful listing with no fuzz functions.
    listing=$(go test -list '^Fuzz' "$pkg")
    for fn in $(printf '%s\n' "$listing" | grep '^Fuzz' || true); do
        echo "::group::$pkg $fn"
        go test -run '^$' -fuzz "^${fn}\$" -fuzztime "$fuzztime" "$pkg"
        echo "::endgroup::"
    done
done
