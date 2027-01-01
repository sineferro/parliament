// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"time"

	"github.com/sineferro/tyto/nodeapi"
)

// A node whose last read left nothing to do is not asked again until something happens: a question is held there, until the
// machine changes, or something is wanted of the node that it may not know, or the wait is over.

// hold is how long a question is held at a node that last took rtt to answer. The node has what is left of limit to answer in,
// so that one that stands still is found as soon as by any other read. It is not above 0 for a node that is too slow for any.
func hold(limit, rtt time.Duration) time.Duration {
	return min((limit * 3 / 5).Round(time.Millisecond), (limit - 2*rtt).Truncate(time.Millisecond))
}

// rest holds questions at a node while it may, and returns when the node is to be read.
func (k *Keeper) rest(ctx context.Context, n *node, checked *time.Time) {
	for ctx.Err() == nil {
		from, settled := k.settled(n)
		wait := hold(k.limit(), n.rtt)
		if !settled || wait <= 0 || !k.question(ctx, n, from, wait, checked) {
			return
		}
	}
}

// heard is how far a node's changes are known.
type heard struct {
	seq  uint64
	mark string
}

// settled says whether nothing is under way for a node that would take another read, and what was known of it then. A restore
// may make it another right after that.
func (k *Keeper) settled(n *node) (heard, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return heard{n.seq, n.mark}, k.nodes[n.enclosure] == n && !k.gate.stopped && n.known && !n.lost && n.tries == 0 &&
		n.calm == n.reads && !n.unlisted && !n.awaits && !k.model.Outdated(n.enclosure) && !k.restless(n)
}

// restless says whether a node is yet to be told of an aside, which may be so without anything new in its machine. It requires
// k.mu.
func (k *Keeper) restless(n *node) bool {
	for _, a := range k.asides(n) {
		if !a.held && !n.errand(a.key).over() {
			return true
		}
	}
	return false
}

// question holds one question at a node, looking at its clock meanwhile when that is due. It says whether nothing happened in all
// the time of it, so that the node need not be read.
func (k *Keeper) question(ctx context.Context, n *node, from heard, wait time.Duration, checked *time.Time) (quiet bool) {
	asking, end := context.WithCancel(ctx)
	defer end()
	type answer struct {
		changes nodeapi.Changes
		err     error
	}
	got := make(chan answer, 1)
	began := k.base.Now()
	go func() {
		c, err := nodeapi.Ask(asking, k.base, k.limit(), func(ctx context.Context) (nodeapi.Changes, error) {
			return n.api.ChangesWait(ctx, from.seq, from.mark, wait)
		})
		got <- answer{c, err}
	}()
	for {
		check := k.base.NewTimer(max(checkEvery-k.base.Now().Sub(*checked), time.Millisecond))
		select {
		case a := <-got:
			check.Stop()
			c := a.changes
			switch {
			case ctx.Err() != nil:
				return false
			case a.err != nil:
				k.unanswered(n, a.err)
				k.sleep(ctx, k.pace.Every, n.wake) // its tries are as far apart as those of reads
				return false
			// One that ends early with nothing to show may be of a restore.
			case len(c.Changes) > 0 || !c.Whole || c.More || c.Mark != from.mark || k.base.Now().Sub(began) < wait:
				return false
			}
			k.stillThere(n)
			k.checkClock(ctx, n, checked)
			return true
		case <-check.C():
			k.checkClock(ctx, n, checked)
		case <-n.wake:
			check.Stop()
			end()
			<-got
			return false
		}
	}
}

// stillThere is for a node that said that nothing happened.
func (k *Keeper) stillThere(n *node) {
	now, answered := k.timing.Now(), k.base.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.nodes[n.enclosure] == n && !n.lost {
		n.lastRead, n.answeredAt = now, answered
	}
}

// wakeRestless wakes those that rest and are yet to be told something by what changed elsewhere.
func (k *Keeper) wakeRestless() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	for _, n := range k.nodes {
		if n.known && !n.lost && n.calm == n.reads && (k.model.Outdated(n.enclosure) || k.restless(n)) {
			poke(n.wake)
		}
	}
}

// watchMoves calls wakeRestless as things change, once for all that change within a pace.
func (k *Keeper) watchMoves(ctx context.Context) {
	for ctx.Err() == nil {
		k.sleep(ctx, 0, k.moved)
		k.wakeRestless()
		k.sleep(ctx, k.pace.Every, nil)
	}
}
