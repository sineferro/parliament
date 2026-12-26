#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Builds the images of a release, and pushes each with the source of QEMU and of the packages of Debian or Alpine in it, which
# has to be where the image is. An image gets its name last of all, so there is none by that name whose source is missing or that
# does not start.
# The third image of images/Dockerfile, guest, is not published: docs/guides/lab.md says how it is made of the first.
# Usage: scripts/publish-images.sh REGISTRY VERSION [COMMAND...], as ghcr.io/sineferro v0.1.0, which is the commit's tag. It
# prints a line for each: NAME:VERSION@DIGEST. COMMAND is run before anything gets a name, and if it fails nothing gets one.
# It needs go, and docker with buildx, whose builder can push by digest, and a login to the registry. One of your own does too.
set -euo pipefail
shopt -s inherit_errexit
cd "$(dirname "$0")/.."
registry=$1 version=$2 may=("${@:3}")
if [[ ${#may[@]} = 0 ]]; then may=(true); fi
url=https://github.com/sineferro/parliament
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
# The program in the image is that of the release whose packages are in parliament.
flightpath=$("${GO:-go}" list -m -f '{{.Version}}' github.com/sineferro/flightpath)

push() { # push REPOSITORY TITLE ARGUMENTS...: builds that, and prints the digest it has in the registry
  docker buildx build --platform linux/amd64 --provenance=false \
    --label "org.opencontainers.image.title=$2" \
    --label "org.opencontainers.image.source=$url" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
    --label "org.opencontainers.image.created=$(TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)" \
    --output "type=image,name=$1,push-by-digest=true,push=true" --metadata-file "$work/pushed.json" "${@:3}" >&2
  jq -er '."containerimage.digest"' "$work/pushed.json"
}
image() { # image TARGET
  push "$repository" "${repository##*/}" --label "org.opencontainers.image.documentation=$url/blob/$version/docs/guides/lab.md" \
    --build-arg "FLIGHTPATH=$flightpath" --target "$1" --file images/Dockerfile .
}
name() { # name TAG DIGEST
  "${may[@]}" >&2
  # as it is and not within an index, which would have a digest that no attestation is of
  docker buildx imagetools create --prefer-index=false --tag "$repository:$1" "$repository@$2" >&2
  local got
  got=$(docker buildx imagetools inspect --format '{{json .Manifest}}' "$repository:$1" | jq -r .digest)
  [[ $got == "$2" ]] || { echo "publish-images.sh: $repository:$1 is $got, and $2 was pushed" >&2; exit 1; }
}
publish() { # publish DIGEST: with the source in $work/source
  printf 'FROM scratch\nCOPY source /source\n' > "$work/Dockerfile"
  local source
  source=$(push "$repository" "source of what is in ${repository##*/}" "$work")
  name "$version-source" "$source"
  name "$version" "$1"
  echo "$repository:$version@$1"
  rm -r "$work/source"
}

repository=$registry/parliament
digest=$(image parliament)
said=$(docker run --rm "$repository@$digest" parliament version)
said=${said%%$'\n'*} # flightpath's and roost's are after it
# Not what scripts/version.sh says here, which would take a file that was left here for a part of the release as well
[[ $said == "$version-$(git rev-parse HEAD | cut -c1-7)" ]] ||
  { echo "publish-images.sh: the image says that it is $said" >&2; exit 1; }
docker run --rm "$repository@$digest" cat /var/lib/dpkg/status > "$work/packages"
scripts/debian-sources.sh "$work/source" < "$work/packages" >&2
qemu=$(sed -n 's|^FROM ghcr\.io/sineferro/qemu-build:\([^@]*\)@.*|\1|p' images/Dockerfile)
docker run --rm "$repository@$digest" cat /opt/qemu/BUILD-RECORD > "$work/record"
scripts/qemu-source.sh "$work/source" "$qemu" < "$work/record" >&2
publish "$digest"

repository=$registry/parliament-relay
digest=$(image relay)
docker run --rm "$repository@$digest" dnsmasq --version >&2
docker run --rm "$repository@$digest" cat /lib/apk/db/installed > "$work/packages"
alpine=$(docker run --rm "$repository@$digest" cat /etc/alpine-release)
scripts/alpine-sources.sh "$work/source" "${alpine%.*}" < "$work/packages" >&2
publish "$digest"
