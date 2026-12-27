// SPDX-License-Identifier: BSD-3-Clause

package site

import (
	"maps"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// The most that a network may be told to have.
const (
	maxLevel  = 16
	maxRails  = 64
	MaxPlanes = 8
	maxNumber = 254 // of a port in InfiniBand
)

func (b *builder) networks(f *file) error {
	if len(f.Networks) > 0 {
		b.Networks = map[string]Network{}
	}
	for name, row := range sorted(f.Networks) {
		where := "networks." + name
		if err := checkName(where, name); err != nil {
			return err
		}
		if row.Technology == "" {
			return broken(where+".technology", ErrForm, "it is missing")
		}
		if !slices.Contains([]Shape{"", FatTree, RailOnly, Dragonfly}, row.Shape) {
			return broken(where+".shape", ErrForm, "%q is not %s, %s or %s", row.Shape, FatTree, RailOnly, Dragonfly)
		}
		if row.Rails != nil && (*row.Rails < 1 || *row.Rails > maxRails) {
			return broken(where+".rails", ErrForm, "%d is not within 1 to %d", *row.Rails, maxRails)
		}
		n := Network{Technology: row.Technology, Shape: row.Shape, Rails: told(row.Rails)}
		var err error
		if n.Blocking, err = ratio(where+".blocking", row.Blocking); err != nil {
			return err
		}
		if n.Tolerance.Blocking, err = ratio(where+".tolerance.blocking", row.Tolerance.Blocking); err != nil {
			return err
		}
		if n.Throughput, err = part(where+".throughput", row.Throughput); err != nil {
			return err
		}
		if n.Tolerance.Throughput, err = part(where+".tolerance.throughput", row.Tolerance.Throughput); err != nil {
			return err
		}
		switch t := n.Tolerance; {
		case t.Blocking != nil && (n.Blocking == nil || t.Blocking.Cmp(n.Blocking) < 0):
			return broken(where+".tolerance.blocking", ErrForm, "it is of a blocking that is there, and not below it")
		case t.Throughput != nil && (n.Throughput == nil || t.Throughput.Cmp(n.Throughput) > 0):
			return broken(where+".tolerance.throughput", ErrForm, "it is of a throughput that is there, and not above it")
		case row.Tolerance.Cables < 0:
			return broken(where+".tolerance.cables", ErrForm, "%d is below 0", row.Tolerance.Cables)
		case row.Tolerance.Cables > 0 && n.Shape == "" && n.Rails == 0:
			return broken(where+".tolerance.cables", ErrForm, "there is no shape and there are no rails that cables may not fit")
		}
		n.Tolerance.Cables, n.AcceptedBy = row.Tolerance.Cables, row.AcceptedBy
		b.Networks[name] = n
	}
	return nil
}

// ratio reads a blocking factor, nil for none.
func ratio(where, text string) (*big.Rat, error) {
	if text == "" {
		return nil, nil //nolint:nilnil // none is told
	}
	down, up, _ := strings.Cut(text, ":")
	x, okX := number(down)
	y, okY := number(up)
	if !okX || !okY || x == 0 || y == 0 {
		return nil, broken(where, ErrForm, "%q is not a ratio as 2:1", text)
	}
	return big.NewRat(int64(x), int64(y)), nil
}

// part reads a throughput, nil for none.
func part(where, text string) (*big.Rat, error) {
	if text == "" {
		return nil, nil //nolint:nilnil // none is told
	}
	over, under, divided := strings.Cut(text, "/")
	x, okX := number(over)
	y, okY := number(under)
	if !divided {
		y, okY = 1, true
	}
	if !okX || !okY || x == 0 || x > y {
		return nil, broken(where, ErrForm, "%q is no part of 1 as 1/2", text)
	}
	return big.NewRat(int64(x), int64(y)), nil
}

// network is the ports of a kind that are of a network.
func (b *builder) network(where string, row fileKind, widths map[string]int) (map[string]Port, error) {
	var ports map[string]Port
	// What no two ports may share.
	type label struct {
		network     string
		rail, plane int
	}
	type plug struct {
		device, network string // the network of a switch's port alone, as switches in one box count each for itself
		plane, number   int
	}
	labels, plugs := map[label]string{}, map[plug]string{}
	where += ".network"
	for key, p := range sorted(row.Network) {
		where := where + "." + key
		cols, err := b.align(where, key, p.Rail, p.Plane, p.Number, p.Device)
		if err != nil {
			return nil, err
		}
		of, ok := b.Networks[p.Of]
		switch {
		case !ok:
			return nil, broken(where+".of", ErrForm, "%q is not in networks", p.Of)
		case !slices.Contains([]Joins{"", JoinsHosts, JoinsSwitches, JoinsAny}, p.Joins):
			return nil, broken(where+".joins", ErrForm, "%q is not %s, %s or %s", p.Joins, JoinsHosts, JoinsSwitches, JoinsAny)
		case p.Joins != "" && p.Rail != "":
			return nil, broken(where+".rail", ErrForm, "a switch's port has none")
		case p.Joins == "" && p.Number != "" && p.Device == "":
			return nil, broken(where+".number", ErrForm, "an adapter's port has one at its device, which is not told")
		case p.Joins != "" && p.Device != "":
			return nil, broken(where+".device", ErrForm, "a switch's port has none")
		}
		if p.Technology == "" {
			p.Technology = of.Technology
		}
		for i, name := range cols[0] {
			if _, is := widths[name]; !is {
				return nil, broken(where, ErrForm, "%q is not in ports", name)
			}
			if _, twice := ports[name]; twice {
				return nil, broken(where, ErrForm, "%q is there twice", name)
			}
			port := Port{Network: p.Of, Technology: p.Technology, Joins: p.Joins, Plane: 1, Device: cols[4][i]}
			most := maxRails
			if of.Rails > 0 {
				most = of.Rails
			}
			if text := cols[1][i]; text == "none" {
				port.Rail = NoRail
			} else if port.Rail, ok = number(text); text != "" && (!ok || port.Rail < 1 || port.Rail > most) {
				return nil, broken(where+".rail", ErrForm, "%q is neither none nor within 1 to %d", text, most)
			}
			if text := cols[2][i]; text != "" {
				if port.Plane, ok = number(text); !ok || port.Plane < 1 || port.Plane > MaxPlanes {
					return nil, broken(where+".plane", ErrForm, "%q is not within 1 to %d", text, MaxPlanes)
				}
			}
			if text := cols[3][i]; text != "" {
				if port.Number, ok = number(text); !ok || port.Number < 1 || port.Number > maxNumber {
					return nil, broken(where+".number", ErrForm, "%q is not within 1 to %d", text, maxNumber)
				}
			}
			in := label{p.Of, port.Rail, port.Plane}
			if other := labels[in]; port.Rail > 0 && other != "" {
				return nil, broken(where, ErrForm, "%s has rail %d of plane %d", other, port.Rail, port.Plane)
			}
			at := plug{network: p.Of, plane: port.Plane, number: port.Number}
			if port.Device != "" {
				at = plug{device: port.Device, number: max(1, port.Number)}
			}
			if other := plugs[at]; at.number > 0 && other != "" {
				return nil, broken(where, ErrForm, "%s has number %d too", other, at.number)
			}
			labels[in], plugs[at] = name, name
			if ports == nil {
				ports = map[string]Port{}
			}
			ports[name] = port
		}
	}
	if row.Passes != nil && !joins(ports) {
		return nil, broken(strings.TrimSuffix(where, "network")+"passes", ErrForm, "it has no port that joins")
	}
	return ports, nil
}

func joins(ports map[string]Port) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(ports)), func(p Port) bool { return p.Joins != "" })
}

// told is a number of a file, 0 for one that is not there.
func told(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

// placed checks what an enclosure is told to be in its networks.
func (b *builder) placed(where string, row fileEnclosure) error {
	ports := b.Kinds[row.Kind].Network
	switch {
	case row.Level != nil && (*row.Level < 1 || *row.Level > maxLevel):
		return broken(where+".level", ErrForm, "%d is not within 1 to %d", *row.Level, maxLevel)
	case row.Level != nil && !joins(ports):
		return broken(where+".level", ErrForm, "kinds.%s has no port that joins", row.Kind)
	case row.Group != "" && len(ports) == 0:
		return broken(where+".group", ErrForm, "kinds.%s has no network", row.Kind)
	}
	return nil
}

// Ratio is a blocking factor as a file has it, such as 2:1, and "" for one that is not told.
func Ratio(r *big.Rat) string {
	if r == nil {
		return ""
	}
	return r.Num().String() + ":" + r.Denom().String()
}

// Part is a throughput as a file has it, such as 1/2, and "" for one that is not told.
func Part(r *big.Rat) string {
	if r == nil {
		return ""
	}
	return r.RatString()
}

// RailText is the rail of a port as a file has it, and "" for one that is not told.
func (p Port) RailText() string {
	switch {
	case p.Rail == NoRail:
		return "none"
	case p.Rail > 0:
		return strconv.Itoa(p.Rail)
	}
	return ""
}
