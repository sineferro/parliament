// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"testing"

	"github.com/sineferro/roost/platform/statekey"
)

func TestStatedNumber(t *testing.T) {
	const guid = "02005e0300002001"
	for _, c := range []struct {
		key, text string
		is        bool
	}{
		{"q:c.mac.P1", "02:00:5E:00:20:01", true}, {"q:c.mac.P1", "eth0 02-00-5e-00-20-01", true},
		{"q:c.mac.P1", "03:00:5E:00:20:01", false}, {"q:c.mac.P1", "FF:FF:FF:FF:FF:FF", false}, {"q:c.mac.P1", "N/A", false},
		{"q:c.mac.P1", guid, false}, {"q:c.guid.P1", guid, true}, {"q:c.guid", guid, true}, {"q:c.guid", "", false},
		{"q:c.uuid", "2b0c7a51-6d3e-4f82-9a17-c45e08d1f36b", true}, {"q:c.uuid", guid, false},
		{"q:c.serial", guid, true}, {"q:c.part-number", guid, true},
		{"q:c.part-number", " ", false}, {"c.link-width", guid, false},
	} {
		if is := statesNumber(statekey.Key(c.key), c.text); is != c.is {
			t.Errorf("%s of %q: %v", c.key, c.text, is)
		}
	}
}
