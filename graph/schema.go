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
  "What works out the power and the heat of the site, null for one that names none."
  plant: Plant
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
  "The hall or the rack of the roost that says what is where in it."
  layout: String
  "The row that it stands in, by the layout of the place that it is in."
  row: String
  "Its number in that row, from 1."
  number: Int
  "The places in it."
  places: [Place!]!
  feeds: [Feed!]!
  buses: [Bus!]!
  loops: [Loop!]!
  "The loop that the cooled rear door of its rack is on."
  doorCooledBy: Loop
  "The air of a hall, null without a plant."
  air: Air
  "The air of a rack, null without a plant."
  rackAir: RackAir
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
  "The slot of its place, where a layout says which there are."
  slot: String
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
  "Its breaker, null for none and without a plant."
  breaker: Breaker
}

"The plant of a site, as updraft works it out."
type Plant {
  "The site time that it is worked out up to."
  at: String!
  "Whether its last step came late."
  late: Boolean!
  "Whether it stands still, as its last step could not be worked out."
  stands: Boolean!
  "How many of its numbers were left out, and so are invented."
  invented: Int!
  "Every feed of it, by name: those that the site has, those before them, and the banks and outlets of its PDUs."
  feeds: [PlantFeed!]!
  "Every PDU, by name."
  pdus: [Pdu!]!
  "Every probe that reads a temperature, by name."
  probes: [Probe!]!
}

"A feed as the plant has it."
type PlantFeed {
  name: String!
  "Whether it has power."
  live: Boolean!
  "The watts drawn from it."
  watts: Float!
  "Whether somebody switched it off."
  off: Boolean!
  "The PDU that it is a bank or an outlet of."
  pdu: String
  "The line that it is on, or the two that it is between, as 'L1-L2'. Null if it has three."
  line: String
  "What each of its three lines carries, none in a plant that names no line."
  lines: [Line!]!
  "The amperes on one line or between two, of a PDU whose volts are known."
  amps: Float
  "Its breaker, null for none."
  breaker: Breaker
  "What it does as a UPS, null if it is none."
  ups: Ups
  "Where its transfer switch stands, null if it is behind none."
  transfer: Transfer
  "What it does as a generator, null if it is none."
  generator: Generator
}

"One of three lines."
type Line {
  "Which one, as 'L1'."
  line: String!
  watts: Float!
  "Its current, as a part of what the breaker may carry on it. 0 without a breaker."
  load: Float!
  amps: Float
}

"What goes on by a battery once its feed is dark."
type Ups {
  onBattery: Boolean!
  "What is left in its battery, 0 to 1."
  charge: Float!
  "The seconds until it is dark if its feed is lost now, or stays lost, and its load stays. Null if it never is."
  bridges: Float
  "Whether its limit has switched it off."
  off: Boolean!
}

"What takes its power from one of two feeds."
type Transfer {
  "The one that it takes it from, if that has any."
  on: String!
  "Whether that is the second one."
  other: Boolean!
}

"What gives power while a transfer switch calls for it."
type Generator {
  runs: Boolean!
  "The seconds until it does. Null while no switch calls for it, and once it runs."
  starts: Float
}

"A strip of outlets."
type Pdu {
  name: String!
  "All of it, as a feed."
  feed: PlantFeed!
  "The feeds that its banks are."
  banks: [PlantFeed!]!
  outlets: [Outlet!]!
}

type Outlet {
  "From 1, bank by bank."
  number: Int!
  "What is plugged in, null for nothing."
  of: String
  "The bank that it is in, from 1. Null if it is in none."
  bank: Int
  "The feed that it is."
  feed: PlantFeed!
}

"What reads a temperature at one place."
type Probe {
  name: String!
  "What it shows, in C. Null if it is off or without power."
  temperature: Float
  "What it hangs at, as a rack or a loop, and on which side of that."
  at: String!
  side: String
  "The unit of the rack that it hangs at."
  unit: Int
  "The feed without which it reads nothing."
  feed: String
}

"A breaker. The two readings of its curve are two assumptions, and no bounds."
type Breaker {
  open: Boolean!
  "The load, as a part of its rating."
  load: Float!
  "The heat of each reading, as a part of what opens it."
  early: Float!
  late: Float!
  "The seconds until each reading opens it, by its maker's curve and if the load stays. No forecast. Null if it never does."
  opensEarly: Float
  opensLate: Float
  "Whether the curve says nothing of this load, so that those times mean nothing."
  outsidePoints: Boolean!
}

"The air of a hall, in C. Good for which way it goes, and not for how fast."
type Air {
  temperature: Float!
  "Whether there is no answer for it, so that nothing here says anything."
  outOfRange: Boolean!
  aisles: [Aisle!]!
  airHandlers: [AirHandler!]!
}

type Aisle {
  name: String!
  temperature: Float!
  "The Pa by which its air helps the machines."
  push: Float!
}

type AirHandler {
  name: String!
  "The m3/s that it blows."
  flow: Float!
  "What comes to it, and what it gives, in C."
  return: Float!
  supply: Float!
  "The heat that its water takes."
  watts: Float!
}

"The air of a rack, in C."
type RackAir {
  "Behind its machines, and past its door where it has one."
  behind: Float!
  out: Float!
  "The heat that the water of its door takes, null without one."
  doorWatts: Float
}

"What goes round in a loop."
type Coolant {
  "What it gives, and what comes back, in C."
  supply: Float!
  return: Float!
  "The l/min that go round."
  flow: Float!
  "The heat that leaves it."
  watts: Float!
  "Whether it is so cold that water forms on it."
  wet: Boolean!
  "The C that it is to give."
  set: Float!
  "Its pumps, from the one with the number 1."
  pumps: [Pump!]!
  "Its chillers, likewise, none where water or another loop cools it."
  chillers: [Chiller!]!
  "The watts that these draw, null without any."
  chillerWatts: Float
}

"A pump. One that has power, is not off and does not run waits for another to fail."
type Pump {
  runs: Boolean!
  live: Boolean!
  "Whether somebody stopped it."
  off: Boolean!
}

type Chiller {
  "Whether it cools."
  runs: Boolean!
  live: Boolean!
  "Whether somebody stopped it."
  off: Boolean!
  "The seconds with power until it cools again."
  waits: Float!
}

"What an enclosure gets and gives off."
type Heat {
  live: Boolean!
  watts: Float!
  "What it breathes, in C."
  inlet: Float!
  "What the sensor at its inlet shows, in C, which may be warmer than what it breathes."
  inletSensor: Float!
  "The m3/s of air that pass it, null for none."
  flow: Float
  "The l/min of each of its circuits."
  coolant: [Float!]!
  "Whether something in it is too hot or too cold for the equations."
  outOfRange: Boolean!
}

"Power that enclosures give to and others take from."
type Bus {
  name: String!
  place: Place
  unit: Int
  "The slot of its place, where a layout says which there are."
  slot: String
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
  "The slot of its place, where a layout says which there are."
  slot: String
  "One of {loop}."
  state: String!
  "The enclosures on it, those at its manifolds too."
  serves: [Enclosure!]!
  "The manifolds that it feeds, each as 'place/manifold'."
  manifolds: [String!]!
  "The places whose rack has a cooled rear door on it."
  doors: [Place!]!
  "The enclosures that send the coolant round, none where it comes from outside the site."
  from: [Enclosure!]!
  "How many of these it takes, null where there are none."
  need: Int
  "What goes round in it, null for one that the plant does not have, and without a plant."
  coolant: Coolant
}

"A machine, a switch, a power shelf or a card with a BMC of its own."
type Enclosure {
  name: String!
  "What it gets from the hall and gives off, null for one that sits in another, and without a plant."
  heat: Heat
  "The name of its kind."
  kind: String!
  ofKind: Kind!
  "Where it is. One that sits in another is where that is."
  place: Place
  unit: Int
  "The slot of its place, where a layout says which there are."
  slot: String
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
  "The loops whose coolant it sends round."
  circulates: [Loop!]!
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
