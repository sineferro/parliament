// SPDX-License-Identifier: BSD-3-Clause

// Package graph answers questions in GraphQL about a site: what hangs on what, and how it is now. It holds no fact. A question
// walks the graph that package facts keeps, and beside it the names of the site file from the side that facts has no use for.
package graph

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"

	"github.com/sineferro/libhootl/api/gqlguard"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/site"
)

// limits are those of a question. With gqlguard's own for the size of an answer a site of more than some 10000 links could not be
// asked for all that each of them says of itself, though it could be for its visits.
const maxAnswer = 8 << 20

// Graph answers questions about one site. It is safe for concurrent use.
type Graph struct {
	site    *site.Site
	now     func() (*facts.Graph, uint64)
	records func() []fleet.Record
	heat    func() plant.Status // nil for a site without a plant
	schema  *gqlguard.Schema

	places, kinds, feeds, buses, loops, paths, enclosures, networks []string // sorted

	at       map[string]*sits    // by place
	holds    map[string][]string // by enclosure, those that sit in it
	rounds   map[string][]string // by enclosure, the loops that it feeds
	doors    map[string]string   // by place, the loop that the door of its rack is on
	are      map[string][]string // by kind, its enclosures
	ports    map[string][]string // by kind, sorted
	along    map[string][]int    // by path, where in the site's order its links are
	linksOf  map[string][]int    // by network, the same
	joined   map[string][]joint  // by network, sorted
	networkA []string            // of the A end of each link, "" for none
}

// joint is a port that every enclosure of a kind has in a network.
type joint struct{ kind, component string }

// sits is what is at a place.
type sits struct{ places, feeds, buses, loops, enclosures []string }

// New is the graph of a site, whose facts now gives, with the number of the newest event in them. records is what the inventory
// holds, and heat what the plant says, nil for none. It panics where the schema and the types here do not fit together.
func New(s *site.Site, now func() (*facts.Graph, uint64), records func() []fleet.Record,
	heat func() plant.Status) *Graph {
	g := &Graph{site: s, now: now, records: records, heat: heat,
		places: sorted(s.Places), kinds: sorted(s.Kinds), feeds: sorted(s.Feeds), buses: sorted(s.Buses), loops: sorted(s.Loops),
		enclosures: sorted(s.Enclosures), networks: sorted(s.Networks),
		at: map[string]*sits{}, holds: map[string][]string{}, rounds: map[string][]string{}, doors: map[string]string{},
		are: map[string][]string{}, ports: map[string][]string{},
		along: map[string][]int{}, linksOf: map[string][]int{}, joined: map[string][]joint{},
		networkA: make([]string, len(s.Links))}
	for _, name := range g.places {
		g.at[name] = new(sits)
	}
	// What a program made may be at no place, and a file never is.
	add := func(place string, to func(*sits) *[]string, name string) {
		if at := g.at[place]; at != nil {
			all := to(at)
			*all = append(*all, name)
		}
	}
	for _, name := range g.places {
		add(s.Places[name].In, func(at *sits) *[]string { return &at.places }, name)
	}
	for _, name := range g.feeds {
		add(s.Feeds[name].At.Place, func(at *sits) *[]string { return &at.feeds }, name)
	}
	for _, name := range g.buses {
		add(s.Buses[name].At.Place, func(at *sits) *[]string { return &at.buses }, name)
	}
	for _, name := range g.loops {
		l := s.Loops[name]
		add(l.At.Place, func(at *sits) *[]string { return &at.loops }, name)
		for _, from := range l.From {
			g.rounds[from] = append(g.rounds[from], name)
		}
		for _, place := range l.Doors {
			g.doors[place] = name
		}
	}
	for _, name := range g.enclosures {
		e := s.Enclosures[name]
		add(e.At.Place, func(at *sits) *[]string { return &at.enclosures }, name)
		g.are[e.Kind] = append(g.are[e.Kind], name)
		if e.In != "" {
			g.holds[e.In] = append(g.holds[e.In], name)
		}
	}
	for _, name := range g.kinds {
		k := s.Kinds[name]
		g.ports[name] = sorted(k.Ports)
		for _, component := range g.ports[name] {
			if network := k.Network[component].Network; network != "" && g.are[name] != nil {
				g.joined[network] = append(g.joined[network], joint{name, component})
			}
		}
	}
	for i, l := range s.Links {
		path := facts.PathOf(l)
		g.along[path] = append(g.along[path], i)
		if network := s.Kinds[s.Enclosures[l.A.Enclosure].Kind].Network[l.A.Component].Network; network != "" {
			g.networkA[i] = network
			g.linksOf[network] = append(g.linksOf[network], i)
		}
	}
	g.paths = sorted(g.along)
	g.schema = gqlguard.New(Schema(), &root{}, maxAnswer)
	return g
}

func sorted[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

// question is one that is being answered.
type question struct {
	*Graph
	*gqlguard.Budget
	facts *facts.Graph
	bmcs  func() map[string][]fleet.BMC
	heat  func() *plant.Status // nil without a plant
}

// Ask answers a question, all of it of one moment, and gives the number of the newest event then. operation is the one to answer
// of several, "" for the only one. Its errors are those of gqlguard.
func (g *Graph) Ask(ctx context.Context, text, operation string, variables map[string]any) (json.RawMessage, uint64, error) {
	var seq uint64
	data, err := g.schema.Ask(ctx, func(b *gqlguard.Budget) any {
		var q *question
		q, seq = g.question(b)
		return q
	}, text, operation, variables)
	return data, seq, err
}

func (g *Graph) question(b *gqlguard.Budget) (*question, uint64) {
	now, seq := g.now()
	return &question{Graph: g, Budget: b, facts: now,
		bmcs: sync.OnceValue(func() map[string][]fleet.BMC {
			all := map[string][]fleet.BMC{}
			for _, r := range g.records() {
				all[r.Name] = r.BMCs
			}
			return all
		}),
		heat: sync.OnceValue(func() *plant.Status {
			if g.heat == nil {
				return nil
			}
			is := g.heat()
			return &is
		})}, seq
}

// text is what may be told by nobody, counted into the answer.
func (q *question) text(s string) *string { return or(q.Text(s)) }

func or[T comparable](v T) *T {
	if v == *new(T) {
		return nil
	}
	return &v
}

func whole(n int) *int32 { return or(int32(n)) } //nolint:gosec // the site file bounds each

func nameOf(end site.End) string { return end.Enclosure + "/" + end.Component }
