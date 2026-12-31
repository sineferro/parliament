// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/roost/format/layoutfile"
)

// cooled has two racks with a manifold that is fed from outside, one of them with a tray missing, one that feeds itself, and a
// cabinet with what feeds the others.
const cooled = head + `places:
  hall: {kind: hall, layout: pod}
  "r{1..3}": {kind: rack, in: hall, at: "row-1/{1..3}"}
  far: {kind: rack, in: hall, at: row-1/4}
  plain: {kind: rack, in: hall}
kinds: {tray: {platform: tray}, cdu: {platform: cdu}}
enclosures:
  "r1-{1..2}": {kind: tray, at: "r1/tray-{1..2}"}
  r2-2: {kind: tray, at: r2/tray-2}
  "r3-{1..2}": {kind: tray, at: "r3/tray-{1..2}"}
  "cdu-{1..2}": {kind: cdu, at: hall}
  own: {kind: cdu, at: r3/cdu}
  extra: {kind: tray, at: plain}
`

func plumbed(s *Site) error {
	spots := []layoutfile.Spot{{Name: "cdu", Platform: "cdu", Unit: 1, Units: 4}, {Name: "tray-1", Platform: "tray", Unit: 5,
		Units: 1},
		{Name: "tray-2", Platform: "tray", Unit: 6, Units: 1}}
	main := layoutfile.Manifold{Name: "main", Serves: []string{"tray-1", "tray-2"}}
	outside := &layoutfile.Rack{Units: 24, Spots: spots, Door: &layoutfile.Door{}, Manifolds: []layoutfile.Manifold{main}}
	main.FedBy = "cdu"
	itself := &layoutfile.Rack{Units: 24, Spots: spots, Manifolds: []layoutfile.Manifold{main}}
	s.Racks = map[string]*layoutfile.Rack{"r1": outside, "r2": outside, "r3": itself, "far": itself}
	hall := &layoutfile.Hall{}
	for i := range 4 {
		hall.Stands = append(hall.Stands, layoutfile.Stand{Row: "row-1", Number: i + 1})
	}
	s.Halls = map[string]*layoutfile.Hall{"hall": hall}
	return nil
}

func TestLoops(t *testing.T) {
	hall := Position{Place: "hall"}
	for name, c := range map[string]struct {
		row   string
		want  Loop
		roost bool // that only a roost tells what is on it
	}{
		"by names, from outside": {"{at: hall, serves: [extra]}", Loop{At: hall, Serves: []string{"extra"}}, false},
		"at a slot":              {"{at: r1/cdu}", Loop{At: Position{Place: "r1", Unit: 1, Slot: "cdu"}}, false},
		"fed by one of two": {`{at: hall, from: ["cdu-{1..2}"], serves: [extra]}`,
			Loop{At: hall, Serves: []string{"extra"}, From: []string{"cdu-1", "cdu-2"}, Need: 1}, false},
		"fed by both": {`{at: hall, from: ["cdu-{1..2}"], need: 2}`,
			Loop{At: hall, From: []string{"cdu-1", "cdu-2"}, Need: 2}, false},
		"doors": {`{at: hall, serves: ["r{1..2}/door", extra]}`,
			Loop{At: hall, Serves: []string{"extra"}, Doors: []string{"r1", "r2"}}, false},
		"manifolds, of which one has an empty slot": {`{at: hall, from: [cdu-1], serves: [extra, "r{1..2}/main"]}`,
			Loop{At: hall, Serves: []string{"extra", "r1-1", "r1-2", "r2-2"}, From: []string{"cdu-1"}, Need: 1,
				Manifolds: []Manifold{{"r1", "main"}, {"r2", "main"}}, Left: LeftOfLoop{Serves: []string{"r1-1", "r1-2",
					"r2-2"}}}, true},
		"a manifold that its rack feeds": {`{at: r3, serves: [r3/main]}`,
			Loop{At: Position{Place: "r3"}, Serves: []string{"r3-1", "r3-2"}, From: []string{"own"}, Need: 1,
				Manifolds: []Manifold{{"r3", "main"}}, Left: LeftOfLoop{Serves: []string{"r3-1", "r3-2"}, From: true}}, true},
	} {
		t.Run(name, func(t *testing.T) {
			text := cooled + "loops: {cool: " + c.row + "}\n"
			s, err := ReadWith(strings.NewReader(text), plumbed)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Loops["cool"]; !reflect.DeepEqual(got, c.want) {
				t.Errorf("it is\n%+v, want\n%+v", got, c.want)
			}
			if _, err := Read(strings.NewReader(text)); c.roost != errors.Is(err, ErrRoost) || !c.roost && err != nil {
				t.Errorf("without a roost it gives %v", err)
			}
		})
	}
}

func TestLoopsOfARepeat(t *testing.T) {
	s, err := ReadWith(strings.NewReader(cooled+`repeat:
  - for: {n: ["{1..2}"]}
    loops: {"loop-{n}": {at: "r{n}", from: ["cdu-{n}"], serves: ["r{n}/main", "r{n}/door"]}}
`), plumbed)
	if err != nil {
		t.Fatal(err)
	}
	want := Loop{At: Position{Place: "r2"}, Serves: []string{"r2-2"}, From: []string{"cdu-2"}, Need: 1, Doors: []string{"r2"},
		Manifolds: []Manifold{{"r2", "main"}}, Left: LeftOfLoop{Serves: []string{"r2-2"}}}
	if got := s.Loops["loop-2"]; !reflect.DeepEqual(got, want) {
		t.Errorf("it is\n%+v, want\n%+v", got, want)
	}
}

func TestLoopsRefuse(t *testing.T) {
	const form, laid = "not as a site file is written: ", "not as the roost has it laid out: "
	for name, c := range map[string]struct {
		rows string
		is   error
		says string
	}{
		"fed by nothing that is there": {"a: {at: hall, from: [hall]}", ErrForm,
			`loops.a.from: ` + form + `"hall" is not in enclosures`},
		"a need of none": {"a: {at: hall, need: 1}", ErrForm,
			"loops.a.need: " + form + "it is of a loop with from"},
		"a need of more than feed it": {"a: {at: hall, from: [cdu-1], need: 2}", ErrForm,
			"loops.a.need: " + form + "it needs 2 of 1"},
		"serves what feeds it": {"a: {at: hall, from: [cdu-1], serves: [cdu-1]}", ErrForm,
			"loops.a: " + form + "a circle: a from cdu-1 from a"},
		"serves by another what feeds it": {"a: {at: hall, from: [cdu-1], serves: [cdu-2]}, " +
			"b: {at: hall, from: [cdu-2], serves: [cdu-1]}",
			ErrForm, "a circle: a from cdu-1 from b from cdu-2 from a"},
		"what is no enclosure": {"a: {at: hall, serves: [r1]}", ErrForm, `loops.a.serves: ` + form + `"r1" is not in enclosures`},
		"a part of no place": {"a: {at: hall, serves: [cdu-1/main]}", ErrForm,
			`loops.a.serves: ` + form + `"cdu-1" is not in places`},
		"a part of a place with no layout": {"a: {at: hall, serves: [plain/door]}", ErrForm,
			"loops.a.serves: " + form + "plain has no layout"},
		"one twice": {"a: {at: hall, serves: [r1/main, r1-2]}", ErrForm, `loops.a.serves: ` + form + `"r1-2" is there twice`},
		"a manifold twice": {"a: {at: hall, serves: [r1/main]}, b: {at: hall, serves: [r1/main]}", ErrForm,
			"loops.b.serves: " + form + "r1/main is on a already"},
		"a door twice": {"a: {at: hall, serves: [r1/door]}, b: {at: hall, serves: [r1/door]}", ErrForm,
			"loops.b.serves: " + form + "r1/door is on a already"},
		"a door that is not there": {"a: {at: hall, serves: [r3/door]}", ErrLayout,
			"loops.a.serves: " + laid + "r3 has no cooled door"},
		"a manifold that is not there": {"a: {at: hall, serves: [r1/left]}", ErrLayout,
			"loops.a.serves: " + laid + "r1 has no manifold left, and it has main"},
		"a manifold of a hall": {"a: {at: hall, serves: [hall/main]}", ErrLayout, "loops.a.serves: " + laid + "hall is a hall"},
		"a door of a hall":     {"a: {at: hall, serves: [hall/door]}", ErrLayout, "loops.a.serves: " + laid + "hall is a hall"},
		"a source beside that of the rack": {"a: {at: hall, from: [cdu-1], serves: [r3/main]}", ErrLayout,
			"loops.a.from: " + laid + "r3/main is fed by r3/cdu"},
		"a need of what the rack feeds": {"a: {at: hall, need: 1, serves: [r3/main]}", ErrForm, "loops.a.need: "},
		"what feeds it in the rack is not there": {"a: {at: hall, serves: [far/main]}", ErrLayout,
			"loops.a.serves: " + laid + "far/main is fed by far/cdu, where no enclosure is"},
		"at no slot": {"a: {at: r1/none}", ErrLayout, "loops.a.at: " + laid + "r1 has no slot none"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ReadWith(strings.NewReader(cooled+"loops: {"+c.rows+"}\n"), plumbed)
			if !errors.Is(err, c.is) || !strings.Contains(err.Error(), c.says) {
				t.Errorf("it gives %v, want %s", err, c.says)
			}
		})
	}
	two := func(s *Site) error {
		err := plumbed(s)
		s.Racks["r1"] = s.Racks["r3"]
		return err
	}
	const text = "loops: {a: {at: hall, serves: [r1/main, r3/main]}}\n"
	_, err := ReadWith(strings.NewReader(strings.Replace(cooled, "own:", "own1: {kind: cdu, at: r1/cdu}\n  own:", 1)+text), two)
	if !errors.Is(err, ErrLayout) || !strings.Contains(err.Error(), "r3/main is fed by r3/cdu, and r1/main by r1/cdu") {
		t.Errorf("two that feed themselves on one loop give %v", err)
	}
}
