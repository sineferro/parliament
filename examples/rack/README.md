# A rack with networks inside

Four compute trays with two GPUs each, two switch trays, four InfiniBand switches and two power shelves, all simulated, on one
machine:

- [tyto](https://github.com/sineferro/tyto) runs each of the twelve as a process with a BMC of its own, which answers Redfish.
- parliament starts them and holds what they share: two feeds, a busbar that either shelf can hold up, 16 NVLink cables in four
  cartridges, and 12 InfiniBand cables. [rack.yaml](rack.yaml) says what is where.
- The [networks inside](../../docs/guides/operator.md#networks-inside) are those of [simulators.yaml](simulators.yaml): the NVLink
  that the cables make, served as NMX-C, the protocol that a manager of such a rack asks for GPUs.

## Run it

You need Go 1.27, git, curl and jq, on Linux, macOS or a BSD. In an empty directory:

```sh
GOBIN=$PWD/bin go install github.com/sineferro/tyto@v0.18.0
for name in flightpath parliament; do git clone --depth 1 https://github.com/sineferro/$name; done
go build -C parliament -o ../bin/ .
(umask 077; echo 'admin:example-password-1:Administrator' > accounts)
bin/parliament serve parliament/examples/rack/rack.yaml --simulators parliament/examples/rack/simulators.yaml \
  --tyto bin/tyto --roost parliament/examples/rack/roost --accounts accounts --dir run --listen 127.0.0.1:7080
```

Once it prints a line of JSON, the rack is up, with every host on. It runs until Ctrl-C. The rest is for a second terminal, in the
same directory.

## Look at it

What parliament knows, over its API:

```sh
api=http://127.0.0.1:7080/v0
auth="Authorization: Bearer $(cat run/token)"
curl -s -H "$auth" $api/status | jq -c '.facts.feeds, .facts.buses, .facts.links[0], .networks.nvl'
```

A GPU, as the BMC of its tray shows it. `run/inventory` has the address of every BMC, and a BMC signs its own certificate, hence
`-k`:

```sh
bmc=$(jq -r '.[] | select(.name == "tray-1") | .bmcs[0].redfish' run/inventory)
gpu=https://$bmc/redfish/v1/Systems/1/Processors/GPU_0
curl -sk -u admin:example-password-1 $gpu | jq '.SerialNumber, .Oem'
curl -sk -u admin:example-password-1 $gpu/Ports/NVLink_0 | jq .ActiveWidth
```

The GPUs of the domain, by NMX-C. `buf` is only a client here, which Go fetches and builds the first time:

```sh
nmxc=$(curl -s -H "$auth" $api/status | jq -r .networks.nvl.nvlink.nmxc)
gpus() {
  go run github.com/bufbuild/buf/cmd/buf@v1.76.0 curl --schema flightpath/internal/nmxc/pb --protocol grpc --http2-prior-knowledge \
    http://$nmxc/nmx_c.NMX_Controller/GetGpuInfoList | jq -r '.gpuInfoList[] | "\(.gpuUid) \(.gpuHealth)"'
}
gpus
```

All eight are healthy. Pull a cartridge, and GPU 0 of each tray has lost one of its two links:

```sh
curl -s -H "$auth" $api/facts/path -d '{"path": "cartridge-1", "out": true}'
sleep 1
gpus
curl -sk -u admin:example-password-1 $gpu/Ports/NVLink_0 | jq .ActiveWidth
```

Four are `NMX_GPU_HEALTH_DEGRADED`, and the port of the tray has a width of 0. `"out": false` puts the cartridge back.

Swap a GPU for another. The BMC shows other numbers at once, and NMX-C has the new id a moment later:

```sh
curl -s -H "$auth" $api/operator/machine-replace -d '{"enclosures": ["tray-1"], "body": {"component": "gpu0"}}'
sleep 1
gpus
curl -sk -u admin:example-password-1 $gpu | jq '.SerialNumber, .Oem'
```

## InfiniBand

Each tray has two InfiniBand adapters, `hca0` cabled to `leaf-1` and `hca1` to `leaf-2`, and both leaves are cabled to `spine-1`
and `spine-2`. On Linux, with ibsim, OpenSM and the diagnostics of rdma-core, that fabric runs too. Add this to `simulators.yaml`,
with the paths that yours have:

```yaml
  ib:
    infiniband: {ibsim: /usr/bin/ibsim, umad2sim: /usr/lib/umad2sim/libumad2sim.so, opensm: /usr/sbin/opensm}
```

Start parliament again with it. Look at the links, pull a cable, and look again:

```sh
links() {
  env $(curl -s -H "$auth" $api/status | jq -r '.networks.ib.infiniband.environment | to_entries[] | "\(.key)=\(.value)"') \
    iblinkinfo -l | grep LinkUp
}
links
curl -s -H "$auth" $api/facts/path -d '{"path": "uplink-1-1", "out": true}'
sleep 1
links
```

The link from `leaf-1` to `spine-1` is gone, once for each end. `rack.yaml` has the name of every cable's path.

## The same as scenarios

A scenario starts a rack of its own, does its steps, checks what must hold after each, and stops the rack. The exit code is 0
where all of it held. On a machine that is very busy the run may end with `had ["late"]` and the exit code 1 although every step
held: the nodes got to an act too late. Run it again when there is less to do.

```sh
bin/parliament run parliament/examples/rack/rack.yaml parliament/examples/rack/cartridge.yaml \
  --tyto bin/tyto --roost parliament/examples/rack/roost --accounts accounts --dir run-scenario
```

- [cartridge.yaml](cartridge.yaml): a cartridge is pulled and put back.
- [cold-start.yaml](cold-start.yaml): both feeds go and return, the switches are turned on, then the trays, and every link comes
  up.
- [feed-loss.yaml](feed-loss.yaml): one feed goes and the rack stays up. Then the other shelf is turned off, and it does not.

## What is invented

All of it. The makers, models, serial numbers and readings are made up, in the shapes of the public Redfish schemas, and nothing
here is a model of a product or was compared with one. In particular:

- `Oem.Nvidia.MNNVLinkTopology.IBGUID` of a GPU is there because a client of the protocol looks for a GPU's fabric id in that
  place. The ids are made up, and tyto gives every tray, and every GPU that is swapped in, ids and serial numbers of its own.
- The width of a port, `ActiveWidth`, is 4 with the cable in and 0 without. `LinkStatus` is left out, as tyto cannot make it
  follow a cable.
- The InfiniBand adapters and switches are of no real model. Their GUIDs are flightpath's, and Redfish has none.
- What a tray, a switch or a shelf draws is one number with its host or output on, and another with it off. A shelf's does not
  follow what hangs on the busbar.
- A shelf's output is on again when AC returns. It is turned on and off as `/redfish/v1/Systems/1`, since tyto switches only a
  system.
- A BMC takes 10 s to boot, and a host a few seconds.

[roost](roost) holds the four platforms: `machines` has what each BMC shows, and `platforms` the hardware behind it. [Roost's
guide](https://github.com/sineferro/roost/blob/main/docs/guides/first-roost.md) explains the files, and [your own
rack](../../docs/guides/your-own-rack.md) is the way to a rack of platforms of your own.
