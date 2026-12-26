# Scenarios

A scenario is a flow over a running site, written as data: steps in order, and what must hold after each. Time passes at the
site's scale and no step moves it, so a scenario waits for states and never sleeps. Every duration in it is site time.

[cold-start.yaml](../../scenario/testdata/cold-start.yaml) turns a rack on in the documented order, and
[wrong-order.yaml](../../scenario/testdata/wrong-order.yaml) turns the compute trays on too early. Both are for the artificial
site beside them.

A scenario file is one YAML document of at most 1 MiB. A key that is not listed here is refused, and so is one given twice. The
format may still change.

## `file`

| Key | Holds | Without it |
|---|---|---|
| `apiVersion` | `parliament/v0` | Refused |
| `kind` | `Scenario` | Refused |
| `valid` | Whether parliament is to call the run valid at its end. Either way, the other fails the run | `true` |
| `steps` | A list of 1 to 1000 steps | Refused |

## `step`

A step has a name, if it is wanted, and exactly one of the other keys. An act of parliament has the name that it has in the API
and in a schedule there.

| Key | The step |
|---|---|
| `name` | Lower-case letters, digits and inner hyphens. No two steps share one |
| `facts-feed` | Switches a feed |
| `facts-bus` | Breaks a bus, or mends it |
| `facts-loop` | Sets the state of a loop |
| `facts-path` | Pulls the cables of a path, or puts them back |
| `facts-link` | Moves the plug of a link's cable, or sets what the cable loses or how long it takes |
| `facts-leak` | Sets the leak at an enclosure or a place |
| `facts-enclosure` | Pulls an enclosure out, or puts it back |
| `operator` | Has nodes do an act of their own API, by parliament's `operator/ACT` |
| `networks-fault` | Makes a fault of a network that runs inside, or mends it |
| `request` | Sends a Redfish request to a node |
| `wait` | Looks until something holds |
| `clock-scale` | Sets how fast site time goes, or pauses it |
| `no-answer` | Holds that a node's Redfish gives no answer, as one without AC |
| `changes` | Holds that events came in an order, or at one instant |
| `snapshot` | Takes a [snapshot](#snapshots) of the whole site, under the name that it holds |
| `restore` | Makes the site what it was at the snapshot of that name |

The run stops at the first step that fails. What it has asked for by then stays: where one of several acts of a step is refused,
the others are done all the same, and so are those that an `after` put off. A failure gives the step's index, counted from 0, and
its name, what was wanted and what was there. It never quotes what a node answered: that is "another value" or "another text".

## Ranges

A name may hold one range in the form of the [site file](../reference/site-file.md#ranges): `tray-{0..17}` is eighteen trays, and
`tray-{1,3..5}` is four. The step is then done on all of them at once, and each must give what is wanted. Ranges are taken in what
an act on a shared fact names, the `of` of a fault, every `enclosure`, `links`, the pointers of a wait's `status`, and the
`enclosure` or the `key` of an event.

## Acts on shared facts

Each has the name and the members of the [act in parliament's API](#words), and these two beside that:

- `after`: a delay. The step ends at once and the act is done later. Without it the act is done now.
- `expect: {refused: <reason>}`: parliament must refuse the act for that reason, and each of them where there are several.

Several acts of one step are done at one instant. Without `after` the step ends once they are done, some tenths of a second of
real time later, or longer where there are so many that parliament needs that time to take them. Where a computer is so slow that
some were done already and others not, or later, the step fails. With `after` they are refused as `past` if it is shorter than
that.

### `facts-feed`

| Key | Holds |
|---|---|
| `feed` | The feed |
| `on` | `true` or `false` |
| `after` | A delay |
| `expect` | A refusal |

### `facts-bus`

| Key | Holds |
|---|---|
| `bus` | The bus |
| `broken` | `true` or `false` |
| `after` | A delay |
| `expect` | A refusal |

### `facts-loop`

| Key | Holds |
|---|---|
| `loop` | The loop |
| `state` | `ok`, `lost` or `isolated` |
| `after` | A delay |
| `expect` | A refusal |

### `facts-path`

| Key | Holds |
|---|---|
| `path` | The path |
| `out` | `true` or `false` |
| `after` | A delay |
| `expect` | A refusal |

### `facts-link`

Exactly one of `to`, `loss` and `delay`. What each does is in [Running a site](operator.md#the-cable-of-a-link).

| Key | Holds |
|---|---|
| `link` | The link, by its `a` end, as `node-1/host.cable.Eth0` |
| `to` | The port that the plug of its `b` end goes into. `link` holds no range then |
| `loss` | The part of the frames that is lost each way, 0 to 1 |
| `delay` | How long a frame takes each way, as `5ms` |
| `after` | A delay |
| `expect` | A refusal |

The step ends as the plug is taken out, two seconds before it is in the other port. This puts two plugs into each other's ports,
and puts them right again:

```
  - facts-link: {link: tray-1/nv0, to: sw-1/p1}
  - wait: {limit: 5s, links: {"tray-{1..2}/nv0": up}}
  - wait: {limit: 1s, status: {/facts/links/0/to: sw-1/p1, /facts/links/1/to: sw-1/p0}}
  - facts-link: {link: tray-1/nv0, to: sw-1/p0}
  - wait: {limit: 5s, links: {"tray-{1..2}/nv0": up}}
```

### `facts-leak`

| Key | Holds |
|---|---|
| `place` | The enclosure or the place |
| `size` | `none`, `small` or `large` |
| `after` | A delay |
| `expect` | A refusal |

### `facts-enclosure`

| Key | Holds |
|---|---|
| `enclosure` | The enclosure |
| `out` | `true` or `false` |
| `after` | A delay |
| `expect` | A refusal |

## Steps on a network

### `networks-fault`

`- networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..2}", on: true}` stops two switches of the network `lan`, which
parliament has to [run inside](operator.md#networks-inside). A range is taken in `of`, or in `network` where there is no `of`.

| Key | Holds |
|---|---|
| `network` | The network, by its name |
| `kind` | The [kind of the fault](operator.md#faults-of-a-network) |
| `of` | The switch or the P_Key, for a kind that is of one |
| `on` | `true` to make it, `false` to mend it |
| `after` | A delay |
| `expect` | A refusal |

A step without `after` fails where the network refuses any of the faults, with the network's reason. One with `after` is over
before the network is asked, and what it then refuses is a `network-refused` event, whose value is the reason.

`changes` finds the fault again as `{kind: network-fault, key: lan/switch-stop/leaf-1, value: on}`.

## Steps on a node

### `operator`

`- operator: {enclosure: "tray-{1..2}", act: machine-button, body: {computer: host}}` presses the power button of two trays.

Parliament hands the act on, as [`operator/ACT`](operator.md#acts-of-the-nodes) of its API does: all nodes of a range do it at one
instant, there is an `operator` event for each, and [what the site does itself](operator.md#what-the-site-does-itself) is refused
as `site-holds`.

| Key | Holds | Without it |
|---|---|---|
| `enclosure` | The node | Refused |
| `act` | An act of tyto's operator API, by its operation id | Refused |
| `body` | What the act takes | An empty body |
| `expect` | A refusal, for parliament's reason or the node's: `no-act` where the tyto of any node of the range has no such act, and then none does it | The node must do the act |

### `request`

The request goes over HTTPS with the enclosure's own login. That of an [attached](operator.md#nodes-that-run-already) enclosure is
asked where the user says that its BMC is, and without a login where nobody told one. A redirect is not followed: it is the
answer, and `status` can be its.

| Key | Holds | Without it |
|---|---|---|
| `enclosure` | The node | Refused |
| `method` | The method | `GET` |
| `path` | The path, and a query if there is one | Refused |
| `body` | A JSON object, written as YAML | No body |
| `expect` | What the answer must be | Any 2xx |

### `expect`

| Key | Holds |
|---|---|
| `status` | Of a request: the status that the answer must have. Without it any 2xx |
| `at` | Of a request: the value at each JSON Pointer, a text, a number, `true`, `false` or `null` |
| `refused` | Of an act: the reason for which it must be refused |

A member that is not there fails every test at its pointer, one for `null` too.

### `no-answer`

| Key | Holds |
|---|---|
| `enclosure` | The node |

Any answer fails it, an error's too, and so does nonsense: it holds where the connection is refused or reset, or where nothing
comes in ten seconds of real time. It holds too where the host cannot be reached or is down (`no route to host`, `host is down`),
as is so on one network with a BMC that has no power. Some firewalls say the same of a BMC that is well, so know what is between
you and an attached node. That no way leads to the network at all (`network is unreachable`) fails it, as this says nothing of the
BMC. The BMC of a node that is [attached](operator.md#nodes-that-run-already) has to answer once before the first step, as a wrong
address would else pass for a dark BMC. A node without AC still answers over its operator API, so `wait` with `machine` sees it.

## `wait`

`limit` and exactly one of the others. It looks four times a second of real time, and once more when the limit has passed.

| Key | Holds |
|---|---|
| `limit` | How much site time it may take |
| `status` | The value at each JSON Pointer of parliament's status, as `/facts/buses/busbar/up: true`, in the form of `at` |
| `links` | `up` or `down` for each link, by the name of either end, as `tray-1/nv0` |
| `machine` | What the machine of a node holds |
| `request` | A Redfish request as in a step, which only reads. No answer is not yet the one wanted |

A wait ends early, and fails, when the site goes at another scale than the scenario last set, or than at the start; when its
time does not go at that scale; when it has been paused for ten seconds of real time; and when parliament gives no answer.

### `machine`

| Key | Holds |
|---|---|
| `enclosure` | The node |
| `keys` | The text of each machine key, as `host.power: "on"` |

## `clock-scale`

| Key | Holds |
|---|---|
| `scale` | How fast site time goes beside real time: 0.001 to 60, or 0 for a pause |

## `changes`

| Key | Holds | Without it |
|---|---|---|
| `since` | The name of a step above, with no `restore` between. Only events from its start on count | Refused |
| `order` | A list of events, each before the next | `together` is there |
| `together` | A list of events at one instant | `order` is there |
| `tolerance` | How far apart those of `together` may be | Refused beside `together` |
| `limit` | How much site time they may take to arrive, as a node may be read late | They must be there already |

### `event`

| Key | Holds | Without it |
|---|---|---|
| `kind` | The kind of the event, as [the operator API](../reference/operator-api.json) has it in `Event.kind` | Refused |
| `enclosure` | Its enclosure | It is the site's own |
| `key` | The machine key, or the name of the shared fact | Any |
| `value` | The value | Any |

A `fact` is of an enclosure or the site's own. Every other kind is always one of the two: a row that names an enclosure for one of
the site's, or none for one of an enclosure, is refused, as is a `resumed`, `cut-short`, `half-restored` or `dropped`, which come
before the first step.

The first event that fits counts. A row with a range is one event for each name: in `order` all of them come before all of the
next row.

An event's instant is known only within a margin, which the event states. The order holds if it does wherever in its margin each
event was. If it holds nowhere, the events are in the wrong order. Otherwise the events cannot tell, which fails the step in words
of its own, as do events that were lost. `together` is judged in the same way.

## Snapshots

A rack is brought up once, and each part of a test begins from there:

```
  - snapshot: all-up
  - name: feeds-off
    facts-feed: {feed: "whip-{1..2}", on: false}
  - wait: {limit: 1m, status: {/facts/buses/busbar/up: false}}
  - restore: all-up
  - wait: {limit: 1s, links: {"tray-{1..2}/nv0": up}}
```

A snapshot's name is written as a step's, and is of this run alone. No two snapshots share one, and a restore names one that a
step above took. It may be restored as often as is wanted. What a snapshot has, and what it has not, is in [Running a
site](operator.md#snapshots). Its file is there too, for another run to begin `--from`.

Each step ends once it is done, so what follows a restore finds the site as it was and waits for nothing. The site stands during a
restore and then goes on at the scale that it had: a restore brings no scale back, nor any time. It does not stand for a snapshot,
so an act that waited when the step began may be done before the snapshot is taken.

- A snapshot that is refused fails the step at once, and gives the reason and the word for each enclosure.
- An act with `after` that waited at the snapshot waits again after a restore, with the time that it had left. One that was asked
  for since is forgotten.
- `changes` cannot look back over a restore: a `since` above one is refused, as it would mix what the restore undid with what came
  after. Have such a step before the restore. A `since` that names the restore itself begins with it, its `restored` event first
  and then all that it changed: `fact` and `change` events of one instant, so `together` holds for them and `order` does not.
- `valid` is judged at the end of the run, and a restore gives the run the validity of its snapshot. So the restore of a valid one
  hides a `late` or a `missed` from before it. To have those fail the run, put
  `wait: {limit: 1s, status: {/valid: true}}` before the restore.
- With `--restart` a node that ends in the middle of a run comes back, and the run is not valid: `new-run`, as what the steps did
  to it is gone. A restore ends that too.

## Words

The names in `status`, the keys and values of events and the reasons of refusals are those of parliament's operator API. The acts
and reasons of a node are tyto's, and its machine keys are
[roost's](https://github.com/sineferro/roost/blob/main/docs/reference/keys.md).
