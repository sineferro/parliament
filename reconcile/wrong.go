// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/timing"
)

// troubles is what went wrong in nodes, or may have, until somebody accepts it. Keeper.mu guards it.
type troubles struct {
	runs    map[string]string // by enclosure, the seed of its last run that was read
	newRuns map[string]uint64 // by enclosure, the event of a new run that nobody asked for and nobody has accepted
	// By enclosure and member, how much went wrong in the last run that was read and was told of, or was of an act of this site.
	counted  map[string]map[string]uint64
	failures map[string]map[string]uint64 // by enclosure and member, the event of what went wrong that nobody has accepted
}

func newTroubles() troubles {
	return troubles{map[string]string{}, map[string]uint64{}, map[string]map[string]uint64{}, map[string]map[string]uint64{}}
}

// judge tells of what went wrong in a node since it was last told of. While one kind is not accepted it is not told of again,
// and it is once it was accepted and has grown. While acts are under way nobody knows yet which of the entries that failed were
// this site's. It requires k.mu.
func (k *Keeper) judge(n *node, wrong map[string]uint64, now time.Time) {
	if n.acts > 0 {
		return
	}
	for _, what := range slices.Sorted(maps.Keys(wrong)) {
		if _, told := k.troubles.failures[n.enclosure][what]; !told && wrong[what] > k.troubles.counted[n.enclosure][what] {
			k.count(n.enclosure, what, wrong[what])
			k.nodeFailed(n.enclosure, what, strconv.FormatUint(wrong[what], 10), now)
		}
	}
}

// listed counts an entry of a node's schedule that failed as one of this site's, which knows of it otherwise. It requires k.mu.
func (k *Keeper) listed(r timing.Result) {
	if r.Listed {
		k.count(r.Enclosure, nodeapi.ScheduleFailed, k.troubles.counted[r.Enclosure][nodeapi.ScheduleFailed]+1)
	}
}

// count requires k.mu.
func (k *Keeper) count(enclosure, what string, n uint64) {
	if k.troubles.counted[enclosure] == nil {
		k.troubles.counted[enclosure] = map[string]uint64{}
	}
	k.troubles.counted[enclosure][what] = n
	poke(k.dirt)
}

// nodeFailed requires k.mu.
func (k *Keeper) nodeFailed(enclosure, what, value string, now time.Time) {
	k.mark(enclosure, what, k.log.Append(events.Event{At: now, Kind: events.NodeFailed, Enclosure: enclosure, Key: what,
		Value: value}))
}

// mark requires k.mu.
func (k *Keeper) mark(enclosure, what string, seq uint64) {
	if k.troubles.failures[enclosure] == nil {
		k.troubles.failures[enclosure] = map[string]uint64{}
	}
	k.troubles.failures[enclosure][what] = seq
	k.below.changed(enclosure)
}
