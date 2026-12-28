# A lab

A lab is a rack of simulated hardware that you can start on a laptop or in a Kubernetes cluster. Every tray in it has a BMC that
answers Redfish and IPMI. Some trays also have a virtual machine that boots a real operating system. Use a lab to test software
that manages racks, such as a provisioner or a firmware updater, when you have no rack for it.

You write one small file. `parliament lab` reads it and writes either a compose project or a kustomize base. It starts nothing
itself.

One container, or one Kubernetes pod, holds the lab: parliament, one [tyto](https://github.com/sineferro/tyto) for each tray, and
one QEMU for each virtual machine that is on. This guide says **machine** for a virtual machine, and **pod** for a Kubernetes pod.

This page starts with a lab by compose and goes on to a cluster. These pages have the rest:

| Page | Read it to |
|---|---|
| [The trays of a lab](lab-trays.md) | update firmware, attach virtual media, and break a BMC |
| [A lab of your own site](lab-site.md) | use your own racks and platforms in place of the ones that the lab makes |
| [Groups](lab-groups.md) | run each rack in a pod of its own, when one computer is too small |
| [Provisioners](lab-provisioner.md) | install machines over the network, with a tool such as Tinkerbell, MAAS or Ironic |
| [KVM](lab-kvm.md) | make the machines faster |

## Get the images

Each [release](https://github.com/sineferro/parliament/releases) has two of the three images, for Linux on amd64, and docker
or nerdctl fetches them when a lab starts. It has the program `parliament` too: the commands below look for it as
`../bin/parliament`. You make the third image, for the machines' disks, of the first and of Debian's own cloud image. This
needs BuildKit, and no clone. `release` is the tag of the release that your program is of:

```sh
release=v0.5.0
docker build --build-context parliament=docker-image://ghcr.io/sineferro/parliament:$release --target guest \
  -f images/Dockerfile -t ghcr.io/sineferro/parliament-guest:$release https://github.com/sineferro/parliament.git#$release
```

| Image | Holds | Size |
|---|---|---|
| `parliament` | parliament, tyto, [flightpath](https://github.com/sineferro/flightpath), QEMU, dnsmasq, and the [scripts](../../images/bin) that start them | 849 MB |
| `parliament-guest` | The same, and a Debian 13 cloud image for the machines' disks | 1.3 GB |
| `parliament-relay` | dnsmasq and nftables. Only a lab with a [provisioner](lab-provisioner.md) in Kubernetes needs it | 12 MB |

The program of a release writes a lab with the images of that release, as what it writes names files of them. So make the third
image anew when you take a newer program. A program that you built yourself takes the images `dev`, which you build as below.
For others, put a tag into [`images`](#the-lab-file). `docker run --rm IMAGE parliament version` prints the version that an image
has, and after it those of the flightpath and the roost inside.

`parliament` and `parliament-relay` have the tag `latest` too, to try the newest release:
`docker run --rm ghcr.io/sineferro/parliament:latest parliament version`. That name moves, so a lab names a release.
`docker buildx imagetools inspect IMAGE` prints the digest of an image, and
`gh attestation verify oci://IMAGE --repo sineferro/parliament` says which workflow made it, and of which commit.

QEMU is that of the project, [qemu-build](https://github.com/sineferro/qemu-build), with its UEFI firmware. It is in `/opt/qemu`,
whole as it is released, and takes most of the image. `/opt/qemu/BUILD-RECORD` says which build it is. The Debian around it is 13.

### Or build them

You need git, Go 1.27 or newer, and docker or nerdctl with BuildKit. In an empty directory:

```sh
git clone https://github.com/sineferro/parliament
go build -C parliament -o ../bin/ .
tag=$(go list -C parliament -m -f '{{.Version}}' github.com/sineferro/flightpath)
for image in parliament:parliament parliament-guest:guest parliament-relay:relay; do
  docker build --build-arg FLIGHTPATH=$tag -f parliament/images/Dockerfile \
    --target ${image#*:} -t ghcr.io/sineferro/${image%:*}:dev parliament
done
```

The build takes tyto and flightpath from their repositories, tyto at a fixed tag. `--build-arg TYTO=TAG` names another, and
`--build-context tyto=DIR` or `flightpath=DIR` gives a clone of your own. All of a directory that you
give goes into the build, so give a clean clone. What its `.dockerignore` names is left out, and in tyto that is the source: take
that file away first.

If you give an image to others, read [what you owe them](#if-you-give-an-image-to-others).

## A lab in five minutes

This lab has two trays. The first has a machine, which the lab turns on by itself. Make a directory `my-lab` beside `bin` and
work in it:

```sh
mkdir my-lab && cd my-lab
cat > lab.yaml <<END
apiVersion: parliament/v0
kind: Lab
trays: 2
machines: 1
memory: 1024
powered: true
network: namespace
internet: true
END
```

### Make the secrets

The lab needs logins, a token and a certificate. Only you have these, so parliament never writes them. They go into the directory
`secrets`:

```sh
mkdir -m 0700 secrets
echo 'admin:example-password-1:Administrator' > secrets/accounts        # the login of every BMC
openssl rand -hex 24 > secrets/token                                    # the token of parliament's API
openssl rand -hex 24 > secrets/node-token                               # only a lab with groups reads it, and the next
openssl rand -hex 24 > secrets/node-read-token
cat > secrets/user-data <<END
#cloud-config
users:
  - {name: lab, shell: /bin/bash, sudo: "ALL=(ALL) NOPASSWD:ALL", ssh_authorized_keys: ["$(cat ~/.ssh/id_ed25519.pub)"]}
END
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 365 -subj /CN=lab \
  -addext subjectAltName=DNS:lab,DNS:lab.lab.svc -keyout secrets/tls.key -out secrets/tls.crt
chmod 0644 secrets/*
```

Each line of `accounts` is `NAME:PASSWORD:ROLE`. With `powered`, or in [groups](lab-groups.md), the lab uses the first of the
role `Administrator` itself, and does not start if there is none.

**For whoever is only to look**, as a dashboard, write [tokens that may only read](operator.md#tokens-that-may-only-read) into
`secrets/read-tokens`, one a line. In compose a second file, as `readers.yaml` beside `lab.yaml`, gives it to the lab. Start with
`-f compose/compose.yaml -f readers.yaml` then:

```yaml
services: {lab: {secrets: [read-tokens]}}
secrets: {read-tokens: {file: ../secrets/read-tokens}}
```

In Kubernetes it is the key `read-tokens` of the Secret `lab`.

Other users cannot open the directory. The files in it are open, because the lab runs as another user than you. Keep `secrets/`
out of git.

### Start it

```sh
../bin/parliament lab compose lab.yaml --out compose
docker compose -f compose/compose.yaml up -d
docker compose -f compose/compose.yaml logs -f       # a line of JSON says that every BMC is up
```

Your tools run in a container on the same network, where the lab has the name `lab`. The first BMC is at port 10001 and the second
at 10002:

```sh
docker run --rm -it --network lab_lab -v ~/.ssh/id_ed25519:/key:ro alpine:3.25
```

The network has the name `NAME_lab`, where NAME is the `name` of the lab file. In that container:

```sh
apk add curl openssh-client
curl -sk -u admin:example-password-1 https://lab:10001/redfish/v1/Systems/1     # "PowerState":"On"
ssh -i /key -p 20001 lab@lab                                                    # the machine, after a minute or two
```

The machine reaches the internet, but by address alone until you [name a DNS server](#the-network).

Now cut the power of the whole rack, as in [getting started](getting-started.md), and look at the BMC again. In `my-lab` on your
computer:

```sh
lab() { docker compose -f compose/compose.yaml exec -T -u 1000 lab "$@"; }
api() {                                                         # the token goes by stdin, as arguments can be read by others
  at=$1; shift
  printf 'Authorization: Bearer %s' "$(cat secrets/token)" | lab curl -sSk -H @- "https://127.0.0.1:7443/v0/$at" "$@"
}

api facts/feed -d '{"feed": "r1-feed", "on": false}'
api facts/feed -d '{"feed": "r1-feed", "on": true}'
```

`docker compose -f compose/compose.yaml down` ends the lab and keeps the machines' disks. With `-v` it deletes the disks too.

**With nerdctl** you use the same files. Three things differ:

- nerdctl ignores `internal: true` and prints a warning. The lab still keeps its machines inside the project's network. Your other
  containers on that network do reach the internet.
- Without root, [KVM](lab-kvm.md#containers-without-root) needs one more step.
- The kernel needs nftables with NAT, because the lab forwards ports to its machines.

## The lab file

[examples/lab](../../examples/lab) has a lab file and everything that parliament writes from it.

| Key | Holds | Default |
|---|---|---|
| `name` | The name of the lab and of its objects. The machines' serial numbers and MACs come from it. It cannot begin with `bmc-` or `host-` | `lab` |
| `racks` | How many racks there are | 1 |
| `trays` | How many trays each rack has | None: you have to give it, or a `site` |
| `machines` | How many trays of each rack have a machine. The lab counts from the first tray | 0 |
| `memory` | The memory of each machine, in MiB | 2048 |
| `disk` | The size of each of a machine's two disks in MiB, at least 4096. The files grow as the machine writes | 8192 |
| `powered` | Whether the lab turns the machines on at its start. Otherwise a tool turns them on by their BMCs | `false` |
| `ports` | The TCP ports of each machine that can be reached from outside, at most 10 | `[22]` |
| `network` | What the machines reach: `none`, `namespace`, or the name of a network. See [the network](#the-network) | `none` |
| `internet` | Whether the machines reach the internet too. It needs `network: namespace` | `false` |
| `address` | The lab's own address on the machines' network, and the length of that network. The machines get the addresses after it | `10.77.0.1/24` |
| `dhcp` | Whether the lab gives out [the machines' addresses](#the-machines-addresses). With `false` each disk has a fixed one | `true`, but `false` with a `provisioner` or a named network |
| `ethernet` | Whether the machines are cabled to simulated [Ethernet switches](#ethernet-switches) | `false`: one bridge joins all machines |
| `networks` | The file of [networks inside](#networks-inside), beside this file | None but that of `ethernet` |
| `provisioner` | The software that installs the machines. Their disks are then empty. See [provisioners](lab-provisioner.md) | None |
| `card` | What each machine's network card is: `virtio`, or `e1000e`, an Intel card for software that leaves out virtio's. [In a site of your own](lab-site.md#cards) it is the one with the cable | `virtio` |
| `slots` | [PCI devices of other programs](#pci-devices-of-other-programs) in the machines, by the number of the slot, 1 to 8 | None |
| `kvm` | Whether the machines run by [KVM](lab-kvm.md) | `false`: they run in software |
| `kvmGroup` | The number of the group that owns `/dev/kvm` on the cluster's nodes. Compose finds it by itself | None: the device is open to all |
| `together` | What runs in [one pod](lab-groups.md): `site`, `device`, or the kind of a place, such as `rack` | `rack` for several racks, otherwise `site` |
| `images` | The `registry` and the `tag` of the images | `ghcr.io/sineferro`, and the release of the program that writes the lab. `dev` for a program that is not a release's |
| `site`, `roost`, `uplink` | [A site of your own](lab-site.md), in place of `racks`, `trays` and `machines` | The lab makes the site |

Parliament refuses an unknown key and a value that cannot work, and names the place. The exit code is then 2.

**Names.** The trays are `r1-tray-01`, `r1-tray-02` and so on.

**Ports.** The BMCs are at ports 10001, 10002 and on, in the order of the names. The BMCs of the switches come after those of the
trays. Machine 1 is at port 20001 for the first of `ports`, and at 21001 for the second. Machine 2 is at 20002 and 21002.

A lab has at most 999 machines, and no more than fit into the network of `address`.

### PCI devices of other programs

A program such as [cuckoo](https://github.com/sineferro/cuckoo) can be a PCI card, for the driver of the machine's own kernel. It
listens at a unix socket, by the protocol vfio-user. `slots` says in which directory the sockets of a slot are:

```yaml
slots: {1: {vfio-user: /cards}}
```

The device in slot 1 of the machine `r1-tray-01` is then at `/cards/r1-tray-01`, and each machine has one of its own. A device may
have up to 127 virtual functions, with a socket each:

```yaml
slots: {1: {vfio-user: /cards, functions: {count: 2}}}
```

These are at `/cards/r1-tray-01.vf1` and `/cards/r1-tray-01.vf2`, where cuckoo has them. The machine sees them once its driver
turns them on, as by `sriov_numvfs`. The slots of one machine have at most 128 functions together, the devices themselves counted.

- **You run the programs**, and mount the directory into the container that runs the machines. In compose it is `lab`, or that of
  [its group](lab-groups.md). In Kubernetes, patch a container and an `emptyDir` into the same pod.
- **Every machine of the lab needs its program**, and before it is turned on. A machine without it does not stay on.
- The lab's containers run as user 1000, who has to be able to open the sockets. Such a program reads and writes all memory of its
  machine.
- tyto takes no snapshot of a machine that is on.

**A device can be a part of the server.** Then a card that is pulled or replaced at the BMC goes from its machine too, and comes
back with it. `part` names the part as `hardware.yaml` of the server's platform does:

```yaml
slots: {1: {vfio-user: /cards, part: card1}}
```

- **Every server with a machine needs that part**, as they all have the same slots. The trays that the lab makes have no card
  among their parts, so this is for [a site of your own](lab-site.md) on platforms that have one. Two slots cannot name one part.
- **tyto refuses a part that the platform lacks**, as only it reads the platform. The lab then ends, and the last lines of its log
  name the slot and the part. In a [group](lab-groups.md) it is the group's log, and the node is started again every 2 seconds.

**The device can take the part's numbers.** With `control: true` tyto tells the device its serial number, part number and
addresses, which are those that the BMC shows, each time before it connects:

```yaml
slots: {1: {vfio-user: /cards, part: card1, control: true}}
```

- **The program listens at a second socket for this**, which is `/cards/r1-tray-01.control` for the device at `/cards/r1-tray-01`.
  Start it so. A device that is not told gets no connection.
- **It needs `part`**, whose numbers these are.
- **The program has to take the call**: [cuckoo](https://github.com/sineferro/cuckoo) v0.3.0 or later, or another that does.

[The guide to tyto](https://github.com/sineferro/tyto/blob/v0.15.0/docs/guides/serve.md#the-guests-pcie-slots) has the rest.

## In a cluster

### What the cluster needs

- **A device plugin** that gives `/dev/net/tun` to a pod. The base asks for `devic.es/tun`, a name of
  [generic-device-plugin](https://github.com/squat/generic-device-plugin). Run that plugin as a DaemonSet with these arguments,
  where `count` is how many labs one Kubernetes node may hold:

  ```
  --device={"name":"tun","groups":[{"count":8,"paths":[{"path":"/dev/net/tun"}]}]}
  --device={"name":"kvm","groups":[{"count":8,"paths":[{"path":"/dev/kvm"}]}]}
  ```
- **A namespace for each lab**, because the names of the Services do not contain the lab's name.
- **The Pod Security level `privileged`** for that namespace, because one init container needs `NET_ADMIN` to make the machines'
  bridge. After that only the container that gives out addresses keeps a capability.
- **A network that enforces NetworkPolicy.** Otherwise the machines reach more than the lab file says.
- **IPv4 forwarding in a pod**, for a lab with machines. Most clusters have it on. If not, the init container ends and says so.
  Then set the sysctl `net.ipv4.ip_forward` to 1 for the pod, in [an overlay](#change-what-is-written). Kubernetes counts it among
  the unsafe ones, so the kubelet has to allow it by `--allowed-unsafe-sysctls`.

### Start it

The secrets are [the same files](#make-the-secrets). The nodes of the cluster need the images too.

```sh
parliament lab kustomize lab.yaml --out base
kubectl create namespace lab
kubectl -n lab create secret generic lab --from-file=secrets/accounts --from-file=secrets/token --from-file=secrets/node-token \
  --from-file=secrets/node-read-token --from-file=secrets/user-data
kubectl -n lab create secret tls lab-tls --cert=secrets/tls.crt --key=secrets/tls.key
kubectl -n lab apply -k base
kubectl -n lab rollout status statefulset/lab
```

cert-manager can make the Secret `lab-tls` instead, for the name `lab.NAMESPACE.svc`.

| Service | Leads to |
|---|---|
| `lab` | [Parliament's API](operator.md#the-operator-api), by TLS at 443 |
| `bmc-r1-tray-01` | The BMC: Redfish at 443 and IPMI at 623 |
| `host-r1-tray-01` | The machine, at the `ports` of the lab file |
| `bmc-switch-r1` | The BMC of a switch, with `ethernet: true` |

For serial over LAN use the BMC's port in the pod, such as `ipmitool -p 10001`. The Service has that port too. The BMC tells the
tool this port for the console, so 623 does not work there.

**The Services lead to the pod even while it is not ready.** One container of the pod gives out addresses. Kubernetes waits longer
each time that it has to start this container again. Without this setting nobody would reach the API, the BMCs or the machines in
that time, although they still run. The price is small: while the lab starts, a client gets a refused connection, where it would
otherwise get no answer. So let your tools try again, or wait for `kubectl rollout status`.

### Change what is written

Parliament writes the whole base again each time. If the directory has a file that parliament did not write, it changes nothing
and exits with 4. Put your own changes into an overlay beside the base, such as
[examples/lab/overlay](../../examples/lab/overlay/kustomization.yaml): the namespace, other images, a storage class, or one more
NetworkPolicy. In compose, use a second file after another `-f`.

Kubernetes does not let you change the volume of a StatefulSet. If you change the number of machines or their `disk`, run
`kubectl -n lab delete statefulset lab` before you apply. The volume stays, with its old size.

**Tools in another namespace** are kept out by the lab's NetworkPolicy. A second policy lets them in.
[tools.yaml](../../examples/lab/overlay/tools.yaml) is an example. It names the ports of the pod, not those of the Services.

### Change a secret

- The lab reads a new token at its next start. Kubernetes gives it a new certificate without a new start, and so it does other
  `read-tokens`, some time after the Secret has changed. In compose they are for the next start too.
- cloud-init reads `user-data` at the first boot of a machine, and the lab makes a disk only once. If you change `user-data`,
  `disk`, `network` or `dhcp`, delete the machines' disks. If the addresses are fixed, do the same after a change of `address`.

## After the lab starts again

The volume keeps the machines' disks and the facts of the site. So after a new start:

| | |
|---|---|
| Cables and feeds | As they were. A cable that was out is still out |
| Faults of a network, such as a switch that you stopped | Gone |
| The BMCs | New ones. What a tool did to them is gone: firmware is at its first version, for example |
| The machines | Off, unless `powered` is on. The pod or the container ended, and that cut their power |

The site is not `valid` until you [accept](operator.md#accepting-a-run) that the nodes are new. `why` says `new-run`.

If you change the lab file so that it makes another site, the lab does not start while a fact differs from the beginning, such as
a cable that is out. The log says so. To begin anew:

- **By compose**, before `up`: `docker compose -f compose/compose.yaml run --rm -u 1000 lab rm /data/run/kept`
- **In Kubernetes**: `kubectl -n lab set env statefulset/lab -c lab FRESH=yes`. Take it away again with `FRESH-` once the lab is
  up, because the lab begins anew at every start while it is set.

## The network

The machines always reach each other. `network` says what else they reach:

| `network` | A machine reaches | What holds it to that |
|---|---|---|
| `none` | Only the other machines | Rules in the pod |
| `namespace` | The pods of the lab's namespace, its own BMCs, and the cluster's DNS. In compose: the project's network, by address and not by name | The NetworkPolicy. In compose: rules in the container |
| `namespace` with `internet: true` | The same and the internet, but no private address | The same |
| A name | That network, with the machine's own MAC | Whoever runs that network |

**DNS.** With `network: namespace` the machines ask the lab, and the lab hands their questions to one server. That is the first
in the `/etc/resolv.conf` of its container that has an IPv4 address and is not on loopback: in Kubernetes the cluster's DNS.
Docker names only itself there, at `127.0.0.11`, which machines cannot use. The lab then drops the questions, and its log says so.
In compose, `NAMESERVER` in the environment names a server, and it comes before the one of `/etc/resolv.conf`:

```sh
NAMESERVER=192.0.2.53 docker compose -f compose/compose.yaml up -d
```

Take a server that you trust with the names that your machines ask for. With `internet: true` it may be at any address. Without it
the machines reach a server on the project's network alone.

**A network of your own** has to be there before the lab. In compose it is a docker network. In Kubernetes it is a
NetworkAttachmentDefinition for Multus, in the lab's namespace:

```yaml
network: hosts
address: 10.79.0.10/24
```

- The lab takes this address, and the machines take the ones after it. So the network must not give out any of them itself.
- The network has to carry several MACs for one pod. The plugin `bridge` without IPAM does. `macvlan` and `ipvlan` do not.
- No NetworkPolicy works on it.

If your cluster has public addresses for pods, Services or nodes, exclude them in a policy of your own when `internet` is on. The
lab's policy excludes only private ones.

## The machines' addresses

The lab gives each machine an address by DHCP. A system that sends its machine's name gets the address that the lab file has for
that machine: the first one after `address` for machine 1, and so on. cloud-init sends that name. Any other system gets a free
address. A lease lasts an hour. With `network: namespace` the lab also gives a gateway and DNS.

The lab gives out no addresses if the file has a `provisioner` or `dhcp: false`, or if the machines are on a named network.

**The ports follow the machine.** Port 20001 and the Service `host-r1-tray-01` lead to the address that machine 1 has now, whoever
gave it. The lab learns the address from the packets that the machine sends. `lab-machines` shows it:

```sh
docker compose -f compose/compose.yaml exec lab lab-machines
kubectl -n lab exec lab-0 -c dhcp -- lab-machines
```

```
r1-tray-01 10.77.0.50 learned
r1-tray-02 10.77.0.3 start
```

`start` means that the machine has sent nothing yet, so the port leads to the address of the lab file. If you use a provisioner in
Kubernetes, write `-c relay` in place of `-c dhcp`.

What to know about it:

- Only IPv4 addresses in the network of `address` count.
- If a machine has two such addresses, the port leads to the one that it sent from last.
- If a machine changes its address, the lab finds it again when the machine next sends something. Open connections break.
- If a machine gives up its address and another machine gets it, the port leads to the other machine until the first one sends
  again.
- If you set an address by hand inside a machine, the DHCP server does not know it and may give it to another system.
- In [groups](lab-groups.md) the ports do not follow. They lead to the address of the lab file.
- In Kubernetes, `lab-machines` does not work with `dhcp: false` or on a named network, because no container there may read the
  addresses. The ports follow all the same.
- The kernel has to be 5.10 or newer.

If the DHCP server ends, the machines keep their addresses until the leases end. Kubernetes starts the server again. Compose does
not, so restart the lab.

## Ethernet switches

With `ethernet: true` each rack has a simulated switch, and [flightpath](https://github.com/sineferro/flightpath) carries the
machines' frames over the cables of the site. If you pull a cable, the machine loses its link.

```yaml
racks: 2
trays: 2
machines: 2
network: namespace
internet: true
ethernet: true
```

- The switch of rack 1 is `switch-r1`. Tray 3 is at its port `swp3`.
- Several racks are joined by two more switches, `switch-spine-1` and `switch-spine-2`. Ports `swp62` and `swp63` of a rack's
  switch lead to them.
- A rack has at most 61 trays, and there are at most 63 racks.
- Every switch has a BMC and needs power, as a tray does. When its power comes back, a switch starts by itself, and
  [a tray stays off](lab-trays.md).

**Frames can be lost in a burst**, as a Unix socket of a new container holds 10 of them. In compose the lab sets the sysctl
`net.unix.max_dgram_qlen` to 512 for its machines. In Kubernetes it does not: set it for the pod as [the one for
forwarding](#what-the-cluster-needs). It is an unsafe one there too.

**One port leads out of the lab**: `swp64` of the first spine, or of `switch-r1` if there is one rack. SSH from outside, DNS and
the internet all go through it. While that switch is off, you reach no machine from outside.

With the functions `lab` and `api` from [above](#start-it):

```sh
card=r1-tray-01/host.cable.1

api facts/path -d '{"path": "r1-tray-01-cable", "out": true}'          # pull the cable; false puts it back
api facts/link -d '{"link": "'$card'", "to": "switch-r2/swp9"}'        # move the plug to a free port of the other rack
api facts/link -d '{"link": "'$card'", "loss": 0.1}'                   # lose a tenth of the frames, each way; 0 ends it
api facts/link -d '{"link": "'$card'", "delay": "5ms"}'                # add 5 ms each way
api facts/path -d '{"path": "r1-spine-1-cable", "out": true}'          # the racks stay joined by the other spine
api networks/fault -d '{"network": "ethernet", "kind": "switch-stop", "of": "switch-r1", "on": true}'
lab cat /data/run/networks/ethernet/neighbours.json                    # what each switch hears by LLDP
```

In Kubernetes write `kubectl -n lab exec -i lab-0 -c lab -- "$@"` in the function `lab`. [The cable of a
link](operator.md#the-cable-of-a-link) and [faults of a network](operator.md#faults-of-a-network) have all that you can do.

## Networks inside

The lab can run InfiniBand, NVLink and more Ethernet over the cables of [your site](lab-site.md). Write [a file of
networks](operator.md#networks-inside), and name it in the lab file:

```yaml
site: site.yaml
networks: networks.yaml
```

`parliament lab` holds the file to the site and puts it into the lab. With `ethernet: true` the lab's own network is added to it.

- **The paths in it are the container's**, so they are whole: `/usr/bin/ibsim`, and `/ufm-token` for a file that you mount. A
  token or a key there has to be [closed to others](operator.md#options-of-serve) for the user of the container. What these files
  hold is seen when the lab starts. All else that would keep the lab from starting is refused here, as UFM's API at `ADDRESS:`
  without a certificate.
- **`ADDRESS:`** stands for the container's own address, as in `data: {listen: "ADDRESS:8432", ports: [r1-tray-01/hca0]}`.
  [What `ports` takes](operator.md#cards-that-send-data) is with the other keys.
- **`limits`** beside `ports` gives [the cables a speed](operator.md#limits-of-cables), to compare two runs in one lab. Measure
  what the computer holds while the machines are on and busy: `flightpath measure-limit` in the container of the lab.
- **InfiniBand needs ibsim and OpenSM, which the image does not have.** Without them the lab ends at its start and says which
  program is not there. Make an image from the lab's that has them, and name it in what you lay over this lab.
- **No port of a network is open to others.** Lay a Service, or a port of compose, and a policy over the lab for NMX-C or for
  UFM's API.

A switch hears of a machine only if the machine runs `lldpd`. Debian's image does not have it, so add `packages: [lldpd]` to
`user-data`, which needs the internet and [DNS](#the-network). If the network fails, `why` in `/v0/status` says
`network-failed`, and parliament starts it again after 5 seconds.

## Sizes

These were measured once, on one computer. Yours will differ.

| | Takes |
|---|---|
| A tray, or a switch | 40 MiB of memory. The base asks for 48 MiB and 0.03 of a processor |
| A machine | Its `memory` and 96 MiB more. In software up to 256 MiB more on top. The base asks for half a processor, and a boot in software uses nearly two |
| Carrying Ethernet frames | 64 MiB and a quarter of a processor |
| Everything else | 256 MiB and a quarter of a processor |
| Disk | About 1 GiB for each Debian machine. The base asks for the full size of both disks |

A rack of 18 trays, each with a machine of 4 GiB, asks for 79 GiB of memory in software and 75 GiB with KVM. If no node of the
cluster has room, Kubernetes does not start the lab.

## What does not work

- **Kubernetes cuts the machines' power** when it deletes the pod. Shut down the guests first, or they lose what they had not
  written.
- **You cannot take a snapshot** of a site with machines, and `clock.scale` has to be 1. See
  [hosts that are virtual machines](operator.md#hosts-that-are-virtual-machines).
- **You cannot turn a machine on in the same second in which you forced it off.** Its BMC answers 500. Try again a second later.
- **Without `ethernet: true` the machines have no cables.** One bridge joins them all.
- **Every machine has a second network card, and no cable leads to it.** An installer may wait for it, for about two minutes at
  each start. [The lab for Ironic](https://github.com/sineferro/belfry/tree/main/labs/ironic#tricks) in belfry shows how to end
  that. A machine has a card for each EthernetInterface of its platform, so in [a site of your own](lab-site.md) a platform with
  one gives it one card. Nobody has tried that yet.
- The switches have no VLANs, LACP or MLAG, and you cannot log in to them. Their BMCs show the power and not the ports.
- In compose the BMCs have no address of their own, only ports.
- Compose cannot reach a provisioner through a relay.
- There is no IPv6.

Nobody has run a lab yet for longer than some minutes, with more than four machines at once, in a cluster other than kind and k3s,
or with groups on more than one computer. `lab-machines` beside a relay and a named network by Multus have not been tried either.

## If you give an image to others

You then owe them the source of the programs under the GPL, above all QEMU. For the two images of a release it is beside them,
by the release's tag with `-source` after it. There is no `latest-source`:

```sh
docker create --name source ghcr.io/sineferro/parliament:v0.5.0-source none
docker cp source:/source . && docker rm source
```

For an image that you built, `scripts/debian-sources.sh`, `scripts/qemu-source.sh` and `scripts/alpine-sources.sh` fetch it.

- `/usr/share/doc` in the image has the licence of each Debian package.
- `/opt/qemu` has the licences of QEMU and of the libraries in it, as `LICENSE` and `LICENSE.glib`, and those of its UEFI firmware
  in `share/qemu/edk2-licenses.txt`.
- `/usr/share/doc/parliament` has one file each for parliament, tyto and flightpath, with their licences and those of Go and of
  all their modules. All of these are permissive.
- The images have no driver, tool or firmware of NVIDIA's. flightpath has code that was generated from NVIDIA's definition of one
  protocol, which is under Apache-2.0.

| Part | Licence | Source |
|---|---|---|
| QEMU, with the libraries in it | GPL, version 2, with parts under others | The archive `qemu-build-BUILD-source.tar.xz` of its [release](https://github.com/sineferro/qemu-build/releases), where BUILD is the `tag` in `/opt/qemu/BUILD-RECORD`. In `/source` it is in `qemu-build` |
| QEMU's firmware: edk2, SeaBIOS, iPXE and others | BSD-2-Clause-Patent for edk2, GPL and LGPL for most others | The same archive, in QEMU's `roms` |
| iproute2, nftables, dnsmasq, fdisk, dash, coreutils, bash | GPL, version 2 and others | Debian's source packages, at the versions that `dpkg-query -W` prints. snapshot.debian.org keeps each |
| mtools | GPL-3.0-or-later | The same |
| glibc and most libraries | LGPL and others | The same |
| The Debian system in `parliament-guest`, with Linux | GPL-2.0 and many others | The same, for the packages in the manifest beside the cloud image |
| dnsmasq, nftables, busybox and apk-tools in `parliament-relay` | GPL-2.0 | Alpine's aports, branch 3.25, and what its APKBUILD files name |
