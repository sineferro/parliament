// SPDX-License-Identifier: BSD-3-Clause

package lab

import "fmt"

const (
	// The platform `switch` of images/roost has 64 ports. The last leads out of the site, where a switch has the uplink, and is
	// in no cable of it.
	maxCables = 63
	spines    = 2 // where there is more than one rack
)

// racks is a site that the lab makes from its counts, as templates/site.yaml writes it.
type racks struct {
	Names    []string
	Trays    []*Enclosure
	Switches []*Enclosure // of the simulated Ethernet, whose names come after the trays'
	Cables   []Cable
	Uplink   string // the port that leads out of the lab, "" without Ethernet
}

// Cable is a cable of the simulated Ethernet. Only its plug at B can be moved.
type Cable struct{ A, B, Path string }

func (f *file) makeRacks() racks {
	var r racks
	for n := range f.Racks {
		// Ports go by the order of the names, so the numbers in them are as wide as the last one.
		rack := fmt.Sprintf("r%0*d", len(fmt.Sprint(f.Racks)), n+1)
		r.Names = append(r.Names, rack)
		for u := range f.Trays {
			r.Trays = append(r.Trays, &Enclosure{Name: fmt.Sprintf("%s-tray-%0*d", rack, max(2, len(fmt.Sprint(f.Trays))), u+1),
				Rack: rack, Unit: u + 1, VM: u < f.Machines, Card: firstCard})
		}
	}
	if f.Ethernet {
		r.cable(f.Trays + 1)
	}
	return r
}

// cable puts a switch in each rack at a unit, with all trays of it at the ports of their units, and has spines join the racks.
func (r *racks) cable(unit int) {
	add := func(name, place string, unit int) {
		r.Switches = append(r.Switches, &Enclosure{Name: name, Rack: place, Unit: unit})
	}
	for _, rack := range r.Names {
		add("switch-"+rack, rack, unit)
	}
	for _, t := range r.Trays {
		r.Cables = append(r.Cables, Cable{A: t.Name + "/" + t.Card, B: fmt.Sprintf("switch-%s/swp%d", t.Rack, t.Unit),
			Path: t.Name + "-cable"})
	}
	// One way out, as a second would close a loop outside of the switches.
	r.Uplink = r.Switches[0].Name + "/swp64"
	if len(r.Names) == 1 {
		return
	}
	for s := range spines {
		spine := fmt.Sprintf("switch-spine-%d", s+1)
		add(spine, "spines", s+1)
		for n, rack := range r.Names {
			r.Cables = append(r.Cables, Cable{A: fmt.Sprintf("switch-%s/swp%d", rack, maxCables-spines+s+1),
				B: fmt.Sprintf("%s/swp%d", spine, n+1), Path: fmt.Sprintf("%s-spine-%d-cable", rack, s+1)})
		}
	}
	r.Uplink = "switch-spine-1/swp64"
}
