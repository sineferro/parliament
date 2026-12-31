#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Builds what a release has beside its images into a directory, in the place of what an earlier run left there: the program for
# each system, and the licences of what is in it. Two runs of one Go at one commit give the same bytes.
# Usage: scripts/build-release.sh DIRECTORY
set -euo pipefail
cd "$(dirname "$0")/.."
go=${GO:-go} out=$1
version=$(scripts/version.sh)
# Found before the environment of the build is set, which is not that of this tool.
release=$("$go" tool -n release)
mkdir -p "$out"
rm -f "$out"/parliament-* "$out/LICENSES.txt"
# What the environment of whoever builds would change else.
export CGO_ENABLED=0 GOFLAGS='' GOWORK=off GOAMD64=v1 GOARM64=v8.0
for system in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 freebsd/amd64; do
  file=$out/parliament-${system/\//-}
  GOOS=${system%/*} GOARCH=${system#*/} "$go" build -trimpath \
    -ldflags "-X main.stamped=$version" -o "$file" .
  "$release" check "$file" "$version"
done
# They are the same for each system.
"$release" licenses . > "$out/LICENSES.txt"
