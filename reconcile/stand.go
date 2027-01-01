// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// What a part is asked to do for a snapshot or a restore of the site. It is asked once it has all that was said to it.
const (
	Shoot   = "shoot"   // have each node do Act at At, and say what it will not be told again
	Hold    = "hold"    // as Keeper.Hold, and Part, until a Word that is Over it
	Restore = "restore" // as Keeper.Restore, with each node as it was read last
)

// Stand is such a thing.
type Stand struct {
	Do      string              `json:"do"`
	At      time.Time           `json:"at,omitzero"`
	Name    string              `json:"name,omitempty"`
	Body    json.RawMessage     `json:"body,omitzero"`
	Hold    uint64              `json:"hold,omitempty"`   // the number of a Hold, and that which a Restore is in
	Number  uint64              `json:"number,omitempty"` // of a Restore, as Mark has it
	Facts   facts.Saved         `json:"facts,omitzero"`
	Far     map[string]bool     `json:"far,omitempty"`
	Seeds   map[string]string   `json:"seeds,omitempty"` // by enclosure, the run of its node that was restored
	Refused map[string][]string `json:"refused,omitempty"`
	Stuck   map[string][]string `json:"stuck,omitempty"`
}

// Stood is what came of it.
type Stood struct {
	Results []NotShot           `json:"results,omitempty"`
	Refused map[string][]string `json:"refused,omitempty"`
	Stuck   map[string][]string `json:"stuck,omitempty"`
	Changed string              `json:"changed,omitempty"` // Restore's
	Late    bool                `json:"late,omitempty"`    // the Hold is over, so nothing was done
}

// NotShot is a timing.Result of a node that took no snapshot in time.
type NotShot struct {
	Enclosure string            `json:"enclosure"`
	Late      duration.Duration `json:"late,omitzero"`
	Status    int               `json:"status,omitempty"`
	Reason    string            `json:"reason,omitempty"` // "" for one that gave no answer
	Failed    bool              `json:"failed,omitempty"`
}

// StandFor does for the site what it asks of a part. machines is how the nodes were read after they were restored.
func (k *Keeper) StandFor(ctx context.Context, s Stand, machines map[string]nodeapi.Machine) Stood {
	switch s.Do {
	case Shoot:
		return k.shootFor(ctx, s)
	case Hold:
		k.Hold()
		k.Part()
		if k.isOver(s.Hold) {
			k.Release(k.Half())
		}
	case Restore:
		if k.isOver(s.Hold) {
			return Stood{Late: true}
		}
		nodes := map[string]Restored{}
		for name, seed := range s.Seeds {
			nodes[name] = Restored{seed, machines[name]}
		}
		k.mu.Lock()
		k.model.Around(s.Far)
		k.mu.Unlock()
		saved := Saved{Facts: s.Facts, Refused: s.Refused, Stuck: s.Stuck}
		is := Stood{Changed: k.Restore(saved, nil, k.log.Last(), nodes)}
		if is.Changed == "" {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.below.restore = s.Number
			for name := range k.site.Enclosures {
				k.below.changed(name)
			}
		}
		return is
	}
	return Stood{}
}

func (k *Keeper) isOver(hold uint64) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return hold <= k.below.over
}

func (k *Keeper) shootFor(ctx context.Context, s Stand) (is Stood) {
	k.mu.Lock()
	saved := k.saved(s.At)
	nodes, not := k.joinedNodes()
	if next := s.At.Add(after); next.After(k.gate.newest) {
		k.gate.newest = next
	}
	k.gate.acts++
	k.mu.Unlock()
	results := k.shootOwn(ctx, s.At, nodeapi.Act{Name: s.Name, Body: s.Body}, nodes, func() {})
	is.Refused, is.Stuck = saved.Refused, saved.Stuck
	for _, r := range results {
		if r.Err != nil || r.Late > 0 {
			o := outcome(r.Err)
			is.Results = append(is.Results, NotShot{r.Enclosure, duration.Of(r.Late), o.Status, o.Reason, r.Err != nil})
		}
	}
	for name := range not {
		is.Results = append(is.Results, NotShot{Enclosure: name, Failed: true})
	}
	return is
}

func (r NotShot) result(act nodeapi.Act) timing.Result {
	is := timing.Result{Enclosure: r.Enclosure, Act: act, Late: r.Late.Duration}
	if r.Failed {
		if is.Err = nodeapi.ErrNoAnswer; r.Status != 0 {
			is.Err = &nodeapi.Refusal{Status: r.Status, Reason: r.Reason}
		}
	}
	return is
}

// shoot has each part do an act at an instant, and adds what came of it to a Shot. One that gives no answer has failed for all
// its enclosures.
func (k *Keeper) shoot(ctx context.Context, act nodeapi.Act, within time.Duration, shot *Shot) {
	if k.above == nil {
		return
	}
	ctx, cancel := clock.WithTimeout(ctx, k.base, within)
	defer cancel()
	body, err := json.Marshal(act.Body)
	if err != nil {
		panic(err) // it is this program's own
	}
	var mu sync.Mutex
	k.standAll(ctx, func(*part) Stand { return Stand{Do: Shoot, At: shot.At, Name: act.Name, Body: body} },
		func(p *part, is Stood, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				for _, name := range p.enclosures {
					shot.Results = append(shot.Results, timing.Result{Enclosure: name, Act: act, Err: nodeapi.ErrNoAnswer})
				}
				return
			}
			for _, r := range is.Results {
				shot.Results = append(shot.Results, r.result(act))
			}
			maps.Copy(shot.Saved.Refused, is.Refused)
			maps.Copy(shot.Saved.Stuck, is.Stuck)
		})
}

// standAll asks all parts at once.
func (k *Keeper) standAll(ctx context.Context, ask func(*part) Stand, came func(*part, Stood, error)) {
	var wg sync.WaitGroup
	for name, p := range k.above.parts {
		wg.Go(func() {
			is, err := k.above.to.Stand(ctx, name, ask(p))
			came(p, is, err)
		})
	}
	wg.Wait()
}

// HoldParts has all parts hold, until Release, as Hold is for the site's own nodes. It gives the enclosures of those that did not
// say so before ctx ended.
func (k *Keeper) HoldParts(ctx context.Context) (not []string) {
	if k.above == nil {
		return nil
	}
	k.mu.Lock()
	k.above.hold++
	hold := k.above.hold
	k.mu.Unlock()
	var mu sync.Mutex
	k.standAll(ctx, func(*part) Stand { return Stand{Do: Hold, Hold: hold} }, func(p *part, _ Stood, err error) {
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			not = append(not, p.enclosures...)
		}
	})
	return not
}

// RestoreParts has each part become what the keeper has just become by Restore, and gives each enclosure of one that did not
// before ctx ended, with the word for it.
func (k *Keeper) RestoreParts(ctx context.Context, s Saved, nodes map[string]Restored) map[string]string {
	if k.above == nil {
		return nil
	}
	var mu sync.Mutex
	not := map[string]string{}
	k.standAll(ctx, func(p *part) Stand {
		k.mu.Lock()
		defer k.mu.Unlock()
		is := p.of.Of(k.model, k.model.Save(), k.knows)
		p.said, p.due = &is, nil
		mine := func(name string) bool { return slices.Contains(p.enclosures, name) }
		to := Stand{Do: Restore, Hold: k.above.hold, Number: p.restore, Far: is.Far, Seeds: map[string]string{},
			Refused: only(s.Refused, mine), Stuck: only(s.Stuck, mine)}
		to.Facts = facts.Saved{Acts: is.Acts, Plugs: is.Plugs, Gone: only(s.Facts.Gone, mine), Asked: only(s.Facts.Asked, mine),
			Outdated: slices.DeleteFunc(slices.Clone(s.Facts.Outdated), func(name string) bool { return !mine(name) })}
		for name, n := range nodes {
			if mine(name) {
				to.Seeds[name] = n.Seed
			}
		}
		return to
	}, func(p *part, is Stood, err error) {
		mu.Lock()
		defer mu.Unlock()
		k.mu.Lock()
		defer k.mu.Unlock()
		if err != nil || is.Late || is.Changed != "" {
			p.deaf = false
			p.mark.Restore = p.restore // so it says how all is, unless it did this after all
		}
		switch {
		case err != nil || is.Late:
			for _, name := range p.enclosures {
				not[name] = NoAnswer
			}
		case is.Changed != "":
			not[is.Changed] = "changed"
		default:
			p.given = nil
		}
	})
	if len(not) == 0 {
		return nil
	}
	return not
}

func only[T any](all map[string]T, is func(string) bool) map[string]T {
	some := maps.Clone(all)
	maps.DeleteFunc(some, func(name string, _ T) bool { return !is(name) })
	return some
}

// restored is Restore for the enclosures of parts, by what the site goes by. It requires k.mu.
func (a *above) restored(nodes map[string]Restored, keys map[string][]string) map[string]facts.Reading {
	readings := map[string]facts.Reading{}
	if a == nil {
		return readings
	}
	for _, p := range a.parts {
		p.doubts, p.due = nil, nil
		p.restore, p.deaf = max(p.restore, p.mark.Restore)+1, true
	}
	for name, r := range a.all {
		r.Is.Failed, r.Is.NewRun = nil, false
		n, is := nodes[name]
		if !is {
			continue
		}
		r.reads, r.gone = readingIn(n.Machine.State, keys[name]), false
		readings[name] = r.reads
	}
	return readings
}
