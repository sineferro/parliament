# Running a site

`parliament serve` starts the nodes of a [site file](../reference/site-file.md), keeps the shared facts true in them, and serves
an operator API. A tool under test talks to the nodes' own BMCs and never to this API.

```
parliament check site.yaml --roost ./roost
parliament serve site.yaml --tyto ./tyto --roost ./roost --accounts ./accounts
```

`parliament run site.yaml scenario.yaml` takes the options of `serve` but `--fresh` and those of [TLS](#with-tls), starts the
site, does the steps of a [scenario](scenarios.md) and stops every node that it started. Its exit code is 1 where a step fails,
and stderr says which and why. A signal before the last step is done ends it with 13, and `interrupted`.

`version`, or `--version`, prints the commit that the program was built from, after the tag of a release, and the releases of
flightpath and roost in it, and the format of the roost that it reads. A tyto for another format does not read the roost:
`check SITE --roost ROOST --tyto TYTO` and each start warn of that on stderr. One with another release of roost may still refuse,
or pass over, a key that is newer, which they mention there as `level=INFO`.

`check` prints the size of the site, or what is wrong with the file. It does not look for the files that `vm` names, as they may
be on another computer: without one, `serve` ends before it is ready. [`report`](fabric-report.md) prints what the site's networks
are worth, and [`routes`](routes-report.md) what the routes of a running fabric make of it.

`serve` prints one line of JSON on stdout once every node was read, or did not answer for the time of `--lost-after`, 5 s, of
which it warns on stderr:

```
parliament serve site.yaml --tyto ./tyto --roost ./roost --accounts ./accounts > ready
```

```
{"api":"http://127.0.0.1:39843","tokenFile":"/home/me/.cache/parliament/site/token","inventory":"/home/me/.cache/parliament/site/inventory"}
```

It runs until SIGINT, SIGTERM or SIGHUP and then stops every node that it started, each by SIGTERM and after 10 s by SIGKILL. A
second signal, a second or more after the first, ends parliament at once, as a SIGKILL would, and
[the next `serve`](#after-parliament-ended) takes it so. What parliament says of itself goes to stderr.

A node that is attached is neither started nor stopped. At every end that parliament lives to see it goes on, at the scale that it
had when it joined. One that parliament could not reach then is warned of on stderr. After a SIGKILL of parliament it keeps the
scale of the site, or stands where that did. With `--dir` the next `serve` still knows the scale that it had before,
if the node has not started again since, and sets that at its end.

[The exit codes](../reference/exit-codes.md) are those of tyto: 0 where it did what was asked, 2 where the command line or a file
is wrong, 4 where a file of tokens, a key or accounts is open to others, and 10 where a node did not start, the site ended by
itself, or its last state could not be written to `--dir`. [The command line](../reference/cli.md) has every command and option.

## Options of `serve`

| Option | Holds | Without it |
|---|---|---|
| `--tyto` | The tyto program | Refused, unless every enclosure is [attached](#nodes-that-run-already), here and in the next two |
| `--roost` | The roost that the nodes serve from. `tyto --version` names the release of roost whose files it reads, and it refuses a key that is newer | Refused |
| `--accounts` | The BMCs' accounts, a file as tyto's `--accounts` takes, closed to others as those with tokens | Refused |
| `--name` | The site's name. The nodes' serial numbers and addresses are drawn from it, so the same name gives the same ones | The site file's, without its ending. Two files of one name then need a `--name`: the second is refused |
| `--dir` | The run directory, of one site at a time, closed to others. `serve` [goes on](#after-parliament-ended) from what the last one left in it | `parliament/NAME` in the user's cache directory, and the site begins anew each time |
| `--fresh` | With `--dir`: begin the site anew, whatever the directory has of it | It goes on |
| `--prefix` | Each BMC gets an [address](#where-the-bmcs-are) of its own of this prefix, as `127.1.0.0/24`, in the order of the names | All are at 127.0.0.1, at free ports |
| `--address` | In place of `--prefix`: one address for every BMC, each at a port of its own | As above |
| `--port` | The port of Redfish: with `--prefix` that of each BMC, with `--address` that of the first | 8443 |
| `--ipmi-port` | The port of IPMI, which is over UDP, in the same way | That of `--port` |
| `--parallel` | How many nodes may be starting at once | The number of processors |
| `--restart` | Start a node again that ends by itself, or that did not start in place of one that hung, after 1 s and until it is up | It stays down until the API is asked |
| `--listen` | The operator API's address: `IP:PORT` of a loopback address, or `unix:/path`. With `--cert` it is `IP:PORT` of any address, or `:PORT` for all. A name, as `localhost`, is refused | `127.0.0.1:0`, a free port |
| `--cert`, `--key` | The certificate of the operator API and its key, for [TLS](#with-tls) | The API is plain HTTP |
| `--client-ca` | The CA that signs the clients' certificates | A client needs none |
| `--token-file` | The file of the API's token | `token` in the run directory |
| `--read-token-file` | The file of the tokens that [may only read](#tokens-that-may-only-read). `run` takes it too | The API takes none |
| `--from` | A [snapshot](#snapshots) of the site, for it to begin as that | It begins with every fact in order |
| `--graphql=false` | The API answers no [question in GraphQL](#questions-in-graphql), and holds nothing in memory for them. `run` takes it too | It answers them |
| `--simulators` | A YAML file of the [networks](#networks-inside) that run inside, and of what runs beside the site. `run` takes it too | None runs |
| `--insecure-files` | Take files of tokens, keys and accounts that others than their owner can read, and have the nodes take the accounts so. The run directory has to be closed all the same | They are refused with code 4 |
| `--attach-tokens` | The [operator tokens](#nodes-that-run-already) of the attached enclosures, and the logins of their BMCs | None can be attached |

An option that is given and empty, as by a variable that is not set, is refused with code 2, in every command.

A token is never an argument. Its file must be closed to the group and others, unless `--insecure-files` is given, and hold at
least 16 characters. The API's is made, with a new token, where it is not there. That of `--read-token-file` is not. Both are read
again at each request, so a new token counts at once and the old one ends. If a file is wrong, open to others or gone, the last
good tokens stay, and stderr says why, once.

**One parliament at a time has a run directory**, and takes it before it reads or writes anything there. One that finds nodes of
an earlier run in it waits up to 5 s for them to end, and is refused with code 2 where one still answers at its `ENCLOSURE.sock`:
it would start a second node beside each. See [what a kill leaves](#nodes-after-a-kill).

The run directory holds the nodes' secrets, so it is closed to others:

| File | |
|---|---|
| `inventory` | Where the BMCs are |
| `token` | The API's token, where `--token-file` names no other |
| `kept` | With `--dir`: the facts, and what else the next `serve` [goes on](#after-parliament-ended) from |
| `networks/NAME` | What a [network that runs inside](#networks-inside) keeps and writes |
| `networks-kept` | What those of `kept` had, while or after another run [began anew](#after-parliament-ended) |
| `site` | A link to the site file that the directory is of, where neither `--name` nor `--dir` was given |
| `ENCLOSURE.log` | What the node says of itself, and `ENCLOSURE.log.1` what it said before, each up to 1 MiB |
| `ENCLOSURE.json` | The node's own inventory |
| `ENCLOSURE.sock` | The node's operator API, while it runs |
| `NAME.snapshot` | A snapshot that a scenario took |

The inventory is a JSON list of every enclosure with its BMCs' addresses, login and password, as [its
schema](../reference/inventory.schema.json) has it. Tools read it, a scenario goes by it, and `flightpath nvlink --bmcs` takes it
as it is. Of an attached one it has what [the user told](#nodes-that-run-already), and says what nobody did.

`macs` of a BMC has the network cards that it shows, as tyto's own inventory gives them: the `role`, which is `host` for a card
of the machine and `bmc` for one of the BMC itself, the `path` of its EthernetInterface in Redfish, and the `mac` as Redfish
writes it, which may be in capitals. They are drawn from the site's name and the enclosure's, so they stay the same from run to
run. A card that is replaced has another address, which only the BMC tells.

### Nodes that run already

An enclosure with `attach` is a node that somebody else started, here or on another machine, as a rack in a pod of its own.
Where all are such, parliament starts nothing and `serve` needs neither `--tyto` nor `--roost` nor `--accounts`:

```
parliament serve racks.yaml --attach-tokens tokens
```

[examples/attached-racks](../../examples/attached-racks/racks.yaml) is a site of two such racks. In each pod these run, with its
own host name as the deployment and one token for all, `TYTO_ADMIN_TOKEN`:

```
tyto serve --roost ./roost --accounts ./accounts --platform shelf --deployment-id $HOSTNAME/shelf \
  --addr 0.0.0.0:10001 --admin-addr 0.0.0.0:20001
tyto serve --roost ./roost --accounts ./accounts --platform tray --deployment-id $HOSTNAME/tray --count 2 \
  --addr 0.0.0.0:10002 --admin-addr 0.0.0.0:20002
```

Parliament speaks plain HTTP to the operator API of a node, and so to none that has a certificate. Whoever can read what goes to
it has its token, so keep it on a network of its own.

**Where their BMCs are** a node does not say, so the site file does, beside `attach`:

```yaml
"{rack}-tray-{1..18}": {kind: tray, at: "{rack}/{11..28}", attach: "{pod}:{20001..20018}", bmc: {redfish: "{pod}:{10001..10018}"}}
```

A pod's DNS name, as `racks-0.racks`, outlives its address. Both `attach` and `bmc` are part of the site file, and a
[snapshot](#snapshots) is taken by no site with another. So write names there, and not addresses that change.

In the inventory and in `GET enclosures` such an enclosure has `attached: true`, and `unknown` is a list of what nobody told:

| `unknown` has | |
|---|---|
| `bmcs` | Where the BMC is. `bmcs` is empty then |
| `ipmi` | Where its IPMI is, or that it has none |
| `login` | Its login. `user` is empty then |
| `macs` | Its network cards, always |

A step of a [scenario](scenarios.md) that asks a BMC which nobody knows fails before the first step is done, `no-answer` too.

**Their tokens** are in the file of `--attach-tokens`, which has one of two forms. The first is the token of all and nothing else,
so it may be the Secret that the racks have too. The other is a YAML map:

```yaml
"*": a-token-for-all-others
"r1-tray-{1..18}": {token: a-token-for-these, user: admin, password: example-password-1}
```

A key is an enclosure, a [range](../reference/site-file.md#ranges) of them, or `"*"` for each that no other key names. No
enclosure is named twice, and names that the site does not have are passed over. A value is the token, or a map of the token and
the `user` and `password` of the BMCs, which are for the inventory and scenarios; another member is refused. Without them a
scenario asks a BMC with no login.

A map may have a `readToken` too, which is one of the node's that may only read, as its `TYTO_ADMIN_READ_TOKEN`. By that one
parliament reads from the node for [whoever may only read](#tokens-that-may-only-read). It is refused if it is a `token` in the
file as well.

```yaml
r2-shelf: {token: a-token-for-this, readToken: a-token-that-may-only-read}
```

The file has the mode 0600, or is root's and its group may read it. Kubernetes mounts a Secret like that for a pod with an
`fsGroup`, where its `defaultMode` is 0440. So parliament reads it where it is mounted, and sees it change, without being root.

White space at the end of a token is dropped, as many a Secret has a newline there. tyto drops it from its own too.

**A node that refuses its token**, by 401 or 403, is `token-refused` in the status and in `why`, and so is the value of its
`lost` event. stderr names it too. It is told of after three readings, where one that does not answer is
[`lost`](#when-a-run-is-valid) after the time of [`--lost-after`](#a-node-that-does-not-answer). While there is such a node the
file is read again each second, tokens and logins, and the node joins once its token is right. A file that is wrong by then
changes nothing, and stderr says so. At other times the file is not read, so a login that changes alone is for the next `serve`.
Only a `readToken` is looked up in it each time that it is used.

**A node may come back with another tyto.** Parliament reads what its API has as it joins, after it was `lost`, and as its
`new-run` is seen. So the acts of a newer one are there at once, and one without the acts that every site needs is `lost`.

### Where the BMCs are

Other machines reach the BMCs where `--prefix` or `--address` names addresses of this one:

- **`--prefix 10.0.5.20/24`** gives the first BMC 10.0.5.20, the next one 10.0.5.21, and so on, each at `--port` and
  `--ipmi-port`. Where the address is the prefix's first, as in `10.0.5.0/24`, it begins with the one after, which on many
  networks is the router's. The machine has to have them all beforehand, as by `ip address add 10.0.5.20/24 dev eth0` for each:
  parliament sets none. The broadcast address of an IPv4 network is left out. Of a prefix with one address or two, as a `/32` or
  a `/31`, each is given.
- **`--address 10.0.5.20 --port 10000`** gives the first BMC port 10000, the next one 10001, and so on, for Redfish over TCP and
  IPMI over UDP. With `--ipmi-port 20000` too, IPMI is at 20000, 20001 and so on instead. So a container or a pod with one
  address can hold a site, and what stands before it leads an address, or a name, to each port. 0.0.0.0 is refused, as the
  inventory is to say where a BMC is.

The order is that of the names, with attached enclosures left out, so another enclosure in the site may move those after it. The
inventory has what each one got.

### At 443 and 623

Most tools look for Redfish at port 443 and for IPMI at 623. Each BMC is there where it has an address of its own:

```
parliament serve site.yaml --tyto ./tyto --roost ./roost --accounts ./accounts --prefix 10.0.5.20/24 --port 443 --ipmi-port 623
```

With `--address` only one BMC could be, so there [a name](#a-name-for-each-bmc) for each leads from these ports to its own.

Linux keeps the ports below 1024 from an ordinary user. `sysctl net.ipv4.ip_unprivileged_port_start=443`, as root, opens those
from 443 up to all users. Each network namespace has its own, so a container or a pod can have it set for itself alone.
Without the ports open no node starts, and `serve` ends with the address and the system's reason:

```
parliament serve: fleet: tray-1 did not start: it exited before it was ready, with code 2: tyto serve: cannot listen on
  --addr, --admin-addr or --ipmi-addr: listen tcp 10.0.5.20:443: bind: permission denied
```

The reason is `cannot assign requested address` for an address that this machine does not have, and `address already in use`
where another program listens there.

### A name for each BMC

What stays the same for a BMC is its enclosure's name. A port of `--address` may move when the site file changes, so where a name
is to lead to a BMC, as behind a Service in Kubernetes, make the name from the enclosure's and look the ports up in the inventory.
This makes a Service for each, with IPMI where the BMC has it, for a site whose pod has the label `app: site`:

```
jq 'def port: capture(":(?<port>[0-9]+)$").port | tonumber;
  {apiVersion: "v1", kind: "List", items: [.[] | select(.attached | not) | .name as $name | .bmcs[] |
  {apiVersion: "v1", kind: "Service", metadata: {name: "bmc-\($name)"}, spec: {selector: {app: "site"}, ports: [
    {name: "redfish", port: 443, targetPort: (.redfish | port)},
    (.ipmi // empty | {name: "ipmi", port: 623, targetPort: port, protocol: "UDP"})]}}]}' \
  run/inventory | kubectl apply -f -
```

The names of a site have the characters that a DNS label has: lower-case letters, digits and inner hyphens. Two things differ. A
label has at most 63 characters, and a site's name has no such limit. And a Service's name begins with a letter in most clusters,
while a site's may begin with a digit. The `bmc-` before it sees to that, and leaves 59 characters for the enclosure's name.

### Who reaches them

**Whoever reaches a BMC can log in with its account**, and the simulated BMCs are no more than a lab's: keep them on a network of
that kind. The operator API stays on loopback or a socket, or has [TLS](#with-tls).

## The operator API

Plain HTTP, or [HTTPS](#with-tls), under `/v0`, in JSON, with `Authorization: Bearer TOKEN`. Every instant is site time, in RFC
3339 and UTC, and only what a BMC's clock shows is as the BMC has it. A length of time is a text such as `250ms`,
`90s` or `1h30m`, as it is in site files and scenarios. What is no such text or is out of range is refused as `bad-body`.

```
api=$(jq -r .api ready); token=$(cat "$(jq -r .tokenFile ready)")
curl -H "Authorization: Bearer $token" $api/v0/status
curl -H "Authorization: Bearer $token" $api/v0/facts/feed -d '{"feed": "whip-1", "on": false}'
curl -H "Authorization: Bearer $token" $api/v0/schedule/add \
  -d '{"act": "facts-feed", "body": {"feed": "whip-1", "on": true}, "after": "10s"}'
```

[The contract](../reference/contract.md) says in short what a driver of this API, and of tyto's, can rely on.

**[The reference](../reference/operator-api.json)** has every call: what it takes, what it answers, and the reasons that it may
refuse with. It is an OpenAPI document that is made from the code, so a client can be made from it. A running site gives its own
at `GET openapi.json`:

```
curl -H "Authorization: Bearer $token" $api/v0/openapi.json |
  jq -r '.paths | to_entries[] | .key as $path | .value | to_entries[] | "\(.key) \($path): \(.value.summary)"'
```

An act is `POST` to a noun and a verb, as `facts/feed`, and its body names what it is for. By itself it is done at once, and the
answer has the instant as `at`. An act that was asked for is carried through although the client goes away.

**`schedule/add` has an act done at an instant of site time**: `at`, or `after` a time. `act` is the act's name, which is its path
with dashes for slashes, and `body` is what it takes. The acts on shared facts, on networks and of the nodes can wait. The answer
is `id`, the number of the act, and `due`. `schedule` has all that wait or are under way. A wrong name, member or value is refused
here and not at the instant, and what is no such act is `no-act`. One that is nearer than the `lead` is done at once, and has a
number too.

**What became of an act that waited** the events say: those that it made have its number as `actId`, which are its `fact`, `late`,
`missed`, `refused`, `operator`, `network-fault` and `network-refused`. What follows from what a node then says of itself, as a
bus that falls with its shelf, has none. An act stays in `schedule` until it is over: until every node, or the network, has said
what it made of it. Its events are there by then. So read `schedule` until the act is gone, and the events after that: one that
made none changed nothing, as all was so already. Only which link it was, where [a node refuses one of
many](#when-a-node-refuses-a-link), may be told later. `schedule/clear` takes one back by its `id`, or `all` of them. It answers
409 `not-pending` where the act is under way, was done or was taken back before, and 400 `no-entry` where this run never gave the
number.

`run` is a text, another one each time that parliament starts, and the events are numbered from 1 in each. Whoever reads on and
finds another `run` than before has missed events, whatever the numbers say, and reads everything anew.

The newest events are kept, enough for all power in the site to go off and on four times. The site file gives how many: 12 for
each feed, bus and enclosure, 12 for the AC of each enclosure's node and for each machine key that its kind names in `powered`,
`load`, `delivers` and `share`, 12 for each feed of a machine whose feeds have sources of their own, and 36 for each link. It is
never fewer than 100000 nor more than 2000000. A kept event takes about 200 bytes, so a full log holds between 20 MB and 400 MB,
and the process may take three times that while the log fills.

**A `change` event is only of a key that the site goes by**: one that the kind of the enclosure names in `powered`, `load`,
`delivers` or `share`, or that of its feed, of a port with a link, of a leak detector, or of a number of a card that sits in a
server, at both. Who waits for another, as one for the health of a part, waits for ever.
`GET operator/machine-changes?enclosure=NAME&after=SEQ` has every key of a node.

An act that waits is done later than was asked where a change of the scale leaves less than the lead until its instant, or takes
longer than that. All nodes do it at the first instant that they can meet then. That is the instant of the fact, and the act is
not `late`.

Acts change the facts in the order of their instants. The nodes are told ahead of an instant, by the `lead` that the status gives,
so the status and the events have the change of a fact up to that long before its instant. What follows from what a node says of
itself, as a bus that falls with its shelf, has the instant of that. The other nodes do it together, about a `lead` after it was
read.

A refusal is `{"reason": "WORD"}`, with `enclosure` where one is the cause, and `enclosures` where more may be, by name
and with a word for each. The reference has what each word says. Without a token every answer is 401, with no body.

### Tokens that may only read

For a dashboard, a script that watches, or a person who is to see the site and change nothing, give tokens of their own in the
file of `--read-token-file`, one a line and 64 at most:

```
(umask 077; { echo "# the wall in the lab"; openssl rand -hex 24; } > readers)
parliament serve site.yaml --read-token-file readers ...
```

Blank lines and those that begin with `#` are passed over. None may be the API's own token, or be there twice. A line that is
added counts at once, and one that is taken out ends that token and no other. Write the new file beside the old one, closed to
the group and others too, and move it there with `mv`:

```
(umask 077; grep -v TOKEN readers > readers.new); mv readers.new readers
```

If the file is wrong, open to others or gone, the last good tokens stay, and stderr says why, once. So after you take one out see
that it gets 401. To end every such token leave the file empty.

Such a token takes the calls that only tell something: `openapi.json`, `status`, `site`, `graphql`, `clock`,
`controller/clocks`, `alarms`, `enclosures`, `changes`, `plant`, `GET operator/READ` and, of the acts, `operator/graphql`, which
asks the nodes [a question](#acts-of-the-nodes). Every other one is refused with 403 `read-only` before its body is read. So are
`schedule`, as an act that waits may have a password in its body, and `networks/period`, which begins to measure anew. In the
reference each call says by `x-read-only-token` whether it is for them.

What may be a secret is left out of an answer to such a token:

- the `seed` of a node, by which the tokens of its Redfish sessions can be worked out;
- the value of a machine key that is a setting, a staged setting, the address of an image or an alarm that somebody set, in
  `changes` and in `differs` of the status, where a kind of the site file goes by such a key;
- the `value` of the event `dropped`, which has the body of an act;
- the texts for people, which are `error` of an event and `error` and `trouble` of a network, as they may name the file of a key.
  The `reason` stays.

**From a node** such a token reads what the node itself tells one, as parliament asks it by a token of the node's that may only
read, and so are its questions by `operator/graphql`. Each node that parliament starts gets one, beside its other token and in
its environment. An attached one has it in [`--attach-tokens`](#nodes-that-run-already). Whatever the node
tells for such a token was asked by that one. The token that may do everything asks it only which calls it has, which is no
secret. The clocks of a node that parliament started come from its BMC, by parliament's login there. Where the node gives
nothing, the answer says why:

| Answer | |
|---|---|
| 403 `read-only` | The node does not tell that by such a token, as its `schedule` |
| 409 `no-read-token` | There is none for the node. It is attached, and the file names no `readToken` |
| 502 `read-token-refused` | The node does not take it, as one that has ended |

In `controller/clocks` the last two are the `reason` of an attached node, and in `operator/graphql` that of any enclosure.

### The structure of the site

`GET site` gives what the site is made of, by the keys of the [site file](../reference/site-file.md): `places`, `kinds`, `feeds`,
`buses`, `loops`, `enclosures`, `links` and `networks`. Every range and repeat is written out, the widths that the file leaves to
the roost are there, and a `need` or a `plane` that the file does not give is 1. Beside it are the shared facts, as `facts` of the
status has them, and `run`, `seq` and `now`.

So whoever has neither the site file nor the roost can ask what a feed is for. This is all that hangs on `whip-1` of
[the example rack](../../examples/rack/README.md), at once or through something else:

```
curl -s -H "Authorization: Bearer $token" $api/v0/site > site.json
jq -r '. as $site
  | def takers: . as $from
      | ($site.enclosures | to_entries[] | {key, value: .value.feeds}), ($site.buses | to_entries[])
      | select(.value.from // [] | index($from));
  def hangs: takers | ., (.key | hangs);
  "whip-1" | [hangs] | unique[] | "\(.key) needs \(.value.need) of \(.value.from | join(", "))"' site.json
```

```
busbar needs 1 of shelf-1, shelf-2
leaf-1 needs 1 of busbar
leaf-2 needs 1 of busbar
shelf-1 needs 1 of whip-1
spine-1 needs 1 of busbar
spine-2 needs 1 of busbar
sw-1 needs 1 of busbar
sw-2 needs 1 of busbar
tray-1 needs 1 of busbar
tray-2 needs 1 of busbar
tray-3 needs 1 of busbar
tray-4 needs 1 of busbar
```

The busbar needs one of its two shelves. So without `whip-1` it is `shelf-1` alone that goes dark, and with both feeds off it is
all.

**The facts and `seq` are of one moment.** Whoever takes the site once and then reads `changes?after=` with that number has every
event since. Within a `run` the structure stays as it is, and what an act changes is in the facts alone. If a plug was moved, its
link has the port of the site file as `b`, and the one that the plug is in as `to` in the facts. These facts change without an
event, so whoever wants them reads them again:

- `drawn` and `unread` of a feed or a bus, and `shares` of a bus. That more is drawn than it can give is an event.
- `why` of a link that stays down, as one that is out and whose end then loses its power too.

Some things to know:

- An enclosure whose machine has [several feeds](../reference/site-file.md#a-machine-with-several-feeds), each with a source of
  its own, has these as `by` in its `feeds`, and which of them have power as `feeds` in its facts. In GraphQL that is `inlets`.
- What nobody told is left out, and is not zero: a feed without `capacity` has none that is stated, and an enclosure without
  `feeds` always has AC.
- The ports are those of the `kinds`, as all enclosures of a kind have the same. The platform and the bundle are there too, the
  bundle where the site file names it.
- An enclosure with `in` has no `place`: it is where that one is.
- A place that [the roost lays out](../reference/site-file.md#places-that-the-roost-lays-out) has its `layout`, or its `row` and
  `number` in the hall that it is `in`. What is there has its `slot`, with the `unit` that the roost has for it. The sizes and the
  aisles are not here: `roost layout --json` prints them.
- A loop has as `serves` all enclosures on it, those at its `manifolds` too. Its `doors` are the places whose rack has a cooled
  door on it.
- `rail` is a text, as it may be `none`.
- `attached` says that somebody else started a node, and `vm` that its host is a virtual machine. No address, file, login or token
  is in the answer. `GET enclosures` has where the BMCs are.
- What a kind says of the machine keys of its nodes, as `powered` or `load`, is not there: it is between parliament and the nodes.

### Questions in GraphQL

`POST graphql`, or `GET graphql?query=...`, answers a question about the structure of the site and the shared facts, in
[GraphQL](https://graphql.org/learn/). It is for whoever wants to follow what hangs on what, and to get just that. [The
schema](../reference/schema.graphql) has everything that can be asked. A client can read it from a running site too, by
the questions that GraphQL has for that, but for `description` of `__Schema` and `isOneOf` of `__Type`, which parliament
does not know.

This asks what `whip-1` of [the example rack](../../examples/rack/README.md) is for, and which InfiniBand cables hang on that:

```
cat > question.graphql <<'END'
{
  feed(name: "whip-1") {
    on
    powers {
      name
      delivers {
        name
        up
        from { name fedBy { __typename ... on Feed { name on } } }
        powers { name kind links(network: "ib") { path up } }
      }
    }
  }
}
END
jq -Rs '{query: .}' question.graphql |
  curl -s -H "Authorization: Bearer $token" $api/v0/graphql -d @- > answer.json
jq -c '.data.feed | {on}, (.powers[] | .name, (.delivers[] | {name, up}, .from[], .powers[]))' answer.json
```

```
{"on":true}
"shelf-1"
{"name":"busbar","up":true}
{"name":"shelf-1","fedBy":[{"__typename":"Feed","name":"whip-1","on":true}]}
{"name":"shelf-2","fedBy":[{"__typename":"Feed","name":"whip-2","on":true}]}
{"name":"leaf-1","kind":"ibswitch","links":[{"path":"hca0-cable-1","up":true},{"path":"hca0-cable-2","up":true},{"path":"hca0-cable-3","up":true},{"path":"hca0-cable-4","up":true},{"path":"uplink-1-1","up":true},{"path":"uplink-1-2","up":true}]}
{"name":"leaf-2","kind":"ibswitch","links":[{"path":"hca1-cable-1","up":true},{"path":"hca1-cable-2","up":true},{"path":"hca1-cable-3","up":true},{"path":"hca1-cable-4","up":true},{"path":"uplink-2-1","up":true},{"path":"uplink-2-2","up":true}]}
{"name":"spine-1","kind":"ibswitch","links":[{"path":"uplink-1-1","up":true},{"path":"uplink-2-1","up":true}]}
{"name":"spine-2","kind":"ibswitch","links":[{"path":"uplink-1-2","up":true},{"path":"uplink-2-2","up":true}]}
{"name":"sw-1","kind":"switch","links":[]}
{"name":"sw-2","kind":"switch","links":[]}
{"name":"tray-1","kind":"tray","links":[{"path":"hca0-cable-1","up":true},{"path":"hca1-cable-1","up":true}]}
{"name":"tray-2","kind":"tray","links":[{"path":"hca0-cable-2","up":true},{"path":"hca1-cable-2","up":true}]}
{"name":"tray-3","kind":"tray","links":[{"path":"hca0-cable-3","up":true},{"path":"hca1-cable-3","up":true}]}
{"name":"tray-4","kind":"tray","links":[{"path":"hca0-cable-4","up":true},{"path":"hca1-cable-4","up":true}]}
```

So `whip-1` feeds `shelf-1`, which delivers to `busbar`, and so does `shelf-2`, which is on `whip-2`. The switches of NVLink have
no cable of `ib`. After `facts/feed` has turned `whip-1` off, the same question says that the feed is off, and that all else stays
up by the other shelf:

```
{"on":false}
"shelf-1"
{"name":"busbar","up":true}
{"name":"shelf-1","fedBy":[{"__typename":"Feed","name":"whip-1","on":false}]}
{"name":"shelf-2","fedBy":[{"__typename":"Feed","name":"whip-2","on":true}]}
{"name":"leaf-1","kind":"ibswitch","links":[{"path":"hca0-cable-1","up":true},{"path":"hca0-cable-2","up":true},{"path":"hca0-cable-3","up":true},{"path":"hca0-cable-4","up":true},{"path":"uplink-1-1","up":true},{"path":"uplink-1-2","up":true}]}
...
```

It says what hangs on what and how it is now. It does not say what would happen if something else failed.

**An answer** has the `data` that was asked for, and beside it what GraphQL calls `extensions`: `run`, `seq` and `now`, as
`GET site` has them.

```
jq -c .extensions answer.json
```

```
{"run":"H5YV5MGRPK3HQHEGRDBTSRVKTR","now":"2026-12-27T02:05:40.981209878Z","seq":43}
```

- All of an answer is of one moment, that of `seq`. The BMCs alone are those of now.
- Answers with another `seq` are of other moments. Two with the same one can still differ in what no event tells of: `drawn`,
  `shares` and `unread`, which follow what the machines draw.
- What a question gives is what `GET site` and the status give, under the same names. What nobody told is null.
- Every way through the site can be gone from both ends: `powers` and `fedBy`, `from` and `delivers`, `in` and `holds`.
- The `ends` of a link are the ports that its plugs are in now, and so are the `links` of an enclosure. `b` stays the port of the
  site file.
- The password of a BMC is in the inventory alone, and what is inside a machine is its node's: `operator/READ` asks that.
- Nothing can be changed by a question. An act is a call of its own, and `changes` tells what changed since.

**Clients of GraphQL** can be used as they are. Of the members of a body, `query`, `operationName` and `variables` are what
GraphQL has them for, `extensions` is taken and nothing is done with it, and any other is refused, as in every call. A client
that accepts `application/graphql-response+json`, and does not prefer `application/json`, is answered with that type.

**A refusal** has `errors`, as GraphQL has them, each with a `message` for people. Beside them is `reason`, the fixed word that
every refusal of this API has. It is an addition to the form of GraphQL. The status is not 200, whatever type is accepted.

**A question that asks for too much gets no part of an answer.** These are the reasons that no other call has:

| Reason | |
|---|---|
| `too-deep` | It has fields within fields for more than 16 levels |
| `too-much` | It visits more than 30000 parts of the site, has more than 1000 fields once its fragments are written out, has more than 16 operations and fragments, an answer of more than 8 MiB, or so many variables, spreads and lists that it would take long to check. A part counts each time that the question comes by it, so one that goes round over the cables grows fast. Each name in `unread` counts too, and each cable that `links(network:)` leaves out. With 16 colons or more, as of fields with other names, or with very long names, a visit counts for more than one |
| `bad-question` | It is no GraphQL, or asks for what the schema does not have. `errors` says where and how |
| `graphql-off` | Parliament was started with `--graphql=false` |

`--graphql=false` is for a site that has no memory to spare: what is held for the questions is some 0.4 MiB for
the example rack, and 1.4 MiB for a site of 1200 enclosures and 2800 links.

### Acts of the nodes

What goes wrong inside a machine is an act of tyto's operator API, and parliament hands those on, so whoever tests a tool needs no
way to the nodes. `POST operator/ACT` gives one to one or more enclosures, by its operation id and with its body as tyto has them.
`GET operator/READ` reads from one. Whatever act or read the site's tyto has can be asked for, one that is newer than parliament
too.

**An update that hangs, and one that is refused.** The first one stops as it is applied, until `update-stall-clear` lets it go on.
Both need a platform that takes updates, as [the tray of a lab](lab-trays.md) does. One that takes none, as those of the examples,
refuses them as `no-phases` and `no-updates`:

```
curl -H "Authorization: Bearer $token" $api/v0/operator/update-stall -d '{"enclosures": ["tray-1"], "body": {"phase": "apply"}}'
curl -H "Authorization: Bearer $token" $api/v0/operator/update-refuse \
  -d '{"enclosures": ["tray-2", "tray-3"], "body": {"form": "bad-image"}}'
curl -H "Authorization: Bearer $token" "$api/v0/operator/updates?enclosure=tray-1"
```

**Another firmware behind the tool's back**, in ten minutes and on two trays at one instant:

```
curl -H "Authorization: Bearer $token" $api/v0/schedule/add -d '{"act": "operator-machine-firmware", "after": "10m",
  "body": {"enclosures": ["tray-1", "tray-2"],
    "body": {"component": "bmc", "firmware": "image", "slot": "active", "version": "9.9"}}}'
```

**Other numbers for the hardware that is in**, as a serial number or a MAC address. `machine-identity-read` lists what can be
changed, and `machine-identity` changes what its body names, all of it or nothing. Faults, power and firmware stay, unlike with
`machine-replace`, which puts another part in. What the read gives can be edited and given back:

```
curl -H "Authorization: Bearer $token" "$api/v0/operator/machine-identity-read?enclosure=tray-1"
curl -H "Authorization: Bearer $token" $api/v0/operator/machine-identity \
  -d '{"enclosures": ["tray-1"], "body": {"parts": {"nic1": {"serial": "NIC-0007", "mac.P1": "02:00:5E:00:40:01"}}}}'
```

**The numbers of now as those of the start**, once they are set up. Until the first boot of a computer of the node they are that
by themselves, and after it, or after another baseline, the act is refused as `baseline-frozen` unless its body is
`{"again": true}`. Each node has a baseline of its own, a card and the server that it sits in too:

```
curl -H "Authorization: Bearer $token" $api/v0/operator/machine-baseline -d '{"enclosures": ["tray-1", "tray-2"]}'
```

**A question to the nodes** in tyto's GraphQL, about what a machine is made of, its state and how it is shown. It is not the
[question about the site](#questions-in-graphql), which no node is asked. For a token that may only read it leaves no event:

```
curl -H "Authorization: Bearer $token" $api/v0/operator/graphql \
  -d '{"enclosures": ["tray-1", "tray-2"], "body": {"query": "{machine {computers {computer state {key value}}}}"}}'
```

**A BMC that is out**, by `machine-remove` with the component that is the BMC, answers nobody. Its node is there all the same:
it stays `joined`, its computers run on, and the acts and reads of this section work, as they do not go by the BMC. Only an act
on the BMC itself is refused as `absent`, as `controller-reset` or `surface-set`. The status has `bmcOut` for its enclosure, and
among [the BMCs' clocks](#the-bmcs-clocks) it is `absent`. `machine-reseat` puts it back in, and `bmcOut` is gone. A restore has
it as the snapshot had. No event says either, but for the `operator` of the act.

The roost says which component is the BMC. Without `--roost`, or for a platform that it does not have, `bmcOut` is of the
component `bmc`, and is not there where the BMC has another name.

**A boot that hangs, and what the tool asked the BMC meanwhile**:

```
curl -H "Authorization: Bearer $token" $api/v0/operator/machine-host-fault \
  -d '{"enclosures": ["tray-1"], "body": {"computer": "host", "fault": "post-hang", "state": "MemoryInitializationStarted"}}'
curl -H "Authorization: Bearer $token" "$api/v0/operator/redfish-requests?enclosure=tray-1"
```

The answer has what became of it at each enclosure. One may refuse what another does:

```
{"at":"2030-01-01T00:00:09Z","enclosures":{"tray-2":{"done":true,"at":"2030-01-01T00:00:09Z","answer":{"id":1}},
  "tray-3":{"done":false,"at":"2030-01-01T00:00:09Z","status":400,"reason":"invalid"}}}
```

| `reason` | |
|---|---|
| `not-joined` | The enclosure's node is not there |
| `no-answer` | It did not answer. The act may have been done |
| Any other | The node's own, with the `status` that it answered |

- **An act that a node's tyto does not have** is refused as 400 `no-act`, now and in a schedule. `enclosures` has the nodes that
  lack it, and none of the others does it either.
- **At one instant**: all enclosures do it at the same instant of site time, the soonest that the `lead` allows, or that of the
  schedule. Acts of one instant have no order among them, so give the next one after the answer to the first.
- **An act that answers with something**, as the `id` of `update-stall`, is done at once instead, at all enclosures side by side.
  In a schedule it is done at its instant, and its answer is lost: `updates` and the other reads have the `id`.
- **In a schedule** its name is `operator-` with the operation id, as `operator-machine-button`, and its body is that of `POST
  operator/ACT`. The answer has no `enclosures`: read the events. What a node says of the body shows only at the instant.
- **The events** have an `operator` for each enclosure. Its key is the act, and its value the `reason`, or empty where it was
  done. `actId` is the `id` of one that waited.
- **The run stays `valid`**, as somebody wanted it so, also where a node refuses the act. What was done to a node lasts until its
  node ends: another run of it begins without, which its `back` event says by `new-run`, and `why` too where nobody asked for that
  run. A [restore](#snapshots) has all that tyto's own snapshots have, which armed faults are not among.
- **What was done stays done.** A tray that was turned off by its button stays off, and what hangs on it follows. A part that was
  taken out, or sits badly, stays so. Its link is told what the site has for it once it is back.
- **A read** has the node's answer as it is, up to 16 MiB. A refusal is the node's, with its status, or 409 `not-joined`, 404
  `no-route` where its tyto has no such read, or 502 with `no-answer` or `too-big`. Its instants are the node's. One for a token
  that [may only read](#tokens-that-may-only-read) can be refused in two more ways.
- **`level`** moves a node to another bundle, and begins another life of it, with its sessions gone. tyto has it only for a node
  without a deployment id. So it works for one that is [attached](#nodes-that-run-already) and was started without
  `--deployment-id`, and is `no-act` for each that parliament starts, as these have one. The run stays valid, and `bundle` in the
  site file is what the node began with. A node with a deployment id whose firmware changes stays at its bundle: Redfish shows the
  version where the platform binds it to the part, and else that of the bundle.

#### What the site does itself

What the site holds as a fact, and a node's clock, schedule and snapshots, are no node's to change alone. Such an act is refused
at every enclosure as `site-holds`, and `enclosures` has the call to use:

```
{"reason":"site-holds","enclosures":{"tray-1":"facts/enclosure"}}
```

| Act | In its place |
|---|---|
| `machine-ac-loss` and `machine-ac-restore` of a feed that the kind has, and `machine-ac-cycle` there | `facts/enclosure`. `facts/feed` and `facts/bus` for more than one enclosure, or for one feed of a machine with several |
| `machine-link`, `machine-links` and `machine-cable` of a port with a cable | `facts/path` |
| The same of a port of the kind without a cable | `facts/link`, which moves one there |
| `machine-condition` of a leak detector of the site | `facts/leak` |
| `machine-condition` of one of the kind's `flows` | `facts/loop` |
| `machine-input` and `machine-inputs` of a signal that the site gives, as the kind's `share` or what the [plant](power-and-heat.md) tells a machine | `operator/machine-hold`, which holds the signal at a value whatever the site gives it |
| `clock-advance`, `clock-scale` | `clock/scale`. Site time cannot jump |
| `schedule-add` | `schedule/add` |
| `schedule-clear` | `schedule/clear` |
| `restore`, and all of `snapshot` | `restore` and `snapshot`. The read is refused too, as it has the node's secrets |

**To pull an enclosure** by `facts/enclosure` its kind has to name its `feed`, or have it from the roost, and so do the kinds of
all that sits in it. Else nothing could tell a node that its AC is gone, and the act is refused as `no-feed`.

What an enclosure holds at one that [sits in it](../reference/site-file.md#an-enclosure-in-another) is no fact that a call sets.
So `machine-choose` of the choice that the kind has as `perst` is refused as `held-by-another`, and `heldBy` has the enclosure
that holds it. It changes with the power of that one, as by the button of its host:

```
{"reason":"held-by-another","heldBy":{"dpu-1":"server-1"}}
```

The part of a server that such an enclosure [is](../reference/site-file.md#the-card-in-a-slot) is held the other way round:
`machine-replace` of it at the server is `held-by-another`, by the card, with a serial number in its body or without. Give the act
to the card, and the server follows:

```
curl -H "Authorization: Bearer $token" $api/v0/operator/machine-replace \
  -d '{"enclosures": ["dpu-1"], "body": {"component": "board", "serial": "CARD-0002"}}'
```

So are the numbers of that part. A `machine-identity` at the server is `held-by-another` where it would change one that the card
says, by the part or by the path of a resource that shows it, and then changes no other number either. A number that it gives as
it is does no harm, so what `machine-identity-read` gave can be given back whole. The MAC addresses and GUIDs of a part move
together, so the card holds all of them if it says one. At the card the act is done, and the server's node is given the same as a
change of numbers: a fault that it has of the part stays. So both BMCs show the new numbers. What the server's own system reads
from the device is [a matter of its slot](../reference/site-file.md#the-card-in-a-slot). Which path shows which number the
server's node says. One that it does not say is not refused, and is put right.

As long as `perst` is `unknown`, or the card has shown no serial number, nobody holds it, and the act is done. What the node then
has is put right once that is known.

All else is allowed, as the loss of a feed that the site does not have. An act that is newer than parliament may change what the
site holds all the same: that is put right, and is `reasserted`.

### When a node refuses a link

All links of a node that one act of the site changes go to it in one request, of up to 256 links, and change at one instant. A
node takes such a request whole or not at all. Where it refuses one at the instant there is a `refused` event with the key
`machine-links`, and none of that request's links has changed. Parliament then tells the node the same links in halves until it
knows which it is. The others are set within a second or so, late, and the one has a `refused` event under its own key. Where a
node refuses many it takes longer, as parliament goes on reading the node meanwhile. A refused link is asked for again only when a
later act of the site changes that link, and from then on by a request of its own, so that it holds up no other.

A part that somebody took out right before the instant is no refusal and has no event, but it makes the others late in the same
way.

### The cable of a link

`POST facts/path` pulls cables and puts them back. `POST facts/link` does what else goes wrong with one, by the name of the link,
which is its `a` end:

```
curl -H "Authorization: Bearer $token" $api/v0/facts/link -d '{"link": "node-1/host.cable.Eth0", "to": "leaf-1/swp7"}'
curl -H "Authorization: Bearer $token" $api/v0/facts/link -d '{"link": "node-1/host.cable.Eth0", "loss": 0.01}'
curl -H "Authorization: Bearer $token" $api/v0/schedule/add \
  -d '{"act": "facts-link", "body": {"link": "node-1/host.cable.Eth0", "delay": "5ms"}, "after": "1m"}'
```

The link under `/facts/links` in the status, and each `fact` event of it, whose key is `link/` and the name, have the whole state:

| Member | | Left out where |
|---|---|---|
| `to` | The port that the plug of `b` is in, or is on its way to | It is `b` |
| `loss` | The part of the frames that is lost, each way | None is |
| `delay` | How long a frame takes, each way | It takes no time |

`a`, `b` and the link's place in the list never change. `up` in the status is the `value` of the event, as `up` or `down`.
**Parliament moves no frame**: it holds loss and delay and tells of them, and whatever carries the frames of the site makes them
so. A `loss` of 0 and a `delay` of `0s` end it.

**A move is out, two seconds of site time, and in.** The link goes down with `moving` among what `why` gives, and comes up at the
other port. A move to the port that the plug is in already is none.

- A port that has a plug gives it up: the two change places, both out for the same two seconds. The plug of an `a` end never
  moves, so its port is refused as 409 `conflict`. A port of another width than `b` is refused as `bad-body`. The cable keeps a
  `width` of its own. The port may be any that the `ports` of its kind has, but for [spares of a
  flightpath](flightpath-beside.md#set-it-up) beside the site, which are refused as 409 `unknown-port`.
- The link then goes by the power of the enclosure that its plug is in, and no more by that of `b`. The port that was left has no
  link.
- The end of a move is no act of its own, so `schedule` does not have it and `schedule/clear` leaves it. The events of the link
  coming up have a number all the same. The plug can be moved again.

What else happens meanwhile holds too:

| While a plug is out | |
|---|---|
| Its path is pulled | The plug goes in at its time. The link is up at the new port once the path is back too. The path is the cable's and moves with it |
| An end loses its power, or its node is gone | The same: the link is up once the plug is in and both ends have power |
| It is moved again | It goes to the newer port, two seconds after the newer move. A plug that made room for it goes on to where that sent it |
| Another plug is moved to the port that it is on its way to | They change places: it goes to the port that the other one leaves, two seconds after that move |
| `loss` or `delay` is set | It is the cable's and stays with it |
| The site is paused, or goes at another scale | The two seconds are the site's |
| A snapshot is taken | It has the plug out, and the rest of the two seconds |

A port that is [a network card](../reference/site-file.md#kinds) of a node's computer has its carrier from its link. Where the
cable is out, or leads to no port, the node is told by `machine-cable`: its `host.cable.` key changes to `cable-out`, and to
`cable-in` once it is back. Where an end of the link has no power the cable is in, and the node is told by `machine-links` that
the link is down: its `host.link-down.` key is there for as long. Both are told at the instant of the fact. A guest sees its
carrier go, and Redfish shows the interface's `LinkStatus` as `LinkDown` where it shows one. What somebody else puts back is told
again, as `reasserted`.

### With TLS

`--cert` and `--key` are the certificate of the operator API and its key. The API may listen at any address then, and speaks TLS
alone. With `--client-ca` a client needs a certificate too, which one of those in that file has signed. Any that they signed is
taken: who the client is by it is not looked at. All three are PEM, and every request needs the token as before. One that is
missing, broken, expired or not valid yet ends `serve` at the start with an error that names it, and so does a key that others
than its owner may read, as a file of tokens does.

```
parliament serve site.yaml --tyto ./tyto --roost ./roost --accounts ./accounts --listen 0.0.0.0:7443 --cert tls.crt --key tls.key
curl --cacert ca.crt -H "Authorization: Bearer $token" https://site.example:7443/v0/status
```

`api` of the line on stdout begins with `https://` then. After that it has the address that parliament listens at, so a client
puts a name or address from the certificate's `subjectAltName` in its place.

The files are read again for each connection, so a certificate that is renewed in its place, as in a mounted Secret of Kubernetes,
is used from the next one on. While one of the files is missing, broken, expired or not valid yet, all three stay as they last
were good, and stderr says why once.

A client that cannot agree on TLS, as one whose certificate has expired, is named on stderr with the reason, once while no other
comes. One that only opens a connection, as a probe does, is not.

In Kubernetes a `tcpSocket` probe says that parliament runs, and needs no token. An `httpGet` probe fails, as without a token
every answer is 401. The port is open before the nodes are up: a request from that time waits until they are.

### A node that does not start

`POST enclosures/start` starts a node that has ended, and answers once it is up and was read. One that is `lost`, as it hangs, is
ended before that: by SIGTERM and after 10 s by SIGKILL. For a node that runs and answers there is nothing to do, so a repeat does
no harm, and nothing starts one anew that is well. A node that is attached is not parliament's to start: where it does not answer,
that is refused as 409 `not-exited`. Where the node does not come up the answer is 502 `not-started` with a word as `cause`, and
stderr has the whole of it.

| `cause` | |
|---|---|
| `address-in-use` | Another program listens on `address`, as `tcp 10.0.5.20:443` |
| `address-not-here` | This machine does not have the `address` |
| `not-permitted` | The user may not listen on the `address` |
| `cannot-listen` | Nothing can listen on the `address`, for another reason |
| `cannot-run` | The tyto program is not there, or cannot be run |
| `exited` | It ended before it was up, as a tyto before v0.11.0 does. Its log says why |
| `not-ready` | It was not up within 2 minutes |
| `no-record` | It is up and left no address and login |

There is no `cause` for anything else.

### Networks inside

[flightpath](https://github.com/sineferro/flightpath) makes networks of the site's cables. Parliament runs them in its own
process, as this section says, or uses [a flightpath beside it](flightpath-beside.md). All else here is the same for both.
`--simulators FILE` says which, and [the reference](../reference/simulators-file.md) has all its keys but those of each kind:

```yaml
apiVersion: parliament/v0
kind: Simulators
networks:
  lan:
    ethernet:
      taps: ["tray-%n/host.cable.1=port%n"]
  ib:
    infiniband:
      ibsim: ibsim/ibsim
      umad2sim: ibsim/libumad2sim.so
      opensm: opensm
      ufm: {listen: "127.0.0.1:9443", tokenFile: ufm-token}
  nvl:
    nvlink:
      nmxc: {listen: "127.0.0.1:9370"}
```

**Each is a network of the site file, by its name.** It has the technology, the ports and the cables that the site has for it,
so two fabrics of one kind run beside each other, and nothing of that is told here. InfiniBand runs as `EDR`, `HDR` or `NDR`.
The ports of a kind that `joins` are its switch's, and in InfiniBand each has a `number`, or a name that ends in one. A cable
that is moved to a port of another network, or of a switch without any cable of its own, leads nowhere. Within its own network
Ethernet follows it, and InfiniBand and NVLink do not: the status then has the link up at the new port, and in the network it is
down until the plug is back. A cable of which the site file has only one end in a network is in none, also once its plug is
moved to a port of that network. `parliament check SITE --simulators FILE` holds the one file to the other without running them.

The keys mean what the options of the command `flightpath` mean, with the same defaults. It has none for `gpuPort` and
`gpuProcessor`, regular expressions that say which GPU a port is of, or a Processor in Redfish, by their one group. The
documents on [Ethernet](https://github.com/sineferro/flightpath/blob/main/docs/guides/ethernet.md), InfiniBand and NVLink say
more of each kind.

| Kind | Needed | May be there |
|---|---|---|
| `ethernet` | Nothing: each host's port then has a pair of sockets, `networks/NAME/sockets/HOST-PORT.sw` and `.vm` in `--dir` | `taps`, `sockets`, `udp` and `remote`, each a list. `remote` goes with `remoteListen`, a UDP address. `uplink`, `seed` |
| `infiniband` | `ibsim`, `umad2sim` and `opensm` | `manager`, the port that OpenSM runs at, which is else the first adapter's with a cable, `routingEngine`, `qos`, `routes`, `saquery`, `data` for [cards that send data](#cards-that-send-data) with `listen`, `ports` and [`limits`](#limits-of-cables), and `ufm` with `tokenFile`, `listen`, `cert`, `key` and `version` |
| `nvlink` | Nothing | `primary`, the switch that the NMX controller is on, which is else the first that a GPU has a cable to, `nmxc` with `listen`, `cert`, `key` and `clientCA`, `gpuPort`, `gpuProcessor`, `multicastGroups` |

`restart`, beside `networks`, is how much site time passes before a network that failed starts again. It is 5 s, and `0s` is for
never. A relative path is of the file's own directory, and a program without a `/` is looked for in `PATH`. The file of a token or
a key has to be closed to others, as those of [the options](#options-of-serve). InfiniBand needs Linux, and ibsim and OpenSM of
your own. Parliament makes no taps, as that takes a right that it does not have: make them before, for its user.

**Name a port where power is switched.** A port that is left to the system, as those of `nmxc` and `ufm` without `listen`, can be
lost to another program before the network starts and while its enclosure has no power, so give one outside of the
[system's own range](https://github.com/sineferro/flightpath/blob/main/docs/guides/nvlink.md#what-it-serves), as `127.0.0.1:9370`.

A file that is not right, or an address that is taken, ends `serve` before it is ready. **What goes wrong later is the network's
alone**: a tap that is not there or an ibsim that dies has it `failed`, and the site and the other networks go on. Once you have
put it right, start it without waiting:

```
curl -H "Authorization: Bearer $token" $api/v0/networks/start -d '{"network": "lan"}'
```

That is answered with 204 once the network is up, which it may be already, and with 502 `not-started` if it failed again. For a
moment after a network has failed it can be 409 `not-ended`, as what it ran is still ending: ask again.

`networks` in the status has each with its `phase`, which is `down`, `starting`, `up`, `failed` or, with a flightpath beside the
site, [`unknown`](flightpath-beside.md#when-it-is-lost), its `failures` and `faults`, and by the name of its kind where to reach
it: `nvlink` has `nmxc` for NMX-C, `infiniband` has `ufm` for UFM's API and `environment` for programs as `iblinkinfo`, and
`ethernet` has `neighbours` for the file of what each switch hears by LLDP. One that is `failed` has a `reason`, and the same for
people as `error`, which is no fixed text:

| `reason` | What happened |
|---|---|
| `not-started` | It failed before it was up, as for a tap that is not there |
| `ended` | It was up, and ended by itself, as when ibsim dies |
| `panic` | A fault in the program |

A network that keeps failing for one reason stays `failed` until it is up, with one event. Only `failures` goes on, and `error`
may change. `trouble` is what went wrong by itself and is tried again while the network goes on, as an OpenSM that ended. The
events are:

| Kind | Key | Value |
|---|---|---|
| `network` | The network | Each phase that it comes to, in order |
| `network-failed` | The network | The `reason`, with `error` beside it |
| `network-trouble` | The network | `on`, with `error` beside it, or `off` |
| `network-fault` | `NETWORK/KIND` or `NETWORK/KIND/OF` | `on` or `off` |
| `network-refused` | The same | Why a fault that had waited, or that a restore was to make or mend, was not |
| `network-unknown` | None | Why [nothing is heard](flightpath-beside.md#when-it-is-lost) of the networks, or `half-restored` |

The networks see the cables and the power as the site has them, at the site's time. A link that is `up` has its cable in and power
at both ends. It does not say that a program is there: that of a card may have died, and the link stays up. While the site stands,
OpenSM and ibsim go on, as they are programs with clocks of their own. The ids of GPUs that NVLink gives are read from the trays
by Redfish, again after a node starts, after a restore, and after a part of the tray is swapped or gets other numbers. Until then
NVLink gives the GPUs of that tray without an id. The BMC shows a swapped GPU's own id only if the roost binds it to the key
`q:<gpu>.guid`, as the example does.

[An example](../../examples/rack/README.md) is a rack with its NVLink and its InfiniBand inside. A network alone, without a site,
is run by [`flightpath serve`](https://github.com/sineferro/flightpath/blob/main/docs/guides/alone.md), which has cables and power
of its own.

#### Cards that send data

`data` of an InfiniBand has the cards of guests, as [cuckoo](https://github.com/sineferro/cuckoo) makes them:

```yaml
data: {listen: "192.0.2.1:8432", ports: [host-3/hca0, "host-4/hca0=02:a5:00:00:00:00:71:01"]}
```

`listen` is the UDP address that the cards send to. Each of `ports` is the port of the site that a card is at, and behind the `=`
the GUID of that port, if the card has one already. Without it the GUID is made from the name, and `infiniband.guids` of the
network in the status has it. **Two ports whose GUIDs follow each other are refused**, as `...:71:11` and `...:71:12`: the adapter
has the GUID before that of its port, so leave out every second number. [flightpath's
guide](https://github.com/sineferro/flightpath/blob/main/docs/guides/infiniband.md#the-guid-of-a-card) has the rest.

#### Limits of cables

A cable carries what the cards send as fast as the computer can, unless you give it a limit. With one you can compare two runs of
a job on one computer, such as with a cable and without it:

```yaml
data: {listen: "192.0.2.1:8432", ports: [host-3/hca0, host-4/hca0], limits: [30MB/s, leaf-1/p3=10MB/s]}
```

The first is for every cable of the network, and has to be there. The others are for single cables, by the port at either end. A
limit is a whole number of `MB/s` or `GB/s`, from 1MB/s to 100GB/s, and holds for each direction by itself. It is for the data of
cards alone, so it needs `ports`, and `qos` is refused beside it, as such a cable has one lane.

**The result is a ratio, and no forecast for real hardware.** A job that takes twice as long without a cable says something of
the job and the routes. How many bytes a second it had says nothing of a real network.

1. Find a limit that the computer holds while it does what it will do in the run: `flightpath measure-limit` prints one. Its
   program is in [the lab's image](lab.md#get-the-images) too.
2. When the job begins, call `networks/period`, and pass over the answer. When it ends, call it again. That answer is of the job:

   ```
   curl -H "Authorization: Bearer $token" $api/v0/networks/period -d '{"network": "ib"}'
   ```
3. Change what you want to compare, as by `facts/path`, let OpenSM set the routes, and do 2 again.
4. If the `verdict` of both is `kept`, compare them.

| `verdict` | What it says |
|---|---|
| `kept` | As far as flightpath can see, the cables were as fast as their limits |
| `not-kept` | They were not, so the run does not count. `because` says why: lost packets, or a computer that was too slow |
| `cannot-tell` | Nothing was sent, or it was less than a second, or the computer does not say how busy it is |

`cables` has each direction of a cable that carried something. One whose `share` is near 1 is what the job waits for.

- **Cards have to know credits**, as those of cuckoo v0.2.0 and later do. Any other loses packets at a full cable, is named in
  `cannotWait`, and the period is `not-kept`.
- **`seconds` is real time.** Limits and cards go by the computer's clock, whatever the scale of the site is, also in a pause.
- **The verdict is not that of the site.** `valid` and `why` in the status say nothing of limits, and `not-kept` there is
  [something else](#when-a-run-is-valid). stderr has a warning as soon as a limit is not kept.
- A network has one period, whoever asks for it. It begins anew if the network does. A network without limits refuses the call as
  `no-limit`, and one that is not up as `network-down`.

[flightpath's guide](https://github.com/sineferro/flightpath/blob/main/docs/guides/infiniband.md#limit-the-cables) says how
packets wait, what the verdict cannot see and how often it is wrong.

### Faults of a network

A cable that is out is [a fact](#the-cable-of-a-link). What else goes wrong in a network is a fault of the network:

```
curl -H "Authorization: Bearer $token" $api/v0/networks/fault -d \
  '{"network": "lan", "kind": "switch-stop", "of": "leaf-1", "on": true}'
```

| `kind` | `of` | What is wrong |
|---|---|---|
| `switch-stop` | The switch | It has power and passes nothing on |
| `manager-crash` | | OpenSM is killed. Cables still change, and nobody sets the routes anew or brings up a port |
| `manager-hang` | | OpenSM stands still |
| `partition-lost` | The P_Key, as `0x0007` | The partition is lost from OpenSM, and UFM still has it |
| `api-down` | | UFM's API or NMX-C does not answer |

`"on": false` mends it. `schedule/add` takes it as `networks-fault`, as any other act, and `schedule/clear` takes it
back. A fault that is there already, or is not, changes nothing. A fault ends with the run of its network, and that of a
switch with the power of the switch. Each kind is of the networks that have such a thing; another refuses it as `no-fault`, and
one that is not up as `network-down`.

### When a run is valid

`valid` is false while any of these holds, and `why` lists their words.

| Word | Holds | Until |
|---|---|---|
| `absent` | An enclosure has no node that was read | It has one |
| `lost` | [A node stopped answering](#a-node-that-does-not-answer), or its process ended | It answers again |
| `token-refused` | An attached node answers, and refuses [its token](#nodes-that-run-already) | It takes it |
| `restoring` | The site is not yet the snapshot of `--from`, or of a restore that is under way. What the status shows is not of that snapshot | It is |
| `differs` | A node is not as the facts say, and will not be told again as things are (`refused`) or has not been so for 5 s of real time (`long`) | It is as it should be |
| `half-restored` | A restore did not reach every node | Another restore does. In the next `serve` it can be accepted too |
| `not-kept` | What the site is cannot be written to `--dir`, as stderr says. The next `serve` would go on from an older state | It is written, which is tried each second |
| `new-run` | A node began a new run that nobody asked for, so what tools had done to it is lost: a tray that they turned off is on again. The status has `newRun` for its enclosure | It is accepted |
| `node-failed` | Something went wrong in a node that nobody asked for. The status has [what it is](#what-went-wrong-in-a-node) as `failed` of its enclosure | It is accepted |
| `network-down` | A [network that runs inside](#networks-inside) is not up | It is up |
| `network-failed` | Such a network failed | It is accepted |
| `network-unknown` | [Nothing is heard](flightpath-beside.md#when-it-is-lost) of the networks, or was for a while | They are known again, and it is accepted |
| `part-unknown` | Nothing is heard of a part of the site that another program runs, or was for a while | It is known again, and it is accepted |
| `part-clock` | The clock of the computer of a part is [more than 25 ms off](parts.md#cut-it), or was for a while, so acts there are not at their instants | It is right, and it is accepted |
| `plant-unknown` | [Nothing is heard](updraft-beside.md#when-it-is-lost) of the plant, or was for a while | It is known again, and it is accepted |
| `plant-old` | A [part of the updraft](updraft-beside.md#when-it-is-lost) beside the site does not answer, so what it has stands as it was last known | It is back |
| `network-trouble` | Something went wrong by itself in such a network, and is tried again | It is over |
| `cut-short` | The `serve` before this one was killed, or ended in the midst of an act. What the nodes made of its last acts is not known | It is accepted |
| `dropped` | An act waited as the `serve` before this one ended, and will not be done | It is accepted |
| `foreign-scale` | Somebody else changed the scale of a node | The end of the run |
| `contested` | Somebody else changes a node back again and again, 10 times within 10 s of real time, as a second parliament does that has the node too. stderr names the node. From then on it is put right once a second at most | The end of the run |
| `late` | A shared act reached a node after its instant, or the node did it more than 100 ms of real time after it | The end of the run |
| `missed` | A node gave no answer to a shared act or a change of the scale, so after a pause it may be at another time than the site. It is told again until it answers | The end of the run |
| `refused` | A node refused an act or the site's scale, or said that it did an act and did not | The end of the run |

Nothing that holds until it is accepted ends by itself, nor with the run where `--dir` keeps the site. A restore replaces that,
and what holds until the end of the run: the run is then as good as the one that the snapshot was taken in, whose words of that
kind it has in `why`. What came up while the restore was under way stays in `why` too, as `missed` for a node that did not hear of
the pause. What it had in `why` before is not hidden. The status gives it as `whyBefore`, with all of earlier restores.

A node that somebody else changed and that was put right, `reasserted` among the events, does not make a run invalid, unless that
goes on and on, which is `contested`. The watts that a shelf is told to give are not counted for either. Nor does a `gap`, which
is changes of a node that nobody read. The state of the node is right again after both.

An event may be off by its `within` to either side. The value of a `late` one is how late the act was, as `120ms`. What is
measured so, and the `lead`, is given up to the next millisecond.

A node that refuses its token is `lost` among the events, with the value `token-refused`. A node that ends is `lost` too, with the
value `exited`, and `absent` in the status. stderr names each of them, and each that does not answer, with the reason and the
address of one that is attached, or the log of any other. One that was started again is `back`, with the value `new-run`.

### A node that does not answer

**One whose process ended is found at once.** Nothing is at its address then: the port refuses, or the unix socket is gone or
nobody listens at it. Three refusals in a row make a node `lost`, about half a second after it ended. One that is started again
within that time is not lost, and is `back` with `new-run`. A node that has not joined yet is not judged so, as it may be
starting.

**A silent one is found by time.** No answer, a connection that is reset amid an answer, a time-out and a fault of TLS may all
end by themselves. Such a node is `lost` once it has given no answer for the time of `--lost-after`, 5 s of real time by
default, and for three requests in a row. It may take up to 10 s more where parliament was just looking at the node's clock.

`--lost-after` is for the whole site, from `2s` to `5m`. A shorter time finds a node that hangs sooner, and costs:

- A node or a machine that merely pauses for longer is lost, and the run is not valid until that is accepted.
- Each request has a third of the time. At `2s` that is 0.67 s, which reading a large machine on a busy computer may exceed.
- A node at rest is asked about more often: it holds a question for a fifth of the time, 1 s at `5s` and 0.4 s at `2s`.

A longer time is for a computer that is often too busy to answer. A node that hangs is then told of that much later, and `serve`
waits that long at its start for one that never answers.

**A new run** is no fault where an operator asked for it by `POST enclosures/start`, nor is the first of an enclosure. Any
other is `new-run`, both as an event of its own and in `why`: that of a node which was attached, however soon it was back, and
that of one which `--restart` started again. Parliament gives the new run the facts, as AC and links. What only the node knew
nobody can give back but a [snapshot](#snapshots).

#### What went wrong in a node

`failed` of an enclosure in the status has these words, and a `node-failed` event each as its key:

| Word | |
|---|---|
| `failures` | A panic in the node, a port that it could not listen on again, or a host that vanished |
| `scheduleFailed` | An act in the node's schedule failed that parliament did not put there |
| `solCharactersLost` | Characters of a console over LAN were lost |
| `new-life` | The node began another life and no `level` was asked for here: its controllers crashed, and all sessions are lost |

The first three are members of tyto's
[`runValidity`](https://github.com/sineferro/tyto/blob/main/docs/guides/serve.md#read-the-runs-validity), and the value of their
event is how many there were. No other member counts: they say what is assumed, or what a log had no room for. `GET
operator/status` reads all of it, and `divergences` there has the cause of some, as a slot with no program at its socket. stderr
names the enclosure and its log. What an attached node lists as it joins counts too. An act that parliament gave and the node
refused does not: it is `refused` or `operator` among the events.

A word is told of once until it is accepted, and again if more went wrong since. A restore ends it as an accept does, though the
node goes on listing it. With `--dir` the next `serve` still has it, or knows that it was accepted.

Parliament tells runs apart by the node's seed and, for a node that is attached and was given one with `--seed`, which it then has
in every run, by the machine's last change: a new run has not come as far, or has it at another time. A network that was away for
a while is no new run. **What it cannot tell** is a run of the same seed that began while parliament was not there, or before the
machine's first change. So leave `--seed` out for a node that is attached, unless its draws have to repeat.

### Accepting a run

An operator who has looked at `why`, and has put right what matters, takes the site as it is by the status that said so:

```
curl -H "Authorization: Bearer $token" $api/v0/status | jq '{run, seq}' |
  curl -H "Authorization: Bearer $token" $api/v0/accept -d @-
```

Only the words that hold until they are accepted end by it. What came up after that status still holds, as does what is so now, as
`lost`, and what went wrong with the run, as `late`. The words go to `whyBefore`, and the event is `accepted`, with them as its
value.

A program that wants a run without any such fault never accepts one. It begins with an empty directory, `--fresh` or `--from`.

### After parliament ended

With `--dir`, `serve` writes what the site is to `kept` in it: before it tells a node of an act, before it answers one, and
whenever anything else of it changes. The file is replaced whole, so whenever parliament or its computer ends there is the old one
or the new one. The nodes are told of an act earlier by up to a second for that, going by the last eight saves. So the first save
that is much slower than those before it, as on a disk that is busy, still makes its act `late`. The next `serve` with this
directory goes on from it, and says so on stderr and by the event `resumed`. Nodes that ran on meanwhile are told nothing that
they were not told already. In a container the directory has to be on a volume that outlives it.

| | In the next `serve` |
|---|---|
| The facts | As they were. A plug that was on its way to another port arrives two seconds after the start |
| What works out [the power and the heat](power-and-heat.md#a-run-that-goes-on) | As it was, by the names that the files still have |
| Acts that waited | None is done, as site time begins anew. Each is `dropped` among the events, with the act as its value, as the schedule had it. stderr has its number, its name and its instant, and not its body, which may hold a password |
| Why the run was not valid | What holds until it is accepted still holds. The rest is in `whyBefore`, with what was there. After a kill there is `cut-short` too, and `half-restored` where a restore had not reached every node |
| A node that ran on | As it is. One that is another run than before is `new-run` |
| The nodes that parliament had started | They ended with it, or [had to be ended](#nodes-after-a-kill), so each is `new-run` |
| Site time, the scale, the events | Anew, as the site file has them |
| The [networks inside](#networks-inside) | They start again without the faults that were made. OpenSM's partitions and LIDs, and the domain of NVLink, are as the run left them that `kept` is of |

`run` begins the site anew each time and leaves the file alone. So does `serve` without `--dir`, which writes none. `--from` makes
the site its snapshot, whatever facts the file has, and the file is of that from then on. Where the snapshot is refused the file
stays as it was.

What the networks inside had goes with the file. A run that begins anew sets it aside in `networks-kept`, and has its own in
`networks`. As long as the file is not of that run, the next `serve` that goes on puts back what was set aside, and what the run
between had in `networks` is gone. That holds too where one was killed at any moment.

Later releases read the file. One that is damaged, or that a later release wrote with more in it, is refused with code 2 by `run`
and by every `serve` but one with `--fresh`, as nobody can tell which files of the networks are its own. Nothing is removed then.
`serve` ends with 4 rather than go on from facts or waiting acts of a site file or a `--name` that is another by now: what a name
meant then it may not mean now. Give it what it had, or `--fresh`. Where no fact was changed and no act waited, a changed site
file is taken, and why the run was not valid goes on as in the table. A feed or a loop that is off only because the plant has it
without power counts as no such fact.

It is the same site file wherever it is named from, as `site.yaml` or by its whole path, as long as a relative `vm` in it is the
same file. A changed roost does not make it another either, also where the file leaves the widths of ports or the feed to it. The
facts go on, and each node that parliament starts serves from the new roost and is `new-run`. Only a plug that was moved to a
port that is not as wide as its own in the new roost cannot stay there: that ends with 4 too, and says so.

### Nodes after a kill

A SIGKILL, a second signal and the system's want of memory end parliament without its stopping the nodes. Those that it had
started see that by their standard input, which ends with it, and stop by themselves, as at a SIGTERM. One that hangs runs on.

The next run in the directory is refused while one of them still answers after 5 s, and names their enclosures. `ps -axww | grep
DIR` finds their PIDs, as each has the directory in its command line. End them by `kill`. One that is ending, or hangs before it
listens, may be missed.

### Stand-ins

`standIns` gives, for each kind of enclosure in the site, a word for each thing that its platform does not show or take, or that
is assumed. [The page of stand-ins](../stand-ins.md) has every word. None of them makes a run invalid.

### The shares of a bus

What is drawn from a bus is the sum of what its enclosures draw, as they were last read. Those that deliver to it have equal
shares of that, and one that does not deliver has none. `/facts/buses/NAME` in the status has both, as `drawn` and `shares`. An
enclosure that does not say what it draws, or whose node is gone, is not in the sum and is named under `unread`.

Where a kind names a [`share`](../reference/site-file.md#kinds), its nodes are told theirs, by tyto's act `machine-inputs`, in
whole watts. `share` of the enclosure in the status is what its node holds. What the enclosure itself draws then follows in the
node, by its own model.

A node is told when its share is off from what the node holds by more than 10 W and by more than 1 %, or is 0 by now, and at most
once each time that it is read. So the noise of the readings is not passed on, and a site at rest tells nothing. While enclosures
draw from a bus and none of them has said how much, nobody is told.

A share has no instant of its own. It is told as the readings come, and is never `late` or `missed`. It goes from node to node
about as fast as they change, up to ten times a second, and a platform may show it only with its next tick. A node that is a new
run is told again. Whoever wants another value holds the signal by the node's `machine-hold`, which parliament leaves alone; one
set by hand as an input is put right.

A node that refuses its share, as one whose tyto does not have the act or whose signal takes no input, is `refused`, once, and
`differs` from then on. It is not asked again until it is another run or life.

### The feeds of a machine

A machine may have [several feeds](../reference/site-file.md#a-machine-with-several-feeds), as a server with a power supply on
feed A and one on feed B. This is `server-1` of [examples/air-cooled](../../examples/air-cooled/rack.yaml):

| What happens | The facts of `server-1` | Its node |
|---|---|---|
| `rack-a` goes | `ac/feed-a` is `off`. `ac` stays `on` | Loses `feed-a`: that power supply shows `LossOfInput`. The host runs on, and its BMC answers |
| `rack-b` goes too | `ac/feed-b` and `ac` are `off` | Is dark: `node.power` is `ac-off`, and its BMC does not answer |
| `rack-a` is back | `ac/feed-a` and `ac` are `on` | Is in standby with that power supply alone |
| `rack-b` is back | `ac/feed-b` is `on` | Has both power supplies. Its host stays off until somebody turns it on |

What it draws is divided equally among its feeds that have power, so `rack-b` has all of it while `rack-a` is away. With a
`capacity` in the site file the status then says `over` where that is too much. A bus or a feed that hangs on another is followed
for each feed as it is for a machine with one. An enclosure that is pulled out loses all of them.

If one feed goes at the instant at which another comes back, the machine is told of the return first, and stays up.

A node [does not show](../stand-ins.md) which of its feeds is lost. Parliament keeps what the node answered, and tells it all of
them again when it begins anew. So if somebody else takes one feed of a node, past parliament, nothing shows it until the node
goes dark or begins again. The calls of parliament refuse that, as above. The status and the events have such a feed as
`node.power/feed-a`.

### What one enclosure does to another, and when

Parliament reads a node as it changes, up to ten times in a real second, and tells another what follows. So where one enclosure
changes by itself, what hangs on it changes up to 0.25 s later in real time: a bus that falls with its shelf, a link,
[PERST](../reference/site-file.md#an-enclosure-in-another), or [the card that a server
lists](../reference/site-file.md#the-card-in-a-slot). In site time that is as many times more as the scale is: 1 to 2.5 s
at a scale of 10. A tool that waits until a server is `Off`, and then does what an enclosure in it takes only in reset, is
refused if it is faster than that. Have a test of such a step run at a scale of 1. An act on a shared fact has no such delay.

What was read of an enclosure before its AC fell lets nothing go on once AC is back: until it is read again it holds what sits
in it in reset, and its ports that go by `powered` have no link, as `not-read`. A bus goes by the reading of before, so that all
that hangs on a feed has its AC back at one instant. If a shelf then takes a while to deliver, the bus falls once more as soon
as that is read.

### The BMCs' clocks

`GET controller/clocks` reads `DateTime` of each manager by Redfish, all enclosures at once. Each of the `clocks` in the answer
has what it shows as `now` and how far that is `ahead` of site time, as `-1h30m` for behind. Most BMCs show whole seconds, so
`ahead` may be off by `1s`. Parliament never corrects such a clock.

The BMC of an attached node may be out of parliament's reach, so that node is asked for the clocks of its controllers over its
operator API. It gives them under its own names for them, to the nanosecond, whether or not the BMC has power or shows a date by
Redfish. So the same platform may show a clock when attached and none when started here.

One that cannot be read has a `reason` in place of both, and no time:

| `reason` | |
|---|---|
| `not-joined` | The enclosure's node is not there |
| `absent` | The BMC [is out](#acts-of-the-nodes). An attached node says it of its other controllers too |
| `no-answer` | None came within 5 s, as from a BMC without power, or that of an attached node is not as its API has it |
| `no-clock` | It answered, and not with a date. Or an attached node refuses, or has no clock to give, as for a BMC that is in and runs firmware of its own |

Where the BMC of a node that parliament started gives no answer, the node is asked once whether it is out, and has 5 s more for
that, whatever number of addresses the BMC has.

### The alarms of the machines

`GET alarms` reads what each machine tells of now, all enclosures at once. Each of the `alarms` in the answer is one that
stands, with the `enclosure`, its `name`, whose it is, the `key` of the machine that it stands by, since when, and the `value`
of the key then. `part` is what the key is of, and `health` has the part whose health the alarm changes, which may be another.
An alarm that stands by two parts is there twice. The words are tyto's, whose operator's guide says what each means:

```
curl -H "Authorization: Bearer $token" $api/v0/alarms
curl -H "Authorization: Bearer $token" "$api/v0/operator/alarms?enclosure=tray-1"
```

The second has all alarms of one machine, those that do not stand too, and what each waits for and does. `alarms-set`,
`alarms-clear` and `alarms-enable` are [acts of the nodes](#acts-of-the-nodes) as any other, and may wait in the schedule:

```
curl -H "Authorization: Bearer $token" $api/v0/operator/alarms-set -d '{"enclosures": ["tray-1", "tray-2"],
  "body": {"name": "hot", "when": {"past": "gpu1.temp0.upper-critical"}, "health": {"of": "gpu1", "is": "warning"}}}'
curl -H "Authorization: Bearer $token" $api/v0/operator/alarms-clear -d '{"enclosures": ["tray-1"], "body": {"name": "hot"}}'
```

An enclosure whose alarms cannot be read is among the `unread`, with the `reason`:

| `reason` | |
|---|---|
| `not-joined` | The enclosure's node is not there |
| `no-answer` | None came in time, or it is not as tyto's API has it |
| `no-act` | The node's tyto has no list of alarms |
| `no-read-token`, `read-token-refused` | As for [any read by a token that may only read](#tokens-that-may-only-read) |

Any other is the node's own word for why it refused, or `refused` if it gave none.

### Totals

`GET totals` adds up what the machines were last read to say: for the `site`, for each of its `places`, which are racks and
halls, and in a hall with a layout for each of its `rows` and `pods`, named `hall/row` and `hall/pod`. A machine in a rack is in
the totals of the hall around that too. A site [in parts](parts.md) has one for each of its `parts` as well.

```
curl -H "Authorization: Bearer $token" $api/v0/totals
```

Each has how many `machines` are in which state, and the `watts` that they say they draw, all of which becomes heat. `coolant` is
how much heat they say goes into their coolant now. A machine that warms up keeps some of its heat, and one that cools down gives
off more than it draws, so `coolant` may be above `watts` for a while. At rest the rest of `watts` goes into the air. Only a site
with a plant asks them for that.
`unread` is how many do not say what they draw, and `old` is how many of the watts are of a part that nothing is heard of.

## Hosts that are virtual machines

[A lab](lab.md) sets all of this up in a container. What follows is how to do it by hand.

tyto can run the host of a node as a virtual machine in QEMU, so that a machine boots an OS. Its guide
[host-vm.md](https://github.com/sineferro/tyto/blob/main/docs/guides/host-vm.md) says what that needs and does. An enclosure
names the file of settings that its node gets as `--vm`, and parliament hands it on unread:

```yaml
enclosures:
  "node-{1..2}": {kind: server, at: "r1/{1..2}", feeds: {from: [whip]}, vm: "vms/node-{1..2}.yaml"}
```

[examples/vm-rack](../../examples/vm-rack/rack.yaml) is this site whole, with both files. Its platform `host` is of the roost
`testing/roost` in tyto's source. One of the files:

```yaml
qemu: qemu-system-x86_64
directory: node-1
network: {tap: tap-node-1}
```

- **Every enclosure has a file of its own**, since a directory and a tap are one node's. `%n` in a tap's name does not help: each
  node here is a tyto of its own, whose number is 1.
- **Paths**: `vm` starts at the directory of the site file, and a path within a settings file at the directory of that file. tyto
  keeps the disks one level down, so an image for the first machine goes to `vms/node-1/node-1/disk0.raw` before its first start.
- **The taps are there beforehand**, made for the user that runs parliament. A node whose tap, program or directory cannot be used
  does not start, and `serve` says why and ends.
- **It is for Linux, and a QEMU built with seccomp.** With anything else tyto wants `--no-sandbox` beside `--vm`, which parliament
  does not give.

In a repeated rack the word of the repeat is in the path: `vm: "vms/{rack}-node-{1..18}.yaml"`. The files of many are soon
written:

```sh
for n in $(seq 18); do
  printf 'qemu: qemu-system-x86_64\ndirectory: r1-node-%d\nnetwork: {tap: r1-node-%d}\n' $n $n > vms/r1-node-$n.yaml
done
```

A machine runs at the wall's pace, and no snapshot saves it. So a site with one is refused, or refuses:

| | |
|---|---|
| `clock.scale` other than 1 in the site file | The file is wrong, for `check` too |
| Another scale or a pause, over the API or as a step of a scenario | `scale-refused`, and the site goes on at 1 |
| A snapshot | `scale-refused`, as no restore could pause the site, and it goes on |
| `--from`, or a restore | The snapshot is of a site without the `vm`, so `other-site`; with `--from` before any node starts |

`clock.start` is taken, but the machines and their BMCs show the wall's date all the same. A node that is attached may run a
virtual machine too, of which the site file does not know: it refuses the same over the API, and with another `clock.scale` a run
is never `valid`.

### A card with a computer of its own

A BlueField is a network card with a computer on it, and what the server sends goes through that computer. In a site it is an
enclosure [in the server](../reference/site-file.md#an-enclosure-in-another), with a BMC and a virtual machine of its own. The
card is a program, [cuckoo](https://github.com/sineferro/cuckoo), with a socket for the server and two for the card's computer.
[examples/dpu](../../examples/dpu/rack.yaml) has two servers, of which the first has such a card:

```yaml
enclosures:
  "server-{1..2}": {kind: server, at: "r1/{1..2}", feeds: {from: [whip]}, vm: "vms/server-{1..2}.yaml"}
  dpu-1: {kind: dpu, in: server-1, feeds: {from: [whip]}, vm: vms/dpu-1.yaml}
```

The two machines meet at the card's sockets, each in its own file of settings. `vms/server-1.yaml` has the first of these lines,
and `vms/dpu-1.yaml` the others:

```yaml
slots: {1: {vfio-user: run/card-1}}

architecture: aarch64
slots: {1: {vfio-user: run/card-1.port}, 2: {vfio-user: run/card-1.server}}
```

Start the cards first, from `examples/dpu/vms`, with the card files of cuckoo's examples:

```sh
mkdir -p run
cuckoo serve --card bluefield-3-dpu.yaml --flash run/flash-1 --socket run/card-1 --wire run/wire-1 --peer run/wire-2 &
cuckoo serve --card connectx-7-ethernet.yaml --flash run/flash-2 --socket run/card-2 --wire run/wire-2 --peer run/wire-1 &
```

Put an image for x86-64 at `server-1/node-1/disk0.raw` and `server-2/node-1/disk0.raw`, and one for arm64 at
`dpu-1/node-1/disk0.raw`. Then start the site, and power the servers on by their BMCs.

- **Nothing passes until the card's computer passes it on**, as by a bridge of its two ports. [cuckoo's
  guide](https://github.com/sineferro/cuckoo/blob/main/docs/guides/bluefield.md) has that, and the mode in which the server has
  the port to itself.
- **Each BMC powers its own computer.** A server that is switched off and on finds the card's computer as it was, and one whose
  card's computer is off has no link.
- **Both lose AC together here**, as both hang on the same feed. The site file says so, and nothing else does.
- **The BMC of the card does not know the card's mode.** What it shows of a mode is its platform's, and cuckoo has its own.
- **It needs v0.16.1 of tyto and v0.5.0 of cuckoo.** On a computer that is not Arm, the card's computer runs without KVM: its
  first boot takes about half a minute, and it may keep as many processors busy as it has.

## Provisioning by network

Software that installs servers over the network can install the virtual machines of a site:

1. **It learns the machines from the inventory**: the address and login of each BMC, and as `macs` those of its cards. The card on
   the tap is the first of the system's EthernetInterfaces. Where a platform shows no card, tyto gives the machine one with the
   same address in every node, so such machines cannot be on one network.
2. **It starts them over the BMC**, by a boot override in Redfish and then the power:

   ```sh
   system=https://$bmc/redfish/v1/Systems/1
   curl -sk -u "$login" -X PATCH $system -H 'Content-Type: application/json' \
     -d '{"Boot": {"BootSourceOverrideEnabled": "Once", "BootSourceOverrideTarget": "Pxe"}}'
   curl -sk -u "$login" $system/Actions/ComputerSystem.Reset -H 'Content-Type: application/json' -d '{"ResetType": "On"}'
   ```

   `UefiHttp` in place of `Pxe` boots by HTTP. A BMC lists what it takes in `BootSourceOverrideTarget@Redfish.AllowableValues`.
3. **It answers their DHCP.** The taps are ports of a bridge, which is the provisioning network. Parliament makes neither:

   ```sh
   ip link add prov0 type bridge
   ip address add 10.77.0.1/24 dev prov0
   ip link set prov0 up
   for n in 1 2; do
     ip tuntap add dev tap-node-$n mode tap user "$user"
     ip link set tap-node-$n master prov0 up
   done
   ```

DHCP starts with a broadcast, which ends at the bridge. Software on the same bridge hears it. For software elsewhere, as in
another pod, run a **DHCP relay** beside parliament, on the machine or in the pod that has the bridge, and let that machine
forward IP. The software has to answer relayed requests, and its answers have to find the way back: either by a route to the
provisioning network, or by a relay that gives its own outer address, as dnsmasq's `dhcp-split-relay`, with the machines' traffic
masqueraded behind it.

Behind such an address translation or a Service, **TFTP** works only where the server answers from the port that it was asked at,
as dnsmasq's `tftp-single-port` has it. **HTTP boot** needs no TFTP and has no such trouble.

## Snapshots

A snapshot is the state of the whole site at one instant, in a file. A restore makes a site that instant again, in the same run or
in another one of the same site. So a site that takes minutes to come up is brought up once:

```
curl -H "Authorization: Bearer $token" $api/v0/snapshot -d '{"file": "/home/me/all-up"}'
curl -H "Authorization: Bearer $token" $api/v0/restore -d '{"file": "/home/me/all-up"}'
parliament serve site.yaml --tyto ./tyto --roost ./roost --accounts ./accounts --from /home/me/all-up
```

`parliament run` takes `--from` too, and a scenario has [steps](scenarios.md#snapshots) for both requests. Their files are
`NAME.snapshot` in the run directory. They stay there, as its other files do, until a run takes one of that name again.

The answer to `snapshot` has the instant that it is of as `at`, which is before the `now` of the answer, and as `seq` the newest
event at that instant. All events up to that number are in the snapshot, and one that parliament learnt of later is too where it
is of `at` or before.

A snapshot does not stop the site. Each node takes its own by an act in its schedule, all at one instant, and parliament fetches
them after it. So the file is of a site at work: where a tray lost its power right before the instant, its neighbours may still
have their links up in it, and a restore goes on from there. A restore stands the site still while it works, and then has it go on
at the scale that it had. One of both at a time is done, and it is carried through although the client goes away.

A [network inside](#networks-inside) is saved at the same instant. A fault that it is asked for meanwhile is made after that.

A path that no file can be made at, as in a directory that is not there, is refused as 404 `no-file` before any node is asked, as
a restore from a file that cannot be read is. A write that fails later, as on a full disk, is 500 `not-written`.

The file holds the nodes' password digests and keys. It is made for its owner alone to read, whole or not at all, and never over
another.

| A snapshot has | It does not have |
|---|---|
| Of each node, all that tyto's own snapshot has: power, components, tasks and timers with the time left, accounts, settings and logs | What tyto leaves out: sessions, a console's connection, armed faults of the protocols, the node's schedule |
| The facts, and the last word of each node that had ended | The events. The log goes on, with `restored` |
| The acts that wait, with their numbers and the site time left | Site time. It goes on from where it is and never back |
| Which acts a node had refused, so that it is not asked again | The scale |
| Of each [network inside](#networks-inside), its faults and what it alone knows, as the partitions of InfiniBand | Frames under way, the MAC addresses that switches learnt, LIDs and routes. OpenSM sets these anew |
| Why the run was not to be trusted, as far as that holds to its end | |

After a restore nothing that was asked for since is done any more, and nothing that is in the snapshot sets off an act that was
not under way in it. An enclosure whose node had ended in the snapshot has its node ended, one that is just being started too. In
a new run the BMCs have new TLS certificates, and ports unless `--prefix` or `--address` is given, and the password of an account
that was made or changed over Redfish has to be set again before IPMI takes it.

`restored` among the events has the snapshot's doubts as its value. After it come `lost`, with the value `exited`, for each node
that the restore ended, and the changes of the facts and nodes that it made, so a follower that keeps the last value of each is
right without reading the status.

A restore leaves the clock of a node as it is, but for one case. A node takes its snapshot once the requests that it has under way
are over, and one that it answers after a delay never is while the clock stands. So where a node has not taken its snapshot after
1 s of real time, its clock is moved on by a minute, and by another after each further second. It then gets the snapshot once
more, as the minutes may have set something off, and has 4 s before its clock is moved again. A node that is only slow, as on a
busy machine, has its clock moved too. The BMC's date is then ahead by as much. Site time and all that is in the snapshot are not
touched. A node that takes 5 s is `no-answer`.

The snapshot must be of the same site: a site file that says the same but for its `clock` and what it has under `networks`, the
same `--name` and accounts, and a roost with the same content. A changed roost is `other-roost`, with the enclosures whose nodes
serve from another than they did. It does not make the site file another, though it says what the file leaves out. The accounts
are those that parliament starts nodes with, so they are not compared where every enclosure is
[attached](#nodes-that-run-already). The accounts of such a node are in its own part of the snapshot, and a restore gives it
those.

The [networks inside](#networks-inside) must have the names and kinds that the snapshot has, else it is refused as
`other-networks`. In the file they are one part, which has the number of the site's last event at the instant, as the file
itself does. A part with another number is of another instant, and the file is refused as `not-snapshot`. A network that the
snapshot does not have stays as it is, without faults. One that is not up as the site is restored gets the faults of the
snapshot once it is, and until then a new snapshot has them too. If it is up and does not take one within a minute, there is a
`network-refused` event that says why, as `no-switch`, or `no-answer`.

The faults that a network has and the snapshot does not are mended. Where the network is still busy with something else after 5 s,
or does not mend one, they stay, each with a `network-refused` event. The status has them, and each can be mended by hand.

Before the first node is changed, parliament asks each one whether it would take its part. If one would not, the restore is
refused as `not-restored`, with the enclosure and the node's reason, and the site goes on as it was.

Later releases of parliament read the file. The nodes' parts are tyto's, and another release of tyto may refuse them, as
`not-snapshot`. So the file has the version of the tyto that parliament started the nodes with, and `detail` of the refusal gives
it, beside the version of now if that is another. One of a later release that has something in it that this one does not know is
`other-version`.

If parliament is killed while it writes `NAME`, it leaves `.NAME.tmp` there. That has as much in it as the file: remove it. The
next snapshot of the same name does so too.

A file that `--from` does not take ends the program with 2, and stderr names the file and says why. That is before any node is
started, but for another roost and other networks, which only the running site can tell. Where a node is the reason, and not the
file, the code is 10.

With `--from` the API answers before the site is the snapshot. The status has `restoring` in `why` until then, and what is asked
for meanwhile is lost with the restore. A flightpath or an updraft beside the site has 30 s to be there. After that the program
ends with 10, as `network-unknown` or `plant-unknown`.

There is a snapshot only if every node took its own at the instant. Where one was late, as on a busy machine, parliament has all
take another, up to four in all, and tells the nodes earlier each time. So a node that takes up to a second to reach is no
hindrance. An act that is asked for meanwhile is done after the instant, up to 1 s of real time later than else. Where a node
refuses, ends or is late each time, there is no snapshot, and the site is as it was. In a pause the nodes' clocks stand, and so
does all that a schedule would do. There each is told directly, and what a tool does to a node meanwhile may be in the snapshot
of that node alone.

A refusal has the enclosures that are the cause under `enclosures`, each with a word: its state, the node's own reason,
`no-answer`, `token-refused`, or one that [the reference](../reference/operator-api.json) gives with the reason. But for
`half-restored`, `site-stands` and `networks-not-restored`, nothing was changed, and the site goes on at its scale. What was half
restored already stays so after any of them.

After `networks-not-restored` the site is the snapshot and goes on, but for its [networks](flightpath-beside.md#snapshots). They
failed, or did not become the snapshot in the 10 s that a restore waits for what runs beside the nodes.

After `site-stands` the site is the snapshot, whole, but nodes did not take the scale that it had, so it stands at 0. It goes on
by `POST clock/scale`, or by another restore, once they take it.

### A restore that does not reach every node

Every node said before that it would take its part. But one may end or hang just then, or change and refuse after all, or be
another run after it (`moved`). Then some nodes are of the snapshot and others are not. The site stands at scale 0 and is not
`valid`, `why` has `half-restored`, and `halfRestored` in the status gives the enclosures with their words. The answer has the
words of the last restore, which may be others where that changed nothing. Parliament reads the nodes and tells them nothing. The
way out is another restore, of this snapshot or another. A node that ended or hangs has to be started again first, by `POST
enclosures/start`.