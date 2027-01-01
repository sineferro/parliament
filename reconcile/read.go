// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
)

// mostPages is how many answers with more behind them a node may give in a row. Until there is no more, it is then read whole at
// the usual pace.
const mostPages = 4

// needs are the calls of a node that the site cannot do without: a tyto of before some of them does not suit it.
var needs = []string{nodeapi.MachineLinks, nodeapi.MachineInputs, nodeapi.SnapshotTake, nodeapi.MachineIdentity,
	nodeapi.RestoreCheck}

// needsTyto is the first tyto that has all that a site needs.
const needsTyto = "v0.18.0"

// The values of Back and Gap: what the node is since it was last read, "" for the same.
const (
	NewRun  = "new-run"
	NewLife = "new-life"
)

// reading is what one read gave.
type reading struct {
	whole   bool
	behind  bool // the node had later changes than those that it gave
	seed    string
	life    int
	seq     uint64
	last    time.Time // node.last
	anew    bool      // it is another run than the last read's
	changes []change
	machine nodeapi.Machine // where the read was of all of it
	noScale bool            // the node refused the site's scale
	wrong   map[string]uint64
	mark    string

	renumbered bool // a part may have other numbers than at the last read
}

// more says that the node has more to give at once.
func (r reading) more() bool { return r.behind && !r.whole }

// change is one of a followed key, in site time.
type change struct {
	nodeapi.Change
	at     time.Time
	within time.Duration
}

func (k *Keeper) look(ctx context.Context, n *node) (reading, error) {
	suits := func() error {
		return needed(nodeapi.Tell(ctx, k.base, k.limit(), func(ctx context.Context) error { return n.api.Suits(ctx, needs...) }))
	}
	begins := !n.known || n.lost
	if begins {
		if err := suits(); err != nil {
			return reading{}, err
		}
	}
	// The change that was the last is asked for again: a node that was given its seed has the same one in its next run, and may
	// have come as far, but not at the same time.
	from := max(n.seq, 1) - 1
	began := k.base.Now()
	c, err := nodeapi.Ask(ctx, k.base, k.limit(), func(ctx context.Context) (nodeapi.Changes, error) {
		return n.api.ChangesWait(ctx, from, "", 0) // which refuses a node that cannot wait
	})
	if err != nil {
		return reading{}, needed(err)
	}
	n.rtt = k.base.Now().Sub(began)
	// Where a run begins after this, the next read finds that.
	r := reading{whole: true, renumbered: n.known, behind: c.More, seed: c.Seed, anew: n.known && c.Seed != n.seed,
		wrong: c.Wrong, mark: c.Mark}
	join := begins || r.anew || c.Life != n.life
	if n.known && !r.anew && c.Life == n.life {
		last, seq := n.last, n.seq
		listed := len(c.Changes) > 0 && c.Changes[0].Seq == n.seq
		switch {
		case c.Whole && listed:
			last, c.Changes = c.Changes[0].At, c.Changes[1:]
			r.anew = !n.last.IsZero() && !last.Equal(n.last)
		case c.Whole && !n.last.IsZero(): // it was listed, and no longer is
			r.anew = true
		case !c.Whole:
			m, err := nodeapi.Ask(ctx, k.base, k.limit(), n.api.Machine)
			if err != nil {
				return reading{}, err
			}
			r.anew = m.Life == n.life && m.Seq < n.seq
		}
		// The change that is asked for again takes room. Where the next instant then does not fit, no answer ever gives it.
		stuck := c.More && len(c.Changes) == 0
		if join = join || r.anew; !join && c.Whole && !stuck && (!r.behind || n.pages < mostPages) {
			if c.Seq < n.seq || c.Seq == n.seq && len(c.Changes) > 0 {
				return reading{}, nodeapi.ErrNoAnswer
			}
			if len(c.Changes) > 0 {
				// A node may count more changes than it lists, and only one that is listed can be asked for again.
				newest := c.Changes[len(c.Changes)-1]
				last, seq = newest.At, newest.Seq
			}
			return reading{seed: n.seed, life: n.life, seq: seq, last: last, behind: r.behind, wrong: r.wrong, mark: r.mark,
				changes: k.followed(n, c.Changes), renumbered: slices.ContainsFunc(c.Changes, ofANumber)}, nil
		}
	}
	if r.anew && !begins { // it may be of another tyto
		if err := suits(); err != nil {
			return reading{}, err
		}
	}
	if join {
		err := k.timing.Join(ctx, n.enclosure, n.api)
		if r.noScale = isRefusal(err); err != nil && !r.noScale {
			return reading{}, err
		}
	}
	m, err := nodeapi.Ask(ctx, k.base, k.limit(), n.api.Machine)
	if err != nil {
		return reading{}, err
	}
	if !join && m.Life != n.life {
		return reading{}, nodeapi.ErrNoAnswer // it began meanwhile, and timing does not know it
	}
	r.life, r.seq, r.machine = m.Life, m.Seq, m
	r.changes = k.followed(n, differences(n, m))
	return r, nil
}

// needed adds to the error of a tyto that is too old which one would do.
func needed(err error) error {
	if errors.Is(err, nodeapi.ErrTooOld) {
		return fmt.Errorf("%w (the site needs tyto %s or later)", err, needsTyto)
	}
	return err
}

// ofANumber says whether a change is of what tells a part from another.
func ofANumber(c nodeapi.Change) bool {
	part, _, _ := statekey.Key(c.Key).Identity()
	return part != ""
}

// differences is what must have changed for the node to hold what m does.
func differences(n *node, m nodeapi.Machine) []nodeapi.Change {
	var all []nodeapi.Change
	keys := maps.Clone(n.follows)
	for _, state := range []map[string]nodeapi.Value{n.state, m.State} {
		for key := range state {
			if n.of(key) {
				keys[key] = true
			}
		}
	}
	for key := range keys {
		was, had := n.state[key]
		if v, has := m.State[key]; v != was || has != had {
			all = append(all, nodeapi.Change{Seq: m.Seq, At: m.Now, Key: key, Value: v, Gone: !has})
		}
	}
	slices.SortFunc(all, func(a, b nodeapi.Change) int {
		if a.Key < b.Key {
			return -1
		}
		return 1
	})
	return all
}

func (k *Keeper) followed(n *node, all []nodeapi.Change) []change {
	var out []change
	for _, c := range all {
		if n.of(c.Key) {
			at, within := k.timing.Site(n.enclosure, c.At)
			if at.IsZero() {
				at = k.timing.Now() // timing has no offset for a node that refused the scale
			}
			out = append(out, change{c, at, within})
		}
	}
	return out
}

// take makes a read known: to the log, the model and those that follow from it. It gives what the node is to be told.
func (k *Keeper) take(n *node, r reading) []order {
	now, answered := k.timing.Now(), k.base.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.nodes[n.enclosure] != n {
		return nil
	}
	first := !n.known
	if r.renumbered {
		n.hardware++
	}
	if first || n.lost || n.life != r.life || r.renumbered {
		k.recable()
	}
	if first || r.anew {
		k.begunWith(n, r.machine)
	}
	n.awaits = k.awaitsCard(n)
	k.returned(n, r, now)
	n.known, n.lost, n.failure, n.tries, n.refused, n.answeredAt = true, false, nil, 0, 0, answered
	if n.pages++; !r.behind {
		n.pages = 0
	}
	n.seed, n.life, n.seq, n.last, n.lastRead, n.mark = r.seed, r.life, r.seq, r.last, now, r.mark
	n.unlisted = r.whole
	if r.whole || r.renumbered || len(r.changes) > 0 {
		poke(k.moved)
	}

	k.judge(n, r.wrong, now)

	source := events.Source{Incarnation: n.incarnation, Life: n.life}
	fresh, shown := false, instant{at: now}
	for i, c := range r.changes {
		n.set(c.Change)
		key := c.Key
		if of := statekey.Key(key).Parts(); of.Class == statekey.RegionKey && of.Name == statekey.LinkSet {
			key = widthKey(of.Owner)
		}
		n.errand(key).changed()
		if key == keyPower {
			for _, feed := range n.acKeys {
				n.errand(feed).changed()
			}
		}
		if !first && !n.silent[c.Key] {
			source.Seq = c.Seq
			k.log.Append(events.Event{At: c.at, Within: duration.Of(c.within), Kind: events.Change,
				Enclosure: n.enclosure, Source: source, Key: c.Key, Value: n.textOf(c.Key)})
		}
		// What changed at one instant is one reading, or the model would see states that never were.
		fresh = fresh || slices.Contains(k.keys[n.enclosure], c.Key)
		if fresh && !r.whole && (i+1 == len(r.changes) || !r.changes[i+1].At.Equal(c.At)) {
			shown = instant{c.at, c.within}
			k.learn(n, shown)
			fresh = false
		}
	}
	if r.whole {
		k.learn(n, instant{at: now})
	}
	k.identify(n)
	if r.more() {
		return nil
	}
	n.shownBy = n.reads
	if k.model.Outdated(n.enclosure) && k.tookAC(n) {
		poke(k.dirt)
		k.journal(Learnt{Enclosure: n.enclosure, Confirmed: true}, shown)
		k.settle(k.model.Confirm(n.enclosure), shown, 0)
	}
	if k.half == nil && !r.whole && len(r.changes) == 0 && n.calm == n.reads-1 {
		// The read before left nothing to do, and nothing is new since but what others draw.
		orders := k.asideOrders(n, now)
		if len(orders) == 0 {
			n.calm = n.reads
		}
		return orders
	}
	k.below.changed(n.enclosure)
	return k.compare(n, now)
}

func (n *node) set(c nodeapi.Change) {
	if c.Gone {
		delete(n.state, c.Key)
	} else {
		n.state[c.Key] = c.Value
	}
}

// returned tells of a node that is not simply as it was left, and forgets how such a one took what it was told. It requires k.mu.
func (k *Keeper) returned(n *node, r reading, now time.Time) {
	e := events.Event{At: now, Kind: events.Back, Enclosure: n.enclosure}
	last := k.troubles.runs[n.enclosure]
	switch {
	case r.anew || last != "" && r.seed != last:
		e.Value = NewRun
	case n.known && r.life != n.life:
		e.Value = NewLife
	}
	if !n.known {
		e.Source.Incarnation = n.incarnation
	}
	if r.anew || r.seed != last {
		k.troubles.runs[n.enclosure] = r.seed
		delete(k.troubles.counted, n.enclosure)
		n.contested = false
		poke(k.dirt)
	}
	switch {
	case !n.known || e.Value != "":
		for key := range k.wants[n.enclosure] {
			n.errand(key) // so that each is told
		}
		for key, e := range n.errands {
			_, wanted := k.wants[n.enclosure][key]
			e.begun(wanted)
		}
		n.forgetFeeds()
		clear(n.alone)
	case r.whole:
		for _, e := range n.errands {
			e.changed()
		}
	}
	if r.whole && (n.known || n.lost || e.Value != "") {
		if !n.lost && e.Value == "" {
			e.Kind = events.Gap
		}
		k.log.Append(e)
	}
	if e.Value == NewRun && !n.asked {
		k.below.changed(n.enclosure)
		k.troubles.newRuns[n.enclosure] = k.log.Append(events.Event{At: now, Kind: events.NewRun, Enclosure: n.enclosure})
	}
	if e.Value == NewLife && n.levels == 0 && n.shownBy > n.leveled && k.half == nil {
		k.nodeFailed(n.enclosure, NewLife, "", now)
	}
	if r.noScale {
		k.log.Append(events.Event{At: now, Kind: events.Refused, Enclosure: n.enclosure, Key: clockRefused})
	}
}
