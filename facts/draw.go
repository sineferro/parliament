// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"math"
	"math/bits"
	"slices"
)

// slot is a place of an enclosure among those that may take from a feed or a bus.
type slot struct {
	source string
	i      int
}

// tally is what those of a feed or a bus take from it. It is kept, as a feed may have thousands and each says its load every
// second. The watts are summed in pairs, so that the sum after any changes is the very float that a new one comes to.
type tally struct {
	sums   []float64 // a binary tree: the sum at 1, and what each takes from len/2 on
	silent []bool    // those that take and do not say how much
	unread int       // how many are silent
	names  []string  // of the silent ones, nil until asked for
}

func newTally(n int) *tally {
	leaves := 1 << bits.Len(uint(max(n-1, 0)))
	return &tally{sums: make([]float64, 2*leaves), silent: make([]bool, n)}
}

func (t *tally) set(i int, watts float64, silent bool) {
	if silent != t.silent[i] {
		t.silent[i], t.names = silent, nil
		if silent {
			t.unread++
		} else {
			t.unread--
		}
	}
	at := len(t.sums)/2 + i
	for t.sums[at] = watts; at > 1; at /= 2 {
		t.sums[at/2] = t.sums[at&^1] + t.sums[at|1]
	}
}

// tallied is a tally for each feed and bus that is taken from, with nothing counted yet.
func (m *Model) tallied() map[string]*tally {
	all := make(map[string]*tally, len(m.takes))
	for source, takers := range m.takes {
		all[source] = newTally(len(takers))
	}
	return all
}

// tally counts anew what is taken from each feed and bus, as after a change of what supplies whom.
func (m *Model) tally() {
	for _, t := range m.tallies {
		clear(t.sums)
		clear(t.silent)
		t.unread, t.names = 0, nil
	}
	for name := range m.slots {
		m.count(name)
	}
}

// count takes in what an enclosure takes now. An enclosure takes its load equally from those of its own that give power, or
// by those of its feeds that have it where the site tells them apart.
func (m *Model) count(name string) {
	for _, at := range m.slots[name] {
		var watts float64
		silent := false
		if m.ac[name] && m.supplies(at.source) {
			e, from, mine := m.site.Enclosures[name], 0, 0
			each := func(s string) {
				if m.supplies(s) {
					from++
				}
				if s == at.source {
					mine++
				}
			}
			if e.By == nil {
				for _, s := range e.From {
					each(s)
				}
			} else {
				for _, s := range e.By {
					each(s)
				}
			}
			if load, ok := m.load(name); !ok {
				silent = true
			} else if mine > 0 {
				watts = load * float64(mine) / float64(from)
			}
		}
		m.tallies[at.source].set(at.i, watts, silent)
	}
}

// draw is what is taken from a feed or a bus, and how many take from it and do not say how much.
type draw struct {
	watts  float64
	unread int
}

// over is by the milliwatt, as parts of whole watts may come to a little more than their sum.
func (d draw) over(capacity float64) bool {
	return capacity > 0 && math.Round(d.watts*1000) > math.Round(capacity*1000)
}

func (m *Model) draw(source string) draw {
	t := m.tallies[source]
	if t == nil || !m.supplies(source) {
		return draw{}
	}
	return draw{t.sums[1], t.unread}
}

func (m *Model) supply(source string, capacity float64) Supply {
	d := m.draw(source)
	s := Supply{Drawn: d.watts, Capacity: capacity, Over: d.over(capacity)}
	if d.unread > 0 {
		t := m.tallies[source]
		if t.names == nil {
			t.names = slices.Clip(m.silent(source, t))
		}
		s.Unread = t.names
	}
	return s
}

func (m *Model) silent(source string, t *tally) []string {
	names := make([]string, 0, t.unread)
	for i, name := range m.takes[source] {
		if t.silent[i] {
			names = append(names, name)
		}
	}
	return names
}
