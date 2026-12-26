// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"testing"

	"github.com/sineferro/parliament/nodeapi"
)

func TestWordOfARefusedToken(t *testing.T) {
	if got := word(nodeapi.ErrToken); got != "token-refused" {
		t.Errorf("it is %s", got)
	}
}
