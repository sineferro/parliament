#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Prints the licences and notices of what a program of the module here is built from: its own, those of the modules that it
# takes, and Go's. Usage: scripts/licenses.sh PACKAGE, in the directory of its module.
set -euo pipefail
go=${GO:-go}
of() { # of NAME DIRECTORY
  local f
  for f in "$2"/LICENSE* "$2"/NOTICE* "$2"/COPYING* "$2"/PATENTS*; do
    if [[ -f $f ]]; then printf '==== %s: %s\n\n%s\n\n' "$1" "${f##*/}" "$(< "$f")"; fi
  done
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
