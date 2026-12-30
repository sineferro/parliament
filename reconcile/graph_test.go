// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// One graph is for all who ask until a fact changes, with the number of the newest event, whatever that is of.
func TestGraphIsOneUntilAFactChanges(t *testing.T) {
	s := &site.Site{Kinds: map[string]site.Kind{"shelf": {Delivers: site.States{{"output": "on"}}}},
		Buses:      map[string]site.Bus{"bar": {From: []string{"shelf"}, Need: 1}},
		Enclosures: map[string]site.Enclosure{"shelf": {Kind: "shelf"}}}
	log, m := events.New(10), facts.New(s)
	k := New(s, m, timing.New(clock.Real(), time.Time{}, 1, func(events.Event) {}), log, clock.Real(), Pace{})
	first, before := k.Graph()
	log.Append(events.Event{Kind: events.Change})
	if again, seq := k.Graph(); again != first || before != 0 || seq != 1 {
		t.Errorf("after an event that is of no fact the graph is another: %v, at %d", again != first, seq)
	}
	// A reading by which it no longer delivers, which Run has not looked at yet.
	if _, err := m.Read("shelf", facts.Reading{"output": "off"}); err != nil {
		t.Fatal(err)
	}
	k.news["shelf"] = instant{}
	if now, seq := k.Graph(); now.Buses["bar"].Up || seq != 2 || !first.Buses["bar"].Up {
		t.Errorf("the bus is up: %v at %d, and before that %v", now.Buses["bar"].Up, seq, first.Buses["bar"].Up)
	}
}
