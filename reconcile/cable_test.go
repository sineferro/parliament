// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

const (
	card  = "host.cable.eth0"
	extra = "host.cable.eth1"
	peer  = "host.link-down.eth0" // the other end of card, there while it is dark
)

// carded gives the trays a second port and two network cards, of which the first of each has a cable to the other's. It gives the
// shelf a port without a cable.
func carded(_ *rig, s *site.Site, a, b *fake.Config) {
	kind := s.Kinds["tray"]
	kind.Ports = map[string]int{"nv0": 2, "nv1": 2, card: 1, extra: 1}
	s.Kinds["tray"], s.Kinds["shelf"] = kind, site.Kind{Ports: map[string]int{"p0": 2}}
	s.Links = append(s.Links, site.Link{A: site.End{Enclosure: "a", Component: card, Width: 1},
		B: site.End{Enclosure: "b", Component: card, Width: 1}})
	for _, c := range []*fake.Config{a, b} {
		c.Links, c.Cards = map[string]int{"nv0": 2, "nv1": 2}, []string{"eth0", "eth1"}
	}
}

func move(link, to string) facts.Act { return facts.Act{Link: &facts.LinkAct{Link: link, To: &to}} }

func (r *rig) link(i int) facts.LinkState { return r.k.State().Facts.Links[i] }

// port is the width of a node's port, or whether the cable of a card is out.
func (r *rig) port(name, component string) string {
	r.Helper()
	m, err := r.timing.nodes[name].Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	if _, out := m.State[component]; out {
		return CableOut
	}
	return m.State[widthKey(component)].Text
}

// dark is whether the card of a node has its other end dark.
func (r *rig) dark(name string) bool {
	r.Helper()
	m, err := r.timing.nodes[name].Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	_, is := m.State[peer]
	return is
}

// cables is the facts on links that the log got since the last call.
func (r *rig) cables() (all []string) {
	is := r.log.After(r.seen, 100000)
	evs, next := is.Events, is.Next
	r.seen = next
	for _, e := range evs {
		if e.Kind == events.Fact {
			all = append(all, fmt.Sprintf("%v %s %s %s %v %v", e.At.Sub(epoch), e.Key, e.Value, e.To, e.Loss, e.Delay))
		}
	}
	return all
}

func TestAMoveIsOutAndIn(t *testing.T) {
	run(t, carded, func(r *rig) {
		r.want("ports without a cable", []string{r.port("a", "nv1"), r.port("a", extra), r.port("shelf", "p0")},
			[]string{"0", CableOut, "0"})
		start := r.clk.Now().Sub(epoch)
		r.act(move("a/nv0", "shelf/p0"))
		r.want("the ports with the plug out", []string{r.port("a", "nv0"), r.port("b", "nv0"), r.port("shelf", "p0")},
			[]string{"0", "0", "0"})
		r.want("what keeps it down", r.link(0).Why, []facts.Cause{{Cause: facts.CauseMoving}})
		r.passes(19)
		r.want("facts before 2 s are over", r.cables(), []string{fmt.Sprint(start, " link/a/nv0 down shelf/p0 0 0s")})
		r.passes(3)
		r.want("facts after", r.cables(), []string{fmt.Sprint(start+2*time.Second, " link/a/nv0 up shelf/p0 0 0s")})
		r.want("the ports with the plug in", []string{r.port("a", "nv0"), r.port("b", "nv0"), r.port("shelf", "p0")},
			[]string{"2", "0", "2"})
		doubts, _ := r.log.Doubts()
		r.want("doubts", doubts, []string(nil))
		r.want("what waits", r.k.State().Waiting, []Waiting{})

		// Power counts where the plug is, and no more where it was.
		r.k.Leave("b")
		r.passes(2)
		r.want("without the node where the plug was", r.port("a", "nv0"), "2")
		r.k.Leave("shelf")
		r.passes(2)
		r.want("without the node where it is", r.port("a", "nv0"), "0")
	})
}

func TestAMoveWithinAMove(t *testing.T) {
	run(t, carded, func(r *rig) {
		start := r.clk.Now().Sub(epoch)
		r.act(move("a/nv0", "shelf/p0"))
		r.passes(10)
		r.act(move("a/nv0", "b/nv1"))
		r.passes(25)
		r.want("facts", r.cables(), []string{
			fmt.Sprint(start, " link/a/nv0 down shelf/p0 0 0s"),
			fmt.Sprint(start+time.Second, " link/a/nv0 down b/nv1 0 0s"),
			fmt.Sprint(start+3*time.Second, " link/a/nv0 up b/nv1 0 0s")})
		r.want("the ports", []string{r.port("a", "nv0"), r.port("b", "nv0"), r.port("b", "nv1"), r.port("shelf", "p0")},
			[]string{"2", "0", "2", "0"})
	})
}

func TestTheEndOfAMoveIsNotTakenBack(t *testing.T) {
	run(t, carded, func(r *rig) {
		r.act(move("a/nv0", "shelf/p0"))
		w := r.k.State().Waiting
		if len(w) != 1 || !slices.Equal(w[0].Act.Plugged.Links, []string{"a/nv0"}) {
			r.Fatalf("there waits %+v", w)
		}
		if err := r.k.Cancel(w[0].ID); !errors.Is(err, ErrOver) {
			r.Errorf("Cancel = %v", err)
		}
		later := r.later(time.Hour, bus(true))
		_, all := r.k.Schedule()
		r.want("the schedule", all, []Entry{{later, "facts-bus", bus(true).Bus, r.timing.Now().Add(time.Hour)}})
		r.k.Clear()
		r.want("what waits after all were taken back", r.k.State().Waiting, w)
	})
}

// The two seconds are the site's.
func TestAMoveStandsWithTheSite(t *testing.T) {
	run(t, carded, func(r *rig) {
		r.act(move("a/nv0", "shelf/p0"))
		r.passes(10)
		r.setScale(0)
		r.passes(30)
		r.want("in a pause", r.link(0).Up, false)
		r.setScale(1)
		r.passes(12)
		r.want("after it", r.link(0).Up, true)
	})
}

// The carrier of a card goes and comes with its link, by one act at the instant of that.
func TestACardFollowsItsCable(t *testing.T) {
	run(t, carded, func(r *rig) {
		r.want("the card at the start", r.port("a", card), "")
		pull := func(out bool) nodeapi.Act {
			return nodeapi.Act{Name: "machine-cable", Body: cableBody{"host", "eth0", out}}
		}
		path := func(out bool) facts.Act { return facts.Act{Path: &facts.PathAct{Path: "a/" + card, Out: out}} }
		r.timing.asked = nil
		r.act(path(true))
		r.want("Together", r.timing.asked,
			[]asked{{r.clk.Now(), r.clk.Now(), map[string][]nodeapi.Act{"a": {pull(true)}, "b": {pull(true)}}}})
		r.passes(2)
		got := r.events()
		slices.Sort(got)
		r.want("events", got, []string{"change a " + card + "=cable-out", "change b " + card + "=cable-out",
			"fact  link/a/" + card + "=down", "fact  path/a/" + card + "=out"})
		r.do(r.a, "machine-cable", map[string]any{"computer": "host", "port": "eth0", "out": false})
		r.passes(3)
		r.want("somebody else put it back", r.port("a", card), CableOut)
		r.want("told", r.told(), []string{"reasserted a " + card + "=cable-out"})
		r.act(path(false))
		r.want("the card with its cable back", r.port("a", card), "")

		// A computer that is off has no carrier at either end, and all cables are in.
		r.timing.asked = nil
		r.a.Set(fake.HostPower, nodeapi.Value{Text: "off"})
		r.passes(3)
		off := linksAct(portBody{"host", "eth0", false}, linkBody{"nv0", 0})
		r.want("Together", r.timing.asked[0].acts, map[string][]nodeapi.Act{"a": {off}, "b": {off}})
		r.want("the far card without power here", r.dark("b"), true)
		r.want("its cable", r.port("b", card), "")
		r.act(path(true))
		r.a.Set(fake.HostPower, nodeapi.Value{Text: "on"})
		r.passes(3)
		r.want("with power and the cable out", []any{r.dark("b"), r.port("b", card)}, []any{false, CableOut})
	})
}

// What holds a link down may change while it stays down, and the cards at both ends show which it is.
func TestACardWhoseLinkIsDownForAnotherCause(t *testing.T) {
	path := func(out bool) facts.Act { return facts.Act{Path: &facts.PathAct{Path: "a/" + card, Out: out}} }
	act := func(a facts.Act) func(*rig) { return func(r *rig) { r.act(a) } }
	off := func(name string) func(*rig) {
		return func(r *rig) { r.timing.nodes[name].(*fake.Node).Set(fake.HostPower, nodeapi.Value{Text: "off"}) }
	}
	for _, c := range []struct {
		name  string
		steps []func(*rig)
		port  string // of b, where the plug is in the end
		cable string
		dark  []any  // whether the first card of a, and that of b, has a dark far end
		last  string // the last fact on a link, as no other cause of what is down already is one
	}{
		{"a plug that is moved at a computer that is off", []func(*rig){off("b"), act(move("a/"+card, "b/"+extra))},
			extra, "", []any{true, false}, "down b/" + extra},
		{"a cable that is pulled at one", []func(*rig){off("a"), act(path(true))},
			card, CableOut, []any{true, true}, "down "},
		{"a cable that is put back at one", []func(*rig){act(path(true)), off("a"), act(path(false))},
			card, "", []any{true, true}, "down "},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, carded, func(r *rig) {
				for _, step := range c.steps {
					step(r)
					r.passes(3)
				}
				r.passes(int(moveTime / every))
				r.want("the cables", []string{r.port("a", card), r.port("b", c.port)}, []string{c.cable, c.cable})
				r.want("the dark ends", []any{r.dark("a"), r.dark("b")}, c.dark)
				for _, name := range []string{"a", "b"} {
					r.want(name+" differs by", r.k.State().Enclosures[name].Differs, []Difference(nil))
				}
				var told []string
				for _, e := range r.cables() {
					if _, of, is := strings.Cut(e, facts.KeyLink+"a/"+card+" "); is {
						told = append(told, strings.TrimSuffix(of, " 0 0s"))
					}
				}
				r.want("the last fact on the link", told[len(told)-1], c.last)
				if len(told) > 2 {
					r.Errorf("the link changed %d times: %q", len(told), told)
				}
			})
		})
	}
}

func TestACardThatDiffers(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		carded(r, s, a, b)
		a.Cards = []string{"eth0"} // so eth1 is refused
	}, func(r *rig) {
		r.want("a differs by", r.k.State().Enclosures["a"].Differs,
			[]Difference{{Key: extra, Has: CableIn, Wants: CableOut, Refused: true}})
	})
}

func TestStartLeavesCardsAlone(t *testing.T) {
	run(t, carded, func(r *rig) {
		r.k.Leave("a")
		r.k.Leave("b")
		r.passes(1)
		c := tray()
		c.Links, c.Cards = map[string]int{"nv0": 2, "nv1": 2}, []string{"eth0", "eth1"}
		a, b := fake.New(r.clk, c), fake.New(r.clk, c)
		b.Silence()
		go r.k.Join(r.Context(), Newcomer{Enclosure: "a", API: a, Incarnation: 2},
			Newcomer{Enclosure: "b", API: b, Incarnation: 2})
		r.passes(3)
		r.want("the card before the far end was read", []any{r.dark("a"), r.port("a", card)}, []any{false, ""})
		r.passes(60)
		r.want("once that is given up", []any{r.dark("a"), r.port("a", card)}, []any{true, ""})
	})
}

func TestStandInsOfACard(t *testing.T) {
	run(t, carded, func(r *rig) {
		if all := r.k.State().StandIns["tray"]; !slices.Contains(all, DarkCard) {
			r.Errorf("they are %q", all)
		}
	})
}
