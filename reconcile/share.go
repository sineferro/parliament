// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"math"
	"strconv"

	"github.com/sineferro/roost/platform/statekey"
)

// A node is told its share when that is off by more than both of these from what the node was told, or is none by now. Readings
// carry noise, and a site at rest is to come to rest.
const (
	shareWatts = 10
	sharePart  = 0.01
)

type inputBody struct {
	Signal string `json:"signal"`
	Value  string `json:"value,omitempty"`
}

// shareKey is the key at which an enclosure's node holds its share, "" for one that takes none. The signal itself may read
// otherwise, as while somebody holds it.
func (k *Keeper) shareKey(enclosure string) string {
	if signal := k.site.Kinds[k.site.Enclosures[enclosure].Kind].Share; signal != "" {
		return statekey.Input(signal).String()
	}
	return ""
}

// shareTarget is what a node should hold as its share, and whether that is near enough to what it does hold. It requires k.mu.
func (k *Keeper) shareTarget(n *node) (t order, held bool) {
	t.key = k.shareKey(n.enclosure)
	if t.key == "" {
		return t, true
	}
	watts, known := k.model.Share(n.enclosure)
	signal := k.site.Kinds[k.site.Enclosures[n.enclosure].Kind].Share
	a := n.inputAside(Input{Signal: signal, Value: watts, Near: shareWatts, Part: sharePart}, 0)
	return a.order, !known || a.held
}

// showShare adds the share to what is shown of a node. It requires k.mu.
func (k *Keeper) showShare(n *node, e *Enclosure) {
	has := n.state[k.shareKey(n.enclosure)].Text
	if watts, err := strconv.ParseFloat(has, 64); err == nil && !math.IsNaN(watts) && !math.IsInf(watts, 0) { // JSON has neither
		e.Share = &watts
	}
}
