// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
)

var (
	each = map[string][]string{"r1": nil, "r2": nil, "r3": nil}
	two  = map[string][]string{"r1": nil, "r2": nil} // and the site has r3 itself
)

func (w *world) act(a facts.Act) {
	w.Helper()
	if _, err := w.keeper.Act(w.Context(), time.Time{}, a); err != nil {
		w.Fatal(err)
	}
}

// power is what nodes have, by their names.
func (w *world) power(names ...string) (all string) {
	w.Helper()
	for _, name := range names {
		m, err := w.nodes[name].Machine(w.Context())
		if err != nil {
			w.Fatal(err)
		}
		all += " " + m.State["node.power"].Text
	}
	return strings.TrimSpace(all)
}

// partEvents is the events about parts since a number, with their keys and values.
func (w *world) partEvents(after uint64) (all []string) {
	for _, e := range w.log.After(after, 100_000).Events {
		if e.Kind == events.PartUnknown || e.Kind == events.PartBack {
			all = append(all, strings.TrimSpace(e.Kind+" "+e.Key+" "+e.Value))
		}
	}
	return all
}

// Whatever becomes of the program of a part, its machines go on and the rest of the site does too. Once it is back it has what
// was done meanwhile, and the site what happened there.
func TestAPartThatIsLost(t *testing.T) {
	hang := func(is bool) func(*world) {
		return func(w *world) { to := w.to["r1"]; to.mu.Lock(); to.hang = is; to.mu.Unlock() }
	}
	kill, begin := func(w *world) { w.kill("r1") }, func(w *world) { w.beginPart("r1") }
	for _, c := range []struct {
		name       string
		lose, back func(*world)
		within     time.Duration
	}{
		{"its program was killed, and begins anew", kill, begin, 2 * time.Second},
		{"its program stood still, and goes on", hang(true), hang(false), 7 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, two, func(w *world) {
				before, seq := w.states(), w.log.Last()
				c.lose(w)
				w.rest(c.within)
				is := w.keeper.State()
				part := is.Parts["r1"]
				if since := w.timing.Now().Sub(part.Since); part.State != reconcile.Unknown || part.Why != beside.NoAnswer ||
					since < 0 || since > c.within {
					t.Errorf("the part is %+v", part)
				}
				for _, name := range []string{"shelf-1", "a-1", "b-1"} {
					was := before[name]
					was.State = reconcile.Unknown
					got := is.Enclosures[name]
					got.LastRead = time.Time{}
					if !reflect.DeepEqual(got, was) {
						t.Errorf("%s is %+v, want %+v", name, got, was)
					}
				}
				if !reflect.DeepEqual(is.Enclosures["a-2"].State, reconcile.Joined) {
					t.Errorf("one of another part is %+v", is.Enclosures["a-2"])
				}
				if why, _ := w.log.Doubts(); !reflect.DeepEqual(why, []string{"part-unknown"}) {
					t.Errorf("the run is in doubt as %q", why)
				}
				for _, l := range is.Facts.Links {
					if !l.Up {
						t.Errorf("%s is down, as %v", l.A, l.Why)
					}
				}

				from := time.Now()
				w.act(feed("whip-1", false))
				w.act(feed("whip-2", false))
				if took := time.Since(from); took > time.Second {
					t.Errorf("acts took %v", took)
				}
				w.rest(time.Second)
				if got := w.power("shelf-1", "shelf-2"); got != "main ac-off" {
					t.Errorf("the shelves of r1 and r2 are %s", got)
				}
				c.back(w)
				w.rest(8 * time.Second)
				if got := w.power("shelf-1", "a-1", "b-1"); got != "ac-off ac-off ac-off" {
					t.Errorf("once it is back those of r1 are %s", got)
				}
				if got := w.keeper.State(); got.Parts["r1"] != (reconcile.Part{State: reconcile.Joined}) ||
					got.Enclosures["a-1"].State != reconcile.Joined {
					t.Errorf("once it is back it is %+v, and a-1 %+v", got.Parts["r1"], got.Enclosures["a-1"])
				}
				if got := w.partEvents(seq); !reflect.DeepEqual(got, []string{"part-unknown r1 no-answer", "part-back r1"}) {
					t.Errorf("it was told that %q", got)
				}
			})
		})
	}
}

// An answer that is lost has a word said again, and it is done once.
func TestAnswersThatAreLost(t *testing.T) {
	run(t, each, func(w *world) {
		seq := w.log.Last()
		to := w.to["r1"]
		to.mu.Lock()
		to.lose, to.tell = 2, nil
		to.mu.Unlock()
		w.act(feed("whip-1", false))
		w.rest(time.Second)
		if n := len(to.tell); n != 3 || !reflect.DeepEqual(to.tell[0], to.tell[2]) {
			t.Errorf("it was said %d times: %+v", n, to.tell)
		}
		if got := w.power("shelf-1") + strings.Join(w.partEvents(seq), ""); got != "ac-off" {
			t.Errorf("then it is %s", got)
		}
	})
}

// What a part cannot do is refused at the site, and nothing has changed.
func TestWhatPartsRefuse(t *testing.T) {
	guest := errors.New("a guest")
	run(t, each, func(w *world) {
		seq := w.log.Last()
		_, err := w.keeper.Act(w.Context(), time.Time{}, facts.Act{Link: &facts.LinkAct{Link: "a-1/nv0", To: new("a-3/nv2")}})
		if !errors.Is(err, reconcile.ErrOtherPart) {
			t.Errorf("a plug to another part: %v", err)
		}
		w.to["r2"].refuse = []error{guest}
		if err := w.keeper.SetScale(w.Context(), 2); !errors.Is(err, guest) || w.timing.Scale() != 1 {
			t.Errorf("a scale that a node of a part refuses: %v, and the site goes at %v", err, w.timing.Scale())
		}
		if last := w.log.Last(); last != seq {
			t.Errorf("there were %d events", last-seq)
		}
	})
}

// A part that does not come is waited for as long as what runs the networks and the plant. Then the site goes on without it, and
// has it as any that is lost. One whose nodes are slow is there.
func TestAPartThatNeverComes(t *testing.T) {
	runWithout(t, two, "r1", func(w *world) {
		from := time.Now()
		if is := w.keeper.State().Parts["r1"]; is.State != reconcile.Joining {
			t.Errorf("at first it is %+v", is)
		}
		if away := w.parts.Settled(w.Context()); !slices.Equal(away, []string{"r1"}) || time.Since(from) != beside.Arriving {
			t.Errorf("after %v there are away %q", time.Since(from), away)
		}
		w.keeper.Miss("r1")
		w.keeper.Miss("r2") // which is there
		is := w.keeper.State()
		if part := is.Parts["r1"]; part.State != reconcile.Unknown || part.Why != beside.NoAnswer ||
			w.timing.Now().Sub(part.Since) < beside.Arriving || is.Enclosures["a-1"].State != reconcile.Unknown {
			t.Errorf("then it is %+v, and a-1 %+v", part, is.Enclosures["a-1"])
		}
		if why, _ := w.log.Doubts(); !slices.Equal(why, []string{"part-unknown"}) {
			t.Errorf("the run is in doubt as %q", why)
		}
		w.act(feed("whip-1", false))
		w.beginPart("r1")
		w.rest(5 * time.Second)
		if got := w.power("shelf-1"); got != "ac-off" || w.keeper.State().Parts["r1"].State != reconcile.Joined {
			t.Errorf("once it came its shelf is %s", got)
		}
		if got := w.partEvents(0); !slices.Equal(got, []string{"part-unknown r1 no-answer", "part-back r1"}) {
			t.Errorf("it was told that %q", got)
		}
		if away := w.parts.Settled(w.Context()); away != nil {
			t.Errorf("there are away %q", away)
		}
	})
}
