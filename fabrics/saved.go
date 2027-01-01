// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// Ready is a snapshot.Networks'.
func (n *Networks) Ready(ctx context.Context) error {
	sim, err := n.simulator()
	if err != nil {
		return err
	}
	return away(n.sendAll(ctx, sim))
}

// patiently has call go on by itself once limit ends, until the session does, and gives the error of limit then.
func patiently[T any](limit context.Context, n *Networks, call func(context.Context) (T, error)) (T, error) {
	n.mu.Lock()
	during := n.during
	n.mu.Unlock()
	ctx, cancel := context.WithCancel(context.WithoutCancel(limit))
	stop := context.AfterFunc(during, cancel)
	type result struct {
		is  T
		err error
	}
	over := make(chan result, 1)
	go func() {
		defer cancel()
		defer stop()
		is, err := call(ctx)
		over <- result{is, err}
	}()
	select {
	case r := <-over:
		return r.is, r.err
	case <-limit.Done():
		return *new(T), limit.Err()
	}
}

// sendAll is send until limit ends. Facts that came half-way would have the simulator be out of step, so they go on.
func (n *Networks) sendAll(limit context.Context, sim simulator) error {
	_, err := patiently(limit, n, func(ctx context.Context) (struct{}, error) { return struct{}{}, n.send(ctx, sim, false) })
	return err
}

// Save is a snapshot.Networks'. What runs them is told all facts of before the snapshot, and then held for as long as it takes.
// What was begun by the end of ctx goes on by itself, as facts that came half-way would have it be out of step, and a hold that
// nobody lets go stops it for longer.
func (n *Networks) Save(ctx context.Context) ([]byte, error) {
	sim, err := n.simulator()
	if err != nil {
		return nil, err
	}
	state, err := patiently(ctx, n, func(going context.Context) ([]byte, error) { return n.save(going, ctx, sim) })
	if err != nil {
		return nil, away(err)
	}
	return state, nil
}

// save asks for no more once limit has ended.
func (n *Networks) save(ctx, limit context.Context, sim simulator) ([]byte, error) {
	if err := cmp.Or(n.send(ctx, sim, false), limit.Err()); err != nil {
		return nil, err
	}
	hold, err := ask(ctx, n, holds, sim.Hold)
	if err != nil {
		return nil, err
	}
	s, err := sim.Snapshot(limit, hold.ID)
	// Whatever came of it, and a hold that was over before then is no instant.
	if not := n.tell(context.WithoutCancel(ctx), answering, func(ctx context.Context) error {
		return sim.Release(ctx, hold.ID)
	}); not != nil {
		n.site.Logger.Warn("the networks were not let go after a snapshot, and go on by themselves", "error", not)
		err = cmp.Or(err, not)
	}
	return s.Snapshot, err
}

// away is snapshot.ErrAway for what is no refusal.
func away(err error) error {
	if err != nil && reasonOf(err) == "" {
		return errors.Join(snapshot.ErrAway, err)
	}
	return err
}

// Suits is a snapshot.Networks'.
func (n *Networks) Suits(ctx context.Context, state []byte, waiting []reconcile.Left) error {
	sim, err := n.simulator()
	if err != nil {
		return err
	}
	for _, l := range waiting {
		if l.Network != nil {
			if err := n.Knows(*l.Network); err != nil {
				return err
			}
		}
	}
	if state == nil {
		return nil
	}
	err = n.tell(ctx, answering, func(ctx context.Context) error { return sim.CheckRestore(ctx, state) })
	if reasonOf(err) == reconcile.NetworkDown {
		return snapshot.ErrDown
	} else if err != nil {
		return away(err)
	}
	return nil
}

// Become is a snapshot.Networks'. Where it fails the site has another instant than its networks, which is told of as their being
// unknown.
func (n *Networks) Become(ctx context.Context, state []byte) error {
	err := n.restore(ctx, state)
	if err == nil {
		return nil
	}
	n.site.Logger.Error("the networks are not as the snapshot", "error", err)
	n.site.Log.Append(events.Event{At: n.site.Time.Now(), Kind: events.NetworkUnknown,
		Value: snapshot.HalfRestored, Error: err.Error()})
	return err
}

func (n *Networks) restore(ctx context.Context, state []byte) error {
	sim, err := n.simulator()
	if err != nil {
		return err
	}
	if err := n.sendAll(ctx, sim); err != nil {
		return err
	}
	if state == nil {
		err = n.mendAll(ctx, sim)
	} else {
		_, err = sim.Restore(ctx, state)
	}
	return errors.Join(err, n.look(ctx, sim))
}

// mendAll is for a snapshot of a site without networks.
func (n *Networks) mendAll(ctx context.Context, sim simulator) (err error) {
	all := n.Status()
	for _, name := range sortedKeys(all) {
		for _, f := range slices.Clone(all[name].Faults) {
			if not := n.tell(ctx, answering, func(ctx context.Context) error {
				return sim.Fault(ctx, fabricapi.FaultAct{Network: name, Fault: fabric.Fault{Kind: fabric.Kind(f.Kind), Of: f.Of}})
			}); not != nil {
				err = errors.Join(err, fmt.Errorf("%s: %w", f.Key(name), not))
			}
		}
	}
	return err
}

var _ snapshot.Networks = (*Networks)(nil)
var _ reconcile.Networks = (*Networks)(nil)
