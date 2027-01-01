// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"slices"
	"sync"
	"time"
)

// gate is what goes on at the site, and keeps apart what must not go on at once. Keeper.mu guards it.
type gate struct {
	acts      int       // under way: from the change of the facts, until every node was told
	passes    int       // the nodes that are being read or told by their own goroutine
	newest    time.Time // the instant of the last act on facts or nodes. No later one is for before it, but one on a network
	rescaling bool      // the scale changes, and no act changes the facts until that is over
	stopped   bool      // the nodes are neither read nor told, and the facts do not change

	eased *sync.Cond // some of these ended, or an act that waited no longer does
}

// shut says whether no act may begin.
func (g *gate) shut() bool { return g.rescaling || g.stopped }

// crowded says whether an act at an instant has to wait for those under way, as nothing else would order it after one of the same
// instant on a node. In a pause every instant is the same.
func (g *gate) crowded(at time.Time) bool { return g.acts > 0 && !at.After(g.newest) }

// next is the instant of an act on facts or nodes that is asked for at one, as none is of before the last.
func (g *gate) next(at time.Time) time.Time {
	if at.After(g.newest) {
		g.newest = at
	}
	return g.newest
}

// actOver is for each that gate.acts counts, with the acts that this was of. The schedule has them until then, so the log is told
// what became of them before k.mu is given back. It requires k.mu.
func (k *Keeper) actOver(acts ...Waiting) {
	k.gate.acts--
	k.begun = slices.DeleteFunc(k.begun, func(w Waiting) bool {
		return slices.ContainsFunc(acts, func(over Waiting) bool { return w.ID == over.ID })
	})
	k.gate.eased.Broadcast()
	poke(k.stir)
}

// await waits until it is so, or gives the error of ctx once that ends. It requires k.mu.
func (k *Keeper) await(ctx context.Context, is func() bool) error {
	defer context.AfterFunc(ctx, func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.gate.eased.Broadcast()
	})()
	for !is() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		k.gate.eased.Wait()
	}
	return nil
}

// admit takes an act for an instant, zero for as soon as may be. One that is far enough ahead waits, and is saved. Any other
// begins at once: the gate counts it until actOver, and begin is called under k.mu with the act at the first instant that all
// nodes can meet. One that is for an instant gets a number.
func (k *Keeper) admit(ctx context.Context, at time.Time, w Waiting, begin func(*Waiting)) (_ Waiting, waits bool, err error) {
	defer func() {
		if waits {
			k.store(false)
		}
	}()
	k.mu.Lock()
	defer k.mu.Unlock()
	soonest, err := k.slot(ctx, at)
	if err != nil {
		return Waiting{}, false, err
	}
	if at.After(soonest) {
		w.At = at
		return k.wait(w), true, nil
	}
	if !at.IsZero() {
		w.ID = k.number()
	}
	w.At = soonest
	k.gate.acts++
	begin(&w)
	if w.ID != 0 {
		k.begun = append(k.begun, w)
	}
	return w, false, nil
}

// slot waits until an act for an instant can be taken, and gives the first instant that all nodes can meet. An act that is due is
// of before any that is to be done now. In a half restored site none is let go, so none is waited for. It requires k.mu.
func (k *Keeper) slot(ctx context.Context, at time.Time) (soonest time.Time, err error) {
	err = k.await(ctx, func() bool {
		soonest = k.timing.Now().Add(k.lead())
		return !k.gate.shut() && (at.After(soonest) || k.half != nil || !k.waiting.due(soonest) && !k.gate.crowded(soonest))
	})
	if err != nil {
		return soonest, err
	}
	if k.half != nil {
		return soonest, ErrHalf
	}
	return soonest, nil
}

// SetScale changes the scale of the site, as Timing's does. It waits for the acts that the nodes are being told and for the end
// of a Hold, and others wait for it. An act that waits and is nearer than the lead afterwards is moved to the first instant that
// every node can meet.
func (k *Keeper) SetScale(ctx context.Context, scale float64) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.await(ctx, func() bool { return !k.gate.shut() }); err != nil {
		return err
	}
	k.gate.rescaling = true
	if err := k.await(ctx, func() bool { return k.gate.acts == 0 }); err != nil {
		k.gate.rescaling = false
		k.gate.eased.Broadcast()
		return err
	}
	k.mu.Unlock()
	err := k.timing.SetScale(ctx, scale)
	k.mu.Lock()
	k.gate.rescaling = false
	k.gate.newest = time.Time{}                   // or a lead at a high scale would hold up a low one for long
	k.waiting.delay(k.timing.Now().Add(k.lead())) // which wakes all, whatever waits
	return err
}

// Hold stops the keeper: it reads no node and tells it nothing, and no act changes a fact, until Restore or Release. It returns
// once nothing is under way any more.
func (k *Keeper) Hold() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for k.gate.rescaling {
		k.gate.eased.Wait()
	}
	k.gate.stopped = true
	for _, n := range k.nodes {
		poke(n.wake) // which ends the question that is held there
	}
	for k.gate.acts > 0 || k.gate.passes > 0 {
		k.gate.eased.Wait()
	}
}

// Part has what is kept say that the site is half restored, until Restore or Release: the nodes are given their parts from now
// on, and a keeper that is killed meanwhile leaves them of two instants.
func (k *Keeper) Part() {
	k.mu.Lock()
	k.parting = true
	k.mu.Unlock()
	k.store(false)
}

// Release ends a Hold. Where half is not nil the keeper reads its nodes again, and yet tells them nothing and takes no act, until
// a Restore: they do not belong together.
func (k *Keeper) Release(half map[string]string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.release(half)
	if k.above != nil {
		for name := range k.above.parts {
			k.above.to.Say(name, Word{Over: &Over{k.above.hold, half}})
		}
	}
}

// release requires k.mu.
func (k *Keeper) release(half map[string]string) {
	k.half, k.parting = half, false
	poke(k.dirt)
	k.goOn()
}

// goOn requires k.mu.
func (k *Keeper) goOn() {
	k.gate.stopped = false
	for _, n := range k.nodes {
		poke(n.wake)
	}
	poke(k.stir)
	k.gate.eased.Broadcast()
}

// enter says whether a node may be read and told now, and holds off a Hold until passed.
func (k *Keeper) enter() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.gate.stopped {
		k.gate.passes++
	}
	return !k.gate.stopped
}

// passed ends what enter began.
func (k *Keeper) passed() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.gate.passes--
	k.gate.eased.Broadcast()
}
