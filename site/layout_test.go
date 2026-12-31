// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/roost/format/layoutfile"
)

// pod is a hall of two racks of the roost, and a rack that is in no hall.
const pod = head + `places:
  hall: {kind: hall, layout: pod}
  "r{1..2}": {kind: rack, in: hall, at: "row-1/{1..2}"}
  lone: {kind: rack, layout: gpu-rack}
  plain: {kind: rack, in: hall}
kinds:
  node: {platform: gpu-node}
  leaf: {platform: leaf}
  card: {platform: card}
feeds: {whip: {at: r1/panel}}
buses: {bar: {at: r2/leaf-1, from: ["r1-node-{1..2}"]}}
enclosures:
  "r1-node-{1..2}": {kind: node, at: "r1/node-{1..2}"}
  leaf: {kind: leaf, at: lone/leaf-1}
  inner: {kind: card, in: r1-node-2}
  old: {kind: node, at: plain/12}
  loose: {kind: node, at: r1}
`

// laid gives the places of pod what a roost has for them.
func laid(s *Site) error {
	rack := &layoutfile.Rack{Units: 48, Spots: []layoutfile.Spot{
		{Name: "node-1", Platform: "gpu-node", Unit: 2, Units: 8, Faces: layoutfile.Front, Breathes: layoutfile.Front},
		{Name: "node-2", Platform: "gpu-node", Unit: 10, Units: 8, Faces: layoutfile.Front, Breathes: layoutfile.Front},
		{Name: "panel", Unit: 30, Units: 1, Faces: layoutfile.Front},
		{Name: "leaf-1", Platform: "leaf", Unit: 40, Units: 1, Faces: layoutfile.Rear, Breathes: layoutfile.Rear}}}
	s.Racks = map[string]*layoutfile.Rack{"lone": rack}
	s.Halls = map[string]*layoutfile.Hall{"hall": {Stands: []layoutfile.Stand{{Row: "row-1", Number: 1, Rack: "gpu-rack"},
		{Row: "row-1", Number: 2, Rack: "gpu-rack"}, {Row: "row-2", Number: 1, Rack: "gpu-rack"}}}}
	for name := range s.Places {
		if s.Stand(name) != nil {
			s.Racks[name] = rack
		}
	}
	return nil
}

func TestLayout(t *testing.T) {
	for name, c := range map[string]struct {
		platforms                       func(*Site) error
		first, second, leaf, panel, bar int
	}{
		"by its roost":    {laid, 2, 10, 40, 30, 40},
		"without a roost": {nil, 0, 0, 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			s, err := ReadWith(strings.NewReader(pod), c.platforms)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := s.Places["r2"], (Place{Kind: "rack", In: "hall", Row: "row-1", Number: 2}); got != want {
				t.Errorf("r2 is %+v, want %+v", got, want)
			}
			if got := s.Places["lone"].Layout; got != "gpu-rack" {
				t.Errorf("lone is laid out as %q", got)
			}
			for at, want := range map[Position]Position{
				s.Enclosures["r1-node-1"].At: {Place: "r1", Unit: c.first, Slot: "node-1"},
				s.Enclosures["r1-node-2"].At: {Place: "r1", Unit: c.second, Slot: "node-2"},
				s.Enclosures["leaf"].At:      {Place: "lone", Unit: c.leaf, Slot: "leaf-1"},
				s.Enclosures["old"].At:       {Place: "plain", Unit: 12},
				s.Enclosures["loose"].At:     {Place: "r1"},
				s.Feeds["whip"].At:           {Place: "r1", Unit: c.panel, Slot: "panel"},
				s.Buses["bar"].At:            {Place: "r2", Unit: c.bar, Slot: "leaf-1"},
			} {
				if at != want {
					t.Errorf("it is at %+v, want %+v", at, want)
				}
			}
			if in, of := s.Enclosures["inner"].At, s.Enclosures["r1-node-2"].At; in != of {
				t.Errorf("what sits in one at %+v is at %+v", of, in)
			}
			out, err := WriteOut([]byte(pod), c.platforms, func(string, *Enclosure) {})
			if err != nil {
				t.Fatal(err)
			}
			if again, err := ReadWith(bytes.NewReader(out), c.platforms); err != nil || !reflect.DeepEqual(again, s) {
				t.Errorf("written out it is %+v, %v\nand was %+v", again, err, s)
			}
		})
	}
}

func TestLayoutOfARepeat(t *testing.T) {
	s, err := ReadWith(strings.NewReader(head+`places: {hall: {kind: hall, layout: pod}}
kinds: {node: {platform: gpu-node}}
repeat:
  - for: {rack: ["r{1..2}"], n: ["{1..2}"], of: ["{1..2}"], as: [gpu-rack, gpu-rack]}
    places:
      "{rack}": {kind: rack, in: hall, at: "row-1/{n}"}
      "far-{of}": {kind: rack, layout: "{as}"}
    enclosures:
      "{rack}-node-{1..2}": {kind: node, at: "{rack}/node-{1..2}"}
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if r2, far, node := s.Places["r2"], s.Places["far-2"], s.Enclosures["r2-node-2"].At; r2.Row != "row-1" || r2.Number != 2 ||
		far.Layout != "gpu-rack" || node != (Position{Place: "r2", Slot: "node-2"}) {
		t.Errorf("it has %+v, %+v and %+v", r2, far, node)
	}
}

func TestLayoutRefuses(t *testing.T) {
	more := func(section, row string) string {
		return strings.Replace(pod, section+":\n", section+":\n  "+row+"\n", 1)
	}
	for name, c := range map[string]struct {
		text, says string
		roost      bool // that only a roost tells
	}{
		"a number where there are slots": {more("enclosures", "x: {kind: node, at: r2/12}"),
			`enclosures.x.at: not as a site file is written: "12" is no name of a slot, and r2 has a layout`, false},
		"a slot where there is no layout": {more("enclosures", "x: {kind: node, at: plain/node-1}"),
			`enclosures.x.at: not as a site file is written: "node-1" is not a unit, and plain has no layout`, false},
		"a slot twice": {more("enclosures", "x: {kind: node, at: r1/node-2}"),
			"enclosures.x.at: not as a site file is written: r1-node-2 has r1/node-2", false},
		"a place at a spot, in none": {more("places", "x: {kind: rack, at: row-1/1}"),
			"places.x.at: not as a site file is written: it is in no place", false},
		"a place at a spot of one with no layout": {more("places", "x: {kind: rack, in: plain, at: row-1/1}"),
			"places.x.at: not as a site file is written: plain has no layout", false},
		"a place with a layout at a spot": {more("places", "x: {kind: rack, in: hall, at: row-2/1, layout: gpu-rack}"),
			"places.x.layout: not as a site file is written: what stands at row-2/1", false},
		"a place with a layout in one that has": {more("places", "x: {kind: rack, in: hall, layout: gpu-rack}"),
			"places.x.layout: not as a site file is written: hall has one", false},
		"two at a spot": {more("places", "x: {kind: rack, in: hall, at: row-1/2}"),
			"places.x.at: not as a site file is written: r2 is at row-1/2", false},
		"a row alone": {more("places", "x: {kind: rack, in: hall, at: row-1}"),
			`places.x.at: not as a site file is written: "row-1" is not a row and a number`, false},
		"a row and a slot": {more("places", "x: {kind: rack, in: hall, at: row-1/a}"), `"row-1/a" is not a row and`, false},
		"number 0":         {more("places", "x: {kind: rack, in: hall, at: row-1/0}"), `"row-1/0" is not a row and`, false},
		"a layout with a range": {more("places", `"x{1..2}": {kind: rack, layout: "rack-{1..2}"}`),
			`places.x{1..2}.layout: not as a site file is written: "rack-{1..2}" is no name of a layout`, false},

		"a spot that is not there": {more("places", "x: {kind: rack, in: hall, at: row-2/2}"),
			"places.x.at: not as the roost has it laid out: hall has no row-2/2, and it has row-1/1, row-1/2, row-2/1", true},
		"a place that stands in a rack": {more("places", "x: {kind: rack, in: lone, at: row-1/1}"),
			"places.x.at: not as the roost has it laid out: lone is a rack", true},
		"a slot that is not there": {more("enclosures", "x: {kind: node, at: r2/node-3}"),
			"enclosures.x.at: not as the roost has it laid out: r2 has no slot node-3, and it has node-1, node-2, panel, leaf-1",
			true},
		"a feed at a slot that is not there": {strings.Replace(pod, "whip: {at: r1/panel}", "whip: {at: r1/none}", 1),
			"feeds.whip.at: ", true},
		"a bus at a slot that is not there": {strings.Replace(pod, "bar: {at: r2/leaf-1", "bar: {at: r2/none", 1),
			"buses.bar.at: ", true},
		"a slot of a hall": {more("enclosures", "x: {kind: node, at: hall/node-1}"),
			"enclosures.x.at: not as the roost has it laid out: hall is a hall, which has no slots", true},
		"another platform": {more("enclosures", "x: {kind: leaf, at: r2/node-1}"),
			"enclosures.x.kind: not as the roost has it laid out: leaf is of the platform leaf, and r2/node-1 is for gpu-node",
			true},
		"a machine where there is none": {more("enclosures", "x: {kind: leaf, at: r2/panel}"),
			"leaf is of the platform leaf, and r2/panel is for no machine", true},
		"one of a repeat": {pod + `repeat: [{for: {n: [a, b]}, enclosures: {"{n}": {kind: node, at: "r2/{n}"}}}]`,
			"repeat[0] with n a: enclosures.{n}.at: not as the roost has it laid out: r2 has no slot a", true},
	} {
		t.Run(name, func(t *testing.T) {
			rule := map[bool]error{false: ErrForm, true: ErrLayout}[c.roost]
			if _, err := ReadWith(strings.NewReader(c.text), laid); !errors.Is(err, rule) || !strings.Contains(err.Error(),
				c.says) {
				t.Errorf("it gives %v, want %s", err, c.says)
			}
			if _, err := Read(strings.NewReader(c.text)); (err == nil) != c.roost {
				t.Errorf("without a roost it gives %v", err)
			}
		})
	}
}

// A machine takes its air from the side that it breathes at, and blows it out at the other.
func TestAir(t *testing.T) {
	s, err := ReadWith(strings.NewReader(pod+"  far: {kind: leaf, at: r2/leaf-1}\n"), func(s *Site) error {
		err := laid(s)
		s.Halls["hall"].Stands[0].RearAisle, s.Halls["hall"].Stands[1].RearAisle = "hot-1", "hot-1"
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]string{"r1-node-1": {"", "hot-1"}, "far": {"hot-1", ""}, "inner": {"", "hot-1"}} {
		if in, out, is := s.Air(name); in != want[0] || out != want[1] || !is {
			t.Errorf("%s breathes from %q and blows into %q, %t; want %q", name, in, out, is, want)
		}
	}
	for _, name := range []string{"leaf", "old", "loose"} {
		if in, out, is := s.Air(name); is {
			t.Errorf("%s, of which nothing is told, breathes from %q and blows into %q", name, in, out)
		}
	}
}
