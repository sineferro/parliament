// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"

	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/nodeapi"
	"github.com/sineferro/parliament/site"
)

// keyPower is the machine key of a node's AC.
const keyPower = string(statekey.UnitPower)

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

// target is what a machine key should hold, and the act that makes it so, of which a nodeapi.MachineLinks has the one link for a
// body. part is the component or the port that it is of, "" for AC. Targets are compared with ==.
type target struct {
	of   what
	part string
	text string
	act  nodeapi.Act
}

// targets is what the acts of a kind can make of a Want, by machine key.
func targets(k site.Kind, w facts.Want) map[string]target {
	t := map[string]target{}
	if k.Feed != "" {
		is := target{ofAC, "", ACOn, nodeapi.Act{Name: "machine-ac-restore", Body: feedBody{k.Feed}}}
		if !w.AC {
			is.text, is.act.Name = ACOff, "machine-ac-loss"
		}
		t[keyPower] = is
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

// groups parts orders into those that are one act each, in their order. Links go together, as many as an act takes, but for those
// that are alone.
func groups(orders []order, alone map[string]bool) [][]order {
	var all [][]order
	links, bytes := -1, 0 // the last group of links, and what they take
	for _, o := range orders {
		if o.act.Name != nodeapi.MachineLinks || alone[o.key] {
			all = append(all, []order{o})
			continue
		}
		text, _ := json.Marshal(o.act.Body) // it is of words and numbers
		if bytes += len(text) + 1; links < 0 || len(all[links]) == nodeapi.MaxLinks || bytes > nodeapi.MaxLinksBody {
			all = append(all, nil)
			links, bytes = len(all)-1, len(`{"links":[]}`)+len(text)
		}
		all[links] = append(all[links], o)
	}
	return all
}

// one is the act for a group.
func one(group []order) nodeapi.Act {
	if group[0].act.Name != nodeapi.MachineLinks {
		return group[0].act
	}
	links := make([]any, len(group))
	for i, o := range group {
		links[i] = o.act.Body
	}
	return nodeapi.Act{Name: nodeapi.MachineLinks, Body: map[string]any{"links": links}}
}

// textOf is what events and a Difference give for a key as the node holds it.
func (n *node) textOf(key string) string {
	v, there := n.state[key]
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
		if a == keyPower || b == keyPower {
			return cmp.Compare(rank(a), rank(b))
		}
		return cmp.Compare(a, b)
	})
}

func rank(key string) int {
	if key == keyPower {
		return 0
	}
	return 1
}
