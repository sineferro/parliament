// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"
	"time"

	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/events"
)

// aside is what a node should hold that is no shared fact, and so has no instant: its share, what the site's plant
// gives it, and the cards that sit in it. It is told by the node's own goroutine as readings come.
type aside struct {
	order
	held bool // the node holds it, or what is near enough
}

// asides is all of a node's. It requires k.mu.
func (k *Keeper) asides(n *node) []aside {
	all := k.cardAsides(n)
	if t, held := k.shareTarget(n); t.key != "" {
		all = append(all, aside{t, held})
	}
	for _, in := range k.inputs[n.enclosure] {
		all = append(all, n.inputAside(in, inputDigits))
	}
	return all
}

// stands says whether an order is still what its key should hold. How a node took an aside stands for the next.
func (k *Keeper) stands(enclosure string, o order) bool {
	return k.wants[enclosure][o.key] == o.target || k.takesInput(enclosure, o.key) ||
		slices.ContainsFunc(k.cards[enclosure], func(c occupant) bool {
			part, _, _ := statekey.Key(o.key).Identity()
			return c.part == part
		})
}

// asideOrders is what a node is to be told of its asides after a read. It requires k.mu.
func (k *Keeper) asideOrders(n *node, now time.Time) []order {
	var orders []order
	for _, a := range k.asides(n) {
		e := n.errand(a.key)
		switch {
		case a.held, e.over(), a.repair && n.contested && k.base.Now().Sub(e.repairedAt) < contestedPause:
		case e.reply == saidDone:
			e.reply = stuck
			k.log.Append(events.Event{At: now, Kind: events.Refused, Enclosure: n.enclosure, Key: a.key, Value: a.text})
		default:
			orders = append(orders, a.order)
		}
	}
	return orders
}

// showAsides adds those that the node will not be told again to what is shown of it. One that is on its way is no difference. It
// requires k.mu.
func (k *Keeper) showAsides(n *node, e *Enclosure) {
	for _, a := range k.asides(n) {
		if n.known && !a.held && n.errand(a.key).over() {
			e.Differs = append(e.Differs, Difference{Key: a.key, Has: n.state[a.key].Text, Wants: a.text, Refused: true})
		}
	}
}
