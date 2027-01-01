// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/facts"
)

// ErrKept is what a run kept of its plant that nobody can go on from.
var ErrKept = errors.New("plant: what the last run kept of it cannot be read")

// names is Names of the model, with the enclosures for its devices, as one may have moved.
func (p *Plan) names() updraft.Names {
	n := p.model.Names()
	for i := range n.Devices {
		n.Devices[i].Name = p.named[n.Devices[i].Name]
	}
	return n
}

// Keep is all that the next run of the site goes on from, as Config's Kept. It waits for no step. A state goes by the places of
// things in lists, so their names are with it, as the files may have changed by then.
func (p *Plant) Keep() json.RawMessage {
	p.mu.Lock()
	last := p.last
	p.mu.Unlock()
	s := last.saved()
	s.Has = &p.has
	return marshal(s)
}

// goOn has a plant that has just begun go on from what the last run kept. words is what somebody has said by now.
func (p *Plant) goOn(kept json.RawMessage, words facts.Words) error {
	k, err := readKept(kept)
	if err != nil {
		return err
	}
	if k.Plant == nil {
		p.Logger.Info("the plant begins at rest, as the last run had it in an updraft beside the site")
		return nil
	}
	var was updraft.State
	if json.Unmarshal(k.Plant, &was) != nil || k.Has == nil {
		return ErrKept
	}
	next, c, err := p.Plan.model.Carry(p.inside.is, *k.Has, p.has, was)
	if err != nil {
		return err
	}
	if !c.Whole { // the site has its say of the buses and the AC anew, so all are up and have AC until it has had it
		for i, name := range p.Plan.model.Feeds() {
			if _, bus := p.Plan.site.Buses[name]; bus {
				next.On[i] = true
			}
		}
		for i := range next.Devices {
			next.Devices[i].Off = false
		}
	}
	_, out, err := p.Plan.model.Step(next, nil, brief)
	if err != nil {
		return err
	}
	p.inside.is, p.inside.out = next, out
	if c.Whole {
		p.seen = k.Seen
	} else {
		rest := map[string]bool{} // the loops that begin at rest
		for _, of := range slices.Concat(c.New, c.Other) {
			rest[strings.TrimPrefix(of, "loop ")] = true
		}
		p.seen = p.sees(k.Seen, rest)
		p.tellChanged(c)
	}
	// The site's count may be behind, as of an act that the last run did not live to keep, or begun anew with another file.
	p.seen.behind(words)
	return nil
}

// readKept reads what Keep gave.
func readKept(kept json.RawMessage) (k saved, err error) {
	if json.Unmarshal(kept, &k) != nil || !k.Seen.whole() {
		return k, ErrKept
	}
	return k, nil
}

func (s seen) behind(words facts.Words) {
	atMost(s.Feeds, words.Feeds)
	atMost(s.Loops, words.Loops)
}

func atMost(seen map[string]int, words map[string]facts.Word) {
	for name, n := range seen {
		seen[name] = min(n, words[name].Asked)
	}
}

// sees is what the plant went by last, without what is of things that are not there or that begin at rest. All buses are up in it
// and all enclosures have AC, as in the state that is carried, so the site has its say of them anew.
func (p *Plant) sees(was seen, rest map[string]bool) seen {
	is := p.seen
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

// tellChanged has the log say what begins at rest and what is dropped. What is said of a PDU is said of its banks and
// outlets too.
func (p *Plant) tellChanged(c updraft.Carried) {
	for _, told := range []struct {
		text  string
		names []string
	}{
		{"new in the plant, so it begins at rest", c.New},
		{"no longer in the plant, so what it was is dropped", c.Gone},
		{"another than it was in the plant, so it begins at rest", c.Other},
	} {
		for _, name := range told.names {
			if pdu, _, within := strings.Cut(name, "/"); !within || !slices.Contains(told.names, pdu) {
				if of, is := strings.CutPrefix(name, "device "); is {
					name = "enclosure " + of
				}
				p.Logger.Info(told.text, "name", name)
			}
		}
	}
}
