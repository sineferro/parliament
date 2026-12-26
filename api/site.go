// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"context"
	"math/big"
	"strconv"
	"time"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// layout is what a site is made of, by the names of its file, with the facts of one instant. What the file and the roost do not
// say is left out.
type layout struct {
	Site       string            `json:"site" doc:"The site's name."`
	Run        string            `json:"run" doc:"The run that 'seq' is of. Within one the facts alone change."`
	Now        time.Time         `json:"now" doc:"The site's time."`
	Seq        uint64            `json:"seq" doc:"The number of the newest event in the facts, as an 'after' for the changes."`
	Places     map[string]place  `json:"places" doc:"The places, by name."`
	Kinds      map[string]kind   `json:"kinds" doc:"What the enclosures are, by the name of the kind."`
	Feeds      map[string]feed   `json:"feeds" doc:"Power from outside the site, by name."`
	Buses      map[string]bus    `json:"buses" doc:"Power that enclosures feed, by name."`
	Loops      map[string]loop   `json:"loops" doc:"Coolant that enclosures share, by name."`
	Enclosures map[string]placed `json:"enclosures" doc:"The enclosures, by name."`
	Links      []link            `json:"links" doc:"The cables, in the order of the site file and of the facts."`
	Networks   map[string]fabric `json:"networks" doc:"What cables are meant to make, by name. The status has what runs inside."`
	Facts      facts.State       `json:"facts" doc:"The shared facts and what follows from them, as the status has them."`
}

type place struct {
	Kind string `json:"kind" doc:"A label, as 'rack' or 'hall'."`
	In   string `json:"in,omitempty" doc:"The place that it is in. Without one it is at the top."`
}

// Position is not of this package alone, for the reason that Clock has.
type Position struct {
	Place string `json:"place" doc:"The place that it is at."`
	Unit  int    `json:"unit,omitempty" doc:"The unit of that place."`
}

type kind struct {
	Platform string          `json:"platform" doc:"The platform that the nodes serve."`
	Bundle   string          `json:"bundle,omitempty" doc:"The bundle of that platform, where the site file names one."`
	Ports    map[string]port `json:"ports,omitempty" doc:"The ports that each enclosure of the kind has, by name."`
	Passes   *bool           `json:"passes,omitempty" doc:"Whether a switch passes traffic from one plane to another."`
}

type port struct {
	Width      int        `json:"width" doc:"The lanes that it has with a cable in."`
	Network    string     `json:"network,omitempty" doc:"The network that it is of."`
	Technology string     `json:"technology,omitempty" doc:"That of its lanes, which is the network's or its own."`
	Joins      site.Joins `json:"joins,omitempty" doc:"What the port of a switch is meant for. That of an adapter has none."`
	Rail       string     `json:"rail,omitempty" doc:"Of an adapter: its rail, from '1', or 'none' for one meant to be in none."`
	Plane      int        `json:"plane,omitempty" doc:"Its plane in the network."`
	Number     int        `json:"number,omitempty" doc:"Its port number in InfiniBand, at the switch or at the 'device'."`
	Device     string     `json:"device,omitempty" doc:"Of an adapter: the device that it is in the host's system."`
}

type feed struct {
	Position
	Capacity float64 `json:"capacity,omitempty" doc:"The watts that it can give."`
}

type bus struct {
	Position
	Power
	Capacity float64 `json:"capacity,omitempty" doc:"The watts that it can give."`
}

// Power is where a bus or an enclosure has its power from.
type Power struct {
	From []string `json:"from" doc:"What gives it power: of a bus the enclosures, and of an enclosure the feeds and the buses."`
	Need int      `json:"need" doc:"How many of these it takes."`
}

type loop struct {
	Position
	Serves []string `json:"serves,omitempty" doc:"The enclosures on it."`
}

type placed struct {
	Kind     string `json:"kind" doc:"One of 'kinds'."`
	Place    string `json:"place,omitempty" doc:"The place that it is at, but for one with 'in'."`
	Unit     int    `json:"unit,omitempty" doc:"The unit of that place."`
	In       string `json:"in,omitempty" doc:"The enclosure that it sits in, whose place is its own."`
	Feeds    *Power `json:"feeds,omitempty" doc:"What powers it. One without always has AC."`
	Level    int    `json:"level,omitempty" doc:"Of a switch: 1 for a leaf, and more towards the core."`
	Group    string `json:"group,omitempty" doc:"The hosts whose rails share leaves, or the group of a switch in a dragonfly."`
	Attached bool   `json:"attached,omitempty" doc:"Whether somebody else started its node."`
	VM       bool   `json:"vm,omitempty" doc:"Whether its host is a virtual machine."`
}

type link struct {
	A     string `json:"a" doc:"One end, as 'enclosure/port'. It is the link's name."`
	B     string `json:"b" doc:"The other end by the site file. The facts have 'to' where its plug is in another port."`
	Path  string `json:"path,omitempty" doc:"What the cable runs through. Without one its path has the name of the link."`
	Width int    `json:"width,omitempty" doc:"The width that both ports have with this cable in, where that is not their own."`
}

type fabric struct {
	Technology string     `json:"technology" doc:"That of a lane."`
	Shape      site.Shape `json:"shape,omitempty" doc:"What it is meant to be."`
	Blocking   string     `json:"blocking,omitempty" doc:"The blocking factor that it may have at most, as '2:1'."`
	Throughput string     `json:"throughput,omitempty" doc:"The worst-case throughput that it is to have at least, as '1/2'."`
	Rails      int        `json:"rails,omitempty" doc:"How many rails it is meant to have."`
	Tolerance  tolerance  `json:"tolerance,omitzero" doc:"How far off that it may be before a check fails."`
	AcceptedBy string     `json:"deviationAcceptedBy,omitempty" doc:"Who has decided what the network is like, or why."`
}

type tolerance struct {
	Blocking   string `json:"blocking,omitempty" doc:"The blocking factor that is still taken."`
	Throughput string `json:"throughput,omitempty" doc:"The throughput that is still taken."`
	Cables     int    `json:"cables,omitempty" doc:"How many cables may not fit the shape, and how many the rails."`
}

func (s *server) layout(context.Context, *struct{}) (layout, error) {
	state, p := s.Keeper.State(), s.Plan // the facts and the number of one moment
	all := layout{
		Site: s.Name, Run: s.run, Now: s.Timing.Now(), Seq: state.Last, Facts: state.Facts,
		Places: byName(p.Places, func(p site.Place) place { return place{p.Kind, p.In} }),
		Kinds:  byName(p.Kinds, kindOf),
		Feeds:  byName(p.Feeds, func(f site.Feed) feed { return feed{Position(f.At), f.Capacity} }),
		Buses: byName(p.Buses, func(b site.Bus) bus {
			return bus{Position(b.At), Power{b.From, b.Need}, b.Capacity}
		}),
		Loops:      byName(p.Loops, func(l site.Loop) loop { return loop{Position(l.At), l.Serves} }),
		Enclosures: byName(p.Enclosures, placedAs),
		Links:      make([]link, len(p.Links)),
		Networks:   byName(p.Networks, fabricOf),
	}
	for i, l := range p.Links {
		all.Links[i] = link{l.A.Enclosure + "/" + l.A.Component, l.B.Enclosure + "/" + l.B.Component, l.Path, l.Width}
	}
	return all, nil
}

func byName[A, B any](all map[string]A, as func(A) B) map[string]B {
	is := make(map[string]B, len(all))
	for name, one := range all {
		is[name] = as(one)
	}
	return is
}

func kindOf(k site.Kind) kind {
	is := kind{Platform: k.Platform, Bundle: k.Bundle, Passes: k.Passes, Ports: map[string]port{}}
	for name, width := range k.Ports {
		p := k.Network[name] // zero for one that is of none
		rail := ""
		switch {
		case p.Rail == site.NoRail:
			rail = "none"
		case p.Rail > 0:
			rail = strconv.Itoa(p.Rail)
		}
		is.Ports[name] = port{width, p.Network, p.Technology, p.Joins, rail, p.Plane, p.Number, p.Device}
	}
	return is
}

func placedAs(e site.Enclosure) placed {
	is := placed{Kind: e.Kind, In: e.In, Level: e.Level, Group: e.Group, Attached: e.Attach != "", VM: e.VM != ""}
	if e.In == "" {
		is.Place, is.Unit = e.At.Place, e.At.Unit
	}
	if len(e.From) > 0 {
		is.Feeds = &Power{e.From, e.Need}
	}
	return is
}

func fabricOf(n site.Network) fabric {
	ratio := func(r *big.Rat) string {
		if r == nil {
			return ""
		}
		return r.Num().String() + ":" + r.Denom().String()
	}
	part := func(r *big.Rat) string {
		if r == nil {
			return ""
		}
		return r.RatString()
	}
	t := n.Tolerance
	return fabric{n.Technology, n.Shape, ratio(n.Blocking), part(n.Throughput), n.Rails,
		tolerance{ratio(t.Blocking), part(t.Throughput), t.Cables}, n.AcceptedBy}
}
