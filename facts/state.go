// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/site"
)

// State is every shared fact and what follows from it, by name, ready to be served.
type State struct {
	Feeds      map[string]FeedState      `json:"feeds" doc:"The feeds, by name."`
	Buses      map[string]BusState       `json:"buses" doc:"The buses, by name."`
	Loops      map[string]LoopState      `json:"loops" doc:"The loops of coolant, by name."`
	Paths      map[string]PathState      `json:"paths" doc:"The paths of cables, by name."`
	Links      []LinkState               `json:"links" doc:"The links, in the order of the site file."`
	Leaks      map[string]string         `json:"leaks" doc:"The size of each leak, by enclosure or place."`
	Enclosures map[string]EnclosureState `json:"enclosures" doc:"The enclosures, by name."`
}

// Supply is what a feed or a bus gives, in watts. Drawn is at least so much where Unread names enclosures that take power from it
// and do not say how much. Capacity is 0 for not stated, and nothing is over that.
type Supply struct {
	Drawn    float64  `json:"drawn" doc:"The watts drawn from it, or at least so many where there is 'unread'."`
	Capacity float64  `json:"capacity,omitempty" doc:"The watts that it can give, where the site file says."`
	Over     bool     `json:"over" doc:"Whether more is drawn than it can give."`
	Unread   []string `json:"unread,omitempty" doc:"Those that take power from it and do not say how much."`
}

// FeedState is a feed.
type FeedState struct {
	On bool `json:"on" doc:"Whether it gives power."`
	Supply
}

// BusState is a bus. Shares is the part of what is drawn that each enclosure which delivers to it gives.
type BusState struct {
	Up     bool `json:"up" doc:"Whether it gives power."`
	Broken bool `json:"broken" doc:"Whether it is broken, and so down whatever feeds it."`
	Supply
	Shares map[string]float64 `json:"shares" doc:"The watts that each enclosure which delivers to it gives."`
}

// LoopState is a loop and the state it is in.
type LoopState struct {
	State string `json:"state" doc:"The state that it is in."`
}

// PathState is a path and whether its cables are pulled.
type PathState struct {
	Out bool `json:"out" doc:"Whether its cables are pulled."`
}

// LinkState is a link, each end as enclosure/component. It is up where Why is empty.
type LinkState struct {
	A    string  `json:"a" doc:"One end, as 'enclosure/component'. It is the link's name."`
	B    string  `json:"b" doc:"The other end, whose plug can be moved."`
	Path string  `json:"path" doc:"The path that the cable is of, empty for one of its own."`
	Up   bool    `json:"up" doc:"Whether it is up."`
	Why  []Cause `json:"why,omitempty" doc:"What keeps it down."`
	Cable
}

// Cable is how the cable of a link is not in order. Its zero is one that is.
type Cable struct {
	To    string            `json:"to,omitzero" doc:"The port that the plug of 'b' is in, or is on its way to, if it is another."`
	Loss  float64           `json:"loss,omitzero" doc:"The part of the frames that is lost, each way."`
	Delay duration.Duration `json:"delay,omitzero" doc:"How long a frame takes, each way."`
}

// Cause is one thing that keeps a link down, at an end or, with no Enclosure, between them.
type Cause struct {
	Enclosure string `json:"enclosure,omitempty" doc:"The enclosure at whose end it is. Without one it is between the two."`
	Cause     string `json:"cause" doc:"What it is. For 'no-power' the node does not say that the port is ready."`
}

// The words of a Cause. An end gives the first of its own that holds.
const (
	CausePath     = "path-out"
	CauseMoving   = "moving" // its plug is out, on its way to a port
	CausePosition = "out-of-position"
	CauseAC       = "no-ac"
	CauseGone     = "gone"     // its node left or stopped answering
	CauseUnread   = "not-read" // it has not been read, or not since its AC fell, so nothing says that it has power
	CausePower    = "no-power" // its node does not say that the port is ready, as one without power or whose system is not up
)

// EnclosureState is an enclosure as the shared facts have it.
type EnclosureState struct {
	AC  bool `json:"ac" doc:"Whether it has AC."`
	Out bool `json:"out" doc:"Whether it is out of its position, or what it sits in is."`
	// Feeds is there for an enclosure whose feeds the site tells apart.
	Feeds map[string]bool `json:"feeds,omitempty" doc:"Whether each external feed of its machine has power, where the site feeds them apart."` //nolint:lll // a tag is one line
	// Perst is there for an enclosure that is told of it.
	Perst string `json:"perst,omitempty" doc:"Whether what it sits in holds it in reset, where the site tells it so."`
}

// State is the model as it stands.
func (m *Model) State() State {
	s := State{
		Feeds: map[string]FeedState{}, Buses: map[string]BusState{}, Loops: map[string]LoopState{}, Paths: map[string]PathState{},
		Links: m.Links(), Leaks: map[string]string{}, Enclosures: map[string]EnclosureState{},
	}
	draws := m.draws()
	for name, f := range m.site.Feeds {
		s.Feeds[name] = FeedState{On: !m.off[name], Supply: draws[name].supply(f.Capacity)}
	}
	for name, b := range m.site.Buses {
		from := m.givers(b)
		shares := make(map[string]float64, len(from))
		for _, source := range from {
			shares[source] = draws[name].watts / float64(len(from))
		}
		s.Buses[name] = BusState{Up: m.up[name], Broken: m.broken[name], Supply: draws[name].supply(b.Capacity), Shares: shares}
	}
	for name := range m.site.Loops {
		s.Loops[name] = LoopState{State: m.loop(name)}
	}
	for name, out := range m.paths {
		s.Paths[name] = PathState{Out: out}
	}
	for at, size := range m.leaks {
		if size != LeakNone {
			s.Leaks[at] = size
		}
	}
	for name := range m.site.Enclosures {
		is := EnclosureState{AC: m.ac[name], Out: m.isOut(name), Feeds: m.feeds(name)}
		if m.site.TellsPerst(name) {
			is.Perst = m.perstAt(name)
		}
		s.Enclosures[name] = is
	}
	return s
}

// Links is every link, in the order of the site file.
func (m *Model) Links() []LinkState {
	links := make([]LinkState, len(m.site.Links))
	for i, l := range m.site.Links {
		why := m.why(m.cables[i])
		links[i] = LinkState{A: nameOf(l), B: textOf(l.B), Path: PathOf(l), Up: len(why) == 0, Why: why, Cable: m.cable(i)}
	}
	return links
}

// cable is how the cable of a link is not in order, by the link's place in the site's order.
func (m *Model) cable(i int) Cable {
	name := nameOf(m.cables[i])
	c := Cable{Loss: m.loss[name], Delay: m.delay[name]}
	if m.cables[i].B != m.site.Links[i].B {
		c.To = textOf(m.cables[i].B)
	}
	return c
}

// why is everything that keeps a link down, given with the port that its plug is in now.
func (m *Model) why(l site.Link) []Cause {
	var why []Cause
	if m.paths[PathOf(l)] {
		why = append(why, Cause{Cause: CausePath})
	}
	if m.moving[nameOf(l)] > 0 {
		why = append(why, Cause{Cause: CauseMoving})
	}
	for _, end := range [...]site.End{l.A, l.B} {
		cause := m.cause[end.Enclosure]
		if own, is := m.kind(end.Enclosure).Ready[end.Component]; is {
			cause = m.powerless(end.Enclosure, own)
		}
		is := Cause{Enclosure: end.Enclosure, Cause: cause}
		if cause != "" && !slices.Contains(why, is) { // a cable may have both of its ends at one
			why = append(why, is)
		}
	}
	return why
}

// Powered says whether an enclosure has power at any of its ports, or what its kind says of all where it has none.
func (m *Model) Powered(enclosure string) bool {
	k := m.kind(enclosure)
	if len(k.Ready) < max(len(k.Ports), 1) && m.powerless(enclosure, k.Powered) == "" { // not every port has its own
		return true
	}
	for _, own := range k.Ready {
		if m.powerless(enclosure, own) == "" {
			return true
		}
	}
	return false
}

// powerless is why an enclosure has no power at a port that is ready where one of the states holds, "" where it has.
func (m *Model) powerless(enclosure string, powered site.States) string {
	r, read := m.readings[enclosure]
	switch {
	case m.isOut(enclosure):
		return CausePosition
	case !m.ac[enclosure]:
		return CauseAC
	case m.gone[enclosure]:
		return CauseGone
	case len(powered) > 0 && (!read || m.outdated[enclosure]):
		return CauseUnread
	case !r.matches(powered):
		return CausePower
	}
	return ""
}

// draw is what is taken from a feed or a bus, and who takes from it and does not say how much.
type draw struct {
	watts  float64
	unread []string
}

// over is by the milliwatt, as parts of whole watts may come to a little more than their sum.
func (d draw) over(capacity float64) bool {
	return capacity > 0 && math.Round(d.watts*1000) > math.Round(capacity*1000)
}

func (d draw) supply(capacity float64) Supply {
	return Supply{Drawn: d.watts, Capacity: capacity, Over: d.over(capacity), Unread: d.unread}
}

// draws is what is taken from each feed and bus.
func (m *Model) draws() map[string]draw {
	draws := make(map[string]draw, len(m.takes))
	for source := range m.takes {
		draws[source] = m.draw(source)
	}
	return draws
}

// draw is what is taken from a feed or a bus. An enclosure takes its load equally from those of its own that give power, or
// by those of its feeds that have it where the site tells them apart.
func (m *Model) draw(source string) draw {
	var d draw
	if !m.supplies(source) {
		return d
	}
	for _, name := range m.takes[source] {
		if !m.ac[name] {
			continue
		}
		e, from, mine := m.site.Enclosures[name], 0, 0
		sources := e.From
		if e.By != nil {
			sources = slices.Collect(maps.Values(e.By))
		}
		for _, s := range sources {
			if m.supplies(s) {
				from++
			}
			if s == source {
				mine++
			}
		}
		if watts, ok := m.load(name); ok {
			d.watts += watts * float64(mine) / float64(from)
		} else {
			d.unread = append(d.unread, name)
		}
	}
	return d
}

// givers is the enclosures that deliver to a bus, which share what is drawn from it equally.
func (m *Model) givers(b site.Bus) []string {
	var from []string
	for _, source := range b.From {
		if m.delivers(source) {
			from = append(from, source)
		}
	}
	return from
}

// Share is what an enclosure gives to all buses that it feeds, 0 for one that does not deliver. known is false while enclosures
// draw from such a bus and none of them has said how much.
func (m *Model) Share(enclosure string) (watts float64, known bool) {
	if !m.delivers(enclosure) {
		return 0, true
	}
	for _, name := range m.gives[enclosure] {
		d := m.draw(name)
		if d.watts == 0 && len(d.unread) > 0 {
			return 0, false
		}
		watts += d.watts / float64(len(m.givers(m.site.Buses[name])))
	}
	return watts, true
}

// maxLoad is more watts than any enclosure draws, and little enough for the sum of all to be a number.
const maxLoad = 1e9

// load is what an enclosure says it draws, where that can be what something draws.
func (m *Model) load(name string) (float64, bool) {
	watts, err := strconv.ParseFloat(m.readings[name][m.kind(name).Load], 64)
	return watts, !m.gone[name] && err == nil && watts >= 0 && watts <= maxLoad
}
