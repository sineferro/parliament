# The trays of a lab

The trays that [a lab](lab.md) makes are of the platform `tray` in [images/roost](../../images/roost). We invented this platform.
It is not a model of a product. Its BMC has:

| | |
|---|---|
| Power | On, off, shutdown, restart, power cycle and NMI, by Redfish and by IPMI |
| Boot | The targets `Pxe`, `UefiHttp`, `Cd`, `Hdd`, `Usb` and `BiosSetup`, each `Once` or `Continuous`, by UEFI only, and a boot order. The boot device of IPMI is the same setting |
| Virtual media | One slot, `Managers/1/VirtualMedia/1`, for an image by HTTP or HTTPS. A machine sees it as a drive |
| Console | Serial over LAN: `ipmitool -I lanplus -H lab -p 10001 -U admin -P PASSWORD sol activate` |
| Firmware | Three parts, by `SimpleUpdate` and by both ways of push |
| The state, inside a machine | A port that Linux has as `/dev/virtio-ports/tyto.state`. A program in the machine reads its parts, power, firmware and faults there as lines of JSON, and hears of each change |

It shows one processor with two cores, and 2 GiB of memory. **The memory that it shows does not follow `memory` in the lab file**,
because all trays have the same description.

**When the power of the rack comes back**, a tray's BMC starts again and the tray stays off until a tool turns it on, also if it
was on before. That is how this platform is made. There is no setting for it, and Redfish does not show it. A lab's
[switches](lab.md#ethernet-switches) start by themselves.

It has no sensors, no event log, no event service and no BIOS settings. It shows no `LastResetTime`, neither for the system
nor for the manager.

## Update firmware

An image is one line of text with a newline at its end, so `echo tray-bios-1.1 > image` makes one. The BMC knows an image by its
SHA-256, which [images.yaml](../../images/roost/platforms/tray/images.yaml) lists. The name of the file does not matter.

| Part in `FirmwareInventory` | Images | Runs the new version after |
|---|---|---|
| `BIOS` | `tray-bios-1.0`, `tray-bios-1.1` | A restart of a host that is on: `ForceRestart`, `GracefulRestart` or `PowerCycle`. Or off and then on |
| `BMC` | `tray-bmc-1.0`, `tray-bmc-1.1` | A reset of the manager. The BMC is then away for 30 s |
| `CPLD` | `tray-cpld-1.0`, `tray-cpld-1.1` | AC off and on, by `facts/enclosure` or by the feed of the rack |

Every part begins at 1.0 each time the lab starts. In [a site of your own](lab-site.md) you can give the platform `bundle: b2`,
which begins at 1.1.

This raises the BIOS of a tray that is on. Run it in a container for tools on the lab's network:

```sh
bmc() { at=$1; shift; curl -sk -u admin:example-password-1 "https://lab:10001/redfish/v1/$at" "$@"; }
echo tray-bios-1.1 > image
bmc UpdateService/update --data-binary @image                 # 202 and a task, which writes it in 3 s
sleep 4
bmc Systems/1/Actions/ComputerSystem.Reset -H 'Content-Type: application/json' -d '{"ResetType": "ForceRestart"}'
bmc UpdateService/FirmwareInventory/BIOS                      # "Version":"1.1"
```

The BMC takes any other image too, but the task then ends as `Exception` with `ImageVerificationFailed`.

**If the BMC fetches an image itself**, by `SimpleUpdate` with an `ImageURI` or as virtual media, it reaches only what the lab's
pod may reach:

| The lab | The BMC reaches |
|---|---|
| `network: none`, or a tray in [a group](lab-groups.md) | Nothing, until a policy of your own allows it |
| `network: namespace` | The lab's namespace |
| With a provisioner | The provisioner's namespace too |
| `internet: true` | The internet too |

## Break an update or a BMC

Parliament hands [acts](operator.md#acts-of-the-nodes) to the simulated trays. Here `api` is the function from
[a lab in five minutes](lab.md#start-it):

```sh
# the next update stops while it writes. The answer has an id, by which it goes on
api operator/update-stall -d '{"enclosures": ["r1-tray-01"], "body": {"phase": "apply"}}'
api operator/update-stall-clear -d '{"enclosures": ["r1-tray-01"], "body": {"id": 1}}'
api "operator/updates?enclosure=r1-tray-01"
# the BMC refuses the next update with 400. With unknown-image it takes the update, and the task fails
api operator/update-refuse -d '{"enclosures": ["r1-tray-01"], "body": {"form": "bad-image"}}'
# change a version behind the tool's back, at once
api operator/machine-firmware -d '{"enclosures": ["r1-tray-01"],
  "body": {"component": "bios", "firmware": "fw", "slot": "active", "version": "1.1"}}'
# Redfish hangs until you set its state to up. crashed refuses connections. With "for": "1m" it ends by itself
api operator/surface-set -d '{"enclosures": ["r1-tray-01"], "body": {"controller": "bmc", "surface": "redfish", "state": "stuck"}}'
# take the power from one tray; false gives it back
api facts/enclosure -d '{"enclosure": "r1-tray-01", "out": true}'
```

To take the power from the whole rack, turn off its feed `r1-feed` with `facts/feed`. A tray has no feed of its own.
