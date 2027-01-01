// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/reconcile"
)

// saved is what a snapshot has of a network in this process.
type saved struct {
	Kind   string            `json:"kind"`
	State  string            `json:"state,omitempty"` // the network's own, as text
	Faults []reconcile.Fault `json:"faults,omitempty"`
}

// debt is the faults of a snapshot that a network may not have yet. embedded.mu is held.
type debt struct {
	faults []owed
	since  time.Time     // when they were first tried for
	tried  time.Time     // when last
	over   chan struct{} // closed once nothing is owed of them, or nobody tries for them any more
}

type owed struct {
	fabric.Fault
	sure bool  // it was made in the last round
	err  error // why it was not
}

// All of these are of the base clock.
const (
	refailIn  = 5 * time.Second  // how long a restore waits for the faults of a network that is up, and what a round of them has
	holding   = time.Second      // what a change of a network that is being written has to end before a snapshot
	holdLasts = 30 * time.Second // after which a hold that nobody ended is over
	again     = 100 * time.Millisecond
	giveUp    = time.Minute // after that a fault of a snapshot is not tried for any more
)

// Hold is a simulator's: no network changes what it owns until Release. One that does not end a change in time is saved as it
// is. All are asked at once, so that one that hangs leaves the others their time.
func (e *embedded) Hold(context.Context) (fabricapi.Hold, error) {
	h, err := e.holds.Take(func() (release func(), err error) {
		ctx, cancel := clock.WithTimeout(context.Background(), e.site.Base, holding)
		defer cancel()
		var wg sync.WaitGroup
		held := make([]func(), len(e.all))
		for at, name := range sortedKeys(e.all) {
			wg.Go(func() {
				let, err := e.all[name].Hold(ctx)
				if err != nil {
					e.site.Logger.Warn("a network is saved while it changes", "network", name, "error", err)
					let = func() {}
				}
				held[at] = let
			})
		}
		wg.Wait()
		return func() {
			for _, let := range held {
				let()
			}
		}, nil
	})
	return h, refusal(err)
}

// Release is a simulator's.
func (e *embedded) Release(_ context.Context, hold string) error {
	return refusal(e.holds.Release(hold))
}

func (e *embedded) save() map[string]saved {
	all := map[string]saved{}
	for name, i := range e.all {
		s := saved{Kind: i.kind, State: string(i.Save())}
		e.mu.Lock()
		faults := slices.Clone(i.told.Faults)
		if i.debt != nil {
			for _, f := range i.debt.faults {
				faults = append(faults, f.Fault)
			}
		}
		e.mu.Unlock()
		for _, f := range faults {
			if f := faultOf(f); !slices.Contains(s.Faults, f) {
				s.Faults = append(s.Faults, f)
			}
		}
		all[name] = s
	}
	return all
}

// become gives the networks their states of a snapshot. After an error they have those of before.
func (e *embedded) become(ctx context.Context, all map[string]saved) error {
	var undo []func()
	for _, name := range sortedKeys(all) {
		i := e.all[name]
		was := i.Save()
		if err := i.Restore(ctx, []byte(all[name].State)); err != nil {
			e.site.Logger.Error("a network does not take what a snapshot has of it", "network", name, "error", err)
			for _, back := range undo {
				back()
			}
			return err
		}
		undo = append(undo, func() {
			if err := i.Restore(context.WithoutCancel(ctx), was); err != nil {
				e.site.Logger.Error("a network is not as before the restore that failed", "network", name, "error", err)
			}
		})
	}
	return nil
}

// refail has the faults be those of a snapshot. A network that is not up has them once it is.
func (e *embedded) refail(ctx context.Context, all map[string]saved) {
	ctx, cancel := clock.WithTimeout(ctx, e.site.Base, refailIn)
	defer cancel()
	var paid []<-chan struct{}
	for name, i := range e.all {
		if done := e.owe(ctx, i, all[name].Faults); done != nil {
			paid = append(paid, done)
		}
	}
	for _, done := range paid {
		select {
		case <-done:
		case <-ctx.Done():
		}
	}
}

// follow has a network pay what it owes, until ctx ends.
func (e *embedded) follow(ctx context.Context, i *inside) {
	for {
		_, changed := i.Status()
		if i.acting.Take(ctx) != nil {
			return
		}
		owes := e.pay(ctx, i)
		i.acting.Give()
		var retry <-chan time.Time
		stop := func() bool { return false }
		if owes {
			t := e.site.Base.NewTimer(again)
			retry, stop = t.C(), t.Stop
		}
		select {
		case <-changed:
		case <-retry:
		case <-i.stir:
		case <-ctx.Done():
			stop()
			return
		}
		stop()
	}
}

// owe has follow make the faults, and mends what is not among them. It gives what is closed once the first is done, nil where the
// network is not up. What the restore before this owed is over at once, whoever acts on the network.
func (e *embedded) owe(ctx context.Context, i *inside, faults []reconcile.Fault) <-chan struct{} {
	d := &debt{over: make(chan struct{})}
	for _, f := range faults {
		d.faults = append(d.faults, owed{Fault: fabric.Fault{Kind: fabric.Kind(f.Kind), Of: f.Of}})
	}
	e.mu.Lock()
	e.acquit(i)
	i.debt = d
	e.owes(i, d.faults)
	e.mu.Unlock()
	select {
	case i.stir <- struct{}{}:
	default:
	}
	stays := func(f fabric.Fault, err error) {
		e.site.Logger.Warn("a fault that a snapshot does not have was not mended",
			"network", i.name, "fault", f.Kind, "error", err)
		e.cameToNothing(i, f, err)
	}
	if err := i.acting.Take(ctx); err != nil {
		e.mu.Lock()
		has := i.told.Faults // as one that hangs may not say what it has
		e.mu.Unlock()
		for _, f := range has {
			if !slices.Contains(faults, faultOf(f)) {
				stays(f, err)
			}
		}
		return d.over
	}
	defer i.acting.Give()
	is, _ := i.Status()
	for _, f := range is.Faults {
		if slices.Contains(faults, faultOf(f)) {
			continue
		}
		if err := i.Mend(ctx, f); err != nil {
			stays(f, err)
		}
	}
	if string(is.Phase) != Up {
		return nil
	}
	return d.over
}

// pay makes the faults that a network owes once it is up, and says whether to come again. It requires i.acting. A network may not
// have seen the cables and the power of a restore by the first time, and a fault ends with the power of its switch. So each is
// made in two rounds, with a pause between them.
func (e *embedded) pay(ctx context.Context, i *inside) (owes bool) {
	e.mu.Lock()
	d, now := i.debt, e.site.Base.Now()
	if d == nil || string(i.told.Phase) != Up {
		if d != nil {
			d.since = time.Time{}
		}
		e.mu.Unlock()
		return false
	}
	if d.since.IsZero() {
		d.since = now
	}
	if now.Sub(d.tried) < again {
		e.mu.Unlock()
		return true
	}
	d.tried = now
	faults := d.faults
	e.mu.Unlock()

	limited, cancel := clock.WithTimeout(ctx, e.site.Base, refailIn)
	defer cancel()
	var left, untried []owed
	for _, f := range faults {
		if limited.Err() != nil {
			untried = append(untried, f)
			continue
		}
		err := i.Fail(limited, f.Fault)
		if err != nil || !f.sure {
			left = append(left, owed{f.Fault, err == nil, err})
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if i.debt != d {
		return i.debt != nil // of a restore meanwhile
	}
	e.owes(i, append(untried, left...)) // so that one that takes all the time does not keep the others from ever being tried
	if i.debt != nil && e.site.Base.Now().Sub(d.since) >= giveUp {
		e.renounce(i)
	}
	return i.debt != nil
}

// owes requires embedded.mu.
func (e *embedded) owes(i *inside, faults []owed) {
	if i.debt.faults = faults; len(faults) == 0 {
		e.acquit(i)
	}
}

// acquit ends what a network owes. It requires embedded.mu.
func (e *embedded) acquit(i *inside) {
	if i.debt != nil {
		close(i.debt.over)
		i.debt = nil
	}
}

// forgive has a network not owe a fault any more, and says whether it did. It requires i.acting.
func (e *embedded) forgive(i *inside, f fabric.Fault) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if i.debt == nil {
		return false
	}
	was := i.debt.faults
	left := slices.DeleteFunc(slices.Clone(was), func(o owed) bool { return o.Fault == f })
	e.owes(i, left)
	return len(left) < len(was)
}

// cameToNothing tells that a restore did not make a fault, or did not mend it.
func (e *embedded) cameToNothing(i *inside, f fabric.Fault, err error) {
	word := reasonOf(refusal(err))
	if !slices.Contains(faultWords, word) {
		word = reconcile.NoAnswer
	}
	e.log.Append(fabricapi.Event{At: e.site.Time.Now(), Kind: events.NetworkRefused, Key: faultOf(f).Key(i.name), Value: word})
}

// renounce tells of the faults that a network was not to be brought to. It requires embedded.mu.
func (e *embedded) renounce(i *inside) {
	for _, f := range i.debt.faults {
		if !f.sure {
			e.cameToNothing(i, f.Fault, f.err)
		}
	}
	e.acquit(i)
}
