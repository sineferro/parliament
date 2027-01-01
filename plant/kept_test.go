// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sineferro/roost/format/plantfile"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// aloft is the example with PDUs, a transfer switch, a generator and chillers, with supplies in it that can be broken.
func aloft(t *testing.T) (*site.Site, *plantfile.File) {
	t.Helper()
	return example(t, chillersSite, exampleRoost)
}

// stands is all that is switched off, cut or broken in the plant, and what the site has as off.
func (r *rig) stands() string {
	st, f := r.p.Status().Plant, r.m.State()
	var all []string
	add := func(is bool, format string, of ...any) {
		if is {
			all = append(all, fmt.Sprintf(format, of...))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(st.Feeds)) {
		is := st.Feeds[name]
		add(is.Off, "%s off", name)
		add(!is.Live, "%s dark", name)
		add(is.Breaker != nil && is.Breaker.Open, "%s open", name)
		add(is.Transfer != nil && is.Transfer.Other, "%s turned", name)
		add(is.Generator != nil && is.Generator.Runs, "%s runs", name)
	}
	for _, name := range slices.Sorted(maps.Keys(st.Loops)) {
		for i, p := range st.Loops[name].Pumps {
			add(p.Off, "%s/%d off", name, i+1)
			add(!p.Runs, "%s/%d stands", name, i+1)
		}
		for i, c := range st.Loops[name].Chillers {
			add(c.Off, "chiller %s/%d off", name, i+1)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(st.Devices)) {
		for _, supply := range slices.Sorted(maps.Keys(st.Devices[name].Supplies)) {
			add(st.Devices[name].Supplies[supply].Failed, "%s/%s failed", name, supply)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(f.Feeds)) {
		add(!f.Feeds[name].On, "site %s off", name)
	}
	for _, name := range slices.Sorted(maps.Keys(f.Loops)) {
		add(f.Loops[name].State != facts.LoopOK, "site %s %s", name, f.Loops[name].State)
	}
	return strings.Join(all, ", ")
}

// What somebody did to the plant is so in the next run, is shown so, and is undone by the act that undoes it.
func TestWhatWasDoneIsKept(t *testing.T) {
	for _, c := range []struct{ do, of, has, undo string }{
		{"feed/off", "strip-a/1", "strip-a/1 off", "feed/on"},
		{"feed/off", "strip-a", "strip-a off", "feed/on"},
		{"feed/off", "strip-a/bank1", "strip-a/bank1 off", "feed/on"},
		{"breaker/open", "strip-a/bank1", "strip-a/bank1 open", "breaker/close"},
		{"feed/off", "genset", "genset off", "feed/on"},
		{"feed/off", "node-1-a", "node-1-a off", "feed/on"},
		{"pump/off", "facility/1", "facility/1 off", "pump/on"},
		{"pump/off", "facility", "facility/2 off", "pump/on"},
		{"chiller/off", "facility/2", "chiller facility/2 off", "chiller/on"},
		{"supply/fail", "node-1/psu1", "node-1/psu1 failed", "supply/mend"},
	} {
		t.Run(c.do+" "+c.of, func(t *testing.T) {
			s, from := aloft(t)
			r := rigOf(t, s, from)
			r.goes(3 * time.Second)
			whole := r.stands()
			r.do(c.do, c.of)
			r.goes(3 * time.Second)
			was := r.stands()
			if !strings.Contains(was, c.has) {
				t.Fatalf("done, it has %q, without %q", was, c.has)
			}
			r = r.again()
			if got := r.stands(); got != was {
				t.Errorf("started again it has\n%q, want\n%q", got, was)
			}
			r.goes(3 * time.Second)
			if got := r.stands(); got != was || r.acts != nil {
				t.Errorf("a while later it has\n%q, want\n%q, and did %q", got, was, r.acts)
			}
			r.do(c.undo, c.of)
			r.goes(3 * time.Second)
			if got := r.stands(); got != whole {
				t.Errorf("undone it has\n%q, want\n%q", got, whole)
			}
		})
	}
}

// A run that ends while a switch waits, or a generator starts or runs, leaves the next one to go on with that.
func TestASwitchOfARunThatGoesOn(t *testing.T) {
	for _, ends := range []time.Duration{time.Second, 10 * time.Second, 40 * time.Second} {
		s, from := aloft(t)
		r := rigOf(t, s, from)
		r.goes(3 * time.Second)
		r.fact(feed("street", false))
		r.goes(ends)
		was := r.stands()
		r = r.again()
		if got := r.stands(); got != was {
			t.Errorf("after %v it has\n%q, want\n%q", ends, got, was)
		}
		r.goes(40*time.Second - ends)
		if got := r.stands(); got != "board turned, genset runs, street off, street dark, site street off" {
			t.Errorf("ended after %v, in the end it has %q", ends, got)
		}
	}
}

// Without its generator the machines stay dark, however often the site starts.
func TestAGeneratorThatIsOffStaysSo(t *testing.T) {
	s, from := aloft(t)
	r := rigOf(t, s, from)
	r.do("feed/off", "genset")
	r.fact(feed("street", false))
	r.goes(10 * time.Second)
	was := r.stands()
	r = r.again()
	r.goes(60 * time.Second)
	if got := r.stands(); got != was || r.m.State().Enclosures["node-1"].AC {
		t.Errorf("started again it has\n%q, want\n%q", got, was)
	}
	r.do("feed/on", "genset")
	r.goes(60 * time.Second)
	if !r.m.State().Enclosures["node-1"].AC {
		t.Errorf("with the generator it has %q", r.stands())
	}
}

// changed is aloft with a PDU, an air handler, a server and its cord that were not there, each before others by its name, and
// without a tray, a chiller and the probe.
func changed(t *testing.T) (*site.Site, *plantfile.File) {
	t.Helper()
	s, from := aloft(t)
	from.PDUs["a-strip"] = plantfile.PDU{Kind: "strip", On: "board"}
	s.Feeds["a-cord"], from.Feeds["a-cord"] = site.Feed{}, plantfile.Feed{On: "a-strip/1"}
	e := s.Enclosures["node-1"]
	e.From, e.Need = []string{"a-cord"}, 1
	e.At = site.Position{Place: "hall"}
	s.Enclosures["a-node"] = e
	hall := from.Halls["hall"]
	hall.AirHandlers["a-unit"] = hall.AirHandlers["unit"]
	delete(s.Enclosures, "t1-tray-4")
	l := s.Loops["trays"]
	l.Serves = slices.DeleteFunc(slices.Clone(l.Serves), func(e string) bool { return e == "t1-tray-4" })
	l.Left.Serves = slices.DeleteFunc(slices.Clone(l.Left.Serves), func(e string) bool { return e == "t1-tray-4" })
	s.Loops["trays"] = l
	chilled := from.Kinds.Loops["chilled"]
	chillers := *chilled.Chillers
	chillers.Number = 1
	chilled.Chillers = &chillers
	from.Kinds.Loops["chilled"] = chilled
	facility := from.Loops["facility"]
	facility.ChillerFeeds = facility.ChillerFeeds[:1]
	from.Loops["facility"] = facility
	delete(from.Probes, "front")
	return s, from
}

// A run whose files have changed goes on with all that is still there, whatever its place in the lists is now.
func TestAChangedPlantGoesOn(t *testing.T) {
	s, from := aloft(t)
	r := rigOf(t, s, from)
	r.goes(3 * time.Second)
	r.fact(feed("street", false))
	r.goes(40 * time.Second)
	for _, a := range [][2]string{{"feed/off", "strip-a/1"}, {"breaker/open", "strip-b/bank2"}, {"airHandler/off", "hall/unit"},
		{"aisle/open", "hall/hot-1"}, {"pump/off", "trays/1"}, {"supply/fail", "node-1/psu1"}} {
		r.do(a[0], a[1])
	}
	r.do("load", "node-2/chips", 0.25)
	r.goes(3 * time.Second)
	had := r.stands()
	warm := r.p.Status().Plant.Rooms["hall"].Temperature
	s, from = changed(t)
	plan, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	r = r.on(plan, r.p.Keep())
	r.goes(time.Second)
	if got := r.stands(); got != had || r.acts != nil {
		t.Errorf("it has\n%q, want\n%q, and did %q", got, had, r.acts)
	}
	st, is := r.p.Status().Plant, r.state()
	hall := st.Rooms["hall"]
	if hall.AirHandlers["unit"].Flow != 0 || hall.AirHandlers["a-unit"].Flow == 0 || !near(hall.Temperature, warm, 0.5) {
		t.Errorf("the hall is at %v C, and was at %v, with %+v and %+v", hall.Temperature, warm, hall.AirHandlers["unit"],
			hall.AirHandlers["a-unit"])
	}
	at := func(name string) int { return slices.Index(plan.model.Devices(), plan.device(name)) }
	if n1, n2 := is.Devices[at("node-1")], is.Devices[at("node-2")]; n1.Loads[0] != 1 || n2.Loads[0] != 0.25 {
		t.Errorf("the servers have the loads %v and %v", n1.Loads, n2.Loads)
	}
	if !slices.Contains(is.Rooms[0].Opened, true) {
		t.Error("the aisle is shut")
	}
	for _, want := range []string{
		`msg="new in the plant, so it begins at rest" name="feed a-strip"`,
		`msg="new in the plant, so it begins at rest" name="enclosure a-node"`,
		`msg="new in the plant, so it begins at rest" name="air handler hall/a-unit"`,
		`msg="no longer in the plant, so what it was is dropped" name="enclosure t1-tray-4"`,
		`msg="no longer in the plant, so what it was is dropped" name="probe front"`,
		`msg="another than it was in the plant, so it begins at rest" name="loop facility"`,
	} {
		if strings.Count(r.told.String(), want+"\n") != 1 {
			t.Errorf("nothing says %s:\n%s", want, r.told.String())
		}
	}
	if told := r.told.String(); strings.Contains(told, "a-strip/") || strings.Contains(told, "loop trays") ||
		strings.Contains(told, "enclosure node") {
		t.Errorf("it says what is not so:\n%s", r.told.String())
	}
	r.do("feed/on", "strip-a/1")
	r.do("breaker/close", "strip-b/bank2")
	r.do("pump/on", "trays/1")
	r.do("supply/mend", "node-1/psu1")
	r.goes(3 * time.Second)
	if got := r.stands(); got != "board turned, genset runs, street off, street dark, site street off" {
		t.Errorf("undone it has %q", got)
	}
}

// Each thing that a plant remembers is carried into one that has others too.
func TestEachThingIsCarried(t *testing.T) {
	made := func(more bool) *rig {
		s, from := aloft(t)
		from.Probes["other"] = from.Probes["front"]
		most := 5000.
		from.Kinds.Capping = kindsOf(t, "capping: {program: {from: invented, delay: 5}}").Capping
		program := plantfile.Capping{Kind: "program", Limit: 1e5, Most: &most, Of: []string{"n1/node-1"}}
		from.Capping = map[string]plantfile.Capping{"program": program}
		job := plantfile.Job{From: "invented", Of: []string{"t1/tray-1"}, Low: 0.2, High: 0.9, Period: 60, Share: 0.5}
		from.Jobs = map[string]plantfile.Job{"job": job}
		if more {
			from.Probes["another"], from.Capping["another"] = from.Probes["front"], program
			job.Of = []string{"t1/tray-2"}
			from.Jobs["another"] = job
		}
		return rigOf(t, s, from)
	}
	r := made(false)
	r.do("probe/off", "other")
	r.do("capping/off", "program")
	r.do("job/stop", "job")
	r.do("airHandler/off", "hall/unit")
	r.goes(5 * time.Minute)
	was := r.p.Status().Plant
	next := r.on(made(true).p.Plan, r.p.Keep())
	next.goes(time.Second)
	is := next.p.Status().Plant
	if is.Probes["other"].Temperature != nil || is.Probes["another"].Temperature == nil || !is.Capping["program"].Off ||
		is.Capping["another"].Off || is.Jobs["job"].Runs || !is.Jobs["another"].Runs {
		text, _ := json.Marshal([]any{is.Probes, is.Capping, is.Jobs})
		t.Errorf("it has the probes, programs and jobs %s", text)
	}
	if hall := was.Rooms["hall"].Temperature; hall < 24 || !near(is.Rooms["hall"].Temperature, hall, 0.5) || is.Seconds != 301 {
		t.Errorf("at %v s the hall is at %v C, and was at %v", is.Seconds, is.Rooms["hall"].Temperature, hall)
	}
}

// A feed whose breaker opened has power once it has none, as nobody could close it, though all names are as before.
func TestABreakerThatMoved(t *testing.T) {
	s, from := hall(t)
	r := rigOf(t, s, from)
	r.do("breaker/open", "power")
	r.goes(3 * time.Second)
	kept := r.p.Keep()
	s, from = hall(t)
	power, cooling := from.Feeds["power"], from.Feeds["cooling"]
	power.Breaker, cooling.Breaker = cooling.Breaker, power.Breaker
	power.Rating, cooling.Rating = cooling.Rating, power.Rating
	from.Feeds["power"], from.Feeds["cooling"] = power, cooling
	plan, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	r = r.on(plan, kept)
	r.goes(3 * time.Second)
	is := r.p.Status().Plant.Feeds
	if b := is["cooling"].Breaker; !is["power"].Live || b == nil || b.Open || !is["cooling"].Live {
		t.Errorf("the feed with the breaker now is %+v with %+v, and the other one %+v", is["cooling"], b, is["power"])
	}
}

// What the site says of a feed, a loop and an enclosure holds in a plant that has changed, and no older word of it is taken for a
// new one, though the site counts from 0 again where its own file has changed.
func TestWhatTheSiteSaysOfAChangedPlant(t *testing.T) {
	with := func(change func(s *site.Site, p *plantfile.File)) *Plan {
		s, from := hall(t)
		change(s, from)
		plan, err := Build(s, from)
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	another := func(_ *site.Site, p *plantfile.File) {
		p.Halls["hall"].AirHandlers["another"] = p.Halls["hall"].AirHandlers["unit-1"]
	}
	out := func(name string, is bool) facts.Act {
		return facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: name, Out: is}}
	}
	for _, c := range []struct {
		name     string
		do, undo func(r *rig)
		change   func(s *site.Site, p *plantfile.File)
		was, is  string
	}{
		{"a breaker that opened after somebody closed it", func(r *rig) {
			r.fact(feed("power", false))
			r.fact(feed("power", true))
			r.goes(time.Second)
			r.do("breaker/open", "power")
		}, func(r *rig) { r.fact(feed("power", true)) }, another, "false lost false false", "true ok true true"},
		{"pumps that were stopped after somebody had them run", func(r *rig) {
			r.fact(loop("trays", facts.LoopLost))
			r.fact(loop("trays", facts.LoopOK))
			r.goes(time.Second)
			r.do("pumps/run", "trays", 0)
		}, func(r *rig) { r.fact(loop("trays", facts.LoopOK)) }, another, "true lost true false", "true ok true true"},
		{"a pump unit that is out", func(r *rig) { r.fact(out("cdu-1", true)) }, func(r *rig) { r.fact(out("cdu-1", false)) },
			another, "true lost true false", "true ok true true"},
		{"the same, and its pumps are others now", func(r *rig) { r.fact(out("cdu-1", true)) },
			func(r *rig) { r.fact(out("cdu-1", false)) }, func(_ *site.Site, p *plantfile.File) {
				kind := p.Kinds.Loops[p.Loops["trays"].Kind]
				kind.Pumps++
				p.Kinds.Loops[p.Loops["trays"].Kind] = kind
			}, "true lost true false", "true ok true true"},
	} {
		both(t, c.name, func(t *testing.T, moves func(*rig)) {
			r := newRig(t, false)
			moves(r)
			r.goes(3 * time.Second)
			c.do(r)
			r.goes(3 * time.Second)
			if got := r.has(); got != c.was {
				t.Fatalf("at first it has %s, want %s", got, c.was)
			}
			kept := r.p.Keep()
			r = r.counted(with(c.change), kept)
			r.goes(3 * time.Second)
			if got := r.has(); got != c.was || r.acts != nil {
				t.Errorf("changed it has %s, want %s, and did %q", got, c.was, r.acts)
			}
			c.undo(r)
			r.goes(3 * time.Second)
			if got := r.has(); got != c.is {
				t.Errorf("in the end it has %s, want %s", got, c.is)
			}
		})
	}
}

// The water of a loop comes back as it was, though it is the changed plant that sees it come. An enclosure and a bus that got
// their power back between the runs have it.
func TestWhatComesBackInAChangedPlant(t *testing.T) {
	both(t, "", comesBack)
}

func comesBack(t *testing.T, moves func(*rig)) {
	s, from := withBus(t)
	r := rigOf(t, s, from)
	moves(r)
	r.goes(3 * time.Second)
	flow := r.p.Status().Plant.Loops["trays"].Far.Flow
	r.do("door/open", "n3")
	r.fact(loop("facility", facts.LoopLost))
	r.fact(feed("power", false))
	r.goes(3 * time.Second)
	kept := r.p.Keep()
	r.fact(feed("power", true))
	s, from = withBus(t)
	from.Halls["hall"].AirHandlers["another"] = from.Halls["hall"].AirHandlers["unit-1"]
	plan, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	r = r.on(plan, kept)
	r.goes(3 * time.Second)
	if is := r.p.Status().Plant; is.Loops["trays"].Far.Flow != 0 || is.Devices["t1-tray-1"].Watts < 100 ||
		!is.Devices["leaf-2"].Live {
		t.Errorf("the water flows by %v l/min, a tray draws %v W, and what hangs on the bus has power: %v",
			is.Loops["trays"].Far.Flow, is.Devices["t1-tray-1"].Watts, is.Devices["leaf-2"].Live)
	}
	if r.pumps("trays") == 0 {
		t.Error("its pumps stand, though their unit has power")
	}
	if r.dial == nil && !slices.ContainsFunc(r.state().Rooms[0].Doors, func(d updraft.DoorState) bool { return d.Open }) {
		t.Error("the door is shut")
	}
	r.fact(loop("facility", facts.LoopOK))
	r.goes(3 * time.Second)
	if got := r.p.Status().Plant.Loops["trays"].Far.Flow; got != flow || flow == 0 {
		t.Errorf("the water comes back with %v l/min, want %v", got, flow)
	}
}

// A number of the plant that no longer allows for what one thing was has that thing alone begin at rest.
func TestAWaitThatIsTooLongNow(t *testing.T) {
	s, from := aloft(t)
	r := rigOf(t, s, from)
	r.goes(3 * time.Second)
	r.do("feed/off", "strip-a/1")
	r.fact(feed("street", false))
	r.goes(5 * time.Second)
	starts, board := 3., from.Feeds["board"]
	from.Feeds["genset"] = plantfile.Feed{Generator: &plantfile.Generator{Starts: starts}}
	from.Feeds["board"] = board
	plan, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	r = r.on(plan, r.p.Keep())
	if got := r.told.String(); got != `msg="another than it was in the plant, so it begins at rest" name="feed genset"`+"\n" {
		t.Errorf("it says %q", got)
	}
	r.goes(5 * time.Second)
	if got := r.stands(); !strings.Contains(got, "genset runs") || !strings.Contains(got, "strip-a/1 off") {
		t.Errorf("it has %q", got)
	}
}

// What a state has at each place is what the names say. The numbers in them would come in another order as text.
func TestTheNamesOfAState(t *testing.T) {
	s, from := aloft(t)
	units := from.Halls["hall"].AirHandlers
	for i := range 11 {
		units[fmt.Sprintf("unit-%d", i+1)] = units["unit"]
	}
	for i := range 10 {
		from.Probes[fmt.Sprintf("front-%d", i+2)] = from.Probes["front"]
	}
	most := 5000.
	from.Kinds.Capping = kindsOf(t, "capping: {program: {from: invented, delay: 5}}").Capping
	program := plantfile.Capping{Kind: "program", Limit: 1e5, Most: &most, Of: []string{"n1/node-1"}}
	from.Capping = map[string]plantfile.Capping{"p9": program, "p10": program}
	r := rigOf(t, s, from)
	m, start, has := r.p.Plan.model, *r.state(), r.p.has
	after := func(verb updraft.Verb, of string) updraft.State {
		t.Helper()
		is, err := m.Act(start, updraft.Act{Do: verb, Of: of})
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	for i, f := range has.Feeds {
		if after(updraft.FeedOff, f.Name).On[i] {
			t.Errorf("feed %d is not %s", i, f.Name)
		}
	}
	for i, l := range has.Loops {
		if after(updraft.PumpOff, l.Name).Loops[i].Out == nil {
			t.Errorf("loop %d is not %s", i, l.Name)
		}
	}
	for i, d := range has.Devices {
		if !after(updraft.DeviceOff, r.p.Plan.device(d.Name)).Devices[i].Off {
			t.Errorf("device %d is not %s", i, d.Name)
		}
	}
	for i, p := range has.Probes {
		if !after(updraft.ProbeOff, p.Name).Probes[i].Off {
			t.Errorf("probe %d is not %s", i, p.Name)
		}
	}
	for i, p := range has.Programs {
		if !after(updraft.CappingOff, p.Name).Capping[i].Off {
			t.Errorf("program %d is not %s", i, p.Name)
		}
	}
	for i, u := range has.Rooms[0].AirHandlers {
		if !after(updraft.AirHandlerOff, "hall/"+u.Name).Rooms[0].AirHandlers[i].Off {
			t.Errorf("air handler %d is not %s", i, u.Name)
		}
	}
	for i, a := range has.Rooms[0].Aisles {
		if a.Is == "true" && !after(updraft.AisleOpen, "hall/"+a.Name).Rooms[0].Opened[i] {
			t.Errorf("aisle %d is not %s", i, a.Name)
		}
	}
	if len(has.Probes) != 11 || len(has.Rooms[0].AirHandlers) != 12 || len(has.Programs) != 2 {
		t.Errorf("there are %+v", has)
	}
	s, from = hall(t)
	r = rigOf(t, s, from)
	doors := 0
	for i, rack := range r.p.has.Rooms[0].Racks {
		if is, err := r.p.Plan.model.Act(*r.state(), updraft.Act{Do: updraft.DoorOpen, Of: rack.Name}); err == nil {
			if doors++; !is.Rooms[0].Doors[i].Open || rack.Is != "true" {
				t.Errorf("rack %d is not %s", i, rack.Name)
			}
		}
	}
	if doors != 3 {
		t.Errorf("%d racks have a door", doors)
	}
}

// What was kept before a kill has each act, and each thing that happened in the plant, and nothing is written for a step in which
// nothing did.
func TestWhatAKillLeaves(t *testing.T) {
	s, from := aloft(t)
	r := rigOf(t, s, from)
	r.goes(3 * time.Second)
	if r.stored != nil {
		t.Error("it is kept though nothing happened")
	}
	r.do("feed/off", "genset")
	if next := r.on(r.p.Plan, r.stored); !strings.Contains(next.stands(), "genset off") {
		t.Errorf("after an act the next run has %q", next.stands())
	}
	r.do("feed/on", "genset")
	r.fact(feed("street", false))
	r.stored = nil
	r.deny = fmt.Errorf("the site has turned")
	r.goes(time.Second)
	if r.stored == nil {
		t.Error("the feed is dark, and that is not kept")
	}
}

func TestAPlantThatCannotBeRead(t *testing.T) {
	r := newRig(t, false)
	for _, bad := range []string{``, `7`, `{}`, `{"plant": {}, "seen": {"feeds": {}}}`} {
		_, err := New(t.Context(), Config{Plan: r.p.Plan, Keeper: r, Time: r, Log: r.log, Kept: []byte(bad)})
		if !errors.Is(err, ErrKept) {
			t.Errorf("%q gives %v", bad, err)
		}
	}
}
