// SPDX-License-Identifier: BSD-3-Clause

package serve

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/parts"
	"github.com/sineferro/parliament/site"
)

// whole is the site that the run is of. The fleet has those of its enclosures alone that are in none of its parts.
func (c *Config) whole() *site.Site { return cmp.Or(c.Whole, c.Fleet.Site) }

// cutInto is who has what, nil for a site that is not cut.
func (c *Config) cutInto() *site.Parts {
	if c.Parts == nil {
		return nil
	}
	return c.Parts.Parts
}

// cut has the running site be above its parts, or be one of them, before anything else is done with it.
func (s *running) cut() {
	if s.cfg.Parts != nil {
		programs := map[string]parts.Program{}
		for name, at := range s.cfg.Parts.At {
			programs[name] = parts.At(at, s.cfg.Fleet.Clock)
		}
		s.parts = parts.New(s.cfg.Fleet.Clock, cmp.Or(s.cfg.LostAfter, DefaultLostAfter), programs)
		s.fleet.Listed, s.parts.Reached = s.records, s.fleet.Relist
		s.keeper.Cut(s.cfg.Parts.Parts, s.parts)
		s.timing.Cut(s.parts)
	}
	if s.cfg.Part {
		s.part = parts.NewPart(s.cfg.Fleet.Clock, s.keeper, s.timing)
		s.part.End = s.end
	}
}

// partOf is the part that has an enclosure, "" for none.
func (s *running) partOf(enclosure string) string {
	if s.parts == nil {
		return ""
	}
	return s.cfg.Parts.Of(enclosure)
}

// records is how every enclosure is reached, those of parts as these said it.
func (s *running) records() []fleet.Record {
	own := s.fleet.Records()
	if s.parts == nil {
		return own
	}
	return slices.SortedFunc(slices.Values(append(s.parts.Records(), own...)),
		func(a, b fleet.Record) int { return strings.Compare(a.Name, b.Name) })
}

// met waits until the site above told a part the time, or until each part of a site was heard. Without one that does not come
// the site goes on, as without what runs its networks and its plant.
func (s *running) met(ctx context.Context) {
	if s.part != nil {
		s.cfg.Log.Info("the part waits for its site")
		_ = s.part.Begun(ctx)
	}
	if s.parts != nil {
		s.cfg.Log.Info("the site waits for its parts", "parts", s.cfg.Parts.Names())
		for _, name := range s.parts.Settled(ctx) {
			s.cfg.Log.Warn("a part of the site does not come, and the site goes on without it", "part", name)
			s.keeper.Miss(name)
		}
	}
}
