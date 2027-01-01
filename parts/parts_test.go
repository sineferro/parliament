// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
)

func feed(name string, on bool) facts.Act { return facts.Act{Feed: &facts.FeedAct{Feed: name, On: on}} }

// told is the events after a number, each as text, in their order but for those of one instant.
func (w *world) told(after uint64) (all []string, last uint64) {
	is := w.log.After(after, 100_000)
	slices.SortStableFunc(is.Events, func(a, b events.Event) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Enclosure, b.Enclosure),
			cmp.Compare(a.Key, b.Key))
	})
	for _, e := range is.Events {
		if e.Kind != events.Change { // what a node does by itself may fall between two readings
			all = append(all, fmt.Sprint(e.Kind, " ", e.Enclosure, " ", e.Key, "=", e.Value, " ", e.To, " by ", e.ActID))
		}
	}
	return all, is.Next
}

// states is what is known of each enclosure, without what hangs on when it was read.
func (w *world) states() map[string]reconcile.Enclosure {
	all := w.keeper.State().Enclosures
	for name, e := range all {
		e.LastRead = time.Time{}
		all[name] = e
	}
	return all
}

// press presses the button of a node's computer.
func press(name string) func(*world) error {
	return func(w *world) error {
		return w.nodes[name].Do(w.Context(), nodeapi.Act{Name: "machine-button", Body: map[string]string{"computer": "host"}})
	}
}

// What is done to a site comes to the same, whether one program has it all or several do.
func TestASiteInParts(t *testing.T) {
	to := "a-2/nv2"
	type step struct {
		name string
		do   func(*world) error
	}
	act := func(a facts.Act) func(*world) error {
		return func(w *world) error { _, err := w.keeper.Act(w.Context(), time.Time{}, a); return err }
	}
	pull := func(name string, out bool) func(*world) error {
		return act(facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: name, Out: out}})
	}
	steps := []step{
		{"nothing yet", func(*world) error { return nil }},
		{"a feed off", act(feed("whip-1", false))},
		{"and on", act(feed("whip-1", true))},
		{"its shelf on, which has the trays have AC", press("shelf-1")},
		{"and a tray", press("a-1")},
		{"and the other, whose cables lead to both racks", press("b-1")},
		{"a tray pulled, whose cable leads to another rack", pull("a-3", true)},
		{"and back", pull("a-3", false)},
		{"and on", press("a-3")},
		{"a cable out between two racks", act(facts.Act{Path: &facts.PathAct{Path: "b-2/nv1", Out: true}})},
		{"a loss on one", act(facts.Act{Link: &facts.LinkAct{Link: "b-1/nv1", Loss: new(0.5)}})},
		{"another scale", func(w *world) error { return w.keeper.SetScale(w.Context(), 4) }},
		{"the cable in", act(facts.Act{Path: &facts.PathAct{Path: "b-2/nv1"}})},
		{"a plug to another port", act(facts.Act{Link: &facts.LinkAct{Link: "b-1/nv1", To: &to}})},
		{"a feed off in a while", func(w *world) error {
			_, err := w.keeper.Act(w.Context(), w.timing.Now().Add(4*time.Second), feed("whip-2", false))
			return err
		}},
		{"a pause", func(w *world) error { return w.keeper.SetScale(w.Context(), 0) }},
		{"and on again", func(w *world) error { return w.keeper.SetScale(w.Context(), 1) }},
	}
	type seen struct {
		Events []string
		States map[string]reconcile.Enclosure
		Facts  facts.State
		Nodes  map[string]string
	}
	see := func(parts map[string][]string) (all []seen) {
		run(t, parts, func(w *world) {
			last := uint64(0)
			for _, s := range steps {
				if err := s.do(w); err != nil {
					w.Fatalf("%s: %v", s.name, err)
				}
				w.rest(8 * time.Second)
				is := seen{States: w.states(), Nodes: map[string]string{}}
				if is.Events, last = w.told(last); len(all) == 0 {
					slices.Sort(is.Events) // the order in which the nodes came up is no matter
				}
				is.Facts = w.keeper.State().Facts
				for name, n := range w.nodes {
					m, err := n.Machine(w.Context())
					if err != nil {
						w.Fatal(err)
					}
					c, _ := n.Clock(w.Context())
					for _, key := range []string{"node.power", "host.power", "nv0.link-width", "nv1.link-width",
						"nv2.link-width"} {
						is.Nodes[name] += " " + m.State[key].Text
					}
					is.Nodes[name] += fmt.Sprint(" at ", c.Scale, " ", c.Now.Sub(w.timing.Now()).Round(time.Millisecond))
				}
				all = append(all, is)
			}
		})
		return all
	}
	whole := see(nil)
	for _, parts := range []map[string][]string{{"r1": nil}, {"r1": nil, "x": {"r2", "r3"}}, {"r1": nil, "r2": nil, "r3": nil}} {
		for i, got := range see(parts) {
			want := whole[i]
			for _, c := range []struct {
				what      string
				got, want any
			}{{"events", got.Events, want.Events}, {"states", got.States, want.States}, {"facts", got.Facts, want.Facts},
				{"nodes", got.Nodes, want.Nodes}} {
				if !reflect.DeepEqual(c.got, c.want) {
					t.Errorf("%v, %s, the %s:\n got %v\nwant %v", parts, steps[i].name, c.what, c.got, c.want)
				}
			}
			if t.Failed() {
				return
			}
		}
	}
}

// What comes to the machines of a part is told them, also where nothing did before, as at the start and after a restore.
func TestInputsOfParts(t *testing.T) {
	run(t, two, func(w *world) {
		s := w.snapshots()
		snap, err := s.Take(w.Context())
		if err != nil {
			t.Fatal(err)
		}
		gives := func(what string, value float64) {
			w.keeper.Give(map[string][]reconcile.Input{"a-1": {{Signal: "inlet", Value: value}}}, nil)
			w.rest(5 * time.Second)
			m, err := w.nodes["a-1"].Machine(w.Context())
			if got := m.State["i:inlet"].Text; err != nil || got != fmt.Sprintf("%.3f", value) {
				t.Errorf("%s a-1 has %q, want %v, %v", what, got, value, err)
			}
			if got := w.partEvents(0); got != nil {
				t.Errorf("%s it was told that %q", what, got)
			}
		}
		gives("at first", 21)
		if err := s.Restore(w.Context(), snap); err != nil {
			t.Fatal(err)
		}
		gives("after a restore", 22)
	})
}
