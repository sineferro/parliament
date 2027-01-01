// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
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
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// demo is two trays, with a cable between them, on a bus that either of two shelves feeds.
func demo() *site.Site {
	end := func(name string) site.End { return site.End{Enclosure: name, Component: "nv0", Width: 2} }
	return &site.Site{
		Scale: 1,
		Kinds: map[string]site.Kind{
			"tray": {Feed: "feed-a", Powered: site.States{{fake.HostPower: "on"}}, Leaks: []string{"leak0"},
				Ports: map[string]int{"nv0": 2, "nv1": 2}},
			"shelf": {Delivers: site.States{{fake.HostPower: "on"}}},
		},
		Feeds: map[string]site.Feed{"whip": {}},
		Buses: map[string]site.Bus{"bar": {From: []string{"s", "t"}, Need: 1}},
		Loops: map[string]site.Loop{"cool": {}},
		Enclosures: map[string]site.Enclosure{
			"s": {Kind: "shelf", From: []string{"whip"}, Need: 1}, "t": {Kind: "shelf", From: []string{"whip"}, Need: 1},
			"a": {Kind: "tray", From: []string{"bar"}, Need: 1}, "b": {Kind: "tray", From: []string{"bar"}, Need: 1},
		},
		Links: []site.Link{{A: end("a"), B: end("b"), Path: "cable"}},
	}
}

// tool is a node on which somebody acts as it is asked something, and which remembers what parliament had it do.
type tool struct {
	*fake.Node
	mu    sync.Mutex
	on    map[string]func(nth int) // before the nth request of that name is answered, from 1
	nth   map[string]int
	fails map[string]error // what a request of that name gets, and nothing comes of it, nil for a success
	told  []string
	late  int // how many snapshots, of its first ones, it takes long after their instant, though it was told of them in time
}

// when has f run before each further request of a name is answered, given how many there were since. nil is for nobody.
func (n *tool) when(what string, f func(nth int)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.on[what], n.nth[what] = f, 0
}

func (n *tool) count(what string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.nth[what]
}

func (n *tool) asked(what string) (err error, fails bool) {
	n.mu.Lock()
	n.nth[what]++
	on, nth := n.on[what], n.nth[what]
	n.mu.Unlock()
	if on != nil {
		on(nth)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	err, fails = n.fails[what]
	return err, fails
}

func (n *tool) fail(what string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fails[what] = err
}

func (n *tool) Snapshot(ctx context.Context) (json.RawMessage, error) {
	if err, fails := n.asked("snapshot"); fails {
		return nil, err
	}
	return n.Node.Snapshot(ctx)
}

func (n *tool) Taken(ctx context.Context, name string) (json.RawMessage, error) {
	if err, fails := n.asked("taken"); fails {
		return nil, err
	}
	return n.Node.Taken(ctx, name)
}

func (n *tool) Restorable(ctx context.Context, s json.RawMessage) error {
	if err, fails := n.asked("restorable"); fails {
		return err
	}
	return n.Node.Restorable(ctx, s)
}

func (n *tool) Restore(ctx context.Context, s json.RawMessage) error {
	if err, fails := n.asked("restore"); fails {
		return err
	}
	return n.Node.Restore(ctx, s)
}

func (n *tool) Changes(ctx context.Context, after uint64) (nodeapi.Changes, error) {
	n.asked("changes")
	c, err := n.Node.Changes(ctx, after)
	n.asked("changes read")
	return c, err
}

func (n *tool) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	if wait == 0 {
		return n.Changes(ctx, after)
	}
	return n.Node.ChangesWait(ctx, after, mark, wait)
}

func (n *tool) Cancel(ctx context.Context, id int) error {
	n.asked("cancel")
	return n.Node.Cancel(ctx, id)
}

func (n *tool) Entries(ctx context.Context) ([]nodeapi.Entry, error) {
	n.asked("entries")
	all, err := n.Node.Entries(ctx)
	n.mu.Lock()
	defer n.mu.Unlock()
	shots := 0
	for i := range all {
		if all[i].Act != nodeapi.SnapshotTake {
			continue
		}
		if shots++; shots <= n.late {
			all[i].At = all[i].At.Add(150 * time.Millisecond)
		}
	}
	return all, err
}

// shots is how many snapshots the node took by its schedule.
func (n *tool) shots() (many int) {
	all, _ := n.Node.Entries(context.Background())
	for _, e := range all {
		if e.Act == nodeapi.SnapshotTake {
			many++
		}
	}
	return many
}

func (n *tool) Machine(ctx context.Context) (nodeapi.Machine, error) {
	n.asked("machine")
	return n.Node.Machine(ctx)
}

func (n *tool) Status(ctx context.Context) (nodeapi.Status, error) {
	s, err := n.Node.Status(ctx)
	s.Roost, s.Captures = "r", map[string]string{"c": "x"}
	return s, err
}

func (n *tool) do(a nodeapi.Act) {
	if a.Name != "clock-scale" && a.Name != nodeapi.SnapshotTake {
		n.mu.Lock()
		defer n.mu.Unlock()
		n.told = append(n.told, a.Name)
	}
}

func (n *tool) Do(ctx context.Context, a nodeapi.Act) error {
	n.do(a)
	if err, fails := n.asked(a.Name); fails {
		return err
	}
	return n.Node.Do(ctx, a)
}

func (n *tool) Schedule(ctx context.Context, at time.Time, a nodeapi.Act) (nodeapi.Entry, error) {
	n.do(a)
	n.asked("schedule")
	n.mu.Lock()
	_, fails := n.fails[a.Name]
	n.mu.Unlock()
	if fails {
		return nodeapi.Entry{}, nodeapi.ErrNoAnswer
	}
	return n.Node.Schedule(ctx, at, a)
}

// rig is a site that runs on the bubble's clock.
type rig struct {
	*testing.T
	*Site
	nodes map[string]*tool
	ended []string
	seen  uint64
	stop  context.CancelFunc
}

func start(t *testing.T, change ...func(name string, c *fake.Config)) *rig {
	t.Helper()
	return startOf(t, demo(), change...)
}

func startOf(t *testing.T, s *site.Site, change ...func(name string, c *fake.Config)) *rig {
	t.Helper()
	base := clock.Real()
	log := events.New(10000)
	tm := timing.New(base, time.Time{}, 1, func(e events.Event) { log.Append(e) })
	k := reconcile.New(s, facts.New(s), tm, log, base, reconcile.Pace{})
	r := &rig{T: t, nodes: map[string]*tool{}, Site: New(Config{Of: Of{Site: "x", Name: "demo", Accounts: "y"}, Plan: s,
		Keeper: k, Timing: tm, Log: log, Clock: base})}
	r.End = func(names []string, restore func() bool) {
		if !restore() {
			return
		}
		r.ended = names
		for _, name := range names {
			if at, _ := tm.Site(name, base.Now()); !at.IsZero() {
				t.Errorf("a change of scale would still go to %s", name)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { defer close(over); k.Run(ctx) }()
	r.stop = func() { cancel(); <-over }
	t.Cleanup(r.stop)
	var all []reconcile.Newcomer
	for i, name := range slices.Sorted(maps.Keys(s.Enclosures)) {
		c := fake.Config{Ahead: time.Duration(i) * time.Minute}
		if s.Enclosures[name].Kind == "tray" {
			c.Feed, c.Links, c.Detectors = "feed-a", map[string]int{"nv0": 2, "nv1": 2}, []string{"leak0"}
		}
		for _, f := range change {
			f(name, &c)
		}
		r.nodes[name] = &tool{Node: fake.New(base, c), on: map[string]func(int){}, nth: map[string]int{},
			fails: map[string]error{}}
		all = append(all, reconcile.Newcomer{Enclosure: name, API: r.nodes[name], Incarnation: 1})
	}
	if err := k.Join(ctx, all...); err != nil {
		t.Fatal(err)
	}
	r.pass()
	return r
}

func (r *rig) Half() map[string]string { return r.Keeper.Half() }

// pass lets all that follows from what was done happen.
func (r *rig) pass() { time.Sleep(time.Second) }

func (r *rig) must(err error) {
	r.Helper()
	if err != nil {
		r.Fatal(err)
	}
}

func (r *rig) taken() *Snapshot {
	r.Helper()
	snap, err := r.Take(r.Context())
	r.must(err)
	return snap
}

func (r *rig) act(after time.Duration, a facts.Act) {
	r.Helper()
	var at time.Time
	if after > 0 {
		at = r.Timing.Now().Add(after)
	}
	_, err := r.Keeper.Act(r.Context(), at, a)
	r.must(err)
}

func press(n nodeapi.Node) {
	_ = n.Do(context.Background(), nodeapi.Act{Name: "machine-button", Body: map[string]string{"computer": "host"}})
}

// events is what the log got since the last call, but for what changed.
func (r *rig) events() (told []string, changed []events.Event) {
	is := r.Config.Log.After(r.seen, 10000)
	evs, next := is.Events, is.Next
	r.seen = next
	for _, e := range evs {
		if e.Kind == events.Fact || e.Kind == events.Change {
			changed = append(changed, e)
			continue
		}
		told = append(told, strings.TrimRight(fmt.Sprintf("%s %s %s=%s", e.Kind, e.Enclosure, e.Key, e.Value), " ="))
	}
	return told, changed
}

func (r *rig) forget() {
	r.events()
	for _, n := range r.nodes {
		n.mu.Lock()
		n.told = nil
		n.mu.Unlock()
	}
}

func (r *rig) told() map[string][]string {
	all := map[string][]string{}
	for name, n := range r.nodes {
		n.mu.Lock()
		if len(n.told) > 0 {
			all[name] = n.told
		}
		n.mu.Unlock()
	}
	return all
}

// holds is what a node holds, each key with its text.
func (r *rig) holds(name string) map[string]nodeapi.Value {
	r.Helper()
	m, err := r.nodes[name].Node.Machine(r.Context())
	r.must(err)
	return m.State
}

func (r *rig) width(name string) string { return r.holds(name)["nv0.link-width"].Text }

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %+v\nwant %+v", what, got, want)
	}
}

func (r *rig) refused(what string, err error, reason string, enclosures map[string]string) {
	r.Helper()
	no := new(Error)
	if !errors.As(err, &no) || no.Reason != reason || !maps.Equal(no.Enclosures, enclosures) {
		r.Errorf("%s: %v, want %s %v", what, err, reason, enclosures)
	}
}

func bus(broken bool) facts.Act { return facts.Act{Bus: &facts.BusAct{Bus: "bar", Broken: broken}} }
func cable(out bool) facts.Act  { return facts.Act{Path: &facts.PathAct{Path: "cable", Out: out}} }
func leak(size string) facts.Act {
	return facts.Act{Leak: &facts.LeakAct{Place: "b", Size: size}}
}

// stood is what is to be the same after a restore: the facts, the nodes, and what waits.
type stood struct {
	facts facts.State
	nodes map[string]map[string]nodeapi.Value
	left  []reconcile.Left
}

func (r *rig) stands() stood {
	r.Helper()
	state, now := r.Keeper.State(), r.Timing.Now()
	s := stood{facts: state.Facts, nodes: map[string]map[string]nodeapi.Value{}}
	for name := range r.nodes {
		s.nodes[name] = r.holds(name)
	}
	for _, w := range state.Waiting {
		s.left = append(s.left, reconcile.Left{ID: w.ID, In: duration.Of(w.At.Sub(now)), Act: w.Act})
	}
	return s
}

// prepared leaves something of each kind for a snapshot to hold, and upset changes it.
func (r *rig) prepared() {
	press(r.nodes["b"].Node) // off, so its link is down
	r.nodes["a"].Store("then")
	r.act(0, leak(facts.LeakSmall))
	r.act(0, facts.Act{Loop: &facts.LoopAct{Loop: "cool", State: facts.LoopLost}})
	r.act(10*time.Second, cable(true))
	r.act(time.Hour, bus(true))
	r.pass()
}

func (r *rig) upset() {
	r.act(0, leak(facts.LeakNone))
	r.act(0, facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: "a", Out: true}})
	r.act(5*time.Second, facts.Act{Feed: &facts.FeedAct{Feed: "whip"}})
	press(r.nodes["b"].Node)
	r.nodes["a"].Store("since")
	r.must(r.Keeper.Cancel(2))
	time.Sleep(time.Minute)
}

func TestRestoreInTheSameRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.prepared()
		r.must(r.SetScale(t.Context(), 0))
		was := r.stands()
		snap := r.taken()
		equal(t, "the scale of a site that stood", r.Timing.Scale(), 0.)
		r.must(r.SetScale(t.Context(), 1))
		r.upset()
		r.must(r.SetScale(t.Context(), 0))
		if reflect.DeepEqual(r.stands(), was) {
			t.Fatal("nothing was upset")
		}
		r.forget()
		before := r.Timing.Now()
		r.must(r.Restore(t.Context(), snap))
		equal(t, "the site", r.stands(), was)
		if again := r.taken(); !reflect.DeepEqual(again.Site, snap.Site) {
			t.Errorf("it saves as %+v, was %+v", again.Site, snap.Site)
		}
		if s, _ := r.nodes["a"].Node.Snapshot(t.Context()); !strings.Contains(string(s), "then") {
			t.Errorf("a's controllers hold %s", s)
		}
		equal(t, "site time", r.Timing.Now(), before)

		r.must(r.SetScale(t.Context(), 1))
		r.pass()
		told, changed := r.events()
		equal(t, "told", told, []string{"restored"})
		equal(t, "acts on nodes", r.told(), map[string][]string{})
		seen := map[string]bool{}
		for _, e := range changed {
			if key := e.Enclosure + "/" + e.Key; seen[key] {
				t.Errorf("%s was told of twice", key)
			} else {
				seen[key] = true
			}
		}
		// A follower that keeps the last value of each fact and key has them right.
		for _, want := range []events.Event{{Key: "feed/whip", Value: "on"}, {Enclosure: "b", Key: "leak", Value: "small"},
			{Enclosure: "a", Key: fake.NodePower, Value: "main"}, {Enclosure: "b", Key: fake.NodePower, Value: "standby"}} {
			if !slices.ContainsFunc(changed, func(e events.Event) bool {
				return e.Enclosure == want.Enclosure && e.Key == want.Key && e.Value == want.Value && e.At.Equal(before)
			}) {
				t.Errorf("nobody was told that %s %s is %s", want.Enclosure, want.Key, want.Value)
			}
		}

		time.Sleep(10 * time.Second)
		if s := r.Keeper.State(); !s.Facts.Paths["cable"].Out || len(s.Waiting) != 1 {
			t.Errorf("after what was left of its time the cable is %+v, and there wait %+v", s.Facts.Paths["cable"], s.Waiting)
		}
		w, err := r.Keeper.Act(t.Context(), r.Timing.Now().Add(time.Hour), bus(true))
		if err != nil || w.ID != 4 {
			t.Errorf("the next act has the id %d, %v; want 4, as 3 was given", w.ID, err)
		}
	})
}

func TestRestoreInANewRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := start(t)
		first.prepared()
		first.must(first.SetScale(t.Context(), 0))
		was := first.stands()
		file := filepath.Join(t.TempDir(), "s")
		first.must(Write(file, giving(first.taken())))
		first.stop()
		time.Sleep(time.Hour)

		r := start(t)
		r.forget()
		snap, err := r.Read(file)
		r.must(err)
		r.must(r.Restore(t.Context(), snap))
		equal(t, "the scale", r.Timing.Scale(), 1.)
		r.must(r.SetScale(t.Context(), 0))
		is := r.stands()
		for i := range is.left { // it ran on between the two calls
			if passed := was.left[i].In.Duration - is.left[i].In.Duration; passed < 0 || passed > time.Second {
				t.Errorf("%v passed of what was left of act %d", passed, is.left[i].ID)
			}
			is.left[i].In = was.left[i].In
		}
		equal(t, "the site", is, was)
		r.must(r.SetScale(t.Context(), 1))
		r.pass()
		told, _ := r.events()
		equal(t, "told", told, []string{"restored"})
		equal(t, "acts on nodes", r.told(), map[string][]string{})
		w, err := r.Keeper.Act(t.Context(), r.Timing.Now().Add(2*time.Hour), bus(true))
		if err != nil || w.ID != 3 {
			t.Errorf("the next act has the id %d, %v; want 3, as 1 and 2 wait", w.ID, err)
		}
	})
}

// shot is what a node's snapshot says, as the stand-in writes it.
type shot struct {
	Now   time.Time
	State map[string]nodeapi.Value
}

func (r *rig) shot(snap *Snapshot, name string) (s shot) {
	r.Helper()
	r.must(json.Unmarshal(snap.Nodes[name].Snapshot, &s))
	return s
}

// The site goes on while every node takes its snapshot at one instant of its own clock, and a tool does what it likes.
func TestTakeIsOfOneInstant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.must(r.SetScale(t.Context(), 10))
		a, b := r.nodes["a"], r.nodes["b"]
		a.Delay(40*time.Millisecond, 40*time.Millisecond)
		time.Sleep(3 * time.Second)
		var stood atomic.Bool
		for _, n := range r.nodes {
			n.when("clock-scale", func(int) {
				if r.Timing.Scale() == 0 {
					stood.Store(true)
				}
			})
			n.when("taken", func(int) { press(b.Node) }) // of after the instant
		}
		from := r.Timing.Now()
		snap := r.taken()
		var first time.Time
		for name := range r.nodes {
			at, within := r.Timing.Site(name, r.shot(snap, name).Now)
			if first.IsZero() {
				first = at
			}
			if off := at.Sub(first).Abs(); off > within+time.Second/2 || !at.After(from) {
				t.Errorf("%s took it at %v, %v from another, within %v", name, at.Sub(from), off, within)
			}
		}
		equal(t, "b's host in it", r.shot(snap, "b").State[fake.HostPower].Text, "on")
		equal(t, "the site stood", stood.Load(), false)
		if passed := r.Timing.Now().Sub(from); passed < 10*100*time.Millisecond {
			t.Errorf("the site went on by %v", passed)
		}
	})
}

// A tool turns a tray off right before the instant, once that is chosen, so that its link is up still at the other. That is
// how the site was, and after a restore it goes on from there.
func TestTakeAmidWhatFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		a := r.nodes["a"]
		a.when("schedule", func(nth int) {
			if nth == 1 { // of the snapshot: its instant is chosen
				press(a.Node)
			}
		})
		snap := r.taken()
		equal(t, "a's host in it", r.shot(snap, "a").State[fake.HostPower].Text, "off")
		equal(t, "b's width in it", r.shot(snap, "b").State["nv0.link-width"].Text, "2")
		press(a.Node)
		r.pass()
		r.forget()
		r.must(r.Restore(t.Context(), snap))
		r.pass()
		equal(t, "the widths", []string{r.width("a"), r.width("b")}, []string{"0", "0"})
		told, _ := r.events()
		equal(t, "told", told, []string{"restored"})
	})
}

// What was asked for before is in it, and what is asked for meanwhile comes after it.
func TestTakeWhileActsAreUnderWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		go r.act(0, cable(true))
		time.Sleep(10 * time.Millisecond) // or the next act would be of the same instant, and wait
		r.nodes["a"].when("entries", func(int) { go r.act(0, leak(facts.LeakSmall)); synctest.Wait() })
		snap := r.taken()
		equal(t, "a's width in it", r.shot(snap, "a").State["nv0.link-width"].Text, "0")
		want := []facts.Act{cable(true), leak(facts.LeakSmall)}
		if got := snap.Site.Facts.Acts; !reflect.DeepEqual(got, want) {
			t.Errorf("its acts are %+v", got)
		}
		equal(t, "b's health in it", r.shot(snap, "b").State["leak0.health"].Text, "warning")
	})
}

// A node that was late may be in time when it is told earlier or asked again, and nobody has to ask the site twice for that.
func TestTakeAgainAfterANodeWasLate(t *testing.T) {
	for _, c := range []struct {
		name  string
		does  func(b *tool)
		shots int
	}{
		// The third is too early and the fourth is not, whether or not the time that it takes to reach b is measured by then.
		{"it needs longer to be told than an act is given", func(b *tool) { b.Delay(1050*time.Millisecond, 0) }, 4},
		{"it stalls at the instant, twice", func(b *tool) { b.late = 2 }, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := start(t)
				c.does(r.nodes["b"])
				snap := r.taken()
				equal(t, "the snapshots that a took", r.nodes["a"].shots(), c.shots)
				equal(t, "the nodes in it", slices.Sorted(maps.Keys(snap.Nodes)), []string{"a", "b", "s", "t"})
				equal(t, "its doubts", len(snap.Doubts), 0)
			})
		})
	}
}

// A node refuses, or comes too late each time, and there is no snapshot. The others are as they were.
func TestTakeThatOneNodeFails(t *testing.T) {
	for _, c := range []struct {
		name  string
		does  func(b *tool)
		word  string
		shots int // that the others took
	}{
		{"it refuses", func(b *tool) { b.RefuseSnapshots("snapshot-host-on") }, "snapshot-host-on", 1},
		{"it is slow", func(b *tool) { b.Delay(1500*time.Millisecond, 0) }, "late", 4},
		{"it stalls at each instant", func(b *tool) { b.late = 100 }, "late", 4},
		{"it ends after the instant", func(b *tool) { b.when("taken", func(int) { b.Restart() }) }, "not-taken", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := start(t)
				c.does(r.nodes["b"])
				_, err := r.Take(t.Context())
				r.refused("the snapshot", err, NoSnapshot, map[string]string{"b": c.word})
				equal(t, "the snapshots that a took", r.nodes["a"].shots(), c.shots)
				equal(t, "the scale", r.Timing.Scale(), 1.)
				b := r.nodes["b"]
				b.late = 0
				b.RefuseSnapshots("")
				b.Delay(0, 0)
				b.when("taken", nil)
				time.Sleep(5 * time.Second)
				if doubts, _ := r.Site.Log.Doubts(); slices.Contains(doubts, events.NodeFailed) {
					t.Errorf("a snapshot that a node refused is a failure of the node: %q", doubts)
				}
				r.taken()
			})
		})
	}
}

// What stands in the way before anything is changed.
func TestRefusedAtFirst(t *testing.T) {
	bare := func(name string, c *fake.Config) { c.Bare = name == "a" }
	guest := func(name string, c *fake.Config) { c.Guest = name != "s" && name != "t" }
	none := func(string, *fake.Config) {}
	for _, c := range []struct {
		name   string
		config func(string, *fake.Config)
		before func(r *rig)
		reason string
		of     map[string]string
	}{
		{"a node that has none", bare, nil, NoSnapshot, map[string]string{"a": "no-act"}},
		{"nodes with a guest", guest, nil, ScaleRefused, map[string]string{"a": "host-vm-clock", "b": "host-vm-clock"}},
		{"one that is silent", none, func(r *rig) { r.nodes["b"].Silence() }, NoSnapshot, map[string]string{"b": "no-answer"}},
		{"one whose is too big", none, func(r *rig) {
			r.nodes["a"].fail("snapshot", nodeapi.ErrTooBig)
			r.nodes["a"].fail("taken", nodeapi.ErrTooBig)
		}, NoSnapshot,
			map[string]string{"a": "too-big"}},
		{"one that is lost", none, func(r *rig) { r.nodes["b"].Silence(); time.Sleep(time.Minute) }, NotJoined,
			map[string]string{"b": "lost"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				snap := start(t).taken()
				r := start(t, c.config)
				if c.before != nil {
					c.before(r)
				}
				r.forget()
				_, err := r.Take(t.Context())
				r.refused("a snapshot", err, c.reason, c.of)
				of := maps.Clone(c.of)
				if of["a"] == "no-act" {
					of["a"] = "refused" // it is asked for a snapshot of now
				}
				r.refused("a restore", r.Restore(t.Context(), snap), c.reason, of)
				if told, changed := r.events(); len(told) > 0 && c.reason != NoSnapshot || len(changed) > 0 {
					t.Errorf("told of %q and %+v", told, changed)
				}
				equal(t, "the scale", r.Timing.Scale(), 1.)
				equal(t, "restores", r.nodes["a"].count("restore"), 0)
				if r.Half() != nil {
					t.Error("it is half restored")
				}
			})
		})
	}
}

// A node that takes a request and never answers costs its patience, and the site goes on after it.
func TestTakeWithANodeThatHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.nodes["b"].when("taken", func(int) { r.nodes["b"].Delay(time.Hour, 0) })
		from := time.Now()
		_, err := r.Take(t.Context())
		r.refused("a snapshot", err, NoSnapshot, map[string]string{"b": "no-answer"})
		if took := time.Since(from); took < patience || took > 3*patience {
			t.Errorf("it took %v", took)
		}
		equal(t, "the scale", r.Timing.Scale(), 1.)
	})
}

func TestTakeWithAnActOfSomebodyElse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"].Node
		c, _ := a.Clock(t.Context())
		_, err := a.Schedule(t.Context(), c.Now.Add(time.Hour),
			nodeapi.Act{Name: "machine-button", Body: map[string]string{"computer": "host"}})
		r.must(err)
		_, err = r.Take(t.Context())
		r.refused("a snapshot", err, ActScheduled, map[string]string{"a": "pending"})
		equal(t, "the scale", r.Timing.Scale(), 1.)

		r.nodes["a"].when("cancel", func(int) { // somebody else is quicker
			all, _ := a.Entries(t.Context())
			r.must(a.Cancel(t.Context(), all[len(all)-1].ID))
		})
		r.must(r.Restore(t.Context(), snap))
		all, _ := a.Entries(t.Context())
		if last := all[len(all)-1]; last.State != nodeapi.Cancelled {
			t.Errorf("after a restore the act is %+v", last)
		}
	})
}

// A node stops answering as it is to take its snapshot. The site stands, and nobody makes it look whole.
func TestHalfRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.must(r.SetScale(t.Context(), 2))
		snap := r.taken()
		r.act(0, bus(true))
		r.act(time.Hour, cable(true))
		r.pass()
		b := r.nodes["b"]
		b.when("restore", func(int) { b.Silence() })
		wrong := map[string]string{"b": "no-answer"}
		r.refused("the restore", r.Restore(t.Context(), snap), HalfRestored, wrong)
		b.Answer()
		b.when("restore", nil)
		r.forget()
		time.Sleep(time.Minute)
		equal(t, "half", r.Half(), wrong)
		equal(t, "a's power", r.holds("a")[fake.NodePower].Text, "main")
		equal(t, "b's power", r.holds("b")[fake.NodePower].Text, "ac-off")
		equal(t, "acts on nodes", r.told(), map[string][]string{})
		equal(t, "the scale", r.Timing.Scale(), 0.)
		r.refused("a scale", r.SetScale(t.Context(), 1), HalfRestored, wrong)
		_, err := r.Take(t.Context())
		r.refused("a snapshot", err, HalfRestored, wrong)
		if _, err := r.Keeper.Act(t.Context(), time.Time{}, bus(false)); !errors.Is(err, reconcile.ErrHalf) {
			t.Errorf("an act: %v", err)
		}

		b.when("restore", func(int) { b.Silence() })
		r.refused("the same again", r.Restore(t.Context(), snap), HalfRestored, wrong)
		b.Answer()
		b.when("restore", nil)
		time.Sleep(time.Minute)
		r.must(r.Restore(t.Context(), snap))
		if half := r.Half(); half != nil {
			t.Errorf("still half: %v", half)
		}
		equal(t, "the scale at last", r.Timing.Scale(), 2.)
		equal(t, "b's power at last", r.holds("b")[fake.NodePower].Text, "main")
		r.act(0, cable(true))
		equal(t, "the width once an act was done", r.width("b"), "0")
	})
}

// What is kept says that the site is half restored for as long as some nodes may be and others not.
func TestKeptAsItIsRestored(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		var half atomic.Bool
		r.Keeper.Keep(func(k reconcile.Kept) error { half.Store(k.Half); return nil })
		a := r.nodes["a"]
		for name, refusal := range map[string]error{"one that is done": nil,
			"one that every node refuses": &nodeapi.Refusal{Status: 400, Reason: "not-snapshot"}} {
			during := false
			for _, n := range r.nodes {
				n.fail("restore", refusal)
			}
			a.when("restore", func(int) { during = half.Load() })
			if err := r.Restore(t.Context(), snap); (err != nil) != (refusal != nil) {
				t.Fatalf("%s: %v", name, err)
			}
			time.Sleep(time.Second)
			if !during || half.Load() {
				t.Errorf("%s: it was kept as half restored %v meanwhile, and %v after it", name, during, half.Load())
			}
		}
	})
}

// A site that became the snapshot and cannot go on is told as that, and the next restore has it go on at the scale it had.
func TestRestoredAndStanding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.must(r.SetScale(t.Context(), 2))
		snap := r.taken()
		r.act(0, bus(true))
		r.pass()
		a := r.nodes["a"]
		a.when("restore", func(int) {
			a.fail("clock-scale", &nodeapi.Refusal{Status: 400, Reason: "bad-scale"})
		})
		r.refused("the restore", r.Restore(t.Context(), snap), SiteStands, map[string]string{"a": "bad-scale"})
		equal(t, "the scale", r.Timing.Scale(), 0.)
		equal(t, "half", r.Half(), map[string]string(nil))
		equal(t, "a's power", r.holds("a")[fake.NodePower].Text, "main")
		a.when("restore", nil)
		a.fail("clock-scale", nil)
		r.must(r.Restore(t.Context(), snap))
		equal(t, "the scale at last", r.Timing.Scale(), 2.)
	})
}

// A run that begins while the site is half restored is taken up, so that another restore can reach it.
func TestHalfRestoredTakesANewRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		press(r.nodes["b"].Node)
		r.pass()
		snap := r.taken()
		b := r.nodes["b"]
		b.when("restore", func(int) { b.when("machine", func(int) { b.Restart() }) })
		r.refused("a node that ends", r.Restore(t.Context(), snap), HalfRestored, map[string]string{"b": "moved"})
		b.when("restore", nil)
		b.when("machine", nil)
		time.Sleep(time.Minute)
		c, _ := b.Clock(t.Context())
		equal(t, "the scale of the new run", c.Scale, 0.)
		equal(t, "it is told nothing, and holds", r.width("b"), "2")
		r.must(r.Restore(t.Context(), snap))
		equal(t, "the width at b", r.width("b"), "0")
	})
}

func TestNodesThatRefuse(t *testing.T) {
	refusal := &nodeapi.Refusal{Status: 400, Reason: "not-snapshot"}
	for _, c := range []struct {
		name   string
		nodes  []string
		before func(r *rig, snap *Snapshot)
		half   map[string]string // nil where the site is whole after it
	}{
		{"one", []string{"a"}, nil, map[string]string{"a": "not-snapshot"}},
		{"all", []string{"a", "b", "s", "t"}, nil, nil},
		{"all, and a took it once", []string{"b", "s", "t"}, func(r *rig, _ *Snapshot) {
			a := r.nodes["a"]
			a.when("restore", func(nth int) {
				if nth == 1 {
					time.Sleep(nudgeWait + time.Millisecond)
				} else {
					a.fail("restore", refusal)
				}
			})
		}, map[string]string{"a": "not-snapshot", "b": "not-snapshot", "s": "not-snapshot", "t": "not-snapshot"}},
		{"all, and a's clock was moved on", []string{"a", "b", "s", "t"}, func(r *rig, _ *Snapshot) {
			r.nodes["a"].when("restore", func(int) { time.Sleep(nudgeWait + time.Millisecond) })
		}, map[string]string{"a": "not-snapshot", "b": "not-snapshot", "s": "not-snapshot", "t": "not-snapshot"}},
		{"all of a half restored site", []string{"a", "s", "t"}, func(r *rig, snap *Snapshot) {
			r.nodes["b"].fail("restore", refusal)
			r.refused("the first", r.Restore(r.Context(), snap), HalfRestored, map[string]string{"b": "not-snapshot"})
		}, map[string]string{"b": "not-snapshot"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := start(t)
				snap := r.taken()
				if c.before != nil {
					c.before(r, snap)
				}
				for _, name := range c.nodes {
					r.nodes[name].fail("restore", refusal)
				}
				of := map[string]string{"a": "not-snapshot"}
				if c.name != "one" {
					of = map[string]string{"a": "not-snapshot", "b": "not-snapshot", "s": "not-snapshot", "t": "not-snapshot"}
				}
				reason, scale := NotRestored, 1.
				if c.half != nil {
					reason, scale = HalfRestored, 0.
				}
				r.refused("the restore", r.Restore(t.Context(), snap), reason, of)
				equal(t, "the scale", r.Timing.Scale(), scale)
				equal(t, "half", r.Half(), c.half)
			})
		})
	}
}

// All are asked before the first is changed, or else the site even stands.
func TestANodeThatWouldRefuse(t *testing.T) {
	for _, c := range []struct{ taken, now, says string }{
		{"v0.16.1", "v0.17.0", "b (not-snapshot): the snapshot is of tyto v0.16.1, and the nodes run v0.17.0"},
		{"v0.16.1", "v0.16.1", "b (not-snapshot): the snapshot is of tyto v0.16.1"},
		{"", "v0.16.1", "b (not-snapshot)"}, // as before a file had it
	} {
		synctest.Test(t, func(t *testing.T) {
			r := start(t)
			r.Tyto = c.taken
			snap := r.taken()
			r.Tyto = c.now
			r.act(0, bus(true))
			r.pass()
			r.nodes["b"].fail("restorable", &nodeapi.Refusal{Status: 400, Reason: "not-snapshot"})
			for _, n := range r.nodes {
				n.when("clock-scale", func(int) { t.Error("a node was made to stand") })
				n.when("restore", func(int) { t.Error("a node was given its part") })
			}
			err := r.Restore(t.Context(), snap)
			r.refused("the restore", err, NotRestored, map[string]string{"b": "not-snapshot"})
			if !strings.HasSuffix(err.Error(), c.says) {
				t.Errorf("it says %q, want %q at the end", err, c.says)
			}
			equal(t, "half", r.Half(), map[string]string(nil))
			equal(t, "a's power", r.holds("a")[fake.NodePower].Text, "ac-off")
		})
	}
}

// Of a node that is attached nobody knows the tyto here, and parliament's own would be a wrong answer.
func TestAnAttachedNodeHasNoVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.Tyto = "v0.16.1"
		plan := *r.Plan // the keeper reads the other one all the while
		plan.Enclosures = maps.Clone(plan.Enclosures)
		b := plan.Enclosures["b"]
		b.Attach = "tray:9443"
		plan.Enclosures["b"], r.Plan = b, &plan
		nodes := r.taken().Nodes
		equal(t, "a's tyto", nodes["a"].Tyto, "v0.16.1")
		equal(t, "b's tyto", nodes["b"].Tyto, "")
	})
}

// In a pause a request that is answered after a delay never ends, and a node takes no snapshot under it.
func TestRestoreBehindARequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		press(r.nodes["a"].Node)
		r.pass()
		r.nodes["a"].Occupy(90 * time.Second)
		r.must(r.Restore(t.Context(), snap))
		equal(t, "a's host", r.holds("a")[fake.HostPower].Text, "on")
		r.forget()
		r.act(0, bus(true))
		r.pass()
		told, _ := r.events()
		equal(t, "told, as a's clock is taken afresh", told, []string(nil))
	})
}

// The advance that lets a restore through may land after it, and the site is not to have what that set off.
func TestANudgeThatIsLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"]
		slow := true
		a.when("restore", func(int) {
			if slow {
				slow = false
				time.Sleep(nudgeWait + time.Millisecond)
			}
		})
		a.when("clock-advance", func(int) {
			time.Sleep(time.Second)
			a.Store("set off by the advance") // which no machine state shows
		})
		r.must(r.Restore(t.Context(), snap))
		time.Sleep(time.Minute)
		equal(t, "advances", a.count("clock-advance"), 1)
		if s, _ := a.Node.Snapshot(t.Context()); strings.Contains(string(s), "set off") {
			t.Errorf("a holds %s", s)
		}
	})
}

// What a tool does to a node right after that took its snapshot is of after the restore, and is followed.
func TestAToolActsWithinARestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"]
		a.when("machine", func(int) { press(a.Node) })
		r.must(r.Restore(t.Context(), snap))
		equal(t, "restores of a", a.count("restore"), 1)
		a.when("machine", nil)
		r.pass()
		equal(t, "the widths", []string{r.width("a"), r.width("b")}, []string{"0", "0"})
	})
}

// A shelf whose node is gone gives what it gave last, and the snapshot remembers what that was.
func TestAnEnclosureWithoutANode(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		press(r.nodes["s"].Node)
		r.pass()
		r.Keeper.Leave("s")
		r.Keeper.Leave("t")
		r.pass()
		file := filepath.Join(t.TempDir(), "s")
		r.must(Write(file, giving(r.taken())))

		r = start(t)
		snap, err := r.Read(file)
		r.must(err)
		r.must(r.Restore(t.Context(), snap))
		state := r.Keeper.State()
		equal(t, "s", state.Enclosures["s"].State, reconcile.Absent)
		equal(t, "who feeds the bus", state.Facts.Buses["bar"].Shares, map[string]float64{"t": 0})

		r.Keeper.Leave("a")
		r.refused("a site without a", r.Restore(t.Context(), snap), NotJoined, map[string]string{"a": "absent"})
	})
}

func TestDoubts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		good := r.taken()
		r.Config.Log.Append(events.Event{Kind: events.Late})
		bad := r.taken()
		equal(t, "of one that was late", bad.Doubts, []string{"late"})
		a := r.nodes["a"]
		a.when("taken", func(int) { r.Keeper.Accept(r.Config.Log.Last()) })
		equal(t, "of one that is accepted after the instant", r.taken().Doubts, []string{"late"})
		a.when("taken", nil)
		r.Config.Log.Append(events.Event{Kind: events.ForeignScale})
		r.must(r.Restore(t.Context(), good))
		now, before := r.Config.Log.Doubts()
		equal(t, "after a restore of a good one", [][]string{now, before}, [][]string{nil, {"foreign-scale", "late"}})
		r.must(r.Restore(t.Context(), bad))
		now, _ = r.Config.Log.Doubts()
		equal(t, "after a restore of a bad one", now, []string{"late"})
	})
}

// A node that refused an act, or said that it did it and did not, is not asked again because of a restore. Once the key changes
// the second is.
func TestRefusedStaysRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		told []string
	}{{"refused", nil}, {"stuck", []string{"machine-condition"}}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := start(t, func(name string, n *fake.Config) {
					if name == "a" && c.name == "refused" {
						n.Detectors = nil
					}
				})
				a := r.nodes["a"]
				if c.name == "stuck" {
					a.fail("machine-condition", nil)
					r.act(0, facts.Act{Leak: &facts.LeakAct{Place: "a", Size: facts.LeakSmall}})
				}
				time.Sleep(3 * time.Second)
				snap := r.taken()
				r.act(0, facts.Act{Leak: &facts.LeakAct{Place: "a", Size: facts.LeakLarge}}) // its return is not due to a either
				time.Sleep(3 * time.Second)
				r.forget()
				r.must(r.Restore(t.Context(), snap))
				time.Sleep(time.Minute)
				equal(t, "acts on nodes", r.told(), map[string][]string{})
				differs := r.Keeper.State().Enclosures["a"].Differs
				if len(differs) != 1 || !differs[0].Refused {
					t.Errorf("a differs in %+v", differs)
				}
				a.Set("leak0.health", nodeapi.Value{Text: "critical"})
				r.pass()
				equal(t, "acts on a once the key changed", r.told()["a"], c.told)
			})
		})
	}
}

func TestOtherRoost(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		for name, change := range map[string]func(*Node){
			"another roost":   func(n *Node) { n.Roost = "z" },
			"another capture": func(n *Node) { n.Captures = map[string]string{"c": "z"} },
		} {
			snap := r.taken()
			n := snap.Nodes["a"]
			change(&n)
			snap.Nodes["a"] = n
			r.refused(name, r.Restore(t.Context(), snap), OtherRoost, map[string]string{"a": "other"})
		}
		snap := r.taken()
		n := snap.Nodes["a"]
		n.Captures["of a level that it is not at"] = "z"
		snap.Nodes["a"] = n
		r.must(r.Restore(t.Context(), snap))
	})
}

func TestOneAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		var wg sync.WaitGroup
		for i := range 12 {
			wg.Go(func() {
				var err error
				switch i % 3 {
				case 0:
					_, err = r.Take(t.Context())
				case 1:
					err = r.Restore(t.Context(), snap)
				default:
					err = r.SetScale(t.Context(), 3)
				}
				if err != nil {
					t.Error(i, err)
				}
			})
		}
		wg.Wait()
		equal(t, "the scale", r.Timing.Scale(), 3.)
	})
}

// The site ends in the middle of either. The nodes that do not end with it are not left standing by a snapshot.
func TestTheSiteEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"]
		ctx, end := context.WithCancel(t.Context())
		a.when("taken", func(int) { end() })
		if _, err := r.Take(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("a snapshot: %v", err)
		}
		c, _ := a.Clock(t.Context())
		equal(t, "a's scale", c.Scale, 1.)

		ctx, end = context.WithCancel(t.Context())
		a.when("restore", func(int) { end() })
		if err := r.Restore(ctx, snap); !errors.Is(err, context.Canceled) || r.Half() == nil {
			t.Errorf("a restore: %v, half %v", err, r.Half())
		}

		ctx, end = context.WithCancel(t.Context())
		a.when("restore", nil)
		was := r.End
		r.End = func(names []string, restore func() bool) { was(names, restore); end() }
		delete(snap.Nodes, "b")
		snap.Site.Facts.Gone = map[string]facts.Reading{"b": nil}
		r.must(r.Restore(ctx, snap))
		if c, _ := a.Clock(t.Context()); ctx.Err() == nil || c.Scale != 1 {
			t.Errorf("after one that was done as the site ended a goes at %v", c.Scale)
		}
	})
}

// join gives an enclosure without a node one, and does not wait until it was read.
func (r *rig) join(name string) {
	c := fake.Config{Feed: "feed-a", Links: map[string]int{"nv0": 2, "nv1": 2}, Detectors: []string{"leak0"}}
	n := &tool{Node: fake.New(r.Clock, c), on: map[string]func(int){}, nth: map[string]int{}, fails: map[string]error{}}
	ended, cancel := context.WithCancel(r.Context())
	cancel()
	_ = r.Keeper.Join(ended, reconcile.Newcomer{Enclosure: name, API: n, Incarnation: 2, Asked: true})
}

// b has no node in the snapshot. Whenever it got one since, a restore ends that, and a follower of the events learns of it.
func TestRestoreEndsANode(t *testing.T) {
	for _, c := range []struct {
		name string
		on   string // the request of a's on which b's node joins, "" for before the restore
	}{{"there before", ""}, {"read before the hold", "snapshot"}, {"joined in the hold", "restore"}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := start(t)
				r.Keeper.Leave("b")
				r.pass()
				snap := r.taken()
				join := func() { r.join("b"); time.Sleep(200 * time.Millisecond) }
				if c.on == "" {
					join()
				} else {
					r.nodes["a"].when(c.on, func(nth int) {
						if nth == 1 {
							join()
						}
					})
				}
				r.must(r.Restore(t.Context(), snap))
				r.pass()
				equal(t, "who was ended", r.ended, []string{"b"})
				equal(t, "b", r.Keeper.State().Enclosures["b"].State, reconcile.Absent)
				equal(t, "a's width", r.width("a"), "0")
				evs := r.Config.Log.After(0, 10000).Events
				from := slices.IndexFunc(evs, func(e events.Event) bool { return e.Kind == events.Restored })
				lost := evs[from+1]
				equal(t, "after the restore came", []any{lost.Kind, lost.Enclosure, lost.Value, lost.Source.Incarnation},
					[]any{events.Lost, "b", "exited", 2})
				told, _ := r.events()
				want := []string{"restored", "lost b =exited"}
				if c.on != "restore" {
					want = append([]string{"back b =new-run"}, want...)
				}
				equal(t, "told", told, want)
				if c.on != "restore" && !slices.ContainsFunc(evs[from:], func(e events.Event) bool {
					return e.Kind == events.Fact && e.Key == "link/a/nv0" && e.Value == "down"
				}) {
					t.Errorf("nobody was told that the link is down, only %+v", evs[from:])
				}
			})
		})
	}
}

// A node that is restored while its clock runs is ahead of the others, so one that missed the pause is made to stand first.
func TestANodeThatMissesThePause(t *testing.T) {
	for _, c := range []struct {
		name  string
		again bool
	}{{"and answers again", true}, {"and hangs", false}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := start(t)
				r.Config.Log.Append(events.Event{Kind: events.Late})
				snap := r.taken()
				snap.Doubts = nil
				b, scale := r.nodes["b"], -1.
				b.when("clock-scale", func(nth int) {
					if nth == 1 {
						b.Silence()
						if c.again {
							time.AfterFunc(10*time.Millisecond, b.Answer)
						}
					}
				})
				b.when("restore", func(int) { is, _ := b.Clock(t.Context()); scale = is.Scale })
				err := r.Restore(t.Context(), snap)
				now, before := r.Config.Log.Doubts()
				if c.again {
					r.must(err)
					equal(t, "b's scale as it was restored", scale, 0.)
					equal(t, "the doubts", [][]string{now, before}, [][]string{{"missed"}, {"late"}})
					return
				}
				r.refused("the restore", err, NotRestored, map[string]string{"b": "no-answer"})
				equal(t, "restores of a", r.nodes["a"].count("restore"), 0)
				equal(t, "the scale", r.Timing.Scale(), 1.)
				equal(t, "it is whole", r.Half() == nil, true)
			})
		})
	}
}

// A node that takes long for its snapshot gets it nevertheless, and its clock is moved no more than while nobody knew better.
func TestASlowRestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"]
		r.must(r.SetScale(t.Context(), 0))
		before, _ := a.Clock(t.Context())
		a.when("restore", func(int) { time.Sleep(2500 * time.Millisecond) })
		r.must(r.Restore(t.Context(), snap))
		after, _ := a.Clock(t.Context())
		equal(t, "restores of a", a.count("restore"), 2)
		equal(t, "a's clock moved", after.Now.Sub(before.Now), 2*time.Minute)
	})
}

// A snapshot of another firmware level has the node change its level, and so its life, before it answers.
func TestARestoreThatBeginsANewLife(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"]
		a.when("machine", func(nth int) {
			if nth == 1 {
				a.NewLife()
			}
		})
		r.forget()
		r.must(r.Restore(t.Context(), snap))
		press(a.Node)
		r.pass()
		told, changed := r.events()
		equal(t, "told", told, []string{"restored"})
		if !slices.ContainsFunc(changed, func(e events.Event) bool {
			return e.Enclosure == "a" && e.Key == fake.HostPower && e.Value == "off" && e.Source.Life == 1
		}) {
			t.Errorf("a is not followed in its new life, there came %+v", changed)
		}
	})
}

// A run that began since the keeper last read the node is not what the keeper knows.
func TestANewRunWithinARestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		b := r.nodes["b"]
		b.when("restore", func(nth int) { b.Restart() })
		r.refused("the restore", r.Restore(t.Context(), snap), HalfRestored, map[string]string{"b": "moved"})
	})
}

// What is asked of the site while it is restored is done after that, and not lost in it.
func TestAnActWithinARestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a, reads, done := r.nodes["a"], -1, make(chan error, 1)
		r.nodes["b"].when("restore", func(nth int) {
			a.when("changes", nil)
			go func() { _, err := r.Keeper.Act(t.Context(), time.Time{}, bus(true)); done <- err }()
			time.Sleep(900 * time.Millisecond)
			reads = a.count("changes")
		})
		r.must(r.Restore(t.Context(), snap))
		r.must(<-done)
		r.pass()
		equal(t, "reads of a meanwhile", reads, 0)
		equal(t, "the bus is broken", r.Keeper.State().Facts.Buses["bar"].Broken, true)
		equal(t, "a's power", r.holds("a")[fake.NodePower].Text, "ac-off")
	})
}

// A read that was under way as the restore began shows what was before it.
func TestAReadUnderWayAsARestoreBegins(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		a := r.nodes["a"]
		a.when("changes read", func(nth int) {
			if nth == 1 {
				time.Sleep(time.Second)
			}
		})
		a.when("changes", func(nth int) {
			if nth == 1 {
				press(a.Node)
			}
		})
		a.Set("noise", nodeapi.Value{Text: "1"}) // which has it read
		time.Sleep(reconcile.DefaultPace.Every)
		r.must(r.Restore(t.Context(), snap))
		r.pass()
		evs := r.Config.Log.After(0, 10000).Events
		evs = evs[slices.IndexFunc(evs, func(e events.Event) bool { return e.Kind == events.Restored }):]
		var host []string
		for _, e := range evs {
			if e.Enclosure == "a" && e.Key == fake.HostPower {
				host = append(host, e.Value)
			}
		}
		equal(t, "a's host since", host, []string{"on"})
	})
}

// The nodes of a snapshot are those that the site has at its instant.
func TestTakeWhileANodeComesOrGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		r.nodes["a"].when("entries", func(int) { r.Keeper.Leave("b") })
		snap := r.taken()
		_, there := snap.Nodes["b"]
		_, gone := snap.Site.Facts.Gone["b"]
		equal(t, "b has a node, and is gone", []bool{there, gone}, []bool{false, true})
		r.nodes["a"].when("entries", func(int) {
			b := fake.New(r.Clock, fake.Config{})
			b.Delay(time.Second, 0)
			_, err := r.Keeper.Add(reconcile.Newcomer{Enclosure: "b", API: b, Incarnation: 2})
			r.must(err)
		})
		_, err := r.Take(t.Context())
		r.refused("with one that joins", err, NotJoined, map[string]string{"b": "joining"})
	})
}

// A plug that is out has the rest of its way before it after a restore, in the same run and in another, and a port that only a
// move since then was about is as it was.
func TestTakeWithinAMove(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		link := func(to string, loss *float64, delay *duration.Duration) facts.Act {
			a := &facts.LinkAct{Link: "a/nv0", Loss: loss, Delay: delay}
			if to != "" {
				a.To = &to
			}
			return facts.Act{Link: a}
		}
		begin := func() *rig {
			s := demo()
			shelf := s.Kinds["shelf"]
			shelf.Ports = map[string]int{"p0": 2}
			s.Kinds["shelf"] = shelf
			return startOf(t, s, func(_ string, c *fake.Config) {
				if c.Links == nil {
					c.Links = map[string]int{"p0": 2}
				}
			})
		}
		first := begin()
		first.act(0, link("", new(0.25), nil))
		first.act(0, link("", nil, new(duration.Of(2*time.Millisecond))))
		first.act(0, link("b/nv1", nil, nil))
		first.pass()
		file := filepath.Join(t.TempDir(), "s")
		first.must(Write(file, giving(first.taken())))
		time.Sleep(5 * time.Second)
		first.act(0, link("s/p0", nil, nil))
		time.Sleep(5 * time.Second)

		for what, r := range map[string]*rig{"the same run": first, "another": begin()} {
			snap, err := r.Read(file)
			r.must(err)
			r.must(r.Restore(t.Context(), snap))
			is := func(when string, up bool, ports ...string) {
				t.Helper()
				l := r.Keeper.State().Facts.Links[0]
				want := facts.Cable{To: "b/nv1", Loss: 0.25, Delay: duration.Of(2 * time.Millisecond)}
				if l.Up != up || l.Cable != want {
					t.Errorf("%s, %s: the link is %+v", what, when, l)
				}
				a, b := r.holds("a"), r.holds("b")
				equal(t, what+", "+when, []string{a["nv0.link-width"].Text, a["nv1.link-width"].Text,
					b["nv0.link-width"].Text, b["nv1.link-width"].Text, r.holds("s")["p0.link-width"].Text}, ports)
			}
			is("at once", false, "0", "0", "0", "0", "0")
			time.Sleep(2 * time.Second)
			is("once it is in", true, "2", "0", "0", "2", "0")
			doubts, _ := r.Config.Log.Doubts()
			equal(t, what+": doubts", doubts, []string(nil))
			r.stop()
		}
	})
}
