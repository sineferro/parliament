// SPDX-License-Identifier: BSD-3-Clause

// Package site is a site as its file states it: the places, what they share, and the enclosures in them.
package site

import (
	"math/big"
	"time"
)

// Site is a file read, its ranges expanded and its names checked: whatever it names, it holds. Every map is by name.
type Site struct {
	Start      time.Time // the site time that a run begins at, zero for the wall's
	Scale      float64
	Places     map[string]Place
	Kinds      map[string]Kind
	Feeds      map[string]Feed
	Buses      map[string]Bus
	Loops      map[string]Loop
	Enclosures map[string]Enclosure
	Networks   map[string]Network
	Links      []Link
}

// Place is a place in the tree, "" in In for the top.
type Place struct{ Kind, In string }

// Position is where in a place something sits: a unit of a rack, 0 for no unit.
type Position struct {
	Place string
	Unit  int
}

// Kind is how the names of one platform meet the shared facts. An empty member is a fact that nobody has told.
type Kind struct {
	Left             Left
	Platform, Bundle string
	Feed             string            // the external feed of its hardware that AC acts name
	Powered          map[string]string // the machine keys and the texts that say a port is ready, as with power
	Load             string            // the machine key of what it draws, in watts
	Delivers         map[string]string // the keys and texts that say a source delivers; none for one that does whenever it has AC
	Share            string            // the signal that takes the watts which it gives to its buses
	Leaks            []string          // its leak detectors
	Flows            []string          // its components that are ok only while coolant flows
	Ports            map[string]int    // the width of each component that can end a link, with a cable in it
	Network          map[string]Port   // those of Ports that are of a network
	Passes           *bool             // whether a switch passes traffic from one plane to another, nil for not told
}

// Left is what the file leaves to the roost of a platform, so that who compares two readings can pass over it.
type Left struct {
	Feed   bool
	Widths bool // of all Ports
}

// Network is cables of one technology that are one fabric, and what it was meant to be, as far as that is told.
type Network struct {
	Technology string
	Shape      Shape
	Blocking   *big.Rat // the blocking factor that is allowed at most
	Throughput *big.Rat // the worst-case throughput that is wanted at least, a part of 1
	Rails      int
	Tolerance  Tolerance
	AcceptedBy string // who has taken on that it is not what it was meant to be, or why, "" for nobody
}

// Tolerance is how far a network may be from what it was meant to be before a check fails.
type Tolerance struct {
	Blocking   *big.Rat // the blocking factor that is still taken, nil for none but the one allowed at most
	Throughput *big.Rat // the throughput that is still taken, likewise
	Cables     int      // how many cables may not fit the shape, and how many the rails
}

// Shape is what a network was meant to be, "" for not told.
type Shape string

// The shapes.
const (
	FatTree   Shape = "fat-tree"
	RailOnly  Shape = "rail-only"
	Dragonfly Shape = "dragonfly"
)

// Port is what a port is in its network.
type Port struct {
	Network, Technology string
	Joins               Joins
	Rail                int    // of an adapter: from 1, 0 for not told, or NoRail
	Plane               int    // from 1
	Number              int    // in InfiniBand, at the switch or at the device, 0 for not told
	Device              string // of an adapter: as the host's system names it, such as mlx5_0, "" for not told
}

// NoRail is the rail of an adapter that is told to be in none, as those for storage.
const NoRail = -1

// Joins is what a switch's port is meant for, "" for the port of an adapter, which passes nothing on.
type Joins string

// What a port joins.
const (
	JoinsHosts    Joins = "hosts"
	JoinsSwitches Joins = "switches"
	JoinsAny      Joins = "any"
)

// Feed is power from outside the site. Capacity is in watts, 0 for not stated, here and in Bus.
type Feed struct {
	At       Position
	Capacity float64
}

// Bus is fed by enclosures and is up while at least Need of them deliver.
type Bus struct {
	At       Position
	From     []string
	Need     int
	Capacity float64
}

// Loop is coolant that enclosures share.
type Loop struct {
	At     Position
	Serves []string
}

// Enclosure is one node. It has AC while at least Need of the feeds and buses in From deliver.
type Enclosure struct {
	Kind   string
	At     Position
	From   []string
	Need   int
	Attach string // the operator address of a node that runs already, "" for one to start
	BMC    BMC    // where the BMC of such a node is, as far as that is told
	Level  int    // of a switch: 1 for a leaf and more towards the core, 0 for not told
	Group  string // of hosts whose rails share leaves, or of a dragonfly's switches, "" for not told
	VM     string // the file by which tyto runs the enclosure's host as a virtual machine, "" for none
}

// BMC is where a BMC is, each as host:port, "" for not told.
type BMC struct{ Redfish, IPMI string }

// Starts says whether the site has an enclosure whose node is to be started.
func (s *Site) Starts() bool {
	for _, e := range s.Enclosures {
		if e.Attach == "" {
			return true
		}
	}
	return false
}

// Link is a cable between two ends. Links of one Path fail together, "" for a path of its own.
type Link struct {
	A, B  End
	Path  string
	Width int // of the cable, which both ends then have, 0 where the file says none
}

// End is a component of an enclosure that has a link, and the width it has with the cable in: that of the
// port, or of a cable that is narrower.
type End struct {
	Enclosure, Component string
	Width                int
}
