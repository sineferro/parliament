// SPDX-License-Identifier: BSD-3-Clause

package timing

import (
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
)

// The lead is asked for at each wake, so it does not go over the nodes: what is put into one behind its back is not seen.
func TestLeadDoesNotGoOverTheNodes(t *testing.T) {
	clk := clock.NewDriven(time.Unix(0, 0))
	tm := New(clk, time.Time{}, 1, func(events.Event) {})
	for _, name := range []string{"a", "b"} {
		if err := tm.Join(t.Context(), name, fake.New(clk, fake.Config{})); err != nil {
			t.Fatal(err)
		}
	}
	was := tm.Lead(1)
	tm.members["a"].trip = float64(time.Second)
	if got := tm.Lead(1); got != was {
		t.Errorf("the lead is %v, and was %v", got, was)
	}
}
