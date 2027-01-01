// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"
)

// asks counts what a node is asked.
type asks struct {
	*fake.Node
	hang bool // it answers nothing any more

	mu                  sync.Mutex
	reads, held, status int
	open, cut           int // the questions that are held now, and those that their asker ended
}

type counts struct{ reads, held, status, open, cut int }

func (a *asks) counted() counts {
	a.mu.Lock()
	defer a.mu.Unlock()
	return counts{a.reads, a.held, a.status, a.open, a.cut}
}

// since is what was asked after what was counted.
func (a *asks) since(was counts) counts {
	is := a.counted()
	return counts{is.reads - was.reads, is.held - was.held, is.status - was.status, is.open, is.cut - was.cut}
}

func (a *asks) Status(ctx context.Context) (nodeapi.Status, error) {
	a.mu.Lock()
	a.status++
	a.mu.Unlock()
	return a.Node.Status(ctx)
}

func (a *asks) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	a.mu.Lock()
	if wait == 0 {
		a.reads++
	} else {
		a.held++
		a.open++
	}
	a.mu.Unlock()
	c, err := a.Node.ChangesWait(ctx, after, mark, wait)
	a.mu.Lock()
	hang := a.hang
	a.mu.Unlock()
	if hang { // what it was asked before it stood still is not answered either
		<-ctx.Done()
		c, err = nodeapi.Changes{}, ctx.Err()
	}
	if wait != 0 {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.open--
		if context.Cause(ctx) == context.Canceled {
			a.cut++
		}
	}
	return c, err
}

// resting runs a site whose trays count what they are asked, once they are at rest.
func resting(t *testing.T, test func(r *rig, a, b *asks)) {
	t.Helper()
	run(t, func(_ *rig, _ *site.Site, a, _ *fake.Config) { a.Inputs = []string{"inlet"} }, func(r *rig) {
		a, b := &asks{Node: r.a}, &asks{Node: r.b}
		r.join("a", a, 2)
		r.join("b", b, 2)
		r.passes(20)
		r.events()
		test(r, a, b)
	})
}

func TestANodeAtRestHoldsOneQuestion(t *testing.T) {
	resting(t, func(r *rig, a, _ *asks) {
		was, checks := a.counted(), len(r.timing.checks)
		r.passes(100)
		got := a.since(was)
		got.held = min(max(got.held, 9), 10) // by where in a question the count began
		r.want("asked in 10 s", got, counts{held: got.held, open: 1})
		r.want("looks at the clocks of three nodes", (len(r.timing.checks)-checks)/3, 10)
		r.want("state", r.k.State().Enclosures["a"].State, Joined)
		r.want("told", r.told(), []string(nil))
	})
}

func TestWhatHappensAtARestingNodeIsReadAtOnce(t *testing.T) {
	for name, change := range map[string]func(*asks){
		"a change":  func(a *asks) { a.Set(fake.HostPower, nodeapi.Value{Text: "off"}) },
		"a new run": func(a *asks) { a.Restart(); a.Set(fake.HostPower, nodeapi.Value{Text: "off"}) },
	} {
		t.Run(name, func(t *testing.T) {
			resting(t, func(r *rig, _, b *asks) {
				change(b)
				synctest.Wait()
				if name == "a new run" {
					r.passes(1) // the question ended with no answer, and its tries are a pace apart
				}
				r.holds("a", r.a, "main on 0 ok")
			})
		})
	}
}

// What changes while a node is not asked is told by the next question, whether it was held or not.
func TestChangesWithoutEndAreReadAtThePace(t *testing.T) {
	resting(t, func(r *rig, a, _ *asks) {
		was := a.counted()
		for _, text := range []string{"1", "2", "3", "4", "5"} {
			a.Set("noise", nodeapi.Value{Text: text})
			synctest.Wait()
		}
		r.want("reads with no time gone by", a.since(was).reads, 1)
		r.passes(1)
		r.want("and a pace later", a.since(was).reads, 2)
	})
}

func TestARestingNodeIsToldWithoutAWait(t *testing.T) {
	resting(t, func(r *rig, a, _ *asks) {
		r.k.mu.Lock()
		r.k.nodes["a"].follows["i:inlet"] = true // as a site with a plant follows what that gives
		r.k.mu.Unlock()
		was := a.counted()
		r.k.Give(map[string][]Input{"a": {{Signal: "inlet", Value: 30}}}, nil)
		synctest.Wait()
		m, _ := r.a.Machine(r.Context())
		r.want("the input", m.State["i:inlet"].Text, "30.000")
		r.want("the question that was held", a.since(was).cut, 1)
	})
}

func TestARestingNodeThatLeavesOrStopsIsNotWaitedFor(t *testing.T) {
	resting(t, func(r *rig, a, b *asks) {
		r.k.Leave("a")
		synctest.Wait()
		r.want("of the one that left", []int{a.counted().open, a.counted().cut}, []int{0, 1})
		r.k.Hold()
		synctest.Wait()
		r.want("of one of a site that is held", b.counted().open, 0)
		r.k.Release(nil)
	})
}

func TestARestingNodeThatStandsStillIsLost(t *testing.T) {
	resting(t, func(r *rig, a, b *asks) {
		a.mu.Lock()
		a.hang = true
		a.mu.Unlock()
		r.passes(int(limit/every) + 2) // from when it stood still, not from when a question was over
		r.want("a", r.k.State().Enclosures["a"].State, Lost)
		b.Set(fake.HostPower, nodeapi.Value{Text: "off"})
		synctest.Wait()
		r.want("and the other is read at once", r.k.State().Enclosures["b"].State, Joined)
		m, _ := b.Machine(r.Context())
		r.want("and asked nothing more often for it", m.State[fake.HostPower].Text, "off")
		r.want("its reads", r.told()[:1], []string{"lost a"})
	})
}

// A node that takes long to answer is given less of its time to wait in, and none where there is none to spare.
func TestASlowNodeIsNotLost(t *testing.T) {
	resting(t, func(r *rig, a, _ *asks) {
		a.Delay(0, time.Second)
		a.Set("noise", nodeapi.Value{Text: "1"})
		r.passes(100)
		was := a.counted()
		r.passes(100)
		r.want("state", r.k.State().Enclosures["a"].State, Joined)
		r.want("held", a.since(was).held, 0)
	})
}

func TestHold(t *testing.T) {
	for _, c := range []struct{ rtt, want time.Duration }{
		{0, time.Second}, {300 * time.Millisecond, time.Second}, {500 * time.Millisecond, 666 * time.Millisecond},
		{time.Second, -333 * time.Millisecond},
	} {
		want2 := hold(DefaultPace.Limit/minTries, c.rtt)
		want(t, "held at "+c.rtt.String(), want2, c.want)
	}
}

// A shelf that shows nothing of an act on its feed is read for it all the same.
func TestARestingNodeIsReadForWhatTheSiteDid(t *testing.T) {
	change := func(_ *rig, s *site.Site, _, _ *fake.Config) {
		s.Feeds["own"] = site.Feed{}
		s.Enclosures["c"] = site.Enclosure{Kind: "shelf", From: []string{"own"}, Need: 1}
	}
	run(t, change, func(r *rig) {
		k := r.keeps()
		c := &asks{Node: fake.New(r.clk, fake.Config{})}
		r.join("c", c, 1)
		r.passes(20)
		was := c.counted()
		r.act(facts.Act{Feed: &facts.FeedAct{Feed: "own"}})
		synctest.Wait()
		r.want("read", c.since(was).reads, 1)
		r.want("outdated", k.kept().Facts.Outdated, []string(nil))
	})
}
