// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"maps"
	"testing"

	"github.com/sineferro/parliament/site"
)

// Each network of a switch has numbers of its own, as where it runs inside.
func TestPortsOfTwoNetworks(t *testing.T) {
	of := func(network string, number int) site.Port { return site.Port{Network: network, Number: number} }
	s := &site.Site{Networks: map[string]site.Network{"a": {Technology: "HDR"}, "b": {Technology: "HDR"}},
		Kinds: map[string]site.Kind{"leaf": {Ports: map[string]int{"c1": 4, "c2": 4, "s7": 4},
			Network: map[string]site.Port{"c1": of("a", 5), "c2": of("a", 6), "s7": of("b", 0)}}}}
	by, guessed := ports(s, "leaf")
	if want := map[int]string{5: "c1", 6: "c2", 7: "s7"}; !maps.Equal(by, want) || !guessed {
		t.Errorf("the ports are %v, guessed %v, want %v with one that is", by, guessed, want)
	}
}
