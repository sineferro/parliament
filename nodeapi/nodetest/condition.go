// SPDX-License-Identifier: BSD-3-Clause

package nodetest

import (
	"testing"

	"github.com/sineferro/parliament/nodeapi"
)

// DetectorPlatform is the platform of the roost of examples/rack that has a leak detector, and Detector is that.
const (
	DetectorPlatform = "tray"
	Detector         = "leak0"
)

// TakesCondition runs how a node is told what a detector of it finds, on a rig where it finds nothing.
func TakesCondition(t *testing.T, start Rig, detector string) {
	r, key := &rig{t, start}, detector+".health"
	find := func(health string) nodeapi.Act {
		return nodeapi.Act{Name: "machine-condition", Body: map[string]string{"component": detector, "health": health}}
	}
	r.holds(map[string]string{key: "ok"})
	seq, saved := need(r, r.Node.Machine).Seq, need(r, r.Node.Snapshot)
	r.do(find("warning"), find("warning"), find("critical"))
	if got, _ := r.changed(seq, key); len(got) != 2 || got[0] != "warning" || got[1] != "critical" {
		r.Errorf("its changes show %q, want each health once", got)
	}
	r.do(loss(r.Feed), restore(r.Feed))
	r.holds(map[string]string{key: "critical"})
	r.do(find("ok"))
	r.holds(map[string]string{key: "ok"})
	r.do(find("critical"))
	if err := r.Node.Restore(r.Context(), saved); err != nil {
		r.Fatal(err)
	}
	r.holds(map[string]string{key: "ok"})
}
