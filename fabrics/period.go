// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"

	"github.com/sineferro/parliament/reconcile"
)

// Why there is no Period.
var (
	ErrNoLimit = fabric.ErrNoLimit
	ErrDown    = network.ErrDown
)

// Period is what the cables of a network carried in a length of time, where they have limits. Its time is the computer's and not
// the site's, as cards send by that.
type Period struct {
	Seconds    float64   `json:"seconds" doc:"Its length in real time, whatever the site's scale is."`
	Verdict    string    `json:"verdict" doc:"Whether it counts. Two periods can be compared if both are 'kept'."`
	Spoiled    float64   `json:"spoiled" doc:"How much of it was too slow by the computer's fault or flightpath's, 0 to 1."`
	Because    []string  `json:"because,omitempty" doc:"What speaks against 'kept', for people. The texts may change."`
	CannotWait []string  `json:"cannotWait,omitempty" doc:"The ports of cards that lost packets because they know no credits."`
	Cables     []Carried `json:"cables" doc:"What went over the cables, each direction by itself. An idle one is left out."`
}

// Carried is what went over a cable in one direction.
type Carried struct {
	From    string  `json:"from" doc:"The end that it came from, as 'enclosure/port'."`
	To      string  `json:"to" doc:"The end that it went to."`
	Limit   int64   `json:"limit" doc:"What the cable may carry this way, in bytes a second."`
	Bytes   int64   `json:"bytes" doc:"What it carried, InfiniBand's headers among that."`
	Packets int64   `json:"packets" doc:"In how many packets."`
	Share   float64 `json:"share" doc:"How much of the limit was used, where 1 is a cable that was always full."`
	Waited  float64 `json:"waited" doc:"How much of the time packets stood still, as the far end had no room for them, 0 to 1."`
	Lost    int64   `json:"lost,omitzero" doc:"Packets that found no room, or were given up as they waited in a circle."`
}

// Period ends the period of a network and begins the next. The first is from when the network came up.
func (n *Networks) Period(ctx context.Context, name string) (Period, error) {
	i := n.all[name]
	if i == nil {
		return Period{}, reconcile.ErrUnknown
	}
	if i.period == nil {
		return Period{}, ErrNoLimit
	}
	of, err := i.period(ctx)
	if err != nil {
		return Period{}, err
	}
	p := Period{Seconds: of.Seconds, Verdict: string(of.Verdict), Spoiled: of.Spoiled, Because: of.Because, Cables: []Carried{}}
	for _, port := range of.CannotWait {
		p.CannotWait = append(p.CannotWait, port.Enclosure+"/"+port.Port)
	}
	for _, c := range of.Cables {
		p.Cables = append(p.Cables, Carried{From: c.From.Enclosure + "/" + c.From.Port, To: c.To.Enclosure + "/" + c.To.Port,
			Limit: c.Limit, Bytes: c.Bytes, Packets: c.Packets, Share: c.Share, Waited: c.Waited, Lost: c.Lost})
	}
	return p, nil
}
