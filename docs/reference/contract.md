# What a layer keeps towards who drives it

A layer is a program that holds the truth about one piece of a simulated world and lets somebody drive it. A test, a person or
another program may be the driver. Three programs keep this contract, each with one operator API:

- [tyto](https://github.com/sineferro/tyto), one enclosure. Its calls are below `/admin/v1/`.
- parliament, a site of enclosures, and [flightpath](#flightpath), the networks between them. Their calls are below `/v0/`.

[cuckoo](#cuckoo), a network card, has an operator API too, and keeps a part of this page.

**tyto's words are the grammar.** If two of them have the same thing, both have the same call for it, with the same members and
the same fixed words. So a driver of one finds its way in another. What is on this page holds for each. Where parliament differs
it says so.

**The rules under it.** A fact has one owner. Others ask it, or hold a copy that may be stale. Causes go down, and observations go
up. A layer knows the one below it, and never the one above, nor who asks.

**A length of time** is a text with units, as `20ms`, `30s` or `1m30s`, in what is asked, in what is answered and in files. It is
ASCII, so a microsecond is `us`.

**An instant** is in RFC 3339 with its offset from UTC, and each layer gives it in UTC, with as many decimals of a second as it
has. So compare instants, and never their texts. What a BMC's clock shows has the offset that the BMC gives it.

**Spelling.** Members are in camelCase, and fixed words in lower case with dashes. No call has a second name, and an act has no
`at` of its own: `schedule/add` is the one way to have it done later.

**Words.** A *run* is one start of the program, until it ends. A *driver* is whoever calls the layer's operator API and has its
token. A *change* is one thing that happened, with a number. An act is `POST` to a noun and a verb, and its name is that path with
dashes for slashes.

In answers a word has one meaning wherever it is:

| Member | |
|---|---|
| `act`, `id`, `actId` | An act's name, the number that it was given in a schedule, and that number in a change |
| `reason` | A fixed word for why something was refused, failed or cannot be read |
| `cause` | A fixed word for what is behind that: why a node did not start, or one of the causes in the `why` of a link |
| `why` | A list, of all that keeps something from being as it should: a run valid, a link up |
| `error` | A text for people, which may be another in the next release |
| `at`, `due`, `now` | When it was, when it is to be, and the layer's time as it answered |

| | |
|---|---|
| What is true now | `status`, `clock`. The state of tyto's machine is `machine` |
| What it is made of | `site`, in parliament alone: what hangs on what, with the facts and the number of one moment |
| What hangs on what, along any way through it | `graphql`: a question in GraphQL, which only reads. tyto answers for its one machine, parliament for the site. The number of its moment is in `extensions` |
| What the BMCs' clocks show | `controller/clocks`. tyto gives a list. parliament gives `clocks`, each with its `enclosure` and how far it is `ahead`, beside its `now` |
| Can this be trusted | `status`: `runValidity` in tyto, and else `valid`, `why` and `standIns`, with `accept` |
| What changed since | `changes?after=`, answered with `changes`, `seq` and `whole`. In tyto it is `machine/changes`, with `more` |
| Do this | The act by itself: now |
| Do this at an instant | `schedule/add` with `act`, `body` and `at` or `after`. `schedule` and `schedule/clear` |
| Save and restore | `snapshot`, `restore` |
| Refused | `{"reason": "fixed-word"}` |
| What there is | `openapi.json` |

## What is in you

A layer names each thing that can be watched, and its state and its changes have the same names. They stay for the length of a
run, unless a driver moves the layer to something else.

*They differ:* tyto's names are the keys that roost has for a machine, as `host.power`, and the act `level` may bring others.
parliament's are those of the site file. A key of an enclosure's own goes through it unread, as the `enclosure` and `key` of an
event, and `operator/READ` asks the node for more.

## What is true now

One read gives the whole state, the layer's now, and the number of the last change that is in it. The state and the number are of
one moment, so reading on from that number misses nothing. It is the truth of the layer, whatever a view as Redfish shows of it.
What the layer cannot read it says it cannot read, and gives no value.

Each layer has one clock and dates everything by it. It never goes back within a run. It may be made faster or slower, or stand,
unless something in it cannot. The driver of a site sets its scale, and parliament that of its nodes.

*They differ:* parliament holds a copy of what is in its enclosures, which is about 0.1 s old. It has a shared fact up to `lead`
before its instant, so for that long the status is ahead of its `now`. tyto is never ahead. tyto's clock can jump by
`clock/advance`, and a site's cannot.

## What changed since

Changes are numbered upwards. A driver asks for what came after a number, and gets it in the order of the numbers, with the number
to go on from. Where any of it is no longer kept, or the number is past the last, the answer has `whole: false`, and the state is
to be read again. No change is left out in silence.

An act that changes nothing gets no number, and is not told: a feed is turned off that is off already. A restore leaves no gap.
What it changed is told like anything else, by numbers that go on.

A new run counts anew, and a number means nothing in another, whatever `whole` says. In parliament the status and the changes have
the `run`. In tyto the numbers begin anew with each `life` of the machine too.

*They differ:* parliament's changes are in the order in which it learnt of them, so `at` may go back, but never for one fact.
For a number past the last, both say `whole: false`, and `seq` is the last number in parliament and the one that was sent in
tyto. tyto takes `after` alone and answers at once, with as many whole instants as 4096 changes have room for. Its `more` says
that there are later ones, and `whole` is false too where the next instant alone has more than that. parliament and flightpath
take two more: `max`, how many to give, which is 1000 where it is left out and 10000 at most, and `wait`, how long to wait for a
change if there is none, up to `1m`. So ask those two again until an answer has none.

## Do this at an instant

An act names what it changes, and is done now or at one instant of the layer's clock. What is due while the clock stands waits. It
has one of three ends:

| End | How a driver tells | What is so then |
|---|---|---|
| Done | It is answered as done, or told so later | The state has it. A button was pressed, whatever came of that |
| Refused | A status in the 400s, or a word where it is told later | Nothing changed |
| Unknown | No answer, a status in the 500s, or `no-answer` or `missed` | It may have been done. Read the state |

The word of a refusal is fixed and never quotes what was sent. parliament, flightpath and cuckoo may give a text for people beside
it, `detail`, whose wording can change. The same mistake has the same word and the same status at every layer:

| Reason | Status | The mistake |
|---|---|---|
| `bad-body` | 400 | A body, a query or a value in them is not as the call takes it |
| `invalid` | 400 | There is nothing of that name |
| `no-act` | 400 | There is no such act, it is none that can wait, or a node that is to do it does not have it |
| `no-entry` | 400 | No act was given that number |
| `not-pending` | 409 | The act is under way, was done, failed or was taken back |
| `conflict` | 409 | What is there refuses, as a port with a plug that cannot make room |
| `not-snapshot` | 400 | The file is broken, or no snapshot |

A name that tyto has a list of has a word of its own there, as `no-controller`. These words tyto does not have:

| Reason | Why |
|---|---|
| `past` | tyto does an act at once whose instant has passed |
| `other-version`, `other-site`, `other-name`, `other-accounts`, `other-roost`, `other-networks`, `other-plant` | In tyto that is `not-snapshot`. The file is sound, and the word says what it wants: `other-version` is of a later release |
| `exists`, `no-file` | tyto gives a snapshot as an answer, and writes and reads no file. `no-file` is 404: none can be read at that path, or made |
| `other-run`, `site-holds`, `held-by-another`, `not-joined`, `not-exited`, `no-snapshot`, `not-restored`, `act-scheduled`, `half-restored`, `site-stands`, `networks-not-restored` | They are of a run that is accepted, and of what lies between a site and its nodes |
| `unknown-port` | It is of a flightpath beside the site that does not have the switch which a plug is moved to |
| `network-unknown`, `plant-unknown` | They are of a flightpath and an updraft beside the site that do not answer. Nothing was done |
| `scale-refused` | tyto says why its own clock cannot be moved, as `host-vm-clock`. A site has that word for each node that refuses, in `enclosures` |
| `network-down`, `not-ended`, `no-fault`, `no-manager`, `no-partition`, `no-switch`, `no-api`, `no-limit` | They say what a network is or has, and tyto has none |
| `no-read-token`, `read-token-refused` | They say why parliament has nothing from a node for a token that may only read |
| `graphql-off`, `bad-question`, `too-deep`, `too-much` | They are of a question in GraphQL, in tyto as in parliament. `graphql-off` is 404 |
| `no-route`, `no-method`, `too-large`, `not-written`, `no-answer`, `not-started`, `too-big`, `stopping`, `internal-error`, `broken-answer` | tyto answers those statuses without a body. `internal-error` is a fault of the program, and `broken-answer` one after the act was done. `too-large` is what was sent, and `too-big` what a node answered |

One word is another mistake in tyto: `too-late` is 400 there, for an act over 720 hours ahead, which parliament takes. In
parliament, flightpath and cuckoo it is 408, for a body that did not come within 30 s.

**A repeat** is safe where the act says what shall be so: a feed that is off, a cable that is out, a network or a node that has
started. `networks/start` and `enclosures/start` do nothing to one that is up, and none starts anew what runs. It is not where the
act adds or toggles, as a button does, nor for `networks/period`, which begins to measure anew each time. After an unknown end
read first.

**A later act** has a number from the answer of `schedule/add`. By that number the driver finds out how the act ended, or takes
it back before, by `schedule/clear`. An act with a wrong name or body is refused when it is added. To take back an act that was
done or taken back already is refused by another word than to take back one that never was.

*They differ:*

| | tyto | parliament |
|---|---|---|
| An instant that has passed | Done now | Refused, `past` |
| Two acts of one instant | In the order given | In no order. Give the second after the answer to the first |
| The end of a later act | Its entry in `schedule`: `fired` or `failed` | It stays in `schedule` until it is over, and leaves no entry. The changes have its number as `actId`: read them once it is gone. If there is none, it changed nothing |
| An instant far ahead | Refused over 720 hours, `too-late` | Taken |
| What can wait | Every act of the machine | The acts on facts, on networks and of the nodes |
| A node below refused the act | There is none below | 200, with `done` for each enclosure. If any of them does not have the act, it is 400 `no-act` for all, and none does it. For a shared fact there is a change, `refused` or `missed` |

What a layer holds itself it does not let be changed below it. parliament refuses such an act as `site-holds`, and names the call
to use. What one enclosure holds at another, as a server the reset of what sits in it, or a card the numbers of itself that its
server shows too, no call of the site changes: such an act is `held-by-another`, and `heldBy` names the one that holds
it. What is changed behind its back is put right, and told as `reasserted`.

### Which cable do I pull

There are three calls for it, and each is a fact of its own. None undoes another, so a link is up only where all of them are, and
each is ended by the call that made it.

| Call | Of whom | What is so then |
|---|---|---|
| `facts/path` | parliament, or flightpath by itself | The cable between two ends is out. Both ends lose their link. Take this one wherever the site or the network has the cable |
| `machine/cable` | tyto, or parliament's `operator/machine-cable` | The cable is out of one port of one machine, and nobody else hears of it. It is for a port that the site has no cable for: for any other parliament refuses it as `site-holds`, with the call to use |
| `port/down` | cuckoo | The card itself has its port down, though the cable is in. It is for a card that is broken, and no layer above is told |

To have a cable lose frames or be slow is `facts/link`, and to have the card do it `port/lose-frames` and `port/delay-frames`.

## Save and restore

A snapshot is the durable state of all that the layer owns, at one instant, or there is none. It holds secrets. A restore makes
that the state, in the same run or in another that serves the same thing. The clock goes on from where it is, and what was pending
in the state goes on with the time that it had left. The answer of parliament and of flightpath has the instant as `at`, and the
newest change then as `seq`. In parliament a later one is in the snapshot too if it is of `at` or before. A snapshot that is
broken, or of something else, is refused, and nothing changed.

*They differ:* acts that wait are in a snapshot of parliament and not in one of tyto. tyto says by `restore/check` whether it
would take a snapshot, and parliament asks all nodes that before it changes the first. A restore of a site may still reach only
some of its nodes, as where one ends just then. It is `half-restored` then, and takes nothing but another restore. What a snapshot
lacks is in the [guide of parliament](../guides/operator.md#snapshots) and in that of tyto.

**The next run**, however the last one ended, goes on from the facts of that in parliament and in flightpath, where it is given
the same `--dir`, and begins anew with `--fresh`. Why the last run was not valid goes on too, and `why` has what was lost until a
driver accepts it: `new-run` for what was simulated and began anew, `dropped` for acts that waited, and `cut-short` after a kill.
The changes tell of it, after one that says `resumed`.

## Can this be trusted

A layer says by itself, in fixed words, each reason for which a result of the run means less than it seems, and hides none to look
better. There are two kinds:

| Kind | tyto | parliament |
|---|---|---|
| Assumed of the real one, and no fault | `source`, `unvalidated`, `uncalibrated`, `divergences` | `standIns` |
| Went wrong in this run | `failures`, `scheduleFailed`, `solCharactersLost` | `why`, and `valid` is false |

What went wrong in a node is in parliament's verdict too, as [`node-failed`](../guides/operator.md#what-went-wrong-in-a-node) with
the enclosure.

parliament gives a verdict, and tyto a list that its reader judges. The driver may `accept` what is a matter of the state, by the
`run` and `seq` of the status that it read, so that nothing newer is accepted unseen. What went wrong with time, as `late`, stays
until the run ends or a restore replaces it. No layer accepts for itself. What a driver did on purpose is no reason against a run,
nor is an act of its own that was refused: it was told so.

## What a layer lacks

A layer that cannot do something says so when it is asked, by a fixed word or by not having the route, and never answers as if it
had been done. Its `openapi.json` has the calls that it has. A lack goes up: one node that cannot stand still makes a site that
cannot, and parliament says which one it was.

## flightpath

[flightpath](https://github.com/sineferro/flightpath) runs networks, in one of three ways:

- [Inside parliament](../guides/operator.md#networks-inside). Its networks are parliament's then: their phases, faults and
  failures are in the state, the changes, the acts and the snapshots above.
- [Beside parliament](../guides/flightpath-beside.md), as `flightpath serve --driven`. It is the same for a driver, but that the
  networks are `unknown` while nothing is heard of them, and then no snapshot can be taken.
- By itself, as `flightpath serve` or the command of one network. It is a layer then: it owns the cables and the power of its
  networks, and keeps this contract with the twelve tests [below](#how-it-is-held). [Its own
  page](https://github.com/sineferro/flightpath/blob/main/docs/reference/contract.md) has only what is its own, and points here
  for the rest. Its calls are parliament's too, with the same names, bodies and words, and a test here holds the two API
  documents together. A driver of cables, power and faults works with both.

A driver of both passes over members of an answer that it does not know. The API document says of each member that parliament
always sends and flightpath does not. These things they do differently:

| | parliament | flightpath by itself |
|---|---|---|
| A plug is moved to a port that is taken | The two are swapped, and that takes 2 s | Refused, `conflict` |
| A restore was only half done | It takes nothing but another restore | It goes on, and that can be accepted |
| A restore while a network is not up | It gets its faults once it is up | Refused, `network-down`, if the snapshot has faults of it |
| A snapshot of something else | `other-site` for another site file, and words of its own for another name, accounts, roost or networks | `other-site` for other networks or cables |
| The change `new-run` | Its `enclosure` is the one whose node is another | Its `key` is the network, as each begins anew |
| The change `refused` | A node would not do what the site told it, which is a doubt until the run ends | A later act on a cable or a feed came to nothing, which is no doubt |
| A network that failed | Starts again after the time that its file gives as `restart`, or by `networks/start` | Stays so until it is started |
| A network does not confirm an act | The act is done, and the network follows later | After 10 s the answer is `no-answer`, and the act may have been done |
| The scale of time | `clock/scale` | Is 1, and there is no such call |
| A parent that drives it | Of a [part of a site](../guides/parts.md) it is the site above, by calls that are for that alone, and `mode` is `driven`. Else there is none, and it is `free` | Sets the facts by `facts/set` and moves the time by `clock/line`, as `mode` `driven` says |
| A parent's snapshot | `snapshot` and `restore` name a file | Take the snapshot in the body too, and `restore/check` says whether they would |

## updraft

[updraft](https://github.com/sineferro/updraft) works out the power and the heat of a site, in one of three ways:

- [Inside parliament](../guides/power-and-heat.md). Its acts, its state and its part of a snapshot are parliament's then.
- [Beside parliament](../guides/updraft-beside.md), as `updraft serve --driven`. It is the same for a driver, but that
  `GET /v0/plant` has `unknown` while nothing is heard of it, and then no snapshot can be taken.
- By itself, as `updraft serve`. Its own pages say what it keeps of this contract.

## cuckoo

[cuckoo](https://github.com/sineferro/cuckoo) simulates one network card of a virtual machine. `cuckoo serve --listen unix:PATH`
gives the card an operator API, whose calls are below `/v0/`. It has the same grammar:

- `status` says what is so now, an act is `POST` to a noun and a verb, a refusal is a fixed word, and `openapi.json` has the
  calls.
- It has no changes, no acts at an instant, no clock, no verdict and no snapshot of its own. The card is a part of one machine,
  and QEMU saves the card with the machine.
- It has a status that the others do not: 422 `unsupported`, where the body is right and this card cannot do it.
- It is at a Unix socket, which only its user and root can open. So it asks for no token.

Parliament never calls it. tyto does, for a computer that has the card, over the sockets that the computer's settings name: it
tells the card its numbers (`card/identity`), and follows what the card would have of its own computer, with the files to start
that from (`computer/orders` and `computer/boot/`). Who wants to break a card asks the card itself: [its
guide](https://github.com/sineferro/cuckoo/blob/main/docs/guides/control.md) has the acts.

## No part of it

- **Views**: Redfish, IPMI and all else that a tool under test speaks. Vendors define them, and they may be stale or wrong, as
  real ones are.
- **What a layer does inside**, how it is started, its token, its files and its logs.

## How it is held

Parliament and flightpath each have these twelve tests under these names, as `TestDriven`, and they speak to the operator API as a
driver does. parliament's are in `internal/serve`, and they run on real nodes too. tyto's tests are its own, and none has these
names.

1. **`state and changes are one`** The changes after a state, laid over it, give the state as it is read again.
2. **`a lost change is told`** A number whose changes are not kept, or that is past the last, gives `whole: false`.
3. **`a new run is seen`** However the layer is started again, one answer tells a driver with an old number that it is another
   run.
4. **`a repeat changes nothing`** An act that asks for what is so is done, and no change is told.
5. **`at its instant`** Acts that wait, given in any order, are each done at their own instant and in the order of these.
6. **`refused is unchanged`** A wrong name, value or shape gets a fixed word that quotes nothing, and the state is as before.
7. **`a later act has an end`** By the number that it was given, a driver finds that a later act was done, or refused and why.
8. **`taken back or too late`** An act that is taken back is never done. One that was done is refused, and not as one that never
   was.
9. **`a snapshot is an instant`** After a restore, in this run or a new one, the state and the time left are as saved, now did not
   go back, and the changes tell of all of it.
10. **`a bad snapshot changes nothing`** One that is broken and one of something else are refused, and the state is as before.
11. **`what went wrong is told`** What nobody asked for is listed, in the layer or below it, and does not go away by itself where
    it cannot be made good.
12. **`a lack is said`** What the layer does not have is refused by a fixed word or is no route, and nothing changed.

## What is not kept yet

- A tyto that is given the same `--seed` again cannot be told from its last run. So give an attached node none.
- tyto does not say which members of `runValidity` went wrong, nor when. parliament knows the three above by name, and passes over
  any that is new.
- A snapshot of a site is a file on parliament's own computer. A driver elsewhere can neither fetch it nor give it.
- `powered` and `bmcOut` of an enclosure, and `failures` of a network that fails again for the same reason, are in the status
  and no change tells of them.
- What is drawn from a feed or a bus, and by whom, and why a link is down that stays so, are in the status and the `site`, and no
  change tells of them.
- Nothing follows from a feed or a bus from which more is drawn than it can give. It is told of as `over`, and that is all.
- No layer lets a driver mark an act, so that one given twice counts once.
