// SPDX-License-Identifier: BSD-3-Clause

// Package plant has updraft work out the power and the heat of a site: what warms its halls and loops, and which breaker opens.
// It builds updraft's plant from the halls of the roost and the site's file, tells it what crosses the edge of each machine, and
// gives the machines what comes of that. All that is physics is updraft's.
package plant

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/roost/format/layoutfile"
	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/roost/platform/statekey"
	updraft "github.com/sineferro/updraft/plant"
	"github.com/sineferro/updraft/plant/plantfile"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
)

// ErrPlant is a plant file that does not fit the site that names it.
var ErrPlant = errors.New("the plant does not fit the site")

const (
	// openDepth is how deep the space beside a row is taken to be where no contained aisle is: no hall says it. Metres.
	openDepth = 1.2
	// mains feeds the enclosures that name no feed. No name of a site has an underscore.
	mains = "always_on"
)

// Plan is the plant of a site, and how the two speak of the same things.
type Plan struct {
	model    *updraft.Model
	of       updraft.Plant // what the model is of
	site     *site.Site
	machines []machine      // that say themselves what they do, by name
	inside   []string       // the enclosures that updraft works out, sorted
	devices  map[string]int // by enclosure, its place among the devices of the model
	named    map[string]string
	loops    map[string]pumped // the loops of the site that the plant has
	guarded  map[string]bool   // the feeds with a breaker
	loose    []string          // the feeds of the site that the plant file leaves out, though it has others, sorted
	idle     []string          // the kinds of devices that no enclosure is of, sorted
	open     []updraft.Filled  // the depth of each aisle that is not contained
	paired   map[string]int    // by a text that says which circuits of a kind hang on which loops, its enclosures there
	uncooled map[string]int    // by one of a loop and of a kind without circuits that it serves, such enclosures
}

// machine is an enclosure whose platform says what crosses its edge.
type machine struct {
	enclosure, device string
	sources           []string          // the feeds and buses of its cords
	by                map[string]string // the one of them that each external feed of the hardware has, nil where all are one
	is                *physics.Device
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

// Read reads the file that a site names, and holds it to the site. The site is one that was read with its roost.
func Read(s *site.Site) (*Plan, error) {
	from, err := plantfile.ReadFile(s.Plant.File)
	if err != nil {
		return nil, err
	}
	return Build(s, from)
}

type builder struct {
	*Plan
	is     updraft.Plant
	aisles map[string]map[string]updraft.Aisle // by room
	serves map[string][]string                 // by enclosure, the loops that it hangs on
	feeds  map[string]bool                     // enclosures that send the coolant of a loop round
}

// InSite is an error whose cause is in the site's file or its roost, and not in the plant file.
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

// ofTheSite is what updraft calls the racks, the enclosures and the aisles, none of which a plant file may have.
var ofTheSite = regexp.MustCompile(`^/(racks|devices|rooms/[^/]+/aisles)/`)

// Build is Read for a plant that was read. It puts the racks, the aisles, the doors and the enclosures of the site into it.
func Build(s *site.Site, from updraft.Plant) (*Plan, error) {
	b := &builder{is: from, aisles: map[string]map[string]updraft.Aisle{}, serves: map[string][]string{},
		feeds: map[string]bool{},
		Plan: &Plan{site: s, devices: map[string]int{}, named: map[string]string{}, loops: map[string]pumped{},
			guarded: map[string]bool{}, paired: map[string]int{}, uncooled: map[string]int{}}}
	for _, step := range []func() error{b.once, b.power, b.coolant, b.racks, b.enclosures} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	for name, aisles := range b.aisles {
		room := b.is.Rooms[name]
		room.Aisles = aisles
		b.is.Rooms[name] = room
	}
	var err error
	if b.model, err = updraft.New(b.is); err != nil {
		refused := fmt.Errorf("%w: %w", ErrPlant, err)
		if ofTheSite.MatchString(err.Error()) {
			return nil, InSite{refused}
		}
		return nil, refused
	}
	b.of = b.is
	pdus := b.model.PDUs()
	for _, name := range b.model.Unused() {
		if slices.Contains(pdus, name) {
			continue // no slip: what names an outlet names its PDU, and updraft refuses one that is not there
		}
		_, feed := b.site.Feeds[name]
		if _, bus := b.site.Buses[name]; !feed && !bus {
			return nil, broken("feeds."+name, "nothing hangs on it, and the site has no such feed")
		}
	}
	for i, device := range b.model.Devices() {
		b.devices[b.named[device]] = i
	}
	for i := range b.machines {
		b.machines[i].device = b.device(b.machines[i].enclosure)
	}
	return b.Plan, b.caps()
}

// caps finds the machines that a program of the plant caps, and refuses one that has nothing to take a cap with.
func (b *builder) caps() error {
	if len(b.is.Capping) == 0 {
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

// once refuses what the file says and the site does too.
func (b *builder) once() error {
	switch {
	case len(b.is.Racks) > 0:
		return broken("racks", "the site and its roost say which there are")
	case len(b.is.Devices) > 0:
		return broken("devices", "the site says which there are")
	}
	for _, name := range sorted(b.is.Rooms) {
		if len(b.is.Rooms[name].Aisles) > 0 {
			return broken("rooms."+name+".aisles", "the hall of the roost says which there are")
		}
		if b.site.Halls[name] == nil {
			return broken("rooms."+name, "the site has no hall of that name with a layout")
		}
	}
	b.is.Rooms, b.is.Feeds, b.is.Loops = maps.Clone(b.is.Rooms), clone(b.is.Feeds), clone(b.is.Loops)
	b.is.Kinds.Devices = clone(b.is.Kinds.Devices)
	b.is.Racks, b.is.Devices = map[string]updraft.Rack{}, map[string]updraft.Device{}
	return nil
}

func clone[V any](m map[string]V) map[string]V {
	if m == nil {
		return map[string]V{}
	}
	return maps.Clone(m)
}

// named is the key that each name of a section is written with, which may have a range.
func named[V any](section map[string]V, at string) (map[string]string, error) {
	by := make(map[string]string, len(section))
	for _, key := range sorted(section) {
		names, err := updraft.Expand(key)
		if err != nil {
			return nil, broken(at+key, "%v", err)
		}
		for _, name := range names {
			by[name] = key
		}
	}
	return by, nil
}

// power has each feed and each bus of the site be a feed. A bus hangs on none: what is drawn from it is drawn again by the
// enclosures that feed it.
func (b *builder) power() error {
	has, err := named(b.is.Feeds, "feeds.")
	if err != nil {
		return err
	}
	pdus, err := named(b.is.PDUs, "pdus.")
	if err != nil {
		return err
	}
	for _, name := range sorted(b.site.Enclosures) {
		for section, written := range map[string]map[string]string{"feeds": has, "pdus": pdus} {
			if key, is := written[name]; is {
				return broken(section+"."+key, "enclosures.%s of the site has that name too, and an act could not tell "+
					"the two apart", name)
			}
		}
	}
	for _, name := range slices.Concat(sorted(b.site.Feeds), sorted(b.site.Buses)) {
		if key, is := pdus[name]; is {
			return broken("pdus."+key, "the site has a feed or a bus %s. A machine hangs on one outlet of a PDU, so the site "+
				"has a feed of another name for each cord, and here that is `on` an outlet, as %s/1", name, name)
		}
	}
	for name, key := range has {
		b.guarded[name] = b.is.Feeds[key].Breaker != ""
	}
	for _, name := range sorted(b.site.Feeds) {
		if _, is := has[name]; !is {
			b.is.Feeds[name] = updraft.Feed{} // one that the file leaves out is there all the same
			if len(has) > 0 {                 // a file without any has none on purpose
				b.loose = append(b.loose, name)
			}
		}
	}
	for _, name := range sorted(b.site.Buses) {
		if _, is := has[name]; is {
			return broken("feeds."+name, "it is a bus of the site, which its enclosures feed")
		}
		b.is.Feeds[name] = updraft.Feed{}
	}
	for _, e := range b.site.Enclosures {
		if len(e.From) == 0 && e.In == "" {
			b.is.Feeds[mains] = updraft.Feed{}
		}
	}
	return nil
}

// sources is what the cords of an enclosure hang on.
func (b *builder) sources(enclosure string) []string {
	if from := b.site.Enclosures[enclosure].From; len(from) > 0 {
		return from
	}
	return []string{mains}
}

func (b *builder) coolant() error {
	for _, name := range sorted(b.site.Loops) {
		for _, served := range b.site.Loops[name].Serves {
			b.serves[served] = append(b.serves[served], name)
		}
		for _, from := range b.site.Loops[name].From {
			b.feeds[from] = true
		}
	}
	for _, name := range sorted(b.site.Loops) {
		of := b.site.Loops[name]
		l, is := b.is.Loops[name]
		if !is {
			// What feeds other loops hangs on no loop in updraft, which has the water of their exchangers as a number.
			if i := slices.IndexFunc(of.Serves, func(e string) bool { return !b.feeds[e] }); i >= 0 || len(of.Doors) > 0 {
				return broken("loops", "the site has %s, which serves more than what feeds other loops, and the plant has it not",
					name)
			}
			continue
		}
		kind := b.is.Kinds.Loops[l.Kind]
		if len(of.From) > 0 {
			if len(l.Feeds) > 0 {
				return broken("loops."+name+".feeds", "its pumps hang on what feeds %s, which the site says", of.From[0])
			}
			for i := range kind.Pumps {
				from := b.sources(pumped{units: of.From}.unit(i))
				l.Feeds = append(l.Feeds, from[i/len(of.From)%len(from)])
			}
			b.is.Loops[name] = l
		}
		p := pumped{pumps: kind.Pumps, running: kind.Pumps, units: of.From, fixed: l.Loop == "" && kind.Chillers == nil}
		if l.Running != nil {
			p.running = *l.Running
		}
		for _, from := range of.From {
			p.behind = append(p.behind, b.serves[from]...)
		}
		b.loops[name] = p
	}
	return nil
}

func (b *builder) racks() error {
	of := b.site.Plant
	layouts, doors, contained := map[string]bool{}, map[string]string{}, map[string]bool{}
	for _, name := range sorted(b.site.Loops) {
		for _, place := range b.site.Loops[name].Doors {
			doors[place] = name
		}
	}
	for _, place := range sorted(b.site.Places) {
		at, hall := b.site.Stand(place), b.site.Places[place].In
		if at == nil {
			continue
		}
		if _, is := b.is.Rooms[hall]; !is {
			return broken("rooms", "%s stands in %s, and the plant has no such room", place, hall)
		}
		if b.aisles[hall] == nil {
			b.aisles[hall] = map[string]updraft.Aisle{}
			for _, a := range b.site.Halls[hall].Aisles {
				contained[a.Name] = true
				b.aisles[hall][a.Name] = updraft.Aisle{Kind: of.Aisles[a.Name], Side: a.Contains, Contained: true,
					Volume: a.Size[0] * a.Size[1] * a.Size[2] / 1e9}
			}
		}
		layouts[at.Rack] = true
		cold, hot := layoutfile.Front, layoutfile.Rear
		if b.backwards(place) {
			cold, hot = hot, cold
		}
		r := updraft.Rack{Kind: of.Racks[at.Rack], Room: hall, Cold: b.aisle(hall, at, cold, "cold"),
			Hot: b.aisle(hall, at, hot, "hot"), Devices: map[string]updraft.Device{}}
		if b.site.Racks[place].Door != nil {
			switch {
			case of.Doors[at.Rack] == "":
				return broken("plant.doors", "%s has a cooled door, and no kind for the doors of %s is named", place, at.Rack)
			case cold == layoutfile.Rear:
				return broken("plant.doors", "%s has its door on the side that its machines breathe from", place)
			}
			r.Door, r.DoorLoop = of.Doors[at.Rack], doors[place]
		}
		b.is.Racks[place] = r
	}
	for what, names := range map[string]map[string]string{"racks": of.Racks, "doors": of.Doors} {
		for _, name := range sorted(names) {
			if !layouts[name] {
				return broken("plant."+what+"."+name, "no rack of the site is one")
			}
		}
	}
	for _, name := range sorted(of.Aisles) {
		if !contained[name] {
			return broken("plant.aisles."+name, "no hall of the site has such an aisle")
		}
	}
	return nil
}

// backwards says whether what stands in a rack breathes from its rear. A rack in updraft has one side to breathe from, and what
// breathes from the other is in the open room.
func (b *builder) backwards(place string) bool {
	front, rear := 0, 0
	for _, e := range b.site.Enclosures {
		if spot := b.site.Spot(e.At); e.In == "" && e.At.Place == place && spot != nil {
			if spot.Breathes == layoutfile.Rear {
				rear++
			} else {
				front++
			}
		}
	}
	return rear > front
}

// aisle is what is on one side of a rack: the contained aisle there, or else the open space beside its row, which it adds.
func (b *builder) aisle(hall string, at *layoutfile.Stand, side, holds string) string {
	name := at.FrontAisle
	if side == layoutfile.Rear {
		name = at.RearAisle
	}
	if name != "" {
		return name
	}
	name = at.Row + "-" + side
	a, is := b.aisles[hall][name]
	if !is {
		b.open = append(b.open, updraft.Filled{Place: "/rooms/" + hall + "/aisles/" + name + "/depth", Is: openDepth})
	}
	a.Side = holds
	along := at.Size[0]
	if at.Faces == layoutfile.East || at.Faces == layoutfile.West {
		along = at.Size[2]
	}
	a.Volume += along / 1000 * at.Size[1] / 1000 * openDepth
	b.aisles[hall][name] = a
	return name
}

func (b *builder) enclosures() error {
	for _, kind := range sorted(b.is.Kinds.Devices) {
		if !slices.ContainsFunc(sorted(b.site.Enclosures), func(e string) bool { return b.site.Enclosures[e].Kind == kind }) {
			b.idle = append(b.idle, kind)
		}
	}
	for _, name := range sorted(b.site.Enclosures) {
		e := b.site.Enclosures[name]
		if e.In != "" {
			continue // it breathes and draws within the other, which tells it
		}
		d := updraft.Device{Kind: e.Kind}
		var circuits []string
		if k := b.site.Kinds[e.Kind]; k.Physics != nil {
			if _, is := b.is.Kinds.Devices[e.Kind]; is {
				return broken("kinds.devices."+e.Kind, "the platform %s has physics of its own, which its nodes go by",
					k.Platform)
			}
			m := machine{enclosure: name, sources: b.sources(name), by: e.By, is: k.Physics, cap: k.Cap, load: k.Load}
			if err := m.tells(); err != nil {
				return fmt.Errorf("enclosures.%s: %w", name, err)
			}
			kind := m.kind()
			d.Kind, d.Feeds, circuits = fmt.Sprintf("%s_%d", e.Kind, len(m.sources)), m.sources, m.circuits()
			b.is.Kinds.Devices[d.Kind] = kind
			b.machines = append(b.machines, m)
		} else {
			kind, is := b.is.Kinds.Devices[e.Kind]
			if !is || kind.Outside {
				return broken("kinds.devices",
					"the platform of %s has no physics, so the plant needs a kind %s with parts of its own",
					name, e.Kind)
			}
			cords := 1
			for _, s := range kind.Supplies {
				cords = max(cords, s.Cord)
			}
			for i := range cords {
				from := b.sources(name)
				d.Feeds = append(d.Feeds, from[i%len(from)])
			}
			for i := range kind.Coolant {
				circuits = append(circuits, strconv.Itoa(i+1))
			}
			full := 1.0 // no node says how busy it is, so it is until an act says otherwise. The guide says so
			d.Load = &full
			if len(kind.Fans) > 0 {
				d.Speed = &full
			}
			b.inside = append(b.inside, name)
		}
		var err error
		if d.Loops, err = b.circuits(name, circuits); err != nil {
			return err
		}
		if err := b.hasSpot(name); err != nil {
			return err
		}
		b.stand(name, d)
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

// circuits is the names of those of a machine, or its number for one without.
func (m *machine) circuits() (names []string) {
	for i, c := range m.is.Coolant {
		names = append(names, cmp.Or(c.Name, strconv.Itoa(i+1)))
	}
	return names
}

// circuits is the loop that each circuit of an enclosure hangs on. Where there are several of both nothing says which is which,
// so the circuits in the order of its platform or kind go with the loops in the order of their names.
func (b *builder) circuits(enclosure string, names []string) ([]string, error) {
	n, kind := len(names), b.site.Enclosures[enclosure].Kind
	on := slices.DeleteFunc(slices.Clone(b.serves[enclosure]), func(loop string) bool { _, is := b.loops[loop]; return !is })
	switch {
	case n == 0:
		if !b.feeds[enclosure] { // what sends a loop round takes the heat of that to the loop that serves it
			for _, loop := range on {
				b.uncooled[loop+" takes no heat from the kind "+kind+", which has no circuit of coolant in the plant"]++
			}
		}
		return nil, nil
	case len(on) == n:
		if n > 1 {
			var pairs []string
			for i, name := range names {
				pairs = append(pairs, name+" on "+on[i])
			}
			b.paired["circuits of the kind "+kind+": "+strings.Join(pairs, ", ")]++
		}
		return on, nil
	case len(on) == 1:
		return slices.Repeat(on, n), nil
	}
	return nil, broken("enclosures."+enclosure, "it has %d circuits of coolant, and %d loops of the plant serve it", n, len(on))
}

// stand puts an enclosure where it is: in its rack, in the open room if it does not breathe as the rest of that does or has no
// slot there, or in none, with air that stays as it is.
func (b *builder) stand(name string, d updraft.Device) {
	place := b.site.Enclosures[name].At.Place
	rack, racked := b.is.Racks[place]
	spot := b.site.Spot(b.site.Enclosures[name].At)
	switch {
	case racked && spot != nil && (spot.Breathes == layoutfile.Rear) == b.backwards(place):
		rack.Devices[name] = d
		b.named[place+"/"+name] = name
		return
	case racked:
		d.Room = rack.Room
	default:
		if _, is := b.is.Rooms[place]; is {
			d.Room = place
		}
	}
	b.is.Devices[name] = d
	b.named[name] = name
}

// kind is what updraft is to know of a machine that somebody else works out.
func (m *machine) kind() updraft.DeviceKind {
	k := updraft.DeviceKind{Outside: true, Cords: len(m.sources), Circuits: len(m.is.Coolant)}
	if face := m.is.Air.Face; face != nil {
		k.Flow, k.Stops, k.Line, k.Misreads = face.Total.Full, face.Total.Stops, &face.Total.Line, face.Misreads
		if face.Intake != face.Total {
			k.Intake = &updraft.Intake{Flow: face.Intake.Full, Stops: face.Intake.Stops}
		}
	}
	return k
}

// tells refuses a machine that keeps from us what a hall has to know.
func (m *machine) tells() error {
	if m.draw() == nil {
		return broken("physics", "none of its signals tells its draw")
	}
	if m.is.Tells[physics.Exhaust] == "" {
		return broken("physics.tells", "none of its signals tells its exhaust")
	}
	for _, c := range m.is.Coolant {
		if c.Tells[physics.Heat] == "" || c.Tells[physics.Passes] == "" {
			return broken("physics.coolant", "a circuit does not tell its heat and what it lets pass")
		}
	}
	return nil
}

// drawn is a key that tells watts, and the feed that they come from, "" for all of the machine's that have power.
type drawn struct{ key, source string }

// draw is what tells the watts of the machine: each of its feeds, or else one key for all.
func (m *machine) draw() []drawn {
	var by []drawn
	for _, f := range m.is.Feeds {
		signal := f.Tells[physics.Draw]
		if signal == "" {
			by = nil
			break
		}
		by = append(by, drawn{quantity(signal), m.by[f.Name]})
	}
	if by == nil {
		if signal := m.is.Tells[physics.Draw]; signal != "" {
			return []drawn{{key: quantity(signal)}}
		} else if m.load != "" {
			return []drawn{{key: m.load}}
		}
	}
	return by
}

func quantity(signal string) string { return statekey.Quantity(signal).String() }

func sorted[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }
