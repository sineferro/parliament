# An updraft beside the site

Parliament works [the power and the heat of a site](power-and-heat.md) out in its own process. An
[updraft](https://github.com/sineferro/updraft) of its own can do so too, on this computer or another: a large plant then
takes no processors from the site's time, updraft can spread it over several processes, and each of the two can be started again
without the other. For a driver nothing else changes, and the numbers are the same. It is set up, lost and taken back as
[a flightpath](flightpath-beside.md) is, and a site may have both.

## Set it up

```
updraft serve --driven --listen 0.0.0.0:8450 --cert updraft.crt --key updraft.key --token-file updraft-token
```

`--driven` is needed. It makes the site the one that says what time it is and what the machines do. Updraft needs no roost: it
gets the plant from parliament, with what stands where.

Copy the file of the token to where parliament runs, closed to all but its user, as with `chmod 600`. The file of `--simulators`
then says where updraft is:

```yaml
apiVersion: parliament/v0
kind: Simulators
updraft:
  address: https://updraft.example:8450
  tokenFile: updraft-token
  ca: updraft-ca.crt
```

```
parliament serve site.yaml --simulators simulators.yaml
```

[The reference](../reference/simulators-file.md) has the keys. `networks` or `flightpath` may stand beside `updraft`. Give each
updraft to one site alone. Two sites would take it from each other again and again.

**A plant of more than 16384 devices** is refused at the start, as updraft's snapshots have room for no more. Leave `updraft` out
of the file there: then the plant is worked out in parliament's process, which has no such limit.

**In parts.** Updraft can have halls and pods worked out by other processes, with `--pod`, as [its
guide](https://github.com/sineferro/updraft/blob/main/docs/guides/pods.md) says. Parliament speaks to the one that is driven, and
does not know of the others. If updraft marks something as older, since a part does not answer, `GET /v0/plant` has it under
`old`. A part that hangs holds up updraft for twice its `--pod-timeout`. Leave that at 5 s or less, as updraft itself counts as
lost if it does not answer for 15 s.

## What a step is

Each step has a number and goes to updraft with what the machines draw, how their air and their coolant go, and what the site
switched since the last one. The answer has what comes to the machines and which breakers opened. The site does not wait for it:
acts, answers and the networks go on, and the machines keep what they were told last. A step that takes long makes the next one
late, with [`plant-late`](power-and-heat.md#what-happens-in-a-step). Updraft may be so far away that a step takes some hundred
milliseconds. Then give it a slower site, or have it closer.

What comes of an act may come some steps later. The site waits up to 30 s of its time for a feed or a loop to be what updraft
said that it would be, before it takes over what the plant has.

## When it is lost

The site and its machines go on without it, with the last inlets, coolant, feeds and caps that they were told. No machine is
switched off because updraft is gone. Parliament asks it again each second until it answers. Until then:

- **`GET /v0/plant` has `unknown`**, with the reason. The rest of the answer is as it was last seen, and `at` has since when.
- **The run is not valid**, for `plant-unknown`, until updraft is back and [that is accepted](operator.md#when-a-run-is-valid).
  The event of that name is told once for each reason.
- **Acts on the plant** answer 502 `no-answer`, and come to nothing. One that updraft may have done, as only its answer is
  missing, is taken back with the rest: updraft gets its last snapshot again, and the acts since then.
- **Snapshots and restores** are refused as `plant-unknown`, and nothing was changed. A plant that may have become the snapshot
  all the same is made what it was at that moment, before its next step.
- **Feeds, loops and machines** are acts of the site as ever. Updraft hears of them once it is back.

| `unknown` | What happened |
|---|---|
| `no-answer` | It is not there, or hangs for more than 15 seconds, or what is at the address is no updraft |
| `out-of-step` | It began anew, or another program told it something. Parliament tells it all again within a second |
| `free` | It runs without `--driven`. Start it with that |
| `refused` | It refused the token or the plant, or a part of it is lost. `error` of the event has its word |

**If only a part of it is lost**, as it [runs in parts](https://github.com/sineferro/updraft) itself, the steps go on. What that
part has stands as it was last known: `GET /v0/plant` lists it in `old`. The run is not valid meanwhile, for `plant-old`, and is
again once the part is back.

**What is lost** depends on what happened to it:

- If only the connection was gone, updraft has its plant still, and nothing is lost. A step whose answer did not come is asked for
  again by its number, and is not done twice. The time in between is made up for, up to a minute.
- If updraft began anew, it gets the plant, its last snapshot and the acts since then. Parliament asks for such a snapshot every
  30 seconds and after each act of the site. The temperatures are those of that snapshot, and what the site switched meanwhile
  comes with the next step.
- If parliament ended, updraft waits, and the next run on the same `--dir` goes on with the plant that it has. If the file of the
  plant is another by then, what stands in both goes on. An enclosure that stands elsewhere now begins at rest.

## Snapshots

One instant holds for the machines, the networks and the plant, and the file says of which step each part is. A part of another
step is refused. The site's is refused as `plant-unknown` if updraft does not answer, and as `no-snapshot` if it refuses
to give one. Only an updraft takes the plant's
part back: one of a plant in parliament's process is not one of an updraft beside it, and such a restore is refused as
`other-plant`. That is found out before anything is changed.

The plant is restored first. If updraft is lost in the middle of that, or hangs for 10 seconds, the restore is refused as
`plant-unknown`, no machine was touched, and updraft gets the plant of before once it is back.
