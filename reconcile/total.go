// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"math"
	"strconv"

	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"

	"github.com/sineferro/parliament/site"
)

// Total is the machines of a place, a part or the whole site taken together.
type Total struct {
	Machines map[string]int `json:"machines" doc:"How many enclosures are in each state, by its word."`
	Watts    float64        `json:"watts" doc:"What they say they draw, in W. All of it becomes heat."`
	Coolant  float64        `json:"coolant" doc:"How much heat they say goes into their coolant now, in W. While they warm up it is less than what becomes heat in them, and while they cool down more, so it may be above 'watts'. At rest what is left of 'watts' goes into the air. 0 for a site without a plant, which does not ask them."` //nolint:lll // a tag is one line
	Old      float64        `json:"old,omitempty" doc:"How much of 'watts' is as last heard, as a part of the site is unknown."`
	Unread   int            `json:"unread,omitempty" doc:"How many do not say what they draw, so that it is not in 'watts'."`
}

// Totals is the totals of a site, all of one moment.
type Totals struct {
	Site   Total            `json:"site" doc:"Of all enclosures."`
	Places map[string]Total `json:"places" doc:"By place, with all that is in it: racks and halls."`
	Rows   map[string]Total `json:"rows,omitempty" doc:"By row of a hall, as hall/row."`
	Pods   map[string]Total `json:"pods,omitempty" doc:"By pod of a hall, as hall/pod."`
	Parts  map[string]Total `json:"parts,omitempty" doc:"By part that another program runs."`
}

// Totals adds up what the machines were last read to say.
func (k *Keeper) Totals() Totals {
	now := k.base.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.settleReadings()
	edge := k.edgeReads()
	t := Totals{Site: Total{Machines: map[string]int{}}, Places: map[string]Total{}, Rows: map[string]Total{},
		Pods: map[string]Total{}, Parts: map[string]Total{}}
	for name, e := range k.site.Enclosures {
		one := Total{Machines: map[string]int{k.enclosure(name, now).State: 1}}
		if watts, says := k.model.Draws(name); says {
			one.Watts = watts
		} else if k.site.Kinds[e.Kind].Load != "" {
			one.Unread = 1
		}
		if device := k.site.Kinds[e.Kind].Physics; device != nil {
			for _, c := range device.Coolant {
				heat, err := strconv.ParseFloat(edge[name][string(statekey.Quantity(c.Tells[physics.Heat]))], 64)
				if err == nil && heat >= 0 && !math.IsInf(heat, 1) {
					one.Coolant += heat
				}
			}
		}
		if p := k.above.in(name); p != nil {
			if p.State == Unknown {
				one.Old = one.Watts
			}
			t.Parts[p.name] = t.Parts[p.name].and(one)
		}
		t.Site = t.Site.and(one)
		for level, names := range k.site.Within(name) {
			all := map[site.Level]map[string]Total{site.OfPlace: t.Places, site.OfRow: t.Rows, site.OfPod: t.Pods}[level]
			for _, name := range names {
				all[name] = all[name].and(one)
			}
		}
	}
	return t
}

func (t Total) and(one Total) Total {
	if t.Machines == nil {
		t.Machines = map[string]int{}
	}
	for state, n := range one.Machines {
		t.Machines[state] += n
	}
	t.Watts += one.Watts
	t.Coolant += one.Coolant
	t.Old += one.Old
	t.Unread += one.Unread
	return t
}

// in is the part that has an enclosure, nil for none.
func (a *above) in(enclosure string) *part {
	if a == nil {
		return nil
	}
	return a.partOf(enclosure)
}
