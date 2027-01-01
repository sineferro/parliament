// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// Saved is what a keeper holds that its nodes do not, at an instant that no act is for.
type Saved struct {
	Facts   facts.Saved `json:"facts"`
	Waiting []Left      `json:"waiting"` // in the order in which they will be done
	// By enclosure, the keys that its node will not be told again: those that it refused, and until they next change those that
	// it said it did and did not.
	Refused map[string][]string `json:"refused"`
	Stuck   map[string][]string `json:"stuck"`
}

// Left is a Waiting, and the site time until it is due.
type Left struct {
	ID  int               `json:"id"`
	In  duration.Duration `json:"in"`
	Act facts.Act         `json:"act,omitzero"`

	Operator *Operator `json:"operator,omitempty"`
	Network  *FaultAct `json:"network,omitempty"`
}

// ErrHalf is an act on a site of which a restore did not reach every node.
var ErrHalf = errors.New("reconcile: the site is half restored")

// Shot is what Snapshot gives: what the keeper held at an instant, the nodes that it then had, by enclosure, and what became of
// the act on each. Seq is the number of the last event by then, and one after that is in it too if it is of At or before. Not is
// the state of each node that did not answer. Where there is one, nothing else is there.
type Shot struct {
	At      time.Time
	Seq     uint64
	Saved   Saved
	Nodes   map[string]nodeapi.Node
	Results []timing.Result
	Not     map[string]string
}

// after is how much later than a snapshot the next act on the facts is.
const after = time.Millisecond

// saving is how long of the base clock the site's acts wait for what its networks and its plant give for a snapshot, at most.
const saving = 5 * time.Second

// Snapshot has every node take its snapshot, which act does, at one instant that no other act of the keeper's is for. The site
// goes on meanwhile. The nodes are told of it earlier than of an act, by more of the base clock, or by less where an act that
// waits would come before the instant. beside is called at that instant too, between the acts on networks that were asked for
// before this and those after it. No act goes on meanwhile, so its context ends after saving, and it is not called at all where
// those before it take as long. Neither it nor a part of the site is waited for longer than within. The error is ctx's.
func (k *Keeper) Snapshot(ctx context.Context, act nodeapi.Act, more, within time.Duration, beside func(context.Context),
) (Shot, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	var at time.Time
	if err := k.await(ctx, func() (is bool) { at, is = k.free(more); return is }); err != nil {
		return Shot{}, err
	}
	shot := Shot{At: at, Seq: k.log.Last(), Saved: k.saved(at)}
	if shot.Nodes, shot.Not = k.joinedNodes(); len(shot.Not) > 0 {
		return Shot{Not: shot.Not}, nil
	}
	others := Shot{At: at, Saved: shot.Saved} // of which the maps are the same
	k.gate.newest = at.Add(after)
	k.gate.acts++
	turn := k.lineUpAll()
	k.mu.Unlock()
	within = min(saving, within) + max(more, 0)
	var wg sync.WaitGroup
	wg.Go(func() {
		defer turn.end()
		ctx, cancel := clock.WithTimeout(ctx, k.base, within)
		defer cancel()
		if turn.wait(ctx) == nil && k.timing.Until(ctx, at) == nil { // in a pause it is now
			beside(ctx)
		}
	})
	wg.Go(func() { k.shoot(ctx, act, within, &others) })
	shot.Results = k.shootOwn(ctx, at, act, shot.Nodes, wg.Wait)
	shot.Results = append(shot.Results, others.Results...)
	k.mu.Lock()
	return shot, ctx.Err()
}

// shootOwn has those of nodes that are in no part do an act, which the gate counts until they have and wait is over.
func (k *Keeper) shootOwn(ctx context.Context, at time.Time, act nodeapi.Act, nodes map[string]nodeapi.Node, wait func(),
) []timing.Result {
	under := k.begin(nodes, Operator{Act: act.Name})
	acts := map[string][]nodeapi.Act{}
	for name := range under {
		acts[name] = []nodeapi.Act{act}
	}
	results := k.timing.Together(ctx, at, acts)
	wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.actOver()
	k.endActs(under, results)
	return results
}

// free is the next instant for a snapshot, and whether every act of before that is on its way. While the site stands all acts are
// of one instant, so those that are on their way have to be over. It requires k.mu.
func (k *Keeper) free(more time.Duration) (at time.Time, is bool) {
	soonest := k.timing.Now().Add(k.lead())
	at = soonest.Add(time.Duration(float64(more) * k.timing.Scale()))
	if first, waits := k.waiting.first(); waits && !first.After(at) {
		if at = first.Add(-after); at.Before(soonest) {
			at = soonest
		}
	}
	stands := k.timing.Scale() == 0
	if !stands && !at.After(k.gate.newest) {
		at = k.gate.newest.Add(after)
	}
	return at, !k.gate.shut() && (!stands || k.gate.acts == 0) && !k.waiting.due(at)
}

// saved requires k.mu.
func (k *Keeper) saved(at time.Time) Saved {
	s := Saved{Facts: k.model.Save(), Waiting: []Left{}, Refused: map[string][]string{}, Stuck: map[string][]string{}}
	for _, w := range k.waiting.acts {
		s.Waiting = append(s.Waiting, Left{w.ID, duration.Of(w.At.Sub(at)), w.Act, w.Operator, w.Network})
	}
	for name, n := range k.nodes {
		if keys := n.errandsOf(func(e *errand) bool { return e.reply == saidNo }); len(keys) > 0 {
			s.Refused[name] = keys
		}
		if keys := n.errandsOf(func(e *errand) bool { return e.reply == stuck }); len(keys) > 0 {
			s.Stuck[name] = keys
		}
	}
	return s
}

// Restored is a node that has been given its snapshot, as it was read after that.
type Restored struct {
	Seed    string
	Machine nodeapi.Machine
}

// Restore makes the keeper what it was as s was saved, over nodes that are what they were then, and ends a Hold. So nothing is
// due to them but what had yet to follow then, and what was asked for since is forgotten. An enclosure that is not in nodes has
// none from then on. The keeper tells of the restore, as the log's Restore does, then of each node that this ended, and then of
// all that changed by it. Where the node of an enclosure is another run by now, it gives the name of that and changes nothing.
func (k *Keeper) Restore(s Saved, doubts []string, since uint64, nodes map[string]Restored) (changed string) {
	now, base := k.timing.Now(), k.base.Now()
	defer k.store(false)
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, name := range slices.Sorted(maps.Keys(nodes)) {
		if r := k.above.of(name); r != nil {
			if r.Is.Seed != nodes[name].Seed {
				return name
			}
			continue
		}
		// One that joined meanwhile has no seed yet. Another life of the same run may be of the restore itself.
		if n := k.nodes[name]; n == nil || n.seed != nodes[name].Seed {
			return name
		}
	}
	k.log.Restore(now, doubts, since)
	k.forget(since)
	for _, name := range slices.Sorted(maps.Keys(k.nodes)) {
		if _, stays := nodes[name]; stays {
			continue
		}
		n := k.nodes[name]
		n.end()
		k.timing.Leave(name) // or the next change of scale would miss it
		delete(k.nodes, name)
		k.log.Append(events.Event{At: now, Kind: events.Lost, Enclosure: name,
			Source: events.Source{Incarnation: n.incarnation}, Value: Exited})
	}
	readings := k.above.restored(nodes, k.keys)
	for _, name := range slices.Sorted(maps.Keys(nodes)) {
		if k.nodes[name] == nil {
			continue
		}
		n, m := k.nodes[name], nodes[name].Machine
		n.life = m.Life
		n.hardware++
		source := events.Source{Incarnation: n.incarnation, Life: n.life, Seq: m.Seq}
		for _, c := range differences(n, m) {
			n.set(c)
			if n.silent[c.Key] {
				continue
			}
			k.log.Append(events.Event{At: now, Kind: events.Change, Enclosure: name, Source: source, Key: c.Key,
				Value: n.textOf(c.Key)})
		}
		n.seq, n.last, n.lastRead, n.lost, n.tries, n.answeredAt, n.mark = m.Seq, time.Time{}, now, false, 0, base, ""
		n.refused = 0
		n.unlisted = true
		n.failure, n.contested = nil, false
		n.modelled, n.held = n.readingOf(k.keys[name]), nil
		readings[name] = n.modelled
		k.powerAt[name] = instant{at: now}
	}
	k.recard()
	changes, _ := k.model.Restore(s.Facts, readings) // what is saved is of this site
	k.settle(changes, instant{at: now}, 0)
	k.recable()
	k.unsent = false
	for name, n := range k.nodes {
		n.calm = 0
		clear(n.errands) // none is on its way, as the keeper is held
		clear(n.alone)
		n.forgetFeeds()
		for _, key := range s.Refused[name] {
			n.alone[key], k.refusers[n] = true, true
			n.errand(key).refused()
		}
		for _, key := range s.Stuck[name] {
			n.errand(key).reply = stuck
		}
		for key, t := range k.wants[name] {
			if e := n.errand(key); !n.holds(key, t) && e.reply == untold {
				e.due, k.unsent = dueTogether, true
			}
		}
	}
	var waiting []Waiting
	for _, l := range s.Waiting {
		waiting = append(waiting, Waiting{l.ID, now.Add(l.In.Duration), l.Act, l.Operator, l.Network})
		k.lastID = max(k.lastID, l.ID)
	}
	k.waiting.set(waiting)
	k.gate.newest = time.Time{}
	k.half, k.parting = nil, false
	k.inputs = nil // the plant gives what comes of the restored machines
	k.turn++
	k.goOn()
	return ""
}
