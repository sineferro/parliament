# How it works, and why this way

This page says how the mechanisms work that a contributor is most likely to trip on: what each guarantees, why it is so, and what
breaks if it is made simpler. [Design decisions](design-decisions.md) says what parliament holds to. The comment of each package
and type has the whole of it, and wins where the two differ.

## One instant for all: timing

**Guarantee.** All nodes of an act do it at one instant of site time, or an event says which was `late` or gave no answer.

**How.** `Timing.Together` puts the act into the schedule of each node, for that instant by the clock of that node. A node's clock
is read five times at a join, and the reading with the shortest way counts. The act is sent a lead ahead: three times the longest
round trip to a node that answers, within `timing.minLead` and `timing.maxLead`, and what it takes to send as many acts to one
node.

**Trap.** An act whose instant is further off is held here and not in a node's schedule. A change of the scale would else find it
in a schedule, for an instant that is another by then. `SetScale` waits for the acts that are under way, and for each `Join` and
`Check`.

## Errands and targets: reconcile

**Guarantee.** Each key of each node comes to hold what the facts say, or the status says that it `differs`.

**How.** What a key should hold is its target. A target changes by an act, or by what follows from what a node was read to hold,
and either way all nodes are told together, for one instant. A node is told alone what it missed, and what somebody else changed
on it. What is under way for one key is an errand. The comment of the package has the states that it goes through.

A node with one external feed is told whether it has AC, which `facts` works out over all of its feeds and buses. One whose site
file feeds several apart has a target for each, and one that has one source for several has the same target for all of them.

**Trap.** A node with several feeds shows only whether all of them are lost, by `node.power`. So the keeper holds a feed to what
the node said last that it did, which it forgets when the node begins again or is restored. An answer that comes after that is of
the run before, and counts for nothing. `ac-off` is no loss of one feed, and the end of it says nothing of which one came back.

**Trap.** Of the feeds of one node a return is told before a loss, at one instant too. The other way round a node whose feeds
change places would have none for a moment, and its host would be off.

**Trap.** A key whose act was sent and not yet read is unseen, and nobody may judge it. A check that compares the last reading
with the target at any moment tells of a difference that is none, and tells the node again.

## The gate

**Guarantee.** These never go on at once: two acts of one instant, an act and a change of scale, and anything at all and a hold
of the site, as a restore needs it.

**Why.** Nothing else would order two acts of one instant on a node. In a pause every instant is the same.

**How.** `Keeper.admit` is the one way in for whoever asks for an act. One for now is also of after each that waits and is due, or
the older of the two would win. `queue` has those that wait, and each change of it wakes all who go by it.

**Trap.** Whoever waits for the gate has to let go when its context ends, or a client that went away holds back all others.
`Keeper.await` does.

**The plant** goes by the site's time and may wait for no node, so `Keeper.ActIf` changes the facts at once and leaves the telling
to `Run`. While the gate is shut or an act is due it is refused, and the plant's next step has the same again.

## Links in one request

**Guarantee.** All links of a node that one act changes go in one request, and change at one instant. A node takes the request
whole or not at all.

**How.** A refusal does not say which link it is for. So the halves are asked for, until that is known. The one goes by itself
from then on, so that it holds up no other.

**Trap.** One read of a node halves at most `reconcile.mostHalved` groups. A node that refuses every link would else go unread for
long.

## A new run of a node

**Guarantee.** A node that began anew is told all facts again, and if nobody asked for it the run is not valid.

**How.** The changes of a node come with its seed, which is another in each run. A node that was given one with `--seed` has it in
every run, and is told apart by the time of the machine's last change.

**Trap.** A node that did not answer for a while is no new run. It is `lost` after `--lost-after`, five seconds by default, and at
least `reconcile.minTries` failed reads: a pause of this process is not one of the node. One that had joined and is refused as
often in a row at its address has ended, and is `lost` without that time. Where a look at its clock was under way as it went
silent, it is `lost` only once that has ended, up to `timing.settling` later.

## What the next run goes on from

**Guarantee.** With `--dir`, whenever parliament or its computer ends, the file `kept` is whole, and has each act of which a node
was told.

**How.** `wholefile.Replace` writes a file beside it, syncs that, renames it over the old one and syncs the directory. The keeper
saves before it tells a node of an act, and before the act is answered.

**Trap.** Saving after the nodes were told is faster, and loses an act that a node has done. So the time that a save takes is in
the lead, twice, as one may be under way already. The first save that is much slower than those before it still makes an act late.

**The plant** is beside the facts in the same file, so both are of one save. It changes with each step, and is written with an
act on it, with an event of its own, and with whatever else is saved. Its state goes by the places of things in lists that updraft
makes, so the names of these are with it. `TestTheNamesOfAState` holds their order to updraft's.

## Snapshots and restores

**Guarantee.** The snapshots of all nodes, and of the networks inside, are of one instant, and between the acts that were asked
for before and after it.

**How.** Each node has the act in its schedule before the instant, and one that did it more than `timing.grace` after that was
`late`. Its part is then of another instant, so all of them are thrown away and taken anew, up to `snapshot.takes` times.

**Trap.** More of the same lead helps a machine that was busy for a moment, and never a node that takes longer to reach than the
lead of an act allows. So each further snapshot is told of earlier. An act does not get that: it would hold up all others.

**Trap.** A restore stands the site still. A node restores once the requests that it has under way are over, and one that it
answers after a delay is never over while its clock stands. So the clock of a node that does not get on is moved by a minute,
which its BMC then shows. Its snapshot is given again after that, up to `snapshot.gives` times.

## Processes: fleet

**Guarantee.** Every node that parliament started ends with it, after a SIGKILL of parliament too, unless the node hangs. No run
begins beside a node of an earlier one that still answers in its directory.

**How.** The standard input of a node is a pipe whose other end parliament alone has open, and tyto's `--end-with-stdin` ends the
node once the pipe does. The system closes parliament's end however parliament ends. The next run finds a node that is left by its
socket. A PID would not do: after a restart, or on another computer, it is another program's.

**Trap.** A node lives as long as anybody has that end open. So no other child of parliament may get it, which Go sees to for
what `os/exec` starts.

## The fake node

tyto's `nodeapi/fake` is a node in memory, and most tests run on it. `nodetest.Behaves`, and what is beside it for the platforms
that have such a part, hold it and a real tyto to the same behaviour. A change of what parliament relies on goes there first, or
the tests pass on a node that is none. The package comment of `fake` names the few things that are of the fake alone.
