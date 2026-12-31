# The site file

A site file states what the enclosures of a site share: where they sit, what feeds them, what cools them and how they are cabled.
It is one YAML document of at most 4 MiB. A key that is not listed here is refused, and so is one given twice.
[site/testdata/two-trays.yaml](../../site/testdata/two-trays.yaml) is a whole one, and
[racks.yaml](../../examples/two-racks/racks.yaml) one with [a rack that is repeated](#repeat).
[hall.yaml](../../examples/hall/hall.yaml) is one whose halls and racks are described in the roost. The format may still change.

| Key | Holds |
|---|---|
| `apiVersion` | `parliament/v0` |
| `kind` | `Site` |
| `clock` | How the site's time runs |
| `places` | The places, by name |
| `kinds` | How each platform's own names meet the shared facts, by name |
| `feeds` | Power from outside the site, by name |
| `buses` | Power that enclosures feed, by name |
| `loops` | Coolant that enclosures share, by name |
| `enclosures` | The nodes, by name: at most 4096 |
| `links` | A list of the cables: at most 131072 |
| `networks` | What cables make one network, by name: [fabrics](../guides/fabric-report.md) are worked out from them |
| `plant` | What works out the power and the heat of the site |
| `repeat` | A list of parts that are there several times, as the racks of a row |

## Names

A name is of lower-case letters, digits and inner hyphens. A place, feed, bus, loop, enclosure and path never share one, as acts
and events give only the name. Kinds and networks have names of their own.

What a node calls its parts (`feed`, `load`, machine keys, ports and leak detectors) is written as the node writes it.

## Ranges

`tray-{1..3}` is `tray-1`, `tray-2`, `tray-3`, `r1/{6..9,39..42}` is eight units, and `r1/{1,9,17,25}` is four, as
of servers 8 units high. A list may mix both, as `{1,3..5}`. A text holds one range at most. Numbers are not padded and never run
backwards.

| Where | A range gives |
|---|---|
| A name in `places`, `feeds` and `enclosures` | One of them for each number. `at`, `in`, `part`, `attach`, `bmc`, `vm` and `group` beside it pair up with it by order, and a `layout` is the same for all |
| `a`, `b` and `path` of a link | One link for each number, the three paired up by order |
| A name in `ports` | One port for each number, all of one width where it has one |
| A name in `network` of a kind | One port for each number. `rail`, `plane`, `number` and `device` beside it pair up with it by order |
| `from`, `serves`, `leaks` and `flows` | Every one of the names, never paired: of `from: ["whip-{1..2}"]` each enclosure of the row has both |

Texts that pair up have ranges of one length. One without a range is the same for all.

## Positions

`at` is a place, as `r1`, or a place and a unit, as `r1/12`, counted from 1. Two enclosures cannot have the same unit. Any number
can be at a place with no unit. In a place that [the roost lays out](#places-that-the-roost-lays-out) it is a slot in place of the
unit, as `r1/node-2`.

## `clock`

| Key | Holds | Without it |
|---|---|---|
| `start` | The site time that a run begins at, as `2030-01-02T03:04:05Z` | The wall's |
| `scale` | How fast the time runs, 0.001 to 60, and only 1 where an enclosure has a `vm` | 1 |

## `places`

| Key | Holds | Without it |
|---|---|---|
| `kind` | A label, as `rack` or `hall`. No label is special | Refused |
| `in` | The place that it is in. Places are a tree of any depth | It is at the top |
| `layout` | The hall, or the rack, of the roost that says [what is where in it](#places-that-the-roost-lays-out) | Nothing does |
| `at` | Where it stands in the hall that it is `in`, as `row-1/3`: a row of that hall's layout, and a number in it. The hall has the rack that stands there, so there is no `layout` beside it | Not told |

### Places that the roost lays out

How a rack or a hall is built is the same for many, and a roost describes it: which machine is in which units, what hangs on which
manifold, which racks stand in which row, and what is contained. [Its guide][roost: layouts] says how. The site says only which of
its enclosures is in which place, by one rule for all levels: `at` names a spot in the layout of the place that something is in.

```yaml
places:
  hall: {kind: hall, layout: hall}                        # halls/hall.yaml of the roost
  "t{1..2}": {kind: rack, in: hall, at: "row-2/{1..2}"}   # the racks that this hall has there
  lone: {kind: rack, layout: tray-rack}                   # racks/tray-rack.yaml, in no such hall
enclosures:
  "t1-tray-{1..4}": {kind: tray, at: "t1/tray-{1..4}"}    # slots of that rack
```

- A place with a `layout`, or with an `at`, has slots and no units: `t1/tray-2`, and never `t1/5`. The unit is the roost's to say.
  The inventory, the status and the API give both. Any other place has units, and needs no roost.
- `check` without `--roost` reads such a file too, and says the slot alone, unless a loop serves a [manifold](#loops).
- With `--roost` these are refused: a hall or a rack that the roost lacks, a spot or a slot that is not in the layout, and an
  enclosure whose `platform` is not that of its slot.
- A spot or a slot that nothing takes is empty. Two in one are refused.

[roost: layouts]: https://github.com/sineferro/roost/blob/main/docs/guides/layouts.md

## `kinds`

The `kind` at the head of the file says what the file is, and that of an enclosure is one of `kinds`. What a machine is made of is
in its [platform](#what-comes-from-the-roost), in the roost. A kind says what a site makes of that.

| Key | Holds | Without it |
|---|---|---|
| `platform` | The platform that the nodes serve | Refused |
| `bundle` | The bundle of that platform | None is named |
| `feed` | The external feed of the hardware that AC is taken from, or a list of all of them where there are [several](#a-machine-with-several-feeds) | Those that its platform has. Without a roost: none is named |
| `powered` | The [state](#states) in which a port is ready for a link, as it is once there is power. It stands for each port that has none of its own | Not shown |
| `load` | The machine key of what it draws, in watts | Not shown |
| `delivers` | The [state](#states) in which it delivers to a bus | It delivers whenever it has AC |
| `share` | The signal that takes what it [gives to its buses](../guides/operator.md#the-shares-of-a-bus), in watts, by tyto's name as `shelf.load`. Its platform has it with `input: true` | It is not told |
| `releasesPerst` | Of one that [others sit in](#an-enclosure-in-another): the [state](#states) in which it holds none of these in reset | It is not known, and they are not told |
| `perst` | Of one that sits in another: its choice that takes whether that one holds it in reset, by a part and a name, as `slot.perst`. Its values are `asserted` and `released` | It is not told |
| `identity` | Of one that is a [part of another](#the-card-in-a-slot): its own component that stands for all of it, as the chassis of its BMC, whose serial number is that of the card | It cannot have a `part` |
| `leaks` | A list of its leak detectors | It has none |
| `flows` | A list of its components that are ok only while coolant flows, as a flow sensor. Each is made `critical` while a loop that serves the enclosure is `lost` or `isolated` | It is not told of its loops |
| `ports` | Its components that can end a link: a list of them, as `["nv{0..1}", host.cable.Eth0]`, or a map with the width of each with the cable in, as `{"nv{0..1}": 4}`. Either all have a width or none, but for network cards | It has none |
| `ports.width` | The width of a port that has more to say, as `{nv0: {width: 4, powered: ...}}` | As for a port in a list |
| `ports.powered` | The [state](#states) in which this port is ready, in place of the `powered` of the kind | That of the kind |
| `network` | Those of its `ports` that are of a network, by name | None is |
| `network.of` | One of `networks` | Refused |
| `network.technology` | That of its lanes, where it is not the network's: a card for HDR on switches for NDR. A cable has the lesser rate of its ends | The network's |
| `network.joins` | Of a switch: what the port is meant for, `hosts`, `switches` or `any`. That it is there makes the enclosure a switch of the network | It is the port of an adapter, which passes nothing on |
| `network.rail` | Of an adapter: its number in the host, from 1 to 64, or `none` for one that is meant to be in no rail, as for storage | Not told |
| `network.plane` | Its plane, from 1 to 8. A switch may have ports of several | 1 |
| `network.number` | Its port number in InfiniBand, from 1 to 254: of a switch's port as `ibnetdiscover` has it, of an adapter's at its `device`. `parliament routes` [goes by it](../guides/routes-report.md#names) | Of a switch: taken from the name where that is safe, and the report says so. Of an adapter: 1 |
| `network.device` | Of an adapter: the device that it is in the host's system, as `mlx5_0` | Not told: `parliament routes` knows the adapter only if it calls itself as the port here |
| `passes` | Of a switch with ports of several planes: `true` if it passes traffic from one to another | Not told: a report has no figures |

### States

A state of a machine is a map of machine keys, each with the text that the node shows at it. All of them have to be so. Where
there are several such states, it is a list of these maps, and one of them is enough. This is an enclosure whose uplinks are ready
while its own system runs, and whose link to the server is so too in a mode in which no system runs:

```yaml
powered: {arm.boot-progress: OSRunning}
ports:
  "p{0..1}": {width: 4}
  pf0: {width: 1, powered: [{arm.boot-progress: OSRunning}, {board.mode.active: through, arm.power: "on"}]}
```

A link needs both of its ends, so that of `pf0` also takes whatever the server shows of its own port.

### The names of ports

The name of a port is the start, or the whole, of the machine key by which its node shows it:

- `nv0` is a component that shows its width at `nv0.link-width`. The node is told the width that it has, by `machine-links`, which
  takes all of its links at once. A part that is taken out or sits badly keeps that as `nv0.link-set`.
- `host.cable.Eth0` is a network card of the computer `host`, whose EthernetInterface in Redfish has the `Id` `Eth0`. The node is
  told whether the card's cable is out, by `machine-cable`, one act for each, and whether the far end has power, by
  `machine-links`. The width means nothing to it. It counts as the lanes of the port in a report on a [network](#networks), so a
  card that is in one is written with its width.

A port that no cable is in has no link: its node is told a width of 0, or that the cable of the card is out. So name only ports
that the nodes have, and leave out a card whose network is not of this site.

## What comes from the roost

The roost has the hardware of each platform, in `platforms/NAME/hardware.yaml`. A command that is given it by `--roost` takes from
there what the kinds leave out, and compares what they say:

| Of a kind | Its platform has it in | Left out | Written |
|---|---|---|---|
| `platform`, `bundle` | The directories and the `bundles/` of the roost | `bundle` may be, where there is one | Has to be there |
| The `feed` | `power.sources`, those with `external: true` | It is all of them | Has to be all of them |
| The `ports` | `links`, with the `width` of each | A list has the widths of the links | A width has to be that of the link |
| A network card, as `host.cable.Eth0` | `computers` alone: no platform says how many lanes a card has | In a list it has a width of 1 | The computer has to be there |
| `powered`, `delivers`, `releasesPerst`, `load` | `signals`, `components`, `computers` and their regions | They are not shown | The machine has to be able to hold the key, and the word where a key has a few |
| The `share` | `signals` with `input: true` | It is not told | Has to be one of them |
| The `perst` | `choices` of one of the `components` | It is not told | Has to be there, with the values `asserted` and `released` |
| `identity`, and the `part` of an enclosure | `components`, and a stated row of a controller whose `source` is `q:NAME.serial` | Nothing is told | Both have to be there |
| `leaks`, `flows` | `components` | It has none | Have to be there |
| `network`, `passes` | Nothing: they are what the site is cabled for | | |

A `hardware.yaml` may have a block `enclosure`, by which roost describes a machine towards its rack, as what powers it and what it
delivers. **Parliament does not read that block yet**: write `powered`, `load`, `delivers`, `share`, `leaks` and `flows` into the
kind.

All that differs is told at once, and no node is started. `serve` and `run` have a roost wherever they start a node. `check`,
`report`, `routes`, `lab` and `make` have it as an option, and without it nothing is compared. A file with a list of ports needs
it for all but cards, and one that gives every width, as a drawing or a cluster that is real, needs none.

A kind whose nodes all have `attach` may have a platform that the roost does not have. It has to give the widths itself, and its
`feed`, all of them where there are several: without one its nodes are not told of their AC, and cannot be
[pulled](../guides/operator.md#what-the-site-does-itself).

## `feeds`

| Key | Holds | Without it |
|---|---|---|
| `at` | Its position | Refused |
| `capacity` | Watts | Not stated |

## `buses`

| Key | Holds | Without it |
|---|---|---|
| `at` | Its position | Refused |
| `from` | A list of the enclosures that feed it | Refused |
| `need` | How many of them must deliver for the bus to be up | 1 |
| `capacity` | Watts | Not stated |

A bus cannot feed an enclosure that it is fed by, directly or through others.

## `loops`

| Key | Holds | Without it |
|---|---|---|
| `at` | Its position | Refused |
| `serves` | A list of the enclosures on it, which learn of the state of the loop as their kinds' `flows` say, and of parts of racks: a manifold, as `t1/main`, for all enclosures on it, and the cooled rear door, as `d1/door` | It serves none |
| `from` | A list of the enclosures that send the coolant round, as CDUs | It comes from outside the site, or from a unit in the rack of its manifold |
| `need` | How many of them it takes | 1 |

- **A manifold** is in the layout of a rack, so a file with one is read with `--roost` alone. An empty slot on it is passed over.
  Where the layout says that a unit in the same rack feeds it, the loop has that as its `from`, and the file gives none.
- **A door** is told by the layout too. Its loop cools the air that passes it, so no enclosure is on the loop by that.
- A manifold or a door is on one loop. An enclosure may be on several, as a CDU that is served by the water of the building.
- A loop cannot serve an enclosure that feeds it, directly or through others.
- **`from` and `need` change nothing by themselves.** What a loop loses with a CDU is not worked out: its state is what
  [acts](../guides/operator.md) say. The [stand-ins](../stand-ins.md) have a word for it. In a site with a
  [plant](../guides/power-and-heat.md) the pumps are in what `from` names, and stand while that is out or has no AC.

## `enclosures`

| Key | Holds | Without it |
|---|---|---|
| `kind` | One of `kinds` | Refused |
| `at` | Its position | Refused, unless there is `in` |
| `in` | The [enclosure that it sits in](#an-enclosure-in-another), in place of `at` | It is in none |
| `part` | Of one with `in`: the [component of that one](#the-card-in-a-slot) that it is | That one does not learn its serial number |
| `feeds` | What powers it | It always has AC |
| `feeds.from` | A list of feeds and buses, or [what powers each feed of the machine](#a-machine-with-several-feeds) | It always has AC |
| `feeds.need` | How many of a list must deliver for it to have AC | 1 |
| `level` | Of a switch: 1 for a leaf, 2 for what is above the leaves, and so on up to 16. Cables cannot tell an empty leaf from a spine | Not told |
| `group` | Of a host: the hosts whose rails are to share leaves. Of a switch in a dragonfly: its group | Not told |
| `attach` | The operator address of a node that runs already, `host:port` or `unix:/path`, one for each. Never a token | A node is started |
| `bmc` | Where the BMC of a node with `attach` is, for the [inventory](../guides/operator.md#nodes-that-run-already) and for scenarios. The node does not say it. Never a login | It is not known |
| `bmc.redfish` | `host:port`, where the host may be a name | Refused, where `bmc` is there |
| `bmc.ipmi` | The same for IPMI | It is not known |
| `vm` | The file of settings, tyto's `--vm`, by which the node runs its host as a [virtual machine](../guides/operator.md#hosts-that-are-virtual-machines). A relative path starts at the site file's directory. Each has a file of its own, and none is for a node that is attached | The host is simulated |

### A machine with several feeds

A server with two power supplies has two external feeds in its `hardware.yaml`, and runs on either. `from` is then a map from
these to the feeds and buses of the site, by the names that the hardware has for them:

```yaml
kinds:
  server: {platform: server} # its hardware has the external feeds feed-a and feed-b
feeds:
  rack-a: {at: r1}
  rack-b: {at: r1}
enclosures:
  "server-{1..4}": {kind: server, at: "r1/{1..4}", feeds: {from: {feed-a: rack-a, feed-b: rack-b}}}
```

Without `rack-a` each server loses `feed-a` alone: that supply is without input, and the server has AC as long as one of its feeds
has power. The map names every external feed of the machine, and one source for each, which may be the same for two. There is no
`need` beside it. The whole of it is in [examples/air-cooled](../../examples/air-cooled/rack.yaml).

A list with one source feeds all of them, so they are lost and come back together. A list with more is refused for such a machine,
as it does not say which source feeds what. A machine with one feed may have a list of any length: there `need` says how many of
them it takes.

### An enclosure in another

A computer in a slot of a server, with a BMC of its own, is an enclosure like any other. `in` names the one whose slot it is in:

```yaml
enclosures:
  "server-{1..2}": {kind: server, at: "r1/{1..2}"}
  "inner-{1..2}": {kind: inner, in: "server-{1..2}"}
```

It has the position of that one, and is out of it as long as that one is: a server that is pulled out takes along what is in it.
Several may be in one. An enclosure that is in another has none in it.

A server holds the slots in reset while it is off, by the line PERST of PCI Express. What is in one may go by that, as one
that takes a power cycle only then:

```yaml
kinds:
  server: {platform: example-server, releasesPerst: {host.power: "on"}}
  inner: {platform: example-inner, perst: slot.perst}
```

The nodes of `inner` are told `asserted` until the server that they are in shows all of `releasesPerst`, and then `released`. This
is a fact, `perst`, with an event and a place in the status. Some cases to know:

- A server without AC, or one that is pulled out, has it `asserted`.
- A server whose AC is back has it `asserted` until its node is read again, as it may be off by now.
- If the node of the server is gone, what it said last stands, as the end of a simulator says nothing of the hardware. If AC fell
  since, it is `asserted` until the node is back.
- Until that node is read for the first time the fact is `unknown`, and nobody is told.
- For a server that holds its slots for a part of its start, name the [states](#states) after that part.
- A host that is asked to shut down is `powering-off` before it is `off`. For a server that holds its slots only once it is off,
  name both: `releasesPerst: [{host.power: "on"}, {host.power: powering-off}]`.
- What sits in the server is told some [time after it](../guides/operator.md#what-one-enclosure-does-to-another-and-when).

#### The card in a slot

A card with a BMC of its own is one thing that two BMCs show: its own, and that of the server, which lists it among its cards. So
it has one serial number, by which a tool finds the one at the other. The card's own node says it, and `part` says which component
of the server the card is:

```yaml
kinds:
  server: {platform: example-server}
  inner: {platform: example-inner, identity: board}
enclosures:
  "server-{1..2}": {kind: server, at: "r1/{1..2}"}
  "inner-{1..2}": {kind: inner, in: "server-{1..2}", part: nic1}
```

The node of `server-1` is told that its `nic1` has the serial number that `board` has at `inner-1`, by tyto's act
`machine-identity`, and shows it wherever its platform binds `q:nic1.serial`. No file has the number itself. Two enclosures cannot
be one part. Some cases to know:

- **The capture of the server has a serial number there too**, as a machine file of the roost may. That is of the unit that was
  captured, and each node that parliament starts draws another in its place. It is what the server shows while the slot is empty,
  so there is nothing for the two to contradict each other in.
- A server is up, for `serve` and `run`, only once it was told, unless the node of the card does not answer.
- **Another card**: give `machine-replace` to the enclosure of the card, with its `identity` as the component. The server follows
  some [time after it](../guides/operator.md#what-one-enclosure-does-to-another-and-when), and is given `machine-replace` too: a
  new card has none of the faults of the old one. At the server's side the act is `held-by-another`.
- **Other numbers for the same card**: give `machine-identity` to the enclosure of the card. The server is given it as well, and
  its faults stay.
- **Whether it is another card** the site knows by the acts that go through it. A serial number that changes by an act given to
  the node itself counts as another card's.
- **The other numbers of the part**, as its MAC addresses and GUIDs, are the card's as soon as they are others than those that the
  card began with. Until then they stay those that the server began with, as the inventory and a virtual machine have them. Only
  numbers that both platforms have by one name are told, as `mac.P1` at both. Another card brings its own, and the first card
  that is put back has the server's first ones again. The first is the one that was in as this run of `parliament` began, so give
  nodes that you attach with their first cards in. The inventory keeps the numbers of the start: after a change, ask the BMC.
- **The part number** follows the card too, where the platforms of both have it: `q:nic1.part-number` at the server, and
  `q:board.part-number` at the card. To put in a card of another model, state it as you replace the card, with `"identity":
  {"part-number": "..."}` in the body of `machine-replace`. Where one of the two has none, the server shows what its own capture
  has. Any text of the card counts, also one such as `N/A`.
- A part that somebody took out of the server by `machine-remove` is left alone until it is back.
- A card that is pulled by `facts/enclosure` is without power, and the server still lists it.
- If the node of the card is gone, or shows no serial number, the server keeps what it has.
- **Where the server runs a virtual machine** with a device in a slot that names this `part`, tyto takes the device out and puts
  it in again for another card, at once. For other numbers of the same card it does not. In both cases the BMCs of the card and of
  the server show the new numbers, and the server's system finds them at the device only if the slot names `control`: at once for
  another card, and from the server's next start for other numbers. Without `control` the device keeps what its program was
  started with.
- **A card with a computer of its own**, as a BlueField, holds the device too. [cuckoo](https://github.com/sineferro/cuckoo) then
  has that computer let go of it by its `orders` before the device is another, and the computer starts again. So the card's node
  has to name [`orders`](https://github.com/sineferro/tyto/blob/main/docs/guides/serve.md#orders-from-another-program).

All else that the two share is written as between any two: the power of the slot is one of `buses` that the server feeds, and a
port of one that leads to the other is one of `links`.

## `links`

| Key | Holds | Without it |
|---|---|---|
| `a` | One end, an enclosure and one of its kind's ports, as `tray-1/nv0`. An end has one link | Refused |
| `b` | The other end. It is the one whose plug can be [moved to another port](../guides/operator.md#the-cable-of-a-link) while the site runs | Refused |
| `path` | What the cable runs through. Links of one path fail together | It fails alone |
| `width` | The width that both ports have with this cable in, where that is less than their own: 1 for an adapter from a port of four lanes to a card of one | Each port has its own |

## `networks`

A network is cables of one technology that are meant to be one fabric. InfiniBand for computing, another for storage, Ethernet and
NVLink are a network each. A cable is of the network that its two ports are of. `parliament report`
[tells](../guides/fabric-report.md) what each one is worth. Running a site takes nothing from here.

| Key | Holds | Without it |
|---|---|---|
| `technology` | That of a lane: `SDR`, `DDR`, `QDR`, `FDR10`, `FDR`, `EDR`, `HDR`, `NDR` or `XDR` of InfiniBand, `Ethernet 10`, `Ethernet 25`, `Ethernet 50` or `Ethernet 100`, or `NVLink`. A port has as many lanes as its width in `ports` | Refused |
| `shape` | What it is meant to be: `fat-tree`, `rail-only` or `dragonfly` | Not told |
| `blocking` | The blocking factor that it may have at most, as `2:1` | Not told |
| `throughput` | The worst-case throughput that it is to have at least, as `1/2`: the part of its rate that each adapter keeps under the worst traffic. `"1"` is in quotes | Not told |
| `rails` | How many rails it is meant to have, with every host aligned to them | Not told |
| `tolerance` | How far off that it may be before a check [fails](../guides/fabric-report.md#ideals-and-tolerances) | Not at all |
| `tolerance.blocking` | The blocking factor that is still taken, as `3:1` where `blocking` is `2:1` | That of `blocking` |
| `tolerance.throughput` | The throughput that is still taken, as `1/3` where `throughput` is `1/2` | That of `throughput` |
| `tolerance.cables` | How many cables may not fit the shape, and how many the rails | 0 |
| `deviationAcceptedBy` | Who has decided what the network is like, or why, in any words, as `pillar in row 3`. A report shows it and how far off the network is, and no check fails for that | Nobody has |

`shape`, `blocking`, `throughput` and `rails` are an ideal, and a network that is off it is no error: a site of it is checked,
served and run like any other.

## `plant`

What works out the power and the heat of the site. Without it neither is.

    plant:
      file: plant.yaml
      racks: {node-rack: strips, door-rack: strips}
      doors: {door-rack: passive}
      aisles: {hot-1: grilles}

| Key | Holds | Without it |
|---|---|---|
| `file` | The plant file of [updraft](https://github.com/sineferro/updraft): the numbers of rooms, air handlers, loops and breakers, and its kinds. A relative path is of the site file's directory | Refused |
| `racks` | For a rack, by its name in the roost, the kind that says how tight it is | updraft fills its numbers in, and marks them as invented |
| `doors` | For the same, the kind of its cooled door | Refused where a rack of the site has one |
| `aisles` | For a contained aisle, by its name in the hall, the kind of what closes it off | It has no gaps, tiles or grilles |

Nothing is said twice. The site and the halls of its roost say what stands where, which side it breathes from, what feeds it,
and what each loop serves, so a plant file with racks, devices or aisles is refused. Its names are those of the site:

- **A room** has the name of a hall that has a layout. A rack in it says by `at` where it stands, or what is in
  the rack is refused.
- **A loop** has the name of the site's. Where that has a `from`, its pumps hang on the feeds of those enclosures, and the plant
  file names none for them. A loop that serves nothing but what feeds other loops, as the water of the building, may be left out:
  updraft has that water as numbers of each loop. While such a loop is lost, no water comes to those behind it. It is in the plant
  file where chillers cool it, and the loops behind it name it there. Of an enclosure on several loops [the first circuit hangs on
  the first by name](../guides/power-and-heat.md), and so on.
- **A feed** has the name of the site's, or is before one of these. One that the plant file leaves out has no breaker. One may
  be on an outlet of a PDU, whose name [is no feed of the
  site](../guides/power-and-heat.md#pdus-transfer-switches-and-generators). Neither a feed nor a PDU has the name of an
  enclosure. A bus of the site is none: what is drawn from it is drawn again by the enclosures that feed it.
- **What a program caps** in `of` is a rack by its place, an enclosure in a rack as `PLACE/NAME`, and any other by its name. One
  whose platform has `physics` needs a signal that [takes the cap](../guides/power-and-heat.md#caps), or it is refused.
- **A kind of device** has the name of a kind of the site whose platform has no `physics`, and has parts of its own, by which
  updraft works out those enclosures. A kind that is neither is refused, as is one that is both.

Each row has a space in front and one behind. Where no contained aisle is there, that is an open one of the row's own, as
`row-3-front`, and [1.2 m deep](../stand-ins.md#power-and-heat). The [guide](../guides/power-and-heat.md) has the rest.

## `repeat`

What a site has several times is written once. This is two racks, each with the feed of a row of its own:

```yaml
repeat:
  - for: {rack: ["r{1..2}"], row: [row-a, row-b]}
    places:
      "{rack}": {kind: rack, in: "{row}"}
    buses:
      "{rack}-busbar": {at: "{rack}", from: ["{rack}-shelf-{1..4}"]}
    enclosures:
      "{rack}-shelf-{1..4}": {kind: shelf, at: "{rack}/{1..4}", feeds: {from: ["{row}-feed"]}}
      "{rack}-tray-{1..18}": {kind: tray, at: "{rack}/{11..28}", feeds: {from: ["{rack}-busbar"]}}
```

| Key | Holds | Without it |
|---|---|---|
| `for` | Words, each of lower-case letters, and a list of the texts that each stands for | Refused |
| `places` | As the file's own, and so are those below | It adds none |
| `feeds` | | It adds none |
| `buses` | | It adds none |
| `loops` | | It adds none |
| `enclosures` | | It adds none |
| `links` | | It adds none |

The parts are there once for each text of a word, at most 4096 times. The lists of the words pair up by order, a range in them
gives every one of its names, and `row{1,1,2,2}` gives two racks to each row. All have one length.

`{rack}` stands for its text in every name and text of the parts, and never in a number. Nothing else is added or changed: the
file means what it would with the parts written out below its own. So the names are `r1-busbar` and `r2-tray-18`, in scenarios and
in the API as here. The parts may name whatever the file has, and the rest of the file may name what is in them, as a loop that
serves `r1-tray-{1..18}`. A word is replaced before ranges are read, so it may be in one: `{{units}}` with
`units: ["1..4", "5,7"]`.

Links come after the file's own, all of the first rack and then all of the next, which is their order in `/facts/links` too. All
that repeats write out may come to 32 MiB. A repeat holds no other, and no `kinds`. An error gives the repeat, counted from 0, the
texts of its words, and the name as it is written there:
`repeat[0] with rack r2, row row-b: enclosures.{rack}-shelf-{1..4}.feeds.from`.
