// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/reconcile"
)

// A card and the slot that it is in are of one instant in a snapshot, and after its restore.
func TestACardInASnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := demo()
		inner := s.Kinds["tray"]
		inner.Identity = "board"
		s.Kinds["inner"] = inner
		b := s.Enclosures["b"]
		b.Kind, b.In, b.Part = "inner", "a", "card"
		s.Enclosures["b"] = b
		r := startOf(t, s, func(name string, c *fake.Config) {
			switch name {
			case "a":
				c.Numbers = map[string]string{"q:card.serial": "A-1", "q:card.mac.P1": "02:00:5E:00:20:01"}
			case "b":
				c.Numbers = map[string]string{"q:board.serial": "B-1"}
				c.Feed, c.Links, c.Detectors = "feed-a", map[string]int{"nv0": 2, "nv1": 2}, []string{"leak0"}
			}
		})
		swap := func(serial string) {
			r.must(r.nodes["b"].Node.Do(t.Context(), nodeapi.Act{Name: "machine-replace",
				Body: map[string]string{"component": "board", "serial": serial}}))
			r.pass()
		}
		shown := func() [2]string {
			m := r.holds("a")
			return [2]string{m["q:card.serial"].Text, m["q:card.mac.P1"].Text}
		}
		swap("B-2")
		was := shown()
		equal(t, "the slot", was[0], "B-2")
		snap := r.taken()
		swap("B-3")
		equal(t, "the slot with another card", shown()[0], "B-3")
		r.forget()
		r.must(r.Restore(t.Context(), snap))
		r.pass()
		equal(t, "the slot after the restore", shown(), was)
		equal(t, "acts on nodes", r.told(), map[string][]string{})

		r.nodes["a"].Set("f:card.misseat", nodeapi.Value{})
		_, _, err := r.Keeper.Operate(t.Context(), time.Time{}, reconcile.Operator{Act: "machine-identity",
			Enclosures: []string{"b"}, Body: []byte(`{"parts": {"board": {"serial": "B-4"}}}`)})
		r.must(err)
		r.pass()
		equal(t, "the slot with another number", shown()[0], "B-4")
		if _, faulty := r.holds("a")["f:card.misseat"]; !faulty {
			t.Error("the card of the snapshot was taken for another one")
		}
	})
}
