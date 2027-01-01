// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// keepAgain is how long after it failed Keep's save is tried again, in the base clock's time.
const keepAgain = time.Second

// What saves add to the lead: twice the longest of the last few, as an act waits for the one under way and then for its own. It
// is of the base clock.
const (
	lastSaves = 8
	maxSaving = time.Second
)

// Kept is what the next keeper of a site goes on from.
type Kept struct {
	Facts   facts.Saved         `json:"facts"` // each node that was read is gone in it, as for that keeper until it was read
	Waiting []Waiting           `json:"waiting"`
	Runs    map[string]string   `json:"runs"`    // by enclosure, the seed of the last run that was read
	NewRuns []string            `json:"newRuns"` // the enclosures of State's NewRun
	Failed  map[string][]string `json:"failed"`  // State's, by enclosure
	Doubts  []string            `json:"doubts"`  // the log's, as Before
	Before  []string            `json:"before"`
	Half    bool                `json:"half"`
	Ended   bool                `json:"ended"` // the keeper ended in order, and knows what the nodes made of each act

	Counted map[string]map[string]uint64 `json:"counted"` // Keeper's

	// Found is Timing's, of the attached nodes. It is for the next Timing, and Resume passes over it.
	Found map[string]timing.Found `json:"found"`
}

// Keep has save called now, and with all that changes from now on. An act is saved before a node is told of it, and before it is
// answered.
func (k *Keeper) Keep(save func(Kept) error) {
	k.mu.Lock()
	k.save = save
	k.mu.Unlock()
	k.store(false)
}

// Store saves what the keeper holds though nothing of it has changed: what save puts beside it has.
func (k *Keeper) Store() {
	k.mu.Lock()
	k.beside++
	k.mu.Unlock()
	if !k.store(false) {
		poke(k.dirt) // so that it is tried again
	}
}

// End saves what the keeper holds as that of one that ended in order. It is for after Run and the last Act.
func (k *Keeper) End() { k.store(true) }

// store says whether what the keeper holds is saved, where it is to be.
func (k *Keeper) store(ended bool) bool {
	k.storing <- struct{}{}
	defer func() { <-k.storing }()
	k.mu.Lock()
	save := k.save
	if save == nil {
		k.mu.Unlock()
		return true
	}
	is := k.kept()
	is.Ended = ended && !k.cutShort
	beside := k.beside
	k.mu.Unlock()
	if beside == k.storedBeside && reflect.DeepEqual(is, k.stored) {
		return true
	}
	began := k.base.Now()
	err := save(is)
	took := k.base.Now().Sub(began)
	k.stored, k.storedBeside = is, beside
	if err != nil {
		k.stored = Kept{}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.unkept = err != nil
	k.saves = append(k.saves[max(0, len(k.saves)+1-lastSaves):], took)
	return !k.unkept
}

// kept requires k.mu.
func (k *Keeper) kept() Kept {
	s := Kept{Facts: k.model.Save(), Waiting: k.waiting.all(), Runs: maps.Clone(k.troubles.runs),
		NewRuns: slices.Sorted(maps.Keys(k.troubles.newRuns)), Half: k.half != nil || k.parting,
		Failed: map[string][]string{}, Counted: map[string]map[string]uint64{}, Found: k.timing.Found()}
	maps.DeleteFunc(s.Found, func(name string, _ timing.Found) bool { return k.site.Enclosures[name].Attach == "" })
	for name, all := range k.troubles.failures {
		s.Failed[name] = slices.Sorted(maps.Keys(all))
	}
	for name, all := range k.troubles.counted {
		s.Counted[name] = maps.Clone(all)
	}
	for name, n := range k.nodes {
		if n.known && !n.lost {
			if n.held == nil {
				n.held = maps.Clone(n.modelled)
				// It changes with each read, and is not known of one that is gone.
				delete(n.held, k.site.Kinds[k.site.Enclosures[name].Kind].Load)
			}
			s.Facts.Gone[name] = n.held
		}
	}
	for name, r := range k.above.machines() {
		if r.reads != nil && !r.gone {
			held := maps.Clone(r.reads)
			delete(held, k.site.Kinds[k.site.Enclosures[name].Kind].Load)
			s.Facts.Gone[name] = held
		}
	}
	s.Doubts, s.Before = k.log.Doubts()
	return s
}

// storeChanges saves what no act changed, until ctx ends.
func (k *Keeper) storeChanges(ctx context.Context) {
	for ctx.Err() == nil {
		var again time.Duration
		if !k.store(false) {
			again = keepAgain
		}
		k.sleep(ctx, again, k.dirt)
	}
}

// Resume makes a keeper without nodes go on from what an earlier one of the site kept, before Run. Its instants were of another
// site time, so the acts that waited are dropped, but for the end of a move: that comes as if the plug had just been taken. The
// errors are those of a model's Restore.
func (k *Keeper) Resume(s Kept) error {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	changes, err := k.model.Restore(s.Facts, nil)
	if err != nil {
		return err
	}
	k.log.Resume(now, s.Doubts, s.Before)
	maps.Copy(k.troubles.runs, s.Runs)
	for _, name := range s.NewRuns {
		k.troubles.newRuns[name] = k.log.Last()
	}
	for name, all := range s.Failed {
		for _, what := range all {
			k.mark(name, what, k.log.Last())
		}
	}
	for name, all := range s.Counted {
		k.troubles.counted[name] = maps.Clone(all)
	}
	k.settle(changes, instant{at: now}, 0)
	if !s.Ended {
		k.log.Append(events.Event{At: now, Kind: events.CutShort})
	}
	if s.Half {
		k.log.Append(events.Event{At: now, Kind: events.HalfRestored})
	}
	for _, w := range s.Waiting {
		if w.Act.Plugged != nil {
			k.wait(Waiting{At: now.Add(moveTime), Act: w.Act})
			continue
		}
		e, _ := w.Entry()
		text, err := json.Marshal(e)
		if err != nil {
			return err
		}
		k.log.Append(events.Event{At: now, Kind: events.Dropped, Value: string(text)})
	}
	return nil
}

// Accept takes the site as it is: no doubt of that holds any more which no event after number since raised, as of a new run.
func (k *Keeper) Accept(since uint64) {
	now := k.timing.Now()
	defer k.store(false)
	k.mu.Lock()
	defer k.mu.Unlock()
	k.log.Accept(now, since)
	k.accepted(since)
	k.above.accept(since)
	poke(k.dirt) // so that it is tried again where this save fails
}

// accepted requires k.mu.
func (k *Keeper) accepted(since uint64) {
	k.forget(since)
	for name, n := range k.nodes {
		k.below.changed(name)
		poke(n.wake) // what it told before may be to tell again
	}
}

// forget forgets the new runs and what went wrong in nodes that no event after number since told of. It requires k.mu.
func (k *Keeper) forget(since uint64) {
	told := func(_ string, seq uint64) bool { return seq <= since }
	maps.DeleteFunc(k.troubles.newRuns, told)
	for name, all := range k.troubles.failures {
		if maps.DeleteFunc(all, told); len(all) == 0 {
			delete(k.troubles.failures, name)
		}
	}
}
