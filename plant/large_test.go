// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/roost/platform/physics"
	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/platforms"
	"github.com/sineferro/parliament/site"
)

// rowed is the example's hall with so many rows of 10 racks in place of its own, each rack with two servers on a feed of its own.
// The servers say themselves what they do.
func rowed(tb testing.TB, rows int) (*site.Site, updraft.Plant) {
	tb.Helper()
	dir := tb.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../examples/hall/roost")); err != nil {
		tb.Fatal(err)
	}
	var h, s strings.Builder
	fmt.Fprintf(&h, "apiVersion: roost/v1\nkind: Hall\nfrom: invented\nsize: [9000, 3000, %d]\nrows:\n", rows*3000+3000)
	s.WriteString(`apiVersion: parliament/v0
kind: Site
places:
  hall: {kind: hall, layout: hall}
`)
	for r := range rows {
		fmt.Fprintf(&h, "  row-%d: {at: [1200, %d], faces: south, racks: {\"{1..10}\": node-rack}}\n", r+1, 1200+3000*r)
		fmt.Fprintf(&s, "  \"r{%d..%d}\": {kind: rack, in: hall, at: \"row-%d/{1..10}\"}\n", r*10+1, r*10+10, r+1)
	}
	fmt.Fprintf(&s, `kinds:
  node: {platform: node, powered: {host.power: "on"}, load: "q:chassis.power"}
feeds:
  "whip-{1..%d}": {at: hall, capacity: 90000}
plant: {file: plant.yaml, racks: {node-rack: strips}}
repeat:
  - for: {rack: ["{1..%[1]d}"]}
    enclosures:
      "n{rack}-{1..2}": {kind: node, at: "r{rack}/node-{1..2}", feeds: {from: ["whip-{rack}"]}}
`, rows*10)
	if err := os.WriteFile(filepath.Join(dir, "halls", "hall.yaml"), []byte(h.String()), 0o600); err != nil {
		tb.Fatal(err)
	}
	of, err := site.ReadWith(strings.NewReader(s.String()), platforms.Of(dir))
	if err != nil {
		tb.Fatal(err)
	}
	air := physics.Passage{Full: 0.1, Stops: 170}
	k := of.Kinds["node"]
	k.Physics = &physics.Device{Feeds: []physics.Feed{{}},
		Air:   physics.Air{Inlet: "in", Flow: "in.flow", Face: &physics.Face{Intake: air, Total: air}},
		Tells: map[string]string{physics.Exhaust: "out", physics.Speed: "speed"}}
	of.Kinds["node"] = k
	_, from := hall(tb)
	from.Loops, from.Kinds.Devices = nil, nil
	delete(from.Feeds, "power")
	room := from.Rooms["hall"]
	units := map[string]updraft.AirHandler{}
	for _, unit := range room.AirHandlers {
		for i := range rows {
			units[fmt.Sprintf("unit-%d", i+1)] = unit
		}
	}
	room.AirHandlers = units
	from.Rooms["hall"] = room
	return of, from
}

// A step may not cost more for each feed that is dark, or a large site is late for as long as it has no power.
func TestAStepInTheDarkIsNoLongerThanOneWithPower(t *testing.T) {
	s, from := rowed(t, 16)
	from.Feeds["main"], from.Feeds["whip-{1..160}"] = updraft.Feed{}, updraft.Feed{On: "main"}
	r := rigOf(t, s, from)
	step := func() float64 { return testing.AllocsPerRun(3, func() { r.goes(time.Second) }) }
	step()
	lit := step()
	r.do("feed/off", "main")
	r.goes(time.Second)
	if dark := step(); r.m.State().Feeds["whip-1"].On || dark > 2*lit {
		t.Errorf("a step makes %v things in the dark, and %v with power", dark, lit)
	}
}

// BenchmarkLarge is a second of the plant of a hall, by its rows of 20 servers, while the load of each server changes. In
// the dark the feed before all of theirs is off.
func BenchmarkLarge(b *testing.B) {
	for _, dark := range []bool{false, true} {
		for _, rows := range []int{1, 4, 16} {
			b.Run(fmt.Sprintf("dark=%v/%d machines", dark, rows*20), func(b *testing.B) { large(b, rows, dark) })
		}
	}
}

func large(b *testing.B, rows int, dark bool) {
	s, from := rowed(b, rows)
	from.Feeds["main"], from.Feeds["whip-{1.."+strconv.Itoa(rows*10)+"}"] = updraft.Feed{}, updraft.Feed{On: "main"}
	r := rigOf(b, s, from)
	if dark {
		if err := r.p.Do(Act{Do: "feed/off", Of: "main"}); err != nil {
			b.Fatal(err)
		}
		r.goes(time.Second)
	}
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		watts := fmt.Sprint(1000 + i%2*500)
		for name := range s.Enclosures {
			r.read[name] = facts.Reading{"q:chassis.power": watts, "q:out": watts, "q:speed": "0.5"}
		}
		r.goes(time.Second)
	}
	if why := r.p.Doubts(); why != nil || len(r.given) != rows*20 || r.m.State().Feeds["whip-1"].On == dark {
		b.Errorf("%d machines were told what comes to them, with %q", len(r.given), why)
	}
}
