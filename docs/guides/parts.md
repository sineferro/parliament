# A site in parts

One parliament runs up to 4096 enclosures. A larger site runs in parts: each is a parliament of its own, with its machines, and
one parliament is above them all. A smaller site can be cut too, as where its machines are on several computers. A site that is
not cut needs nothing of this page.

Whoever drives the site speaks to the one above. It has the whole site: every machine, one order of events, the shared facts,
the graph, and one clock.

## Cut it

The site file is one, and the same for all. The file of `--simulators` says what runs where:

```yaml
apiVersion: parliament/v0
kind: Simulators
parts:
  p1:
    address: https://p1.example:8440
    tokenFile: p1-token
    ca: parts-ca.crt
  p2:
    address: https://p2.example:8440
    tokenFile: p2-token
    ca: parts-ca.crt
```

A part has the name of a pod in the [layout](../reference/site-file.md#places) of a hall, or that of a place: a rack, or a whole
hall. If two halls have a pod `p1`, write `hall-a/p1`. `of` lists what a part has if that is something else, or more:

```yaml
  left:
    address: unix:/run/left.sock
    tokenFile: left-token
    of: [rack-1, rack-2, hall-a/row-1]
```

What is in no part is run by the parliament above. Two parts may share feeds and loops, and cables may go from one to another. A
bus may not: what gives to it and what it feeds are in one part. The plug of a cable stays in its part too, and a move to another
is refused with `other-part`.

**The clocks of the computers have to agree**, within 25 ms, as with NTP or chrony: an act has one instant, and each part waits
for that by its own clock. Nothing here corrects a clock. If that of a part is further off, `status` has by how much as `clockOff`
of the part, and the run is in doubt as [`part-clock`](operator.md#when-a-run-is-valid). Until it is right, machines there go dark
too early or too late. How far off it is can be known only as well as the way is short: over one of 100 ms both ways, up to 125 ms
may not show.

Run each part with its name, the same site file and the same file of simulators. Of that it reads only what it has, so it needs no
token but its own. A part whose site file says something else of what it has takes nothing of the site, and is unknown there as
`other-files`. So is one with another name of the site, as the nodes have their identities from that: it is that of the site
file, and if you give `--name`, give it to all:

```
parliament serve site.yaml --simulators simulators.yaml --part p1 --listen 0.0.0.0:8440 \
  --cert p1.crt --key p1.key --token-file p1-token --tyto tyto --roost roost --accounts accounts
```

Then run the site, as without parts:

```
parliament serve site.yaml --simulators simulators.yaml
```

The order does not matter. A part waits for its site before it starts the time, and the site is ready once each part has been
heard and its nodes are up. If nothing is heard of a part for 30 s, the site goes on without it, and has it as
[lost](#when-a-part-is-lost) until it comes. With `--from` a snapshot it ends with 10 instead, as `not-joined`. An
[updraft](updraft-beside.md) and a [flightpath](flightpath-beside.md) are beside the site, one of each, and no part speaks to
them.

## What is where

- Acts on the shared facts, the schedule, the scale, snapshots and restores are the site's. A part refuses them with `driven`.
- A part answers all that only reads, for its own machines, and takes the [acts of its nodes](operator.md#acts-of-the-nodes).
  They show in the site.
- The file `inventory` of the site has every machine, those of a part once that was heard, at the addresses that the part gave
  them. To reach these from another computer, start the part with [addresses of its own](operator.md#where-the-bmcs-are). The
  file of a part has its own machines alone.
- `GET status` of the site has each of its `parts`, with its `state`. [`GET totals`](operator.md#totals) has the watts, the heat
  and the machines of each.

## When a part is lost

A part that does not answer is `unknown`, with `why`, and `since` when:

| `why` | What happened |
|---|---|
| `no-answer` | It is not there, or hangs, or what is at the address is no parliament |
| `out-of-step` | It began anew. It is told all within a second |
| `other-files` | It runs with another site file or another `--name`, or is cut otherwise. Give it the same |
| `other-parent` | Another site has it, and was heard in the last 3 s. Stop one of the two |
| `free` | It runs without `--part` |
| `refused` | It refuses the token, or its files cannot be read |

The event `part-unknown` tells of it, and the run is in
doubt until that is accepted. Its machines are `unknown` and not off: they go on, and so does the rest of the site. What they drew
last still counts, and [the totals](operator.md#totals) have it as `old`. An act of a node there is refused with `part-unknown`,
and so is `enclosures/start`. A part that hangs holds up what waits for it until it is lost, which takes
[a few seconds](../bounds.md#parts-of-a-site): an act on the shared facts is answered no sooner, though the machines of the other
parts are told in time. In a pause, and for a change of the scale, all wait.

Once it is back the part is told how things are by then, and not what happened in between: a feed that went off and on again
meanwhile never went off for its machines. The site reads what happened in the part, and `part-back` tells of that. What you
accepted meanwhile is accepted there too.

If the scale was changed while it was away, as by a pause, its machines went on at the old one. They are ahead of the site from
then on, or behind. The event `missed` tells of each, and the run is in doubt for that until a restore, which puts all at one
time. A machine of any site that did not hear of a change of the scale has the same.

If the program of the part began anew it starts its own nodes anew as well. Nodes that it is
[attached](../reference/site-file.md#enclosures) to have gone on.

If the site is lost, its parts go on at the same pace. A site that begins anew takes them over, once they have heard nothing
of the last one for 3 s. What went wrong in their machines and was not accepted, as a new run, is told to it as it comes.

## Snapshots

A snapshot of the site has all parts, at one instant, in one file. It does not say how the site was cut, so a site that is cut
otherwise can become it. Without one of its parts a site takes none, and a restore is refused before anything changes, both with
`not-joined`. A snapshot and a restore wait up to 10 s in all for the parts and for what runs
[beside the site](operator.md#snapshots). Where a part does not hold still by then, the restore is refused as `not-restored`, and
nothing has changed. A part that is lost after that leaves the site [half restored](operator.md#snapshots).
