// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/roost/format/layoutfile"
	"github.com/sineferro/roost/platform/physics"
	updraft "github.com/sineferro/updraft/plant"
	"github.com/sineferro/updraft/plant/plantfile"

	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

const (
	hallSite  = "../examples/hall/hall.yaml"
	hallPlant = "../examples/hall/plant.yaml"
)

// hall is the example, with its plant.
func hall(t testing.TB) (*site.Site, updraft.Plant) {
	t.Helper()
	return example(t, hallSite, hallPlant)
}

func example(t testing.TB, siteFile, plantFile string) (*site.Site, updraft.Plant) {
	t.Helper()
	f, err := os.Open(siteFile)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s, err := site.ReadWith(f, platforms.Of("../examples/hall/roost"))
	if err != nil {
		t.Fatal(err)
	}
	from, err := plantfile.ReadFile(plantFile)
	if err != nil {
		t.Fatal(err)
	}
	return s, from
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
	if got, want := sorted(st.Rooms["hall"].Aisles), []string{"hot-1", "row-1-front", "row-2-front", "row-3-front",
		"row-3-rear"}; !slices.Equal(got, want) {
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
	if len(from.Racks) > 0 || from.Rooms["hall"].Aisles != nil || from.Loops["trays"].Feeds != nil {
		t.Error("what was read has changed")
	}
}

// The spaces are those of the hall: 3 racks of 0.6 m, 1.2 m high, and 1.07 m from the door in row 1 to row 2.
func TestTheAislesOfTheHall(t *testing.T) {
	s, from := hall(t)
	b := &builder{is: from, aisles: map[string]map[string]updraft.Aisle{}, Plan: &Plan{site: s}}
	b.is.Racks = map[string]updraft.Rack{}
	if err := b.racks(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]updraft.Aisle{
		"hot-1":       {Kind: "grilles", Side: "hot", Contained: true, Volume: 1.8 * 1.2 * 1.07},
		"row-3-front": {Side: "cold", Volume: 1.8 * 1.2 * openDepth},
		"row-3-rear":  {Side: "hot", Volume: 1.8 * 1.2 * openDepth},
	} {
		got := b.aisles["hall"][name]
		if d := got.Volume - want.Volume; d > 1e-9 || d < -1e-9 {
			t.Errorf("%s has %v m3, want %v", name, got.Volume, want.Volume)
		}
		if got.Volume = want.Volume; got != want {
			t.Errorf("%s is %+v, want %+v", name, got, want)
		}
	}
}

// turned has all in a rack breathe from its rear.
func turned(s *site.Site, rack string) {
	is := *s.Racks[rack]
	is.Spots = slices.Clone(is.Spots)
	for i := range is.Spots {
		is.Spots[i].Breathes = layoutfile.Rear
	}
	s.Racks[rack] = &is
}

// Where most of what is in a rack breathes from the rear, that is its cold side.
func TestARackThatBreathesFromTheRear(t *testing.T) {
	s, from := hall(t)
	turned(s, "n1")
	b := &builder{is: from, aisles: map[string]map[string]updraft.Aisle{}, Plan: &Plan{site: s}}
	b.is.Racks = map[string]updraft.Rack{}
	if err := b.racks(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]string{"n1": {"hot-1", "row-1-front"}, "n2": {"row-1-front", "hot-1"}} {
		if got := b.is.Racks[name]; got.Cold != want[0] || got.Hot != want[1] {
			t.Errorf("%s breathes from %s into %s, want %q", name, got.Cold, got.Hot, want)
		}
	}
}

// What the feeds of a machine and of its pumps are is the site's: all that it names, by turns, or none.
func TestWhatHangsOnEachFeed(t *testing.T) {
	s, from := hall(t)
	outsideTrays(s, &from)
	s.Feeds["other"] = site.Feed{}
	for name, on := range map[string][]string{"own-tray-1": {"power", "other"}, "own-tray-2": nil, "cdu-1": {"power", "other"},
		"n1-node-1": {"power", "other"}} {
		e := s.Enclosures[name]
		e.From = on
		s.Enclosures[name] = e
	}
	node := from.Kinds.Devices["node"]
	node.Supplies = map[string]updraft.Supply{"psu1": {Cord: 1, Rated: 3000}, "psu2": {Cord: 2, Rated: 3000}}
	from.Kinds.Devices["node"] = node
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
func cappedInVain(s *site.Site, p *updraft.Plant) {
	outsideTrays(s, p)
	k := s.Kinds["tray"]
	k.Cap = nil
	s.Kinds["tray"] = k
	capTrays(p, 4000)
}

// withStrips gives the plant two PDUs, each with two banks of two outlets.
func withStrips(p *updraft.Plant) {
	bank := updraft.Bank{Breaker: "main", Rating: 2000, Outlets: 2}
	p.Kinds.PDUs = map[string]updraft.PDUKind{"strip": {Banks: []updraft.Bank{bank, bank}}}
	p.PDUs = map[string]updraft.PDU{"strip-{1..2}": {Kind: "strip", On: "power"}}
}

// cords has each of the nodes of the first rack hang on an outlet of its own, in the first bank of either PDU.
func cords(s *site.Site, p *updraft.Plant) {
	withStrips(p)
	p.Feeds["cord-{1..2}"] = updraft.Feed{On: "strip-{}/1"}
	for i, node := range []string{"n1-node-1", "n1-node-2"} {
		cord := []string{"cord-1", "cord-2"}[i]
		s.Feeds[cord] = site.Feed{}
		e := s.Enclosures[node]
		e.From = []string{cord}
		s.Enclosures[node] = e
	}
}

// A feed of the site may be one of a range of the plant file, and hang on an outlet. One bank of a PDU takes what is on it alone.
func TestCordsOnOutlets(t *testing.T) {
	s, from := hall(t)
	cords(s, &from)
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
	withStrips(&from)
	if _, err := Build(s, from); err != nil {
		t.Error(err)
	}
}

// A feed of the site that a plant file leaves out beside others may be a slip. A file without any means it.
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
		for name, u := range p.Rooms["hall"].AirHandlers {
			u.Feed = ""
			p.Rooms["hall"].AirHandlers[name] = u
		}
	}
}

// Of a machine on several loops nothing says which circuit is for which, so the plan has to.
func TestTheCircuitsOfAMachine(t *testing.T) {
	s, from := hall(t)
	outsideTrays(s, &from)
	k := s.Kinds["tray"]
	first, second := k.Physics.Coolant[0], k.Physics.Coolant[0]
	first.Name, second.Name = "gpus", "nics"
	k.Physics.Coolant = []physics.Coolant{first, second}
	serves := func() (all []string) {
		for _, e := range s.Loops["trays"].Serves {
			if s.Enclosures[e].Kind == "tray" {
				all = append(all, e)
			}
		}
		return all
	}()
	more := from.Loops["doors"]
	for name, want := range map[string]string{
		"a-loop": "circuits of the kind tray: gpus on a-loop, nics on trays (enclosures: 8)",
		"z-loop": "circuits of the kind tray: gpus on trays, nics on z-loop (enclosures: 8)",
	} {
		s.Loops[name], from.Loops[name] = site.Loop{Serves: append(slices.Clone(serves), "leaf-1")}, more
		p, err := Build(s, from)
		if err != nil {
			t.Fatal(err)
		}
		if got := p.Paired(); len(got) != 1 || got[0] != want {
			t.Errorf("with %s it says %q, want %q", name, got, want)
		}
		want := name + " takes no heat from the kind leaf, which has no circuit of coolant in the plant (enclosures: 1)"
		if got := p.Uncooled(); len(got) != 1 || got[0] != want {
			t.Errorf("with %s it says %q, want %q", name, got, want)
		}
		delete(s.Loops, name)
		delete(from.Loops, name)
	}
	p, err := Build(s, from)
	if err != nil || p.Paired() != nil || p.Uncooled() != nil {
		t.Errorf("on one loop each it says %q and %q, %v", p.Paired(), p.Uncooled(), err)
	}
}

func TestTheDepthOfAnOpenAisleIsInvented(t *testing.T) {
	r := newRig(t, false)
	var got []string
	for _, f := range r.p.Status().Invented {
		if strings.HasSuffix(f.Place, "/depth") && f.Is == openDepth {
			got = append(got, f.Place)
		}
	}
	if want := []string{"/rooms/hall/aisles/row-1-front/depth", "/rooms/hall/aisles/row-2-front/depth",
		"/rooms/hall/aisles/row-3-front/depth", "/rooms/hall/aisles/row-3-rear/depth"}; !slices.Equal(got, want) {
		t.Errorf("of the depths %q are said to be invented, want %q", got, want)
	}
}

func TestAPlantThatDoesNotFit(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(s *site.Site, p *updraft.Plant)
		says string
	}{
		{"racks", func(_ *site.Site, p *updraft.Plant) { p.Racks = map[string]updraft.Rack{"r": {}} }, "racks: "},
		{"devices", func(_ *site.Site, p *updraft.Plant) { p.Devices = map[string]updraft.Device{"d": {}} }, "devices: "},
		{"aisles", func(_ *site.Site, p *updraft.Plant) {
			r := p.Rooms["hall"]
			r.Aisles = map[string]updraft.Aisle{"a": {}}
			p.Rooms = map[string]updraft.Room{"hall": r}
		}, "rooms.hall.aisles: "},
		{"another room", func(_ *site.Site, p *updraft.Plant) { p.Rooms["other"] = p.Rooms["hall"] }, "rooms.other: "},
		{"no room", func(_ *site.Site, p *updraft.Plant) { delete(p.Rooms, "hall") }, "stands in hall"},
		{"no loop", func(_ *site.Site, p *updraft.Plant) { delete(p.Loops, "doors") }, "loops: "},
		{"the feeds of a loop's pumps", func(_ *site.Site, p *updraft.Plant) {
			l := p.Loops["trays"]
			l.Feeds = []string{"power", "power"}
			p.Loops["trays"] = l
		}, "loops.trays.feeds: "},
		{"a feed that is not there", func(_ *site.Site, p *updraft.Plant) { p.Feeds["powr"] = updraft.Feed{} }, "feeds.powr: "},
		{"one that hangs on another", func(_ *site.Site, p *updraft.Plant) { p.Feeds["powr"] = updraft.Feed{On: "power"} },
			"feeds.powr: "},
		{"a PDU as a feed", func(s *site.Site, p *updraft.Plant) {
			withStrips(p)
			s.Feeds["strip-2"] = site.Feed{}
		}, "pdus.strip-{1..2}: "},
		{"a feed with an enclosure's name", func(_ *site.Site, p *updraft.Plant) {
			p.Feeds["n1-node-{1..2}"] = updraft.Feed{On: "power"}
		}, "feeds.n1-node-{1..2}: the plant does not fit the site: enclosures.n1-node-1 of the site has that name too"},
		{"a PDU with an enclosure's name", func(_ *site.Site, p *updraft.Plant) {
			withStrips(p)
			p.PDUs["leaf-1"] = updraft.PDU{Kind: "strip", On: "power"}
		}, "pdus.leaf-1: the plant does not fit the site: enclosures.leaf-1 of the site has that name too"},
		{"a bus as a feed", func(s *site.Site, p *updraft.Plant) {
			s.Buses = map[string]site.Bus{"bar": {From: []string{"leaf-1"}, Need: 1}}
			p.Feeds["bar"] = updraft.Feed{}
		}, "feeds.bar: "},
		{"a kind that its platform has too", func(s *site.Site, p *updraft.Plant) {
			tray := p.Kinds.Devices["tray"]
			outsideTrays(s, p)
			p.Kinds.Devices["tray"] = tray
		}, "kinds.devices.tray: "},
		{"no kind", func(_ *site.Site, p *updraft.Plant) { delete(p.Kinds.Devices, "tray") }, "has no physics"},
		{"a kind that nobody works out", func(_ *site.Site, p *updraft.Plant) {
			p.Kinds.Devices["tray"] = updraft.DeviceKind{Outside: true}
		}, "has no physics"},
		{"a rack without its spot", func(s *site.Site, _ *updraft.Plant) {
			s.Places["n1"], s.Racks["n1"] = site.Place{Kind: "rack", In: "hall"}, nil
		}, "enclosures.n1-node-1: the plant does not fit the site: it is in n1, which is in hall and has no `at` there"},
		{"no kind of door", func(s *site.Site, _ *updraft.Plant) { s.Plant.Doors = nil }, "cooled door"},
		{"a door before the machines", func(s *site.Site, _ *updraft.Plant) { turned(s, "n3") }, "breathe from"},
		{"a rack that is not there", func(s *site.Site, _ *updraft.Plant) { s.Plant.Racks["x"] = "strips" }, "plant.racks.x: "},
		{"an aisle that is not there", func(s *site.Site, _ *updraft.Plant) { s.Plant.Aisles["x"] = "grilles" },
			"plant.aisles.x: "},
		{"what updraft refuses", func(s *site.Site, _ *updraft.Plant) { s.Plant.Aisles["hot-1"] = "x" }, "no kind of aisle"},
		{"a tray without coolant", func(s *site.Site, _ *updraft.Plant) {
			l := s.Loops["trays"]
			l.Serves = slices.DeleteFunc(slices.Clone(l.Serves), func(e string) bool { return e == "t1-tray-1" })
			s.Loops["trays"] = l
		}, "enclosures.t1-tray-1: "},
		{"a cap for a machine that takes none", cappedInVain,
			"capping: the plant does not fit the site: t1-tray-1 is capped, and its platform tray has nothing "},
		{"the same in a plant that comes to no rest", func(s *site.Site, p *updraft.Plant) {
			cappedInVain(s, p)
			hall := p.Rooms["hall"]
			hall.AirHandlers = nil
			p.Rooms["hall"] = hall
		}, "capping: the plant does not fit the site: t1-tray-1 is capped, and its platform tray has nothing "},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, p := hall(t)
			p.Rooms = maps.Clone(p.Rooms)
			c.do(s, &p)
			if _, err := Build(s, p); !errors.Is(err, ErrPlant) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("it gives %v, want %q", err, c.says)
			}
		})
	}
}
