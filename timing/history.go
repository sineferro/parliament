// SPDX-License-Identifier: BSD-3-Clause

package timing

import (
	"math"
	"slices"
	"time"
)

// maxHistory is how many scales of the site, and how many lines of a node, are kept.
const maxHistory = 1024

// Instants of the base clock are nanoseconds since New, as fractions: at scale 60 a whole one is 60 of site time.

// stretch is site time from an instant of the base clock on, at one scale.
type stretch struct {
	base  float64
	site  time.Time
	scale float64
}

type course []stretch

// site is site time when the base clock reads b.
func (c course) site(b float64) time.Time {
	s := c[0]
	for i := len(c) - 1; i > 0; i-- {
		if c[i].base <= b {
			s = c[i]
			break
		}
	}
	return s.site.Add(time.Duration(math.Round((b - s.base) * s.scale)))
}

// within is the middle of site time from lo to hi, and how far either end is from it.
func (c course) within(lo, hi float64) (time.Time, time.Duration) {
	from, to := c.site(lo), c.site(hi)
	mid := from.Add(to.Sub(from) / 2)
	return mid, to.Sub(mid)
}

// base is when the base clock reaches a site time that is to come, or 0 where the site stands before it.
func (c course) base(at time.Time) float64 {
	i := 0
	for i+1 < len(c) && c[i+1].site.Before(at) {
		i++
	}
	if c[i].scale == 0 {
		return 0
	}
	return c[i].base + float64(at.Sub(c[i].site))/c[i].scale
}

func (c course) turn(b, scale float64) course {
	return trimmed(append(c, stretch{base: b, site: c.site(b), scale: scale}))
}

// line is a node's clock from one of its instants on, at one scale: it read at somewhere from lo to hi of the base clock. At
// scale 0 every instant of it is from lo to hi.
type line struct {
	from, at time.Time
	lo, hi   float64
	scale    float64
	derived  bool // it follows from the line before, and no reading was taken on it
}

func (l line) base(x time.Time) (lo, hi float64) {
	if l.scale == 0 {
		return l.lo, l.hi
	}
	d := float64(x.Sub(l.at)) / l.scale
	return l.lo + d, l.hi + d
}

func (l line) node(b float64) time.Time {
	return l.at.Add(time.Duration(math.Round((b - (l.lo+l.hi)/2) * l.scale)))
}

// history is a node's clock over the base clock, over its changes of scale. It holds the base clock and not site time, so
// that a node which missed a change of the site's scale is still on its line.
type history struct {
	lines []line
	seen  line // the last reading that the lines hold
}

func (h *history) last() *line { return &h.lines[len(h.lines)-1] }

func (h *history) base(x time.Time) (lo, hi float64) {
	for _, l := range slices.Backward(h.lines) {
		if !l.from.After(x) {
			return l.base(x)
		}
	}
	return h.lines[0].base(x)
}

// fits reports whether the last line holds the reading r too, and has the line take the narrower of the two, or r
// where it had no reading yet: a node may change its scale a little after the instant that it gives for that.
func (h *history) fits(r line) bool {
	if len(h.lines) == 0 {
		return false
	}
	l := h.last()
	if l.scale != r.scale {
		return false
	}
	if l.scale == 0 {
		if !l.at.Equal(r.at) {
			return false
		}
		l.lo, l.hi = min(l.lo, r.lo), max(l.hi, r.hi)
		h.seen = *l
		return true
	}
	lo, hi := l.base(r.at)
	if lo > r.hi || hi < r.lo {
		return false
	}
	if l.derived || r.hi-r.lo < hi-lo {
		l.at, l.lo, l.hi, l.derived = r.at, r.lo, r.hi, false
	}
	h.seen = r
	return true
}

// saw begins a line at the reading r, which does not fit. What the clock did since the reading before is not known, only
// that it did not go back.
func (h *history) saw(r line) {
	r.from = r.at
	if len(h.lines) > 0 {
		h.lines = slices.DeleteFunc(h.lines, func(l line) bool { return l.from.After(h.seen.at) })
		if r.at.Before(h.seen.at) {
			h.lines = nil
		} else {
			h.lines = append(h.lines, line{from: h.seen.at, lo: h.seen.lo, hi: r.hi})
			if r.scale > 0 {
				r.from = r.at.Add(1) // the clock may have stood at r.at for long
			}
		}
	}
	h.lines = trimmed(append(h.lines, r))
	h.seen = r
}

// turn begins a line at the node's instant at, where its scale changed. The site's changed at b.
func (h *history) turn(at time.Time, b, scale float64) {
	l := line{from: at, at: at, scale: scale, derived: true}
	l.lo, l.hi = h.last().base(at)
	if scale == 0 {
		// What the node does while both stand is of the instant at which the site stands.
		l.lo, l.hi = max(l.lo, b), max(l.hi, b)
	}
	h.lines = trimmed(append(h.lines, l))
}

func (h *history) unturn() { h.lines = h.lines[:len(h.lines)-1] }

func trimmed[S ~[]E, E any](s S) S { return slices.Delete(s, 0, max(len(s)-maxHistory, 0)) }
