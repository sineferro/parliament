#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
#
# Checks a release binary, of any target, before it ships: it was built with no build tag and without cgo, it links only the
# modules that scripts/release-modules.txt allows, and it holds the version that it is to report. A binary for another system
# cannot run here, and -trimpath leaves -ldflags out of the build information, so the version is looked for in its bytes; one
# for this computer is run too, and has to print exactly that. The one module that may be replaced is flightpath, by the clone
# beside this one, as go.mod has it between releases: the release workflow refuses a go.mod that replaces anything.
# Usage: scripts/check-release-binary.sh BINARY VERSION
set -euo pipefail
if [ $# -ne 2 ]; then
	echo "usage: check-release-binary.sh BINARY VERSION" >&2
	exit 2
fi
bin=$1 want=$2 go=${GO:-go}

info=$("$go" version -m "$bin")
setting() { awk -v k="$1=" '$1 == "build" && index($2, k) == 1 { print substr($2, length(k) + 1) }' <<<"$info"; }
if [ -z "$(setting GOOS)" ]; then
	echo "$bin has no build settings, so nothing of it can be checked"; exit 1
fi
if [ -n "$(setting -tags)" ]; then
	echo "$bin was built with the tags $(setting -tags)"; exit 1
fi
if [ "$(setting CGO_ENABLED)" != 0 ]; then
	echo "$bin was built with cgo, so it needs the libraries of the computer that built it"; exit 1
fi
linked=$(awk '$1 == "dep" || $1 == "=>" { print $1, $2 }' <<<"$info")
if [ -z "$linked" ]; then
	echo "$bin names no modules"; exit 1
fi
off=$(awk '$1 == "=>" { if ($2 != "../flightpath") print "replaced:", $2; next } { print $2 }' <<<"$linked" |
	grep -vxF -f <(grep -v '^#' scripts/release-modules.txt | grep .) || true)
if [ -n "$off" ]; then
	echo "$bin links modules that scripts/release-modules.txt does not have:"; echo "$off"; exit 1
fi
unused=$(grep -v '^#' scripts/release-modules.txt | grep . | grep -vxF -f <(awk '{ print $2 }' <<<"$linked") || true)
if [ -n "$unused" ]; then
	echo "scripts/release-modules.txt has modules that $bin does not link:"; echo "$unused"; exit 1
fi
if ! grep -aqF -- "$want" "$bin"; then
	echo "$bin does not hold the version $want"; exit 1
fi
if [ "$(setting GOOS)/$(setting GOARCH)" = "$("$go" env GOHOSTOS)/$("$go" env GOHOSTARCH)" ]; then
	got=$("$bin" version) # and not into head, which would end while the program still writes
	got=${got%%$'\n'*}    # flightpath's and roost's are after it
	if [ "$got" != "$want" ]; then
		echo "$bin prints the version $got, want $want"; exit 1
	fi
fi
