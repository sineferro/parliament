// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sineferro/parliament/facts"
)

// large has 1296 hosts with 8 rails in 18 groups of 72, each rail of a group on a leaf of radix 144, and 72 spines.
func large() string {
	var b strings.Builder
	b.WriteString(`apiVersion: parliament/v0
kind: Site
networks: {net: {technology: NDR, shape: fat-tree, blocking: "1:1", rails: 8}}
places: {hall: {kind: hall}}
kinds:
  host: {platform: p, ports: {"c{1..8}": 4}, network: {"c{1..8}": {of: net, rail: "{1..8}"}}}
  leaf:
    platform: p
    ports: {"p{1..144}": 4}
    network: {"p{1..72}": {of: net, joins: hosts}, "p{73..144}": {of: net, joins: switches}}
  spine: {platform: p, ports: {"p{1..144}": 4}, network: {"p{1..144}": {of: net, joins: switches}}}
enclosures:
  "leaf-{1..144}": {kind: leaf, at: hall, level: 1}
  "spine-{1..72}": {kind: spine, at: hall, level: 2}
repeat:
  - for: {g: ["{1..18}"]}
    enclosures: {"h{g}-{1..72}": {kind: host, at: hall, group: "{g}"}}
links:
`)
	for leaf := range 144 {
		fmt.Fprintf(&b, "  - {a: \"h%d-{1..72}/c%d\", b: \"leaf-%d/p{1..72}\"}\n", leaf/8+1, leaf%8+1, leaf+1)
		fmt.Fprintf(&b, "  - {a: \"leaf-%d/p{73..144}\", b: \"spine-{1..72}/p%[1]d\"}\n", leaf+1)
	}
	return b.String()
}

func TestLarge(t *testing.T) {
	s := mustSite(t, large())
	hold(t, printed(t, reported(t, s, nil)), "net: InfiniBand NDR, 1296 hosts, 216 switches, 20736 cables, as the file has it\n",
		"blocking factor|1:1\n", "worst-case throughput|1\n", "bisection, one way|2073600 Gb/s\n",
		"rail-optimized|yes: 8 rails, 1 on a leaf, 18 groups of 72 368064 of 368064 pairs ",
		"does not fit|nothing\n", "intended|shape fat-tree: yes blocking factor 1:1: yes rails 8: yes\n")
	hold(t, printed(t, reported(t, s, after(t, s, path("leaf-1/p73"), gone("spine-9")))),
		"net: InfiniBand NDR, 1296 hosts, 216 switches, 20736 cables, as it is now with 145 down\n",
		"blocking factor|36:35 at leaf-1\n", "worst-case throughput|35/36 at leaf-1\n",
		"cables down|path-out: leaf-1/p73 to spine-1/p1 out-of-position spine-9: leaf-1/p81 to spine-9/p1, ")
}

func BenchmarkLarge(b *testing.B) {
	s := mustSite(b, large())
	links := after(b, s, []facts.Act{path("leaf-1/p73"), gone("spine-9")}...)
	for b.Loop() {
		reported(b, s, links)
	}
}
