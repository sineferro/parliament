# What the routes of a running fabric make of its cables

`parliament routes DIR` reads the tables that OpenSM has set in an InfiniBand fabric, and says which cables hold up the patterns
of MPI, and whether the routes can deadlock. The fabric is one that [flightpath](https://github.com/sineferro/flightpath)
simulates, or a real one. The report runs nothing and asks nobody: all is in the files of the directory. [Loads and
deadlocks](https://github.com/sineferro/flightpath/blob/main/docs/math/routes.md) has the figures and their sources, and
[fabric-report.md](fabric-report.md) what the cables could do with ideal routing.

**Which tool to take.** This report is parliament's alone, and needs neither a site nor the file of a network. For what cables are
worth before anything runs: only cables, flightpath and the file of a network. Also power, places or machines: parliament and a
site file, which [takes a network's file by `--network`](making-a-site.md).

**No figure is a measured one.** They are shares for steady flows on fixed ways. Where adaptive routing is on, none of them holds,
nor does the answer on deadlocks. The engine tells of it: if it is none of OpenSM 3.3.24, as `ar_updn`, the report gives no such
line and says why. NVIDIA's OpenSM can also be told by `ar_mode`, which the report does not see: if that is not 0, take nothing
from these lines.

## A worked example

[examples/routes](../../examples/routes) has eight hosts on two leaves, with two cables from each leaf to each of two spines, and
what OpenSM made of them on a simulated fabric: `whole`, and `cut` after one cable was pulled.

```
$ parliament routes examples/routes/whole --site examples/routes/site.yaml
8 adapter ports, 4 switches, 16 cables; ranks host by host
  engine                        minhop, as asked
  cables missing                nothing, of 16 compared
  cables not in the site        nothing, of 16 compared
  faults                        none
  all-to-all                    keeps 1, in step 1.000 (linear shift, all rounds at once)
  allreduce by ring             keeps 1 (each to the next rank)
  allreduce by doubling         keeps 1, in step 1.000 (recursive doubling)
  nearest neighbour             keeps 1 (both ways in a grid of 2 x 4)
  random permutation            keeps 1 (seed 1)
  effective bisection bandwidth 1.000 of what the adapters could send, 1.000 at the least, over 200 random halves
  deadlock                      none
  not told                      whether OpenSM sets SL2VL tables, as there is no opensm-sl2vl.dump
$ parliament routes examples/routes/cut --site examples/routes/site.yaml
8 adapter ports, 4 switches, 15 cables; ranks host by host
  engine                        minhop, as asked
  cables missing                leaf-1/p5 to spine-1/p1, of 16 compared
  cables not in the site        nothing, of 15 compared
  faults                        none
  all-to-all                    keeps 0.875 (7/8), in step 0.700 (linear shift, all rounds at once)
                                fullest leaf-1/p6 to spine-1/p2, and 1 like it: 8 flows with 50 Gb/s each, from host-1/hca0, host-2/hca0, host-3/hca0,
                                host-4/hca0 to host-5/hca0, host-6/hca0
  allreduce by ring             keeps 1 (each to the next rank)
  allreduce by doubling         keeps 0.500 (1/2), in step 0.750 (recursive doubling, round 3 the worst)
                                at most 0.667 (2/3) of what ideal routing would keep
                                fullest leaf-1/p6 to spine-1/p2, and 1 like it: 2 flows with 200 Gb/s each, from host-1/hca0, host-2/hca0 to
                                host-5/hca0, host-6/hca0
  nearest neighbour             keeps 1 (both ways in a grid of 2 x 4)
  random permutation            keeps 0.500 (1/2) (seed 1)
                                at most 0.667 (2/3) of what ideal routing would keep
                                fullest leaf-1/p6 to spine-1/p2, and 1 like it: 2 flows with 200 Gb/s each, from host-2/hca0, host-3/hca0 to
                                host-5/hca0, host-6/hca0
  effective bisection bandwidth 0.955 of what the adapters could send, 0.500 at the least, over 200 random halves
  deadlock                      none
  not told                      whether OpenSM sets SL2VL tables, as there is no opensm-sl2vl.dump
```

Leaf 1 has three cables up for four hosts, so with ideal routing nobody would have less than 3/4. OpenSM gives each host one way,
so two hosts of leaf 2 are now reached by one cable. In an all-to-all it has 8 flows, where a host's own cable has 7: that is the
7/8. In round 3 of recursive doubling the two flows are under way at once, and each has half. The other cable that is as full is
in the other direction. The ring crosses between the leaves once each way, and loses nothing.

## The lines

They are the same and in the same order for every fabric.

| Line | What it means |
|---|---|
| `engine` | The routing engine that ran, and whether it is the first that was asked for. OpenSM goes on to another where one fails |
| `cables missing` | Those that the site has and the fabric has not between the same ports, how many were compared, and what is not among the nodes, so that the others could not be |
| `cables not in the site` | Those that the fabric has and the site has not between the same ports. A cable that is in another port is in both lines |
| `faults` | Pairs whose way does not arrive, or is longer than the shortest, with one of them and where it goes wrong |
| `all-to-all` | By linear shift. `keeps` is for all rounds at once, `in step` for one after the other |
| `allreduce by ring`, `allreduce by doubling` | Of a pattern of several rounds `keeps` is for the worst |
| `nearest neighbour` | Both neighbours in two dimensions, on the grid that is nearest to a square |
| `random permutation` | Each rank sends to one other and receives from one. It is always the same for as many ranks |
| `effective bisection bandwidth` | The mean over random halves that send in pairs |
| `deadlock` | None, or the shortest cycle of cables whose buffers can wait for each other. It says that they can, not that they will |
| `not told` | What the files and the site do not say, with how many it is about |

- **`keeps`** is the share that the routes leave of what the adapters' own cables would allow: at 0.5 it takes twice as long. That
  may be the routes or the count of cables: in a tree with 2:1 even the best routes keep no more than 1/2 if all hosts send up at
  once. It is that of the whole pattern, which ends with its slowest flow. `by the worst flow` is there where adapters differ in
  speed and that flow keeps another share.
- **`at most 0.667 (2/3) of what ideal routing would keep`**: ideal routing keeps the worst-case throughput of the cables under
  any pattern, or more. Where the routes keep less, this line has the one over the other, so at least a third is lost by the
  routes and not by the count of cables. Without the line that cannot be told.
- **`fullest`** is the cable between switches that leaves its flows least, in the direction of the flows, with their number, what
  each has if they share it evenly, and whose they are. Where others leave as little, it is the first by name.
- **Compared**: a cable is compared if a port at one of its ends is known in both, and it is known what is at the other end. That
  a switch's port has no cable is enough. The site's cables are those of the networks that the fabric has a node of.
- **Faults**: Up/Down routing takes longer ways on some fabrics by design, so these are told and do not change the exit code. A
  pattern with a pair that has no way has no figure.
- **Deadlock**: `only with replies` is a cycle that needs the replies of reliable connections, which go back at the level of the
  request. dfsssp draws a level for each connection. The report takes the first level of each range, so `none` holds for every
  draw, and a cycle is there for some draws. That takes the lines of OpenSM's log. Without them it is about the levels in the
  files alone.

## Where to look

The report says what is so, and not what would be better: a change of cables or of the engine has to be reported on anew.

| The report has | What it says of the fabric |
|---|---|
| A cable in `cables missing` | These two ports are to be looked at. If one of them is in `cables not in the site` too, the plug is there. After it is in again, OpenSM sweeps, and the files have to be taken anew |
| A fault with `at` | The way ends or turns longer at this switch, and at this port if one is named |
| An `engine` that is not as asked | OpenSM could not route the fabric with the one that was asked for. Its log says why |
| `fullest` | This cable holds the pattern up, by the flows of these hosts. With `, and 3 like it` it is one of four, and one alone is not the reason |
| `not compared` | Nothing is said of these cables. `not told` has the key of the site file or the names of the nodes that would tell |
| `keeps` below 1 and no cable missing | The routes, or the count of cables, hold it up. `parliament report` has what the cables could do at best |
| A cycle | These cables, each in the direction and lane that is named, can wait for each other. Without any one of them this cycle is none, though another may be |
| `cannot be told` for the deadlock | `saquery.txt` or a row of `opensm-sl2vl.dump` is missing, and not that there is none |

## Ranks and rails

A rank is an adapter's port. They are in the order of the names, so host by host. With `--ranks FILE` they are those of the file,
a line for each host or adapter port, by the names of the report.

Where the [site file](../reference/site-file.md) tells the rails, each rail has ranks of its own. All rails run a pattern at once,
and `each alone` has the figure of each without the others.

## Names

A node says what it is by its description, as `leaf-1`, `MF0;leaf-1:MQM9700/U1` or `host-1 mlx5_0`. With `--site` it is the
enclosure whose name is in there, in capitals or with a domain too. If two nodes come to one name, or two domains have it, neither
gets it. A node that is none of the site has its description for a name, with its GUID where others have the same, and so has
every node without `--site`.

The [site file](../reference/site-file.md) has two keys by which ports are known, each told once for a kind:

```yaml
kinds:
  host:
    ports: {"card{1..4}": 4}
    network: {"card{1..4}": {of: compute, rail: "{1..4}", device: "mlx5_{0..3}"}}
  switch:
    ports: {"sw{1..2}p1": 4, "sw{1..2}p2": 4}
    network:
      "sw{1..2}p1": {of: compute, joins: any, number: "{1,3}"}                # two cables that are split at one cage each
      "sw{1..2}p2": {of: compute, joins: any, number: "{2,4}"}
```

- **An adapter** is the port of its host whose `device` its description has after the host, or the port of that very name, as in
  `host-1/hca0`. If the site knows no such device, the adapter keeps its description for a name, and its cable is not compared. It
  does not get the name of the port that the site has at its place, as that would hide two that are swapped.
- **An adapter that names its host alone** is the host's only port in InfiniBand. If the host has several, it gets the name of the
  one that the site has at its place, and `not told` says so.
- **A switch's port** is the one with its `number`. If a kind has none, it is the port whose name ends in the number, and
  `not told` says so. If two names of a kind end in one number, as those of a cable that is split, no port of it is known.
- **A default description**, as `MT4129 ConnectX7 Mellanox Technologies`, is no name. `not told` has the number of such nodes.
  `rdma-ndd` gives each adapter of a Linux host its host's name and device.

## From flightpath

```
$ parliament serve site.yaml --simulators simulators.yaml ... --dir run
$ parliament routes run/networks/ib/routes --site site.yaml
```

This is for a [network inside](operator.md#networks-inside) called `ib`, which `simulators.yaml` gives `routes: true`.
`flightpath infiniband ib.yaml ... --dir run --routes` runs a fabric without a site, and has them in `run/ib/routes`.

flightpath writes the directory after each sweep in which OpenSM has set the routes. It is always a whole one.

## From a real fabric

**These commands were tried on simulated fabrics only.** Run them where a program may ask the fabric, as root. They read, and set
nothing: the fabric stays as it is.

```sh
ibnetdiscover > ibnetdiscover.txt

for lid in $(sed -n 's/^Switch.* port 0 lid \([0-9]*\) .*/\1/p' ibnetdiscover.txt); do ibroute $lid; done > opensm-lfts.dump
```

And where OpenSM runs, whose log and options may be in other places:

```sh
grep -hE '^routing_engine |tables configured on all switches|aths per VL|\. lane: ' \
  /etc/opensm/opensm.conf /var/log/opensm.log > opensm.txt
```

Where OpenSM runs with QoS, as dfsssp and lash need it, these are needed too:

```sh
cp /var/log/opensm-sl2vl.dump .

for lid in $(sed -n 's/^\[.*\](.*# lid \([0-9]*\) lmc .*/\1/p' ibnetdiscover.txt); do saquery --slid $lid PR; done > saquery.txt
```

- **`opensm-sl2vl.dump`** is written by OpenSM itself at the end of a sweep, into its `dump_files_dir`, if `log_flags` has 0x40.
  An old one tells of an old fabric. If it is not there and the options are not yours to change, the switches tell it, in one
  question for each two ports:

  ```sh
  sed -n 's/^Switch[^0-9]*\([0-9]*\) "S-\([0-9a-f]*\)".* port 0 lid \([0-9]*\) .*/\1 \2 \3/p' ibnetdiscover.txt |
  while read -r ports guid lid; do
    echo "Switch 0x$guid, base LID $lid, \"\""
    for out in $(seq "$ports"); do smpquery sl2vl "$lid" "$out" </dev/null; done |
      sed -n 's/^ports: in *\([0-9]*\), out *\([0-9]*\): |/\1 \2 : /; s/|/ /g; /^[0-9]/p'
  done > opensm-sl2vl.dump
  ```
- **`opensm-lfts.dump`** is what `ibroute` prints above. OpenSM writes one too, with the other dump, and either will do.
- **`saquery`** asks OpenSM for all paths of each adapter's port: some 560 bytes for each pair, which is 1 GB for 1300 ports.
- **`opensm.txt` without the engine that ran**: OpenSM keeps its log in a buffer, and the line may be in the file only much later.
  There are three ways, the best first:
  - `force_log_flush TRUE` in its options, or `-d2` on its command line, writes every line at once.
  - `kill -USR1` to OpenSM opens the log anew and so writes what is in the buffer. It changes no route. If `accum_log_file` is
    FALSE, it empties the log too, so do it only if that is not so.
  - If neither may be done, OpenSM's console has `Routing Engine` in what `status` prints. Write it as the log would:
    `echo ': updn tables configured on all switches' >> opensm.txt`.

  If the engine that was asked for is told and the one that ran is not, the exit code is 1.
- **UFM**: its OpenSM has its options in `/opt/ufm/files/conf/opensm/opensm.conf` and its log in `/opt/ufm/files/log/opensm.log`.
  `dump_files_dir` there says where the dumps are: by the manual of one release `/opt/ufm/files/log`, by that of another
  `/opt/ufm/files/`. We have read this in NVIDIA's manuals and have not tried it.
- **While OpenSM sweeps** the files may be of two states, and the report has faults that are none. Take them again if in doubt.
- **The files have the names** and GUIDs of all nodes of the fabric.

## In a check

| Exit code | |
|---|---|
| 0 | Every pair has a way, and the routes cannot deadlock. Where the engine that was asked for is told, it ran |
| 1 | A pair has no way, or the routes can deadlock or that cannot be told, as with adaptive routing. Or the engine that was asked for first did not run, or it is not told which one did |
| 2 | The command line or a file is wrong |

`tolerance` and `deviationAcceptedBy` of a [network](../reference/site-file.md#networks) change nothing here. They are for a
network that was built another way than it was meant to be, in cables or a blocking factor. A pair without a way and a deadlock
are faults of the routes, whatever the network was meant to be.

A slow pattern alone gives 0, and so does a cable that is missing or could not be compared: `parliament report --status` is for
what was intended. `--json` prints the same with all names, each cable as its two ends, and each figure exact, as `"71/132"`. A
list that is there and empty says that there is none, and `null` for `missing` and `extra` that there was no site to compare with.

What a program compares is a code. The text has other words for them, which may change.

| `why` of `faults` | The text has |
|---|---|
| `unreachable` | unreachable: no entry for the LID |
| `dead-end` | dead end: no cable at the port |
| `astray` | dead end: the port leads to another terminal, or to the switch itself |
| `loop` | loop |
| `detour` | longer than the shortest way |

| `none`, of a pattern, `effectiveBisection` or `deadlock` | The text has `cannot be told` and |
|---|---|
| `adaptive` | the engine may route adaptively, and this is for fixed ways. `engine` has its name |
| `no-way` | some pairs have no way |
| `too-large` | the fabric is too large |
| `few-ranks` | fewer than two ranks |
| `not-told` | the service levels or a row of an SL2VL table are not told |

## Size

The report on 1296 hosts at 90 switches takes less than a second, and 3 with their path records.
