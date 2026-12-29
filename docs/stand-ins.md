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

## What the other projects assume

- [flightpath's list](https://github.com/sineferro/flightpath/blob/main/docs/stand-ins.md) is of the networks, also of those that
  run inside parliament.
- [cuckoo's list](https://github.com/sineferro/cuckoo/blob/main/docs/stand-ins.md) is of the simulated network card.
- What tyto assumes of a machine is in `runValidity` of each node, as [its guide
  says](https://github.com/sineferro/tyto/blob/main/docs/guides/serve.md#read-the-runs-validity).
