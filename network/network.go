// SPDX-License-Identifier: BSD-3-Clause

// Package network tells each network of a site, as its cables and facts are, to flightpath, which reports what it is worth.
// It runs nothing. docs/guides/fabric-report.md says what each line means.
package network

import (
	"cmp"
	"errors"
	"fmt"
	"strings"

	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/report"
	"github.com/sineferro/flightpath/topology/words"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// Why there is no report.
var (
	ErrTechnology = errors.New("no technology that is known")
	ErrLinks      = errors.New("the links are not those of the site")
)

// Check says whether the technologies are known and go together in each network.
func Check(s *site.Site) error {
	for _, name := range words.Keys(s.Networks) {
		if _, err := cabling.Family(s.Networks[name].Technology); err != nil {
			return fmt.Errorf("networks.%s.technology: %w: %q", name, ErrTechnology, s.Networks[name].Technology)
		}
	}
	for _, name := range words.Keys(s.Kinds) {
		ports := s.Kinds[name].Network
		for _, port := range words.Keys(ports) {
			p := ports[port]
			of, _ := cabling.Family(s.Networks[p.Network].Technology) //nolint:errcheck // it is seen above
			if family, err := cabling.Family(p.Technology); err != nil || family != of {
				return fmt.Errorf("kinds.%s.network.%s.technology: %w in %s: %q", name, port, ErrTechnology, p.Network,
					p.Technology)
			}
		}
	}
	return nil
}

// Of reports every network of a site, by name. links is how they are now, or nil for the site as its file has it.
func Of(s *site.Site, links []facts.LinkState) (*report.Report, error) {
	if err := Check(s); err != nil {
		return nil, err
	}
	cables, dead, err := now(s, links)
	if err != nil {
		return nil, err
	}
	lanes := map[string]int{}
	for i, l := range s.Links {
		lanes[cables[i].A], lanes[cables[i].B] = l.A.Width, l.B.Width
	}
	r := &report.Report{APIVersion: "parliament/v0", Kind: report.Kind, Networks: []report.Network{}}
	boxes := words.Keys(s.Enclosures)
	for _, name := range words.Keys(s.Networks) {
		t := told{report.Told{Name: name, Technology: s.Networks[name].Technology, Want: want(s.Networks[name]),
			AcceptedBy: s.Networks[name].AcceptedBy, Now: links != nil, Cables: cables}, s, dead, lanes}
		parted := t.parted()
		for _, box := range boxes {
			t.enclosure(box, parted[s.Enclosures[box].Kind])
		}
		n, err := report.Of(t.Told)
		if err != nil {
			return nil, fmt.Errorf("networks.%s: %w", name, err)
		}
		r.Networks = append(r.Networks, *n)
	}
	return r, nil
}

func want(n site.Network) report.Want {
	return report.Want{Shape: string(n.Shape), Blocking: n.Blocking, Throughput: n.Throughput, Rails: n.Rails,
		Tolerance: cabling.Tolerance(n.Tolerance)}
}

func text(e site.End) string { return e.Enclosure + "/" + e.Component }

// now has each cable with the port that its plug is in now, and the enclosures by which some are down.
func now(s *site.Site, links []facts.LinkState) (cables []report.Link, dead map[string]bool, err error) {
	if links != nil && len(links) != len(s.Links) {
		return nil, nil, fmt.Errorf("%w: %d and not %d", ErrLinks, len(links), len(s.Links))
	}
	dead = map[string]bool{}
	for i, l := range s.Links {
		c := report.Link{Cable: report.Cable{A: text(l.A), B: text(l.B)}}
		if links != nil {
			is := links[i]
			if is.A != c.A || is.B != c.B {
				return nil, nil, fmt.Errorf("%w: %s to %s and not %s", ErrLinks, is.A, is.B, c)
			}
			if is.To != "" {
				name, port, _ := strings.Cut(is.To, "/")
				if c.B = is.To; s.Kinds[s.Enclosures[name].Kind].Ports[port] == 0 {
					return nil, nil, fmt.Errorf("%w: no port %s", ErrLinks, is.To)
				}
			}
			var why []string
			for _, w := range is.Why {
				why = append(why, strings.TrimSpace(w.Cause+" "+w.Enclosure))
				dead[w.Enclosure] = true
			}
			if !is.Up {
				c.Down = cmp.Or(strings.Join(why, ", "), "down")
			}
		}
		cables = append(cables, c)
	}
	return cables, dead, nil
}

// told is a network of a site on its way to flightpath's report, which has the words of the site file for what is missing.
type told struct {
	report.Told
	site  *site.Site
	dead  map[string]bool
	lanes map[string]int // of each port with a cable, which may be narrower than the port
}

// parted has the kinds of which each box is a switch for each plane. Where nobody told whether a box with ports of several planes
// passes traffic between them, that is what the network needs.
func (t *told) parted() map[string]bool {
	parted, silent := map[string]bool{}, map[string]bool{}
	for name, k := range t.site.Kinds {
		planes := map[int]bool{}
		for _, p := range k.Network {
			if p.Network == t.Name && p.Joins != "" {
				planes[p.Plane] = true
			}
		}
		silent[name] = len(planes) > 1 && k.Passes == nil
		parted[name] = len(planes) > 1 && k.Passes != nil && !*k.Passes
	}
	for _, box := range words.Keys(t.site.Enclosures) {
		if kind := t.site.Enclosures[box].Kind; silent[kind] {
			t.Needs = "kinds." + kind + ".passes"
			break
		}
	}
	return parted
}

// enclosure tells one as a host, as a switch or as one for each plane.
func (t *told) enclosure(box string, parted bool) {
	e := t.site.Enclosures[box]
	k, key := t.site.Kinds[e.Kind], "enclosures."+box
	host, switches := report.Host{Name: box, Key: key, Group: e.Group}, map[string]*report.Switch{}
	for _, name := range words.Keys(k.Network) {
		p := k.Network[name]
		if p.Network != t.Name {
			continue
		}
		port := report.Port{Name: box + "/" + name, Key: "kinds." + e.Kind + ".network." + name, Technology: p.Technology,
			Lanes: cmp.Or(t.lanes[box+"/"+name], k.Ports[name])}
		if p.Joins == "" {
			rail := p.Rail
			if rail == site.NoRail {
				rail = report.NoRail
			}
			host.Ports = append(host.Ports, report.Adapter{Port: port, Rail: rail, Plane: p.Plane})
			continue
		}
		part := box
		if parted {
			part = fmt.Sprintf("%s plane %d", box, p.Plane)
		}
		if switches[part] == nil {
			switches[part] = &report.Switch{Name: part, Key: key, Level: e.Level, Group: e.Group, Down: t.dead[box]}
		}
		switches[part].Ports = append(switches[part].Ports, report.SwitchPort{Port: port, Joins: report.Joins(p.Joins)})
	}
	if len(host.Ports) > 0 {
		t.Hosts = append(t.Hosts, host)
	}
	for _, part := range words.Keys(switches) {
		t.Switches = append(t.Switches, *switches[part])
	}
}
