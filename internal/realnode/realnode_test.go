// SPDX-License-Identifier: BSD-3-Clause

package realnode

import "testing"

func TestHalfAnEnvironmentIsAnError(t *testing.T) {
	for _, c := range []struct {
		tyto, roost string
		want        error
	}{{"", "", nil}, {"/tyto", "/roost", nil}, {"/tyto", "", errHalf}, {"", "/roost", errHalf}} {
		tyto, roost, err := find(func(name string) string { return map[string]string{Tyto: c.tyto, Roost: c.roost}[name] })
		if tyto != c.tyto || roost != c.roost || err != c.want {
			t.Errorf("%q and %q gave %q, %q, %v", c.tyto, c.roost, tyto, roost, err)
		}
	}
}
