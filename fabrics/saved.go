// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// debt is the faults of a snapshot that a network may not have yet. Networks.mu is held.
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

// hold has no network change what it owns until release is called. One that does not end a change in time is saved as it is. All
// are asked at once, so that one that hangs leaves the others their time.
func (n *Networks) hold() (release func()) {
	ctx, cancel := clock.WithTimeout(context.Background(), n.site.Base, holding)
	defer cancel()
	var wg sync.WaitGroup
	held := make([]func(), len(n.all))
	for at, name := range sortedKeys(n.all) {
		wg.Go(func() {
			let, err := n.all[name].Hold(ctx)
			if err != nil {
				n.site.Logger.Warn("a network is saved while it changes", "network", name, "error", err)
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
	}
}

// Save is a snapshot.Networks'.
func (n *Networks) Save() map[string]snapshot.Network {
	defer n.hold()()
	all := map[string]snapshot.Network{}
	for name, i := range n.all {
		s := snapshot.Network{Kind: i.kind, State: string(i.Save())}
		n.mu.Lock()
		is, _ := i.Status()
		faults := slices.Clone(is.Faults)
		if i.debt != nil {
			for _, f := range i.debt.faults {
				faults = append(faults, f.Fault)
			}
		}
		for _, f := range faults {
			if f := faultOf(f); !slices.Contains(s.Faults, f) {
				s.Faults = append(s.Faults, f)
			}
		}
		n.mu.Unlock()
		all[name] = s
	}
	return all
}

// Suits is a snapshot.Networks'.
func (n *Networks) Suits(all map[string]snapshot.Network, waiting []reconcile.Left) bool {
	for name, s := range all {
		if i := n.all[name]; i == nil || i.kind != s.Kind || i.Check([]byte(s.State)) != nil {
			return false
		}
	}
	return !slices.ContainsFunc(waiting, func(l reconcile.Left) bool { return l.Network != nil && n.Knows(*l.Network) != nil })
}

// Become is a snapshot.Networks'.
func (n *Networks) Become(ctx context.Context, all map[string]snapshot.Network) (func(), error) {
	was := map[string]snapshot.Network{}
	undo := func() {
		for name, s := range was {
			if err := n.all[name].Restore(context.WithoutCancel(ctx), []byte(s.State)); err != nil {
				n.site.Logger.Error("a network is not as before the restore that failed", "network", name, "error", err)
			}
		}
	}
	now := n.Save()
	for _, name := range sortedKeys(n.all) {
		i := n.all[name]
		s, is := all[name]
		if !is {
			continue
		}
		if err := i.Restore(ctx, []byte(s.State)); err != nil {
			n.site.Logger.Error("a network does not take what a snapshot has of it", "network", name, "error", err)
			undo()
			return nil, err
		}
		was[name] = now[name]
	}
	return undo, nil
}

// Refail is a snapshot.Networks'.
func (n *Networks) Refail(ctx context.Context, all map[string]snapshot.Network) {
	n.feed()
	ctx, cancel := clock.WithTimeout(ctx, n.site.Base, refailIn)
	defer cancel()
	var paid []<-chan struct{}
	for name, i := range n.all {
		if done := n.owe(ctx, i, all[name].Faults); done != nil {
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

// owe has follow make the faults, and mends what is not among them. It gives what is closed once the first is done, nil where the
// network is not up. What the restore before this owed is over at once, whoever acts on the network.
func (n *Networks) owe(ctx context.Context, i *inside, faults []reconcile.Fault) <-chan struct{} {
	d := &debt{over: make(chan struct{})}
	for _, f := range faults {
		d.faults = append(d.faults, owed{Fault: fabric.Fault{Kind: fabric.Kind(f.Kind), Of: f.Of}})
	}
	n.mu.Lock()
	n.acquit(i)
	i.debt = d
	n.owes(i, d.faults)
	n.mu.Unlock()
	select {
	case i.stir <- struct{}{}:
	default:
	}
	stays := func(f fabric.Fault, err error) {
		n.site.Logger.Warn("a fault that a snapshot does not have was not mended",
			"network", i.name, "fault", f.Kind, "error", err)
		n.cameToNothing(i, f, err)
	}
	if err := i.act(ctx); err != nil {
		n.mu.Lock()
		has := i.told.Faults // as one that hangs may not say what it has
		n.mu.Unlock()
		for _, f := range has {
			if !slices.Contains(faults, faultOf(f)) {
				stays(f, err)
			}
		}
		return d.over
	}
	defer i.acted()
	is, _ := i.Status()
	for _, f := range is.Faults {
		if slices.Contains(faults, faultOf(f)) {
			continue
		}
		if err := i.Mend(ctx, f); err != nil {
			stays(f, err)
		}
	}
	n.look(i, 0)
	if string(is.Phase) != Up {
		return nil
	}
	return d.over
}

// pay makes the faults that a network owes once it is up, and says whether to come again. It requires i.act. A network may not
// have seen the cables and the power of a restore by the first time, and a fault ends with the power of its switch. So each is
// made in two rounds, with a pause between them.
func (n *Networks) pay(ctx context.Context, i *inside) (owes bool) {
	n.mu.Lock()
	d, now := i.debt, n.site.Base.Now()
	if d == nil || string(i.told.Phase) != Up {
		if d != nil {
			d.since = time.Time{}
		}
		n.mu.Unlock()
		return false
	}
	if d.since.IsZero() {
		d.since = now
	}
	if now.Sub(d.tried) < again {
		n.mu.Unlock()
		return true
	}
	d.tried = now
	faults := d.faults
	n.mu.Unlock()

	limited, cancel := clock.WithTimeout(ctx, n.site.Base, refailIn)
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

	n.mu.Lock()
	defer n.mu.Unlock()
	if i.debt != d {
		return i.debt != nil // of a restore meanwhile
	}
	n.owes(i, append(untried, left...)) // so that one that takes all the time does not keep the others from ever being tried
	if i.debt != nil && n.site.Base.Now().Sub(d.since) >= giveUp {
		n.renounce(i)
	}
	return i.debt != nil
}

// owes requires Networks.mu.
func (n *Networks) owes(i *inside, faults []owed) {
	if i.debt.faults = faults; len(faults) == 0 {
		n.acquit(i)
	}
}

// acquit ends what a network owes. It requires Networks.mu.
func (n *Networks) acquit(i *inside) {
	if i.debt != nil {
		close(i.debt.over)
		i.debt = nil
	}
}

// forgive has a network not owe a fault any more, and says whether it did. It requires i.act.
func (n *Networks) forgive(i *inside, f fabric.Fault) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if i.debt == nil {
		return false
	}
	was := i.debt.faults
	left := slices.DeleteFunc(slices.Clone(was), func(o owed) bool { return o.Fault == f })
	n.owes(i, left)
	return len(left) < len(was)
}

// cameToNothing tells that a restore did not make a fault, or did not mend it.
func (n *Networks) cameToNothing(i *inside, f fabric.Fault, err error) {
	n.site.Log.Append(events.Event{At: n.site.Time.Now(), Kind: events.NetworkRefused, Key: faultOf(f).Key(i.name),
		Value: reconcile.WhyNot(refused(err))})
}

// renounce tells of the faults that a network was not to be brought to. It requires Networks.mu.
func (n *Networks) renounce(i *inside) {
	for _, f := range i.debt.faults {
		if !f.sure {
			n.cameToNothing(i, f.Fault, f.err)
		}
	}
	n.acquit(i)
}

var _ snapshot.Networks = (*Networks)(nil)
var _ reconcile.Networks = (*Networks)(nil)
