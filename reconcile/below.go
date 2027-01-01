// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/timing"
)

const (
	keptLearnt = 20_000               // how many of Learnt a part keeps for a site that does not ask
	mostSaid   = 5000                 // how many of them, and of events, are in one Report
	gathering  = 5 * time.Millisecond // how long a Report waits for more to happen, by the base clock
)

// below is what the keeper of a part has for the site above it. Keeper.mu guards it. The methods of a nil one do nothing.
type below struct {
	follow  func(timing.Line, bool) func(context.Context) // Timing's
	learnt  learning
	cut     string // Anew's
	wake    chan struct{}
	stale   map[string]bool // the enclosures whose Machine may be another
	shown   map[string]shown
	changes uint64         // counts those that were
	over    uint64         // the number of the last Hold that is
	restore uint64         // Mark's
	last    uint64         // the number of the last Word
	site    string         // the run of the site that said it
	said    bool           // there was a Report
	up      bool           // Mark's
	open    map[uint64]int // how many of its acts and lines the nodes are yet to be told of
}

// learning is the Learnt that the site did not say it has, up to most of them, numbered from 1. What it has it never asks for
// again, and they are large.
type learning struct {
	most int
	all  []Learnt
	last uint64
}

func (l *learning) add(one Learnt) {
	l.last++
	if l.all = append(l.all, one); len(l.all) > l.most {
		l.drop(1)
	}
}

func (l *learning) drop(n int) {
	clear(l.all[:n])
	if l.all = l.all[n:]; len(l.all) == 0 {
		l.all = nil
	}
}

// before is how many of all a site has that heard up to a number, and whether the next ones are all there.
func (l *learning) before(number uint64) (n int, whole bool) {
	first := l.last - uint64(len(l.all))
	if number < first {
		return 0, false
	}
	return int(min(number, l.last) - first), true //nolint:gosec // it is no more than are kept
}

// shown is a Machine and the number of its last change.
type shown struct {
	Machine
	number uint64
}

// Below makes the keeper that of a part of a site, which learns its facts by Told, and how its time goes, which it has follow
// see to. It is for before Run.
func (k *Keeper) Below(follow func(l timing.Line, anew bool) (nodes func(context.Context))) {
	k.below = &below{follow: follow, learnt: learning{most: keptLearnt}, cut: k.site.Digest(), wake: make(chan struct{}, 1),
		stale: map[string]bool{}, shown: map[string]shown{}, open: map[uint64]int{}}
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
		k.below.learnt.add(l)
		k.below.changed(l.Enclosure)
	}
}

// ErrOtherFiles is a Word of a site whose file is another than that of the part.
var ErrOtherFiles = errors.New("reconcile: the part is of another site file")

// Told has a part go by a Word. It waits for no node: a Report says when all were told. Its errors are ErrOtherFiles and
// those of facts, and then nothing changed.
func (k *Keeper) Told(w Word) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.over {
		return ErrEnded
	}
	if w.Anew != nil && w.Anew.Cut != k.below.cut {
		return ErrOtherFiles
	}
	if w.Line != nil {
		k.gate.newest = time.Time{} // as after SetScale
		another := w.Anew != nil && w.Anew.Site != k.below.site
		if another {
			k.below.site = w.Anew.Site
		}
		turn := k.below.follow(*w.Line, another)
		k.below.open[w.Number]++
		k.turns = append(k.turns, func(ctx context.Context) {
			turn(ctx)
			k.wordOver(w.Number)
		})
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
	if w.Anew != nil && w.Anew.Of == k.log.Run() {
		w.Accept = w.Anew.Accepted
	}
	if w.Accept > 0 {
		k.log.Accept(k.timing.Now(), w.Accept)
		k.accepted(w.Accept)
	}
	if w.Anew != nil {
		w.Over = &w.Anew.Over // a site that was lost may have had it hold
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
	if w.Over != nil {
		k.below.over = w.Over.Hold
		k.release(w.Over.Half)
	}
	k.below.last = w.Number
	poke(k.moved)
	if len(w.Facts) > 0 {
		k.below.open[w.Number]++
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
	if k.below.open[number]--; k.below.open[number] <= 0 {
		delete(k.below.open, number)
	}
	poke(k.below.wake)
}

// Say gives what is new in a part since a mark and, if nothing is, waits for that until ctx ends. told is the Told of the last
// Report. One asks at a time.
func (k *Keeper) Say(ctx context.Context, since Mark, told uint64) Report {
	from := k.base.Now()
	for {
		r, is := k.report(since)
		if is || r.Told != told || ctx.Err() != nil {
			r.Clock = k.base.Now()
			r.Held = duration.Of(r.Clock.Sub(from))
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
	if run := k.log.Run(); since.Run != run {
		since = Mark{Run: run}
	}
	anew := since.Restore != b.restore
	n, whole := b.learnt.before(since.Learnt)
	b.learnt.drop(n)
	learnt, all := b.learnt.all[:min(len(b.learnt.all), mostSaid)], k.log.After(since.Events, mostSaid)
	r = Report{Next: Mark{Run: since.Run, Restore: b.restore, Events: all.Next, Learnt: since.Learnt + uint64(len(learnt))},
		Events: all.Events, Learnt: slices.Clone(learnt), Site: b.site}
	r.Whole = !all.Whole || !whole || since.Machines == 0 && b.said // for another run of the site
	b.said = true
	switch {
	case r.Whole:
		since.Machines = 0
		r.Next.Events, r.Next.Learnt = k.log.Last(), b.learnt.last
		r.Events, r.Learnt = nil, k.allLearnt()
	case anew:
		since.Machines = 0
		r.Next.Learnt, r.Learnt = b.learnt.last, k.allLearnt()
	case all.Next < k.log.Last():
		// Nothing goes before the events that it came after.
		n, _ := slices.BinarySearchFunc(r.Learnt, all.Next+1, func(l Learnt, seq uint64) int { return compare(l.After, seq) })
		for range r.Learnt[n:] {
			r.Next.Learnt--
		}
		r.Learnt = r.Learnt[:n]
	}
	r.More = r.Next.Events < k.log.Last() || r.Next.Learnt < b.learnt.last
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
