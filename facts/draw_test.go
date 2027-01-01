// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"

	"github.com/sineferro/parliament/site"
)

// fed is a site whose n servers all hang on the same two feeds, half of each on either.
func fed(n int) *site.Site {
	s := &site.Site{
		Kinds:      map[string]site.Kind{"server": {Feeds: []string{"psu-a", "psu-b"}, Load: "watts"}},
		Feeds:      map[string]site.Feed{"a": {Capacity: 1000}, "b": {}},
		Enclosures: map[string]site.Enclosure{},
	}
	for i := range n {
		s.Enclosures[fmt.Sprintf("s%04d", i)] = site.Enclosure{Kind: "server", From: []string{"a", "b"}, Need: 1,
			By: map[string]string{"psu-a": "a", "psu-b": "b"}}
	}
	return s
}

// summed is what is taken from a source, added up anew and one after another.
func summed(m *Model, source string) (watts float64, unread []string) {
	if !m.supplies(source) {
		return 0, nil
	}
	for _, name := range m.takes[source] {
		if !m.ac[name] {
			continue
		}
		e, from, mine := m.site.Enclosures[name], 0, 0
		sources := e.From
		if e.By != nil {
			sources = nil
			for _, s := range e.By {
				sources = append(sources, s)
			}
		}
		for _, s := range sources {
			if m.supplies(s) {
				from++
			}
			if s == source {
				mine++
			}
		}
		if load, ok := m.load(name); ok {
			watts += load * float64(mine) / float64(from)
		} else {
			unread = append(unread, name)
		}
	}
	return watts, unread
}

// What is kept of a feed or a bus is what adding all up gives: to the very float after any changes, and for whole watts also
// where that is done one after another.
func TestSumsAsAddedUpAnew(t *testing.T) {
	for _, c := range []struct {
		name  string
		site  *site.Site
		loads []string
		whole bool
	}{
		{"whole watts", supplied(), []string{"600", "300", "0", "2000", "no"}, true},
		{"fractions", supplied(), []string{"0.1", "0.2", "1000.7", "333.333", "-1"}, false},
		{"many on two feeds", fed(37), []string{"0.1", "0.7", "1e8", "333.333", ""}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := rand.New(rand.NewPCG(1, 2))
			m := New(c.site)
			enclosures, feeds := sorted(c.site.Enclosures), sorted(c.site.Feeds)
			for step := range 2000 {
				name := enclosures[r.IntN(len(enclosures))]
				reading := Reading{}
				for _, key := range m.keys[name] {
					reading[key] = []string{"on", "on", "off"}[r.IntN(3)]
					if key == m.kind(name).Load {
						reading[key] = c.loads[r.IntN(len(c.loads))]
					}
				}
				switch r.IntN(12) {
				case 0:
					do(t, m, feedAct(feeds[r.IntN(len(feeds))], r.IntN(2) == 0))
				case 1:
					do(t, m, pullAct(name, r.IntN(3) == 0))
				case 2:
					do(t, m, lost(name))
				case 3:
					if _, err := m.Read(name, reading); err != nil { // and what follows is not settled yet
						t.Fatal(err)
					}
				default:
					do(t, m, said{name, reading})
				}
				for source := range m.takes {
					got := m.supply(source, 0)
					watts, unread := summed(m, source)
					if c.whole && got.Drawn != watts {
						t.Fatalf("step %d, %s: drawn %v, want %v", step, source, got.Drawn, watts)
					}
					if !slices.Equal(got.Unread, unread) {
						t.Fatalf("step %d, %s: unread %q, want %q", step, source, got.Unread, unread)
					}
					was := m.tallies
					m.tallies = m.tallied()
					m.tally()
					if anew := m.supply(source, 0); anew.Drawn != got.Drawn {
						t.Fatalf("step %d, %s: kept %v, and anew %v", step, source, got.Drawn, anew.Drawn)
					}
					m.tallies = was
				}
			}
		})
	}
}

// A load that is read costs the same however many take from the feeds of its server.
func TestALoadCostsTheSameOnAFullFeed(t *testing.T) {
	cost := func(n int) float64 {
		m := New(fed(n))
		for i := range n {
			do(t, m, said{fmt.Sprintf("s%04d", i), Reading{"watts": "1"}})
		}
		i := 0
		return testing.AllocsPerRun(100, func() {
			i++
			if _, err := m.Read("s0000", Reading{"watts": strconv.Itoa(1 + i%2)}); err != nil {
				t.Fatal(err)
			}
		})
	}
	if few, many := cost(16), cost(1024); many > few+1 {
		t.Errorf("a load makes %v things with 16 on a feed, and %v with 1024", few, many)
	}
}
