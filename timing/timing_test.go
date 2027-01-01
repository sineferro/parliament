// SPDX-License-Identifier: BSD-3-Clause

package timing_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

var epoch = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

const (
	ms = time.Millisecond
	// step is how far the base clock goes whenever nothing else can: what waits on it wakes up to a step late. At scale 0.001 it
	// is no whole nanoseconds of a node's.
	step = 100_300 * time.Nanosecond
)

// rig is a site whose base clock goes on only while every goroutine waits, so that what a run measures is the same each time.
type rig struct {
	*testing.T
	*timing.Timing
	clk   *clock.Driven
	nodes map[string]*fake.Node
	delay map[string][2]time.Duration

	mu   sync.Mutex
	told []events.Event
}

// play runs f, and fails where a goroutine or a timer outlives it.
func play(t *testing.T, scale float64, f func(*rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := &rig{T: t, clk: clock.NewDriven(epoch), nodes: map[string]*fake.Node{}, delay: map[string][2]time.Duration{}}
		r.Timing = timing.New(r.clk, time.Time{}, scale, func(e events.Event) {
			r.mu.Lock()
			defer r.mu.Unlock()
			r.told = append(r.told, e)
		})
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			for range 10_000_000 {
				synctest.Wait()
				select {
				case <-stop:
					return
				default:
					r.clk.Advance(step)
				}
			}
			panic("the test waits for what never comes")
		}()
		f(r)
		if n := r.clk.Waiters(); n != 0 {
			t.Errorf("%d timers are left", n)
		}
	})
}

func (r *rig) pass(d time.Duration) { <-r.clk.After(d) }

func (r *rig) slow(name string, before, after time.Duration) {
	r.delay[name] = [2]time.Duration{before, after}
	r.nodes[name].Delay(before, after)
}

// join starts a node whose clock is ahead of the base clock's, and has it join.
func (r *rig) join(name string, ahead time.Duration) *fake.Node {
	r.Helper()
	n := fake.New(r.clk, fake.Config{Ahead: ahead, Feed: "feed-a", Links: map[string]int{"nv0": 4}})
	r.nodes[name] = n
	r.ok(r.Join(r.Context(), name, n))
	return n
}

func (r *rig) three() {
	r.Helper()
	r.join("a", 0)
	r.join("b", 90*time.Minute)
	r.join("c", -3*time.Second)
}

func (r *rig) ok(err error) {
	r.Helper()
	if err != nil {
		r.Fatal(err)
	}
}

// clock is what the node's clock reads at this instant, and site time at it.
func (r *rig) clock(name string) (nodeapi.Clock, time.Time) {
	r.Helper()
	n := r.nodes[name]
	n.Delay(0, 0)
	defer n.Delay(r.delay[name][0], r.delay[name][1])
	for {
		// The base clock may still be on its way to the end of a step.
		at := r.clk.Now()
		c, err := n.Clock(r.Context())
		r.ok(err)
		if now := r.Now(); r.clk.Now().Equal(at) {
			return c, now
		}
	}
}

// off is how far Site is off for what the node's clock reads now, and the bound it gives for that.
func (r *rig) off(name string) (off, within time.Duration) {
	r.Helper()
	c, now := r.clock(name)
	site, within := r.Site(name, c.Now)
	return site.Sub(now).Abs(), within
}

// honest fails where a node is at another scale than the site, or Site is further off for its clock than the bound it gives.
func (r *rig) honest(names ...string) {
	r.Helper()
	for _, name := range names {
		if c, _ := r.clock(name); c.Scale != r.Scale() {
			r.Errorf("%s is at scale %v, and the site at %v", name, c.Scale, r.Scale())
		}
		if off, within := r.off(name); off > within {
			r.Errorf("%s is off by %v, and said to be within %v", name, off, within)
		}
	}
}

func (r *rig) tells(want ...events.Event) {
	r.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	got := slices.Clone(r.told)
	for i := range got {
		if got[i].At.Before(epoch) {
			r.Errorf("%+v has no instant", got[i])
		}
		got[i].At = time.Time{}
	}
	if !slices.Equal(got, want) {
		r.Errorf("told %+v, want %+v", got, want)
	}
}

func act(name string, body map[string]any) nodeapi.Act { return nodeapi.Act{Name: name, Body: body} }

func link(width int) nodeapi.Act {
	return act("machine-link", map[string]any{"component": "nv0", "width": width})
}

func setScale(f float64) nodeapi.Act { return act("clock-scale", map[string]any{"scale": f}) }

// hooked is a node to which something happens as a request reaches it.
type hooked struct {
	nodeapi.Node
	schedule func(nodeapi.Act)
	entries  func([]nodeapi.Entry)
	clock    func()
}

func (h hooked) Schedule(ctx context.Context, at time.Time, a nodeapi.Act) (nodeapi.Entry, error) {
	if h.schedule != nil {
		h.schedule(a)
	}
	return h.Node.Schedule(ctx, at, a)
}

func (h hooked) Entries(ctx context.Context) ([]nodeapi.Entry, error) {
	all, err := h.Node.Entries(ctx)
	if h.entries != nil {
		h.entries(all)
	}
	return all, err
}

func (h hooked) Clock(ctx context.Context) (nodeapi.Clock, error) {
	if h.clock != nil {
		h.clock()
	}
	return h.Node.Clock(ctx)
}

func TestClockIsTheBaseClocks(t *testing.T) {
	play(t, 1, func(r *rig) {
		if got := r.Now(); !got.Equal(epoch) {
			r.Errorf("starts at %v, want the base clock's %v", got, epoch)
		}
		start := epoch.Add(-time.Hour)
		tm := timing.New(r.clk, start, 10, nil)
		r.join("a", -time.Hour)
		r.pass(time.Second)
		var at, ten, one time.Time
		for !at.Equal(r.clk.Now()) || at.IsZero() {
			at = r.clk.Now()
			ten, one = tm.Now(), r.Now()
		}
		if got, want := ten.Sub(start), 10*at.Sub(epoch); got != want {
			r.Errorf("from its start the time went %v at scale 10, want %v", got, want)
		}
		if !one.Equal(at) {
			r.Errorf("is %v beside a node an hour behind, want %v", one, at)
		}
	})
}

func TestClockGoesOnWithoutAJump(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		r.slow("b", 3*ms, 0)
		var last time.Time
		for _, scale := range []float64{60, 0, 10, 0, 0.001, 1} {
			from := r.Scale()
			if from == 0 {
				from = site.MinScale
			}
			done := make(chan error, 1)
			go func() { done <- r.SetScale(r.Context(), scale) }()
			last = r.Now()
			for went := false; !went; {
				r.pass(step)
				select {
				case err := <-done:
					r.ok(err)
					went = true
				default:
				}
				now := r.Now()
				if d := now.Sub(last); d < 0 || d > time.Duration(max(from, scale)*float64(step))+1 {
					r.Fatalf("to scale %v the time went %v in %v", scale, d, step)
				}
				last = now
			}
			if r.Scale() != scale {
				r.Errorf("the scale is %v, want %v", r.Scale(), scale)
			}
		}
	})
}

func TestOffsetIsWithinItsBound(t *testing.T) {
	for _, c := range []struct {
		name          string
		before, after time.Duration
		scale         float64
	}{
		{"all of the trip before", 8 * ms, 0, 1},
		{"all of it after", 0, 8 * ms, 1},
		{"most of it after, at scale 60", 1 * ms, 7 * ms, 60},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, 1, func(r *rig) {
				r.join("a", 0)
				r.slow("a", c.before, c.after)
				r.ok(r.SetScale(r.Context(), 2)) // so that no reading from before the delay holds
				r.ok(r.SetScale(r.Context(), c.scale))
				r.pass(time.Second)
				r.honest("a")
				off, within := r.off("a")
				if half := time.Duration(float64(4*ms) * c.scale); within < half || within > half+half/8 {
					r.Errorf("the bound is %v, want half the round trip at the scale, %v", within, half)
				}
				if off < within/2 {
					r.Errorf("the offset is off by %v, so this proves nothing of the bound %v", off, within)
				}
			})
		})
	}
}

func TestBoundHoldsWhatIsRounded(t *testing.T) {
	for _, scale := range []float64{0.00123456, 1. / 3, 7.7} {
		play(t, scale, func(r *rig) {
			for _, name := range []string{"a", "b", "c", "d"} {
				r.pass(step)
				r.join(name, 0)
			}
			for range 50 {
				r.pass(step)
				r.honest("a", "b", "c", "d")
			}
		})
	}
}

func TestSetScaleWithoutNodes(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.ok(r.SetScale(r.Context(), 0))
		if r.Scale() != 0 {
			r.Errorf("the scale is %v once it is set to 0", r.Scale())
		}
	})
}

func TestSetScaleWaitsForWhatIsUnderWay(t *testing.T) {
	for _, c := range []struct {
		name string
		call func(*rig)
	}{
		{"acts", func(r *rig) { r.Together(r.Context(), r.Now(), down("a")) }},
		{"a check", func(r *rig) { r.Check(r.Context(), "a") }},
		{"a join", func(r *rig) { r.Join(r.Context(), "a", r.nodes["a"]) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, 1, func(r *rig) {
				r.join("a", 0)
				r.slow("a", 300*ms, 0)
				done := make(chan struct{})
				go func() { defer close(done); c.call(r) }()
				r.pass(ms)
				r.slow("a", 0, 0)
				r.ok(r.SetScale(r.Context(), 10))
				select {
				case <-done:
				default:
					r.Error("the scale changed under it")
				}
				<-done
			})
		})
	}
}

func TestOffsetIsOfTheBestReading(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := fake.New(r.clk, fake.Config{})
		r.nodes["a"] = n
		reads := 0
		r.ok(r.Join(r.Context(), "a", hooked{Node: n, clock: func() {
			reads++
			n.Delay(map[bool]time.Duration{true: ms, false: 20 * ms}[reads == 3], 0)
		}}))
		_, within := r.off("a")
		if within > ms {
			r.Errorf("the bound is %v though one reading took %v", within, ms)
		}
		r.slow("a", 30*ms, 0)
		r.ok(r.Check(r.Context(), "a"))
		if _, again := r.off("a"); again != within {
			r.Errorf("a worse reading moved the bound from %v to %v", within, again)
		}
		r.slow("a", 0, 0)
		r.ok(r.Join(r.Context(), "a", n))
		if _, again := r.off("a"); again > 2 {
			r.Errorf("a better reading left the bound at %v", again)
		}
		r.honest("a")
		r.tells()
	})
}

func TestPauseIsOneInstant(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		r.slow("a", 8*ms, 0)
		r.slow("b", 0, 8*ms)
		r.ok(r.SetScale(r.Context(), 10))
		r.ok(r.SetScale(r.Context(), 0))
		at := r.Now()
		r.pass(time.Second)
		if !r.Now().Equal(at) || r.Scale() != 0 {
			r.Errorf("the time went from %v to %v at scale %v", at, r.Now(), r.Scale())
		}
		for name := range r.nodes {
			c, _ := r.clock(name)
			if site, within := r.Site(name, c.Now); !site.Equal(at) || within != 0 {
				r.Errorf("%s stands at %v within %v, want exactly %v", name, site, within, at)
			}
		}
		r.honest("a", "b", "c")
	})
}

// A node whose clock started with the site's shows by how much more or less site time it went since.
func TestScaleChangesAtOneInstant(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		for name := range r.nodes {
			r.slow(name, 2*ms, 2*ms)
		}
		ahead := map[string]time.Duration{"b": 90 * time.Minute, "c": -3 * time.Second}
		for _, scale := range []float64{10, 0, 10, 1, site.MinScale, 60} {
			r.ok(r.SetScale(r.Context(), scale))
			r.pass(100 * ms)
			r.honest("a", "b", "c")
			for name := range r.nodes {
				// Direct calls would be 2 ms late, which is 18 ms of site time from scale 1 to 10.
				c, now := r.clock(name)
				if d := c.Now.Add(-ahead[name]).Sub(now).Abs(); d > 20*step {
					r.Errorf("after the change to %v %s went %v apart from the site", scale, name, d)
				}
			}
		}
		r.tells()
	})
}

func TestSetScaleRefused(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		r.nodes["guest"] = fake.New(r.clk, fake.Config{Guest: true})
		r.ok(r.Join(r.Context(), "guest", r.nodes["guest"]))
		err := r.SetScale(r.Context(), 10)
		var no *nodeapi.Refusal
		if !errors.As(err, &no) || err.Error() != "timing: guest: "+no.Error() {
			r.Errorf("a site with a guest: %v, want the refusal with the guest's name", err)
		}
		r.pass(time.Second)
		r.honest("a", "b", "c", "guest")
		if r.Scale() != 1 {
			r.Errorf("the scale became %v", r.Scale())
		}
		for name, n := range r.nodes {
			if all, err := n.Entries(r.Context()); err != nil || len(all) != 0 {
				r.Errorf("%s holds %+v, %v, want nothing", name, all, err)
			}
		}
		r.Leave("guest")
		r.ok(r.SetScale(r.Context(), 10))
		for _, scale := range []float64{-1, 0.0009, 60.1, nan()} {
			if err := r.SetScale(r.Context(), scale); !errors.Is(err, timing.ErrScale) || r.Scale() != 10 {
				r.Errorf("scale %v: %v, and the site is at %v", scale, err, r.Scale())
			}
		}
	})
}

func nan() float64 { var zero float64; return zero / zero }

func TestGuestJoinsAtItsOwnScaleOnly(t *testing.T) {
	play(t, 2, func(r *rig) {
		err := r.Join(r.Context(), "a", fake.New(r.clk, fake.Config{Guest: true}))
		if no := new(nodeapi.Refusal); !errors.As(err, &no) {
			r.Errorf("%v, want the refusal", err)
		}
		if err := r.Check(r.Context(), "a"); !errors.Is(err, timing.ErrNotJoined) {
			r.Errorf("and then it is checked: %v", err)
		}
	})
}

// A node that is late to change its scale keeps the offset that this gives it, and what it did before is converted by the old
// one.
func TestInstantsAcrossALateChange(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := fake.New(r.clk, fake.Config{Ahead: time.Hour})
		r.nodes["a"] = n
		var overdue nodeapi.Clock
		var then time.Time
		r.ok(r.Join(r.Context(), "a", hooked{Node: n, schedule: func(nodeapi.Act) {
			r.pass(160 * ms)
			overdue, then = r.clock("a")
			r.pass(40 * ms)
		}}))
		r.pass(time.Second)
		before, was := r.clock("a")
		r.ok(r.SetScale(r.Context(), 60))
		r.pass(time.Second)
		r.honest("a")
		for _, x := range []struct{ at, site time.Time }{{before.Now, was}, {overdue.Now, then}} {
			if site, within := r.Site("a", x.at); site.Sub(x.site).Abs() > within || within > ms {
				r.Errorf("an instant before its change is now %v within %v, and was %v", site, within, x.site)
			}
		}
		// 100 ms late, and 59 more a second.
		c, now := r.clock("a")
		if behind := now.Sub(c.Now.Add(-time.Hour)); behind < 5*time.Second || behind > 7*time.Second {
			r.Errorf("the node is %v behind, want the 5.9s that it was late by", behind)
		}
		r.tells()
	})
}

// A node that takes a request and never answers costs its patience, and no more: the others turn, and the clock moves meanwhile.
func TestNodeHangsInAChangeOfScale(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		r.join("d", 0).Delay(time.Hour, 0)
		from := r.clk.Now()
		r.ok(r.SetScale(r.Context(), 20))
		if took := r.clk.Now().Sub(from); took > 2500*ms {
			r.Errorf("it took %v", took)
		}
		r.tells(events.Event{Kind: events.Missed, Enclosure: "d", Key: "clock-scale", Value: "20"})
		r.honest("a", "b", "c")
	})
}

func TestNodeMissesAChangeOfScale(t *testing.T) {
	for _, c := range []struct {
		name string
		from float64
		miss func(n *fake.Node) hooked
	}{
		{"silent before it", 1, func(n *fake.Node) hooked { return hooked{Node: n} }},
		{"silent as it is told", 1, func(n *fake.Node) hooked {
			return hooked{Node: n, schedule: func(nodeapi.Act) { n.Silence() }}
		}},
		{"silent once it was told", 1, func(n *fake.Node) hooked {
			return hooked{Node: n, entries: func([]nodeapi.Entry) { n.Silence() }}
		}},
		{"silent in a pause", 0, func(n *fake.Node) hooked { return hooked{Node: n} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, c.from, func(r *rig) {
				r.three()
				n := fake.New(r.clk, fake.Config{Ahead: time.Minute})
				r.nodes["d"] = n
				h := c.miss(n)
				r.ok(r.Join(r.Context(), "d", h))
				r.pass(ms)
				before, was := r.clock("d")
				if h.schedule == nil && h.entries == nil {
					n.Silence()
				}
				r.ok(r.SetScale(r.Context(), 20))
				if err := r.Check(r.Context(), "d"); !errors.Is(err, nodeapi.ErrNoAnswer) {
					r.Errorf("checked while silent: %v", err)
				}
				r.pass(50 * ms)
				r.honest("a", "b", "c")
				missed := events.Event{Kind: events.Missed, Enclosure: "d", Key: "clock-scale", Value: "20"}
				r.tells(missed)

				r.ok(r.SetScale(r.Context(), 5))
				n.Answer()
				during, then := r.clock("d")
				r.ok(r.Join(r.Context(), "d", n))
				r.honest("d")
				r.pass(time.Second)
				r.honest("d")
				for _, x := range []struct{ at, site time.Time }{{before.Now, was}, {during.Now, then}} {
					if site, within := r.Site("d", x.at); site.Sub(x.site).Abs() > within {
						r.Errorf("%v is now %v within %v, and was %v", x.at, site, within, x.site)
					}
				}
				again := missed
				again.Value = "5"
				r.tells(missed, again)
			})
		})
	}
}

// A node may take the scale that it has and refuse the next one, as where its guest starts between the two.
func TestScaleRefusedAsItChanges(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("a", 0)
		n := fake.New(r.clk, fake.Config{})
		r.ok(r.Join(r.Context(), "b", refusing{n}))
		r.ok(r.SetScale(r.Context(), 10))
		r.honest("a")
		r.tells(events.Event{Kind: events.Refused, Enclosure: "b", Key: "clock-scale", Value: "10"})
	})
}

type refusing struct{ nodeapi.Node }

func (refusing) Schedule(context.Context, time.Time, nodeapi.Act) (nodeapi.Entry, error) {
	return nodeapi.Entry{}, &nodeapi.Refusal{Status: 409}
}

func TestForeignScale(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := r.join("a", time.Hour)
		r.pass(time.Second)
		before, was := r.clock("a")
		r.ok(n.Do(r.Context(), setScale(30)))
		r.pass(time.Second)
		during, then := r.clock("a")
		r.ok(r.Check(r.Context(), "a"))
		r.pass(time.Second)
		r.honest("a")
		for _, x := range []struct{ at, site time.Time }{{before.Now, was}, {during.Now, then}} {
			if site, within := r.Site("a", x.at); site.Sub(x.site).Abs() > within {
				r.Errorf("%v is now %v within %v, and was %v", x.at, site, within, x.site)
			}
		}
		if c, now := r.clock("a"); now.Sub(c.Now.Add(-time.Hour)) > -29*time.Second {
			r.Errorf("the node's clock was set back")
		}
		r.ok(r.Check(r.Context(), "a"))
		r.tells(events.Event{Kind: events.ForeignScale, Enclosure: "a", Value: "30"})
	})
}

// deaf answers no question for its clock while mute, and none for an act that it does while losing.
type deaf struct {
	nodeapi.Node
	mute, losing bool
}

func (d *deaf) Clock(ctx context.Context) (nodeapi.Clock, error) {
	if d.mute {
		return nodeapi.Clock{}, nodeapi.ErrNoAnswer
	}
	return d.Node.Clock(ctx)
}

func (d *deaf) Do(ctx context.Context, a nodeapi.Act) error {
	if err := d.Node.Do(ctx, a); err != nil || !d.losing {
		return err
	}
	return nodeapi.ErrNoAnswer
}

// A node that was put right is at the site's own scale, also where nobody heard that it was.
func TestOwnScaleIsNotForeign(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := &deaf{Node: fake.New(r.clk, fake.Config{})}
		r.ok(r.Join(r.Context(), "a", n))
		n.mute = true
		r.ok(r.SetScale(r.Context(), 5))
		n.mute, n.losing = false, true
		if err := r.Check(r.Context(), "a"); !errors.Is(err, nodeapi.ErrNoAnswer) {
			r.Errorf("Check = %v, want %v", err, nodeapi.ErrNoAnswer)
		}
		n.losing = false
		r.ok(r.Check(r.Context(), "a"))
		r.tells(events.Event{Kind: events.Missed, Enclosure: "a", Key: "clock-scale", Value: "5"})
	})
}

// A clock that is where it should not be, at the right scale, is no proof of what somebody did.
func TestClockWentOtherwise(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := r.join("a", 0)
		r.pass(time.Second)
		r.ok(n.Do(r.Context(), setScale(30)))
		r.pass(time.Second)
		during, then := r.clock("a")
		r.ok(n.Do(r.Context(), setScale(1)))
		r.ok(r.Check(r.Context(), "a"))
		r.pass(time.Second)
		r.honest("a")
		if site, within := r.Site("a", during.Now); site.Sub(then).Abs() > within {
			r.Errorf("%v is now %v within %v, and was %v", during.Now, site, within, then)
		}
		r.tells()
	})
}

func TestSetScaleAndItsContext(t *testing.T) {
	for _, c := range []struct {
		name  string
		after time.Duration // of the call, when the context ends
		err   error
		scale float64
	}{
		{"ends while the nodes are asked", 5 * ms, context.Canceled, 1},
		{"ends once the change is under way", 40 * ms, nil, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, 1, func(r *rig) {
				r.three()
				r.slow("a", ms, ms)
				ctx, cancel := context.WithCancel(r.Context())
				go func() { r.pass(c.after); cancel() }()
				if err := r.SetScale(ctx, 10); !errors.Is(err, c.err) || r.Scale() != c.scale {
					r.Errorf("%v, and the scale is %v, want %v and %v", err, r.Scale(), c.err, c.scale)
				}
				r.pass(100 * ms)
				r.honest("a", "b", "c")
				r.tells()
			})
		})
	}
}

func TestNewRun(t *testing.T) {
	for _, how := range []string{"joins", "is checked"} {
		t.Run(how, func(t *testing.T) {
			play(t, 60, func(r *rig) {
				n := r.join("a", 0)
				r.pass(time.Second)
				n.Restart()
				r.pass(time.Second)
				before, was := r.clock("a")
				r.pass(time.Second)
				r.slow("a", ms, ms)
				read := make(chan struct{})
				go func() {
					defer close(read)
					for range 100 {
						if site, _ := r.Site("a", r.Now()); site.IsZero() {
							r.Error("while the new run is taken in there is no time")
						}
						r.pass(step)
					}
				}()
				if how == "joins" {
					r.ok(r.Join(r.Context(), "a", n))
				} else {
					r.ok(r.Check(r.Context(), "a"))
				}
				<-read
				r.honest("a")
				if _, within := r.off("a"); within > 61*ms {
					r.Errorf("the bound is %v, want that of a fresh reading", within)
				}
				if site, within := r.Site("a", before.Now); site.Sub(was).Abs() > within || within > 61*ms {
					r.Errorf("what the new run did before is at %v within %v, want %v", site, within, was)
				}
				r.tells()
			})
		})
	}
}

func TestNotJoined(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("a", 0)
		r.Leave("a")
		if err := r.Check(r.Context(), "a"); !errors.Is(err, timing.ErrNotJoined) {
			r.Errorf("a check: %v", err)
		}
		if site, within := r.Site("a", epoch); !site.IsZero() || within != 0 {
			r.Errorf("an instant is %v within %v", site, within)
		}
		got := r.Together(r.Context(), r.Now(), map[string][]nodeapi.Act{"a": {link(0)}})
		if len(got) != 1 || !errors.Is(got[0].Err, timing.ErrNotJoined) || !errors.Is(got[0].Err, nodeapi.ErrNoAnswer) {
			r.Errorf("an act: %+v", got)
		}
	})
}

func TestLead(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("a", 0)
		n := r.join("b", 0)
		lead := func(what string, want time.Duration) {
			r.Helper()
			if got := r.Lead(1); got < want || got > want+want/50 {
				r.Errorf("%s the lead is %v, want %v", what, got, want)
			}
		}
		lead("at first", 100*ms)
		r.slow("b", 20*ms, 30*ms)
		r.ok(r.Check(r.Context(), "b"))
		lead("with a round trip of 50ms", 150*ms)
		if got := r.Lead(81); got < 650*ms || got > 660*ms {
			r.Errorf("for 81 acts the lead is %v, want 650ms", got)
		}
		r.ok(r.SetScale(r.Context(), 10))
		lead("at scale 10", 1500*ms)
		r.slow("b", 500*ms, 0)
		r.ok(r.Check(r.Context(), "b"))
		lead("with a round trip of 500ms", 2500*ms)
		n.Silence()
		r.Check(r.Context(), "b")
		lead("without the slow node", 1000*ms)
		r.slow("a", 60*ms, 0)
		r.ok(r.Check(r.Context(), "a"))
		lead("once another is the slowest", 1800*ms)
		r.Leave("a")
		lead("once that has left", 1000*ms)
		r.ok(r.SetScale(r.Context(), 0))
		lead("in a pause", 0)
	})
}

func TestClockIsInUTC(t *testing.T) {
	zone := time.FixedZone("", 2*3600)
	for _, start := range []time.Time{{}, epoch.Add(time.Hour).In(zone)} {
		tm := timing.New(clock.NewDriven(epoch.In(zone)), start, 1, nil)
		if now := tm.Now(); now.Location() != time.UTC {
			t.Errorf("with a start at %v it is %v", start, now)
		}
	}
}

func TestGiveBack(t *testing.T) {
	play(t, 5, func(r *rig) {
		r.ok(r.GiveBack(r.Context(), "nobody"))
		is := func(what string, want float64) {
			t.Helper()
			r.ok(r.GiveBack(r.Context(), "a"))
			if c, _ := r.clock("a"); c.Scale != want {
				t.Errorf("%s it goes at %v, want %v", what, c.Scale, want)
			}
		}
		a := fake.New(r.clk, fake.Config{})
		r.nodes["a"] = a
		its := func(scale float64) {
			t.Helper()
			r.ok(a.Do(r.Context(), nodeapi.Act{Name: "clock-scale", Body: map[string]float64{"scale": scale}}))
			r.ok(r.Join(r.Context(), "a", a))
		}
		its(3)
		a.Restart()
		its(2)
		r.Leave("a")
		r.ok(r.Join(r.Context(), "a", a)) // it is found at the site's scale, which is not its own
		is("as another run that joined twice", 2)
	})
}

func TestUntilGoesByTheScale(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.ok(r.SetScale(r.Context(), 0))
		stands := r.Now()
		at, over := stands.Add(time.Second), make(chan error, 1)
		go func() { over <- r.Until(r.Context(), at) }()
		r.pass(5 * time.Second)
		if len(over) != 0 {
			r.Error("an instant came while the site stood")
		}
		from := r.clk.Now()
		r.ok(r.SetScale(r.Context(), 10))
		r.ok(<-over)
		if now, took := r.Now(), r.clk.Now().Sub(from); now.Before(at) || took > 200*ms {
			r.Errorf("at ten times the scale %v came after %v, as it was %v", at, took, now)
		}
		r.ok(r.Until(r.Context(), stands))

		r.ok(r.SetScale(r.Context(), 0))
		ctx, cancel := context.WithCancel(r.Context())
		cancel()
		if err := r.Until(ctx, r.Now().Add(1)); !errors.Is(err, context.Canceled) {
			r.Errorf("given up it gives %v", err)
		}
	})
}

// What a high scale puts far off is near once the site has slowed down, which a slow node may hold the end of up for long.
func TestUntilByAsksAnewAsTheScaleChanges(t *testing.T) {
	play(t, 60, func(r *rig) {
		r.join("a", 0)
		r.slow("a", 200*ms, 0)
		slow := make(chan error, 1)
		go func() { slow <- r.SetScale(r.Context(), 1) }()
		for r.Scale() == 60 {
			at, from := r.Now(), r.clk.Now()
			r.ok(r.UntilBy(r.Context(), func(scale float64) time.Time {
				return at.Add(max(time.Second, time.Duration(scale*float64(100*ms))))
			}))
			if took := r.clk.Now().Sub(from); took > 110*ms {
				r.Errorf("a step took %v, and the change is over: %v", took, len(slow) > 0)
			}
		}
		r.ok(<-slow)
	})
}

func TestOtherScale(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("a", 0)
		for _, next := range []float64{0, 60} {
			was, other := r.Scale(), make(chan float64, 1)
			go func() {
				r.ok(r.OtherScale(r.Context(), was))
				other <- r.Scale()
			}()
			r.pass(time.Second)
			if len(other) > 0 {
				r.Errorf("a wait for another scale than %v is over while that holds", was)
			}
			r.ok(r.SetScale(r.Context(), next))
			if got := <-other; got == was {
				r.Errorf("it is over at %v, the scale of before", got)
			}
		}
	})
}

// A slow node holds the end of the change up long after its turn, and no instant.
func TestUntilGoesByATurnThatIsToCome(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("a", 0)
		r.slow("a", 200*ms, 0)
		at, over := r.Now().Add(time.Minute), make(chan time.Duration, 1)
		go func() {
			r.ok(r.Until(r.Context(), at))
			over <- r.Now().Sub(at)
		}()
		r.pass(ms)
		r.ok(r.SetScale(r.Context(), 60))
		if late := <-over; late > 60*2*step {
			r.Errorf("it is %v late", late)
		}
	})
}

// A node that says that it took a scale, and did not, is told of once for each scale, and as no one else's doing.
func TestScaleThatANodeDoesNotTake(t *testing.T) {
	play(t, 5, func(r *rig) {
		n := fake.New(r.clk, fake.Config{})
		r.nodes["a"] = n
		r.ok(r.Join(r.Context(), "a", idle{n}))
		r.ok(r.Check(r.Context(), "a"))
		refused := func(scale string) events.Event {
			return events.Event{Kind: events.Refused, Enclosure: "a", Key: "clock-scale", Value: scale}
		}
		r.tells(refused("5"))
		r.ok(r.SetScale(r.Context(), 10))
		r.ok(r.Check(r.Context(), "a"))
		r.tells(refused("5"), refused("10"))

		r.ok(n.Do(r.Context(), setScale(10)))
		r.ok(r.Check(r.Context(), "a"))
		r.ok(n.Do(r.Context(), setScale(3)))
		r.ok(r.Check(r.Context(), "a"))
		r.tells(refused("5"), refused("10"), events.Event{Kind: events.ForeignScale, Enclosure: "a", Value: "3"}, refused("10"))
	})
}

// idle answers that it did a change of its scale, and stays at 1.
type idle struct{ nodeapi.Node }

func (idle) Do(context.Context, nodeapi.Act) error { return nil }

func (i idle) Schedule(ctx context.Context, at time.Time, _ nodeapi.Act) (nodeapi.Entry, error) {
	return i.Node.Schedule(ctx, at, setScale(1))
}

// A join is many requests, and so is a look at a clock. Each may take its time, and all of them together are bounded.
func TestASlowNode(t *testing.T) {
	for _, c := range []struct {
		trip time.Duration
		err  error
	}{{800 * ms, nil}, {1900 * ms, nodeapi.ErrNoAnswer}} {
		play(t, 10, func(r *rig) {
			n := fake.New(r.clk, fake.Config{})
			n.Delay(c.trip, 0)
			for what, call := range map[string]func() error{
				"a join": func() error { return r.Join(r.Context(), "a", n) },
				"a look": func() error {
					b := r.join("b", 0)
					r.ok(b.Do(r.Context(), setScale(1))) // so that it takes as many requests as a join
					b.Delay(c.trip, 0)
					return r.Check(r.Context(), "b")
				},
			} {
				from := r.clk.Now()
				if err := call(); !errors.Is(err, c.err) {
					r.Errorf("with a round trip of %v %s is %v, want %v", c.trip, what, err, c.err)
				}
				if took := r.clk.Now().Sub(from); took > 10*time.Second+ms {
					r.Errorf("%s took %v", what, took)
				}
			}
		})
	}
}

// A node whose clock has been where it should be for a while is read once at a look, and five times again once it is not, or
// after no answer. A change of somebody else's is told at the first look all the same.
func TestASteadyNodeIsReadOnce(t *testing.T) {
	play(t, 1, func(r *rig) {
		read := 0
		n := &deaf{Node: fake.New(r.clk, fake.Config{})}
		r.nodes["a"] = n.Node.(*fake.Node)
		r.ok(r.Join(r.Context(), "a", hooked{Node: n, clock: func() { read++ }}))
		look := func() int {
			r.Helper()
			r.pass(time.Second)
			read = 0
			r.ok(r.Check(r.Context(), "a"))
			return read
		}
		looks := func() (all []int) {
			for range 5 {
				all = append(all, look())
			}
			return all
		}
		want := []int{5, 5, 5, 1, 1}
		if got := looks(); !slices.Equal(got, want) {
			r.Errorf("after a join the looks read %v times, want %v", got, want)
		}
		r.ok(n.Do(r.Context(), setScale(30)))
		if got := look(); got != 11 { // one, the five that find it, and five once it is put right
			r.Errorf("the look that finds another scale reads %d times", got)
		}
		r.tells(events.Event{Kind: events.ForeignScale, Enclosure: "a", Value: "30"})
		if got := looks(); !slices.Equal(got, want) {
			r.Errorf("once it was put right the looks read %v times, want %v", got, want)
		}
		n.mute = true
		if err := r.Check(r.Context(), "a"); !errors.Is(err, nodeapi.ErrNoAnswer) {
			r.Errorf("Check = %v", err)
		}
		n.mute = false
		if got := look(); got != 5 {
			r.Errorf("the look after no answer reads %d times", got)
		}
		r.ok(r.SetScale(r.Context(), 2))
		if got := look(); got != 5 {
			r.Errorf("the look after a change of the site's scale reads %d times", got)
		}
		r.honest("a")
	})
}
