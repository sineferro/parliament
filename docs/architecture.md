# Architecture

How parliament is put together. [Concepts](concepts.md) says what a site is made of. [How it works, and why this
way](implementation-notes.md) goes on from here, with the mechanisms.

## The shape

```
  driver: a test, a person, a scenario           tool under test
         |                                          |
         v                                          |
   +-----------------------------------+            |
   |  api: the operator API            |            |
   +-----------------------------------+            |
   |  reconcile: the keeper            |            |
   |    facts <- site <- the site file |            |
   |    timing: one time for all       |            |
   |  fabrics: networks inside         |            |
   +-----------------------------------+            |
      |  each node's operator API                   |
      v                                             v
   +--------+  +--------+  +--------+   Redfish and IPMI
   |  tyto  |  |  tyto  |  |  tyto  |<-------------+
   +--------+  +--------+  +--------+
```

One process holds the site. Each node is a process of its own, which `fleet` starts, or one that ran before.

## How a fact travels

1. A driver asks for an act, such as a feed that goes off, now or at an instant.
2. The keeper waits until the instant is a [lead](reference/glossary.md) away. It then changes the facts, and works out what each
   node should hold from then on: AC, the state of its links, the health of its leak detectors.
3. `snapshot` writes the facts to the run directory, where `--dir` keeps them.
4. `timing` puts the acts into the schedule of each node for that one instant, and looks whether they were done in time.
5. The keeper holds a question at each node that is at rest, which the node answers once something happens in its machine, and
   reads it then. A shelf that no longer delivers takes its bus down, and that is a fact again, for which other nodes are told.
6. What became of it is in the events, each with its instant of site time and a number.

## Layers

Imports go down only, and `layers_test.go` holds them to it. A new package gets its place there first. It is a test and not a rule
of the linter, as its table is closed: a package that has no place fails, and files for other systems are looked at too.

1. **What a site is.** `site` is what the file says, and reads no roost. `platforms` holds that to the platforms of a roost, by
   roost's own packages, and puts in what the file leaves to them, and the halls and racks that its places name: it alone knows
   how a roost is written. `facts` is what is so
   now: devices, feeds, buses, loops and links. They know no node, no time and no network. `network` tells a site and its facts to
   flightpath's `topology/report`, which reports what each network is worth and how far it is off what it was meant to be. It also
   writes the file of a site around a network that flightpath's library has made. Which cable is where and what a network is meant
   to be is here, and what that is worth as a network is worked out there.
2. **Nodes.** `fleet` runs the nodes, and does not know what the site makes of them. What speaks to one is tyto's own client,
   `nodeapi`.
3. **Keeping them.** `timing`, `reconcile` and `snapshot` keep the nodes as the facts are, and `events` has what happened.
   Of a [site in parts](guides/parts.md) each part keeps its own nodes. The `reconcile` above has the facts of the whole site all
   the same, and goes by what the parts read, so that there is one order of events and one answer. `parts` has what the two say
   to each other: numbered words down, and up what is new, which is waited for.
4. **Networks.** `fabrics` has networks of flightpath run over the cables and the power, and alone imports what runs them. It asks
   for all by one interface in the words of flightpath's API. Behind that are the library in this process or a flightpath beside
   it, and only the opening knows which. The site says what was pulled, moved and switched, and flightpath what a link is then.
   `internal/beside` has what is no matter of networks: where such a program is, what numbers the steps that it is told, why it
   is not known how it is, and how it is taken back.
   `plant` does the same with updraft, in this process or beside it: it steps the power and the heat by what
   `reconcile` last read, and has no equation. A step holds nothing that an act, an answer or the nodes wait for.
5. **Drivers.** `api` shows and steers all that, and holds none of it. `graph` answers its questions in GraphQL: it walks the
   graph that `facts` works by, and has the names of the site file from the side that `facts` has no use for. `scenario` is a
   client of the API.
6. **Labs.** `lab` writes files around a site, and runs none.
7. **The program.** `internal/serve` puts a running site together, and `internal/command` is the command line. The root has
   `main.go`.

Underneath are libhootl's `clock`, the one source of time, and `duration`, a length of time as JSON has it.
`internal/each` does one thing for many at once, and `internal/plain` is the one rule for a text of the user's that `network` or
`lab` writes into a file of another program.

`internal/realnode` and `internal/loopback` are for tests. The first finds a real tyto, and the second has an address for servers
that take their port again.

## What comes from libhootl

[libhootl](https://github.com/sineferro/libhootl) has what parliament's programs of the same family need in the same way. A
change to one of these goes there.

| Package here | Takes |
|---|---|
| Whatever goes by time | `clock`, whose driven clock has the tests advance it |
| `api` | The form of an operator API, from `operator`: the tokens, who may only read, the refusals and the document |
| `events`, `api` | The numbered events, the reasons why a run is not valid, and the answer to who asks what changed, from `eventlog` and `validity` |
| `graph`, `api` | The limits on a question in GraphQL and the form of its answer, from `gqlguard` |
| `internal/command`, `internal/serve` | How a command line ends and is documented, from `program` |
| `site`, `scenario`, `fabrics`, `lab`, `internal/command` | The reading of a YAML file, and what is wrong with it, from `yamlfile` |
| `internal/serve`, `fabrics`, `internal/beside` | The files of tokens and keys, from `secret` and `reread` |
| `internal/serve` | The API's TLS and its socket, from `tlsfiles` and `unixsocket` |
| `snapshot` | The files of a state, whole or not there at all, from `sealed` |
| `fleet` | The running of a node's process and its end, from `group`, and the lock on a run directory, from `dirlock` |
| `fabrics`, `plant`, `internal/beside` | How a layer is driven and asked, from `driven` and `client` |
| `api`, `scenario`, `snapshot`, `internal/beside` | The reading of an answer or a file up to a limit, from `bounded` |

## What comes from flightpath

[flightpath](https://github.com/sineferro/flightpath) is a module that parliament imports, and whose packages never import one of
parliament's.

| Package here | Takes |
|---|---|
| `network` | The reports on a network and on routes, and the making of one |
| `fabrics` | What runs a network, and the API and the client of a flightpath beside the site |
| `site` | The reading of a blocking factor and a throughput, from `topology/cabling` |

No other package imports it.

## What comes from updraft

[updraft](https://github.com/sineferro/updraft) has the physics of power and heat. `plant` has the roost resolve the plant that
the site names, with what stands in the site, has updraft build it, steps it, and keeps its state. It asks for that by one
interface in the words of updraft's API, and the library or a client is behind it. `api` and `graph` show
what it says, by its own types.

## What comes from roost

[roost](https://github.com/sineferro/roost) defines how a platform is written, and with that the machine keys, by which a node
names each piece of its state. Parliament and tyto are each built with a release of roost, which may be two. A platform that has a
key newer than tyto's passes `parliament check`, and the node that is to serve it does not start.

- `platforms` takes its readers, `format/roostdir` for what a roost is and `platform`, with the name of the BMC. So a roost is
  read here by the same rules as by the nodes that serve from it, where their tyto has the same release of roost: parliament
  says where not. No other package reads one: whoever reads a site file is given a function.
- `site`, `lab`, `platforms` and `reconcile` take the form of the keys, `platform/statekey`, and spell none
  themselves: a key has one definition, and that is roost's.
- `site` takes the reading of a range, `format/numbered`, and the form of a name, `format/naming`, so that both are the same in a
  site file and in a roost.
- `site` holds halls and racks as roost has read them, by the types of `format/layoutfile`. `platforms` reads them, and `site`
  holds the places, slots and loops of the file to them.

`format/numbered` and `format/naming` import the standard library alone, and `platform/statekey` one small package of libhootl
beside it, so they bring next to nothing with them.

## What comes from tyto

[tyto](https://github.com/sineferro/tyto) runs as a program, and parliament speaks to it by its operator API alone. What it
imports of tyto says how to do that, and links nothing of what a node is made of.

| Package here | Takes |
|---|---|
| `timing`, `reconcile`, `snapshot`, `scenario`, `api`, `internal/serve` | The client of a node, from `nodeapi`, and for `api` what an alarm is, from `nodeapi/bodies` |
| `fleet` | What a node writes of its addresses and login as it starts, from `inventory` |
| The tests of the first | The fake node, from `nodeapi/fake`, and what both it and a real one are held to, from `nodeapi/nodetest` |

The tyto that `go.mod` names is that of the client. The program that runs may be of another release, as may a node that is
attached: a site refuses one that lacks a call which it needs. `internal/realnode` holds the tyto at hand to all that the
client's release says of a node.

## Rules that shape it

- **One fact has one owner.** Parliament owns what lies between enclosures. What is inside one is its node's, and parliament reads
  it.
- **Data in, behaviour out.** The code knows places, feeds, buses, loops and links. A product, a site or a rack model is data.
- **A layer knows the one below it, and never the one above.** tyto knows nothing of parliament, and parliament nothing of who
  drives it. [The contract](reference/contract.md) says what each keeps.
- **Bounded everywhere.** See [bounds](bounds.md).
- **Nothing is lost in silence.** What could not be done, came late or is not known is an event, or a word in `why`.

The packages outside of `internal/` are the parts of a site, as tyto has those of a node. No other module imports one of them
today, and none is promised to stay as it is.
