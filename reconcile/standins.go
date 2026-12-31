// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"slices"

	"github.com/sineferro/parliament/site"
)

// What a kind does not show or take, and what is assumed in its place.
const (
	NoFeed       = "ac-is-not-told"              // it names no feed
	OneFeed      = "feed-is-not-shown"           // it has several feeds, and does not show which of them it lost
	NoDetectors  = "leak-is-not-told"            // it names no leak detector
	NoFlows      = "loop-is-not-told"            // a loop serves it, and it names nothing that shows whether coolant flows
	LoopStays    = "loop-stays-without-it"       // it feeds a loop, which stays as acts set it, whatever becomes of the enclosure
	NoLoad       = "load-is-not-read"            // it names no key for it
	NoDelivers   = "delivers-while-it-has-ac"    // it feeds a bus and names no key that says so
	NoShare      = "share-is-not-told"           // it feeds a bus, and does not learn how much of the draw is its own
	EvenShare    = "share-is-even"               // it feeds a bus with others, and is told an equal part of the draw
	NoPowered    = "powered-while-it-has-ac"     // it has a link and names no key that says so
	LinkReturns  = "link-returns-with-power"     // it has a link, which comes up by itself once both ends have power
	NoFaults     = "loss-and-delay-are-not-told" // it has a link, and its node does not learn of the loss and delay of the cable
	MoveTime     = "a-cable-moves-in-2-s"        // it has a link, whose plug is out for that long on its way to another port
	MovedIsDown  = "moved-cable-is-down-inside"  // it has a link in a network inside that does not follow a plug
	DarkCard     = "card-is-dark-without-power"  // it has a link at a card, whose carrier goes with the host's power
	NoPosition   = "position-is-not-told"        // its node does not learn where it sits
	NoPerst      = "reset-is-not-told"           // it sits in another or can be told of a reset, and nobody tells it
	NoSerial     = "serial-is-not-told"          // it sits in another, which does not learn its serial number
	ShortReset   = "short-reset-is-missed"       // it is told that, and not of a reset that ends between two reads of the other
	OwnID        = "deployment-id-is-its-own"    // its node has a deployment id that no other shares
	clockRefused = "clock-scale"                 // the key of Refused for a node that does not take the site's scale
)

// standIns is the words above for each kind that the site has an enclosure of, sorted.
func standIns(s *site.Site, inside Networks) map[string][]string {
	all := map[string][]string{}
	add := func(kind, word string, is bool) {
		if is && !slices.Contains(all[kind], word) {
			all[kind] = append(all[kind], word)
		}
	}
	for name, e := range s.Enclosures {
		k := s.Kinds[e.Kind]
		add(e.Kind, NoPosition, true)
		add(e.Kind, OwnID, true)
		add(e.Kind, NoFeed, len(k.External()) == 0)
		add(e.Kind, OneFeed, len(k.External()) > 1 && e.By != nil)
		add(e.Kind, NoDetectors, len(k.Leaks) == 0)
		add(e.Kind, NoLoad, k.Load == "")
		add(e.Kind, NoPerst, (e.In != "" || k.Perst != "") && !s.TellsPerst(name))
		add(e.Kind, NoSerial, e.In != "" && e.Part == "")
		add(e.Kind, ShortReset, s.TellsPerst(name))
	}
	for _, b := range s.Buses {
		for _, source := range b.From {
			kind := s.Enclosures[source].Kind
			add(kind, NoShare, s.Kinds[kind].Share == "")
			add(kind, EvenShare, s.Kinds[kind].Share != "" && len(b.From) > 1)
			add(kind, NoDelivers, len(s.Kinds[kind].Delivers) == 0)
		}
	}
	for _, l := range s.Loops {
		for _, source := range l.From {
			add(s.Enclosures[source].Kind, LoopStays, true)
		}
		for _, served := range l.Serves {
			kind := s.Enclosures[served].Kind
			add(kind, NoFlows, len(s.Kinds[kind].Flows) == 0)
		}
	}
	seen := map[site.End]bool{} // of a kind in place of the enclosure, as a large site has very many links
	for _, l := range s.Links {
		for _, end := range []site.End{l.A, l.B} {
			kind := s.Enclosures[end.Enclosure].Kind
			of := site.End{Enclosure: kind, Component: end.Component}
			add(kind, MovedIsDown, inside != nil && inside.LeavesMoved(l)) // of the link, and not of the kind's port
			if seen[of] {
				continue
			}
			seen[of] = true
			add(kind, LinkReturns, true)
			add(kind, NoFaults, true)
			add(kind, MoveTime, true)
			k := s.Kinds[kind]
			add(kind, DarkCard, site.IsCard(end.Component) && len(k.ReadyAt(end.Component)) > 0)
			add(kind, NoPowered, len(k.ReadyAt(end.Component)) == 0)
		}
	}
	for _, words := range all {
		slices.Sort(words)
	}
	return all
}
