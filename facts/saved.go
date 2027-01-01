// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"maps"
	"slices"
)

// Saved is what a Model holds that nothing else can say: the acts that make its facts from those of a new one, and what was last
// read of each enclosure whose node is gone, nil for one that was never read.
type Saved struct {
	Acts []Act              `json:"acts"`
	Gone map[string]Reading `json:"gone"`
	// Plugs is those that a move took from the port that the site has them in, or has out now.
	Plugs []Plug `json:"plugs,omitempty"`
	// Outdated is the enclosures of which nothing was read since their AC fell.
	Outdated []string `json:"outdated,omitempty"`
	// Asked is how often somebody said how a feed or a loop is to be, by its key.
	Asked map[string]int `json:"asked,omitempty"`
}

// Plug is the port that the plug of a link's B end is in or on its way to, and the moves of it that have not ended.
type Plug struct {
	Link  string `json:"link"`
	In    string `json:"in"`
	Moves int    `json:"moves"`
}

// Save is the model as it stands, but for what its nodes can be read for.
func (m *Model) Save() Saved {
	s := Saved{Acts: []Act{}, Gone: map[string]Reading{}}
	add := func(a Act) { s.Acts = append(s.Acts, a) }
	for _, name := range sorted(m.site.Feeds) {
		if !m.on(name) {
			add(Act{Feed: &FeedAct{Feed: name}, Plant: !m.off[name]})
		}
	}
	for _, name := range sorted(m.broken) {
		if m.broken[name] {
			add(Act{Bus: &BusAct{Bus: name, Broken: true}})
		}
	}
	for _, name := range sorted(m.site.Loops) {
		if state := m.loop(name); state != LoopOK {
			add(Act{Loop: &LoopAct{Loop: name, State: state}, Plant: m.wanted(name) == LoopOK})
		}
	}
	s.Asked = maps.Clone(m.asked)
	var pulled []string
	for name, out := range m.paths {
		if out {
			pulled = append(pulled, name)
		}
	}
	slices.Sort(pulled)
	for _, name := range pulled {
		add(Act{Path: &PathAct{Path: name, Out: true}})
	}
	for _, link := range sorted(m.loss) {
		add(Act{Link: &LinkAct{Link: link, Loss: new(m.loss[link])}})
	}
	for _, link := range sorted(m.delay) {
		add(Act{Link: &LinkAct{Link: link, Delay: new(m.delay[link])}})
	}
	for i, l := range m.cables {
		if l.B == m.site.Links[i].B && len(m.moving) == 0 {
			continue // and no name is made for it
		}
		if name := nameOf(l); l.B != m.site.Links[i].B || m.moving[name] > 0 {
			s.Plugs = append(s.Plugs, Plug{name, textOf(l.B), m.moving[name]})
		}
	}
	for _, at := range sorted(m.leaks) {
		if m.leak(at) != LeakNone {
			add(Act{Leak: &LeakAct{Place: at, Size: m.leak(at)}})
		}
	}
	for _, name := range sorted(m.out) {
		if m.out[name] {
			add(Act{Enclosure: &EnclosureAct{Enclosure: name, Out: true}})
		}
	}
	s.Outdated = sorted(m.outdated)
	for name := range m.gone {
		s.Gone[name] = maps.Clone(m.readings[name])
	}
	return s
}

// Restore makes the model what s was, with readings for the nodes that are there, and gives every fact that this changed. Its
// errors are Apply's and Read's, and change nothing.
func (m *Model) Restore(s Saved, readings map[string]Reading) ([]Change, error) {
	next := New(m.site)
	for _, a := range s.Acts {
		if err := next.set(a); err != nil {
			return nil, err
		}
	}
	if err := next.plug(s.Plugs); err != nil {
		return nil, err
	}
	for _, all := range []map[string]Reading{s.Gone, readings} {
		for name, r := range all {
			if err := next.read(name, r); err != nil {
				return nil, err
			}
			if r == nil {
				delete(next.readings, name)
			}
		}
	}
	for name := range s.Gone {
		next.gone[name] = true
	}
	for _, name := range s.Outdated {
		if _, ok := m.site.Enclosures[name]; !ok {
			return nil, ErrUnknown
		}
		if _, read := readings[name]; !read {
			next.outdated[name] = true
		}
	}
	next.asked = map[string]int{}
	maps.Copy(next.asked, s.Asked)
	next.facts, next.lies, next.touched, next.far = m.facts, m.lies, m.touched, m.far
	next.ac = nil // what is off in s was so when it was saved, and does not fall now
	changes := next.settle()
	*m = *next
	return changes, nil
}

func (m *Model) plug(plugs []Plug) error {
	for _, p := range plugs {
		i, ok := m.index[p.Link]
		if !ok {
			return ErrUnknown
		}
		port, err := m.cables[i].B, error(nil)
		if m.has(port.Enclosure) { // else where it is matters to another part
			port, err = m.port(p.In, port)
		}
		if err != nil {
			return err
		}
		if p.Moves < 0 {
			return ErrValue
		}
		if m.cables[i].B = port; p.Moves > 0 {
			m.moving[p.Link] = p.Moves
		}
	}
	taken := make(map[string]bool, len(m.cables))
	for _, l := range m.cables {
		port := textOf(l.B)
		if taken[port] {
			return ErrValue
		}
		taken[port] = true
	}
	m.cabled()
	return nil
}
