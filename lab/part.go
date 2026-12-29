// SPDX-License-Identifier: BSD-3-Clause

package lab

import (
	"fmt"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
)

// names is what the objects of a lab are called in one of the two forms that it is written in.
type names struct {
	Name    string // the lab's
	Compose bool   // by compose, and not in Kubernetes
}

// Object is the name of what runs a group, and of what runs parliament for "".
func (n names) Object(group string) string {
	name := n.Name
	if n.Compose {
		name = "lab"
	}
	if group != "" {
		name += "-" + group
	}
	return name
}

// Host is the name by which a group is reached.
func (n names) Host(group string) string {
	if n.Compose {
		return n.Object(group)
	}
	return fmt.Sprintf("%s-0.%s-groups", n.Object(group), n.Name)
}

// Host is the name by which a group is reached in Kubernetes.
func (l *Lab) Host(group string) string { return names{Name: l.file.Name}.Host(group) }

// shared is what every template gets.
type shared struct {
	names
	Registry, Tag string
	Made          bool // the racks are the lab's own, and not a site of the user's
	Grouped       bool // there are groups
	Ethernet      bool
	Namespace     bool // the machines reach the pods around the lab
	Internet      bool
	HandsOut      bool   // the lab gives the machines their addresses
	Memory, Disk  int    // of a machine
	Model         string // of a machine's network card, "" for tyto's own
	Slots         map[int]fileSlot
	Powered       bool
	Roost         string

	Reached  []*Enclosure // the machines of the whole lab
	Forwards []Forwards

	LastOperator int // the last port of an operator API in any group

	Address   netip.Prefix // the lab's own on the machines' network
	Gateway   netip.Addr   // the same, without the length
	Subnet    netip.Prefix
	Broadcast netip.Addr
	Netmask   string
}

func (l *Lab) shared(in names) shared {
	f := &l.file
	last := 0
	for _, e := range l.bmcs() {
		if e.Group != "" {
			last = max(last, e.Operator())
		}
	}
	return shared{
		names: in, Registry: f.Images.Registry, Tag: f.Images.Tag,
		Made: f.Site == "", Grouped: len(l.Groups) > 0,
		Ethernet: f.Ethernet, Namespace: f.Network == namespace, Internet: f.Internet, HandsOut: f.handsOut(),
		Memory: f.Memory, Disk: f.Disk, Model: f.Card, Slots: f.Slots, Powered: f.Powered, Roost: f.Roost,
		Reached: l.machines, Forwards: l.forwards, LastOperator: last,
		Address: l.address, Gateway: l.address.Addr(), Subnet: l.address.Masked(), Broadcast: broadcast(l.address),
		Netmask: net.IP(net.CIDRMask(l.address.Bits(), 32)).String(),
	}
}

// broadcast is the last address of an IPv4 network.
func broadcast(p netip.Prefix) netip.Addr {
	last := p.Masked().Addr().As4()
	for i, one := range net.CIDRMask(p.Bits(), 32) {
		last[i] |= ^one
	}
	return netip.AddrFrom4(last)
}

// Part is what one Kubernetes pod runs, or one container of compose. There is the main part, which has parliament, and one for
// each group. The main part runs all enclosures that are in no group.
//
//	                              Wired            Disks      Keeps
//	main, and there is no group   if made or VMs   if Wired   yes
//	main, beside groups           if any has VMs   if VMs     yes
//	a group                       if VMs           if VMs     if VMs
//
// VMs is that the part has virtual machines, made that the racks are the lab's own. With a provisioner no part has Disks.
type Part struct {
	shared
	Group    string       // "" for the main part
	Dir      string       // of its settings
	BMCs     []*Enclosure // that it runs
	Machines []*Enclosure // those of them with a virtual machine

	Wired  bool // has a network for machines. Any other part needs no device, no root and no capability
	Disks  bool // makes the machines' disks with the image's system
	System bool // its machines are to have that system, wired or not
	Keeps  bool // has what is to outlive its containers: the site's facts, or disks
	Serves bool // answers DHCP
	Learns bool // takes the addresses of its machines from what they send, for the ports that lead to them

	KVM      bool
	KVMGroup int
	Network  string // a network of the user's that it joins, "" for none
	Uplink   string // the port of the switches that leads out, "" where they are not here
	Networks bool   // has networks that the user wants inside
	Carries  string // the network of the site whose cables carry the machines' frames, "" as Uplink
	Switches string // where they are, for the frames of its machines, "" where it has none or the switches are here
	Relay    string // the DHCP server that the machines' requests are handed to, "" for none

	Secrets []string // what the user brings, by the names of the files
	Config  []string // the files in Dir, but for site.yaml and those of the machines

	CPU       int // the thousandths of a processor that it asks for
	PodMemory int // the MiB that it takes
	Volume    int // the MiB of its volume
}

// LastBMC is the last port of its BMCs.
func (p Part) LastBMC() int { return bmcPorts + len(p.BMCs) }

// RelayNamespace is where the server of Relay is.
func (p Part) RelayNamespace() string {
	_, namespace, _ := strings.Cut(p.Relay, ".")
	return namespace
}

func (l *Lab) newPart(s shared, group string) Part {
	f := &l.file
	p := Part{shared: s, Group: group, Dir: "config"}
	all := l.bmcs()
	for _, e := range all {
		if e.Group == group {
			p.BMCs = append(p.BMCs, e)
			if e.VM {
				p.Machines = append(p.Machines, e)
			}
		}
	}
	main, vms := group == "", len(p.Machines) > 0
	// A lab without groups is set up for machines before it has any, but for a site of the user's.
	ready := vms || !s.Grouped

	switch {
	case !main:
		p.Dir = "groups/" + group
		p.Wired = vms
	case s.Grouped:
		p.Wired = len(s.Reached) > 0 // the way out of the switches is here, whoever runs the machines
	default:
		p.Wired = vms || s.Made
	}
	p.System = f.Provisioner == "" && ready
	p.Disks = p.Wired && p.System
	p.Keeps = main || vms
	p.Serves = main && s.HandsOut && len(s.Reached) > 0
	p.Learns = main && vms && len(s.Forwards) > 0
	if f.KVM && ready {
		p.KVM, p.KVMGroup = true, f.KVMGroup
	}
	switch {
	case main:
		p.Uplink, p.Carries, p.Networks = l.uplink, l.carries, l.Networks != nil
		if f.named() {
			p.Network = f.Network
		} else {
			p.Relay = f.Provisioner
		}
	case p.Wired && s.Ethernet && s.Compose:
		p.Switches = s.Host("") + ":8433"
	case p.Wired && s.Ethernet:
		p.Switches = s.Name + "-ethernet:8433"
	}
	p.Secrets = l.secrets(&p)
	p.Config = p.config()
	p.size(len(all) - len(p.BMCs))
	return p
}

func (l *Lab) secrets(p *Part) []string {
	if p.Group != "" {
		all := []string{"accounts", "node-token", "node-read-token"}
		if p.Disks {
			all = append(all, "user-data")
		}
		return all
	}
	all := []string{"accounts", "token", "tls.crt", "tls.key"}
	if p.Grouped {
		all = append(all, "node-token", "node-read-token")
	}
	if p.Disks || p.Wired && !p.Grouped {
		all = append(all, "user-data")
	}
	if l.attached {
		all = append(all, "attach-tokens")
	}
	return all
}

func (p *Part) config() []string {
	all := []string{"env"}
	if p.Wired {
		all = append(all, "links", "machines", "rules.nft")
	}
	if p.Serves {
		all = append(all, "dhcp.conf")
	}
	switch {
	case p.Uplink != "" || p.Networks:
		all = append(all, "networks.yaml")
	case p.Switches != "":
		all = append(all, "ports")
	}
	if p.Group != "" {
		all = append(all, "nodes")
	}
	return all
}

// size is what the part asks for, beside so many enclosures of other parts. A machine takes its own memory, what was seen
// beside it, and the code that emulation keeps. A node takes what its platform has in it, which only the roost says, so one
// of the user's has room for a large one.
func (p *Part) size(others int) {
	bmcs, machines := len(p.BMCs), len(p.Machines)
	node, beside := 128, 96
	if p.Made {
		node = 48
	}
	if !p.KVM {
		beside += 256
	}
	p.CPU = 30*bmcs + 500*machines
	p.PodMemory = 64 + node*bmcs + (p.Memory+beside)*machines
	if p.Group == "" {
		p.CPU += 250 + 5*others
		p.PodMemory += 192
	}
	if p.Ethernet && p.Wired {
		p.CPU += 250
		p.PodMemory += 64
	}
	p.Volume = 1024 + 2*p.Disk*machines // each machine has two disks
}

// whole is what the templates get that are of all parts.
type whole struct {
	shared
	Of          string // what the lab is of, in words
	BMCs        []*Enclosure
	HasSwitches bool // of the lab's own
	Main        Part
	Parts       []Part   // the main one first
	Secrets     []string // those of all parts
	LastBMC     int      // the last port of one in any group
}

func (l *Lab) newWhole(in names) whole {
	s := l.shared(in)
	w := whole{shared: s, BMCs: l.bmcs(), HasSwitches: len(l.switches) > 0, Main: l.newPart(s, ""), LastBMC: bmcPorts}
	if w.Of = fmt.Sprintf("the %d enclosures of %s", len(l.trays), filepath.Base(l.file.Site)); s.Made {
		w.Of = fmt.Sprintf("%d x %d trays", l.file.Racks, l.file.Trays)
	}
	w.Parts = []Part{w.Main}
	for _, group := range l.Groups {
		p := l.newPart(s, group)
		w.Parts = append(w.Parts, p)
		w.LastBMC = max(w.LastBMC, p.LastBMC())
	}
	for _, p := range w.Parts {
		for _, name := range p.Secrets {
			if !slices.Contains(w.Secrets, name) {
				w.Secrets = append(w.Secrets, name)
			}
		}
	}
	return w
}

// Keys is those of the Secret that has the lab's name, in words.
func (w whole) Keys() string {
	keys := slices.DeleteFunc(slices.Clone(w.Secrets), func(name string) bool { return strings.HasPrefix(name, "tls.") })
	last := len(keys) - 1
	return strings.Join(keys[:last], ", ") + " and " + keys[last]
}
