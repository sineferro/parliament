// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/site"
)

// recorder is the networks lan and ib, and remembers when they were told what.
type recorder struct {
	r     *rig
	told  []Waiting
	stays bool
	does  func(ctx context.Context) error // nil for a success
}

func (n *recorder) Knows(a FaultAct) error {
	if a.Network != "lan" && a.Network != "ib" {
		return ErrUnknown
	}
	if a.Kind == "" {
		return ErrFault
	}
	return nil
}

func (n *recorder) LeavesMoved(site.Link) bool { return n.stays }

func (n *recorder) Reaches(string, string) bool { return true }

func (n *recorder) Do(ctx context.Context, a FaultAct, id int) error {
	n.told = append(n.told, Waiting{ID: id, At: n.r.timing.Now(), Network: &a})
	if n.does != nil {
		return n.does(ctx)
	}
	return nil
}

func inside(t *testing.T, test func(r *rig, n *recorder)) {
	n := new(recorder)
	run(t, nil, func(r *rig) {
		n.r = r
		r.k.Inside(n)
		test(r, n)
	})
}

func TestAPlugThatANetworkDoesNotFollow(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		for _, n.stays = range []bool{false, true} {
			r.k.Inside(n)
			for kind, words := range r.k.State().StandIns {
				if slices.Contains(words, MovedIsDown) != (n.stays && slices.Contains(words, MoveTime)) {
					r.Errorf("%s has %q, and the cables stay: %t", kind, words, n.stays)
				}
			}
		}
	})
}

func stopped(on bool) FaultAct {
	return FaultAct{Network: "lan", Fault: Fault{Kind: "switch-stop", Of: "s"}, On: on}
}

func TestFaultNow(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		now, act := r.timing.Now(), stopped(true)
		w, err := r.k.Fault(r.Context(), time.Time{}, act)
		want := Waiting{At: now, Network: &act}
		r.want("an act of now", []any{w, err}, []any{want, error(nil)})
		r.want("told", n.told, []Waiting{want})

		n.does = func(context.Context) error { return &FaultError{NoSwitch} }
		_, err = r.k.Fault(r.Context(), time.Time{}, act)
		if no := new(FaultError); !errors.As(err, &no) || no.Reason != NoSwitch {
			r.Errorf("refused, it gives %v", err)
		}
		r.want("events of what its caller hears of", r.events(), []string(nil))

		for _, c := range []struct {
			act  FaultAct
			want error
		}{{FaultAct{Network: "wan"}, ErrUnknown}, {FaultAct{Network: "lan"}, ErrFault}} {
			if _, err := r.k.Fault(r.Context(), time.Time{}, c.act); err != c.want {
				r.Errorf("%+v gives %v, want %v", c.act, err, c.want)
			}
		}
	})
}

func TestNoNetworkIsInside(t *testing.T) {
	run(t, nil, func(r *rig) {
		if _, err := r.k.Fault(r.Context(), time.Time{}, stopped(true)); err != ErrUnknown {
			r.Errorf("it gives %v", err)
		}
	})
}

// The acts of an instant to come wait as those on facts do, are done at it in the order of their calls, and tell of a refusal.
func TestFaultLater(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		r.timing.setLead(every)
		at := r.timing.Now().Add(5 * every)
		on, off := stopped(true), stopped(false)
		var want []Waiting
		for _, a := range []*FaultAct{&on, &off, &on} {
			w, err := r.k.Fault(r.Context(), at, *a)
			r.want("the error", err, error(nil))
			want = append(want, Waiting{ID: w.ID, At: at, Network: a})
		}
		r.want("waiting", r.k.State().Waiting, want)
		if err := r.k.Cancel(want[2].ID); err != nil {
			r.Error(err)
		}
		n.does = func(context.Context) error { return &FaultError{NoSwitch} }
		r.passes(4)
		r.want("told before the instant", n.told, []Waiting(nil))
		r.passes(2)
		r.want("told", n.told, want[:2])
		evs := r.log.After(r.seen, 100).Events
		evs = slices.DeleteFunc(evs, func(e events.Event) bool { return e.Kind != events.NetworkRefused })
		if len(evs) != 2 || evs[1].Key != "lan/switch-stop/s" || evs[1].Value != NoSwitch || evs[1].ActID != want[1].ID {
			r.Errorf("it tells of %+v", evs)
		}
	})
}

// An act that takes long holds up those that were asked for after it.
func TestFaultsAreDoneOneByOne(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		goOn := make(chan struct{})
		n.does = func(context.Context) error { <-goOn; return nil }
		for range 2 {
			go func() { _, _ = r.k.Fault(r.Context(), time.Time{}, stopped(true)) }()
		}
		synctest.Wait()
		r.want("told while the first goes on", len(n.told), 1)
		close(goOn)
		synctest.Wait()
		r.want("told", len(n.told), 2)
	})
}

// A network that hangs holds up its own acts alone, and one whose caller gives up lets nothing overtake what it waited for.
func TestAFaultWaitsForThoseOfItsNetwork(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		goOn := make(chan struct{})
		n.does = func(context.Context) error { <-goOn; return nil }
		var over atomic.Int32
		fault := func(ctx context.Context, a FaultAct) {
			go func() { _, _ = r.k.Fault(ctx, time.Time{}, a); over.Add(1) }()
			synctest.Wait()
		}
		fault(r.Context(), stopped(true))
		ctx, cancel := context.WithCancel(r.Context())
		fault(ctx, stopped(true))
		fault(r.Context(), stopped(false))
		cancel()
		synctest.Wait()
		r.want("over", over.Load(), int32(1))
		r.want("told", len(n.told), 1)
		n.does = nil
		other := stopped(true)
		other.Network = "ib"
		fault(r.Context(), other)
		r.want("over", over.Load(), int32(2))
		r.want("told", len(n.told), 2)
		close(goOn)
		synctest.Wait()
		r.want("over", over.Load(), int32(4))
		r.want("the last act", n.told[len(n.told)-1].Network.On, false)
	})
}

// Snapshots and acts on networks go one by one in the order of the calls, so no snapshot has a fault that came after it.
func TestASnapshotWaitsForTheOneBefore(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		var mu sync.Mutex
		var begun []string
		begins := func(what string) {
			mu.Lock()
			defer mu.Unlock()
			begun = append(begun, what)
		}
		n.does = func(context.Context) error { begins("fault"); return nil }
		goOn := make(chan struct{})
		snapshot := func(what string, networks func()) func() {
			return func() {
				at := func(context.Context) { begins(what); networks() }
				if _, err := r.k.Snapshot(r.Context(), take, 0, time.Minute, at); err != nil {
					r.Error(err)
				}
			}
		}
		for _, call := range []func(){snapshot("first", func() { <-goOn }), snapshot("second", func() {}),
			func() { _, _ = r.k.Fault(r.Context(), time.Time{}, stopped(true)) }} {
			go call()
			synctest.Wait()
		}
		r.passes(2) // the instant of each is over
		r.want("begun while the first goes on", begun, []string{"first"})
		close(goOn)
		synctest.Wait()
		r.want("begun", begun, []string{"first", "second", "fault"})
	})
}

// A network that does not answer has its limit, of the base clock, and all acts that wait for it have the same.
func TestFaultWithoutAnAnswer(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		n.does = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
		over := make(chan error, 2)
		for range 2 {
			go func() { _, err := r.k.Fault(r.Context(), time.Time{}, stopped(true)); over <- err }()
		}
		synctest.Wait()
		r.clk.Advance(faultLimit - 1)
		synctest.Wait()
		r.want("answers before the limit", len(over), 0)
		r.clk.Advance(1)
		synctest.Wait()
		r.want("answers at the limit", len(over), 2)
		for range len(over) {
			if err := <-over; !errors.Is(err, ErrNetwork) || WhyNot(err) != NoAnswer {
				r.Errorf("it gives %v", err)
			}
		}
	})
}

// What a network read of an enclosure's hardware is over with any number of that.
func TestCablesTellOfOtherHardware(t *testing.T) {
	run(t, func(_ *rig, _ *site.Site, a, _ *fake.Config) {
		a.Numbers = map[string]string{"q:gpu0.guid": "02005e0300002001"}
	}, func(r *rig) {
		hardware := func() int { r.Helper(); c, _ := r.k.Cables(); return c.Enclosures["a"].Hardware }
		first := hardware()
		r.do(r.a, "machine-condition", map[string]any{"component": "leak0", "health": "critical"})
		r.passes(2)
		r.want("after another change", hardware(), first)
		_, moved := r.k.Cables()
		r.do(r.a, "machine-identity", map[string]any{"parts": map[string]any{"gpu0": map[string]any{"guid": "02005e0300002002"}}})
		r.passes(2)
		r.want("with another GPU", hardware(), first+1)
		select {
		case <-moved:
		default:
			r.Error("another GPU wakes nobody")
		}
		r.k.Hold()
		r.restore(Saved{})
		r.want("after a restore", hardware(), first+2)
	})
}

// Whatever changes a cable's state or an enclosure's power wakes who asked for them.
func TestCablesTellOfAChange(t *testing.T) {
	run(t, nil, func(r *rig) {
		woken := func(what string, change func()) Cables {
			r.Helper()
			_, moved := r.k.Cables()
			change()
			synctest.Wait()
			select {
			case <-moved:
			default:
				r.Errorf("%s wakes nobody", what)
			}
			c, _ := r.k.Cables()
			return c
		}
		c, _ := r.k.Cables()
		r.want("a tray", c.Enclosures["a"], Powered{On: true, Incarnation: 1})
		r.want("the cables", c.Links, r.k.State().Facts.Links)
		c = woken("a cable", func() { r.act(cable(true)) })
		r.want("a cable that is out", c.Links[0].Up, false)
		c = woken("power behind a cable that is out", func() {
			r.do(r.a, "machine-button", map[string]any{"computer": "host"})
			r.passes(2)
		})
		r.want("a tray that is off", c.Enclosures["a"].On, false)
		r.do(r.a, "machine-button", map[string]any{"computer": "host"})
		r.act(cable(false))
		r.passes(2)
		c, _ = r.k.Cables()
		r.want("a tray that is on again", c.Enclosures["a"].On, true)
		c = woken("a dark bus", func() { r.act(bus(true)); r.passes(2) })
		r.want("a tray without power", c.Enclosures["a"].On, false)
		c = woken("a new life of a node", func() { r.b.NewLife(); r.passes(2) })
		r.want("its life", c.Enclosures["b"].Life, 1)
		c = woken("a node that is gone", func() { r.k.Leave("a") })
		r.want("a tray without a node", c.Enclosures["a"], Powered{})
	})
}
