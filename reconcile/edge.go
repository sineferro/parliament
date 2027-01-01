// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"errors"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// Input is what comes to a machine from around it, by the signal that takes it.
type Input struct {
	Signal string
	Value  float64
	// A node is told of it when that is off by more than both of these from what it was told, or is none by now.
	Near, Part float64
	None       bool // whether the node is to have none from the site, and whatever it was given is taken back
}

// Edge is what crosses the edges of the machines, as the last reads have it, and the facts of the same moment.
type Edge struct {
	Read  map[string]facts.Reading // by enclosure whose node answers, of the keys of site.Kind's Edge
	Facts facts.State
	Words facts.Words
	Turn  uint64 // another one after each Restore, and after each act of somebody's on a feed or a loop
}

// Why an ActIf came to nothing.
var (
	ErrTurned = errors.New("reconcile: a restore or somebody's act came first")
	ErrBusy   = errors.New("reconcile: the facts cannot change now")
)

// Edge gives what its nodes were read to say. It asks none. Its maps are handed out again while nothing changes, and nobody
// changes them.
func (k *Keeper) Edge() Edge {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	return Edge{Read: k.edgeReads(), Facts: k.model.Graph().State, Words: k.model.Words(), Turn: k.turn}
}

// edgeReads is Edge's Read: what it gave last where that still holds, as a whole and by enclosure. What changed is put into a
// copy. It requires k.mu.
func (k *Keeper) edgeReads() map[string]facts.Reading {
	next, copied := k.edge, false
	change := func() {
		if !copied {
			next, copied = maps.Clone(k.edge), true
		}
	}
	for name, keys := range k.edges {
		n := k.nodes[name]
		had, is := k.edge[name]
		if r := k.above.of(name); r != nil {
			// What it was last heard to do stands while nothing is heard of its part.
			if (r.Edge != nil) != is || !maps.Equal(r.Edge, had) {
				change()
				if next[name] = r.Edge; r.Edge == nil {
					delete(next, name)
				}
			}
			continue
		}
		switch {
		case n == nil || n.is() != Joined:
			if is {
				change()
				delete(next, name)
			}
		case !is || !n.shows(had, keys):
			change()
			next[name] = n.readingOf(keys)
		}
	}
	k.edge = next
	return next
}

// readingOf is what a node holds of keys, of those that can be read.
func (n *node) readingOf(keys []string) facts.Reading { return readingIn(n.state, keys) }

func readingIn(state map[string]nodeapi.Value, keys []string) facts.Reading {
	holds := facts.Reading{}
	for _, key := range keys {
		if v, ok := state[key]; ok && v.Validity == "" {
			holds[key] = v.Text
		}
	}
	return holds
}

// shows says whether readingOf would give what had does.
func (n *node) shows(had facts.Reading, keys []string) bool {
	held := 0
	for _, key := range keys {
		if v, ok := n.state[key]; ok && v.Validity == "" {
			if text, is := had[key]; !is || text != v.Text {
				return false
			}
			held++
		}
	}
	return held == len(had)
}

// Give has each node hold what comes to its machine, by enclosure, in place of what was given before. It waits for none: each is
// told after its next read, of what is not near enough. An act that switches on what is powerless leaves it dark.
func (k *Keeper) Give(inputs map[string][]Input, powerless facts.Powerless) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.inputs = inputs
	k.sayInputs()
	poke(k.moved)
	k.model.Powerless(powerless)
}

// ActIf is Act for all that follows from an Edge, at one instant and as soon as may be. It waits for nothing: the facts have
// changed when it returns, and Run has the nodes told, however long one takes. Nothing is done if the site is not of the turn of
// that Edge any more, or while the facts must not change, as in a Hold, or before an act that is due.
func (k *Keeper) ActIf(turn uint64, acts ...facts.Act) error {
	var all []Waiting
	for _, a := range acts {
		if err := k.check(a); err != nil {
			return err
		}
		all = append(all, Waiting{Act: a})
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	at := k.timing.Now().Add(k.lead())
	switch {
	case k.over:
		return ErrEnded
	case k.half != nil:
		return ErrHalf
	case k.turn != turn:
		return ErrTurned
	case k.gate.shut() || k.waiting.due(at):
		return ErrBusy
	case k.gate.crowded(at): // the lead has shrunk, and a node may be long about what it was told by the one before
		at = k.gate.newest.Add(apart)
	}
	k.gate.acts++
	at, tell := k.change(at, all...)
	k.changed = append(k.changed, changed{at: at, all: tell})
	poke(k.stir)
	return nil
}

// apart is how far the instants of two acts are from each other for each node to do them in their order.
const apart = time.Millisecond

// changed is what the nodes are yet to be told of an ActIf, or of a Word.
type changed struct {
	at   time.Time
	all  sent
	word uint64 // the Word that it is of, 0 for an ActIf
}

// edgesOf is the keys that tell what each enclosure does to what is around it, for a site that goes by them.
func edgesOf(s *site.Site) map[string][]string {
	all := map[string][]string{}
	for name, e := range s.Enclosures {
		if k := s.Kinds[e.Kind]; s.Plant != "" && k.Physics != nil && e.In == "" {
			all[name], _ = k.Edge()
		}
	}
	return all
}

// followEdge has a node's reads give what crosses its machine's edge, without an event for each change. It requires k.mu.
func (k *Keeper) followEdge(n *node) {
	keys := k.edges[n.enclosure]
	if keys == nil {
		return
	}
	kind := k.site.Kinds[k.site.Enclosures[n.enclosure].Kind]
	_, inputs := kind.Edge()
	for _, signal := range inputs {
		keys = append(slices.Clip(keys), statekey.Input(signal).String())
	}
	for _, key := range keys {
		if !n.follows[key] {
			n.follows[key], n.silent[key] = true, true
		}
	}
}

// inputDigits is how many decimals of what the plant gives a node is told.
const inputDigits = 3

// inputAside is an input that a node should hold.
func (n *node) inputAside(in Input, digits int) aside {
	key := statekey.Input(in.Signal).String()
	if in.None {
		_, is := n.state[key]
		return aside{inputOrder(key, in.Signal, ""), !is}
	}
	unit := math.Pow10(digits)
	value := math.Round(in.Value*unit) / unit
	text := strconv.FormatFloat(value, 'f', digits, 64)
	has, err := strconv.ParseFloat(n.state[key].Text, 64)
	near := math.Abs(value-has) <= max(in.Near, in.Part*math.Abs(has)) && (value != 0 || has == 0)
	return aside{inputOrder(key, in.Signal, text), err == nil && near}
}

func inputOrder(key, signal, text string) order {
	return order{key: key, target: target{text: text,
		act: nodeapi.Act{Name: nodeapi.MachineInputs, Body: inputBody{signal, text}}}}
}

// takesInput says whether a node is told of an input by the site.
func (k *Keeper) takesInput(enclosure, key string) bool {
	return key == k.shareKey(enclosure) || slices.ContainsFunc(k.inputs[enclosure], func(in Input) bool {
		return statekey.Input(in.Signal).String() == key
	})
}
