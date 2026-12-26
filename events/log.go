// SPDX-License-Identifier: BSD-3-Clause

package events

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/parliament/duration"
)

// Log is the list: events numbered from 1 as they arrive, of which it keeps the newest. It is safe for concurrent use.
type Log struct {
	mu     sync.Mutex
	keep   int
	kept   []Event // number n at (n-1) % keep, so that a full log moves and allocates nothing
	last   uint64
	gained chan struct{} // closed and replaced by each Append

	doubts map[string]uint64 // the number of the last event that raised each
	before map[string]bool
	raised func()
}

// doubted is the kinds of an Event after which a run is not to be trusted again, and the word for each.
var doubted = map[string]string{
	ForeignScale: "foreign-scale",
	Contested:    "contested",
	Late:         "late",
	Missed:       "missed",
	Refused:      "refused",
	CutShort:     "cut-short",
	HalfRestored: "half-restored",
	Dropped:      "dropped",
	NewRun:       "new-run",
	NodeFailed:   "node-failed",

	NetworkFailed: "network-failed",
}

// ofState is the doubts of what the site is, and not of how a run of it went. They outlive the run, and an operator can accept
// them.
var ofState = []string{doubted[CutShort], doubted[HalfRestored], doubted[Dropped], doubted[NewRun],
	doubted[NodeFailed], doubted[NetworkFailed]}

// IsDoubt says whether a word is one that Doubts may give.
func IsDoubt(word string) bool { return slices.Contains(slices.Collect(maps.Values(doubted)), word) }

// New returns an empty Log that keeps the newest keep events, 1 or more.
func New(keep int) *Log {
	return &Log{keep: keep, gained: make(chan struct{}), doubts: map[string]uint64{}, before: map[string]bool{},
		raised: func() {}}
}

// OnDoubt has f called at each event of a kind that raises a doubt, and not for those that Restore and Resume bring with them,
// whose caller has them. It is for before the first event, and f may not use the log.
func (l *Log) OnDoubt(f func()) { l.raised = f }

// Append adds events, whose numbers follow one another, and gives the last of these. Their Seq is ignored, and
// Within told as duration.Measured does.
func (l *Log) Append(evs ...Event) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.append(evs...)
	return l.last
}

// Restore adds that the site became a snapshot, whose doubts are the run's from then on, in place of its own. Of those it keeps
// the ones that an event after number since raised, which is where the restore began.
func (l *Log) Restore(at time.Time, doubts []string, since uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.end(since, slices.Collect(maps.Keys(l.doubts)))
	l.begin(at, Restored, doubts)
}

// Resume adds that the site goes on from an earlier run. The doubts of what the site is are this run's too, and all others are of
// before.
func (l *Log) Resume(at time.Time, doubts, before []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var on []string
	for _, word := range doubts {
		if slices.Contains(ofState, word) {
			on = append(on, word)
		} else {
			l.before[word] = true
		}
	}
	for _, word := range before {
		l.before[word] = true
	}
	l.begin(at, Resumed, on)
}

// Accept ends the doubts of what the site is that no event after number since raised, and adds that where there are any.
func (l *Log) Accept(at time.Time, since uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ended := l.end(since, ofState); len(ended) > 0 {
		l.append(Event{At: at, Kind: Accepted, Value: strings.Join(ended, " ")})
	}
}

// end requires l.mu, and gives those of words that it ended, sorted.
func (l *Log) end(since uint64, words []string) (ended []string) {
	for _, word := range slices.Sorted(slices.Values(words)) {
		if seq, is := l.doubts[word]; is && seq <= since {
			delete(l.doubts, word)
			l.before[word] = true
			ended = append(ended, word)
		}
	}
	return ended
}

// begin requires l.mu.
func (l *Log) begin(at time.Time, kind string, doubts []string) {
	for _, word := range doubts {
		l.doubts[word] = l.last + 1
	}
	l.append(Event{At: at, Kind: kind, Value: strings.Join(doubts, " ")})
}

// Last is the number of the newest event, 0 for none.
func (l *Log) Last() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last
}

// append requires l.mu.
func (l *Log) append(evs ...Event) {
	for _, e := range evs {
		l.last++
		if word := doubted[e.Kind]; word != "" {
			l.doubts[word] = l.last
			l.raised()
		}
		e.Seq, e.Within = l.last, duration.Measured(time.Duration(e.Within))
		if len(l.kept) < l.keep {
			l.kept = append(l.kept, e)
		} else if l.keep > 0 {
			l.kept[(l.last-1)%uint64(l.keep)] = e
		}
	}
	close(l.gained)
	l.gained = make(chan struct{})
}

// Doubts is the words for why the run is not to be trusted again, by every event so far, kept or not, and before
// those that a Restore replaced. Both are sorted.
func (l *Log) Doubts() (now, before []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Sorted(maps.Keys(l.doubts)), slices.Sorted(maps.Keys(l.before))
}

// After is the events after number seq, in order, at most limit of them, and next, the number to read on from. whole is
// false where events after seq were dropped, or seq is past the last.
func (l *Log) After(seq uint64, limit int) (evs []Event, next uint64, whole bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	dropped := l.last - uint64(len(l.kept))
	from := min(max(seq, dropped), l.last)
	for next = from; next < l.last && len(evs) < limit; next++ {
		evs = append(evs, l.kept[next%uint64(len(l.kept))])
	}
	return evs, next, seq >= dropped && seq <= l.last
}

// Wait returns once there is an event after number seq, or with the context's error.
func (l *Log) Wait(ctx context.Context, seq uint64) error {
	for {
		l.mu.Lock()
		last, gained := l.last, l.gained
		l.mu.Unlock()
		if last > seq {
			return nil
		}
		select {
		case <-gained:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
