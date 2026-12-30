// SPDX-License-Identifier: BSD-3-Clause

package api

import (
	"slices"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/reconcile"
)

// stateForReaders leaves the seed out too: who knows it can work out the token of every session of the node's Redfish.
func stateForReaders(state reconcile.State) reconcile.State {
	all := make(map[string]reconcile.Enclosure, len(state.Enclosures))
	for name, e := range state.Enclosures {
		e.Seed = ""
		e.Differs = slices.Clone(e.Differs)
		for i, d := range e.Differs {
			if reconcile.Secretive(d.Key) {
				e.Differs[i].Has, e.Differs[i].Wants = "", ""
			}
		}
		all[name] = e
	}
	state.Enclosures = all
	return state
}

// networksForReaders leaves out what is for people, as that may name the file of a key or a token.
func networksForReaders(networks map[string]fabrics.Status) map[string]fabrics.Status {
	all := make(map[string]fabrics.Status, len(networks))
	for name, n := range networks {
		n.Error, n.Trouble = "", ""
		all[name] = n
	}
	return all
}

// forReader changes events that are the caller's own. A dropped act has its body, which may have a password.
func forReader(evs []events.Event) {
	for i := range evs {
		e := &evs[i]
		e.Error = ""
		if e.Kind == events.Dropped || reconcile.Secretive(e.Key) {
			e.Value = ""
		}
	}
}
