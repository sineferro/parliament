#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Fetches the source of each Alpine package of an image, as it was built, into a directory: SOURCE/ with Alpine's own files for
# it at the commit that the package names, and with what those fetch. Whoever gives the image to others has to give these too, as
# many are under the GPL.
# Usage: scripts/alpine-sources.sh DIRECTORY RELEASE < INSTALLED, as 3.25, and the image's /lib/apk/db/installed
# It needs curl and tar.
set -euo pipefail
release=$2
aports=https://gitlab.alpinelinux.org/alpine/aports/-/archive
mkdir -p "$1"
cd "$1"
get() { curl --silent --show-error --fail --location --retry 5 --retry-delay 5 --connect-timeout 30 --output "$1" "$2"; }

sources=$(sed -n 's/^\([oc]\):\([A-Za-z0-9._+-]*\)$/\1 \2/p' | awk '$1 == "o" { of = $2 } $1 == "c" { print of, $2 }' | sort -u)
[[ -n $sources ]] || { echo "alpine-sources.sh: no package is installed there" >&2; exit 1; }
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
while read -r name commit; do
  if [[ ! -e $name/APKBUILD ]]; then
    for repository in main community; do
      get "$work/aports" "$aports/$commit/aports.tar.gz?path=$repository/$name" || continue
      mkdir -p "$name"
      # A path that is not there gives an archive without files
      tar -xzf "$work/aports" --directory "$name" --strip-components 3
      [[ ! -e $name/APKBUILD ]] || break
    done
  fi
  # The file is a program, so it is read and not run
  sums=$(awk '
    /^sha512sums="/ { on = 1; sub(/^sha512sums="/, "") }
    on { last = /"$/; gsub(/"/, ""); if (NF > 1) print $1 "  " $2; if (last) exit }' "$name/APKBUILD")
  while read -r sum file; do
    [[ -n $file ]] || continue
    [[ $file != */* ]]
    if [[ ! -e $name/$file ]]; then get "$name/$file" "https://distfiles.alpinelinux.org/distfiles/v$release/$file"; fi
    (cd "$name" && sha512sum --quiet --check - <<< "$sum  $file")
  done <<< "$sums"
done <<< "$sources"
wc -l <<< "$sources" | xargs printf '%s sources\n'
