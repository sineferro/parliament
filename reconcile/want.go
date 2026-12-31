// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// keyPower is the machine key of a node's AC.
const keyPower = string(statekey.UnitPower)

// feedKey is the key that stands for one external feed of a node that has several. No machine has it: a node shows only
// whether all of them are lost.
func feedKey(feed string) string { return keyPower + "/" + feed }

func isAC(key string) bool { return key == keyPower || strings.HasPrefix(key, keyPower+"/") }

// The values that events and a Difference give for a node's AC. With AC, node.power may be anything but ACOff.
const (
	ACOff = statekey.ACOff
	ACOn  = "ac-on"
)

// The values that events and a Difference give for the cable of a computer's card.
const (
	CableOut = "cable-out"
	CableIn  = "cable-in"
)

// The values that events and a Difference give for the link of a computer's card, as its other end has it.
const (
	LinkDown = "link-down"
	LinkUp   = "link-up"
)

type (
	feedBody struct {
		Feed string `json:"feed"`
	}
	linkBody struct {
		Component string `json:"component"`
		Width     int    `json:"width"`
	}
	portBody struct {
		Computer string `json:"computer"`
		Port     string `json:"port"`
		Up       bool   `json:"up"`
	}
	cableBody struct {
		Computer string `json:"computer"`
		Port     string `json:"port"`
		Out      bool   `json:"out"`
	}
	chooseBody struct {
		Component string `json:"component"`
		Choice    string `json:"choice"`
		Slot      string `json:"slot"`
		Value     string `json:"value"`
	}
	conditionBody struct {
		Component string `json:"component"`
		Health    string `json:"health"`
	}
)

// what is what a target is of, which says how a node shows that it holds it.
type what int

const (
	ofAC     what = iota + 1
	ofWidth       // of the link of a part, by what it is set to, which its width falls short of while the part sits badly
	ofCable       // of a card, whose key is there while the cable is out
	ofFarEnd      // of a card, whose key is there while the cable is in and the other end of it is dark
	ofHealth      // of a detector, or of what shows whether coolant flows
	ofPerst       // of a choice, which has no other act
)

// target is what a machine key should hold, and the act that makes it so, of which one of lists has the one entry for a
// body. part is the component, port or feed that it is of, "" for the AC of a node with one feed. Targets are compared with ==.
type target struct {
	of   what
	part string
	text string
	act  nodeapi.Act
}

// targets is what the acts of a kind can make of a Want, by machine key.
func targets(k site.Kind, w facts.Want) map[string]target {
	t := map[string]target{}
	feeds := k.External()
	for _, feed := range feeds {
		key, is := keyPower, target{ofAC, "", ACOn, nodeapi.Act{Name: "machine-ac-restore", Body: feedBody{feed}}}
		if len(feeds) > 1 {
			key, is.part = feedKey(feed), feed
		}
		if on, apart := w.Feeds[feed]; apart && !on || !w.AC {
			is.text, is.act.Name = ACOff, "machine-ac-loss"
		}
		t[key] = is
	}
	if w.Perst != "" {
		key := k.PerstKey()
		t[key.String()] = target{ofPerst, key.Owner(), w.Perst,
			nodeapi.Act{Name: "machine-choose", Body: chooseBody{key.Owner(), key.Name(), key.Slot(), w.Perst}}}
	}
	for c, port := range w.Ports {
		if site.IsCard(c) {
			card := statekey.Key(c).Parts()
			t[c] = target{ofCable, c, cableText(port.Out),
				nodeapi.Act{Name: "machine-cable", Body: cableBody{card.Owner, card.Name, port.Out}}}
			t[statekey.LinkDown(card.Owner, card.Name).String()] = target{ofFarEnd, c, linkText(port.Dark),
				nodeapi.Act{Name: nodeapi.MachineLinks, Body: portBody{card.Owner, card.Name, !port.Dark}}}
			continue
		}
		t[widthKey(c)] = target{ofWidth, c, strconv.Itoa(port.Width),
			nodeapi.Act{Name: nodeapi.MachineLinks, Body: linkBody{c, port.Width}}}
	}
	for c, health := range w.Conditions {
		t[healthKey(c)] = target{ofHealth, c, health,
			nodeapi.Act{Name: "machine-condition", Body: conditionBody{c, health}}}
	}
	return t
}

func widthKey(component string) string {
	return statekey.Region(component, statekey.LinkWidth).String()
}
func setKey(component string) string { return statekey.Region(component, statekey.LinkSet).String() }
func healthKey(component string) string {
	return statekey.Region(component, statekey.HealthRegion).String()
}

// absentKey is there while a part is out, and takes no act.
func absentKey(component string) string {
	return statekey.Faulted(component, statekey.FaultAbsent).String()
}

// bmcOutKey is there while an enclosure's BMC is out. A kind that no roost told of has it by the name that most have.
func (k *Keeper) bmcOutKey(enclosure string) string {
	return absentKey(cmp.Or(k.site.Kinds[k.site.Enclosures[enclosure].Kind].BMC, nodeapi.BMC))
}

// beside is the keys that a node is followed at for the sake of a target, and not told of.
func (t target) beside() []string {
	if t.of != ofWidth && t.of != ofHealth {
		return nil
	}
	return []string{setKey(t.part), absentKey(t.part)}
}

// out says whether the part of a target is out of its machine. What the node holds of it is as whoever took it left it.
func (n *node) out(t target) bool {
	_, is := n.state[absentKey(t.part)]
	return is
}

// holds says whether the node holds what t asks for at a key. What cannot be read is not known to differ.
func (n *node) holds(key string, t target) bool {
	v, there := n.state[key]
	if t.of == ofWidth {
		if set, is := n.state[setKey(t.part)]; is {
			v, there = set, true
		}
	}
	switch {
	case t.of == ofAC && t.part != "":
		return n.holdsFeed(key, t)
	case v.Validity != "":
		return true
	case t.of == ofAC:
		return (v.Text == ACOff) == (t.text == ACOff)
	case t.of == ofCable:
		return t.text == cableText(there)
	case t.of == ofFarEnd:
		return t.text == linkText(there)
	}
	return there && v.Text == t.text
}

// holdsFeed is holds for one feed of several. By the power that the node shows all of them are lost or not all, and for the rest
// it is as the node said last.
func (n *node) holdsFeed(key string, t target) bool {
	switch power := n.state[keyPower]; {
	case power.Validity != "":
	case power.Text == ACOff:
		return t.text == ACOff
	case !slices.ContainsFunc(n.acKeys, func(key string) bool { return n.fed[key] != ACOff }):
		return false // one is back, and nothing says which
	}
	return n.fed[key] == t.text
}

// heardFeed notes what the node made of an act on one feed of several. One without an answer may have been done.
func (n *node) heardFeed(o order, err error) {
	switch {
	case o.of != ofAC || o.part == "" || isRefusal(err):
	case err != nil:
		delete(n.fed, o.key)
	default:
		n.fed[o.key] = o.text
	}
}

func cableText(out bool) string {
	if out {
		return CableOut
	}
	return CableIn
}

func linkText(down bool) string {
	if down {
		return LinkDown
	}
	return LinkUp
}

// lists is the acts that take many things at one instant: the member that has them, how many, and how long the body may be.
var lists = map[string]struct {
	member      string
	most, bytes int
}{
	nodeapi.MachineLinks:  {"links", nodeapi.MaxLinks, nodeapi.MaxLinksBody},
	nodeapi.MachineInputs: {"inputs", nodeapi.MaxInputs, nodeapi.MaxInputsBody},
}

// groups parts orders into those that are one act each, in their order. Links go together, and inputs, as many as an act takes,
// but for those that are alone.
// A feed comes back before another goes, or a node whose feeds change places would lose its AC between the two.
func groups(orders []order, alone map[string]bool) [][]order {
	goes := func(o order) int {
		if o.of == ofAC && o.text == ACOff {
			return 1
		}
		return 0
	}
	ac := slices.IndexFunc(orders, func(o order) bool { return o.of != ofAC })
	if ac < 0 {
		ac = len(orders)
	}
	slices.SortStableFunc(orders[:ac], func(a, b order) int { return cmp.Compare(goes(a), goes(b)) })
	var all [][]order
	last := map[string]struct{ group, bytes int }{} // of each act that takes many, and what its body takes
	for _, o := range orders {
		list, is := lists[o.act.Name]
		if !is || alone[o.key] {
			all = append(all, []order{o})
			continue
		}
		text, _ := json.Marshal(o.act.Body) // it is of words and numbers
		to, begun := last[o.act.Name]
		if to.bytes += len(text) + 1; !begun || len(all[to.group]) == list.most || to.bytes > list.bytes {
			all = append(all, nil)
			to.group, to.bytes = len(all)-1, len(`{"":[]}`)+len(list.member)+len(text)
		}
		last[o.act.Name] = to
		all[to.group] = append(all[to.group], o)
	}
	return all
}

// one is the act for a group.
func one(group []order) nodeapi.Act {
	name := group[0].act.Name
	list, is := lists[name]
	if !is {
		return group[0].act
	}
	of := make([]any, len(group))
	for i, o := range group {
		of[i] = o.act.Body
	}
	return nodeapi.Act{Name: name, Body: map[string]any{list.member: of}}
}

// textOf is what events and a Difference give for a key as the node holds it.
func (n *node) textOf(key string) string {
	v, there := n.state[key]
	if isAC(key) && key != keyPower {
		if n.state[keyPower].Text == ACOff {
			return ACOff
		}
		return n.fed[key]
	}
	switch statekey.Key(key).Class() {
	case statekey.CableKey:
		return cableText(there)
	case statekey.LinkDownKey:
		return linkText(there)
	}
	return v.Text
}

// inOrder is the keys in the order in which a node is told them: AC first, since its return may reset the others.
func inOrder[T any](m map[string]T) []string {
	return slices.SortedFunc(maps.Keys(m), func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a, b))
	})
}

func rank(key string) int {
	if isAC(key) {
		return 0
	}
	return 1
}
