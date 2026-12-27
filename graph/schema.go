// SPDX-License-Identifier: BSD-3-Clause

package graph

import (
	"strings"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// Schema is what can be asked, in the language of GraphQL. New holds the types of this package to it.
func Schema() string {
	words := func(all ...string) string { return "`" + strings.Join(all, "`, `") + "`" }
	return strings.NewReplacer(
		"{loop}", words(facts.LoopOK, facts.LoopLost, facts.LoopIsolated),
		"{leak}", words(facts.LeakNone, facts.LeakSmall, facts.LeakLarge),
		"{perst}", words(facts.PerstAsserted, facts.PerstReleased, facts.PerstUnknown),
		"{joins}", words(string(site.JoinsHosts), string(site.JoinsSwitches), string(site.JoinsAny)),
		"{shape}", words(string(site.FatTree), string(site.RailOnly), string(site.Dragonfly)),
		"{cause}", words(facts.CausePath, facts.CauseMoving, facts.CausePosition, facts.CauseAC, facts.CauseGone,
			facts.CauseUnread, facts.CausePower),
	).Replace(schema)
}

const schema = `schema {
  query: Query
}

"""
A site that parliament runs, by the names of its site file. It can be asked and not changed. Every field that leads to another
part of the site has one there that leads back. What nobody told is null.
"""
type Query {
  "Every place, by name."
  places: [Place!]!
  "The place of a name, null for none. So are all that take a name."
  place(name: String!): Place
  "Every kind of enclosure, by name."
  kinds: [Kind!]!
  kind(name: String!): Kind
  "Every feed, by name."
  feeds: [Feed!]!
  feed(name: String!): Feed
  "Every bus, by name."
  buses: [Bus!]!
  bus(name: String!): Bus
  "Every loop of coolant, by name."
  loops: [Loop!]!
  loop(name: String!): Loop
  "Every path of cables, by name."
  paths: [Path!]!
  path(name: String!): Path
  "Every network of cables, by name."
  networks: [Network!]!
  network(name: String!): Network
  "Every enclosure, by name."
  enclosures: [Enclosure!]!
  enclosure(name: String!): Enclosure
  "Every link, in the order of the site file."
  links: [Link!]!
  "The link of a name, which is its 'a' end, as 'tray-1/hca0'."
  link(a: String!): Link
}

"Where something sits, as a rack or a hall."
type Place {
  name: String!
  "A label, as 'rack' or 'hall'."
  kind: String!
  "The place that it is in, null at the top."
  in: Place
  "The places in it."
  places: [Place!]!
  feeds: [Feed!]!
  buses: [Bus!]!
  loops: [Loop!]!
  "The enclosures at it, those among them that sit in another."
  enclosures: [Enclosure!]!
  "The size of a leak here that no enclosure sees: {leak}."
  leak: String!
}

"What enclosures are of."
type Kind {
  name: String!
  "The platform that the nodes serve."
  platform: String!
  "The bundle of that platform, where the site file names one."
  bundle: String
  "Whether a switch passes traffic from one plane to another."
  passes: Boolean
  enclosures: [Enclosure!]!
}

"Power from outside the site."
type Feed {
  name: String!
  place: Place
  unit: Int
  "Whether it gives power."
  on: Boolean!
  "The watts that it can give."
  capacity: Float
  "The watts drawn from it, or at least so many where there is 'unread'."
  drawn: Float!
  "Whether more is drawn than it can give."
  over: Boolean!
  "The names of those that take power from it and do not say how much."
  unread: [String!]!
  "The enclosures that can take power from it."
  powers: [Enclosure!]!
}

"Power that enclosures give to and others take from."
type Bus {
  name: String!
  place: Place
  unit: Int
  "Whether it gives power."
  up: Boolean!
  "Whether it is broken, and so down whatever feeds it."
  broken: Boolean!
  "The watts that it can give."
  capacity: Float
  "The watts drawn from it, or at least so many where there is 'unread'."
  drawn: Float!
  "Whether more is drawn than it can give."
  over: Boolean!
  "The names of those that take power from it and do not say how much."
  unread: [String!]!
  "The enclosures that feed it."
  from: [Enclosure!]!
  "How many of these it takes."
  need: Int!
  "What each enclosure that delivers to it now gives."
  shares: [Share!]!
  "The enclosures that can take power from it."
  powers: [Enclosure!]!
}

"What an enclosure gives to a bus."
type Share {
  enclosure: Enclosure!
  watts: Float!
}

"What an enclosure takes power from."
union Source = Feed | Bus

"Coolant that enclosures share."
type Loop {
  name: String!
  place: Place
  unit: Int
  "One of {loop}."
  state: String!
  "The enclosures on it."
  serves: [Enclosure!]!
}

"A machine, a switch, a power shelf or a card with a BMC of its own."
type Enclosure {
  name: String!
  "The name of its kind."
  kind: String!
  ofKind: Kind!
  "Where it is. One that sits in another is where that is."
  place: Place
  unit: Int
  "The enclosure that it sits in."
  in: Enclosure
  "The enclosures that sit in it."
  holds: [Enclosure!]!
  "Whether it has AC."
  ac: Boolean!
  "Whether it is out of its position, or what it sits in is."
  out: Boolean!
  "The size of its leak: {leak}."
  leak: String!
  "Whether what it sits in holds it in reset, where the site tells it so: {perst}."
  perst: String
  "What it takes power from. One without any always has AC."
  fedBy: [Source!]!
  "How many of these it takes, null where there are none."
  need: Int
  "The external feeds of its machine, where the site tells them apart. It has AC while one of them has power."
  inlets: [Inlet!]!
  "The buses that it feeds."
  delivers: [Bus!]!
  "The loops that serve it."
  cooledBy: [Loop!]!
  "Its ports, by name."
  ports: [Port!]!
  "The links whose cable ends at it now, or those of one network by its name."
  links(network: String): [Link!]!
  "Of a switch: 1 for a leaf, and more towards the core."
  level: Int
  "The hosts whose rails share leaves, or the group of a switch in a dragonfly."
  group: String
  "Whether somebody else started its node."
  attached: Boolean!
  "Whether its host is a virtual machine."
  vm: Boolean!
  "Its BMCs. They are those of now, which may be later than the rest of an answer."
  bmcs: [BMC!]!
}

"One external feed of a machine that has several, as each of its power supplies."
type Inlet {
  "The name that the machine's hardware has for it."
  name: String!
  "Whether it has power."
  on: Boolean!
  "What it takes that from."
  from: Source!
}

"A BMC and how to reach it. Its password is in the inventory alone."
type BMC {
  "Where its Redfish is, as 'host:port'."
  redfish: String!
  "Where its IPMI is, as 'host:port' over UDP."
  ipmi: String
  "The user to log in as."
  user: String
  "The network cards that it shows."
  macs: [MAC!]!
}

"A network card that a BMC shows."
type MAC {
  "'host' for a card of the machine, and 'bmc' for one of the BMC itself."
  role: String!
  "Its EthernetInterface in Redfish."
  path: String!
  mac: String!
}

"What can end a link."
type Port {
  "As 'enclosure/port'."
  name: String!
  enclosure: Enclosure!
  "The lanes that it has with a cable in."
  width: Int!
  "The link whose plug is in it now, or on its way to it."
  link: Link
  network: Network
  "That of its lanes, which is the network's or its own."
  technology: String
  "What the port of a switch is meant for: {joins}. That of an adapter has none."
  joins: String
  "Of an adapter: its rail, from '1', or 'none' for one meant to be in none."
  rail: String
  "Its plane in the network."
  plane: Int
  "Its port number in InfiniBand, at the switch or at the 'device'."
  number: Int
  "Of an adapter: the device that it is in the host's system."
  device: String
}

"A cable between two ports."
type Link {
  "One end, as 'enclosure/port'. It is the link's name."
  a: String!
  "The other end by the site file, whose plug can be moved."
  b: String!
  "The port that the plug of 'b' is in, or is on its way to, if it is another."
  to: String
  "The two ports that its plugs are in now, that of 'a' first."
  ends: [Port!]!
  "The name of its path, which is that of the link for a cable by itself."
  path: String!
  "The path itself."
  through: Path!
  "The network of its 'a' end."
  network: Network
  "The width that both ports have with this cable in, where that is not their own."
  width: Int
  "Whether it is up."
  up: Boolean!
  "What keeps it down."
  why: [Cause!]!
  "The part of the frames that is lost, each way."
  loss: Float!
  "How long a frame takes, each way, as '20ms'."
  delay: String!
}

"One thing that keeps a link down."
type Cause {
  "The name of the enclosure at whose end it is, null for what is between the two."
  enclosure: String
  "One of {cause}."
  cause: String!
}

"Cables that are pulled and put back together."
type Path {
  name: String!
  "Whether its cables are pulled."
  out: Boolean!
  links: [Link!]!
}

"Cables that are one fabric, and what it is meant to be."
type Network {
  name: String!
  "That of a lane."
  technology: String!
  "What it is meant to be: {shape}."
  shape: String
  "The blocking factor that it may have at most, as '2:1'."
  blocking: String
  "The worst-case throughput that it is to have at least, as '1/2'."
  throughput: String
  "How many rails it is meant to have."
  rails: Int
  "How far off that it may be before a check fails."
  tolerance: Tolerance
  "Who has decided what the network is like, or why."
  deviationAcceptedBy: String
  "Every port that is of it, with a cable or without."
  ports: [Port!]!
  "The links whose 'a' end is of it."
  links: [Link!]!
}

"How far a network may be from what it is meant to be."
type Tolerance {
  "The blocking factor that is still taken."
  blocking: String
  "The throughput that is still taken."
  throughput: String
  "How many cables may not fit the shape, and how many the rails."
  cables: Int
}
`
