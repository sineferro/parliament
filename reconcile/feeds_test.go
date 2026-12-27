// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

// supplied is demo with a on two feeds: feed-a from whip-2, and feed-b from the bus as before.
func supplied(_ *rig, s *site.Site, a, _ *fake.Config) {
	server := s.Kinds["tray"]
	server.Feed, server.Feeds = "", []string{"feed-a", "feed-b"}
	s.Kinds["server"], s.Feeds["whip-2"] = server, site.Feed{}
	s.Enclosures["a"] = site.Enclosure{Kind: "server", From: []string{"whip-2", "bar"}, Need: 1,
		By: map[string]string{"feed-a": "whip-2", "feed-b": "bar"}}
	a.Feeds = []string{"feed-b"}
}

func whip(on bool) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: "whip-2", On: on}} }

func feedOf(name string) map[string]any { return map[string]any{"feed": name} }

// supplies checks the power of a node, of its computer, and of its supplies on feed-a and feed-b.
func (r *rig) supplies(after string, n nodeapi.Node, want string) {
	r.Helper()
	m, err := n.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	var got []string
	for _, key := range []string{fake.NodePower, fake.HostPower, fake.Supply("feed-a"), fake.Supply("feed-b")} {
		got = append(got, m.State[key].Text)
	}
	r.want("the power after "+after, strings.Join(got, " "), want)
}

// acts is what a was told together with others since the last call.
func (r *rig) acts() (all []string) {
	for _, one := range r.timing.calls() {
		for _, act := range one.acts["a"] {
			if of, is := act.Body.(feedBody); is {
				all = append(all, act.Name+" "+of.Feed)
			}
		}
	}
	r.timing.mu.Lock()
	r.timing.asked = nil
	r.timing.mu.Unlock()
	return all
}

func TestOneFeedOfTwo(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.supplies("the start", r.a, "main on on on")
		r.acts()
		seq := r.seq(r.a)
		for _, c := range []struct {
			name        string
			act         facts.Act
			told, power string
		}{
			{"the loss of one", whip(false), "machine-ac-loss feed-a", "main on off on"},
			{"the loss of both", bus(true), "machine-ac-loss feed-b", "ac-off off off off"},
			{"the return of one", whip(true), "machine-ac-restore feed-a", "standby off on off"},
			{"the return of both", bus(false), "machine-ac-restore feed-b", "standby off on on"},
			{"its being pulled out", position(true), "machine-ac-loss feed-a, machine-ac-loss feed-b", "ac-off off off off"},
			{"its being put back", position(false), "machine-ac-restore feed-a, machine-ac-restore feed-b", "standby off on on"},
		} {
			r.act(c.act)
			r.passes(3)
			r.supplies(c.name, r.a, c.power)
			r.want("told at "+c.name, strings.Join(r.acts(), ", "), c.told)
			r.want("what differs after "+c.name, r.k.State().Enclosures["a"].Differs, []Difference(nil))
		}
		r.want("told beside", r.told(), []string(nil))
		if r.seq(r.a) == seq {
			r.Error("nothing changed")
		}
	})
}

// The node goes on and is read on while one of its feeds is lost.
func TestReadWithOneFeed(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.act(whip(false))
		r.passes(3)
		r.a.Set("load", nodeapi.Value{Text: "700"})
		r.passes(2)
		is := r.k.State()
		r.want("the link", is.Facts.Links[0].Up, true)
		r.want("the draw", is.Facts.Buses["bar"].Drawn, 1700.0)
		r.want("the facts of it", is.Facts.Enclosures["a"],
			facts.EnclosureState{AC: true, Feeds: map[string]bool{"feed-a": false, "feed-b": true}})
	})
}

// What one feed gives as another goes at the same instant keeps the AC.
func TestFeedsChangePlacesAtOneInstant(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.act(bus(true))
		r.passes(3)
		r.acts()
		r.later(time.Second, bus(false))
		r.later(time.Second, whip(false))
		r.passes(12)
		r.want("told", r.acts(), []string{"machine-ac-restore feed-b", "machine-ac-loss feed-a"})
		r.supplies("the change", r.a, "main on off on")
	})
}

// No node shows which feed it lost, so one that joins is told of each.
func TestJoinsWithAFeedLost(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.act(whip(false))
		r.passes(3)
		r.a.Restart()
		r.passes(3)
		r.supplies("a new run", r.a, "main on off on")
		r.want("told", r.told(), []string{"back a =new-run", "new-run a"})

		cfg := tray()
		cfg.Feeds = []string{"feed-b"}
		next := fake.New(r.clk, cfg)
		r.do(next, "machine-ac-loss", feedOf("feed-b"))
		r.k.Leave("a")
		r.join("a", next, 2)
		r.supplies("the join of one that lost the other", next, "main on off on")
		r.passes(3)
		r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		next.NewLife()
		r.passes(3)
		r.supplies("a new life", next, "main on off on")
	})
}

func TestSomebodyElseTakesTheFeeds(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.do(r.a, "machine-ac-loss", feedOf("feed-b"))
		r.do(r.a, "machine-ac-loss", feedOf("feed-a"))
		r.passes(3)
		r.supplies("the loss of both by hand", r.a, "standby off on on")
		r.want("told", r.told(), []string{"reasserted a node.power/feed-a=ac-on", "reasserted a node.power/feed-b=ac-on"})

		r.act(position(true))
		r.passes(3)
		r.do(r.a, "machine-ac-restore", feedOf("feed-b"))
		r.passes(3)
		r.supplies("the return of one by hand", r.a, "ac-off off off off")
		r.want("told", r.told(), []string{"reasserted a node.power/feed-a=ac-off", "reasserted a node.power/feed-b=ac-off"})
	})
}

// An act that got no answer may have been done or not.
func TestALossWithoutAnAnswer(t *testing.T) {
	for name, done := range map[string]bool{"that was done": true, "that was not": false} {
		t.Run(name, func(t *testing.T) {
			run(t, supplied, func(r *rig) {
				o, tries := &odd{Node: r.a}, 0
				r.join("a", o, 2)
				o.set(func(a nodeapi.Act) (error, bool) {
					if a.Name != "machine-ac-loss" {
						return nil, false
					}
					if tries++; tries > 1 {
						return nil, false
					}
					if done {
						r.do(r.a, a.Name, feedOf("feed-a"))
					}
					return nodeapi.ErrNoAnswer, true
				})
				r.act(whip(false))
				r.passes(4)
				r.supplies("the loss", r.a, "main on off on")
				r.want("tries", tries, 2)
				r.want("told", r.told(), []string{"missed a node.power/feed-a=ac-off"})
			})
		})
	}
}

// So what it had before that is not known to be there, and is told again.
func TestAReturnAfterALossWithoutAnAnswer(t *testing.T) {
	run(t, supplied, func(r *rig) {
		o := &odd{Node: r.a}
		r.join("a", o, 2)
		o.set(func(a nodeapi.Act) (error, bool) {
			if a.Name != "machine-ac-loss" {
				return nil, false
			}
			r.do(r.a, a.Name, feedOf("feed-a"))
			return nodeapi.ErrNoAnswer, true
		})
		r.act(whip(false))
		r.passes(1)
		r.supplies("the loss", r.a, "main on off on")
		r.act(whip(true))
		r.passes(3)
		r.supplies("the return", r.a, "main on on on")
	})
}

// What a node said that it did is of the run that did it, though others were still doing theirs when the next one began.
func TestALossOfTheRunBefore(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		supplied(r, s, a, b)
		s.Enclosures["b"] = site.Enclosure{Kind: "tray", From: []string{"whip-2"}, Need: 1}
	}, func(r *rig) {
		r.b.Delay(5*every, 0)
		over := make(chan error, 1)
		go func() { _, err := r.k.Act(r.Context(), time.Time{}, whip(false)); over <- err }()
		r.passes(1)
		r.supplies("the loss", r.a, "main on off on")
		r.a.Restart()
		r.passes(2)
		r.supplies("the start of the next run", r.a, "main on on on")
		r.b.Delay(0, 0)
		r.passes(8)
		if err := <-over; err != nil {
			r.Fatal(err)
		}
		r.supplies("the end of the act", r.a, "main on off on")
	})
}

func TestRestoreOfALostFeed(t *testing.T) {
	run(t, supplied, func(r *rig) {
		restored := func(after string, saved Saved, of map[string]nodeapi.Node, shots map[string][]byte, want string) {
			r.k.Hold()
			for name, n := range of {
				if err := n.Restore(r.Context(), shots[name]); err != nil {
					r.Fatal(err)
				}
			}
			r.restore(saved)
			r.passes(3)
			r.supplies(after, r.a, want)
			r.want("what differs after "+after, r.k.State().Enclosures["a"].Differs, []Difference(nil))
			r.want("told after "+after, r.told(), []string{"restored "})
		}
		shot := func() (Saved, map[string][]byte) {
			shots := map[string][]byte{}
			for name, n := range r.timing.nodes {
				b, err := n.Snapshot(r.Context())
				if err != nil {
					r.Fatal(err)
				}
				shots[name] = b
			}
			return r.saves(), shots
		}
		whole, wholeShots := shot()
		r.act(whip(false))
		r.passes(3)
		lost, lostShots := shot()
		r.act(whip(true))
		r.passes(3)
		restored("a restore with one lost", lost, r.timing.nodes, lostShots, "main on off on")
		r.act(bus(true))
		r.passes(3)
		r.supplies("the loss of the other since", r.a, "ac-off off off off")
		restored("a restore with none lost", whole, r.timing.nodes, wholeShots, "main on on on")
		r.act(whip(false))
		r.passes(3)
		r.supplies("the loss since", r.a, "main on off on")
		restored("a restore of a node that was yet to be told", lost, r.timing.nodes, wholeShots, "main on off on")
	})
}

func TestAHoldWithAFeedLost(t *testing.T) {
	run(t, supplied, func(r *rig) {
		r.act(whip(false))
		r.passes(3)
		seq := r.seq(r.a)
		r.k.Hold()
		r.k.Release(nil)
		r.passes(3)
		r.supplies("a hold", r.a, "main on off on")
		r.want("changes of the node", r.seq(r.a), seq)
		r.want("told", r.told(), []string(nil))
	})
}

// The next keeper goes on with the feed lost, and the node never goes dark over it.
func TestALostFeedGoesOn(t *testing.T) {
	var s *site.Site
	run(t, func(r *rig, of *site.Site, a, b *fake.Config) { supplied(r, of, a, b); s = of }, func(r *rig) {
		k := r.keeps()
		r.act(whip(false))
		r.passes(5)
		seq, shelf := r.seq(r.a), r.timing.nodes["shelf"]
		r.next(s, k.kept(), func(r *rig) {
			if err := r.k.Join(r.Context(), Newcomer{Enclosure: "shelf", API: shelf, Incarnation: 1},
				Newcomer{Enclosure: "a", API: r.a, Incarnation: 1},
				Newcomer{Enclosure: "b", API: r.b, Incarnation: 1}); err != nil {
				r.Fatal(err)
			}
			r.passes(3)
			r.supplies("the next one", r.a, "main on off on")
			r.want("changes of the node", r.seq(r.a), seq)
			r.want("told", r.told(), []string{"resumed ", "cut-short "})
		})
	})
}

// A loss that the site has yet to tell holds up what a reading says of the AC.
func TestAShortLossOfBothFeeds(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		supplied(r, s, a, b)
		server := s.Kinds["server"]
		server.ReleasesPerst = site.States{{fake.HostPower: "on"}}
		inner := s.Kinds["tray"]
		inner.Perst = "slot.perst"
		s.Kinds["server"], s.Kinds["inner"] = server, inner
		s.Feeds["whip-3"] = site.Feed{}
		s.Enclosures["b"] = site.Enclosure{Kind: "inner", In: "a", From: []string{"whip-3"}, Need: 1}
		b.Choice = "slot.perst"
	}, func(r *rig) {
		r.act(whip(false))
		r.passes(3)
		r.perst("released") // with one feed left it has AC
		r.act(bus(true))
		r.act(bus(false))
		r.want("before the node is read", r.k.State().Facts.Enclosures["b"].Perst, facts.PerstAsserted)
		r.passes(3)
		r.supplies("the loss and return", r.a, "standby off off on")
		r.perst("asserted") // its host is off
	})
}

func TestTheLeadHasRoomForEachFeed(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		supplied(r, s, a, b)
		r.timing.perAct = time.Millisecond
	}, func(r *rig) {
		r.want("the lead", r.k.Lead(), 4*time.Millisecond) // two feeds, the link and a detector
	})
}

func TestTheSiteHoldsEachFeed(t *testing.T) {
	run(t, supplied, func(r *rig) {
		calls := map[string]string{"feed-a": "facts/feed", "feed-b": "facts/bus", "feed-c": "", "": "facts/enclosure"}
		for feed, call := range calls {
			name, body := "machine-ac-loss", `{"feed":"`+feed+`"}`
			if feed == "" {
				name, body = "machine-ac-cycle", press
			}
			err, held := r.k.takes(to(name, body, "a")), new(HeldError)
			if errors.As(err, &held); held.Calls["a"] != call || (err == nil) != (call == "") {
				r.Errorf("%s %s = %+v, want %q", name, body, err, call)
			}
		}
	})
}

func TestStandInOfAFeed(t *testing.T) {
	run(t, supplied, func(r *rig) {
		of := r.k.State().StandIns
		r.want("the words", []bool{slices.Contains(of["server"], OneFeed), slices.Contains(of["tray"], OneFeed),
			slices.Contains(of["server"], NoFeed)}, []bool{true, false, false})
	})
}

// A feed came on no sooner than the shelf that its bus hangs on.
func TestAFeedNeedsWhatFeedsItsBus(t *testing.T) {
	s := demo()
	supplied(nil, s, new(fake.Config), nil)
	k := New(s, facts.New(s), nil, events.New(1), nil, Pace{})
	want(t, "that of the bus", k.needs(facts.Change{Enclosure: "a", Key: facts.KeyACBy + "feed-b"}), []string{"shelf"})
	want(t, "that of the site's feed", k.needs(facts.Change{Enclosure: "a", Key: facts.KeyACBy + "feed-a"}), []string(nil))
}

// The return of a feed may reset what a node holds, so each feed is told before all else, whatever its key sorts after.
func TestFeedsAreToldFirst(t *testing.T) {
	keys := map[string]bool{"card.link-width": true, feedKey("feed-b"): true, "slot.perst": true, feedKey("feed-a"): true}
	want := []string{feedKey("feed-a"), feedKey("feed-b"), "card.link-width", "slot.perst"}
	if got := inOrder(keys); !slices.Equal(got, want) {
		t.Errorf("the order is %v, want %v", got, want)
	}
}

// Nothing of a node is judged while an act of any of its feeds is under way.
func TestNothingIsJudgedWhileAFeedChanges(t *testing.T) {
	for _, feed := range []string{"feed-a", "feed-b"} {
		n := &node{errands: map[string]*errand{}, acKeys: []string{feedKey("feed-a"), feedKey("feed-b")}}
		if n.unseen("card.link-width") {
			t.Error("it is unseen though nothing is under way")
		}
		if n.errand(feedKey(feed)).flying = 1; !n.unseen("card.link-width") {
			t.Errorf("it is seen while %s changes", feed)
		}
	}
}
