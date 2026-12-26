// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"errors"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

// wired is a site with one network: two cards of a host, and a switch of ports for hosts and for switches.
const wired = head + `
places: {r1: {kind: rack}}
networks:
  ib: {technology: NDR, shape: fat-tree, blocking: "3:2", rails: 2}
  bare: {technology: Ethernet 25}
kinds:
  node:
    platform: demo
    ports: {"c{1..5}": 4, mgmt: 1}
    network:
      "c{1..2}": {of: ib, technology: HDR, rail: "{2,1}", device: "mlx5_{0..1}"}
      "c{3..4}": {of: ib, rail: 1, plane: "{2..3}"}
      c5: {of: ib, rail: none, device: mlx5_1, number: 2}
      mgmt: {of: bare}
  bare: {platform: demo}
  leaf:
    platform: demo
    ports: {"p{1..3}": 4, spare: 1}
    network: {p1: {of: ib, joins: hosts}, p2: {of: ib, joins: switches, plane: 2, number: 7}, p3: {of: ib, joins: any, number: 7}}
    passes: false
repeat:
  - for: {g: [a, b]}
    enclosures: {"{g}-{1..2}": {kind: node, at: r1, group: "{g}{3..4}"}}
enclosures: {l1: {kind: leaf, at: r1, level: 2}, l2: {kind: leaf, at: r1}}
`

func TestReadNetworks(t *testing.T) {
	s := mustRead(t, wired)
	if want := (map[string]Network{"ib": {Technology: "NDR", Shape: FatTree, Blocking: big.NewRat(3, 2), Rails: 2},
		"bare": {Technology: "Ethernet 25"}}); !reflect.DeepEqual(s.Networks, want) {
		t.Errorf("networks %+v", s.Networks)
	}
	if want := (map[string]Port{
		"c1": {Network: "ib", Technology: "HDR", Rail: 2, Plane: 1, Device: "mlx5_0"},
		"c2": {Network: "ib", Technology: "HDR", Rail: 1, Plane: 1, Device: "mlx5_1"},
		"c3": {Network: "ib", Technology: "NDR", Rail: 1, Plane: 2}, "c4": {Network: "ib", Technology: "NDR", Rail: 1, Plane: 3},
		"c5": {Network: "ib", Technology: "NDR", Rail: NoRail, Plane: 1, Device: "mlx5_1", Number: 2}, "mgmt": {Network: "bare",
			Technology: "Ethernet 25",
			Plane:      1},
	}); !reflect.DeepEqual(s.Kinds["node"].Network, want) || s.Kinds["node"].Passes != nil {
		t.Errorf("node %+v", s.Kinds["node"])
	}
	leaf := s.Kinds["leaf"]
	if want := (map[string]Port{
		"p1": {Network: "ib", Technology: "NDR", Joins: JoinsHosts, Plane: 1},
		"p2": {Network: "ib", Technology: "NDR", Joins: JoinsSwitches, Plane: 2, Number: 7},
		"p3": {Network: "ib", Technology: "NDR", Joins: JoinsAny, Plane: 1, Number: 7},
	}); !reflect.DeepEqual(leaf.Network, want) || leaf.Passes == nil || *leaf.Passes {
		t.Errorf("leaf %+v", leaf)
	}
	for name, want := range map[string]Enclosure{
		"a-1": {Kind: "node", Group: "a3"}, "b-2": {Kind: "node", Group: "b4"},
		"l1": {Kind: "leaf", Level: 2}, "l2": {Kind: "leaf"},
	} {
		if want.At, want.Need = (Position{Place: "r1"}), 1; !reflect.DeepEqual(s.Enclosures[name], want) {
			t.Errorf("%s: %+v", name, s.Enclosures[name])
		}
	}
}

func TestReadTolerance(t *testing.T) {
	s, err := Read(strings.NewReader(strings.Replace(wired, `"3:2"`,
		`"3:2", throughput: "1", tolerance: {blocking: "2:1", throughput: 2/3, cables: 3}, deviationAcceptedBy: a pillar`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if n := s.Networks["ib"]; n.Tolerance.Blocking.RatString() != "2" || n.Tolerance.Cables != 3 || n.AcceptedBy != "a pillar" ||
		n.Throughput.RatString() != "1" || n.Tolerance.Throughput.RatString() != "2/3" {
		t.Errorf("%+v", n)
	}
}

func TestReadRefusesNetworks(t *testing.T) {
	for _, c := range []struct {
		name, old, with string
		rule            error
		says            string
	}{
		{"a name", "bare: {tech", "Bare: {tech", ErrForm, "networks.Bare"},
		{"no technology", "technology: Ethernet 25", "rails: 1", ErrForm, "networks.bare.technology"},
		{"a shape", "shape: fat-tree", "shape: torus", ErrForm, "networks.ib.shape"},
		{"too many rails", "rails: 2", "rails: 65", ErrForm, "networks.ib.rails"},
		{"no rail", "rails: 2", "rails: 0", ErrForm, "networks.ib.rails"},
		{"fewer than no rails", "rails: 2", "rails: -1", ErrForm, "networks.ib.rails"},
		{"half a ratio", `"3:2"`, `"3"`, ErrForm, "networks.ib.blocking"},
		{"a ratio to nothing", `"3:2"`, `"3:0"`, ErrForm, "networks.ib.blocking"},
		{"a ratio of nothing", `"3:2"`, `"0:2"`, ErrForm, "networks.ib.blocking"},

		{"half a tolerance", `"3:2"`, `"3:2", tolerance: {blocking: "2"}`, ErrForm, "networks.ib.tolerance.blocking"},
		{"a tolerance below what is meant", `"3:2"`, `"3:2", tolerance: {blocking: "4:3"}`, ErrForm, "tolerance.blocking"},
		{"a tolerance of nothing", "technology: Ethernet 25", `technology: Ethernet 25, tolerance: {blocking: "2:1"}`, ErrForm,
			"networks.bare.tolerance.blocking"},
		{"a throughput above 1", `"3:2"`, `"3:2", throughput: 3/2`, ErrForm, "networks.ib.throughput"},
		{"a throughput of nothing", `"3:2"`, `"3:2", throughput: "0"`, ErrForm, "networks.ib.throughput"},
		{"half a throughput", `"3:2"`, `"3:2", throughput: 1/`, ErrForm, "networks.ib.throughput"},
		{"a tolerance above what is meant", `"3:2"`, `"3:2", throughput: 1/2, tolerance: {throughput: 2/3}`, ErrForm,
			"networks.ib.tolerance.throughput"},
		{"a tolerance of no throughput", `"3:2"`, `"3:2", tolerance: {throughput: 1/2}`, ErrForm,
			"networks.ib.tolerance.throughput"},
		{"cables of no shape", "technology: Ethernet 25", "technology: Ethernet 25, tolerance: {cables: 1}", ErrForm,
			"networks.bare.tolerance.cables"},
		{"fewer than no cables", `"3:2"`, `"3:2", tolerance: {cables: -1}`, ErrForm, "networks.ib.tolerance.cables"},

		{"no such network", "mgmt: {of: bare}", "mgmt: {of: eth}", ErrForm, "kinds.node.network.mgmt.of"},
		{"no such port", "mgmt: {of: bare}", "mgnt: {of: bare}", ErrForm, `"mgnt" is not in ports`},
		{"a port twice", "mgmt: {of: bare}", `"c{5}": {of: bare}`, ErrForm, `"c5" is there twice`},
		{"what it joins", "joins: any", "joins: leaves", ErrForm, "kinds.leaf.network.p3.joins"},
		{"a switch in a rail", "joins: any", "joins: any, rail: 1", ErrForm, "kinds.leaf.network.p3.rail"},
		{"a rail that is no number", "rail: none", "rail: no", ErrForm, "kinds.node.network.c5.rail"},
		{"rail 0", "rail: none", "rail: 0", ErrForm, "kinds.node.network.c5.rail"},
		{"a rail more than there are", "rail: none", "rail: 3", ErrForm, "within 1 to 2"},
		{"rails that do not pair up", `"{2,1}"`, `"{1..3}"`, ErrForm, "pair up"},
		{"plane 0", `plane: "{2..3}"`, `plane: "{0..1}"`, ErrForm, "c{3..4}.plane"},
		{"plane 9", `plane: "{2..3}"`, `plane: "{8..9}"`, ErrForm, "c{3..4}.plane"},
		{"a rail twice in a plane", `rail: 1, plane: "{2..3}"`, "rail: 2, plane: 2", ErrForm, "c3 has rail 2 of plane 2"},
		{"port 0", "joins: any, number: 7", "joins: any, number: 0", ErrForm, "kinds.leaf.network.p3.number"},
		{"port 255", "joins: any, number: 7", "joins: any, number: 255", ErrForm, "kinds.leaf.network.p3.number"},
		{"a port that is no number", "joins: any, number: 7", "joins: any, number: p7", ErrForm, "network.p3.number"},
		{"a number twice", "joins: switches, plane: 2", "joins: switches", ErrForm, "p2 has number 7 too"},
		{"a device's port twice", "device: mlx5_1, number: 2", "device: mlx5_1", ErrForm, "number 1 too"},
		{"a number at no device", "device: mlx5_1, number: 2", "number: 2", ErrForm, "kinds.node.network.c5.number"},
		{"a switch's device", "joins: any, number: 7", "joins: any, device: mlx5_0", ErrForm, "kinds.leaf.network.p3.device"},
		{"an adapter that passes", "      mgmt: {of: bare}", "      mgmt: {of: bare}\n    passes: true", ErrForm,
			"kinds.node.passes"},

		{"level 0", "level: 2", "level: 0", ErrForm, "enclosures.l1.level"},
		{"a level below a leaf", "level: 2", "level: -1", ErrForm, "enclosures.l1.level"},
		{"a level too high", "level: 2", "level: 17", ErrForm, "enclosures.l1.level"},
		{"a host's level", "l2: {kind: leaf", "l2: {kind: node, level: 1", ErrForm, "enclosures.l2.level"},
		{"a group of no network", "l2: {kind: leaf, at: r1}}", "l2: {kind: bare, at: r1, group: g}}", ErrForm,
			"enclosures.l2.group"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if strings.Count(wired, c.old) != 1 {
				t.Fatalf("%q is there %d times", c.old, strings.Count(wired, c.old))
			}
			if _, err := Read(strings.NewReader(strings.Replace(wired, c.old, c.with, 1))); !errors.Is(err, c.rule) ||
				!strings.Contains(err.Error(), c.says) {
				t.Errorf("got %v, want %v that says %s", err, c.rule, c.says)
			}
		})
	}
}
