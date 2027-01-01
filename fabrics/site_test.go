// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"reflect"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/nmxc/gpuid"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
)

// pulled is the cause of a cable that somebody pulled.
var pulled = []facts.Cause{{Cause: "path-out"}}

func TestFactsOf(t *testing.T) {
	w := &wiring{links: map[[2]string]bool{}, enclosures: []string{"a", "b", "c"},
		isPort: func(e fabric.End) bool { return e.Port != "bmc" }}
	// What a cable is like that is in, moved, pulled, without power at an end, at a port that is not ready, and
	// moved to where no network is.
	links := []facts.LinkState{
		{A: "a/x/1", B: "b/p1", To: "c/p2", Up: true, Loss: 0.5, Delay: duration.Of(250 * time.Millisecond)},
		{A: "a/y", B: "b/p3", Why: pulled},
		{A: "a/z", B: "b/p4", Why: []facts.Cause{{Enclosure: "b", Cause: "no-power"}}},
		{A: "a/w", B: "c/p1", Why: []facts.Cause{{Enclosure: "c", Cause: "not-read"}}},
		{A: "a/u", B: "b/p5", To: "c/bmc", Up: true},
		{A: "a/v", B: "b/p6", To: "shelf/p1", Up: true},
	}
	for _, l := range links {
		w.links[[2]string{l.A, l.B}] = true
	}
	got := w.factsOf(reconcile.Cables{Links: append(links, facts.LinkState{A: "a/other", B: "b/other", Up: true}),
		Enclosures: map[string]reconcile.Powered{"a": {On: true, Incarnation: 2, Life: 3, Hardware: 4}, "b": {}, "c": {On: true},
			"shelf": {On: true}}})
	want := fabricapi.FactsState{
		Links: []fabricapi.FactsLink{
			{A: "a/x/1", B: "b/p1", To: "c/p2", Loss: 0.5, Delay: duration.Of(250 * time.Millisecond)},
			{A: "a/y", B: "b/p3", Out: true},
			{A: "a/z", B: "b/p4"},
			{A: "a/w", B: "c/p1", Out: true},
			{A: "a/u", B: "b/p5", Out: true},
			{A: "a/v", B: "b/p6", Out: true}},
		Enclosures: map[string]fabricapi.FactsEnclosure{"a": {Powered: true, Incarnation: 2, Life: 3, Hardware: 4}, "b": {},
			"c": {Powered: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("they are %+v, want %+v", got, want)
	}
}

// A BMC is asked for once for each run of a node, and only of those with GPUs on NVLink.
func TestBMC(t *testing.T) {
	a := newAlone(t, "networks: {nvl: {nvlink: {primary: leaf-1}}}")
	at := BMC{Redfish: "127.0.0.1:1", User: "u", Password: "p"}
	a.lab.bmcs["host-1"], a.lab.bmcs["leaf-1"] = at, at
	tell := func() { a.must(a.send(t.Context(), a.embedded, false)) }
	tell()
	if b, err := a.bmc("host-1"); err != nil || b != gpuid.BMC(at) {
		t.Errorf("it is %+v, %v", b, err)
	}
	for _, name := range []string{"host-2", "leaf-1"} { // which has none, and is a switch
		if _, err := a.bmc(name); err != gpuid.ErrNoBMC {
			t.Errorf("the BMC of %s gives %v", name, err)
		}
	}
	next := BMC{Redfish: "127.0.0.1:2", User: "u", Password: "p"}
	a.lab.bmcs["host-1"] = next
	tell()
	if b, _ := a.bmc("host-1"); b != gpuid.BMC(at) {
		t.Errorf("in the same run it is %+v", b)
	}
	a.set(func(c *reconcile.Cables) { c.Enclosures["host-1"] = reconcile.Powered{On: true, Incarnation: 2} })
	tell()
	if b, _ := a.bmc("host-1"); b != gpuid.BMC(next) {
		t.Errorf("in the next run it is %+v", b)
	}
}
