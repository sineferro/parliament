// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/sineferro/roost/format/layoutfile"
)

// Parts is a site cut into parts, each of which is run by a program of its own. A part is whole places: racks, rows, pods or
// halls. What is in none of them is run by the one that is above them all.
type Parts struct {
	site  *Site
	names []string
	of    map[string]string // by enclosure, its part
}

// ErrParts is a site that cannot be cut so. The error says where, too.
var ErrParts = errors.New("the site cannot be cut so")

// Cut cuts a site by what each part has, which for an empty list is what has the part's own name. Each is the name of a place, of
// a pod as the layout of a hall has it, or of a row as `hall/row`. A pod is `hall/pod` where two halls have one of its name.
func (s *Site) Cut(parts map[string][]string) (*Parts, error) {
	p := &Parts{site: s, names: slices.Sorted(maps.Keys(parts)), of: map[string]string{}}
	in := map[string]string{} // by place, its part
	for _, name := range p.names {
		has := parts[name]
		if len(has) == 0 {
			has = []string{name}
		}
		for _, one := range has {
			places, err := s.placesOf(one)
			if err != nil {
				return nil, fmt.Errorf("%s: %w: %w", name, ErrParts, err)
			}
			for _, place := range places {
				if other := in[place]; other != "" && other != name {
					return nil, fmt.Errorf("%s: %w: %s is in %s too", name, ErrParts, place, other)
				}
				in[place] = name
			}
		}
	}
	left := maps.Clone(parts)
	for name, e := range s.Enclosures {
		if part := in[e.At.Place]; part != "" {
			p.of[name] = part
			delete(left, part)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(left)) {
		return nil, fmt.Errorf("%s: %w: there is no enclosure in it", name, ErrParts)
	}
	for _, name := range append([]string{""}, p.names...) {
		if err := p.Site(name).Fits(); err != nil {
			return nil, fmt.Errorf("%s: %w: %w", cmp.Or(name, "what is in no part"), ErrParts, err)
		}
	}
	return p, p.buses()
}

// ErrSize is more enclosures than one program runs.
var ErrSize = fmt.Errorf("more than %d enclosures, which takes parts", MaxEnclosures)

// Fits says whether one program can run the site.
func (s *Site) Fits() error {
	if len(s.Enclosures) > MaxEnclosures {
		return ErrSize
	}
	return nil
}

// buses has each bus be in one part with all that is on it, as what a bus gives is worked out in one place.
func (p *Parts) buses() error {
	on := map[string]string{} // by bus, one that is on it
	for name, b := range p.site.Buses {
		if len(b.From) > 0 {
			on[name] = b.From[0]
		}
		for _, from := range b.From {
			if p.of[from] != p.of[on[name]] {
				return p.apart(name, from, on[name])
			}
		}
	}
	for name, e := range p.site.Enclosures {
		for _, from := range e.From {
			if other, is := on[from]; is && p.of[name] != p.of[other] {
				return p.apart(from, name, other)
			}
		}
	}
	return nil
}

func (p *Parts) apart(bus, a, b string) error {
	return fmt.Errorf("%w: the bus %s has %s and %s on it, which are not in one part", ErrParts, bus, a, b)
}

// placesOf is the places that a name stands for, with all that is in them.
func (s *Site) placesOf(name string) ([]string, error) {
	if _, is := s.Places[name]; is {
		return s.within(name), nil
	}
	hall, rest, whole := strings.Cut(name, "/")
	if !whole {
		hall, rest = "", name
	}
	var found []string // the halls that have it
	var places []string
	for in, layout := range s.Halls {
		if whole && in != hall {
			continue
		}
		if i := slices.IndexFunc(layout.Pods, func(p layoutfile.Pod) bool { return p.Name == rest }); i >= 0 {
			found = append(found, in)
			places = s.stood(in, func(row string, number int) bool {
				return slices.ContainsFunc(layout.Pods[i].Stands,
					func(at layoutfile.Stand) bool { return at.Row == row && at.Number == number })
			})
		}
	}
	slices.Sort(found)
	switch {
	case len(found) > 1:
		return nil, fmt.Errorf("%s has a %s, and so has %s: say which, as %s/%s", found[0], rest, found[1], found[0], rest)
	case len(found) == 1:
		return places, nil
	}
	if whole {
		if places = s.stood(hall, func(row string, _ int) bool { return row == rest }); len(places) > 0 {
			return places, nil
		}
	}
	return nil, fmt.Errorf("the site has no place, no pod and no row %s", name)
}

// stood is the places that stand in a hall where at says so, with all that is in them.
func (s *Site) stood(hall string, at func(row string, number int) bool) (places []string) {
	for name, p := range s.Places {
		if p.In == hall && p.Row != "" && at(p.Row, p.Number) {
			places = append(places, s.within(name)...)
		}
	}
	return places
}

func (s *Site) within(place string) []string {
	all := []string{place}
	for name, p := range s.Places {
		if p.In == place {
			all = append(all, s.within(name)...)
		}
	}
	return all
}

// Names is the parts, sorted.
func (p *Parts) Names() []string { return p.names }

// Of is the part that an enclosure is in, "" for what no part has.
func (p *Parts) Of(enclosure string) string { return p.of[enclosure] }

// Digest tells a site from that of another file, or one of another name, between two programs of one release. What a
// roost says is not in it.
func (s *Site) Digest() string {
	text, err := json.Marshal([]any{s.Name, s})
	if err != nil {
		panic(err) // it was read from a file
	}
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// Site is the site as a part has it: its enclosures, and of what the site shares that which these are on. A link that leads out
// of the part is there, and the enclosure at its other end is not.
func (p *Parts) Site(part string) *Site {
	s := *p.site
	s.Feeds, s.Buses, s.Loops, s.Enclosures = map[string]Feed{}, map[string]Bus{}, map[string]Loop{}, map[string]Enclosure{}
	s.Links = nil
	mine := func(enclosure string) bool { return p.of[enclosure] == part }
	not := func(enclosure string) bool { return !mine(enclosure) }
	on := map[string]bool{}
	for name, e := range p.site.Enclosures {
		if !mine(name) {
			continue
		}
		s.Enclosures[name] = e
		for _, from := range e.From {
			on[from] = true
		}
	}
	for name, f := range p.site.Feeds {
		if on[name] {
			s.Feeds[name] = f
		}
	}
	for name, b := range p.site.Buses {
		if on[name] || slices.ContainsFunc(b.From, mine) {
			s.Buses[name] = b
		}
	}
	for name, l := range p.site.Loops {
		if slices.ContainsFunc(l.Serves, mine) || slices.ContainsFunc(l.From, mine) {
			l.Serves = slices.DeleteFunc(slices.Clone(l.Serves), not)
			l.Left.Serves = slices.DeleteFunc(slices.Clone(l.Left.Serves), not)
			l.From = slices.DeleteFunc(slices.Clone(l.From), not)
			s.Loops[name] = l
		}
	}
	for _, l := range p.site.Links {
		if mine(l.A.Enclosure) || mine(l.B.Enclosure) {
			s.Links = append(s.Links, l)
		}
	}
	return &s
}
