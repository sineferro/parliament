// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"strconv"
	"testing"

	"github.com/sineferro/parliament/site"
)

// Each feed that has a source of its own goes off and on by itself.
func TestLogHasRoomForEachFeed(t *testing.T) {
	t.Parallel()
	const n = 5000
	of := func(by map[string]string) int {
		s := &site.Site{Enclosures: map[string]site.Enclosure{}}
		for i := range n {
			s.Enclosures[strconv.Itoa(i)] = site.Enclosure{By: by}
		}
		return logSize(s)
	}
	if more := of(map[string]string{"a": "whip", "b": "whip"}) - of(nil); more != 2*n*3*keptCycles {
		t.Errorf("it keeps %d more", more)
	}
}
