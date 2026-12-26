// SPDX-License-Identifier: BSD-3-Clause

// Package timeout ends a context by a clock that a test can drive.
package timeout

import (
	"context"
	"time"

	"github.com/sineferro/roost/clock"
)

// With is context.WithTimeout by c, and yet what ends it is a context.Canceled.
func With(ctx context.Context, c clock.Clock, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	t := c.AfterFunc(d, cancel)
	return ctx, func() { t.Stop(); cancel() }
}
