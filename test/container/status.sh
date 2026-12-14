#!/bin/bash
# Exercise the shipped unit and reload path, not a replacement service (SVC-13,
# QA-16, ADR 0034). No controller or sound server exists in these containers.
#
#   status.sh                    install the built binary and the unit by hand
#   status.sh package <commit>   install the released .deb or .rpm from /src/dist
#                                (<commit> is the full hash; see pick-package.sh)
#                                with apt or dnf and use what it installed (QA-17)
# -E: the ERR trap must also reach the functions below, or a failed install would
# skip the diagnostics (CONTRIBUTING.md: troubleshootable from the logs alone).
set -Eeuo pipefail
mode=${1:-binary}
userctl() {
    runuser -u you -- env XDG_RUNTIME_DIR=/run/user/1500 systemctl --user "$@"
}
diagnose() {
    # A failure inside $(…) or a function fires the trap twice; print once.
    mkdir /tmp/apptrol-diagnosed 2>/dev/null || return 0
    echo '--- diagnostics after a failure ---' >&2
    # What the package manager put where, then the service's own view.
    dpkg-query -L apptrol 2>/dev/null || rpm -ql apptrol 2>/dev/null || :
    journalctl --no-pager -u user@1500.service || :
    runuser -u you -- env XDG_RUNTIME_DIR=/run/user/1500 journalctl --user --no-pager -u apptrol || :
}
trap diagnose ERR
install_package() {
    local commit=$1 pkg name version_output package_version binary_version binary_commit
    [[ $commit =~ ^[0-9a-f]{40,64}$ ]] || {
        echo 'FAIL: the source commit must be a full hexadecimal hash' >&2
        return 1
    }
    # A leftover from an earlier step would make the package look like it worked.
    [[ ! -e /usr/bin/apptrol && ! -e /usr/lib/systemd/user/apptrol.service ]] || {
        echo 'FAIL: apptrol is already installed before the package' >&2
        return 1
    }
    # shellcheck disable=SC1091
    . /etc/os-release
    case $ID in
        ubuntu)
            pkg=$(/bin/bash /src/test/container/pick-package.sh deb "$(dpkg --print-architecture)" "$commit")
            # Copied so apt's unprivileged download user can read it. No network
            # and no repository lists exist: nothing but this file is installed.
            install -m 644 "$pkg" /tmp/apptrol.deb
            echo "package=${pkg##*/}"
            DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends /tmp/apptrol.deb
            owner() { dpkg -S "$1" | cut -d: -f1; }
            packaged_version() { dpkg-query -W -f='${Version}' apptrol; }
            ;;
        fedora)
            pkg=$(/bin/bash /src/test/container/pick-package.sh rpm "$(uname -m)" "$commit")
            install -m 644 "$pkg" /tmp/apptrol.rpm
            echo "package=${pkg##*/}"
            dnf install -y --disablerepo='*' --setopt=install_weak_deps=False /tmp/apptrol.rpm
            owner() { rpm -qf --qf '%{NAME}\n' "$1"; }
            packaged_version() { rpm -q --qf '%{VERSION}' apptrol; }
            ;;
        *)
            echo "FAIL: no package manager configured for $ID" >&2
            return 1
            ;;
    esac
    for name in /usr/bin/apptrol /usr/lib/systemd/user/apptrol.service; do
        [[ $(owner "$name") == apptrol ]] || { echo "FAIL: $name does not belong to the package" >&2; return 1; }
    done
    version_output=$(/usr/bin/apptrol --version)
    package_version=$(packaged_version)
    binary_version=$(printf '%s\n' "$version_output" | cut -d ' ' -f2)
    # nFPM writes ~snapshot in package metadata while GoReleaser embeds
    # -snapshot in the binary. Compare the same snapshot spelling (QA-17, ADR 0013).
    [[ v${package_version/\~snapshot./-snapshot.} == "${binary_version/\~snapshot./-snapshot.}" ]] || {
        printf 'FAIL: package version %s differs from %s\n' "$package_version" "$version_output" >&2
        return 1
    }
    # A renamed stale package still has matching package and binary versions, so
    # also check the binary's embedded revision against the source commit.
    # internal/version/version.go abbreviates Commit to 7 characters, so this
    # proves a 7-hex-digit (28-bit) prefix match, not full-hash equality (QA-17, ADR 0034).
    [[ $version_output =~ \(commit\ ([0-9a-f]{7,64}),\ built\  ]] || {
        printf 'FAIL: unusable or missing binary revision in %s\n' "$version_output" >&2
        return 1
    }
    binary_commit=${BASH_REMATCH[1]}
    [[ $commit == "$binary_commit"* ]] || {
        printf 'FAIL: binary revision %s does not match source commit %s\n' "$binary_commit" "$commit" >&2
        return 1
    }
    echo "PASS: apptrol installed by the package manager from $package_version"
    echo "PASS: binary revision $binary_commit matches source commit ${commit:0:12}"
}
case $mode in
    binary)
        install -m 755 /src/bin/apptrol /usr/bin/apptrol
        install -m 644 /src/packaging/systemd/apptrol.service /usr/lib/systemd/user/apptrol.service
        ;;
    package)
        install_package "${2:?package mode needs the source commit}"
        ;;
    *)
        echo "FAIL: unknown mode $mode" >&2
        exit 2
        ;;
esac
install -d -o you -g you /home/you/.config/apptrol
install -o you -g you -m 644 /src/test/container/valid.toml /home/you/.config/apptrol/config.toml
version=$(/usr/bin/apptrol --version | cut -d ' ' -f2)
wait_status() {
    local expected="$version · $1" actual
    for ((i=0; i<75; i++)); do
        actual=$(userctl show --property=StatusText --value apptrol)
        if [[ $actual == "$expected" ]]; then
            echo "PASS: StatusText=$actual"
            return
        fi
        sleep 0.2
    done
    printf 'FAIL: expected StatusText=%s; got %s\n' "$expected" "$actual" >&2
    return 1
}
userctl daemon-reload
userctl start apptrol
wait_status 'controller not found'
# Invalid reloads retain valid settings; a restart exercises the waiting state.
printf '[layouts.default]\nknob3 = "missing-app"\n' > /home/you/.config/apptrol/config.toml
userctl restart apptrol
wait_status 'waiting for a valid configuration'
cat /src/test/container/valid.toml > /home/you/.config/apptrol/config.toml
wait_status 'controller not found'
userctl stop apptrol
