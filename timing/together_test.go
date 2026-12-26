// SPDX-License-Identifier: BSD-3-Clause

package timing_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
)

// widths is what the node's link became, and when.
func (r *rig) widths(name string) (texts []string, at []time.Time) {
	r.Helper()
	n := r.nodes[name]
	n.Answer()
	n.Delay(0, 0)
	c, err := n.Changes(r.Context(), 0)
	r.ok(err)
	for _, c := range c.Changes {
		texts, at = append(texts, c.Value.Text), append(at, c.At)
	}
	return texts, at
}

func (r *rig) entries(name string) []nodeapi.Entry {
	r.Helper()
	n := r.nodes[name]
	n.Delay(0, 0)
	all, err := n.Entries(r.Context())
	r.ok(err)
	return all
}

func down(names ...string) map[string][]nodeapi.Act {
	acts := map[string][]nodeapi.Act{}
	for _, name := range names {
		acts[name] = []nodeapi.Act{link(0)}
	}
	return acts
}

func TestTogetherIsOneInstant(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		r.slow("a", 4*ms, 0)
		r.slow("b", 0, 4*ms)
		r.ok(r.SetScale(r.Context(), 10))
		at := r.Now().Add(r.Lead(1))
		acts := down("a", "b", "c")
		acts["b"] = []nodeapi.Act{link(3), link(2)}
		got := r.Together(r.Context(), at, acts)
		var order []string
		for _, x := range got {
			order = append(order, x.Enclosure)
			if x.Err != nil || x.Late != 0 || x.At.Sub(at).Abs() > 1 || x.Act.Name != "machine-link" {
				r.Errorf("%+v, want it done at %v", x, at)
			}
		}
		if !slices.Equal(order, []string{"a", "b", "b", "c"}) {
			r.Errorf("the results are of %q", order)
		}
		for name, want := range map[string][]string{"a": {"0"}, "b": {"3", "2"}, "c": {"0"}} {
			texts, when := r.widths(name)
			if !slices.Equal(texts, want) {
				r.Errorf("the link of %s became %q, want %q", name, texts, want)
			}
			for _, x := range when {
				if site, within := r.Site(name, x); site.Sub(at).Abs() > within {
					r.Errorf("%s did it at %v within %v, want %v", name, site, within, at)
				}
			}
		}
	})
}

func TestTogetherManyActs(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		r.slow("a", 5*ms, 5*ms)
		r.ok(r.Check(r.Context(), "a"))
		acts := down("b")
		for i := range 145 {
			acts["a"] = append(acts["a"], link(i%3))
		}
		for _, x := range r.Together(r.Context(), r.Now().Add(r.Lead(145)), acts) {
			if x.Err != nil || x.Late != 0 {
				r.Fatalf("%+v, want it in time", x)
			}
		}
	})
}

func TestTogetherLate(t *testing.T) {
	for _, c := range []struct {
		name  string
		scale float64
		ahead time.Duration // of the instant, from now
		slow  time.Duration // what a request to a takes to reach it, and its answer to come back
		late  time.Duration
	}{
		{"an instant that has passed", 1, -time.Second, 0, time.Second},
		{"an instant that has just passed", 1, -2 * ms, 0, 2 * ms},
		{"a node slower than the lead", 1, 0, 300 * ms, 50 * ms},
		{"an instant nearer than the lead, at scale 10", 10, 50 * ms, 20 * ms, 150 * ms},
		{"an instant nearer than the lead, met all the same", 1, 10 * ms, 5 * ms, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, 1, func(r *rig) {
				r.three()
				r.slow("a", c.slow, c.slow)
				r.ok(r.SetScale(r.Context(), c.scale))
				r.ok(r.Check(r.Context(), "a"))
				at := r.Now().Add(c.ahead)
				if c.ahead == 0 {
					at = at.Add(r.Lead(1))
				}
				got := r.Together(r.Context(), at, down("a", "b"))
				if d := got[0].Late - c.late; d < 0 || d > 5*ms || c.late == 0 && d != 0 || got[0].Err != nil {
					r.Errorf("%+v, want it late by %v", got[0], c.late)
				}
				if off := got[0].At.Sub(at) - got[0].Late; off.Abs() > 1 {
					r.Errorf("%+v, asked for %v", got[0], at)
				}
				if c.ahead >= 0 && got[1].Late != 0 {
					r.Errorf("the other node is late too: %+v", got[1])
				}
				_, when := r.widths("a")
				if site, within := r.Site("a", when[0]); site.Sub(got[0].At).Abs() > within {
					r.Errorf("it was done at %v, and is said to be at %v", site, got[0].At)
				}
			})
		})
	}
}

func TestTogetherLateThoughToldInTime(t *testing.T) {
	for _, c := range []struct{ after, late time.Duration }{{90 * ms, 0}, {110 * ms, 110 * ms}} {
		t.Run(c.after.String(), func(t *testing.T) {
			play(t, 1, func(r *rig) {
				n := fake.New(r.clk, fake.Config{Links: map[string]int{"nv0": 4}})
				r.ok(r.Join(r.Context(), "a", hooked{Node: n, entries: func(all []nodeapi.Entry) {
					for i := range all {
						all[i].At = all[i].At.Add(c.after)
					}
				}}))
				at := r.Now().Add(r.Lead(1))
				got := r.Together(r.Context(), at, down("a"))[0]
				if (got.Late-c.late).Abs() > 1 || (got.At.Sub(at)-c.after).Abs() > 1 {
					r.Errorf("%+v, want it late by %v", got, c.late)
				}
			})
		})
	}
}

func TestTogetherWithoutAnAnswer(t *testing.T) {
	for _, c := range []struct {
		name string
		lose func(*rig, *fake.Node) hooked
		took int // how many of its acts the node was given
	}{
		{"silent", func(r *rig, n *fake.Node) hooked { n.Silence(); return hooked{Node: n} }, 0},
		{"never answering", func(r *rig, n *fake.Node) hooked {
			return hooked{Node: n, schedule: func(nodeapi.Act) { n.Delay(time.Hour, 0) }}
		}, 1},
		{"silent when it is read back", func(r *rig, n *fake.Node) hooked {
			return hooked{Node: n, entries: func(all []nodeapi.Entry) { clear(all) }}
		}, 2},
		{"started afresh", func(r *rig, n *fake.Node) hooked {
			took := 0
			return hooked{Node: n, schedule: func(nodeapi.Act) {
				if took++; took == 2 {
					go func() { r.pass(ms); n.Restart(); n.Schedule(r.Context(), epoch, link(1)) }()
				}
			}}
		}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, 1, func(r *rig) {
				r.three()
				n := r.join("d", 0)
				h := c.lose(r, n)
				if c.took > 0 {
					r.ok(r.Join(r.Context(), "d", h))
				}
				at := r.Now().Add(r.Lead(1))
				acts := down("a", "b", "c")
				acts["d"] = []nodeapi.Act{link(0), link(2)}
				got := r.Together(r.Context(), at, acts)
				if d := r.Now().Sub(at); d > 2100*ms {
					r.Errorf("returned %v after the instant", d)
				}
				for _, x := range got[:3] {
					if x.Err != nil || x.Late != 0 {
						r.Errorf("%+v, want it done in time", x)
					}
				}
				if len(got) != 5 {
					r.Fatalf("%d results, want 5", len(got))
				}
				for _, x := range got[3:] {
					if !errors.Is(x.Err, nodeapi.ErrNoAnswer) || x.At.Before(epoch) {
						r.Errorf("%+v, want no answer", x)
					}
				}
			})
		})
	}
}

// A node whose clock stands, by somebody else's doing, never does what it took.
func TestTogetherGivesUpWhatNeverFallsDue(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := r.join("a", 0)
		r.ok(n.Do(r.Context(), setScale(0)))
		got := r.Together(r.Context(), r.Now().Add(r.Lead(1)), down("a"))[0]
		if !errors.Is(got.Err, nodeapi.ErrNoAnswer) {
			r.Errorf("%+v, want no answer", got)
		}
		if all := r.entries("a"); len(all) != 1 || all[0].State != nodeapi.Cancelled {
			r.Errorf("the node holds %+v, want the entry cancelled", all)
		}
	})
}

func TestTogetherRefused(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("a", 0)
		at := r.Now().Add(r.Lead(1))
		got := r.Together(r.Context(), at, map[string][]nodeapi.Act{"a": {
			act("no-such-act", nil), act("machine-ac-loss", map[string]any{"feed": "no-such-feed"}), link(0)}})
		for i, want := range []nodeapi.Refusal{{Status: 400, Reason: "no-act"}, {Status: 400, Reason: "invalid"}} {
			if no := new(nodeapi.Refusal); !errors.As(got[i].Err, &no) || *no != want {
				r.Errorf("%+v, want the refusal %+v", got[i], want)
			}
		}
		if got[0].At.Before(epoch) || !got[0].At.Before(at) || !got[1].At.Equal(at) {
			r.Errorf("refused at %v and %v, want before %v and at it", got[0].At, got[1].At, at)
		}
		if got[2].Err != nil || got[2].Late != 0 {
			r.Errorf("the act after them: %+v", got[2])
		}
	})
}

func TestTogetherEndsWithItsContext(t *testing.T) {
	for _, c := range []struct {
		name  string
		ahead time.Duration
		after time.Duration // of the call, when the context ends
		holds []string      // the states in the node's schedule after that
	}{
		{"far ahead of the instant", time.Hour, 10 * ms, nil},
		{"once the node was told", 80 * ms, 60 * ms, []string{nodeapi.Cancelled, nodeapi.Cancelled}},
		{"while the first answer is on its way", 80 * ms, 3 * ms, []string{nodeapi.Cancelled}},
	} {
		t.Run(c.name, func(t *testing.T) {
			play(t, 1, func(r *rig) {
				r.join("a", 0)
				r.slow("a", 0, 27*ms) // so that an answer is on its way for a while
				r.ok(r.Check(r.Context(), "a"))
				ctx, cancel := context.WithCancel(r.Context())
				go func() { r.pass(c.after); cancel() }()
				got := r.Together(ctx, r.Now().Add(c.ahead), map[string][]nodeapi.Act{"a": {link(0), link(1)}})
				if len(got) != 2 {
					r.Fatalf("%+v, want both acts", got)
				}
				for _, x := range got {
					if !errors.Is(x.Err, nodeapi.ErrNoAnswer) || !errors.Is(x.Err, context.Canceled) || x.At.Before(epoch) {
						r.Errorf("%+v, want it given up with the context", x)
					}
				}
				r.pass(200 * ms)
				var states []string
				for _, e := range r.entries("a") {
					states = append(states, e.State)
				}
				if !slices.Equal(states, c.holds) {
					r.Errorf("the node holds entries %q, want %q", states, c.holds)
				}
			})
		})
	}
}

// What the node did before its entry could be cancelled was done.
func TestTogetherDoneAsItsContextEnds(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := fake.New(r.clk, fake.Config{Links: map[string]int{"nv0": 4}})
		ctx, cancel := context.WithCancel(r.Context())
		r.ok(r.Join(r.Context(), "a", hooked{Node: n, schedule: func(nodeapi.Act) { n.Delay(0, 120*ms); cancel() }}))
		at := r.Now().Add(r.Lead(1))
		if got := r.Together(ctx, at, down("a"))[0]; got.Err != nil || got.At.Sub(at).Abs() > 1 {
			r.Errorf("%+v, want it done at %v", got, at)
		}
	})
}

// The lead that an instant was set by may be longer than one act takes, and a node may be slower than its clock was read.
func TestTogetherUsesAllOfALongLead(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := fake.New(r.clk, fake.Config{Links: map[string]int{"nv0": 4}})
		r.ok(r.Join(r.Context(), "a", hooked{Node: n, schedule: func(nodeapi.Act) { r.pass(150 * ms) }}))
		at := r.Now().Add(r.Lead(145))
		if got := r.Together(r.Context(), at, down("a"))[0]; got.Err != nil || got.Late != 0 || got.At.Sub(at).Abs() > 1 {
			r.Errorf("%+v, want it done at %v", got, at)
		}
	})
}

// To put a node's scale right moves what its schedule holds, so such a node is told late, and what is asked of it meanwhile
// neither waits for that nor changes places.
func TestTogetherOnANodeAtAnotherScale(t *testing.T) {
	for _, c := range []struct {
		name     string
		from, to float64
	}{{"missed a change", 1, 10}, {"missed the end of a pause", 0, 10}} {
		t.Run(c.name, func(t *testing.T) {
			play(t, c.from, func(r *rig) {
				n := r.join("a", 0)
				n.Silence()
				r.ok(r.SetScale(r.Context(), c.to))
				n.Answer()
				at := r.Now().Add(r.Lead(145))
				var all sync.WaitGroup
				defer all.Wait()
				all.Go(func() {
					r.pass(50 * ms)
					r.ok(r.Check(r.Context(), "a"))
				})
				for i, l := range []int{2, 1} { // the later instant is asked for first
					all.Go(func() {
						r.pass(time.Duration(i) * ms)
						at := at.Add(time.Duration(l) * 100 * ms)
						got := r.Together(r.Context(), at, map[string][]nodeapi.Act{"a": {link(l)}})[0]
						if got.Err != nil || got.Late != 0 || got.At.Sub(at).Abs() > got.Within+10 {
							r.Errorf("%+v, want it done at %v", got, at)
						}
					})
				}
				all.Wait()
				if texts, _ := r.widths("a"); !slices.Equal(texts, []string{"1", "2"}) {
					r.Errorf("the link became %q", texts)
				}
				r.honest("a")
			})
		})
	}
}

func TestTogetherEndedBeforeANodeIsTold(t *testing.T) {
	play(t, 1, func(r *rig) {
		n := r.join("a", 0)
		n.Silence()
		r.ok(r.SetScale(r.Context(), 10))
		n.Answer()
		ctx, cancel := context.WithCancel(r.Context())
		defer r.clk.AfterFunc(20*ms, cancel).Stop()
		if got := r.Together(ctx, r.Now().Add(r.Lead(145)), down("a"))[0]; !errors.Is(got.Err, nodeapi.ErrNoAnswer) {
			r.Errorf("%+v, want it given up", got)
		}
		r.pass(time.Second)
		if texts, _ := r.widths("a"); len(texts) != 0 {
			r.Errorf("the link became %q", texts)
		}
	})
}

// An act far ahead is held here and not in a schedule, so its instant is met whatever a change of scale did to a node's
// offset.
func TestTogetherOverAChangeOfScale(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.join("b", 0)
		n := fake.New(r.clk, fake.Config{Links: map[string]int{"nv0": 4}})
		r.nodes["a"] = n
		r.ok(r.Join(r.Context(), "a", hooked{Node: n, schedule: func(a nodeapi.Act) {
			if a.Name == "clock-scale" {
				r.pass(60 * ms)
			}
		}}))
		at := r.Now().Add(20 * time.Second)
		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, x := range r.Together(r.Context(), at, down("a", "b")) {
				if x.Err != nil || x.Late != 0 || x.At.Sub(at).Abs() > x.Within+1 {
					r.Errorf("%+v, want it done at %v", x, at)
				}
			}
		}()
		for _, scale := range []float64{10, 0, 20} {
			r.ok(r.SetScale(r.Context(), scale))
			r.pass(100 * ms)
		}
		if now := r.Now(); !now.Before(at) {
			r.Fatalf("SetScale waited for the act: it is %v", now)
		}
		<-done
		_, when := r.widths("a")
		if site, within := r.Site("a", when[0]); site.Sub(at).Abs() > within {
			r.Errorf("done at %v within %v, want %v", site, within, at)
		}
	})
}

func TestTogetherInAPause(t *testing.T) {
	play(t, 0, func(r *rig) {
		r.three()
		at := r.Now()
		acts := down("a", "b")
		acts["b"] = []nodeapi.Act{link(3), act("machine-ac-loss", map[string]any{"feed": "no-such-feed"}), link(1)}
		r.nodes["c"].Silence()
		acts["c"] = []nodeapi.Act{link(3), link(1)}
		got := r.Together(r.Context(), at.Add(-time.Second), acts)
		for i, x := range got {
			no := new(nodeapi.Refusal)
			refused, unanswered := errors.As(x.Err, &no), errors.Is(x.Err, nodeapi.ErrNoAnswer)
			if refused != (i == 2) || unanswered != (i > 3) || x.Err != nil && !refused && !unanswered {
				r.Errorf("act %d: %+v", i, x)
			}
			if !x.At.Equal(at) || x.Within != 0 || x.Err == nil && x.Late != time.Second {
				r.Errorf("%+v, want it at %v", x, at)
			}
		}
		if ahead := r.Together(r.Context(), at.Add(time.Hour), down("a"))[0]; !ahead.At.Equal(at) || ahead.Late != 0 {
			r.Errorf("%+v, want it at %v and not late", ahead, at)
		}
		if texts, _ := r.widths("b"); len(got) != 6 || !slices.Equal(texts, []string{"3", "1"}) {
			r.Errorf("%d results, and the link of b became %q", len(got), texts)
		}
	})
}

func TestTogetherWhileTheScaleChanges(t *testing.T) {
	play(t, 1, func(r *rig) {
		r.three()
		for name := range r.nodes {
			r.slow(name, ms, 2*ms)
		}
		var all sync.WaitGroup
		for i := range 8 {
			all.Go(func() {
				for j := range 6 {
					r.pass(time.Duration(7*i+j) * ms)
					at := r.Now().Add(r.Lead(1))
					for _, x := range r.Together(r.Context(), at, map[string][]nodeapi.Act{
						"a": {link(i % 5)}, "b": {link(j % 5), link(i % 5)}, "c": {link(1)}}) {
						// It may have waited for a change of scale, and is late then, but it was done once and is where it
						// says.
						if x.Err != nil || x.At.Before(at.Add(-x.Within-1)) || x.At.Sub(at) > x.Late+10*x.Within+100*ms {
							r.Errorf("%+v, asked for %v", x, at)
						}
					}
				}
			})
		}
		for _, scale := range []float64{10, 1, 60, 0.5, 10} {
			r.ok(r.SetScale(r.Context(), scale))
			r.pass(20 * ms)
			r.honest("a", "b", "c")
		}
		all.Wait()
		for name, want := range map[string]int{"a": 48, "b": 96, "c": 48} {
			fired := 0
			for _, e := range r.entries(name) {
				if e.Act == "machine-link" && e.State == nodeapi.Fired {
					fired++
				}
			}
			if fired != want {
				r.Errorf("%s did %d acts, want %d", name, fired, want)
			}
		}
		r.tells()
	})
}
