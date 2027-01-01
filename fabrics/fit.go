// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/topology/cabling"

	"github.com/sineferro/parliament/site"
)

// fit gives each network the technology, the ports and the cables that the site has for the network of its name, so that
// nobody tells them twice. file is the site's.
func (c *Config) fit(s *site.Site, file string) error {
	if c.Parts != nil {
		var err error
		if c.Parts.Parts, err = cutBy(c.file, s); err != nil {
			return err
		}
	}
	if c.Updraft != nil && s.Plant == "" {
		return fmt.Errorf("updraft: %w: %s names no plant", ErrConfig, file)
	}
	if c.beside != nil {
		return c.fitBeside(s, file)
	}
	for _, name := range sortedKeys(c.networks) {
		n := c.networks[name]
		f := fitter{Site: s, file: file, name: name, where: "networks." + name}
		if err := f.fit(&n); err != nil {
			return err
		}
		c.networks[name] = n
	}
	return nil
}

// fitBeside has every network of the site that flightpath can run. Which of them it does run only that can tell.
func (c *Config) fitBeside(s *site.Site, file string) error {
	kinds := map[string]string{cabling.Ethernet: Ethernet, cabling.InfiniBand: Infiniband, cabling.NVLink: NVLink}
	for name, of := range s.Networks {
		family, err := cabling.Family(of.Technology)
		if err != nil || kinds[family] == "" {
			continue
		}
		f := fitter{Site: s, name: name}
		c.networks[name] = configured{kind: kinds[family], has: f.has, adapter: f.adapter, stands: f.stands}
	}
	if len(c.networks) == 0 {
		return fmt.Errorf("flightpath: %s has no network for it", file)
	}
	return nil
}

type fitter struct {
	*site.Site
	file, name, where string
}

// wrong is where in the file of simulators, and what the site has.
func (f *fitter) wrong(key, format string, args ...any) error {
	return fmt.Errorf("%s%s: %s%s", f.where, key, f.file, fmt.Sprintf(format, args...))
}

// port is what a port is in this network.
func (f *fitter) port(e fabric.End) (site.Port, bool) {
	p, is := f.Kinds[f.Enclosures[e.Enclosure].Kind].Network[e.Port]
	return p, is && p.Network == f.name
}

func (f *fitter) has(e fabric.End) bool        { _, is := f.port(e); return is }
func (f *fitter) adapter(e fabric.End) bool    { p, is := f.port(e); return is && p.Joins == "" }
func (f *fitter) switchPort(e fabric.End) bool { p, is := f.port(e); return is && p.Joins != "" }

// stands says whether an enclosure has a port in this network.
func (f *fitter) stands(enclosure string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(f.Kinds[f.Enclosures[enclosure].Kind].Network)),
		func(p site.Port) bool { return p.Network == f.name })
}

// isSwitch says whether an enclosure has a switch in this network.
func (f *fitter) isSwitch(enclosure string) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(f.Kinds[f.Enclosures[enclosure].Kind].Network)),
		func(p site.Port) bool { return p.Network == f.name && p.Joins != "" })
}

func (f *fitter) fit(c *configured) error {
	of, is := f.Networks[f.name]
	if !is {
		return f.wrong("", " has no such network, and has %q", sortedKeys(f.Networks))
	}
	for _, name := range sortedKeys(f.Kinds) {
		k := f.Kinds[name]
		for _, port := range sortedKeys(k.Network) {
			if p := k.Network[port]; p.Network == f.name && p.Technology != of.Technology {
				return f.wrong("", ": %s of the kind %s is %s in a network of %s, and one that runs has one technology",
					port, name, p.Technology, of.Technology)
			}
		}
	}
	c.has, c.adapter, c.stands = f.has, f.adapter, f.stands
	if !slices.ContainsFunc(f.Links, func(l site.Link) bool { return c.has(end(l.A)) && c.has(end(l.B)) }) {
		return f.wrong("", " has no cable of it")
	}
	family, err := cabling.Family(of.Technology)
	if err != nil {
		return f.wrong("", ": %v", err)
	}
	other := func(kind string) error { return f.wrong("."+kind, " has the network as %s", of.Technology) }
	switch {
	case c.ethernet != nil:
		if family != cabling.Ethernet {
			return other(Ethernet)
		}
		if at := c.ethernet.Uplink; at.Tap != "" && !f.isSwitch(at.At.Enclosure) {
			return f.wrong(".ethernet.uplink", " has no switch %s in the network", at.At.Enclosure)
		}
		c.ethernet.SwitchPort = f.switchPort
	case c.infiniband != nil:
		if family != cabling.InfiniBand {
			return other(Infiniband)
		}
		return f.infiniband(c.infiniband, of.Technology)
	default:
		if family != cabling.NVLink {
			return other(NVLink)
		}
		if name := c.nvlink.Primary; name != "" && !f.isSwitch(name) {
			return f.wrong(".nvlink.primary", " has no switch %s in the network", name)
		}
		return f.gpus(c.nvlink.GPUPort)
	}
	return nil
}

func (f *fitter) infiniband(c *ib.Config, technology string) error {
	if err := ib.CheckTechnology(technology); err != nil {
		return f.wrong(".infiniband", ": %v", err)
	}
	if c.Manager != (fabric.End{}) && !f.adapter(c.Manager) {
		return f.wrong(".infiniband.manager", " has no adapter's port %s/%s in the network", c.Manager.Enclosure, c.Manager.Port)
	}
	for _, p := range c.Data.Ports {
		if !f.adapter(p.At) {
			return f.wrong(".infiniband.data.ports", " has no adapter's port %s/%s in the network", p.At.Enclosure, p.At.Port)
		}
	}
	if err := f.limits(c.Data.Limits); err != nil {
		return err
	}
	number := map[string]map[string]int{}
	for _, name := range sortedKeys(f.Kinds) {
		by, bad := numbers(f.Kinds[name], f.name)
		if bad != "" {
			return f.wrong("", ": %s of the kind %s has no number that is its own: tell it as number, or in the port's name",
				bad, name)
		}
		number[name] = by
	}
	c.Speed, c.Adapter = technology, f.adapter
	c.SwitchPort = func(e fabric.End) (int, bool) {
		n, is := number[f.Enclosures[e.Enclosure].Kind][e.Port]
		return n, is
	}
	return nil
}

// limits holds the limits of single cables to the cables of the network. Flightpath does so too, but only once it opens one.
func (f *fitter) limits(l ib.Limits) error {
	const key = ".infiniband.data.limits"
	left := maps.Clone(l.Of)
	for _, cable := range f.Links {
		a, b := end(cable.A), end(cable.B)
		if _, is := f.port(a); !is {
			continue
		}
		if _, is := f.port(b); !is {
			continue
		}
		if left[a] != 0 && left[b] != 0 {
			return f.wrong(key, " has %s/%s and %s/%s as the ends of one cable, which has one limit", a.Enclosure, a.Port,
				b.Enclosure, b.Port)
		}
		delete(left, a)
		delete(left, b)
	}
	var none []string
	for e := range left {
		none = append(none, e.Enclosure+"/"+e.Port)
	}
	if none != nil {
		return f.wrong(key, " has no cable at %s in the network", slices.Min(none))
	}
	return nil
}

// numbers is the number of each port of a kind's switch in a network. bad is a port without one, or with that of another.
func numbers(k site.Kind, network string) (by map[string]int, bad string) {
	by, _ = k.PortNumbers(slices.DeleteFunc(sortedKeys(k.Network), func(name string) bool {
		return k.Network[name].Network != network || k.Network[name].Joins == ""
	}))
	taken := map[int]bool{}
	for _, name := range sortedKeys(by) {
		if by[name] < 1 || taken[by[name]] {
			return nil, name
		}
		taken[by[name]] = true
	}
	return by, ""
}

// gpus holds the names of the adapters' ports to the pattern that says which GPU a port is of, as the site does not.
func (f *fitter) gpus(pattern *regexp.Regexp) error {
	for _, l := range f.Links {
		for _, e := range []fabric.End{end(l.A), end(l.B)} {
			if f.adapter(e) && !pattern.MatchString(e.Port) {
				return f.wrong(".nvlink.gpuPort", " has the adapter's port %s in the network, which this does not fit", e.Port)
			}
		}
	}
	return nil
}

func end(e site.End) fabric.End { return fabric.End{Enclosure: e.Enclosure, Port: e.Component} }
