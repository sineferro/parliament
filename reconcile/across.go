// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/parliament/events"
)

// Given is an act of the nodes' own API that the site has a part give to some of its enclosures.
type Given struct {
	ID       int       `json:"id,omitempty"` // of the act
	At       time.Time `json:"at"`
	Directly bool      `json:"directly,omitempty"` // and not at the instant, as it is answered
	Operator Operator  `json:"operator"`
}

// GivenOutcome is what became of it at each, and when it was done.
type GivenOutcome struct {
	At         time.Time          `json:"at"`
	Enclosures map[string]Outcome `json:"enclosures"`
}

// GiveFor does for the site what Operate does, which has checked it. The events of it are this keeper's.
func (k *Keeper) GiveFor(ctx context.Context, g Given) GivenOutcome {
	k.mu.Lock()
	if !g.Directly {
		g.At = k.gate.next(g.At)
	}
	k.gate.acts++
	k.mu.Unlock()
	all, at := k.doOperator(ctx, g.At, Waiting{ID: g.ID, At: g.At, Operator: &g.Operator}, g.Directly)
	return GivenOutcome{at, all}
}

// giveAcross has parts give an act to those of its enclosures that are theirs. The enclosures of one of which nothing is heard
// are not asked. own is the act for the others.
func (k *Keeper) giveAcross(ctx context.Context, at time.Time, w Waiting, directly bool) (
	own Operator, wait func() GivenOutcome) {
	own = *w.Operator
	if k.above == nil {
		return own, func() GivenOutcome { return GivenOutcome{} }
	}
	by := map[string][]string{}
	all := GivenOutcome{Enclosures: map[string]Outcome{}}
	k.mu.Lock()
	own.Enclosures = nil
	for _, name := range w.Operator.Enclosures {
		switch r := k.above.of(name); {
		case r == nil:
			own.Enclosures = append(own.Enclosures, name)
		case r.in.State != Joined:
			all.Enclosures[name] = Outcome{Reason: PartUnknown, At: at}
			k.notGiven(at, w, name, PartUnknown)
		default:
			by[r.in.name] = append(by[r.in.name], name)
		}
	}
	k.mu.Unlock()
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, part := range slices.Sorted(maps.Keys(by)) {
		wg.Go(func() {
			o := *w.Operator
			o.Enclosures = by[part]
			is, err := k.above.to.Give(ctx, part, Given{w.ID, at, directly, o})
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				maps.Copy(all.Enclosures, is.Enclosures)
				if is.At.After(all.At) {
					all.At = is.At
				}
				return
			}
			for _, name := range by[part] {
				all.Enclosures[name] = Outcome{Reason: NoAnswer, At: at}
				k.notGiven(at, w, name, NoAnswer)
			}
		})
	}
	return own, func() GivenOutcome { wg.Wait(); return all }
}

// notGiven tells of an act that no part says what became of.
func (k *Keeper) notGiven(at time.Time, w Waiting, enclosure, why string) {
	k.log.Append(events.Event{At: at, Kind: events.Operator, Enclosure: enclosure, Key: w.Operator.Act, Value: why, ActID: w.ID})
}

// Known is what is found out of an act before any node is told of it: whether it is answered, the enclosures whose node does not
// have it, and by those where another enclosure holds what it would change the one that does.
type Known struct {
	Answers bool              `json:"answers,omitempty"`
	Lack    []string          `json:"lack,omitempty"`
	By      map[string]string `json:"by,omitempty"`
}

// KnowFor finds out for the site what its parts alone know.
func (k *Keeper) KnowFor(ctx context.Context, o Operator) (is Known) {
	if other, held := errors.AsType[*HeldByAnotherError](k.takes(o)); held {
		return Known{By: other.By}
	}
	if is = k.known(ctx, o); len(is.Lack) == 0 {
		is.By = k.heldAtPlaces(ctx, o)
	}
	return is
}

// knownAcross is what the parts know of an act. One that does not answer is none that lacks it.
func (k *Keeper) knownAcross(ctx context.Context, o Operator) (all Known) {
	all.By = map[string]string{}
	by := k.byPart(o.Enclosures)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for part, names := range by {
		wg.Go(func() {
			of := o
			of.Enclosures = names
			is, _ := k.above.to.Know(ctx, part, of)
			mu.Lock()
			defer mu.Unlock()
			all.Answers = all.Answers || is.Answers
			all.Lack = append(all.Lack, is.Lack...)
			maps.Copy(all.By, is.By)
		})
	}
	wg.Wait()
	return all
}

// byPart is those of some enclosures that are of parts that are heard of, by these.
func (k *Keeper) byPart(enclosures []string) map[string][]string {
	k.mu.Lock()
	defer k.mu.Unlock()
	by := map[string][]string{}
	for _, name := range enclosures {
		if r := k.above.of(name); r != nil && r.in.State == Joined {
			by[r.in.name] = append(by[r.in.name], name)
		}
	}
	return by
}
