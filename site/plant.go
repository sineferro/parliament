// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"slices"

	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"
)

// Plant names the file that has the numbers of a site's rooms, loops, breakers and what cools them, in the form of updraft, and
// says which of its kinds each thing is that the halls of the roost only have by name. The file is not read here. Its rooms,
// loops, feeds and kinds of devices go by the names that the site has for its halls, loops, feeds and kinds.
type Plant struct {
	File   string
	Racks  map[string]string // by a rack's name in the roost, the kind that says how tight it is
	Doors  map[string]string // by the same, the kind of its cooled door
	Aisles map[string]string // by the name of a contained aisle, the kind of what closes it off
}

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

type filePlant struct {
	File   string            `yaml:"file"`
	Racks  map[string]string `yaml:"racks"`
	Doors  map[string]string `yaml:"doors"`
	Aisles map[string]string `yaml:"aisles"`
}

func (b *builder) plant(f *file) error {
	if f.Plant == nil {
		return nil
	}
	if f.Plant.File == "" {
		return broken("plant.file", ErrForm, "it is missing")
	}
	p := Plant(*f.Plant)
	b.Plant = &p
	return nil
}
