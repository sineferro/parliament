# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# The images of a lab, each a target: parliament, guest and relay. The context is this repository. docs/guides/lab.md has the
# commands
FROM scratch AS tyto
ARG TYTO=v0.16.2
ADD --keep-git-dir=true https://github.com/sineferro/tyto.git#${TYTO} /

FROM scratch AS flightpath
# No default, as go.mod names the release. --build-arg FLIGHTPATH=TAG says it here, or --build-context flightpath=DIR gives a
# clone, as scripts/check-images.sh does
ARG FLIGHTPATH
ADD --keep-git-dir=true https://github.com/sineferro/flightpath.git#${FLIGHTPATH:?set-it-to-a-tag-or-give-a-build-context} /

FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
ENV CGO_ENABLED=0
COPY . /src/parliament
COPY --from=tyto . /src/tyto
COPY --from=flightpath . /src/flightpath
# scripts/version.sh of each has its version from the .git beside it, or from an archive that git made, and fails without either.
# The licences of all three are gathered by the tool that parliament names
RUN release=$(cd /src/parliament && go tool -n release) \
 && mkdir -p /out/bin /out/licenses && for of in tyto flightpath; do cd /src/$of \
 && stamp=$(scripts/version.sh) \
 && go build -trimpath -o /out/bin/$of \
   -ldflags "-X main.stamped=$stamp" . \
 && "$release" licenses . > /out/licenses/$of || exit 1; done \
 && cp -r /src/tyto/testing/roost /out/roost && cp -r /src/parliament/images/roost/. /out/roost/

FROM build AS compiled
RUN cd /src/parliament && mkdir /out/program \
 && stamp=$(scripts/version.sh) \
 && go build -trimpath -o /out/program/parliament-linux-amd64 \
   -ldflags "-X main.stamped=$stamp" . \
 && go tool release licenses . > /out/program/LICENSES.txt

# Files by the names that a release gives them, as scripts/release-image.sh puts those of the release in the place of this stage
FROM scratch AS program
COPY --from=compiled /out/program /

# Debian 13 with the project's QEMU and its firmware in /opt/qemu, which tyto is tested with. The tag stands here itself, as
# Dependabot changes no argument, and scripts/release-image.sh reads it to find QEMU's source
FROM ghcr.io/sineferro/qemu-build:11.2.0-sineferro-5@sha256:55997013e831ee3370848e6fa79f582254a90f896778efef53285d1948e7131e AS os
FROM os AS parliament
# in place of the base's own, which are those of QEMU alone
LABEL org.opencontainers.image.title=parliament \
  org.opencontainers.image.description="A lab of simulated racks: parliament, tyto, flightpath and QEMU" \
  org.opencontainers.image.source=https://github.com/sineferro/parliament \
  org.opencontainers.image.url=https://github.com/sineferro/parliament \
  org.opencontainers.image.version=
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl dnsmasq-base fdisk iproute2 mtools nftables \
 && rm -rf /var/lib/apt/lists/* /var/cache/* /var/log/* \
 && install -d -o 1000 -g 1000 -m 0700 /data
COPY --from=build /out/licenses /usr/share/doc/parliament
COPY --from=build /out/roost /opt/roost
COPY --from=build /out/bin /usr/local/bin/
COPY --from=program --chmod=0644 LICENSES.txt /usr/share/doc/parliament/parliament
COPY --from=program --chmod=0755 parliament-linux-amd64 /usr/local/bin/parliament
COPY images/bin/lab-dhcp images/bin/lab-disks images/bin/lab-ethernet images/bin/lab-machines images/bin/lab-net \
  images/bin/lab-nodes images/bin/lab-qemu images/bin/lab-serve images/bin/lab-up /usr/local/bin/
USER 1000:1000
ENTRYPOINT []
CMD ["parliament", "--help"]

# Another system is another qcow2 or raw disk at /guest/disk.img, which boots by UEFI and has cloud-init. If it calls its first
# card another name than enp0s16f0, GUEST_NIC in the environment of the lab says which
FROM parliament AS guest
# made here, as some BuildKit gives the directory that ADD makes the mode of the file, and then nobody can enter it
WORKDIR /guest
WORKDIR /
ADD --chmod=0444 --checksum=sha256:92a8719093c4412930e76414d0a45cda31015dad9a655654a7b30e5aa59ac745 \
  https://cloud.debian.org/images/cloud/trixie/20261217-2695/debian-13-generic-amd64-20261217-2695.qcow2 /guest/disk.img

# dnsmasq has the split relay from 2.92 on, which Debian 13 lacks
FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e AS relay
RUN apk add --no-cache 'dnsmasq>=2.92' nftables
COPY images/bin/lab-machines images/bin/lab-relay /usr/local/bin/
CMD ["lab-relay"]
