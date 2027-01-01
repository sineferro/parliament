// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/timing"
)

// Part is the program of a part from inside: what its API has of it. It does each word once.
type Part struct {
	base   clock.Clock
	keeper *reconcile.Keeper
	timing *timing.Timing

	parent *driven.Parent // the site

	mu    sync.Mutex
	site  string // the run of the site that the part goes by, "" for none yet
	steps driven.Steps[struct{}]
	first chan struct{} // closed with the first word

	machines map[string]nodeapi.Machine // as they were read last while the part holds, nil while it does not

	// End runs restore, which has the keeper forget the nodes of enclosures, and where that is true ends them, as
	// snapshot.Config's does.
	End func(enclosures []string, restore func() bool)
}

// silent is how long a part has to hear nothing of its site before it takes another, as one that began anew. A site asks it
// about each second.
const silent = 3 * time.Second

// ErrOtherParent is the first word of another site than that which has the part.
var ErrOtherParent = errors.New("parts: another site has this part")

// NewPart has a keeper go by what the site says. It is for before the keeper's Run.
func NewPart(base clock.Clock, keeper *reconcile.Keeper, time *timing.Timing) *Part {
	keeper.Below(time.Follow)
	return &Part{base: base, keeper: keeper, timing: time, parent: driven.NewParent(base, silent), first: make(chan struct{}),
		End: func(_ []string, restore func() bool) { restore() }}
}

// Begun waits for the first word, before which a part has no time and knows of nothing around it.
func (p *Part) Begun(ctx context.Context) error {
	select {
	case <-p.first:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Up says that every node of the part was read, or did not answer.
func (p *Part) Up() { p.keeper.Up() }

// Tell is that of a Program. Its errors are a driven.WrongNumber, ErrOtherParent, and those of Keeper.Told.
func (p *Part) Tell(w reconcile.Word) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if w.Anew != nil && p.site != "" && p.site != w.Anew.Site && !p.parent.Silent() {
		return ErrOtherParent
	}
	_, err := p.steps.Do(w.Number, w, func() (struct{}, error) { return struct{}{}, p.keeper.Told(w) })
	if w.Over != nil || w.Anew != nil {
		p.machines = nil
	}
	if err == nil {
		p.parent.Hear()
		if w.Anew != nil {
			p.site = w.Anew.Site
		}
	}
	if err == nil && p.steps.Last() == 1 {
		select {
		case <-p.first:
		default:
			close(p.first)
		}
	}
	return err
}

// News is that of a Program.
func (p *Part) News(ctx context.Context, since reconcile.Mark, told uint64, wait time.Duration) reconcile.Report {
	defer p.parent.Call()()
	ctx, cancel := clock.WithTimeout(ctx, p.base, wait)
	defer cancel()
	return p.keeper.Say(ctx, since, told)
}

// Stand does what a snapshot or a restore of the site asks of a part.
func (p *Part) Stand(ctx context.Context, s reconcile.Stand) (is reconcile.Stood) {
	if s.Do == reconcile.Hold {
		p.mu.Lock()
		p.machines = map[string]nodeapi.Machine{}
		p.mu.Unlock()
	}
	if s.Do != reconcile.Restore {
		return p.keeper.StandFor(ctx, s, nil)
	}
	p.mu.Lock() // no Word says meanwhile that the hold is over
	defer p.mu.Unlock()
	machines := p.machines
	p.machines = nil
	p.End(slices.Sorted(maps.Keys(s.Facts.Gone)), func() bool {
		is = p.keeper.StandFor(ctx, s, machines)
		return is.Changed == ""
	})
	return is
}

// Know is that of a Program.
func (p *Part) Know(ctx context.Context, o reconcile.Operator) reconcile.Known {
	return p.keeper.KnowFor(ctx, o)
}

// Give is that of a Program.
func (p *Part) Give(ctx context.Context, g reconcile.Given) reconcile.GivenOutcome {
	return p.keeper.GiveFor(ctx, g)
}

// Check is that of a Program.
func (p *Part) Check(ctx context.Context) (all []*timing.RefusedError, err error) {
	err = p.timing.Ask(ctx)
	if joined, is := err.(interface{ Unwrap() []error }); is {
		for _, err := range joined.Unwrap() {
			if no, is := errors.AsType[*timing.RefusedError](err); is {
				all = append(all, no)
			}
		}
		return all, nil
	}
	return nil, err
}
