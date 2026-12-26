// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// hall is what the racks of a row are fed from and cooled by. Its loop names what is in the racks.
const hall = head + `
kinds:
  shelf: {platform: demo}
  tray: {platform: demo, ports: {"p{0..1}": 2}}
  other: {platform: demo, ports: {"p{0..1}": 4}}
places: {"row{1..2}": {kind: row}, spare: {kind: rack}}
feeds: {"row{1..2}-feed": {at: "row{1..2}"}}
loops: {coolant: {at: row1, serves: ["r9-t{1..2}", "r10-t{1..2}"]}}
enclosures: {lone: {kind: tray, at: spare/1, feeds: {from: [r10-bus]}}}
links: [{a: lone/p0, b: lone/p1}]
`

// racks is two racks: each takes its row's feed, and the second has other trays, at other units and at addresses of their own.
const racks = `repeat:
  - for: {rack: ["r{9..10}"], row: ["row{1..2}"], kind: [tray, other], units: ["2..3", "5,8"], port: [81, 91]}
    places: {"{rack}": {kind: rack, in: "{row}"}}
    feeds: {"{rack}-aux": {at: "{rack}", capacity: 9}}
    buses: {"{rack}-bus": {at: "{rack}", from: ["{rack}-s"], capacity: 5}}
    loops: {"{rack}-loop": {at: "{rack}", serves: ["{rack}-t{1..2}"]}}
    enclosures:
      "{rack}-s": {kind: shelf, at: "{rack}/1", feeds: {from: ["{row}-feed", "{rack}-aux"], need: 2}, vm: "{rack}.yaml"}
      "{rack}-t{1..2}": {kind: "{kind}", at: "{rack}/{{units}}", feeds: {from: ["{rack}-bus"]}, attach: "h{1..2}:{port}",
        bmc: {redfish: "h{1..2}:4{port}", ipmi: "h{1..2}:6{port}"}}
    links:
      - {a: "{rack}-t1/p{0..1}", b: "{rack}-t2/p{0..1}", path: "{rack}-c"}
`

func TestRepeatIsAsWrittenOut(t *testing.T) {
	got := mustRead(t, hall+racks)

	out := strings.Replace(hall, "spare: {kind: rack}", `spare: {kind: rack}, "r{9..10}": {kind: rack, in: "row{1..2}"}`, 1)
	out = strings.Replace(out, "feeds: {", `feeds: {"r{9..10}-aux": {at: "r{9..10}", capacity: 9}, `, 1)
	out = strings.Replace(out, "loops: {", `loops: {r9-loop: {at: r9, serves: [r9-t1, r9-t2]}, `+
		`r10-loop: {at: r10, serves: [r10-t1, r10-t2]}, `, 1)
	out = strings.Replace(out, "enclosures: {", `buses: {r9-bus: {at: r9, from: [r9-s], capacity: 5}, `+
		`r10-bus: {at: r10, from: [r10-s], capacity: 5}}
enclosures: {
  r9-s: {kind: shelf, at: r9/1, feeds: {from: [row1-feed, r9-aux], need: 2}, vm: r9.yaml},
  r10-s: {kind: shelf, at: r10/1, feeds: {from: [row2-feed, r10-aux], need: 2}, vm: r10.yaml},
  "r9-t{1..2}": {kind: tray, at: "r9/{2,3}", feeds: {from: [r9-bus]}, attach: "h{1..2}:81",
    bmc: {redfish: "h{1..2}:481", ipmi: "h{1..2}:681"}},
  "r10-t{1..2}": {kind: other, at: "r10/{5,8}", feeds: {from: [r10-bus]}, attach: "h{1..2}:91",
    bmc: {redfish: "h{1..2}:491", ipmi: "h{1..2}:691"}},
  `, 1)
	out = strings.Replace(out, "b: lone/p1}", `b: lone/p1}, {a: "r9-t1/p{0..1}", b: "r9-t2/p{0..1}", path: r9-c},
  {a: "r10-t1/p{0..1}", b: "r10-t2/p{0..1}", path: r10-c}`, 1)
	if want := mustRead(t, out); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestRepeatRefuses(t *testing.T) {
	fixed, _, _ := strings.Cut(hall, "loops:")
	repeat := func(names, parts string) string {
		return fixed + "repeat:\n  - {for: {" + names + "}, " + parts + "}\n"
	}
	const rack, place = `rack: ["r{1..2}"]`, `places: {"{rack}": {kind: rack}}`
	const second = "repeat[0] with rack r2: "
	for _, tc := range []struct {
		name, text string
		rule       error
		says       string
	}{
		{"no names", repeat("", place), ErrForm, "repeat[0].for: "},
		{"a name for nothing", repeat("rack: []", place), ErrForm, "repeat[0].for.rack: "},
		{"too few names", repeat(rack+", row: [row1]", place), ErrForm, "repeat[0].for.row: "},
		{"names left over", repeat(rack+`, row: ["row{1..3}"]`, place), ErrForm, "repeat[0].for.row: "},
		{"a range within a name's", repeat(`rack: ["r{2..1}"]`, place), ErrForm, "repeat[0].for.rack: "},
		{"a number as the word", repeat(`"1": [r1]`, place), ErrForm, "repeat[0].for.1: "},
		{"too many names", repeat(fmt.Sprintf(`rack: [a, "r{1..%d}"]`, MaxEnclosures), place), ErrForm, "repeat[0].for.rack: "},
		{"an unknown key", repeat(rack, "racks: {}"), ErrForm, "racks"},
		{"a kind", repeat(rack, `kinds: {"{rack}": {platform: demo}}`), ErrForm, "kinds"},
		{"a word that is not there", repeat(rack, `places: {"{rack}": {kind: rack, in: "{rakc}"}}`), ErrForm, `"{rakc}"`},
		{"a word outside", strings.Replace(hall, "lone: ", `"{rack}": `, 1) + racks, ErrForm, "enclosures.{rack}: "},

		{"one key for all", repeat(rack, `places: {r: {kind: rack}}`), ErrForm, second + "places.r: "},
		{"the key of the file's own", repeat(`rack: [r1, spare]`, place), ErrForm,
			"repeat[0] with rack spare: places.{rack}: "},
		{"a name through another range", repeat(rack, `places: {"{rack}": {kind: rack}, "x{rack}{1..2}": {kind: x}}, `+
			`feeds: {"xr2{1..2}": {at: "{rack}"}}`), ErrForm, "feeds.xr2{1..2}: "},

		{"a place in none", repeat(rack+", in: [row1, row9]", `places: {"{rack}": {kind: rack, in: "{in}"}}`), ErrForm,
			"repeat[0] with in row9, rack r2: places.{rack}.in: "},
		{"a feed at no place", repeat(rack+", at: [row1, row9]", `feeds: {"{rack}-f": {at: "{at}"}}`), ErrForm,
			"repeat[0] with at row9, rack r2: feeds.{rack}-f.at: "},
		{"a bus at no place", repeat(rack+", at: [row1, row9]", `buses: {"{rack}-b": {at: "{at}"}}`), ErrForm,
			"repeat[0] with at row9, rack r2: buses.{rack}-b.at: "},
		{"a bus with no source", repeat(rack, `buses: {"{rack}-b": {at: spare, from: [e]}}`), ErrForm,
			"repeat[0] with rack r1: buses.{rack}-b.from: "},
		{"a loop at no place", repeat(rack+", at: [row1, row9]", `loops: {"{rack}-l": {at: "{at}"}}`), ErrForm,
			"repeat[0] with at row9, rack r2: loops.{rack}-l.at: "},
		{"an enclosure of no kind", repeat(rack+", kind: [tray, gone]",
			`enclosures: {"{rack}-e": {kind: "{kind}", at: spare}}`), ErrForm,
			"repeat[0] with kind gone, rack r2: enclosures.{rack}-e.kind: "},
		{"a link's end taken", repeat(rack, `enclosures: {"{rack}-e": {kind: tray, at: spare}}, `+
			`links: [{a: "{rack}-e/p0", b: "{rack}-e/p1"}, {a: "{rack}-e/p0", b: r1-e/p1}]`), ErrForm,
			"repeat[0] with rack r1: links[1].a: "},
		{"a circle of places", repeat(rack, `places: {"{rack}-a": {kind: rack, in: "{rack}-b"}, `+
			`"{rack}-b": {kind: rack, in: "{rack}-a"}}`), ErrForm, "repeat[0] with rack r1: places.{rack}-a.in: "},
		{"a circle of power", repeat(rack,
			`enclosures: {"{rack}-e{1..2}": {kind: tray, at: spare, feeds: {from: ["{rack}-z"]}}}, `+
				`buses: {"{rack}-z": {at: spare, from: ["{rack}-e{1..2}"]}}`), ErrForm,
			"repeat[0] with rack r1: enclosures.{rack}-e{1..2}: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Read(strings.NewReader(tc.text))
			if !errors.Is(err, tc.rule) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("got %v, want %v that says %s", err, tc.rule, tc.says)
			}
		})
	}
}

// A small file must not become a large one, though each row in it is right.
func TestRepeatBoundsWhatItWritesOut(t *testing.T) {
	text := strings.Builder{}
	text.WriteString(hall + "repeat:\n  - for: {n: [\"{1..1000}\"]}\n    loops:\n")
	fmt.Fprintf(&text, "      l-{n}: {at: row1, serves: [%s]}\n", strings.Repeat("lone,", maxRepeated/4000))
	_, err := Read(strings.NewReader(text.String()))
	if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), "bytes") {
		t.Errorf("got %v", err)
	}
}
