// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// An act whose instant comes while a restore is under way, or after one that did not reach every node, is not done.
func TestNoActIsDue(t *testing.T) {
	clk := clock.NewDriven(epoch)
	log := events.New(10)
	s := demo()
	k := New(s, facts.New(s), timing.New(clk, epoch, 1, func(e events.Event) { log.Append(e) }), log, clk, Pace{})
	due := func(what string, want bool) {
		t.Helper()
		k.waiting.set([]Waiting{{ID: 1, At: clk.Now(), Act: bus(true)}})
		k.ripe()
		if done := len(k.waiting.acts) == 0; done != want {
			t.Errorf("%s it is done: %v", what, done)
		}
	}
	k.Hold()
	due("in a hold", false)
	k.Release(map[string]string{})
	due("in a half restored site", false)
	k.Hold()
	k.Release(nil)
	due("in a whole one", true)
}

func TestHoldWaitsForWhatIsUnderWay(t *testing.T) {
	button := to("machine-button", press, "a")
	for name, begin := range map[string]func(r *rig){
		"an act":                func(r *rig) { go r.k.Act(r.Context(), time.Time{}, bus(true)) },
		"an operator":           func(r *rig) { go r.k.Operate(r.Context(), time.Time{}, button) },
		"one that waited":       func(r *rig) { r.k.Operate(r.Context(), r.clk.Now().Add(every), button); r.passes(1) },
		"a change of the scale": func(r *rig) { go r.k.SetScale(r.Context(), 2) },
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				gate, held := make(chan struct{}), make(chan struct{})
				r.timing.gate = gate
				begin(r)
				synctest.Wait()
				go func() { r.k.Hold(); close(held) }()
				synctest.Wait()
				select {
				case <-held:
					t.Error("the nodes are held meanwhile")
				default:
				}
				close(gate)
				<-held
				r.k.Release(nil)
			})
		})
	}
}

func TestNoChangeOfScaleInAHold(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.k.Hold()
		over := make(chan error, 1)
		go func() { over <- r.k.SetScale(r.Context(), 2) }()
		synctest.Wait()
		r.want("the scale in the hold", r.timing.Scale(), 1.0)
		r.k.Release(nil)
		r.want("the change", <-over, error(nil))
		r.want("the scale after it", r.timing.Scale(), 2.0)
	})
}

// Whoever asks in the middle of a restore gets the facts with the doubts that they had, never with those of the others.
func TestStateIsOfOneMoment(t *testing.T) {
	run(t, nil, func(r *rig) {
		doubted := Saved{Facts: facts.Saved{Acts: []facts.Act{bus(true)}}}
		over, polled := make(chan struct{}), make(chan struct{})
		asked := make(chan struct{}, 1)
		go func() {
			defer close(polled)
			for {
				s := r.k.State()
				if broken, late := s.Facts.Buses["bar"].Broken, slices.Contains(s.Doubts, "late"); broken != late {
					r.Errorf("the bus is broken: %v, and there is a doubt: %v", broken, late)
				}
				poke(asked)
				select {
				case <-over:
					return
				default:
				}
			}
		}()
		for range 200 {
			for _, s := range []struct {
				Saved
				doubts []string
			}{{doubted, []string{"late"}}, {Saved{}, nil}} {
				r.k.Hold()
				r.k.Restore(s.Saved, s.doubts, r.log.Last(), nil)
				<-asked
			}
		}
		close(over)
		<-polled
	})
}

// A node that comes out of a restore otherwise than the facts have it is told so, though nothing in it changes after that.
func TestRestoredNodeIsCompared(t *testing.T) {
	run(t, nil, func(r *rig) {
		shot, err := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
		if err != nil {
			r.Fatal(err)
		}
		r.k.Hold()
		r.do(r.a, "machine-condition", map[string]any{"component": "leak0", "health": "critical"})
		r.restore(shot.Saved)
		r.passes(2)
		r.holds("a", r.a, "main on 2 ok")
	})
}

// restore gives the keeper, which is held, a snapshot over the nodes as they are.
func (r *rig) restore(s Saved) {
	r.Helper()
	seeds, nodes := r.k.State().Enclosures, map[string]Restored{}
	for name, n := range r.timing.nodes {
		m, err := n.Machine(r.Context())
		if err != nil {
			r.Fatal(err)
		}
		nodes[name] = Restored{seeds[name].Seed, m}
	}
	if changed := r.k.Restore(s, nil, r.log.Last(), nodes); changed != "" {
		r.Fatalf("%s is another run", changed)
	}
}

// What a node had refused as a snapshot was taken is an act of its own after a restore of that, and nothing else is.
func TestRestoreOfWhatWasRefused(t *testing.T) {
	run(t, cabled(3), func(r *rig) {
		for _, c := range []struct {
			refused []string
			acts    int
		}{{[]string{"p000.link-width", "p002.link-width"}, 3}, {nil, 1}} {
			r.k.Hold()
			r.restore(Saved{Refused: map[string][]string{"b": c.refused}})
			r.passes(2)
			r.timing.asked = nil
			r.act(cable(true))
			r.want("acts on b", len(r.timing.asked[0].acts["b"]), c.acts)
			r.passes(2)
			r.act(cable(false))
			r.passes(2)
		}
	})
}

var take = nodeapi.Act{Name: nodeapi.SnapshotTake, Body: map[string]string{"name": "x"}}

// A snapshot that is asked for at the moment of an act has an instant of its own after it. In a pause there is but one
// instant, so what is under way is over before it. An act that became due as a node got slow is told before it.
func TestSnapshotAwaitsWhatIsDue(t *testing.T) {
	const lead = 100 * time.Millisecond
	for _, c := range []struct {
		name  string
		scale float64
		then  func(r *rig)
		early int // the calls while the first is under way
		in    []facts.Act
	}{
		{"the site goes on", 1, func(*rig) {}, 2, []facts.Act{leak(facts.LeakSmall)}},
		{"in a pause", 0, func(*rig) {}, 1, []facts.Act{leak(facts.LeakSmall)}},
		{"the lead has grown", 1, func(r *rig) {
			if _, err := r.k.Act(r.Context(), r.clk.Now().Add(lead*3/2), cable(true)); err != nil {
				r.Fatal(err)
			}
			synctest.Wait()
			r.timing.setLead(2 * lead)
		}, 1, []facts.Act{cable(true), leak(facts.LeakSmall)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				if err := r.k.SetScale(r.Context(), c.scale); err != nil {
					r.Fatal(err)
				}
				r.timing.setLead(lead)
				gate, done := make(chan struct{}), make(chan struct{})
				r.timing.mu.Lock()
				r.timing.asked, r.timing.gate = nil, gate
				r.timing.mu.Unlock()
				go func() {
					defer close(done)
					r.k.Act(r.Context(), time.Time{}, leak(facts.LeakSmall))
				}()
				synctest.Wait()
				c.then(r)
				shots := make(chan Shot, 1)
				go func() {
					shot, _ := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
					shots <- shot
				}()
				synctest.Wait()
				r.want("calls while the first is under way", len(r.timing.asked), c.early)
				close(gate)
				r.passes(3)
				shot := <-shots
				<-done
				r.want("acts in the snapshot", shot.Saved.Facts.Acts, c.in)
				at := map[string][]time.Time{}
				for _, a := range r.timing.asked {
					for _, act := range a.acts["a"] {
						at[act.Name] = append(at[act.Name], a.at)
					}
				}
				if first, its := at["machine-condition"][0], at[nodeapi.SnapshotTake][0]; c.scale > 0 && !its.After(first) {
					r.Errorf("they are of %v and %v", first, its)
				}
			})
		})
	}
}

// The keeper's acts are of before the instant of a snapshot or of after it, and what it holds is what it held then.
func TestSnapshotIsBetweenTheActs(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.timing.setLead(100 * time.Millisecond)
		at := r.timing.Now().Add(500 * time.Millisecond)
		for i, a := range []facts.Act{leak(facts.LeakSmall), leak(facts.LeakLarge)} {
			if _, err := r.k.Act(r.Context(), at.Add(time.Duration(i)*time.Second), a); err != nil {
				r.Fatal(err)
			}
		}
		r.passes(3) // one by one, as Run sleeps no longer than that
		r.clk.Advance(every - 1)
		synctest.Wait()
		r.timing.setLead(200 * time.Millisecond) // so that the first is due, whoever comes first
		r.timing.asked = nil
		shots := make(chan Shot, 1)
		go func() {
			shot, err := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
			if err != nil {
				r.Error(err)
			}
			shots <- shot
		}()
		synctest.Wait()
		taken := func() bool {
			r.timing.mu.Lock()
			defer r.timing.mu.Unlock()
			return slices.ContainsFunc(r.timing.asked, func(a asked) bool { return a.acts["a"][0].Name == nodeapi.SnapshotTake })
		}
		for step := 0; step < 200 && !taken(); step++ {
			r.clk.Advance(time.Millisecond)
			synctest.Wait()
		}
		over := make(chan struct{})
		go func() { defer close(over); r.act(position(true)) }()
		r.passes(6)
		<-over
		shot := <-shots
		all := slices.SortedFunc(slices.Values(r.timing.asked), func(a, b asked) int { return a.at.Compare(b.at) })
		var names []string
		for _, one := range all {
			names = append(names, one.acts["a"][0].Name)
		}
		r.want("the acts by their instants", names, []string{"machine-condition", nodeapi.SnapshotTake, "machine-ac-loss"})
		if !all[1].at.After(all[0].at) || !all[2].at.After(all[1].at) {
			r.Error("two are of one instant")
		}
		evs := r.log.After(0, 100).Events
		r.want("the snapshot's instant", shot.At, all[1].at)
		of := func(key string) bool {
			i := slices.IndexFunc(evs, func(e events.Event) bool { return e.Key == key })
			return evs[i].Seq <= shot.Seq || !evs[i].At.After(shot.At)
		}
		if evs[shot.Seq-1].Key == "position" || !of("leak") || !of("leak0.health") || of("position") {
			r.Errorf("the snapshot is of %v and event %d, and the events are %+v", shot.At, shot.Seq, evs)
		}
		r.want("acts in the snapshot", shot.Saved.Facts.Acts, []facts.Act{leak(facts.LeakSmall)})
		left := at.Add(time.Second).Sub(all[1].at)
		r.want("what waits", shot.Saved.Waiting, []Left{{ID: 2, In: duration.Of(left), Act: leak(facts.LeakLarge)}})
	})
}

// An act for the instant of a snapshot that is under way, or for one that a node's clock may not tell from it, is of after it.
func TestNoActIsOfTheInstantOfASnapshot(t *testing.T) {
	for _, c := range []struct {
		name string
		then func(r *rig, at time.Time) time.Time // what the act is asked for
	}{
		{"for that instant, as the lead has shrunk", func(r *rig, at time.Time) time.Time {
			r.timing.setLead(every / 2)
			return at
		}},
		{"a moment later", func(r *rig, _ time.Time) time.Time {
			r.clk.Advance(time.Nanosecond)
			return time.Time{}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				r.timing.setLead(every)
				gate := make(chan struct{})
				r.timing.mu.Lock()
				r.timing.asked, r.timing.gate = nil, gate
				r.timing.mu.Unlock()
				shots, over := make(chan Shot, 1), make(chan struct{})
				go func() {
					shot, _ := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
					shots <- shot
				}()
				synctest.Wait()
				at := r.timing.calls()[0].at
				wanted := c.then(r, at)
				go func() {
					defer close(over)
					if _, err := r.k.Act(r.Context(), wanted, leak(facts.LeakSmall)); err != nil {
						r.Error(err)
					}
				}()
				synctest.Wait()
				r.want("calls while the snapshot is under way", len(r.timing.calls()), 1)
				close(gate)
				r.passes(3)
				r.want("acts in the snapshot", len((<-shots).Saved.Facts.Acts), 0)
				<-over
				if len(r.timing.calls()) != 2 {
					r.Fatalf("asked %d times, want 2", len(r.timing.calls()))
				}
				if gap := r.timing.calls()[1].at.Sub(at); gap < after {
					r.Errorf("the act is %v after the snapshot, want %v or more", gap, after)
				}
			})
		})
	}
}

// An act that waits and is for no node lets a snapshot go as it is done, and not at the next read of a node.
func TestSnapshotAwaitsAnActOnNoNode(t *testing.T) {
	const lead, left = 100 * time.Millisecond, 30 * time.Millisecond
	run(t, nil, func(r *rig) {
		r.timing.setLead(lead)
		place := facts.Act{Leak: &facts.LeakAct{Place: "r1", Size: facts.LeakSmall}}
		if _, err := r.k.Act(r.Context(), r.clk.Now().Add(lead+left), place); err != nil {
			r.Fatal(err)
		}
		synctest.Wait()
		r.timing.setLead(2 * lead)
		shots := make(chan Shot, 1)
		go func() {
			shot, _ := r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
			shots <- shot
		}()
		synctest.Wait()
		r.want("calls while the act waits", len(r.timing.calls()), 0)
		r.clk.Advance(left)
		synctest.Wait()
		r.want("calls once it is done", len(r.timing.calls()), 1)
		r.passes(3)
		r.want("acts in the snapshot", (<-shots).Saved.Facts.Acts, []facts.Act{place})
	})
}

// A snapshot whose nodes are told earlier is of a later instant, and still waits for no act that it need not wait for.
func TestSnapshotWithMoreLead(t *testing.T) {
	const lead, more, ms = 100 * time.Millisecond, 400 * time.Millisecond, time.Millisecond
	for _, c := range []struct {
		name   string
		scale  float64
		waits  time.Duration // until an act that waits is due, in site time
		during time.Duration // from now to the snapshot's instant, in site time
	}{
		{"no act near", 1, time.Minute, lead + more},
		{"at another scale", 2, time.Minute, lead + 2*more},
		{"an act within it", 1, 300 * ms, 300*ms - after},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				if err := r.k.SetScale(r.Context(), c.scale); err != nil {
					r.Fatal(err)
				}
				r.timing.setLead(lead)
				if _, err := r.k.Act(r.Context(), r.timing.Now().Add(c.waits), leak(facts.LeakSmall)); err != nil {
					r.Fatal(err)
				}
				r.timing.asked = nil
				now, shots := r.timing.Now(), make(chan Shot, 1)
				go func() {
					shot, _ := r.k.Snapshot(r.Context(), take, more, time.Minute, func(context.Context) {})
					shots <- shot
				}()
				synctest.Wait()
				if len(r.timing.calls()) != 1 {
					r.Fatalf("asked %d times, want 1", len(r.timing.calls()))
				}
				r.want("the time to its instant", r.timing.calls()[0].at.Sub(now), c.during)
				r.passes(10)
				r.want("acts in the snapshot", len((<-shots).Saved.Facts.Acts), 0)
			})
		})
	}
}
