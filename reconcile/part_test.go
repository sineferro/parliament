// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"testing"

	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/site"
)

// One that did not ask for so long that not all is kept is told how each enclosure is instead.
func TestAReportOfMoreThanIsKept(t *testing.T) {
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) { r.below = true }, func(r *rig) {
		b := r.k.below
		b.learnt.most = 3
		mark := r.k.Say(r.Context(), Mark{}, 0).Next
		if is, more := r.k.report(mark); more || is.Next != mark {
			r.Errorf("with nothing new it is %+v", is)
		}

		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		r.passes(2)
		if kept := len(b.learnt.all); kept == 0 {
			r.Error("nothing is kept of what the site did not hear")
		}
		is := r.k.peek(mark)
		if is.Whole || len(is.Learnt) == 0 || is.Learnt[0].Enclosure != "a" {
			r.Errorf("after one change it is %+v", is)
		}
		if again := r.k.peek(mark); len(again.Learnt) != len(is.Learnt) { // as the answer may have been lost
			r.Errorf("asked again it is %+v", again)
		}
		if mark = is.Next; r.k.peek(mark).Learnt != nil || b.learnt.all != nil {
			r.Errorf("of what the site heard %d are kept", len(b.learnt.all))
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

// What a site says that it accepted is of one run of the part, as its numbers are. Another keeps what went wrong in it.
func TestAnAcceptOfAnotherRunOfThePart(t *testing.T) {
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) { r.below = true }, func(r *rig) {
		r.a.Restart()
		r.passes(3)
		for i, of := range []string{"another", r.log.Run()} {
			anew := &Anew{Cut: r.k.site.Digest(), Accepted: r.log.Last(), Of: of}
			if err := r.k.Told(Word{Number: uint64(i + 1), Anew: anew}); err != nil {
				r.Fatal(err)
			}
			if is := r.k.State().Enclosures["a"].NewRun; is != (i == 0) {
				r.Errorf("accepted of %s, it has its new run: %v", of, is)
			}
		}
	})
}

// peek is Say that does not wait.
func (k *Keeper) peek(since Mark) Report { r, _ := k.report(since); return r }
