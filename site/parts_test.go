// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/roost/format/layoutfile"
)

// halls is two halls, each with the rows a and b of two racks, and a tray in each rack. The rows a are pods of one name, and
// hall-a has a pod of a name of its own. A rack of hall-a has two trays and a shelf on a bus. Each tray has a cable to that of
// the same number in the next rack.
func halls() *Site {
	s := &Site{Places: map[string]Place{}, Kinds: map[string]Kind{"tray": {}}, Halls: map[string]*layoutfile.Hall{},
		Feeds: map[string]Feed{"north": {}, "south": {}}, Enclosures: map[string]Enclosure{},
		Loops: map[string]Loop{"water": {Serves: []string{"hall-a-a-1", "hall-b-a-1"},
			Left: LeftOfLoop{Serves: []string{"hall-b-a-1"}}}},
		Buses: map[string]Bus{"bar": {From: []string{"shelf"}}}}
	var before string
	for _, hall := range []string{"hall-a", "hall-b"} {
		s.Places[hall] = Place{Kind: "hall", Layout: hall}
		layout := &layoutfile.Hall{}
		for _, row := range []string{"a", "b"} {
			pod := layoutfile.Pod{Name: "p1", Rows: []string{row}}
			for n := range 2 {
				name := hall + "-" + row + "-" + string(rune('1'+n))
				s.Places[name] = Place{Kind: "rack", In: hall, Row: row, Number: n + 1}
				pod.Stands = append(pod.Stands, layoutfile.Stand{Row: row, Number: n + 1})
				s.Enclosures[name] = Enclosure{Kind: "tray", At: Position{Place: name}, From: []string{"north"}}
				if before != "" {
					s.Links = append(s.Links, Link{A: End{Enclosure: before, Component: "out"},
						B: End{Enclosure: name, Component: "in"}})
				}
				before = name
			}
			if row == "a" || hall == "hall-a" {
				if row == "b" {
					pod.Name = "p2"
				}
				layout.Pods = append(layout.Pods, pod)
			}
		}
		s.Halls[hall] = layout
	}
	at := Position{Place: "hall-b-b-2"}
	s.Enclosures["shelf"] = Enclosure{Kind: "tray", At: at, From: []string{"south"}}
	s.Enclosures["card"] = Enclosure{Kind: "tray", At: at, In: "hall-b-b-2", From: []string{"bar"}}
	return s
}

func TestWhatAPartHas(t *testing.T) {
	for _, c := range []struct {
		name string
		part string
		has  []string
		want []string // or what the error says
	}{
		{"a pod by its name", "p2", nil, []string{"hall-a-b-1", "hall-a-b-2"}},
		{"a pod whose name two halls have", "hall-b/p1", nil, []string{"hall-b-a-1", "hall-b-a-2"}},
		{"which alone says too little", "p1", nil, []string{"hall-a has a p1, and so has hall-b: say which, as hall-a/p1"}},
		{"a hall", "hall-b", nil, []string{"card", "hall-b-a-1", "hall-b-a-2", "hall-b-b-1", "hall-b-b-2", "shelf"}},
		{"a rack, with what sits in a tray of it", "hall-b-b-2", nil, []string{"card", "hall-b-b-2", "shelf"}},
		{"a row, under a name of its own", "x", []string{"hall-b/b"}, []string{"card", "hall-b-b-1", "hall-b-b-2", "shelf"}},
		{"several", "x", []string{"hall-a-a-2", "p2"}, []string{"hall-a-a-2", "hall-a-b-1", "hall-a-b-2"}},
		{"nothing of the name", "x", nil, []string{"x: the site cannot be cut so: the site has no place, no pod and no row x"}},
		{"no such row", "hall-a/c", nil, []string{"no row hall-a/c"}},
	} {
		p, err := halls().Cut(map[string][]string{c.part: c.has})
		if err != nil {
			if !errors.Is(err, ErrParts) || len(c.want) != 1 || !strings.Contains(err.Error(), c.want[0]) {
				t.Errorf("%s: %v, want %q", c.name, err, c.want)
			}
			continue
		}
		if got := slices.Sorted(maps.Keys(p.Site(c.part).Enclosures)); !slices.Equal(got, c.want) {
			t.Errorf("%s: it has %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPartsThatCannotBe(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*Site)
		parts  map[string][]string
		want   string
	}{
		{"a rack that is in two", nil, map[string][]string{"p2": nil, "x": {"hall-a-b-1"}}, "hall-a-b-1 is in p2 too"},
		{"one with no enclosure", func(s *Site) { s.Places["empty"] = Place{} }, map[string][]string{"empty": nil},
			"no enclosure"},
		{"a bus across two", func(s *Site) {
			s.Enclosures["hall-a-a-1"] = Enclosure{From: []string{"bar"},
				At: Position{Place: "hall-a-a-1"}}
		}, map[string][]string{"hall-b": nil}, "the bus bar has"},
		{"a bus that two feed", func(s *Site) { s.Buses["bar"] = Bus{From: []string{"shelf", "hall-a-a-1"}} },
			map[string][]string{"hall-b": nil}, "the bus bar has"},
	} {
		s := halls()
		if c.change != nil {
			c.change(s)
		}
		if _, err := s.Cut(c.parts); !errors.Is(err, ErrParts) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// A part has what its enclosures are on, and the cables that lead out of it.
func TestTheSiteOfAPart(t *testing.T) {
	s := halls()
	p, err := s.Cut(map[string][]string{"hall-a": nil, "b": {"hall-b/b"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Names(), []string{"b", "hall-a"}) || p.Of("card") != "b" || p.Of("hall-b-a-1") != "" {
		t.Errorf("the parts are %q, and card is in %q", p.Names(), p.Of("card"))
	}
	a, b, rest := p.Site("hall-a"), p.Site("b"), p.Site("")
	for _, c := range []struct {
		what      string
		got, want any
	}{
		{"the feeds of hall-a", slices.Sorted(maps.Keys(a.Feeds)), []string{"north"}},
		{"its buses", len(a.Buses), 0},
		{"what its loop serves", a.Loops["water"].Serves, []string{"hall-a-a-1"}},
		{"its links, of which the last leads out", a.Links, s.Links[:4]},
		{"the feeds of b", slices.Sorted(maps.Keys(b.Feeds)), []string{"north", "south"}},
		{"its buses", b.Buses, s.Buses},
		{"of that the roost gave", len(a.Loops["water"].Left.Serves), 0},
		{"its loops", len(b.Loops), 0},
		{"its links, of which the first leads out", b.Links, s.Links[5:]},
		{"what is left to the site", slices.Sorted(maps.Keys(rest.Enclosures)), []string{"hall-b-a-1", "hall-b-a-2"}},
		{"what the loop serves in the site", s.Loops["water"].Serves, []string{"hall-a-a-1", "hall-b-a-1"}},
	} {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s: %v, want %v", c.what, c.got, c.want)
		}
	}
}

// One program runs no more than 4096 enclosures, and a site of more is cut into parts that each fit.
func TestHowLargeAPartIs(t *testing.T) {
	s := &Site{Places: map[string]Place{"r1": {}, "r2": {}}, Enclosures: map[string]Enclosure{}}
	for n := range MaxEnclosures + 1 {
		s.Enclosures[fmt.Sprint("e", n)] = Enclosure{At: Position{Place: "r1"}}
	}
	if err := s.Fits(); !errors.Is(err, ErrSize) {
		t.Errorf("the whole site: %v", err)
	}
	if _, err := s.Cut(map[string][]string{"r1": nil}); !errors.Is(err, ErrParts) || !errors.Is(err, ErrSize) {
		t.Errorf("all in one part: %v", err)
	}
	s.Enclosures["e0"] = Enclosure{At: Position{Place: "r2"}}
	if _, err := s.Cut(map[string][]string{"r1": nil}); err != nil {
		t.Errorf("one elsewhere: %v", err)
	}
}
