// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"
)

// former is a node without the newer acts and reads, which yet waits for its changes, as a fake that is Old does not.
type former struct {
	*fake.Node
	clk clock.Clock
}

func (f former) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	for end := f.clk.Now().Add(wait); ; {
		c, err := f.Changes(ctx, after)
		if err != nil || len(c.Changes) > 0 || !c.Whole || mark != "" && mark != c.Mark || !f.clk.Now().Before(end) {
			return c, err
		}
		select {
		case <-ctx.Done():
			return c, nodeapi.ErrNoAnswer
		case <-f.clk.After(100 * time.Millisecond):
		}
	}
}
