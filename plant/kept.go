// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/facts"
)

// ErrKept is what a run kept of its plant that nobody can go on from.
var ErrKept = errors.New("plant: what the last run kept of it cannot be read")

// kept is what the next run goes on from. A state goes by the places of things in lists, so their names are with it, as the files
// may have changed by then.
type kept struct {
	state
	Has names `json:"has"`
}

// thing is one by its name, and what it is where its state depends on that.
type thing struct {
	Name string `json:"name"`
	Is   string `json:"is,omitempty"`
}

// names is the things of a plant in the order that a state has them in.
type names struct {
	Feeds    []thing `json:"feeds"`
	Loops    []thing `json:"loops"`
	Devices  []thing `json:"devices"` // by enclosure, as one may have moved
	Programs []thing `json:"programs,omitempty"`
	Jobs     []thing `json:"jobs,omitempty"`
	Probes   []thing `json:"probes,omitempty"`
	Rooms    []room  `json:"rooms"`
}

type room struct {
	Name        string  `json:"name"`
	Aisles      []thing `json:"aisles"`
	AirHandlers []thing `json:"airHandlers"`
	Racks       []thing `json:"racks"`
}

// listed is a section of the plant as updraft lists it.
func listed[V any](section map[string]V, is func(name string, of V) string) []thing {
	var all []thing
	for key, of := range section {
		expanded, _ := updraft.Expand(key) // New has read it
		for _, name := range expanded {
			all = append(all, thing{name, is(name, of)})
		}
	}
	slices.SortFunc(all, func(a, b thing) int { return updraft.Natural(a.Name, b.Name) })
	return all
}

func plain[V any](string, V) string { return "" }

// names lists the things of a plant that says what is.
func (p *Plan) names(is updraft.Status) (n names) {
	for _, name := range p.model.Feeds() {
		f, of := is.Feeds[name], ""
		for what, has := range []bool{f.Breaker != nil, f.UPS != nil, f.Transfer != nil, f.Generator != nil} {
			if has {
				of += "bust"[what : what+1]
			}
		}
		n.Feeds = append(n.Feeds, thing{name, of})
	}
	for _, name := range p.model.Loops() {
		n.Loops = append(n.Loops, thing{name, fmt.Sprintf("%d %d %t", len(is.Loops[name].Pumps), len(is.Loops[name].Chillers),
			p.loops[name].fixed)})
	}
	within := make(map[string]string, len(p.of.Kinds.Devices))
	for name, k := range p.of.Kinds.Devices {
		within[name] = fmt.Sprint(k.Outside, k.Cords, k.Circuits, listed(k.Parts, plain), listed(k.Fans, plain),
			listed(k.Supplies, plain))
	}
	kinds := map[string]string{}
	for name, d := range p.of.Devices {
		kinds[name] = d.Kind
	}
	for place, r := range p.of.Racks {
		for name, d := range r.Devices {
			kinds[place+"/"+name] = d.Kind
		}
	}
	for _, name := range p.model.Devices() {
		n.Devices = append(n.Devices, thing{p.named[name], within[kinds[name]]})
	}
	n.Programs, n.Jobs, n.Probes = listed(p.of.Capping, plain), listed(p.of.Jobs, plain), listed(p.of.Probes, plain)
	for _, name := range p.model.Rooms() {
		of, racks := p.of.Rooms[name], maps.Clone(p.of.Racks)
		maps.DeleteFunc(racks, func(_ string, r updraft.Rack) bool { return r.Room != name })
		n.Rooms = append(n.Rooms, room{name,
			listed(of.Aisles, func(_ string, a updraft.Aisle) string { return fmt.Sprint(a.Contained) }),
			listed(of.AirHandlers, plain),
			listed(racks, func(_ string, r updraft.Rack) string { return fmt.Sprint(r.Door != "") })})
	}
	return n
}

// Keep is all that the next run of the site goes on from, as Config's Kept.
func (p *Plant) Keep() json.RawMessage {
	p.mu.Lock()
	is := p.is
	p.mu.Unlock()
	return marshal(kept{is, p.has})
}

// goOn has a plant that has just begun go on from what the last run kept. words is what somebody has said by now.
func (p *Plant) goOn(saved json.RawMessage, words facts.Words) error {
	var k kept
	if json.Unmarshal(saved, &k) != nil || !k.Seen.whole() {
		return ErrKept
	}
	_, out, err := p.Plan.model.Step(k.Plant, nil, brief)
	if err == nil && reflect.DeepEqual(k.Has, p.has) {
		p.is, p.out = k.state, out
	} else {
		c := carrying{p: p, from: k.Plant, had: k.Has}
		s := c.carry()
		if _, out, err = p.Plan.model.Step(s, nil, brief); err != nil {
			return err
		}
		p.is, p.out = state{s, p.sees(k.Seen, c.rest)}, out
		for _, told := range []struct {
			text  string
			names []string
		}{
			{"new in the plant, so it begins at rest", c.fresh},
			{"no longer in the plant, so what it was is dropped", c.gone},
			{"another than it was in the plant, so it begins at rest", c.other},
		} {
			for _, name := range told.names {
				if pdu, _, within := strings.Cut(name, "/"); !within || !slices.Contains(told.names, pdu) {
					p.Logger.Info(told.text, "name", name) // that of a PDU says it of its banks and outlets too
				}
			}
		}
	}
	// The site's count may be behind, as of an act that the last run did not live to keep, or begun anew with another file.
	atMost(p.is.Seen.Feeds, words.Feeds)
	atMost(p.is.Seen.Loops, words.Loops)
	return nil
}

func atMost(seen map[string]int, words map[string]facts.Word) {
	for name, n := range seen {
		seen[name] = min(n, words[name].Asked)
	}
}

// sees is what the plant went by last, without what is of things that are not there or that begin at rest. All buses are up in it
// and all enclosures have AC, as in the state that is carried, so the site has its say of them anew.
func (p *Plant) sees(was seen, rest map[string]bool) seen {
	is := p.is.Seen
	is.Feeds, is.Loops = was.Feeds, was.Loops
	for name, l := range p.Plan.loops {
		if rest[name] {
			continue
		}
		for i := range l.pumps {
			pump := fmt.Sprintf("%s/%d", name, i+1)
			is.Pumps[pump] = was.Pumps[pump]
		}
		if flow, dry := was.Dry[name]; dry && l.fixed {
			is.Dry[name] = flow
		}
	}
	return is
}

// carrying is the way of the state of one plant into another, thing by thing.
type carrying struct {
	p     *Plant
	from  updraft.State
	had   names
	parts []part

	fresh, gone, other []string        // told by their kind and name
	rest               map[string]bool // the loops that begin at rest
}

// part is the state of one thing, or some of it.
type part struct {
	of  string
	put func(to *updraft.State)
}

func (c *carrying) add(of string, put func(to *updraft.State)) {
	c.parts = append(c.parts, part{of, put})
}

// pair has each thing that is in both plants carried, by its places now and before, and whether it is still the same.
func (c *carrying) pair(kind string, now, had []thing, carry func(of string, i, j int, same bool)) {
	at := make(map[string]int, len(had))
	for j, one := range had {
		at[one.Name] = j
	}
	for i, one := range now {
		of := kind + " " + one.Name
		if j, was := at[one.Name]; was {
			carry(of, i, j, one.Is == had[j].Is)
			delete(at, one.Name)
		} else {
			c.fresh = append(c.fresh, of)
		}
	}
	for _, one := range had {
		if _, left := at[one.Name]; left {
			c.gone = append(c.gone, kind+" "+one.Name)
		}
	}
}

// lend puts one of a list in its place in another, where both lists have such.
func lend[V any](to, from []V, i, j int) {
	if i < len(to) && j < len(from) {
		to[i] = from[j]
	}
}

// carry gives the plant at rest with all that it has in common with the one before as that was. Whether a state fits is updraft's
// to say.
func (c *carrying) carry() updraft.State {
	now, had, from := c.p.has, c.had, c.from
	c.pair("feed", now.Feeds, had.Feeds, func(of string, i, j int, same bool) {
		if _, bus := c.p.Plan.site.Buses[now.Feeds[i].Name]; !bus {
			c.add(of, func(to *updraft.State) { lend(to.On, from.On, i, j) })
		}
		if !same {
			c.other = append(c.other, of)
			return
		}
		c.add(of, func(to *updraft.State) {
			lend(to.Feeds.Breakers, from.Feeds.Breakers, i, j)
			lend(to.Feeds.Poles, from.Feeds.Poles, i, j)
			lend(to.Feeds.UPS, from.Feeds.UPS, i, j)
			lend(to.Feeds.Switches, from.Feeds.Switches, i, j)
			lend(to.Feeds.Starts, from.Feeds.Starts, i, j)
		})
	})
	c.pair("loop", now.Loops, had.Loops, func(of string, i, j int, same bool) {
		if !same {
			c.other = append(c.other, of)
			return
		}
		c.add(of, func(to *updraft.State) {
			flows := to.Loops[i].Flows // by what hangs on it now, and of one step alone
			lend(to.Loops, from.Loops, i, j)
			to.Loops[i].Flows = flows
		})
	})
	c.pair("enclosure", now.Devices, had.Devices, func(of string, i, j int, same bool) {
		if !same {
			c.other = append(c.other, of)
			return
		}
		c.add(of, func(to *updraft.State) {
			lend(to.Devices, from.Devices, i, j)
			to.Devices[i].Off = false
		})
	})
	c.pair("program", now.Programs, had.Programs, func(of string, i, j int, _ bool) {
		c.add(of, func(to *updraft.State) { // its caps are by the places of those in its group, so it works them out anew
			if j < len(from.Capping) && from.Capping[j].Off {
				to.Capping[i] = updraft.CappingState{Off: true}
			}
		})
	})
	c.pair("job", now.Jobs, had.Jobs, func(of string, i, j int, _ bool) {
		c.add(of, func(to *updraft.State) { lend(to.Jobs, from.Jobs, i, j) })
	})
	c.pair("probe", now.Probes, had.Probes, func(of string, i, j int, _ bool) {
		c.add(of, func(to *updraft.State) { lend(to.Probes, from.Probes, i, j) })
	})
	c.rooms()
	is := c.p.is.Plant
	is.Since, is.Step, is.Steps, is.Into = from.Since, from.Step, from.Steps, from.Into
	c.rest = map[string]bool{}
	for _, of := range slices.Concat(c.fresh, c.other) {
		c.rest[strings.TrimPrefix(of, "loop ")] = true
	}
	return c.settle(is, c.parts)
}

func (c *carrying) rooms() {
	in := func(all []room) (names []thing) {
		for _, r := range all {
			names = append(names, thing{Name: r.Name})
		}
		return names
	}
	c.pair("room", in(c.p.has.Rooms), in(c.had.Rooms), func(of string, i, j int, _ bool) {
		if j >= len(c.from.Rooms) {
			return
		}
		now, had, from := c.p.has.Rooms[i], c.had.Rooms[j], c.from.Rooms[j]
		c.add(of, func(to *updraft.State) {
			air := &to.Rooms[i].Air
			aisles, doors := air.Aisles, air.Doors
			*air, to.Rooms[i].OutOfRange = from.Air, from.OutOfRange
			air.Aisles, air.Doors = aisles, doors
		})
		c.pair("aisle", inside(now.Name, now.Aisles), inside(now.Name, had.Aisles), func(of string, a, b int, same bool) {
			c.add(of, func(to *updraft.State) {
				lend(to.Rooms[i].Air.Aisles, from.Air.Aisles, a, b)
				if same {
					lend(to.Rooms[i].Opened, from.Opened, a, b)
				}
			})
		})
		c.pair("air handler", inside(now.Name, now.AirHandlers), inside(now.Name, had.AirHandlers),
			func(of string, a, b int, _ bool) {
				c.add(of, func(to *updraft.State) { lend(to.Rooms[i].AirHandlers, from.AirHandlers, a, b) })
			})
		c.pair("rack", now.Racks, had.Racks, func(of string, a, b int, same bool) {
			c.add(of, func(to *updraft.State) {
				if same {
					lend(to.Rooms[i].Doors, from.Doors, a, b)
					lend(to.Rooms[i].Air.Doors, from.Air.Doors, a, b)
				}
			})
		})
	})
}

// inside is the names of what is in a room, as the acts have them.
func inside(room string, all []thing) []thing {
	named := slices.Clone(all)
	for i := range named {
		named[i].Name = room + "/" + named[i].Name
	}
	return named
}

// settle puts as much into a state as updraft takes. What it does not take, as a wait that is longer than the switch now has one,
// begins at rest.
func (c *carrying) settle(is updraft.State, parts []part) updraft.State {
	if len(parts) == 0 {
		return is
	}
	next, err := c.p.Plan.model.Act(is) // a copy, but for the lists of the air
	if err != nil {
		return is
	}
	for i := range next.Rooms {
		air := &next.Rooms[i].Air
		air.Aisles, air.Doors = slices.Clone(air.Aisles), slices.Clone(air.Doors)
	}
	for _, one := range parts {
		one.put(&next)
	}
	if _, _, err := c.p.Plan.model.Step(next, nil, brief); err == nil {
		return next
	}
	if len(parts) == 1 {
		c.other = append(c.other, parts[0].of)
		c.rest[strings.TrimPrefix(parts[0].of, "loop ")] = true
		return is
	}
	half := len(parts) / 2
	return c.settle(c.settle(is, parts[:half]), parts[half:])
}
