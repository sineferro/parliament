# Stand-ins

What parliament assumes, where nobody has shown what a real rack does or where a platform does not show it. Nothing in parliament
was compared with a real site. A stand-in is no fault, and a run with stand-ins can be
[valid](guides/operator.md#when-a-run-is-valid).

`standIns` in the status of a site gives these words for each kind of enclosure that the site has:

| Word | What is so |
|---|---|
| `a-cable-moves-in-2-s` | It has a link. How long the plug of a real one is out depends on who moves it |
| `ac-is-not-told` | It names no feed, so its node is not told of AC. `facts/enclosure` refuses to pull it, and a feed or a bus that goes changes the site's facts alone |
| `delivers-while-it-has-ac` | It feeds a bus and does not show whether it delivers |
| `card-is-dark-without-power` | It has a link at a network card, which has no carrier while `powered` does not hold. A real one may keep it on standby power |
| `deployment-id-is-its-own` | Each node has a deployment id of its own. Whether the enclosures of a real rack share one is not known |
| `feed-is-not-shown` | It has several feeds, each with a source of its own, and its node does not show which of them is lost. Parliament goes by what the node answered when it was told |
| `leak-is-not-told` | It has no leak detector, so its node is not told of a leak |
| `loop-is-not-told` | A loop of coolant serves it, and it names no `flows`, so its node is not told what the loop does |
| `loop-stays-without-it` | It feeds a loop of coolant, and the loop stays as acts set it, whatever becomes of the enclosure: `facts/loop` loses it. What flows and how warm it is nobody works out, but in a site with a [plant](#power-and-heat) |
| `link-returns-with-power` | A link comes up by itself once both ends have power |
| `load-is-not-read` | It does not show what it draws |
| `loss-and-delay-are-not-told` | It has a link, and its node does not learn what the cable loses or how long it takes. What a real port makes of a bad cable, as a narrower link or errors that it counts, is not known |
| `moved-cable-is-down-inside` | It has a link in an InfiniBand or NVLink that [runs inside](guides/operator.md#networks-inside). A plug that is moved to another port of the same network leaves its link down there until it is back, though the site has the link up at the new port |
| `position-is-not-told` | Its node does not learn where it sits, which its BMC may show otherwise |
| `powered-while-it-has-ac` | It has a link and does not show whether its ports have power |
| `reset-is-not-told` | It sits in another enclosure, and is not told when that one holds it in reset: its kind has no `perst`, or the other's no `releasesPerst`. Or its kind has a `perst` and it sits in none, so its node keeps the value that it begins with |
| `serial-is-not-told` | It sits in another enclosure and names no [`part`](reference/site-file.md#the-card-in-a-slot) of it, so that one does not show its numbers |
| `share-is-even` | It feeds a bus with others, and is told an equal part of the draw. How real ones share is not known |
| `share-is-not-told` | It feeds a bus, and does not learn how much of the draw is its own |
| `short-reset-is-missed` | It is told when what it sits in holds it in reset, as far as readings show it. A reset that begins and ends between two of these, as a restart of a server may give, is not told |

**If the node of an enclosure is gone**, that says nothing of the hardware, as it is only the end of a simulator:

- Whether the enclosure delivers to a bus stays as the node said it last. So a shelf that had no AC when it was last read delivers
  again only once its node is back. A shelf that was never read, or whose kind names no `delivers`, delivers while it has AC.
- Whether it holds what sits in it in reset stays as the node said it last too. If its AC fell since, it holds it until its node
  is back. Of one that was never read nothing is told.
- Its links are down.

## Power and heat

A site that names a [plant file](guides/power-and-heat.md) has more of them:

- **How fast a room warms or cools** is good for no plan. [Which way it goes](guides/power-and-heat.md#what-the-plant-says) is.
- **An aisle that is not contained** is 1.2 m deep. Neither a site nor a roost says how deep it is, so it is among the `invented`
  numbers of `check` and of `GET /v0/plant`.
- **A plant that comes to no rest** begins at 22 C, everywhere in it.
- **A machine that tells one draw for all of its cords** shares it evenly among those that have power.
- **A machine that does not tell the speed of its fans** has them at full speed while it has power.
- **Which circuit of a machine hangs on which loop** goes [by the names of the loops](guides/power-and-heat.md).
- **A machine is told a change** of 0.2 K or 1 % of a flow, and none that is smaller. Both are invented.
- **A machine that breathes from the other side** than the rest of its rack stands by itself in the open room.
- **A machine outside of every hall with a layout** has air of its own, and no room gets warm of it. One in a place that is in
  such a hall and has no `at` there is refused.
- **An enclosure that sits in another** is left out, as the readings of that one have its watts and its heat.
- **A cap on a machine with a node** is shared alike by the parts that take it, however busy each is, and comes a step or two
  and a tick of the machine after the plant gave it.
- **An enclosure that names no feed** has power always, and no feed of the plant carries it.
- **A bus** has no breaker and loses nothing. What is drawn from it is drawn again by the enclosures that feed it.
- **The water of the building** is a number of each loop and air handler. Nothing warms it.
- **A loop is lost to its machines** when no pump of it runs, and it is theirs again when one does. A loop that flows and is too
  warm is not lost.
- **The water of a door, an air handler and a pump unit** has no leak in the plant.

## What the other projects assume

- [updraft's list](https://github.com/sineferro/updraft/blob/main/docs/stand-ins.md) is of the power and the heat.

- [flightpath's list](https://github.com/sineferro/flightpath/blob/main/docs/stand-ins.md) is of the networks, also of those that
  run inside parliament.
- [cuckoo's list](https://github.com/sineferro/cuckoo/blob/main/docs/stand-ins.md) is of the simulated network card.
- What tyto assumes of a machine is in `runValidity` of each node, as [its guide
  says](https://github.com/sineferro/tyto/blob/main/docs/guides/serve.md#read-the-runs-validity).
