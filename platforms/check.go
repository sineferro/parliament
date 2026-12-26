// SPDX-License-Identifier: BSD-3-Clause

package platforms

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sineferro/roost/platform"
	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/site"
)

// check is one kind beside the platform that it names.
type check struct {
	where string
	hw    *platform.Hardware
	sets  map[string]*platform.Set
	wrong []error
}

func (c *check) add(key, format string, a ...any) {
	c.wrong = append(c.wrong, fmt.Errorf("%s.%s: %w: %s", c.where, key, ErrOther, fmt.Sprintf(format, a...)))
}

// kind puts in what k leaves out, and adds what of the rest the platform cannot have.
func (c *check) kind(k *site.Kind) {
	c.feed(k)
	c.ports(k.Ports)
	c.texts("powered", k.Powered)
	c.texts("delivers", k.Delivers)
	if k.Load != "" {
		if c.key("load", k.Load) && statekey.States(statekey.Key(k.Load)) != nil {
			c.add("load", "%q holds a word, and no number of watts", k.Load)
		}
	}
	if k.Share != "" && !c.hw.Signals[k.Share].Input {
		var inputs []string
		for id, s := range c.hw.Signals {
			if s.Input {
				inputs = append(inputs, id)
			}
		}
		c.add("share", "%q is no signal with input: true, and it has %s", k.Share, some(inputs))
	}
	c.components("leaks", k.Leaks)
	c.components("flows", k.Flows)
}

// feed goes by the one external source that a platform may have, by roost's rule.
func (c *check) feed(k *site.Kind) {
	external := ""
	for name, s := range c.hw.Power.Sources {
		if s.External {
			external = name
		}
	}
	if k.Feed == "" {
		k.Feed = external
	} else if k.Feed != external {
		c.add("feed", "%q is no external feed of it, and it has %s", k.Feed, cmp.Or(external, "none"))
	}
}

func (c *check) ports(ports map[string]int) {
	var none, cards []string
	type widths struct{ written, has int }
	wrong := map[widths][]string{}
	for _, port := range sorted(ports) {
		if key := statekey.Key(port); key.Class() == statekey.CableKey {
			if _, is := c.hw.Computers[key.Owner()]; !is {
				cards = append(cards, port)
			}
			continue
		}
		link, is := c.hw.Links[port]
		switch width := ports[port]; {
		case !is:
			none = append(none, port)
		case width == 0:
			ports[port] = link.Width
		case width != link.Width:
			at := widths{width, link.Width}
			wrong[at] = append(wrong[at], port)
		}
	}
	if none != nil {
		c.add("ports", "%s: no component with a link, and it has %s", some(none), some(sorted(c.hw.Links)))
	}
	if cards != nil {
		c.add("ports", "%s: no card of a computer, and its computers are %s", some(cards), some(sorted(c.hw.Computers)))
	}
	first := func(a, b widths) int { return strings.Compare(wrong[a][0], wrong[b][0]) }
	for _, at := range slices.SortedFunc(maps.Keys(wrong), first) {
		c.add("ports", "%s: a width of %d, and the link has %d", some(wrong[at]), at.written, at.has)
	}
}

func (c *check) texts(what string, texts map[string]string) {
	for _, key := range sorted(texts) {
		if !c.key(what, key) {
			continue
		}
		if states := statekey.States(statekey.Key(key)); states != nil && !slices.Contains(states, texts[key]) {
			c.add(what, "%s is never %q, and may be %s", key, texts[key], some(slices.Clone(states)))
		}
	}
}

func (c *check) components(what string, names []string) {
	var none []string
	for _, name := range names {
		if _, is := c.hw.Components[name]; !is {
			none = append(none, name)
		}
	}
	if none != nil {
		c.add(what, "%s: no component, and it has %s", some(none), some(sorted(c.hw.Components)))
	}
}

// key says whether a machine of the platform can hold anything at a key, and adds what it has instead. In doubt it can.
func (c *check) key(what, text string) bool {
	key, err := statekey.Parse(text)
	if err != nil {
		c.add(what, "%q is no machine key, as host.power or q:chassis.power", text)
		return false
	}
	_, computer := c.hw.Computers[key.Owner()]
	_, component := c.hw.Components[key.Owner()]
	switch key.Class() {
	case statekey.QuantityKey:
		if !c.quantity(key) {
			c.add(what, "%q is no signal of it, and it has %s", text, some(sorted(c.hw.Signals)))
			return false
		}
		return true
	case statekey.InputKey:
		if !c.hw.Signals[key.Name()].Input {
			c.add(what, "%q is no signal with input: true", text)
			return false
		}
		return true
	case statekey.StagedKey, statekey.SettingKey, statekey.MediaKey, statekey.CableKey, statekey.LinkDownKey:
		if !computer {
			c.add(what, "%q is of no computer, and it has %s", text, some(sorted(c.hw.Computers)))
		}
		return computer
	}
	owned := computer || component || key.Owner() == statekey.Unit
	switch {
	case slices.Contains([]string{statekey.FaultHold, statekey.FaultOffset}, key.Name()):
		return true
	case !owned:
		c.add(what, "%q is of nothing in it, and it has %s", text,
			some(slices.Concat(sorted(c.hw.Computers), sorted(c.hw.Components))))
		return false
	case slices.Contains([]string{statekey.Activation, statekey.Supplies}, key.Name()):
		return true // a machine may have them, and no guard reads them
	}
	// The word is no matter: a key that is not there is told apart from a word that is not.
	if _, err := c.hw.Guard("mirror(" + text + ") == x"); errors.Is(err, platform.ErrReference) {
		c.add(what, "%q is a key at which it holds nothing", text)
		return false
	}
	return true
}

// quantity says whether a machine may have one: a signal, a part of the identity of a component, a place in its capture, or what
// a stated row of a controller names.
func (c *check) quantity(key statekey.Key) bool {
	id := key.Name()
	if _, is := c.hw.Signals[id]; is || strings.Contains(id, "#") {
		return true
	}
	if part, is := key.Identified(); is {
		if _, is := c.hw.Components[part]; is {
			return true
		}
	}
	for _, s := range c.sets {
		for _, row := range s.Stated {
			if fixed, _, holed := strings.Cut(row.Source, "{"); row.Source == string(key) ||
				holed && strings.HasPrefix(string(key), fixed) {
				return true
			}
		}
	}
	return false
}

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

const mostNamed = 8

// some names what there is, and only counts the rest where that is a lot.
func some(names []string) string {
	slices.Sort(names)
	switch n := len(names); {
	case n == 0:
		return "none"
	case n > mostNamed:
		return fmt.Sprintf("%s and %d more", strings.Join(names[:mostNamed], ", "), n-mostNamed)
	}
	return strings.Join(names, ", ")
}
