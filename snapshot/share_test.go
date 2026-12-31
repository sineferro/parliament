// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"testing"
	"testing/synctest"

	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"
)

const inputKey = "i:out.load"

// drawn is the site of demo whose trays say what they draw, and whose shelves are told their shares of it but for t where it
// takes none.
func drawn(t *testing.T, takes bool) *rig {
	t.Helper()
	s := demo()
	tray, shelf := s.Kinds["tray"], s.Kinds["shelf"]
	tray.Load, shelf.Share = "load", "out.load"
	s.Kinds["tray"], s.Kinds["shelf"] = tray, shelf
	return startOf(t, s, func(name string, c *fake.Config) {
		switch {
		case s.Enclosures[name].Kind == "tray":
			c.Load = "load"
		case name == "s" || takes:
			c.Inputs = []string{"out.load"}
		}
	})
}

func (r *rig) shares(what, want string) {
	r.Helper()
	for _, name := range []string{"s", "t"} {
		equal(r.T, what+" "+name+" gives", r.holds(name)[inputKey].Text, want)
	}
}

// Shelves and load agree in a snapshot and after its restore.
func TestSharesInASnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := drawn(t, true)
		r.shares("at first", "1000")
		press(r.nodes["b"].Node)
		r.pass()
		snap := r.taken()
		equal(t, "the snapshot's share", r.shot(snap, "s").State[inputKey].Text, "525")
		press(r.nodes["a"].Node)
		r.pass()
		r.shares("with both off", "50")
		r.forget()
		r.must(r.Restore(t.Context(), snap))
		r.pass()
		r.shares("after the restore", "525")
		equal(t, "acts on nodes", r.told(), map[string][]string{})
		told, _ := r.events()
		equal(t, "told", told, []string{"restored"})
		r.taken()
	})
}

func TestARefusedShareStaysRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := drawn(t, false)
		snap := r.taken()
		r.forget()
		r.must(r.Restore(t.Context(), snap))
		press(r.nodes["b"].Node)
		r.pass()
		equal(t, "acts on t", r.told()["t"], []string(nil))
		equal(t, "acts on s", r.told()["s"], []string{nodeapi.MachineInputs})
	})
}
