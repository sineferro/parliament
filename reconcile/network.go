// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// Fault is what somebody made to be wrong in a network, and not in a cable.
type Fault struct {
	Kind string `json:"kind" doc:"The kind of the fault."`
	Of   string `json:"of,omitempty" doc:"The switch, or the P_Key as '0x0007', where the kind is of one."`
}

// FaultAct makes a fault of a network, or mends it.
type FaultAct struct {
	Network string `json:"network" doc:"The network, by its name."`
	Fault
	On bool `json:"on" doc:"Whether the fault is to be there."`
}

// Key is an event's for a fault of a network.
func (f Fault) Key(network string) string {
	return strings.TrimSuffix(strings.Join([]string{network, f.Kind, f.Of}, "/"), "/")
}

// Networks is the networks that run inside the site's program.
type Networks interface {
	// Knows gives ErrUnknown for a network that is not there, and ErrFault for a kind that no network has.
	Knows(a FaultAct) error
	// LeavesMoved says whether a cable is of a network in which it is down for as long as its plug is in another port of it.
	LeavesMoved(l site.Link) bool
	// Reaches says whether what runs the networks can have the plug of a link, by its name, in a port, as sw-1/p0. That is so for
	// every port that is of none of them.
	Reaches(link, port string) bool
	// Do does an act now, and tells the log of what changed by it, with the act's number. The error is a FaultError where the
	// network refuses it.
	Do(ctx context.Context, a FaultAct, id int) error
}

// ErrPort is a move of a plug to a port that what runs the networks does not have, though it is of one of them.
var ErrPort = errors.New("reconcile: what runs the networks does not have the port")

// ErrFault is a FaultAct with a kind that there is not.
var ErrFault = errors.New("reconcile: there is no fault of the kind")

// ErrNetwork is an act that a network did not answer in time, or not as it should. It may have been done.
var ErrNetwork = errors.New("reconcile: the network did not answer")

// FaultError is an act that a network refused, and nothing changed. Reason is one of the words below.
type FaultError struct{ Reason string }

func (e *FaultError) Error() string { return "reconcile: the network refused it: " + e.Reason }

// Why a network refuses an act.
const (
	NetworkDown = "network-down" // it is not up
	NoFault     = "no-fault"     // it has no fault of the kind
	NoManager   = "no-manager"   // its subnet manager does not run
	NoPartition = "no-partition" // it has no partition of the P_Key
	NoSwitch    = "no-switch"    // it has no such switch with power
	NoAPI       = "no-api"       // it serves none, or without power
)

// faultLimit is how long an act on a network has from its instant on, in the base clock's time.
const faultLimit = 10 * time.Second

// Inside gives the keeper the networks that acts are for. It is for before Run and the first act.
func (k *Keeper) Inside(n Networks) {
	k.networks = n
	k.standIns = standIns(k.site, n)
}

// Fault gives a network an act at an instant of site time, zero for now, as Act does. The error of one for now is the
// network's too, and an event tells of that for one with a number.
func (k *Keeper) Fault(ctx context.Context, at time.Time, a FaultAct) (Waiting, error) {
	if k.networks == nil {
		return Waiting{}, ErrUnknown
	}
	if err := k.networks.Knows(a); err != nil {
		return Waiting{}, err
	}
	var t turn
	w, waits, err := k.admit(ctx, at, Waiting{Network: &a}, func(w *Waiting) {
		// A network needs no lead, and is told in the order of its line, whatever the instants.
		if w.At = k.timing.Now(); at.After(w.At) {
			w.At = at
		}
		t = k.lineUp(a.Network)
	})
	if err != nil || waits {
		return w, err
	}
	err = k.doFault(ctx, w, t)
	if w.ID != 0 && ctx.Err() == nil {
		err = nil
	}
	return w, err
}

// lines keeps the acts on each network in the order of the calls, as their instants may be close. Keeper.mu guards it.
type lines struct {
	last map[string]<-chan struct{} // by network, closed once its last act that was let go is over
	all  <-chan struct{}            // the same of the last turn at all of them
}

// turn is a place in a line, or in all of them.
type turn struct {
	before []<-chan struct{}
	over   chan struct{}
}

// lineUp requires k.mu.
func (k *Keeper) lineUp(network string) turn {
	t := turn{over: make(chan struct{})}
	if before := cmp.Or(k.lines.last[network], k.lines.all); before != nil {
		t.before = append(t.before, before)
	}
	k.lines.last[network] = t.over
	return t
}

// lineUpAll is a turn after every act that was asked for before it. It requires k.mu.
func (k *Keeper) lineUpAll() turn {
	t := turn{over: make(chan struct{}), before: slices.Collect(maps.Values(k.lines.last))}
	if k.lines.all != nil {
		t.before = append(t.before, k.lines.all)
	}
	k.lines = lines{last: map[string]<-chan struct{}{}, all: t.over}
	return t
}

func (t turn) wait(ctx context.Context) error {
	for _, before := range t.before {
		select {
		case <-before:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// end lets the next one go on, though not before those that this one gave up waiting for are over.
func (t turn) end() {
	go func() {
		for _, before := range t.before {
			<-before
		}
		close(t.over)
	}()
}

// doFault does an act on a network that the gate counts, at its instant.
func (k *Keeper) doFault(ctx context.Context, w Waiting, t turn) error {
	defer func() { // after the event of why it was not done
		t.end()
		k.mu.Lock()
		defer k.mu.Unlock()
		k.actOver(w)
	}()
	k.store(false)
	err := k.timing.Until(ctx, w.At)
	if err == nil {
		// The wait for its turn counts, or one network that hangs would hold the gate for as many limits as it has acts.
		limited, cancel := clock.WithTimeout(ctx, k.base, faultLimit)
		defer cancel()
		if err = t.wait(limited); err == nil {
			err = k.networks.Do(limited, *w.Network, w.ID)
		}
		if no := new(FaultError); err != nil && !errors.As(err, &no) {
			err = errors.Join(ErrNetwork, err)
		}
	}
	if err != nil && w.ID != 0 {
		k.mu.Lock()
		defer k.mu.Unlock()
		if ctx.Err() != nil {
			k.cutShort = true
			return err
		}
		k.log.Append(events.Event{At: k.timing.Now(), Kind: events.NetworkRefused, Key: w.Network.Key(w.Network.Network),
			Value: WhyNot(err), ActID: w.ID})
	}
	return err
}

// WhyNot is the word for an error of Networks' Do.
func WhyNot(err error) string {
	if no := new(FaultError); errors.As(err, &no) {
		return no.Reason
	}
	return NoAnswer
}

// Cables is what the site's networks run over, at one instant.
type Cables struct {
	Links      []facts.LinkState
	Enclosures map[string]Powered
}

// Powered is an enclosure as its cables see it, and which run and life of its node that is of. Hardware counts, within an
// incarnation, how often a part of it may have got other numbers, as one that was replaced.
type Powered struct {
	On                          bool
	Incarnation, Life, Hardware int
}

// Cables gives those of now, and a channel that is closed once they may be others. What it gives is handed out again while
// nothing changes, and nobody changes it.
func (k *Keeper) Cables() (Cables, <-chan struct{}) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	all, copied := k.powered, false
	for name := range k.site.Enclosures {
		e := Powered{On: k.model.Powered(name)}
		if n := k.nodes[name]; n != nil {
			e.Incarnation, e.Life, e.Hardware = n.incarnation, n.life, n.hardware
		} else if r := k.above.of(name); r != nil {
			e.Incarnation, e.Life, e.Hardware = r.Is.Incarnation, r.Is.Life, r.Hardware
		}
		if had, is := all[name]; !is || had != e {
			if !copied {
				all, copied = maps.Clone(all), true
			}
			all[name] = e
		}
	}
	k.powered = all
	return Cables{Links: k.model.Links(), Enclosures: all}, k.cabled
}

// recable requires k.mu.
func (k *Keeper) recable() {
	close(k.cabled)
	k.cabled = make(chan struct{})
}
