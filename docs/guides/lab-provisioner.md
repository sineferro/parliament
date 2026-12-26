# Provisioners and the machines of a lab

A provisioner is software that installs machines over the network. [A lab](lab.md) can give it empty machines with BMCs. The
machines boot from the network, and the provisioner gives them their addresses.

This page says what any such software needs. [Whole labs](#whole-labs-for-some-tools) are in belfry, for Tinkerbell, MAAS, Ironic
and Warewulf. [Provisioning by network](operator.md#provisioning-by-network) says how this works without a lab.

**While a machine is powering on or off, its BMC answers another power request with 500.** A tool that repeats a request has to
try again once the machine is on or off.

## In a namespace of its own

In Kubernetes the provisioner runs in another namespace. The lab file names its DHCP Service, as `SERVICE.NAMESPACE`:

```yaml
network: namespace
provisioner: dhcp.prov
```

- The machines' disks are empty.
- The lab's pod has a DHCP relay, which passes the machines' requests to that Service.
- The NetworkPolicy lets the namespace `prov` reach the BMCs, and lets the machines reach `prov`, both at every port.
- The provisioner may give a machine any address in the network of `address`, but not the lab's own.
  [The machine's ports follow](lab.md#the-machines-addresses).
- The provisioner has to answer TFTP from the port at which it was asked.

The provisioner knows a machine by its MAC, which is in parliament's inventory:

```sh
kubectl -n lab exec lab-0 -c lab -- cat /data/run/inventory       # logins and MACs
```

**If the machines are in [groups](lab-groups.md)**, two things differ. The inventory has no MACs for them, so ask each BMC: it is
the MAC of the first of the system's EthernetInterfaces. And their ports do not follow, so reserve for each machine the address
that `groups/*/machines` of the base has.

## On a named network

By compose, or on [a network of your own](lab.md#the-network), the provisioner is on the same network as the machines and hears
their DHCP itself:

```yaml
network: hosts
address: 10.79.0.10/24
provisioner: network
```

**DNS on this network is yours to give.** The lab gives out no addresses there, so it cannot tell a machine which DNS server to
ask. The DHCP server of the provisioner does that. By compose, docker's own DNS answers only containers and not the machines, so
name a server that the machines reach through the network's gateway. If you have none, put a small one into `over.yaml`, a
second file after `-f`, and have the provisioner give out its address. The image is that of the lab, so take the tag that
`compose.yaml` has:

```yaml
services:
  dns:
    image: ghcr.io/sineferro/parliament:dev
    command: [dnsmasq, --keep-in-foreground, --log-facility=-, --no-resolv, --no-hosts, --server=127.0.0.11, --user=root]
    user: "0:0"
    networks: {machines: {ipv4_address: 10.79.0.6}}
```

It hands the questions on to docker's DNS. The address must be outside of what the lab and the provisioner give out.

**The BMCs need an address that stays**, if the tool stores it as a number. By compose they are on the project's network, and not
on that of the machines. Put this into `over.yaml` too:

```yaml
services:
  lab: {networks: {lab: {ipv4_address: 172.30.0.10}, machines: {}}}
networks:
  lab: {ipam: {config: [{subnet: 172.30.0.0/24}]}}
```

The network `hosts` is yours to make, before the lab:

```sh
docker network create --subnet 10.79.0.0/24 --gateway 10.79.0.1 hosts
docker compose -f compose/compose.yaml -f over.yaml up -d
docker compose -f compose/compose.yaml exec -T -u 1000 lab cat /data/run/inventory      # logins and MACs
```

## What to tell the tool

Each tool has names of its own for these:

| It wants | What you give it |
|---|---|
| The BMC | `redfish` of the inventory, with its port, as `https://172.30.0.10:10001`. In Kubernetes the Service of the BMC, as `bmc-r1-tray-01.lab.svc`, at port 443 |
| IPMI | `ipmi` of the inventory. By compose it has the same port as Redfish, and not 623. A tool that tries IPMI at 623 too waits there at each act, so tell it the port |
| The login | `user` and `password` of the inventory. Each BMC has signed its own certificate, so turn off the check of it |
| The machine's MAC | The first of `macs`. The second card of a machine has no cable |
| The way to boot | UEFI |
| The disk to install to | Its place, as `/dev/disk/by-path/pci-0000:00:11.0-nvme-1`, or its serial number, and not `/dev/nvme0n1`. A machine has two disks, and Linux numbers them anew at each start. It boots from the first, which is the one named here |

What else to expect:

- **After a power cut the machines stay off.** The tools that we tried did not notice, and went on waiting. Most had to be told to
  start the machine again.
- **An installer may wait for the second card**, for about two minutes at each start. The tool has to be told not to.
- **The tool may give a machine another address** at each step. The lab's ports follow, and
  [`lab-machines`](lab.md#the-machines-addresses) shows the address.
- **Behind the relay all machines have one address**, that of the lab's pod. So a tool there cannot tell them apart by the address
  that they ask from, as some do for metadata.
- **What a tool reads from the BMC is what [the tray](lab-trays.md) shows.** Its memory is not that of the lab file. It has no
  secure boot, BIOS settings, RAID, sensors or events.
- **A BMC does not restart by itself after an update of its firmware**, and some tools expect that. [How a tray takes an
  update](lab-trays.md#update-firmware) says what it waits for. A tray starts in about 2 s, so a tool that looks for the start
  every 15 s may miss it.
- **To see an installer at work**, add `console=ttyS0` to its kernel's options, and open the [console](lab-trays.md) of the
  machine by serial over LAN. The console is `ttyS0`, unless the machine's platform states `consolePort: ttyS1`. A machine has
  both ports, and what goes to the other one is lost.

## Whole labs for some tools

[belfry](https://github.com/sineferro/belfry) has labs with real tools, each with a test that has the tool install the machines
and says what it does when hardware fails:

- [Tinkerbell](https://github.com/sineferro/belfry/tree/main/labs/tinkerbell), also with [the settings for a cluster of
  yours](https://github.com/sineferro/belfry/tree/main/labs/tinkerbell#in-a-cluster-of-your-own)
- [MAAS](https://github.com/sineferro/belfry/tree/main/labs/maas)
- [Ironic](https://github.com/sineferro/belfry/tree/main/labs/ironic)
- [Warewulf](https://github.com/sineferro/belfry/tree/main/labs/warewulf)

## Make a disk empty again

An installer that writes the whole disk does not need this. For any other, turn the machine off and run:

```sh
kubectl -n lab exec lab-0 -c lab -- sh -c 'cd /data/vms/r1-tray-01/node-1 && for d in disk*.raw; do
  size=$(stat -c %s $d); truncate -s 0 $d; truncate -s $size $d; done'
```

The disks of a machine in a group are in the pod of that group, such as `lab-r1-0`.

To give every machine new disks, delete the volume and then the pod. The volume has the facts of the site too, so the lab begins
anew: each cable is in, and each feed on.

```sh
kubectl -n lab delete pvc data-lab-0 --wait=false
kubectl -n lab delete pod lab-0
```
