// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"slices"

	"github.com/sineferro/roost/format/naming"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"
)

// Edge is the keys at which a machine of the kind tells what it does to the hall, the loops and the feeds around it, and the
// signals that take what comes to it from there. A kind without physics has none.
func (k *Kind) Edge() (tells, inputs []string) {
	p := k.Physics
	if p == nil {
		return nil, nil
	}
	tell := func(of map[string]string, words ...string) {
		for _, word := range words {
			if of[word] != "" {
				tells = append(tells, statekey.Quantity(of[word]).String())
			}
		}
	}
	take := func(signals ...string) {
		inputs = append(inputs, slices.DeleteFunc(signals, func(s string) bool { return s == "" })...)
	}
	if k.Load != "" {
		tells = append(tells, k.Load)
	}
	tell(p.Tells, physics.Draw, physics.Exhaust, physics.Shed, physics.Speed)
	take(p.Air.Inlet, p.Air.Sensor, p.Air.Flow)
	for _, c := range p.Coolant {
		tell(c.Tells, physics.Heat, physics.Passes)
		take(c.Inlet, c.Flow)
	}
	for _, f := range p.Feeds {
		tell(f.Tells, physics.Draw)
	}
	if k.Cap != nil {
		tells = append(tells, k.Cap.Parts...)
		take(k.Cap.Signal)
	}
	return tells, inputs
}

func (b *builder) plant(f *file) error {
	if f.Plant != "" && !naming.Valid(f.Plant) {
		return broken("plant", ErrForm, "%q is no name of a plant", f.Plant)
	}
	b.Plant = f.Plant
	return nil
}
