// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
)

// wary is a node that may refuse the token.
type wary struct {
	*fake.Node
	refuses atomic.Bool
}

func (w *wary) err(err error) error {
	if w.refuses.Load() {
		return nodeapi.ErrToken
	}
	return err
}

func (w *wary) Status(ctx context.Context) (nodeapi.Status, error) {
	s, err := w.Node.Status(ctx)
	return s, w.err(err)
}

func (w *wary) Changes(ctx context.Context, after uint64) (nodeapi.Changes, error) {
	c, err := w.Node.Changes(ctx, after)
	return c, w.err(err)
}

func (w *wary) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	if wait == 0 {
		return w.Changes(ctx, after)
	}
	c, err := w.Node.ChangesWait(ctx, after, mark, wait)
	return c, w.err(err)
}

// A node that refuses the token is told of as that, soon as it does answer, and is one that is lost in all else.
func TestTokenRefused(t *testing.T) {
	const why = " =" + TokenRefused
	run(t, nil, func(r *rig) {
		a := &wary{Node: r.a}
		r.join("a", a, 1)
		r.passes(3)
		r.events()
		state := func(what, want string) {
			r.Helper()
			r.want(what, r.k.State().Enclosures["a"].State, want)
		}

		a.refuses.Store(true)
		r.passes(minTries - 1)
		state("refused as often as may be by chance", Joined)
		a.refuses.Store(false)
		r.passes(1)
		r.want("events of that", r.events(), []string(nil))

		a.Silence()
		r.passes(minTries - 1)
		a.Answer()
		a.refuses.Store(true)
		r.passes(minTries - 1)
		state("silent and then refused, neither for long", Joined)
		r.passes(1)
		state("refused", TokenRefused)
		r.want("refused", r.events(), []string{events.Lost + " a" + why, "fact  link/a/nv0=down", "change b nv0.link-width=0"})
		if _, not := r.k.Nodes(); not["a"] != TokenRefused {
			r.Errorf("among the nodes a is %q", not["a"])
		}
		r.passes(int(limit/every) + minTries)
		r.want("refused for long", r.events(), []string(nil))
		r.want("the doubts of it", r.doubts(), []string(nil))

		a.Silence()
		a.refuses.Store(false)
		r.passes(int(limit/every) - 1)
		state("silent for less than the limit", TokenRefused)
		r.passes(1)
		state("silent", Lost)
		r.want("silent", r.events(), []string{"lost a"})
		a.Answer()
		a.refuses.Store(true)
		r.passes(minTries)
		state("there and refusing again", TokenRefused)
		r.want("there and refusing again", r.events(), []string{events.Lost + " a" + why})

		a.refuses.Store(false)
		r.passes(3)
		state("taken", Joined)
		r.want("taken", r.told(), []string{"back a"})
		r.holds("b", r.b, well)
	})
}

func (r *rig) doubts() []string {
	doubts, _ := r.log.Doubts()
	return doubts
}
