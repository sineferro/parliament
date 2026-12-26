// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"slices"

	"github.com/sineferro/parliament/reconcile"
)

// Network is what a network that runs inside has that nothing else in the site does.
type Network struct {
	Kind   string            `json:"kind"`
	State  string            `json:"state,omitempty"` // the network's own, as text
	Faults []reconcile.Fault `json:"faults,omitempty"`
}

// Networks is the networks that run inside the site's program.
type Networks interface {
	// Save gives them as they are at one instant, and waits for no more than a change that is being written.
	Save() map[string]Network
	// Suits says whether these can become those of a snapshot, by their names, their kinds, their states and the acts that
	// wait.
	Suits(all map[string]Network, waiting []reconcile.Left) bool
	// Become gives them their states of a snapshot. One that it does not have stays as it is. undo has them as before, and after
	// an error they are that.
	Become(ctx context.Context, all map[string]Network) (undo func(), err error)
	// Refail has the faults be those of a snapshot, over cables and power that are its already, so one that it does not have is
	// left without any. A network that is not up has them once it is.
	Refail(ctx context.Context, all map[string]Network)
}

// none is a site without them.
type none struct{}

func (none) Save() map[string]Network { return nil }

func (none) Suits(all map[string]Network, waiting []reconcile.Left) bool {
	return len(all) == 0 && !slices.ContainsFunc(waiting, func(l reconcile.Left) bool { return l.Network != nil })
}

func (none) Become(context.Context, map[string]Network) (undo func(), err error) {
	return func() {}, nil
}

func (none) Refail(context.Context, map[string]Network) {}
