// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/updraft/device"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/updraft/edge"
	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// rig is a plant whose site is a model of the facts and what the test says of the machines. It stands in for a keeper, whose own
// tests have the nodes.
type rig struct {
	dial func(*Plan) (simulator, error) // nil for a plant in this process
	testing.TB
	p     *Plant
	s     *site.Site
	m     *facts.Model
	log   *events.Log
	now   time.Time
	read  map[string]facts.Reading
	given map[string][]reconcile.Input
	acts  []string
	calls int // of ActIf

	stored json.RawMessage // the plant as of the last Store
	told   strings.Builder // to the program's log by a run that goes on
	deny   error
	scale  float64        // 0 for 1
	waits  chan time.Time // gets what Run waits for, if there is one
}

func (r *rig) Now() time.Time { return r.now }
func (r *rig) Scale() float64 { return cmp.Or(r.scale, 1) }
func (r *rig) UntilBy(ctx context.Context, at func(float64) time.Time) error {
	if r.waits != nil {
		r.waits <- at(r.Scale())
	}
	<-ctx.Done()
	return ctx.Err()
}
func (r *rig) Edge() reconcile.Edge {
	return reconcile.Edge{Read: r.read, Facts: r.m.State(), Words: r.m.Words()}
}
func (r *rig) Give(inputs map[string][]reconcile.Input, powerless facts.Powerless) {
	r.given = inputs
	r.m.Powerless(powerless)
}

func (r *rig) ActIf(_ uint64, acts ...facts.Act) error {
	r.calls++
	for _, a := range acts {
		text, err := json.Marshal(a)
		if err != nil {
			r.Error(err)
		}
		r.acts = append(r.acts, string(text))
		if r.deny == nil {
			r.fact(a)
		}
	}
	return r.deny
}

func (r *rig) Store() { r.stored = r.p.Keep() }

func (r *rig) fact(a facts.Act) {
	r.Helper()
	if _, err := r.m.Apply(a); err != nil {
		r.Fatal(err)
	}
	r.m.Settle()
}

// newRig is the hall. In it the trays are machines that say themselves what they do, if outside.
func newRig(t testing.TB, outside bool) *rig {
	t.Helper()
	s, from := hall(t)
	if outside {
		outsideTrays(s, from)
	}
	return rigOf(t, s, from)
}

// outsideTrays has the trays of the hall be machines that say themselves what they do. Four parts of each take a cap.
func outsideTrays(s *site.Site, p *plantfile.File) {
	of := physics.Passage{Full: 0.2, Stops: 170}
	face := physics.Face{Intake: of, Total: of, Misreads: 0.3}
	k := s.Kinds["tray"]
	k.Physics = &physics.Device{Feeds: []physics.Feed{{}},
		Air:   physics.Air{Inlet: "in", Sensor: "in.shown", Flow: "in.flow", Face: &face},
		Tells: map[string]string{physics.Exhaust: "out", physics.Shed: "shed", physics.Speed: "speed"},
		Coolant: []physics.Coolant{{Inlet: "cold", Flow: "cold.flow",
			Stream: physics.Stream{Tells: map[string]string{physics.Heat: "heat", physics.Passes: "passes"}}}}}
	k.Cap = &site.Cap{Signal: "cap", Parts: []string{"q:gpu1", "q:gpu2", "q:gpu3", "q:gpu4"}}
	s.Kinds["tray"] = k
	heard(p, "tray", k.Physics)
}

// capTrays has a program hold the trays of the first rack to so many watts together.
func capTrays(t testing.TB, p *plantfile.File, limit float64) {
	t.Helper()
	most := 5000.
	p.Kinds.Capping = kindsOf(t, "capping: {program: {from: invented, delay: 5}}").Capping
	p.Capping = map[string]plantfile.Capping{"trays": {Kind: "program", From: "invented", Limit: limit, Most: &most,
		Of: []string{"t1/tray-1", "t1/tray-2", "t1/tray-3", "t1/tray-4"}}}
}

func rigOf(t testing.TB, s *site.Site, from *plantfile.File) *rig {
	t.Helper()
	return rigBeside(t, s, from, nil)
}

// rigBeside is rigOf with the plant in what dial gives, nil for this process.
func rigBeside(t testing.TB, s *site.Site, from *plantfile.File, dial func(*Plan) (simulator, error)) *rig {
	t.Helper()
	plan, err := Build(s, from)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{TB: t, s: s, m: facts.New(s), log: events.New(1000), now: time.Unix(1000, 0), read: map[string]facts.Reading{}}
	c := Config{Plan: plan, Keeper: r, Time: r, Log: r.log, Logger: slog.New(slog.DiscardHandler)}
	r.dial = dial
	r.starts(c)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// says has every tray say what it does.
// starts has the plant begin, wherever it is worked out.
func (r *rig) starts(c Config) {
	r.Helper()
	if r.dial != nil {
		c.Beside, c.Base, c.dial = &beside.Place{}, clock.Real(), func() (simulator, error) { return r.dial(c.Plan) }
	}
	var err error
	if r.p, err = New(r.Context(), c); err != nil {
		r.Fatal(err)
	} else if r.p.sim == nil {
		r.Logf("nothing is known of it: %+v", r.log.After(0, 10).Events)
	}
}

func (r *rig) says(watts, heat float64) {
	for name, e := range r.s.Enclosures {
		if e.Kind == "tray" {
			text := func(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }
			r.read[name] = facts.Reading{"q:chassis.power": text(watts), "q:out": text(watts - heat), "q:shed": "0",
				"q:speed": "0.5", "q:heat": text(heat), "q:passes": "0.6"}
		}
	}
}

// state is the plant's, of one in this process.
func (r *rig) state() *updraft.State { return &r.p.inside.is }

func (r *rig) step() {
	r.Helper()
	if err := r.p.step(r.Context()); err != nil {
		r.Error(err)
	}
}

func (r *rig) saves() []byte {
	r.Helper()
	b, err := r.p.Save(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	return b
}

func (r *rig) suits(state []byte) bool { return r.p.Suits(r.Context(), state) == nil }

func (r *rig) becomes(state []byte) (undo func(context.Context)) {
	r.Helper()
	undo, err := r.p.Become(r.Context(), state)
	if err != nil {
		r.Fatal(err)
	}
	return undo
}

func (r *rig) goes(d time.Duration) {
	for range d / time.Second {
		r.now = r.now.Add(time.Second)
		r.step()
	}
}

func (r *rig) do(verb, of string, to ...float64) {
	r.Helper()
	a := Act{Do: verb, Of: of}
	if to != nil {
		a.To = &to[0]
	}
	if err := r.p.Do(r.Context(), a); err != nil {
		r.Fatal(err)
	}
}

func (r *rig) kinds(of string) (all []string) {
	for _, e := range r.log.After(0, 1000).Events {
		if e.Kind == of {
			all = append(all, fmt.Sprintf("%s %s", e.Key, e.Value))
		}
	}
	return all
}

// pumps is how many pumps of a loop run.
func (r *rig) pumps(of string) int { return r.p.now.Pumps[of] }

func near(got, want, by float64) bool { return math.Abs(got-want) <= by }

func TestAHallAtRestStaysSo(t *testing.T) {
	r := newRig(t, false)
	was := r.p.Status().Plant
	r.goes(time.Minute)
	is := r.p.Status().Plant
	if !near(is.Rooms["hall"].Temperature, was.Rooms["hall"].Temperature, 0.2) ||
		!near(is.Loops["trays"].Return, was.Loops["trays"].Return, 0.2) {
		t.Errorf("the room went from %v to %v C", was.Rooms["hall"].Temperature, is.Rooms["hall"].Temperature)
	}
	if r.acts != nil || is.Feeds["power"].Watts < 50000 {
		t.Errorf("the site did %q, and the feed gives %v W", r.acts, is.Feeds["power"].Watts)
	}
	if len(is.Devices) != 24 || is.Devices["t1-tray-1"] == nil || is.Devices["n1-node-1"] == nil {
		t.Error("the devices do not have the names of the enclosures")
	}
}

// The air handlers and the water of the doors have a feed of their own, and so go on.
func TestALostFeed(t *testing.T) {
	r := newRig(t, false)
	was := r.p.Status().Plant
	r.fact(facts.Act{Feed: &facts.FeedAct{Feed: "power"}})
	r.goes(time.Minute)
	is := r.p.Status().Plant
	if is.Feeds["power"].Live || is.Feeds["power"].Watts != 0 || is.Devices["n1-node-1"].Live {
		t.Errorf("the feed gives %v W", is.Feeds["power"].Watts)
	}
	if is.Loops["trays"].Flow != 0 || is.Loops["doors"].Flow == 0 {
		t.Errorf("%v l/min go round for the trays, and %v for the doors", is.Loops["trays"].Flow, is.Loops["doors"].Flow)
	}
	if got, had := is.Rooms["hall"].Aisles["hot-1"].Temperature, was.Rooms["hall"].Aisles["hot-1"].Temperature; got >= had-1 {
		t.Errorf("the hot aisle has %v C, and had %v", got, had)
	}
	want := []string{`{"loop":{"loop":"own-loop","state":"lost"},"plant":true}`,
		`{"loop":{"loop":"trays","state":"lost"},"plant":true}`}
	if !slices.Equal(r.acts, want) {
		t.Errorf("the site did %q, want %q", r.acts, want)
	}
	r.acts = nil
	r.fact(facts.Act{Feed: &facts.FeedAct{Feed: "power", On: true}})
	r.goes(2 * time.Second)
	if is := r.p.Status().Plant; !is.Feeds["power"].Live || is.Loops["trays"].Flow == 0 {
		t.Error("the feed is back, and the plant is not")
	}
	if len(r.acts) != 2 || r.m.State().Loops["trays"].State != facts.LoopOK {
		t.Errorf("the site did %q", r.acts)
	}
}

// One of the two carries the hall alone, with the hot aisle warmer, and without both all that breathes there gets warm.
func TestALostAirHandler(t *testing.T) {
	r := newRig(t, false)
	was := r.p.Status().Plant
	r.do("airHandler/off", "hall/unit-1")
	r.goes(5 * time.Minute)
	is := r.p.Status().Plant
	units := is.Rooms["hall"].AirHandlers
	if units["unit-1"].Flow != 0 || units["unit-2"].Watts < 1.5*was.Rooms["hall"].AirHandlers["unit-2"].Watts {
		t.Errorf("unit-1 blows %v m3/s, and unit-2 takes %v W", units["unit-1"].Flow, units["unit-2"].Watts)
	}
	if got, had := is.Rooms["hall"].Aisles["hot-1"].Temperature, was.Rooms["hall"].Aisles["hot-1"].Temperature; got <= had {
		t.Errorf("the hot aisle has %v C, and had %v", got, had)
	}
	if got, had := is.Devices["n1-node-1"].Inlet, was.Devices["n1-node-1"].Inlet; got > had+1 {
		t.Errorf("a node breathes %v C, and did %v", got, had)
	}
	r.do("airHandler/off", "hall/unit-2")
	r.goes(5 * time.Minute)
	if got, had := r.p.Status().Plant.Devices["n1-node-1"].Inlet, was.Devices["n1-node-1"].Inlet; got <= had {
		t.Errorf("a node breathes %v C, and did %v", got, had)
	}
	if got := r.kinds(events.PlantAct); !slices.Equal(got, []string{"airHandler/off hall/unit-1", "airHandler/off hall/unit-2"}) {
		t.Errorf("the log has %q", got)
	}
}

func TestALostPump(t *testing.T) {
	r := newRig(t, false)
	was := r.p.Status().Plant.Loops["trays"]
	r.do("pumps/run", "trays", 1)
	r.goes(time.Minute)
	is := r.p.Status().Plant.Loops["trays"]
	if is.Flow <= 0 || is.Flow > was.Flow || is.Speed <= was.Speed {
		t.Errorf("one pump gives %v l/min at the speed %v, and two gave %v at %v", is.Flow, is.Speed, was.Flow, was.Speed)
	}
	if r.acts != nil {
		t.Errorf("the site did %q", r.acts)
	}
	for what, stop := range map[string]func(){
		"none is wanted": func() { r.do("pumps/run", "trays", 0) },
		"all are off":    func() { r.do("pump/off", "trays") },
	} {
		stop()
		r.goes(time.Second)
		if got := r.m.State().Loops["trays"].State; got != facts.LoopLost {
			t.Errorf("%s: the site has the loop %s", what, got)
		}
		r.fact(loop("trays", facts.LoopOK))
		r.goes(time.Second)
		if is := r.p.Status().Plant.Loops["trays"]; is.Flow == 0 || r.m.State().Loops["trays"].State != facts.LoopOK {
			t.Errorf("%s: the pumps do not run again as the site has the loop back", what)
		}
	}
}

// A pump is in a unit, so it stands while that is out, and the loop goes on by those of another.
func TestAPulledPumpUnit(t *testing.T) {
	pull := func(unit string, out bool) facts.Act {
		return facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: unit, Out: out}}
	}
	for _, c := range []struct {
		name  string
		units []string
		runs  int // with cdu-1 out
	}{{"the only one", []string{"cdu-1"}, 0}, {"one of two", []string{"cdu-1", "cdu-own"}, 1}} {
		t.Run(c.name, func(t *testing.T) {
			s, from := hall(t)
			l := s.Loops["trays"]
			l.From = c.units
			s.Loops["trays"] = l
			r := rigOf(t, s, from)
			is := func(when string, runs int) {
				t.Helper()
				st := r.p.Status().Plant.Loops["trays"]
				if got := r.pumps("trays"); got != runs || (st.Flow > 0) != (runs > 0) ||
					(r.m.State().Loops["trays"].State == facts.LoopOK) != (runs > 0) {
					t.Errorf("%s %d pumps run, want %d, with %v l/min, and the site has it %s", when, got, runs, st.Flow,
						r.m.State().Loops["trays"].State)
				}
			}
			r.goes(time.Second)
			is("at first", 2)
			r.fact(pull("cdu-1", true))
			r.goes(2 * time.Second)
			is("with it out", c.runs)
			r.fact(loop("trays", facts.LoopLost))
			r.goes(2 * time.Second)
			is("with the loop lost", 0)
			r.fact(loop("trays", facts.LoopOK))
			if c.runs == 0 && r.m.State().Loops["trays"].State == facts.LoopOK {
				t.Error("the site has the loop back with no pump there")
			}
			r.goes(2 * time.Second)
			is("with the loop to go on", c.runs)
			r.fact(pull("cdu-1", false))
			r.goes(2 * time.Second)
			is("with it back", 2)
		})
	}
}

// What somebody set outlasts a loss.
func TestALoopComesBackAsItWas(t *testing.T) {
	r := newRig(t, false)
	r.do("pumps/run", "trays", 1)
	r.do("water/flow", "trays", 60)
	r.goes(time.Second)
	for _, name := range []string{"trays", "facility"} {
		r.fact(loop(name, facts.LoopLost))
		r.goes(5 * time.Second)
		if is := r.p.Status().Plant.Loops["trays"]; is.Watts != 0 {
			t.Errorf("with %s lost its water takes %v W", name, is.Watts)
		}
		r.fact(loop(name, facts.LoopOK))
		r.goes(2 * time.Second)
	}
	i := slices.Index(r.p.Plan.model.Loops(), "trays")
	if is := r.state().Loops[i]; r.pumps("trays") != 1 || is.Water.Flow != 60 {
		t.Errorf("%d pumps run, with %v l/min of water, want 1 and 60", r.pumps("trays"), is.Water.Flow)
	}
}

func TestTheWaterOfALoop(t *testing.T) {
	r := newRig(t, false)
	was := r.p.Status().Plant.Loops["trays"].Supply
	r.fact(facts.Act{Loop: &facts.LoopAct{Loop: "facility", State: facts.LoopLost}})
	r.goes(20 * time.Second)
	if is := r.p.Status().Plant.Loops["trays"]; is.Watts != 0 || is.Supply < was+1 {
		t.Errorf("%v W go to water that is not there, and the coolant has %v C after %v", is.Watts, is.Supply, was)
	}
	r.fact(facts.Act{Loop: &facts.LoopAct{Loop: "facility", State: facts.LoopOK}})
	r.goes(2 * time.Second)
	if r.p.Status().Plant.Loops["trays"].Watts == 0 {
		t.Error("the water is back, and takes no heat")
	}
}

// chained has the trays cooled by the facility's loop, and that by two chillers.
func chained(from *plantfile.File) {
	kind := from.Kinds.Loops["chilled"]
	kind.Exchanger = nil
	kind.Chillers = &plantfile.Chillers{Number: 2, Watts: 60000, COP: 4, Restart: 30}
	from.Kinds.Loops["chillers"] = kind
	plates := from.Kinds.Loops["plates"]
	plates.Passes = 20
	from.Kinds.Loops["behind"] = plates
	facility := from.Loops["trays"]
	facility.Kind, facility.Water, facility.Set, facility.Running = "chillers", nil, 20, kind.Pumps
	facility.Hold, facility.Held = "speed", 1
	facility.Feeds, facility.ChillerFeeds = []string{"cooling"}, []string{"cooling", "power"}
	from.Loops["facility"] = facility
	for _, name := range []string{"trays", "own-loop"} {
		l := from.Loops[name]
		l.Kind, l.Water, l.Loop = "behind", nil, "facility"
		from.Loops[name] = l
	}
}

// Of a loop that another one cools, no water is a number that could stop: the site's word on that other one stops its pumps.
func TestALoopBehindChillers(t *testing.T) {
	s, from := hall(t)
	chained(from)
	r := rigOf(t, s, from)
	runs := func() (n int) {
		for _, c := range r.p.Status().Plant.Loops["facility"].Chillers {
			if c.Runs {
				n++
			}
		}
		return n
	}
	r.goes(3 * time.Second)
	if st := r.p.Status().Plant; runs() != 2 || st.Loops["trays"].Watts < 10000 || r.p.wrong != nil {
		t.Fatalf("%d chillers run, and the trays give %v W to them, %v", runs(), st.Loops["trays"].Watts, r.p.wrong)
	}
	r.do("chiller/off", "facility/2")
	r.goes(2 * time.Second)
	if got := r.kinds(events.Plant); runs() != 1 || !slices.Contains(got, "chiller/stopped facility/2") {
		t.Errorf("%d chillers run, and the log has %q", runs(), got)
	}
	r.fact(loop("facility", facts.LoopLost))
	r.goes(10 * time.Second)
	if st := r.p.Status().Plant; r.p.wrong != nil || st.Loops["facility"].Flow != 0 || st.Loops["trays"].Watts != 0 ||
		st.Loops["trays"].Flow == 0 {
		t.Errorf("with it lost %v l/min go round, and the trays give it %v W, %v", st.Loops["facility"].Flow,
			st.Loops["trays"].Watts, r.p.wrong)
	}
	r.fact(loop("facility", facts.LoopOK))
	r.do("chiller/on", "facility/2")
	r.goes(40 * time.Second)
	if st := r.p.Status().Plant; runs() != 2 || st.Loops["trays"].Watts < 10000 {
		t.Errorf("with it back %d chillers run, and the trays give %v W", runs(), st.Loops["trays"].Watts)
	}
}

// Somebody breaks a supply of a machine that updraft works out, by its name in the site: the other takes all.
func TestABrokenSupply(t *testing.T) {
	s, from := example(t, hallSite, exampleRoost)
	s.Feeds["other"] = site.Feed{}
	e := s.Enclosures["n1-node-1"]
	e.From = []string{"power", "other"}
	e.By = map[string]string{"feed1": "power", "feed2": "other"}
	s.Enclosures["n1-node-1"] = e
	r := rigOf(t, s, from)
	watts := func() float64 { return r.p.Status().Plant.Feeds["other"].Watts }
	r.goes(2 * time.Second)
	was := watts()
	if was < 100 {
		t.Fatalf("its other feed gives %v W", was)
	}
	r.do("supply/fail", "n1-node-1/psu1")
	r.goes(2 * time.Second)
	if is := r.p.Status().Plant.Devices["n1-node-1"]; !is.Supplies["psu1"].Failed || !near(watts(), 2*was, 0.1*was) {
		t.Errorf("its other feed gives %v W, and gave %v, %+v", watts(), was, is.Supplies["psu1"])
	}
	r.do("supply/mend", "n1-node-1/psu1")
	r.goes(2 * time.Second)
	if !near(watts(), was, 0.1*was) {
		t.Errorf("mended, its other feed gives %v W, and gave %v", watts(), was)
	}
}

// The example with two chillers loses the street. Its board is dark until the generator runs, and with it all that hangs on it,
// the chillers too. Each server has a cord in either strip, so a bank that is off takes one cord of each and stops none.
func TestTheChillersExample(t *testing.T) {
	s, from := example(t, chillersSite, exampleRoost)
	r := rigOf(t, s, from)
	of := func(name string) float64 { return r.p.Status().Plant.Feeds[name].Watts }
	works := func() (n int) {
		for _, name := range []string{"node-1", "node-2", "t1-tray-1", "t1-tray-2", "t1-tray-3", "t1-tray-4"} {
			if r.m.State().Enclosures[name].AC && r.p.Status().Plant.Devices[name].Watts > 1000 {
				n++
			}
		}
		return n
	}
	r.goes(3 * time.Second)
	if a, b := of("node-1-a"), of("node-1-b"); works() != 6 || r.acts != nil || a < 500 || !near(a, b, 1) {
		t.Fatalf("at first %d machines work, with %v and %v W by the cords of one, and the site did %q", works(), a, b, r.acts)
	}
	r.do("breaker/open", "strip-a/bank1")
	r.goes(3 * time.Second)
	if b := of("node-1-b"); works() != 6 || r.m.State().Feeds["node-1-a"].On || of("strip-a") != 0 || b < 1000 {
		t.Errorf("without one bank %d machines work, and one draws %v W by its other cord", works(), b)
	}
	r.do("breaker/close", "strip-a/bank1")
	r.fact(feed("street", false))
	r.goes(15 * time.Second) // it waits for 2, and the generator takes 20
	if works() != 0 || r.m.State().Feeds["node-1-b"].On {
		t.Errorf("before the generator runs %d machines work", works())
	}
	r.goes(15 * time.Second)
	if got := of("genset"); works() != 6 || got < 20000 {
		t.Errorf("once the generator runs %d machines work, and it gives %v W", works(), got)
	}
	r.goes(90 * time.Second)
	for i, c := range r.p.Status().Plant.Loops["facility"].Chillers {
		if !c.Runs {
			t.Errorf("chiller %d has not started again: %+v", i+1, c)
		}
	}
}

func newBus(t *testing.T) *rig {
	t.Helper()
	s, from := withBus(t)
	return rigOf(t, s, from)
}

// withBus is the hall with the second leaf on a bus that the first one feeds.
func withBus(t *testing.T) (*site.Site, *plantfile.File) {
	t.Helper()
	s, from := hall(t)
	s.Buses = map[string]site.Bus{"bar": {From: []string{"leaf-1"}, Need: 1}}
	leaf := s.Enclosures["leaf-2"]
	leaf.From = []string{"bar"}
	s.Enclosures["leaf-2"] = leaf
	return s, from
}

// The site says what a bus is, and the plant follows. What it carries is drawn again by what feeds it.
func TestABus(t *testing.T) {
	r := newBus(t)
	r.goes(3 * time.Second)
	is := func(when string, live bool) {
		t.Helper()
		st := r.p.Status().Plant
		if st.Feeds["bar"].Live != live || st.Devices["leaf-2"].Live != live || (st.Feeds["bar"].Watts > 0) != live ||
			st.Devices["leaf-1"].Watts < st.Feeds["bar"].Watts || r.m.State().Enclosures["leaf-2"].AC != live {
			t.Errorf("%s: the bus is %+v, the leaf that it feeds %+v, and the one that feeds it %+v", when, st.Feeds["bar"],
				st.Devices["leaf-2"], st.Devices["leaf-1"])
		}
	}
	is("at first", true)
	if err := r.p.Do(r.Context(), Act{Do: "feed/off", Of: "bar"}); !errors.Is(err, ErrBus) {
		t.Errorf("an act on it gives %v", err)
	}
	for _, broken := range []bool{true, false} {
		r.fact(facts.Act{Bus: &facts.BusAct{Bus: "bar", Broken: broken}})
		r.goes(3 * time.Second)
		is(fmt.Sprintf("broken %v", broken), !broken)
	}
}

func TestAPulledEnclosure(t *testing.T) {
	r := newRig(t, false)
	for _, out := range []bool{true, false} {
		r.fact(facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: "n1-node-1", Out: out}})
		r.goes(2 * time.Second)
		if is := r.p.Status().Plant.Devices["n1-node-1"]; is.Live == out {
			t.Errorf("out %v: it is live %v", out, is.Live)
		}
	}
}

func TestABreakerOpens(t *testing.T) {
	r := newRig(t, true)
	r.says(14000, 11000) // more than 1.55 of what the feed is for
	r.goes(2 * time.Minute)
	if got := r.kinds(events.Plant); len(got) == 0 || got[0] != "breaker/opened power" {
		t.Fatalf("the log has %q", got)
	}
	opened := r.log.After(0, 1000).Events[slices.IndexFunc(r.log.After(0, 1000).Events, func(e events.Event) bool {
		return e.Key == "breaker/opened"
	})].At
	if took := opened.Sub(time.Unix(1000, 0)); took < 30*time.Second || took > 65*time.Second {
		t.Errorf("it opened after %v", took)
	}
	if want := `{"feed":{"feed":"power","on":false},"plant":true}`; len(r.acts) != 3 || r.acts[0] != want || r.calls != 1 {
		t.Errorf("the site did %q by %d calls, want %q first, and all at once", r.acts, r.calls, want)
	}
	if r.m.State().Enclosures["t1-tray-1"].AC {
		t.Error("a machine has AC")
	}
	r.goes(time.Minute)
	if len(r.acts) != 3 {
		t.Errorf("the site did %q", r.acts)
	}
	r.says(3000, 2500)
	r.fact(facts.Act{Feed: &facts.FeedAct{Feed: "power", On: true}})
	r.goes(3 * time.Second)
	if is := r.p.Status().Plant.Feeds["power"]; !is.Live || is.Breaker.Open || !r.m.State().Enclosures["t1-tray-1"].AC {
		t.Error("the feed that is switched on has no power")
	}
}

// newBehind is the hall with a feed main before the feed of its machines, which has a breaker of its own.
func newBehind(t *testing.T) *rig {
	t.Helper()
	s, from := hall(t)
	s.Feeds["main"] = site.Feed{}
	power := from.Feeds["power"]
	power.On = "main"
	from.Feeds["power"], from.Feeds["main"] = power, plantfile.Feed{}
	return rigOf(t, s, from)
}

func feed(name string, on bool) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: name, On: on}} }

func loop(name, state string) facts.Act {
	return facts.Act{Loop: &facts.LoopAct{Loop: name, State: state}}
}

// has says what the site and the plant have of the feed of the machines and of the loop of the trays.
func (r *rig) has() string {
	f, st := r.m.State(), r.p.Status().Plant
	return fmt.Sprintf("%v %s %v %v", f.Feeds["power"].On, f.Loops["trays"].State, st.Feeds["power"].Live,
		st.Loops["trays"].Flow > 0)
}

// What somebody does to a feed or a loop holds, whatever the plant has it as by then. No machine gets AC meanwhile that it would
// not keep.
func TestWhatIsAskedInTheDark(t *testing.T) {
	for _, c := range []struct {
		name        string
		opens       string // the breaker that is open meanwhile, "" for main being off
		asked       []facts.Act
		dark, light string
	}{
		{"nothing", "", nil, "false lost false false", "true ok true true"},
		{"a loop is isolated", "", []facts.Act{loop("trays", facts.LoopIsolated)}, "false isolated false false",
			"true isolated true false"},
		{"a loop is lost for itself", "", []facts.Act{loop("trays", facts.LoopLost)}, "false lost false false",
			"true lost true false"},
		{"a loop is to go on", "", []facts.Act{loop("trays", facts.LoopLost), loop("trays", facts.LoopOK)},
			"false lost false false", "true ok true true"},
		{"the feed is switched off", "", []facts.Act{feed("power", false)}, "false lost false false", "false lost false false"},
		{"the feed is switched off and on", "", []facts.Act{feed("power", false), feed("power", true)}, "false lost false false",
			"true ok true true"},
		{"the feed is switched on", "", []facts.Act{feed("power", true)}, "false lost false false", "true ok true true"},
		{"the breaker is open too", "power", nil, "false lost false false", "false lost false false"},
		{"the breaker is open too, and the feed is switched on", "power", []facts.Act{feed("power", true)},
			"false lost false false", "true ok true true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newBehind(t)
			r.goes(time.Second)
			if c.opens != "" {
				r.do("breaker/open", c.opens)
			}
			r.fact(feed("main", false))
			r.goes(3 * time.Second)
			for _, a := range c.asked {
				r.fact(a)
				for range 3 {
					if f := r.m.State(); f.Enclosures["t1-tray-1"].AC || f.Loops["trays"].State == facts.LoopOK {
						t.Fatal("a machine has AC or coolant in the dark")
					}
					r.goes(time.Second)
				}
			}
			if got := r.has(); got != c.dark {
				t.Errorf("in the dark it has %s, want %s", got, c.dark)
			}
			r.fact(feed("main", true))
			r.goes(3 * time.Second)
			if got := r.has(); got != c.light {
				t.Errorf("with main on it has %s, want %s", got, c.light)
			}
		})
	}
}

// newSwitched is the hall with the feed of its machines behind a transfer switch, from main to other.
// Both are utilities, but where starts says how long a generator that is the other takes.
func newSwitched(t *testing.T, is plantfile.Transfer, starts *float64) *rig {
	t.Helper()
	s, from := hall(t)
	s.Feeds["main"], s.Feeds["other"] = site.Feed{}, site.Feed{}
	power := from.Feeds["power"]
	power.On, power.Transfer = "main", &is
	is.Other = "other"
	from.Feeds["power"], from.Feeds["main"], from.Feeds["other"] = power, plantfile.Feed{}, plantfile.Feed{}
	if starts != nil {
		from.Feeds["other"] = plantfile.Feed{Generator: &plantfile.Generator{Starts: *starts}}
	}
	return rigOf(t, s, from)
}

func transfer(waits, gap, returns float64) plantfile.Transfer {
	return plantfile.Transfer{Waits: waits, Gap: gap, Returns: returns}
}

const (
	cut  = `{"feed":{"feed":"power","on":false},"plant":true}`
	back = `{"feed":{"feed":"power","on":true},"plant":true}`
)

// A feed that has two sources and is dark by its own breaker is so in the next run too, whichever source is there.
func TestASwitchedFeedOfARunThatGoesOn(t *testing.T) {
	for _, c := range []struct {
		name         string
		opens        bool
		starts, ends string
	}{
		{"the breaker opened on the other source", true, "false lost false false", "true ok true true"},
		{"the switch had turned, and all is well", false, "true ok true true", "true ok true true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSwitched(t, transfer(1, 0, 600), nil)
			r.goes(time.Second)
			r.fact(feed("main", false))
			r.goes(3 * time.Second)
			if got := r.has(); got != "true ok true true" {
				t.Fatalf("on the other source it has %s", got)
			}
			if c.opens {
				r.do("breaker/open", "power")
				r.goes(3 * time.Second)
			}
			r = r.again()
			r.goes(5 * time.Second)
			if got := r.has(); got != c.starts {
				t.Errorf("started again it has %s, want %s, and did %q", got, c.starts, r.acts)
			}
			r.fact(feed("power", true))
			r.goes(3 * time.Second)
			if got := r.has(); got != c.ends {
				t.Errorf("in the end it has %s, want %s", got, c.ends)
			}
		})
	}
}

// The same where the other source is a generator.
func TestAGeneratorOfARunThatGoesOn(t *testing.T) {
	for _, opens := range []bool{true, false} {
		starts := 5.
		r := newSwitched(t, transfer(1, 0, 600), &starts)
		r.goes(time.Second)
		r.fact(feed("main", false))
		r.goes(15 * time.Second)
		if got := r.has(); got != "true ok true true" {
			t.Fatalf("on the generator it has %s", got)
		}
		if opens {
			r.do("breaker/open", "power")
			r.goes(3 * time.Second)
		}
		r = r.again()
		r.goes(20 * time.Second)
		if got := r.has(); (got == "true ok true true") == opens {
			t.Errorf("with its breaker opened: %v, started again it has %s", opens, got)
		}
	}
}

// One that nobody called for gives nothing, and is not broken: the next run can call for it.
func TestAnIdleGeneratorOfARunThatGoesOn(t *testing.T) {
	starts := 5.
	r := newSwitched(t, transfer(1, 0, 600), &starts)
	r.goes(3 * time.Second)
	if r.m.State().Feeds["other"].On {
		t.Fatal("the generator runs")
	}
	r = r.again()
	r.goes(3 * time.Second)
	r.fact(feed("main", false))
	r.goes(15 * time.Second)
	if got := r.has(); got != "true ok true true" {
		t.Errorf("without the first source it has %s", got)
	}
}

// A battery that was empty holds nothing in the next run, so what hangs on it comes back with the feed before it, and by itself.
func TestAnEmptyBatteryOfARunThatGoesOn(t *testing.T) {
	s, from := hall(t)
	s.Feeds["main"] = site.Feed{}
	from.Kinds.UPS = kindsOf(t,
		"ups: {small: {from: invented, rated: 2e5, runtimes: [[1, 5], [0.25, 20]], charge: {watts: 1000}}}").UPS
	from.Feeds["power"], from.Feeds["main"] = plantfile.Feed{On: "main", UPS: "small"}, plantfile.Feed{}
	r := rigOf(t, s, from)
	r.goes(time.Second)
	r.fact(feed("main", false))
	r.goes(30 * time.Second)
	if got := r.has(); got != "false lost false false" {
		t.Fatalf("with the battery empty it has %s", got)
	}
	r = r.again()
	r.goes(30 * time.Second)
	r.fact(feed("main", true))
	r.goes(3 * time.Second)
	if got := r.has(); got != "true ok true true" {
		t.Errorf("in the end it has %s", got)
	}
}

// What hangs on a feed that somebody had switched off in the plant comes back with that, whichever of the two is first by name.
func TestAFeedBeforeAnotherOfARunThatGoesOn(t *testing.T) {
	s, from := hall(t)
	s.Feeds["z-main"] = site.Feed{}
	power := from.Feeds["power"]
	power.On = "z-main"
	from.Feeds["power"], from.Feeds["z-main"] = power, plantfile.Feed{}
	r := rigOf(t, s, from)
	r.goes(time.Second)
	r.do("feed/off", "z-main")
	r.goes(3 * time.Second)
	r = r.again()
	r.goes(3 * time.Second)
	if got := r.has(); got != "false lost false false" {
		t.Errorf("started again it has %s", got)
	}
	r.fact(feed("z-main", true))
	r.goes(3 * time.Second)
	if got := r.has(); got != "true ok true true" {
		t.Errorf("in the end it has %s", got)
	}
}

// A switch that turns within a step takes no power from the machines, and one that waits for a generator does so
// until that runs.
func TestATransferSwitch(t *testing.T) {
	soon := 5.
	for _, c := range []struct {
		name   string
		is     plantfile.Transfer
		starts *float64
		acts   string
	}{
		{"in time", transfer(0, 0.02, 600), nil, ""},
		{"too late", transfer(3, 0.02, 600), &soon, cut + " " + back},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newSwitched(t, c.is, c.starts)
			r.goes(3 * time.Second)
			r.acts = nil // a generator that nobody calls for gives nothing, and the site has it so
			r.fact(feed("main", false))
			fell := false
			for range 30 {
				r.goes(time.Second)
				fell = fell || !r.m.State().Enclosures["t1-tray-1"].AC
			}
			if fell != (c.acts != "") {
				t.Errorf("a machine lost its power: %v", fell)
			}
			var power []string
			for _, a := range r.acts {
				if strings.Contains(a, `"power"`) {
					power = append(power, a)
				}
			}
			if got := strings.Join(power, " "); got != c.acts {
				t.Errorf("the site did %q, want %q", got, c.acts)
			}
			st := r.p.Status().Plant
			if !r.m.State().Enclosures["t1-tray-1"].AC || !st.Devices["t1-tray-1"].Live || !st.Feeds["power"].Transfer.Other ||
				r.has() != "true ok true true" {
				t.Errorf("in the end it has %s, and the switch is %+v", r.has(), st.Feeds["power"].Transfer)
			}
		})
	}
}

// again is the site started from what its last run kept as it ended in order.
func (r *rig) again() *rig {
	r.Helper()
	return r.on(r.p.Plan, r.p.Keep())
}

// counted is on for a site file that has changed, with which the site counts what somebody says from 0.
func (r *rig) counted(plan *Plan, plant json.RawMessage) *rig {
	r.Helper()
	is := r.m.Save()
	is.Asked = nil
	r.m = facts.New(r.s)
	if _, err := r.m.Restore(is, nil); err != nil {
		r.Fatal(err)
	}
	return r.on(plan, plant)
}

// on is the site of a plan started from the facts of the last run and from what that kept of its plant.
func (r *rig) on(plan *Plan, plant json.RawMessage) *rig {
	r.Helper()
	text, err := json.Marshal(r.m.Save())
	if err != nil {
		r.Fatal(err)
	}
	var kept facts.Saved
	if err := json.Unmarshal(text, &kept); err != nil {
		r.Fatal(err)
	}
	kept.Outdated = slices.DeleteFunc(kept.Outdated, func(name string) bool {
		_, is := plan.site.Enclosures[name]
		return !is
	})
	next := &rig{TB: r.TB, s: plan.site, m: facts.New(plan.site), log: events.New(1000), now: r.now,
		read: map[string]facts.Reading{}}
	if _, err := next.m.Restore(kept, nil); err != nil {
		r.Fatal(err)
	}
	lines := slog.NewTextHandler(&next.told, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey || a.Key == slog.LevelKey {
			return slog.Attr{}
		}
		return a
	}})
	next.dial = r.dial
	next.starts(Config{Plan: plan, Keeper: next, Time: next, Log: next.log, Logger: slog.New(lines), Kept: plant})
	return next
}

// What followed in the last run follows still in the next one, and what broke or was switched off is so.
func TestAPlantOfARunThatGoesOn(t *testing.T) {
	for _, c := range []struct {
		name              string
		do                func(r *rig)
		then              facts.Act
		was, starts, ends string
	}{
		{"the feed before is off", func(r *rig) { r.fact(feed("main", false)) }, feed("main", true),
			"false lost false false", "false lost false false", "true ok true true"},
		{"the feed is off", func(r *rig) { r.fact(feed("power", false)) }, feed("power", true),
			"false lost false false", "false lost false false", "true ok true true"},
		{"the breaker opened", func(r *rig) { r.do("breaker/open", "power") }, feed("power", true),
			"false lost false false", "false lost false false", "true ok true true"},
		{"the feed before is off in the plant", func(r *rig) { r.do("feed/off", "main") }, feed("main", true),
			"false lost false false", "false lost false false", "true ok true true"},
		{"no pump runs", func(r *rig) { r.do("pumps/run", "trays", 0) }, loop("trays", facts.LoopOK),
			"true lost true false", "true lost true false", "true ok true true"},
		{"the loop is isolated", func(r *rig) { r.fact(loop("trays", facts.LoopIsolated)) }, loop("trays", facts.LoopOK),
			"true isolated true false", "true isolated true false", "true ok true true"},
	} {
		both(t, c.name, func(t *testing.T, moves func(*rig)) {
			r := newBehind(t)
			moves(r)
			r.goes(time.Second)
			c.do(r)
			r.goes(3 * time.Second)
			if got := r.has(); got != c.was {
				t.Fatalf("at first it has %s, want %s", got, c.was)
			}
			r = r.again()
			r.goes(3 * time.Second)
			if got := r.has(); got != c.starts || r.acts != nil {
				t.Errorf("started again it has %s, want %s, and did %q", got, c.starts, r.acts)
			}
			r.fact(c.then)
			r.goes(3 * time.Second)
			if got := r.has(); got != c.ends {
				t.Errorf("in the end it has %s, want %s", got, c.ends)
			}
		})
	}
}

// What an earlier release kept has the facts and no count of what was said, nor a plant.
func TestAPlantThatBeginsWithWhatIsSwitchedOff(t *testing.T) {
	r := newBehind(t)
	r.fact(feed("power", false))
	r = r.counted(r.p.Plan, nil)
	r.goes(3 * time.Second)
	if got := r.has(); got != "false lost false false" {
		t.Errorf("it has %s", got)
	}
	r.fact(feed("power", true))
	r.goes(3 * time.Second)
	if got := r.has(); got != "true ok true true" {
		t.Errorf("once it is switched on it has %s", got)
	}
	// What only the plant had without power begins anew with it.
	r.fact(feed("main", false))
	r.goes(3 * time.Second)
	r.fact(feed("main", true))
	r = r.counted(r.p.Plan, nil)
	r.goes(3 * time.Second)
	if got := r.has(); got != "true ok true true" {
		t.Errorf("begun anew it has %s", got)
	}
}

func TestASiteThatDoesNotTakeAnAct(t *testing.T) {
	r := newRig(t, false)
	r.deny = errors.New("no")
	r.do("breaker/open", "power")
	r.goes(2 * time.Second)
	r.deny = nil
	r.goes(time.Second)
	if is := r.p.Status().Plant.Feeds["power"]; is.Live || r.m.State().Feeds["power"].On {
		t.Error("the breaker is closed by nobody")
	}
	r.do("breaker/close", "power")
	r.goes(time.Second)
	if !r.m.State().Feeds["power"].On {
		t.Error("the breaker is closed, and the site has no power")
	}
}

// While the site stands no time passes, and the plant does nothing: a restore may be on its way.
func TestAStepWithoutTime(t *testing.T) {
	r := newRig(t, false)
	r.goes(time.Second)
	r.do("breaker/open", "power")
	r.step()
	if r.calls != 0 || r.p.Status().Stands {
		t.Errorf("without time the site did %q, and the plant stands: %v", r.acts, r.p.Status().Stands)
	}
}

// While it stands still the plant takes in nothing, so what somebody did meanwhile comes of the first step that succeeds.
func TestAPlantThatStandsStill(t *testing.T) {
	r := newRig(t, false)
	r.goes(time.Second)
	r.state().Into = -1 // no time that a plant can be at, so no step can be worked out
	r.fact(feed("power", false))
	r.goes(3 * time.Second)
	if got := len(r.kinds(events.PlantStands)); got != 1 || !slices.Contains(r.p.Doubts(), events.PlantStands) {
		t.Errorf("it told of it %d times, and doubts %q", got, r.p.Doubts())
	}
	r.state().Into = 0
	r.goes(2 * time.Second)
	if got, doubts := r.has(), r.p.Doubts(); got != "false lost false false" || len(doubts) > 0 {
		t.Errorf("once it goes on it has %s, and doubts %q", got, doubts)
	}
}

func TestWhatCrossesTheEdge(t *testing.T) {
	r := newRig(t, true)
	r.says(4000, 3000)
	r.goes(2 * time.Minute)
	st := r.p.Status().Plant
	if got := st.Devices["t1-tray-1"].Watts; got != 4000 {
		t.Errorf("a tray draws %v W", got)
	}
	in := map[string]reconcile.Input{}
	for _, i := range r.given["t1-tray-1"] {
		in[i.Signal] = i
	}
	flow := st.Loops["trays"].Flow
	if got := in["cold.flow"]; got.Part != nearFlow || !near(8*got.Value, flow, 0.01) || flow < 20 {
		t.Errorf("its coolant is %+v, and the loop has %v l/min", got, flow)
	}
	if got := in["cold"]; got.Near != nearC || !near(got.Value, st.Loops["trays"].Supply, 1e-9) {
		t.Errorf("its coolant has %+v, and the loop gives %v C", got, st.Loops["trays"].Supply)
	}
	if got := in["in"]; got.Near != nearC || got.Value < 15 || got.Value > 45 {
		t.Errorf("it breathes %+v", got)
	}
	// Its fans turn at half their speed, where they move 0.1 m3/s with nothing in the way: 6 m3/min.
	if got := in["in.flow"]; got.Part != nearFlow || got.Value < 4 || got.Value > 6.5 ||
		!near(got.Value, 60**st.Devices["t1-tray-1"].Flow, 1e-9) {
		t.Errorf("it is told %+v of air, and the plant has %v m3/s", got, *st.Devices["t1-tray-1"].Flow)
	}
	if _, is := r.given["n1-node-1"]; is {
		t.Error("a machine that updraft works out is told something")
	}
}

// What a machine says of its air goes into the room.
func TestTheAirThatAMachineTells(t *testing.T) {
	after := func(key, value string) updraft.Status {
		r := newRig(t, true)
		r.says(4000, 3000)
		for _, read := range r.read {
			read[key] = value
		}
		r.goes(time.Minute)
		return r.p.Status().Plant
	}
	was := after("q:speed", "0.5")
	if is := after("q:speed", "1"); *is.Devices["t1-tray-1"].Flow < 1.5**was.Devices["t1-tray-1"].Flow {
		t.Errorf("at twice the speed %v m3/s pass, and %v before", *is.Devices["t1-tray-1"].Flow, *was.Devices["t1-tray-1"].Flow)
	}
	if is := after("q:shed", "3000"); is.Rooms["hall"].Temperature < was.Rooms["hall"].Temperature+0.1 {
		t.Errorf("with 3 kW more from each the room has %v C, and %v before", is.Rooms["hall"].Temperature,
			was.Rooms["hall"].Temperature)
	}
}

// Fans that hardly turn are no match for the warm aisle behind them, and what comes back through the machine warms its sensor.
func TestASensorThatIsWrong(t *testing.T) {
	r := newRig(t, true)
	r.says(4000, 3000)
	for _, read := range r.read {
		read["q:speed"] = "0.05"
	}
	r.do("airHandler/off", "hall/unit-{1..2}") // they took the air of that aisle
	r.goes(time.Minute)
	given := r.given["t1-tray-1"]
	i := slices.IndexFunc(given, func(in reconcile.Input) bool { return in.Signal == "in.shown" })
	air := r.state().Devices[r.p.Plan.devices["t1-tray-1"]].Air
	if i < 0 || given[i].Near != nearC || given[i].Value != air.Sensor || air.Sensor < air.Temperature+0.1 {
		t.Errorf("it is told %+v, and the plant has %+v", given, air)
	}
}

// A step says when a thing happened in it, whether it took a second or a minute. What goes dark names its enclosure.
func TestTheInstantOfAnEvent(t *testing.T) {
	opened := func(step time.Duration) time.Duration {
		s, from := hall(t)
		power := from.Feeds["power"]
		power.Rating = 40000
		from.Feeds["power"] = power
		r := rigOf(t, s, from)
		began := r.now
		for r.now.Sub(began) < 6*time.Minute {
			r.now = r.now.Add(step)
			r.step()
		}
		var at time.Duration
		dark := false
		for _, e := range r.log.After(0, 1000).Events {
			switch {
			case e.Kind == events.Plant && e.Key == string(updraft.BreakerOpened):
				at = e.At.Sub(began)
			case e.Kind == events.Plant && e.Key == string(updraft.DeviceDark) && e.Enclosure == "n1-node-1":
				dark = e.Value == e.Enclosure
			}
		}
		if !dark {
			t.Error("the log does not have which enclosure went dark")
		}
		return at
	}
	fine, long := opened(time.Second), opened(time.Minute)
	if fine < 2*time.Second || (long-fine).Abs() > time.Second {
		t.Errorf("the breaker opened after %v by short steps, and after %v by long ones", fine, long)
	}
}

// A node that answers and has no value says that nothing is drawn or given off, and one that does not answer says nothing. What
// lets coolant pass does so without power too.
func TestAMachineThatSaysLess(t *testing.T) {
	const tray = "t1-tray-1"
	all := facts.Reading{"q:chassis.power": "4000", "q:out": "1000", "q:shed": "50", "q:speed": "0.5", "q:heat": "3000",
		"q:passes": "6"}
	but := func(key, text string) facts.Reading {
		read := maps.Clone(all)
		if read[key] = text; text == "" {
			delete(read, key)
		}
		return read
	}
	full := edge.Out{Feeds: []float64{4000}, Exhaust: 1000, Shed: 50, Speed: 0.5,
		Coolant: []edge.Branch{{Heat: 3000, Passes: 1e-4}}}
	is := func(change func(*edge.Out)) edge.Out {
		out := full
		out.Feeds, out.Coolant = slices.Clone(out.Feeds), slices.Clone(out.Coolant)
		change(&out)
		return out
	}
	for _, c := range []struct {
		name string
		read facts.Reading // nil for a node that does not answer
		want edge.Out
	}{
		{"it does not answer", nil, full},
		{"it is off", facts.Reading{}, edge.Out{Feeds: []float64{0}, Coolant: []edge.Branch{{Passes: 1e-4}}}},
		{"it is off and says so", facts.Reading{"q:chassis.power": "12", "q:out": "9", "q:shed": "3", "q:speed": "0",
			"q:heat": "0", "q:passes": "6"},
			edge.Out{Feeds: []float64{12}, Exhaust: 9, Shed: 3, Coolant: []edge.Branch{{Passes: 1e-4}}}},
		{"no draw", but("q:chassis.power", ""), is(func(o *edge.Out) { o.Feeds[0] = 0 })},
		{"no heat of its coolant", but("q:heat", ""), is(func(o *edge.Out) { o.Coolant[0].Heat = 0 })},
		{"a draw that is no number", but("q:chassis.power", "x"), full},
		{"an exhaust that is no number", but("q:out", "NaN"), full},
		{"a draw below 0", but("q:chassis.power", "-1"), is(func(o *edge.Out) { o.Feeds[0] = 0 })},
		{"a draw that cannot be", but("q:chassis.power", "1e300"), is(func(o *edge.Out) { o.Feeds[0] = mostWatts })},
		{"a passage that cannot be", but("q:passes", "70000"), is(func(o *edge.Out) { o.Coolant[0].Passes = 1 })},
		{"a speed that cannot be", but("q:speed", "7"), is(func(o *edge.Out) { o.Speed = 1 })},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, true)
			r.read[tray] = all
			r.goes(time.Second)
			if delete(r.read, tray); c.read != nil {
				r.read[tray] = c.read
			}
			r.goes(time.Second)
			got := *r.state().Devices[r.p.Plan.devices[tray]].Told
			if !reflect.DeepEqual(got, c.want) || r.p.Status().Stands {
				t.Errorf("it is told as %+v, want %+v", got, c.want)
			}
		})
	}
}

// Nothing is known of a machine whose node is gone, but that it draws and gives off nothing once no feed of it has power.
func TestALostNodeInTheDark(t *testing.T) {
	r := newRig(t, true)
	r.says(4000, 3000)
	r.goes(time.Second)
	clear(r.read)
	r.goes(time.Minute)
	told := func() edge.Out { return *r.state().Devices[r.p.Plan.devices["t1-tray-1"]].Told }
	if got := told(); got.Coolant[0].Heat != 3000 || got.Exhaust != 1000 {
		t.Errorf("with power it is told as %+v", got)
	}
	r.fact(facts.Act{Feed: &facts.FeedAct{Feed: "power"}})
	r.goes(time.Second)
	warm := r.p.Status().Plant.Loops["trays"].Return
	r.goes(10 * time.Minute)
	if got := told(); got.Coolant[0].Heat != 0 || got.Exhaust != 0 || got.Coolant[0].Passes == 0 {
		t.Errorf("without power it is told as %+v", got)
	}
	if got := r.p.Status().Plant.Loops["trays"].Return; got > warm+0.5 {
		t.Errorf("in the dark the coolant went from %v to %v C", warm, got)
	}
}

// A program of the plant caps the four parts of each tray, alike, at what its other parts leave of its watts.
func TestACapReachesTheParts(t *testing.T) {
	s, from := hall(t)
	outsideTrays(s, from)
	capTrays(t, from, 16000)
	r := rigOf(t, s, from)
	given := func(tray string) (all []reconcile.Input) {
		return slices.DeleteFunc(slices.Clone(r.given[tray]), func(in reconcile.Input) bool { return in.Signal != "cap" })
	}
	draws := func(each float64) {
		r.says(4*each+400, 3000)
		for _, read := range r.read {
			for i := range 4 {
				read["q:gpu"+strconv.Itoa(i+1)] = strconv.FormatFloat(each, 'f', -1, 64)
			}
		}
	}
	draws(700)
	r.goes(time.Minute)
	if got := given("t1-tray-1"); len(got) != 1 || !got[0].None {
		t.Errorf("below the limit it is given %+v, want that it has no cap", got)
	}
	if got := given("t2-tray-1"); len(got) > 0 {
		t.Errorf("one that nobody caps is given %+v", got)
	}
	draws(1100)
	seconds, got := 0, given("t1-tray-1")
	for ; seconds < 60 && len(got) == 1 && got[0].None; seconds++ {
		r.goes(time.Second)
		got = given("t1-tray-1")
	}
	if len(got) != 1 || got[0].None || seconds < 5 {
		t.Fatalf("%d s after it went above the limit it is given %+v", seconds, got)
	}
	watts := r.p.Plan.model.Cap(*r.state(), r.p.Plan.devices["t1-tray-1"])
	if each := got[0].Value; each != math.Floor((watts-400)/4) || each < 700 || each >= 900 {
		t.Errorf("each part may draw %v W, and the tray %v W", each, watts)
	}
	r.says(5000, 3000) // which leaves nothing for the parts
	for _, read := range r.read {
		for i := range 4 {
			read["q:gpu"+strconv.Itoa(i+1)] = "0"
		}
	}
	r.goes(time.Second)
	if got := given("t1-tray-1"); len(got) != 1 || got[0].None || got[0].Value != 0 {
		t.Errorf("with a rest above the cap it is given %+v, want 0 W", got)
	}
	draws(1100)
	lacks := func(keys ...string) (cap []reconcile.Input, watts float64) {
		for _, key := range keys {
			delete(r.read["t1-tray-1"], key)
		}
		r.goes(time.Second)
		return given("t1-tray-1"), r.p.Plan.model.Cap(*r.state(), r.p.Plan.devices["t1-tray-1"])
	}
	// The three draw 3300 W of the 4800 W, so the rest is more than before.
	if got, watts := lacks("q:gpu3"); len(got) != 1 || got[0].None || got[0].Value != math.Floor((watts-1500)/3) || watts < 2000 {
		t.Errorf("with a part that has no value it is given %+v of %v W", got, watts)
	}
	if got, watts := lacks("q:chassis.power"); len(got) != 1 || got[0].None || got[0].Value != math.Floor(watts/3) {
		t.Errorf("with no value for all of it, it is given %+v of %v W", got, watts)
	}
	r.read["t1-tray-1"]["q:gpu1"] = "x"
	if got, _ := lacks(); len(got) > 0 {
		t.Errorf("with a part that gives no number it is given %+v", got)
	}
	if got, _ := lacks("q:gpu1", "q:gpu2", "q:gpu4"); len(got) > 0 {
		t.Errorf("with no part that has a value it is given %+v", got)
	}
	delete(r.read, "t1-tray-1")
	if got, _ := lacks(); len(got) > 0 {
		t.Errorf("while its node does not answer it is given %+v", got)
	}
	draws(1100)
	r.do("capping/off", "trays")
	r.goes(2 * time.Second)
	if got := given("t1-tray-1"); len(got) != 1 || !got[0].None {
		t.Errorf("with the program off it is given %+v, want that it has no cap", got)
	}
}

func TestTheWattsOfEachFeed(t *testing.T) {
	// heard is a machine on the cords a and b, each feed of which is on the one that on names, -1 for none in particular.
	heard := func(is *physics.Device, on ...int) machine {
		t.Helper()
		edge, err := device.EdgeOf(is)
		if err != nil {
			t.Fatal(err)
		}
		return machine{cords: []string{"a", "b"}, is: is, edge: edge.Cords(on), load: "q:all"}
	}
	feeds := []physics.Feed{{Name: "psu1"}, {Name: "psu2"}}
	m := heard(&physics.Device{Feeds: feeds, Tells: map[string]string{physics.Exhaust: "out", physics.Draw: loadSignal}}, -1, -1)
	read, live := facts.Reading{"q:all": "900", "q:one": "300", "q:two": "500", "q:out": "800"},
		map[string]bool{"a": true, "b": true}
	watts := func(want ...float64) {
		t.Helper()
		out, is := m.out(read, live, edge.Out{})
		if !is || !slices.Equal(out.Feeds, want) || out.Exhaust != 800 || out.Speed != 1 {
			t.Errorf("it gives %+v, %v, want %v", out, is, want)
		}
	}
	watts(450, 450)
	live["a"] = false
	watts(0, 900)
	m = heard(&physics.Device{Feeds: []physics.Feed{{Name: "psu1", Tells: map[string]string{physics.Draw: "one"}},
		{Name: "psu2", Tells: map[string]string{physics.Draw: "two"}}}, Tells: map[string]string{physics.Exhaust: "out"}}, 0, 1)
	watts(300, 500)
	live["b"] = false
	if out, _ := m.out(read, live, edge.Out{}); out.Speed != 0 {
		t.Error("the fans of a machine without power turn")
	}
	// Two cords on one feed of the site take one share of what is split, as the one feed that they are.
	m = heard(&physics.Device{Feeds: feeds, Tells: map[string]string{physics.Exhaust: "out", physics.Draw: loadSignal}}, -1, -1)
	m.cords, live = []string{"a", "b", "a"}, map[string]bool{"a": true, "b": true}
	watts(450, 450, 0)
}

func TestALateStep(t *testing.T) {
	r := newRig(t, false)
	r.now = r.now.Add(10 * time.Second)
	r.step()
	r.now = r.now.Add(time.Hour)
	r.step()
	if st := r.p.Status(); !st.Late || !near(st.Plant.Seconds, 70, 1e-6) || !st.At.Equal(r.now) {
		t.Errorf("it went on for %v s to %v, late %v", st.Plant.Seconds, st.At, st.Late)
	}
	r.goes(2 * time.Second)
	if got, want := r.kinds(events.PlantLate), []string{" 10s", " off"}; !slices.Equal(got, want) || r.p.Status().Late {
		t.Errorf("the log has %q, want %q", got, want)
	}
}

// A step at a high scale takes more site time. One that began so is not late once the site slows down, nor is time left out.
func TestAStepAcrossAChangeOfScale(t *testing.T) {
	r := newRig(t, false)
	r.scale = 1200
	step := func(d time.Duration) {
		r.now = r.now.Add(d)
		r.step()
	}
	step(2 * time.Minute)
	was := r.p.Status().Plant.Seconds
	r.scale = 1
	step(2 * time.Minute)
	if st := r.p.Status(); st.Late || !near(st.Plant.Seconds-was, 120, 1e-6) {
		t.Errorf("it went on for %v s, late %v", st.Plant.Seconds-was, st.Late)
	}
	step(10 * time.Second)
	if !r.p.Status().Late {
		t.Error("a step that comes late at the new scale is none")
	}
}

func TestActsRefused(t *testing.T) {
	r := newRig(t, true)
	for _, c := range []struct {
		do, of string
		want   error
	}{{"x", "power", ErrAct}, {"airHandler/off", "hall/x", ErrAct}, {"device/off", "t1-tray-1", ErrOutside},
		{"device/off", "t1/tray-1", ErrOutside}, {"load", "t1-tray-1/chips", ErrOutside},
		{"cap", "t{1..2}/tray-{1..4}", ErrOutside}, {"device/off", "n1-node-1", ErrEnclosure},
		{"supply/fail", "t1-tray-1/psu1", ErrOutside}, {"supply/mend", "t1/tray-1", ErrOutside},
		{"x", "t1-tray-1", ErrAct}, {"device/on", "n1/node-{1..2}", ErrEnclosure},
		{"device/off", "none", ErrAct}, {"load", "", ErrAct},
		{"load", "n1-node-{1..", ErrAct}, {"load", "n1-node-{1..3}", ErrAct}} {
		if err := r.p.Do(r.Context(), Act{Do: c.do, Of: c.of}); !errors.Is(err, c.want) {
			t.Errorf("%s of %s gives %v", c.do, c.of, err)
		}
	}
	r.do("load", "n1-node-1/chips", 0.5)
	r.goes(time.Second)
	if got := r.kinds(events.PlantAct); len(got) != 1 || got[0] != "load n1-node-1/chips 0.5" {
		t.Errorf("the log has %q", got)
	}
}

// A state is of a plant with the same things in it, whatever their numbers are.
func TestTheStateOfAnotherPlant(t *testing.T) {
	saved := newRig(t, false).saves()
	for _, c := range []struct {
		name  string
		set   float64
		suits bool
	}{{"unit", 25, true}, {"spare", 22, false}} {
		s, from := hall(t)
		unitsOf(from, func(name string, units map[string]plantfile.AirHandler) {
			unit := units[name]
			unit.Set = c.set
			delete(units, name)
			units[strings.Replace(name, "unit", c.name, 1)] = unit
		})
		if got := rigOf(t, s, from).suits(saved); got != c.suits {
			t.Errorf("with %s at %v C it suits: %v", c.name, c.set, got)
		}
	}
}

// A restore may take the site far back, and the plant goes on from there at once.
func TestARestoreWhileItWaits(t *testing.T) {
	r := newRig(t, false)
	r.waits = make(chan time.Time)
	saved := r.saves()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); r.p.Run(ctx) }()
	<-r.waits
	r.now = r.now.Add(-time.Hour)
	r.becomes(saved)
	if got, want := <-r.waits, r.now.Add(time.Second); !got.Equal(want) {
		t.Errorf("it waits for %v, want %v", got, want)
	}
	cancel()
	<-ended
}

func TestStateAndBack(t *testing.T) {
	r := newRig(t, false)
	r.do("airHandler/off", "hall/unit-1")
	r.goes(time.Minute)
	saved := r.saves()
	was := r.p.Status().Plant
	r.do("airHandler/off", "hall/unit-2")
	r.goes(time.Minute)
	later := r.p.Status().Plant
	r.now = r.now.Add(-time.Hour) // as a restore may have it
	undo := r.becomes(saved)
	if again := r.saves(); !bytes.Equal(again, saved) {
		t.Errorf("it saves another state than it became:\n%s\n%s", again, saved)
	}
	// What a room shows is worked out anew, and may differ in a last digit.
	if is := r.p.Status(); is.Plant.Seconds != was.Seconds || !is.At.Equal(r.now) ||
		math.Abs(is.Plant.Rooms["hall"].Temperature-was.Rooms["hall"].Temperature) > 1e-6 {
		t.Errorf("it is at %v s with %v C, want %v s and %v C", is.Plant.Seconds, is.Plant.Rooms["hall"].Temperature,
			was.Seconds, was.Rooms["hall"].Temperature)
	}
	r.goes(time.Second)
	if is := r.p.Status().Plant; is.Seconds != was.Seconds+1 || is.Rooms["hall"].AirHandlers["unit-2"].Flow == 0 {
		t.Error("it does not go on from what it became")
	}
	undo(t.Context())
	if is := r.p.Status().Plant; is.Seconds != later.Seconds {
		t.Errorf("it is at %v s, want %v", is.Seconds, later.Seconds)
	}
	for _, bad := range []string{"", "{}"} {
		if r.suits([]byte(bad)) {
			t.Errorf("%q suits it", bad)
		}
	}
	for _, lacks := range []string{"feeds", "loops", "buses", "ac", "pumps", "dry"} {
		var is map[string]any
		if err := json.Unmarshal(saved, &is); err != nil {
			t.Fatal(err)
		}
		delete(is["seen"].(map[string]any), lacks)
		if bad, _ := json.Marshal(is); r.suits(bad) {
			t.Errorf("a state without the %s of the site suits it", lacks)
		}
	}
	if !r.suits(saved) {
		t.Error("its own state does not suit it")
	}
}

// An enclosure's name stands for its device in the acts on devices alone, so a loop may have it too.
func TestALoopWithTheNameOfAnEnclosure(t *testing.T) {
	s, from := aloft(t)
	s.Loops["cdu-1"], from.Loops["cdu-1"] = s.Loops["facility"], from.Loops["facility"]
	delete(s.Loops, "facility")
	delete(from.Loops, "facility")
	trays := from.Loops["trays"]
	trays.Loop = "cdu-1"
	from.Loops["trays"] = trays
	r := rigOf(t, s, from)
	r.do("pump/off", "cdu-1/2")
	r.do("supply/fail", "node-1/psu1")
	if got := r.stands(); !strings.Contains(got, "cdu-1/2 off") || !strings.Contains(got, "node-1/psu1 failed") {
		t.Errorf("it has %q", got)
	}
}
