// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/roost/platform/physics"
)

func TestPlant(t *testing.T) {
	s, err := Read(strings.NewReader(head + "plant: hall\n"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Plant != "hall" {
		t.Errorf("it is %q", s.Plant)
	}
	for _, bad := range []string{"plant: ../hall", "plant: {file: p.yaml}"} {
		if _, err := Read(strings.NewReader(head + bad)); !errors.Is(err, ErrForm) {
			t.Errorf("%s gives %v", bad, err)
		}
	}
}

func TestEdge(t *testing.T) {
	k := Kind{Load: "q:chassis.power"}
	if tells, inputs := k.Edge(); tells != nil || inputs != nil {
		t.Errorf("without physics it is %q and %q", tells, inputs)
	}
	k.Physics = &physics.Device{Air: physics.Air{Inlet: "in", Flow: "blows"}, Tells: map[string]string{physics.Exhaust: "out"},
		Coolant: []physics.Coolant{{Inlet: "cold", Stream: physics.Stream{Tells: map[string]string{physics.Heat: "heat"}}}},
		Feeds:   []physics.Feed{{Tells: map[string]string{physics.Draw: "a"}}, {}}}
	k.Cap = &Cap{Signal: "cap", Parts: []string{"q:one", "q:two"}}
	tells, inputs := k.Edge()
	if !slices.Equal(tells, []string{"q:chassis.power", "q:out", "q:heat", "q:a", "q:one", "q:two"}) ||
		!slices.Equal(inputs, []string{"in", "blows", "cold", "cap"}) {
		t.Errorf("it is %q and %q", tells, inputs)
	}
}
