// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// lan is a network of one word.
type lan struct {
	rig      *rig
	state    string
	faults   []reconcile.Fault
	saved    int
	onSave   func(nth int)
	onDo     func()
	refuses  error
	refailed bool
	scale    float64 // as the faults were made again
}

func (n *lan) Knows(reconcile.FaultAct) error { return nil }

func (n *lan) LeavesMoved(site.Link) bool { return false }

func (n *lan) Do(_ context.Context, a reconcile.FaultAct, _ int) error {
	if n.onDo != nil {
		n.onDo()
	}
	n.faults = nil
	if a.On {
		n.faults = []reconcile.Fault{a.Fault}
	}
	return nil
}

func (n *lan) Save() map[string]Network {
	if n.saved++; n.onSave != nil {
		n.onSave(n.saved)
	}
	return map[string]Network{"lan": {Kind: "x", State: n.state, Faults: n.faults}}
}

func (n *lan) Suits(all map[string]Network, _ []reconcile.Left) bool {
	_, is := all["lan"]
	return is
}

func (n *lan) Become(_ context.Context, all map[string]Network) (func(), error) {
	if n.refuses != nil {
		return nil, n.refuses
	}
	was := n.state
	n.state = all["lan"].State
	return func() { n.state = was }, nil
}

func (n *lan) Refail(_ context.Context, all map[string]Network) {
	n.faults, n.refailed, n.scale = all["lan"].Faults, true, n.rig.Timing.Scale()
}

// networked is a site with a network inside.
func networked(t *testing.T, test func(*rig, *lan)) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		n := &lan{rig: r, state: "first"}
		r.Networks = n
		r.Keeper.Inside(n)
		test(r, n)
	})
}

var crash = reconcile.FaultAct{Network: "lan", Fault: reconcile.Fault{Kind: "manager-crash"}, On: true}

func TestNetworksInASnapshot(t *testing.T) {
	networked(t, func(r *rig, n *lan) {
		t := r.T
		_, err := r.Keeper.Fault(t.Context(), time.Time{}, crash)
		r.must(err)
		mend := crash
		mend.On = false
		_, err = r.Keeper.Fault(t.Context(), r.Timing.Now().Add(2*time.Minute), mend)
		r.must(err)
		snap := r.taken()
		equal(t, "the networks", snap.Networks,
			map[string]Network{"lan": {Kind: "x", State: "first", Faults: []reconcile.Fault{crash.Fault}}})
		equal(t, "the acts that wait", len(snap.Site.Waiting), 1)

		n.state, n.faults = "second", nil
		_, err = r.Keeper.Fault(t.Context(), r.Timing.Now().Add(time.Minute), crash) // which the snapshot does not have
		r.must(err)
		r.must(r.Restore(t.Context(), snap))
		equal(t, "the state and the faults", []any{n.state, n.faults, n.scale},
			[]any{"first", []reconcile.Fault{crash.Fault}, 0.})
		waiting := r.Keeper.State().Waiting
		if len(waiting) != 1 || waiting[0].Network == nil || *waiting[0].Network != mend {
			t.Errorf("there wait %+v", waiting)
		}
		time.Sleep(2*time.Minute + time.Second)
		synctest.Wait()
		equal(t, "the faults after the act that waited", n.faults, []reconcile.Fault(nil))
	})
}

// A network is saved at the instant of the nodes' snapshots, and what it is asked for meanwhile is done after that.
func TestTakeAsANetworkIsAskedFor(t *testing.T) {
	networked(t, func(r *rig, n *lan) {
		t := r.T
		taken := make(chan *Snapshot, 1)
		var at time.Time
		n.onSave = func(int) { at = r.Timing.Now() }
		from := r.Timing.Now()
		go func() { taken <- r.taken() }()
		synctest.Wait()
		_, err := r.Keeper.Fault(t.Context(), time.Time{}, crash)
		r.must(err)
		snap := <-taken
		equal(t, "the faults in the snapshot", snap.Networks["lan"].Faults, []reconcile.Fault(nil))
		equal(t, "the faults after it", n.faults, []reconcile.Fault{crash.Fault})
		if !at.After(from) {
			t.Errorf("it was saved at %v, as the snapshot was asked for", at)
		}
	})
}

// A network that is still at what it was asked for before the snapshot is saved once it has done that.
func TestTakeAfterWhatANetworkWasAskedFor(t *testing.T) {
	networked(t, func(r *rig, n *lan) {
		t := r.T
		slow, taken := make(chan struct{}), make(chan *Snapshot, 1)
		n.onDo = func() { <-slow }
		go r.Keeper.Fault(t.Context(), time.Time{}, crash)
		synctest.Wait()
		from := r.Timing.Now()
		go func() { taken <- r.taken() }()
		time.Sleep(time.Second)
		synctest.Wait()
		equal(t, "saves while the act is under way", n.saved, 0)
		close(slow)
		snap := <-taken
		equal(t, "the faults in the snapshot", snap.Networks["lan"].Faults, []reconcile.Fault{crash.Fault})
		if at, _ := r.Timing.Site("a", r.shot(snap, "a").Now); at.Sub(from) >= time.Second {
			t.Errorf("a took it %v after it was asked for", at.Sub(from))
		}
	})
}

func TestRestoreRefusedForANetwork(t *testing.T) {
	networked(t, func(r *rig, n *lan) {
		t := r.T
		snap := r.taken()
		n.state = "second"
		check := func(what string, snap *Snapshot, reason string) {
			t.Helper()
			err := r.Restore(t.Context(), snap)
			if no := new(Error); !errors.As(err, &no) || no.Reason != reason {
				t.Errorf("%s: %v, want %s", what, err, reason)
			}
			equal(t, what+", the state", []any{n.state, n.refailed, r.Timing.Scale()}, []any{"second", false, 1.})
		}
		other := *snap
		other.Networks = nil
		check("another network", &other, OtherNetworks)
		n.refuses = errors.New("no")
		check("a state that it does not take", snap, OtherNetworks)
		n.refuses = nil
		for _, node := range r.nodes {
			node.fail("restore", &nodeapi.Refusal{Status: 400, Reason: "not-snapshot"})
		}
		check("nodes that refuse it", snap, NotRestored)
	})
}

func TestASiteWithoutNetworks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		equal(t, "its networks", snap.Networks, map[string]Network(nil))
		r.must(r.Restore(t.Context(), snap))
		snap.Networks = map[string]Network{"lan": {}}
		r.refused("a restore of a network", r.Restore(t.Context(), snap), OtherNetworks, nil)
		snap.Networks, snap.Site.Waiting = nil, []reconcile.Left{{Network: &crash}}
		r.refused("a restore of an act on one", r.Restore(t.Context(), snap), OtherNetworks, nil)
	})
}
