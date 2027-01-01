// SPDX-License-Identifier: BSD-3-Clause

package events

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/api/validity"
)

// Log is the list: events numbered from 1 as they arrive, of which it keeps the newest. It is safe for concurrent use.
type Log struct {
	*eventlog.Log[Event]

	mu     sync.Mutex
	doubts validity.Reasons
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

	NetworkFailed:  "network-failed",
	NetworkUnknown: "network-unknown",
	PlantUnknown:   "plant-unknown",
	PartUnknown:    "part-unknown",
	PartClock:      "part-clock",
}

// ofState is the doubts of what the site is, and not of how a run of it went. They outlive the run, and an operator can accept
// them.
var ofState = []string{doubted[CutShort], doubted[HalfRestored], doubted[Dropped], doubted[NewRun],
	doubted[NodeFailed], doubted[NetworkFailed], doubted[NetworkUnknown], doubted[PlantUnknown], doubted[PartUnknown],
	doubted[PartClock]}

// IsDoubt says whether a word is one that Doubts may give.
func IsDoubt(word string) bool { return slices.Contains(slices.Collect(maps.Values(doubted)), word) }

// New returns an empty Log that keeps the newest keep events, 1 or more.
func New(keep int) *Log {
	return &Log{Log: eventlog.New(keep, func(e *Event, seq uint64) { e.Seq = seq }), raised: func() {}}
}

// OnDoubt has f called at each event of a kind that raises a doubt, and not for those that Restore and Resume bring with them,
// whose caller has them. It is for before the first event, and f may not use the log.
func (l *Log) OnDoubt(f func()) { l.raised = f }

// Append adds events, whose numbers follow one another, and gives the last of these. Their Seq is ignored, and
// Within told as Measured does.
func (l *Log) Append(evs ...Event) uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.append(evs...)
}

// Restore adds that the site became a snapshot, whose doubts are the run's from then on, in place of its own. Of those it keeps
// the ones that an event after number since raised, which is where the restore began.
func (l *Log) Restore(at time.Time, doubts []string, since uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.doubts.EndAll(since)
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
			l.doubts.AddEnded(word)
		}
	}
	l.doubts.AddEnded(before...)
	l.begin(at, Resumed, on)
}

// Accept ends the doubts of what the site is that no event after number since raised, and adds that where there are any.
func (l *Log) Accept(at time.Time, since uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ended := l.doubts.End(since, ofState...); len(ended) > 0 {
		l.append(Event{At: at, Kind: Accepted, Value: strings.Join(ended, " ")})
	}
}

// begin requires l.mu.
func (l *Log) begin(at time.Time, kind string, doubts []string) {
	seq := l.append(Event{At: at, Kind: kind, Value: strings.Join(doubts, " ")})
	l.doubts.Raise(seq, doubts...)
}

// append requires l.mu.
func (l *Log) append(evs ...Event) (last uint64) {
	evs = slices.Clone(evs)
	for i := range evs {
		evs[i].Within = Measured(evs[i].Within.Duration)
	}
	last = l.Log.Append(evs...)
	seq := last - uint64(len(evs))
	for _, e := range evs {
		seq++
		if word := doubted[e.Kind]; word != "" {
			l.doubts.Raise(seq, word)
			l.raised()
		}
	}
	return last
}

// Doubts is the words for why the run is not to be trusted again, by every event so far, kept or not, and before
// those that a Restore replaced. Both are sorted.
func (l *Log) Doubts() (now, before []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.doubts.Now(), l.doubts.Ended()
}
