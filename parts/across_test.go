// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/reconcile"
)

// An act of the nodes' own API, a question and a read come to the same of whole site and of one in parts, and are told once.
func TestActsOfNodesAcrossParts(t *testing.T) {
	button := func(names ...string) reconcile.Operator {
		return reconcile.Operator{Enclosures: names, Act: "machine-button", Body: json.RawMessage(`{"computer": "host"}`)}
	}
	question := reconcile.Operator{Enclosures: []string{"a-1", "a-3"}, Act: nodeapi.Question,
		Body: json.RawMessage(`{"query": "x"}`)}
	see := func(parts map[string][]string) (all []string) {
		run(t, parts, func(w *world) {
			ctx, last := w.Context(), w.log.Last()
			say := func(what string, outcomes map[string]reconcile.Outcome, err error) {
				for _, name := range slices.Sorted(maps.Keys(outcomes)) {
					o := outcomes[name]
					all = append(all, fmt.Sprint(what, " ", name, " ", o.Done, o.Status, o.Reason, string(o.Answer)))
				}
				lack, is := errors.AsType[*reconcile.LackError](err)
				if is {
					all = append(all, fmt.Sprint(what, " lacks ", lack.Enclosures))
				} else if err != nil {
					all = append(all, what+" "+err.Error())
				}
			}
			_, outcomes, err := w.keeper.Operate(ctx, time.Time{}, button("a-1", "a-2", "a-3"))
			say("button", outcomes, err)
			w.rest(3 * time.Second)
			all = append(all, w.power("a-1", "a-2", "a-3"))
			_, _, err = w.keeper.Operate(ctx, w.timing.Now().Add(2*time.Second), button("a-1", "a-3"))
			say("later", nil, err)
			w.rest(4 * time.Second)
			all = append(all, w.power("a-1", "a-2", "a-3"))
			_, outcomes, err = w.keeper.Operate(ctx, time.Time{}, question)
			say("question", outcomes, err)
			outcomes, _, err = w.keeper.QuestionAsReader(ctx, question.Enclosures, question.Body)
			say("a reader's question", outcomes, err)
			_, outcomes, err = w.keeper.Operate(ctx, time.Time{}, reconcile.Operator{Enclosures: []string{"a-1", "a-3"},
				Act: "machine-dance", Body: json.RawMessage("{}")})
			say("none", outcomes, err)
			answer, outcome, err := w.keeper.Read(ctx, "a-1", "updates", "x=1", false)
			say("read", map[string]reconcile.Outcome{"a-1": outcome}, err)
			_, outcome, err = w.keeper.Read(ctx, "a-1", "schedule", "", true)
			say("read", map[string]reconcile.Outcome{"a-1": outcome}, err)
			all = append(all, string(answer))
			w.rest(time.Second)
			evs, _ := w.told(last)
			all = append(all, evs...)
		})
		return all
	}
	whole := see(nil)
	for _, parts := range []map[string][]string{two, each} {
		if got := see(parts); !reflect.DeepEqual(got, whole) {
			t.Errorf("%v:\n got %q\nwant %q", parts, got, whole)
		}
	}
}

// What is for the machines of a part of which nothing is heard says so, and the others do theirs.
func TestActsOfNodesOfAPartThatIsLost(t *testing.T) {
	run(t, two, func(w *world) {
		w.kill("r1")
		w.rest(3 * time.Second)
		_, all, err := w.keeper.Operate(w.Context(), time.Time{}, reconcile.Operator{Enclosures: []string{"a-1", "a-2", "a-3"},
			Act: "machine-button", Body: json.RawMessage(`{"computer": "host"}`)})
		if err != nil || all["a-1"].Done || all["a-1"].Reason != reconcile.PartUnknown || !all["a-2"].Done || !all["a-3"].Done {
			t.Errorf("it came to %+v, %v", all, err)
		}
		_, how, err := w.keeper.Read(w.Context(), "a-1", "updates", "", false)
		if err != nil || how.Reason != reconcile.PartUnknown {
			t.Errorf("a read came to %+v, %v", how, err)
		}
	})
}

// Every method of a node of a part gives what the node itself does.
func TestANodeOfAPart(t *testing.T) {
	run(t, each, func(w *world) {
		n, far, ctx := w.nodes["a-1"], w.parts.Node("r1", "a-1"), w.Context()
		act := nodeapi.Act{Name: nodeapi.SnapshotTake, Body: map[string]string{"name": "x"}}
		if err := far.Do(ctx, act); err != nil {
			t.Fatal(err)
		}
		snapshot, err := n.Snapshot(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for name, do := range map[string]func(nodeapi.Node) (any, error){
			"status":   func(n nodeapi.Node) (any, error) { return n.Status(ctx) },
			"clock":    func(n nodeapi.Node) (any, error) { return n.Clock(ctx) },
			"machine":  func(n nodeapi.Node) (any, error) { return n.Machine(ctx) },
			"alarms":   func(n nodeapi.Node) (any, error) { return n.Alarms(ctx) },
			"entries":  func(n nodeapi.Node) (any, error) { return n.Entries(ctx) },
			"changes":  func(n nodeapi.Node) (any, error) { return n.Changes(ctx, 1) },
			"wait":     func(n nodeapi.Node) (any, error) { return n.ChangesWait(ctx, 0, "", time.Second) },
			"answers":  func(n nodeapi.Node) (any, error) { return n.Answers(ctx, fake.Stall) },
			"no act":   func(n nodeapi.Node) (any, error) { return n.Answers(ctx, "dance") },
			"refused":  func(n nodeapi.Node) (any, error) { return nil, n.Do(ctx, nodeapi.Act{Name: "machine-button"}) },
			"question": func(n nodeapi.Node) (any, error) { return n.DoAnswered(ctx, question("x")) },
			"cancel":   func(n nodeapi.Node) (any, error) { return nil, n.Cancel(ctx, 99) },
			"reader":   func(n nodeapi.Node) (any, error) { return n.ReadAsReader(ctx, "schedule", "") },
			"asks":     func(n nodeapi.Node) (any, error) { return n.QuestionAsReader(ctx, json.RawMessage(`{"query":"x"}`)) },
			"snapshot": func(n nodeapi.Node) (any, error) { return n.Snapshot(ctx) },
			"taken":    func(n nodeapi.Node) (any, error) { return n.Taken(ctx, "x") },
			"another":  func(n nodeapi.Node) (any, error) { return n.Taken(ctx, "y") },
			"judged":   func(n nodeapi.Node) (any, error) { return nil, n.Restorable(ctx, snapshot) },
			"restore":  func(n nodeapi.Node) (any, error) { return nil, n.Restore(ctx, json.RawMessage(`{}`)) },
		} {
			want, err := do(n)
			got, farErr := do(far)
			a, _ := json.Marshal(want)
			b, _ := json.Marshal(got)
			if string(a) != string(b) || fmt.Sprint(err) != fmt.Sprint(farErr) {
				t.Errorf("%s: %s, %v, want %s, %v", name, b, farErr, a, err)
			}
		}
		w.kill("r1")
		if _, err := far.Status(ctx); !errors.Is(err, nodeapi.ErrNoAnswer) {
			t.Errorf("without its part: %v", err)
		}
	})
}

func question(text string) nodeapi.Act {
	return nodeapi.Act{Name: nodeapi.Question, Body: map[string]string{"query": text}}
}
