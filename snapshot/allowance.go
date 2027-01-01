// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"time"

	"github.com/sineferro/libhootl/clock"
)

// waiting is how long of the base clock a snapshot that is tried for, or a restore, waits for what runs the networks and the
// plant, and for the parts of a site that is cut, in all. Each may be a program beside the site that hangs, and nothing of the
// site is to hang with it.
const waiting = 10 * time.Second

// allowance is what is left of that.
type allowance struct {
	base clock.Clock
	left time.Duration
}

func (s *Site) allowance() *allowance { return &allowance{s.Clock, waiting} }

// spend has ask wait for them, with a context that ends once nothing is left.
func (a *allowance) spend(ctx context.Context, ask func(context.Context)) {
	from := a.base.Now()
	ctx, cancel := clock.WithTimeout(ctx, a.base, a.left)
	defer cancel()
	ask(ctx)
	a.left -= a.base.Now().Sub(from)
}
