// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"slices"
	"strings"

	"github.com/sineferro/roost/format/layoutfile"
)

func (b *builder) loops(f *file) error {
	l := loopReader{builder: b, at: map[Position]string{}, on: map[string]string{}}
	for name, e := range b.Enclosures {
		if at := e.At; e.In == "" && at.Slot != "" {
			at.Unit = 0
			l.at[at] = name
		}
	}
	sources := map[string][]string{}
	for name, row := range sorted(f.Loops) {
		where := b.where("loops." + name)
		if err := b.take(where, name, "loops"); err != nil {
			return err
		}
		loop, err := l.read(where, name, row)
		if err != nil {
			return err
		}
		b.Loops[name], sources[name] = loop, loop.From
		for _, served := range loop.Serves {
			sources[served] = append(sources[served], name)
		}
	}
	if c := circle(sources); c != nil {
		first := slices.IndexFunc(c, func(name string) bool { return b.sections[name] == "loops" })
		return broken(b.wheres[c[first]], ErrForm, "a circle: %s", strings.Join(c, " from "))
	}
	return nil
}

type loopReader struct {
	*builder
	at map[Position]string // the enclosure at each slot, whose unit is left out
	on map[string]string   // the loop of each manifold and door, by the text of these
}

func (l *loopReader) read(where, name string, row fileLoop) (loop Loop, err error) {
	if loop.At, err = l.position(where, row.At); err != nil {
		return loop, err
	}
	if err := l.slot(where, &loop.At); err != nil {
		return loop, err
	}
	if loop.From, err = l.list(where+".from", row.From, l.oneOf("enclosures")); err != nil {
		return loop, err
	}
	switch {
	case len(loop.From) > 0:
		if loop.Need, err = needed(where, row.Need, len(loop.From)); err != nil {
			return loop, err
		}
	case row.Need != nil:
		return loop, broken(where+".need", ErrForm, "it is of a loop with from")
	}
	where += ".serves"
	names, err := l.list(where, row.Serves, func(where, text string) error {
		place, _, part := strings.Cut(text, "/")
		if !part {
			return l.known(where, text, "enclosures")
		}
		if err := l.known(where, place, "places"); err != nil {
			return err
		}
		if !l.Places[place].laidOut() {
			return broken(where, ErrForm, "%s has no layout, so nothing tells what is on %s", place, text)
		}
		if other, is := l.on[text]; is {
			return broken(where, ErrForm, "%s is on %s already", text, other)
		}
		l.on[text] = name
		return nil
	})
	if err != nil {
		return loop, err
	}
	written, fed := len(loop.From) > 0, "" // the manifold that its own rack feeds, and by what
	for _, text := range names {
		place, part, is := strings.Cut(text, "/")
		if !is {
			loop.Serves = append(loop.Serves, text)
			continue
		}
		if l.Halls[place] != nil {
			return loop, broken(where, ErrLayout, "%s is a hall, and a manifold or a door is of a rack", place)
		}
		rack := l.Racks[place]
		if part == layoutfile.DoorName {
			if rack != nil && rack.Door == nil {
				return loop, broken(where, ErrLayout, "%s has no cooled door", place)
			}
			loop.Doors = append(loop.Doors, place)
			continue
		}
		if rack == nil {
			return loop, broken(where, ErrRoost, "what is on the manifold %s", text)
		}
		m, err := manifold(where, place, part, rack)
		if err != nil {
			return loop, err
		}
		loop.Manifolds = append(loop.Manifolds, Manifold{place, part})
		for _, slot := range m.Serves {
			if served := l.at[Position{Place: place, Slot: slot}]; served != "" {
				loop.Left.Serves = append(loop.Left.Serves, served)
			}
		}
		if m.FedBy == "" {
			continue
		}
		by := Position{Place: place, Slot: m.FedBy}
		switch feeds := l.at[by]; {
		case fed != "":
			return loop, broken(where, ErrLayout, "%s is fed by %s, and %s", text, by, fed)
		case written:
			return loop, broken(strings.TrimSuffix(where, ".serves")+".from", ErrLayout, "%s is fed by %s in its rack", text, by)
		case feeds == "":
			return loop, broken(where, ErrLayout, "%s is fed by %s, where no enclosure is", text, by)
		default:
			fed, loop.Left.From = text+" by "+by.String(), true
			loop.From, loop.Need = []string{feeds}, 1
		}
	}
	for _, served := range loop.Left.Serves {
		if slices.Contains(loop.Serves, served) {
			return loop, broken(where, ErrForm, "%q is there twice", served)
		}
	}
	loop.Serves = append(loop.Serves, loop.Left.Serves...)
	return loop, nil
}

// manifold is that of a name in the rack of a place.
func manifold(where, place, name string, rack *layoutfile.Rack) (*layoutfile.Manifold, error) {
	var has []string
	for i := range rack.Manifolds {
		if m := &rack.Manifolds[i]; m.Name == name {
			return m, nil
		}
		has = append(has, rack.Manifolds[i].Name)
	}
	return nil, broken(where, ErrLayout, "%s has no manifold %s, and it has %s", place, name, some(has))
}
