// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/site"
)

// cabled gives the trays n more links between them, all in the cartridge, and b's node is without the parts that it lacks.
func cabled(n int, lacks ...string) func(*rig, *site.Site, *fake.Config, *fake.Config) {
	return func(_ *rig, s *site.Site, a, b *fake.Config) {
		for i := range n {
			port := fmt.Sprintf("p%03d", i)
			a.Links[port] = 2
			if !slices.Contains(lacks, port) {
				b.Links[port] = 2
			}
			s.Links = append(s.Links, site.Link{A: site.End{Enclosure: "a", Component: port, Width: 2},
				B: site.End{Enclosure: "b", Component: port, Width: 2}, Path: "cartridge"})
		}
	}
}

// down is how many of a node's links are.
func (r *rig) down(n *fake.Node) (down int) {
	r.Helper()
	m, err := n.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	for key, v := range m.State {
		if strings.HasSuffix(key, ".link-width") && v.Text == "0" {
			down++
		}
	}
	return down
}

// atFirst has b do acts by do, and gives how many of its links were down as it was asked for the second: what the first left,
// before a read of b has any more of them set.
func (r *rig) atFirst(b *odd, do func(nodeapi.Act) (error, bool)) *int {
	down, acts := new(int), 0
	b.set(func(a nodeapi.Act) (error, bool) {
		if acts++; acts == 2 {
			*down = r.down(r.b)
		}
		return do(a)
	})
	return down
}

func TestLinksOfANodeAreOneAct(t *testing.T) {
	run(t, cabled(143), func(r *rig) {
		r.act(cable(true))
		acts := r.timing.asked[0].acts
		if len(r.timing.asked) != 1 || len(acts["a"]) != 1 || len(acts["b"]) != 1 {
			r.Errorf("asked %d times, with %d and %d acts", len(r.timing.asked), len(acts["a"]), len(acts["b"]))
		}
		r.want("links down", []int{r.down(r.a), r.down(r.b)}, []int{144, 144})
		r.passes(3)
		r.want("told", r.told(), []string(nil))
	})
}

// The links go down at the instant that the AC does.
func TestLinksOfADarkNodeAreOneAct(t *testing.T) {
	acts := 0
	run(t, cabled(143), func(r *rig) {
		b := &odd{Node: r.b}
		r.join("b", b, 2)
		r.passes(2)
		b.set(nil)
		r.act(bus(true))
		r.want("b's links down at once", r.down(r.b), 144)
		r.passes(3)
		b.mu.Lock()
		acts = b.acts
		b.mu.Unlock()
		r.want("b's links down", r.down(r.b), 144)
	})
	if acts != 2 { // AC, and the links
		t.Errorf("b did %d acts, want 2", acts)
	}
}

// Each link that a node refused is an act of its own, which the lead has room for. What one run refused the next may take.
func TestLinksThatWereRefusedAreAloneInOneRun(t *testing.T) {
	run(t, cabled(20), func(r *rig) {
		b := &odd{Node: r.b}
		r.join("b", b, 2)
		b.set(func(a nodeapi.Act) (error, bool) {
			body, _ := json.Marshal(a.Body)
			return &nodeapi.Refusal{Status: 400}, strings.Contains(string(body), `"p00`)
		})
		r.act(cable(true))
		r.passes(10)
		b.set(nil)
		r.act(cable(false))
		r.passes(3)
		const each = time.Millisecond
		r.timing.mu.Lock()
		r.timing.perAct = each
		r.timing.mu.Unlock()
		acts := func(out bool) int {
			r.timing.asked = nil
			over := make(chan struct{})
			go func() { defer close(over); r.act(cable(out)) }()
			r.passes(3)
			<-over
			one := r.timing.asked[0]
			n := len(one.acts["b"])
			if lead := one.at.Sub(one.now); lead < time.Duration(n)*each {
				r.Errorf("%d acts are told %v ahead", n, lead)
			}
			return n
		}
		r.want("acts on b", acts(true), 11)
		r.b.Restart()
		r.passes(3)
		r.want("acts on its next run", acts(false), 1)
		r.want("the lead", r.k.Lead(), 3*each) // AC, the links and a detector
	})
}

// A node that refuses every link is read between the acts that find that out.
func TestEveryLinkIsRefused(t *testing.T) {
	run(t, cabled(nodeapi.MaxLinks-1), func(r *rig) {
		b := &odd{Node: r.b}
		r.join("b", b, 2)
		r.passes(2)
		r.told()
		b.set(func(nodeapi.Act) (error, bool) { return &nodeapi.Refusal{Status: 400, Reason: "invalid"}, true })
		r.act(cable(true))
		synctest.Wait()
		asked := []int{b.acts - 1} // one was at the instant
		for asked[len(asked)-1] > 0 && len(asked) < 50 {
			was := b.acts
			r.passes(1)
			asked = append(asked, b.acts-was)
		}
		t.Logf("b was asked %d times, after each read %v", b.acts, asked)
		if most := slices.Max(asked); most > 1+2*mostHalved {
			r.Errorf("b was asked %d times after one read", most)
		}
		refused := map[string]bool{}
		for _, e := range r.told() {
			refused[e] = true
		}
		r.want("told of", len(refused), 1+nodeapi.MaxLinks) // once of the act for all
	})
}

func TestGroups(t *testing.T) {
	orders := func(n int, name string) (all []order) {
		for i := range n {
			c := fmt.Sprint(name, i)
			act := nodeapi.Act{Name: nodeapi.MachineLinks, Body: linkBody{c, 0}}
			all = append(all, order{key: c, target: target{ofWidth, c, "0", act}})
		}
		return all
	}
	power := order{key: keyPower, target: target{ofAC, "", ACOn, nodeapi.Act{Name: "machine-ac-restore", Body: feedBody{"f"}}}}
	for _, c := range []struct {
		name   string
		orders []order
		alone  map[string]bool
		sizes  []int
	}{
		{"nothing", nil, nil, nil},
		{"AC and links", append([]order{power}, orders(3, "p")...), nil, []int{1, 3}},
		{"links about another act", append(orders(2, "a"), append([]order{power}, orders(2, "b")...)...), nil, []int{4, 1}},
		{"as many as there may be", orders(nodeapi.MaxLinks, "p"), nil, []int{nodeapi.MaxLinks}},
		{"one more", orders(nodeapi.MaxLinks+1, "p"), nil, []int{nodeapi.MaxLinks, 1}},
		{"one that is alone", orders(4, "p"), map[string]bool{"p1": true}, []int{3, 1}},
	} {
		var sizes []int
		for _, g := range groups(c.orders, c.alone) {
			sizes = append(sizes, len(g))
		}
		want(t, c.name, sizes, c.sizes)
	}

	// Long names fill the body before there are too many, and each but the last has no room for one more.
	long := orders(250, strings.Repeat("n", 90))
	all := groups(long, nil)
	size := func(g []order) int { b, _ := json.Marshal(one(g).Body); return len(b) }
	if len(all) != 2 || size(all[0]) > nodeapi.MaxLinksBody || size(append(all[0], all[1][0])) <= nodeapi.MaxLinksBody {
		t.Errorf("%d groups, of which the first takes %d bytes", len(all), size(all[0]))
	}
	want(t, "all of them", slices.Concat(all...), long)
}

// A node takes all links of an act or none. The one that it refuses is found and named, the others are set, and that ends it.
func TestOneLinkOfManyIsRefused(t *testing.T) {
	run(t, cabled(143, "p077"), func(r *rig) {
		b := &odd{Node: r.b}
		r.join("b", b, 2)
		r.passes(5)
		r.told()
		for _, c := range []struct {
			name  string
			out   bool
			down  int
			value string
		}{{"out", true, 143, "0"}, {"and in again", false, 0, "2"}} {
			b.set(nil)
			r.timing.asked = nil
			r.act(cable(c.out))
			r.want(c.name+": links of b down", r.down(r.b), c.down)
			r.want(c.name+": acts on b", len(r.timing.asked[0].acts["b"]), 2) // the refused one is by itself by now
			r.passes(5)
			r.want(c.name+": told", r.told(), []string{"refused b p077.link-width=" + c.value})
			r.want(c.name+": acts on b", b.acts, 2)
		}
		r.want("b differs in", len(r.k.State().Enclosures["b"].Differs), 1)
	})
}

// A link that was taken before is refused for the first time, at the instant of the act.
func TestALinkIsRefusedAtItsInstant(t *testing.T) {
	run(t, cabled(143), func(r *rig) {
		b, no := &odd{Node: r.b}, &nodeapi.Refusal{Status: 409, Reason: "state"}
		r.join("b", b, 2)
		r.passes(2)
		r.told()
		down := r.atFirst(b, func(a nodeapi.Act) (error, bool) {
			body, _ := json.Marshal(a.Body)
			return no, strings.Contains(string(body), `"p077"`)
		})
		r.act(cable(true))
		r.passes(5)
		r.want("b's links down at first", *down, 0)
		r.want("b's links down", r.down(r.b), 143)
		r.want("told", r.told(), []string{"refused b machine-links=", "refused b p077.link-width=0"})
		if b.acts > 20 {
			r.Errorf("b was asked %d times", b.acts)
		}
		b.set(b.do)
		r.passes(20)
		r.want("acts on b from then on", b.acts, 0)
		if doubts, _ := r.log.Doubts(); !slices.Contains(doubts, events.Refused) {
			r.Errorf("the doubts are %q", doubts)
		}
	})
}

// A part that somebody took out just now keeps the others from their instant, and is no refusal.
func TestAPartOfManyIsTakenOutJustNow(t *testing.T) {
	seats := func(r *rig, s *site.Site, a, b *fake.Config) {
		cabled(143)(r, s, a, b)
		seated(r, s, a, b)
	}
	run(t, seats, func(r *rig) {
		b := &odd{Node: r.b}
		r.join("b", b, 2)
		r.passes(2)
		r.told()
		// It goes as the node is told, so that no read can show it to be out before.
		remove := sync.OnceFunc(func() { r.do(r.b, "machine-remove", map[string]any{"component": "p077"}) })
		down := r.atFirst(b, func(nodeapi.Act) (error, bool) {
			remove()
			return nil, false
		})
		r.act(cable(true))
		r.passes(3)
		r.want("b's links down at first", *down, 1)
		r.want("b's links down", r.down(r.b), 144)
		r.want("told", r.told(), []string(nil))
		r.do(r.b, "machine-reseat", map[string]any{"component": "p077"})
		r.passes(3)
		r.want("b's links down once it is back", r.down(r.b), 144)
		r.want("doubts", r.k.State().Doubts, []string(nil))
	})
}

// Where nobody refuses any link by itself, the others were nevertheless not set at the instant.
func TestAnActOnLinksIsRefusedForAWhile(t *testing.T) {
	run(t, cabled(3), func(r *rig) {
		b, first := &odd{Node: r.b}, true
		r.join("b", b, 2)
		r.passes(2)
		r.told()
		b.set(func(nodeapi.Act) (error, bool) {
			was := first
			first = false
			return &nodeapi.Refusal{Status: 409}, was
		})
		r.act(cable(true))
		r.passes(3)
		r.want("b's links down", r.down(r.b), 4)
		r.want("told", r.told(), []string{"refused b machine-links="})
	})
}

// Half of the links would be taken, and that half does not wait until all that are refused are found.
func TestManyLinksAreRefused(t *testing.T) {
	run(t, cabled(nodeapi.MaxLinks-1), func(r *rig) {
		b := &odd{Node: r.b}
		r.join("b", b, 2)
		r.passes(2)
		b.set(func(a nodeapi.Act) (error, bool) {
			body, _ := json.Marshal(a.Body)
			return &nodeapi.Refusal{Status: 400, Reason: "invalid"}, strings.Contains(string(body), `"p0`)
		})
		r.act(cable(true))
		synctest.Wait()
		if down := r.down(r.b); down < nodeapi.MaxLinks/2 {
			r.Errorf("%d links are down after one read", down)
		}
		r.passes(20)
		r.want("links down", r.down(r.b), nodeapi.MaxLinks-100)
	})
}

// unfit is a node that does not suit a site that needs a call, or any if it says none.
type unfit struct {
	*fake.Node
	why   error
	lacks string
}

func (u unfit) Suits(_ context.Context, calls ...string) error {
	if u.lacks == "" || slices.Contains(calls, u.lacks) {
		return u.why
	}
	return nil
}

// Its Join says which node and why, in words that are not the node's.
func TestANodeThatDoesNotSuitIsNotRead(t *testing.T) {
	refusal := &nodeapi.Refusal{Status: 409, Reason: "its-own-word"}
	for _, c := range []struct {
		why   error
		lacks string
		text  string
	}{
		{nodeapi.ErrTooOld, nodeapi.MachineInputs,
			ErrLost.Error() + ": b: " + nodeapi.ErrTooOld.Error() + " (the site needs tyto v0.18.0 or later)"},
		{refusal, "", ErrLost.Error() + ": b: nodeapi: the node refused"},
	} {
		run(t, nil, func(r *rig) {
			r.k.Leave("b")
			over := make(chan error, 1)
			go func() {
				api := unfit{fake.New(r.clk, tray()), c.why, c.lacks}
				over <- r.k.Join(r.Context(), Newcomer{Enclosure: "b", API: api, Incarnation: 2})
			}()
			r.passes(int(DefaultPace.Limit/every) + 2)
			if err := <-over; !errors.Is(err, ErrLost) || !errors.Is(err, c.why) || err.Error() != c.text {
				r.Errorf("Join = %v, want %s", err, c.text)
			}
		})
	}
}

// changing is a node whose runs may be of different tytos.
type changing struct {
	*fake.Node
	asked atomic.Int32
	old   atomic.Bool
}

func (c *changing) Suits(context.Context, ...string) error {
	c.asked.Add(1)
	if c.old.Load() {
		return nodeapi.ErrTooOld
	}
	return nil
}

// A node is asked whether it suits as it joins and as each run of it is first seen, and not at any other read.
func TestANewRunIsAskedWhetherItSuits(t *testing.T) {
	for _, seed := range []string{"", "0a1b"} { // the next run has another, or the same
		run(t, nil, func(r *rig) {
			config := tray()
			config.Seed = seed
			b := &changing{Node: fake.New(r.clk, config)}
			r.join("b", b, 2)
			r.passes(1)
			if seed == "" {
				b.NewLife() // which is of the same run
			}
			b.Set("x", nodeapi.Value{Text: "1"})
			r.passes(5)
			r.want("asked as it joined", b.asked.Load(), int32(1))
			r.told()
			r.clk.Advance(time.Microsecond)
			b.Restart()
			b.Set("x", nodeapi.Value{Text: "2"})
			r.passes(5)
			r.want("told of a run", r.told(), []string{"back b =new-run", "new-run b"})
			r.want("asked by its next run", b.asked.Load(), int32(2))

			b.old.Store(true)
			r.clk.Advance(time.Microsecond)
			b.Restart()
			b.Set("x", nodeapi.Value{Text: "3"})
			r.passes(int((limit+held)/every) + 5)
			r.want("told of one that is too old", r.told(), []string{"lost b"})
			r.want("its state", r.k.State().Enclosures["b"].State, Lost)
		})
	}
}

// A node that was given its seed has the same one in every run, and may come as far in the next as in the last.
func TestANewRunOfTheSameSeed(t *testing.T) {
	anew := []string{"back a =new-run", "new-run a"}
	for _, c := range []struct {
		name string
		then func(r *rig)
		told []string
	}{
		{"it has done less", func(r *rig) { r.a.Restart() }, anew},
		{"it has done as much", func(r *rig) {
			r.a.Restart()
			r.touch(3)
		}, anew},
		{"it has done more", func(r *rig) {
			r.a.Restart()
			r.touch(9)
		}, anew},
		{"it was away for long", func(r *rig) {
			r.a.Restart()
			r.a.Silence()
			r.passes(int(limit/every) + 5)
			r.touch(3)
			r.a.Answer()
		}, append([]string{"lost a"}, anew...)},
		{"the network was", func(r *rig) {
			r.a.Silence()
			r.passes(int(limit/every) + 5)
			r.touch(3)
			r.a.Answer()
		}, []string{"lost a", "back a"}},
		{"it had a moment without an answer", func(r *rig) {
			r.a.Silence()
			r.passes(2)
			r.touch(3)
			r.a.Answer()
		}, nil},
		{"it no longer has every change", func(r *rig) {
			r.touch(3)
			r.a.DropChanges()
		}, []string{"gap a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, func(_ *rig, _ *site.Site, a, _ *fake.Config) { a.Seed = "0a1b" }, func(r *rig) {
				r.passes(2)
				r.touch(3)
				r.passes(2)
				r.told()
				c.then(r)
				r.passes(5)
				r.want("told", r.told(), c.told)
				r.want("left to accept", r.k.State().Enclosures["a"].NewRun, slices.Contains(c.told, "new-run a"))
				r.touch(1)
				r.passes(3)
				r.want("told after that", r.told(), []string(nil))
			})
		})
	}
}

// touch changes n times what nobody follows on a, a moment after another.
func (r *rig) touch(n int) {
	for i := range n {
		r.clk.Advance(time.Microsecond)
		r.a.Set("x", nodeapi.Value{Text: fmt.Sprint(r.clk.Now(), i)})
	}
}
