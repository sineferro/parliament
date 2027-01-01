# Bounds

What parliament reads comes from files, from nodes and BMCs that may be broken, and from clients. This page lists the limits it
holds them to, and the limits on its own work. A value is named by its constant, `package.name`. One with a small letter is in the
sources of that package. `gqlguard`, `operator` and `secret` are packages of [libhootl](https://github.com/sineferro/libhootl),
and `nodeapi` is one of [tyto](https://github.com/sineferro/tyto).

## The model

What sends the input may malfunction, and is not an attacker: see [the threat model](security.md#threat-model). A new limit gets
its line here. Times are of the real clock, whatever the scale of the site, but where the table says site time.

## Files that people write

| What | Limit | Constant | Past it |
|---|---|---|---|
| A site file | 4 MiB | `site.maxBytes` | Refused, by its place in the file, as is each in this table |
| The enclosures that one parliament runs, and the times that what a file repeats is there | 4096 | `site.MaxEnclosures` | |
| The enclosures of a site [in parts](guides/parts.md) | 131072 | `site.MaxOfParts` | |
| Its links, and the texts of one range | 131072 | `site.MaxLinks` | |
| All texts that its ranges stand for, and each source again for each enclosure that takes from it | 1048576 | `site.maxNames` | |
| The text that its repeats come to, written out | 32 MiB | `site.maxRepeated` | |
| The scale of a site | 0, or 0.001 to 60 | `site.MinScale`, `site.MaxScale` | |
| The level of a switch, the rails, the planes and the number of a port in a network | 16, 64, 8 and 254 | `site.maxLevel`, `site.maxRails`, `site.MaxPlanes`, `site.maxNumber` | |
| A scenario | 1 MiB, 1000 steps, ranges of 4096 | `scenario.MaxBytes`, `scenario.MaxSteps`, `scenario.MaxRange` | |
| A file of simulators | 1 MiB | `fabrics.maxFile` | |
| A plant of the roost | 64 KiB | that of roost's `format/plantfile` | |
| A lab file | 1 MiB | `lab.maxBytes` | |
| The machines of a lab, the ports of each and its slots | 999, 10 and 8 | `lab.maxMachines`, `lab.maxPorts`, `lab.maxSlots` | |
| The virtual functions of a slot, and all functions of a machine that has any | 127 and 128 | `lab.maxVirtual`, `lab.maxOfAll` | |
| The accounts, and the tokens of the attached nodes | 16 MiB each | `serve.maxSecret` | Refused |
| The key of the API's certificate | 1 MiB | `maxKey` of libhootl's `tlsfiles` | Refused at the start. Later the last good one stays |
| The lines of OpenSM's options and log, for `parliament routes` | 1 GiB | `network.maxLog` | Refused |

The platforms of a roost are read by roost, whose own limits hold. The other files of `parliament routes` and the network of
`parliament make` are read by flightpath, whose [own page](https://github.com/sineferro/flightpath/blob/main/docs/bounds.md) has
their limits. These files of the user's are read whole and have no limit: the certificates and the status that
`parliament report --status` takes.

## Files that parliament writes

| What | Limit | Constant | Past it |
|---|---|---|---|
| A snapshot | 48 MiB for each enclosure and as much for the site | `snapshot.maxPerNode` | Refused, `not-snapshot`, and nothing changes |
| `kept` in the run directory | None: parliament alone writes it, and reads it whole at its start | | |
| The log of a node | 1 MiB, with one before it | `fleet.maxLog` | The older one goes, or what it had where that cannot be put aside |
| A line that a node prints | 200 bytes | `fleet.maxLine` | It is cut |
| The path of a node's socket | 103 bytes | `fleet.maxSocket` | The run directory is refused as too long |

## Nodes

| What | Limit | Constant | Past it |
|---|---|---|---|
| An answer of a node | 16 MiB | `nodeapi.MaxAnswer` | It counts as no answer. A read that a driver asked for is `too-big` |
| The serial numbers that a card was given and was not read to have yet | 1024 | `reconcile.maxGiven` | The oldest are forgotten, so the server may be told of the wrong one of a new card and a new number |
| A request to a node that sets no limit of its own | That of tyto's client | [Its bounds][tyto: bounds] | No answer |
| A request of the site's time to a node, and an act once it is due | 2 s | `timing.patience` | `missed` |
| All that joins a node to the site's time, or checks its clock | 10 s | `timing.settling` | No answer |
| A request by which the site reads a node or puts it right | 1.67 s | `reconcile.DefaultPace`, `reconcile.minTries` | No answer |
| A question that a node at rest holds until something happens | 1 s, within the 1.67 s of the request; less for a node that takes long to answer, and none above 0.83 s | `reconcile.DefaultPace`, `reconcile.hold` | It is read ten times a second instead |
| A request for a snapshot or a restore | 5 s | `snapshot.patience` | `no-answer` |
| How long a node has for its part of a restore before its clock is moved on by a minute | 1 s, and 4 s after that | `snapshot.nudgeWait`, `snapshot.patience` | It is moved again |
| How often the nodes take a snapshot for none to be late, and how much earlier they are told of the second, which doubles with each after that | 4, and 250 ms | `snapshot.takes`, `snapshot.moreLead` | `no-snapshot`, with `late` |
| How often a node is given its part of one restore | 3 | `snapshot.gives` | `moved` |
| The links that one request sets | 256, and 16 KiB | `nodeapi.MaxLinks`, `nodeapi.MaxLinksBody` | More requests |
| The changes of a node that are read without a pause | 4 pages of at most 4096 | `reconcile.mostPages`, `nodeapi.MaxChanges` | A `gap`: its machine is read whole, at each read until its changes come to an end |
| How long a node may not answer | `--lost-after`, 5 s by default and 2 s to 5 min, since its last answer, and three requests in a row. Each has a third of that time. A node at rest holds a question for a fifth of it, so one that stands still is found after four fifths to all of it | `serve.LeastLostAfter`, `serve.MostLostAfter`, `reconcile.minTries` | It is `lost`: at once, or up to 10 s later where a look at its clock was under way, which has `timing.settling` |
| Refusals in a row, by which a node that had joined is lost without that time | 3, over 0.2 s at the least. Only a closed port and a unix socket that is gone or that nobody listens at count | `reconcile.minTries` | It is `lost`, about half a second after its process ended |
| How late an act may be | 100 ms | `timing.grace` | `late` |
| The lead of an act | 100 to 250 ms, and up to 1 s for many acts to one node | `timing.minLead`, `timing.maxLead`, `timing.maxSend` | A node that is slower is `late` |
| What saves add to that lead with `--dir`: twice the longest of the last 8 | 1 s | `reconcile.maxSaving`, `reconcile.lastSaves` | The nodes are told late, and it is `late`. So is the act of the first save that is much slower than those before it |
| Repairs of a key of a node but its share of a load, as where somebody else changes it too | 10 within 10 s | `reconcile.contestedRepairs`, `reconcile.contestedWithin`, `reconcile.contestedPause` | `contested`, and then at most one repair a second |
| Groups of links that are halved after one read | 16 | `reconcile.mostHalved` | The next read goes on |
| The load that a node says it draws | 1 GW | `facts.maxLoad` | It counts as `unread` |
| What a node writes of its addresses and login as it starts | 1 MiB | `fleet.maxRecord` | `no-record` |
| The start of a node | 2 min | `fleet.startDeadline` | `not-ready` |
| `tyto --version`, for the roost that it has | 10 s and 4 KiB | `fleet.versionLimit`, `fleet.maxVersion` | `check` ends with 2, and a start goes on without a word of it |
| The end of a node after SIGTERM | 10 s | `fleet.stopGrace` | SIGKILL |
| The wait for nodes that a killed parliament left in the run directory | 5 s | `fleet.leftGrace` | The start is refused |
| The wait before an inventory that could not be written is tried again | 1 s | `fleet.rewriteEvery` | |
| The wait before a node is started again | 1 s | `serve.restartPause` | |
| The wait between two looks at the file of tokens, while a node refuses its own | 1 s | `serve.tokensPause` | |
| The wait before `kept` is tried again after it could not be written | 1 s | `reconcile.keepAgain` | |

## BMCs

| What | Limit | Constant | Past it |
|---|---|---|---|
| All that one BMC is asked for its clocks | 5 s | `api.clockLimit` | `no-answer` |
| Its node, for whether a BMC that gave no answer is out | 5 s more, for all its addresses | `api.clockLimit` | `no-answer` |
| An answer to that | 1 MiB | `api.maxAnswer` | `no-clock` |
| A request of a scenario to a BMC | 10 s | `scenario.bmcTime` | No answer |

## Clients

| What | Limit | Constant | Past it |
|---|---|---|---|
| Connections to the operator API | 64 | `defaultClients` of `httpserver` | The next one waits until one closes |
| Those that wait for `changes` | Half of these | `MayWait` of `httpserver` | Refused, `busy` |
| The header of a request, and before it the TLS handshake | 10 s each, and 64 KiB | `headerIn` and `maxHeader` of `httpserver` | The connection is closed |
| A client that reads nothing of its answer | 1 min | `stuckFor` of `httpserver` | The connection is closed |
| A connection between two requests | 30 s | `idleFor` of `httpserver` | The connection is closed |
| The events of one answer | 10000 | `max` of `changes` | Refused, `bad-body` |
| The body of a request | 64 KiB, and 30 s. 1 MiB for `operator/ACT`, as the numbers of a large machine take | `usualBody` and `bodyIn` of `operator`, `api.maxOperated` | Refused |
| A question in GraphQL, as a text | That of the body of a request, 64 KiB | `usualBody` of `operator` | Refused |
| Fields within fields of a question | 16, one more than clients need to read the schema | `gqlguard.MaxDepth` | Refused, `too-deep`, without a part of an answer |
| The parts of the site that a question visits, each as often as it comes by it | 30000. Each text of a list, as of `unread`, is one, and so is each cable that `links(network:)` leaves out. With each 16 colons in the question, by which fields can have other names, a visit counts for one more, and with each 64 bytes of its names beyond the first 20 of each | `gqlguard.MaxVisits`; `freeNames`, `freeLetters` and `usualName` of `gqlguard` | Refused, `too-much`, as soon as it has counted so many |
| An answer to a question | 8 MiB, by 16 bytes for each field and those of its texts | `graph.maxAnswer` | Refused, `too-much`, as soon as it has counted so many |
| The fields of a question, with its fragments written out | 1000 | `gqlguard.MaxFields` | Refused, `too-much` |
| The operations and fragments of a question | 16 in all | `gqlguard.MaxDefinitions` | Refused, `too-much`, before anything else is looked at |
| What a question has to be checked for | 1000 uses of variables, spreads of fragments and lists, those of types too, counted once for each operation and fragment. 30000 where they are counted once for each value in the variables and, but for the lists, for each text of the question | `dear` in `gqlguard` | Refused, `too-much`, before it is checked |
| A name in a question | 255 bytes | `maxName` of `gqlguard` | Refused, `too-much` |
| The mistakes of a question that are told | 10 | `maxTold` of `gqlguard` | The others are left out |
| Requests under way when the site ends | 2 s | `grace` of `endpoint` | They are cut off |
| A token, and the file of the API's | At least 16 characters, and 64 KiB | `secret.MinToken`, `secret.MaxFile` | Refused at the start |
| The tokens that may only read, and their file | 64, and 64 KiB | `secret.MaxTokens`, `secret.MaxFile` | Refused at the start. Later the last good ones stay |
| The delay of a cable | 3600 s | `facts.MaxDelay` | Refused |

On a site of 1200 enclosures and 2800 links the dearest questions known that are answered took a tenth of a second and some 20
MB each. The GraphQL library checks a question against the schema before most of these limits count, and goes on when the client
leaves. So what would be dear there is refused before. The dearest known that is checked, made for it, took 0.4 s and some 45 MB.

A question that asks each part for all its own fields once comes to its visits first: 30000 cables, each with its ends, path,
width, loss and delay, count as some 6 MB. The size of an answer is for one that asks for the same again under other names.

## What a run keeps

| What | Limit | Constant | Past it |
|---|---|---|---|
| Events | 100000 to 2000000, by the size of the site | `serve.minKept`, `serve.maxKept`, `serve.keptCycles` | The oldest go, and a reader is told `whole: false` |
| The scales that a site had, and the readings of a node's clock | 1024 | `timing.maxHistory` | The oldest go |
| The instants for which a node was last given acts | 100 | `timing.keptAsked` | The oldest go |

## The plant

| What | Limit | Constant | Past it |
|---|---|---|---|
| A step of the plant, in site time | 1 s, or 100 ms of the real clock if that is more | `plant.stepTime` | |
| How late a step may come | 3 steps | `plant.lateSteps` | `plant-late`, until it is no longer so |
| What one step makes up for | 60 steps | `plant.mostSteps` | The rest is left out |
| The watts and the l/min that a machine says | 1 GW, and 60 000 at 1 kPa | `plant.mostWatts`, that of updraft's `device` | It counts as this much |

These are of [an updraft beside the site](guides/updraft-beside.md) alone, in real time but for two:

| What | Limit | Constant | Past it |
|---|---|---|---|
| The devices of its plant, as a snapshot of updraft has some 900 bytes for each and 16 MiB at most. A plant in the process has no such limit | 16384 | `plant.mostBeside` | `check` and `serve` end with 2, before anything starts |
| A step or an act, with all that is asked of updraft for it. It is more than the 10 s for which a pod of updraft that hangs holds it up, twice the `--pod-timeout` of 5 s | 15 s | `plant.answering` | Nothing is known of the plant, until updraft answers again |
| What goes on in the plant, for who asks | 1 s | `plant.showing` | It is shown as it was last seen |
| The plant, as updraft takes it | 1 min | `plant.loading` | The same |
| The time without a step in which updraft hears nothing | 3 s | `plant.beating` | It is asked whether it is there |
| The time between two of its snapshots by which it is taken back | 30 s | `plant.keeping` | The next one is asked for |
| What comes of an act, in site time | 30 s | `plant.awaiting` | The site takes over what updraft has, as if nobody had asked for another |
| The questions to updraft at the same time | 32 | `plant.atOnce` | The others wait |

## Networks inside

| What | Limit | Constant | Past it |
|---|---|---|---|
| An act on a network, with the wait for those on the same network before it | 10 s from its instant on | `reconcile.faultLimit` | `no-answer`. It may have been done |
| A question to what runs the networks, or a line of time | 5 s | `fabrics.answering` | Nothing is known of the networks, until it answers again |
| The facts, as networks follow them one by one | 1 min | `fabrics.settling` | The same. A hang is found by the lines, every 3 s |
| The start of a network | 1 min | `fabrics.starting` | It is asked for again |
| The pause after a start that was refused | 1 s | `fabrics.pausing` | It is asked for again |
| What the networks and the plant give for a snapshot, as the site's acts wait for it | 5 s | `reconcile.saving` | The snapshot is given up, as `network-unknown` or `plant-unknown`, and the site goes on |
| All that a snapshot or a restore waits for what runs the networks and the plant, and for the parts of a site. Nodes are read and told meanwhile | 10 s, of which the line above is a part | `snapshot.waiting` | A snapshot is given up, and a restore is refused, as `network-unknown` or `plant-unknown`. Where the nodes are the snapshot's already, it is `networks-not-restored`. The site's time goes on |
| What a flightpath and an updraft have to be there as a site begins `--from` a snapshot | 30 s | `beside.Arriving` | The program ends, as `network-unknown` or `plant-unknown` |
| What the networks have to be held, so that a hold that comes late is ended | 30 s | `fabrics.holds` | The snapshot is given up long before |
| The pause before a flightpath or an updraft that was lost is asked again | 1 s | `beside.again` | |
| The file of its CA | 1 MiB | `beside.maxCA` | Refused |
| The events of the networks in the process that were not looked at yet | 10000 | `fabrics.keptEvents` | The oldest go, and what is another than before is told |
| The end of a network | 30 s | `fabrics.closing` | It cannot be started again yet |
| The faults of a snapshot, for a network that is up | 1 min | `fabrics.giveUp` | A `network-refused` event that says why |
| A round of these faults, and the wait of a restore for them | 5 s | `fabrics.refailIn` | The next round, and the site goes on |
| The limit of a cable | 1MB/s to 100GB/s | `infiniband.minLimit` and `infiniband.maxLimit` of flightpath | Refused, by its place in the file |
| A change of a network that is being written as a snapshot is taken | 1 s | `fabrics.holding` | The network is saved without it |

## Parts of a site

These are of [a site in parts](guides/parts.md) alone, in real time. A site that is not cut has none of them.

| What | Limit | Constant | Past it |
|---|---|---|---|
| What a site says to a part at once, and what a part answers | 64 MiB | `api.maxWord`, `parts.MaxAnswer` | Refused, and the part is `unknown` |
| A question to a part that waits until something happens | 1 s | `parts.held` | It answers with nothing new, and is asked again |
| How long a part may not answer | `--lost-after`, or three requests in a row | `parts.losing` | It is `unknown` |
| An act on the shared facts, a change of the scale or a start of a node, while a part hangs | Until it is `unknown`, as above, once. The machines of other parts are told in time, but for what follows in a pause | `parts.losing` | It goes on without the part. A start is refused as `part-unknown` |
| How long a part hears nothing of its site before it takes another | 3 s | `parts.silent` | The other is refused until then, as `other-parent` |
| How far the clock of a part's computer may be off the site's | 25 ms, half of what a word has to come to it | `parts.apart`, `parts.trip` | The run is in doubt, as `part-clock` |
| How far the time of a part may be off the site's as it is back | 25 ms | `timing.apart` | `missed` for each of its machines |
| What a part keeps of what it read that the site has not heard, and how much of that, and of the events, is in one answer | 20000, and 5000 | `reconcile.keptLearnt`, `reconcile.mostSaid` | It says how everything is now, without the events |
| A change of the scale, or an act of a node, in a part | 30 s, and no longer than until it is `unknown` | `parts.longest` | It counts as no answer |
| How long a site that begins waits for a part of which nothing is heard | 30 s | `beside.Arriving` | It goes on without it. `--from` a snapshot it ends, as `not-joined` |
| A snapshot in a part, from when it was asked | 5 s more than what the nodes are told ahead | `reconcile.saving` | `no-snapshot`, with `no-answer` for its enclosures |
| How long all parts have to hold for a restore, and to become the snapshot | What is left of 10 s in all | `snapshot.waiting` | The site is not restored, or half restored |

## Work side by side

| What | Limit | Constant |
|---|---|---|
| Nodes that are starting | `--parallel`, by default the number of processors | |
| Nodes that are asked for a snapshot | 32 | `snapshot.atOnce` |
| Acts that are being sent to one node | 8 | `timing.atOnce` |
| Connections to one node that stay open for the next requests | As many as tyto's client keeps | [Its bounds][tyto: bounds] |
| Requests of a scenario | 256, and 8 for acts of one instant | `scenario.atOnce`, `scenario.atOneInstant` |

These have no limit but the size of the site, which is up to 4096 nodes for one parliament:

- A change of the scale, and an act that a driver gives to nodes, go to every node of theirs at once. The answers of such an act
  are held together, each of 16 MiB at most.
- A look at the [clocks of the BMCs](guides/operator.md#the-bmcs-clocks) goes to every BMC at once.
- A change of the scale waits for the slowest node that answers at all: five looks at its clock in a row, twice where the site
  stood, and each may take the 2 s of `timing.patience`. For a node that takes almost as long each time that is about 30 s, and
  55 s to end a pause, and acts wait meanwhile, while the nodes are read as ever. One that
  does not answer holds it up for a single request.
- A restore waits until nothing is under way, a change of the scale among that, and no limit of its own ends the wait.

The acts that wait have no limit in number either. Each new one costs more the more there are, as `--dir` has all of them saved
again.

## A scenario's own waits

| What | Limit | Constant | Past it |
|---|---|---|---|
| A request to parliament | 30 s | `scenario.parliamentTime` | The step fails |
| An answer of parliament, and of a BMC | 64 MiB, and 16 MiB | `scenario.maxAnswer`, `scenario.maxBMCAnswer` | The step fails, as too big |
| A snapshot or a restore | 5 min | `scenario.snapshotTime` | The step fails |
| From the instant of several acts until all are over | 30 s | `scenario.actTime` | The step fails |
| Until the instant of several acts | 500 ms, and four times that whenever parliament does not take them in time | `scenario.sendAhead` | A later one is tried |
| Two looks at something that is waited for | 250 ms | `scenario.pollEvery` | |

[tyto: bounds]: https://github.com/sineferro/tyto/blob/v0.17.0/docs/bounds.md#the-operator-api
