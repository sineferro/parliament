# Groups

[A lab](lab.md) of several racks can be too large for one computer. So the lab runs each rack in a pod of its own, and parliament
with its networks in one more. In compose each has a container of its own. What runs together is called a **group** here.

```yaml
racks: 2
trays: 18
together: rack
```

Parliament then writes three StatefulSets: `lab` for parliament, and `lab-r1` and `lab-r2` for the racks. You write no addresses.
Parliament writes them into the site file that the lab uses, and does not change yours.

## Choose the size

`together` says what a group is. It names the kind of a place in the [site file](../reference/site-file.md#places):

| `together` | A group is | Use it |
|---|---|---|
| `site` | Nothing: everything runs with parliament | When one computer has room for all |
| `rack` | One rack | In most labs of several racks. This is the default if more than one rack has enclosures |
| `row`, `pod` or another kind | Everything in such a place | For few large computers. Your site file has to have places of that kind. `pod` is then a part of a data center, and not a Kubernetes pod |
| `device` | One enclosure | For many small computers, or to have each node fail by itself |

If an enclosure is in no place of that kind, it runs with parliament.

The default is `site` where groups are not possible: if machines have no `ethernet`, or if the site has nodes that run elsewhere.

## What changes

- **You need `secrets/node-token` and `secrets/node-read-token`**, and in Kubernetes the keys of these names. All groups and
  parliament share them. By the second, parliament reads for [whoever may only read](operator.md#tokens-that-may-only-read). The
  token of parliament's API stays with parliament.
- **The BMCs in Kubernetes** have the same Services as before. In compose they are at the ports of their group, such as
  `lab-r2:10001`, and `compose.yaml` lists them.
- **Machines need `ethernet: true`**, because groups have no bridge in common. The switches run with parliament, and each group
  sends the frames of its machines there.
- **The ports of the machines do not follow a new address.** They lead to the address of the lab file, which is also in
  `groups/*/machines`.
- **Only a group with machines** needs devices, a volume and `NET_ADMIN`. With `ethernet` the pod of parliament needs them too.
  All other groups can run in a namespace with the Pod Security level `restricted`.
- **The inventory** does not have the `macs` of these nodes. For a platform of your own it cannot say whether the BMC has IPMI
  either, and says `unknown`.

Time, feeds and cables work across groups as they do within one. Parliament also passes on [the acts of the
nodes](operator.md#acts-of-the-nodes), such as an update that hangs.

## When a group fails

If a group's pod goes away, it is as if a computer had failed. It is no power cut.

1. After 5 s, or up to 10 s more, parliament reports the group's enclosures as `lost`. The rest of the site runs on.
2. Kubernetes starts the group again. Its nodes are new, and parliament gives them the feeds and cables as they are now.
3. `why` says `new-run` until you [accept](operator.md#accepting-a-run) that.
4. The machines keep their disks. They are off, unless `powered` is on.

To try a power cut, turn off a feed instead.

## Use a network that you trust

Parliament speaks no TLS to the nodes yet, so their token crosses the network as plain text. The machines' frames cross it
without encryption too, and the switches take a frame from whoever sends it to them. The NetworkPolicy lets only the pods of the
lab reach both, if the cluster's network enforces it. In compose every container on the project's network reaches them.

The lab's own machines reach neither, whatever `network` says: rules in the pod of parliament drop what they send to UDP port 8433
and to the TCP ports of the nodes' operator APIs, from 15001 on. They drop it for every address, so with `internet: true` no
machine reaches such a port outside either.

Do not spread the groups of a lab over several clusters or the internet.
