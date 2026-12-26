// SPDX-License-Identifier: BSD-3-Clause

package timing

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sineferro/parliament/nodeapi"
)

// Result is one act on one node. At is when the node did or refused it, or when it was given up, in site time that may be off
// by Within. Late is how long after the asked instant that was, 0 for in time: a node that was told in time is given 100 ms
// of the base clock. Err is a *nodeapi.Refusal, or an nodeapi.ErrNoAnswer where the act was given up.
type Result struct {
	Enclosure string
	Act       nodeapi.Act
	At        time.Time
	Within    time.Duration
	Late      time.Duration
	Err       error
	Listed    bool // the node took the act into its schedule, and has it there as failed
}

// done is what became of an act on a node.
type done struct {
	act    nodeapi.Act
	asked  time.Time     // the instant, in the node's time
	entry  nodeapi.Entry // where the node took the act into its schedule
	err    error
	lo, hi float64 // the base clock's when the act was refused or given up, or done directly
}

func (d done) open() bool { return d.err == nil && d.entry.State == nodeapi.Pending }

// Together has every node do its acts at the instant at of site time: the first of a node's before its others, which have no
// order, and different nodes at once. An instant that has passed, or is nearer than Lead, is met as soon as it can be. It
// returns once every act was done, refused or given up, in the order of the enclosures and of their acts. Where a node gives no
// answer to an act, that act may still have been done, and those not yet sent are given up. What is still ahead when ctx ends
// is cancelled.
//
// While the site stands every act is done at once, whatever at is.
func (t *Timing) Together(ctx context.Context, at time.Time, acts map[string][]nodeapi.Act) []Result {
	names := slices.Sorted(maps.Keys(acts))
	results := make([][]Result, len(names))
	b, stands, err := t.near(ctx, at)
	if err == nil {
		defer t.leave()
	}
	var all sync.WaitGroup
	for i, name := range names {
		t.mu.Lock()
		m := t.members[name]
		t.mu.Unlock()
		all.Go(func() {
			var ds []done
			switch {
			case err != nil:
				ds = t.giveUp(nil, acts[name], ended(err))
			case m == nil:
				ds = t.giveUp(nil, acts[name], ErrNotJoined)
			case stands:
				ds = t.direct(ctx, m, acts[name])
			default:
				ds = t.keep(ctx, m, b, acts[name])
			}
			for _, d := range ds {
				results[i] = append(results[i], t.result(name, m, at, b, d))
			}
		})
	}
	all.Wait()
	return slices.Concat(results...)
}

// keep has the node do the acts when the base clock reads b. One that is not at the site's scale is told no sooner than it has
// to be: a Check may put it right meanwhile, and its schedule would then do them at another instant.
func (t *Timing) keep(ctx context.Context, m *member, b float64, acts []nodeapi.Act) []done {
	t.mu.Lock()
	l, right, send := *m.last(), m.last().scale == t.scale(), b-t.ahead(len(acts))
	t.mu.Unlock()
	if !right {
		_ = t.sleep(ctx, send) // hand gives up what ctx ended
		t.mu.Lock()
		l = *m.last()
		t.mu.Unlock()
	}
	return t.hand(ctx, m, l, b, acts)
}

// near waits until at is no further off than the longest Lead, and enters: the lead that at was set by is not known here, and
// all of it is for the nodes. It gives the base clock's reading at at, or that the site stands.
func (t *Timing) near(ctx context.Context, at time.Time) (b float64, stands bool, err error) {
	waited := false
	err = t.await(ctx, func() (bool, float64) {
		if t.changing {
			return false, 0
		}
		stands = t.scale() == 0
		if stands {
			if waited && at.After(t.course.site(t.now())) {
				return false, 0
			}
		} else {
			b = t.course.base(at)
			if send := b - float64(maxLead+maxSend); t.now() < send {
				waited = true
				return false, send
			}
		}
		t.busy++
		return true, 0
	})
	return b, stands, err
}

func (t *Timing) result(enclosure string, m *member, at time.Time, b float64, d done) Result {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := Result{Enclosure: enclosure, Act: d.act, Err: d.err}
	told := true
	if d.err == nil && d.entry.ID != 0 {
		d.lo, d.hi = m.base(d.entry.At)
		told = !d.entry.Due.After(d.asked) && (d.lo+d.hi)/2-b <= float64(grace)
		if d.entry.State == nodeapi.Failed {
			r.Err, r.Listed = &nodeapi.Refusal{Status: d.entry.Status, Reason: d.entry.Reason}, true
		}
	} else if d.err == nil {
		told = false
	}
	r.At, r.Within = t.course.within(d.lo, d.hi)
	if !told {
		r.Late = max(r.At.Sub(at), 0)
	}
	return r
}

func ended(err error) error { return fmt.Errorf("%w: %w", nodeapi.ErrNoAnswer, err) }

// giveUp adds to ds the acts that no node was given.
func (t *Timing) giveUp(ds []done, acts []nodeapi.Act, err error) []done {
	now := t.now()
	for _, a := range acts {
		ds = append(ds, done{act: a, err: err, lo: now, hi: now})
	}
	return ds
}

// direct does the acts now.
func (t *Timing) direct(ctx context.Context, m *member, acts []nodeapi.Act) (ds []done) {
	for i, a := range acts {
		if err := ctx.Err(); err != nil {
			return t.giveUp(ds, acts[i:], ended(err))
		}
		d := done{act: a, lo: t.now()}
		if d.err = t.do(ctx, m, a); errors.Is(d.err, context.Canceled) {
			d.err = ended(d.err)
		}
		d.hi = t.now()
		ds = append(ds, d)
		if errors.Is(d.err, nodeapi.ErrNoAnswer) {
			return t.giveUp(ds, acts[i+1:], d.err)
		}
	}
	return ds
}

// hand has the schedule of the node, whose clock goes by l, do the acts when the base clock reads b, and waits until it did.
func (t *Timing) hand(ctx context.Context, m *member, l line, b float64, acts []nodeapi.Act) []done {
	asked := l.node(b)
	t.mu.Lock()
	m.asked = append(m.asked[max(0, len(m.asked)-keptAsked):], asked)
	t.mu.Unlock()
	// A request is not ended with ctx, or the entry that it made could not be cancelled.
	whole := context.WithoutCancel(ctx)
	ds := make([]done, len(acts))
	var lost atomic.Pointer[error] // the first answer that did not come, after which no more is sent
	send := func(i int) {
		if err := ctx.Err(); err != nil {
			ds[i] = t.giveUp(nil, acts[i:i+1], ended(err))[0]
			return
		}
		if err := lost.Load(); err != nil {
			ds[i] = t.giveUp(nil, acts[i:i+1], *err)[0]
			return
		}
		d := done{act: acts[i], asked: asked, lo: t.now()}
		d.entry, d.err = nodeapi.Ask(whole, t.base, patience, func(ctx context.Context) (nodeapi.Entry, error) {
			return t.node(m).Schedule(ctx, asked, acts[i])
		})
		d.entry.State = nodeapi.Pending
		d.hi = t.now()
		ds[i] = d
		if errors.Is(d.err, nodeapi.ErrNoAnswer) {
			lost.CompareAndSwap(nil, &d.err)
		}
	}
	if len(acts) > 0 {
		send(0) // before the others are sent, as a node does what is due at one instant in the order in which it took it
	}
	var next atomic.Int64
	var all sync.WaitGroup
	for range min(atOnce, len(acts)-1) {
		all.Go(func() {
			for i := int(next.Add(1)); i < len(acts); i = int(next.Add(1)) {
				send(i)
			}
		})
	}
	all.Wait()

	limit := max(b, t.now()) + float64(patience)
	// A node with much to do at once would do it later for being asked all the time, so the looks are ever further apart.
	pause := float64(poll)
	for next := b + (l.hi-l.lo)/2 + pause; slices.ContainsFunc(ds, done.open); next = t.now() + pause {
		pause = min(2*pause, maxPoll)
		err := t.sleep(ctx, next)
		if err == nil {
			err = t.readBack(ctx, m, ds)
		}
		switch {
		case ctx.Err() != nil:
			t.cancel(whole, m, ds, ended(ctx.Err()))
		case err != nil:
			t.close(ds, err)
		case t.now() > limit:
			t.cancel(whole, m, ds, nodeapi.ErrNoAnswer)
		}
	}
	return ds
}

// keptAsked is more than the instants for which a node can have acts of the site's at once.
const keptAsked = 100

// Foreign says whether an act waits in a node's schedule that the site did not put there.
func (t *Timing) Foreign(enclosure string, all []nodeapi.Entry) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	m := t.members[enclosure]
	return slices.ContainsFunc(all, func(e nodeapi.Entry) bool {
		return e.State == nodeapi.Pending && (m == nil || !slices.ContainsFunc(m.asked, e.Due.Equal))
	})
}

// readBack takes what became of the open ones of ds from the node's schedule. An entry that it does not list, or that
// somebody cancelled, is given up.
func (t *Timing) readBack(ctx context.Context, m *member, ds []done) error {
	all, err := nodeapi.Ask(ctx, t.base, patience, t.node(m).Entries)
	if err != nil {
		return err
	}
	for i := range ds {
		d := &ds[i]
		if !d.open() {
			continue
		}
		// Another run of the node counts its entries from 1 again.
		at := slices.IndexFunc(all, func(e nodeapi.Entry) bool {
			return e.ID == d.entry.ID && e.Act == d.entry.Act && e.Due.Equal(d.entry.Due)
		})
		if at < 0 || all[at].State == nodeapi.Cancelled {
			t.close(ds[i:i+1], nodeapi.ErrNoAnswer)
			continue
		}
		d.entry = all[at]
	}
	return nil
}

// cancel gives up the open ones of ds, but for those that the node did meanwhile.
func (t *Timing) cancel(ctx context.Context, m *member, ds []done, err error) {
	var all sync.WaitGroup
	for i, d := range ds {
		if d.open() {
			all.Go(func() {
				if no := nodeapi.Tell(ctx, t.base, patience, func(ctx context.Context) error {
					return t.node(m).Cancel(ctx, d.entry.ID)
				}); no == nil {
					t.close(ds[i:i+1], err)
				}
			})
		}
	}
	all.Wait()
	if slices.ContainsFunc(ds, done.open) {
		_ = t.readBack(ctx, m, ds) // without an answer they are given up
	}
	t.close(ds, err)
}

// close ends the open ones of ds with err.
func (t *Timing) close(ds []done, err error) {
	now := t.now()
	for i := range ds {
		if d := &ds[i]; d.open() {
			d.err, d.lo, d.hi = err, now, now
		}
	}
}
