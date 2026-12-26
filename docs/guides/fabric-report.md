# What the network of a site is worth

**Which tool to take.** Only cables: [flightpath](https://github.com/sineferro/flightpath/blob/main/docs/guides/fabric-report.md)
and the file of a network. Also power, places or machines: parliament and a site file, which [takes a network's file by
`--network`](making-a-site.md). Both give the same report by the same rule.

`parliament report SITE` reads a [site file](../reference/site-file.md) and prints for each network in it how much it can carry,
whether it is rail-optimized, and what is cabled wrong. It starts nothing: a file is enough, also for a cluster that nobody has
built. One that leaves the widths of ports to the platforms needs `--roost` too. The figures and their proofs are in flightpath's
documents: [a network](https://github.com/sineferro/flightpath/blob/main/docs/math/topology.md), [rails and
planes](https://github.com/sineferro/flightpath/blob/main/docs/math/rails.md) and
[dragonflies](https://github.com/sineferro/flightpath/blob/main/docs/math/dragonfly.md).

**All figures are capacities.** No routing that keeps to the ways of the line `ways` can better them, and a real one may do worse.
The report says nothing about latency, congestion or what a collective will reach.

## A worked example

[rails.yaml](../../examples/fabrics/rails.yaml) has eight hosts with four adapters each, eight leaves and four spines. Three
things in it are for the report:

```yaml
networks:
  compute: {technology: NDR, shape: fat-tree, blocking: "1:1", rails: 4}    # what it is, and what it is meant to be
kinds:
  host:
    ports: {"card{1..4}": 4}
    network: {"card{1..4}": {of: compute, rail: "{1..4}"}}                   # adapter 1 is rail 1, and so on
enclosures:
  "leaf-{1..8}": {kind: switch, at: hall, level: 1}                          # a leaf; the spines have level 2
```

```
$ parliament report examples/fabrics/rails.yaml
compute: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as the file has it
  radix                         8 (4 of 400 Gb/s for hosts, 4 of 400 Gb/s): leaf-1, leaf-2, leaf-3, leaf-4 and 4 more
                                8 (8 of 400 Gb/s): spine-1, spine-2, spine-3, spine-4
  blocking factor               1:1
  worst-case throughput         1
  hop count                     1 switch between 48 pairs, 3 switches between 448 pairs
  bisection, one way            6400 Gb/s
  bisection (Dally), both ways  12800 Gb/s
  ways                          up and then down; any for bisection (Dally)
  rail-optimized                yes: 4 rails, 1 on a leaf, 2 groups of 4
                                48 of 48 pairs and 8 of 8 hosts are right
  cables down                   nothing
  cut off                       nothing
  does not fit                  nothing
  intended                      shape fat-tree: yes, off by 0 cables
                                blocking factor 1:1: yes, it is 1:1
                                rails 4: yes, off by 0 cables
```

The exit code is 0. In [swapped.yaml](../../examples/fabrics/swapped.yaml) host 3 has two cables the wrong way round. These lines
differ, and the exit code is 1:

```
  rail-optimized                no: 2 cables to move
                                or the cables are right, and the rails told of host-3 are wrong
                                42 of 48 pairs and 7 of 8 hosts are right
  does not fit                  2 cables to move: host-3/card1 from leaf-2 to leaf-1, host-3/card2 from leaf-1 to leaf-2
  intended                      shape fat-tree: yes, off by 0 cables
                                blocking factor 1:1: yes, it is 1:1
                                rails 4: no, off by 2 cables, by host-3/card1, host-3/card2
```

No figure of capacity sees the swap, as each leaf still has four cables down and four up. Only the rails do. The cure is in
`does not fit`: each cable by its port, where it is, and where it belongs. If the cables are right, the numbers of the adapters in
the site file are wrong, which looks just the same.

## An NVLink domain

[nvlink.yaml](../../examples/fabrics/nvlink.yaml) has four trays with four GPUs each. Every GPU has a link of four lanes to each
of four switches, and no switch is cabled to another:

```
$ parliament report examples/fabrics/nvlink.yaml
scale-up: NVLink, 4 hosts, 4 switches, 64 cables, as the file has it
  radix                         16 (16 of 4 lanes for hosts): switch-1, switch-2, switch-3, switch-4
  blocking factor               none (no switch above the leaves)
  worst-case throughput         1
  hop count                     1 switch between 480 pairs
  bisection, one way            32 lanes
  bisection (Dally), both ways  64 lanes
  ways                          up and then down; any for bisection (Dally)
  rail-optimized                cannot be told: no adapter is told to have a rail
  cables down                   nothing
  cut off                       4 pieces that no cable joins, of which each figure is the worst
  does not fit                  nothing
  intended                      nothing
```

Each switch is a piece by itself, with all 16 GPUs on it. So a figure is that of one switch, and a GPU that spreads its traffic
over its links has all four: 32 lanes of bisection each are 128 for the domain. A GPU is as many adapter ports as it has links,
and the 120 pairs at a switch are there four times.

## The lines

They are the same and in the same order for every network, and those of `flightpath report` for a network by itself. [Its
page](https://github.com/sineferro/flightpath/blob/main/docs/guides/fabric-report.md#the-lines) says what each one means and what
it does not say. Of a site there is this to add:

- **Cannot be told without** `enclosures.leaf-1.level`: the site file leaves that key out, and nothing is guessed. Where a key is
  missing in several places, the first is named.
- **Hosts without any cable**: with one of them the `shape` cannot be told, as nobody said where it belongs. A host that needs no
  cable of this network is of a kind whose ports are not in its `network`.
- **A network without a switch**, such as one that no kind has a port of: nothing can be told of it.
- **NVLink** is counted in lanes, as we know no published rate after coding.
- **Planes in one switch**: whether a switch passes traffic from one plane to another is `passes` of its kind. Where nobody told,
  no figure is given, and the box counts as one switch.

## Ideals and tolerances

`shape`, `blocking`, `throughput` and `rails` in the site file are ideals. A real room has pillars, short cables and racks that
cannot be cooled side by side, so a good network may be off them. **A deviation is not an error.** Nothing that parliament serves
or runs refuses a site for one. What is broken is refused by every command: a port with two cables, a name that is not there, a
technology that nobody knows.

The report gives the score of each ideal, also where it is met. `tolerance.cables` is for the cables that do not fit the shape,
and by itself for those that the rails want elsewhere. `tolerance.blocking` is the worst blocking factor that is still taken, and
`tolerance.throughput` the lowest throughput. For a shape the report says `off by at most`, as the repair that it found may not be
the smallest. To ask what a network can carry, ask for a `throughput`: a blocking factor is that of a leaf alone. The rule is
flightpath's, and [its page](https://github.com/sineferro/flightpath/blob/main/docs/guides/fabric-report.md#ideals-and-tolerances)
has how each is counted. So the file of a network and a site that is made of it are scored alike.

```yaml
networks:
  compute: {technology: NDR, shape: fat-tree, blocking: "1:1", rails: 4, tolerance: {blocking: "4:3", cables: 2}}
```

With that, the swapped cables of host 3 pass, and the last line is
`rails 4: no, off by 2 cables, by host-3/card1, host-3/card2; within the tolerance of 2 cables`.
Some deviations no number says, as a spine without any cable or another number of rails. No tolerance covers these.

**A network in too many pieces, or with hosts that reach no other, is never as intended**, also where each piece by itself is, and
no tolerance covers it. Cables that are down count for this. Only somebody who accepts it has the exit code be 0.

Where somebody has decided that the network is to be as it is, the file says so in `deviationAcceptedBy`, or `--accepted-by` does
for one call. The text is for people: a name, a tool, a reason. The report shows it below the scores, which stay the same, and the
exit code is 0.

```
$ parliament report examples/fabrics/swapped.yaml --accepted-by "pillar in row 3"
...
                                rails 4: no, off by 2 cables, by host-3/card1, host-3/card2
                                deviation accepted by: pillar in row 3
```

## In a check

| Exit code | |
|---|---|
| 0 | All that the file wants is so, or within its tolerance, or somebody has accepted that it is not. A file that wants nothing always gives 0 |
| 1 | Something that the file wants is further off than its tolerance, or cannot be told, and nobody has accepted that. The line `intended` has how far off it is, or the key that would tell it |
| 2 | The command line, the file or the status is wrong |

`shape` wants every cable to fit it, `blocking` the blocking factor to be so at most, `throughput` the worst-case throughput to be
so at least, and `rails` a yes with that many rails. The two in the middle are wanted with all ports in use and as it is.

`--json` prints the same with all names, where a list in the text has four at most and says how many more there are. Every figure
is text, as `"2/3"`, and exact. It is known where `low` and `high` are the same. A cable is its two ends, `a` and `b`, and a list
that is empty is there. `apiVersion` is the version of the form.

What a program compares is a code, as `cannot-be-told` for `is` of an ideal. Where there is no figure, `none` has the code for the
reason, and `needs` the key of the site file that is missing: `"none":"not-told","needs":"kinds.switch.passes"`. flightpath's page
has [the members of `intended`](https://github.com/sineferro/flightpath/blob/main/docs/guides/fabric-report.md#in-a-check) and
[all codes](https://github.com/sineferro/flightpath/blob/main/docs/guides/fabric-report.md#the-codes). The words of the text
report and of `detail` are for people and may change.

## As it is now

A site that runs says which cables are down or in another port. Its status makes the report one of the network as it is now:

```
api=$(jq -r .api ready); token=$(cat "$(jq -r .tokenFile ready)")
curl -s -H "Authorization: Bearer $token" $api/v0/status | parliament report site.yaml --status /dev/stdin
```

`rail-optimized` then says also how it is cabled, if that is another answer. A spine that is dead leaves it at yes, and the
blocking factor says what is lost. The file has to be the one that the site runs from.
