// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/rails"
	"github.com/sineferro/parliament/site"
)

func someSite(racks, trays, radix int, ask Ask) New {
	ask.Radix = radix
	return New{Racks: racks, Trays: trays, Tray: "a/b1", Switch: "b", TrayPorts: "card{1..64}",
		SwitchPorts: fmt.Sprintf("p{1..%d}", radix), Technology: "NDR", Lanes: 4, Name: "compute", Ask: ask, Comment: "Made."}
}

// The file of a site has each cable of the network that was asked for, port by port, and is what it was meant to be.
func TestMake(t *testing.T) {
	for _, n := range []New{
		someSite(1, 4, 8, Ask{}),
		someSite(2, 16, 16, Ask{Rails: 4}),
		someSite(4, 18, 40, Ask{Rails: 8, OnLeaf: 2, Blocking: big.NewRat(2, 1)}),
		someSite(2, 8, 16, Ask{Rails: 2, Planes: 2, Group: 8}),
		someSite(5, 8, 8, Ask{Rails: 2}), // three tiers
		someSite(3, 24, 7, Ask{Shape: "dragonfly"}),
		someSite(2, 10, 4, Ask{Shape: "dragonfly+"}),
	} {
		what := fmt.Sprintf("%d x %d, %+v", n.Racks, n.Trays, n.Ask)
		n.Shelf = map[bool]string{true: "s"}[n.Racks%2 == 0]
		text, err := Make(n)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		n.Ask.Hosts, n.Ask.Name = n.Racks*n.Trays, n.Name
		d, err := cabling.Make(n.Ask)
		if err != nil {
			t.Fatal(err)
		}
		end := func(e cabling.End) string {
			var x int
			if c, _ := fmt.Sscanf(e.Name, "host-%d", &x); c == 1 {
				return fmt.Sprintf("r%d-tray-%d/card%d", (x-1)/n.Trays+1, (x-1)%n.Trays+1, e.Port)
			}
			return fmt.Sprintf("%s/p%d", e.Name, e.Port)
		}
		var want, got []string
		for _, c := range d.Cables {
			want = append(want, end(c.A)+" "+end(c.B))
		}
		s := mustSite(t, string(text))
		for _, l := range s.Links {
			got = append(got, l.A.Enclosure+"/"+l.A.Component+" "+l.B.Enclosure+"/"+l.B.Component)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %d links are not the %d cables", what, len(got), len(want))
		}
		for name, e := range s.Enclosures {
			if e.Need == 0 || len(e.From) != 1 {
				t.Errorf("%s: %s has power from %v", what, name, e.From)
			}
		}
		r := reported(t, s, nil)
		c := r.Networks[0]
		if !r.Met() || len(c.Intended) == 0 || c.Hosts != n.Ask.Hosts || c.Switches != len(d.Switches) || c.Misfits != nil ||
			n.Ask.Rails > 0 && c.Rails.Word != rails.Yes {
			t.Errorf("%s:\n%s", what, printed(t, r))
		}
	}
}

const kept = `apiVersion: flightpath/v0
kind: Network
technology: NDR
lanes: 4
shape: fat-tree
blocking: "1:1"
throughput: "1"
tolerance: {blocking: "2:1", throughput: "1/2", cables: 1}
deviationAcceptedBy: a "pillar"
adapters: [{rail: 1, plane: 1}, {rail: 2, plane: 1}]
hosts: {"host-{1..12}": {group: one}}
switches: {left: {level: 1, plane: 1, ports: 16, hosts: 12}, right: {level: 1, plane: 1, ports: 14, hosts: 12}}
cables:
  - {a: "host-{1..12}/hca0", b: "left/p{1..12}"}
  - {a: "host-{1..12}/hca1", b: "right/p{1..12}"}
`

// A network that people wrote is taken as it is, also where it is off its ideal: here no switch joins the leaves.
func TestMakeOfFile(t *testing.T) {
	n := someSite(1, 0, 16, Ask{})
	n.From, n.Name = strings.NewReader(kept), "mine"
	text, err := Make(n)
	if err != nil {
		t.Fatal(err)
	}
	s := mustSite(t, string(text))
	of := s.Networks["mine"]
	if of.AcceptedBy != `a "pillar"` || of.Tolerance.Cables != 1 || of.Tolerance.Blocking.Cmp(big.NewRat(2, 1)) != 0 ||
		of.Throughput == nil || of.Throughput.RatString() != "1" || of.Tolerance.Throughput.RatString() != "1/2" {
		t.Errorf("%+v", of)
	}
	if l := s.Links[9]; l.A.Enclosure != "r1-tray-10" || l.B.Enclosure != "left" || l.B.Component != "p10" {
		t.Errorf("host 10 is not tray 10: %+v", l)
	}
	if e := s.Enclosures["r1-tray-12"]; e.Group != "one" || !reflect.DeepEqual(slices.Sorted(maps.Keys(s.Kinds)),
		[]string{"left", "right", "tray"}) {
		t.Errorf("%+v, kinds %v", e, s.Kinds)
	}
}

func TestMakeRefuses(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(*New)
		err    error
		says   string
	}{
		{"no racks", func(n *New) { n.Racks = 0 }, ErrMake, "0 racks"},
		{"racks whose hosts are more than a number holds", func(n *New) { n.Racks, n.Trays = 1<<62+1, 4 }, ErrMake,
			"more than 4096"},
		{"too many trays", func(n *New) { n.Trays = 4097 }, ErrMake, "more than 4096"},
		{"no trays", func(n *New) { n.Trays = 0 }, ErrMake, "0 trays"},
		{"too many", func(n *New) { n.Racks, n.Trays = 4096, 4096 }, ErrAsk, "change hosts"},
		{"ports of a tray", func(n *New) { n.TrayPorts = "card1"; n.Ask.Rails = 2 }, ErrMake, "a tray's ports are 1"},
		{"ports of a switch", func(n *New) { n.SwitchPorts = "p{1..7}" }, ErrMake, "a switch's ports are 7"},
		{"no range", func(n *New) { n.TrayPorts = "card{4..1}" }, ErrMake, "a tray's ports"},
		{"a technology", func(n *New) { n.Technology = "NRD" }, ErrMake, "networks.compute.technology"},
		{"a comment after a technology", func(n *New) { n.Technology = "NDR #b" }, ErrMake, "networks.compute.technology"},
		{"more than a site has", func(n *New) { n.Racks, n.Trays, n.Ask.Radix, n.SwitchPorts = 100, 50, 128, "p{1..128}" },
			ErrMake, "it would be refused"},
		{"other racks", func(n *New) { n.Racks, n.Trays, n.From = 5, 0, strings.NewReader(kept) }, ErrMake,
			"12 hosts, which are not 5 racks with as many trays"},
		{"other trays", func(n *New) { n.Trays, n.From = 10, strings.NewReader(kept) }, ErrMake, "with 10 trays"},
		{"a broken file", func(n *New) { n.From = strings.NewReader("kind: Nothing") }, cabling.ErrBroken,
			"/apiVersion: missing"},
	} {
		n := someSite(1, 4, 8, Ask{})
		c.change(&n)
		if text, err := Make(n); !errors.Is(err, c.err) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %d bytes, %v", c.name, len(text), err)
		}
	}
}

// By a roost the file leaves the widths to the platforms, but for those of cards, and every cable has what its network has.
func TestMakeByPlatforms(t *testing.T) {
	wide := func(s *site.Site) error {
		for _, k := range s.Kinds {
			for port, width := range k.Ports {
				if width == 0 {
					k.Ports[port] = 8
				}
			}
		}
		return nil
	}
	n := someSite(1, 4, 8, Ask{})
	n.Platforms, n.Lanes = wide, 0
	text, err := Make(n)
	if err != nil || !strings.Contains(string(text), `    ports: ["card1"]`) ||
		!strings.Contains(string(text), `    ports: ["p{1..8}"]`) {
		t.Errorf("%v\n%s", err, text)
	}
	n.TrayPorts = "host.cable.{1..2}"
	if text, err := Make(n); err != nil || !strings.Contains(string(text), `    ports: {"host.cable.1": 4}`) {
		t.Errorf("%v\n%s", err, text)
	}
	n.TrayPorts, n.Lanes = "card{1..2}", 4
	if _, err := Make(n); !errors.Is(err, ErrMake) || !strings.Contains(err.Error(), "has 4 lanes, and r1-tray-1/card1 has 8") {
		t.Errorf("a cable of other lanes gives %v", err)
	}
	n = someSite(1, 4, 8, Ask{})
	n.Lanes = 0
	if text, err := Make(n); err != nil || !strings.Contains(string(text), `    ports: {"card1": 4}`) {
		t.Errorf("without a roost: %v\n%s", err, text)
	}
	n.Technology = "Ethernet 25"
	if text, err := Make(n); err != nil || !strings.Contains(string(text), `    ports: {"card1": 1}`) {
		t.Errorf("an Ethernet without a roost: %v\n%s", err, text)
	}
}

func TestMadeIsTheSame(t *testing.T) {
	var made [2][]byte
	for i := range made {
		made[i], _ = Make(someSite(3, 6, 12, Ask{Rails: 3}))
	}
	if made[0] == nil || !bytes.Equal(made[0], made[1]) {
		t.Error("made again it is another file")
	}
}

// TestMadeTextsComeBack has every text that a site is made with refused, or read back from its file as it was given.
func TestMadeTextsComeBack(t *testing.T) {
	const marked = "zz"
	put := map[string]func(n *New, text string){
		"Tray":        func(n *New, text string) { n.Tray = text + "/" + text },
		"Switch":      func(n *New, text string) { n.Switch = text + "/" + text },
		"Shelf":       func(n *New, text string) { n.Shelf = text },
		"TrayPorts":   func(n *New, text string) { n.TrayPorts = text + "{1..64}" },
		"SwitchPorts": func(n *New, text string) { n.SwitchPorts = text + "{1..8}" },
		"Technology":  func(n *New, text string) { n.Technology = text },
		"Name":        func(n *New, text string) { n.Name = text },
		"Comment":     func(n *New, text string) { n.Comment = text },
		"Shape":       func(n *New, text string) { n.Ask.Shape = text },
		"AcceptedBy": func(n *New, text string) {
			quoted, _ := yaml.Marshal(text)
			n.Trays, n.From = 0, strings.NewReader(strings.Replace(kept, "a \"pillar\"\n", string(quoted), 1))
			n.TrayPorts, n.SwitchPorts = "card{1..64}", "p{1..16}"
		},
	}
	for _, of := range []reflect.Type{reflect.TypeFor[New](), reflect.TypeFor[Ask]()} {
		for f := range of.Fields() {
			if f.Type.Kind() == reflect.String && put[f.Name] == nil {
				t.Errorf("no line for %s", f.Name)
			}
		}
	}
	for name, put := range put {
		// read is the site that a reader of the file has, as JSON, and tree is that without an order of its names
		tree := func(site string) (all any) {
			json.Unmarshal([]byte(site), &all)
			return all
		}
		read := func(text string) (string, error) {
			n := someSite(1, 4, 8, Ask{})
			put(&n, text)
			made, err := Make(n)
			if err != nil {
				return "", err
			}
			all, err := json.Marshal(mustSite(t, string(made)))
			return string(all), err
		}
		want, err := read(marked)
		if err != nil && name != "Technology" && name != "Shape" {
			t.Errorf("%s: %q is refused: %v", name, marked, err)
		}
		for _, text := range []string{"a b", "a: b", "a #b", "a'b", `a"b`, "a, b", "a}", "a\nb", "null", "on", "12", "1e3"} {
			quoted := strconv.Quote(text)
			same := strings.ReplaceAll(want, marked, quoted[1:len(quoted)-1])
			got, err := read(text)
			if name == "Name" && site.IsName(text) && err != nil {
				t.Errorf("the name %q is refused: %v", text, err)
			}
			if err != nil && !errors.Is(err, ErrMake) && !errors.Is(err, ErrAsk) {
				t.Errorf("%s: %q gives %v", name, text, err)
			} else if err == nil && !reflect.DeepEqual(tree(got), tree(same)) {
				t.Errorf("%s: %q is another thing in the file", name, text)
			}
		}
	}
}
