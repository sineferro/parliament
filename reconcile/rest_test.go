// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"maps"
	"slices"
)

// unanswering says whether a node gives no answer to an act. It is then read at the pace, and told up to that act each time.
func unanswering(n *node) bool {
	for _, e := range n.errands {
		if e.reply == noReply {
			return true
		}
	}
	return false
}

// leftOut is what is wanted of nodes that have had time to be told it, and were not. A node that holds a question is read again
// only for what happens there or once it is woken, so one of these at rest is one that nothing would tell.
func (k *Keeper) leftOut() (all []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.gate.stopped || k.gate.acts > 0 || k.half != nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(k.nodes)) {
		n := k.nodes[name]
		if !n.known || n.lost || n.tries > 0 || n.acts > 0 || n.contested || unanswering(n) {
			continue
		}
		if k.model.Outdated(name) {
			all = append(all, name+" has yet to confirm its AC")
		}
		for _, key := range inOrder(k.wants[name]) {
			t, e := k.wants[name][key], n.errands[key]
			if !n.out(t) && !n.holds(key, t) && (e == nil || !e.over()) && !k.early(n, t) {
				all = append(all, name+" "+key+"="+t.text)
			}
		}
		for _, a := range k.asides(n) {
			if e := n.errands[a.key]; !a.held && (e == nil || !e.over()) {
				all = append(all, name+" "+a.key+"="+a.text)
			}
		}
	}
	return all
}
