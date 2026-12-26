// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// timed is a keeper over the site's real timing, in a bubble whose clock goes on by itself while everything waits.
type timed struct {
	*testing.T
	record
	tm    *timing.Timing
	k     *Keeper
	nodes map[string]*fake.Node
}

// runTimed gives test the site of demo with every node joined.
func runTimed(t *testing.T, scale float64, test func(r *timed)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		base, s := clock.Real(), demo()
		s.Kinds["shelf"] = site.Kind{Feed: "ac", Delivers: map[string]string{"out": "on"}}
		r := &timed{T: t, record: record{log: events.New(100000)}, nodes: map[string]*fake.Node{
			"a": fake.New(base, tray()), "b": fake.New(base, tray()), "shelf": fake.New(base, fake.Config{Feed: "ac"})}}
		r.nodes["shelf"].Set("out", nodeapi.Value{Text: "on"})
		r.tm = timing.New(base, epoch, scale, func(e events.Event) { r.log.Append(e) })
		r.k = New(s, facts.New(s), r.tm, r.log, base, Pace{})
		ctx, cancel := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() { defer close(over); r.k.Run(ctx) }()
		for name, n := range r.nodes {
			r.join(name, n)
		}
		time.Sleep(time.Second)
		r.events()
		test(r)
		cancel()
		<-over
	})
}

func (r *timed) join(name string, n nodeapi.Node) {
	r.Helper()
	if err := r.k.Join(r.Context(), Newcomer{Enclosure: name, API: n, Incarnation: 1}); err != nil {
		r.Fatalf("Join(%s) = %v", name, err)
	}
}

func (r *timed) act(after time.Duration, a facts.Act) time.Time {
	r.Helper()
	var at time.Time
	if after > 0 {
		at = r.tm.Now().Add(after)
	}
	w, err := r.k.Act(r.Context(), at, a)
	if err != nil {
		r.Fatalf("Act = %v", err)
	}
	return w.At
}

func (r *timed) width(name string) string {
	r.Helper()
	m, err := r.nodes[name].Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	return m.State["nv0.link-width"].Text
}

// perTick is the most site time in a nanosecond, the least that a clock goes on by.
const perTick = site.MaxScale * time.Nanosecond

// deaf is a node that is read as any other and does no act but one on its clock.
func deaf(n *fake.Node) *odd {
	return &odd{Node: n, do: func(a nodeapi.Act) (error, bool) { return nodeapi.ErrNoAnswer, a.Name != "clock-scale" }}
}

func TestSilentOverAnAct(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.nodes["a"].Silence()
		r.act(0, cable(true))
		r.nodes["a"].Answer()
		time.Sleep(time.Second)
		want(r.T, "told", r.told(), []string{"missed a nv0.link-width=0"})
		want(r.T, "widths", []string{r.width("a"), r.width("b")}, []string{"0", "0"})
		want(r.T, "differences", r.k.State().Enclosures["a"].Differs, []Difference(nil))
	})
}

// What the site does to its time is nothing to a node that left it.
func TestTheScaleOfANodeThatLeft(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.k.Leave("a")
		time.Sleep(time.Second)
		if err := r.k.SetScale(r.Context(), 10); err != nil {
			r.Fatal(err)
		}
		for name, scale := range map[string]float64{"a": 1, "b": 10} {
			if c, err := r.nodes[name].Clock(r.Context()); err != nil || c.Scale != scale {
				t.Errorf("%s goes at %v, %v; want %v", name, c.Scale, err, scale)
			}
		}
	})
}

// A join is many requests, and the limit of one does not hold for all of them.
func TestASlowNodeJoins(t *testing.T) {
	runTimed(t, 10, func(r *timed) {
		slow := fake.New(clock.Real(), tray())
		slow.Delay(400*time.Millisecond, 0)
		r.join("a", slow)
	})
}

func TestDeafNode(t *testing.T) {
	runTimed(t, 10, func(r *timed) {
		o := deaf(r.nodes["a"])
		r.join("a", o)
		r.events()
		ctx, cancel := context.WithCancel(r.Context())
		cancel()
		if _, err := r.k.Act(ctx, time.Time{}, leak(facts.LeakSmall)); err != nil {
			r.Fatal(err)
		}
		want(r.T, "told of an act whose caller gave up", r.told(), []string(nil))

		r.act(0, cable(true))
		time.Sleep(limit - time.Second)
		differs := func(long bool) []Difference {
			return []Difference{{"leak0.health", "ok", "warning", false, long}, {"nv0.link-width", "2", "0", false, long}}
		}
		want(r.T, "differences", r.k.State().Enclosures["a"].Differs, differs(false))
		time.Sleep(2 * time.Second)
		want(r.T, "differences for longer than the limit", r.k.State().Enclosures["a"].Differs, differs(true))
		want(r.T, "state", r.k.State().Enclosures["a"].State, Joined)

		// An act that is under way hides no difference that stood before it.
		go r.k.Act(r.Context(), time.Time{}, leak(facts.LeakLarge))
		synctest.Wait()
		want(r.T, "differences during an act", len(r.k.State().Enclosures["a"].Differs), 2)
		time.Sleep(time.Second)
		o.set(nil)
		time.Sleep(time.Second)
		want(r.T, "differences once it does acts", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		want(r.T, "told", r.told(), []string{"missed a nv0.link-width=0", "missed a leak0.health=critical"})

		o.set(deaf(nil).do)
		r.act(0, cable(false))
		time.Sleep(time.Second)
		want(r.T, "a new difference", r.k.State().Enclosures["a"].Differs,
			[]Difference{{"nv0.link-width", "0", "2", false, false}})
	})
}

// A node that refuses the scale for as long as it runs a guest has the site's once it does not.
func TestScaleRefusedForAWhile(t *testing.T) {
	runTimed(t, 10, func(r *timed) {
		o := &odd{Node: fake.New(clock.Real(), tray()), do: func(a nodeapi.Act) (error, bool) {
			return &nodeapi.Refusal{Status: 409}, a.Name == "clock-scale"
		}}
		r.nodes["a"] = o.Node
		r.join("a", o)
		time.Sleep(3 * checkEvery)
		want(r.T, "told", r.told(), []string{"back a =new-run", "new-run a", "refused a clock-scale="})
		r.act(0, cable(true))
		time.Sleep(time.Second)
		want(r.T, "its width without the site's time", r.width("a"), "0")
		want(r.T, "told of an act that it was not asked for", r.told(), []string(nil))
		r.act(0, cable(false))
		o.set(nil)
		time.Sleep(checkEvery + every)
		if c, err := o.Clock(r.Context()); err != nil || c.Scale != 10 {
			r.Errorf("its scale is %v, %v", c.Scale, err)
		}
		r.act(0, cable(true))
		want(r.T, "told since", r.told(), []string(nil))
	})
}

// last is the last event of a kind on a key.
func (r *timed) last(kind, enclosure, key string) events.Event {
	r.Helper()
	evs, _, _ := r.log.After(0, 100000)
	for _, e := range slices.Backward(evs) {
		if e.Kind == kind && e.Enclosure == enclosure && e.Key == key {
			return e
		}
	}
	r.Fatalf("no %s of %s %s", kind, enclosure, key)
	return events.Event{}
}

// An act that waits is done by every node at one instant whatever becomes of the scale, and at its own where that can be met.
func TestWaitingOverChangesOfScale(t *testing.T) {
	for _, c := range []struct {
		name   string
		hangs  bool // a does, while the scale changes
		scales []float64
		moved  bool // the act's instant could not be met
		told   []string
	}{
		{"raised", false, []float64{60}, true, nil},
		{"raised, and held up by a node that hangs", true, []float64{60}, true, []string{"missed a clock-scale=60"}},
		{"raised a little", false, []float64{2}, false, nil},
		{"a pause", false, []float64{0, 10}, false, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			runTimed(t, 1, func(r *timed) {
				asked := r.act(2500*time.Millisecond, cable(true)) // a node that hangs holds the change up for longer
				time.Sleep(time.Second)
				if c.hangs {
					r.nodes["a"].Delay(time.Hour, 0)
				}
				for _, scale := range c.scales {
					if err := r.k.SetScale(r.Context(), scale); err != nil {
						r.Fatal(err)
					}
					synctest.Wait()
					r.nodes["a"].Delay(0, 0)
					if scale == 0 {
						time.Sleep(10 * time.Second)
					}
				}
				time.Sleep(3 * time.Second)
				at := r.last(events.Fact, "", "path/cartridge").At
				if at.Before(asked) || at.After(asked) != c.moved {
					r.Errorf("the cable was pulled at %v, asked for %v", at, asked)
				}
				for _, name := range []string{"a", "b"} {
					if e := r.last(events.Change, name, "nv0.link-width"); e.At.Sub(at).Abs() > time.Duration(e.Within)+perTick {
						r.Errorf("%s did it at %v within %v, want %v", name, e.At, e.Within, at)
					}
				}
				want(r.T, "told", r.told(), c.told)
			})
		})
	}
}

// The scale changes beside an act and not under it: neither makes the other late.
func TestActWhileTheScaleChanges(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.nodes["a"].Delay(time.Hour, 0) // which has the change take its time
		changed := make(chan error)
		go func() { changed <- r.k.SetScale(r.Context(), 60) }()
		synctest.Wait()
		r.act(0, facts.Act{Leak: &facts.LeakAct{Place: "b", Size: facts.LeakSmall}})
		if err := <-changed; err != nil {
			r.Error(err)
		}
		want(r.T, "told", r.told(), []string{"missed a clock-scale=60"})
	})
}

// What a shelf says of itself takes all that it feeds down at one instant, as an act does.
func TestWhatFollowsFromAReadingIsOneInstant(t *testing.T) {
	runTimed(t, 60, func(r *timed) {
		out := func(text string) { r.nodes["shelf"].Set("out", nodeapi.Value{Text: text}) }
		r.nodes["b"].Delay(5*time.Millisecond, 5*time.Millisecond)
		out("off")
		time.Sleep(time.Second)
		a, b := r.last(events.Change, "a", keyPower), r.last(events.Change, "b", keyPower)
		if a.Value != ACOff || b.Value != ACOff || a.At.Sub(b.At).Abs() > time.Duration(a.Within+b.Within)+perTick {
			r.Errorf("a has %s at %v, and b %s at %v within %v", a.Value, a.At, b.Value, b.At, b.Within)
		}
		read, fell := r.last(events.Change, "shelf", "out"), r.last(events.Fact, "", "bus/bar")
		if fell.Value != "down" || !fell.At.Equal(read.At) || !a.At.After(fell.At) {
			r.Errorf("the bus went %s at %v and a dark at %v, and the shelf said so at %v", fell.Value, fell.At, a.At, read.At)
		}
		want(r.T, "told", r.told(), []string(nil))

		// The shelf is read on while a node that hangs is told.
		r.nodes["b"].Delay(time.Hour, 0)
		out("on")
		time.Sleep(3 * every)
		out("off")
		time.Sleep(2 * every)
		bar := slices.DeleteFunc(r.events(), func(e string) bool { return !strings.HasPrefix(e, "fact  bus/bar") })
		want(r.T, "the bus since", bar, []string{"fact  bus/bar=up", "fact  bus/bar=down"})
	})
}

// What changed for a node while it was lost is told once it is back, though nothing follows from that.
func TestBackAfterAnActOnIt(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		shelf := r.nodes["shelf"]
		shelf.Silence()
		time.Sleep(2 * limit)
		r.act(0, facts.Act{Feed: &facts.FeedAct{Feed: "whip"}})
		shelf.Answer()
		time.Sleep(time.Second)
		if m, err := shelf.Machine(r.Context()); err != nil || m.State[keyPower].Text != ACOff {
			r.Errorf("the shelf has %v, %v, want no AC", m.State[keyPower], err)
		}
		want(r.T, "told", r.told(), []string{"lost shelf", "back shelf"})
	})
}

func TestHangingNode(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		time.Sleep(every / 2) // between two reads, as it is not to hang in a look at its clock
		r.nodes["a"].Delay(time.Hour, 0)
		loss := nodeapi.Act{Name: "machine-ac-loss", Body: feedBody{"feed-a"}}
		if err := r.nodes["b"].Do(r.Context(), loss); err != nil {
			r.Fatal(err)
		}
		time.Sleep(3 * every)
		want(r.T, "b's link", r.width("b"), "0")
		want(r.T, "told of b", r.told(), []string{"reasserted b node.power=ac-on"})
		time.Sleep(limit + every) // for its reads alone: a look at its clock as well would take longer
		want(r.T, "told of a", r.told(), []string{"missed a nv0.link-width=0", "lost a"})
	})
}

func TestActInAPause(t *testing.T) {
	runTimed(t, 10, func(r *timed) {
		if err := r.k.SetScale(r.Context(), 0); err != nil {
			r.Fatal(err)
		}
		now := r.tm.Now()
		at := r.act(0, cable(true))
		time.Sleep(time.Second)
		for _, name := range []string{"a", "b"} {
			if e := r.last(events.Change, name, "nv0.link-width"); e.Value != "0" || !e.At.Equal(now) || !at.Equal(now) {
				r.Errorf("%s has %s at %v and the act is of %v, want 0 at %v", name, e.Value, e.At, at, now)
			}
		}
		want(r.T, "told", r.told(), []string(nil))
	})
}

// The lead is what the enclosure with the most to do takes, which has AC, a link and a detector.
func TestLeadIsOfAllThatANodeMayBeTold(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.nodes["a"].Delay(20*time.Millisecond, 20*time.Millisecond)
		time.Sleep(2 * checkEvery)
		if got, want := r.k.Lead(), r.tm.Lead(3); got != want || want == r.tm.Lead(1) {
			r.Errorf("the lead is %v, want %v and more than %v", got, want, r.tm.Lead(1))
		}
	})
}

// A fact that no node is told of may be ahead of site time as the scale falls, and holds up nothing that is asked for after that.
func TestActAfterTheScaleFell(t *testing.T) {
	runTimed(t, 60, func(r *timed) {
		r.act(0, facts.Act{Leak: &facts.LeakAct{Place: "r1", Size: facts.LeakSmall}})
		if err := r.k.SetScale(r.Context(), site.MinScale); err != nil {
			r.Fatal(err)
		}
		soonest := r.tm.Now().Add(r.k.Lead())
		if at := r.act(0, leak(facts.LeakSmall)); at.After(soonest) {
			r.Errorf("the act is of %v, want %v", at, soonest)
		}
	})
}

func TestOppositeActsOfOneInstant(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.join("a", &odd{Node: r.nodes["a"], do: func(a nodeapi.Act) (error, bool) {
			if b, ok := a.Body.(linkBody); ok && b.Width == 0 {
				time.Sleep(5 * time.Millisecond)
			}
			return nil, false
		}})
		if err := r.k.SetScale(r.Context(), 0); err != nil {
			r.Fatal(err)
		}
		r.events()
		go r.k.Act(r.Context(), time.Time{}, cable(true))
		synctest.Wait()
		r.act(0, cable(false))
		time.Sleep(time.Second)
		want(r.T, "width", r.width("a"), "2")
		want(r.T, "told", r.told(), []string(nil))
	})
}

func TestActGivesUpWithItsCaller(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.nodes["a"].Silence()
		over := make(chan struct{})
		go func() { defer close(over); r.k.SetScale(r.Context(), 10) }()
		synctest.Wait()
		ctx, cancel := context.WithCancel(r.Context())
		cancel()
		if _, err := r.k.Act(ctx, time.Time{}, cable(true)); !errors.Is(err, context.Canceled) {
			r.Errorf("Act = %v", err)
		}
		want(r.T, "the path is out", r.k.State().Facts.Paths["cartridge"].Out, false)
		r.nodes["a"].Answer()
		<-over
	})
}

// Each act is saved before the nodes are told of it, after a save that may be under way. That takes as long at any scale.
func TestASlowSaveMakesNoActLate(t *testing.T) {
	for _, scale := range []float64{0, 1, site.MaxScale} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			runTimed(t, scale, func(r *timed) {
				r.k.Keep(func(Kept) error { time.Sleep(300 * time.Millisecond); return nil })
				r.act(0, leak(facts.LeakSmall))
				time.Sleep(time.Second)
				after := time.Duration(3 * scale * float64(time.Second))
				r.act(after, leak(facts.LeakLarge))
				time.Sleep(5 * time.Second)
				want(r.T, "told", r.told(), []string(nil))
				want(r.T, "the leak", r.k.State().Facts.Leaks["a"], facts.LeakLarge)
			})
		})
	}
}

// What saves add to the lead has a bound, and is over once the last few of them were fast.
func TestTheLeadOfASlowSave(t *testing.T) {
	runTimed(t, 2, func(r *timed) {
		var takes atomic.Int64
		takes.Store(int64(100 * time.Millisecond))
		out := false
		acts := func(n int) {
			for range n {
				out = !out // as one that changes nothing is not saved
				r.act(0, cable(out))
			}
			time.Sleep(time.Second)
		}
		fast := r.k.Lead()
		r.k.Keep(func(Kept) error { time.Sleep(time.Duration(takes.Load())); return nil })
		want(r.T, "the lead", r.k.Lead(), fast+400*time.Millisecond)
		takes.Store(int64(time.Minute))
		acts(1)
		want(r.T, "the lead after a save of a minute", r.k.Lead(), fast+2*maxSaving)
		takes.Store(0)
		acts(1)
		want(r.T, "the lead after one more", r.k.Lead(), fast+2*maxSaving)
		acts(lastSaves)
		want(r.T, "the lead after a few", r.k.Lead(), fast)
	})
}

// The nodes are read while the scale changes, which one that is slow draws out.
func TestReadWhileTheScaleChanges(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		r.nodes["b"].Delay(1500*time.Millisecond, 0)
		time.Sleep(10 * time.Second)
		over := make(chan struct{})
		go func() { defer close(over); r.k.SetScale(r.Context(), 2) }()
		time.Sleep(3 * time.Second) // in which each node's clock was due for a look
		r.nodes["shelf"].Set("out", nodeapi.Value{Text: "off"})
		r.nodes["a"].Silence()
		time.Sleep(time.Second)
		if r.k.State().Facts.Buses["bar"].Up {
			t.Error("a second after its shelf stopped delivering the bus is up")
		}
		time.Sleep(5 * time.Second)
		if is := r.k.State().Enclosures["a"].State; is != Lost {
			t.Errorf("a node that has not answered for 6 s is %s", is)
		}
		select {
		case <-over:
			t.Error("the change was over by then")
		default:
		}
		r.nodes["b"].Delay(0, 0)
		<-over
	})
}

// An act that waits is in time after the lead has shrunk, though the one before it is held up by a node that hangs.
func TestActAfterTheLeadShrank(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		saves := func(all ...time.Duration) {
			r.k.mu.Lock()
			defer r.k.mu.Unlock()
			r.k.saves = all
		}
		r.nodes["a"].Delay(time.Hour, 0)
		r.act(900*time.Millisecond, facts.Act{Leak: &facts.LeakAct{Place: "b", Size: facts.LeakSmall}})
		saves(150 * time.Millisecond)
		over := make(chan struct{})
		go func() { defer close(over); r.act(0, cable(true)) }()
		time.Sleep(time.Millisecond)
		saves()
		time.Sleep(4 * time.Second) // until the hanging node is given up, and an act that it held up is told of
		for _, e := range r.told() {
			if strings.HasPrefix(e, events.Late) {
				t.Errorf("it was %s", e)
			}
		}
		r.nodes["a"].Delay(0, 0)
		<-over
	})
}
