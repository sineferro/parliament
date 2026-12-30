// SPDX-License-Identifier: BSD-3-Clause

package events

import (
	"math"
	"testing"
	"time"
)

func TestMeasured(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0s", 1: "1ms", 190076: "1ms", time.Millisecond: "1ms", 1000001: "2ms",
		-1: "0s", -1500 * time.Microsecond: "-1ms", 100 * time.Millisecond: "100ms", math.MinInt64: "-2562047h47m16.854s"} {
		if got := Measured(d).String(); got != want {
			t.Errorf("%v is told as %s, want %s", d, got, want)
		}
	}
}
