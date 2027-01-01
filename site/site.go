// SPDX-License-Identifier: BSD-3-Clause

// Package site is a site as its file states it: the places, what they share, and the enclosures in them.
package site

import (
	"encoding/json"
	"maps"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/sineferro/roost/format/layoutfile"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"
)

// Site is a file read, its ranges expanded and its names checked: whatever it names, it holds. Every map is by name.
type Site struct {
	Name       string    `json:"-"` // what the run of it is called, which no file says: its nodes' identities are of it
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
	Plant      string `json:",omitempty"` // the plant of the roost that works out its power and heat, "" for none

	// What the roost has for the places that are laid out: a hall, or a rack, whether it stands in such a hall or in none.
	// Both are nil where no place has a layout, and where the file was read without a roost.
	Halls map[string]*layoutfile.Hall `json:"-"`
	Racks map[string]*layoutfile.Rack `json:"-"`
}

// Place is a place in the tree, "" in In for the top.
type Place struct {
	Kind, In string
	Layout   string // the hall, or the rack, of the roost that it is as, "" for none and for one with a Row
	Row      string // of the hall that In is, where it is a rack that stands there, "" for none
	Number   int    // in that row, from 1
}

// Position is where in a place something sits. A rack with a layout has slots, any other units.
type Position struct {
	Place string
	Unit  int    // 0 for none, and for a slot whose roost is not known
	Slot  string // "" for none
}

// String is a position as a file has it.
func (p Position) String() string {
	switch {
	case p.Slot != "":
		return p.Place + "/" + p.Slot
	case p.Unit != 0:
		return p.Place + "/" + strconv.Itoa(p.Unit)
	}
	return p.Place
}

// Kind is how the names of one platform meet the shared facts. An empty member is a fact that nobody has told.
type Kind struct {
	Left             Left
	Platform, Bundle string
	Feed             string            // the external feed of its hardware that AC acts name, "" for one with several
	Feeds            []string          // the external feeds of hardware with several, sorted
	Powered          States            // says that a port is ready, as with power
	Load             string            // the machine key of what it draws, in watts
	Delivers         States            // says that a source delivers, none for one that does whenever it has AC
	Share            string            // the signal that takes the watts which it gives to its buses
	ReleasesPerst    States            // says that it lets go of PERST at its slots, none where nothing does
	Perst            string            // its choice that says whether what it sits in holds it in reset, as slot.perst
	Identity         string            // its component that stands for all of one that sits in another, by its serial number
	BMC              string            `json:"-"` // its component that is its BMC, as a roost says, "" for not known
	Leaks            []string          // its leak detectors
	Flows            []string          // its components that are ok only while coolant flows
	Ports            map[string]int    // the width of each component that can end a link, with a cable in it
	Ready            map[string]States // what says so of those of Ports for which it is not Powered
	Network          map[string]Port   // those of Ports that are of a network
	Physics          *physics.Device   `json:"-"` // what crosses the edge of the machine, as a roost says, nil for not known
	Cap              *Cap              `json:"-"` // how the machine takes a cap on its watts, as a roost says, nil for not at all
	Passes           *bool             // whether a switch passes traffic from one plane to another, nil for not told
}

// Cap is the one signal that holds each of some parts of a machine to so many watts, the same for all. That they share a cap
// alike is what the platform says of itself: nothing here divides the watts of a machine otherwise.
type Cap struct {
	Signal string
	Parts  []string // the machine key of what each of them draws, in watts
}

// States is what a machine says of itself where one of them holds: machine keys, each with its text. None says nothing.
type States []map[string]string

// MarshalJSON writes one state as the map that it is in a file, and none as an empty one, so that a site which says no more has
// the digest that it had when there could be no other.
func (s States) MarshalJSON() ([]byte, error) {
	switch len(s) {
	case 0:
		return []byte("{}"), nil
	case 1:
		return json.Marshal(s[0])
	}
	return json.Marshal([]map[string]string(s))
}

// Keys is the machine keys that a kind's nodes are read at, sorted.
func (k *Kind) Keys() []string {
	var keys []string
	if k.Load != "" {
		keys = append(keys, k.Load)
	}
	for _, states := range append(slices.Collect(maps.Values(k.Ready)), k.Powered, k.Delivers, k.ReleasesPerst) {
		for _, one := range states {
			keys = slices.AppendSeq(keys, maps.Keys(one))
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// External is the external feeds of its hardware, sorted, as far as they are told.
func (k *Kind) External() []string {
	if k.Feed != "" {
		return []string{k.Feed}
	}
	return k.Feeds
}

// SetExternal says what these are.
func (k *Kind) SetExternal(feeds []string) {
	k.Feed, k.Feeds = "", nil
	switch len(feeds) {
	case 0:
	case 1:
		k.Feed = feeds[0]
	default:
		k.Feeds = slices.Sorted(slices.Values(feeds))
	}
}

// ReadyAt is what says that a port of the kind is ready.
func (k *Kind) ReadyAt(port string) States {
	if own, is := k.Ready[port]; is {
		return own
	}
	return k.Powered
}

// What an enclosure does with PERST, which are the values of a Kind's Perst too.
const (
	PerstAsserted = "asserted"
	PerstReleased = "released"
)

// PerstKey is the machine key at which a kind with a Perst holds it.
func (k *Kind) PerstKey() statekey.Key { return statekey.Key(k.Perst + "." + statekey.Active) }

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

var lastDigits = regexp.MustCompile(`[0-9]+$`)

// PortNumbers is the number that each of the ports of one switch in one network has in InfiniBand: what is told or, where that is
// told of none of them, what their names end in, which is guessed. It is 0 for a port that has none.
func (k *Kind) PortNumbers(ports []string) (by map[string]int, guessed bool) {
	guessed = !slices.ContainsFunc(ports, func(name string) bool { return k.Network[name].Number > 0 })
	by = map[string]int{}
	for _, name := range ports {
		if by[name] = k.Network[name].Number; guessed {
			by[name], _ = strconv.Atoi(lastDigits.FindString(name)) //nolint:errcheck // 0 is no number
		}
	}
	return by, guessed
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

// Loop is coolant that enclosures share. What becomes of it is what acts say: that one of From fails does not lose it.
type Loop struct {
	At        Position
	Serves    []string   // every enclosure on it, those at Manifolds after those that are named
	Manifolds []Manifold // of racks that it feeds
	Doors     []string   // the places whose rack has a cooled rear door on it
	From      []string   // the enclosures that send the coolant round, none for coolant from outside the site
	Need      int        // how many of From it takes, 0 without them
	Left      LeftOfLoop
}

// Manifold is one of the rack that a place is laid out as.
type Manifold struct{ Place, Name string }

// String is a manifold as a file has it.
func (m Manifold) String() string { return m.Place + "/" + m.Name }

// LeftOfLoop is what a file leaves to the roost of its Manifolds, for the reason that Left has.
type LeftOfLoop struct {
	Serves []string // those of the loop's Serves that are at them
	From   bool     // that what feeds the loop is in the rack
}

// Enclosure is one node. It has AC while at least Need of the feeds and buses in From deliver.
type Enclosure struct {
	Kind   string
	In     string // the enclosure that it sits in, which has its position too and is in no other, "" for none
	Part   string // the component of that one that it is, "" for not told
	At     Position
	From   []string
	Need   int
	By     map[string]string // the one of From that each external feed of its hardware has, nil where all are fed as one
	Attach string            // the operator address of a node that runs already, "" for one to start
	BMC    BMC               // where the BMC of such a node is, as far as that is told
	Level  int               // of a switch: 1 for a leaf and more towards the core, 0 for not told
	Group  string            // of hosts whose rails share leaves, or of a dragonfly's switches, "" for not told
	VM     string            // the file by which tyto runs the enclosure's host as a virtual machine, "" for none
}

// BMC is where a BMC is, each as host:port, "" for not told.
type BMC struct{ Redfish, IPMI string }

// TellsPerst says whether an enclosure can be told of the PERST of the one that it sits in: that one shows it, and it takes it.
func (s *Site) TellsPerst(enclosure string) bool {
	e := s.Enclosures[enclosure]
	return s.Kinds[e.Kind].Perst != "" && len(s.Kinds[s.Enclosures[e.In].Kind].ReleasesPerst) > 0
}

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
