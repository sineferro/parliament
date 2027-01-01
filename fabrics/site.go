// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
)

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

func endOf(text string) fabric.End {
	enclosure, port, _ := strings.Cut(text, "/")
	return fabric.End{Enclosure: enclosure, Port: port}
}

func textOf(e fabric.End) string { return e.Enclosure + "/" + e.Port }

// wiring is what a simulator has of the site.
type wiring struct {
	links      map[[2]string]bool // by the two ends
	enclosures []string
	gpus       []string                // the enclosures whose BMCs say which GPUs they have
	isPort     func(e fabric.End) bool // whether it is one of a network of the site
}

func (w *wiring) has(enclosure string) bool {
	_, is := slices.BinarySearch(w.enclosures, enclosure)
	return is
}

// hasLink is for a link by its name, which is that of its first end.
func (w *wiring) hasLink(name string) bool {
	for l := range w.links {
		if l[0] == name {
			return true
		}
	}
	return false
}

// factsOf is what was done to the cables and the enclosures that a simulator has, and not what comes of it. A plug that is in no
// port of a network is out.
func (w *wiring) factsOf(c reconcile.Cables) fabricapi.FactsState {
	s := fabricapi.FactsState{Links: make([]fabricapi.FactsLink, 0, len(w.links)),
		Enclosures: make(map[string]fabricapi.FactsEnclosure, len(w.enclosures))}
	for _, l := range c.Links {
		if !w.links[[2]string{l.A, l.B}] {
			continue
		}
		plug := endOf(l.B)
		if l.To != "" {
			plug = endOf(l.To)
		}
		is := fabricapi.FactsLink{A: l.A, B: l.B, To: l.To, Loss: l.Loss, Delay: l.Delay}
		nowhere := l.To != "" && (!w.isPort(plug) || !w.has(plug.Enclosure))
		if nowhere {
			is.To = ""
		}
		// What is down with power at both ends is out for a reason that the site alone knows, as a port that is not ready.
		is.Out = nowhere || slices.ContainsFunc(l.Why, func(c facts.Cause) bool { return c.Enclosure == "" }) ||
			!l.Up && c.Enclosures[endOf(l.A).Enclosure].On && c.Enclosures[plug.Enclosure].On
		s.Links = append(s.Links, is)
	}
	for _, name := range w.enclosures {
		e := c.Enclosures[name]
		s.Enclosures[name] = fabricapi.FactsEnclosure{Powered: e.On, Incarnation: e.Incarnation, Life: e.Life,
			Hardware: e.Hardware}
	}
	return s
}

func bmcsIn(s fabricapi.FactsState) map[string]BMC {
	if s.NVLink == nil {
		return nil
	}
	return s.NVLink.BMCs
}

func sameFacts(a, b fabricapi.FactsState) bool {
	return slices.Equal(a.Links, b.Links) && maps.Equal(a.Enclosures, b.Enclosures) && maps.Equal(bmcsIn(a), bmcsIn(b))
}

// siteClock is the site's time for a network in this process, until ctx ends.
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
