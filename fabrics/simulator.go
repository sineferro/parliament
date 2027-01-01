// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"errors"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"

	"github.com/sineferro/parliament/reconcile"
)

// simulator is what the site asks of what runs its networks, in the words of flightpath's API: of that in this process, and by
// a fabricapi.Client of a flightpath beside it. It owns what a link is and why, and is told what was pulled, moved and switched.
//
// A refusal is a *fabricapi.Refused, and nothing was changed then. What comes of a call may come late: it is in the status and
// the changes, and not in the answer. Of a status this package reads the networks, and of cables and enclosures only which there
// are. It passes over events that are not of networks, and words that it does not know.
type simulator interface {
	Status(ctx context.Context) (fabricapi.Status, error)
	Changes(ctx context.Context, after uint64, wait time.Duration) (eventlog.Changes[fabricapi.Event], error)
	SetFacts(ctx context.Context, f fabricapi.SetFacts) (fabricapi.Set, error)
	SetLine(ctx context.Context, l fabricapi.Line) (fabricapi.Clock, error)
	Fault(ctx context.Context, f fabricapi.FaultAct) error
	// Start has a network that is not up run, and is over once it is.
	Start(ctx context.Context, name string) error
	Period(ctx context.Context, name string) (Period, error)
	// Hold has nothing change until Release, or for a while. The ID of it goes with the Snapshot, and a Release that is refused
	// as driven.NotHeld says that the hold was over before, and the snapshot may be of no one instant.
	Hold(ctx context.Context) (fabricapi.Hold, error)
	Release(ctx context.Context, hold string) error
	Snapshot(ctx context.Context, hold string) (fabricapi.Snapshot, error)
	Restore(ctx context.Context, snapshot []byte) (doubts []string, err error)
	CheckRestore(ctx context.Context, snapshot []byte) error
	Close()
}

var (
	_ simulator = (*fabricapi.Client)(nil)
	_ simulator = (*embedded)(nil)
)

// What cables with a limit did in a length of time.
type (
	Period  = fabricapi.Period
	Carried = fabricapi.Carried
)

// Why a network does not do what it is asked.
var (
	ErrNotEnded   = errors.New("fabrics: what the network ran has not ended yet")
	ErrNotStarted = errors.New("fabrics: the network failed again")
	ErrNoLimit    = errors.New("fabrics: no cable of the network has a limit")
	ErrDown       = errors.New("fabrics: the network is not up")
)

// The reasons of refusals that are no reconcile.FaultError's.
const (
	invalid     = "invalid" // nothing has the name
	notEnded    = "not-ended"
	notStarted  = "not-started"
	noLimit     = "no-limit"
	notSnapshot = "not-snapshot"
	otherSite   = "other-site"
)

// faultWords are those with which a network refuses a fault.
var faultWords = []string{reconcile.NetworkDown, reconcile.NoFault, reconcile.NoManager, reconcile.NoPartition,
	reconcile.NoSwitch, reconcile.NoAPI}

// reasons is the word for each error of a network in this process.
var reasons = map[error]string{
	network.ErrDown: reconcile.NetworkDown, network.ErrClosed: reconcile.NetworkDown, network.ErrEnding: notEnded,
	network.ErrFailed: notStarted, fabric.ErrNoLimit: noLimit,
	fabric.ErrKind: reconcile.NoFault, fabric.ErrNoManager: reconcile.NoManager, fabric.ErrNoPartition: reconcile.NoPartition,
	fabric.ErrNoSwitch: reconcile.NoSwitch, fabric.ErrNoAPI: reconcile.NoAPI,
	driven.ErrHeld: driven.Held, driven.ErrNotHeld: driven.NotHeld,
	fabric.ErrOther: otherSite, fabric.ErrNoEnclosure: otherSite, fabric.ErrTaken: "conflict", fabric.ErrQuality: "bad-body",
}

func no(reason string) error { return &fabricapi.Refused{Reason: reason} }

// refusal gives an error of a network in this process as flightpath's API would.
func refusal(err error) error {
	for of, word := range reasons {
		if errors.Is(err, of) {
			return no(word)
		}
	}
	return err
}

// reasonOf is the word of a refusal, "" for any other error.
func reasonOf(err error) string {
	if r, is := errors.AsType[*client.Refusal](err); is {
		return r.Reason
	}
	return ""
}
