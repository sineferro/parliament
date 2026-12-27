// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"testing"

	"github.com/sineferro/parliament/site"
)

// Whatever was done, the graph is that of a model which begins with the same facts, and a graph that somebody has stays as it is.
func TestGraphIsOfTheFactsAlone(t *testing.T) {
	for _, build := range []func() *site.Site{demo, deep, nested} {
		for seed := range uint64(6) {
			r := rand.New(rand.NewPCG(seed, 2))
			s := build()
			s.Kinds["shelf"] = site.Kind{Delivers: site.States{{"output": "on"}}, Load: "watts"}
			m, readings, gone := New(s), map[string]Reading{}, map[string]bool{}
			for range 80 {
				before := m.Graph()
				was := fmt.Sprintf("%+v", *before)
				_, step := random(r, s)
				if r.IntN(3) == 0 {
					step = moveAct([]string{"tray-1/nv0", "tray-2/nv0"}[r.IntN(2)], "sw-1/"+[]string{"p0", "p1", "p3"}[r.IntN(3)])
				}
				do(t, m, step)
				switch step := step.(type) {
				case said:
					readings[step.by] = step.r
					delete(gone, step.by)
				case lost:
					gone[string(step)] = true
				}
				if is := fmt.Sprintf("%+v", *before); is != was {
					t.Fatalf("seed %d: after %+v a graph of before is\n%s\nand was\n%s", seed, step, is, was)
				}
				there := maps.Clone(readings)
				maps.DeleteFunc(there, func(name string, _ Reading) bool { return gone[name] })
				fresh := New(s)
				saved := m.Save()
				if _, err := fresh.Restore(saved, there); err != nil {
					t.Fatal(err)
				}
				for name := range there { // Restore takes a reading for one of now
					if m.outdated[name] {
						fresh.outdated[name] = true
					}
				}
				fresh.settle()
				same(t, "graph", m.Graph(), fresh.Graph())
				same(t, "its facts", m.Graph().State, m.State())
				if t.Failed() {
					t.Fatalf("seed %d, after %+v", seed, step)
				}
			}
		}
	}
}

func TestGraphHasACableFromBothOfItsEnds(t *testing.T) {
	m := New(demo())
	do(t, m, moveAct("tray-1/nv0", "sw-1/p3"))
	g := m.Graph()
	port := func(enclosure, component string) site.End {
		return site.End{Enclosure: enclosure, Component: component}
	}
	same(t, "cables by port", g.In, map[site.End]int{port("tray-1", "nv0"): 0, port("sw-1", "p3"): 0,
		port("tray-2", "nv0"): 1, port("sw-1", "p1"): 1, port("bench", "eth0"): 2, port("sw-1", "p2"): 2})
	same(t, "cables by enclosure", g.At, map[string][]int{"tray-1": {0}, "tray-2": {1}, "bench": {2}, "sw-1": {0, 1, 2}})
	same(t, "the end that moved", g.Cables[0].B, site.End{Enclosure: "sw-1", Component: "p3", Width: 2})
	same(t, "takes", g.Takes, map[string][]string{"whip-1": {"shelf-1"},
		"whip-2": {"shelf-2"}, "bar": {"sw-1", "tray-1", "tray-2"}})
	same(t, "gives", g.Gives, map[string][]string{"shelf-1": {"bar"}, "shelf-2": {"bar"}})
	same(t, "cools", g.Cools, map[string][]string{"tray-1": {"cdu"}})
}

// The state of a large site takes long to copy, so it is copied once for all who ask, and only for who asks.
func TestGraphIsMadeOnceForEachChange(t *testing.T) {
	m := New(demo())
	for _, c := range []struct {
		name string
		step any
	}{
		{"an act", feedAct("whip-1", false)},
		{"a move", moveAct("tray-1/nv0", "sw-1/p3")},
		{"the end of it", plugAct("tray-1/nv0")},
		{"what no event tells of", said{"tray-1", Reading{"host": "on", "board": "ok", "watts": "7"}}},
		{"a node that is gone", lost("tray-2")},
	} {
		if do(t, m, c.step); m.graph != nil {
			t.Errorf("%s: a graph is there that nobody asked for", c.name)
		}
		g := m.Graph()
		if same(t, c.name, g.State, m.State()); m.Graph() != g {
			t.Errorf("%s: it is made anew though nothing changed", c.name)
		}
	}
	do(t, m, feedAct("whip-1", true), feedAct("whip-1", false))
	g := m.Graph()
	if do(t, m, current("shelf-1")); m.Graph() == g {
		t.Error("what was outdated and is no more did not count")
	}
}
