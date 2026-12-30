// SPDX-License-Identifier: BSD-3-Clause

package events

import (
	"time"

	"github.com/sineferro/libhootl/clock/duration"
)

// Measured is a length that was worked out from readings of clocks over a network, for whoever is told of it: up to the next
// millisecond, as no such reading is worth more. So a bound stays one, and one above 0 is not told as 0.
func Measured(d time.Duration) duration.Duration {
	whole := d.Truncate(time.Millisecond)
	if whole < d {
		whole += time.Millisecond
	}
	return duration.Of(whole)
}
