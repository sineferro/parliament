#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Builds the images of a lab, starts one by compose, and waits until its API says that all of it is up, its switches run and
# its machine answers. Then one for each other network that machines may be on, one of them in groups. In each its machine tries
# what it is to reach and what not, and in two the programs are looked at for what they may do. Last is a site and a roost from
# outside of the images, which has no machines.
# CLI is docker or nerdctl. BUILD holds more arguments for the build, as --build-context tyto=DIR. flightpath is taken as go.mod
# has it: from the directory beside this one as long as it says so, and else by its version. It takes away again what it made.
set -euo pipefail
cd "$(dirname "$0")/.."
cli=${CLI:-docker} registry=localhost/parliament-check-$$ hosts=parliament-check-$$-hosts
dir=$(mktemp -d)
compose() { "$cli" compose -p "parliament-check-$$" -f "$dir/compose/compose.yaml" "$@"; }
# shellcheck disable=SC2329 # the trap calls it
clean() {
  [ ! -e "$dir/compose" ] || compose down -v || true
  "$cli" network rm "$hosts" > /dev/null 2>&1 || true
  "$cli" rmi -f "$registry"/parliament{,-guest,-relay}:check > /dev/null || true
  rm -r "$dir"
}
trap clean EXIT

flightpath=()
if [[ ${BUILD:-} != *flightpath=* && ${BUILD:-} != *FLIGHTPATH=* ]]; then
  has='{{.Version}} {{with .Replace}}{{.Path}}{{end}}'
  read -r version replaced < <("${GO:-go}" list -m -f "$has" github.com/sineferro/flightpath)
  if [[ -n $replaced ]]; then
    flightpath=(--build-context "flightpath=$replaced")
  else
    flightpath=(--build-arg "FLIGHTPATH=$version")
  fi
fi
build() {
  # shellcheck disable=SC2086 # BUILD is several arguments
  "$cli" build ${BUILD:-} "${flightpath[@]}" --target "$1" -t "$registry/$2:check" -f images/Dockerfile .
}
build parliament parliament
build guest parliament-guest
build relay parliament-relay
"$cli" run --rm "$registry/parliament-relay:check" dnsmasq --version > /dev/null
version=$("$cli" run --rm "$registry/parliament:check" parliament version)
version=${version%%$'\n'*} # flightpath's and roost's are after it
if [[ $version == unknown ]]; then
  echo "parliament in the image does not know its version: this directory and flightpath's have to be git clones" >&2
  exit 1
fi

# file is a lab file of two trays in each rack, the first with a machine, and with the lines that it is given
file() {
  printf '%s\n' 'apiVersion: parliament/v0' 'kind: Lab' 'trays: 2' 'machines: 1' 'memory: 1024' 'powered: true' \
    "images: {registry: $registry, tag: check}" "$@" > "$dir/lab.yaml"
}
mkdir "$dir/secrets"
echo 'admin:not-a-secret-1:Administrator' > "$dir/secrets/accounts"
echo not-a-secret-token-1 > "$dir/secrets/token"
echo not-a-secret-token-2 > "$dir/secrets/node-token"
echo not-a-secret-token-3 > "$dir/secrets/node-read-token"
# the machine sends to where scripts/try-machine.sh tells it
cat > "$dir/secrets/user-data" <<END
#cloud-config
write_files:
- path: /usr/local/bin/sends
  permissions: "0755"
  content: |
    #!/usr/bin/python3
    import socket, subprocess
    told = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    told.bind(("", 7000))
    while True:
        protocol, address, port, gateway = told.recv(100).decode().split()
        # a machine that is given no way out would send nothing, whatever the lab lets through
        subprocess.run(["ip", "route", "replace", "default", "via", gateway])
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM if protocol == "tcp" else socket.SOCK_DGRAM) as s:
            s.setblocking(False)
            if s.connect_ex((address, int(port))) == 0:
                s.send(b"x")
runcmd:
- [systemd-run, --property=Restart=always, /usr/local/bin/sends]
END
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 1 -subj /CN=lab -addext subjectAltName=DNS:localhost \
  -keyout "$dir/secrets/tls.key" -out "$dir/secrets/tls.crt" 2> /dev/null
chmod 0644 "$dir"/secrets/*

ask() { compose exec -T lab curl -sSf --cacert /run/secrets/tls.crt -H 'Authorization: Bearer not-a-secret-token-1' "$1"; }
# starts writes lab.yaml's project and starts it, and waits until its site is valid and the command after that holds in it
starts() {
  go run . lab compose "$dir/lab.yaml" --roost examples/rack/roost --out "$dir/compose"
  compose up -d
  for _ in $(seq 150); do
    if said=$(ask https://localhost:7443/v0/status 2> /dev/null) && [[ $said == *'"valid":true'* ]] &&
      compose exec -T -u 1000 lab "$@"; then
      return
    fi
    sleep 2
  done
  compose logs
  exit 1
}
# tries has the first machine try each target, as scripts/try-machine.sh has them
tries() { compose exec -T lab bash -c "$(cat scripts/try-machine.sh)" try-machine.sh "$@"; }
# rights PART PROGRAM...: none of these has any in that container
rights() { compose exec -T "$1" bash -c "$(cat scripts/check-rights.sh)" check-rights.sh "${@:2}"; }

# What no machine gets to: the lab's API and BMCs at the address that the machines have beside them, and private networks, of
# which a cloud's metadata is one.
never=(no:tcp:gateway:7443 no:tcp:gateway:10001 no:tcp:10.99.0.1:443 no:tcp:169.254.169.254:80)
# What one gets to only by `network: namespace`, or by `internet: true`
around=(tcp:pod:7443 tcp:pod:10001 tcp:beside:80)
outside=tcp:192.0.2.1:443

file 'ethernet: true'
# shellcheck disable=SC2016 # it is for the shell in there
starts timeout 5 bash -c 'test -e /data/run/networks/ethernet/neighbours.json &&
  read -r said < /dev/tcp/10.77.0.2/22 && [[ $said == SSH-* ]]'
echo "the lab is up, and its machine has booted"
rights lab parliament tyto qemu-system-x86
tries 10.77.0.2 10.77.0.1 "${never[@]}" "${around[@]/#/no:}" "no:$outside" no:udp:gateway:53 yes:udp:gateway:67
echo "its machine reaches nothing of the lab, and nothing outside"
compose down -v

file 'network: namespace'
starts true
tries 10.77.0.2 10.77.0.1 "${never[@]}" "${around[@]/#/yes:}" "no:$outside"
echo "with network: namespace it reaches what is around the lab"
compose down -v

file 'racks: 2' 'ethernet: true' 'network: namespace' 'internet: true'
NAMESERVER=192.0.2.1 starts true
tries 10.77.0.2 10.77.0.1 "${never[@]}" "${around[@]/#/yes:}" "yes:$outside" yes:udp:gateway:53 \
  no:udp:pod:8433 no:udp:beside:8433 no:tcp:beside:15001
# only now, as a valid run does not say that the machine of a group has begun
rights lab parliament
rights lab-r1 tyto flightpath qemu-system-x86
echo "with internet: true and in groups it reaches the internet, and not what runs between the groups"
compose down -v

"$cli" network create --subnet 10.79.0.0/24 "$hosts" > /dev/null
file "network: $hosts" 'address: 10.79.0.10/24'
starts true
tries 10.79.0.11 10.79.0.10 "${never[@]}" "${around[@]/#/no:}" "no:$outside" no:udp:gateway:53
echo "on a network of the user's it reaches nothing by the lab"
compose down -v

cp -r examples/rack/roost "$dir/my-rack"
printf 'apiVersion: parliament/v0\nkind: Lab\nsite: %s\nroost: my-rack\nimages: {registry: %s, tag: check}\n' \
  "$PWD/examples/small-rack/rack.yaml" "$registry" > "$dir/lab.yaml"
starts grep -q tray-4 /data/run/inventory
echo "a site of one's own is up"
