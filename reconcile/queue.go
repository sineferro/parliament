// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"
	"time"
)

// queue is the acts that wait, by their instants, and those of one in the order in which they came. Keeper.mu guards it. Each
// change of it is told, as Run sleeps until the first of them, others wait for that to be over, and all of them are kept.
type queue struct {
	acts    []Waiting
	changed func()
}

// all is a copy, and never nil.
func (q *queue) all() []Waiting { return append([]Waiting{}, q.acts...) }

// first is the instant of the next act, where there is one.
func (q *queue) first() (at time.Time, is bool) {
	if len(q.acts) == 0 {
		return at, false
	}
	return q.acts[0].At, true
}

// due says whether an act waits that is for an instant or for one before it.
func (q *queue) due(at time.Time) bool {
	first, is := q.first()
	return is && !first.After(at)
}

func (q *queue) set(acts []Waiting) {
	slices.SortStableFunc(acts, func(a, b Waiting) int { return a.At.Compare(b.At) })
	q.acts = acts
	q.changed()
}

func (q *queue) add(w Waiting) { q.set(append(q.acts, w)) }

// take takes out the acts of one instant, before which there is none.
func (q *queue) take(at time.Time) (acts []Waiting) {
	n := 0
	for n < len(q.acts) && q.acts[n].At.Equal(at) {
		n++
	}
	if n > 0 {
		acts = slices.Clone(q.acts[:n])
		q.set(q.acts[n:])
	}
	return acts
}

// drop takes back those that it is said of, and says whether there were any. The end of a move stays: the plug would be out for
// good.
func (q *queue) drop(is func(Waiting) bool) bool {
	left := slices.DeleteFunc(q.all(), func(w Waiting) bool { return w.Act.Plugged == nil && is(w) })
	if len(left) == len(q.acts) {
		return false
	}
	q.set(left)
	return true
}

// delay has no act be for an instant before soonest.
func (q *queue) delay(soonest time.Time) {
	acts := q.all()
	for i := range acts {
		if acts[i].At.Before(soonest) {
			acts[i].At = soonest
		}
	}
	q.set(acts)
}
