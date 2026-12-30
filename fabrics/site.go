// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"

	"github.com/sineferro/parliament/reconcile"
)

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// stateOf is the cables as flightpath has them, and each enclosure that one of them ends at.
func stateOf(c reconcile.Cables) fabric.State {
	s := fabric.State{Links: make([]fabric.Link, len(c.Links)), Enclosures: map[string]fabric.Enclosure{}}
	for i, l := range c.Links {
		link := fabric.Link{A: endOf(l.A), B: endOf(l.B), To: endOf(l.To), Up: l.Up, Loss: l.Loss,
			Delay: l.Delay.Duration}
		s.Links[i] = link
		for _, name := range []string{link.A.Enclosure, link.B.Enclosure, link.To.Enclosure} {
			if e, is := c.Enclosures[name]; is {
				s.Enclosures[name] = fabric.Enclosure{Powered: e.On,
					Run: fabric.Run{Incarnation: e.Incarnation, Life: e.Life, Hardware: e.Hardware}}
			}
		}
	}
	return s
}

func endOf(text string) fabric.End {
	enclosure, port, _ := strings.Cut(text, "/")
	return fabric.End{Enclosure: enclosure, Port: port}
}

func sameState(a, b fabric.State) bool {
	return slices.Equal(a.Links, b.Links) && maps.Equal(a.Enclosures, b.Enclosures)
}

// siteClock is the site's time for flightpath, until ctx ends.
type siteClock struct {
	ctx context.Context
	Time
}

func (c siteClock) After(d time.Duration) <-chan time.Time {
	due := make(chan time.Time, 1)
	at := c.Now().Add(d)
	go func() {
		if c.Until(c.ctx, at) == nil {
			due <- at
		}
	}()
	return due
}
