// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/parliament/events"
)

// occurred is events that came after a step began: the groups one after another or, with a tolerance, all at one instant.
type occurred struct {
	since            string
	limit, tolerance time.Duration
	groups           [][]happening
}

// happening names an event. An empty key or value is any, and an empty enclosure the site's own.
type happening struct{ kind, enclosure, key, value string }

func (h happening) is(e events.Event) bool {
	return e.Kind == h.kind && e.Enclosure == h.enclosure && (h.key == "" || e.Key == h.key) &&
		(h.value == "" || e.Value == h.value)
}

func (h happening) String() string {
	return strings.Join(slices.DeleteFunc([]string{h.kind, h.enclosure, h.key, h.value}, func(s string) bool { return s == "" }),
		" ")
}

// found is an event and the first and last instants at which it may have been.
type found struct {
	happening
	events.Event
	first, last time.Time
}

func (f found) String() string {
	return fmt.Sprintf("%v at %s within %v", f.happening, f.At.Format(time.RFC3339Nano), f.Within)
}

func (a occurred) do(ctx context.Context, r *run) error {
	var evs []events.Event
	after := r.since[a.since]
	return r.poll(ctx, a.limit, look(func(ctx context.Context, r *run) error {
		more, next, whole, err := r.events(ctx, after)
		if err != nil {
			return err
		}
		if !whole {
			return &Failure{Err: ErrCannotTell, Wanted: "every event since " + a.since, Had: "some lost"}
		}
		evs, after = append(evs, more...), next
		// One that came while the restore of that step began is of what the restore undid.
		for i := range slices.Backward(evs) {
			if evs[i].Kind == events.Restored {
				evs = evs[i:]
				break
			}
		}
		return a.judge(evs)
	}))
}

func (a occurred) judge(evs []events.Event) error {
	groups := make([][]found, len(a.groups))
	for i, group := range a.groups {
		for _, h := range group {
			f, err := first(evs, h)
			if err != nil {
				return err
			}
			groups[i] = append(groups[i], f)
		}
	}
	if a.tolerance > 0 {
		return together(slices.Concat(groups...), a.tolerance)
	}
	return ordered(groups)
}

func first(evs []events.Event, h happening) (found, error) {
	for _, e := range evs {
		if h.is(e) {
			return found{h, e, e.At.Add(-time.Duration(e.Within)), e.At.Add(time.Duration(e.Within))}, nil
		}
		if h.kind == events.Change && e.Kind == events.Gap && e.Enclosure == h.enclosure {
			return found{}, &Failure{Err: ErrCannotTell, Wanted: h.String(), Had: "changes of " + h.enclosure + " lost before it"}
		}
	}
	return found{}, &Failure{Err: ErrUnmet, Wanted: h.String(), Had: "no such event", again: true}
}

// ordered prefers a pair that is surely wrong over one that cannot be told.
func ordered(groups [][]found) error {
	var unsure error
	for i := range groups[1:] {
		for _, a := range groups[i] {
			for _, b := range groups[i+1] {
				wanted, had := fmt.Sprintf("%v before %v", a.happening, b.happening), fmt.Sprintf("%v and %v", a, b)
				switch {
				case a.last.Before(b.first):
				case !a.first.Before(b.last):
					return &Failure{Err: ErrOrder, Wanted: wanted, Had: had}
				case unsure == nil:
					unsure = &Failure{Err: ErrCannotTell, Wanted: wanted, Had: had}
				}
			}
		}
	}
	return unsure
}

func together(all []found, tolerance time.Duration) error {
	var unsure error
	for i, a := range all {
		for j, b := range all {
			if i == j || b.last.Sub(a.first) <= tolerance {
				continue
			}
			f := &Failure{Err: ErrCannotTell, Wanted: fmt.Sprintf("%v and %v within %v", a.happening, b.happening, tolerance),
				Had: fmt.Sprintf("%v and %v", a, b)}
			if b.first.Sub(a.last) > tolerance {
				f.Err = ErrApart
				return f
			}
			if unsure == nil {
				unsure = f
			}
		}
	}
	return unsure
}

// mark notes where the list of events stands before a step that a later one names.
func (r *run) mark(ctx context.Context, step string) error {
	if _, ok := r.since[step]; !ok {
		return nil
	}
	_, last, _, err := r.events(ctx, r.last)
	r.since[step], r.last = last, last
	return err
}

// page is how many events parliament is asked for at once.
const page = 1000

// events is every event after a number, the number to read on from, and whether none between was lost.
func (r *run) events(ctx context.Context, after uint64) (all []events.Event, next uint64, whole bool, err error) {
	for next, whole = after, true; ; {
		var w struct {
			Changes []events.Event `json:"changes"`
			Seq     *uint64        `json:"seq"`
			Whole   *bool          `json:"whole"`
		}
		query := url.Values{"after": {strconv.FormatUint(next, 10)}, "max": {strconv.Itoa(page)}}
		if err := r.api.get(ctx, "changes", query, &w); err != nil {
			return nil, 0, false, err
		}
		if w.Seq == nil || w.Whole == nil || len(w.Changes) > 0 && *w.Seq <= next {
			return nil, 0, false, noAnswerTo("changes")
		}
		all = append(all, w.Changes...)
		next, whole = *w.Seq, whole && *w.Whole
		if len(w.Changes) < page {
			return all, next, whole, nil
		}
	}
}
