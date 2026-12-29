// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/sineferro/roost/identity"
	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/internal/each"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/site"
)

// The acts that give a part its numbers, and the read of what shows where.
const (
	actReplace   = "machine-replace"
	actRenumber  = nodeapi.MachineIdentity
	readPresents = "machine-presentation"
)

type (
	replaceBody struct {
		Component string            `json:"component"`
		Serial    string            `json:"serial"`
		Identity  map[string]string `json:"identity,omitempty"`
	}
	numbersBody struct {
		Parts     map[string]map[string]string `json:"parts,omitempty"`
		Resources map[string]map[string]string `json:"resources,omitempty"`
		Waiting   json.RawMessage              `json:"waiting,omitempty"` // of what the node answers, and no statement
	}
)

// occupant is an enclosure that is a part of the one that it sits in. It is one thing with one serial number and its other
// numbers, which its own node says.
type occupant struct {
	inner string
	part  string // of the outer one
	as    string // of the inner one, "" where its kind does not say
}

// cardsOf is the cards of each enclosure, by part.
func cardsOf(s *site.Site) map[string][]occupant {
	all := map[string][]occupant{}
	for name, e := range s.Enclosures {
		if e.Part != "" {
			all[e.In] = append(all[e.In], occupant{name, e.Part, s.Kinds[e.Kind].Identity})
		}
	}
	for _, cards := range all {
		slices.SortFunc(cards, func(a, b occupant) int { return cmp.Compare(a.part, b.part) })
	}
	return all
}

// cardPart is the part of an enclosure that has the numbers of all of it, "" for one that is no card in another.
func (k *Keeper) cardPart(enclosure string) string {
	e := k.site.Enclosures[enclosure]
	if e.Part == "" {
		return ""
	}
	return k.site.Kinds[e.Kind].Identity
}

// hardware is what a card is, by all that its nodes said since the site began.
type hardware struct {
	serial string // the last that it said
	// The serial number of the first card, and the one that it was given since.
	first, also string
	numbers     map[string]string // those that it began with, by name
	swaps       int               // how often another card came
}

func (h *hardware) isFirst(serial string) bool { return serial == h.first || serial == h.also }

// slot is what a node was told of a card of it.
type slot struct {
	// What tells the part apart beside its serial number, as the node's run began with it. It stands for what the first card
	// began with: the inventory has these numbers, and so does a virtual machine that runs.
	own map[string]string

	held  map[string]string // the last that it was to have and had, nil for none yet
	rest  map[string]string // the numbers that it then had beside those, which the card does not say
	swaps int               // hardware's then
}

// given is a serial number that an act of the site gives a card, or a new one in its place.
type given struct {
	serial  string
	another bool
}

// begunWith keeps what the parts of a node's run began with. It requires k.mu.
func (k *Keeper) begunWith(n *node, m nodeapi.Machine) {
	n.slots, n.given = map[string]*slot{}, nil
	for _, c := range k.cards[n.enclosure] {
		n.slots[c.part] = &slot{own: map[string]string{}}
	}
	for key, v := range m.State {
		part, _, _ := statekey.Key(key).Identity()
		if s := n.slots[part]; s != nil && v.Validity == "" && statesNumber(statekey.Key(key), v.Text) {
			s.own[strings.TrimPrefix(key, numberKey(part, ""))] = v.Text
		}
	}
}

func numberKey(part, name string) string { return statekey.Quantity(part + "." + name).String() }

// numbersOf is the numbers of a part that the node was read to show, by name.
func (n *node) numbersOf(part string) map[string]string {
	all := map[string]string{}
	for key, v := range n.state {
		if of, _, _ := statekey.Key(key).Identity(); of == part && part != "" && v.Validity == "" && v.Text != "" {
			all[strings.TrimPrefix(key, numberKey(part, ""))] = v.Text
		}
	}
	return all
}

// said is the numbers that a card says it has, by name. The end of a simulator is no news of the hardware, so one whose node is
// gone has the last. It requires k.mu.
func (k *Keeper) said(c occupant) map[string]string {
	if n := k.last[c.inner]; n != nil {
		return n.numbersOf(c.as)
	}
	return nil
}

// identify notes which card an enclosure is that sits in another, as it was just read. Nothing that a node shows tells other
// numbers of a card from another card, so the acts of the site do: any other new serial number is another card's. It requires
// k.mu.
func (k *Keeper) identify(n *node) {
	numbers := n.numbersOf(k.cardPart(n.enclosure))
	serial := numbers["serial"]
	if serial == "" {
		return
	}
	h := k.hardware[n.enclosure]
	if h == nil {
		h = &hardware{serial: serial, first: serial, also: serial, numbers: numbers}
		k.hardware[n.enclosure] = h
	}
	if serial != h.serial {
		same := h.isFirst(serial) && h.isFirst(h.serial) // its node began again
		if at := slices.IndexFunc(n.given, func(g given) bool { return g.serial == strings.TrimSpace(serial) }); at >= 0 {
			same = !slices.ContainsFunc(n.given[:at+1], func(g given) bool { return g.another })
			n.given = n.given[at+1:]
		}
		switch {
		case !same:
			h.swaps++
		case h.isFirst(h.serial):
			h.also = serial
		}
		h.serial = serial
	}
	if n.acts == 0 && n.reads > n.gave {
		n.given = nil // the node was read since, and shows what became of them
	}
}

// maxGiven is how many serial numbers are kept that a card was given and was not read to have. Of more the oldest go.
const maxGiven = 1024

// giving notes the serial numbers that an act is about to give cards. It requires k.mu.
func (k *Keeper) giving(under map[string]*node, o Operator) {
	for name, n := range under {
		part := k.cardPart(name)
		if part == "" {
			continue
		}
		if o.Act == actReplace {
			var of replaceBody
			if json.Unmarshal(o.Body, &of) == nil && of.Component == part {
				n.given = append(n.given, given{strings.TrimSpace(of.Serial), true})
			}
		}
		if o.Act == actRenumber {
			var of numbersBody
			if json.Unmarshal(o.Body, &of) != nil {
				continue
			}
			all := append(slices.Collect(maps.Values(of.Resources)), of.Parts[part])
			for _, numbers := range all { // that of another part never comes to be the card's
				if serial := strings.TrimSpace(numbers["serial"]); serial != "" {
					n.given = append(n.given, given{serial, false})
				}
			}
		}
		n.given = slices.Clone(n.given[max(0, len(n.given)-maxGiven):])
	}
}

// awaitsCard says whether a card of a node joins and was not read yet, so that the node has yet to be told of it. It
// requires k.mu.
func (k *Keeper) awaitsCard(n *node) bool {
	return slices.ContainsFunc(k.cards[n.enclosure], func(c occupant) bool {
		inner := k.nodes[c.inner]
		return inner != nil && !inner.known && !inner.lost
	})
}

// cardNumbers is what a server is to show of a card, by name: what the card says, of what the server shows too. An address, a
// GUID or a UUID that the first card began with is the one that the server began with.
func cardNumbers(part string, h *hardware, s *slot, says, shows map[string]string) map[string]string {
	all := map[string]string{"serial": says["serial"]}
	for name, text := range says {
		key := statekey.Key(numberKey(part, name))
		if _, is := shows[name]; !is {
			continue
		}
		if _, kind, _ := key.Identity(); kind != statekey.SerialKind && kind != statekey.PartNumberKind {
			own, is := s.own[name]
			switch first := h.isFirst(h.serial) && sameNumber(key, h.numbers[name], text); {
			case first && !is, !statesNumber(key, text):
				continue
			case first:
				text = own
			default: // without what a platform writes around it
				_, text, _ = identity.In(text, numberDigits[kind])
			}
		}
		all[name] = text
	}
	return all
}

// cardAsides is what a node should hold of the cards that sit in it. It requires k.mu.
func (k *Keeper) cardAsides(n *node) []aside {
	var all []aside
	for _, c := range k.cards[n.enclosure] {
		says, h, s := k.said(c), k.hardware[c.inner], n.slots[c.part]
		if _, out := n.state[absentKey(c.part)]; says["serial"] == "" || h == nil || s == nil || out {
			continue
		}
		shows := n.numbersOf(c.part)
		is := cardNumbers(c.part, h, s, says, shows)
		a := aside{order: order{repair: s.held != nil && maps.Equal(s.held, is)}, held: true}
		a.part = c.part
		for _, name := range inTurn(is) {
			key := numberKey(c.part, name)
			if !sameNumber(statekey.Key(key), shows[name], is[name]) {
				a.key, a.text, a.held = key, is[name], false
				break
			}
		}
		if a.held {
			maps.DeleteFunc(shows, func(name, text string) bool {
				_, stated := is[name]
				return stated || name != "part-number" && !statesNumber(statekey.Key(numberKey(c.part, name)), text)
			})
			s.held, s.rest, s.swaps = is, shows, h.swaps
			continue
		}
		numbers := map[string]string{}
		if s.held == nil && !h.isFirst(h.serial) || s.held != nil && s.swaps != h.swaps {
			if h.isFirst(h.serial) {
				maps.Copy(numbers, s.own)
			}
			maps.Copy(numbers, is)
			delete(numbers, "serial")
			a.act = nodeapi.Act{Name: actReplace, Body: replaceBody{c.part, is["serial"], numbers}}
		} else {
			if a.repair { // or those that the card does not say would follow what somebody else did
				maps.Copy(numbers, s.rest)
			}
			maps.Copy(numbers, is)
			a.act = nodeapi.Act{Name: actRenumber, Body: numbersBody{Parts: map[string]map[string]string{c.part: numbers}}}
		}
		all = append(all, a)
	}
	return all
}

// recard goes by what a restore gave the cards and what they sit in, and not by what they were since. It requires k.mu.
func (k *Keeper) recard() {
	for name, n := range k.nodes {
		for _, c := range k.cards[name] {
			says, h, s, shows := k.said(c), k.hardware[c.inner], n.slots[c.part], n.numbersOf(c.part)
			if says["serial"] == "" || h == nil || s == nil {
				continue
			}
			agree := func(first bool) bool {
				as := hardware{serial: says["serial"], numbers: h.numbers}
				if first {
					as.first = as.serial
				}
				is := cardNumbers(c.part, &as, s, says, shows)
				return !slices.ContainsFunc(slices.Collect(maps.Keys(is)), func(name string) bool {
					return !sameNumber(statekey.Key(numberKey(c.part, name)), shows[name], is[name])
				})
			}
			// The first card may have had a number then that nobody knows it by any more. What the server shows of it tells.
			if !h.isFirst(says["serial"]) && agree(true) && !agree(false) {
				h.also = says["serial"]
			}
			h.serial = says["serial"]
			s.held = map[string]string{} // what it is told next is no repair
			key := statekey.Serial(c.part)
			if !sameNumber(key, shows["serial"], says["serial"]) && (!h.isFirst(shows["serial"]) || !h.isFirst(says["serial"])) {
				s.swaps = -1 // the snapshot is of before the server was told of another card
			}
		}
	}
}

// inTurn is the names of numbers, that of the serial number first and then the part number's.
func inTurn(numbers map[string]string) []string {
	rank := func(name string) int { return slices.Index([]string{"part-number", "serial"}, name) }
	return slices.SortedFunc(maps.Keys(numbers), func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(b), rank(a)), cmp.Compare(a, b))
	})
}

// reseated has a node be told of the link of a part that it was given anew, whose link is up then. That is nobody's doing but the
// site's, and no repair. It requires k.mu.
func (k *Keeper) reseated(n *node, part string) {
	if _, wanted := k.wants[n.enclosure][widthKey(part)]; wanted {
		n.errand(widthKey(part)).due = dueAlone
	}
}

// inSlot is the enclosure that is the part which an act would replace, or whose number it would change by the name of the part,
// "" for none and for one that says no such number. It requires k.mu.
func (k *Keeper) inSlot(enclosure, act string, body json.RawMessage) string {
	if act == actRenumber {
		if of := renumbering(body); of != nil {
			return k.numberIn(enclosure, of.Parts)
		}
		return ""
	}
	// Whatever else it says, as a node may take more, or less, than is known here.
	var of struct {
		Component string `json:"component"`
	}
	if act != actReplace || jsonv2.Unmarshal(body, &of) != nil {
		return ""
	}
	for _, c := range k.cards[enclosure] {
		if c.part == of.Component && k.said(c)["serial"] != "" {
			return c.inner
		}
	}
	return ""
}

// renumbering is the body of an act that changes numbers, nil for one that the node refuses.
func renumbering(body []byte) *numbersBody {
	var of numbersBody
	if jsonv2.Unmarshal(body, &of, jsonv2.RejectUnknownMembers(true)) != nil {
		return nil
	}
	return &of
}

// numberIn is the enclosure that holds one of the numbers that an act would change, by part and name. It requires k.mu.
func (k *Keeper) numberIn(enclosure string, parts map[string]map[string]string) string {
	n := k.nodes[enclosure]
	if n == nil {
		return ""
	}
	for _, c := range k.cards[enclosure] {
		if cardHolds(c.part, k.said(c), n.numbersOf(c.part), parts[c.part]) {
			return c.inner
		}
	}
	return ""
}

// cardHolds says whether what is asked for would change a number that a card says, by what the server shows of it. One that is
// given as it is changes nothing. The addresses and GUIDs of a part move together, so the card holds all of them or none.
func cardHolds(part string, says, shows, asked map[string]string) bool {
	address := func(name string) bool {
		_, kind, _ := statekey.Key(numberKey(part, name)).Identity()
		return slices.Contains([]statekey.NumberKind{statekey.MACKind, statekey.PortGUIDKind, statekey.NodeGUIDKind}, kind)
	}
	addressed := slices.ContainsFunc(slices.Collect(maps.Keys(says)), address)
	for name, text := range asked {
		was, shown := shows[name]
		if !shown || sameNumber(statekey.Key(numberKey(part, name)), was, text) {
			continue
		}
		if _, is := says[name]; is || addressed && address(name) {
			return true
		}
	}
	return false
}

// numberAt is the last member of the property that shows what an act calls so at a resource.
var numberAt = map[string]string{"mac": "MACAddress", "serial": "SerialNumber", "part-number": "PartNumber", "uuid": "UUID"}

// heldAtPlaces is the enclosures at which an act would change a number of a card by the place that shows it, each with the card.
// Which places these are the node says. One that does not has it put right after the act.
func (k *Keeper) heldAtPlaces(ctx context.Context, o Operator) map[string]string {
	if o.Act != actRenumber {
		return nil
	}
	of := renumbering(o.Body)
	if of == nil || len(of.Resources) == 0 {
		return nil
	}
	asked := map[string]map[string]string{}
	for at, numbers := range of.Resources {
		asked[strings.TrimSuffix(at, "/")] = numbers
	}
	nodes := k.joinedOf(o.Enclosures)
	maps.DeleteFunc(nodes, func(name string, _ nodeapi.Node) bool { return len(k.cards[name]) == 0 })
	parts := each.In(nodes, len(nodes), func(_ string, n nodeapi.Node) map[string]map[string]string {
		var shows struct {
			Redfish []struct{ Path, Pointer, Key string }
		}
		answer, err := nodeapi.Ask(ctx, k.base, k.pace.Limit, func(ctx context.Context) (json.RawMessage, error) {
			return n.Read(ctx, readPresents, "")
		})
		if err != nil || json.Unmarshal(answer, &shows) != nil {
			return nil
		}
		all := map[string]map[string]string{}
		for _, row := range shows.Redfish {
			part, _, _ := statekey.Key(row.Key).Identity()
			for name, text := range asked[strings.TrimSuffix(row.Path, "/")] {
				if numberAt[name] != path.Base(row.Pointer) {
					continue
				}
				if all[part] == nil {
					all[part] = map[string]string{}
				}
				all[part][strings.TrimPrefix(row.Key, numberKey(part, ""))] = text
			}
		}
		return all
	})
	k.mu.Lock()
	defer k.mu.Unlock()
	by := map[string]string{}
	for name := range nodes {
		if card := k.numberIn(name, parts[name]); card != "" {
			by[name] = card
		}
	}
	return by
}
