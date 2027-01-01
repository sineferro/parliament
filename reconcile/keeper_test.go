// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

var epoch = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

const (
	every  = 100 * time.Millisecond
	limit  = 5 * time.Second
	within = 3 * time.Millisecond
	held   = time.Second // how long a question is held at a node at rest
)

// demo is two trays on a bus that a shelf feeds, with one cable between them.
func demo() *site.Site {
	return &site.Site{
		Scale:  1,
		Places: map[string]site.Place{"r1": {Kind: "rack"}},
		Kinds: map[string]site.Kind{
			"tray":  {Feed: "feed-a", Powered: site.States{{fake.HostPower: "on"}}, Load: "load", Leaks: []string{"leak0"}},
			"shelf": {},
		},
		Feeds: map[string]site.Feed{"whip": {}},
		Buses: map[string]site.Bus{"bar": {From: []string{"shelf"}, Need: 1}},
		Enclosures: map[string]site.Enclosure{
			"shelf": {Kind: "shelf", From: []string{"whip"}, Need: 1},
			"a":     {Kind: "tray", From: []string{"bar"}, Need: 1},
			"b":     {Kind: "tray", From: []string{"bar"}, Need: 1},
		},
		Links: []site.Link{{A: site.End{Enclosure: "a", Component: "nv0", Width: 2},
			B: site.End{Enclosure: "b", Component: "nv0", Width: 2}, Path: "cartridge"}},
	}
}

func tray() fake.Config {
	return fake.Config{Feed: "feed-a", Links: map[string]int{"nv0": 2}, Detectors: []string{"leak0"}, Load: "load"}
}

// asked is one call of Together.
type asked struct {
	now, at time.Time
	acts    map[string][]nodeapi.Act
}

// direct is a Timing whose nodes have the site's time, at scale 1. It does acts and changes of scale at once, unless gate is set,
// which holds them up until it is closed, or the context of the acts ends.
type direct struct {
	clk  *clock.Driven
	late time.Duration
	deny bool // a node refuses the site's scale

	mu             sync.Mutex
	lead, perAct   time.Duration // Lead's for no act, and what each adds
	scale          float64
	from, baseFrom time.Time // the site's time and the base's when the scale was last set
	gate           chan struct{}
	asked          []asked
	joins, checks  []string
	nodes          map[string]nodeapi.Node
}

func (d *direct) Join(ctx context.Context, enclosure string, n nodeapi.Node) error {
	if _, err := n.Clock(ctx); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.joins = append(d.joins, enclosure)
	d.nodes[enclosure] = n
	if d.deny {
		return &nodeapi.Refusal{Status: 409}
	}
	return nil
}

func (d *direct) Found() map[string]timing.Found { return map[string]timing.Found{} }

func (d *direct) Check(_ context.Context, enclosure string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.checks = append(d.checks, enclosure)
	return nil
}

func (d *direct) Leave(enclosure string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.nodes, enclosure)
}

func (d *direct) Now() time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.now()
}

func (d *direct) now() time.Time {
	return d.from.Add(time.Duration(float64(d.clk.Now().Sub(d.baseFrom)) * d.scale))
}

func (d *direct) SetScale(_ context.Context, scale float64) error {
	d.mu.Lock()
	gate := d.gate
	d.mu.Unlock()
	if gate != nil {
		<-gate
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.from, d.baseFrom, d.scale = d.now(), d.clk.Now(), scale
	return nil
}

func (d *direct) Lead(acts int) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lead + time.Duration(acts)*d.perAct
}

// Until returns once the clock was moved on to it.
func (d *direct) Until(ctx context.Context, at time.Time) error {
	d.mu.Lock()
	wait := at.Sub(d.now())
	d.mu.Unlock()
	select {
	case <-d.clk.After(wait):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (d *direct) setLead(lead time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lead = lead
}

func (d *direct) Scale() float64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.scale
}

func (d *direct) Site(_ string, at time.Time) (time.Time, time.Duration) {
	if d.deny {
		return time.Time{}, 0
	}
	return at, within
}

func (d *direct) Together(ctx context.Context, at time.Time, acts map[string][]nodeapi.Act) []timing.Result {
	d.mu.Lock()
	d.asked = append(d.asked, asked{d.clk.Now(), at, acts})
	nodes, gate := maps.Clone(d.nodes), d.gate
	d.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
		}
	}
	var out []timing.Result
	for _, enclosure := range slices.Sorted(maps.Keys(acts)) {
		for _, a := range acts[enclosure] {
			err := timing.ErrNotJoined // as it left meanwhile
			if n := nodes[enclosure]; n != nil {
				err = n.Do(ctx, a)
			}
			out = append(out, timing.Result{Enclosure: enclosure, Act: a, At: at.Add(d.late), Late: d.late, Err: err})
		}
	}
	return out
}

// calls is asked while Together may be called.
func (d *direct) calls() []asked {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.asked)
}

// jumpy is a clock that may read ahead of what its timers go by.
type jumpy struct {
	*clock.Driven
	ahead atomic.Int64
}

func (j *jumpy) Now() time.Time { return j.Driven.Now().Add(time.Duration(j.ahead.Load())) }

type rig struct {
	*testing.T
	base   *jumpy
	clk    *clock.Driven
	timing *direct
	record
	k    *Keeper
	a, b *fake.Node
	wrap func(*fake.Node) nodeapi.Node // what "a" joins as, where not as it is

	below bool // it is a part of a site
}

// record is what a site told of.
type record struct {
	log  *events.Log
	seen uint64
}

// run gives test a site with every node joined and all that follows from that over, in a bubble that fails if a goroutine
// outlives Run.
func run(t *testing.T, change func(r *rig, s *site.Site, a, b *fake.Config), test func(r *rig)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		clk := clock.NewDriven(epoch)
		timing := &direct{clk: clk, scale: 1, from: epoch, baseFrom: epoch, nodes: map[string]nodeapi.Node{}}
		r := &rig{T: t, clk: clk, base: &jumpy{Driven: clk}, timing: timing, record: record{log: events.New(100000)}}
		s, a, b := demo(), tray(), tray()
		if change != nil {
			change(r, s, &a, &b)
		}
		r.a, r.b = fake.New(clk, a), fake.New(clk, b)
		r.k = New(s, facts.New(s), r.timing, r.log, r.base, Pace{})
		if r.below {
			r.k.Below(nil)
		}
		ctx, cancel := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() { defer close(over); r.k.Run(ctx) }()
		r.join("shelf", fake.New(clk, fake.Config{Feed: "ac", Inputs: []string{"out.load"}, Links: map[string]int{"p0": 2}}), 1)
		var first nodeapi.Node = r.a
		if r.wrap != nil {
			first = r.wrap(r.a)
		}
		r.join("a", first, 1)
		r.join("b", r.b, 1)
		r.passes(3)
		r.events()
		test(r)
		r.passes(restedPasses) // and whatever the test did, nothing is left out
		cancel()
		<-over
	})
}

func (r *rig) join(enclosure string, n nodeapi.Node, incarnation int) {
	r.Helper()
	if err := r.k.Join(r.Context(), Newcomer{Enclosure: enclosure, API: n, Incarnation: incarnation}); err != nil {
		r.Fatalf("Join(%s) = %v", enclosure, err)
	}
}

// passes lets every node be read n times, and all that follows happen.
// A node that is slow to be told, or that did not answer, is told by a later read. By restedPasses every other has been.
const restedPasses = 3

func (r *rig) passes(n int) {
	r.Helper()
	synctest.Wait()
	for range n {
		r.clk.Advance(every)
		synctest.Wait()
	}
	if left := r.k.leftOut(); n >= restedPasses && left != nil {
		r.Errorf("after %d passes nothing would tell %q", n, left)
	}
}

// events is what the log got since the last call, each as kind enclosure key=value.
func (r *record) events() []string {
	is := r.log.After(r.seen, 100000)
	evs, next := is.Events, is.Next
	r.seen = next
	var out []string
	for _, e := range evs {
		out = append(out, strings.TrimSuffix(fmt.Sprintf("%s %s %s=%s", e.Kind, e.Enclosure, e.Key, e.Value), " ="))
	}
	return out
}

// told is events without the facts and the changes.
func (r *record) told() []string {
	var out []string
	for _, e := range r.events() {
		if !strings.HasPrefix(e, events.Fact) && !strings.HasPrefix(e, events.Change) {
			out = append(out, e)
		}
	}
	return out
}

func (r *rig) want(what string, got, wanted any) {
	r.Helper()
	want(r.T, what, got, wanted)
}

func want(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", what, got, want)
	}
}

// Another site that has the same node would have the two change it back without end.
func TestANodeThatSomebodyElseHasToo(t *testing.T) {
	run(t, nil, func(r *rig) {
		other := func() { r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 0}) }
		repairs := func(passes int) (n int, others []string) {
			for range passes {
				other()
				r.passes(1)
			}
			for _, e := range r.told() {
				if e == "reasserted a nv0.link-width=2" {
					n++
				} else {
					others = append(others, e)
				}
			}
			return n, others
		}
		for range contestedRepairs {
			other()
			r.passes(2) // or the node may be told only once the time is past
			// Only the time moves: a clock that is driven this far runs out the limits of what is asked meanwhile.
			r.base.ahead.Add(int64(contestedWithin + every))
		}
		if n, others := repairs(0); n != contestedRepairs || others != nil {
			r.Errorf("now and then it was put right %d times, with %q", n, others)
		}
		n, others := repairs(contestedRepairs)
		if n != contestedRepairs || !slices.Equal(others, []string{"contested a nv0.link-width="}) {
			r.Errorf("often it was put right %d times, with %q", n, others)
		}
		if n, others := repairs(30); n != 3 || others != nil {
			r.Errorf("in the 3 s after that it was put right %d times, with %q", n, others)
		}
		doubts := func() []string { d, _ := r.log.Doubts(); return d }
		r.want("the doubts", doubts(), []string{"contested"})

		r.passes(int(contestedPause / every))
		r.k.Hold()
		r.restore(Saved{})
		r.want("how many doubts there are after a restore", len(doubts()), 0)
		repairs(contestedRepairs)
		r.want("the doubts as it goes on", doubts(), []string{"contested"})

		r.a.Restart()
		r.passes(3)
		if _, others := repairs(contestedRepairs); !slices.Contains(others, "contested a nv0.link-width=") {
			r.Errorf("in the node's next run it told %q", others)
		}
	})
}

func (r *rig) act(a facts.Act) {
	r.Helper()
	if _, err := r.k.Act(r.Context(), time.Time{}, a); err != nil {
		r.Fatalf("Act = %v", err)
	}
}

func (r *rig) setScale(scale float64) {
	r.Helper()
	if err := r.k.SetScale(r.Context(), scale); err != nil {
		r.Fatal(err)
	}
}

func (r *rig) do(n nodeapi.Node, name string, body map[string]any) {
	r.Helper()
	if err := n.Do(r.Context(), nodeapi.Act{Name: name, Body: body}); err != nil {
		r.Fatalf("%s = %v", name, err)
	}
}

// holds checks a node's power, its computer's, the width of its link and the health of its detector.
func (r *rig) holds(name string, n nodeapi.Node, want string) {
	r.Helper()
	m, err := n.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	var got []string
	for _, key := range []string{fake.NodePower, fake.HostPower, "nv0.link-width", "leak0.health"} {
		got = append(got, m.State[key].Text)
	}
	if g := strings.Join(got, " "); g != want {
		r.Errorf("%s holds %q, want %q", name, g, want)
	}
}

func bus(broken bool) facts.Act { return facts.Act{Bus: &facts.BusAct{Bus: "bar", Broken: broken}} }
func cable(out bool) facts.Act {
	return facts.Act{Path: &facts.PathAct{Path: "cartridge", Out: out}}
}
func position(out bool) facts.Act {
	return facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: "a", Out: out}}
}
func leak(size string) facts.Act { return facts.Act{Leak: &facts.LeakAct{Place: "a", Size: size}} }

const (
	well = "main on 2 ok"
	dark = "ac-off off 0 ok"
)

func TestJoin(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.holds("a", r.a, well)
		r.holds("b", r.b, well)
		s := r.k.State().Enclosures["a"]
		status, _ := r.a.Status(r.Context())
		r.want("acts for nodes that are as they should be", len(r.timing.asked), 0)
		r.want("a's state", s, Enclosure{State: Joined, Incarnation: 1, Seed: status.Seed, LastRead: epoch.Add(every),
			Powered: true})
		r.join("a", r.a, 2)
		r.want("events of a node that is as it should be", r.events(), []string(nil))
		if err := r.k.Join(r.Context(), Newcomer{Enclosure: "c", API: r.a, Incarnation: 1}); !errors.Is(err, ErrUnknown) {
			r.Errorf("Join of an enclosure that is not there = %v", err)
		}
	})
}

func TestStartLeavesLinksAlone(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.k.Leave("a")
		r.k.Leave("b")
		r.passes(1)
		a, b := fake.New(r.clk, tray()), fake.New(r.clk, tray())
		b.Silence()
		joined := make(chan error, 1)
		go func() {
			joined <- r.k.Join(r.Context(), Newcomer{Enclosure: "a", API: a, Incarnation: 2},
				Newcomer{Enclosure: "b", API: b, Incarnation: 2})
		}()
		r.passes(3)
		r.holds("a", a, well)
		r.want("told", r.told(), []string{"back a =new-run", "new-run a"})
		r.want("Await of one that was read", r.k.Await(r.Context(), "a"), error(nil))
		awaited := make(chan error, 1)
		go func() { awaited <- r.k.Await(r.Context(), "b") }()
		synctest.Wait()
		r.want("those that waited for b before it was read or lost", len(awaited), 0)
		select {
		case err := <-joined:
			r.Errorf("Join = %v before b was read or lost", err)
		default:
		}
		r.passes(60) // b is given up
		if err := <-joined; !errors.Is(err, ErrLost) {
			r.Errorf("Join of one that is silent = %v", err)
		}
		if err := <-awaited; !errors.Is(err, ErrLost) {
			r.Errorf("Await of one that is silent = %v", err)
		}
		if err := r.k.Await(r.Context(), "b"); !errors.Is(err, ErrLost) {
			r.Errorf("Await of one that is lost = %v", err)
		}
		r.holds("a", a, "main on 0 ok")
	})
}

func TestClocksAreChecked(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.timing.checks = nil
		r.passes(int(2 * checkEvery / every))
		slices.Sort(r.timing.checks)
		r.want("checked in 2 s", r.timing.checks, []string{"a", "a", "b", "b", "shelf", "shelf"})
	})
}

func TestActsReachEveryNodeAtOnce(t *testing.T) {
	loss := nodeapi.Act{Name: "machine-ac-loss", Body: feedBody{"feed-a"}}
	link := func(w int) nodeapi.Act { return linksAct(linkBody{"nv0", w}) }
	for _, c := range []struct {
		name   string
		act    facts.Act
		acts   map[string][]nodeapi.Act
		a, b   string
		events []string
	}{
		{"a bus lost", bus(true), map[string][]nodeapi.Act{"a": {loss, link(0)}, "b": {loss, link(0)}}, dark, dark,
			[]string{
				"fact  bus-broken/bar=true", "fact  bus/bar=down", "fact a ac=off", "fact b ac=off", "fact  link/a/nv0=down",
				"change a node.power=ac-off", "change a host.power=off", "change a load=50", "change a nv0.link-width=0",
				"change b node.power=ac-off", "change b host.power=off", "change b load=50", "change b nv0.link-width=0"}},
		{"a path pulled", cable(true), map[string][]nodeapi.Act{"a": {link(0)}, "b": {link(0)}}, "main on 0 ok", "main on 0 ok",
			[]string{"fact  path/cartridge=out", "fact  link/a/nv0=down",
				"change a nv0.link-width=0", "change b nv0.link-width=0"}},
		{"a leak", leak(facts.LeakLarge), map[string][]nodeapi.Act{"a": {{Name: "machine-condition",
			Body: conditionBody{"leak0", "critical"}}}}, "main on 2 critical", well,
			[]string{"fact a leak=large", "change a leak0.health=critical"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				r.act(c.act)
				r.want("Together", r.timing.asked, []asked{{r.clk.Now(), r.clk.Now(), c.acts}})
				r.passes(3)
				r.holds("a", r.a, c.a)
				r.holds("b", r.b, c.b)
				got := r.events()
				// The nodes are read at once, so theirs may come in either order.
				slices.SortStableFunc(got[min(len(got), len(c.events)-changes(c.events)):], func(a, b string) int {
					return strings.Compare(a[:len("change a")], b[:len("change a")])
				})
				r.want("events", got, c.events)
			})
		})
	}
}

func linksAct(links ...any) nodeapi.Act {
	return nodeapi.Act{Name: nodeapi.MachineLinks, Body: map[string]any{"links": links}}
}

func changes(evs []string) (n int) {
	for _, e := range evs {
		if strings.HasPrefix(e, events.Change) {
			n++
		}
	}
	return n
}

func TestRepairs(t *testing.T) {
	restore := func(r *rig) { r.do(r.a, "machine-ac-restore", map[string]any{"feed": "feed-a"}) }
	for _, c := range []struct {
		name string
		act  facts.Act
		then func(r *rig)
		a    string
		told []string
	}{
		{"a node started anew under a dead bus", bus(true), func(r *rig) { r.a.Restart() }, dark,
			[]string{"back a =new-run", "new-run a"}},
		{"somebody else's restore under a dead bus", bus(true), restore, dark, []string{"reasserted a node.power=ac-off"}},
		{"a new life with the state kept", bus(true), func(r *rig) { r.a.NewLife() }, dark,
			[]string{"back a =new-life", "node-failed a new-life="}},
		{"a new life and a lost act", leak(facts.LeakSmall), func(r *rig) {
			r.k.Hold() // or the change may be read before the life ends
			r.do(r.a, "machine-condition", map[string]any{"component": "leak0", "health": "ok"})
			r.a.NewLife()
			r.k.Release(nil)
		}, "main on 2 warning", []string{"back a =new-life", "node-failed a new-life="}},
		{"changes that were lost", cable(true), func(r *rig) {
			r.k.Hold() // or the change may be read before it is lost
			r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 2})
			r.a.DropChanges()
			r.k.Release(nil)
		}, "main on 0 ok", []string{"gap a", "reasserted a nv0.link-width=0"}},
		{"a value that cannot be read", cable(true), func(r *rig) {
			r.a.Set("nv0.link-width", nodeapi.Value{Validity: "unavailable"})
		}, "main on  ok", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				r.act(c.act)
				r.passes(2)
				r.events()
				c.then(r)
				r.passes(1)
				r.holds("a", r.a, c.a)
				r.passes(5)
				r.want("told", r.told(), c.told)
			})
		})
	}
}

func TestOlderStateRestored(t *testing.T) {
	run(t, nil, func(r *rig) {
		old, _ := r.a.Snapshot(r.Context())
		r.act(bus(true))
		r.act(leak(facts.LeakSmall))
		r.passes(2)
		r.events()
		if err := r.a.Restore(r.Context(), old); err != nil {
			t.Fatal(err)
		}
		r.passes(3)
		r.holds("a", r.a, "ac-off off 0 warning")
		r.want("told, AC first", r.told(),
			[]string{"reasserted a node.power=ac-off", "reasserted a leak0.health=warning", "reasserted a nv0.link-width=0"})
		r.want("differences", r.k.State().Enclosures["a"].Differs, []Difference(nil))
	})
}

func TestLinkFollowsPowerOfBothEnds(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.act(bus(true))
		r.passes(1)
		r.act(bus(false))
		r.passes(2)
		r.holds("a", r.a, "standby off 0 ok")
		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		r.passes(2)
		r.holds("a", r.a, "main on 0 ok")
		r.events()

		r.clk.Advance(every / 4)
		pressed := r.clk.Now()
		r.do(r.b, "machine-button", map[string]any{"computer": "host"})
		seq := r.seen
		r.passes(1)
		r.holds("a", r.a, "main on 2 ok")
		r.holds("b", r.b, "main on 2 ok")
		evs := r.log.After(seq, 100).Events
		m, _ := r.b.Machine(r.Context())
		if len(evs) < 4 {
			r.Fatalf("events: %v", evs)
		}
		source := events.Source{Incarnation: 1, Seq: m.Seq - 2} // before the load and the link
		r.want("the change", evs[1], events.Event{Seq: seq + 2, At: pressed, Within: duration.Of(within),
			Kind: events.Change, Enclosure: "b", Source: source, Key: fake.HostPower, Value: "on"})
		r.want("the link", evs[3], events.Event{Seq: seq + 4, At: pressed, Within: duration.Of(within), Kind: events.Fact,
			Key: "link/a/nv0", Value: "up"})
		r.passes(3)
		r.want("told", r.told(), []string(nil))
	})
}

// A link comes up as the later of its ends does, whichever is read first.
func TestLinkIsDatedByItsLaterEnd(t *testing.T) {
	ofItsOwn := func(_ *rig, s *site.Site, _, _ *fake.Config) {
		tray := s.Kinds["tray"]
		tray.Ready, tray.Powered = map[string]site.States{"nv0": tray.Powered}, nil
		s.Kinds["tray"] = tray
	}
	for _, c := range []struct {
		name, later string
		change      func(*rig, *site.Site, *fake.Config, *fake.Config)
	}{
		{"a", "a", nil}, {"b", "b", nil}, {"a, with states of its own", "a", ofItsOwn},
		{"b, with states of its own", "b", ofItsOwn},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, c.change, func(r *rig) {
				r.act(bus(true))
				r.passes(1)
				r.act(bus(false))
				r.passes(2)
				r.events()
				seq := r.seen
				first, last := r.a, r.b
				if c.later == "a" {
					first, last = r.b, r.a
				}
				r.do(first, "machine-button", map[string]any{"computer": "host"})
				r.clk.Advance(every / 4)
				at := r.clk.Now()
				r.do(last, "machine-button", map[string]any{"computer": "host"})
				first.Delay(every/2, 0)
				r.passes(4)
				evs := r.log.After(seq, 1000).Events
				up := slices.IndexFunc(evs, func(e events.Event) bool { return e.Key == "link/a/nv0" && e.Value == "up" })
				if up < 0 || !evs[up].At.Equal(at) || evs[up].Within != duration.Of(within) {
					r.Errorf("%v, want the link up at %v", evs, at)
				}
			})
		})
	}
}

// An act changes a fact ahead of its instant, and a reading of before that may change it again. That is of no earlier instant.
func TestAFactIsNeverOfBeforeItsLastChange(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.act(cable(true))
		r.passes(2)
		seq := r.seen
		r.timing.setLead(every / 2)
		at := r.clk.Now().Add(every / 2)
		r.act(cable(false))
		r.do(r.b, "machine-button", map[string]any{"computer": "host"})
		r.passes(3)
		evs := r.log.After(seq, 1000).Events
		var got []instant
		for _, e := range evs {
			if e.Kind == events.Fact && e.Key == "link/a/nv0" {
				got = append(got, instant{e.At, e.Within.Duration})
			}
		}
		if len(got) < 2 || got[len(got)-2] != (instant{at: at}) || got[len(got)-1] != got[len(got)-2] {
			r.Errorf("the link changed at %v, want it up and down at %v", got, at)
		}
	})
}

// AC comes back as the later of the shelves that it needs does, whichever is read first.
func TestACIsDatedByTheLaterShelf(t *testing.T) {
	run(t, func(_ *rig, s *site.Site, _, _ *fake.Config) {
		s.Kinds["shelf"] = site.Kind{Delivers: site.States{{"out": "on"}}}
		s.Enclosures["shelf-2"] = s.Enclosures["shelf"]
		s.Buses["bar"] = site.Bus{From: []string{"shelf", "shelf-2"}, Need: 2}
	}, func(r *rig) {
		first, last := fake.New(r.clk, fake.Config{}), fake.New(r.clk, fake.Config{})
		r.join("shelf", first, 2)
		r.join("shelf-2", last, 1)
		r.passes(2)
		seq := r.seen
		first.Delay(every/2, 0) // what it says of now comes after what the other says of later
		first.Set("out", nodeapi.Value{Text: "on"})
		r.clk.Advance(every / 4)
		at := r.clk.Now()
		last.Set("out", nodeapi.Value{Text: "on"})
		r.passes(4)
		evs := r.log.After(seq, 1000).Events
		on := slices.IndexFunc(evs, func(e events.Event) bool { return e.Key == facts.KeyAC && e.Value == "on" })
		if on < 0 || !evs[on].At.Equal(at) || evs[on].Within != duration.Of(within) {
			r.Errorf("%v, want AC on at %v", evs, at)
		}
	})
}

func TestRefusedOnce(t *testing.T) {
	run(t, func(_ *rig, _ *site.Site, _, b *fake.Config) { b.Links = nil }, func(r *rig) {
		r.passes(5)
		r.want("told after the first", r.told(), []string(nil))
		r.want("differences", r.k.State().Enclosures["b"].Differs, []Difference{{"nv0.link-width", "", "2", true, false}})
		for _, c := range []struct {
			name string
			then func()
			told []string
		}{
			{"another want by what a node reads", func() { r.a.Set(fake.HostPower, nodeapi.Value{Text: "off"}) },
				[]string{"refused b nv0.link-width=0"}},
			{"the first want again", func() { r.a.Set(fake.HostPower, nodeapi.Value{Text: "on"}) },
				[]string{"refused b nv0.link-width=2"}},
			{"another want", func() { r.act(cable(true)) }, []string{"refused b nv0.link-width=0"}},
			{"somebody else's change of the key", func() { r.b.Set("nv0.link-width", nodeapi.Value{Text: "1"}) }, nil},
			{"another life", r.b.NewLife, []string{"back b =new-life", "node-failed b new-life=",
				"refused b nv0.link-width=0"}},
			{"another run", r.b.Restart, []string{"back b =new-run", "new-run b", "refused b nv0.link-width=0"}},
			{"lost changes", func() {
				r.b.Set("x", nodeapi.Value{Text: "1"})
				r.b.Set("x", nodeapi.Value{Text: "2"})
				r.b.DropChanges()
			}, []string{"gap b"}},
		} {
			c.then()
			r.passes(5)
			r.want(c.name, r.told(), c.told)
		}
	})
}

// odd is a node that goes wrong in its own ways.
type odd struct {
	*fake.Node
	machine func()                             // comes before Machine
	changes func(after uint64) nodeapi.Changes // in place of the node's

	mu   sync.Mutex
	do   func(a nodeapi.Act) (error, bool) // what an act answers, and whether the node is kept from doing it
	acts int
}

func (o *odd) Do(ctx context.Context, a nodeapi.Act) error {
	o.mu.Lock()
	o.acts++
	o.mu.Unlock()
	if err, kept := o.kept(a); kept {
		return err
	}
	return o.Node.Do(ctx, a)
}

func (o *odd) Schedule(ctx context.Context, at time.Time, a nodeapi.Act) (nodeapi.Entry, error) {
	if err, kept := o.kept(a); kept {
		return nodeapi.Entry{}, err
	}
	return o.Node.Schedule(ctx, at, a)
}

func (o *odd) kept(a nodeapi.Act) (error, bool) {
	o.mu.Lock()
	do := o.do
	o.mu.Unlock()
	if do == nil {
		return nil, false
	}
	return do(a)
}

func (o *odd) Machine(ctx context.Context) (nodeapi.Machine, error) {
	if o.machine != nil {
		o.machine()
	}
	return o.Node.Machine(ctx)
}

func (o *odd) Changes(ctx context.Context, after uint64) (nodeapi.Changes, error) {
	if o.changes != nil {
		return o.changes(after), nil
	}
	return o.Node.Changes(ctx, after)
}

func (o *odd) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	if wait == 0 {
		return o.Changes(ctx, after)
	}
	if o.changes != nil {
		return o.changes(after), nil
	}
	return o.Node.ChangesWait(ctx, after, mark, wait)
}

func (o *odd) set(do func(a nodeapi.Act) (error, bool)) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.do, o.acts = do, 0
}

func TestActsThatDoNothing(t *testing.T) {
	run(t, nil, func(r *rig) {
		o := &odd{Node: r.a}
		r.join("a", o, 2)
		r.passes(2)
		r.events()

		o.set(func(nodeapi.Act) (error, bool) { return nil, true })
		r.act(cable(true))
		r.passes(9)
		r.want("one that the node says it did", r.told(),
			[]string{"reasserted a nv0.link-width=0", "refused a nv0.link-width=0"})
		r.want("acts", o.acts, 2)
		o.set(nil)
		r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 1})
		r.passes(2)
		r.want("after the key's next change", r.told(), []string{"reasserted a nv0.link-width=0"})
		r.holds("a", r.a, "main on 0 ok")

		o.set(func(nodeapi.Act) (error, bool) { return nodeapi.ErrNoAnswer, true })
		r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 1})
		r.passes(4)
		o.set(nil)
		r.passes(2)
		r.holds("a", r.a, "main on 0 ok")
		r.want("acts without an answer", r.told(), []string{"reasserted a nv0.link-width=0"})

		o.set(func(nodeapi.Act) (error, bool) {
			o.set(func(nodeapi.Act) (error, bool) { return nil, true })
			r.act(cable(false))
			return nil, true
		})
		r.do(r.a, "machine-link", map[string]any{"component": "nv0", "width": 1})
		r.passes(5)
		r.want("another want while the node is told", r.told(), []string{"reasserted a nv0.link-width=0",
			"reasserted a nv0.link-width=2", "refused a nv0.link-width=2"})
	})
}

// A node that answers no act has joined all the same, and one that its API does not have is not asked for again.
func TestJoinWithoutItsActs(t *testing.T) {
	for _, c := range []struct {
		err          error
		first, later int // the acts that it is asked for by Join, and in the 5 passes after it
	}{{nodeapi.ErrNoAnswer, 1, 5}, {nodeapi.ErrNoAct, 2, 0}} {
		t.Run(c.err.Error(), func(t *testing.T) {
			run(t, nil, func(r *rig) {
				r.k.Leave("a")
				r.act(cable(true))
				r.act(leak(facts.LeakSmall))
				o := &odd{Node: r.a}
				o.set(func(nodeapi.Act) (error, bool) { return c.err, true })
				r.events()
				r.join("a", o, 2)
				r.want("acts by then", o.acts, c.first)
				synctest.Wait()
				o.set(o.do)
				r.passes(5)
				r.want("acts after it", o.acts, c.later)
				r.want("state", r.k.State().Enclosures["a"].State, Joined)
				if errors.Is(c.err, nodeapi.ErrNoAct) {
					r.want("told", r.told(), []string{"refused a leak0.health=warning", "refused a nv0.link-width=0"})
					r.act(leak(facts.LeakLarge))
					r.passes(5)
					r.want("told of a shared act", r.told(), []string{"refused a leak0.health=critical"})
				} else {
					r.want("told", r.told(), []string(nil))
				}
			})
		})
	}
}

func TestLost(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.a.Silence()
		r.passes(int((limit-held)/every) - 1) // it may have said nothing for as long as a question is held already
		r.a.Answer()
		r.passes(1)
		r.want("silent for less than the limit", r.events(), []string(nil))

		r.a.Silence()
		r.base.ahead.Add(int64(limit))
		r.passes(1)
		r.want("silent for long and asked twice", r.events(), []string(nil))
		r.a.Answer()
		r.passes(1)

		r.a.Silence()
		r.passes(int(limit / every))
		r.passes(5)
		r.want("silent for the limit", r.events(), []string{"lost a", "fact  link/a/nv0=down", "change b nv0.link-width=0"})
		r.want("state", r.k.State().Enclosures["a"].State, Lost)
		if err := r.k.Await(r.Context(), "a"); !errors.Is(err, ErrLost) {
			r.Errorf("Await of one that joined and is lost now = %v", err)
		}
		r.holds("b", r.b, "main on 0 ok")

		asked := len(r.timing.asked)
		r.act(leak(facts.LeakSmall))
		r.want("acts for a lost node", len(r.timing.asked)-asked, 0)
		r.events()
		r.a.Answer()
		r.passes(3)
		r.holds("a", r.a, "main on 2 warning")
		r.holds("b", r.b, well)
		r.want("back, and told what changed meanwhile", r.told(), []string{"back a"})
	})
}

func TestLostWhileAnActIsDue(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.a.Silence()
		r.do(r.b, "machine-button", map[string]any{"computer": "host"})
		r.passes(int(limit/every) + 5)
		r.a.Answer()
		r.passes(3)
		r.holds("a", r.a, "main on 0 ok")
		r.want("told", r.told(), []string{"missed a nv0.link-width=0", "lost a", "back a"})
	})
}

func TestChangesThatDoNotAdvance(t *testing.T) {
	run(t, nil, func(r *rig) {
		s, _ := r.a.Status(r.Context())
		r.join("a", &odd{Node: r.a, changes: func(after uint64) nodeapi.Changes {
			return nodeapi.Changes{Seed: s.Seed, Seq: after, Whole: true, More: true,
				Changes: make([]nodeapi.Change, nodeapi.MaxChanges)}
		}}, 2)
		r.passes(int(limit/every) + 5)
		r.want("told", r.told()[:1], []string{"lost a"})
	})
}

func TestNewLifeWhileChangesAreMadeUpFor(t *testing.T) {
	run(t, nil, func(r *rig) {
		o := &odd{Node: r.a}
		r.join("a", o, 2)
		r.passes(1)
		joins := len(r.timing.joins)
		once := sync.OnceFunc(r.a.NewLife)
		o.machine = once
		r.a.Set("nv0.link-width", nodeapi.Value{Text: "1"})
		r.a.DropChanges()
		r.passes(3)
		r.want("timing's joins", len(r.timing.joins)-joins, 1)
		r.want("told", r.told(), []string{"back a =new-life", "node-failed a new-life="})
		r.holds("a", r.a, well)
	})
}

func TestPowerThatCannotBeRead(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.a.Set(fake.HostPower, nodeapi.Value{Text: "on", Validity: "stale"})
		r.passes(2)
		r.holds("b", r.b, "main on 0 ok")
	})
}

func TestWaiting(t *testing.T) {
	const lead = every / 2
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) { r.timing.lead = lead }, func(r *rig) {
		at := r.clk.Now().Add(10 * every)
		var ids []int
		for i, a := range []facts.Act{leak(facts.LeakLarge), bus(true), cable(true), position(true)} {
			w, err := r.k.Act(r.Context(), at.Add(time.Duration(i/3)*every), a)
			if err != nil {
				r.Fatal(err)
			}
			ids = append(ids, w.ID)
		}
		if err := r.k.Cancel(ids[0]); err != nil {
			r.Errorf("Cancel = %v", err)
		}
		for id, want := range map[int]error{ids[0]: ErrOver, ids[3] + 1: ErrNoAct, 0: ErrNoAct, -1: ErrNoAct} {
			if err := r.k.Cancel(id); !errors.Is(err, want) {
				r.Errorf("Cancel of %d, which does not wait = %v, want %v", id, err, want)
			}
		}
		r.want("waiting", r.k.State().Waiting, []Waiting{{ID: ids[1], At: at, Act: bus(true)},
			{ID: ids[2], At: at, Act: cable(true)}, {ID: ids[3], At: at.Add(every), Act: position(true)}})
		r.passes(9)
		r.want("before the lead", r.events(), []string(nil))
		r.clk.Advance(every - lead - time.Nanosecond)
		synctest.Wait()
		r.want("just before the lead", len(r.timing.asked), 0)
		r.clk.Advance(time.Nanosecond)
		r.passes(3)
		if len(r.timing.asked) != 1 {
			r.Fatalf("%d calls of Together for two acts of one instant and one that changes nothing", len(r.timing.asked))
		}
		got := r.timing.asked[0]
		r.want("Together", []any{got.now, got.at, len(got.acts["a"]), len(got.acts["b"])}, []any{at.Add(-lead), at, 2, 2})
		r.holds("a", r.a, dark)
		r.want("waiting after it", r.k.State().Waiting, []Waiting{})
		if err := r.k.Cancel(ids[1]); !errors.Is(err, ErrOver) {
			r.Errorf("Cancel of what was done = %v", err)
		}
		evs := r.log.After(r.seen, 1).Events
		r.want("the fact's instant", []any{evs[0].At, evs[0].Key}, []any{at, "bus-broken/bar"})
	})
}

// The lead falls as a slow node goes, and what was changed before that stays before what is changed after it.
func TestFactsChangeInTheOrderOfTheirInstants(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.timing.setLead(every)
		seq := r.seen
		if _, err := r.k.Act(r.Context(), r.clk.Now().Add(every+1), leak(facts.LeakNone)); err != nil {
			r.Fatal(err)
		}
		r.act(cable(true))
		r.timing.setLead(0)
		r.act(leak(facts.LeakSmall))
		r.passes(1)
		r.act(cable(false))
		evs := r.log.After(seq, 100).Events
		evs = slices.DeleteFunc(evs, func(e events.Event) bool { return e.Kind != events.Fact })
		if len(evs) != 5 || !slices.IsSortedFunc(evs, func(a, b events.Event) int { return a.At.Compare(b.At) }) {
			r.Errorf("%v, want 5 facts in the order of their instants", evs)
		}
	})
}

func TestWaitingGoesByTheScale(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.setScale(100)
		if _, err := r.k.Act(r.Context(), r.timing.Now().Add(50*every), leak(facts.LeakSmall)); err != nil {
			r.Fatal(err)
		}
		synctest.Wait()
		r.clk.Advance(every/2 - time.Nanosecond)
		synctest.Wait()
		r.holds("a", r.a, well)
		r.clk.Advance(time.Nanosecond)
		synctest.Wait()
		r.holds("a", r.a, "main on 2 warning")

		r.setScale(0.001)
		if _, err := r.k.Act(r.Context(), r.timing.Now().Add(every), leak(facts.LeakLarge)); err != nil {
			r.Fatal(err)
		}
		r.passes(1)
		r.setScale(0)
		r.passes(1)
		r.holds("a", r.a, "main on 2 warning")
		r.setScale(1)
		r.passes(2)
		r.holds("a", r.a, "main on 2 critical")

		if _, err := r.k.Act(r.Context(), r.timing.Now().Add(10*every), leak(facts.LeakNone)); err != nil {
			r.Fatal(err)
		}
		r.passes(1)
		r.timing.setLead(9 * every) // as where a node becomes slow
		r.passes(1)
		r.holds("a", r.a, well)
	})
}

// A node is told what it was last read to hold where that is not known to be so by now.
func TestActsOnWhatIsNotKnown(t *testing.T) {
	run(t, nil, func(r *rig) {
		o := &odd{Node: r.a}
		r.join("a", o, 2)
		r.passes(1)
		gate := make(chan struct{})
		o.changes = func(after uint64) nodeapi.Changes {
			c, _ := r.a.Changes(r.Context(), after)
			<-gate
			return c
		}
		r.act(cable(true))
		synctest.Wait() // for the read that will show it to be under way
		r.act(cable(false))
		r.holds("a", r.a, well)
		close(gate)
		r.a.Set("nv0.link-width", nodeapi.Value{Validity: "unavailable"})
		r.passes(1)
		r.act(cable(true))
		r.holds("a", r.a, "main on 0 ok")
	})
}

func TestWhatFollowsDoesNotWaitForARead(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.b.Delay(0, every/4) // for the question that it holds, and then for the read
		r.b.Set(fake.HostPower, nodeapi.Value{Text: "off"})
		synctest.Wait() // the held question is answered at once, and the read that follows is under way
		r.holds("a", r.a, well)
		r.clk.Advance(every / 4)
		synctest.Wait()
		r.holds("a", r.a, "main on 0 ok")
	})
}

func TestTwoCauses(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.act(bus(true))
		r.act(position(true))
		r.passes(1)
		asked := len(r.timing.asked)
		r.act(bus(false))
		r.passes(3)
		r.holds("a", r.a, dark)
		r.holds("b", r.b, "standby off 0 ok")
		r.want("nodes told", slices.Collect(maps.Keys(r.timing.asked[asked].acts)), []string{"b"})
		r.act(position(false))
		r.holds("a", r.a, "standby off 0 ok")
		r.want("told", r.told(), []string(nil))
	})
}

func TestActUnderWayIsNoDifference(t *testing.T) {
	run(t, nil, func(r *rig) {
		gate := make(chan struct{})
		r.timing.gate = gate
		done := make(chan struct{})
		go func() { defer close(done); r.act(bus(true)) }()
		r.passes(3)
		r.holds("a", r.a, well)
		r.want("differences", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		select {
		case <-done:
			r.Error("Act returned before the nodes were told")
		default:
		}
		close(gate)
		<-done
		r.passes(3)
		r.holds("a", r.a, dark)
		r.want("told", r.told(), []string(nil))
	})
}

func TestScaleWaitsForTheActUnderWay(t *testing.T) {
	run(t, nil, func(r *rig) {
		gate := make(chan struct{})
		r.timing.gate = gate
		go r.k.Act(r.Context(), time.Time{}, bus(true))
		synctest.Wait()
		go r.k.SetScale(r.Context(), 10)
		synctest.Wait()
		r.want("the scale", r.timing.Scale(), 1.)
		close(gate)
		synctest.Wait()
		r.want("the scale after the act", r.timing.Scale(), 10.)
	})
}

// A read that began before an act was over, and ends after it, does not show the act.
func TestReadUnderWayAsAnActLands(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.a.Delay(0, every/4)
		r.passes(1) // the answer to changes is under way, and says that nothing changed
		r.a.Delay(0, 0)
		r.act(cable(true))
		r.passes(4)
		r.holds("a", r.a, "main on 0 ok")
		r.want("told", r.told(), []string(nil))
	})
}

func TestResultsAreTold(t *testing.T) {
	run(t, func(_ *rig, _ *site.Site, _, b *fake.Config) { b.Detectors = nil }, func(r *rig) {
		r.timing.late = 7 * time.Millisecond
		at := r.clk.Now()
		seq := r.seen
		r.act(leak(facts.LeakSmall))
		evs := r.log.After(seq, 100).Events
		// The node is read as it changes, so what the act changed may be told before what became of it.
		i := slices.IndexFunc(evs, func(e events.Event) bool { return e.Kind == events.Late })
		if i < 0 {
			r.Fatal("nothing told of a late act")
		}
		evs[i].Seq = 0
		r.want("late", evs[i], events.Event{At: at.Add(7 * time.Millisecond), Kind: events.Late, Enclosure: "a",
			Key: "leak0.health", Value: "7ms"})
		r.timing.late = 0
		r.events()
		r.act(facts.Act{Leak: &facts.LeakAct{Place: "b", Size: facts.LeakLarge}})
		r.passes(4)
		r.want("refused", r.told(), []string{"refused b leak0.health=critical"})
	})
}

func TestBadActs(t *testing.T) {
	run(t, nil, func(r *rig) {
		for _, at := range []time.Time{{}, r.clk.Now().Add(time.Hour)} {
			_, err := r.k.Act(r.Context(), at, facts.Act{Bus: &facts.BusAct{Bus: "nope", Broken: true}})
			if !errors.Is(err, facts.ErrUnknown) {
				r.Errorf("Act on a bus that is not there at %v = %v", at, err)
			}
			_, err = r.k.Act(r.Context(), at, facts.Act{Plugged: &facts.PluggedAct{}})
			if !errors.Is(err, facts.ErrValue) {
				r.Errorf("the end of a move that nobody made at %v = %v", at, err)
			}
		}
		r.want("waiting", len(r.k.State().Waiting), 0)
	})
}

func TestReadOnWhileThereIsMore(t *testing.T) {
	run(t, nil, func(r *rig) {
		for i := range nodeapi.MaxChanges + 10 {
			r.clk.Advance(1)
			r.a.Set("noise", nodeapi.Value{Text: fmt.Sprint(i)}) // two at an instant, so that the last read's one leaves a gap
			r.a.Set("hum", nodeapi.Value{Text: fmt.Sprint(i)})
		}
		r.clk.Advance(1)
		r.do(r.a, "machine-ac-loss", map[string]any{"feed": "feed-a"})
		r.passes(1)
		// b is told at the same time as a.
		got := slices.DeleteFunc(r.events(), func(e string) bool { return strings.HasPrefix(e, "change b") })
		r.want("changes, and no key that nobody follows", got[:5], []string{"change a node.power=ac-off",
			"change a host.power=off", "change a load=50", "fact  link/a/nv0=down", "reasserted a node.power=ac-on"})
	})
}

// The change that is asked for again takes room, so an instant that just fits does not.
func TestReadOnOverAnInstantThatFillsAPage(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.clk.Advance(1)
		r.k.Hold() // so that it is not read between the changes
		r.a.Set("nv0.link-width", nodeapi.Value{Text: "1"})
		for i := range nodeapi.MaxChanges - 1 {
			r.a.Set("noise", nodeapi.Value{Text: fmt.Sprint(i)})
		}
		r.k.Release(nil)
		r.passes(3)
		r.holds("a", r.a, well)
		r.want("told", r.told(), []string{"gap a", "reasserted a nv0.link-width=2"})
	})
}

func TestAnotherProcess(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.act(bus(true))
		r.passes(1)
		r.events()
		next := fake.New(r.clk, tray())
		r.k.Leave("a")
		r.want("state", r.k.State().Enclosures["a"], Enclosure{State: Absent})
		r.join("a", next, 2)
		r.holds("the next one", next, dark)
		r.want("told", r.told(), []string{"back a =new-run", "new-run a"})
		r.want("incarnation", r.k.State().Enclosures["a"].Incarnation, 2)
		synctest.Wait()
		if r.timing.nodes["a"] != nodeapi.Node(next) {
			r.Error("timing does not hold the next one")
		}

		joins := len(r.timing.joins)
		next.Restart()
		r.passes(2)
		r.want("timing's joins after a new run", r.timing.joins[joins:], []string{"a"})

		r.a.Restart()
		silent := &odd{Node: r.a}
		r.a.Silence()
		failed := make(chan error)
		go func() { failed <- r.k.Join(r.Context(), Newcomer{Enclosure: "a", API: silent, Incarnation: 3}) }()
		r.passes(2)
		r.want("state before it is read", r.k.State().Enclosures["a"].State, Joining)
		r.k.Leave("a")
		if err := <-failed; !errors.Is(err, ErrLeft) {
			r.Errorf("Join of a node that left = %v", err)
		}
	})
}

// A node that hangs in a read is replaced: the next one is not read before timing has forgotten the first, or that would forget
// the next one instead.
func TestTheNextWaitsForTheOneBefore(t *testing.T) {
	run(t, nil, func(r *rig) {
		var hung atomic.Bool
		over := make(chan struct{})
		first := &odd{Node: r.a, machine: func() {
			if hung.Load() {
				<-over
			}
		}}
		r.join("a", first, 2)
		hung.Store(true)
		r.a.Restart() // so that it is read whole
		r.passes(1)
		next := fake.New(r.clk, tray())
		joined := make(chan error)
		go func() { joined <- r.k.Join(r.Context(), Newcomer{Enclosure: "a", API: next, Incarnation: 3}) }()
		r.passes(2)
		r.want("the next one's state", r.k.State().Enclosures["a"].State, Joining)
		close(over)
		if err := <-joined; err != nil {
			r.Error(err)
		}
		synctest.Wait()
		if r.timing.nodes["a"] != nodeapi.Node(next) {
			r.Error("timing does not hold the next one")
		}
	})
}

// What was asked of a node before it was replaced may be answered after that.
func TestAReplacedNodeIsNotHeard(t *testing.T) {
	run(t, nil, func(r *rig) {
		was := r.k.nodes["a"]
		r.join("a", fake.New(r.clk, tray()), 2)
		r.passes(2)
		r.events()
		off := change{Change: nodeapi.Change{Key: fake.HostPower, Value: nodeapi.Value{Text: "off"}}}
		if orders := r.k.take(was, reading{changes: []change{off}}); orders != nil {
			r.Errorf("it is told %v", orders)
		}
		r.k.heard(was, order{key: keyPower, target: r.k.wants["a"][keyPower], repair: true}, epoch, &nodeapi.Refusal{Status: 409})
		for range 2 * minTries {
			r.k.unanswered(was, nodeapi.ErrToken)
		}
		r.passes(1)
		r.want("events", r.events(), []string(nil))
		r.want("state", r.k.State().Enclosures["a"].State, Joined)
	})
}

// Whoever waits for the gate goes when its context ends, and leaves the gate as it was.
func TestWaitingForTheGateEndsWithItsContext(t *testing.T) {
	act := func(r *rig, ctx context.Context) error {
		_, err := r.k.Act(ctx, time.Time{}, bus(true))
		return err
	}
	scale := func(r *rig, ctx context.Context) error { return r.k.SetScale(ctx, 2) }
	held := func(r *rig) (open func()) { r.k.Hold(); return func() { r.k.Release(nil) } }
	telling := func(r *rig) (open func()) {
		gate := make(chan struct{})
		r.timing.gate = gate
		go func() { _, _ = r.k.Act(r.Context(), time.Time{}, bus(true)) }()
		synctest.Wait()
		return func() { r.timing.mu.Lock(); r.timing.gate = nil; r.timing.mu.Unlock(); close(gate) }
	}
	rescaling := func(r *rig) (open func()) {
		open = telling(r)
		go func() { _ = r.k.SetScale(r.Context(), 1) }()
		synctest.Wait()
		return open
	}
	for name, c := range map[string]struct {
		shut func(r *rig) (open func())
		call func(r *rig, ctx context.Context) error
	}{
		"an act while it is held":                {held, act},
		"an act while another is under way":      {telling, act},
		"a scale while an act is under way":      {telling, scale},
		"a scale while another waits for an act": {rescaling, scale},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				open := c.shut(r)
				ctx, cancel := context.WithCancel(r.Context())
				over := make(chan error, 1)
				go func() { over <- c.call(r, ctx) }()
				synctest.Wait()
				cancel()
				synctest.Wait()
				select {
				case err := <-over:
					r.want("error", err, context.Canceled)
				default:
					r.Error("it waits on")
				}
				open()
				r.passes(1)
				r.act(bus(false))
				r.setScale(2)
				r.want("scale", r.timing.Scale(), 2.0)
			})
		})
	}
}

func TestLeaveDropsTheReading(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.k.Leave("a")
		r.passes(1)
		r.holds("b", r.b, "main on 0 ok")
		r.want("told", r.told(), []string(nil))
	})
}

func TestALoopIsTold(t *testing.T) {
	run(t, func(_ *rig, s *site.Site, a, _ *fake.Config) {
		tray := s.Kinds["tray"]
		tray.Flows = []string{"flow0"}
		s.Kinds["tray"] = tray
		s.Loops = map[string]site.Loop{"cdu": {Serves: []string{"a"}}}
		a.Detectors = append(a.Detectors, "flow0")
	}, func(r *rig) {
		for _, c := range [][2]string{{facts.LoopLost, "critical"}, {facts.LoopOK, "ok"}} {
			state, want := c[0], c[1]
			r.act(facts.Act{Loop: &facts.LoopAct{Loop: "cdu", State: state}})
			m, err := r.a.Machine(r.Context())
			r.want("a's flow with the loop "+state, []any{m.State["flow0.health"].Text, err}, []any{want, nil})
		}
	})
}

// A node that refused what was wanted is told what is wanted next, also by its own read where it had no AC at that instant.
func TestAnotherTargetAfterARefusal(t *testing.T) {
	run(t, nil, func(r *rig) {
		n := &odd{Node: fake.New(r.clk, tray())}
		r.join("a", n, 2)
		n.set(func(a nodeapi.Act) (error, bool) {
			return &nodeapi.Refusal{Status: 409}, a.Name == "machine-condition"
		})
		r.act(leak(facts.LeakLarge))
		r.passes(2)
		r.want("what a refuses", r.k.State().Enclosures["a"].Differs,
			[]Difference{{"leak0.health", "ok", "critical", true, false}})
		n.set(nil)
		r.act(bus(true))
		r.act(leak(facts.LeakSmall))
		r.passes(3)
		r.holds("a", n, "ac-off off 0 warning")
	})
}

func TestStandIns(t *testing.T) {
	run(t, func(_ *rig, s *site.Site, a, _ *fake.Config) {
		tray := s.Kinds["tray"]
		tray.Flows, tray.ReleasesPerst = []string{"flow0"}, site.States{{fake.HostPower: "on"}}
		a.Detectors = append(a.Detectors, "flow0")
		s.Kinds["tray"], s.Kinds["bare"] = tray, site.Kind{}
		s.Loops = map[string]site.Loop{"cdu": {Serves: []string{"a", "b"}, From: []string{"e"}, Need: 1}}
		s.Enclosures["b"] = site.Enclosure{Kind: "bare", From: []string{"bar"}, Need: 1}
		s.Kinds["told"], s.Kinds["untold"] = site.Kind{Perst: "slot.perst"}, site.Kind{Perst: "slot.perst"}
		s.Enclosures["c"] = site.Enclosure{Kind: "told", In: "a", Need: 1}
		s.Enclosures["d"] = site.Enclosure{Kind: "untold", In: "b", Need: 1}
		s.Kinds["alone"] = site.Kind{Perst: "slot.perst"}
		s.Enclosures["e"] = site.Enclosure{Kind: "alone", Need: 1}
		s.Kinds["card"] = site.Kind{Identity: "board"}
		s.Enclosures["f"] = site.Enclosure{Kind: "card", In: "a", Part: "slot", Need: 1}
	}, func(r *rig) {
		r.events()
		r.act(facts.Act{Leak: &facts.LeakAct{Place: "b", Size: facts.LeakLarge}})
		r.act(facts.Act{Feed: &facts.FeedAct{Feed: "whip"}})
		r.passes(3)
		r.holds("b", r.b, "main on 0 ok")
		r.want("told", r.told(), []string(nil))
		r.want("stand-ins", r.k.State().StandIns, map[string][]string{
			"tray":   {MoveTime, OwnID, LinkReturns, NoFaults, NoPosition},
			"shelf":  {NoFeed, NoDelivers, OwnID, NoDetectors, NoLoad, NoPosition, NoShare},
			"bare":   {MoveTime, NoFeed, OwnID, NoDetectors, LinkReturns, NoLoad, NoFlows, NoFaults, NoPosition, NoPowered},
			"told":   {NoFeed, OwnID, NoDetectors, NoLoad, NoPosition, NoSerial, ShortReset},
			"untold": {NoFeed, OwnID, NoDetectors, NoLoad, NoPosition, NoPerst, NoSerial},
			"card":   {NoFeed, OwnID, NoDetectors, NoLoad, NoPosition, NoPerst},
			"alone":  {NoFeed, OwnID, NoDetectors, NoLoad, LoopStays, NoPosition, NoPerst},
		})
	})
}

func TestNodeThatRefusesTheScale(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.timing.deny = true
		r.act(bus(true))
		r.a.Restart()
		r.passes(5)
		r.holds("a", r.a, dark)
		r.want("told", r.told(), []string{"back a =new-run", "new-run a", "refused a clock-scale="})
		evs := r.log.After(0, 100000).Events
		for _, e := range evs {
			if e.At.Before(epoch) {
				r.Errorf("%s of %s is at %v", e.Kind, e.Key, e.At)
			}
		}
	})
}

func TestJoinGivesUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clk := clock.NewDriven(epoch)
		s := demo()
		k := New(s, facts.New(s), &direct{clk: clk, nodes: map[string]nodeapi.Node{}}, events.New(9), clk, Pace{})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		a := Newcomer{Enclosure: "a", API: fake.New(clk, tray()), Incarnation: 1}
		if err := k.Join(ctx, a); !errors.Is(err, context.Canceled) {
			t.Errorf("Join as its context ends = %v", err)
		}
		k.Run(ctx)
		if err := k.Join(t.Context(), a); !errors.Is(err, ErrEnded) {
			t.Errorf("Join after Run = %v", err)
		}
	})
}
