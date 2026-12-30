// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"reflect"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/nmxc/gpuid"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
)

func TestStateOf(t *testing.T) {
	end := func(enclosure, port string) fabric.End { return fabric.End{Enclosure: enclosure, Port: port} }
	got := stateOf(reconcile.Cables{
		Links: []facts.LinkState{{A: "a/x/1", B: "b/p1", To: "c/p2", Up: true, Loss: 0.5,
			Delay: duration.Of(250 * time.Millisecond)},
			{A: "a/y", B: "b/p3", Delay: duration.Of(facts.MaxDelay)}},
		Enclosures: map[string]reconcile.Powered{"a": {On: true, Incarnation: 2, Life: 3, Hardware: 4},
			"b": {}, "c": {On: true}, "shelf": {On: true}},
	})
	want := fabric.State{
		Links: []fabric.Link{
			{A: end("a", "x/1"), B: end("b", "p1"), To: end("c", "p2"), Up: true, Loss: 0.5, Delay: 250 * time.Millisecond},
			{A: end("a", "y"), B: end("b", "p3"), Delay: time.Hour}},
		Enclosures: map[string]fabric.Enclosure{"a": {Powered: true, Run: fabric.Run{Incarnation: 2, Life: 3, Hardware: 4}},
			"b": {}, "c": {Powered: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("it is %+v, want %+v", got, want)
	}
}

func TestBMC(t *testing.T) {
	l := newLab(t, lan)
	l.bmcs["host-1"] = BMC{"127.0.0.1:1", "u", "p"}
	if b, err := l.bmc("host-1"); err != nil || b != (gpuid.BMC{Redfish: "127.0.0.1:1", User: "u", Password: "p"}) {
		t.Errorf("it is %+v, %v", b, err)
	}
	if _, err := l.bmc("alone"); err != gpuid.ErrNoBMC {
		t.Errorf("an enclosure without a BMC gives %v", err)
	}
}
