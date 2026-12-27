// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"
	"time"
)

// errand is all that the keeper has under way for one key of one node. The zero errand is of a key that holds what it should.
type errand struct {
	due   due
	by    int // the act that had to wait by which the target came to be so, 0 for none, until the node holds it
	reply reply

	flying int    // the acts under way together with other nodes'
	landed uint64 // the node's read that was under way when the last of those was over, which may not show it. 0 for none

	apart time.Time // since when it has not held the target, by the base clock, zero while it does

	// The repairs of the key within a contestedWithin, by the base clock.
	repairs    int
	since      time.Time // the first of them
	repairedAt time.Time // the last
}

// Whoever changes a key once, or now and then, has it put right at once. One that is changed back this often is somebody else's
// target too, as another site's that has the same node, and is then put right at a slower pace, as that never ends.
const (
	contestedRepairs = 10
	contestedWithin  = 10 * time.Second
	contestedPause   = time.Second
)

// repaired is for a node that was told its target again, and says whether that is often.
func (e *errand) repaired(now time.Time) (often bool) {
	if e.repairs == 0 || now.Sub(e.since) > contestedWithin {
		e.repairs, e.since = 0, now
	}
	e.repairs++
	e.repairedAt = now
	return e.repairs >= contestedRepairs
}

// due is whether the node is still to be told of its target.
type due int

const (
	notDue      due = iota // it was told, so telling it again is a repair
	dueAlone               // its next read tells it
	dueTogether            // it is told at one instant with all others
)

// reply is how a node took being told its target, where it does not hold it.
type reply int

const (
	untold   reply = iota
	noReply        // told, and nothing came back
	saidDone       // the node said that it did it
	stuck          // and yet it is not so. The key's next change ends this
	saidNo         // nothing ends this but another run, life or target
)

// retarget is for a target that is another, by the act of that number.
func (e *errand) retarget(by int) { e.due, e.by, e.reply = dueTogether, by, untold }

// begun is for a node that began, as another run or life may have, and so has yet to be told.
func (e *errand) begun(wanted bool) {
	e.reply = untold
	if wanted {
		e.due = dueAlone
	}
}

// done is for a node that said that it did what it was told.
func (e *errand) done() { e.due = notDue }

// refused is for a node that will not have what it was told.
func (e *errand) refused() { e.due, e.reply = notDue, saidNo }

// changed is for a key that is no longer as the node had it when it was told, so that it may be told again.
func (e *errand) changed() {
	if e.reply != saidNo {
		e.reply = untold
	}
}

// held is for a node that was read to hold its target.
func (e *errand) held() { e.due, e.by = notDue, 0 }

// over says whether the node is not to be told again as things are.
func (e *errand) over() bool { return e.reply == stuck || e.reply == saidNo }

// takeOff is for an act that is on its way together with others.
func (e *errand) takeOff() { e.flying++ }

// land is for an act that is over while the node's read of that number was the last to begin.
func (e *errand) land(read uint64) {
	e.flying--
	e.landed = read
}

// unseen says whether an act is under way, or was over too late for a read to show it.
func (e *errand) unseen(read uint64) bool { return e.flying > 0 || e.landed != 0 && read <= e.landed }

// errand is the node's for a key. It requires Keeper.mu.
func (n *node) errand(key string) *errand {
	e := n.errands[key]
	if e == nil {
		e = new(errand)
		n.errands[key] = e
	}
	return e
}

// unseen says whether the last read may not show yet what the keeper did to a key, or to the AC that all else goes by.
func (n *node) unseen(key string) bool {
	return n.errand(key).unseen(n.shownBy) || n.unseenAC()
}

func (n *node) unseenAC() bool {
	return slices.ContainsFunc(n.acKeys, func(key string) bool { return n.errand(key).unseen(n.shownBy) })
}

// forgetFeeds has the node be told of each of its feeds anew.
func (n *node) forgetFeeds() {
	clear(n.fed)
	n.begins++
}

// errandsOf is the keys of the node's errands that are so, in the order in which it is told them.
func (n *node) errandsOf(is func(*errand) bool) []string {
	some := map[string]bool{}
	for key, e := range n.errands {
		if is(e) {
			some[key] = true
		}
	}
	return inOrder(some)
}
