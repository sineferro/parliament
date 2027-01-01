// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// shelf holds what a keeper has saved.
type shelf struct {
	mu    sync.Mutex
	last  Kept
	saves int
	err   error
}

func (s *shelf) save(k Kept) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.saves++
	if s.err == nil {
		s.last = k
	}
	return s.err
}

func (s *shelf) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

func (s *shelf) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saves
}

func (s *shelf) kept() Kept {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (r *rig) keeps() *shelf {
	s := new(shelf)
	r.k.Keep(s.save)
	return s
}

// next runs another keeper of the rig's site that goes on from kept, as after an end of this process. The nodes are the same.
func (r *rig) next(s *site.Site, kept Kept, test func(r *rig)) {
	r.Helper()
	r.k.Hold()
	n := *r
	n.timing = &direct{clk: r.clk, scale: 1, from: r.clk.Now(), baseFrom: r.clk.Now(), nodes: map[string]nodeapi.Node{}}
	n.record = record{log: events.New(100000)}
	n.k = New(s, facts.New(s), n.timing, n.log, n.base, Pace{})
	if err := n.k.Resume(kept); err != nil {
		r.Fatal(err)
	}
	ctx, cancel := context.WithCancel(r.Context())
	over := make(chan struct{})
	go func() { defer close(over); n.k.Run(ctx) }()
	test(&n)
	cancel()
	<-over
}

// seq is how far a node's machine has changed.
func (r *rig) seq(n nodeapi.Node) uint64 {
	r.Helper()
	m, err := n.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	return m.Seq
}

// The next keeper goes on from what was kept, and no node is told anything else, whichever of them it reads first.
func TestGoesOn(t *testing.T) {
	var s *site.Site
	run(t, func(r *rig, of *site.Site, a, b *fake.Config) {
		carded(r, of, a, b)
		shelf := of.Kinds["shelf"]
		shelf.Delivers = site.States{{fake.HostPower: "on"}}
		of.Kinds["shelf"] = shelf
		s = of
	}, func(r *rig) {
		k := r.keeps()
		r.act(cable(true))
		r.act(leak(facts.LeakSmall))
		r.act(move("a/"+card, "b/"+extra))
		if _, err := r.k.Act(r.Context(), r.timing.Now().Add(time.Hour), position(true)); err != nil {
			r.Fatal(err)
		}
		shelf := r.timing.nodes["shelf"].(*fake.Node)
		shelf.Set(fake.HostPower, nodeapi.Value{Text: "off"}) // so the bus is down by what nobody but the shelf says
		r.passes(5)
		r.holds("a", r.a, "ac-off off 0 warning")
		was := r.k.State().Facts
		a, b := r.seq(r.a), r.seq(r.b)
		r.next(s, k.kept(), func(r *rig) {
			r.join("a", r.a, 1)
			r.join("b", r.b, 1)
			r.passes(3)
			r.join("shelf", shelf, 1)
			r.passes(3)
			r.want("facts", r.k.State().Facts, was)
			r.want("changes of the nodes", []uint64{r.seq(r.a), r.seq(r.b)}, []uint64{a, b})
			told := r.told()
			r.want("told", len(told), 3)
			r.want("told first", told[:2], []string{"resumed ", "cut-short "})
			if !strings.HasPrefix(told[2], "dropped  =") ||
				!strings.Contains(told[2], `"act":"facts-enclosure","body":{"enclosure":"a","out":true},"due":`) {
				r.Errorf("of the act that waited it told %q", told[2])
			}
			r.want("doubts", r.k.State().Doubts, []string{"cut-short", "dropped"})

			r.want("the moved plug", []any{r.link(1).To, slices.Contains(r.link(1).Why, facts.Cause{Cause: facts.CauseMoving})},
				[]any{"b/" + extra, true})
			r.passes(20)
			r.want("the plug two seconds later", slices.Contains(r.link(1).Why, facts.Cause{Cause: facts.CauseMoving}), false)
			r.want("acts that wait", r.k.State().Waiting, []Waiting{})
		})
	})
}

// Links that are up are left alone, though none of their ends was read yet: every node joins at once, as a site starts.
func TestLinksThatAreUpGoOn(t *testing.T) {
	var s *site.Site
	run(t, func(r *rig, of *site.Site, a, b *fake.Config) { carded(r, of, a, b); s = of }, func(r *rig) {
		k := r.keeps()
		r.passes(3)
		all, was := maps.Clone(r.timing.nodes), map[string]uint64{}
		for name, n := range all {
			was[name] = r.seq(n)
		}
		r.next(s, k.kept(), func(r *rig) {
			var join []Newcomer
			for name, n := range all {
				join = append(join, Newcomer{Enclosure: name, API: n, Incarnation: 1})
			}
			if err := r.k.Join(r.Context(), join...); err != nil {
				r.Fatal(err)
			}
			r.passes(5)
			is := map[string]uint64{}
			for name, n := range all {
				is[name] = r.seq(n)
			}
			r.want("changes of the nodes", is, was)
			r.want("acts for an instant", len(r.timing.asked), 0)
			r.want("told", r.told(), []string{"resumed ", "cut-short "})
			r.want("the links are up", []any{r.link(0).Up, r.link(1).Up}, []any{true, true})
		})
	})
}

// The port that a plug was moved away from stays without a link.
func TestAMovedPlugGoesOn(t *testing.T) {
	var s *site.Site
	run(t, func(r *rig, of *site.Site, a, b *fake.Config) {
		carded(r, of, a, b)
		kind := of.Kinds["tray"]
		kind.Powered = nil // so that a link is up before its ends were read
		of.Kinds["tray"], of.Links = kind, of.Links[:1]
		s = of
	}, func(r *rig) {
		k := r.keeps()
		r.act(move("a/nv0", "shelf/p0"))
		r.passes(25)
		shelf, seq := r.timing.nodes["shelf"], r.seq(r.b)
		r.next(s, k.kept(), func(r *rig) {
			r.join("shelf", shelf, 1)
			r.join("a", r.a, 1)
			r.join("b", r.b, 1)
			r.passes(3)
			r.want("b's port and changes", []any{r.port("b", "nv0"), r.seq(r.b)}, []any{"0", seq})
			r.want("the port that it is in", r.port("shelf", "p0"), "2")
		})
	})
}

// An act is saved before a node is told of it, and before it is answered.
func TestSavedBeforeTold(t *testing.T) {
	run(t, nil, func(r *rig) {
		var before []int // how many times the nodes had been told something, at each save that has the act
		r.k.Keep(func(k Kept) error {
			r.timing.mu.Lock()
			defer r.timing.mu.Unlock()
			if len(k.Facts.Acts) > 0 {
				before = append(before, len(r.timing.asked))
			}
			return nil
		})
		r.act(bus(true))
		r.timing.mu.Lock() // a later save may be under way
		got := []any{len(before) > 0 && before[0] == 0, len(r.timing.asked)}
		r.timing.mu.Unlock()
		r.want("told and answered after the save", got, []any{true, 1})
	})
}

// That a reading is of before a loss of AC is kept for as long as it is so, though no fact goes by it.
func TestWhatIsKeptOfALossOfAC(t *testing.T) {
	run(t, func(_ *rig, s *site.Site, _, _ *fake.Config) {
		s.Feeds["own"] = site.Feed{}
		s.Enclosures["c"] = site.Enclosure{Kind: "shelf", From: []string{"own"}, Need: 1}
	}, func(r *rig) {
		k := r.keeps()
		own := func(on bool) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: "own", On: on}} }
		c := fake.New(r.clk, fake.Config{})
		r.join("c", c, 1)
		r.passes(2)
		c.Delay(0, every)
		r.act(own(false))
		r.act(own(true))
		synctest.Wait()
		r.want("before it is read", k.kept().Facts.Outdated, []string{"c"})
		r.passes(3)
		r.want("once it was read", k.kept().Facts.Outdated, []string(nil))
	})
}

// Whatever a next keeper needs is saved once it is so, and nothing is where nothing of that changes.
func TestWhatIsSaved(t *testing.T) {
	run(t, func(_ *rig, s *site.Site, _, _ *fake.Config) {
		s.Kinds["shelf"] = site.Kind{Delivers: site.States{{fake.HostPower: "on"}}}
		s.Enclosures["b"] = site.Enclosure{Kind: "tray", From: []string{"whip"}, Need: 1}
		s.Buses["bar"] = site.Bus{From: []string{"shelf", "b"}, Need: 1} // so nothing follows from the shelf alone
	}, func(r *rig) {
		k := r.keeps()
		a, _ := r.a.Status(r.Context())
		r.want("a's run", k.kept().Runs["a"], a.Seed)
		r.want("what is known of a", k.kept().Facts.Gone["a"], facts.Reading{fake.HostPower: "on"})
		saves := k.saves
		r.a.Set("load", nodeapi.Value{Text: "77"})
		r.passes(3)
		r.want("saves for a's load", k.saves-saves, 0)

		w, err := r.k.Act(r.Context(), r.timing.Now().Add(time.Hour), bus(true))
		r.want("the act that waits", []any{k.kept().Waiting, err}, []any{[]Waiting{w}, nil})
		if err := r.k.Cancel(w.ID); err != nil {
			r.Fatal(err)
		}
		r.want("the acts that wait once it is taken back", len(k.kept().Waiting), 0)

		shelf := r.timing.nodes["shelf"].(*fake.Node)
		shelf.Set(fake.HostPower, nodeapi.Value{Text: "off"})
		r.passes(1)
		r.want("what the shelf says", k.kept().Facts.Gone["shelf"][fake.HostPower], "off")

		r.log.Append(events.Event{Kind: events.ForeignScale})
		synctest.Wait()
		r.want("the doubts", k.kept().Doubts, []string{"foreign-scale"})
		r.a.Restart()
		r.passes(1)
		is, _ := r.a.Status(r.Context())
		r.want("a's next run", []any{k.kept().Runs["a"], k.kept().NewRuns}, []any{is.Seed, []string{"a"}})
		r.k.Accept(r.log.Last())
		r.want("the doubts once it was accepted", []any{k.kept().Doubts, k.kept().Before, len(k.kept().NewRuns)},
			[]any{[]string{"foreign-scale"}, []string{"new-run"}, 0})

		r.k.Hold()
		r.k.Release(map[string]string{"a": "gone"})
		synctest.Wait()
		r.want("half restored", k.kept().Half, true)
		r.k.Hold()
		r.k.Restore(Saved{Facts: facts.Saved{Acts: []facts.Act{cable(true)}}}, []string{"late"}, r.log.Last(), nil)
		r.want("after a restore", []any{k.kept().Half, k.kept().Doubts, k.kept().Facts.Acts},
			[]any{false, []string{"late"}, []facts.Act{cable(true)}})
	})
}

// What cannot be saved is tried for until it is, and told of as long, whatever it is that has to be.
func TestSaveFails(t *testing.T) {
	hour := epoch.Add(time.Hour)
	for _, c := range []struct {
		name string
		do   func(r *rig, waits int)
		kept func(k Kept) any
		want [2]any // before, and once it is saved
	}{
		{"an act", func(r *rig, _ int) { r.act(leak(facts.LeakSmall)) },
			func(k Kept) any { return len(k.Facts.Acts) }, [2]any{0, 1}},
		{"an act that waits", func(r *rig, _ int) { r.later(time.Hour, bus(true)) },
			func(k Kept) any { return len(k.Waiting) }, [2]any{1, 2}},
		{"one that is taken back", func(r *rig, waits int) { _ = r.k.Cancel(waits) },
			func(k Kept) any { return len(k.Waiting) }, [2]any{1, 0}},
		{"all taken back", func(r *rig, _ int) { r.k.Clear() }, func(k Kept) any { return len(k.Waiting) }, [2]any{1, 0}},
		{"what is accepted", func(r *rig, _ int) { r.k.Accept(r.log.Last()) },
			func(k Kept) any { return len(k.Doubts) }, [2]any{1, 0}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				k := r.keeps()
				w, err := r.k.Act(r.Context(), hour, bus(true))
				if err != nil {
					r.Fatal(err)
				}
				r.log.Append(events.Event{Kind: events.NewRun})
				r.passes(1)
				k.fail(errors.New("no space"))
				c.do(r, w.ID)
				r.passes(15) // so that nothing else is new, and it has been tried again
				r.want("kept while it fails", []any{r.k.State().Unkept, c.kept(k.kept())}, []any{true, c.want[0]})
				saves := k.count()
				r.passes(int(keepAgain / every))
				r.want("tries in a second", k.count()-saves, 1)
				k.fail(nil)
				r.passes(int(keepAgain/every) + 1)
				r.want("kept after that", []any{r.k.State().Unkept, c.kept(k.kept())}, []any{false, c.want[1]})
			})
		})
	}
}

// An act that had its turn as the keeper ended, and was not done, is told of by the next one.
func TestAnActThatTheEndCutsOff(t *testing.T) {
	for name, later := range map[string]func(r *rig, at time.Time) error{
		"on a network": func(r *rig, at time.Time) error {
			_, err := r.k.Fault(r.Context(), at, stopped(true))
			return err
		},
		"on a node": func(r *rig, at time.Time) error {
			_, _, err := r.k.Operate(r.Context(), at, to("machine-button", press, "a"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				var k *shelf
				var ended *Keeper
				a := r.a
				r.next(demo(), Kept{Ended: true}, func(r *rig) {
					ended = r.k
					n := &recorder{r: r}
					r.k.Inside(n)
					r.join("a", a, 1)
					r.timing.setLead(every)
					r.timing.mu.Lock()
					r.timing.gate = make(chan struct{})
					r.timing.mu.Unlock()
					k = r.keeps()
					if err := later(r, r.timing.Now().Add(5*every)); err != nil {
						r.Fatal(err)
					}
					r.passes(4)
					r.clk.Advance(every / 2)
					synctest.Wait()
					r.want("what waits within the lead", r.k.State().Waiting, []Waiting{})
				})
				ended.End()
				r.want("ended in order", k.kept().Ended, false)
			})
		})
	}
}

// A keeper that ends knows what the nodes made of each act, but for one that its end cut off.
func TestEndsInOrder(t *testing.T) {
	for _, cut := range []bool{false, true} {
		run(t, nil, func(r *rig) {
			k := r.keeps()
			r.want("ended while it runs", k.kept().Ended, false)
			ctx, cancel := context.WithCancel(r.Context())
			if cut {
				cancel()
			}
			if _, err := r.k.Act(ctx, time.Time{}, bus(true)); err != nil && !cut {
				r.Fatal(err)
			}
			cancel()
			synctest.Wait() // a save of Run's after End would be of one that did not end
			r.k.End()
			r.want("ended", k.kept().Ended, !cut)
		})
	}
}

// A run that nobody asked for is told of until it is accepted, also where it began while no keeper was there.
func TestNewRuns(t *testing.T) {
	s := demo()
	run(t, nil, func(r *rig) {
		named := func(r *rig) (all []string) {
			for name, e := range r.k.State().Enclosures {
				if e.NewRun {
					all = append(all, name)
				}
			}
			slices.Sort(all)
			return all
		}
		k := r.keeps()
		r.want("at first", named(r), []string(nil))
		asked := Newcomer{Enclosure: "a", API: fake.New(r.clk, tray()), Incarnation: 2, Asked: true}
		if err := r.k.Join(r.Context(), asked); err != nil {
			r.Fatal(err)
		}
		r.want("after one that was asked for", []any{named(r), len(r.k.State().Doubts), r.told()},
			[]any{[]string(nil), 0, []string{"back a =new-run"}})
		synctest.Wait() // a save of Run's after End would be of one that did not end
		r.k.End()
		r.b.Restart()
		r.next(s, k.kept(), func(r *rig) {
			r.join("a", r.a, 1) // another one than the last, as that was
			r.passes(1)
			seen := r.log.Last()
			r.join("b", r.b, 1)
			r.passes(1)
			r.want("runs that began meanwhile", []any{named(r), r.k.State().Doubts},
				[]any{[]string{"a", "b"}, []string{"new-run"}})
			r.k.Accept(seen)
			r.want("those since the event accepted", []any{named(r), r.k.State().Doubts},
				[]any{[]string{"b"}, []string{"new-run"}})
			r.k.Hold()
			r.k.Restore(Saved{}, nil, r.log.Last(), nil)
			r.want("after a restore", []any{named(r), len(r.k.State().Doubts)}, []any{[]string(nil), 0})
		})
	})
}

// What an earlier run was doubted for, or had told of and nobody accepted, holds in the next one.
func TestDoubtsGoOn(t *testing.T) {
	s := demo()
	run(t, nil, func(r *rig) {
		kept := Kept{Doubts: []string{"late", "new-run"}, Before: []string{"missed"}, NewRuns: []string{"a"},
			Half: true, Ended: true}
		r.next(s, kept, func(r *rig) {
			is := r.k.State()
			r.want("state", []any{is.Doubts, is.DoubtsBefore, is.Enclosures["a"].NewRun},
				[]any{[]string{"half-restored", "new-run"}, []string{"late", "missed"}, true})
		})
	})
}

// What is kept beside the keeper's own is written when that is asked for, and tried again where it fails, though no fact changed.
func TestStoredWithoutAChange(t *testing.T) {
	run(t, nil, func(r *rig) {
		k := r.keeps()
		r.passes(3)
		was := k.count()
		r.passes(3)
		if k.count() != was {
			t.Fatalf("a site at rest is written %d times", k.count()-was)
		}
		r.k.Store()
		if k.count() != was+1 {
			t.Errorf("asked for, it is written %d times", k.count()-was)
		}
		k.fail(errors.New("no space"))
		r.k.Store()
		if !r.k.State().Unkept {
			t.Error("nothing says that it was not written")
		}
		k.fail(nil)
		r.passes(int(3 * keepAgain / every)) // the keeper's clock is the driven one
		if is := k.count(); r.k.State().Unkept || is < was+3 {
			t.Errorf("it was not tried again: written %d times", is-was)
		}
	})
}
