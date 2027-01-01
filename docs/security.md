# Security

Parliament runs simulated machines for labs and CI. This page says what it protects, against what, and where the lines are.
[SECURITY.md](../SECURITY.md) says how to report a vulnerability, and what counts as one.

## Assets

| Asset | Why it matters |
|---|---|
| The token of the operator API | Whoever has it can switch off and break everything in the site, and [reaches the file system](#boundaries) |
| The API's tokens that may only read | Whoever has one sees the site and the addresses of its BMCs, and changes nothing |
| The nodes' operator tokens | The same for one node |
| The logins of the BMCs | Each gives control of a simulated machine |
| A snapshot | It holds the nodes' password digests and keys |
| The key of the API's certificate | Whoever has it can pass for the site |
| The token of UFM's API, and the keys of that and of NMX-C | The same for a [network inside](#boundaries) |

## Threat model

- **A node malfunctions, and is not an attacker.** It may answer without end, with nonsense, or not at all. Every answer has a
  limit in bytes and in time, and an error never quotes what a node sent. One that does not start is the exception: the last line
  that it wrote is on parliament's stderr, and never in an answer of the API.
- **The user is trusted.** The site file, the roost, the tyto program and the files that a command line names are theirs. A file
  that people write is still read under a limit, and refused by the place in it that is wrong.
- **The network may be open, and parliament is not made for that.** Without a certificate the operator API listens on loopback or
  a unix socket alone. The BMCs listen where the user says, and guard themselves no better than what they simulate.
- **A tool under test, and what runs in a machine of a lab, may do anything** to the simulated machines that a real one would let
  them do.

## Boundaries

**The operator API.** Every request needs a token, also where a client has a certificate. A token is compared with all that
there are, and how long that takes tells nothing of them. Without one every answer is 401, with no body. With `--cert` it speaks
TLS 1.2 or later alone, and with `--client-ca` it takes only clients with a certificate that one of those has signed. Who the
client is by that is not looked at. A certificate that is broken, expired or not valid yet is never taken into use: at the start
it ends the program, and later the last good one stays. So it is with the files of tokens, which are read again at each request.

**The token reaches the file system.** `snapshot` makes a file, and `restore` reads one, at any whole path that parliament's user
may. It never writes over a file, and never says what is in one, but its answers tell whether there is one. With `--cert` that is
so for a client on another computer too. To keep the token from there, run parliament as a user of its own who may write to the
run directory alone, or in a container with a root file system that is read only, as [a lab](guides/lab.md) does.

**A token that may only read** [takes the calls](guides/operator.md#tokens-that-may-only-read) that are marked for it. A call
that is not marked is refused before its body is read. What parliament knows as the nodes' admin and may be a secret is left out
of what it tells: seeds, the values of settings and image addresses, the bodies of acts, and texts that may name the file of a
key. For what it hands on from a node it asks that node by a token that may only read there, so the node leaves out its own
secrets. Parliament never does so by the token that may do everything. The users and addresses of the BMCs are told. There are
two levels and no users: whoever needs more puts a proxy before the API.

**The networks inside** listen too, where the file of `--simulators` says so. UFM's API has a token of its own. NMX-C has no login
unless it is given a `clientCA`, and with a certificate it may be at any address. InfiniBand's `data` and Ethernet's
`remoteListen` are UDP ports that take frames from whoever sends them. So keep the three on a network that you trust.
[flightpath](https://github.com/sineferro/flightpath/blob/main/docs/security.md) says what each checks.

**A flightpath beside the site** is told the logins of the BMCs on NVLink, and its token lets whoever has it change its
networks. So parliament speaks to it over `https`, a Unix socket, or loopback, and refuses any other address. The token goes to
no other, and is in no log. [An updraft beside the site](guides/updraft-beside.md) is spoken to by the same rules. It is told no
logins, and its token lets whoever has it change what the machines are told of their air, coolant and power.
[A part of a site](guides/parts.md) is spoken to by the same rules too. It gives the site above the logins of its BMCs, which
that puts into no file, and its token lets whoever has it do all that the site does there.

**Files with secrets.** The run directory is refused if its group or others may enter it, and one program at a time holds it. In
it the token, the inventory with the logins, the logs and `kept` are for their owner alone. So is a snapshot, wherever it is
written. A file of tokens, a key and the file of `--accounts` are refused if others can read them. The group may, if the file is
root's, as Kubernetes has no other way to give a Secret to who is not root. `--insecure-files` ends that rule for all of them,
and says nothing at a start. A parliament that is killed while it writes a snapshot leaves a file beside it, of its name with a
dot before it, closed to others, which has as much in it: remove that.

**No secret is an argument.** A node gets its tokens in its environment, and no `TYTO_` variable of parliament's own. The API's
tokens are in files, whose names are told and not their text.

**To the nodes.** One that parliament starts is spoken to over a unix socket in the run directory. To that of an attached
node parliament speaks plain HTTP: whoever can read what goes to it has its token, so keep that on a network of its own. A
redirect is not followed.

**To the BMCs.** Parliament reads their clocks, and a scenario asks them what its steps say. Each has a certificate that it signed
itself, so it is not checked, and the login goes to whoever answers at that address. A redirect is not followed, so it goes no
further.

**What the texts of a user reach.** A name or an address that goes into a line of shell, nftables or dnsmasq is
[one word](design-decisions.md#files-that-people-and-programs-read), or the file that has it is refused.

**A lab.** In Kubernetes its containers run as another user than root, without capabilities, on a root file system that is read
only. The exceptions are the init container that makes the machines' network, and the one that gives out or relays addresses,
which are root with the capabilities they need. By compose one container does all of that: it begins as root with those
capabilities, and runs all but the DHCP server as another user without them. A NetworkPolicy, or rules in the pod, say [what the
machines reach](guides/lab.md#the-network). It holds only in a cluster that enforces it.

**The images** hold packages of Debian and Alpine, and a release of qemu-build, whose sources go with them. The images that they
are built on and with are taken by their digests, and Debian's cloud image by its checksum. tyto and flightpath are taken by tags,
which are of repositories of the same owner. Each program of a release links only the modules that `scripts/release-modules.txt`
lists. A release has an attestation of where it was built.

## Real data

Captures of real machines hold names, addresses, serials and secrets. None belongs in this repository, its issues or its tests.
Describe a value by where it is, what kind it is and its length.
