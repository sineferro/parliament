# KVM for the machines of a lab

By default QEMU runs the machines of [a lab](lab.md) in software. This works on any computer. KVM is faster, but the lab then
needs `/dev/kvm`:

```yaml
kvm: true
```

With `kvm: true` the lab does not start if it cannot open `/dev/kvm`, and says why. With `kvm: false` it never uses the device,
even if it is there.

## Is it worth it?

This is the time from the power button to SSH, for Debian 13 with 2 processors and 1 GiB, measured on one computer inside a
virtual machine:

| | First boot | Later boot | Processors in use | QEMU's memory |
|---|---|---|---|---|
| Software, one machine | 46 s | 33 s | 1.4 to 1.5 | 760 to 810 MiB |
| Software, four at once | 62 s | 52 s | 5.0 of 6 | 750 to 800 MiB each |
| KVM, one machine | 21 s | 24 s | 1.3 to 1.5 | 460 to 490 MiB |
| KVM, four at once | 23 s | 25 s | 4.0 to 4.2 | 450 to 510 MiB each |

Software is enough if your test turns machines on and looks at them. Use KVM if you work inside the machines, or if you have more
machines than half of your processors.

## Let the lab open the device

QEMU runs as user 1000 in the container, and this user has to be able to open `/dev/kvm`.

### Docker as root

You need to do nothing. The lab finds the group of the device by itself.

### Kubernetes

The base asks for `devic.es/kvm`, so [the device plugin](lab.md#what-the-cluster-needs) has to give it. On some distributions only
a group may open the device. Then write the number of that group into the lab file:

```yaml
kvm: true
kvmGroup: 992
```

`stat -c %g /dev/kvm` on a node prints the number. All nodes that may run the lab need the same number. In kind, ask in the node's
container: `docker exec kind-control-plane stat -c %g /dev/kvm`.

### Containers without root

The group of the device does not exist inside such a container. It does not help to be in the group yourself, and `--group-add`
does not help either. An administrator has to do one of these:

1. Give you the number of the group. Nobody else gets anything by it:

   ```sh
   echo "$USER:$(stat -c %g /dev/kvm):1" | sudo tee -a /etc/subgid
   systemctl --user restart containerd
   ```
2. Open the device to every local user, by this rule of udev: `KERNEL=="kvm", GROUP="kvm", MODE="0666"`
