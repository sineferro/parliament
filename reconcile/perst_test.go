// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

const perstKey = "slot.perst.active"

// holding is demo with b in the slot of a, which holds it in reset while its host is not on.
func holding(_ *rig, s *site.Site, _, b *fake.Config) {
	outer, inner := s.Kinds["tray"], s.Kinds["tray"]
	outer.ReleasesPerst, inner.Perst = site.States{{fake.HostPower: "on"}}, "slot.perst"
	s.Kinds["tray"], s.Kinds["inner"] = outer, inner
	s.Enclosures["b"] = site.Enclosure{Kind: "inner", In: "a", From: []string{"bar"}, Need: 1}
	b.Choice = "slot.perst"
}

func (r *rig) perst(want string) {
	r.Helper()
	m, err := r.b.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	r.want("what the node holds", m.State[perstKey].Text, want)
	r.want("the fact", r.k.State().Facts.Enclosures["b"].Perst, want)
	r.want("what differs", r.k.State().Enclosures["b"].Differs, []Difference(nil))
}

func TestPerstFollowsTheOuterNode(t *testing.T) {
	run(t, holding, func(r *rig) {
		r.perst("released")
		press := map[string]any{"computer": "host"}
		r.do(r.a, "machine-button", press)
		r.passes(3)
		r.perst("asserted")

		r.do(r.a, "machine-button", press)
		r.passes(3)
		r.do(r.b, "machine-choose", map[string]any{"component": "slot", "choice": "perst", "slot": "active", "value": "asserted"})
		r.passes(3)
		r.perst("released") // whoever changed it there

		r.b.Restart()
		r.passes(3)
		r.perst("released")

		r.a.Silence()
		r.passes(100)
		r.want("a", r.k.State().Enclosures["a"].State, Lost)
		r.perst("released")
		r.a.Restart()
		r.a.Set(fake.HostPower, nodeapi.Value{Text: "off"})
		r.a.Answer()
		r.passes(3)
		r.perst("asserted")
	})
}

// What the inner node is told of PERST is one act more, though nobody has read the outer one yet.
func TestTheLeadHasRoomForPerst(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		holding(r, s, a, b)
		r.timing.perAct = time.Millisecond
	}, func(r *rig) {
		r.want("the lead", r.k.Lead(), 4*time.Millisecond) // AC, the link, a detector and PERST
	})
}

// A node that joined before the one that it sits in was read holds what it began with until then.
func TestPerstOfOneNotRead(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		holding(r, s, a, b)
		s.Enclosures["late"] = site.Enclosure{Kind: "tray", Need: 1}
		s.Enclosures["b"] = site.Enclosure{Kind: "inner", In: "late", From: []string{"bar"}, Need: 1}
	}, func(r *rig) {
		r.want("the fact", r.k.State().Facts.Enclosures["b"].Perst, facts.PerstUnknown)
		r.join("late", fake.New(r.clk, tray()), 1)
		r.passes(3)
		r.perst("released")
	})
}

// The PERST of the inner one hangs on what the outer one shows, and on what that has its AC from.
func TestPerstIsDatedByTheOuter(t *testing.T) {
	s := demo()
	holding(nil, s, nil, new(fake.Config))
	k := New(s, facts.New(s), &direct{}, events.New(1), clock.NewDriven(epoch), Pace{})
	released := facts.Change{Enclosure: "b", Key: facts.KeyPerst, Value: facts.PerstReleased}
	want(t, "it needs", k.needs(released), []string{"a", "shelf"})
	later := instant{epoch.Add(time.Second), within}
	k.powerAt["shelf"] = later
	asserted := facts.Change{Enclosure: "b", Key: facts.KeyPerst, Value: facts.PerstAsserted}
	want(t, "asserted", k.dated(asserted, instant{at: epoch}), instant{at: epoch})
	want(t, "released", k.dated(released, instant{at: epoch}), later)
}

// outerRead is a keeper of holding whose outer one was read a second after epoch to have its host on, and a minute has passed.
func outerRead(t *testing.T) (*Keeper, *node, func(broken bool), func(sec uint64, text string) change) {
	s := demo()
	holding(nil, s, nil, new(fake.Config))
	clk := clock.NewDriven(epoch)
	tm := &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch}
	k := New(s, facts.New(s), tm, events.New(100), clk, Pace{})
	n := k.enroll(Newcomer{Enclosure: "a"})
	host := func(sec uint64, text string) change {
		at := epoch.Add(time.Duration(sec) * time.Second)
		return change{nodeapi.Change{Seq: sec, At: at, Key: fake.HostPower, Value: nodeapi.Value{Text: text}}, at, within}
	}
	k.take(n, reading{whole: true, changes: []change{host(1, "on")}})
	tm.from = epoch.Add(time.Minute)
	act := func(broken bool) {
		changes, err := k.model.Apply(bus(broken))
		if err != nil {
			t.Fatal(err)
		}
		k.settle(changes, instant{at: epoch.Add(2 * time.Second)}, 0)
	}
	return k, n, act, host
}

// One read may show that the outer one went off with its AC and came on again. It let go as it came on, and not as it was read.
func TestPerstIsDatedByWhatEndsIt(t *testing.T) {
	k, n, broken, host := outerRead(t)
	broken(true)
	broken(false)
	k.take(n, reading{changes: []change{host(3, "off"), host(4, "on")}})
	var last events.Event
	evs := k.log.After(0, 100).Events
	for _, e := range evs {
		if e.Key == facts.KeyPerst {
			last = e
		}
	}
	want(t, "the last", []any{last.Value, last.At}, []any{facts.PerstReleased, epoch.Add(4 * time.Second)})
}

// Where the outer one goes on whatever its AC does, it let go no sooner than it was seen to come on.
func TestPerstIsDatedByWhatLetsGo(t *testing.T) {
	k, n, broken, host := outerRead(t)
	kind := k.site.Enclosures["a"].Kind
	of := k.site.Kinds[kind]
	of.Feed, of.Powered = "", nil
	k.site.Kinds[kind] = of
	broken(true)
	k.take(n, reading{changes: []change{host(8, "off"), host(9, "on")}})
	broken(false)
	want(t, "it let go", k.told[fact{"b", facts.KeyPerst}].at, epoch.Add(9*time.Second))
}

// A read while the AC is away may still show the node with it, as before it could be told.
func TestPerstWhereTheLossWasMissed(t *testing.T) {
	k, n, broken, _ := outerRead(t)
	broken(true)
	k.take(n, reading{})
	broken(false)
	want(t, "the fact", k.model.State().Enclosures["b"].Perst, facts.PerstAsserted)
}

// outerIs is holding with another outer kind and node.
func outerIs(change func(k *site.Kind, a *fake.Config)) func(*rig, *site.Site, *fake.Config, *fake.Config) {
	return func(r *rig, s *site.Site, a, b *fake.Config) {
		holding(r, s, a, b)
		outer := s.Kinds["tray"]
		change(&outer, a)
		s.Kinds["tray"] = outer
	}
}

func (r *rig) perstIs() string { return r.k.State().Facts.Enclosures["b"].Perst }

// The outer one has its AC back before anybody saw that it lost it. What was read of it is of before, and lets go of nothing.
func TestPerstAfterAShortLossOfAC(t *testing.T) {
	run(t, holding, func(r *rig) {
		r.act(bus(true))
		r.act(bus(false))
		r.want("the fact as AC is back", r.perstIs(), facts.PerstAsserted)
		r.passes(3)
		r.perst("asserted")
		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		r.passes(3)
		r.perst("released")
		var told []string
		evs := r.log.After(0, 100000).Events
		for _, e := range evs {
			if e.Kind == events.Fact && (e.Key == facts.KeyPerst || e.Key == "link/a/nv0") {
				told = append(told, e.Key+"="+e.Value)
			}
		}
		r.want("told", told[len(told)-3:], []string{"perst=asserted", "link/a/nv0=down", "perst=released"})
	})
}

// A read that began before the node took the loss shows nothing of it.
func TestPerstWhileTheLossIsOnItsWay(t *testing.T) {
	run(t, holding, func(r *rig) {
		gate := make(chan struct{})
		r.timing.mu.Lock()
		r.timing.gate = gate
		r.timing.mu.Unlock()
		over := make(chan struct{})
		go func() {
			defer close(over)
			r.act(bus(true))
		}()
		synctest.Wait()
		r.a.Set("load", nodeapi.Value{Text: "77"})
		r.passes(3)
		back := make(chan struct{})
		go func() {
			defer close(back)
			r.act(bus(false))
		}()
		r.passes(3)
		r.want("the fact while both are on their way", r.perstIs(), facts.PerstAsserted)
		close(gate)
		<-over
		<-back
		r.passes(3)
		r.perst("asserted")
	})
}

// An outer one that shows the same after a loss of its AC holds nothing for longer than until its next read.
func TestPerstOfOneThatShowsNoLoss(t *testing.T) {
	const mode = "board.mode.active"
	for name, change := range map[string]func(*site.Kind, *fake.Config){
		"by a state that outlasts it": func(k *site.Kind, _ *fake.Config) { k.ReleasesPerst = site.States{{mode: "on"}} },
		"not told of its AC":          func(k *site.Kind, _ *fake.Config) { k.Feed = "" },
		"that refuses to lose it":     func(_ *site.Kind, a *fake.Config) { a.Feed = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			run(t, outerIs(change), func(r *rig) {
				r.a.Set(mode, nodeapi.Value{Text: "on"})
				r.passes(2)
				r.perst("released")
				r.act(bus(true))
				r.act(bus(false))
				r.passes(3)
				r.perst("released")
			})
		})
	}
}

// A port that is ready by states of its own is shown by these, whatever the kind says of the others.
func TestStandInsOfAPort(t *testing.T) {
	on := site.States{{fake.HostPower: "on"}}
	const card = "host.cable.eth0"
	for name, c := range map[string]struct {
		kind site.Kind
		port string
		want []string // of the two
	}{
		"a port by its kind":             {site.Kind{Powered: on}, "p0", nil},
		"a port by itself":               {site.Kind{Ready: map[string]site.States{"p0": on}}, "p0", nil},
		"a port, another by itself":      {site.Kind{Ready: map[string]site.States{"p1": on}}, "p0", []string{NoPowered}},
		"a card by itself":               {site.Kind{Ready: map[string]site.States{card: on}}, card, []string{DarkCard}},
		"a card, another port by itself": {site.Kind{Ready: map[string]site.States{"p1": on}}, card, []string{NoPowered}},
	} {
		s := demo()
		s.Kinds["tray"] = c.kind
		s.Links = []site.Link{{A: site.End{Enclosure: "a", Component: c.port}, B: site.End{Enclosure: "b", Component: c.port}}}
		other := func(word string) bool { return word != DarkCard && word != NoPowered }
		got := slices.DeleteFunc(standIns(s, nil)["tray"], other)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
