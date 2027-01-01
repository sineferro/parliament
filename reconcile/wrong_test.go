// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// fails has a node's schedule do an act that nobody can, behind the back of the site.
func fails(t *testing.T, n *fake.Node) {
	t.Helper()
	bad := nodeapi.Act{Name: "machine-ac-loss", Body: map[string]any{"feed": "nobody's"}}
	if _, err := n.Schedule(t.Context(), time.Time{}, bad); err != nil {
		t.Fatal(err)
	}
}

// faults is what went wrong in a node, and what the run is doubted for.
func (r *rig) faults(name string) []any {
	s := r.k.State()
	return []any{s.Enclosures[name].Failed, s.Doubts}
}

func TestWhatWentWrongInANode(t *testing.T) {
	failed, none := []any{[]string{nodeapi.ScheduleFailed}, []string{"node-failed"}}, []any{[]string(nil), []string(nil)}
	run(t, nil, func(r *rig) {
		r.want("at first", r.faults("a"), none)
		fails(t, r.a)
		r.passes(3)
		r.want("told", r.told(), []string{"node-failed a scheduleFailed=1"})
		r.want("after a failure", r.faults("a"), failed)
		r.want("the other node", r.k.State().Enclosures["b"].Failed, []string(nil))

		since := r.log.Last()
		fails(t, r.a)
		r.passes(1)
		r.want("told of another before the first is accepted", r.told(), []string(nil))
		r.k.Accept(since - 1)
		r.want("accepted by an older status", r.faults("a"), failed)
		r.k.Accept(since) // which wakes the node: what it told of since is told as new
		r.passes(3)
		r.want("told of what the status did not have", r.told(),
			[]string{"accepted  =node-failed", "node-failed a scheduleFailed=2"})
		r.want("accepted, and failed again", r.faults("a"), failed)

		r.k.Accept(r.log.Last())
		r.a.NewLife()
		r.passes(3)
		r.want("after a crash", r.faults("a"), []any{[]string{NewLife}, []string{"node-failed"}})
		r.k.Accept(r.log.Last())
		r.passes(3)
		r.want("once that is accepted", r.faults("a"), none)

		r.events()
		r.a.Restart()
		fails(t, r.a)
		r.passes(3)
		r.want("told of another run", r.told(), []string{"back a =new-run", "new-run a", "node-failed a scheduleFailed=1"})
	})
}

// What went wrong is of the run that it went wrong in, by the same seed too, and is told after that has begun.
func TestWhatWentWrongInANewRun(t *testing.T) {
	anew := []string{"back a =new-run", "new-run a", "node-failed a scheduleFailed=1"}
	same := func(_ *rig, _ *site.Site, a, _ *fake.Config) { a.Seed = "0a1b" }
	run(t, same, func(r *rig) {
		r.act(cable(true))
		r.act(cable(false))
		fails(t, r.a)
		r.passes(3)
		r.want("told", r.told(), anew[2:])
		r.k.Accept(r.log.Last())
		r.a.Restart()
		fails(t, r.a)
		r.passes(3)
		r.want("told of the next run", r.told(), append([]string{"accepted  =node-failed"}, anew...))
	})
	run(t, nil, func(r *rig) {
		began := false
		r.join("a", &odd{Node: r.a, changes: func(after uint64) nodeapi.Changes {
			c, _ := r.a.Changes(r.Context(), after)
			if after > 0 && !began { // before it is asked for its status
				began = true
				r.a.Restart()
				fails(t, r.a)
			}
			return c
		}}, 2)
		r.told()
		r.touch(2)
		r.passes(5)
		r.want("told of one that begins within a read", r.told(), anew)
	})
}

// A restore replaces what went wrong, and what the node goes on to list is not told of again. The next site knows it too.
func TestWhatWentWrongGoesOn(t *testing.T) {
	s := demo()
	run(t, nil, func(r *rig) {
		k := r.keeps()
		fails(t, r.a)
		fails(t, r.b)
		r.passes(2)
		saved, was := r.saves(), r.k.State().Enclosures
		r.next(s, k.kept(), func(r *rig) {
			r.want("in the next run, before a node is read", r.faults("a"),
				[]any{[]string{nodeapi.ScheduleFailed}, []string{"cut-short", "node-failed"}})
			r.k.Accept(r.log.Last())
			r.events()
			r.join("a", r.a, 1)
			r.passes(3)
			r.want("told in the next run", r.told(), []string(nil))
		})
		nodes := map[string]Restored{}
		for name, n := range map[string]*fake.Node{"a": r.a, "b": r.b} {
			m, _ := n.Machine(r.Context())
			nodes[name] = Restored{was[name].Seed, m}
		}
		r.k.Restore(saved, nil, r.log.Last(), nodes)
		seq := r.log.Last()
		r.passes(3)
		r.want("after a restore", r.faults("a"), []any{[]string(nil), []string(nil)})
		r.want("told after it", r.whose(seq, events.NodeFailed), map[string]int{})
	})
}

// A life that somebody asked for by the site is no fault, and the next one that nobody asked for is.
func TestALevelIsNoFault(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.want("done", r.give(to(fake.Level, `{"bundle":"b2"}`, "a"))["a"].Done, true)
		r.passes(2)
		told := r.told()
		slices.Sort(told) // the node may be read as it begins anew, before its answer to the act is here
		r.want("told", told, []string{"back a =new-life", "operator a level="})
		r.want("after a level", r.faults("a"), []any{[]string(nil), []string(nil)})
		r.a.NewLife()
		r.passes(1)
		r.want("after a crash", r.faults("a"), []any{[]string{NewLife}, []string{"node-failed"}})
	})
	run(t, nil, func(r *rig) {
		r.want("done", r.give(to(fake.Level, `{}`, "a"))["a"].Done, false)
		r.a.NewLife()
		r.passes(2)
		r.want("after a level that was refused", r.faults("a"), []any{[]string{NewLife}, []string{"node-failed"}})
	})
}

// What a node was given by the site and refused at its instant is told of as that, and is no other fault.
func TestARefusedActOfTheSiteIsNoFault(t *testing.T) {
	runTimed(t, 1, func(r *timed) {
		_, all, err := r.k.Operate(r.Context(), time.Time{}, to("machine-button", `{"computer":"nobody's"}`, "a"))
		if err != nil || all["a"].Done {
			r.Fatalf("Operate = %v, %v", all, err)
		}
		status, _ := r.nodes["a"].Status(r.Context())
		want(r.T, "what the node lists", status.Wrong(), map[string]uint64{nodeapi.ScheduleFailed: 1})
		time.Sleep(time.Second)
		want(r.T, "told", r.told(), []string{"operator a machine-button=" + all["a"].Reason})
		want(r.T, "doubts", r.k.State().Doubts, []string(nil))

		fails(t, r.nodes["a"])
		time.Sleep(time.Second)
		want(r.T, "told of somebody else's", r.told(), []string{"node-failed a scheduleFailed=2"})
	})
	runTimed(t, 1, func(r *timed) { // a node whose detector is not there refuses the leak
		r.join("a", fake.New(clock.Real(), fake.Config{Feed: "feed-a", Links: map[string]int{"nv0": 2}, Load: "load"}))
		r.events()
		r.act(0, leak(facts.LeakSmall))
		time.Sleep(time.Second)
		want(r.T, "doubts", r.k.State().Doubts, []string{"new-run", "refused"})
	})
}

// whose is what the log got of the kinds, each with the act that made it.
func (r *record) whose(seq uint64, kinds ...string) map[string]int {
	evs := r.log.After(seq, 100000).Events
	all := map[string]int{}
	for _, e := range evs {
		if slices.Contains(kinds, e.Kind) {
			all[e.Kind+" "+e.Enclosure+" "+e.Key+"="+e.Value] = e.ActID
		}
	}
	return all
}

// later has an act wait, and gives its number.
func (r *rig) later(in time.Duration, a facts.Act) int {
	r.Helper()
	w, err := r.k.Act(r.Context(), r.timing.Now().Add(in), a)
	if err != nil {
		r.Fatal(err)
	}
	return w.ID
}

func TestEventsHaveTheirAct(t *testing.T) {
	run(t, nil, func(r *rig) { // two of one instant, and what follows from what a node said is of none
		cut, leaks := r.later(3*every, cable(true)), r.later(3*every, leak(facts.LeakSmall))
		off, _, err := r.k.Operate(r.Context(), r.timing.Now().Add(3*every), to("machine-button", press, "a", "b"))
		if err != nil {
			r.Fatal(err)
		}
		r.timing.late = 7 * time.Millisecond
		seq := r.log.Last()
		r.passes(5)
		r.want("the events", r.whose(seq, events.Fact, events.Operator, events.Late), map[string]int{
			"fact  path/cartridge=out": cut, "fact  link/a/nv0=down": cut, "fact a leak=small": leaks,
			"operator a machine-button=": off.ID, "operator b machine-button=": off.ID,
			"late a nv0.link-width=7ms": cut, "late b nv0.link-width=7ms": cut, "late a leak0.health=7ms": leaks})
	})
	run(t, nil, func(r *rig) {
		seq := r.log.Last()
		r.act(cable(true))
		r.want("one that did not wait", r.whose(seq, events.Fact),
			map[string]int{"fact  path/cartridge=out": 0, "fact  link/a/nv0=down": 0})
	})
	run(t, func(_ *rig, _ *site.Site, _, b *fake.Config) { b.Detectors = nil }, func(r *rig) {
		id, seq := r.later(2*every, facts.Act{Leak: &facts.LeakAct{Place: "b", Size: facts.LeakLarge}}), r.log.Last()
		r.passes(5)
		r.want("a refused one", r.whose(seq, events.Refused), map[string]int{"refused b leak0.health=critical": id})
	})
	run(t, nil, func(r *rig) { // the node does not know of it until it answers again, and says it did what it did not
		o := &odd{Node: r.a, do: func(a nodeapi.Act) (error, bool) { return nil, a.Name == nodeapi.MachineLinks }}
		r.join("a", o, 2)
		id, seq := r.later(2*every, cable(true)), r.log.Last()
		r.passes(6)
		r.want("one that is not so", r.whose(seq, events.Refused), map[string]int{"refused a nv0.link-width=0": id})
	})
	runTimed(t, 1, func(r *timed) {
		w, err := r.k.Act(r.Context(), r.tm.Now().Add(time.Second), cable(true))
		if err != nil {
			r.Fatal(err)
		}
		seq := r.log.Last()
		time.Sleep(500 * time.Millisecond)
		r.nodes["a"].Silence()
		time.Sleep(3 * time.Second)
		r.nodes["a"].Answer()
		time.Sleep(time.Second)
		synctest.Wait()
		want(r.T, "a missed one", r.whose(seq, events.Missed), map[string]int{"missed a nv0.link-width=0": w.ID})
	})
}

func TestPowerAtThePorts(t *testing.T) {
	run(t, nil, func(r *rig) {
		is := func(what string, a, b bool) {
			t.Helper()
			r.passes(3)
			all := r.k.State().Enclosures
			r.want(what, []bool{all["a"].Powered, all["b"].Powered}, []bool{a, b})
		}
		is("at first", true, true)
		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		is("with a's host off", false, true)
		r.k.Leave("a")
		r.act(bus(true))
		is("without AC, or a node", false, false)
	})
}

// While the site's own acts are under way nobody can tell whose the failure is, nor whose the life.
func TestFaultsWhileAnActIsUnderWay(t *testing.T) {
	held := func(r *rig, o Operator, meanwhile func()) {
		gate, over := make(chan struct{}), make(chan struct{})
		r.timing.mu.Lock()
		r.timing.gate = gate
		r.timing.mu.Unlock()
		go func() { defer close(over); r.give(o) }()
		synctest.Wait()
		meanwhile()
		r.passes(3)
		r.want("doubts while it is under way", r.k.State().Doubts, []string(nil))
		close(gate)
		<-over
		r.passes(3)
	}
	run(t, nil, func(r *rig) {
		held(r, to("machine-button", press, "a"), func() { fails(t, r.a) })
		r.want("after it", r.faults("a"), []any{[]string{nodeapi.ScheduleFailed}, []string{"node-failed"}})
	})
	run(t, nil, func(r *rig) {
		held(r, to(fake.Level, `{"bundle":"b2"}`, "a"), r.a.NewLife)
		r.want("after a level", r.faults("a"), []any{[]string(nil), []string(nil)})
	})
	run(t, nil, func(r *rig) {
		r.k.Hold()
		r.k.Release(map[string]string{"a": "gone"})
		r.a.NewLife() // as a restore that was done after its answer was given up
		r.passes(3)
		r.want("in a half restored site", r.faults("a"), []any{[]string(nil), []string(nil)})
	})
}

// A node that gave no answer is told again, and what it then says is of the same act. What it refuses of a later repair is not.
func TestARefusalIsOfItsAct(t *testing.T) {
	refusal := &nodeapi.Refusal{Status: 400, Reason: "invalid"}
	run(t, nil, func(r *rig) {
		var answers []error
		r.join("a", &odd{Node: r.a, do: func(a nodeapi.Act) (error, bool) {
			if a.Name != nodeapi.MachineLinks || len(answers) == 0 {
				return nil, false
			}
			err := answers[0]
			answers = answers[1:]
			return err, true
		}}, 2)
		answers = []error{nodeapi.ErrNoAnswer, refusal}
		id, seq := r.later(2*every, cable(true)), r.log.Last()
		r.passes(6)
		r.want("told again", r.whose(seq, events.Missed, events.Refused),
			map[string]int{"missed a nv0.link-width=0": id, "refused a nv0.link-width=0": id})
	})
	run(t, nil, func(r *rig) {
		deny := false
		r.join("a", &odd{Node: r.a, do: func(a nodeapi.Act) (error, bool) {
			return refusal, deny && a.Name == nodeapi.MachineLinks
		}}, 2)
		r.later(2*every, cable(true))
		r.passes(6)
		deny = true
		seq := r.log.Last()
		r.a.Set("nv0.link-width", nodeapi.Value{Text: "1"})
		r.passes(3)
		r.want("a repair", r.whose(seq, events.Refused), map[string]int{"refused a nv0.link-width=0": 0})
	})
}

// What was asked for before a restore made nothing that is refused after it.
func TestNoActIsOfARestoredSite(t *testing.T) {
	run(t, nil, func(r *rig) {
		deny := false
		r.join("a", &odd{Node: r.a, do: func(a nodeapi.Act) (error, bool) {
			return &nodeapi.Refusal{Status: 400}, deny && a.Name == nodeapi.MachineLinks
		}}, 2)
		saved, was := r.saves(), r.k.State().Enclosures
		deny = true
		r.later(2*every, cable(true))
		r.passes(5)
		r.a.Set("nv0.link-width", nodeapi.Value{Text: "1"})
		m, _ := r.a.Machine(r.Context())
		r.k.Hold()
		seq := r.log.Last()
		r.k.Restore(saved, nil, seq, map[string]Restored{"a": {was["a"].Seed, m}})
		r.passes(3)
		all := r.whose(seq, events.Refused)
		for what, by := range all {
			if by != 0 {
				r.Errorf("%s is told of as of act %d", what, by)
			}
		}
		r.want("refused after the restore", len(all) > 0, true)
	})
}
