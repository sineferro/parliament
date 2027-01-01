// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"errors"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/roost/format/roostdir"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/roost/platform/physics"
	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

const (
	hallSite     = "../examples/hall/hall.yaml"
	chillersSite = "../examples/chillers/site.yaml"
	exampleRoost = "../examples/hall/roost"
)

// hall is the example, with its plant.
func hall(t testing.TB) (*site.Site, *plantfile.File) {
	t.Helper()
	return example(t, hallSite, exampleRoost)
}

// example is a site, by the roost in dir, and the plant that it names there, which stays open for the test.
func example(t testing.TB, siteFile, dir string) (*site.Site, *plantfile.File) {
	t.Helper()
	f, err := os.Open(siteFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platforms.Of(dir))
	if err != nil {
		t.Fatal(err)
	}
	return s, plantOf(t, dir, s.Plant)
}

// plantOf reads a plant as File does, but that the test may say what the physics of a platform are.
func plantOf(t testing.TB, dir, name string) *plantfile.File {
	t.Helper()
	r, err := roostdir.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	data, err := os.ReadFile(filepath.Join(dir, "plants", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	said := map[string]*physics.Device{}
	find := Lookup(r)
	platform := find.Platform
	find.Platform = func(name string) (*physics.Device, error) {
		if d := said[name]; d != nil {
			return d, nil
		}
		return platform(name)
	}
	from, err := plantfile.Read(data, nil, find)
	if err != nil {
		t.Fatal(err)
	}
	heardOf.Store(from, said)
	t.Cleanup(func() { heardOf.Delete(from) })
	return from
}

// heardOf has, by a plant, the physics that its test says.
var heardOf sync.Map

// heard has a plant that plantOf read have the physics of a platform be is.
func heard(p *plantfile.File, platform string, is *physics.Device) {
	said, _ := heardOf.Load(p)
	said.(map[string]*physics.Device)[platform] = is
}

// edited is a copy of the example's roost with texts replaced, by file, each old one and what takes its place.
func edited(t testing.TB, edits map[string][]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(exampleRoost)); err != nil {
		t.Fatal(err)
	}
	for file, pairs := range edits {
		name := filepath.Join(dir, file)
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(string(text), pairs[i]) {
				t.Fatalf("%s has no %q", file, pairs[i])
			}
			text = []byte(strings.Replace(string(text), pairs[i], pairs[i+1], 1))
		}
		if err := os.WriteFile(name, text, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// kindsOf is the kinds of the hall's plant with more of them written in, so that each has what roost fills in.
func kindsOf(t testing.TB, more string) plantfile.Kinds {
	t.Helper()
	dir := edited(t, map[string][]string{"plants/hall.yaml": {"kinds:\n", "kinds:\n  " + more + "\n"}})
	return plantOf(t, dir, "hall").Kinds
}

// unitsOf has f change each air handler of the hall of a plant.
func unitsOf(p *plantfile.File, f func(name string, units map[string]plantfile.AirHandler)) {
	units := p.Halls["hall"].AirHandlers
	for _, name := range slices.Sorted(maps.Keys(units)) {
		f(name, units)
	}
}

func TestTheHallIsBuilt(t *testing.T) {
	s, from := hall(t)
	p, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(p.model.Devices()); got != len(s.Enclosures) || got != 24 {
		t.Errorf("it has %d devices", got)
	}
	at, out, err := p.model.Rest(p.model.Start(22), nil)
	if err != nil {
		t.Fatal(err)
	}
	st, err := p.model.Status(at, out)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sorted(st.Rooms["hall"].Aisles), []string{"hot-1", "row-1/front", "row-2/front", "row-3/front",
		"row-3/rear"}; !slices.Equal(got, want) {
		t.Errorf("it has the aisles %q, want %q", got, want)
	}
	if got, want := sorted(st.Loops), []string{"doors", "own-loop", "trays"}; !slices.Equal(got, want) {
		t.Errorf("it has the loops %q, want %q", got, want)
	}
	for feed, want := range map[string][]int{"power": {1, 0, 0}, "cooling": {0, 2, 2}} { // of doors, own-loop and trays
		off, err := p.model.Act(at, updraft.Act{Do: updraft.FeedOff, Of: feed})
		if got := p.model.Pumps(off); err != nil || !slices.Equal(got, want) {
			t.Errorf("without %s %v pumps run, want %v, %v", feed, got, want, err)
		}
	}
	if got := p.loops["trays"].behind; !slices.Equal(got, []string{"facility"}) {
		t.Errorf("the water of trays comes by %q", got)
	}
	doors := 0
	for _, r := range st.Racks {
		if r.Door != nil {
			doors++
		}
	}
	if doors != 3 {
		t.Errorf("%d racks have a door, want 3", doors)
	}
	// What goes by a manifold pays what its pipes cost.
	if kind := p.of.Kinds.Racks[p.of.Racks["t1"].Kind]; kind.Manifold == nil {
		t.Errorf("the pipes of the rack cost nothing: %+v", kind)
	}
	if len(from.Feeds) != 2 || from.Loops["trays"].Feeds != nil {
		t.Error("what was read has changed")
	}
	if !p.Replaced() {
		t.Error("the plant's file says what stands, and this is not told")
	}
}

// What stands is the site's, whatever the file says of it.
func TestTheSiteSaysWhatStands(t *testing.T) {
	s, from := hall(t)
	delete(s.Enclosures, "t1-tray-4")
	l := s.Loops["trays"]
	l.Serves = slices.DeleteFunc(slices.Clone(l.Serves), func(e string) bool { return e == "t1-tray-4" })
	l.Left.Serves = slices.DeleteFunc(slices.Clone(l.Left.Serves), func(e string) bool { return e == "t1-tray-4" })
	s.Loops["trays"] = l
	p, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	if _, there := p.of.Racks["t1"].Devices["tray-4"]; there || len(p.model.Devices()) != 23 {
		t.Errorf("the rack has %+v", p.of.Racks["t1"].Devices)
	}
}

// A site may have several halls, each laid out by a file of the roost.
func TestASiteOfTwoHalls(t *testing.T) {
	dir := edited(t, map[string][]string{"plants/hall.yaml": {"halls:\n",
		"halls:\n  annex: {layout: hall, push: 200, dewPoint: 10, " +
			"airHandlers: {spare: {kind: unit, set: 22, feed: cooling, water: {temperature: 8, flow: 80}}}}\n"}})
	text, err := os.ReadFile(hallSite)
	if err != nil {
		t.Fatal(err)
	}
	two := strings.Replace(string(text), "places:\n", "places:\n  annex: {kind: hall, layout: hall}\n"+
		"  far: {kind: rack, in: annex, at: row-1/1}\n", 1)
	two = strings.Replace(two, "enclosures:\n",
		"enclosures:\n  far-node: {kind: node, at: far/node-1, feeds: {from: [power]}}\n", 1)
	s, err := site.ReadWith(strings.NewReader(two), platforms.Of(dir))
	if err != nil {
		t.Fatal(err)
	}
	p, err := Build(s, plantOf(t, dir, "hall"))
	if err != nil {
		t.Fatal(err)
	}
	if got := sorted(p.of.Rooms); !slices.Equal(got, []string{"annex", "hall"}) || p.of.Racks["far"].Room != "annex" {
		t.Errorf("it has the rooms %q, and far is in %q", got, p.of.Racks["far"].Room)
	}
}

// What the feeds of a machine and of its pumps are is the site's: all that it names, by turns, or none.
func TestWhatHangsOnEachFeed(t *testing.T) {
	s, from := hall(t)
	outsideTrays(s, from)
	s.Feeds["other"] = site.Feed{}
	for name, on := range map[string][]string{"own-tray-1": {"power", "other"}, "own-tray-2": nil, "cdu-1": {"power", "other"},
		"n1-node-1": {"power", "other"}} {
		e := s.Enclosures[name]
		e.From = on
		if name == "n1-node-1" {
			e.By = map[string]string{"feed1": "power", "feed2": "other"}
		}
		s.Enclosures[name] = e
	}
	r := rigOf(t, s, from)
	r.says(4000, 3000)
	r.goes(3 * time.Second)
	node1 := r.p.Status().Plant.Devices["n1-node-1"].Watts
	// Half of a tray and of a node, and a pump.
	if got := r.p.Status().Plant.Feeds["other"].Watts - 2000 - node1/2; node1 == 0 || got <= 0 || got > 400 {
		t.Errorf("the pump on the second feed draws %v W beside half of the tray and of the %v W of the node", got, node1)
	}
	r.do("feed/off", "power")
	r.goes(time.Second)
	st := r.p.Status().Plant
	for name, live := range map[string]bool{"own-tray-1": true, "own-tray-2": true, "n1-node-1": true, "n1-node-2": false} {
		if st.Devices[name].Live != live {
			t.Errorf("without the first feed %s is live: %v", name, !live)
		}
	}
	if got := r.pumps("trays"); got != 1 {
		t.Errorf("%d pumps run, want the one on the other feed", got)
	}
}

// One that sits in another breathes and draws within it.
func TestAnEnclosureInAnother(t *testing.T) {
	s, from := hall(t)
	s.Enclosures["inner"] = site.Enclosure{Kind: "tray", In: "t1-tray-1", Need: 1}
	p, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(p.model.Devices()); got != len(s.Enclosures)-1 {
		t.Errorf("the plant has %d devices", got)
	}
}

// cappedInVain has a program cap trays that take no cap.
func cappedInVain(t testing.TB, s *site.Site, p *plantfile.File) {
	outsideTrays(s, p)
	k := s.Kinds["tray"]
	k.Cap = nil
	s.Kinds["tray"] = k
	capTrays(t, p, 4000)
}

// withStrips gives the plant two PDUs, each with two banks of two outlets.
func withStrips(p *plantfile.File) {
	bank := plantfile.Bank{Breaker: "main", Rating: 2000, Outlets: 2}
	p.Kinds.PDUs = map[string]plantfile.PDUKind{"strip": {Banks: []plantfile.Bank{bank, bank}}}
	p.PDUs = map[string]plantfile.PDU{"strip-1": {Kind: "strip", On: "power"}, "strip-2": {Kind: "strip", On: "power"}}
}

// cords has each of the nodes of the first rack hang on an outlet of its own, in the first bank of either PDU.
func cords(s *site.Site, p *plantfile.File) {
	withStrips(p)
	for i, node := range []string{"n1-node-1", "n1-node-2"} {
		cord := []string{"cord-1", "cord-2"}[i]
		p.Feeds[cord] = plantfile.Feed{On: []string{"strip-1/1", "strip-2/1"}[i]}
		s.Feeds[cord] = site.Feed{}
		e := s.Enclosures[node]
		e.From = []string{cord}
		s.Enclosures[node] = e
	}
}

// A feed of the site may be one of a range of the plant, and hang on an outlet. One bank of a PDU takes what is on it alone.
func TestCordsOnOutlets(t *testing.T) {
	s, from := hall(t)
	cords(s, from)
	r := rigOf(t, s, from)
	r.goes(3 * time.Second)
	st := r.p.Status().Plant
	if got := st.PDUs["strip-1"].Outlets[0]; got.Of != "cord-1" || !got.Live || got.Watts < 1000 || r.acts != nil {
		t.Errorf("the outlet has %+v, and the site did %q", got, r.acts)
	}
	is := func(when string, first, second bool) {
		t.Helper()
		e := r.m.State().Enclosures
		if e["n1-node-1"].AC != first || e["n1-node-2"].AC != second {
			t.Errorf("%s the two nodes have AC: %v and %v", when, e["n1-node-1"].AC, e["n1-node-2"].AC)
		}
	}
	for _, c := range []struct {
		off, on, of string
	}{{"breaker/open", "breaker/close", "strip-1/bank1"}, {"feed/off", "feed/on", "strip-1/1"},
		{"feed/off", "feed/on", "strip-1"}} {
		r.do(c.off, c.of)
		r.goes(2 * time.Second)
		is("after "+c.off+" of "+c.of, false, true)
		r.do(c.on, c.of)
		r.goes(2 * time.Second)
		is("after "+c.on+" of "+c.of, true, true)
	}
	r.do("breaker/open", "strip-1/bank2")
	r.goes(2 * time.Second)
	is("without the other bank", true, true)
}

// A PDU with nothing in it may be there, as one that only a probe is plugged into.
func TestAnEmptyPDU(t *testing.T) {
	s, from := hall(t)
	withStrips(from)
	if _, err := Build(s, from); err != nil {
		t.Error(err)
	}
}

// A feed of the site that a plant leaves out beside others may be a slip. A plant without any means it.
func TestFeedsThatAreLeftOut(t *testing.T) {
	s, p := hall(t)
	s.Feeds["other"] = site.Feed{}
	for _, want := range []string{"other", ""} {
		plan, err := Build(s, p)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(plan.Loose(), " "); got != want {
			t.Errorf("with the feeds %v it says %q, want %q", p.Feeds, got, want)
		}
		p.Feeds = nil
		for name, l := range p.Loops {
			l.Feeds = nil
			p.Loops[name] = l
		}
		unitsOf(p, func(name string, units map[string]plantfile.AirHandler) {
			u := units[name]
			u.Feed = ""
			units[name] = u
		})
	}
}

// Of a machine on several loops nothing says which circuit is for which, so the plan has to.
func TestTheCircuitsOfAMachine(t *testing.T) {
	s, from := hall(t)
	outsideTrays(s, from)
	k := s.Kinds["tray"]
	first, second := k.Physics.Coolant[0], k.Physics.Coolant[0]
	first.Name, second.Name = "gpus", "nics"
	k.Physics.Coolant = []physics.Coolant{first, second}
	var serves []string
	for _, e := range s.Loops["trays"].Serves {
		if s.Enclosures[e].Kind == "tray" {
			serves = append(serves, e)
		}
	}
	l := s.Loops["trays"]
	l.Manifolds, l.Left.Serves = nil, nil // pipes that cost would have to cost the same to every circuit of a rack
	s.Loops["trays"] = l
	more := from.Loops["doors"]
	for name, want := range map[string]string{
		"a-loop": "circuits of the platform tray: gpus on a-loop, nics on trays (units: 8)",
		"z-loop": "circuits of the platform tray: gpus on trays, nics on z-loop (units: 8)",
	} {
		s.Loops[name], from.Loops[name] = site.Loop{Serves: append(slices.Clone(serves), "leaf-1")}, more
		p, err := Build(s, from)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Paired(); len(got) != 1 || got[0].String() != want {
			t.Errorf("with %s it says %q, want %q", name, got, want)
		}
		want := name + " takes no heat from the platform leaf, which has no circuit of coolant (units: 1)"
		if got := p.Uncooled(); len(got) != 1 || got[0].String() != want {
			t.Errorf("with %s it says %q, want %q", name, got, want)
		}
		delete(s.Loops, name)
		delete(from.Loops, name)
	}
	p, err := Build(s, from)
	if err != nil || len(p.Paired()) != 0 || len(p.Uncooled()) != 0 {
		t.Fatalf("on one loop each: %v", err)
	}
}

func TestAPlantThatDoesNotFit(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(s *site.Site, p *plantfile.File)
		says string
	}{
		{"another hall", func(_ *site.Site, p *plantfile.File) { p.Halls["other"] = p.Halls["hall"] }, "halls.other: "},
		{"another layout", func(_ *site.Site, p *plantfile.File) {
			h := p.Halls["hall"]
			h.Layout = "small"
			p.Halls = map[string]plantfile.Hall{"hall": h}
		}, "halls.hall.layout: "},
		{"no hall", func(_ *site.Site, p *plantfile.File) { delete(p.Halls, "hall") }, "stands in hall"},
		{"no loop", func(_ *site.Site, p *plantfile.File) { delete(p.Loops, "doors") }, "loops: "},
		{"the feeds of a loop's pumps", func(_ *site.Site, p *plantfile.File) {
			l := p.Loops["trays"]
			l.Feeds = []string{"power", "power"}
			p.Loops["trays"] = l
		}, "/loops/trays/feeds"},
		{"a feed that is not there", func(_ *site.Site, p *plantfile.File) {
			p.Feeds["powr"] = plantfile.Feed{}
		}, "feeds.powr: "},
		{"one that hangs on another", func(_ *site.Site, p *plantfile.File) { p.Feeds["powr"] = plantfile.Feed{On: "power"} },
			"feeds.powr: "},
		{"a PDU as a feed", func(s *site.Site, p *plantfile.File) {
			withStrips(p)
			s.Feeds["strip-2"] = site.Feed{}
		}, "pdus.strip-2: "},
		{"a feed with an enclosure's name", func(_ *site.Site, p *plantfile.File) {
			p.Feeds["n1-node-1"] = plantfile.Feed{On: "power"}
		}, "feeds.n1-node-1: the plant does not fit the site: enclosures.n1-node-1 of the site has that name too"},
		{"a PDU with an enclosure's name", func(_ *site.Site, p *plantfile.File) {
			withStrips(p)
			p.PDUs["leaf-1"] = plantfile.PDU{Kind: "strip", On: "power"}
		}, "pdus.leaf-1: the plant does not fit the site: enclosures.leaf-1 of the site has that name too"},
		{"a bus as a feed", func(s *site.Site, p *plantfile.File) {
			s.Buses = map[string]site.Bus{"bar": {From: []string{"leaf-1"}, Need: 1}}
			p.Feeds["bar"] = plantfile.Feed{}
		}, "feeds.bar: "},
		{"a rack without its spot", func(s *site.Site, _ *plantfile.File) {
			s.Places["n1"], s.Racks["n1"] = site.Place{Kind: "rack", In: "hall"}, nil
		}, "enclosures.n1-node-1: the plant does not fit the site: it is in n1, which is in hall and has no `at` there"},
		{"two in a slot", func(s *site.Site, _ *plantfile.File) {
			e := s.Enclosures["n1-node-2"]
			e.At = s.Enclosures["n1-node-1"].At
			s.Enclosures["n1-node-2"] = e
		}, "enclosures.n1-node-2: "},
		{"what updraft refuses", func(_ *site.Site, p *plantfile.File) { delete(p.Kinds.Breakers, "main") }, "breaker"},
		{"a tray without coolant", func(s *site.Site, _ *plantfile.File) {
			l := s.Loops["trays"]
			l.Serves = slices.DeleteFunc(slices.Clone(l.Serves), func(e string) bool { return e == "t1-tray-1" })
			l.Manifolds = slices.DeleteFunc(slices.Clone(l.Manifolds), func(m site.Manifold) bool { return m.Place == "t1" })
			l.Left.Serves = nil
			s.Loops["trays"] = l
		}, "t1/tray-1 has 1 circuits"},
		{"a cap for a machine that takes none", func(s *site.Site, p *plantfile.File) { cappedInVain(t, s, p) },
			"capping: the plant does not fit the site: t1-tray-1 is capped, and its platform tray has nothing "},
		{"the same in a plant that comes to no rest", func(s *site.Site, p *plantfile.File) {
			cappedInVain(t, s, p)
			h := p.Halls["hall"]
			h.AirHandlers = nil
			p.Halls = map[string]plantfile.Hall{"hall": h}
		}, "capping: the plant does not fit the site: t1-tray-1 is capped, and its platform tray has nothing "},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p := hall(t)
			c.do(s, p)
			if _, err := Build(s, p); !errors.Is(err, ErrPlant) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("it gives %v, want %q", err, c.says)
			}
		})
	}
}

// A large site has thousands of machines, so what is asked of each is looked up.
func TestBuildLooksUpAMachine(t *testing.T) {
	s, from := rowed(t, 2)
	plan, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	name := plan.machines[7].enclosure
	if got := plan.device(name); got != plan.machines[7].device || plan.named[got] != name {
		t.Errorf("the device of %s is %q", name, got)
	}
	if got := testing.AllocsPerRun(10, func() { plan.device(name) }); got != 0 {
		t.Errorf("the name of a device makes %v things", got)
	}
}
