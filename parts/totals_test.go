// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/reconcile"
)

// The totals are the same however a site is cut. Of a part that is lost the last ones stand, and are marked as old.
func TestTotals(t *testing.T) {
	rack := func(watts float64) reconcile.Total {
		return reconcile.Total{Machines: map[string]int{"joined": 3}, Watts: watts}
	}
	want := reconcile.Totals{Site: reconcile.Total{Machines: map[string]int{"joined": 9}, Watts: 1200},
		Places: map[string]reconcile.Total{"r1": rack(200), "r2": rack(400), "r3": rack(600)},
		Rows:   map[string]reconcile.Total{}, Pods: map[string]reconcile.Total{}, Parts: map[string]reconcile.Total{}}
	for name, parts := range map[string]map[string][]string{"whole": nil, "two": two} {
		t.Run(name, func(t *testing.T) {
			want.Parts = map[string]reconcile.Total{}
			run(t, parts, func(w *world) {
				for _, tray := range []string{"a-", "b-"} {
					for n := 1; n <= 3; n++ {
						w.nodes[tray+strconv.Itoa(n)].Set("load", nodeapi.Value{Text: strconv.Itoa(100 * n)})
					}
				}
				w.rest(5 * time.Second)
				for part := range parts {
					want.Parts[part] = want.Places[part]
				}
				if got := w.keeper.Totals(); !reflect.DeepEqual(got, want) {
					t.Fatalf("the totals are\n%+v, want\n%+v", got, want)
				}
				if parts == nil {
					return
				}
				w.kill("r2")
				w.rest(2 * time.Second)
				lost := reconcile.Total{Machines: map[string]int{"unknown": 3}, Watts: 400, Old: 400}
				if got := w.keeper.Totals(); !reflect.DeepEqual(got.Places["r2"], lost) || got.Site.Watts != 1200 ||
					got.Site.Old != 400 || got.Places["r1"].Old != 0 {
					t.Errorf("without a part they are %+v", got)
				}
			})
		})
	}
}
