# Design decisions

Why parliament is built the way it is. Each entry has a choice that a reader might question, and the reason for it.
[Concepts](concepts.md) and [architecture](architecture.md) come first.

## Who owns what

**What is inside an enclosure is its node's, and parliament only reads it.** A fact has one owner, and whoever else holds
it has a copy that may be stale. So parliament reads whether a shelf delivers, and does not work it out.

**What a network is worth is flightpath's to say.** The figures and the rule by which a network is held against what it was meant
to be come from one library, so a network's file gets the same report from `flightpath report` as its site does from
`parliament report`. `TestAFileAndItsSiteScoreAlike` holds them to that.

**Parliament and flightpath by itself have one operator API.** Both hold cables, power and faults and let somebody drive them.
With the same names, bodies and words a driver works with both. [The contract](reference/contract.md) has where they differ.

**Where a machine is in its rack is the roost's to say, and which machine it is the site's.** Racks of one build are many, and
the roost has one description of them. So a site file names a slot, and not a unit that it would repeat: a number written in two
places is wrong in one of them some day. The price is that such a file needs its roost to say the unit. A site whose racks nobody
has described writes units, and needs none. By the same line the manifold in a rack, and a unit there that feeds it, are the
roost's, and what goes between racks is the site's.

**A loop that loses what feeds it stays as it was, unless the site has a plant.** How long coolant goes on, and what gets warm
first, is physics, and parliament has none. The site says what hangs on what, so that a program that knows can work it out. With
a plant of the roost, which updraft works out and parliament steps as it steps flightpath. Without one a driver says what is lost.

**A machine without physics is refused.** A guess at its watts would look like a reading, and leaving it out
would make a feed that carries too little. So its platform has the numbers, or the site is refused.

**Which source is on which feed of a machine is written, never guessed.** A list of two sources says how many of them it takes,
and not which power supply is on which. For a machine with several feeds such a list is refused with the map to write, as either
guess would make a wrong machine that looks right. One source is no guess: it feeds all of them.

**The networks run inside parliament, or in a flightpath beside it**, by one setting, and a driver does not see which. There is
one API to drive a site, a fault of a network is an act at an instant like any other, and a snapshot has machines and networks
of one instant. Inside is the default, as nothing can be lost between the two. Its price is that a flood of frames takes
processors from the process that keeps the site's time.

**A flightpath beside the site is told all at once.** Every change sends the whole state, with a number. That costs more bytes
than the change alone, and in turn nothing has to be worked out after a loss: what it was told last is all there is.

**A period of a network with limits is no part of a run's verdict.** It says whether two runs of a job can be compared, and a site
is as sound with a limit that was not kept as with one that was. Whoever compares asks for it, and the call is flightpath's own.
It takes no instant of site time, as cards send by the computer's clock.

**Each enclosure that parliament starts is a process of its own.** One that crashes is one enclosure's, and each can have its own
platform, a virtual machine or firmware under emulation. The price is memory: nodes that share a process, as by
`tyto serve --count`, take much less each.

**One parliament holds a site**, however many computers its nodes are on. One for each rack would be a second layer of time, facts
and snapshots, and at the sizes that we tried nothing asked for it. Each fact has one owner and each enclosure a name, so that a
site could be cut at its racks later: do not have the API promise that one process has everything.

**What the site holds is changed by a call of the site, and not in one node.** A layer does not let what it holds be changed below
it. Such an act on a node is refused, with the call that changes the fact.

**A computer in a slot of a server is an enclosure, and not a part of the server.** It has a BMC, power, resets and firmware of
its own, and may run on while the server is off. So it is a node, and what lies between the two is parliament's like all else
between enclosures. The price is that the two change one after the other, and not at one instant.

**The serial number of a card is what the card's own node says**, and the server is told it. The card is one thing, so the number
has one owner. Its part number goes the same way, where both have one. A number in the site file would be a third place to write
it. What the server's capture has there is no fact of the site: it is of the unit that was captured, and every node draws its own
in its place. So the card's wins, without a word, as a shared fact does over what a node began with, and an act that would change
it at the server is refused with the name of who holds it.

**It is read from the card's node that runs, and not worked out before a node starts.** The number is a draw of tyto's, or an
operator's by now, and tyto has no call that gives one without a node. To draw it here too would be tyto's rule written twice. And
a node takes it while it runs, so there is no order in which the two have to start.

**Other numbers of a card are told as such, and another card as another one.** The one leaves the faults of the slot, and the
other ends them. A node shows its numbers and not how it came by them, so what tells the two apart is the acts that parliament
handed to the card. The price is that a number given to the node directly is taken for another card's.

**A question in GraphQL walks the graph that the facts are worked out by.** A second one beside it could say something else. The
facts are copied for the first question after a change, and that copy serves all until the next. So no act waits for a question,
and an answer is of one moment. Drawing on a feed changes the facts without an event, so it is the facts that say when a copy is
old, and not the number of the newest event.

**GraphQL reads and never acts.** An act has a name, an instant and an end, which the calls for acts have already. A second way to
ask for one would need all of that again.

**A question is bounded by what it visits**, and not by its depth alone. A short one that goes round over the cables a few times
visits every part of a rack thousands of times.

**The number of a tray's rails comes from its GPUs, and is written down.** `parliament make` counts them in the platform, since
servers pair each GPU with a network card. The site file then states its rails like any other, and no later reading
counts GPUs: a platform that changes does not change a site. flightpath is told of rails and never of GPUs, because a network is
the same whatever is behind its adapters.

## Time

**The nodes are told of an act ahead of its instant.** All do it by their own schedules at the same instant, however long each
request took. The price is that the status shows a fact up to the lead before its instant.

**Site time is counted by parliament alone.** No node moves it, and it never goes back. The clock of a node is never set: how far
it is off is measured, and allowed for.

**A site with virtual machines stays at scale 1 and takes no snapshot.** A guest runs at the wall's pace, which sets the
scale. That there is no snapshot is a choice: tyto saves no process with a machine. It could be built, but then no guest may go on
before all have stopped, or what they send each other is no longer consistent after a restore.

**A cable that is moved is out for two seconds.** Whoever watches a port that has another neighbour at once would take it to have
two. How long a real one is out depends on who moves it, so the time is a [stand-in](stand-ins.md).

## Trust in a run

**The status gives a verdict, with reasons in fixed words.** It has each reason for which a result of the run means less than it
seems, and hides none to look better.

**Only an operator accepts a doubt.** By the number of the status that they have read, so that nothing newer is accepted unseen.

**What is assumed is no fault.** It is listed as a stand-in, for a reader to know, and does not make a run invalid.

**An act that waited is dropped when parliament ends.** Site time begins anew in the next run, so its instant means nothing there.
The run says so, and is not valid until that is accepted.

**Facts of one site file are never taken for another.** What a name meant then it may not mean now. Where no fact was changed and
no act waited, a changed file is taken.

## Snapshots

**The site does not stand still for a snapshot.** Each node takes its own by an act in its schedule, all at one instant. The file
is of a site at work.

## Files that people and programs read

**A text of the user's is one word where shell, nftables or dnsmasq reads it.** Each of them quotes in another way, or not at all.
It is refused by its place in the file that has it. YAML can quote any text, so there it is quoted where needed.

**The Services of a lab lead to a pod that is not ready.** Else a DHCP server that is started again would take the API, the BMCs
and the machines away for as long.

**A lab is plain files, written by templates.** kustomize has no loops, so parliament does the counting, and what a user changes
stays in an overlay. Parliament needs no library of Kubernetes for it, and the same description gives the compose files.

## Building

**The layers are held by a test.** Its table is closed, so a package without a place fails, which a list of what is forbidden
would not do.

**The build of an image has no default for flightpath.** Its `main` is another program from day to day. A release puts the tag
there that it was tested with.

**The lab's image begins from that of qemu-build.** It is the QEMU that tyto is tested with, and has virtual functions, which
Debian's lacks. It is taken whole, although a lab needs one of its three emulators and little of its firmware: what a later layer
deletes would still be fetched, and a copy of some files would no longer be what was released and checked.

**A lab's machines boot by the firmware that comes with that QEMU**, and not by Debian's `ovmf`. It is the pair that tyto takes by
itself, it is tested with this QEMU, and its source is in the same archive.
