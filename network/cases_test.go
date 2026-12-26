// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology/rails"
	"github.com/sineferro/flightpath/topology/report"

	"github.com/sineferro/parliament/facts"
)

// The examples and what is printed of them, which docs/guides/fabric-report.md has too.
func TestExamples(t *testing.T) {
	page, err := os.ReadFile("../docs/guides/fabric-report.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, met := range map[string]bool{"rails": true, "swapped": false, "nvlink": true} {
		r := reported(t, mustSite(t, example(t, name+".yaml")), nil)
		if got, want := printed(t, r), example(t, name+".txt"); got != want {
			t.Errorf("%s: got\n%swant\n%s", name, got, want)
		}
		if r.Met() != met {
			t.Errorf("%s: met is %v", name, r.Met())
		}
		for line := range strings.Lines(example(t, name+".txt")) {
			if !strings.Contains(string(page), strings.TrimSpace(line)) {
				t.Errorf("%s: the page has no %s", name, line)
			}
		}
	}
}

func path(name string) facts.Act {
	return facts.Act{Path: &facts.PathAct{Path: name, Out: true}}
}

func gone(name string) facts.Act {
	return facts.Act{Enclosure: &facts.EnclosureAct{Enclosure: name, Out: true}}
}

// Each case changes the right example, by pairs of old and new text or by acts on the site as it runs, and has the lines that
// are to be there, whole but for their end.
func TestLines(t *testing.T) {
	const (
		leaves = `"p{1..4}": {of: compute, joins: hosts}`
		cards  = `{of: compute, rail: "{1..4}"}`
		up5    = `{a: "leaf-{1..8}/p5", b: "spine-1/p{1..8}"}`
		up7    = `  - {a: "leaf-{1..8}/p7", b: "spine-3/p{1..8}"}` + "\n"
		up8    = `  - {a: "leaf-{1..8}/p8", b: "spine-4/p{1..8}"}` + "\n"
		groupB = `{a: "host-{5..8}/card1", b: "leaf-5/p{1..4}"}`
		tiers  = "level: 1"
	)
	to := "spine-1/p2"
	moved := []facts.Act{{Link: &facts.LinkAct{Link: "leaf-1/p5", To: &to}}}
	for _, c := range []struct {
		name string
		but  []string
		acts []facts.Act
		want []string
	}{
		{"ports for hosts not told", []string{leaves, `"p{1..4}": {of: compute, joins: any}`}, nil, []string{
			"blocking factor|1:1 for the hosts attached with all ports for hosts in use it cannot be told without " +
				"kinds.switch.network.p1.joins\n",
			"worst-case throughput|1 for the hosts attached\n",
			"intended|shape fat-tree: yes blocking factor 1:1: cannot be told without kinds.switch.network.p1.joins " +
				"rails 4: yes\n"}},
		{"levels not told", []string{", " + tiers, ""}, nil, []string{
			"ways|any, as the levels do not give an up and a down: switch \"leaf-1\" has none\n",
			"rail-optimized|cannot be told without enclosures.leaf-1.level\n",
			"intended|shape fat-tree: cannot be told without enclosures.leaf-1.level blocking factor 1:1: cannot be told " +
				"without enclosures.leaf-1.level rails 4: cannot be told without enclosures.leaf-1.level\n"}},
		{"rails not told", []string{cards, "{of: compute}"}, nil, []string{
			"rail-optimized|cannot be told without kinds.host.network.card1.rail\n",
			"rails 4: cannot be told without kinds.host.network.card1.rail\n"}},
		{"cables crossed, and groups not told", []string{", group: a", "", ", group: b", "",
			`{a: "host-{1..4}/card1", b: "leaf-1/p{1..4}"}`, `{a: "host-{1,2,4}/card1", b: "leaf-1/p{1,2,4}"}
  - {a: host-3/card1, b: leaf-2/p3}
  - {a: host-3/card2, b: leaf-1/p3}`,
			`{a: "host-{1..4}/card2", b: "leaf-2/p{1..4}"}`, `{a: "host-{1,2,4}/card2", b: "leaf-2/p{1,2,4}"}`}, nil, []string{

			"rail-optimized|no: a leaf with other rails for one host than for another, one rail on several leaves no list of " +
				"cables to move: the groups have to be told without enclosures.host-1.group\n", "rails 4: no\n"}},
		{"slower adapters", []string{cards, `{of: compute, rail: "{1..4}", technology: FDR}`}, nil, []string{
			"blocking factor|1:1 with all ports for hosts in use 3:22 for the hosts attached\n",
			"bisection, one way|6400 Gb/s with all ports for hosts in use 872.7 (9600/11) Gb/s for the hosts attached\n"}},
		{"an adapter for storage", []string{cards, "{of: compute, rail: \"{1..4}\"}, card5: {of: compute, rail: none}",
			`{"card{1..4}": 4}`, `{"card{1..5}": 4}`, "links:\n", "links:\n  - {a: host-1/card5, b: spine-1/p9}\n",
			`ports: {"p{1..8}": 4}` + "\n    network: {\"p{1..8}\": {of: compute, joins: switches}}",
			`ports: {"p{1..9}": 4}` + "\n    network: {\"p{1..8}\": {of: compute, joins: switches}, p9: {of: compute, " +
				"joins: hosts}}"}, nil, []string{
			"compute: InfiniBand NDR, 8 hosts, 12 switches, 65 cables", "blocking factor|1:1\n",
			"rail-optimized|yes: 4 rails, ",
			"does not fit|a terminal on a switch that is no leaf: spine-1 to host-1/card5\n"}},
		{"cables that carry nothing", []string{up5, "{a: leaf-1/p5, b: leaf-1/p6}", `{a: "leaf-{1..8}/p6"`,
			`{a: "leaf-{2..9}/p6"`,
			`"leaf-{1..8}": {`, `"leaf-{1..9}": {`,
			"{a: \"host-{1..4}/card1\", b: \"leaf-1/p{1..4}\"}",
			"{a: host-1/card1, b: host-2/card1}\n  - {a: host-3/card1, b: other/p1}",
			"\nenclosures:\n", "\n  k: {platform: demo, ports: {p1: 4}}\nenclosures:\n  other: {kind: k, at: hall}\n"}, nil,
			[]string{
				"does not fit|4 adapter ports without a cable that works: host-1/card1, host-2/card1, host-3/card1, " +
					"host-4/card1 " +
					"a cable without a switch at either end: host-1/card1 to host-2/card1 " +
					"a cable out of the network: host-3/card1 to other/p1 a cable from a switch to itself: leaf-1/p5 to " +
					"leaf-1/p6 "}},
		{"as it runs", nil, []facts.Act{},
			[]string{"compute: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as it is now with 0 down\n",
				"cables down|nothing\n", "intended|shape fat-tree: yes blocking factor 1:1: yes rails 4: yes\n"}},
		{"a cable down", nil, []facts.Act{path("leaf-1/p5")}, []string{
			"compute: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as it is now with 1 down\n",
			"blocking factor|4:3 at leaf-1\n", "worst-case throughput|3/4 at leaf-1\n",
			"bisection, one way|at least 4800 Gb/s, at most ", "rail-optimized|yes: ",
			"cables down|path-out: leaf-1/p5 to spine-1/p1\n", "cut off|nothing\n", "does not fit|nothing\n",
			"intended|shape fat-tree: yes blocking factor 1:1: no rails 4: yes\n"}},
		{"a leaf that is gone", nil, []facts.Act{gone("leaf-1")}, []string{
			"worst-case throughput|none (terminals are cut off from each other: those at \"leaf-1\" and \"leaf-2\") with " +
				"all ports for",
			"hop count|1 switch between 48 pairs, 3 switches between 336 pairs, no way between 112 pairs with all ports " +
				"for hosts",
			"rail-optimized|no: a switch that is down 42 of 48 pairs and 4 of 8 hosts are right as cabled yes\n",
			"cables down|out-of-position leaf-1: host-1/card1 to leaf-1/p1, ",
			"cut off|no way to most others: host-1/card1, host-2/card1, host-3/card1, host-4/card1\n",
			"does not fit|a switch that is down: leaf-1\n", "intended|shape fat-tree: yes blocking factor 1:1: no "}},
		{"plugs on their way", nil, moved, []string{"cables down|moving: leaf-1/p5 to spine-1/p2, leaf-2/p5 to spine-1/p1\n"}},
		{"plugs that were moved", nil, append(moved, facts.Act{Link: &facts.LinkAct{Link: "leaf-3/p5", To: new("spine-2/p4")}},
			facts.Act{Plugged: &facts.PluggedAct{Links: []string{"leaf-1/p5", "leaf-2/p5", "leaf-3/p5", "leaf-4/p6"}}}), []string{
			"cables down|nothing\n",
			"worst-case throughput|1/2 at leaf-3 against leaf-4\n",
			"does not fit|more or fewer cables between the two than its neighbours have (0, most have 1): leaf-3 to " +
				"spine-1, leaf-4 to " +
				"spine-2 more or fewer cables between the two than its neighbours have (2, most have 1): leaf-3/p5 to " +
				"spine-2/p4, "}},
		{"a dragonfly wanted", []string{"shape: fat-tree", "shape: dragonfly"}, nil, []string{
			"blocking factor|none (the groups, of which the cables do not show just one division: not told)\n",
			"intended|shape dragonfly: cannot be told without enclosures.leaf-1.group "}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := mustSite(t, but(t, example(t, "rails.yaml"), c.but...))
			var links []facts.LinkState
			if c.acts != nil {
				links = after(t, s, c.acts...)
			}
			r := reported(t, s, links)
			hold(t, printed(t, r), c.want...)
			if f := r.Networks[0].Attached.Throughput; f.Low != nil && f.Low.Cmp(f.High) > 0 {
				t.Errorf("throughput from %v to %v", f.Low, f.High)
			}
			_, intended, _ := strings.Cut(printed(t, r), "\n  intended ")
			if met := !strings.Contains(intended, ": no") && !strings.Contains(intended, "cannot be told"); r.Met() != met {
				t.Errorf("met is %v with %s", r.Met(), intended)
			}
		})
	}
}

// scores is what follows the word for each thing that is intended, which TestScores has.
var scores = regexp.MustCompile(`(?m)^((?:  intended {22}| {32})(?:shape|blocking factor|rails) \S+: (?:yes|no))[,:].*$`)

// hold looks for the start of lines, written as label|value, with what is wrapped below them in the same line.
func hold(t *testing.T, got string, want ...string) {
	t.Helper()
	for line := range strings.Lines(got) {
		if len(line) > 151 {
			t.Errorf("%d columns: %s", len(line)-1, line)
		}
	}
	got = scores.ReplaceAllString(got, "$1")
	got = strings.NewReplacer("\n"+strings.Repeat(" ", 32), " ", "\n    ", " ").Replace(got)
	for _, w := range want {
		if label, value, ok := strings.Cut(w, "|"); ok {
			w = "\n  " + label + strings.Repeat(" ", 30-len(label)) + value
		}
		if !strings.Contains("\n"+got, w) {
			t.Errorf("no %q in\n%s", w, got)
		}
	}
}

// A group of three routers with one host each and a cable to each other group: the smallest whole dragonfly with a = 3, h = 1.
const dragons = `apiVersion: parliament/v0
kind: Site
networks: {net: {technology: Ethernet 100, shape: dragonfly, blocking: "1:1"}}
places: {hall: {kind: hall}}
kinds:
  host: {platform: p, ports: {eth: 1}, network: {eth: {of: net}}}
  router:
    platform: p
    ports: {"p{1..4}": 1}
    network: {p1: {of: net, joins: hosts}, "p{2..4}": {of: net, joins: switches}}
enclosures: {"h-{1..12}": {kind: host, at: hall}}
repeat:
  - for: {g: [a, b, c, d]}
    enclosures: {"{g}{1..3}": {kind: router, at: hall, group: "{g}"}}
    links: [{a: "{g}{1..3}/p2", b: "{g}{2,3,1}/p3"}]
links:
  - {a: "h-{1..3}/eth", b: "a{1..3}/p1"}
  - {a: "h-{4..6}/eth", b: "b{1..3}/p1"}
  - {a: "h-{7..9}/eth", b: "c{1..3}/p1"}
  - {a: "h-{10..12}/eth", b: "d{1..3}/p1"}
  - {a: a1/p4, b: b1/p4}
  - {a: a2/p4, b: c1/p4}
  - {a: a3/p4, b: d1/p4}
  - {a: b2/p4, b: c2/p4}
  - {a: b3/p4, b: d2/p4}
  - {a: c3/p4, b: d3/p4}
`

func TestDragonfly(t *testing.T) {
	hold(t, printed(t, reported(t, mustSite(t, dragons), nil)),
		"net: Ethernet 100, 12 hosts, 12 switches, 30 cables, as the file has it\n",
		"blocking factor|1:2 at a1 in a group, 1:1 at a1 between groups\n", "does not fit|nothing\n",
		"intended|shape dragonfly: yes blocking factor 1:1: yes\n")
	wrong := but(t, dragons, "  - {a: c3/p4, b: d3/p4}\n", "")
	hold(t, printed(t, reported(t, mustSite(t, wrong), nil)), "blocking factor|1:2 at a1 in a group, 3:2 at c1 between groups\n",
		"intended|shape dragonfly: no blocking factor 1:1: no\n")
}

// Two hosts with an adapter in each of two planes, on two boxes with ports of both, and a network for storage beside it.
const boxes = `apiVersion: parliament/v0
kind: Site
networks: {net: {technology: XDR}, storage: {technology: HDR}}
places: {hall: {kind: hall}}
kinds:
  host:
    platform: p
    ports: {"c{1..4}": 2, s: 4}
    network: {"c{1..2}": {of: net, rail: "{1..2}"}, "c{3..4}": {of: net, rail: "{1..2}", plane: 2}, s: {of: storage, rail: none}}
  box:
    platform: p
    ports: {"a{1..2}": 2, "b{1..2}": 2}
    network: {"a{1..2}": {of: net, joins: hosts}, "b{1..2}": {of: net, joins: hosts, plane: 2}}
  spine:
    platform: p
    ports: {"a{1..4}": 2}
    network: {"a{1..4}": {of: storage, joins: any}}
enclosures:
  "h{1..2}": {kind: host, at: hall}
  "box-{1..2}": {kind: box, at: hall, level: 1}
  st: {kind: spine, at: hall, level: 1}
links:
  - {a: "h{1..2}/c1", b: "box-1/a{1..2}"}
  - {a: "h{1..2}/c3", b: "box-1/b{1..2}"}
  - {a: "h{1..2}/c2", b: "box-2/a{1..2}"}
  - {a: "h{1..2}/c4", b: "box-2/b{1..2}"}
  - {a: "h{1..2}/s", b: "st/a{1..2}"}
`

func TestPlanes(t *testing.T) {
	r := reported(t, mustSite(t, boxes), nil)
	if len(r.Networks) != 2 {
		t.Fatalf("%d networks: %+v", len(r.Networks), r.Networks)
	}
	const without = "cannot be told without kinds.box.passes\n"
	hold(t, printed(t, r),
		"net: InfiniBand XDR, 2 hosts, 2 switches, 8 cables, as the file has it\n",
		"radix|4 (4 of 400 Gb/s for hosts): box-1, box-2\n",
		"blocking factor|"+without, "worst-case throughput|"+without, "hop count|"+without, "bisection, one way|"+without,
		"bisection (Dally), both ways|"+without, "rail-optimized|"+without, "cut off|"+without, "does not fit|"+without,
		"storage: InfiniBand HDR, 2 hosts, 1 switch, 2 cables, as the file has it\n",
		"blocking factor|none (no switch above the leaves) for the hosts attached with ",
		"bisection, one way|100 Gb/s for the hosts attached\n")
	wanted := reported(t, mustSite(t, but(t, boxes, "net: {technology: XDR}",
		`net: {technology: XDR, shape: rail-only, rails: 2}`)), nil)
	hold(t, printed(t, wanted), "intended|shape rail-only: cannot be told without kinds.box.passes rails 2: "+without)
	if wanted.Met() {
		t.Error("what cannot be told is met")
	}
	for passes, want := range map[string]string{"true": "no: two planes joined",
		"false": "yes: rail-only, with no way between rails, " +
			"2 planes, 2 rails, 1 on a leaf, 1 group of 2 found from the cables "} {
		told := but(t, boxes, "  spine:\n", "    passes: "+passes+"\n  spine:\n")
		r := reported(t, mustSite(t, told), nil)
		if len(r.Networks) != 2 {
			t.Fatalf("passes %s: %d networks", passes, len(r.Networks))
		}
		hold(t, printed(t, r), "rail-optimized|"+want)
	}
}

// What is there and of no use is told, and is not taken for what was meant.
func TestIdle(t *testing.T) {
	r := reported(t, mustSite(t, but(t, example(t, "rails.yaml"), "rails: 4}", "rails: 4}\n  other: {technology: EDR}",
		`"host-{1..4}": {`, `"host-{1..4,9}": {`)), nil)
	if hold(t, printed(t, r), "compute: InfiniBand NDR, 9 hosts, ", "cut off|1 host without any cable: host-9\n",
		"intended|shape fat-tree: cannot be told without a cable of host-9 blocking factor 1:1: no "); r.Met() {
		t.Error("what cannot be told is met")
	}
	const none = "cannot be told without a switch of it"
	r = reported(t, mustSite(t, but(t, example(t, "rails.yaml"), "networks:\n",
		"networks:\n  a: {technology: NDR, shape: fat-tree, blocking: \"1:1\"}\n")), nil)
	if hold(t, printed(t, r), "a: InfiniBand NDR, 0 hosts, 0 switches, 0 cables, as the file has it\n",
		"blocking factor|"+none+"\n",
		"cut off|"+none+"\n", "intended|shape fat-tree: "+none+" blocking factor 1:1: "+none+"\n"); r.Met() {
		t.Error("a network of nothing is as intended")
	}
}

// Its cables down leave each figure as wanted, and the host reaches nobody.
func TestAHostThatIsCutOffIsNeverAsIntended(t *testing.T) {
	s := mustSite(t, but(t, example(t, "rails.yaml"), `shape: fat-tree, blocking: "1:1", rails: 4`,
		`blocking: "1:1", tolerance: {blocking: "3:1"}`))
	n := reported(t, s, after(t, s, gone("host-1"))).Networks[0]
	if i := n.Intended[0]; i.Is != rails.No || i.Passes || i.Uncovered != report.HostsCutOff || i.Found+i.Off != "" {
		t.Errorf("it is %+v", i)
	}
	if !reported(t, s, after(t, s)).Met() {
		t.Error("the whole network is not as intended")
	}
}

func TestRefused(t *testing.T) {
	base := example(t, "rails.yaml")
	for name, c := range map[string][]string{
		"unknown":           {"technology: NDR", "technology: NRD", "networks.compute.technology"},
		"unknown at a port": {`rail: "{1..4}"`, `rail: "{1..4}", technology: NRD`, "kinds.host.network.card1.technology"},
		"another family": {`rail: "{1..4}"`, `rail: "{1..4}", technology: Ethernet 100`,
			"kinds.host.network.card1.technology"},
	} {
		_, err := Of(mustSite(t, but(t, base, c[:2]...)), nil)
		if !errors.Is(err, ErrTechnology) || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%s: %v", name, err)
		}
	}
	s := mustSite(t, base)
	for name, change := range map[string]func([]facts.LinkState) []facts.LinkState{
		"fewer":            func(l []facts.LinkState) []facts.LinkState { return l[1:] },
		"fewer at the end": func(l []facts.LinkState) []facts.LinkState { return l[:len(l)-1] },
		"another":          func(l []facts.LinkState) []facts.LinkState { l[0].A = "host-9/card1"; return l },
		"other end":        func(l []facts.LinkState) []facts.LinkState { l[0].B = "leaf-1/p9"; return l },
		"to no port":       func(l []facts.LinkState) []facts.LinkState { l[0].To = "leaf-1/p9"; return l },
	} {
		if _, err := Of(s, change(after(t, s))); !errors.Is(err, ErrLinks) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestJSON(t *testing.T) {
	const down = `  - {a: "leaf-{1..8}/p7", b: "spine-3/p{1..8}"}` + "\n"
	text, err := json.Marshal(reported(t, mustSite(t, but(t, example(t, "rails.yaml"), down, "")), nil))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		APIVersion, Kind string
		Networks         []struct {
			Name     string
			Full     struct{ Blocking, Throughput struct{ Low, High string } }
			Rails    struct{ Answer, Kind string }
			Intended []struct{ What, Want, Is string }
		}
	}
	if err := json.Unmarshal(text, &got); err != nil {
		t.Fatal(err)
	}
	if n := got.Networks[0]; got.APIVersion != "parliament/v0" || got.Kind != "FabricReport" || n.Name != "compute" ||
		n.Full.Blocking.High != "4/3" || n.Full.Throughput.Low != "3/4" || n.Intended[1].Is != "no" ||
		n.Rails.Answer != "yes" || n.Rails.Kind != "rail-optimized" {
		t.Errorf("%s", text)
	}
}
