// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
)

// order is a node being told its target for a key.
type order struct {
	key string
	target
	by     int  // errand's
	repair bool // it was told before
}

// compare is what the node is to be told after a read. It requires k.mu.
func (k *Keeper) compare(n *node, now time.Time) []order {
	if k.half != nil {
		return nil
	}
	var orders []order
	calm := true
	for _, key := range inOrder(k.wants[n.enclosure]) {
		t := k.wants[n.enclosure][key]
		e := n.errand(key)
		if n.out(t) {
			e.apart = time.Time{}
			continue
		}
		held := n.holds(key, t)
		if held {
			e.apart = time.Time{}
		} else if e.apart.IsZero() {
			e.apart = n.answeredAt
		}
		if n.unseen(key) || k.early(n, t) {
			calm = false
			continue
		}
		if held {
			e.held()
			continue
		}
		if e.due == dueTogether {
			calm = false
			k.unsent = true // it was due while the node was lost
			poke(k.stir)
			continue
		}
		switch e.reply {
		case saidNo, stuck:
		case saidDone:
			e.reply = stuck
			k.log.Append(events.Event{At: now, Kind: events.Refused, Enclosure: n.enclosure, Key: key, Value: t.text,
				ActID: e.by})
		default:
			if n.contested && e.due == notDue && k.base.Now().Sub(e.repairedAt) < contestedPause {
				calm = false
				continue
			}
			orders = append(orders, order{key: key, target: t, by: e.by, repair: e.due == notDue})
		}
	}
	orders = append(orders, k.asideOrders(n, now)...)
	if calm && len(orders) == 0 {
		n.calm = n.reads
	}
	return orders
}

// early says whether a target is of a link whose other end joins and was not read yet. A site that starts would otherwise take
// each of its links down and up again. It requires k.mu.
func (k *Keeper) early(n *node, t target) bool {
	if t.of != ofWidth && t.of != ofCable && t.of != ofFarEnd {
		return false
	}
	if out, known := k.model.LeadsOut(n.enclosure, t.part); out {
		return !known
	}
	name := k.model.Peer(n.enclosure, t.part)
	if k.above.of(name) != nil {
		return !k.knows(name)
	}
	peer := k.nodes[name]
	return peer != nil && !peer.known && !peer.lost
}

// mostHalved is how many refused groups are halved after one read of a node, as one that refuses every link would else go unread
// for long. It is more than it takes to come down to one link of nodeapi.MaxLinks, so that each read finds some.
const mostHalved = 16

// carryOut has the node do acts, up to the first that it does not answer. The next read asks for the rest.
func (k *Keeper) carryOut(ctx context.Context, n *node, orders []order) {
	k.mu.Lock()
	all := groups(orders, n.alone)
	k.mu.Unlock()
	halved := 0
	for _, group := range all {
		if !k.carryOutGroup(ctx, n, group, &halved) {
			return
		}
	}
}

// carryOutGroup has the node do one act, and says whether it answered. A refusal does not say which link it is for, so the halves
// are asked for then, until that is known. Past mostHalved the next read asks for them.
func (k *Keeper) carryOutGroup(ctx context.Context, n *node, group []order, halved *int) bool {
	at := k.timing.Now()
	err := nodeapi.Tell(ctx, k.base, k.limit(), func(ctx context.Context) error { return n.api.Do(ctx, one(group)) })
	if ctx.Err() != nil {
		return false
	}
	if half := len(group) / 2; half > 0 && isRefusal(err) {
		if *halved++; *halved > mostHalved {
			return true
		}
		return k.carryOutGroup(ctx, n, group[:half], halved) && k.carryOutGroup(ctx, n, group[half:], halved)
	}
	for _, o := range group {
		k.heard(n, o, at, err)
	}
	return err == nil || isRefusal(err)
}

// heard makes known what a node made of an order at an instant.
func (k *Keeper) heard(n *node, o order, at time.Time, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.nodes[n.enclosure] != n {
		return
	}
	n.heardFeed(o, err)
	k.below.changed(n.enclosure)
	ev := events.Event{At: at, Kind: events.Reasserted, Enclosure: n.enclosure, Key: o.key, Value: o.text}
	if isOut(err) {
		return
	}
	if isRefusal(err) {
		k.refused(n, o)
		ev.Kind, ev.ActID = events.Refused, o.by
		k.log.Append(ev)
		return
	}
	// An act without an answer may have been done, so it is told of as well, but not each time that it is tried.
	e := n.errand(o.key)
	if o.repair && e.reply != noReply {
		k.log.Append(ev)
		if e.repaired(k.base.Now()) && !n.contested {
			n.contested = true
			k.log.Append(events.Event{At: at, Kind: events.Contested, Enclosure: n.enclosure, Key: o.key})
		}
	}
	if !k.stands(n.enclosure, o) {
		return
	}
	if err != nil {
		e.reply = noReply
		return
	}
	e.reply = saidDone
	e.done()
	if o.act.Name == actReplace {
		k.reseated(n, o.part)
	}
}

// refused remembers that the node will not have it, unless something else is wanted by now. It requires k.mu.
func (k *Keeper) refused(n *node, o order) {
	n.alone[o.key], k.refusers[n] = true, true
	if k.stands(n.enclosure, o) {
		n.errand(o.key).refused()
	}
}

// isRefusal says whether the node will not do an act, as it said or as its API has none such.
func isRefusal(err error) bool {
	var refusal *nodeapi.Refusal
	return errors.As(err, &refusal) || errors.Is(err, nodeapi.ErrNoAct)
}

// isOut says whether a node refused an act for that the part is out, which the next read shows.
func isOut(err error) bool {
	var refusal *nodeapi.Refusal
	return errors.As(err, &refusal) && refusal.Reason == "absent"
}
