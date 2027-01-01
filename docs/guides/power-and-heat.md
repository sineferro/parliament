# Power and heat of a site

A site file that names a [plant](../reference/site-file.md#plant) of its roost has its rooms, doors, loops, feeds and
breakers worked out while it runs. [updraft](https://github.com/sineferro/updraft) does that, in parliament's process or [beside
it](updraft-beside.md), and every equation is its own.
The numbers are those of the roost: of the plant, of the files of its halls, racks and doors, and of the `physics` of its
platforms, or else the roost's defaults. Parliament tells updraft what stands where and what the machines draw and give off,
and tells the machines what they get.

`examples/hall` has a plant: 24 machines, a closed hot aisle, three cooled rear doors and two pump units. Most of its values are
invented, and `check` counts those that are not.

```sh
parliament check examples/hall/hall.yaml --roost examples/hall/roost
```

`examples/chillers` is two racks of the same hall with what keeps them going: servers with a cord in each of two PDUs, a transfer
switch, a generator and two chillers.

```sh
parliament check examples/chillers/site.yaml --roost examples/hall/roost
```

That also prints the rooms, loops and feeds at rest, how many enclosures say themselves what they do, and where the plant's
numbers are from. A number that nobody gave is listed as invented, by its place. Each other one has the source that its file
gives.

`check` also says which breaker will open under what hangs on it at rest. A feed of the plant that the site does not have,
and on which nothing hangs, is refused: it is most likely a name written wrong. A feed of the site that the plant leaves out,
though it has others, gets a warning, as it has power whatever happens before it. A fan that stands in no stream of its
machine's air gets one too, as it draws power and moves nothing. So does a loop that serves a platform without a circuit of
coolant. A plant whose file says itself what stands where is named, as the site's says counts.

**A machine on several loops** has one circuit for each. No file says which hangs on which: the circuits, in the order in which
the platform has them, go with the loops in the order of their names. So another name for a loop can swap two.
`check` prints the pairs, as `gpus on trays, nics on z-loop`. With one loop all circuits hang on that, and any other number is
refused. A rack has one way of pipes to each loop with one cost, so a manifold that costs something beside a second loop that
does not go by it is refused.

## What happens in a step

A step takes one second of site time, or 100 ms of the real clock where the site runs so fast that this is more.

1. The machines' own readings are taken as the last round had them: watts by feed, the heat of the exhaust, the air that is shed,
   the speed of the fans, and the heat and the passage of each coolant. No node is asked for this alone.
2. updraft works out what follows for the rooms, the loops and the feeds.
3. Each machine is told its inlet, the reading of its inlet sensor, the flow of its air, and the supply and the flow of each
   coolant. Only what changed is told: not a temperature that moved by less than 0.2 K, nor a flow by less than 1 %. All that is
   told to one machine goes in one act, `machine-inputs`, and holds from one tick of the machine on. A signal that its node
   refuses is `refused` once, is not tried again until the next run of the node, and keeps no other from being told.
4. Each machine that a [program caps](#caps) is told how much its parts may draw.
5. A breaker that opened takes its feed from the machines, just as [`facts/feed`](operator.md) does. A loop that no pump moves is
   lost to them.

The tyto of the nodes has to have the act `machine-inputs`. The platform's `physics` has to tell its `draw` and `exhaust`, and the
`heat` and `passes` of each coolant. One that keeps any of these from the site is refused. `shed` and `speed` are read where it
tells them. A platform that tells no draw may have it in the `load` of its kind.

Which signals these are is in `physics` of the machine's platform. A machine whose `physics` names no signal is worked out by
updraft, from the numbers there. It is as busy as it can be until the act `load` says otherwise. It is told nothing, and its
watts count on the feed. A platform without `physics` is refused, as any number that parliament took for it would look like a
measured one.

A machine whose node answers and has no value for something draws or gives off none of it, as one that is off. What its coolant
paths let pass stays as it was, as a cold plate is open with and without power. A node that does not answer, or gives a reading
that is no number, says nothing, and its machine goes on in the plant as it was last, until all its feeds are dark. Then it draws
and gives off nothing until its node answers again. Before its first answer it draws nothing.

**A step that comes late** is one that makes up for three or more. Then the event `plant-late` comes, the word is in `why` of
the status, and the run is not valid while it lasts. A step makes up for a minute at most, and leaves out the rest, so they
never pile up. If updraft cannot work a step out, the event is `plant-stands`: the plant stays as it is, and the next step tries
again.

## PDUs, transfer switches and generators

What is before a feed of the site is in the plant alone, so the site needs no name for a PDU, a UPS or a generator.

**A cord in a PDU** is a feed of the site that the plant puts on an outlet. Give each cord that may go dark on its own a
feed, and leave the outlets to the plant:

```yaml
# site.yaml
feeds:
  node-1-a: {at: n1}
  node-1-b: {at: n1}
enclosures:
  node-1: {kind: node, at: n1/node-1, feeds: {from: {feed1: node-1-a, feed2: node-1-b}}}
```

```yaml
# plants/NAME.yaml of the roost
pdus:
  strip-a: {kind: strip, on: board}
  strip-b: {kind: strip, on: board}
feeds:
  "node-{1..2}-a": {on: "strip-a/{1..2}"}
  "node-{1..2}-b": {on: "strip-b/{1..2}"}
```

A breaker of a bank that opens takes the feeds on its outlets, and so the machines whose other cords are not enough. `strip-a`,
`strip-a/bank1` and `strip-a/5` are feeds for the acts too. A feed or a bus of the site with the name of a PDU is refused, and
so is a feed or a PDU of the plant with the name of an enclosure: the acts would not know which of the two is meant.

**A transfer switch** that finds its other feed live turns after what it `waits`. A machine loses its AC only by a feed that is
dark at the end of a step, which is a second as a rule. So a machine does not see a gap that is shorter and falls within one,
though updraft's own events have it. Where the other feed is a generator that has yet to start, the machines fall, and come back
as they do with any feed. While no switch calls for a generator it gives nothing. Leave it out of the site, which would have it
as a feed that is off.

**Chillers** are in the loop that they cool, with the feed of each. A loop of the site that brings water to others, as
`facility`, may be in the plant for that, and the others name it as their `loop`. While its pumps stand no heat is taken
from those behind it.

## Caps

A plant can have [programs that cap](https://github.com/sineferro/roost/blob/main/docs/reference/roost.md), which hold
a feed or a group under a limit. updraft says how many watts each machine may draw. One that updraft works out obeys by itself.
A machine that says itself what it does is told, and its platform says how it takes that:

- Some of its parts have a `cap` in `physics`, and tell their `power`.
- The cap of all of them is one input signal, or a signal whose `from` is that input and nothing else, or a `min(...)` of that
  input and more.

```yaml
signals:
  chassis.gpu-cap: {from: 700, kind: power, input: true}
physics:
  parts:
    "gpu{1..8}": {idle: 70, busy: 700, load: load, cap: chassis.gpu-cap, tells: {power: power}}
```

The signal gets what the machine may draw, less what all the rest of it draws by its last reading, divided by the number of these
parts, in whole watts. So the platform decides that they share alike, and nothing in the plant or the site says otherwise.
A part that is idle keeps the watts that it does not use: the machine then draws less than it may. No cap takes a part below its
idle draw. Once the program lets go, the input is taken back and the signal is what the platform has it at.

`serve` and `check` refuse a program that caps a machine whose platform has no such signal. A program without `of` caps all that
hangs on its feed, so name in `of` those that can obey. A part that also slows down when it is hot draws the least of the two:
`min(chassis.gpu-cap, past(gpu1.temp0.upper-critical, 400, 700))`. A `past(...)` alone, or a `sum` or `max` with the input in it,
is no such signal: it could let more through than the program allows.

**The delay is that of the plant.** `delay` of the program's kind is over when updraft gives the cap. What comes after that
is on top: a step until the machine is told, one or two ticks of the machine until it draws less, and a step until the plant sees
it. That is three seconds of site time at the least, and nobody has measured how much more. A site that runs faster than its nodes
are read has longer steps, and so more of that: at twenty times the clock a step is 2 s. A program that sees its caps obeyed late
cuts deeper than it had to and lets go again by its `raise`. Whoever knows how long it takes in all gives `delay` that much less.
Neither parliament nor tyto takes it off.

A part whose watts have no value, as one that has no power, counts as drawing none, and the others share what is left. While a
node says nothing at all, or of none of its parts, it is told no new cap and keeps the one that it has.

## What the plant says

**Good for directions, not for times.** What the plant says of a room is which way it goes and what gets warm before what. How
many minutes that takes rests on numbers of the room that nobody has measured, such as what its walls and racks store, so plan
nothing by it: not how long a hall lasts without its air handlers, nor when a machine throttles. The time until a breaker opens is
on better ground, its maker's curve, and so is how long a battery lasts, by its charge and its maker's times. Both are for a load
that stays as it is, and the curve has two readings that may lie far apart.

`GET /v0/plant` gives all of it, and [GraphQL](operator.md) has it beside the site's parts: `air` of a hall, `rackAir` of a
rack, `breaker` of a feed, `coolant` of a loop and `heat` of an enclosure.

- `outOfRange` and `outsidePoints` are updraft's marks. Such a value is no result. `check` says it of a room.
- `early` and `late` of a breaker are two readings of its curve, and the plant opens it by the one that the plant names.
- `invented` lists the numbers that were left out, by their places.

`plant` of the question has by updraft's names what the site has no part for: every one of its `feeds` with its breaker, line,
UPS, switch or generator, the `pdus` with their banks and outlets, and the `probes`. `coolant` has each pump and each chiller.

```graphql
{plant {late invented} place(name: "hall") {air {temperature aisles {name temperature} airHandlers {name supply return}}}}
```

Parliament hands on what updraft gives and has no proof of its own for any of it. [updraft's
stand-ins](https://github.com/sineferro/updraft/blob/main/docs/stand-ins.md) say what is assumed.

## Acts

`POST /v0/plant/act` does what an [act of
updraft](https://github.com/sineferro/updraft/blob/main/docs/reference/scenario-file.md) does, to one thing by its name:

```sh
curl -H "Authorization: Bearer $TOKEN" -d '{"do": "airHandler/off", "of": "hall/unit-1"}' localhost:8080/v0/plant/act
```

| `do` | `of` | `to` |
|---|---|---|
| `airHandler/off`, `airHandler/on`, `airHandler/speed`, `airHandler/set` | `hall/unit-1` | The speed from 0 to 1, or the C that it gives |
| `pumps/run`, `pumps/hold` | A loop | How many run, or how much of their flow they hold |
| `pump/off`, `pump/on` | A loop, or one of its pumps as `loop-1/2` | |
| `loop/set` | A loop | The C that it gives |
| `chiller/off`, `chiller/on` | A loop, or one of its chillers as `facility/2` | |
| `water/flow`, `water/temperature` | A loop or an air handler | The l/min or the C of the building's water |
| `breaker/open`, `breaker/close`, `feed/off`, `feed/on` | A feed, a PDU, or a bank or an outlet of it as `strip-a/bank1` and `strip-a/5`, but no bus | |
| `door/open`, `door/shut`, `door/stopWater`, `door/startWater`, `door/speed` | A rack | The speed from 0 to 1 |
| `aisle/open`, `aisle/shut` | `hall/hot-1` | |
| `load`, `cap`, `cap/clear`, `fan/off`, `fan/on`, `fan/speed`, `supply/fail`, `supply/mend` | An enclosure that updraft works out, or its fan or supply as `node-1/psu1` | As updraft has it |

updraft may have more, and each of them is done. What it does to a device it does to an enclosure, by its name in the site. While
the site is to become a snapshot an act is refused as `restoring`, as it would be lost with that.

An act on a machine with a node is refused with `node-says-that`: act on the node. So is one that names several of which one has a
node. `feed/off` of a bus and `device/off` of an enclosure are refused with `site-says-that`: `facts/bus` and `facts/enclosure` do
that to the site, and the plant follows. An act is done at once and cannot wait in the schedule. A [scenario](scenarios.md) has
its own times.

The acts on facts stay, and the plant follows them. `facts/feed` cuts a feed in the plant, and switching it on closes its breaker
too. `facts/loop` stops the pumps of a loop, or lets them run again: as many as were wanted before, or what the plant says if
that was none. The water of the building comes back with the flow that it had.

A pump is in a unit that the loop's `from` names, by turns where there are several. While a unit is out or has no AC its pumps
stand, and the loop goes on by those of the others, or is lost. How much flows is worked out, so the `need` of a loop counts for
nothing here.

What somebody does to a feed or a loop is kept apart from what the plant has it as. One that was switched off stays so when the
power before it is back, and one that is only dark comes back by itself. A feed that is switched on while what is before it is
dark gives its machines no power until that is back.

## Snapshots

A snapshot of the site has the state of the plant: temperatures, how warm each breaker is, and what was done to it. A restore
puts it back with the machines, which are told nothing of what was worked out before it. A plant that
names other rooms, air handlers, feeds, loops or parts is refused with `other-plant`. A change of a number alone is not noticed,
and the run goes on by the new one.

## A run that goes on

A run that [goes on from its directory](operator.md#after-parliament-ended) has the plant as the last one left it: what was
switched off, opened or broken in it, how warm all of it is and what is in each battery, and how long a switch still waits or a
generator still takes to start. So it shows what it showed, and an act is undone as it would have been. No time has passed in
between. After a kill it is as of the last act or event of the plant, or the last change of a fact. What had gone on since, as
heat or a wait, is lost.

The plant goes on by names where the site file or the plant has changed:

- What is in both is as it was. An enclosure may stand somewhere else.
- What is new begins at rest.
- What is gone is dropped.
- What has the name of something that was built in another way begins at rest too, as a loop with another number of pumps or a
  feed that has a switch now. So does what the new numbers have no room for, as a wait that is longer than the switch now has one.
  A feed stays switched off all the same.
- A program that caps works its caps out anew.

stderr has a line for each thing that begins at rest or is dropped. What an act can set is as it was too: a changed file sets no
other set point, speed or water of the building in a run that goes on. An act does, or a new beginning.

`serve --fresh` has the plant begin at rest. So does a file that an earlier release left, which had the facts alone: then what
only the plant had without power has it again, and what somebody switched off in the site is off.
