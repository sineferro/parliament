# A lab of your own site

[A lab](lab.md) can run a [site file](../reference/site-file.md) of yours, with your racks, power shelves and cables, on platforms
from your own roost. A roost is a directory with the data of the hardware that tyto simulates.

```yaml
apiVersion: parliament/v0
kind: Lab
site: rack.yaml
roost: my-rack
```

`site` is a file, and its path starts at the lab file. `roost` is a name: of a directory beside `secrets/` in compose, and of a
PersistentVolumeClaim in Kubernetes. Without `roost` the lab uses the roost of its image, which is tyto's test roost with
[a tray and a switch](../../images/roost).

The lab gives each BMC a port, in the order of the names as texts, so `tray-10` comes before `tray-2`. `compose.yaml` lists the
ports. In Kubernetes each BMC also has a Service, such as `bmc-tray-2`. A name has at most 58 characters, because the name of a
Service has at most 63.

A site without machines needs no device, no root and no capability. Its namespace may have the Pod Security level `restricted`. It
does not need `user-data` either.

## Cards

`card` in the lab file is for the network card that the lab's network is at. That is the first by name of those that are in a
cable of your site, if there is one. Otherwise it is `host.cable.1`. A port that the site names and has in no cable is one that
is out, so the lab refuses `card` if `host.cable.1` is such a port.

## Bring your roost

`parliament lab` reads your site file as [`check`](../reference/site-file.md#what-comes-from-the-roost) does. If the file leaves
the widths of ports to the platforms, give it the roost too, as `--roost my-rack`. It writes nothing of the roost into the lab.

**The tyto of the image reads the roost**, and refuses a key that is newer than the release of roost that it was built with.
`docker run --rm IMAGE tyto --version` names that release. A node that refuses its platform does not start, and the lab ends with
what it said.

Keep private data out of images and out of the site file. The site file goes into a ConfigMap, which others may be able to read.

**In compose** the lab mounts the directory `my-rack` and does not write to it. It may be a symbolic link. The lab runs as another
user, so open the files with `chmod -R a+rX my-rack` and close a directory above them.

**In Kubernetes** the lab mounts the claim `my-rack`. Fill it once, by a pod that you delete afterwards. For its
image take the tag that `statefulset.yaml` of your lab has:

```sh
kubectl -n lab apply -f - <<END
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: my-rack}
spec: {accessModes: [ReadWriteOnce], resources: {requests: {storage: 100Mi}}}
---
apiVersion: v1
kind: Pod
metadata: {name: fill}
spec:
  securityContext: {runAsUser: 1000, runAsGroup: 1000, runAsNonRoot: true, fsGroup: 1000, seccompProfile: {type: RuntimeDefault}}
  containers:
  - name: fill
    image: ghcr.io/sineferro/parliament:dev
    imagePullPolicy: IfNotPresent
    command: [sleep, infinity]
    securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: [ALL]}}
    volumeMounts: [{name: roost, mountPath: /roost}]
  volumes: [{name: roost, persistentVolumeClaim: {claimName: my-rack}}]
END
kubectl -n lab wait --for=condition=Ready pod/fill
(cd my-rack && tar -c -- *) | kubectl -n lab exec -i fill -- tar -C /roost -x
kubectl -n lab delete pod fill --grace-period=1
```

Do the same after you change the roost. The lab reads it at its next start.

## Machines

An enclosure has a machine if its `vm` is `vm-NAME.yaml`, where NAME is its own name:

```yaml
  tray-1: {kind: tray, at: r1/3, vm: vm-tray-1.yaml}
```

The lab writes that file. `memory`, `disk`, `kvm`, `powered`, `network` and `ports` of the lab file count for these machines as in
any lab.

- A machine is always x86-64, whatever the platform is.
- It has as many disks as the platform has drives, and boots from the first. The lab asks for room for two.
- If a platform shows no EthernetInterface, all its machines have the same MAC. Then only one of them can be on the network.
- The lab refuses a machine whose name is only a number, or a number with one of `w d h m s` after it, such as `12` or `5m`, and
  the names `infinite` and `ignore`, because its DHCP server would read that as something else. With `dhcp: false` such a name
  works.

## Ethernet switches

With `ethernet: true` the machines use the switches and the cables of your site. `uplink` names the port that leads out of the
lab:

```yaml
ethernet: true
uplink: leaf-1/swp64
```

The site says which cables these are, by a [network](fabric-report.md) of Ethernet that both the switches and the cards are in:

```yaml
networks:
  lan: {technology: Ethernet 25}
kinds:
  tray: {platform: host, ports: {host.cable.1: 1}, network: {host.cable.1: {of: lan}}}
  leaf: {platform: switch, ports: {"swp{1..63}": 1}, network: {"swp{1..63}": {of: lan, joins: any}}}
```

- The uplink is a port of a switch that the kind of the switch leaves out of its `ports`.
- A machine's card is the first port of its kind, by name, that is a [network card](../reference/site-file.md#kinds), as
  `host.cable.1`.
- Your roost needs a platform with Ethernet ports, such as [the switch of the image](../../images/roost).
- The names of these ports have letters, digits and `. _ : / -` only.

## Nodes that run elsewhere

An enclosure with `attach` runs somewhere else, so the lab gives it no port and no Service. Put the tokens of these nodes into
`secrets/attach-tokens`, in the form of [`--attach-tokens`](operator.md#options-of-serve). In Kubernetes they are the key
`attach-tokens` of the Secret. You also need a policy that lets the pod reach these nodes.

## Large sites

- Kubernetes takes no site file over 1 MiB. Over 256 KiB, use `kubectl apply --server-side`. A
  [repeat](../reference/site-file.md#repeat) keeps the file short. In a lab with [groups](lab-groups.md) parliament writes every
  enclosure out, with about 200 bytes for each.
- The pod is ready when every BMC answers. It has ten minutes for that.
- The base asks for 128 MiB of memory for each node, because the lab cannot see what your platforms need.

One rack of 35 enclosures and 1296 links, without machines, was measured on one computer:

| Processors that the container may use | Every BMC answers after | Power of the whole rack off and on |
|---|---|---|
| 6 | 5 s | Not tried |
| 4 | 8 s | The site stays `valid` |
| 2 | 13 s | The site stays `valid` |
| 1 | 28 s | The site stays `valid` |
| 0.5 | 56 s | The site stays `valid` |
| 0.3 | 117 s | Up to 0.6 s late, so the site is no longer `valid` |
| 0.2 | Never. A node did not start within 2 minutes, and the lab ended | |

So this rack needs one processor and starts faster with four. It used about 3 GiB of memory.

**Faster time needs more processors.** A [scenario](scenarios.md) that turned on all trays of this rack at once held at scale 1
with six processors. At scales 4 and 10 it was `late`. With 32 processors it held at scale 10.
