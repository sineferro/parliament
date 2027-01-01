// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"maps"
	"slices"

	"github.com/sineferro/parliament/site"
)

// Told is what a part is to go by of the facts of the whole site.
type Told struct {
	Acts  []Act  `json:"acts"`
	Plugs []Plug `json:"plugs,omitempty"`
	// Far is whether the port at the other end of each link that leads out of the part has power. One that nobody knows of yet
	// is not there.
	Far map[string]bool `json:"far,omitempty"`
}

// Part has what the model of a whole site says to that of a part of it. The part works out all else by itself, from that and
// from what it reads of its own enclosures.
type Part struct {
	site  *site.Site
	paths map[string]bool
	links map[string]bool
	out   []string // the links that lead out of it
}

// PartOf is for a part as site.Parts has it.
func PartOf(s *site.Site) *Part {
	p := &Part{site: s, paths: map[string]bool{}, links: map[string]bool{}}
	for _, l := range s.Links {
		name := nameOf(l)
		p.paths[PathOf(l)], p.links[name] = true, true
		if !p.has(l.A.Enclosure) || !p.has(l.B.Enclosure) {
			p.out = append(p.out, name)
		}
	}
	return p
}

func (p *Part) has(enclosure string) bool { _, is := p.site.Enclosures[enclosure]; return is }

// Of is what of a Saved is for the part, by the model that gave it. known says of an enclosure whether it is known how it is, if
// only that its node does not answer.
func (p *Part) Of(m *Model, whole Saved, known func(enclosure string) bool) Told {
	s := Told{Acts: []Act{}, Far: map[string]bool{}}
	for _, a := range whole.Acts {
		if p.takes(a) {
			s.Acts = append(s.Acts, a)
		}
	}
	for _, plug := range whole.Plugs {
		if p.links[plug.Link] {
			s.Plugs = append(s.Plugs, plug)
		}
	}
	for _, link := range p.out {
		l := m.cables[m.index[link]]
		end := l.A
		if p.has(end.Enclosure) {
			end = l.B
		}
		if known(end.Enclosure) {
			s.Far[link] = m.powerless(end.Enclosure, m.readyAt(end)) == ""
		}
	}
	return s
}

func (p *Part) takes(a Act) (is bool) {
	switch {
	case a.Feed != nil:
		_, is = p.site.Feeds[a.Feed.Feed]
	case a.Bus != nil:
		_, is = p.site.Buses[a.Bus.Bus]
	case a.Loop != nil:
		_, is = p.site.Loops[a.Loop.Loop]
	case a.Path != nil:
		is = p.paths[a.Path.Path]
	case a.Link != nil:
		is = p.links[a.Link.Link]
	case a.Leak != nil:
		is = p.has(a.Leak.Place)
	case a.Enclosure != nil:
		is = p.has(a.Enclosure.Enclosure)
	}
	return is
}

// Tell makes the facts of a part what the whole site has them as, and gives every fact that this changed. What was read stands.
// Its errors are Apply's, and change nothing.
func (m *Model) Tell(s Told) ([]Change, error) {
	next := New(m.site)
	for _, a := range s.Acts {
		if err := next.set(a); err != nil {
			return nil, err
		}
	}
	if err := next.plug(s.Plugs); err != nil {
		return nil, err
	}
	m.off, m.broken, m.out, m.dark, m.dry = next.off, next.broken, next.out, next.dark, next.dry
	m.loops, m.leaks, m.paths, m.loss, m.delay = next.loops, next.leaks, next.paths, next.loss, next.delay
	m.moving = next.moving
	// What another run of the site does not know yet is as the last one said.
	far := map[string]bool{}
	maps.Copy(far, m.far)
	maps.Copy(far, s.Far)
	m.far = far
	if !slices.Equal(m.cables, next.cables) {
		m.cables = next.cables
		m.cabled()
	}
	return m.settle(), nil
}

// Around says how the other ends of the links are that lead out of the part, before a Restore.
func (m *Model) Around(far map[string]bool) { m.far = maps.Clone(far) }

// LeadsOut says whether a port has a link that leads out of the part that the model is of, and whether it is known how the other
// end is.
func (m *Model) LeadsOut(enclosure, component string) (is, known bool) {
	i, cabled := m.in[site.End{Enclosure: enclosure, Component: component}]
	if !cabled || m.has(m.cables[i].A.Enclosure) && m.has(m.cables[i].B.Enclosure) {
		return false, false
	}
	_, known = m.far[nameOf(m.cables[i])]
	return true, known
}

func (m *Model) has(enclosure string) bool { _, is := m.site.Enclosures[enclosure]; return is }

// farCause is why the end of a link that is out of this part keeps it down.
func (m *Model) farCause(link string) string {
	ready, known := m.far[link]
	switch {
	case !known:
		return CauseUnread
	case !ready:
		return CausePower
	}
	return ""
}

func (m *Model) readyAt(end site.End) site.States {
	k := m.kind(end.Enclosure)
	return k.ReadyAt(end.Component)
}
