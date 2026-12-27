// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"math"
	"strconv"

	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/nodeapi"
)

// A node is told its share when that is off by more than both of these from what the node was told, or is none by now. Readings
// carry noise, and a site at rest is to come to rest.
const (
	shareWatts = 10
	sharePart  = 0.01
)

type inputBody struct {
	Signal string `json:"signal"`
	Value  string `json:"value"`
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
	watts = math.Round(watts)
	t.text = strconv.FormatFloat(watts, 'f', 0, 64)
	signal := k.site.Kinds[k.site.Enclosures[n.enclosure].Kind].Share
	t.act = nodeapi.Act{Name: "machine-input", Body: inputBody{signal, t.text}}
	has, err := strconv.ParseFloat(n.state[t.key].Text, 64)
	near := math.Abs(watts-has) <= max(shareWatts, sharePart*has) && (watts > 0 || has == 0)
	return t, !known || err == nil && near
}

// showShare adds the share to what is shown of a node. It requires k.mu.
func (k *Keeper) showShare(n *node, e *Enclosure) {
	has := n.state[k.shareKey(n.enclosure)].Text
	if watts, err := strconv.ParseFloat(has, 64); err == nil && !math.IsNaN(watts) && !math.IsInf(watts, 0) { // JSON has neither
		e.Share = &watts
	}
}
