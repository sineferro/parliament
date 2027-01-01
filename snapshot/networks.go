// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"errors"
	"slices"

	"github.com/sineferro/parliament/reconcile"
)

// Part is what a simulator beside the nodes had at the instant of a snapshot. Step is that of the Snapshot which it is of.
type Part struct {
	Step  uint64 `json:"step"`
	State []byte `json:"state"` // the simulator's own, which nobody else reads
}

// state is nil for none.
func (p *Part) state() []byte {
	if p == nil {
		return nil
	}
	return p.State
}

// Networks is the networks that run over the site's cables. Each call is over with its ctx, whatever they hang at.
type Networks interface {
	// Ready waits until they have what the site has by now, so that Save need not.
	Ready(ctx context.Context) error
	// Save gives what they have at this instant, nil for none of them. The site's acts wait for it, so it is over with ctx.
	Save(ctx context.Context) ([]byte, error)
	// Suits gives why these cannot become those of a snapshot, by what Save gave and the acts that wait. state is nil for a
	// snapshot of a site without networks.
	Suits(ctx context.Context, state []byte, waiting []reconcile.Left) error
	// Become has them be those of a snapshot that Suits, over cables and power that are its already. After an error they may be
	// so in part, or later. Who implements it tells of that, as the site is the snapshot by then.
	Become(ctx context.Context, state []byte) error
}

// Why there is nothing to save, or to become. Any other error is of a snapshot that does not suit.
var (
	ErrAway = errors.New("snapshot: a simulator beside the site does not answer")
	ErrDown = errors.New("snapshot: a network is down, and cannot have the faults of the snapshot")
)

// none is a site without them.
type none struct{}

var errNone = errors.New("snapshot: the site runs no networks")

func (none) Ready(context.Context) error          { return nil }
func (none) Save(context.Context) ([]byte, error) { return nil, nil }

func (none) Suits(_ context.Context, state []byte, waiting []reconcile.Left) error {
	if state != nil || slices.ContainsFunc(waiting, func(l reconcile.Left) bool { return l.Network != nil }) {
		return errNone
	}
	return nil
}

func (none) Become(context.Context, []byte) error { return nil }
