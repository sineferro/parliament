// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// edged is a rig in which both trays have physics, and a takes what comes to it.
type edged struct {
	*rig
	one *odd
}

func runEdged(t *testing.T, test func(r edged)) {
	t.Helper()
	run(t, func(_ *rig, s *site.Site, _, _ *fake.Config) {
		k := s.Kinds["tray"]
		k.Physics = &physics.Device{Air: physics.Air{Inlet: "in", Flow: "in.flow"},
			Tells: map[string]string{physics.Exhaust: "out"}}
		s.Kinds["tray"], s.Plant = k, "x"
	}, func(rg *rig) {
		cfg := tray()
		cfg.Inputs = []string{"in", "in.flow"}
		r := edged{rig: rg, one: &odd{Node: fake.New(rg.clk, cfg)}}
		r.join("a", r.one, 2)
		r.passes(3)
		r.told()
		test(r)
	})
}

func (r edged) has(signal, want string) {
	r.Helper()
	m, err := r.one.Node.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	if got := m.State[statekey.Input(signal).String()].Text; got != want {
		r.Errorf("%s is %q, want %q", signal, got, want)
	}
}

func inputs(c, flow float64) map[string][]Input {
	return map[string][]Input{"a": {{Signal: "in", Value: c, Near: 0.2}, {Signal: "in.flow", Value: flow, Part: 0.01}}}
}

func TestInputsAreGiven(t *testing.T) {
	runEdged(t, func(r edged) {
		for _, c := range []struct {
			c, flow   float64
			in, blows string
			acts      int
		}{
			{25, 6, "25.000", "6.000", 1},
			{25.15, 6.05, "25.000", "6.000", 0},
			{25.25, 6.05, "25.250", "6.000", 1},
			{25.25, 6.07, "25.250", "6.070", 1},
			{25.25, 0, "25.250", "0.000", 1},
			{25.25, 0.0000001, "25.250", "0.000", 0},
			{27, 5, "27.000", "5.000", 1},
		} {
			before := r.one.acts
			r.k.Give(inputs(c.c, c.flow), nil)
			r.passes(10)
			r.has("in", c.in)
			r.has("in.flow", c.blows)
			r.want("acts", r.one.acts-before, c.acts)
		}
		r.want("told", r.told(), []string(nil))
		r.want("differences", r.k.State().Enclosures["a"].Differs, []Difference(nil))
	})
}

func TestAnInputThatIsNotTaken(t *testing.T) {
	runEdged(t, func(r edged) {
		r.one.set(func(nodeapi.Act) (error, bool) { return &nodeapi.Refusal{Status: 400, Reason: "invalid"}, true })
		for i := range 5 {
			r.k.Give(inputs(25+float64(i), 6), nil)
			r.passes(3)
		}
		r.want("acts", r.one.acts, 3) // both together, and then each
		r.want("told", r.told(), []string{"refused a i:in=25.000", "refused a i:in.flow=6.000"})
	})
}

// One that the platform lacks keeps no other from being given, then or later.
func TestAnInputBesideOneThatIsNotTaken(t *testing.T) {
	runEdged(t, func(r edged) {
		for _, c := range []float64{25, 27} {
			r.k.Give(map[string][]Input{"a": {{Signal: "in", Value: c}, {Signal: "none", Value: c},
				{Signal: "in.flow", Value: c}}}, nil)
			r.passes(10)
			r.has("in", strconv.FormatFloat(c, 'f', inputDigits, 64))
			r.has("in.flow", strconv.FormatFloat(c, 'f', inputDigits, 64))
		}
		r.want("told", r.told(), []string{"refused a i:none=25.000"})
	})
}

func TestAnInputIsTakenBack(t *testing.T) {
	runEdged(t, func(r edged) {
		given := func(is Input) {
			is.Signal = "in.flow"
			r.k.Give(map[string][]Input{"a": {{Signal: "in", Value: 25}, is}}, nil)
			r.passes(5)
		}
		given(Input{None: true})
		r.want("acts, as it was never given a flow", r.one.acts, 1)
		given(Input{Value: 6})
		r.has("in.flow", "6.000")
		given(Input{None: true})
		m, err := r.one.Node.Machine(r.Context())
		if _, is := m.State["i:in.flow"]; is || err != nil {
			t.Errorf("it holds the flow that was taken back, %v", err)
		}
		r.has("in", "25.000")
		r.want("acts", r.one.acts, 3)
		r.want("told", r.told(), []string(nil))
	})
}

// What was worked out before a restore is of another site.
func TestNoInputOutlastsARestore(t *testing.T) {
	runEdged(t, func(r edged) {
		saved, was := r.saves(), r.k.State().Enclosures["a"].Seed
		r.k.Give(inputs(25, 6), nil)
		r.passes(3)
		r.has("in", "25.000")
		r.k.Hold()                                       // or the node is read, and told 25 again
		r.one.Set("i:in", nodeapi.Value{Text: "40.000"}) // as the machine was
		m, _ := r.one.Node.Machine(r.Context())
		r.k.Restore(saved, nil, r.log.Last(), map[string]Restored{"a": {was, m}})
		r.passes(5)
		r.has("in", "40.000")
	})
}

// What follows from the site before a restore is not done during it or after it.
func TestNoActOfThePlantOutlastsARestore(t *testing.T) {
	runEdged(t, func(r edged) {
		lead := facts.Act{Feed: &facts.FeedAct{Feed: "whip"}}
		on := func() bool { return r.k.State().Facts.Feeds["whip"].On }
		saved, was := r.saves(), r.k.Edge()
		r.k.Hold()
		if err := r.k.ActIf(was.Turn, lead); !errors.Is(err, ErrBusy) || !on() {
			t.Errorf("one that comes in a hold gives %v, and the feed is on: %v", err, on())
		}
		r.k.Restore(saved, nil, r.log.Last(), nil)
		if err := r.k.ActIf(was.Turn, lead); !errors.Is(err, ErrTurned) || !on() {
			t.Errorf("a late one gives %v, and the feed is on: %v", err, on())
		}
		if err := r.k.ActIf(r.k.Edge().Turn, lead); err != nil || on() {
			t.Errorf("one of the restored site gives %v, and the feed is on: %v", err, on())
		}
	})
}

// Somebody's act on a feed or a loop comes before one that the plant led by the time before it, and one that would switch on what
// has no power leaves it dark for its machines.
func TestSomebodysActComesFirst(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.acts()
		feed := func(on bool) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: "whip", On: on}} }
		was := r.k.Edge().Turn
		do := func(a facts.Act) {
			if _, err := r.k.Act(r.Context(), time.Time{}, a); err != nil {
				t.Fatal(err)
			}
		}
		do(feed(false))
		if err := r.k.ActIf(was, feed(true)); !errors.Is(err, ErrTurned) {
			t.Errorf("one of before gives %v", err)
		}
		r.k.Give(nil, func(a facts.Act) bool { return a.Feed.Feed == "whip" })
		do(feed(true))
		r.want("what a is told", r.acts(), []string{"machine-ac-loss feed-b"})
		if w := r.k.Edge().Words.Feeds["whip"]; w != (facts.Word{Asked: 2, ByPlant: true}) {
			t.Errorf("the word is %+v", w)
		}
	})
}

// A breaker takes several feeds at once, so a machine with a cord on each of two loses both at one instant.
func TestActsOfThePlantAreOfOneInstant(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.acts()
		off := func(feed string) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: feed}} }
		if err := r.k.ActIf(r.k.Edge().Turn, off("whip"), off("whip-2")); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		r.want("the calls", len(r.timing.calls()), 1)
		r.want("what a is told", r.acts(), []string{"machine-ac-loss feed-a", "machine-ac-loss feed-b"})
		if f := r.k.State().Facts.Feeds; f["whip"].On || f["whip-2"].On {
			t.Errorf("the feeds are %+v", f)
		}
	})
}

// A plant steps by the site's time, so no node may hold it up: neither one that takes no act nor what that one has yet to do.
func TestActsOfThePlantWaitForNoNode(t *testing.T) {
	runTimed(t, 10, func(r *timed) {
		time.Sleep(every / 2) // between two reads
		r.nodes["b"].Delay(time.Hour, 0)
		began := time.Now()
		for i := range 6 {
			on := i%2 == 1
			if i == 4 { // as if the lead had shrunk since
				r.k.mu.Lock()
				r.k.gate.newest = r.k.gate.newest.Add(time.Second)
				r.k.mu.Unlock()
			}
			if err := r.k.ActIf(r.k.Edge().Turn, facts.Act{Feed: &facts.FeedAct{Feed: "whip", On: on}, Plant: true}); err != nil {
				t.Fatal(err)
			}
			if r.k.State().Facts.Feeds["whip"].On != on {
				t.Errorf("act %d has not changed the feed", i)
			}
			synctest.Wait()
		}
		if took := time.Since(began); took != 0 {
			t.Errorf("they took %v", took)
		}
		time.Sleep(2 * time.Second)
		shelf := r.nodes["shelf"]
		if m, err := shelf.Machine(r.Context()); err != nil || m.State[keyPower].Text == ACOff {
			t.Errorf("after the last act the shelf has %v, %v", m.State[keyPower], err)
		}
		time.Sleep(3 * limit)
		if told := r.told(); !slices.Contains(told, "lost b") {
			t.Errorf("of the node that hangs is told %q", told)
		}
		if r.k.mu.Lock(); r.k.gate.acts != 0 {
			t.Errorf("%d acts are still under way", r.k.gate.acts)
		}
		r.k.mu.Unlock()
	})
}

// Before an act that is due the plant's is not done, or that one would be late.
func TestAnActThatIsDueComesBeforeThePlants(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := clock.NewDriven(epoch)
		tm := &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}
		k := New(demo(), facts.New(demo()), tm, events.New(100), clk, Pace{})
		off := facts.Act{Feed: &facts.FeedAct{Feed: "whip"}, Plant: true}
		k.waiting.add(Waiting{ID: 1, At: epoch, Act: off})
		if err := k.ActIf(k.Edge().Turn, off); !errors.Is(err, ErrBusy) {
			t.Errorf("before one that is due it gives %v", err)
		}
		k.waiting.set(nil)
		if err := k.ActIf(k.Edge().Turn, off); err != nil {
			t.Error(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		k.Run(ctx)
		if k.gate.acts != 0 {
			t.Errorf("%d acts are under way after the end", k.gate.acts)
		}
		if err := k.ActIf(k.Edge().Turn, off); !errors.Is(err, ErrEnded) {
			t.Errorf("after the end it gives %v", err)
		}
	})
}

func TestTheEdgeOfAMachine(t *testing.T) {
	runEdged(t, func(r edged) {
		r.one.Set("q:out", nodeapi.Value{Text: "812"})
		r.one.Set("q:else", nodeapi.Value{Text: "1"})
		r.passes(2)
		e := r.k.Edge()
		if load := e.Read["a"]["load"]; load == "" {
			t.Error("its load is not there")
		}
		delete(e.Read["a"], "load")
		r.want("what a tells", e.Read["a"], facts.Reading{"q:out": "812"})
		r.want("whether a shelf is there", e.Read["shelf"], facts.Reading(nil))
		r.want("told", r.events(), []string(nil))
		if !e.Facts.Feeds["whip"].On {
			t.Error("the facts are not there")
		}
		r.k.Leave("a")
		if _, is := r.k.Edge().Read["a"]; is {
			t.Error("a node that left tells something")
		}
	})
}

// A value that its node does not vouch for is none, and what a node said before it was lost is not what it says.
func TestTheEdgeOfAMachineInDoubt(t *testing.T) {
	runEdged(t, func(r edged) {
		r.one.Set("q:out", nodeapi.Value{Text: "812", Validity: "unavailable"})
		r.passes(2)
		if text, is := r.k.Edge().Read["a"]["q:out"]; is {
			t.Errorf("a value that is not valid is told as %q", text)
		}
		r.one.Silence()
		r.passes(int(limit/every) + 5)
		if read, is := r.k.Edge().Read["a"]; is {
			t.Errorf("a node that is lost tells %q", read)
		}
	})
}

// What sits in a machine tells nothing by itself, as the machine has it in its own.
func TestTheEdgesOfASite(t *testing.T) {
	k := site.Kind{Physics: &physics.Device{Tells: map[string]string{physics.Exhaust: "out"}}}
	s := &site.Site{Plant: "x", Kinds: map[string]site.Kind{"tray": k, "bare": {}},
		Enclosures: map[string]site.Enclosure{"a": {Kind: "tray"}, "b": {Kind: "bare"}, "inner": {Kind: "tray", In: "a"}}}
	if got := edgesOf(s); len(got) != 1 || !slices.Contains(got["a"], "q:out") {
		t.Errorf("the edges are %q", got)
	}
}

func TestAnInputHasACallOfItsOwn(t *testing.T) {
	runEdged(t, func(r edged) {
		r.k.Give(inputs(25, 6), nil)
		r.k.mu.Lock()
		defer r.k.mu.Unlock()
		for signal, want := range map[string]string{"in": callHold, "else": ""} {
			r.want(signal, r.k.callInstead("a", "machine-input", []byte(`{"signal":"`+signal+`","value":"3"}`)), want)
			r.want(signal+" of many", r.k.callInstead("a", nodeapi.MachineInputs,
				[]byte(`{"inputs":[{"signal":"else","value":"3"},{"signal":"`+signal+`"}]}`)), want)
		}
	})
}
