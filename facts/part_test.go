// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"encoding/json"
	"math/rand/v2"
	"testing"

	"github.com/sineferro/parliament/site"
)

// cut is a site with its bench, and what is in that, in a part of its own, to which one cable leads.
func cut(t *testing.T, s *site.Site) map[string]*Model {
	t.Helper()
	s.Places["r2"] = site.Place{}
	for name, e := range s.Enclosures {
		if name == "bench" || e.In == "bench" {
			e.At.Place = "r2"
		}
		s.Enclosures[name] = e
	}
	parts, err := s.Cut(map[string][]string{"r2": nil})
	if err != nil {
		t.Fatal(err)
	}
	return map[string]*Model{"": New(parts.Site("")), "r2": New(parts.Site("r2"))}
}

// tell has each part be told what a whole site has, as it is sent.
func tell(t *testing.T, whole *Model, parts map[string]*Model) {
	t.Helper()
	for name, m := range parts {
		text, err := json.Marshal(PartOf(m.site).Of(whole, whole.Save(), func(string) bool { return true }))
		if err != nil {
			t.Fatal(err)
		}
		var told Told
		if err := json.Unmarshal(text, &told); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Tell(told); err != nil {
			t.Fatalf("%q was told %s: %v", name, text, err)
		}
		if changes, err := m.Tell(told); err != nil || len(changes) > 0 {
			t.Fatalf("%q was told the same again, and changed %v, %v", name, changes, err)
		}
	}
}

// Whatever happens to a site, each of its parts comes to what the whole site wants of the enclosures there.
func TestPartsComeToWhatTheWholeDoes(t *testing.T) {
	for _, build := range []func() *site.Site{demo, deep, nested} {
		for seed := range uint64(60) {
			r := rand.New(rand.NewPCG(seed, 3))
			s := build()
			s.Kinds["switch"].Ports["p4"] = 1 // for the plug of the cable between the two
			parts := cut(t, s)
			whole := New(s)
			tell(t, whole, parts)
			for range 40 {
				what, step := random(r, s)
				link := [][]string{{"bench/eth0", "sw-1/p2", "sw-1/p4"}, {"tray-1/nv0", "sw-1/p0", "sw-1/p3"}}[r.IntN(2)]
				switch r.IntN(8) {
				case 0:
					what, step = "move "+link[0], moveAct(link[0], link[1+r.IntN(2)])
				case 1:
					if whole.moving[link[0]] > 0 {
						what, step = "plug in "+link[0], plugAct(link[0])
					}
				}
				if a, is := step.(Act); is && (a.Feed != nil || a.Loop != nil) {
					a.Plant = r.IntN(3) == 0
					step = a
				}
				mine := func(enclosure string) *Model {
					for _, m := range parts {
						if m.has(enclosure) {
							return m
						}
					}
					return nil
				}
				do(t, whole, step)
				switch is := step.(type) {
				case said:
					do(t, mine(is.by), is, current(is.by))
					do(t, whole, current(is.by))
				case lost:
					do(t, mine(string(is)), is)
				}
				tell(t, whole, parts)
				for _, m := range parts {
					for name, want := range m.Wants() {
						same(t, what+": what "+name+" is to hold", want, whole.Want(name))
					}
				}
				if t.Failed() {
					t.Fatalf("seed %d", seed)
				}
			}
		}
	}
}

// Until somebody knows how the other end is, a link that leads out is not judged.
func TestALinkThatLeadsOut(t *testing.T) {
	s := demo()
	parts := cut(t, s)
	whole, m := New(s), parts["r2"]
	of := PartOf(m.site)
	for _, c := range []struct {
		name   string
		known  bool
		do     any
		why    []Cause
		reread bool
	}{
		{"nobody has read the other end", false, nil, []Cause{{"sw-1", CauseUnread}}, false},
		{"it has power", true, nil, nil, true},
		{"it has none", true, busAct("bar", true), []Cause{{"sw-1", CausePower}}, true},
	} {
		if c.do != nil {
			do(t, whole, c.do)
		}
		if _, err := m.Tell(of.Of(whole, whole.Save(), func(string) bool { return c.known })); err != nil {
			t.Fatal(err)
		}
		same(t, c.name, m.Links()[0].Why, c.why)
		is, known := m.LeadsOut("bench", "eth0")
		same(t, c.name+": it leads out, and is known", []bool{is, known}, []bool{true, c.reread})
	}
	if is, _ := m.LeadsOut("bench", "p0"); is {
		t.Error("a port without a cable leads out")
	}
	same(t, "who is touched", m.Touched(), []string{"bench"})
}
