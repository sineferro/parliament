# Making a site

Two commands go from a few parameters to a site that runs:
[`flightpath make`](https://github.com/sineferro/flightpath/blob/main/docs/guides/cabling.md) makes a network with every cable,
and `parliament make` makes racks with trays, their power and the switches around it. Both write files that people can read and
change.

## In a few commands

You need Go 1.27, git, curl and jq, on Linux, macOS or a BSD. In an empty directory:

```sh
GOBIN=$PWD/bin go install github.com/sineferro/tyto@v0.16.0
GOBIN=$PWD/bin go install github.com/sineferro/flightpath@v0.2.0
git clone --depth 1 https://github.com/sineferro/parliament && go build -C parliament -o ../bin/ .
cp -r parliament/examples/rack/roost roost
(umask 077; echo 'admin:example-password-1:Administrator' > accounts)
PATH=$PWD/bin:$PATH
```

[Your own rack](your-own-rack.md) does the same with a platform that you write yourself. Here the roost has the platforms of [an
invented rack](../../examples/rack/README.md): a tray with the adapters `hca0` and `hca1`, a switch with the ports `p1` to `p6`,
and a power shelf. First comes the network, for six hosts with two rails:

```
$ flightpath make compute --roost roost --hosts 6 --rails 2 --radix 6
```

It is in `roost/networks/compute.yaml`. Now two racks of three trays around it:

```
$ parliament make two-racks --roost roost --network compute --racks 2 --tray tray --switch ibswitch --shelf shelf --tray-ports 'hca{0..1}' --switch-ports 'p{1..6}'
```

That prints what the network is worth, and `roost/sites/two-racks.yaml` is the [site file](../reference/site-file.md):

```
$ parliament check roost/sites/two-racks.yaml --roost roost
17 enclosures, 24 links
```
```
$ parliament report roost/sites/two-racks.yaml --roost roost
compute: InfiniBand NDR, 6 hosts, 7 switches, 24 cables, as the file has it
  radix                         6 (3 of 400 Gb/s for hosts, 3 of 400 Gb/s): compute-leaf-1, compute-leaf-2, compute-leaf-3, compute-leaf-4
                                6 (6 of 400 Gb/s): compute-spine-1, compute-spine-2, compute-spine-3
  blocking factor               1:1
  worst-case throughput         1
  hop count                     1 switch between 12 pairs, 3 switches between 54 pairs
  bisection, one way            2400 Gb/s
  bisection (Dally), both ways  4800 Gb/s
  ways                          up and then down; any for bisection (Dally)
  rail-optimized                yes: 2 rails, 1 on a leaf, 2 groups of 3
                                12 of 12 pairs and 6 of 6 hosts are right
  cables down                   nothing
  cut off                       nothing
  does not fit                  nothing
  intended                      shape fat-tree: yes, off by 0 cables
                                blocking factor 1:1: yes, it is 1:1
                                rails 2: yes, off by 0 cables
```

It runs like any other site:

```sh
parliament serve roost/sites/two-racks.yaml --tyto bin/tyto --roost roost --accounts accounts --dir run --listen 127.0.0.1:7080
```

[Getting started](getting-started.md#start-the-site) goes on from here: the operator API, a look at a BMC, and what goes dark with
a feed.

## Without a file of the network

`parliament make` takes the options of `flightpath make` too, and then makes the network itself, by the same library. `--racks`
and `--trays` say how many hosts it has, and `--switch-ports` the radix:

```
$ parliament make one-rack --roost roost --trays 3 --tray tray --switch ibswitch --tray-ports 'hca{0..1}' --switch-ports 'p{1..6}'
```

The tray here has two GPUs, so the network has two rails, as with `--rails 2`. stderr says where the number is from:

```
rails: 2, one for each GPU of the platform tray
```

- **A tray has a rail for each of its GPUs**, as servers pair each GPU with a network card. The GPUs are the `components` with
  the `kind` `gpu` in the `hardware.yaml` of the tray's platform. Parts of another kind, as `accelerator`,
  are not counted: give `--rails` for them. stderr says so where a platform has none of the kind.
- **With fewer ports than GPUs there is a rail for each port**, and stderr has both numbers. What counts is each port of
  `--tray-ports` that the platform has. No platform lists the network cards of a computer, as `host.cable.Eth0`, so all of these
  count that `--tray-ports` names. With `--planes` an adapter has a port in each plane, and there is a rail for each adapter that
  the ports are enough for.
- `--rails` and `--adapters` override this. `--adapters 1` gives a tray with GPUs one adapter and no rails.
- One GPU makes no rails, a dragonfly has none, and with `--network` the network's file says them. Without GPUs or without a roost
  a tray has one adapter, unless you say otherwise. More than 64 GPUs with as many ports are refused, as a tray has at most 64
  rails: choose a number by `--rails`.

## What is made

- **The site has its network itself.** `--network` copies the cables of `networks/NAME.yaml` into the site. So a site file is
  whole, as all commands read it, and one fact has one place while it runs: the cables of a site are in its file. Several sites
  can begin with one network and then go their own ways, and a change of the network's file later changes no site.
- **A switch has the name that it has in the network's file**, as `compute-leaf-1`, and `flightpath serve` of the same file calls
  it the same. A network that is made here without a file is `compute` too. Its ports are those of `--switch-ports`, and a tray's
  those of `--tray-ports`, each in the order of the file.
- Host 1 of the network is tray 1 of rack `r1`, and so on, rack by rack. `tolerance` and `deviationAcceptedBy` of the network come
  along.
- With `--shelf` each rack has two shelves, each on a feed of its own, and either holds up the rack's busbar. Without it a rack
  has one feed.
- The switches are in the hall, on a feed of its own, at no position. Where they and their cables really go is for whoever knows
  the room.
- **What a platform says of itself is left to it**: the file has no `feed` and no width of a port, and is read [with the
  roost](../reference/site-file.md#what-comes-from-the-roost). Without `--roost` the file goes to stdout and has the width of each
  port, that of `--lanes`, or without that 1 for Ethernet and 4 for others.
- **Which ports are of the network is for you to say**, by `--tray-ports` and `--switch-ports`. Without them they are `card1` and
  on, and `p1` to `p64`. A port that a platform of the roost does not have is refused, and so is a network whose cables have
  another number of lanes than the ports. What else a [kind](../reference/site-file.md#kinds) can have, as `powered` and
  `load`, is for you to add to the file.

A site that people changed may be off what its network was meant to be. That is [no
error](fabric-report.md#ideals-and-tolerances): it is checked and served as before, and `parliament report` tells how far off it
is.
