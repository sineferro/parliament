// SPDX-License-Identifier: BSD-3-Clause

package platforms

import (
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/sineferro/roost/platform"
	"github.com/sineferro/roost/platform/answerer"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/signal"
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
	k.BMC = bmcOf(c.hw)
	c.feed(k)
	c.ports(k.Ports)
	c.states("powered", k.Powered)
	for _, port := range sorted(k.Ready) {
		c.states("ports."+port+".powered", k.Ready[port])
	}
	c.states("delivers", k.Delivers)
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
	c.states("releasesPerst", k.ReleasesPerst)
	if k.Perst != "" {
		c.perst(k)
	}
	if k.Identity != "" && !c.shown(statekey.Serial(k.Identity)) {
		c.add("identity", "it shows no serial number of %q, and it does of %s", k.Identity, some(c.numbered()))
	}
	c.components("leaks", k.Leaks)
	c.components("flows", k.Flows)
}

// capOf is how a machine takes a cap: by the one input that is the cap of parts which tell their watts, as it is, by a signal of
// its value, or as one of those that a part draws the least of. A cap that a sum or a limit alone gives may let more through.
func capOf(hw *platform.Hardware, is *physics.Device) *site.Cap {
	if is == nil {
		return nil
	}
	defs := map[string]string{}
	for id, s := range hw.Signals {
		defs[id] = s.From
	}
	g, err := signal.Parse(defs)
	if err != nil {
		return nil // no platform that was read has such signals
	}
	signals := map[string]*signal.Expr{}
	for _, s := range g.Signals {
		signals[s.ID] = s.Expr
	}
	var by site.Cap
	for _, p := range is.Parts {
		for _, input := range holding(hw, signals, &signal.Expr{Ref: p.Cap}) {
			if by.Signal != "" && by.Signal != input || p.Tells[physics.Power] == "" {
				return nil
			}
			by.Signal, by.Parts = input, append(by.Parts, statekey.Quantity(p.Tells[physics.Power]).String())
		}
	}
	if by.Signal == "" {
		return nil
	}
	return &by
}

// holding is the inputs that e is never more than, each once.
func holding(hw *platform.Hardware, signals map[string]*signal.Expr, e *signal.Expr) []string {
	switch {
	case e == nil || e.Fn != "" && e.Fn != signal.Least:
		return nil
	case e.Fn == "" && hw.Signals[e.Ref].Input:
		return []string{e.Ref}
	case e.Fn == "":
		return holding(hw, signals, signals[e.Ref])
	}
	var inputs []string
	for _, a := range e.Args {
		inputs = append(inputs, holding(hw, signals, a)...)
	}
	slices.Sort(inputs)
	return slices.Compact(inputs)
}

// bmcOf is the component that is the BMC, "" where the hardware has none as a part. The rule is tyto's: that of its name, else
// the only one of its kind, else the only one that holds its own image.
func bmcOf(hw *platform.Hardware) string {
	const bmc = string(answerer.BMC)
	if _, is := hw.Components[bmc]; is {
		return bmc
	}
	var ofKind, holds []string
	for name, c := range hw.Components {
		if c.Kind == bmc {
			ofKind = append(ofKind, name)
		}
		flashed := slices.ContainsFunc(hw.Wiring[bmc].Flash, func(p string) bool { is, _ := path.Match(p, name); return is })
		if flashed && slices.ContainsFunc(c.Firmware, func(firmware string) bool {
			rule, _ := hw.FirmwareRule(name, firmware)
			return rule.RealisedBy == "controller-reset"
		}) {
			holds = append(holds, name)
		}
	}
	for _, parts := range [][]string{ofKind, holds} {
		if len(parts) == 1 {
			return parts[0]
		}
	}
	return ""
}

// perst requires a choice that has both words.
func (c *check) perst(k *site.Kind) {
	key := k.PerstKey()
	choice, is := c.hw.Components[key.Owner()].Choices[key.Name()]
	switch {
	case !is:
		c.add("perst", "%q is no choice of a component", k.Perst)
	case !slices.Contains(choice.Values, site.PerstAsserted), !slices.Contains(choice.Values, site.PerstReleased):
		c.add("perst", "%q has the values %s, and not %s and %s", k.Perst, some(slices.Clone(choice.Values)),
			site.PerstAsserted, site.PerstReleased)
	}
}

// feed requires every external feed of the hardware, or none, as one that the site never takes would keep the machine on.
func (c *check) feed(k *site.Kind) {
	var external []string
	for _, name := range sorted(c.hw.Power.Sources) {
		if c.hw.Power.Sources[name].External {
			external = append(external, name)
		}
	}
	written := k.External()
	if len(written) == 0 {
		k.SetExternal(external)
		return
	}
	known := true
	for _, name := range written {
		if !slices.Contains(external, name) {
			c.add("feed", "%q is no external feed of it, and it has %s", name, some(slices.Clone(external)))
			known = false
		}
	}
	left := slices.DeleteFunc(external, func(name string) bool { return slices.Contains(written, name) })
	if known && len(left) > 0 {
		c.add("feed", "it leaves out %s, without which the machine may run on", some(left))
	}
}

// hasPort takes any name for a card of a computer that is there, as no platform lists its cards.
func hasPort(hw *platform.Hardware, port string) (is bool) {
	if site.IsCard(port) {
		_, is = hw.Computers[statekey.Key(port).Owner()]
	} else {
		_, is = hw.Links[port]
	}
	return is
}

func (c *check) ports(ports map[string]int) {
	var none, cards []string
	type widths struct{ written, has int }
	wrong := map[widths][]string{}
	for _, port := range sorted(ports) {
		link, is := c.hw.Links[port], hasPort(c.hw, port)
		switch width := ports[port]; {
		case site.IsCard(port):
			if !is {
				cards = append(cards, port)
			}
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

func (c *check) states(what string, states site.States) {
	for _, texts := range states {
		c.texts(what, texts)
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
	part, _, _ := key.Identity()
	if _, is := c.hw.Components[part]; is {
		return true
	}
	return c.shown(key)
}

// numbered is the components whose serial number is shown, which alone can be told to a node.
func (c *check) numbered() []string {
	return slices.DeleteFunc(sorted(c.hw.Components), func(name string) bool { return !c.shown(statekey.Serial(name)) })
}

// shown says whether a stated row of a controller names a key.
func (c *check) shown(key statekey.Key) bool {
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
