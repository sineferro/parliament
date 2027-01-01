// SPDX-License-Identifier: BSD-3-Clause

package snapshot

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// lan is a network of one word.
type lan struct {
	rig     *rig
	state   string
	faults  []reconcile.Fault
	saved   int
	onSave  func(nth int)
	slow    bool // it gives nothing in time
	onDo    func()
	refuses error
	became  bool
	scale   float64 // as it became what a snapshot has
}

func (n *lan) Knows(reconcile.FaultAct) error { return nil }

func (n *lan) LeavesMoved(site.Link) bool { return false }

func (n *lan) Reaches(string, string) bool { return true }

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

// saved is what a lan has in a snapshot.
type saved struct {
	State  string
	Faults []reconcile.Fault
}

func (n *lan) Ready(context.Context) error { return nil }

func (n *lan) Save(ctx context.Context) ([]byte, error) {
	if n.slow {
		<-ctx.Done()
		return nil, ErrAway
	}
	if n.saved++; n.onSave != nil {
		n.onSave(n.saved)
	}
	b, err := json.Marshal(saved{n.state, n.faults})
	if err != nil {
		return nil, err
	}
	return b, n.refuses
}

func (n *lan) Suits(_ context.Context, state []byte, _ []reconcile.Left) error {
	if state == nil {
		return errors.New("a site without a network")
	}
	return n.refuses
}

func (n *lan) Become(_ context.Context, state []byte) error {
	s := n.rig.saved(state)
	n.state, n.faults, n.became, n.scale = s.State, s.Faults, true, n.rig.Timing.Scale()
	return nil
}

func (r *rig) saved(state []byte) (s saved) {
	r.Helper()
	r.must(json.Unmarshal(state, &s))
	return s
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
		equal(t, "the networks", r.saved(snap.Fabric.State), saved{"first", []reconcile.Fault{crash.Fault}})
		if snap.Step == 0 || snap.Fabric.Step != snap.Step {
			t.Errorf("the part of the networks is of %d in a snapshot of %d", snap.Fabric.Step, snap.Step)
		}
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
		equal(t, "the faults in the snapshot", r.saved(snap.Fabric.State).Faults, []reconcile.Fault(nil))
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
		equal(t, "the faults in the snapshot", r.saved(snap.Fabric.State).Faults, []reconcile.Fault{crash.Fault})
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
			equal(t, what+", the state", []any{n.state, n.became, r.Timing.Scale()}, []any{"second", false, 1.})
		}
		other := *snap
		other.Fabric = nil
		check("another network", &other, OtherNetworks)
		for err, reason := range map[error]string{errors.New("no"): OtherNetworks, ErrAway: NetworkUnknown,
			ErrDown: NetworkDown} {
			n.refuses = err
			check(err.Error(), snap, reason)
		}
		n.refuses = nil
		for _, node := range r.nodes {
			node.fail("restore", &nodeapi.Refusal{Status: 400, Reason: "not-snapshot"})
		}
		check("nodes that refuse it", snap, NotRestored)
	})
}

// A network that gives nothing, or is still at an act, has the snapshot given up, and the site's acts go on after some seconds.
func TestTakeIsGivenUpForASlowNetwork(t *testing.T) {
	for name, slow := range map[string]func(*rig, *lan) (over func()){
		"at the snapshot": func(_ *rig, n *lan) func() { n.slow = true; return func() {} },
		"at an act": func(r *rig, n *lan) func() {
			goes := make(chan struct{})
			n.onDo = func() { <-goes }
			go r.Keeper.Fault(r.Context(), time.Time{}, crash)
			synctest.Wait()
			return func() { close(goes) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			networked(t, func(r *rig, n *lan) {
				over := slow(r, n)
				from := time.Now()
				_, err := r.Take(r.Context())
				r.refused("a snapshot", err, NetworkUnknown, nil)
				if took := time.Since(from); took < time.Second || took > 8*time.Second {
					r.Errorf("the site's acts waited for %v", took)
				}
				over()
			})
		})
	}
}

func TestTakeRefusedForANetwork(t *testing.T) {
	networked(t, func(r *rig, n *lan) {
		for err, reason := range map[error]string{errors.New("no"): NoSnapshot, ErrAway: NetworkUnknown} {
			n.refuses = err
			_, got := r.Take(r.Context())
			if no := new(Error); !errors.As(got, &no) || no.Reason != reason {
				r.Errorf("%v: %v, want %s", err, got, reason)
			}
		}
	})
}

func TestASiteWithoutNetworks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := start(t)
		snap := r.taken()
		equal(t, "its networks", snap.Fabric, (*Part)(nil))
		r.must(r.Restore(t.Context(), snap))
		snap.Fabric = &Part{State: []byte("{}")}
		r.refused("a restore of a network", r.Restore(t.Context(), snap), OtherNetworks, nil)
		snap.Fabric, snap.Site.Waiting = nil, []reconcile.Left{{Network: &crash}}
		r.refused("a restore of an act on one", r.Restore(t.Context(), snap), OtherNetworks, nil)
	})
}
