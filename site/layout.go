// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sineferro/roost/format/layoutfile"
)

// Stand is where a place stands in the hall that it is in. It is nil for one that names no such spot, and without a roost.
func (s *Site) Stand(place string) *layoutfile.Stand {
	p := s.Places[place]
	hall := s.Halls[p.In]
	if p.Row == "" || hall == nil {
		return nil
	}
	i := slices.IndexFunc(hall.Stands, func(is layoutfile.Stand) bool { return is.Row == p.Row && is.Number == p.Number })
	if i < 0 {
		return nil
	}
	return &hall.Stands[i]
}

// Spot is the slot of a rack that a position is. It is nil for a position without one, and without a roost.
func (s *Site) Spot(at Position) *layoutfile.Spot {
	rack := s.Racks[at.Place]
	if at.Slot == "" || rack == nil {
		return nil
	}
	i := slices.IndexFunc(rack.Spots, func(is layoutfile.Spot) bool { return is.Name == at.Slot })
	if i < 0 {
		return nil
	}
	return &rack.Spots[i]
}

// Air is the contained aisles that an enclosure takes its air from and blows it into, "" for the open room. What sits in another
// has the air of that. Of one that is in no slot of a rack in a hall, and without a roost, nothing is told. What it blows to the
// rear of its rack passes the door of that first, where there is one.
func (s *Site) Air(enclosure string) (in, out string, told bool) {
	at := s.Enclosures[enclosure].At
	stand, spot := s.Stand(at.Place), s.Spot(at)
	if stand == nil || spot == nil {
		return "", "", false
	}
	in, out = stand.Air(spot)
	return in, out, true
}

func (p Place) laidOut() bool { return p.Layout != "" || p.Row != "" }

// stand reads a spot of a hall.
func stand(where, text string) (row string, n int, err error) {
	row, rest, _ := strings.Cut(text, "/")
	if n, _ = number(rest); row == "" || n < 1 {
		return "", 0, broken(where+".at", ErrForm, "%q is not a row and a number in it, as row-1/3", text)
	}
	return row, n, nil
}

// laidOut holds the layouts of places and the spots that they name to each other, as far as the file tells.
func (b *builder) laidOut() error {
	at := map[Place]string{}
	for name, p := range sorted(b.Places) {
		where, in := b.wheres[name], b.Places[p.In].Layout
		if p.Layout != "" {
			switch {
			case p.Row != "":
				return broken(where+".layout", ErrForm, "what stands at %s/%d is as the layout of %s has it", p.Row, p.Number,
					p.In)
			case in != "":
				return broken(where+".layout", ErrForm, "%s has one: say where in it this stands, by at", p.In)
			}
		}
		if p.Row == "" {
			continue
		}
		switch {
		case p.In == "":
			return broken(where+".at", ErrForm, "it is in no place, so there is nothing that it is a spot of")
		case in == "":
			return broken(where+".at", ErrForm, "%s has no layout, so it has no spots", p.In)
		}
		spot := Place{In: p.In, Row: p.Row, Number: p.Number}
		if other, is := at[spot]; is {
			return broken(where+".at", ErrForm, "%s is at %s/%d", other, p.Row, p.Number)
		}
		at[spot] = name
	}
	return nil
}

// spots holds what the file has at a spot to the halls and racks of the roost, and has the unit of each slot from there.
func (b *builder) spots(*file) error {
	if b.Halls == nil && b.Racks == nil {
		return nil
	}
	for name, p := range sorted(b.Places) {
		if p.Row == "" || b.Stand(name) != nil {
			continue
		}
		where := b.wheres[name] + ".at"
		if b.Halls[p.In] == nil {
			return broken(where, ErrLayout, "%s is a rack, and a place stands in a hall", p.In)
		}
		var has []string
		for _, s := range b.Halls[p.In].Stands {
			has = append(has, fmt.Sprintf("%s/%d", s.Row, s.Number))
		}
		return broken(where, ErrLayout, "%s has no %s/%d, and it has %s", p.In, p.Row, p.Number, some(has))
	}
	for name, f := range sorted(b.Feeds) {
		if err := b.slot(b.wheres[name], &f.At); err != nil {
			return err
		}
		b.Feeds[name] = f
	}
	for name, bus := range sorted(b.Buses) {
		if err := b.slot(b.wheres[name], &bus.At); err != nil {
			return err
		}
		b.Buses[name] = bus
	}
	for name, e := range sorted(b.Enclosures) {
		if e.In != "" {
			continue
		}
		if err := b.slot(b.wheres[name], &e.At); err != nil {
			return err
		}
		if spot, platform := b.Spot(e.At), b.Kinds[e.Kind].Platform; spot != nil && spot.Platform != platform {
			takes := "no machine"
			if spot.Platform != "" {
				takes = spot.Platform
			}
			return broken(b.wheres[name]+".kind", ErrLayout, "%s is of the platform %s, and %s is for %s", e.Kind, platform,
				e.At, takes)
		}
		b.Enclosures[name] = e
	}
	for name, e := range b.Enclosures {
		if e.In != "" {
			e.At = b.Enclosures[e.In].At
			b.Enclosures[name] = e
		}
	}
	return nil
}

// slot has the unit of a position with a slot from the roost, where there is one.
func (b *builder) slot(where string, at *Position) error {
	if at.Slot == "" || b.Halls == nil && b.Racks == nil {
		return nil
	}
	rack := b.Racks[at.Place]
	if rack == nil {
		return broken(where+".at", ErrLayout, "%s is a hall, which has no slots", at.Place)
	}
	spot := b.Spot(*at)
	if spot == nil {
		var has []string
		for _, s := range rack.Spots {
			has = append(has, s.Name)
		}
		return broken(where+".at", ErrLayout, "%s has no slot %s, and it has %s", at.Place, at.Slot, some(has))
	}
	at.Unit = spot.Unit
	return nil
}

const mostNamed = 8

// some names what there is, and only counts the rest where that is a lot.
func some(names []string) string {
	switch n := len(names); {
	case n == 0:
		return "none"
	case n > mostNamed:
		return fmt.Sprintf("%s and %d more", strings.Join(names[:mostNamed], ", "), n-mostNamed)
	}
	return strings.Join(names, ", ")
}
