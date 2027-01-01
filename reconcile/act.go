// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// moveTime is the site time that a plug is out on its way to another port. Whoever watches a port that has another neighbour at
// once would take it to have two.
const moveTime = 2 * time.Second

// Act changes a shared fact at an instant of site time, zero for as soon as may be, which is also what one too near becomes. Then
// it returns once the nodes were told, and else at once. One that is for an instant has a number, also where that was too near.
// What a node made of it is an event and no error. ctx is that of telling the nodes: the fact stays changed where it ends.
func (k *Keeper) Act(ctx context.Context, at time.Time, a facts.Act) (Waiting, error) {
	if err := k.check(a); err != nil {
		return Waiting{}, err
	}
	var all sent
	w, waits, err := k.admit(ctx, at, Waiting{Act: a}, func(w *Waiting) { w.At, all = k.change(w.At, *w) })
	if err == nil && !waits {
		k.together(ctx, w.At, all, []Waiting{w})
	}
	return w, err
}

func (k *Keeper) check(a facts.Act) error {
	if a.Plugged != nil {
		return facts.ErrValue // each move leads to its own
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := k.model.Check(a); err != nil {
		return err
	}
	if l := a.Link; l != nil && l.To != nil && k.networks != nil && !k.networks.Reaches(l.Link, *l.To) {
		return ErrPort
	}
	if k.above.leaves(k.model, a) {
		return ErrOtherPart
	}
	if a.Enclosure == nil || !a.Enclosure.Out {
		return nil
	}
	for name := range k.site.Enclosures {
		for in := name; in != ""; in = k.site.Enclosures[in].In {
			if kind := k.site.Kinds[k.site.Enclosures[name].Kind]; in == a.Enclosure.Enclosure && len(kind.External()) == 0 {
				return ErrNoFeed
			}
		}
	}
	return nil
}

// Lead is how far ahead of its instant an act must be known for every node to be in time, by the most that any may have to do and
// by how long it takes to save the act before.
func (k *Keeper) Lead() time.Duration {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.lead()
}

// lead requires k.mu.
func (k *Keeper) lead() time.Duration {
	alone := 0
	for n := range k.refusers {
		if len(n.alone) == 0 || k.nodes[n.enclosure] != n {
			delete(k.refusers, n)
			continue
		}
		alone = max(alone, len(n.alone))
	}
	saving := time.Duration(0)
	if len(k.saves) > 0 {
		saving = min(2*slices.Max(k.saves), maxSaving)
	}
	lead := max(k.timing.Lead(k.most+alone), k.above.lead(k.timing.Scale()))
	return lead + time.Duration(float64(saving)*k.timing.Scale())
}

// ripe changes the facts by the acts of the next instant that wait if its lead has come, or none for what is unsent, and gives
// what change does, and the acts of that instant, which have begun. The gate counts each of those on nodes and networks, and all
// others as one. Else it says how long to sleep, which is negative where there is no need to.
func (k *Keeper) ripe() (at time.Time, all sent, acts []Waiting, wait time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	now, lead, scale := k.timing.Now(), k.lead(), k.timing.Scale()
	if k.gate.shut() || k.half != nil {
		return at, sent{}, nil, 0
	}
	at = now.Add(lead)
	if next, is := k.waiting.first(); is {
		if left := next.Sub(at); left <= 0 {
			at = next
		} else if scale > 0 {
			// Never longer than a read's pace: the lead may grow meanwhile, and nobody says so here.
			wait = time.Duration(math.Ceil(min(float64(left)/scale, float64(k.pace.Every))))
		}
	}
	if k.gate.crowded(at) {
		// The end of what is under way wakes Run. Where the lead has shrunk time alone may do too, and nobody says so.
		if scale > 0 {
			wait = k.pace.Every
		}
		return at, sent{}, nil, wait
	}
	acts = k.waiting.take(at)
	if len(acts) == 0 && !k.unsent {
		return at, sent{}, nil, wait
	}
	k.begun = append(k.begun, acts...)
	shared := onFacts(acts)
	at, all = k.change(at, shared...)
	k.gate.acts += 1 + len(acts) - len(shared)
	return at, all, acts, -1
}

func onFacts(acts []Waiting) []Waiting {
	return slices.DeleteFunc(slices.Clone(acts), func(w Waiting) bool { return w.Operator != nil || w.Network != nil })
}

// sent is what is on its way ahead of its instant: to nodes, by enclosure, and to parts of the site, each with what is closed
// once its nodes were told or nothing is heard of it.
type sent struct {
	nodes map[string]toNode
	parts []<-chan struct{}
}

// toNode has the orders of each act apart.
type toNode struct {
	n      *node
	begins int // the node's then
	groups [][]order
}

// change changes the facts by acts of one instant, or of the gate's next where that is later, and gives what the nodes are to be
// told for it, and for what followed from the readings since. It requires k.mu.
func (k *Keeper) change(at time.Time, acts ...Waiting) (time.Time, sent) {
	at = k.gate.next(at)
	k.settleReadings()
	if k.unsent {
		k.sayFacts(0)
	}
	for _, w := range acts {
		if moved := k.model.Moves(w.Act); moved != nil {
			k.wait(Waiting{At: at.Add(moveTime), Act: facts.Act{Plugged: &facts.PluggedAct{Links: moved}}})
		}
		if (w.Act.Feed != nil || w.Act.Loop != nil) && !w.Act.Plant {
			k.turn++
		}
		changes, _ := k.model.Apply(w.Act) // Act has seen to its errors
		k.settle(changes, instant{at: at}, w.ID)
		k.sayFacts(w.ID)
	}
	out := k.due(at)
	out.parts = k.sayAt(at)
	return at, out
}

// due takes what is due to the nodes together. It requires k.mu.
func (k *Keeper) due(at time.Time) sent {
	k.unsent = false
	out := sent{nodes: map[string]toNode{}}
	for name, n := range k.nodes {
		if !n.known || n.lost || n.calm > 0 { // a calm node has nothing due
			continue
		}
		var orders []order
		due := n.errandsOf(func(e *errand) bool { return e.due == dueTogether })
		for _, key := range due {
			t, e := k.wants[name][key], n.errand(key)
			e.due = dueAlone
			switch v := n.state[key]; {
			case n.out(t):
				// Its next read tells it, once the part is back.
			case v.Validity == "" && n.holds(key, t) && !n.unseen(key):
				// A site that starts would else tell every node each of its links.
			default:
				e.takeOff()
				orders = append(orders, order{key: key, target: t, by: e.by})
			}
		}
		if len(orders) > 0 {
			to := toNode{n, n.begins, groups(orders, n.alone)}
			n.acts += len(to.groups)
			out.nodes[name] = to
		} else if len(due) > 0 {
			poke(n.wake) // it may rest, and holds what it should: a read is to see that
		}
	}
	return out
}

// together has the nodes do what change gave for acts, which the gate counts, and makes known what they made of it.
func (k *Keeper) together(ctx context.Context, at time.Time, all sent, by []Waiting) {
	k.store(false)
	acts := map[string][]nodeapi.Act{}
	for name, to := range all.nodes {
		for _, group := range to.groups {
			acts[name] = append(acts[name], one(group))
		}
	}
	var results []timing.Result
	if len(acts) > 0 {
		results = k.timing.Together(ctx, at, acts)
	}
	for _, told := range all.parts {
		select {
		case <-told:
		case <-ctx.Done():
		}
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	k.actOver(by...)
	for name, to := range all.nodes {
		k.below.changed(name)
		for _, group := range to.groups {
			for _, o := range group {
				to.n.errand(o.key).land(to.n.reads)
			}
		}
		to.n.acts -= len(to.groups)
		poke(to.n.wake)
	}
	for _, r := range results { // in the order of each node's acts
		to := all.nodes[r.Enclosure]
		group := to.groups[0]
		all.nodes[r.Enclosure] = toNode{to.n, to.begins, to.groups[1:]}
		if k.nodes[r.Enclosure] != to.n {
			continue
		}
		k.listed(r)
		if r.At.IsZero() {
			r.At = at
		}
		if isRefusal(r.Err) && len(group) > 1 {
			// None of them was done, and which it is for shows as the next read tells them.
			if !isOut(r.Err) {
				k.log.Append(events.Event{At: r.At, Within: duration.Of(r.Within), Kind: events.Refused,
					Enclosure: r.Enclosure, Key: group[0].act.Name})
			}
			continue
		}
		for _, o := range group {
			if to.begins == to.n.begins {
				to.n.heardFeed(o, r.Err)
			}
			k.became(ctx, to.n, o, r)
		}
	}
}

// became notes what a node made of an act for an instant. It requires k.mu.
func (k *Keeper) became(ctx context.Context, n *node, o order, r timing.Result) {
	e := events.Event{At: r.At, Within: duration.Of(r.Within), Enclosure: r.Enclosure, Key: o.key, ActID: o.by}
	switch {
	case isOut(r.Err):
		return
	case isRefusal(r.Err):
		k.refused(n, o)
		e.Kind, e.Value = events.Refused, o.text
	case r.Err != nil && ctx.Err() != nil:
		k.cutShort = true
		return // it was not the node that gave up
	case errors.Is(r.Err, timing.ErrNotJoined):
		return // it refused the scale, and so was not asked
	case r.Err != nil:
		e.Kind, e.Value = events.Missed, o.text
	default:
		if k.wants[r.Enclosure][o.key] == o.target {
			n.errand(o.key).done()
		}
		if r.Late == 0 {
			return
		}
		e.Kind, e.Value = events.Late, events.Measured(r.Late).String()
	}
	k.log.Append(e)
}
