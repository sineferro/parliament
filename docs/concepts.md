# Concepts

[tyto](https://github.com/sineferro/tyto) simulates one enclosure and its BMC (baseboard management controller), the
small computer by which it is managed over the network. It knows nothing of another. Parliament runs many of them as one site, and
holds what no single one of them owns: what feeds what, what cools what, which port is cabled to which, where each thing sits, and
what time it is.

A tool under test talks to the nodes' own BMCs, and never through parliament. What the tool sees is that a rack goes dark as its
shelves do, or that a link is down at both ends of one cable.

## The site

A [site file](reference/site-file.md) states the **enclosures**, the **places** they sit in, and what they share:

| Shared | It is |
|---|---|
| Feed | Power from outside, as a whip. It is on or off |
| Bus | What enclosures such as shelves deliver to and others draw from. It is down once too few deliver |
| Loop | A coolant loop: the enclosures and the cooled doors on it, and what sends the coolant round. It is `ok`, `lost` or `isolated` |
| Link | A cable between two ports, as a rule of two enclosures. It is up only where the ports at both ends are ready, which takes power |
| Slot | An enclosure may sit in another, as a computer with a BMC of its own in a slot of a server. It is out with that one, and held in reset by it |
| Path | Links that are pulled and put back together, as the cables of one tray |

An enclosure is of a **kind**, which names the platform that its node serves, and the keys by which that platform shows its power,
its load and the rest. A place may name a hall or a rack that
[the roost describes](reference/site-file.md#places-that-the-roost-lays-out), and then says only which enclosure is in which slot.
So what differs between machines is in the site file and in the roost, and never in parliament's code.

## Facts and nodes

What is so now of the things above is a **fact**. A person, a test or a [scenario](guides/scenarios.md) changes facts by **acts**,
over the operator API. Parliament then makes the facts true in the nodes, each through its own operator API, and all of them at
one instant.

One fact has one owner. Parliament owns what lies between enclosures. What is inside one is its node's: whether its host is on,
what it draws, what firmware it has. Parliament reads that ten times a second, and lets facts follow from it: a bus is up because
enough shelves say that they deliver.

A **node** is one tyto process for one enclosure. Parliament starts it, or [attaches](guides/operator.md#nodes-that-run-already)
to one that runs already.

## Time

A site has one time and one scale. That may be 0, at which the site stands. All nodes follow it. The clock that a BMC shows is
another thing: it may be wrong, as a real one may, and parliament shows how far it is off and never corrects it.

## Can a run be trusted

A simulator that fell behind, or a node that crashed, would make a test pass or fail for no good reason. So the status says
whether the run is **valid**, and if not, [why](guides/operator.md#when-a-run-is-valid), in fixed words. Some of these last until
an operator accepts them.

What the site assumes, as nobody has shown what a real rack does, is no fault. It is listed apart, as the
[stand-ins](stand-ins.md).

## Networks

Parliament knows what is plugged into what. [flightpath](https://github.com/sineferro/flightpath) knows what that means as a
network. Its packages are built in, and do two things:

- **They judge.** [A report](guides/fabric-report.md) says what the network of a site is worth and what is cabled wrong, and
  [another](guides/routes-report.md) what the routes of a running fabric make of its cables.
- **They run.** [Networks inside](guides/operator.md#networks-inside) carry Ethernet for virtual machines, run InfiniBand under
  OpenSM, or serve the API of an NVLink domain, over the cables that parliament pulls.

## A lab

A [lab](guides/lab.md) is a site with virtual machines, in one container or one pod. `parliament lab` writes the files for it from
a small one, and starts nothing.

The [glossary](reference/glossary.md) has every term.
