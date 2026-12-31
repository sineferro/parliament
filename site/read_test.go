// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

const head = "apiVersion: parliament/v0\nkind: Site\n"

// small is a site that each case adds to: s1 feeds bus, and bus feeds t1 and t2.
const small = head + `
places: {r1: {kind: rack}}
kinds:
  k: {platform: demo, ports: {"p{0..3}": 2}}
feeds: {whip: {at: r1}}
buses: {bus: {at: r1, from: [s1]}}
enclosures:
  s1: {kind: k, at: r1, feeds: {from: [whip]}}
  t1: {kind: k, at: r1/1, feeds: {from: [bus]}}
  t2: {kind: k, at: r1/2, feeds: {from: [bus]}}
`

func mustRead(t *testing.T, text string) *Site {
	t.Helper()
	s, err := Read(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestReadArtificialRack(t *testing.T) {
	f, err := os.Open("testdata/two-trays.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := Read(f)
	if err != nil {
		t.Fatal(err)
	}
	tray := func(unit int) Enclosure {
		return Enclosure{Kind: "tray", At: Position{Place: "r1", Unit: unit}, From: []string{"busbar"}, Need: 1}
	}
	link := func(tray, port, switchPort, path string) Link {
		return Link{A: End{tray, port, 2}, B: End{"sw-1", switchPort, 2}, Path: path}
	}
	want := &Site{
		Scale:  1,
		Places: map[string]Place{"hall": {Kind: "hall"}, "r1": {Kind: "rack", In: "hall"}},
		Kinds: map[string]Kind{
			"tray": {Platform: "demo-tray", Feed: "feed-a", Powered: States{{"host.power": "on"}},
				Load: "q:chassis.power", Leaks: []string{"leak0"}, Flows: []string{"flow0", "flow1"},
				Ports: map[string]int{"nv0": 2, "nv1": 2}},
			"switch": {Platform: "demo-switch", Feed: "feed-a", Ports: map[string]int{"p0": 2, "p1": 2, "p2": 2, "p3": 2}},
			"shelf": {Platform: "demo-shelf", Feed: "ac", Delivers: States{{"output.power": "on"}},
				Share: "shelf.load"},
		},
		Feeds: map[string]Feed{
			"whip-1": {At: Position{Place: "r1"}, Capacity: 17000},
			"whip-2": {At: Position{Place: "r1"}, Capacity: 17000},
		},
		Buses: map[string]Bus{
			"busbar": {At: Position{Place: "r1"}, From: []string{"shelf-1", "shelf-2"}, Need: 1, Capacity: 33000},
		},
		Loops: map[string]Loop{"coolant": {At: Position{Place: "r1"}, Serves: []string{"tray-1", "tray-2", "sw-1"}}},
		Enclosures: map[string]Enclosure{
			"tray-1":  tray(11),
			"tray-2":  tray(12),
			"sw-1":    {Kind: "switch", At: Position{Place: "r1", Unit: 19}, From: []string{"busbar"}, Need: 1},
			"shelf-1": {Kind: "shelf", At: Position{Place: "r1", Unit: 6}, From: []string{"whip-1"}, Need: 1},
			"shelf-2": {Kind: "shelf", At: Position{Place: "r1", Unit: 7}, From: []string{"whip-2"}, Need: 1},
		},
		Links: []Link{
			link("tray-1", "nv0", "p0", "cartridge-1"),
			link("tray-2", "nv0", "p1", "cartridge-1"),
			link("tray-1", "nv1", "p2", "cartridge-2"),
			link("tray-2", "nv1", "p3", "cartridge-2"),
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

// A cable may be narrower than its ports, and never wider than either.
func TestLinkWidth(t *testing.T) {
	text := func(width string) string {
		return strings.Replace(small, `{"p{0..3}": 2}`, `{p0: 4, p1: 2, "p{2..3}": 2}`, 1) +
			"repeat: [{for: {n: [t]}, links: [{a: '{n}1/p0', b: '{n}2/p1', width: " + width + "}]}]\n"
	}
	s, err := Read(strings.NewReader(text("1")))
	if err != nil {
		t.Fatal(err)
	}
	if l := s.Links[0]; l.A.Width != 1 || l.B.Width != 1 {
		t.Errorf("it is %+v", l)
	}
	for _, width := range []string{"0", "-1", "3"} {
		_, err := Read(strings.NewReader(text(width)))
		if !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), "links[0].width") {
			t.Errorf("a width of %s gives %v", width, err)
		}
	}
}

// A card has the width that the file tells of it, which is 1 without that.
func TestWidthOfACard(t *testing.T) {
	text := strings.Replace(small, `{"p{0..3}": 2}`, `{"p{0..3}": 2, "host.cable.1": 4}`, 1)
	if s, err := Read(strings.NewReader(text)); err != nil || s.Kinds["k"].Ports["host.cable.1"] != 4 {
		t.Errorf("it is read as %+v, %v", s, err)
	}
}

// What a kind leaves to its platform is there before the links are read. A card has a width of 1 without it.
func TestReadWith(t *testing.T) {
	text := strings.Replace(small, `{"p{0..3}": 2}`, `["p{0..3}", "host.cable.{1..2}"]`, 1) +
		"links: [{a: t1/p0, b: t2/p1}, {a: t1/host.cable.1, b: t2/host.cable.1}]\n"
	s, err := ReadWith(strings.NewReader(text), func(s *Site) error {
		if s.Kinds["k"].Ports["p3"] != 0 || s.Kinds["k"].Ports["host.cable.2"] != 1 || len(s.Enclosures) != 3 {
			t.Errorf("it is asked with %+v", s)
		}
		for port, width := range s.Kinds["k"].Ports {
			s.Kinds["k"].Ports[port] = max(width, 8)
		}
		s.Kinds["k"].Ports["host.cable.1"] = 1
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if l := s.Links; l[0].A.Width != 8 || l[0].B.Width != 8 || l[1].B.Width != 1 {
		t.Errorf("links %+v", l)
	}
	no := errors.New("no")
	if s, err := ReadWith(strings.NewReader(text), func(*Site) error { return no }); s != nil || !errors.Is(err, no) {
		t.Errorf("refused it gives %v, %v", s, err)
	}
}

func TestReadTime(t *testing.T) {
	s := mustRead(t, head+"clock: {start: 2030-01-02T03:04:05+01:00, scale: 0.5}")
	if want := time.Date(2030, 1, 2, 2, 4, 5, 0, time.UTC); s.Start != want || s.Scale != 0.5 {
		t.Errorf("start %v, scale %v", s.Start, s.Scale)
	}
	for _, scale := range []float64{0.001, 60} {
		if got := mustRead(t, head+fmt.Sprintf("clock: {scale: %v}", scale)).Scale; got != scale {
			t.Errorf("scale %v, want %v", got, scale)
		}
	}
	s = mustRead(t, head)
	if !s.Start.IsZero() || s.Scale != 1 {
		t.Errorf("with no time: start %v, scale %v", s.Start, s.Scale)
	}
}

func TestReadEnclosures(t *testing.T) {
	s := mustRead(t, small+`  "e{1..2,7..8}": {kind: k, at: "r1/{38..39,3..4}", attach: "10.0.0.{5..8}:80"}
  two: {kind: k, at: r1, feeds: {from: [whip, bus], need: 2}}
  "v{1..2}": {kind: k, at: r1, vm: "vms/{3..4}.yaml"}
  "u{1,3..4}": {kind: k, at: "r1/{9,17,25}"}
  sock: {kind: k, at: r1, attach: "unix:/run/e1"}
`)
	free := func(unit int, attach string) Enclosure {
		return Enclosure{Kind: "k", At: Position{Place: "r1", Unit: unit}, Need: 1, Attach: attach}
	}
	for name, want := range map[string]Enclosure{
		"e1":   free(38, "10.0.0.5:80"),
		"e2":   free(39, "10.0.0.6:80"),
		"e7":   free(3, "10.0.0.7:80"),
		"e8":   free(4, "10.0.0.8:80"),
		"two":  {Kind: "k", At: Position{Place: "r1"}, From: []string{"whip", "bus"}, Need: 2},
		"v1":   {Kind: "k", At: Position{Place: "r1"}, Need: 1, VM: "vms/3.yaml"},
		"v2":   {Kind: "k", At: Position{Place: "r1"}, Need: 1, VM: "vms/4.yaml"},
		"u1":   free(9, ""),
		"u3":   free(17, ""),
		"u4":   free(25, ""),
		"sock": free(0, "unix:/run/e1"),
	} {
		if got := s.Enclosures[name]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

// What sits in another enclosure is where that one is, and may be read before it.
func TestReadEnclosureInAnother(t *testing.T) {
	s := mustRead(t, small+`  "c{1..2}": {kind: k, in: "t{1..2}"}
  c3: {kind: k, in: t1, feeds: {from: [bus]}}
`)
	for name, want := range map[string]Enclosure{
		"c1": {Kind: "k", In: "t1", At: Position{Place: "r1", Unit: 1}, Need: 1},
		"c2": {Kind: "k", In: "t2", At: Position{Place: "r1", Unit: 2}, Need: 1},
		"c3": {Kind: "k", In: "t1", At: Position{Place: "r1", Unit: 1}, From: []string{"bus"}, Need: 1},
	} {
		if got := s.Enclosures[name]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}

// Each port may have what says that it is ready, and any such thing may be one of several.
func TestReadStates(t *testing.T) {
	s := mustRead(t, head+`kinds:
  k:
    platform: demo
    powered: {a.power: "on", b.health: ok}
    delivers: [{a.power: "on"}, {b.power: "on"}]
    releasesPerst: {e.power: "on"}
    ports: {"p{0..1}": {width: 2, powered: [{c.power: "on"}, {d.x.active: far, a.power: "on"}]}, p2: 4,
      p3: 4, h.cable.1: {powered: {a.power: "on"}}}
`)
	either := States{{"c.power": "on"}, {"d.x.active": "far", "a.power": "on"}}
	want := Kind{Left: Left{Feed: true}, Platform: "demo", Powered: States{{"a.power": "on", "b.health": "ok"}},
		Delivers: States{{"a.power": "on"}, {"b.power": "on"}}, ReleasesPerst: States{{"e.power": "on"}},
		Ports: map[string]int{"p0": 2, "p1": 2, "p2": 4, "p3": 4, "h.cable.1": 1},
		Ready: map[string]States{"p0": either, "p1": either, "h.cable.1": {{"a.power": "on"}}}}
	if got := s.Kinds["k"]; !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if got := want.Keys(); !slices.Equal(got, []string{"a.power", "b.health", "b.power", "c.power", "d.x.active", "e.power"}) {
		t.Errorf("its keys are %q", got)
	}
}

func TestReadPlacesInOrder(t *testing.T) {
	s := mustRead(t, head+`
places:
  "r{1..2}": {kind: rack, in: "row-{8..9}"}
  "row-{8..9}": {kind: row, in: hall}
  hall: {kind: hall}
`)
	want := map[string]Place{"r1": {Kind: "rack", In: "row-8"}, "r2": {Kind: "rack", In: "row-9"},
		"row-8": {Kind: "row", In: "hall"}, "row-9": {Kind: "row", In: "hall"},
		"hall": {Kind: "hall"}}
	if !reflect.DeepEqual(s.Places, want) {
		t.Errorf("got %v", s.Places)
	}
}

// A node that runs elsewhere may be told with where its BMC is, by a name too, and IPMI may have the number of Redfish's port.
func TestReadBMCs(t *testing.T) {
	s := mustRead(t, small+`  "e{1..2}": {kind: k, at: r1, attach: "pod.racks:{1..2}",
    bmc: {redfish: "pod.racks:{443,8443}", ipmi: "pod.racks:{443,8443}"}}
  "e{3..4}": {kind: k, at: r1, attach: "[::1]:{3..4}", bmc: {redfish: "[::1]:{65534..65535}"}}
`)
	for name, want := range map[string]BMC{"e1": {"pod.racks:443", "pod.racks:443"}, "e2": {"pod.racks:8443", "pod.racks:8443"},
		"e4": {Redfish: "[::1]:65535"}, "t1": {}} {
		if got := s.Enclosures[name].BMC; got != want {
			t.Errorf("%s has its BMC at %+v, want %+v", name, got, want)
		}
	}
}

func TestReadCards(t *testing.T) {
	s := mustRead(t, head+`places: {r1: {kind: rack}}
kinds: {k: {platform: demo}, card: {platform: demo, identity: board}}
enclosures:
  "t{1..2}": {kind: k, at: r1}
  "c{1..2}": {kind: card, in: t1, part: "slot{1..2}"}
  "c{3..4}": {kind: card, in: "t{1..2}", part: slot3}
  spare: {kind: card, in: t2}
`)
	if got := s.Kinds["card"].Identity; got != "board" {
		t.Errorf("a card is known by its %q", got)
	}
	got := map[string][2]string{}
	for name, e := range s.Enclosures {
		if e.In != "" {
			got[name] = [2]string{e.In, e.Part}
		}
	}
	want := map[string][2]string{"c1": {"t1", "slot1"}, "c2": {"t1", "slot2"}, "c3": {"t1", "slot3"}, "c4": {"t2", "slot3"},
		"spare": {"t2", ""}}
	if !maps.Equal(got, want) {
		t.Errorf("they sit at %v, want %v", got, want)
	}
}

func TestStarts(t *testing.T) {
	if s := mustRead(t, small); !s.Starts() {
		t.Error("a site with a node to start starts none")
	}
	s := &Site{Enclosures: map[string]Enclosure{"a": {Attach: "h:1"}, "b": {Attach: "h:2"}}}
	if s.Starts() {
		t.Error("a site whose nodes all run already starts one")
	}
	s.Enclosures["c"] = Enclosure{}
	if !s.Starts() {
		t.Error("with one more it starts none")
	}
}

// Enclosures of one row must not share a slice that a caller may change.
func TestReadGivesEachEnclosureItsOwnSources(t *testing.T) {
	s := mustRead(t, small+`  "e{1..2}": {kind: k, at: r1, feeds: {from: [whip]}}`)
	s.Enclosures["e1"].From[0] = "changed"
	if got := s.Enclosures["e2"].From[0]; got != "whip" {
		t.Errorf("e2 has %q", got)
	}
}

func TestReadRefuses(t *testing.T) {
	const noState = "not as a site file is written: a state without a machine key"
	enclosure := func(row string) string { return small + "  " + row + "\n" }
	links := func(rows string) string { return small + "links: [" + rows + "]\n" }
	section := func(s string) string { return small + s + "\n" }
	places := func(s string) string { return head + "places: {" + s + "}\n" }
	kind := func(s string) string { return head + "kinds: {k: {" + s + "}}\n" }
	cards := func(row string) string {
		return head + "places: {r1: {kind: rack}}\nkinds: {k: {platform: demo}, card: {platform: demo, identity: board}}\n" +
			"enclosures:\n  \"t{1..2}\": {kind: k, at: r1}\n  " + row + "\n"
	}
	power := func(buses, enclosures string) string {
		return head + "places: {r1: {kind: rack}}\nkinds: {k: {platform: demo}}\nfeeds: {whip: {at: r1}}\n" +
			"buses: {" + buses + "}\nenclosures: {" + enclosures + "}\n"
	}
	for _, tc := range []struct {
		name, text string
		rule       error
		says       string
	}{
		{"nothing", "", ErrForm, "holds no document"},
		{"another version", "apiVersion: parliament/v1\nkind: Site\n", ErrForm, "apiVersion"},
		{"another kind", "apiVersion: parliament/v0\nkind: Rack\n", ErrForm, "kind"},
		{"an unknown key", head + "racks: {}\n", ErrForm, "line 3"},
		{"an unknown key within", small + "  t3: {kind: k, at: r1, color: red}\n", ErrForm, "color"},
		{"a second document", small + "---\n" + small, ErrForm, "more than one document"},
		{"a repeated key", enclosure("t1: {kind: k, at: r1}"), ErrForm, "a duplicate key: line "},
		{"a scale too low", head + "clock: {scale: 0.0009}", ErrForm, "clock.scale"},
		{"a scale too high", head + "clock: {scale: 60.01}", ErrForm, "clock.scale"},
		{"a scale that is no number", head + "clock: {scale: .nan}", ErrForm, "/clock/scale: .nan, expected decimal digits"},
		{"a file too large", head + "#" + strings.Repeat("x", maxBytes), ErrForm, "is too long"},

		{"two ranges", enclosure(`"e{1..2}-{1..2}": {kind: k, at: r1}`), ErrForm, "one range"},
		{"a range not closed", enclosure(`"e{1..2": {kind: k, at: r1}`), ErrForm, "one range"},
		{"a range not opened", enclosure(`"e1..2}": {kind: k, at: r1}`), ErrForm, "one range"},
		{"a range backwards", enclosure(`"e{2..1}": {kind: k, at: r1}`), ErrForm, "2..1"},
		{"an empty range", enclosure(`"e{}": {kind: k, at: r1}`), ErrForm, "enclosures.e{}"},
		{"a range with an empty part", enclosure(`"e{1..2,}": {kind: k, at: r1}`), ErrForm, "enclosures.e{1..2,}"},
		{"a range with no end", enclosure(`"e{1..}": {kind: k, at: r1}`), ErrForm, "1.."},
		{"a padded number", enclosure(`"e{1,02}": {kind: k, at: r1}`), ErrForm, "02"},
		{"a padded range", enclosure(`"e{01..02}": {kind: k, at: r1}`), ErrForm, "01..02"},
		{"units fewer than names", enclosure(`"e{1..3}": {kind: k, at: "r1/{3..4}"}`), ErrForm, "pair up"},
		{"units for one name", enclosure(`e1: {kind: k, at: "r1/{3..4}"}`), ErrForm,
			`"r1/{3..4}" has a range, and "e1" has none`},
		{"too many enclosures", enclosure(fmt.Sprintf(`"e{1..%d}": {kind: k, at: r1}`, MaxEnclosures-2)), ErrForm, "enclosures"},
		{"a range too long", enclosure(`"e{1..9000000000000000000}": {kind: k, at: r1}`), ErrForm, "more than"},

		{"a range one too long", kind(fmt.Sprintf(`platform: demo, leaks: ["l{1..2,1..%d}"]`, MaxLinks-1)), ErrForm, "more than"},

		{"an upper-case name", enclosure("T3: {kind: k, at: r1}"), ErrForm, "T3"},
		{"a name that starts with a hyphen", enclosure("-t: {kind: k, at: r1}"), ErrForm, `"-t"`},
		{"a name that ends in a hyphen", enclosure("t-: {kind: k, at: r1}"), ErrForm, `"t-"`},
		{"a kind's name with a range", head + `kinds: {"k{1..2}": {platform: demo}}`, ErrForm, "k{1..2}"},
		{"a name taken through a range", enclosure(`"t{2..3}": {kind: k, at: r1}`), ErrForm, `"t2"`},
		{"a name taken by another thing", enclosure("r1: {kind: k, at: r1}"), ErrForm, "places"},
		{"a path named as another thing", links("{a: t1/p0, b: t2/p0, path: whip}"), ErrForm, "feeds"},

		{"a place with no kind", places("r1: {}"), ErrForm, "places.r1.kind"},
		{"a place in none", places("r1: {kind: rack, in: hall}"), ErrForm, `"hall"`},
		{"places in a circle", places("a: {kind: x, in: b}, b: {kind: x, in: a}"), ErrForm, "a in b in a"},

		{"a kind with no platform", kind("feed: ac"), ErrForm, "kinds.k.platform"},
		{"a machine key with no text", kind("platform: demo, powered: {host.power: }"), ErrForm, "kinds.k.powered"},
		{"a text with no machine key", kind(`platform: demo, delivers: {"": "on"}`), ErrForm, "kinds.k.delivers"},
		{"a reset that nothing says is over", kind(`platform: demo, releasesPerst: {host.power: ""}`), ErrForm,
			"kinds.k.releasesPerst"},
		{"a reset at a part alone", kind(`platform: demo, perst: slot`), ErrForm, "kinds.k.perst"},
		{"a card that is no component", kind(`platform: demo, identity: a.b`), ErrForm, "kinds.k.identity"},
		{"a part of nothing", cards(`c1: {kind: card, at: r1, part: slot1}`), ErrForm, "enclosures.c1.part"},
		{"a part that is no component", cards(`c1: {kind: card, in: t1, part: a.b}`), ErrForm, "enclosures.c1.part"},
		{"a part of a kind that is no card", cards(`c1: {kind: k, in: t1, part: slot1}`), ErrForm, "kinds.k has no identity"},
		{"two in one slot", cards(`"c{1..2}": {kind: card, in: t1, part: slot1}`), ErrForm, "c1 is slot1 of t1 already"},
		{"a reset at a whole key", kind(`platform: demo, perst: slot.perst.active`), ErrForm, "kinds.k.perst"},
		{"states of which one says nothing", kind(`platform: demo, powered: [{a.power: "on"}, {}]`), ErrForm, "kinds.k.powered"},
		{"a list of no states", kind(`platform: demo, powered: []`), ErrForm, "kinds.k.powered: " + noState},
		{"a reset that ends in no state", kind(`platform: demo, releasesPerst: {}`), ErrForm,
			"kinds.k.releasesPerst: " + noState},
		{"a reset that ends in none of a list", kind(`platform: demo, releasesPerst: []`), ErrForm,
			"kinds.k.releasesPerst: " + noState},
		{"a port's own with nothing", kind(`platform: demo, ports: {p0: {width: 1, powered: {}}}`), ErrForm,
			"kinds.k.ports.p0.powered: " + noState},
		{"a port's own with none of a list", kind(`platform: demo, ports: {p0: {powered: []}}`), ErrForm,
			"kinds.k.ports.p0.powered: " + noState},
		{"a port's own that is none", kind(`platform: demo, ports: {p0: {powered: on}}`), ErrForm,
			"kinds.k.ports.p0.powered: not as a site file is written: it is machine keys"},
		{"states that are none", kind(`platform: demo, powered: [on]`), ErrForm, "/kinds/k/powered: it is machine keys"},
		{"a port's own that says nothing", kind(`platform: demo, ports: {p0: {width: 1, powered: {a.power: ""}}}`), ErrForm,
			"kinds.k.ports.p0.powered"},
		{"an unknown key of a port", kind(`platform: demo, ports: {p0: {width: 1, wide: 2}}`), ErrForm,
			"kinds.k.ports.p0.wide: not as a site file is written: the valid keys are powered, width"},
		{"a port with nothing", kind(`platform: demo, ports: {p0: }`), ErrForm,
			"kinds.k.ports.p0: not as a site file is written: a width of 0"},
		{"a port that says nothing", kind(`platform: demo, ports: {p0: {}}`), ErrForm,
			"kinds.k.ports.p0: not as a site file is written: it is a width"},
		{"a port that is a text", kind(`platform: demo, ports: {p0: wide}`), ErrForm,
			"kinds.k.ports.p0: not as a site file is written: it is a width"},
		{"a width in words", kind(`platform: demo, ports: {p0: {width: wide}}`), ErrForm,
			"kinds.k.ports.p0.width: not as a site file is written: it is a whole number"},
		{"a width of some ports", kind(`platform: demo, ports: {p0: 1, p1: {powered: {a.power: "on"}}}`), ErrForm,
			"kinds.k.ports.p1: not as a site file is written: it has no width"},
		{"a detector for coolant too", kind(`platform: demo, leaks: [a], flows: ["{1..2}", a]`), ErrForm, "kinds.k.flows"},
		{"an empty detector", kind(`platform: demo, leaks: [""]`), ErrForm, "kinds.k.leaks"},
		{"a port with no width", kind("platform: demo, ports: {p0: 0}"), ErrForm, "kinds.k.ports.p0"},
		{"a width of a list", kind("platform: demo, ports: [[p0]]"), ErrForm,
			"line 3: /kinds/k/ports: the ports are a list of names, or"},
		{"a port twice in a list", kind(`platform: demo, ports: [p0, "p{0..1}"]`), ErrForm, `"p0"`},
		{"an empty port of a list", kind(`platform: demo, ports: [""]`), ErrForm, "kinds.k.ports."},
		{"widths that are left out", head +
			"kinds: {k: {platform: demo, ports: [p0]}, m: {platform: demo, ports: [p1, h.cable.1]}}",
			ErrRoost, "kinds.k.ports, kinds.m.ports: "},
		{"a port that is no card, as nothing has such a key", kind(`platform: demo, ports: ["a b.cable.1"]`), ErrRoost,
			"kinds.k.ports: "},
		{"sources that a slip of a few digits makes many",
			strings.Replace(small, "feeds: {", `feeds: {"f{1..20000}": {at: r1}, `, 1) +
				`  "e{1..400}": {kind: k, at: r1, feeds: {from: ["f{1..20000}"]}}`, ErrForm,
			"enclosures.e{1..400}.feeds.from: not as a site file is written: the ranges of the file come to more than 1048576"},
		{"places in many rows", strings.Replace(small, "places: {", `places: {"a{1..131072}": {kind: rack}, `+
			`"b{1..131072}": {kind: rack}, "c{1..131072}": {kind: rack}, "d{1..131072}": {kind: rack}, `, 1), ErrForm,
			"places.r1: not as a site file is written: the ranges "}, // the rows before are as many as there may be
		{"a port twice", kind(`platform: demo, ports: {p0: 1, "p{0..1}": 2}`), ErrForm, `"p0"`},

		{"an attached node at no address", enclosure(`t3: {kind: k, at: r1, attach: "not an address"}`), ErrForm,
			"enclosures.t3.attach"},
		{"two of one vm", enclosure("t3: {kind: k, at: r1, vm: x.yaml}\n  t4: {kind: k, at: r1, vm: ./x.yaml}"), ErrForm,
			`"./x.yaml"`},
		{"an enclosure of no kind", enclosure("t3: {kind: j, at: r1}"), ErrForm, `"j"`},
		{"an enclosure at no place", enclosure("t3: {kind: k, at: r2}"), ErrForm, `"r2"`},
		{"a unit that is no number", enclosure("t3: {kind: k, at: r1/x}"), ErrForm, "unit"},
		{"a unit 0", enclosure("t3: {kind: k, at: r1/0}"), ErrForm, "unit"},
		{"a unit taken", enclosure("t3: {kind: k, at: r1/2}"), ErrForm, "t2"},
		{"an enclosure in none", enclosure("t3: {kind: k, in: t9}"), ErrForm,
			`enclosures.t3.in: not as a site file is written: "t9"`},
		{"an enclosure in a place", enclosure("t3: {kind: k, in: r1}"), ErrForm, `"r1" is not in enclosures`},
		{"an enclosure in itself", enclosure("t3: {kind: k, in: t3}"), ErrForm, "enclosures.t3.in"},
		{"an enclosure in one that is in another", enclosure("t3: {kind: k, in: t1}\n  a: {kind: k, in: t3}"), ErrForm,
			"enclosures.a.in: not as a site file is written: t3 is in t1 itself"},
		{"an enclosure in another and at a place", enclosure("t3: {kind: k, in: t1, at: r1}"), ErrForm, "enclosures.t3.at"},
		{"an address taken", enclosure(`"e{1..2}": {kind: k, at: r1, attach: "h:1"}`), ErrForm, `"h:1"`},
		{"a BMC's address taken", enclosure(`"e{1..2}": {kind: k, at: r1, attach: "h:{1..2}", bmc: {redfish: "h:9"}}`), ErrForm,
			`bmc.redfish: not as a site file is written: e1 has "h:9"`},
		{"a BMC's IPMI address taken", enclosure(
			`"e{1..2}": {kind: k, at: r1, attach: "h:{1..2}", bmc: {redfish: "h:{3..4}", ipmi: "h:9"}}`), ErrForm, "bmc.ipmi: "},
		{"a BMC of a node that is to be started", enclosure("t3: {kind: k, at: r1, bmc: {redfish: h:9}}"), ErrForm,
			"enclosures.t3.bmc: "},
		{"a BMC with IPMI alone", enclosure("t3: {kind: k, at: r1, attach: h:1, bmc: {ipmi: h:9}}"), ErrForm,
			"enclosures.t3.bmc.redfish: "},
		{"a BMC with a login", enclosure("t3: {kind: k, at: r1, attach: h:1, bmc: {redfish: h:9, password: x}}"), ErrForm,
			"password"},
		{"a BMC at no port", enclosure("t3: {kind: k, at: r1, attach: h:1, bmc: {redfish: h}}"), ErrForm,
			"enclosures.t3.bmc.redfish"},
		{"a BMC at port 0", enclosure(`t3: {kind: k, at: r1, attach: h:1, bmc: {redfish: "h:0"}}`), ErrForm, `"h:0"`},
		{"a BMC at a port over the last", enclosure(`t3: {kind: k, at: r1, attach: h:1, bmc: {redfish: "h:65536"}}`), ErrForm,
			`"h:65536"`},
		{"a BMC at no host", enclosure(`t3: {kind: k, at: r1, attach: h:1, bmc: {redfish: ":443"}}`), ErrForm, `":443"`},
		{"a BMC at a URL", enclosure(`t3: {kind: k, at: r1, attach: h:1, bmc: {redfish: "https://h:443"}}`), ErrForm, "https"},
		{"one VM's settings for two", enclosure(`"e{1..2}": {kind: k, at: r1, vm: v.yaml}`), ErrForm, `.vm: `},
		{"a VM of a node that runs already", enclosure("t3: {kind: k, at: r1, attach: h:1, vm: v.yaml}"), ErrForm,
			"enclosures.t3.vm: "},
		{"a VM at a scale below 1", enclosure("t3: {kind: k, at: r1, vm: v.yaml}") + "clock: {scale: 0.5}\n", ErrForm,
			"enclosures.t3.vm: "},
		{"a VM at another scale", enclosure("t3: {kind: k, at: r1, vm: v.yaml}") + "clock: {scale: 2}\n", ErrForm,
			"enclosures.t3.vm: "},

		{"a feed at no place", head + "feeds: {whip: {at: r2}}", ErrForm, "feeds.whip.at"},
		{"a bus at no place", power("bus: {at: r2, from: [s1]}", "s1: {kind: k, at: r1}"), ErrForm, "buses.bus.at"},
		{"a loop at no place", section("loops: {l: {at: r2, serves: [t1]}}"), ErrForm, "loops.l.at"},
		{"a loop that serves none there is", section("loops: {l: {at: r1, serves: [bus]}}"), ErrForm, `"bus"`},

		{"power from none there is", enclosure("t3: {kind: k, at: r1, feeds: {from: [t1]}}"), ErrForm, `"t1"`},
		{"a bus fed by a feed", power("bus: {at: r1, from: [whip]}", ""), ErrForm, `"whip"`},
		{"a source twice", enclosure("t3: {kind: k, at: r1, feeds: {from: [bus, bus]}}"), ErrForm, `"bus"`},
		{"an enclosure that needs too much", enclosure("t3: {kind: k, at: r1, feeds: {from: [bus], need: 2}}"), ErrForm,
			"enclosures.t3.feeds.need"},
		{"an enclosure that needs nothing", enclosure("t3: {kind: k, at: r1, feeds: {from: [bus], need: 0}}"), ErrForm,
			"enclosures.t3.feeds.need"},
		{"a bus that needs too much", power("bus: {at: r1, from: [s1], need: 2}", "s1: {kind: k, at: r1}"), ErrForm,
			"buses.bus.need"},
		{"a bus with no source", power("bus: {at: r1}", ""), ErrForm, "buses.bus.need"},
		{"a bus that feeds its source", power("bus: {at: r1, from: [s1]}", "s1: {kind: k, at: r1, feeds: {from: [bus]}}"),
			ErrForm, "bus from s1 from bus"},
		{"a bus that feeds its source through others",
			power("a: {at: r1, from: [s1]}, b: {at: r1, from: [s2]}",
				"s1: {kind: k, at: r1, feeds: {from: [whip, b]}}, s2: {kind: k, at: r1, feeds: {from: [a]}}"),
			ErrForm, "a from s1 from b from s2 from a"},

		{"a link to no enclosure", links("{a: t1/p0, b: t9/p0}"), ErrForm, "links[0].b"},
		{"a link to no port", links("{a: t1/p0, b: t2/p0}, {a: t1/p1, b: t2/p9}"), ErrForm, "links[1].b"},
		{"a link to a bare enclosure", links("{a: t1, b: t2/p0}"), ErrForm, "links[0].a"},
		{"an end taken", links("{a: t1/p0, b: t2/p0}, {a: t2/p1, b: t1/p0}"), ErrForm, "links[1].b"},
		{"a link from an end to itself", links("{a: t1/p0, b: t1/p0}"), ErrForm, "links[0].b"},
		{"ends that do not pair", links(`{a: "t1/p{0..2}", b: "t2/p{0..1}"}`), ErrForm, "pair up"},
		{"paths that do not pair", links(`{a: "t1/p{0..2}", b: "t2/p{0..2}", path: "c-{1..2}"}`), ErrForm, "pair up"},
		{"a range for one end", links(`{a: "t1/p{0..1}", b: t2/p0}`), ErrForm, "links[0].b"},
		{"a path's name", links("{a: t1/p0, b: t2/p0, path: C1}"), ErrForm, "links[0].path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Read(strings.NewReader(tc.text))
			if !errors.Is(err, tc.rule) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("got %v, want %v that says %s", err, tc.rule, tc.says)
			}
			if s != nil {
				t.Error("a refused file gave a site")
			}
		})
	}
}

// A chain in which each bus has two ways to the one before: a search that goes every way never ends.
func TestReadLongChainOfPower(t *testing.T) {
	const buses = 60
	text := strings.Builder{}
	text.WriteString(head + "places: {r1: {kind: rack}}\nkinds: {k: {platform: demo}}\nbuses:\n")
	for i := range buses {
		fmt.Fprintf(&text, "  b%d: {at: r1, from: [\"e%[1]d-{1..2}\"]}\n", i)
	}
	text.WriteString("enclosures:\n  \"e0-{1..2}\": {kind: k, at: r1}\n")
	for i := range buses - 1 {
		fmt.Fprintf(&text, "  \"e%d-{1..2}\": {kind: k, at: r1, feeds: {from: [b%d]}}\n", i+1, i)
	}
	if got := len(mustRead(t, text.String()).Buses); got != buses {
		t.Errorf("%d buses", got)
	}
}

func TestReadCapacity(t *testing.T) {
	for _, capacity := range []string{"-1", ".inf", ".nan"} {
		for _, row := range []string{
			"feeds: {f: {at: r1, capacity: %s}}",
			"kinds: {k: {platform: demo}}\nenclosures: {s1: {kind: k, at: r1}}\nbuses: {b: {at: r1, from: [s1], capacity: %s}}",
		} {
			text := head + "places: {r1: {kind: rack}}\n" + fmt.Sprintf(row, capacity)
			if _, err := Read(strings.NewReader(text)); !errors.Is(err, ErrForm) || !strings.Contains(err.Error(), "capacity") {
				t.Errorf("%s: got %v", text, err)
			}
		}
	}
}

func TestReadBoundsLinks(t *testing.T) {
	full := head + fmt.Sprintf(`
places: {r1: {kind: rack}}
kinds: {k: {platform: demo, ports: {"p{1..%d}": 1, q: 1}}}
enclosures: {"e{1..2}": {kind: k, at: r1}}
links:
  - {a: "e1/p{1..%[1]d}", b: "e2/p{1..%[1]d}"}
`, MaxLinks)
	if got := len(mustRead(t, full).Links); got != MaxLinks {
		t.Errorf("%d links", got)
	}
	if _, err := Read(strings.NewReader(full + "  - {a: e1/q, b: e2/q}\n")); !errors.Is(err, ErrForm) {
		t.Errorf("one more: %v", err)
	}
}

func TestReadKeepsTheReadersError(t *testing.T) {
	_, err := Read(io.MultiReader(strings.NewReader(small), iotest.ErrReader(os.ErrDeadlineExceeded)))
	if !errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, ErrForm) {
		t.Errorf("got %v", err)
	}
}

func FuzzRead(f *testing.F) {
	rack, err := os.ReadFile("testdata/two-trays.yaml")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(rack)
	f.Add([]byte(small))
	f.Add([]byte(small + `links: [{a: "t1/p{0..1}", b: "t2/p{0,1..2}"}]`))
	f.Add([]byte(small + `links: [{a: t1/p0, b: t2/p1, width: 1}]`))
	f.Add([]byte(small + `  "e{1,3..5}": {kind: k, at: "r1/{9,17,25,33}"}`))
	f.Add([]byte(small + `  "e{1..2}": {kind: k, at: r1, vm: "vms/{3..4}.yaml"}`))
	f.Add([]byte(small + `  "c{1..2}": {kind: k, in: "t{1..2}"}`))
	f.Add([]byte(head + `places: {r1: {kind: rack}}
kinds: {k: {platform: demo, identity: board}}
enclosures: {t: {kind: k, at: r1}, "c{1..2}": {kind: k, in: t, part: "s{1..2}"}}`))
	f.Add([]byte(small + "---\n"))
	f.Add([]byte(head + `kinds: {k: {platform: demo, releasesPerst: [{a: b}, {c: d}], perst: slot.perst, powered: {a: b},
    ports: {p0: 2, p1: {width: 1}, p2: {width: 1, powered: [{a: b}]}}}}`))
	f.Add([]byte(head + `kinds: {k: {platform: demo, ports: [p0, "host.cable.{1..2}"]}}`))
	f.Add([]byte(wired))
	f.Add([]byte(hall + racks))
	f.Add([]byte(fed(two, "from: {feed-a: whip-1, feed-b: whip-2}")))
	f.Add([]byte(hall + `repeat: [{for: {a: ["{1,3}"], b: [x, y]}, enclosures: {"e{a}-{{a}..4}": {kind: tray, at: "row1"}}}]`))
	f.Add([]byte(pod))
	f.Add([]byte(pod + "plant: {file: p.yaml, racks: {a: b}, doors: {a: c}, aisles: {hot: d}}\n"))
	f.Add([]byte(pod + `loops: {a: {at: r1/panel, from: [leaf], need: 1, serves: ["r{1..2}/door", lone/main]}}`))
	f.Fuzz(func(t *testing.T, text []byte) {
		s, err := ReadWith(bytes.NewReader(text), laid)
		if err != nil {
			if !errors.Is(err, ErrForm) && !errors.Is(err, ErrRoost) && !errors.Is(err, ErrLayout) {
				t.Fatalf("no rule in %v", err)
			}
			_, err = Read(bytes.NewReader(text)) // which has less to refuse
		} else if _, err := Read(bytes.NewReader(text)); err != nil && !errors.Is(err, ErrRoost) {
			t.Errorf("without a roost it is refused: %v", err)
		}
		if s == nil || err != nil {
			return
		}
		if len(s.Enclosures) > MaxEnclosures || len(s.Links) > MaxLinks {
			t.Errorf("%d enclosures and %d links", len(s.Enclosures), len(s.Links))
		}
		for name, e := range s.Enclosures {
			if strings.ContainsAny(name+e.At.Place, "{}") {
				t.Errorf("%s at %s was not written out", name, e.At.Place)
			}
			_, kind := s.Kinds[e.Kind]
			_, place := s.Places[e.At.Place]
			sources := !slices.ContainsFunc(e.From, func(from string) bool {
				_, feed := s.Feeds[from]
				_, bus := s.Buses[from]
				return !feed && !bus
			})
			if !kind || !place || !sources || e.Need < 1 || e.Need > max(1, len(e.From)) {
				t.Errorf("%s: %+v", name, e)
			}
			if (e.At.Slot != "") != (e.At.Unit > 0 && s.Racks[e.At.Place] != nil) {
				t.Errorf("%s at %+v", name, e.At)
			}
			if outer, is := s.Enclosures[e.In]; e.In != "" && (!is || outer.In != "" || outer.At != e.At) {
				t.Errorf("%s: %+v in %+v", name, e, outer)
			}
		}
		for _, l := range s.Links {
			_, a := s.Enclosures[l.A.Enclosure]
			_, b := s.Enclosures[l.B.Enclosure]
			ports := s.Kinds[s.Enclosures[l.B.Enclosure].Kind].Ports
			if !a || !b || l.A == l.B || l.A.Width < 1 || l.B.Width < 1 || ports[l.B.Component] < l.B.Width {
				t.Errorf("%+v", l)
			}
		}
	})
}
