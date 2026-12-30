#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Prints the licences and notices of what a program of the module here is built from: its own, those of the modules that it
# takes, and Go's. Usage: scripts/licenses.sh PACKAGE, in the directory of its module.
set -euo pipefail
go=${GO:-go}
of() { # of NAME DIRECTORY, with those of data that it embeds, which are beside that
  local f found
  found=$(find "$2" \( -name testdata -o -name testing -o -name .git \) -prune -o -type f \
    \( -name 'LICENSE*' -o -name 'NOTICE*' -o -name 'COPYING*' -o -name 'PATENTS*' \) ! -name '*.go' -print | LC_ALL=C sort)
  if [[ -z $found ]]; then echo "licenses.sh: $1 has no licence" >&2; return 1; fi
  while IFS= read -r f; do printf '==== %s: %s\n\n%s\n\n' "$1" "${f#"$2"/}" "$(< "$f")"; done <<< "$found"
}
modules=$("$go" list -deps -f '{{with .Module}}{{.Path}} {{.Version}}|{{.Dir}}{{end}}' "$1" | sort -u)
own=$("$go" list -m)
of "$own" "$PWD"
while IFS='|' read -r name dir; do
  if [[ ${name%% *} != "$own" ]]; then of "$name" "$dir"; fi
done <<< "$modules"
# Some distributions keep Go's licence apart from it.
for dir in "$("$go" env GOROOT)" /usr/share/licenses/go /usr/share/doc/golang*; do
  if [[ -f $dir/LICENSE ]]; then of Go "$dir"; exit; fi
done
echo "licenses.sh: there is no licence of Go's" >&2
exit 1
