// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

func (w *world) snapshots() *snapshot.Site {
	return snapshot.New(snapshot.Config{Plan: w.site, Keeper: w.keeper, Timing: w.timing, Log: w.log, Clock: clock.Real(),
		End: func(_ []string, restore func() bool) { restore() }})
}

// all is the power of every node, by its name.
func (w *world) all() map[string]string {
	is := map[string]string{}
	for name := range w.nodes {
		is[name] = w.power(name)
	}
	return is
}

func whip(name string, on bool) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: name, On: on}} }

// A snapshot is of all parts at one instant, and the same however the site is cut. After a restore the nodes, the facts and what
// waits are as they were, in the parts as in the site.
func TestASnapshotOfParts(t *testing.T) {
	for name, parts := range map[string]map[string][]string{"whole": nil, "each": each, "two": two} {
		t.Run(name, func(t *testing.T) {
			run(t, parts, func(w *world) {
				s := w.snapshots()
				w.act(whip("whip-1", false))
				w.rest(time.Second)
				was, had := w.all(), w.keeper.State()
				snap, err := s.Take(w.Context())
				if err != nil || len(snap.Nodes) != len(w.nodes) {
					t.Fatalf("there are %d nodes in it, %v", len(snap.Nodes), err)
				}
				w.act(whip("whip-1", true))
				w.act(whip("whip-2", false))
				w.rest(5 * time.Second)
				if maps.Equal(w.all(), was) {
					t.Fatal("nothing changed")
				}
				if err := s.Restore(w.Context(), snap); err != nil {
					t.Fatal(err)
				}
				w.rest(5 * time.Second)
				is := w.keeper.State()
				if got := w.all(); !maps.Equal(got, was) || !reflect.DeepEqual(is.Facts, had.Facts) {
					t.Errorf("the nodes were %v and are %v, and the facts\n%+v\n%+v", was, got, had.Facts, is.Facts)
				}
				if w.timing.Scale() != 1 || len(is.Doubts) > len(had.Doubts) {
					t.Errorf("it goes at %v with the doubts %q", w.timing.Scale(), is.Doubts)
				}
				w.act(whip("whip-1", true))
				w.rest(5 * time.Second)
				if on := w.power("shelf-1", "shelf-2"); on != "standby main" { // no node switches on by itself
					t.Errorf("after an act the shelves have %q", on)
				}
			})
		})
	}
}

// Without one of its parts a site has no snapshot, and becomes none. Nothing has changed then, and once the part is back both go.
func TestASnapshotWithoutAPart(t *testing.T) {
	run(t, two, func(w *world) {
		s := w.snapshots()
		snap, err := s.Take(w.Context())
		if err != nil {
			t.Fatal(err)
		}
		w.act(whip("whip-2", false))
		w.rest(time.Second)
		w.kill("r1")
		w.rest(2 * time.Second)
		was := w.all()
		for what, err := range map[string]error{"take": takes(w, s), "restore": s.Restore(w.Context(), snap)} {
			no, _ := errors.AsType[*snapshot.Error](err)
			if no == nil || no.Reason != snapshot.NotJoined || no.Enclosures["a-1"] != reconcile.Unknown ||
				len(no.Enclosures) != 3 {
				t.Errorf("%s without a part: %v", what, err)
			}
		}
		w.rest(time.Second)
		if !maps.Equal(w.all(), was) || w.timing.Scale() != 1 || w.keeper.Half() != nil {
			t.Errorf("the nodes were %v, and are %v at %v", was, w.all(), w.timing.Scale())
		}
		w.beginPart("r1")
		w.rest(2 * time.Second)
		if err := s.Restore(w.Context(), snap); err != nil {
			t.Fatal(err)
		}
		w.rest(5 * time.Second)
		if on := w.power("shelf-1", "shelf-2", "shelf-3"); on != "main main main" {
			t.Errorf("after the restore the shelves have %q", on)
		}
	})
}

func (w *wire) stands(is bool) { w.mu.Lock(); w.hang = is; w.mu.Unlock() }

func takes(w *world, s *snapshot.Site) error { _, err := s.Take(w.Context()); return err }

// A part that stands still as a snapshot is taken has it given up, after one limit, for all that the part has and no other.
func TestAPartStandsStillInASnapshot(t *testing.T) {
	run(t, two, func(w *world) {
		to := w.to["r1"]
		s, began := w.snapshots(), time.Now()
		to.stands(true)
		err := takes(w, s)
		no, _ := errors.AsType[*snapshot.Error](err)
		if no == nil || !slices.Equal(slices.Sorted(maps.Keys(no.Enclosures)), []string{"a-1", "b-1", "shelf-1"}) {
			t.Errorf("it gave %v", err)
		}
		if took := time.Since(began); took > 11*time.Second {
			t.Errorf("it took %v", took)
		}
		to.stands(false)
		w.rest(5 * time.Second)
		if err := takes(w, s); err != nil {
			t.Errorf("once it goes on: %v", err)
		}
	})
}

// A part that is lost while it holds goes on as soon as the site is heard of again, which did not go on with the restore.
func TestAPartThatHeldGoesOn(t *testing.T) {
	run(t, two, func(w *world) {
		w.keeper.HoldParts(w.Context())
		to := w.to["r1"]
		to.stands(true)
		w.rest(10 * time.Second)
		to.stands(false)
		w.rest(5 * time.Second)
		w.act(whip("whip-1", false))
		w.rest(5 * time.Second)
		if on := w.power("shelf-1"); on != "ac-off" {
			t.Errorf("its shelf has %q", on)
		}
		w.keeper.Release(nil)
	})
}

// A part that stands still as the site becomes a snapshot is waited for as long as all else beside the site, and the others go
// on at once: with what they were where it did not hold, and else with the site half restored, until a restore reaches all.
func TestAPartStandsStillInARestore(t *testing.T) {
	for _, c := range []struct{ at, reason string }{
		{reconcile.Hold, snapshot.NotRestored}, {"check", snapshot.NotRestored}, {"scale", snapshot.NotRestored},
		{reconcile.Restore, snapshot.HalfRestored},
	} {
		t.Run(c.at, func(t *testing.T) {
			run(t, two, func(w *world) {
				s, to := w.snapshots(), w.to["r1"]
				snap, err := s.Take(w.Context())
				if err != nil {
					t.Fatal(err)
				}
				to.on(c.at, func() {
					to.stands(true)
					<-time.After(time.Minute) // and then it does it all the same
				})
				if c.at == "check" || c.at == "scale" {
					to.hangAt = c.at
				}
				began := time.Now()
				no, _ := errors.AsType[*snapshot.Error](s.Restore(w.Context(), snap))
				if no == nil || no.Reason != c.reason || no.Enclosures["a-1"] != reconcile.NoAnswer || len(no.Enclosures) != 3 {
					t.Errorf("it gave %v", no)
				}
				if took := time.Since(began); took > 11*time.Second {
					t.Errorf("it took %v", took)
				}
				w.nodes["a-2"].Set("x", nodeapi.Value{Text: "1"})
				w.rest(time.Second)
				if r2 := w.to["r2"].to.keeper; (r2.Half() == nil) != (c.reason == snapshot.NotRestored) {
					t.Errorf("the other part is half restored as %v", r2.Half())
				} else if r2.Half() == nil {
					w.act(whip("whip-2", false))
					if on := w.power("shelf-2"); on != "ac-off" {
						t.Errorf("its shelf has %q after an act", on)
					}
				}
				to.stands(false)
				w.rest(2 * time.Minute)
				to.hangAt = ""
				if r1 := to.to.keeper; (r1.Half() == nil) != (c.reason == snapshot.NotRestored) {
					t.Errorf("the part is half restored as %v", r1.Half())
				}
				w.nodes["shelf-1"].Set(fake.NodePower, nodeapi.Value{Text: "standby"})
				w.rest(time.Second)
				if w.keeper.State().Facts.Buses["bar-1"].Up {
					t.Error("the site does not hear of its machines")
				}
				if err := s.Restore(w.Context(), snap); err != nil {
					t.Errorf("once it goes on: %v", err)
				}
				w.act(whip("whip-1", false))
				w.rest(time.Second)
				if on := w.power("shelf-1", "shelf-2"); on != "ac-off main" {
					t.Errorf("after the other restore and an act the shelves have %q", on)
				}
			})
		})
	}
}

// A report that was under way through a restore tells of machines that are no more, and the site does not show them.
func TestAReportFromBeforeARestore(t *testing.T) {
	run(t, two, func(w *world) {
		s, to := w.snapshots(), w.to["r1"]
		snap, err := s.Take(w.Context())
		if err != nil {
			t.Fatal(err)
		}
		had, seq := w.keeper.State(), w.log.Last()
		to.on(reconcile.Hold, func() {
			to.mu.Lock()
			to.slow = make(chan struct{})
			to.mu.Unlock()
			w.nodes["shelf-1"].Set(fake.NodePower, nodeapi.Value{Text: "standby"})
			time.Sleep(500 * time.Millisecond)
		})
		if err := s.Restore(w.Context(), snap); err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(time.Second, func() {
			to.mu.Lock()
			defer to.mu.Unlock()
			close(to.slow)
			to.slow = nil
		})
		w.rest(3 * time.Second)
		for _, e := range w.log.After(seq, 1000).Events {
			if e.Kind == events.Fact {
				t.Errorf("the site told of %+v", e)
			}
		}
		w.nodes["shelf-1"].Set(fake.NodePower, nodeapi.Value{Text: "standby"})
		w.rest(time.Second)
		if is := w.keeper.State(); reflect.DeepEqual(is.Facts, had.Facts) {
			t.Error("what happened after it is not heard of")
		}
	})
}

// A part that is killed in the midst of a restore leaves the site half restored, whose acts are refused. With the part back,
// another restore makes it whole.
func TestAPartIsKilledInARestore(t *testing.T) {
	run(t, two, func(w *world) {
		s := w.snapshots()
		snap, err := s.Take(w.Context())
		if err != nil {
			t.Fatal(err)
		}
		w.act(whip("whip-1", false))
		w.rest(5 * time.Second)
		w.to["r1"].on("restore", func() { w.to["r1"].drop() })
		err = s.Restore(w.Context(), snap)
		no, _ := errors.AsType[*snapshot.Error](err)
		if no == nil || no.Reason != snapshot.HalfRestored || no.Enclosures["a-1"] != reconcile.NoAnswer ||
			w.keeper.Half() == nil {
			t.Fatalf("the restore gave %v", err)
		}
		w.rest(5 * time.Second)
		if _, err := w.keeper.Act(w.Context(), time.Time{}, whip("whip-2", false)); !errors.Is(err, reconcile.ErrHalf) {
			t.Errorf("an act gave %v", err)
		}
		w.beginPart("r1")
		w.rest(5 * time.Second)
		if err := s.Restore(w.Context(), snap); err != nil {
			t.Fatal(err)
		}
		w.rest(5 * time.Second)
		if on := w.power("shelf-1", "shelf-2"); on != "main main" || w.keeper.Half() != nil {
			t.Errorf("after another restore the shelves have %q, and half is %v", on, w.keeper.Half())
		}
	})
}

// A part that is killed as its nodes take a snapshot has that come to nothing at once. The site goes on.
func TestAPartIsKilledInASnapshot(t *testing.T) {
	run(t, two, func(w *world) {
		s := w.snapshots()
		w.to["r1"].on("shoot", func() { w.to["r1"].drop() })
		no, _ := errors.AsType[*snapshot.Error](takes(w, s))
		if no == nil || no.Reason != snapshot.NoSnapshot || len(no.Enclosures) != 3 ||
			no.Enclosures["a-1"] != reconcile.NoAnswer {
			t.Errorf("it gave %v", no)
		}
		w.beginPart("r1")
		w.rest(5 * time.Second)
		if err := takes(w, s); err != nil || w.keeper.State().Enclosures["a-1"].State != reconcile.Joined {
			t.Errorf("with the part back: %v", err)
		}
	})
}

// A node that ended before the snapshot, and was started again since, is ended by the program of its part, once that is what the
// snapshot has of it.
func TestARestoreEndsNodesOfAPart(t *testing.T) {
	run(t, two, func(w *world) {
		s, r1 := w.snapshots(), w.to["r1"].to
		r1.keeper.Leave("a-1")
		w.rest(time.Second)
		snap, err := s.Take(w.Context())
		if err != nil || snap.Nodes["a-1"].Snapshot != nil {
			t.Fatalf("a snapshot without a node of a part: %v", err)
		}
		gone := w.keeper.State().Facts
		again := reconcile.Newcomer{Enclosure: "a-1", API: w.nodes["a-1"], Incarnation: 2}
		if err := r1.keeper.Join(w.Context(), again); err != nil {
			t.Fatal(err)
		}
		w.rest(time.Second)
		if is := w.keeper.State().Enclosures["a-1"].State; is != reconcile.Joined {
			t.Fatalf("started again it is %s", is)
		}
		var ended []string
		r1.part.End = func(names []string, restore func() bool) {
			if restore() {
				ended = names
			}
		}
		if err := s.Restore(w.Context(), snap); err != nil {
			t.Fatal(err)
		}
		w.rest(time.Second)
		if is := w.keeper.State(); is.Enclosures["a-1"].State != reconcile.Absent || !reflect.DeepEqual(is.Facts, gone) ||
			!slices.Equal(ended, []string{"a-1"}) || r1.keeper.NodeOf("a-1") != nil {
			t.Errorf("after the restore it is %s, and its part ended %q", is.Enclosures["a-1"].State, ended)
		}
	})
}
