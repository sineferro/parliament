// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/timing"
)

// Part is the program of a part from inside: what its API has of it. It does each word once.
type Part struct {
	base   clock.Clock
	keeper *reconcile.Keeper
	timing *timing.Timing

	mu    sync.Mutex
	steps driven.Steps[struct{}]
	first chan struct{} // closed with the first word
}

// NewPart has a keeper go by what the site says. It is for before the keeper's Run.
func NewPart(base clock.Clock, keeper *reconcile.Keeper, time *timing.Timing) *Part {
	keeper.Below(time.Follow)
	return &Part{base: base, keeper: keeper, timing: time, first: make(chan struct{})}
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

// Tell is that of a Program. Its errors are a driven.WrongNumber, and those of Keeper.Told.
func (p *Part) Tell(w reconcile.Word) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.steps.Do(w.Number, w, func() (struct{}, error) { return struct{}{}, p.keeper.Told(w) })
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
	ctx, cancel := clock.WithTimeout(ctx, p.base, wait)
	defer cancel()
	return p.keeper.Say(ctx, since, told)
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
