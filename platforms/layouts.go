// SPDX-License-Identifier: BSD-3-Clause

package platforms

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/sineferro/roost/format/layoutfile"
	"github.com/sineferro/roost/format/roostdir"

	"github.com/sineferro/parliament/site"
)

// layouts gives a site the halls and the racks that its places are laid out as.
func (r *roost) layouts(s *site.Site) error {
	laid := slices.DeleteFunc(sorted(s.Places), func(name string) bool { return s.Places[name].Layout == "" })
	if len(laid) == 0 {
		return nil
	}
	from, err := roostdir.Open(r.dir)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRoost, err)
	}
	defer from.Close()
	halls, racks := r.files("halls"), r.files("racks")
	s.Halls, s.Racks = map[string]*layoutfile.Hall{}, map[string]*layoutfile.Rack{}
	read := map[string]*layoutfile.Rack{} // by its name in the roost, as a row has many of one
	rack := func(place, name string) (err error) {
		if read[name] == nil {
			if read[name], err = from.Rack(name); err != nil {
				return err
			}
		}
		s.Racks[place] = read[name]
		return nil
	}
	var wrong []error
	for _, place := range laid {
		name, err := s.Places[place].Layout, error(nil)
		switch isHall, isRack := slices.Contains(halls, name), slices.Contains(racks, name); {
		case isHall && isRack:
			err = fmt.Errorf("%w: %q is a hall and a rack of the roost, so one needs another name", ErrLayout, name)
		case isHall:
			var hall *layoutfile.Hall
			if hall, err = from.Hall(name); err == nil {
				s.Halls[place] = hall
			}
		case isRack:
			err = rack(place, name)
		default:
			err = fmt.Errorf("%w: %q, and the roost has the halls %s, and the racks %s", ErrLayout, name, some(halls),
				some(racks))
		}
		if err != nil {
			wrong = append(wrong, fmt.Errorf("places.%s.layout: %w", place, err))
		}
	}
	for _, place := range sorted(s.Places) {
		if at := s.Stand(place); at != nil {
			if err := rack(place, at.Rack); err != nil {
				wrong = append(wrong, fmt.Errorf("places.%s.at: %w", place, err))
			}
		}
	}
	return errors.Join(wrong...)
}

// files is the names of what a directory of the roost describes, none where it has no such directory.
func (r *roost) files(dir string) (names []string) {
	entries, _ := os.ReadDir(path.Join(r.dir, dir)) //nolint:errcheck // what cannot be listed is not there
	for _, e := range entries {
		if name, is := strings.CutSuffix(e.Name(), ".yaml"); is {
			names = append(names, name)
		}
	}
	return names
}
