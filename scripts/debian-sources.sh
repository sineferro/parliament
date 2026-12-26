#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Fetches the source of each Debian package of an image, at exactly the version that is in it, into a directory: SOURCE_VERSION/
# with the files that Debian has for it. Whoever gives the image to others has to give these too, as many are under the GPL.
# Usage: scripts/debian-sources.sh DIRECTORY < STATUS, which is the image's /var/lib/dpkg/status
# A file that is there already and has the right checksum is not fetched again. It needs curl and jq.
set -euo pipefail
mkdir -p "$1"
cd "$1"
get() { curl --silent --show-error --fail --location --retry 5 --retry-delay 5 --connect-timeout 30 --output "$1" "$2"; }
snapshot=https://snapshot.debian.org

# A package is built from its own source, and may hold parts of others, which Built-Using names.
sources=$(awk '
  function add(name, version) { print name, version }
  function done() {
    if (installed) {
      split(source == "" ? package : source, of, /[ ()]+/)
      add(of[1], of[2] == "" ? version : of[2])
      n = split(using, parts, /, */)
      for (i = 1; i <= n; i++) if (split(parts[i], of, /[ ()=]+/) > 1) add(of[1], of[2])
    }
    package = source = version = using = ""; installed = 0
  }
  /^Package: / { package = $2 }
  /^Status: .* installed$/ { installed = 1 }
  /^Source: / { source = substr($0, 9) }
  /^Version: / { version = $2 }
  /^(Static-)?Built-Using: / { sub(/^[^:]*: /, ""); using = using (using == "" ? "" : ", ") $0 }
  /^$/ { done() }
  END { done() }' | sort -u)
[[ -n $sources ]] || { echo "debian-sources.sh: no package is installed there" >&2; exit 1; }

fetch() { # fetch FILE: from where the .dsc was, or by its name from the archive of all that Debian ever had
  if [[ -n $pool ]] && get "$1" "$pool/$1" 2> /dev/null; then return; fi
  if [[ -z $files ]]; then
    files=$(curl --silent --show-error --fail --retry 5 --retry-delay 5 \
      "$snapshot/mr/package/$name/$(jq -rn --arg v "$version" '$v | @uri')/srcfiles?fileinfo=1")
  fi
  local hash
  hash=$(jq -r --arg name "$1" '
    first(.fileinfo | to_entries[] | select(any(.value[]; .name == $name)) | .key) // ""' <<< "$files")
  [[ -n $hash ]] || { echo "debian-sources.sh: nobody has $1" >&2; return 1; }
  get "$1" "$snapshot/file/$hash"
  sha1sum --quiet --check - <<< "$hash  $1"
}

while read -r name version; do
  dsc=${name}_${version#*:}.dsc # an epoch is in no file's name
  letter=${name:0:1}
  [[ $name != lib?* ]] || letter=${name:0:4}
  mkdir -p "${name}_${version#*:}"
  pushd "${name}_${version#*:}" > /dev/null
  pool='' files=''
  if [[ ! -s $dsc ]]; then
    for archive in debian/pool debian-security/pool/updates; do
      pool=https://deb.debian.org/$archive/main/$letter/$name
      if get "$dsc.new" "$pool/$dsc" 2> /dev/null; then break; fi
      pool=''
    done
    if [[ -n $pool ]]; then mv "$dsc.new" "$dsc"; else fetch "$dsc"; fi
  fi
  sums=$(awk '/^Checksums-Sha256:/ { on = 1; next } /^[^ ]/ { on = 0 } on { print $1 "  " $3 }' "$dsc")
  [[ -n $sums ]]
  while read -r sum file; do
    [[ $file != */* ]]
    if [[ ! -e $file ]] || ! sha256sum --quiet --check - <<< "$sum  $file" > /dev/null 2>&1; then
      fetch "$file"
      sha256sum --quiet --check - <<< "$sum  $file"
    fi
  done <<< "$sums"
  popd > /dev/null
done <<< "$sources"
wc -l <<< "$sources" | xargs printf '%s sources\n'
