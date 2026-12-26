// SPDX-License-Identifier: BSD-3-Clause

package secret

import (
	"io/fs"
	"testing"
)

func TestClosed(t *testing.T) {
	for _, c := range []struct {
		mode  fs.FileMode
		owner uint32
		want  bool
	}{
		{0o600, 1000, true}, {0o400, 0, true}, {0o440, 0, true}, {0o640, 0, true},
		{0o440, 1000, false}, {0o460, 0, false}, {0o444, 0, false}, {0o404, 0, false},
	} {
		if closed(c.mode, c.owner) != c.want {
			t.Errorf("mode %o of user %d: closed is %v", c.mode, c.owner, !c.want)
		}
	}
}
