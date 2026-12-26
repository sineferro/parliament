// SPDX-License-Identifier: BSD-3-Clause

package timeout

import (
	"context"
	"testing"
	"time"

	"github.com/sineferro/roost/clock"
)

func TestWith(t *testing.T) {
	clk := clock.NewDriven(time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC))
	ctx, cancel := With(t.Context(), clk, time.Second)
	defer cancel()
	if clk.Advance(time.Second - 1); ctx.Err() != nil {
		t.Errorf("before its time: %v", ctx.Err())
	}
	if clk.Advance(1); ctx.Err() != context.Canceled { //nolint:errorlint // it is that and wraps nothing
		t.Errorf("at its time: %v", ctx.Err())
	}

	ctx, cancel = With(t.Context(), clk, time.Second)
	if cancel(); ctx.Err() == nil || clk.Waiters() != 0 {
		t.Errorf("once it is not needed: %v, and %d timers", ctx.Err(), clk.Waiters())
	}
	parent, end := context.WithCancel(t.Context())
	ctx, cancel = With(parent, clk, time.Second)
	defer cancel()
	if end(); ctx.Err() == nil {
		t.Error("it goes on after the context that it is of")
	}
}
