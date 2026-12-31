# Getting started

This starts a small rack from nothing, takes its power away and gives it back, by hand and then as a scenario. The rack is
[examples/small-rack](../../examples/small-rack/rack.yaml): two shelves feed one busbar, each from a feed of its own, and four
trays hang on the busbar.

Each of the six is a process of [tyto](https://github.com/sineferro/tyto), which simulates one enclosure and its BMC. One tyto
knows nothing of the others. That the trays go dark when the shelves do is what parliament adds.

The hardware is a roost, which is a directory of files. This one is invented and beside the example, in
[examples/rack/roost](../../examples/rack/README.md#what-is-invented). The trays are cabled to each other in pairs, by an NVLink
port each.

You need Go 1.27 or newer, git, curl and jq, on Linux, macOS or a BSD.

## Get both programs

In an empty directory, where every command below is run too:

```sh
GOBIN=$PWD/bin go install github.com/sineferro/tyto@v0.17.0
git clone --depth 1 https://github.com/sineferro/parliament
go build -C parliament -o ../bin/ .
```

Parliament has packages of [flightpath](https://github.com/sineferro/flightpath) built in. With a tyto that lacks an act which
every site needs, `serve` ends with `the node's tyto is too old`.

## Start the site

Every BMC gets the accounts of one file, a `user:password:role` on each line:

```sh
(umask 077; echo 'admin:example-password-1:Administrator' > accounts)
```

`check` reads a site file, holds it to the platforms of the roost, and starts nothing:

```sh
bin/parliament check parliament/examples/small-rack/rack.yaml --roost parliament/examples/rack/roost
```

```
6 enclosures, 2 links
```

For a site whose [halls and racks the roost describes](../reference/site-file.md#places-that-the-roost-lays-out), as
[examples/hall](../../examples/hall/hall.yaml), it also says which slots are taken, which aisle takes the air of how many, and
what each loop feeds.

`serve` starts the six nodes and stays in the foreground:

```sh
bin/parliament serve parliament/examples/small-rack/rack.yaml \
  --tyto bin/tyto --roost parliament/examples/rack/roost --accounts accounts --dir run --listen 127.0.0.1:7080
```

Once it prints a line of JSON, the site is up. Go on in a second terminal, in the same directory. Parliament has an operator API,
whose token is in the run directory:

```sh
api=http://127.0.0.1:7080/v0
auth="Authorization: Bearer $(cat run/token)"
curl -s -H "$auth" $api/status | jq -c '.valid, .facts.buses.busbar.up, (.facts.enclosures | map_values(.ac))'
```

```
true
true
{"shelf-1":true,"shelf-2":true,"tray-1":true,"tray-2":true,"tray-3":true,"tray-4":true}
```

That token may do everything. For somebody who is only to look, `serve` takes [tokens that may only
read](operator.md#tokens-that-may-only-read).

The run is valid, the busbar is up, and every enclosure has AC. The first line is `false` where `serve` ran in this directory
before, as the site [goes on](operator.md#after-parliament-ended) with nodes that are new: add `--fresh` to begin anew.

## Look at a BMC

A tool under test talks to the BMCs themselves. `run/inventory` has the address and login of each. The BMCs sign their own
certificates, hence `-k`:

```sh
bmc=$(jq -r '.[] | select(.name == "tray-1") | .bmcs[0].redfish' run/inventory)
curl -sk -u admin:example-password-1 https://$bmc/redfish/v1/Systems/1 | jq -r .PowerState
```

```
On
```

## Take the feeds away

Switch off the first feed:

```sh
curl -s -H "$auth" $api/facts/feed -d '{"feed": "whip-1", "on": false}'
sleep 1
curl -s -H "$auth" $api/status | jq -c '.facts.buses.busbar.up, (.facts.enclosures | map_values(.ac))'
```

```
{"at":"2026-12-23T12:48:13.135151383Z"}
true
{"shelf-1":false,"shelf-2":true,"tray-1":true,"tray-2":true,"tray-3":true,"tray-4":true}
```

`shelf-1` is dark. The other shelf holds the busbar, so the trays run on. Now the second feed:

```sh
curl -s -H "$auth" $api/facts/feed -d '{"feed": "whip-2", "on": false}'
sleep 1
curl -s -H "$auth" $api/status | jq -c '.facts.buses.busbar.up, (.facts.enclosures | map_values(.ac))'
curl -sSk -u admin:example-password-1 https://$bmc/redfish/v1/Systems/1
```

```
{"at":"2026-12-23T12:48:14.854904694Z"}
false
{"shelf-1":false,"shelf-2":false,"tray-1":false,"tray-2":false,"tray-3":false,"tray-4":false}
curl: (56) Recv failure: Connection reset by peer
```

The busbar fell with its last shelf, and the trays with the busbar. The BMC of `tray-1` gives no answer.

## Give them back

One feed is enough. A BMC takes about 10 s to boot, so this waits for it:

```sh
curl -s -H "$auth" $api/facts/feed -d '{"feed": "whip-2", "on": true}'
until curl -sfk -o /dev/null https://$bmc/redfish/v1; do sleep 1; done
curl -sk -u admin:example-password-1 https://$bmc/redfish/v1/Systems/1 | jq -r .PowerState
curl -sk -u admin:example-password-1 https://$bmc/redfish/v1/Systems/1/Processors/GPU_0/Ports/NVLink_0 | jq .ActiveWidth
```

```
{"at":"2026-12-23T12:48:16.638458375Z"}
Off
0
```

The BMC is back and its host is off, as nobody has turned it on. A cable's link needs power at both ends, so the port
has a width of 0.

The events tell the order of it all. These are the busbar's and `tray-1`'s:

```sh
curl -s -H "$auth" $api/changes | jq -r '.changes[] |
  select(.key == "bus/busbar" or .enclosure == "tray-1" and .key == "node.power") | "\(.at[11:23]) \(.key) \(.value)"'
```

```
12:48:14.854 bus/busbar down
12:48:14.855 node.power ac-off
12:48:16.638 bus/busbar up
12:48:16.937 node.power standby
```

Ctrl-C in the first terminal stops the site and its nodes.

## The same as a scenario

[feed-loss.yaml](../../examples/small-rack/feed-loss.yaml) does the same in twelve steps, on all four trays and at ten times the
speed. It then presses the trays' power buttons, waits for the links, and checks the order of the events. `run` starts the site,
does the steps and stops the site:

```sh
bin/parliament run parliament/examples/small-rack/rack.yaml parliament/examples/small-rack/feed-loss.yaml \
  --tyto bin/tyto --roost parliament/examples/rack/roost --accounts accounts --dir run
echo $?
```

```
time=2026-12-23T12:48:50.283Z level=INFO msg="a step begins" step=0 name=faster
time=2026-12-23T12:48:50.443Z level=INFO msg="a step begins" step=1 name=first-feed
...
time=2026-12-23T12:48:55.865Z level=INFO msg="a step begins" step=11 name=in-order
0
```

The exit code is 0 where every step held. A step that fails ends the run with 1, and the last line says which and why. On a very
busy machine every step may hold and the run still end with 1 and `had ["late"]`: a node did a shared act more than 100 ms late,
by the wall's clock. Run it again when there is less to do.

## Then

- [Your own rack](your-own-rack.md): a platform, a network and a site of your own.
- [The site file](../reference/site-file.md): every key of it.
- [Scenarios](scenarios.md): the steps there are.
- [Running a site](operator.md): the options, the operator API, hosts that are virtual machines, and what makes a run valid.
  `standIns` in the status lists [what this rack's platforms do not show](../stand-ins.md).
- Roost's guides make a platform [by hand](https://github.com/sineferro/roost/blob/main/docs/guides/first-roost.md) or [from a
  capture](https://github.com/sineferro/roost/blob/main/docs/guides/author.md) of a real BMC.
