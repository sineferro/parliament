#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Builds an image of a release, that of the lab from the release's own program, checks that it starts, and fetches the source of
# QEMU and of the packages of Debian or Alpine in it, which has to be where the image is. Only if it is given REGISTRY it pushes
# them then: the source first, as REGISTRY/IMAGE:VERSION-source, so that there is no image whose source is missing, and then the
# image, as REGISTRY/IMAGE:VERSION. What it pushes is what it checked, and not built again: the packages that Debian has may be
# others an hour later.
# The third image of images/Dockerfile, guest, is not published: docs/guides/lab.md says how it is made of the first.
# Usage: scripts/release-image.sh IMAGE VERSION PROGRAMS [REGISTRY], as parliament v0.1.0 local/dist ghcr.io/sineferro, where
# IMAGE is parliament or parliament-relay, and PROGRAMS has parliament-linux-amd64 and LICENSES.txt of the release.
# It needs docker, whose builder has to be BuildKit, and to push a login to the registry.
set -euo pipefail
shopt -s inherit_errexit
name=$1 version=$2 programs=$(realpath "$3") registry=${4:-}
cd "$(dirname "$0")/.."
url=https://github.com/sineferro/parliament
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
image=${registry:+$registry/}$name:$version
sources=$work/source/source
mkdir "$work/source"

build() { # build NAME TITLE ARGUMENTS...
  docker build --platform linux/amd64 --provenance=false --tag "$1" \
    --label "org.opencontainers.image.title=$2" \
    --label "org.opencontainers.image.source=$url" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
    --label "org.opencontainers.image.created=$(TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)" \
    "${@:3}" >&2
}
target() { # target TARGET ARGUMENTS...
  build "$image" "$name" --label "org.opencontainers.image.documentation=$url/blob/$version/docs/guides/lab.md" \
    --target "$1" "${@:2}" --file images/Dockerfile .
}
runs() { docker run --rm "$image" "$@"; }

case $name in
parliament)
  # flightpath's program is that of the release whose packages are in parliament, as go.mod has it.
  flightpath=$(awk '$1 == "github.com/sineferro/flightpath" { print $2 }' go.mod)
  target parliament --build-arg "FLIGHTPATH=$flightpath" --build-context "program=$programs"
  runs cat /usr/local/bin/parliament | cmp - "$programs/parliament-linux-amd64" >&2
  said=$(runs parliament version)
  said=${said%%$'\n'*} # flightpath's and roost's are after it
  # Not by version.sh, which would take a file that was left here for a part of the release as well.
  [[ $said == "$version-$(git rev-parse HEAD | cut -c1-7)" ]] ||
    { echo "release-image.sh: the image says that it is $said" >&2; exit 1; }
  runs cat /var/lib/dpkg/status > "$work/packages"
  scripts/debian-sources.sh "$sources" < "$work/packages" >&2
  qemu=$(sed -n 's|^FROM ghcr\.io/sineferro/qemu-build:\([^@]*\)@.*|\1|p' images/Dockerfile)
  runs cat /opt/qemu/BUILD-RECORD > "$work/record"
  scripts/qemu-source.sh "$sources" "$qemu" < "$work/record" >&2
  ;;
parliament-relay)
  target relay
  runs dnsmasq --version >&2
  runs cat /lib/apk/db/installed > "$work/packages"
  alpine=$(runs cat /etc/alpine-release)
  scripts/alpine-sources.sh "$sources" "${alpine%.*}" < "$work/packages" >&2
  ;;
*) echo "release-image.sh: a release has no image $name" >&2; exit 2 ;;
esac
printf 'FROM scratch\nCOPY source /source\n' > "$work/source/Dockerfile"
build "$image-source" "source of what is in $name" "$work/source"

if [[ -n $registry ]]; then
  # Also over one that is there: it is of a run that failed before its image was pushed, which may have had other packages.
  docker push "$image-source" >&2
  docker push "$image" >&2
fi
