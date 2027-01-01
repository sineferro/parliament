// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/timing"
)

const (
	keptLearnt = 100_000              // how many of Learnt a part keeps for a site that does not ask
	mostSaid   = 5000                 // how many of them, and of events, are in one Report
	gathering  = 5 * time.Millisecond // how long a Report waits for more to happen, by the base clock
)

// below is what the keeper of a part has for the site above it. Keeper.mu guards it. The methods of a nil one do nothing.
type below struct {
	follow  func(timing.Line, bool) func(context.Context) // Timing's
	learnt  *eventlog.Log[Learnt]
	wake    chan struct{}
	stale   map[string]bool // the enclosures whose Machine may be another
	shown   map[string]shown
	changes uint64          // counts those that were
	last    uint64          // the number of the last Word
	site    string          // the run of the site that said it
	said    bool            // there was a Report
	up      bool            // Mark's
	open    map[uint64]bool // those whose nodes are yet to be told
}

// shown is a Machine and the number of its last change.
type shown struct {
	Machine
	number uint64
}

// Below makes the keeper that of a part of a site, which learns its facts by Told, and how its time goes, which it has follow
// see to. It is for before Run.
func (k *Keeper) Below(follow func(l timing.Line, anew bool) (nodes func(context.Context))) {
	k.below = &below{follow: follow, learnt: eventlog.New(keptLearnt, func(*Learnt, uint64) {}), wake: make(chan struct{}, 1),
		stale: map[string]bool{}, shown: map[string]shown{}, open: map[uint64]bool{}}
	for name := range k.site.Enclosures {
		k.below.stale[name] = true
	}
}

// Up says that every node of a part was read as it began, or did not answer.
func (k *Keeper) Up() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.below.up = true
	poke(k.below.wake)
}

// changed is for an enclosure whose Machine may be another.
func (b *below) changed(enclosure string) {
	if b != nil {
		b.stale[enclosure] = true
		poke(b.wake)
	}
}

// journal requires k.mu.
func (k *Keeper) journal(l Learnt, when instant) {
	if k.below != nil {
		l.After, l.At, l.Within = k.log.Last(), when.at, duration.Of(when.within)
		k.below.learnt.Append(l)
		k.below.changed(l.Enclosure)
	}
}

// Told has a part go by a Word. It waits for no node: a Report says when all were told. Its errors are those of facts, and then
// nothing changed.
func (k *Keeper) Told(w Word) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.over {
		return ErrEnded
	}
	if w.Line != nil {
		k.gate.newest = time.Time{} // as after SetScale
		another := w.Anew != nil && w.Anew.Site != k.below.site
		if another {
			k.below.site = w.Anew.Site
		}
		k.turns = append(k.turns, k.below.follow(*w.Line, another))
		poke(k.stir)
	}
	if w.At.IsZero() {
		w.At = k.timing.Now()
	}
	at := k.gate.next(w.At)
	k.settleReadings()
	for _, said := range w.Facts {
		changes, err := k.model.Tell(said.Facts)
		if err != nil {
			return err
		}
		k.settle(changes, instant{at: at}, said.By)
	}
	if w.Accept > 0 {
		k.log.Accept(k.timing.Now(), w.Accept)
		k.accepted(w.Accept)
	}
	if w.Anew != nil {
		k.inputs = w.Inputs
		for name, seed := range w.Anew.Runs {
			if k.troubles.runs[name] == "" {
				k.troubles.runs[name] = seed
			}
		}
	} else if len(w.Inputs) > 0 {
		all := map[string][]Input{} // as there may be none yet
		maps.Copy(all, k.inputs)
		maps.Copy(all, w.Inputs)
		k.inputs = all
	}
	k.below.last = w.Number
	poke(k.moved)
	if len(w.Facts) > 0 {
		k.below.open[w.Number] = true
		k.gate.acts++
		k.changed = append(k.changed, changed{at: at, all: k.due(at), word: w.Number})
		poke(k.stir)
	}
	poke(k.below.wake)
	return nil
}

// wordOver is for a Word of which the nodes were told.
func (k *Keeper) wordOver(number uint64) {
	if number == 0 {
		return
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.below.open, number)
	poke(k.below.wake)
}

// Say gives what is new in a part since a mark and, if nothing is, waits for that until ctx ends. told is the Told of the last
// Report. One asks at a time.
func (k *Keeper) Say(ctx context.Context, since Mark, told uint64) Report {
	for {
		r, is := k.report(since)
		if is || r.Told != told || ctx.Err() != nil {
			return r
		}
		k.awaitNews(ctx, r.Next.Events)
		k.sleep(ctx, gathering, nil)
	}
}

// awaitNews waits until something happened that a Report may have.
func (k *Keeper) awaitNews(ctx context.Context, event uint64) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	told := make(chan struct{})
	go func() {
		defer close(told)
		k.log.Follow(ctx, event, 1) // what timing tells comes by no other way
	}()
	select {
	case <-k.below.wake:
	case <-told:
	case <-ctx.Done():
	}
	cancel()
	<-told
}

func (k *Keeper) report(since Mark) (r Report, is bool) {
	now := k.base.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	b := k.below
	if run := b.learnt.Run(); since.Run != run {
		since = Mark{Run: run}
	}
	learnt, all := b.learnt.After(since.Learnt, mostSaid), k.log.After(since.Events, mostSaid)
	r = Report{Next: Mark{Run: since.Run, Events: all.Next, Learnt: learnt.Next}, Events: all.Events, Learnt: learnt.Events}
	r.Whole = !all.Whole || !learnt.Whole || since.Machines == 0 && b.said // for another run of the site
	b.said = true
	if r.Whole {
		since.Machines = 0
		r.Next.Events, r.Next.Learnt = k.log.Last(), b.learnt.Last()
		r.Events, r.Learnt = nil, k.allLearnt()
	} else if all.Next < k.log.Last() {
		// Nothing goes before the events that it came after.
		n, _ := slices.BinarySearchFunc(r.Learnt, all.Next+1, func(l Learnt, seq uint64) int { return compare(l.After, seq) })
		for range r.Learnt[n:] {
			r.Next.Learnt--
		}
		r.Learnt = r.Learnt[:n]
	}
	r.More = r.Next.Events < k.log.Last() || r.Next.Learnt < b.learnt.Last()
	r.Events = slices.DeleteFunc(r.Events, func(e events.Event) bool { return ofThePart[e.Kind] })
	k.show(now)
	r.Machines = map[string]Machine{}
	for name, m := range b.shown {
		if m.number > since.Machines {
			r.Machines[name] = m.Machine
		}
	}
	r.Next.Machines = b.changes
	r.Told, r.Next.Up = b.last, b.up
	for number := range b.open {
		r.Told = min(r.Told, number-1)
	}
	if scale := k.timing.Scale(); scale > 0 {
		r.Lead = duration.Of(time.Duration(float64(k.lead()) / scale))
	}
	return r, b.up && !since.Up || r.Whole || len(r.Events) > 0 || len(r.Learnt) > 0 || len(r.Machines) > 0
}

func compare(a, b uint64) int {
	if a < b {
		return -1
	}
	return 1
}

// ofThePart is the kinds of events that a part has for itself. The site tells its own of the same.
var ofThePart = map[string]bool{events.Fact: true, events.Restored: true, events.Resumed: true, events.Accepted: true}

// allLearnt is how each enclosure is that was read or is gone. It requires k.mu.
func (k *Keeper) allLearnt() (all []Learnt) {
	now := k.timing.Now()
	for _, name := range slices.Sorted(maps.Keys(k.site.Enclosures)) {
		n := k.nodes[name]
		switch {
		case n != nil && n.known:
			all = append(all, Learnt{Enclosure: name, Reads: n.modelled, At: now})
			if n.lost {
				all = append(all, Learnt{Enclosure: name, Gone: true, At: now})
			} else if !k.model.Outdated(name) {
				all = append(all, Learnt{Enclosure: name, Confirmed: true, At: now})
			}
		case n == nil || n.lost:
			all = append(all, Learnt{Enclosure: name, Gone: true, At: now})
		}
	}
	return all
}

// show brings what is shown of each enclosure that may have changed up to now, which is the base clock's. It requires k.mu.
func (k *Keeper) show(now time.Time) {
	b := k.below
	for name := range b.stale {
		is := shown{Machine: Machine{Is: k.enclosure(name, now)}}
		is.Is.LastRead = time.Time{}
		if n := k.nodes[name]; n != nil {
			is.Hardware = n.hardware
			if keys := k.edges[name]; keys != nil && n.is() == Joined {
				is.Edge = n.readingOf(keys)
			}
		}
		// What differs is long so after a while in which nothing happens.
		if !slices.ContainsFunc(is.Is.Differs, func(d Difference) bool { return !d.Long && !d.Refused }) {
			delete(b.stale, name)
		}
		if was, known := b.shown[name]; !known || !reflect.DeepEqual(was.Machine, is.Machine) {
			b.changes++
			is.number = b.changes
			b.shown[name] = is
		}
	}
}
