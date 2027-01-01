// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

func (w *world) part(name string) reconcile.Part { return w.keeper.State().Parts[name] }

func (w *world) hangs(is bool) {
	for _, to := range w.to {
		to.stands(is)
	}
}

// A part goes by one site. Another has it once the first was not heard for a while, and then the first knows that it has lost it.
func TestTwoSitesAtOnePart(t *testing.T) {
	run(t, each, func(w *world) {
		other := w.another()
		defer other.end()
		w.rest(10 * time.Second)
		if is := other.part("r1"); is.State != reconcile.Joining || is.Why != beside.OtherParent {
			t.Errorf("the second has the part as %+v", is)
		}
		other.act(feed("whip-1", false))
		w.rest(time.Second)
		if got := w.power("shelf-1"); got != "main" || w.part("r1").State != reconcile.Joined {
			t.Errorf("after an act of the second the shelf is %s, and the first has the part as %+v", got, w.part("r1"))
		}

		w.hangs(true)
		w.rest(6 * time.Second)
		if got := w.power("shelf-1"); got != "ac-off" || other.part("r1").State != reconcile.Joined {
			t.Errorf("without the first the shelf is %s, and the second has the part as %+v", got, other.part("r1"))
		}
		w.hangs(false)
		w.rest(10 * time.Second)
		w.act(feed("whip-2", false))
		w.rest(time.Second)
		if got := w.power("shelf-1", "shelf-2"); got != "ac-off main" {
			t.Errorf("after an act of the first, which is back, the shelves are %s", got)
		}
		if is := w.part("r1"); is.State != reconcile.Unknown || is.Why != beside.OtherParent {
			t.Errorf("it has the part as %+v", is)
		}
	})
}

// A site that did not notice that another had its part meanwhile learns it by the next report.
func TestAPartThatAnotherSiteTook(t *testing.T) {
	run(t, each, func(w *world) {
		to := w.to["r1"].to
		slow := make(chan struct{})
		w.to["r1"].mu.Lock()
		w.to["r1"].slow = slow
		w.to["r1"].mu.Unlock()
		w.rest(4 * time.Second) // in which the first hears nothing and is not heard
		other := w.another()
		defer other.end()
		w.rest(time.Second)
		if other.part("r1").State != reconcile.Joined || w.part("r1").State != reconcile.Joined || to != other.to["r1"].to {
			t.Fatalf("the first has it as %+v, and the second as %+v", w.part("r1"), other.part("r1"))
		}
		w.to["r1"].mu.Lock()
		w.to["r1"].slow = nil
		w.to["r1"].mu.Unlock()
		close(slow)
		w.rest(5 * time.Second)
		if is := w.part("r1"); is.State != reconcile.Unknown || is.Why != beside.OtherParent {
			t.Errorf("the first has it as %+v", is)
		}
	})
}

// A part that runs with another file takes nothing of the site, whatever the two differ in.
func TestAPartOfAnotherFile(t *testing.T) {
	for name, change := range map[string]func(*site.Site){
		"a path has another name": func(s *site.Site) { s.Links[0].Path = "tape-1" },
		"a machine is on another feed": func(s *site.Site) {
			e := s.Enclosures["shelf-1"]
			e.From = []string{"whip-2"}
			s.Enclosures["shelf-1"] = e
		},
	} {
		t.Run(name, func(t *testing.T) {
			runWithout(t, each, "r1", func(w *world) {
				s, right := three(), w.cut
				change(s)
				var err error
				if w.cut, err = s.Cut(each); err != nil {
					t.Fatal(err)
				}
				w.beginPart("r1")
				w.rest(5 * time.Second)
				if is := w.part("r1"); is.State != reconcile.Joining || is.Why != beside.OtherFiles {
					t.Errorf("it is %+v", is)
				}
				w.kill("r1")
				w.cut = right
				w.beginPart("r1")
				w.rest(5 * time.Second)
				if is := w.part("r1"); is != (reconcile.Part{State: reconcile.Joined}) {
					t.Errorf("with the file of the site it is %+v", is)
				}
			})
		})
	}
}

// What the clock of a part's computer is off is told where acts would not be in time there.
func TestTheClockOfAPart(t *testing.T) {
	for _, c := range []struct {
		ahead time.Duration
		want  string
	}{{2 * time.Second, "2s"}, {-2 * time.Second, "-2s"}, {40 * time.Millisecond, "40ms"}, {20 * time.Millisecond, ""}} {
		t.Run(c.ahead.String(), func(t *testing.T) {
			runWithout(t, two, "r1", func(w *world) {
				told := func() (all []string) {
					for _, e := range w.log.After(0, 100_000).Events {
						if e.Kind == events.PartClock {
							all = append(all, e.Key+" "+e.Value)
						}
					}
					return all
				}
				w.to["r1"].ahead = c.ahead
				w.beginPart("r1")
				w.rest(5 * time.Second)
				var want []string
				off := time.Duration(0)
				if c.want != "" {
					want, off = []string{"r1 " + c.want}, c.ahead
				}
				if got := told(); !slices.Equal(got, want) || w.part("r1").ClockOff.Duration != off {
					t.Errorf("it is told that %q, and the part is %+v", got, w.part("r1"))
				}
				if why, _ := w.log.Doubts(); slices.Contains(why, events.PartClock) != (off != 0) {
					t.Errorf("the run is in doubt as %q", why)
				}
				w.kill("r1")
				w.to["r1"].ahead = 0
				w.beginPart("r1")
				w.rest(5 * time.Second)
				if off != 0 {
					want = append(want, "r1 off")
				}
				if got := told(); !slices.Equal(got, want) || w.part("r1").ClockOff.Duration != 0 {
					t.Errorf("once it is right it is told that %q, and the part is %+v", got, w.part("r1"))
				}
			})
		})
	}
}

// How far a clock is off is known as well as the way is short. A question that is held, or a slow way, is no sign of anything.
func TestOffBy(t *testing.T) {
	const ms = time.Millisecond
	from := time.Unix(1000, 0)
	for _, c := range []struct {
		name             string
		there, held, way time.Duration // at the answer, by the site's clock, how long it was held, and the way in all
		ahead            time.Duration
		by               time.Duration
		known            bool
	}{
		{"it agrees", 1, 0, 2, 0, 0, true},
		{"held for long", 1001, 1000, 2, 0, 0, true},
		{"held for long, and ahead", 1001, 1000, 2, 30, 29, true},
		{"held for long, and behind", 1001, 1000, 2, -30, -29, true},
		{"a slow way there", 400, 0, 401, 0, 0, false},
		{"a slow way back", 1, 0, 400, 0, 0, false},
		{"a slow way, and far ahead", 200, 0, 400, 1000, 800, true},
		{"at the edge", 1, 0, 2, 20, 0, false},
	} {
		by, known := offBy(from, from.Add((c.held+c.way)*ms), from.Add((c.there+c.ahead)*ms), c.held*ms)
		if by != c.by*ms || known != c.known {
			t.Errorf("%s: %v %v, want %v %v", c.name, by, known, c.by*ms, c.known)
		}
	}
}

// A site that begins anew has what went wrong in the nodes of its parts, and can accept it.
func TestWhatWentWrongBeforeTheSite(t *testing.T) {
	run(t, each, func(w *world) {
		w.nodes["a-1"].Restart()
		bad := nodeapi.Act{Name: "machine-ac-loss", Body: map[string]any{"feed": "nobody's"}}
		if _, err := w.nodes["a-2"].Schedule(w.Context(), time.Time{}, bad); err != nil {
			t.Fatal(err)
		}
		w.rest(5 * time.Second)
		w.end()
		w.beginSite()
		w.rest(10 * time.Second)
		marks := func() []any {
			is := w.keeper.State()
			return []any{is.Enclosures["a-1"].NewRun, is.Enclosures["a-2"].Failed, is.Doubts}
		}
		want := []any{true, []string{nodeapi.ScheduleFailed}, []string{"new-run", "node-failed"}}
		none := []any{false, []string(nil), []string(nil)}
		if got := marks(); !reflect.DeepEqual(got, want) {
			t.Errorf("a new site has %v, want %v", got, want)
		}
		w.keeper.Accept(w.log.Last())
		w.rest(3 * time.Second)
		if got := marks(); !reflect.DeepEqual(got, none) {
			t.Errorf("once accepted it has %v", got)
		}
		w.end()
		w.beginSite()
		w.rest(10 * time.Second)
		if got := marks(); !reflect.DeepEqual(got, none) {
			t.Errorf("the next one has %v", got)
		}
	})
}

// What is accepted while a part is away is accepted there once it is back, and not what went wrong there since.
func TestAnAcceptWithoutThePart(t *testing.T) {
	run(t, each, func(w *world) {
		w.nodes["a-1"].Restart()
		w.rest(5 * time.Second)
		w.to["r1"].stands(true)
		w.rest(7 * time.Second)
		w.keeper.Accept(w.log.Last())
		w.nodes["b-1"].Restart()
		w.to["r1"].stands(false)
		w.rest(10 * time.Second)
		for where, k := range map[string]*reconcile.Keeper{"the part": w.to["r1"].to.keeper, "the site": w.keeper} {
			is := k.State().Enclosures
			if is["a-1"].NewRun || !is["b-1"].NewRun {
				t.Errorf("%s has %v of a-1, which was accepted, and %v of b-1", where, is["a-1"].NewRun, is["b-1"].NewRun)
			}
		}
	})
}

// A node is started for no longer than the part is there.
func TestAStartInAPartThatHangs(t *testing.T) {
	run(t, each, func(w *world) {
		if err := w.parts.Start(w.Context(), "r1", "a-1"); err != nil {
			t.Errorf("a start in a part that is there: %v", err)
		}
		w.to["r1"].stands(true)
		for _, most := range []time.Duration{7 * time.Second, 0} { // and then it is known to be lost
			from := time.Now()
			if err := w.parts.Start(w.Context(), "r1", "a-1"); !errors.Is(err, ErrLost) || time.Since(from) > most {
				t.Errorf("after %v it is %v", time.Since(from), err)
			}
		}
	})
}

// The machines of a part that missed a pause are ahead of the site, so the run is in doubt until a restore. Without a pause it
// is not.
func TestAPartThatMissedAPause(t *testing.T) {
	for _, pauses := range []bool{true, false} {
		run(t, two, func(w *world) {
			s := w.snapshots()
			snap, err := s.Take(w.Context())
			if err != nil {
				t.Fatal(err)
			}
			w.to["r1"].stands(true)
			w.rest(7 * time.Second)
			if pauses {
				for _, scale := range []float64{0, 1} {
					if err := s.SetScale(w.Context(), scale); err != nil {
						t.Fatal(err)
					}
					w.rest(5 * time.Second)
				}
			}
			w.to["r1"].stands(false)
			w.rest(10 * time.Second)
			w.keeper.Accept(w.log.Last())
			missed := func() bool { why, _ := w.log.Doubts(); return slices.Contains(why, "missed") }
			if missed() != pauses {
				t.Errorf("pauses %v: the run is in doubt as it missed one: %v", pauses, missed())
			}
			if err := s.Restore(w.Context(), snap); err != nil {
				t.Fatal(err)
			}
			w.rest(5 * time.Second)
			if missed() {
				t.Errorf("pauses %v: after a restore it is still in doubt", pauses)
			}
		})
	}
}
