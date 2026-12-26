// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"fmt"
	"testing"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

const input = "i:out.load"

// shelves is a rig whose bus two shelves feed, each while its output is on, and which are told their shares.
type shelves struct {
	*rig
	one, two *odd
}

func runShelves(t *testing.T, test func(r shelves)) {
	t.Helper()
	run(t, func(_ *rig, s *site.Site, _, _ *fake.Config) {
		s.Kinds["shelf"] = site.Kind{Delivers: map[string]string{fake.HostPower: "on"}, Load: "own", Share: "out.load"}
		s.Enclosures["second"] = s.Enclosures["shelf"]
		s.Buses["bar"] = site.Bus{From: []string{"shelf", "second"}, Need: 1}
	}, func(rg *rig) {
		cfg := fake.Config{Feed: "ac", Input: "out.load"}
		r := shelves{rig: rg, one: &odd{Node: fake.New(rg.clk, cfg)}, two: &odd{Node: fake.New(rg.clk, cfg)}}
		r.b.Set("load", nodeapi.Value{Text: "0"})
		r.draw(2000)
		r.join("shelf", r.one, 2)
		r.join("second", r.two, 1)
		r.passes(3)
		r.events()
		r.gives(r.one, "1000")
		r.gives(r.two, "1000")
		r.one.set(nil)
		r.two.set(nil)
		test(r)
	})
}

// draw has the trays draw so much together from now on. It is one of them, or shelves could be told of half a change.
func (r shelves) draw(watts float64) { r.a.Set("load", nodeapi.Value{Text: fmt.Sprint(watts)}) }

func (r shelves) gives(n *odd, want string) {
	r.Helper()
	m, err := n.Node.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	if got := m.State[input].Text; got != want {
		r.Errorf("the shelf was told %q, want %q", got, want)
	}
}

func TestSharesFollowTheLoad(t *testing.T) {
	runShelves(t, func(r shelves) {
		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		r.passes(3)
		r.gives(r.one, "25")
		r.gives(r.two, "25")
		r.two.Set(fake.HostPower, nodeapi.Value{Text: "off"})
		r.passes(3)
		r.gives(r.one, "50")
		r.gives(r.two, "0")
		s := r.k.State()
		some, none := 50., 0.
		r.want("the shares shown", []*float64{s.Enclosures["shelf"].Share, s.Enclosures["second"].Share, s.Enclosures["a"].Share},
			[]*float64{&some, &none, nil})
		r.want("differences", s.Enclosures["shelf"].Differs, []Difference(nil))
		r.want("told", r.told(), []string(nil))
		for _, all := range r.timing.asked {
			r.want("acts for an instant on a shelf", len(all.acts["shelf"])+len(all.acts["second"]), 0)
		}
	})
}

func TestWhenAShareIsTold(t *testing.T) {
	for _, c := range []struct {
		was, is float64 // of a shelf
		told    bool
	}{
		{100, 110, false}, {100, 111, true}, {100, 90, false}, {100, 89, true},
		{5000, 5050, false}, {5000, 5051, true}, {5000, 4950, false}, {5000, 4949, true},
		{100, 0, true}, {0, 10, false}, {0, 11, true}, {0, 0, false},
	} {
		t.Run(fmt.Sprintf("%v to %v", c.was, c.is), func(t *testing.T) {
			runShelves(t, func(r shelves) {
				r.draw(2 * c.was)
				r.passes(3)
				r.gives(r.one, fmt.Sprint(c.was))
				r.one.set(nil)
				r.draw(2 * c.is)
				r.passes(3)
				want := c.was
				if c.told {
					want = c.is
				}
				r.gives(r.one, fmt.Sprint(want))
				r.want("acts", r.one.acts, map[bool]int{true: 1}[c.told])
			})
		})
	}
	t.Run("the last few watts go", func(t *testing.T) {
		runShelves(t, func(r shelves) {
			for _, watts := range []float64{16, 10, 0} { // of both, and the second is too little to tell
				r.draw(watts)
				r.passes(3)
			}
			r.gives(r.one, "0")
			r.want("acts", r.one.acts, 2)
		})
	})
}

// A site at rest, whose readings flicker, tells nothing after a while.
func TestSharesSettle(t *testing.T) {
	runShelves(t, func(r shelves) {
		flicker := func(passes int) {
			for i := range passes {
				r.draw(9000 + float64(i*37%80))
				r.passes(1)
			}
		}
		flicker(100)
		if r.one.acts == 0 {
			r.Error("it was never told of the new load")
		}
		r.one.set(nil)
		r.two.set(nil)
		flicker(1000)
		r.want("acts at rest", r.one.acts+r.two.acts, 0)
	})
}

// A shelf whose own readings change each time is told as one at rest is.
func TestShareOfARestlessShelf(t *testing.T) {
	runShelves(t, func(r shelves) {
		r.draw(3000)
		for i := range 5 {
			r.one.Set("own", nodeapi.Value{Text: fmt.Sprint(i)})
			r.passes(1)
		}
		r.gives(r.one, "1500")
	})
}

func TestAShareThatIsNotKnown(t *testing.T) {
	runShelves(t, func(r shelves) {
		r.b.Set("load", nodeapi.Value{Validity: "not-sampled"})
		r.draw(1000)
		r.passes(3)
		r.gives(r.one, "500")
		r.a.Set("load", nodeapi.Value{Validity: "not-sampled"})
		r.passes(3)
		r.gives(r.one, "500")
	})
}

func TestAShareThatIsNotTaken(t *testing.T) {
	refuses := func(err error) func(nodeapi.Act) (error, bool) {
		return func(nodeapi.Act) (error, bool) { return err, true }
	}
	for _, c := range []struct {
		name string
		do   func(nodeapi.Act) (error, bool)
	}{
		{"refused", refuses(&nodeapi.Refusal{Status: 400, Reason: "invalid"})},
		{"no such act", refuses(nodeapi.ErrNoAct)},
		{"done and yet not so", refuses(nil)},
	} {
		t.Run(c.name, func(t *testing.T) {
			runShelves(t, func(r shelves) {
				r.one.set(c.do)
				for watts := range 5 {
					r.draw(3000 + 1000*float64(watts))
					r.passes(5)
				}
				r.want("acts", r.one.acts, 1)
				r.want("told", r.told(), []string{"refused shelf i:out.load=1500"})
				s := r.k.State()
				r.want("doubts", s.Doubts, []string{"new-run", "refused"})
				r.want("differences", s.Enclosures["shelf"].Differs, []Difference{{input, "1000", "3500", true, false}})

				r.one.set(nil)
				r.one.Restart()
				r.passes(3)
				r.gives(r.one, "3500")
				r.want("differences of a new run", r.k.State().Enclosures["shelf"].Differs, []Difference(nil))
			})
		})
	}
	t.Run("no answer", func(t *testing.T) {
		runShelves(t, func(r shelves) {
			r.one.set(refuses(nodeapi.ErrNoAnswer))
			r.draw(3000)
			r.passes(5)
			r.want("differences", r.k.State().Enclosures["shelf"].Differs, []Difference(nil))
			r.one.set(nil)
			r.passes(2)
			r.gives(r.one, "1500")
			r.want("told", r.told(), []string(nil))
		})
	})
}

func TestShareOfANodeThatComesBack(t *testing.T) {
	runShelves(t, func(r shelves) {
		r.one.Restart()
		r.passes(3)
		r.gives(r.one, "1000")
		r.one.Silence()
		r.passes(int(limit/every) + 3)
		r.draw(3000)
		r.passes(3)
		r.one.Answer()
		r.passes(3)
		r.gives(r.one, "1500")
	})
}

func TestSharesInAPause(t *testing.T) {
	runShelves(t, func(r shelves) {
		r.setScale(0)
		r.draw(3000)
		r.passes(20)
		r.gives(r.one, "1500")
		r.want("acts", r.one.acts, 1)
	})
}

func TestShareStandIns(t *testing.T) {
	for _, c := range []struct {
		share string
		from  []string
		want  []string
	}{
		{"", []string{"shelf", "second"}, []string{NoShare}},
		{"out.load", []string{"shelf", "second"}, []string{EvenShare}},
		{"out.load", []string{"shelf"}, nil},
	} {
		s := demo()
		s.Kinds["shelf"] = site.Kind{Feed: "ac", Load: "x", Leaks: []string{"x"}, Share: c.share,
			Delivers: map[string]string{"x": "on"}}
		s.Enclosures["second"] = s.Enclosures["shelf"]
		s.Buses["bar"] = site.Bus{From: c.from, Need: 1}
		k := New(s, facts.New(s), &direct{}, events.New(1), clock.NewDriven(epoch), Pace{})
		want(t, fmt.Sprint(c), k.State().StandIns["shelf"], append([]string{OwnID, NoPosition}, c.want...))
	}
}
