// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/reconcile"
)

func TestPeriod(t *testing.T) {
	port := func(enclosure, port string) fabric.End { return fabric.End{Enclosure: enclosure, Port: port} }
	of, says := fabric.Period{Seconds: 2, Verdict: fabric.Kept}, error(nil)
	n := &Networks{site: Site{Base: clock.Real()}, is: map[string]Status{"lan": {}, "ib": {}},
		now: &embedded{all: map[string]*inside{"lan": {}, "ib": {period: func(context.Context) (fabric.Period, error) {
			return of, says
		}}}}}
	if _, err := n.Period(t.Context(), "wan"); err != reconcile.ErrUnknown {
		t.Error("of no network it is", err)
	}
	if _, err := n.Period(t.Context(), "lan"); err != ErrNoLimit {
		t.Error("of one that can have no limit it is", err)
	}
	want := Period{Seconds: 2, Verdict: "kept", Cables: []Carried{}}
	if got, err := n.Period(t.Context(), "ib"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("where nothing was sent it is %+v, %v", got, err)
	}
	of = fabric.Period{Seconds: 3, Verdict: fabric.NotKept, Spoiled: .3, Because: []string{"late"},
		CannotWait: []fabric.End{port("a", "h")}, Cables: []fabric.Carried{{From: port("a", "h"), To: port("s", "p/1"), Limit: 1,
			Bytes: 2, Packets: 3, Share: .4, Waited: .5, Lost: 6}}}
	want = Period{Seconds: 3, Verdict: "not-kept", Spoiled: .3, Because: []string{"late"}, CannotWait: []string{"a/h"},
		Cables: []Carried{{From: "a/h", To: "s/p/1", Limit: 1, Bytes: 2, Packets: 3, Share: .4, Waited: .5, Lost: 6}}}
	if got, err := n.Period(t.Context(), "ib"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("it is %+v, %v", got, err)
	}
	says = network.ErrDown
	if got, err := n.Period(t.Context(), "ib"); err != ErrDown || !reflect.DeepEqual(got, Period{}) {
		t.Errorf("of one that is down it is %+v, %v", got, err)
	}
	if !slices.Contains(Verdicts, "cannot-tell") || len(Verdicts) != len(fabric.Verdicts) {
		t.Errorf("the verdicts are %q", Verdicts)
	}
}
