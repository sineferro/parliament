// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/nodeapi/fake"
	"github.com/sineferro/parliament/site"
)

const (
	slotSerial = "q:card.serial"
	slotMAC    = "q:card.mac.P1"
	firstMAC   = "02:00:5E:00:20:01"
)

// slotted is demo with b as the part card of a, whose own capture has another serial number there.
func slotted(_ *rig, s *site.Site, a, b *fake.Config) {
	inner := s.Kinds["tray"]
	inner.Identity = "board"
	s.Kinds["inner"] = inner
	s.Enclosures["b"] = site.Enclosure{Kind: "inner", In: "a", Part: "card", From: []string{"bar"}, Need: 1}
	a.Seats, a.Links["card"] = true, 2
	a.Numbers = map[string]string{slotSerial: "A-1", slotMAC: firstMAC, "q:card.part-number": "M-1", "q:card.guid": "N/A"}
	b.Numbers = map[string]string{"q:board.serial": "B-1"}
}

// swap puts another card in, as its own node has it.
func (r *rig) swap(serial string) {
	r.Helper()
	r.do(r.b, "machine-replace", map[string]any{"component": "board", "serial": serial})
	r.passes(3)
}

func (r *rig) at(key string) string {
	r.Helper()
	m, err := r.a.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	return m.State[key].Text
}

// slot checks what a shows of the card, and whether its address is that of the start.
func (r *rig) slot(what, serial string, first bool) {
	r.Helper()
	r.want(what, r.at(slotSerial), serial)
	r.want(what+", its address is the first", r.at(slotMAC) == firstMAC, first)
}

func TestASlotShowsTheCardInIt(t *testing.T) {
	run(t, slotted, func(r *rig) {
		r.slot("at first", "B-1", true)
		r.swap("B-2")
		r.slot("with another card", "B-2", false)
		r.swap("B-1")
		r.slot("with the first again", "B-1", true)
		r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		r.want("events", r.events(), []string{
			"change b q:board.serial=B-2", "change a q:card.guid=B-2 in place of N/A",
			"change a q:card.mac.P1=B-2 in place of " + firstMAC, "change a q:card.serial=B-2",
			"change b q:board.serial=B-1", "change a q:card.guid=N/A", "change a q:card.mac.P1=" + firstMAC,
			"change a q:card.serial=B-1"})
		r.want("acts for an instant", len(r.timing.asked), 0)
	})
}

// The part number is the card's as the serial number is, where both nodes have one.
func TestASlotShowsThePartNumberOfTheCard(t *testing.T) {
	const slotModel, model = "q:card.part-number", "q:board.part-number"
	labelled := func(r *rig, s *site.Site, a, b *fake.Config) {
		slotted(r, s, a, b)
		b.Numbers[model] = "M-7"
	}
	run(t, labelled, func(r *rig) {
		r.slot("at first", "B-1", true)
		r.want("its part number", r.at(slotModel), "M-7")
		r.do(r.b, "machine-replace", map[string]any{"component": "board", "serial": "B-2",
			"identity": map[string]string{"part-number": "M-8"}})
		r.passes(3)
		r.slot("with a card of another model", "B-2", false)
		r.want("its part number", r.at(slotModel), "M-8")
		r.do(r.b, "machine-replace", map[string]any{"component": "board", "serial": "B-2",
			"identity": map[string]string{"part-number": "M-9"}})
		r.passes(3)
		r.want("the part number alone", r.at(slotModel), "M-9")
		r.want("told so far", r.told(), []string(nil))
		r.do(r.a, "machine-replace", map[string]any{"component": "card", "serial": "B-2",
			"identity": map[string]string{"part-number": "X"}})
		r.passes(3)
		r.want("put right", r.at(slotModel), "M-9")
		r.want("told", r.told(), []string{"reasserted a q:card.part-number=M-9"})
		r.swap("B-1")
		r.slot("with the first again", "B-1", true)
		r.want("its part number", r.at(slotModel), "M-7")
		r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference(nil))
	})
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		labelled(r, s, a, b)
		delete(a.Numbers, slotModel)
	}, func(r *rig) {
		r.slot("a server that has no part number there", "B-1", true)
		r.want("told", r.told(), []string(nil))
	})
}

func TestASlotThatSomebodyElseChanges(t *testing.T) {
	run(t, slotted, func(r *rig) {
		other := func() { r.do(r.a, "machine-replace", map[string]any{"component": "card", "serial": "X-1"}) }
		other()
		r.passes(3)
		r.slot("put right", "B-1", true)
		r.want("told", r.told(), []string{"reasserted a q:card.serial=B-1"})
		for range contestedRepairs {
			other()
			r.passes(1)
		}
		r.events()
		for range 30 {
			other()
			r.passes(1)
		}
		r.want("in the 3 s after that", r.told(), slices.Repeat([]string{"reasserted a q:card.serial=B-1"}, 3))
	})
}

// A part that is out is as whoever took it out left it, until it is back.
func TestASlotWhoseCardIsOut(t *testing.T) {
	run(t, slotted, func(r *rig) {
		card := map[string]any{"component": "card"}
		r.do(r.a, "machine-remove", card)
		r.passes(3)
		r.swap("B-2")
		r.slot("while it is out", "B-1", true)
		r.want("it is still out", r.k.State().Enclosures["a"].Differs, []Difference(nil))
		r.do(r.a, "machine-reseat", card)
		r.passes(3)
		r.slot("once it is back", "B-2", false)
		r.want("told", r.told(), []string(nil))
	})
}

// The first card is the one that the site began with, and not the one that is in as a node begins again.
func TestASlotAndRestarts(t *testing.T) {
	run(t, slotted, func(r *rig) {
		r.a.Restart()
		r.passes(3)
		r.slot("a restarted", "B-1", true)
		r.swap("B-2")
		r.a.Restart()
		r.passes(3)
		r.slot("a restarted with another card", "B-2", false)
		r.b.Restart() // which has the number of its start again
		r.passes(3)
		r.slot("b restarted", "B-1", true)
		r.swap("B-3")
		r.b.Silence()
		r.passes(int(limit/every) + 3)
		r.want("b", r.k.State().Enclosures["b"].State, Lost)
		r.a.Restart()
		r.passes(3)
		r.slot("a restarted while b is lost", "B-3", false)
		r.k.Leave("b")
		r.a.Restart()
		r.passes(3)
		r.slot("a restarted while b is gone", "B-3", false)
	})
}

// The change that was read last has a number that the next run, of the same seed, counts and does not list.
func TestASlotInARunOfTheSameSeed(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		slotted(r, s, a, b)
		a.Seed = "0a1b"
	}, func(r *rig) {
		r.a.Set("other", nodeapi.Value{Text: "1"})
		r.passes(1)
		r.told()
		c, err := r.a.Changes(r.Context(), 0)
		if err != nil {
			r.Fatal(err)
		}
		r.a.Restart()
		for i := range c.Seq - 3 { // the act then lists two, and counts one more
			r.a.Set("other", nodeapi.Value{Text: fmt.Sprint(i)})
		}
		r.do(r.a, "machine-replace", map[string]any{"component": "card", "serial": "X",
			"identity": map[string]string{"mac.P1": firstMAC}})
		r.passes(3)
		r.want("told", r.told(), []string{"back a =new-run", "new-run a"})
		r.slot("in the next run", "B-1", true)
	})
}

func TestASlotWhoseCardTellsNothing(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		slotted(r, s, a, b)
		b.Numbers = nil
	}, func(r *rig) {
		r.slot("with no number", "A-1", true)
		r.b.Set("q:board.serial", nodeapi.Value{Validity: "unpowered"})
		r.passes(3)
		r.slot("with one that cannot be read", "A-1", true)
	})
}

func TestASlotThatIsNotTold(t *testing.T) {
	for name, err := range map[string]error{
		"refused":             &nodeapi.Refusal{Status: 400, Reason: "invalid"},
		"done and yet not so": nil,
	} {
		t.Run(name, func(t *testing.T) {
			run(t, slotted, func(r *rig) {
				o := &odd{Node: r.a, do: func(nodeapi.Act) (error, bool) { return err, true }}
				r.join("a", o, 2)
				for i := range 3 {
					r.swap(fmt.Sprint("C-", i))
				}
				r.want("acts", o.acts, 1)
				r.want("told", r.told(), []string{"refused a q:card.serial=C-0"})
				r.want("differences", r.k.State().Enclosures["a"].Differs, []Difference{{slotSerial, "B-1", "C-2", true, false}})
				r.a.Restart()
				o.set(nil)
				r.passes(3)
				r.slot("in its next run", "C-2", false)
			})
		})
	}
	t.Run("a part number that is refused", func(t *testing.T) {
		run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
			slotted(r, s, a, b)
			b.Numbers["q:board.part-number"] = "M-7"
		}, func(r *rig) {
			o := &odd{Node: r.a}
			r.join("a", o, 2)
			acts := o.acts
			o.set(func(nodeapi.Act) (error, bool) { return &nodeapi.Refusal{Status: 400, Reason: "invalid"}, true })
			r.do(r.b, "machine-replace", map[string]any{"component": "board", "serial": "B-1",
				"identity": map[string]string{"part-number": "M-8"}})
			r.passes(5)
			r.want("acts", o.acts-acts, 1)
			r.want("told", r.told(), []string{"refused a q:card.part-number=M-8"})
		})
	})
	t.Run("no answer", func(t *testing.T) {
		run(t, slotted, func(r *rig) {
			o := &odd{Node: r.a, do: func(nodeapi.Act) (error, bool) { return nodeapi.ErrNoAnswer, true }}
			r.join("a", o, 2)
			r.swap("B-2")
			o.set(nil)
			r.passes(2)
			r.slot("once it answers", "B-2", false)
			r.want("told", r.told(), []string(nil))
		})
	})
}

// A new part has its link up. The site has it down again, and nobody else is at fault.
func TestASlotWhoseLinkIsDown(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		slotted(r, s, a, b)
		s.Links[0].A.Component = "card"
	}, func(r *rig) {
		r.act(cable(true))
		r.passes(3)
		r.events()
		r.swap("B-2")
		r.slot("it is told", "B-2", false)
		r.want("its link", r.at("card.link-width"), "0")
		r.want("told", r.told(), []string(nil))
	})
}

// Who starts a site finds the card shown in its slot, however long the card's own node takes, and is not held up by one that
// does not answer.
func TestJoinWaitsForTheCard(t *testing.T) {
	for _, c := range []struct {
		name string
		b    func(b *fake.Node)
		want string
		err  error
	}{
		{"that is slow", func(b *fake.Node) { b.Delay(3*every, 0) }, "B-1", nil},
		{"that is lost", (*fake.Node).Silence, "A-1", ErrLost},
	} {
		t.Run(c.name, func(t *testing.T) {
			run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
				slotted(r, s, a, b)
				s.Enclosures["c"], s.Enclosures["d"] = s.Enclosures["a"], s.Enclosures["b"]
				in := s.Enclosures["d"]
				in.In = "c"
				s.Enclosures["d"] = in
			}, func(r *rig) {
				var a, b fake.Config
				a, b = tray(), tray()
				slotted(nil, demo(), &a, &b)
				outer, inner := fake.New(r.clk, a), fake.New(r.clk, b)
				c.b(inner)
				over, shown := make(chan error, 1), ""
				go func() {
					err := r.k.Join(r.Context(), Newcomer{Enclosure: "c", API: outer}, Newcomer{Enclosure: "d", API: inner})
					m, _ := outer.Machine(r.Context())
					shown = m.State[slotSerial].Text
					over <- err
				}()
				for range 200 {
					r.clk.Advance(every)
					synctest.Wait()
					if len(over) > 0 {
						break
					}
				}
				if err := <-over; !errors.Is(err, c.err) {
					r.Errorf("Join = %v", err)
				}
				r.want("the slot as Join returns", shown, c.want)
			})
		})
	}
}
