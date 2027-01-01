// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"maps"
	"slices"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// whys is every word that whyNot gives.
var whys = []string{"absent", "contested", "cut-short", "differs", "dropped", "foreign-scale", "half-restored", "late", "lost",
	"missed", "network-down", "network-failed", "network-trouble", "network-unknown", "new-run", "node-failed", "not-kept",
	events.PartClock, "part-unknown", "plant-late", plant.Old, "plant-stands", "plant-unknown", "refused", "restoring",
	"token-refused"}

// whyNot is every reason not to trust the run, sorted: its doubts, and what holds now.
func whyNot(state reconcile.State, networks map[string]fabrics.Status, restoring bool) []string {
	words := map[string]bool{}
	if restoring {
		words["restoring"] = true
	}
	for _, word := range state.Doubts {
		words[word] = true
	}
	if state.Half != nil {
		words[snapshot.HalfRestored] = true
	}
	if state.Unkept {
		words["not-kept"] = true
	}
	for _, p := range state.Parts {
		if p.ClockOff.Duration != 0 {
			words[events.PartClock] = true
		}
	}
	for _, n := range networks {
		switch n.Phase {
		case fabrics.Up:
		case fabrics.Unknown:
			words[events.NetworkUnknown] = true
		default:
			words[reconcile.NetworkDown] = true
		}
		if n.Trouble != "" {
			words[events.NetworkTrouble] = true
		}
	}
	for _, e := range state.Enclosures {
		switch e.State {
		case reconcile.Lost:
			words["lost"] = true
		case reconcile.TokenRefused:
			words[reconcile.TokenRefused] = true
		case reconcile.Absent, reconcile.Joining:
			words["absent"] = true
		}
		if slices.ContainsFunc(e.Differs, func(d reconcile.Difference) bool { return d.Refused || d.Long }) {
			words["differs"] = true
		}
	}
	return append([]string{}, slices.Sorted(maps.Keys(words))...)
}
