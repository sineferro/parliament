// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/report"
	"github.com/sineferro/flightpath/topology/routes"
	"github.com/sineferro/flightpath/topology/words"

	"github.com/sineferro/parliament/site"
)

// names is what a report calls the nodes of a fabric, which has its own ids for them.
type names struct {
	label     map[string]string         // of each node
	at        map[string]site.End       // what of the site each node is, as far as that is known: a switch, or an adapter's port
	port      map[string]map[int]string // of an enclosure that is a switch, by number
	far       map[site.End]site.End     // the other end of each cable of the site
	adapter   map[string]bool
	terminals []string
}

var (
	lastDigits = regexp.MustCompile(`[0-9]+$`)
	unnamed    = regexp.MustCompile(`^$|Mellanox Technologies`) // what the firmware says of a node that nobody named
)

// name gives each node the site's name if what it calls itself has that in it, as leaf-1, tray-1/hca0 or host-1 mlx5_0 do. A name
// that two nodes have is neither's. It gives what the site and the nodes leave open.
func (n *names) name(p routes.Parts, s *site.Site) (open []words.Note) {
	n.label, n.at, n.adapter = map[string]string{}, map[string]site.End{}, map[string]bool{}
	n.port, n.far = map[string]map[int]string{}, map[site.End]site.End{}
	about, far, said := map[string]string{}, map[string]routes.Cable{}, map[string]int{}
	var nodes []string // the switches first
	for _, x := range p.Switches {
		nodes, about[x.Name] = append(nodes, x.Name), x.Description
	}
	for _, t := range p.Terminals {
		nodes, about[t.Name], n.adapter[t.Name] = append(nodes, t.Name), t.Description, true
	}
	for _, c := range p.Cables {
		far[c.A.Node], far[c.B.Node] = c, routes.Cable{A: c.B, B: c.A}
	}
	for _, id := range nodes {
		said[about[id]]++
	}
	for _, id := range nodes {
		if n.label[id] = about[id]; about[id] == "" || said[about[id]] > 1 {
			n.label[id] = strings.TrimSpace(about[id] + " " + id)
		}
	}
	if s != nil {
		open = n.ofSite(nodes, about, far, s)
	}
	for _, t := range p.Terminals {
		n.terminals = append(n.terminals, n.label[t.Name])
	}
	return open
}

func (n *names) ofSite(nodes []string, about map[string]string, far map[string]routes.Cable, s *site.Site) (open []words.Note) {
	for _, l := range s.Links {
		a, b := bare(l.A), bare(l.B)
		n.far[a], n.far[b] = b, a
	}
	claims, device, who := map[site.End]int{}, map[string]string{}, enclosures(about, s)
	for _, id := range nodes {
		var e site.End
		if e.Enclosure, device[id] = who(about[id]); e.Enclosure != "" && n.adapter[id] {
			e.Component = plug(s, s.Enclosures[e.Enclosure].Kind, device[id], far[id].A.Port)
		}
		n.at[id] = e
		claims[e]++
	}
	tell := func(why, name string) { open = append(open, words.Note{Why: why, Names: []string{name}}) }
	for _, id := range nodes {
		e := n.at[id]
		if claims[e] > 1 && (e.Component != "" || !n.adapter[id]) {
			e, n.at[id] = site.End{}, site.End{}
		}
		switch {
		case e.Enclosure == "" && unnamed.MatchString(about[id]):
			tell("which nodes of the site these are, as they have a default description", id)
		case e.Enclosure == "":
			tell("which nodes of the site these are", n.label[id])
		case !n.adapter[id]:
			n.label[id] = e.Enclosure
			kind := s.Enclosures[e.Enclosure].Kind
			by, guessed := ports(s, kind)
			n.port[e.Enclosure] = by
			if needs := "kinds." + kind + ".network.*.number"; by == nil {
				tell("the ports, as the names of two end in one number, without "+needs, e.Enclosure)
			} else if guessed {
				tell("the numbers of the ports: taken to be those that their names end in, without "+needs, e.Enclosure)
			}
		case e.Component != "":
			n.label[id] = text(e)
		case device[id] != "":
			tell("which port these are, as no network.device of their host is so called", n.label[id])
		default:
			at, _ := n.site(far[id].B)
			if by := n.far[at]; by.Enclosure != e.Enclosure || claims[by] > 0 {
				tell("which port of their host these are, as they name the host alone", n.label[id])
			} else {
				n.label[id] = text(by)
				tell("which port of their host these are, as they name the host alone: they have the name of the port that "+
					"the site has there, and two that are swapped are not seen", text(by))
			}
		}
	}
	return open
}

func bare(e site.End) site.End { return site.End{Enclosure: e.Enclosure, Component: e.Component} }

// enclosures finds the first word of a node's description that names an enclosure, and the word after it. Hosts add their domain
// and may write capitals. Where two domains have one name, it is nobody's.
func enclosures(about map[string]string, s *site.Site) func(string) (box, rest string) {
	domains, two := map[string]string{}, map[string]bool{}
	find := func(description string) (box, domain, rest string) {
		words := strings.FieldsFunc(description, func(c rune) bool { return strings.ContainsRune(" ;:/", c) })
		for i, w := range words {
			box, domain, _ := strings.Cut(strings.ToLower(w), ".")
			if _, ok := s.Enclosures[box]; ok {
				return box, domain, strings.Join(words[i+1:min(i+2, len(words))], "")
			}
		}
		return "", "", ""
	}
	for _, description := range about {
		if box, domain, _ := find(description); domain != "" {
			two[box] = two[box] || cmp.Or(domains[box], domain) != domain
			domains[box] = domain
		}
	}
	return func(description string) (string, string) {
		box, _, rest := find(description)
		if two[box] {
			return "", ""
		}
		return box, rest
	}
}

// network is the one that a port of a kind is of, and whether it may be of InfiniBand. Where the site tells none of a kind, its
// ports are one by themselves.
func network(s *site.Site, kind, port string) (string, bool) {
	if len(s.Kinds[kind].Network) == 0 {
		return "of " + kind, true
	}
	of := s.Kinds[kind].Network[port].Network
	family, err := cabling.Family(s.Networks[of].Technology)
	return of, of != "" && (family == "InfiniBand" || err != nil) // what is not known may be
}

func infiniband(s *site.Site, kind string) []string {
	ports := words.Keys(s.Kinds[kind].Ports)
	return slices.DeleteFunc(ports, func(port string) bool { _, ok := network(s, kind, port); return !ok })
}

// plug is the port of a host that is at a port of a device, or has the device's name. A host with one port needs to tell none.
func plug(s *site.Site, kind, device string, number int) string {
	all := infiniband(s, kind)
	if device == "" && len(all) == 1 {
		return all[0]
	}
	for _, name := range all {
		if p := s.Kinds[kind].Network[name]; device != "" && p.Device == device && max(1, p.Number) == number {
			return name
		}
	}
	if device != "" && slices.Contains(all, device) {
		return device
	}
	return ""
}

// ports is those of a switch by the numbers that the site tells or, where it tells none, by those that their names end in. It is
// nil where two have the same, as those that a cable is split to: then no name can be trusted.
func ports(s *site.Site, kind string) (by map[int]string, guessed bool) {
	all, k := infiniband(s, kind), s.Kinds[kind]
	guessed = !slices.ContainsFunc(all, func(name string) bool { return k.Network[name].Number > 0 })
	by = map[int]string{}
	for _, name := range all {
		number := k.Network[name].Number
		if guessed {
			number, _ = strconv.Atoi(lastDigits.FindString(name))
		}
		if number > 0 && by[number] != "" {
			return nil, guessed
		} else if number > 0 {
			by[number] = name
		}
	}
	return by, guessed
}

// site is the port of the site that an end is, and whether that is known.
func (n *names) site(e routes.End) (site.End, bool) {
	at := n.at[e.Node]
	if !n.adapter[e.Node] {
		at.Component = n.port[at.Enclosure][e.Port]
	}
	return at, at.Component != ""
}

func (n *names) end(e routes.End) string {
	if n.adapter[e.Node] {
		return n.label[e.Node]
	} else if at, ok := n.site(e); ok {
		return text(at)
	}
	return fmt.Sprintf("%s port %d", n.label[e.Node], e.Port)
}

func (n *names) cable(c routes.Channel) report.Cable {
	return report.Cable{A: n.end(c.From), B: n.end(c.To)}
}

// other says whether what is at the far end of a cable is not what should be, as far as it is known.
func other(is, should site.End) bool {
	return is.Enclosure != "" && is.Enclosure != should.Enclosure || is.Component != "" && is != should
}

// compare holds the cables of the site against those of the fabric, and the other way, each by what is known of its ends. Of
// the site it takes the networks that the fabric has a node of, or all of InfiniBand if it knows none.
func (n *names) compare(p routes.Parts, s *site.Site) (missing, extra *Compared) {
	there := map[site.End]site.End{} // what is at the other end
	missing, extra = new(Compared), &Compared{Cables: len(p.Cables)}
	for box, by := range n.port {
		for _, port := range by {
			there[site.End{Enclosure: box, Component: port}] = site.End{Enclosure: "no cable"}
		}
	}
	for _, c := range p.Cables {
		a, okA := n.site(c.A)
		b, okB := n.site(c.B)
		there[a], there[b] = b, a
		differs := func(e, is site.End) bool { far, ok := n.far[e]; return !ok || other(is, far) }
		switch {
		case okA && differs(a, b) || okB && differs(b, a):
			extra.Differ = append(extra.Differ, n.cable(routes.Channel{From: c.A, To: c.B}))
		case !okA:
			extra.Untold = append(extra.Untold, n.end(c.A))
		case !okB:
			extra.Untold = append(extra.Untold, n.end(c.B))
		}
	}
	extra.Compared = extra.Cables - len(extra.Untold)
	found, nets := map[string]bool{}, map[string]bool{}
	for _, e := range n.at {
		if e.Enclosure == "" || found[e.Enclosure] {
			continue
		}
		found[e.Enclosure] = true
		kind := s.Enclosures[e.Enclosure].Kind
		if _, passes := n.port[e.Enclosure]; !passes && len(s.Kinds[kind].Network) == 0 {
			continue // its other ports may be of anything
		}
		for _, port := range infiniband(s, kind) {
			net, _ := network(s, kind, port)
			nets[net] = true
		}
	}
	in := func(e site.End) bool {
		net, ok := network(s, s.Enclosures[e.Enclosure].Kind, e.Component)
		return ok && (len(nets) == 0 || nets[net])
	}
	for _, l := range s.Links {
		a, b := bare(l.A), bare(l.B)
		if !in(a) && !in(b) {
			continue
		}
		missing.Cables++
		switch {
		case there[a] == b:
			missing.Compared++
		case other(there[a], b) || other(there[b], a):
			missing.Compared++
			missing.Differ = append(missing.Differ, report.Cable{A: text(a), B: text(b)})
		default:
			for _, e := range []site.End{a, b} {
				if _, ok := there[e]; !found[e.Enclosure] {
					missing.Untold = append(missing.Untold, e.Enclosure)
				} else if !ok {
					missing.Untold = append(missing.Untold, text(e))
				}
			}
		}
	}
	return missing, extra
}
