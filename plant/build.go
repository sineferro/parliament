// SPDX-License-Identifier: BSD-3-Clause

// Package plant has updraft work out the power and the heat of a site: what warms its halls and loops, and which breaker opens.
// It has the roost resolve the plant that the site names, with what stands in the site, has updraft build it, tells it what
// crosses the edge of each machine, and gives the machines what comes of that. All that is physics is updraft's.
package plant

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/roost/format/layoutfile"
	"github.com/sineferro/roost/format/naming"
	"github.com/sineferro/roost/format/plantfile"
	"github.com/sineferro/roost/format/roostdir"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/roost/yamlfile"
	"github.com/sineferro/updraft/device"
	updraft "github.com/sineferro/updraft/plant"
	"github.com/sineferro/updraft/plant/fromroost"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// ErrPlant is a plant of the roost that does not fit the site that names it.
var ErrPlant = errors.New("the plant does not fit the site")

// loadSignal stands for the key of a kind's `load` where no signal of the platform tells the draw. No signal can be called so.
const loadSignal = "the load"

// Plan is the plant of a site, and how the two speak of the same things.
type Plan struct {
	model    *updraft.Model
	of       updraft.Plant    // what the model is of
	resolved *plantfile.Plant // what the two are made of
	site     *site.Site
	machines []machine      // that say themselves what they do, by name
	inside   []string       // the enclosures that updraft works out, sorted
	devices  map[string]int // by enclosure, its place among the devices of the model
	listed   []string       // the model's names of its devices, in its order
	named    map[string]string
	loops    map[string]pumped   // the loops of the site that the plant has
	guarded  map[string]bool     // the feeds with a breaker
	loose    []string            // the feeds of the site that the plant leaves out, though it has others, sorted
	filled   []updraft.Filled    // the numbers that nobody states
	paired   []fromroost.Counted // which circuits hang on which loops
	uncooled []fromroost.Counted // which loops serve what has no circuit
	stands   bool                // the plant's file says itself what stands where
}

// machine is an enclosure whose platform says what crosses its edge.
type machine struct {
	enclosure, device string
	cords             []string // the feeds and buses of its cords, as the plant has them
	is                *physics.Device
	edge              *device.Edge // with its feeds on those cords
	all               *device.Edge // with all that it draws on one
	flows             map[string]bool
	cap               *site.Cap
	capped            bool   // a program of the plant caps it
	load              string // the key of all that it draws, where no feed tells its own part
}

// pumped is a loop of the site.
type pumped struct {
	pumps   int      // how many it has
	running int      // those that are wanted, as it is written
	units   []string // the enclosures that they are in, by turns, none if the site names none
	behind  []string // the loops of the site that bring its water
	fixed   bool     // that water is a number, and neither another loop of the plant nor a chiller cools it
}

// unit is the enclosure that a pump is in.
func (l pumped) unit(pump int) string { return l.units[pump%len(l.units)] }

// has says whether the site has a pump where it is and with AC.
func (l pumped) has(pump int, f facts.State) bool {
	return len(l.units) == 0 || f.Enclosures[l.unit(pump)].AC
}

// Read reads the plant that a site names from the roost in dir, and holds it to the site. The site is one that was read with
// that roost.
func Read(s *site.Site, dir string) (*Plan, error) {
	r, err := roostdir.Open(dir)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	file, err := File(r, s.Plant)
	if err != nil {
		return nil, err
	}
	return Build(s, file)
}

// File reads the plant name of a roost, which has to stay open while the plant is built.
func File(r *roostdir.Roost, name string) (*plantfile.File, error) {
	if !naming.Valid(name) {
		return nil, fmt.Errorf("%w: no name of a plant", ErrPlant)
	}
	files := yamlfile.New(yamlfile.Limits{Bytes: plantfile.MaxBytes, Files: 1, Total: plantfile.MaxBytes})
	data, err := files.File(r.Dir().FS(), "plants/"+name+".yaml")
	if err != nil {
		return nil, err
	}
	return plantfile.Read(data, nil, Lookup(r))
}

// Lookup is how a plant finds in a roost what it names beside its own file.
func Lookup(r *roostdir.Roost) plantfile.Lookup {
	return plantfile.Lookup{Hall: r.Hall, Device: r.Device,
		Platform: func(name string) (*physics.Device, error) {
			bundles, err := r.Bundles(name)
			if err != nil || len(bundles) == 0 {
				return nil, cmp.Or(err, layoutfile.ErrAbsent)
			}
			// All bundles of a platform have the same physics, as the roost holds them to.
			p, err := r.Platform(name, bundles[0])
			if err != nil {
				return nil, err
			}
			return p.Physics, nil
		}}
}

type builder struct {
	*Plan
	file   plantfile.File
	stand  plantfile.Stands
	units  map[string]string   // by enclosure, its name in the plant
	serves map[string][]string // by enclosure, the loops of the site that it hangs on
	marked map[string]bool     // the platforms whose draw only the `load` of a kind tells
}

// InSite is an error whose cause is in the site's file, and not in the plant.
type InSite struct{ error }

// Unwrap is what is wrong.
func (e InSite) Unwrap() error { return e.error }

func broken(where, format string, args ...any) error {
	err := fmt.Errorf("%s: %w: %s", where, ErrPlant, fmt.Sprintf(format, args...))
	if strings.HasPrefix(where, "plant.") || strings.HasPrefix(where, "enclosures.") {
		return InSite{err}
	}
	return err
}

// refused is an error of roost or updraft, whose places under /stands are what the site says.
func refused(err error) error {
	wrapped := fmt.Errorf("%w: %w", ErrPlant, err)
	if strings.Contains(err.Error(), "/stands") {
		return InSite{wrapped}
	}
	return wrapped
}

// Build is Read for a plant that was read. It has what stands in the site stand in it, whatever the file says of that.
func Build(s *site.Site, file *plantfile.File) (*Plan, error) {
	b := &builder{file: *file, units: map[string]string{}, serves: map[string][]string{}, marked: map[string]bool{},
		stand: plantfile.Stands{Outside: true, Racks: map[string]plantfile.StandRack{},
			Devices: map[string]plantfile.StandDevice{}, Loops: map[string]plantfile.StandLoop{}},
		Plan: &Plan{site: s, devices: map[string]int{}, named: map[string]string{}, loops: map[string]pumped{},
			guarded: map[string]bool{}, stands: file.Stands != nil}}
	for _, step := range []func() error{b.halls, b.power, b.places, b.enclosures, b.coolant} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	resolved, err := b.file.With(&b.stand)
	if err != nil {
		return nil, refused(err)
	}
	b.loads(resolved)
	b.resolved = resolved
	built, err := fromroost.Build(resolved)
	if err != nil {
		return nil, refused(err)
	}
	b.model, b.of = built.Model, built.Plant
	b.filled, b.paired, b.uncooled = built.Filled, built.Paired, built.Uncooled
	pdus := b.model.PDUs()
	for _, name := range b.model.Unused() {
		if slices.Contains(pdus, name) {
			continue // no slip: what names an outlet names its PDU, and roost refuses one that is not there
		}
		_, feed := s.Feeds[name]
		if _, bus := s.Buses[name]; !feed && !bus {
			return nil, broken("feeds."+name, "nothing hangs on it, and the site has no such feed")
		}
	}
	for enclosure, unit := range b.units {
		b.named[unit] = enclosure
	}
	b.listed = b.model.Devices()
	for i, unit := range b.listed {
		b.devices[b.named[unit]] = i
	}
	for _, name := range sorted(b.units) {
		if err := b.machine(name, resolved); err != nil {
			return nil, err
		}
	}
	return b.Plan, b.caps()
}

// halls holds the halls of the plant to those of the site.
func (b *builder) halls() error {
	for _, name := range sorted(b.file.Halls) {
		switch layout := b.file.Halls[name].Layout; {
		case b.site.Halls[name] == nil:
			return broken("halls."+name, "the site has no hall of that name with a layout")
		case b.site.Places[name].Layout != layout:
			return broken("halls."+name+".layout", "the site lays %s out as %s, and the plant as %s", name,
				b.site.Places[name].Layout, layout)
		}
	}
	return nil
}

// power has each feed and each bus of the site be a feed. A bus hangs on none: what is drawn from it is drawn again by the
// enclosures that feed it.
func (b *builder) power() error {
	has, pdus := b.file.Feeds, b.file.PDUs
	for _, name := range sorted(b.site.Enclosures) {
		for section, is := range map[string]bool{"feeds": holds(has, name), "pdus": holds(pdus, name)} {
			if is {
				return broken(section+"."+name, "enclosures.%s of the site has that name too, and an act could not tell "+
					"the two apart", name)
			}
		}
	}
	for _, name := range slices.Concat(sorted(b.site.Feeds), sorted(b.site.Buses)) {
		if holds(pdus, name) {
			return broken("pdus."+name, "the site has a feed or a bus %s. A machine hangs on one outlet of a PDU, so the site "+
				"has a feed of another name for each cord, and here that is `on` an outlet, as %s/1", name, name)
		}
	}
	for name, f := range has {
		b.guarded[name] = f.Breaker != ""
	}
	all := maps.Clone(has)
	if all == nil {
		all = map[string]plantfile.Feed{}
	}
	for _, name := range sorted(b.site.Feeds) {
		if !holds(has, name) {
			all[name] = plantfile.Feed{} // one that the plant leaves out is there all the same
			if len(has) > 0 {            // a plant without any has none on purpose
				b.loose = append(b.loose, name)
			}
		}
	}
	for _, name := range sorted(b.site.Buses) {
		if holds(has, name) {
			return broken("feeds."+name, "it is a bus of the site, which its enclosures feed")
		}
		all[name] = plantfile.Feed{}
	}
	b.file.Feeds = all
	return nil
}

func holds[V any](m map[string]V, name string) bool {
	_, is := m[name]
	return is
}

// places puts a rack at each stand of a hall where the site has a place.
func (b *builder) places() error {
	for _, place := range sorted(b.site.Places) {
		at, hall := b.site.Stand(place), b.site.Places[place].In
		if at == nil {
			continue
		}
		if !holds(b.file.Halls, hall) {
			return broken("halls", "%s stands in %s, and the plant has no such hall", place, hall)
		}
		b.stand.Racks[place] = plantfile.StandRack{At: hall + "/" + at.Row + "/" + strconv.Itoa(at.Number),
			Slots: map[string]plantfile.StandSlot{}}
	}
	return nil
}

// enclosures puts each enclosure in its slot, or else by itself, in the hall that it is in if it is in one.
func (b *builder) enclosures() error {
	for _, name := range sorted(b.site.Enclosures) {
		e := b.site.Enclosures[name]
		if e.In != "" {
			continue // it breathes and draws within the other, which tells it
		}
		fed := plantfile.StandSlot{Feeds: e.From}
		place := e.At.Place
		if rack, is := b.stand.Racks[place]; is && b.site.Spot(e.At) != nil {
			if _, taken := rack.Slots[e.At.Slot]; taken {
				return broken("enclosures."+name, "another is at %s", e.At)
			}
			rack.Slots[e.At.Slot], b.units[name] = fed, place+"/"+e.At.Slot
			continue
		}
		if err := b.hasSpot(name); err != nil {
			return err
		}
		d := plantfile.StandDevice{Platform: b.site.Kinds[e.Kind].Platform, StandSlot: fed}
		if b.site.Stand(place) != nil {
			d.In = b.site.Places[place].In
		} else if holds(b.file.Halls, place) {
			d.In = place
		}
		b.stand.Devices[name], b.units[name] = d, name
	}
	return nil
}

// hasSpot refuses an enclosure in a place that is somewhere in a hall with a layout, and at none of its spots: no room would
// get its heat, though the site says which has it.
func (b *builder) hasSpot(enclosure string) error {
	place := b.site.Enclosures[enclosure].At.Place
	if b.site.Stand(place) != nil {
		return nil
	}
	for in := b.site.Places[place].In; in != ""; in = b.site.Places[in].In {
		if b.site.Halls[in] != nil {
			return broken("enclosures."+enclosure, "it is in %s, which is in %s and has no `at` there, so no room would get "+
				"its heat", place, in)
		}
	}
	return nil
}

// coolant says which units send each loop round and what it cools. A manifold and a door go by their rack.
func (b *builder) coolant() error {
	feeds := map[string]bool{} // enclosures that send the coolant of a loop round
	for _, name := range sorted(b.site.Loops) {
		for _, served := range b.site.Loops[name].Serves {
			b.serves[served] = append(b.serves[served], name)
		}
		for _, from := range b.site.Loops[name].From {
			feeds[from] = true
		}
	}
	for _, name := range sorted(b.site.Loops) {
		of := b.site.Loops[name]
		l, is := b.file.Loops[name]
		if !is {
			// What feeds other loops hangs on no loop in updraft, which has the water of their exchangers as a number.
			if slices.ContainsFunc(of.Serves, func(e string) bool { return !feeds[e] }) || len(of.Doors) > 0 {
				return broken("loops", "the site has %s, which serves more than what feeds other loops, and the plant has it not",
					name)
			}
			continue
		}
		kind := b.file.Kinds.Loops[l.Kind]
		var to plantfile.StandLoop
		p := pumped{pumps: kind.Pumps, running: l.Running, units: of.From, fixed: l.Loop == "" && kind.Chillers == nil}
		for _, from := range of.From {
			p.behind = append(p.behind, b.serves[from]...)
			if unit := b.units[from]; unit != "" {
				to.From = append(to.From, unit)
			}
		}
		b.loops[name] = p
		for _, m := range of.Manifolds {
			if holds(b.stand.Racks, m.Place) {
				to.Serves = append(to.Serves, m.String())
			}
		}
		for _, e := range of.Serves {
			atManifold := slices.Contains(of.Left.Serves, e) && holds(b.stand.Racks, b.site.Enclosures[e].At.Place)
			if unit := b.units[e]; unit != "" && !atManifold {
				to.Serves = append(to.Serves, unit)
			}
		}
		for _, place := range of.Doors {
			if holds(b.stand.Racks, place) {
				to.Serves = append(to.Serves, place+"/door")
			}
		}
		b.stand.Loops[name] = to
	}
	return nil
}

// loads has the platforms that tell no draw tell it by the `load` of their kinds.
func (b *builder) loads(p *plantfile.Plant) {
	for _, name := range sorted(b.units) {
		k := b.site.Kinds[b.site.Enclosures[name].Kind]
		is := p.Platforms[k.Platform]
		if k.Load == "" || is == nil || is.Silent || b.marked[k.Platform] || is.Tells[physics.Draw] != "" {
			continue
		}
		if _, err := device.EdgeOf(is); err == nil {
			continue
		}
		told := *is
		told.Tells = maps.Clone(is.Tells)
		if told.Tells == nil {
			told.Tells = map[string]string{}
		}
		told.Tells[physics.Draw] = loadSignal
		p.Platforms[k.Platform], b.marked[k.Platform] = &told, true
	}
}

// machine sorts an enclosure into those that say what they do and those that updraft works out.
func (b *builder) machine(name string, p *plantfile.Plant) error {
	e, unit := b.site.Enclosures[name], p.Units[b.units[name]]
	var d updraft.Device
	if unit.Rack != "" {
		d = b.of.Racks[unit.Rack].Devices[unit.Slot]
	} else {
		d = b.of.Devices[b.units[name]]
	}
	if !b.of.Kinds.Devices[d.Kind].Outside {
		b.inside = append(b.inside, name)
		return nil
	}
	k := b.site.Kinds[e.Kind]
	m := machine{enclosure: name, device: b.device(name), cords: d.Feeds, is: p.Physics(unit), cap: k.Cap, load: k.Load,
		flows: map[string]bool{}}
	if b.marked[k.Platform] && k.Load == "" {
		return fmt.Errorf("enclosures.%s: %w", name, refused(errors.New("physics: none of its signals tells its draw")))
	}
	edge, err := device.EdgeOf(m.is)
	if err != nil {
		return fmt.Errorf("enclosures.%s: %w", name, refused(err))
	}
	on, none := make([]int, len(m.is.Feeds)), make([]int, len(m.is.Feeds))
	for i, f := range m.is.Feeds {
		on[i], none[i] = -1, -1
		if e.By != nil {
			on[i] = slices.Index(m.cords, e.By[f.Name])
		}
	}
	m.edge, m.all = edge.Cords(on), edge.Cords(none)
	m.flows[m.is.Air.Flow] = true
	for _, c := range m.is.Coolant {
		m.flows[c.Flow] = true
	}
	b.machines = append(b.machines, m)
	return nil
}

// caps finds the machines that a program of the plant caps, and refuses one that has nothing to take a cap with.
func (b *builder) caps() error {
	if len(b.of.Capping) == 0 {
		return nil
	}
	s, _, err := b.model.Step(b.model.Start(startsAt), nil, brief) // before its first step no program has a place for anybody
	if err != nil {
		return fmt.Errorf("%w: %w", ErrPlant, err)
	}
	for i := range s.Capping {
		clear(s.Capping[i].Loop.Caps) // each that has a place there is capped, and then shows it
	}
	for i := range b.machines {
		m := &b.machines[i]
		if m.capped = !math.IsInf(b.model.Cap(s, b.devices[m.enclosure]), 1); m.capped && m.cap == nil {
			return broken("capping", "%s is capped, and its platform %s has nothing that takes it: one input signal that is the "+
				"cap of parts which all tell their power. Leave it out by the `of` of the program", m.enclosure,
				b.site.Kinds[b.site.Enclosures[m.enclosure].Kind].Platform)
		}
	}
	return nil
}

// key is what a signal is read at.
func (m *machine) key(signal string) string {
	if signal == loadSignal {
		return m.load
	}
	return statekey.Quantity(signal).String()
}

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
