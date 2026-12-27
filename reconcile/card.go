// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/site"
)

type replaceBody struct {
	Component string            `json:"component"`
	Serial    string            `json:"serial"`
	Identity  map[string]string `json:"identity,omitempty"`
}

// occupant is an enclosure that is a part of the one that it sits in. It is one thing with one serial number and one part
// number, which its own node says.
type occupant struct {
	inner       string
	part        string // of the outer one
	says, shows label  // the keys of the inner one's node and of the outer one's
}

// label is what is written on a card, or the machine keys of that.
type label struct{ serial, model string }

func labelOf(part string) label {
	return label{statekey.Serial(part).String(), statekey.PartNumber(part).String()}
}

// slot is what a node has yet to be told of a card of it, and was told.
type slot struct {
	// What tells the part apart beside its serial number, as the node's run began with it. A simulator that learns late whose
	// card it has is no new card, so with the number of the site's first card it is to keep these: the inventory has them, and
	// so does a virtual machine that runs.
	own  map[string]string
	held label // the last that it was told and had
}

// cardsOf is the cards of each enclosure, by part.
func cardsOf(s *site.Site) map[string][]occupant {
	all := map[string][]occupant{}
	for name, e := range s.Enclosures {
		if e.Part != "" {
			all[e.In] = append(all[e.In], occupant{name, e.Part, labelOf(s.Kinds[e.Kind].Identity), labelOf(e.Part)})
		}
	}
	for _, cards := range all {
		slices.SortFunc(cards, func(a, b occupant) int { return cmp.Compare(a.part, b.part) })
	}
	return all
}

// saysKeys is the keys at which an enclosure that is a part of another has its own numbers, empty for any other.
func (k *Keeper) saysKeys(enclosure string) label {
	e := k.site.Enclosures[enclosure]
	if e.Part == "" {
		return label{}
	}
	return labelOf(k.site.Kinds[e.Kind].Identity)
}

// begunWith keeps what the parts of a node's run began with. It requires k.mu.
func (k *Keeper) begunWith(n *node, m nodeapi.Machine) {
	n.slots = map[string]*slot{}
	for _, c := range k.cards[n.enclosure] {
		n.slots[c.part] = &slot{own: map[string]string{}}
	}
	for key, v := range m.State {
		part, _, _ := statekey.Key(key).Identity()
		if s := n.slots[part]; s != nil && v.Validity == "" && statesNumber(statekey.Key(key), v.Text) {
			s.own[strings.TrimPrefix(key, statekey.Quantity(part+".").String())] = v.Text
		}
	}
}

// labelSaid is the numbers that a card says it has, "" for one that it does not say or that was never read. The end of a
// simulator is no news of the hardware, so one whose node is gone has the last. It requires k.mu.
func (k *Keeper) labelSaid(c occupant) label {
	if n := k.last[c.inner]; n != nil {
		return label{n.state[c.says.serial].Text, n.state[c.says.model].Text}
	}
	return label{}
}

// awaitsCard says whether a card of a node joins and was not read yet, so that the node has yet to be told of it. It
// requires k.mu.
func (k *Keeper) awaitsCard(n *node) bool {
	return slices.ContainsFunc(k.cards[n.enclosure], func(c occupant) bool {
		inner := k.nodes[c.inner]
		return inner != nil && !inner.known && !inner.lost
	})
}

// cardAsides is what a node should hold of the cards that sit in it. It requires k.mu.
func (k *Keeper) cardAsides(n *node) []aside {
	var all []aside
	for _, c := range k.cards[n.enclosure] {
		is, s := k.labelSaid(c), n.slots[c.part]
		_, out := n.state[absentKey(c.part)]
		if is.serial == "" || s == nil || out {
			continue
		}
		k.firsts[c.inner] = cmp.Or(k.firsts[c.inner], is.serial)
		body := replaceBody{Component: c.part, Serial: is.serial, Identity: map[string]string{}}
		if is.serial == k.firsts[c.inner] {
			maps.Copy(body.Identity, s.own)
		}
		shown, shows := n.state[c.shows.model]
		if !shows { // so it takes none
			is.model = ""
		} else if is.model != "" {
			body.Identity[strings.TrimPrefix(c.shows.model, statekey.Quantity(c.part+".").String())] = is.model
		}
		a := aside{order: order{key: c.shows.serial, repair: s.held == is}}
		a.part, a.text, a.act = c.part, is.serial, nodeapi.Act{Name: actReplace, Body: body}
		if n.state[c.shows.serial].Text == is.serial {
			if a.held = is.model == "" || shown.Text == is.model; a.held {
				s.held = is
			} else {
				a.key, a.text = c.shows.model, is.model
			}
		}
		all = append(all, a)
	}
	return all
}

// reseated has a node be told of the link of a part that it was given anew, whose link is up then. That is nobody's doing but the
// site's, and no repair. It requires k.mu.
func (k *Keeper) reseated(n *node, part string) {
	if _, wanted := k.wants[n.enclosure][widthKey(part)]; wanted {
		n.errand(widthKey(part)).due = dueAlone
	}
}

const actReplace = "machine-replace"

// inSlot is the enclosure that is the part which an act would replace, "" for none and for one that says no serial number. It
// requires k.mu.
func (k *Keeper) inSlot(enclosure, act string, body json.RawMessage) string {
	var of replaceBody
	if act != actReplace || jsonv2.Unmarshal(body, &of, jsonv2.RejectUnknownMembers(true)) != nil || of.Serial == "" {
		return "" // the node refuses it, or it is of something else
	}
	for _, c := range k.cards[enclosure] {
		if c.part == of.Component && k.labelSaid(c).serial != "" {
			return c.inner
		}
	}
	return ""
}
