// SPDX-License-Identifier: BSD-3-Clause

package facts

import "github.com/sineferro/parliament/site"

// Graph is the facts as they were at one moment, with what each of them is about, found from both sides. Nobody changes any of
// it, so whoever has one reads it without a lock, however the model goes on.
type Graph struct {
	State
	Cables []site.Link         // as in Links, each with the port that its plug is in or on its way to as its B end
	At     map[string][]int    // by enclosure, where in Cables those are that end at it
	In     map[site.End]int    // by a port without its width, where in Cables the one in it is
	Takes  map[string][]string // by feed and bus, the enclosures that may take power from it
	Gives  map[string][]string // by enclosure, the buses that it feeds
	Cools  map[string][]string // by enclosure, the loops that serve it
}

// Graph is the model as it stands. It is made where something changed since the last, and is the last where nothing did.
func (m *Model) Graph() *Graph {
	if m.graph == nil {
		m.graph = &Graph{State: m.State(), Cables: m.cables, At: m.links, In: m.in,
			Takes: m.takes, Gives: m.gives, Cools: m.cools}
	}
	return m.graph
}
