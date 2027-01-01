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
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/roost/platform/statekey/statekeytest"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/site"
)

const (
	slotGUID  = "q:card.guid.P1"
	firstGUID = "02005e0300002001"
	slotFault = "f:card.misseat"
	newMAC    = "02:00:5E:00:30:01"
	newGUID   = "02005e0300003001"
	cardMAC   = "02:00:5E:00:90:01"
)

// addressed is slotted with an address at the card itself too, which is another one there, as both are of captures. The server
// alone shows a GUID that is made from it.
func addressed(r *rig, s *site.Site, a, b *fake.Config) {
	slotted(r, s, a, b)
	a.Numbers[slotGUID] = firstGUID
	a.Shows = map[string]string{"/redfish/v1/Slot#/SerialNumber": slotSerial, "/redfish/v1/Slot#/MACAddress": slotMAC,
		"/redfish/v1/Other#/SerialNumber": "q:nv0.serial"}
	a.Numbers["q:nv0.serial"] = "N-1"
	b.Numbers["q:board.mac.P1"] = cardMAC
}

func numbered(numbers string) string { return `{"parts":{"board":{` + numbers + `}}}` }

// gives has the card do an act that is given to the site, whether or not the site has read the card since.
func (r *rig) gives(act, body string) {
	r.Helper()
	if out := r.give(to(act, body, "b"))["b"]; !out.Done {
		r.Fatalf("%s %s = %+v", act, body, out)
	}
}

// inSlot checks the serial number, the address and the GUID that a shows of the card, and whether it still sits badly.
func (r *rig) inSlot(what, serial, mac, guid string, faulty bool) {
	r.Helper()
	m, err := r.a.Machine(r.Context())
	if err != nil {
		r.Fatal(err)
	}
	_, is := m.State[slotFault]
	r.want(what, []string{m.State[slotSerial].Text, m.State[slotMAC].Text, m.State[slotGUID].Text, fmt.Sprint(is)},
		[]string{serial, mac, guid, fmt.Sprint(faulty)})
}

func (r *rig) misseat() {
	r.Helper()
	r.do(r.a, "machine-misseat", map[string]any{"component": "card"})
	r.passes(3)
}

func TestTheNumbersOfACardChange(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.inSlot("at first", "B-1", firstMAC, firstGUID, false)
		r.misseat()
		r.gives("machine-identity", numbered(`"serial":"B-9","mac.P1":"`+newMAC+`"`))
		r.passes(3)
		r.inSlot("both numbers changed", "B-9", newMAC, newGUID, true)
		r.gives("machine-identity", numbered(`"mac.P1":"`+cardMAC+`"`))
		r.passes(3)
		r.inSlot("the address of its start again", "B-9", firstMAC, firstGUID, true)
		r.gives("machine-identity", numbered(`"serial":"B-1"`))
		r.passes(3)
		r.inSlot("all as at the start", "B-1", firstMAC, firstGUID, true)
		r.want("told", r.told(), slices.Repeat([]string{"operator b machine-identity="}, 3))
		r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference(nil))
	})
}

// unread is a node whose changes nobody gets to read while gate is there.
type unread struct {
	*fake.Node
	mu   sync.Mutex
	gate chan struct{}
}

func (u *unread) Changes(ctx context.Context, after uint64) (nodeapi.Changes, error) {
	u.mu.Lock()
	gate := u.gate
	u.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			return nodeapi.Changes{}, ctx.Err()
		}
	}
	return u.Node.Changes(ctx, after)
}

func (u *unread) ChangesWait(ctx context.Context, after uint64, mark string, wait time.Duration) (nodeapi.Changes, error) {
	if wait == 0 {
		return u.Changes(ctx, after)
	}
	return u.Node.ChangesWait(ctx, after, mark, wait)
}

func (u *unread) shut() (open func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	gate := make(chan struct{})
	u.gate = gate
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.gate = nil
		close(gate)
	}
}

const renumber, replace = "machine-identity", "machine-replace"

type told struct{ act, body string }

// What is given right behind another act is not read by itself.
func TestTheNumbersOfACardChangeFast(t *testing.T) {
	for name, c := range map[string]struct {
		acts   []told
		faulty bool // the server still has its fault of the card, which a new one has not
	}{
		"twice": {[]told{{renumber, numbered(`"serial":"B-8"`)}, {renumber, numbered(`"serial":"B-9"`)}}, true},
		"and then another card": {[]told{{renumber, numbered(`"serial":"B-8"`)},
			{replace, `{"component":"board","serial":"B-9"}`}}, false},
		"of another card": {[]told{{replace, `{"component":"board","serial":"B-8"}`},
			{renumber, numbered(`"serial":"B-9"`)}}, false},
		"after a card that went by": {[]told{{replace, `{"component":"board","serial":"B-1"}`},
			{renumber, `{"resources":{"/redfish/v1/Board":{"serial":"B-9"}}}`}}, false},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
				addressed(r, s, a, b)
				b.Shows = map[string]string{"/redfish/v1/Board#/SerialNumber": "q:board.serial"}
			}, func(r *rig) {
				u := &unread{Node: r.b}
				r.join("b", u, 2)
				r.misseat()
				open := u.shut()
				synctest.Wait()
				for _, g := range c.acts {
					r.gives(g.act, g.body)
				}
				open()
				r.passes(3)
				m, _ := r.a.Machine(r.Context())
				_, faulty := m.State[slotFault]
				r.want("its serial number", m.State[slotSerial].Text, "B-9")
				r.want("it still sits badly", faulty, c.faulty)
			})
		})
	}
}

// What was given and was read long since says nothing of a number that comes later by another way.
func TestAnotherCardAfterItsNumberWasGiven(t *testing.T) {
	for name, before := range map[string]func(r *rig){
		"to a node that refused it": func(r *rig) {
			body := numbered(`"serial":"B-9","mac.none":"` + newMAC + `"`)
			r.want("the act", r.give(to(renumber, body, "b"))["b"].Reason, "invalid")
		},
		"and is no longer its own": func(r *rig) {
			r.gives(renumber, numbered(`"serial":"B-9"`))
			r.passes(3)
			r.gives(renumber, numbered(`"serial":"B-8"`))
		},
		"by a replacement by itself": func(r *rig) {
			r.gives(replace, `{"component":"board","serial":"B-1"}`)
			r.passes(3)
			r.do(r.a, "machine-misseat", map[string]any{"component": "card"})
			r.gives(renumber, numbered(`"serial":"B-7"`))
			r.passes(3)
			m, _ := r.a.Machine(r.Context())
			if _, faulty := m.State[slotFault]; !faulty {
				r.Error("the same card came as another")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, addressed, func(r *rig) {
				before(r)
				r.passes(3)
				r.misseat()
				r.swap("B-9")
				m, _ := r.a.Machine(r.Context())
				_, faulty := m.State[slotFault]
				r.want("it still sits badly", faulty, false)
				r.want("its serial number", m.State[slotSerial].Text, "B-9")
			})
		})
	}
}

// A read that was under way beside an act need not show it, and says nothing of what was given.
func TestWhatIsGivenWaitsForItsRead(t *testing.T) {
	k := &Keeper{site: &site.Site{Kinds: map[string]site.Kind{"dpu": {Identity: "board"}},
		Enclosures: map[string]site.Enclosure{"b": {Kind: "dpu", In: "a", Part: "card"}}}, hardware: map[string]*hardware{}}
	n := &node{enclosure: "b"}
	read := func(serial string) {
		n.reads++
		n.state = map[string]nodeapi.Value{"q:board.serial": {Text: serial}}
		k.identify(n)
	}
	give := func(act, serial string) {
		body := numbered(`"serial":"` + serial + `"`)
		if act == replace {
			body = `{"component":"board","serial":"` + serial + `"}`
		}
		k.giving(map[string]*node{"b": n}, to(act, body, "b"))
	}
	read("B-1")
	give(renumber, "B-2")
	n.acts = 1
	read("B-1")
	n.acts, n.gave = 0, n.reads+1 // the next one began before the act was over
	read("B-1")
	read("B-2")
	if h := k.hardware["b"]; h.swaps != 0 || h.also != "B-2" || len(n.given) != 0 {
		t.Errorf("after a change of its number the card is %+v, and %v are left", h, n.given)
	}

	n.acts = 1
	give(replace, "B-3")
	read("B-3")
	give(renumber, "B-4")
	read("B-4")
	if h := k.hardware["b"]; h.swaps != 1 {
		t.Errorf("after another card and a change of its number there came %d", h.swaps)
	}
}

func TestTheNumbersGivenToACardAreBounded(t *testing.T) {
	k := &Keeper{site: &site.Site{Kinds: map[string]site.Kind{"dpu": {Identity: "board"}},
		Enclosures: map[string]site.Enclosure{"b": {Kind: "dpu", In: "a", Part: "card"}}}}
	n := &node{enclosure: "b"}
	for i := range maxGiven + 2 {
		k.giving(map[string]*node{"b": n}, to(renumber, numbered(fmt.Sprintf(`"serial":"B-%d"`, i)), "b"))
	}
	if len(n.given) != maxGiven || n.given[0].serial != "B-2" || n.given[maxGiven-1].serial != fmt.Sprint("B-", maxGiven+1) {
		t.Errorf("%d are kept, from %v on", len(n.given), n.given[0])
	}
}

// At an instant of the schedule it is as at once.
func TestTheNumbersOfACardChangeLater(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.misseat()
		at := r.clk.Now().Add(time.Second)
		if _, _, err := r.k.Operate(r.Context(), at, to(renumber, numbered(`"serial":"B-9"`), "b")); err != nil {
			r.Fatal(err)
		}
		r.passes(15)
		r.inSlot("after its instant", "B-9", firstMAC, firstGUID, true)
	})
}

// Another card brings its numbers, and the first one that is put back brings the server's own.
func TestAnotherCardBringsItsNumbers(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.misseat()
		r.gives(replace, `{"component":"board","serial":"B-2","identity":{"mac.P1":"`+newMAC+`"}}`)
		r.passes(3)
		r.inSlot("with another card", "B-2", newMAC, newGUID, false)
		r.misseat()
		r.gives(replace, `{"component":"board","serial":"B-1"}`)
		r.passes(3)
		r.inSlot("with the first again", "B-1", firstMAC, firstGUID, false)
		r.gives(replace, `{"component":"board","serial":"B-3","identity":{"mac.P1":"`+cardMAC+`"}}`)
		r.passes(3)
		r.want("another with the address of the first", []string{r.at(slotSerial), r.at(slotMAC)}, []string{"B-3", cardMAC})
		r.misseat()
		r.gives(replace, `{"component":"board"}`)
		r.passes(3)
		b, _ := r.b.Machine(r.Context())
		a, _ := r.a.Machine(r.Context())
		_, faulty := a.State[slotFault]
		r.want("it still sits badly with one whose number its node made up", faulty, false)
		r.want("the number", a.State[slotSerial], b.State["q:board.serial"])
	})
}

// Whoever joins late, or again, learns which card it has. That is no new card.
func TestASlotThatIsToldOfTheCardItHas(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.misseat()
		r.k.Leave("a")
		r.gives(renumber, numbered(`"serial":"B-9","mac.P1":"`+newMAC+`"`))
		r.passes(3)
		r.join("a", r.a, 2)
		r.inSlot("once it has joined again", "B-9", newMAC, newGUID, true)
		r.a.Restart()
		r.passes(3)
		r.inSlot("in its next run", "B-9", newMAC, newGUID, false)
		r.misseat()
		r.b.Restart()
		r.passes(3)
		r.inSlot("in the next run of the card", "B-1", firstMAC, firstGUID, true)
	})
}

// What somebody else does to the part at the server is put right as a change of numbers: it is the same card all along.
func TestTheNumbersThatSomebodyElseChanges(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.misseat()
		r.do(r.a, renumber, map[string]any{"parts": map[string]any{"card": map[string]string{"mac.P1": newMAC}}})
		r.passes(3)
		r.inSlot("an address", "B-1", firstMAC, firstGUID, true)
		r.want("told", r.told(), []string{"reasserted a " + slotMAC + "=" + firstMAC})
		r.do(r.a, replace, map[string]any{"component": "card", "serial": "X-1"})
		r.passes(3)
		r.inSlot("another part", "B-1", firstMAC, firstGUID, false)
		r.want("told", r.told(), []string{"reasserted a " + slotSerial + "=B-1"})
	})
}

// A number that the card does not have is the server's alone.
func TestANumberThatTheCardDoesNotHave(t *testing.T) {
	const uuid = "q:card.uuid"
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		addressed(r, s, a, b)
		a.Numbers[uuid] = "00000000-0000-4000-8000-000000000001"
	}, func(r *rig) {
		const other = "00000000-0000-4000-8000-000000000002"
		change := func(text string) {
			r.Helper()
			out := r.give(to(renumber, `{"parts":{"card":{"uuid":"`+text+`"}}}`, "a"))["a"]
			r.want("the act", out.Done, true)
			r.passes(3)
		}
		change(other)
		r.want("it stays", r.at(uuid), other)
		r.gives(renumber, numbered(`"serial":"B-9"`))
		r.passes(3)
		r.want("beside a number of the card", r.at(uuid), other)
		r.do(r.a, replace, map[string]any{"component": "card", "serial": "X-1"})
		r.passes(3)
		r.want("after another part was put right", r.at(uuid), other)
	})
}

// A text that is no address is not told as one, and the others are.
func TestANumberOfTheCardThatIsNone(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.b.Set("q:board.mac.P1", nodeapi.Value{Text: "N/A"})
		r.passes(3)
		r.gives(renumber, numbered(`"serial":"B-9"`))
		r.passes(3)
		r.inSlot("beside a serial number", "B-9", firstMAC, firstGUID, false)
		r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference(nil))
	})
}

// The same address in another notation is no other one.
func TestAnAddressInAnotherNotation(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.b.Set("q:board.mac.P1", nodeapi.Value{Text: newMAC})
		r.passes(3)
		r.told()
		r.b.Set("q:board.mac.P1", nodeapi.Value{Text: strings.ToLower(strings.ReplaceAll(newMAC, ":", "-"))})
		r.passes(3)
		r.want("the address", r.at(slotMAC), newMAC)
		r.want("told", r.told(), []string(nil))
	})
}

// A tyto that cannot change the numbers of a part refuses it once, and the card is not put in anew in its place.
func TestTheNumbersAtAnOldServer(t *testing.T) {
	run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
		addressed(r, s, a, b)
		a.Old = true
		r.wrap = func(n *fake.Node) nodeapi.Node { return former{n, r.clk} }
	}, func(r *rig) {
		r.passes(5)
		r.want("its serial number", r.at(slotSerial), "A-1")
		r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference{{slotSerial, "A-1", "B-1", true, false}})
		r.want("told", r.told(), []string(nil))
		r.join("a", former{r.a, r.clk}, 2)
		r.passes(5)
		r.want("told as it joins", r.told(), []string{"refused a " + slotSerial + "=B-1"})
	})
}

func TestTheBaselinesOfACardAndItsServer(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.misseat()
		r.events()
		out := r.give(to("machine-baseline", `{}`, "b"))
		r.want("at the card", out["b"].Done, true)
		r.passes(3)
		r.want("told", r.events(), []string{"operator b machine-baseline="})
		out = r.give(to("machine-baseline", `{}`, "a", "b"))
		r.want("at the server, which had none yet", out["a"].Done, true)
		r.want("at the card again", []any{out["b"].Done, out["b"].Status, out["b"].Reason}, []any{false, 409, "baseline-frozen"})
		r.passes(3)
		r.inSlot("after both", "B-1", firstMAC, firstGUID, true)
	})
}

func TestWhoHoldsANumber(t *testing.T) {
	run(t, addressed, func(r *rig) {
		asks := func(body string, names ...string) map[string]string {
			by := new(HeldByAnotherError)
			_, _, err := r.k.Operate(r.Context(), time.Time{}, to(renumber, body, names...))
			if !errors.As(err, &by) && err != nil {
				r.Errorf("%s = %v", body, err)
			}
			return by.By
		}
		card := map[string]string{"a": "b"}
		none := map[string]string(nil)
		const guid = "02005e0300007001"
		for _, body := range []string{
			`{"parts":{"card":{"serial":"X-1"}}}`,
			`{"parts":{"card":{"mac.P1":"` + newMAC + `"}}}`,
			`{"parts":{"card":{"guid.P1":"` + guid + `"}}}`, // the address of the port would move with it
			`{"parts":{"nv0":{"serial":"N-2"},"card":{"serial":"X-1"}}}`,
			`{"resources":{"/redfish/v1/Slot":{"serial":"X-1"}}}`,
			`{"resources":{"/redfish/v1/Slot/":{"mac":"` + newMAC + `"}}}`,
			`{"parts":{"nv0":{"serial":"N-2"}},"resources":{"/redfish/v1/Slot":{"serial":"X-1"}}}`,
		} {
			r.want("who holds "+body, asks(body, "a"), card)
			r.want("one of two enclosures "+body, asks(body, "b", "a"), card)
		}
		r.want("another part's number", r.at("q:nv0.serial"), "N-1")
		r.inSlot("after all of them", "B-1", firstMAC, firstGUID, false)
		for _, body := range []string{
			`{"parts":{"nv0":{"serial":"N-2"}}}`,
			`{"resources":{"/redfish/v1/Other":{"serial":"N-3"}}}`,
			`{"parts":{"nv0":{"serial":"N-4"},"card":{"serial":"B-1","mac.P1":"` + firstMAC + `"}}}`, // sent back as it was read
			`{"resources":{"/redfish/v1/Other":{"serial":"N-5"},"/redfish/v1/Slot":{"serial":"B-1"}}}`,
		} {
			r.want("who holds "+body, asks(body, "a"), none)
		}
		r.want("another part's number", r.at("q:nv0.serial"), "N-5")
		r.want("what the node refuses", asks(`{"parts":{"card":{"serial":"X-1"}},"more":1}`, "a"), none)
		r.want("a number that is not there", asks(`{"parts":{"card":{"mac.P7":"`+newMAC+`"}}}`, "a"), none)

		r.b.Set("q:board.serial", nodeapi.Value{Validity: "unpowered"})
		r.b.Set("q:board.mac.P1", nodeapi.Value{Validity: "unpowered"})
		r.passes(3)
		r.want("one that the card does not say", asks(`{"parts":{"card":{"serial":"X-2"}}}`, "a"), none)
	})
}

// One that cannot say what shows where has what it does put right.
func TestANumberByAPlaceThatNobodyKnows(t *testing.T) {
	run(t, addressed, func(r *rig) {
		r.a.Refuse(nodeapi.ErrNoAnswer)
		out := r.give(to(renumber, `{"resources":{"/redfish/v1/Slot":{"serial":"X-1"}}}`, "a"))
		r.want("the act", out["a"].Done, true)
		r.passes(3)
		r.want("its serial number", r.at(slotSerial), "B-1")
	})
}

// FuzzWhoHoldsANumber has a card's number at the server never changed, whatever the body of the act is.
func FuzzWhoHoldsANumber(f *testing.F) {
	for _, body := range []string{`{"parts":{"card":{"serial":"X-1"}}}`, `{"parts":{"card":{"serial":"B-1"}}}`,
		`{"parts":{"card":{"guid.P1":"02005e0300007001"},"nv0":{"serial":"N"}}}`, `{"parts":{"nv0":{"serial":"N"}}}`,
		`{"Parts":{"card":{"serial":"X-1"}}}`, `{"parts":{"card":{"serial":"X","serial":"B-1"}}}`, `{"parts":null}`, `{}`,
		`{"parts":{"card":{"mac.P1":"02-00-5e-00-20-01"}},"resources":{"/redfish/v1/Slot":{"serial":"X"}},"waiting":{}}`} {
		f.Add(body)
	}
	says := map[string]string{"serial": "B-1", "mac.P1": cardMAC}
	shows := map[string]string{"serial": "B-1", "mac.P1": firstMAC, "guid.P1": firstGUID}
	blank := strings.NewReplacer(":", "", "-", "", ".", "", " ", "")
	digits := func(text string) string { return strings.ToLower(blank.Replace(text)) }
	f.Fuzz(func(t *testing.T, body string) {
		asked := renumbering([]byte(body))
		if asked == nil {
			return
		}
		held := cardHolds("card", says, shows, asked.Parts["card"])
		changes := false
		for name, text := range asked.Parts["card"] {
			was, is := shows[name]
			changes = changes || is && !strings.Contains(digits(text), digits(was))
		}
		if changes && !held {
			t.Errorf("%q changes a number of the card", body)
		}
		if _, is := asked.Parts["card"]; held && !is {
			t.Errorf("%q names nothing of the card", body)
		}
	})
}

// A restore gives a card and its server what both had, by whatever the card became since.
func TestARestoreOfACardAndItsServer(t *testing.T) {
	another := `{"component":"board","serial":"B-2"}`
	for name, c := range map[string]struct {
		before, since []told
		serial        string
	}{
		"before another card": {nil, []told{{replace, another}}, "B-1"},
		"before other numbers": {nil,
			[]told{{renumber, numbered(`"serial":"B-9","mac.P1":"` + newMAC + `"`)}}, "B-1"},
		"with another card, before the first again": {[]told{{replace, another}},
			[]told{{replace, `{"component":"board","serial":"B-1"}`}}, "B-2"},
		"with another number, before a third": {[]told{{renumber, numbered(`"serial":"B-9"`)}},
			[]told{{renumber, numbered(`"serial":"B-10"`)}}, "B-9"},
		"with another number, before a third and another card": {[]told{{renumber, numbered(`"serial":"B-9"`)}},
			[]told{{renumber, numbered(`"serial":"B-10"`)}, {replace, another}}, "B-9"},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, addressed, func(r *rig) {
				give := func(all []told) {
					for _, g := range all {
						r.gives(g.act, g.body)
						r.passes(3)
					}
				}
				give(c.before)
				r.misseat()
				had, mac, guid := r.saves(), r.at(slotMAC), r.at(slotGUID)
				restores := r.shoot()
				give(c.since)
				restores(r, had)
				r.told()
				r.passes(5)
				r.inSlot("after it", c.serial, mac, guid, true)
				r.want("what differs", r.k.State().Enclosures["a"].Differs, []Difference(nil))
				r.want("told", r.told(), []string(nil))
				r.gives(renumber, numbered(`"serial":"B-7"`))
				r.passes(3)
				r.inSlot("with its next number", "B-7", mac, guid, true)
			})
		})
	}
}

// The next run of a site knows its cards by their start alone, and is given a snapshot of the last.
func TestARestoreOfACardInAnotherRunOfTheSite(t *testing.T) {
	var had Saved
	var restores func(*rig, Saved)
	run(t, addressed, func(r *rig) {
		r.gives(renumber, numbered(`"serial":"B-9"`))
		r.passes(3)
		r.misseat()
		had, restores = r.saves(), r.shoot()
	})
	run(t, addressed, func(r *rig) {
		restores(r, had)
		r.told()
		r.passes(5)
		r.inSlot("after it", "B-9", firstMAC, firstGUID, true)
		r.want("told", r.told(), []string(nil))
	})
}

// shoot has the nodes take their snapshots now, and gives what restores those of a rig, and its keeper.
func (r *rig) shoot() func(*rig, Saved) {
	r.Helper()
	nodes := func(r *rig) []*fake.Node { return []*fake.Node{r.a, r.b} }
	var shots []json.RawMessage
	for _, n := range nodes(r) {
		shot, err := n.Snapshot(r.Context())
		if err != nil {
			r.Fatal(err)
		}
		shots = append(shots, shot)
	}
	return func(r *rig, s Saved) {
		r.Helper()
		r.k.Hold()
		for i, n := range nodes(r) {
			if err := n.Restore(r.Context(), shots[i]); err != nil {
				r.Fatal(err)
			}
		}
		r.restore(s)
	}
}

// A snapshot may be of the moment at which the card has changed and its server was not told yet.
func TestARestoreOfACardThatItsServerWasNotToldOf(t *testing.T) {
	for name, c := range map[string]struct {
		act, body, serial, mac string
		faulty                 bool
	}{
		"another card": {replace, `{"component":"board","serial":"B-2","identity":{"mac.P1":"` + newMAC + `"}}`,
			"B-2", newMAC, false},
		"another number": {renumber, numbered(`"serial":"B-9"`), "B-9", firstMAC, true},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, addressed, func(r *rig) {
				r.misseat()
				had := r.saves()
				r.a.Silence() // or it would be told as soon as the card is read
				r.gives(c.act, c.body)
				synctest.Wait()
				r.a.Answer()
				restores := r.shoot()
				r.want("the server is not told yet", r.at(slotSerial), "B-1")
				r.passes(3)
				restores(r, had)
				r.told()
				r.passes(5)
				guid := map[string]string{firstMAC: firstGUID, newMAC: newGUID}[c.mac]
				r.inSlot("in the end", c.serial, c.mac, guid, c.faulty)
				r.want("told", r.told(), []string(nil))
			})
		})
	}
}

// A card may show what is no number that a part may have. Its server is told of the rest: an act that states one such number is
// refused altogether.
func TestACardWithANumberThatNoPartMayHave(t *testing.T) {
	const model, slotModel, cardGUID = "q:board.part-number", "q:card.part-number", "q:board.guid.P1"
	at := map[statekey.NumberKind][2]string{statekey.MACKind: {"q:board.mac.P1", slotMAC},
		statekey.PortGUIDKind: {cardGUID, slotGUID}, statekey.PartNumberKind: {model, slotModel}}
	for i, c := range statekeytest.Numbers {
		keys, has := at[c.Kind]
		if !has {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			run(t, func(r *rig, s *site.Site, a, b *fake.Config) {
				addressed(r, s, a, b)
				b.Numbers[model], b.Numbers[cardGUID] = "M-1", "02005e0300009001"
			}, func(r *rig) {
				serial := fmt.Sprint("B-", 100+i)
				r.swap(serial)
				r.b.Set(keys[0], nodeapi.Value{Text: c.Text})
				r.passes(5)
				r.gives(renumber, numbered(`"serial":"`+serial+`-B"`))
				r.passes(5)
				r.want("its serial number", r.at(slotSerial), serial+"-B")
				if c.Err == nil && !kindOf(statekey.Key(keys[1])).Same(r.at(keys[1]), c.Text) {
					r.Errorf("the server shows %q for %q", r.at(keys[1]), c.Text)
				}
				r.want("told", slices.DeleteFunc(r.told(), func(e string) bool { return !strings.HasPrefix(e, "refused") }),
					[]string{})
			})
		})
	}
}
