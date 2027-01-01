// SPDX-License-Identifier: BSD-3-Clause

package timing

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/sineferro/parliament/internal/each"
)

// Line is how the site's time goes from an instant of the computer's clock on.
type Line struct {
	Epoch time.Time `json:"epoch"`
	Site  time.Time `json:"site"`
	Scale float64   `json:"scale"`
}

// Parts is the parts of a site that go by its time, each with a Timing of its own.
type Parts interface {
	// Check asks the nodes of all parts whether they would take another scale, as SetScale does, and gives its errors. A part of
	// which nothing is heard is left out.
	Check(ctx context.Context) []error
	// Go has all parts go by a line, and waits for none.
	Go(Line)
	// Lead is how far ahead a line has to be said for all nodes to be in time.
	Lead() time.Duration
}

// Cut has the Timing be that of a site with parts, before anything else is done with it.
func (t *Timing) Cut(parts Parts) {
	t.parts = parts
	t.parts.Go(t.Line())
}

// Line is the last that the time goes by, or is to go by soon.
func (t *Timing) Line() Line {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := t.course[len(t.course)-1]
	now, at := t.base.Now().Round(0), t.now()
	return Line{now.Add(time.Duration(s.base - at)), s.site, s.scale}
}

// Ask is the first half of SetScale: it says whether all nodes would take another scale, with a RefusedError of each that would
// not.
func (t *Timing) Ask(ctx context.Context) error {
	if err := t.enter(ctx); err != nil {
		return err
	}
	defer t.leave()
	all := t.joined()
	scale := t.Scale()
	return errors.Join(refusals(all, each.Of(all, len(all), func(m *member) error { return t.would(ctx, m, scale) }))...)
}

// Follow has the time go by a line that another said, and gives what brings the nodes to it, which may take long. It is of one
// Timing that Follow alone moves. The time never goes back: if it is ahead of the line it stands until that has reached it, but
// for the first line and for one that says the time anew, as another run of the site does.
func (t *Timing) Follow(l Line, anew bool) (nodes func(context.Context)) {
	t.mu.Lock()
	now := t.now()
	b := now + float64(l.Epoch.Sub(t.base.Now().Round(0)))
	is := stretch{base: b, site: l.Site.Round(0).UTC(), scale: l.Scale}
	if anew {
		t.course, t.least = course{is}, time.Time{}
	} else {
		t.least = maxTime(t.least, t.course.site(now))
		t.course = slices.DeleteFunc(t.course, func(s stretch) bool { return s.base > b })
		t.course = trimmed(append(t.course, is))
	}
	t.signal()
	t.mu.Unlock()
	return func(ctx context.Context) { t.turnTo(ctx, b, l.Scale) }
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// turnTo is the second half of SetScale, for a course that has turned already.
func (t *Timing) turnTo(ctx context.Context, b, scale float64) {
	if t.exclude(ctx) != nil {
		return
	}
	defer t.include()
	all := t.joined()
	turn := func(m *member) error { return t.turnNode(ctx, m, b, scale) }
	if b <= t.now() {
		turn = func(m *member) error { return t.settle(ctx, m) }
	}
	errs := each.Of(all, len(all), turn)
	if ctx.Err() == nil {
		t.answering(all, errs, scale)
		_ = t.sleep(ctx, b)
	}
}

func (t *Timing) joined() []*member {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.SortedFunc(maps.Values(t.members), func(a, b *member) int { return cmp.Compare(a.enclosure, b.enclosure) })
}
