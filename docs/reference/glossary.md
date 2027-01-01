# Glossary

The terms of parliament's docs, options and errors, in alphabetical order. The terms of a node are in
[tyto's glossary](https://github.com/sineferro/tyto/blob/main/docs/reference/glossary.md).

**Accept.** What an operator does with a run that is not valid, by the status that they have read. It ends the doubts that hold
until then. See [accepting a run](../guides/operator.md#accepting-a-run).

**Act.** A change that somebody asks for: of a fact, of a node or of a network inside. It is done at once or at an instant of site
time.

**Adapter.** A network card of a host, or one port of it, as in flightpath. In cuckoo it is the part of a card that a driver talks
to.

**Attached.** Of an enclosure: its node was started by somebody else. Parliament neither starts nor stops it.

**BMC.** Baseboard management controller: the small computer in a server, a tray or a switch by which it is managed over the
network, also while the rest is off. It speaks Redfish and IPMI.

**Bus.** What some enclosures deliver power to and others draw it from. The [site file](site-file.md) says how many have to
deliver.

**Change.** One entry of `changes`: something that happened, with its number and its instant. The guides call it an event too. One
kind of event is `change`: a key of a node that is another now.

**Doubt.** A word in `why` that stays though what raised it is over, until somebody accepts it or the run ends. The other words
there, as `lost`, hold for as long as it is so. For either a run is not [valid](../guides/operator.md#when-a-run-is-valid).

**Driver.** Whoever calls an operator API and has its token: a test, a person or another program.

**Enclosure.** One simulated box of the site, as a server, a tray, a shelf or a switch. It has one node.

**Fact.** What is so now of something that parliament holds: a feed, a bus, a loop, a path, a link and what its cable loses or
delays, a leak, whether an enclosure is in its place and has AC, and whether it holds in reset what sits in it.

**Feed.** Power from outside of the site.

**Group.** Of a lab: the enclosures that run in one pod of their own, as [a rack](../guides/lab-groups.md).

**Guest.** The system inside a virtual machine that is the host of an enclosure. Cuckoo and owlet use the word alike.

**Host.** The computer inside an enclosure, as tyto has it. It may run as a [virtual
machine](../guides/operator.md#hosts-that-are-virtual-machines). In a report on a network, as in flightpath, a host is an
enclosure with adapters. The computer that parliament or QEMU runs on is never called so.

**Incarnation.** Of an enclosure: how often this parliament has started or joined a node for it.

**IPMI.** The older of the two protocols that a BMC speaks, over UDP.

**Keeper.** The part of parliament that keeps the nodes as the facts say, and the facts as the nodes say. It is the package
`reconcile`.

**Kind.** Of an enclosure: the platform and bundle that its node serves, and the keys by which it shows its power, its load and
the rest.

**Lab.** A site with virtual machines that runs in a container or in Kubernetes. See [the guide](../guides/lab.md).

**Layer.** A program that holds the truth about one piece of a simulated world and lets somebody drive it. Parliament is one, and
so are tyto and flightpath. See [the contract](contract.md).

**Lead.** How far ahead of an instant the nodes are told of an act, so that all do it at that instant. The status gives it.

**Level.** Of a switch: how far up it is in its network, 1 for a leaf, as in flightpath. In roost and tyto, and so in tyto's act
`level`, it is the version of a controller's firmware.

**Life.** Of a node's machine: it begins another as its controllers crash, or by tyto's act `level`, and numbers its changes anew.

**Link.** A cable between two ports, as a rule of two enclosures. Its name is its `a` end.

**Loop.** Coolant that several enclosures share.

**Machine.** In the guides to a lab: a virtual machine, the host of a tray. Elsewhere it is what tyto calls so, the hardware that
a node simulates.

**Network inside.** A network of flightpath that runs in the parliament process, over the site's cables. With a [flightpath beside
the site](../guides/flightpath-beside.md) the networks are the same, and run there.

**Node.** One running tyto that simulates one enclosure.

**NMX-C.** The API of the manager of an NVLink network. See [the networks inside](../guides/operator.md#networks-inside).

**OpenSM.** A subnet manager: the program that finds the switches of an InfiniBand network and gives them their routes.

**Path.** The links that one act pulls and puts back together.

**PERST.** The line of PCI Express by which a server holds in reset what is in its slots. See [an enclosure in
another](site-file.md#an-enclosure-in-another).

**Place.** Where something sits: a rack, a row, a position in a rack.

**Redfish.** The newer of the two protocols that a BMC speaks: JSON over HTTPS.

**Roost.** The directory of data that nodes serve from. It has the platforms, and may have the site files.

**Run.** One start of parliament until it ends. Each has a name of its own, and numbers its changes from 1.

**Run directory.** The files of a running site, as its token, its inventory and the nodes' logs. See
[the options](../guides/operator.md#options-of-serve).

**Scale.** How fast site time goes: 1 is the wall's, 0 stands.

**Scenario.** Steps and what must hold after each, as [a file](../guides/scenarios.md).

**Share.** The part of a bus's load that one of those which deliver to it gives.

**Site.** All enclosures and what they share, as a [site file](site-file.md) states them.

**Site time.** The one time of a site. It never goes back.

**Snapshot.** The state of the whole site at one instant, [in a file](../guides/operator.md#snapshots).

**Stand-in.** What the site assumes, as nobody has shown what a real one does, or as a platform does not show it. The status
lists them, and [their page](../stand-ins.md) says what each means.

**UFM.** A manager of InfiniBand networks, by whose REST API partitions are managed. flightpath serves that part of it.

**Unit.** A position in a rack, counted from 1. In roost it is one real machine, and in cuckoo one card.

**Valid.** Of a run: nothing went wrong in it that would make a result mean less than it seems.
