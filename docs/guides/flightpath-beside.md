# A flightpath beside the site

Parliament runs [the networks of a site](operator.md#networks-inside) in its own process. They can run in a
[flightpath](https://github.com/sineferro/flightpath) of their own as well, on this computer or another: a flood of frames then
takes no processors from the site's time, and each of the two can be started again without the other. For a driver nothing else
changes. The status, the changes, the faults and the snapshots are parliament's in both.

## Set it up

Flightpath has a file of its own for each network. The enclosures, the ports and the cables in it must have the names that they
have in the site file, with the same `a` and `b`, and the site must have every cable that flightpath has. It may have more. Its
file of networks has the settings too, as taps and the programs of InfiniBand, [with the keys](operator.md#networks-inside) that
they have here:

```
flightpath serve --networks fabric.yaml --driven --dir fabric-run \
  --listen 0.0.0.0:8440 --cert fabric.crt --key fabric.key
```

`--driven` is needed. It makes the site the one that says which cables are in and what has power.

It runs all its networks in one process, without `--part`. Parliament speaks to one flightpath, and [a part of a split
one](https://github.com/sineferro/flightpath/blob/main/docs/guides/split.md) does not tell the others of cables and power. So it
is not taken, and its networks are `unknown` for `split`.

Copy `fabric-run/token` to where parliament runs, closed to all but its user, as with `chmod 600`. The file of `--simulators` then
says where the flightpath is, in place of `networks`:

```yaml
apiVersion: parliament/v0
kind: Simulators
flightpath:
  address: https://fabric.example:8440
  tokenFile: fabric-token
  ca: fabric-ca.crt
```

```
parliament serve site.yaml --simulators simulators.yaml
```

[The reference](../reference/simulators-file.md) has the keys. The site file says nothing of it, so a site runs in
either way. Give each flightpath to one site alone. Two sites would take it from each other again and again.

Parliament tells it all cables and all power at once, whenever one of them changes, and how the site's time goes. It tells it the
addresses and logins of the BMCs of the trays on NVLink too, as flightpath reads the ids of GPUs there. So they cross the network
between the two, and that is why an address that is not of this computer has to be `https`. Flightpath must reach these BMCs: for
nodes on loopback it has to run on this computer.

Parliament starts the networks, and each one that failed again after `restart`.

*It differs from networks in the process* in one thing: flightpath knows only the switches and hosts that a cable of its files is
meant for. So a plug can be moved to a switch without one, as a spare, only where the networks run in the process. Here the move
is refused as 409 `unknown-port`, and nothing changes. If flightpath has not been there yet since parliament began, nobody can
know: the move is done, and the plug is out for the networks.

## When it is lost

The site and its machines go on without it. Parliament asks it again each second until it answers, and tells it everything anew.
Until then:

- **Each network has the phase `unknown`**, with a `reason` and the same for people as `error`. The faults that the status has
  are the last that were heard of. The run is not valid, for `network-unknown`, and the event of that name is told once for each
  reason.
- **Faults of networks** are refused, or end, with `no-answer`. `networks/start` and `networks/period` answer 502 `no-answer`.
- **Snapshots and restores** are refused as `network-unknown`, and nothing was changed.
- **Cables and power** are acts of the site as ever. Flightpath hears of them once it is back.

| `reason` | What happened |
|---|---|
| `no-answer` | It is not there, or hangs for more than some seconds, or what is at the address is no flightpath |
| `out-of-step` | It began anew, or another program told it something. Parliament tells it all again within a second |
| `free` | It runs without `--driven`. Start it with that |
| `other-site` | It has a cable that the site file does not have. Compare the files |
| `refused` | It refused the token, or what it was told. `error` has the word |
| `split` | It runs one part of its networks, with `--part`. Run them whole, without that |

**What is lost** depends on what happened to it:

- If only the connection was gone, its networks went on with the cables and the power of before, and nothing is lost. It has
  `no-parent` in its own status meanwhile. Events that it still has are told once they are heard, or else what is another than
  before.
- If it ended, its faults are gone, each with a `network-fault` event `off`, and its switches learn addresses anew. What its
  networks own, as the partitions of NVLink, is in its `--dir`, and is there again. With another `--dir` it is lost.
- If parliament ended, flightpath goes on, and the next run finds its networks as they are, with their faults.

A site that goes at another scale than 1 may have a flightpath that refuses that. Its networks go on by the computer's clock, and
each has that as `trouble`.

## Snapshots

Parliament holds the networks still while it takes their part, at the instant of the machines' snapshots. The acts of the site
wait for it, so a snapshot is given up as `network-unknown` if that takes more than 5 seconds, and the site goes on. What
flightpath has to be told before takes no act's time, and has 10 seconds together with that. What
flightpath gives is in parliament's file, and only a flightpath takes it back: a snapshot of networks in the process is not one of
a flightpath beside it. Flightpath refuses faults for a network that is not up, and the restore is then refused as `network-down`,
before anything was changed.

If flightpath is lost or hangs in the middle of a restore, the site waits 10 seconds for it at most and then goes on. The machines
are those of the snapshot, and the networks may be so in part, or later. The restore is answered with `networks-not-restored`, and
there is a `network-unknown` event with the value `half-restored`. With `--from` the program ends with that. Restore once more
when the networks are up.
