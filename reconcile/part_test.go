// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"testing"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/site"
)

// One that did not ask for so long that not all is kept is told how each enclosure is instead.
func TestAReportOfMoreThanIsKept(t *testing.T) {
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) { r.below = true }, func(r *rig) {
		b := r.k.below
		b.learnt = eventlog.New(3, func(*Learnt, uint64) {})
		mark := r.k.Say(r.Context(), Mark{}, 0).Next
		if is, more := r.k.report(mark); more || is.Next != mark {
			r.Errorf("with nothing new it is %+v", is)
		}

		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		r.passes(2)
		is := r.k.peek(mark)
		if is.Whole || len(is.Learnt) == 0 || is.Learnt[0].Enclosure != "a" {
			r.Errorf("after one change it is %+v", is)
		}
		for range 4 {
			r.do(r.b, "machine-button", map[string]any{"computer": "host"})
			r.passes(1)
		}
		is = r.k.peek(mark)
		var learnt []string
		for _, l := range is.Learnt {
			if l.Reads != nil {
				learnt = append(learnt, l.Enclosure+" "+l.Reads[fake.HostPower])
			}
		}
		r.want("how all are", learnt, []string{"a off", "b on", "shelf "})
		if !is.Whole || len(is.Events) > 0 || len(is.Machines) != 3 || is.Next.Events != r.log.Last() {
			r.Errorf("it is %+v", is)
		}
	})
}

// peek is Say that does not wait.
func (k *Keeper) peek(since Mark) Report { r, _ := k.report(since); return r }
