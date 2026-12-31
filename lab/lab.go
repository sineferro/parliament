// SPDX-License-Identifier: BSD-3-Clause

// Package lab writes what runs a site of simulated racks, with virtual machines, in Kubernetes or by compose.
//
// A lab file is read as a file. The Lab is worked out from it and from its site: what there is, and which group runs it. The
// templates get neither, but each Part of the lab and the whole of them, whose fields newPart and newWhole fill.
package lab

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/files/yamlfile"
	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/internal/plain"
	"github.com/sineferro/parliament/site"
)

const (
	maxMachines   = 999 // the ports of the machines go up in steps of 1000
	maxPorts      = 10
	bmcPorts      = 10000 // the n-th BMC by name of a part is at this and n
	operatorPorts = 15000 // likewise the operator API of a node in a group
	hostPorts     = 20000 // the k-th port of machine n is at this, 1000 k and n

	longest = 58 // of an enclosure's name, as a Service's has 63 characters, and `host-` before it
)

// Lab is a lab file read, and what follows from it for the site as a whole.
type Lab struct {
	Groups   []string  // what runs in containers of its own, by name. Without any, all runs beside parliament
	Networks *Networks // nil for none of the user's

	file      file
	siteText  []byte
	site      *site.Site             // the user's, nil for none
	platforms func(*site.Site) error // what completes a site of the user's own, nil for none
	attached  bool                   // whether the site has nodes that run elsewhere
	trays     []*Enclosure
	switches  []*Enclosure // that the lab makes. Those of the user's site are among the trays
	machines  []*Enclosure // the trays with a virtual machine
	address   netip.Prefix // the lab's own on its machines' network, and the length of that
	uplink    string
	carries   string // the network of the site that ethernet is, "" for none
	together  string
	forwards  []Forwards
}

// Enclosure is one that the lab runs.
type Enclosure struct {
	Name     string
	Rack     string // with Unit, where it is in a site that the lab makes
	Unit     int
	Platform string
	Bundle   string
	Group    string     // the one that runs it, "" for parliament itself
	BMC      int        // its port in the pod
	VM       bool       // whether it has a virtual machine
	Machine  int        // the number of that, from 1
	Address  netip.Addr // of the machine
	Card     string     // the port of the machine that its cable is at
}

// HostPort is the port of the pod that leads to f's port of the machine.
func (e *Enclosure) HostPort(f Forwards) int { return f.Base + e.Machine }

// LearnedBy is the port by which lab-machines finds the machine in the map of the rules.
func (e *Enclosure) LearnedBy() int { return hostPorts + e.Machine }

// Operator is the port of the node's operator API, where it runs in a group.
func (e *Enclosure) Operator() int { return operatorPorts + e.BMC - bmcPorts }

// Options is what tyto is told of the node beside its name and its ports.
func (e *Enclosure) Options() string {
	options := "--platform " + e.Platform
	if e.Bundle != "" {
		options += " --bundle " + e.Bundle
	}
	if e.VM {
		options += " --vm /etc/lab/vm-" + e.Name + ".yaml"
	}
	return options
}

// madeNetwork is the network of the lab's own switches, as templates/site.yaml has it.
const madeNetwork = "ethernet"

// firstCard is the network card of the lab's own trays, and the one that a site has that says nothing of its cards.
var firstCard = statekey.Unplugged("host", "1").String()

// Interface is the Id of the machine's network card as its BMC has it, which Card ends with.
func (e *Enclosure) Interface() string {
	return statekey.Key(e.Card).Name()
}

// Forwards is a port of the machines and the ports of the pod that lead to it, one for each machine.
type Forwards struct{ Port, Base, First, Last int }

// Read reads a lab file, and the files of the site and of the networks that it names, which are relative to dir. What the lab
// file breaks is ErrForm, and what the site file breaks site's errors; any other error is of reading them. version is the
// program's own, whose images the lab has if that is a release and the file names no other. platforms is as for site.ReadWith, of
// that file.
func Read(r io.Reader, dir, version string, platforms func(*site.Site) error) (*Lab, error) {
	f, err := readFile(r, version)
	if err != nil {
		return nil, err
	}
	l := &Lab{file: *f, uplink: f.Uplink, together: f.Together}
	var made racks
	if f.Site == "" {
		made = f.makeRacks()
		l.trays, l.switches, l.uplink = made.Trays, made.Switches, made.Uplink
		if l.uplink != "" {
			l.carries = madeNetwork
		}
	} else {
		l.platforms = platforms
		if err := l.own(dir); err != nil {
			return nil, err
		}
	}
	if err := l.number(); err != nil {
		return nil, err
	}
	if f.Site == "" {
		b := &bytes.Buffer{}
		if err := templates.ExecuteTemplate(b, "site.yaml", made); err != nil {
			return nil, err
		}
		l.siteText = b.Bytes()
	}
	if err := l.readNetworks(dir); err != nil {
		return nil, err
	}
	return l, l.group()
}

// leaseForm is what dnsmasq reads in a dhcp-host as the time of a lease, or as an order, and not as a name.
var leaseForm = regexp.MustCompile(`^([0-9]+[wdhms]?|infinite|ignore)$`)

// own takes the enclosures of the user's site that run here, in the order in which parliament gives them their ports.
func (l *Lab) own(dir string) error {
	name := l.file.Site
	if !filepath.IsAbs(name) {
		name = filepath.Join(dir, name)
	}
	text, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("site: %w", err)
	}
	s, err := site.ReadWith(bytes.NewReader(text), l.platforms)
	if err != nil {
		return yamlfile.At(l.file.Site, err)
	}
	l.siteText, l.site = text, s
	joined := map[[2]string]bool{} // the ports that are in a cable, by enclosure
	for _, link := range s.Links {
		joined[[2]string{link.A.Enclosure, link.A.Component}] = true
		joined[[2]string{link.B.Enclosure, link.B.Component}] = true
	}
	cabled := l.file.Ethernet || l.file.Card != "" // the network card has to be known by its name
	for _, name := range slices.Sorted(maps.Keys(s.Enclosures)) {
		e := s.Enclosures[name]
		if e.Attach != "" {
			l.attached = true
			continue
		}
		where := l.file.Site + ": enclosures." + name
		if len(name) > longest {
			return broken(where, "a name of more than %d characters, which no Service can have", longest)
		}
		t := &Enclosure{Name: name, VM: e.VM != ""}
		if t.VM && e.VM != "vm-"+name+".yaml" {
			return broken(where+".vm", "the lab writes that file, so it is vm-%s.yaml", name)
		}
		ports := s.Kinds[e.Kind].Ports
		for _, port := range slices.Sorted(maps.Keys(ports)) {
			if t.Card == "" && site.IsCard(port) && (l.file.Ethernet || joined[[2]string{name, port}]) {
				t.Card = port
			}
		}
		if t.VM && !l.file.Ethernet && l.file.Card != "" && t.Card == "" {
			if t.Card = firstCard; ports[firstCard] != 0 { // a port of the site without a cable is one that is out
				return broken(where, "card needs a network card that is in: %s is a port of its kind and in no cable", firstCard)
			}
		}
		if t.VM && cabled && t.Card == "" {
			return broken(where, "ethernet needs a network card, as %s, among the ports of its kind", firstCard)
		}
		if t.VM && cabled && !plain.IsWord(t.Card) {
			return broken(l.file.Site+": kinds."+e.Kind+".ports", "%q is not "+plain.NotWord, t.Card)
		}
		if t.VM && l.file.handsOut() && leaseForm.MatchString(name) {
			return broken(where, "dnsmasq takes this name for a time or a word of its own: name it otherwise, or set dhcp: false")
		}
		l.trays = append(l.trays, t)
	}
	if len(l.trays) == 0 {
		return broken("site", "it has no enclosure that runs here")
	}
	if l.uplink == "" {
		return nil
	}
	name, port, _ := strings.Cut(l.uplink, "/")
	e, there := s.Enclosures[name]
	if _, cabled := s.Kinds[e.Kind].Ports[port]; !there || port == "" || cabled {
		return broken("uplink", "%q is not a switch of the site and a port that its kind leaves out of ports", l.uplink)
	}
	return l.carried(s, e.Kind)
}

// carried finds the network that the switch of the uplink is in, which has to have the cards of the machines too.
func (l *Lab) carried(s *site.Site, kind string) error {
	for _, port := range slices.Sorted(maps.Keys(s.Kinds[kind].Network)) {
		p := s.Kinds[kind].Network[port]
		switch {
		case p.Joins == "" || !strings.HasPrefix(p.Technology, "Ethernet ") || p.Network == l.carries:
		case l.carries != "":
			return broken("uplink", "%s has the switch in two networks of Ethernet, %s and %s", l.file.Site, l.carries, p.Network)
		default:
			l.carries = p.Network
		}
	}
	if l.carries == "" {
		return broken("uplink", "%s has the switch in no network of Ethernet: say so in network of kinds.%s", l.file.Site, kind)
	}
	for _, t := range l.trays {
		kind := s.Enclosures[t.Name].Kind
		if t.VM && s.Kinds[kind].Network[t.Card].Network != l.carries {
			return broken(l.file.Site+": kinds."+kind+".network", "%s is not of %s, as the cards of the machines are",
				t.Card, l.carries)
		}
	}
	return nil
}

// number gives each machine its number and its address, and the ports that lead to it.
func (l *Lab) number() error {
	text := l.file.Address
	if text == "" {
		text = "10.77.0.1/24"
	}
	prefix, err := netip.ParsePrefix(text)
	if err != nil || !prefix.Addr().Is4() {
		return broken("address", "%q is not an IPv4 address and a length", text)
	}
	if own := prefix.Addr(); own == prefix.Masked().Addr() || own == broadcast(prefix) {
		return broken("address", "%s is the first or the last address of its network, which are nobody's own", text)
	}
	address := prefix.Addr()
	if address.IsLoopback() || address.IsMulticast() || address.As4()[0] == 0 {
		return broken("address", "%s is not an address that a network of machines can have", text)
	}
	l.address = prefix
	for _, t := range l.trays {
		if !t.VM {
			continue
		}
		address = address.Next()
		// The last address of a network is its broadcast.
		if !prefix.Contains(address.Next()) {
			return broken("address", "%s has no room for more than %d machines after it", text, len(l.machines))
		}
		l.machines = append(l.machines, t)
		t.Machine, t.Address = len(l.machines), address
	}
	f := &l.file
	switch n := len(l.machines); {
	case n > maxMachines:
		return broken("site", "%d machines are more than %d", n, maxMachines)
	case n == 0 && f.Ethernet:
		return broken("ethernet", "it is for machines, and there are none")
	case n == 0 && f.Card != "":
		return broken("card", "it is for machines, and there are none")
	case n == 0 && len(f.Slots) > 0:
		return broken("slots", "they are for machines, and there are none")
	case n == 0 && f.Site != "" && (f.Network != noNetwork || f.KVM || f.Powered):
		return broken("site", "no enclosure of it has a vm, and network, kvm and powered are for those")
	}
	for k, p := range f.Ports {
		if base := hostPorts + 1000*k; len(l.machines) > 0 {
			l.forwards = append(l.forwards, Forwards{Port: int(p), Base: base, First: base + 1, Last: base + len(l.machines)})
		}
	}
	return nil
}

// bmcs is all that has one, in the order of the names and so of the ports.
func (l *Lab) bmcs() []*Enclosure { return slices.Concat(l.trays, l.switches) }
