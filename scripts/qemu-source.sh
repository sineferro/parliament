#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Fetches the source of the QEMU of an image into a directory: the archive that the release of qemu-build has for that build, with
# the sources of QEMU, of its firmware and of the libraries in it, the patches and what builds them. Whoever gives the image to
# others has to give this too, as QEMU is under the GPL.
# Usage: scripts/qemu-source.sh DIRECTORY RELEASE < RECORD, as 11.2.0-sineferro-3, and the image's /opt/qemu/BUILD-RECORD
# It needs curl.
set -euo pipefail
release=https://github.com/sineferro/qemu-build/releases/download/$2
get() { curl --silent --show-error --fail --location --retry 5 --retry-delay 5 --connect-timeout 30 --output "$1" "$2"; }
build=$(awk '$1 == "tag:" { print $2; exit }')
[[ $build =~ ^[0-9.]+-[0-9a-f]+$ ]] || { echo "qemu-source.sh: that is no record of a build" >&2; exit 1; }
file=qemu-build-$build-source.tar.xz
mkdir -p "$1/qemu-build"
cd "$1/qemu-build"
get SHA256SUMS "$release/SHA256SUMS"
get "$file" "$release/$file"
sum=$(awk -v file="$file" '$2 == file' SHA256SUMS)
[[ -n $sum ]] || { echo "qemu-source.sh: the release has no checksum of $file" >&2; exit 1; }
sha256sum --quiet --check - <<< "$sum"
echo "$file"
