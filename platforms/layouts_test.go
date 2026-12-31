// SPDX-License-Identifier: BSD-3-Clause

package platforms

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/parliament/site"
)

const hallRoost = "../examples/hall/roost"

const inHall = `apiVersion: parliament/v0
kind: Site
places:
  hall: {kind: hall, layout: hall}
  t1: {kind: rack, in: hall, at: row-2/1}
  "d{1..2}": {kind: rack, in: hall, at: "row-3/{1..2}"}
  own: {kind: rack, layout: own-rack}
  plain: {kind: rack}
`

func TestLayouts(t *testing.T) {
	s, err := read(hallRoost, inHall+"kinds: {node: {platform: node}, tray: {platform: tray}}\nenclosures:\n"+
		"  n: {kind: node, at: d2/node-2}\n"+
		"  \"t-{1..4}\": {kind: tray, at: \"t1/tray-{1..4}\"}\n  o: {kind: tray, at: own/tray-1}\n")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]int{"n": 6, "t-1": 4, "t-4": 7, "o": 6} {
		if at := s.Enclosures[name].At; at.Unit != want {
			t.Errorf("%s is at %+v, want the unit %d", name, at, want)
		}
	}
	if got := slices.Sorted(maps.Keys(s.Racks)); !slices.Equal(got, []string{"d1", "d2", "own", "t1"}) || len(s.Halls) != 1 {
		t.Errorf("there are the racks %q and %d halls", got, len(s.Halls))
	}
	if s.Racks["d1"].Door == nil || s.Racks["t1"].Door != nil || s.Racks["own"].Manifolds[0].FedBy != "cdu" {
		t.Error("the racks are not those of the roost")
	}
}

// A site has its halls and racks though it has no enclosure yet, and one without a layout has none of them.
func TestLayoutsWithoutKinds(t *testing.T) {
	if s, err := read(hallRoost, inHall); err != nil || s.Halls["hall"] == nil || s.Racks["t1"] == nil {
		t.Errorf("it is %+v, %v", s, err)
	}
	if s, err := read(hallRoost, "apiVersion: parliament/v0\nkind: Site\n"); err != nil || s.Halls != nil || s.Racks != nil {
		t.Errorf("it is %+v, %v", s, err)
	}
}

func TestLayoutsRefused(t *testing.T) {
	broken := t.TempDir()
	if err := os.CopyFS(broken, os.DirFS(hallRoost)); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{"racks/hall.yaml": "", "racks/bad.yaml": "apiVersion: roost/v1\nkind: Rack\n"} {
		if err := os.WriteFile(filepath.Join(broken, file), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const top = "apiVersion: parliament/v0\nkind: Site\nplaces:\n"
	for name, c := range map[string]struct {
		roost, text string
		is          error
		says        []string
	}{
		"one that is not there": {hallRoost, top + "  a: {kind: hall, layout: pod}\n  b: {kind: rack, layout: x}\n", ErrLayout,
			[]string{`places.a.layout: no such layout: "pod", and the roost has the halls hall, ` +
				`and the racks cdu-rack, door-rack, `,
				`places.b.layout: no such layout: "x"`}},
		"a roost with none": {rackRoost, top + "  a: {kind: hall, layout: pod}\n", ErrLayout,
			[]string{"the roost has the halls none, and the racks none"}},
		"a hall and a rack of one name": {broken, top + "  a: {kind: hall, layout: hall}\n", ErrLayout,
			[]string{`places.a.layout: no such layout: "hall" is a hall and a rack`}},
		"one that is broken": {broken, top + "  a: {kind: rack, layout: bad}\n", nil, []string{"places.a.layout: ", "bad"}},
		"a spot that the hall has not": {hallRoost,
			top + "  h: {kind: hall, layout: hall}\n  a: {kind: rack, in: h, at: row-9/1}\n",
			site.ErrLayout, []string{"places.a.at: ", "h has no row-9/1"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := read(c.roost, c.text)
			if err == nil || c.is != nil && !errors.Is(err, c.is) {
				t.Fatalf("it gives %v", err)
			}
			for _, says := range c.says {
				if !strings.Contains(err.Error(), says) {
					t.Errorf("%v does not say %s", err, says)
				}
			}
		})
	}
}
