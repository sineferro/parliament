# Your own rack

This goes from a machine that you describe yourself to a rack of them that runs, with an InfiniBand network between them. It has
four parts: a platform, a network, a site file and the run.

You need Go 1.27 or newer, git, curl and jq, on Linux, macOS or a BSD. In an empty directory, where every command below is run:

```sh
GOBIN=$PWD/bin go install github.com/sineferro/tyto@v0.14.0
GOBIN=$PWD/bin go install github.com/sineferro/roost/cmd/roost@v0.8.0
GOBIN=$PWD/bin go install github.com/sineferro/flightpath@v0.2.0
git clone --depth 1 https://github.com/sineferro/parliament && go build -C parliament -o ../bin/ .
PATH=$PWD/bin:$PATH
```

A roost is read by three programs here: `roost`, `parliament` and `tyto`, each by the release of roost that it was built with.
The three above have the same one, as the first lines of `roost version`, `parliament version` and `tyto version` tell. With
another tyto let `tyto roost check` have the last word: a key that is newer than its release of roost passes the other two, as
the `kind` of a signal does with a tyto before v0.14.0.

## 1. A platform

A **platform** describes one model of hardware, in a directory of files that is called a roost. Do steps 1 to 4 of [roost's
guide](https://github.com/sineferro/roost/blob/main/docs/guides/first-roost.md) here. You then have the roost `site`, with a small
platform named `unit`.

If you have the real machine, roost can [capture its BMC](https://github.com/sineferro/roost/blob/main/docs/guides/capture.md) and
[make most of the files from that](https://github.com/sineferro/roost/blob/main/docs/guides/author.md). A capture has names,
addresses and serial numbers in it, so read there how it is sanitized.

A cable needs a port to go into. Give `unit` two, for its network adapters:

```sh
cat >> site/platforms/unit/hardware.yaml <<'END'
components:
  hca0: {kind: port}
  hca1: {kind: port}
links:
  hca0: {width: 4}
  hca1: {width: 4}
END
```

The network needs switches too. Take the invented one of parliament's example, which has the ports `p1` to `p6`:

```sh
cp -r parliament/examples/rack/roost/platforms/ibswitch site/platforms/
cp parliament/examples/rack/roost/machines/ibswitch.yaml site/machines/
roost check site && tyto roost check site
```

Both end with exit code 0 if they find nothing wrong.

## 2. A network

`flightpath make` writes a network with every cable, here for four machines with two adapters each:

```
$ flightpath make compute --roost site --hosts 4 --rails 2 --radix 6
compute: 4 hosts with 2 ports each, 6 switches (4 leaves, 2 spines), 16 cables
blocking factor 1:1; worst-case throughput 1
```

The file is `site/networks/compute.yaml`. [Flightpath's
guide](https://github.com/sineferro/flightpath/blob/main/docs/guides/cabling.md) has the other shapes.

## 3. A site file

`parliament make` puts the machines into a rack and the network between them:

```sh
parliament make my-rack --roost site --network compute --trays 4 --tray unit --switch ibswitch \
  --tray-ports 'hca{0..1}' --switch-ports 'p{1..6}'
```

The site file is `site/sites/my-rack.yaml`. Under `kinds` it has one entry for each part that a platform plays, which says what
parliament has to know of it: `tray` is of the platform `unit`, and its ports are the two that you added. `leaf` and `spine` are
both of `ibswitch`.

One thing is missing. A port has a link only while its machine is on, and parliament does not know how these platforms show that.
Add it to each kind:

```sh
sed -i.bak '/^    platform: /a\
    powered: {host.power: "on"}
' site/sites/my-rack.yaml
```

[The site file](../reference/site-file.md#kinds) has every other key of a kind, such as those for its power and its coolant.
Now check the site, and what its network is worth:

```
$ parliament check site/sites/my-rack.yaml --roost site
10 enclosures, 16 links
$ parliament report site/sites/my-rack.yaml --roost site
```

[The fabric report](fabric-report.md) explains the second. If a kind names a port that its platform does not have, both commands
say so and name the ports that it has.

## 4. The run

```sh
(umask 077; echo 'admin:example-password-1:Administrator' > accounts)
parliament serve site/sites/my-rack.yaml --tyto bin/tyto --roost site --accounts accounts --dir run --listen 127.0.0.1:7080
```

Once it prints a line of JSON, ten machines run. In a second terminal, in the same directory, pull a cable, and have the network
judged as it is then:

```sh
api=http://127.0.0.1:7080/v0
auth="Authorization: Bearer $(cat run/token)"
curl -s -H "$auth" $api/facts/path -d '{"path": "r1-tray-1/hca0", "out": true}'
curl -s -H "$auth" $api/status | bin/parliament report site/sites/my-rack.yaml --roost site --status /dev/stdin
```

The report now has `cables down` with the cable from `r1-tray-1/hca0` to `compute-leaf-1/p1`, and the command ends with exit code
1. Ctrl-C in the first terminal ends the site.

[Running a site](operator.md) has all that you can do to it, and [a lab of your own site](lab-site.md) gives its machines an
operating system.

## Compare it with a real cluster

Parliament was compared with no real cluster, and nothing here reads a whole one. You can compare some parts yourself.

| What | How |
|---|---|
| The plan of a cluster | Write its site file. `parliament report` judges the network by the plan alone |
| InfiniBand cables and routes | [`parliament routes DIR --site SITE`](routes-report.md) reads what `ibnetdiscover` and OpenSM say of the real one, and tells where it differs from the site file. We ran it only on files that simulated networks gave |
| What the BMC of one machine answers | `tyto roost compare` holds the simulated answers to a capture of the real ones |
| The PCI devices of one machine | `roost pci --against` holds a platform to the lists that `lspci` and `find` gave on the real one |

These cannot be compared today:

- The cables of Ethernet and of NVLink.
- Power, cooling, and where things stand.
- The firmware of many machines at once.
- Speed and time: how long a real machine takes to start, or how fast a real network is.
