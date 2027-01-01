// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/reconcile"
)

// alone is the networks of this process with nobody who follows them, so that the test alone moves the clock of their limits.
type alone struct {
	*lab
	*embedded // whose methods hide those of Networks
	base      *clock.Driven
}

func newAlone(t *testing.T, config string) *alone {
	t.Helper()
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	a := newAloneBy(t, config, base)
	a.base = base
	return a
}

// newAloneBy has a clock that goes by itself.
func newAloneBy(t *testing.T, config string, base clock.Clock) *alone {
	t.Helper()
	l := bareLab(t)
	l.base = base
	n, err := Open(t.Context(), parsed(t, config, l.dir), l.site(filepath.Join(l.dir, "networks")))
	l.must(err)
	a := &alone{lab: l, embedded: inner(n)}
	l.Networks = n
	t.Cleanup(func() { l.must(n.close()) })
	return a
}

// begin has every network be up.
func (a *alone) begin() {
	a.Helper()
	for name := range a.all {
		a.must(a.Start(a.Context(), name))
	}
}

func (a *alone) power(name string, on bool) {
	a.Helper()
	a.lab.power(name, on)
	a.must(a.send(a.Context(), a.embedded, false))
}

func (a *alone) fault(network, kind, of string, on bool) {
	a.Helper()
	a.must(a.Fault(a.Context(), fabricapi.FaultAct{Network: network, On: on,
		Fault: fabric.Fault{Kind: fabric.Kind(kind), Of: of}}))
}

func (a *alone) faults(network string) []reconcile.Fault {
	is, err := a.Status(a.Context())
	a.must(err)
	return statusOf(is.Networks[network]).Faults
}

// heard is lab.until of what the networks tell.
func (a *alone) heard(after uint64, kind, key, value string) uint64 {
	a.Helper()
	ctx, cancel := context.WithTimeout(a.Context(), patience)
	defer cancel()
	for {
		is := a.embedded.log.Follow(ctx, after, 1)
		if len(is.Events) == 0 {
			a.Fatalf("there was no %s %s %s among %+v", kind, key, value, a.embedded.log.After(0, 1000).Events)
		}
		if after = is.Next; is.Events[0].Kind == kind && is.Events[0].Key == key && is.Events[0].Value == value {
			return after
		}
	}
}

func stopped(of ...string) map[string]saved {
	s := saved{Kind: Ethernet}
	for _, name := range of {
		s.Faults = append(s.Faults, reconcile.Fault{Kind: "switch-stop", Of: name})
	}
	return map[string]saved{"lan": s}
}

func TestASnapshotHasTheFaults(t *testing.T) {
	a := newAloneBy(t, both, clock.Real())
	down := []reconcile.Fault{{Kind: "api-down"}}
	a.begin()
	a.fault("lan", "switch-stop", "leaf-1", true)
	was := a.save()
	if !reflect.DeepEqual(was["lan"], stopped("leaf-1")["lan"]) {
		t.Errorf("a snapshot has %+v", was["lan"])
	}
	if s := was["nvl"]; s.Kind != NVLink || !strings.Contains(s.State, "nvlink/leaf-1") || s.Faults != nil {
		t.Errorf("a snapshot has %+v", s)
	}
	a.fault("lan", "switch-stop", "leaf-1", false)
	a.fault("nvl", "api-down", "", true)
	a.refail(t.Context(), was)
	if on, api := a.faults("lan"), a.faults("nvl"); !slices.Equal(on, was["lan"].Faults) || len(api) != 0 {
		t.Errorf("after the restore there are %+v and %+v", on, api)
	}

	// The power that a fault needs comes back with the restore.
	a.power("leaf-1", false)
	a.heard(0, events.NetworkFault, "lan/switch-stop/leaf-1", "off")
	a.power("leaf-1", true)
	a.refail(t.Context(), map[string]saved{"nvl": {Faults: down}, "lan": was["lan"]})
	if on, api := a.faults("lan"), a.faults("nvl"); !slices.Equal(on, was["lan"].Faults) || !slices.Equal(api, down) {
		t.Errorf("after the restore with power there are %+v and %+v", on, api)
	}
}

// A network that is not up has the faults of a snapshot once it is, and a snapshot that is taken before that has them too.
func TestFaultsAreOwedUntilItIsUp(t *testing.T) {
	a := newAloneBy(t, lan, clock.Real())
	a.refail(t.Context(), stopped("leaf-1"))
	if got := a.save(); !reflect.DeepEqual(got, stopped("leaf-1")) {
		t.Errorf("a snapshot has %+v", got)
	}
	a.begin()
	a.heard(0, events.NetworkFault, "lan/switch-stop/leaf-1", "on")

	other := newAlone(t, lan)
	other.refail(t.Context(), stopped("leaf-1"))
	other.fault("lan", "switch-stop", "leaf-1", false)
	if got := other.save()["lan"]; got.Faults != nil {
		t.Errorf("mended before it is there, it is still owed: %+v", got)
	}
}

// What the networks of this process save, they take, all or none of it, and others do not.
func TestRestore(t *testing.T) {
	text := func(all map[string]saved) []byte {
		b, err := json.Marshal(all)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	a, other := newAlone(t, both), newAlone(t, both) // two domains of the same name
	first, next := a.save(), other.save()
	if first["nvl"].State == next["nvl"].State {
		t.Fatal("two domains are the same")
	}
	s, err := other.Snapshot(t.Context(), "")
	a.must(err)
	a.must(a.CheckRestore(t.Context(), s.Snapshot))
	if got := a.save(); !reflect.DeepEqual(got, first) {
		t.Errorf("looked at, a snapshot is there: %+v", got)
	}
	_, err = a.Restore(t.Context(), s.Snapshot)
	a.must(err)
	if got := a.save(); got["nvl"].State != next["nvl"].State {
		t.Errorf("it is %s", got["nvl"].State)
	}
	strange := strings.ReplaceAll(next["nvl"].State, "leaf-1", "leaf-2")
	for name, c := range map[string]struct {
		snapshot []byte
		want     string
	}{
		"of another kind":              {text(map[string]saved{"lan": {Kind: NVLink}}), otherSite},
		"of another network":           {text(map[string]saved{"wan": {Kind: Ethernet}}), otherSite},
		"with a state that it refuses": {text(map[string]saved{"lan": {Kind: Ethernet, State: "{}"}}), notSnapshot},
		"the state of another domain":  {text(map[string]saved{"nvl": {Kind: NVLink, State: strange}}), notSnapshot},
		"with a member nobody knows":   {[]byte(`{"lan": {"kind": "ethernet", "age": 1}}`), notSnapshot},
		"no JSON":                      {[]byte("lan"), notSnapshot},
	} {
		if err := a.CheckRestore(t.Context(), c.snapshot); reasonOf(err) != c.want {
			t.Errorf("one %s: %v, want %s", name, err, c.want)
		}
		if _, err := a.Restore(t.Context(), c.snapshot); reasonOf(err) != c.want {
			t.Errorf("a restore of one %s: %v, want %s", name, err, c.want)
		}
	}
	if got := a.save(); got["nvl"].State != next["nvl"].State {
		t.Errorf("after the refusals it is %s", got["nvl"].State)
	}
}

// ticks has the clock go on for a restore of the network lan, until the test calls what it gives. It goes on only while the
// network's follower waits for it, so no time passes over a fault that is being made. Refailed is closed when the restore ends.
func (a *alone) ticks(refailed <-chan struct{}) (stop func()) {
	ctx, cancel := context.WithCancel(a.Context())
	var wg sync.WaitGroup
	tick := func() {
		timers := 2 // the restore's, and the follower's
		select {
		case <-refailed:
			timers = 1
		default:
		}
		if a.base.BlockUntil(timers, 10*time.Millisecond) != nil {
			return
		}
		i := a.all["lan"]
		if i.acting.Take(ctx) != nil {
			return
		}
		defer i.acting.Give()
		if a.base.Waiters() >= timers {
			a.base.Advance(again)
		}
	}
	wg.Go(func() {
		for ctx.Err() == nil {
			tick()
		}
	})
	return func() { cancel(); wg.Wait() }
}

func (a *alone) refailing(all map[string]saved) (over chan struct{}) {
	over = make(chan struct{})
	go func() { defer close(over); a.refail(a.Context(), all) }()
	return over
}

// The power that a restore changed may reach a network only after its faults did, and ends them.
func TestAFaultIsMadeAgainOverLatePower(t *testing.T) {
	a := newAlone(t, lan)
	a.begin()
	over := a.refailing(stopped("leaf-1"))
	const fault = "lan/switch-stop/leaf-1"
	seq := a.heard(0, events.NetworkFault, fault, "on")
	a.power("leaf-1", false)
	seq = a.heard(seq, events.NetworkFault, fault, "off")
	a.power("leaf-1", true)
	a.reach(a.host("1"), a.host("2"), true) // so the network has seen it, and the time that the restore waits is not over before
	defer a.ticks(over)()
	a.heard(seq, events.NetworkFault, fault, "on")
	<-over
}

// A restore over another takes the place of what that waits for.
func TestARestoreEndsTheWaitOfTheOneBefore(t *testing.T) {
	a := newAlone(t, lan) // whose clock stands, so that no limit is ever reached
	a.begin()
	first := a.refailing(stopped("leaf-9"))
	for owes := false; !owes; {
		a.embedded.mu.Lock()
		owes = a.all["lan"].debt != nil
		a.embedded.mu.Unlock()
		runtime.Gosched()
	}
	a.refail(t.Context(), nil)
	await.Within(t, first, "the restore before it")
}

// A fault that a network cannot have is given up after a while, and those beside it are made.
func TestAFaultOfASnapshotIsGivenUp(t *testing.T) {
	a := newAlone(t, lan)
	a.begin()
	from := a.base.Now()
	over := a.refailing(stopped("leaf-9", "leaf-1"))
	defer a.ticks(over)()
	a.heard(0, events.NetworkRefused, "lan/switch-stop/leaf-9", reconcile.NoSwitch)
	if took := a.base.Now().Sub(from); took < giveUp {
		t.Errorf("it was given up after %v", took)
	}
	<-over
	if got := a.save(); !reflect.DeepEqual(got, stopped("leaf-1")) {
		t.Errorf("there are %+v", got)
	}
}

// Whoever waits for a network that is busy lets go in time.
func TestAnActGivesUpAsItsContextEnds(t *testing.T) {
	a := newAlone(t, lan)
	a.begin()
	a.must(a.all["lan"].acting.Take(t.Context()))
	defer a.all["lan"].acting.Give()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stop := fabricapi.FaultAct{Network: "lan", Fault: fabric.Fault{Kind: "switch-stop", Of: "leaf-1"}, On: true}
	if err := a.Fault(ctx, stop); err != context.Canceled {
		t.Errorf("an act gives %v", err)
	}
	a.refail(ctx, stopped("leaf-1"))
	if got := a.save(); !reflect.DeepEqual(got, stopped("leaf-1")) {
		t.Errorf("a restore whose caller gave up leaves it with %+v", got)
	}
}

// A fault that a snapshot does not have stays where the network is busy for too long, and that is told.
func TestAFaultThatARestoreDoesNotMend(t *testing.T) {
	a := newAlone(t, lan)
	a.begin()
	a.fault("lan", "switch-stop", "leaf-1", true)
	a.must(a.all["lan"].acting.Take(t.Context()))
	over := a.refailing(nil)
	a.must(a.base.BlockUntil(1, patience))
	a.base.Advance(refailIn)
	a.heard(0, events.NetworkRefused, "lan/switch-stop/leaf-1", reconcile.NoAnswer)
	a.all["lan"].acting.Give()
	<-over
}

// What a restore owes has its whole time, though the one before it was about to be given up.
func TestARestoreBeginsTheTimeAnew(t *testing.T) {
	a := newAlone(t, lan)
	a.begin()
	owe := func(of string) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel() // it is owed all the same
		a.refail(ctx, stopped(of))
	}
	owe("leaf-8")
	a.must(a.base.BlockUntil(1, patience)) // it was tried for
	a.must(a.all["lan"].acting.Take(t.Context()))
	a.base.Advance(giveUp)
	owe("leaf-9")
	a.all["lan"].acting.Give()
	from, over := a.base.Now(), make(chan struct{})
	close(over)
	defer a.ticks(over)()
	a.heard(0, events.NetworkRefused, "lan/switch-stop/leaf-9", reconcile.NoSwitch)
	if took := a.base.Now().Sub(from); took < giveUp {
		t.Errorf("it was given up after %v", took)
	}
}

// A network that hangs does not have a snapshot save another while that may change, nor wait for each that hangs in turn.
func TestANetworkThatHangsIsSavedUnheldAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newLab(t, `networks:
  a: {nvlink: {primary: host-1}}
  b: {nvlink: {primary: host-2}}
  c: {nvlink: {primary: leaf-1}}`)
		e := inner(n.Networks)
		changes := func(name string) bool {
			ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
			defer cancel()
			let, err := e.all[name].Hold(ctx)
			if err == nil {
				let()
			}
			return err == nil
		}
		for _, name := range []string{"a", "b"} {
			release, err := e.all[name].Hold(t.Context())
			n.must(err)
			defer release()
		}
		for range 20 { // one that is asked for with a context that has ended is held now and then
			from := time.Now()
			hold, err := e.Hold(t.Context())
			n.must(err)
			if took := time.Since(from); took != holding {
				t.Errorf("two that hang take %v, want %v", took, holding)
			}
			if changes("c") {
				t.Error("one that is free changes while it is saved")
			}
			n.must(e.Release(t.Context(), hold.ID))
			if !changes("c") {
				t.Error("it is held after that")
			}
		}
	})
}

// A snapshot waits for a change that a client has under way, and not for ever.
func TestSaveWaitsForAChange(t *testing.T) {
	a := newAlone(t, both)
	release, err := a.all["nvl"].Hold(t.Context())
	a.must(err)
	for _, end := range []func(){func() { a.base.Advance(holding) }, release} {
		saved := make(chan string, 1)
		go func() {
			hold, err := a.Hold(t.Context())
			if err != nil {
				t.Error(err)
			}
			saved <- hold.ID
		}()
		a.must(a.base.BlockUntil(1, patience))
		if len(saved) != 0 {
			t.Error("it does not wait")
		}
		end()
		a.must(a.Release(t.Context(), <-saved))
	}
}
