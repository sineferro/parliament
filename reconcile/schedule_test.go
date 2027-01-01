// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
)

// An act for an instant that is too near is done at once, and its events have its number as those of any other.
func TestAnActThatIsTooNearToWait(t *testing.T) {
	inside(t, func(r *rig, n *recorder) {
		r.timing.setLead(every)
		seq, at := r.log.Last(), r.timing.Now()
		w, err := r.k.Act(r.Context(), at, leak(facts.LeakSmall))
		r.want("the act on a fact", []any{w.ID, w.At, err}, []any{1, r.timing.Now().Add(every), nil})
		n.does = func(context.Context) error { return &FaultError{NoSwitch} }
		w, err = r.k.Fault(r.Context(), at, stopped(true))
		r.want("the act on a network", []any{w.ID, err}, []any{2, nil})
		r.want("what waits", r.k.State().Waiting, []Waiting{})
		r.want("the events", r.whose(seq, events.Fact, events.NetworkRefused), map[string]int{
			"fact a leak=small": 1, "network-refused  lan/switch-stop/s=no-switch": 2})
		r.want("one that was done", r.k.Cancel(1), ErrOver)
	})
}

// An act that is asked for now is of after one whose instant has come so near that it only waits to be let go.
func TestAnActNowComesAfterOneThatIsDue(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.timing.setLead(every)
		first := r.later(every+every/2, leak(facts.LeakSmall))
		synctest.Wait()
		r.timing.setLead(2 * every) // so that it is due, and Run looks again only at the next read
		seq, over := r.log.Last(), make(chan Waiting, 1)
		go func() {
			w, err := r.k.Act(r.Context(), epoch, leak(facts.LeakLarge))
			if err != nil {
				r.Error(err)
			}
			over <- w
		}()
		r.passes(3)
		r.want("the events", r.whose(seq, events.Fact), map[string]int{
			"fact a leak=small": first, "fact a leak=large": (<-over).ID})
		r.want("the leak", r.k.State().Facts.Leaks["a"], facts.LeakLarge)
	})
}

// In a half restored site no act is let go, so none is waited for.
func TestAnActOnAHalfRestoredSiteWithOneThatIsDue(t *testing.T) {
	run(t, nil, func(r *rig) {
		r.later(every, bus(true))
		r.k.Hold()
		r.k.Release(map[string]string{"a": "gone"})
		r.passes(2)
		ctx, cancel := context.WithCancel(r.Context())
		over := make(chan error, 1)
		go func() { _, err := r.k.Act(ctx, time.Time{}, bus(true)); over <- err }()
		synctest.Wait()
		cancel()
		r.want("the error", <-over, ErrHalf)
	})
}

// Who waits for an act that is due goes on as it is taken back.
func TestTakenBackWhileOthersWaitForIt(t *testing.T) {
	for name, takeBack := range map[string]func(k *Keeper, id int){
		"by its number": func(k *Keeper, id int) { _ = k.Cancel(id) },
		"with all":      func(k *Keeper, _ int) { k.Clear() },
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(r *rig) {
				r.timing.setLead(every)
				gate, first, shot := make(chan struct{}), make(chan struct{}), make(chan struct{})
				r.timing.mu.Lock()
				r.timing.gate = gate
				r.timing.mu.Unlock()
				go func() { defer close(first); r.act(cable(true)) }()
				synctest.Wait()
				id := r.later(every+after/2, bus(true)) // before the instant that the snapshot can have
				go func() {
					defer close(shot)
					_, _ = r.k.Snapshot(r.Context(), take, 0, time.Minute, func(context.Context) {})
				}()
				synctest.Wait()
				r.want("calls while the act is due", len(r.timing.calls()), 1)
				takeBack(r.k, id)
				synctest.Wait()
				r.want("calls once it is taken back", len(r.timing.calls()), 2)
				close(gate)
				r.passes(2)
				<-first
				<-shot
			})
		})
	}
}

// An act stays in the schedule until it is over, so whoever finds it gone finds what became of it too. It is under way by then:
// nobody takes it back, and neither the next run nor a snapshot does it again.
func TestAnActStaysInTheScheduleUntilItIsOver(t *testing.T) {
	button := Operator{Enclosures: []string{"a"}, Act: "machine-button", Body: []byte(`{"computer": "x"}`)}
	for _, c := range []struct {
		name, act string
		give      func(r *rig, at time.Time) (Waiting, error)
		tells     string
	}{
		{"on a fact", "facts-leak", func(r *rig, at time.Time) (Waiting, error) {
			return r.k.Act(r.Context(), at, leak(facts.LeakSmall))
		}, "fact a leak=small"},
		{"of the nodes", "operator-machine-button", func(r *rig, at time.Time) (Waiting, error) {
			w, _, err := r.k.Operate(r.Context(), at, button)
			return w, err
		}, "operator a machine-button=invalid"},
		{"on a network", "networks-fault", func(r *rig, at time.Time) (Waiting, error) {
			return r.k.Fault(r.Context(), at, stopped(true))
		}, "network-refused  lan/switch-stop/s=no-switch"},
	} {
		stays := func(t *testing.T, in time.Duration) {
			inside(t, func(r *rig, n *recorder) {
				gate, seq := make(chan struct{}), r.log.Last()
				n.does = func(context.Context) error { <-gate; return &FaultError{NoSwitch} }
				r.timing.mu.Lock()
				r.timing.gate = gate
				r.timing.mu.Unlock()
				r.timing.setLead(every)
				given := make(chan int, 1)
				go func() {
					w, err := c.give(r, r.timing.Now().Add(in))
					if err != nil {
						r.Error(err)
					}
					given <- w.ID
				}()
				entries := func() (all []string) {
					_, waits := r.k.Schedule()
					for _, e := range waits {
						all = append(all, e.Act)
					}
					return all
				}
				r.passes(4)
				r.want("taking it back while it is under way", r.k.Cancel(1), ErrOver)
				r.k.Clear()
				r.want("the schedule while it is under way", entries(), []string{c.act})
				r.want("what waits", r.k.State().Waiting, []Waiting{})
				r.k.mu.Lock()
				kept, saved := r.k.kept().Waiting, r.k.saved(r.timing.Now()).Waiting
				r.k.mu.Unlock()
				r.want("what is saved of it", len(kept)+len(saved), 0)
				close(gate)
				synctest.Wait()
				r.want("the schedule once it is over", entries(), []string(nil))
				r.want("the events", r.whose(seq, events.Fact, events.Operator, events.NetworkRefused),
					map[string]int{c.tells: <-given})
			})
		}
		t.Run(c.name, func(t *testing.T) { stays(t, 2*every) })
		t.Run(c.name+", nearer than the lead", func(t *testing.T) { stays(t, every/2) })
	}
}
