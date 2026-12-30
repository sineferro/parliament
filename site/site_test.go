// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"maps"
	"slices"
	"testing"
)

func TestPortNumbers(t *testing.T) {
	for _, c := range []struct {
		told    map[string]Port
		want    map[string]int
		guessed bool
	}{
		{map[string]Port{"p1": {Number: 2}, "p2": {Number: 1}}, map[string]int{"p1": 2, "p2": 1}, false},
		{map[string]Port{"p1": {Number: 2}, "p2": {}}, map[string]int{"p1": 2, "p2": 0}, false},
		{map[string]Port{"x2/p10": {}, "up": {}}, map[string]int{"x2/p10": 10, "up": 0}, true},
	} {
		k := &Kind{Network: c.told}
		if by, guessed := k.PortNumbers(slices.Collect(maps.Keys(c.told))); !maps.Equal(by, c.want) || guessed != c.guessed {
			t.Errorf("%v have %v, guessed %v, want %v", c.told, by, guessed, c.want)
		}
	}
}
