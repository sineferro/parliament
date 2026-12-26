// SPDX-License-Identifier: BSD-3-Clause

package timing

import (
	"testing"
	"time"
)

func TestHistoryIsBounded(t *testing.T) {
	start := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	c, h := course{{site: start, scale: 1}}, history{}
	h.saw(line{at: start, scale: 1})
	for i := range 3 * maxHistory {
		b := float64(i+1) * 1000
		c = c.turn(b, float64(i%2+1))
		h.turn(h.last().node(b), b, float64(i%2+1))
	}
	if len(c) != maxHistory || len(h.lines) != maxHistory {
		t.Errorf("holds %d scales and %d lines, want %d", len(c), len(h.lines), maxHistory)
	}
	// The first two stretches are at scale 1, and then every other one is at 2.
	const b = 3 * maxHistory * 1000
	if got := c.site(b).Sub(start); got != b*3/2-1000 {
		t.Errorf("site time went %v in %v", got, time.Duration(b))
	}
}

func TestHistoryOfAClockThatWentBack(t *testing.T) {
	at := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	var h history
	h.saw(line{at: at, lo: 5, hi: 6, scale: 1})
	back := line{at: at.Add(-time.Hour), lo: 100, hi: 101, scale: 1}
	if h.fits(back) {
		t.Error("a clock an hour back fits")
	}
	h.saw(back)
	if lo, hi := h.base(at); lo != 100+float64(time.Hour) || hi != lo+1 {
		t.Errorf("the instant is from %v to %v, want it by the new reading alone", lo, hi)
	}
}

func TestCourseReachesAnInstant(t *testing.T) {
	start := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	const second = float64(time.Second)
	c := course{{site: start, scale: 60}}
	slowed := c.turn(second, 1)
	paused := c.turn(second, 0)
	for _, x := range []struct {
		name   string
		course course
		after  time.Duration
		want   float64
	}{
		{"before the turn", slowed, 30 * time.Second, second / 2},
		{"at the turn", slowed, time.Minute, second},
		{"after the turn", slowed, 62 * time.Second, 3 * second},
		{"before a pause", paused, 30 * time.Second, second / 2},
		{"never, as the time stands", paused, 62 * time.Second, 0},
		{"after a pause", paused.turn(5*second, 2), 62 * time.Second, 6 * second},
	} {
		if got := x.course.base(start.Add(x.after)); got != x.want {
			t.Errorf("%s: %v, want %v", x.name, got, x.want)
		}
	}
}
