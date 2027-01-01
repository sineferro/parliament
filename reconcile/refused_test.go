// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/parliament/site"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"
)

// dying is a node whose process can end: what it holds breaks, and from then on each request gets what is set.
type dying struct {
	*fake.Node
	mu  sync.Mutex
	err error
}

func (d *dying) set(err error) {
	d.mu.Lock()
	d.err = err
	d.mu.Unlock()
	if err == nil {
		d.Answer()
	} else {
		d.Silence()
	}
}

func (d *dying) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	c, err := d.Node.ChangesWait(ctx, after, mark, wait)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil && wait == 0 { // a question that was held gets what a broken connection gives
		return nodeapi.Changes{}, d.err
	}
	return c, err
}

func gave(errno syscall.Errno) error { return fmt.Errorf("%w: %w", nodeapi.ErrNoAnswer, errno) }

func dies(t *testing.T, test func(r *rig, d *dying)) {
	t.Helper()
	var d *dying
	run(t, func(r *rig, _ *site.Site, _, _ *fake.Config) {
		r.wrap = func(n *fake.Node) nodeapi.Node { d = &dying{Node: n}; return d }
	}, func(r *rig) { test(r, d) })
}

// Where nothing is at a node's address the system says so, and the node is not waited for.
func TestLostAsItsAddressRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		soon bool
	}{
		{"nobody listens", gave(syscall.ECONNREFUSED), true},
		{"the socket is gone", gave(syscall.ENOENT), true},
		{"a reset amid an answer", gave(syscall.ECONNRESET), false},
		{"no route", gave(syscall.EHOSTUNREACH), false},
		{"no answer", nodeapi.ErrNoAnswer, false},
		{"an alert of TLS", fmt.Errorf("%w: %w", nodeapi.ErrNoAnswer, errors.New("tls: bad certificate")), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dies(t, func(r *rig, d *dying) {
				d.set(c.err)
				r.passes(2)
				r.want("at once", r.k.State().Enclosures["a"].State, Joined)
				r.passes(3)
				want := Joined
				if c.soon {
					want = Lost
				}
				r.want("after half a second", r.k.State().Enclosures["a"].State, want)
				r.passes(int(limit / every))
				r.want("after the limit", r.k.State().Enclosures["a"].State, Lost)
			})
		})
	}
}

// One that is started again before it was refused three times in a row is not told of.
func TestRefusedAndBack(t *testing.T) {
	dies(t, func(r *rig, d *dying) {
		d.set(gave(syscall.ECONNREFUSED))
		r.passes(2)
		d.set(nil)
		r.passes(2)
		r.want("told", r.events(), []string(nil))

		for range 3 { // never three in a row
			d.set(gave(syscall.ECONNREFUSED))
			r.passes(2)
			d.set(nodeapi.ErrNoAnswer)
			r.passes(1)
		}
		r.want("told of refusals that others broke", r.events(), []string(nil))
	})
}

// Whatever wakes a node has it read at once, and three refusals in no time would not give one that restarts any.
func TestRefusedWhileItIsWoken(t *testing.T) {
	dies(t, func(r *rig, d *dying) {
		d.set(gave(syscall.ECONNREFUSED))
		r.passes(0)
		for range 2 * minTries {
			r.k.Hold()
			r.k.Release(nil)
			r.passes(0)
		}
		r.want("woken often", r.k.State().Enclosures["a"].State, Joined)
		r.passes(5)
		r.want("later", r.k.State().Enclosures["a"].State, Lost)
	})
}

// A node that is still starting has no address yet, and has the time that any has.
func TestRefusedAsItJoins(t *testing.T) {
	run(t, nil, func(r *rig) {
		d := &dying{Node: fake.New(r.clk, tray()), err: gave(syscall.ECONNREFUSED)}
		missed := make(chan error, 1)
		go func() { missed <- r.k.Join(r.Context(), Newcomer{Enclosure: "a", API: d, Incarnation: 2}) }()
		r.passes(int(limit/every) - 5)
		r.want("still joining", r.k.State().Enclosures["a"].State, Joining)
		r.passes(10)
		if err := <-missed; !errors.Is(err, ErrLost) {
			r.Errorf("Join = %v", err)
		}
	})
}
