// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"
	"strconv"
	"testing"

	"github.com/sineferro/parliament/nodeapi"
)

// A broken node may never come to the end of its changes. The log is every node's.
func TestChangesWithoutEnd(t *testing.T) {
	run(t, nil, func(r *rig) {
		s, _ := r.a.Status(r.Context())
		o, pages, endless := &odd{Node: r.a}, 0, true
		o.changes = func(after uint64) nodeapi.Changes {
			pages++
			c := nodeapi.Changes{Seed: s.Seed, Whole: true, Now: epoch}
			n := nodeapi.MaxChanges
			if !endless || pages > 1000 { // or the test would have no end either
				n = 1
			}
			c.More = n > 1
			for i := range uint64(n) {
				c.Seq = after + 1 + i
				c.Changes = append(c.Changes, nodeapi.Change{Seq: c.Seq, At: epoch, Key: "load",
					Value: nodeapi.Value{Text: strconv.FormatUint(i%7, 10)}})
			}
			return c
		}
		r.join("a", o, 2)
		r.events()
		r.timing.checks = nil
		const passes = 20
		r.passes(passes)
		told := r.events()
		count := func(event string) (n int) {
			for _, e := range told {
				if e == event {
					n++
				}
			}
			return n
		}
		if gaps := count("gap a"); gaps != passes {
			r.Errorf("it is read whole %d times in %d reads", gaps, passes)
		}
		if most := mostPages * nodeapi.MaxChanges; len(told) > most+2*passes {
			r.Errorf("%d events, want those of %d pages at most", len(told), mostPages)
		}
		if !slices.Contains(r.timing.checks, "a") {
			r.Error("nobody looks at its clock")
		}
		endless = false
		r.passes(2)
		r.events()
		r.passes(5)
		r.want("told once its changes end", r.events(), []string(nil))
	})
}
