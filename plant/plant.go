// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/roost/platform/physics"
	"github.com/sineferro/updraft/edge"
	updraft "github.com/sineferro/updraft/plant"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/reconcile"
)

const (
	// stepTime is how much site time a step takes, unless the site runs so fast that its nodes are not read that often.
	stepTime = time.Second
	// lateSteps is how many of these pass before a step is late, and mostSteps how many one makes up for. The rest is left out.
	lateSteps, mostSteps = 3, 60

	startsAt = 22 // C, of a plant that comes to no rest

	perMinute = 60   // m3/min in one m3/s
	litres    = 6e4  // l/min in one m3/s
	mostWatts = 1e9  // of a machine
	mostFlow  = 6e4  // l/min at 1 kPa, the 1 m3/s above which updraft takes no step
	brief     = 1e-6 // s, the shortest step of updraft
)

// Time is the site's.
type Time interface {
	Now() time.Time
	Scale() float64
	// UntilBy waits for an instant that goes by the scale, whatever that becomes meanwhile.
	UntilBy(ctx context.Context, at func(scale float64) time.Time) error
}

// Keeper is what the plant asks of the site and tells it. Edge, Give and ActIf wait for no node, and Edge and Give may be called
// under a lock that Save and Become take.
type Keeper interface {
	Edge() reconcile.Edge
	Give(inputs map[string][]reconcile.Input, powerless facts.Powerless)
	ActIf(turn uint64, acts ...facts.Act) error
	// Store has the site kept as it is, with its plant, though none of its facts has changed. It may take as long as a disk does,
	// and calls Keep.
	Store()
}

// Config is what a Plant is of.
type Config struct {
	Plan   *Plan
	Keeper Keeper
	Time   Time
	Log    *events.Log
	Logger *slog.Logger
	Kept   json.RawMessage // what Keep gave in the run that this one goes on from, nil for none
}

// Plant steps the plant of a site by the site's time. It is safe for concurrent use.
type Plant struct {
	Config

	has names

	mu    sync.Mutex
	is    state
	out   updraft.Output // of the last step
	at    time.Time      // site time of the last step
	paced time.Duration  // how much site time a step was to take as of the last one
	late  bool
	wrong error              // of the last step, which left the plant as it was
	again context.CancelFunc // has Run look at the time anew
}

// state is what a snapshot has.
type state struct {
	Plant updraft.State `json:"plant"`
	Seen  seen          `json:"seen"`
}

// seen is what the plant went by last of what somebody does to the site.
type seen struct {
	Feeds map[string]int  `json:"feeds"` // how often somebody switched each
	Loops map[string]int  `json:"loops"` // the same
	Buses map[string]bool `json:"buses"` // which are up
	AC    map[string]bool `json:"ac"`    // by enclosure that updraft works out
	// The pumps that stand by what the site has, as `trays/1`: their loop is lost or isolated, or their unit has no AC.
	Pumps map[string]bool `json:"pumps"`
	// By loop whose water does not come, the l/min that came before.
	Dry map[string]float64 `json:"dry"`
}

// whole says whether a file had all of it.
func (s seen) whole() bool {
	return s.Feeds != nil && s.Loops != nil && s.Buses != nil && s.AC != nil && s.Pumps != nil && s.Dry != nil
}

func (s seen) clone() seen {
	return seen{maps.Clone(s.Feeds), maps.Clone(s.Loops), maps.Clone(s.Buses), maps.Clone(s.AC), maps.Clone(s.Pumps),
		maps.Clone(s.Dry)}
}

// Why an act on the plant came to nothing.
var (
	ErrNoPlant = errors.New("plant: the site has none")
	ErrAct     = errors.New("plant: it cannot be done")
	ErrOutside = errors.New("plant: the enclosure's own node says what it does")
	// The site has these, and the plant follows it.
	ErrBus       = errors.New("plant: the site says whether a bus is up")
	ErrEnclosure = errors.New("plant: the site says whether an enclosure has power")
)

var errState = errors.New("plant: the state lacks what the site was")

// New is the plant of a site that goes on from what was kept, or else begins at rest. Then none of the machines is there yet that
// have nodes to say what they do.
func New(c Config) (*Plant, error) {
	p := &Plant{Config: c, at: c.Time.Now(), again: func() {}}
	s, out, _, err := c.Plan.begins()
	if err != nil {
		return nil, err
	}
	p.is, p.out = state{Plant: s, Seen: seen{Feeds: map[string]int{}, Loops: map[string]int{}, Buses: map[string]bool{},
		AC: map[string]bool{}, Pumps: map[string]bool{}, Dry: map[string]float64{}}}, out
	for name := range c.Plan.site.Buses {
		p.is.Seen.Buses[name] = true
	}
	for _, name := range c.Plan.inside {
		p.is.Seen.AC[name] = true
	}
	st, err := c.Plan.model.Status(s, out)
	if err != nil {
		return nil, err
	}
	p.has = c.Plan.names(st)
	now := c.Keeper.Edge()
	if c.Kept != nil {
		if err := p.goOn(c.Kept, now.Words); err != nil {
			return nil, err
		}
		return p, nil
	}
	for name, f := range now.Facts.Feeds {
		if !f.On && !now.Words.Feeds[name].ByPlant {
			p.is.Seen.Feeds[name] = -1 // a count that no feed has, so that the first step takes in that somebody switched it off
		}
	}
	return p, nil
}

// begins is the plant with no node there that says what its machine does. It rests, unless it comes to no rest.
func (p *Plan) begins() (s updraft.State, out updraft.Output, rests bool, err error) {
	s, out, err = p.model.Rest(p.model.Start(startsAt), nil)
	if rests = !errors.Is(err, updraft.ErrNoRest); !rests {
		s = p.model.Start(startsAt)
		_, out, err = p.model.Step(s, nil, brief)
	}
	return s, out, rests, err
}

// Begins is what the plant says as a site starts, before any node has said what its machine does, and whether that is at rest.
func (p *Plan) Begins() (is updraft.Status, rests bool, err error) {
	s, out, rests, err := p.begins()
	if err != nil {
		return updraft.Status{}, false, err
	}
	is, err = p.model.Status(s, out)
	return is, rests, err
}

// live is which feeds and buses of the site have power in the plant.
func (p *Plant) live(s updraft.State) map[string]bool {
	is, of := p.Plan.model.Live(s), map[string]bool{}
	for i, name := range p.Plan.model.Feeds() {
		of[name] = is[i]
	}
	return of
}

// pumping says which loops have a pump that runs.
func (p *Plant) pumping(s updraft.State) map[string]bool {
	run, of := p.Plan.model.Pumps(s), map[string]bool{}
	for i, name := range p.Plan.model.Loops() {
		of[name] = run[i] > 0
	}
	return of
}

// Run steps the plant from the site's time of now on, until ctx ends.
func (p *Plant) Run(ctx context.Context) {
	p.mu.Lock()
	p.at = p.Time.Now()
	p.mu.Unlock()
	for ctx.Err() == nil {
		p.mu.Lock()
		until, cancel := context.WithCancel(ctx)
		p.again = cancel
		last := p.at
		p.mu.Unlock()
		err := p.Time.UntilBy(until, func(scale float64) time.Time { return last.Add(every(scale)) })
		cancel()
		if err == nil {
			p.step()
		}
	}
}

// every is how much site time a step takes at a scale.
func every(scale float64) time.Duration {
	return max(stepTime, time.Duration(scale*float64(reconcile.DefaultPace.Every)))
}

// step has the plant go on until now, and tells the machines and the site what came of it.
func (p *Plant) step() {
	p.mu.Lock()
	// By the scale that it began with, if that was higher.
	now, pace := p.Time.Now(), every(p.Time.Scale())
	longest := max(pace, p.paced)
	passed := now.Sub(p.at)
	if passed <= 0 {
		p.mu.Unlock()
		return
	}
	// After the look at the time: that stands from Become until the site is restored, so this has the facts that go with p.is.
	edge := p.Keeper.Edge()
	p.lateBy(now, passed, passed >= lateSteps*longest)
	p.at, p.paced = now, pace
	is, out, err := p.after(edge, min(passed, mostSteps*longest))
	if err != nil {
		if p.wrong == nil {
			p.Logger.Error("the plant stands still", "error", err)
			p.Log.Append(events.Event{At: now, Kind: events.PlantStands, Error: err.Error()})
		}
		p.wrong = err
		p.mu.Unlock()
		return
	}
	p.wrong = nil
	p.is, p.out = is, out
	p.tell(now, out.Events)
	// Under p.mu, so that none comes of a plant that Become has replaced.
	p.Keeper.Give(p.inputs(is.Plant, edge.Read), p.powerless(is.Plant, edge.Facts))
	acts := p.leads(edge.Facts)
	p.mu.Unlock()
	if len(acts) > 0 {
		// The next step has all that did not come of it, and that is still so. A node that does not take it is the keeper's to
		// tell of.
		if p.Keeper.ActIf(edge.Turn, acts...) == nil {
			return // that has the site kept
		}
	}
	if len(out.Events) > 0 {
		p.Keeper.Store()
	}
}

// lateBy tells once that steps come late, and once that they do no more. It requires p.mu.
func (p *Plant) lateBy(now time.Time, by time.Duration, late bool) {
	if late != p.late {
		e := events.Event{At: now, Kind: events.PlantLate, Value: "off"}
		if late {
			e.Value = events.Measured(by).String()
		}
		p.Log.Append(e)
	}
	p.late = late
}

// after is the plant some time later, by what the nodes and the site say now. It requires p.mu.
func (p *Plant) after(e reconcile.Edge, passed time.Duration) (is state, out updraft.Output, err error) {
	m := p.Plan.model
	is = state{Seen: p.is.Seen.clone()}
	if is.Plant, err = m.Act(p.is.Plant, p.follows(is.Seen, e)...); err != nil {
		return is, out, err
	}
	is.Plant, out, err = m.Step(is.Plant, p.told(is.Plant, e.Read), passed.Seconds())
	return is, out, err
}

// follows is what the plant is to do for what somebody did to the site since was, which it brings up to date. It requires p.mu.
func (p *Plant) follows(was seen, e reconcile.Edge) []updraft.Act {
	f, words := e.Facts, e.Words
	var acts []updraft.Act
	do := func(verb updraft.Verb, of string) { acts = append(acts, updraft.Act{Do: verb, Of: of}) }
	power := func(name string, on bool) {
		if !on {
			do(updraft.FeedOff, name)
			return
		}
		do(updraft.FeedOn, name)
		if p.is.Plant.Feeds.Breakers[slices.Index(p.Plan.model.Feeds(), name)].Open {
			do(updraft.BreakerClose, name)
		}
	}
	for _, name := range sorted(f.Feeds) {
		// How often, and not what it is: one that is dark already may be switched off too.
		if w := words.Feeds[name]; w.Asked != was.Feeds[name] {
			was.Feeds[name] = w.Asked
			power(name, f.Feeds[name].On || w.ByPlant)
		}
	}
	for _, name := range sorted(f.Buses) {
		if up := f.Buses[name].Up; up != was.Buses[name] {
			was.Buses[name] = up
			power(name, up)
		}
	}
	loops := p.Plan.model.Loops()
	for _, name := range sorted(p.Plan.loops) {
		l, is, w := p.Plan.loops[name], p.is.Plant.Loops[slices.Index(loops, name)], words.Loops[name]
		stopped := f.Loops[name].State != facts.LoopOK && !w.ByPlant
		again := w.Asked != was.Loops[name] && !stopped
		was.Loops[name] = w.Asked
		if again && is.Running == 0 {
			acts = append(acts, updraft.Act{Do: updraft.PumpsRun, Of: name, To: new(float64(l.running))})
		}
		for i := range l.pumps {
			pump, stands := fmt.Sprintf("%s/%d", name, i+1), stopped || !l.has(i, f)
			if stands && !was.Pumps[pump] {
				do(updraft.PumpOff, pump)
			} else if !stands && (was.Pumps[pump] || again) {
				do(updraft.PumpOn, pump)
			}
			was.Pumps[pump] = stands
		}
		dry := l.fixed && slices.ContainsFunc(l.behind, func(b string) bool { return f.Loops[b].State != facts.LoopOK })
		if before, had := was.Dry[name]; dry && !had {
			was.Dry[name] = is.Water.Flow
			acts = append(acts, updraft.Act{Do: updraft.WaterFlow, Of: name, To: new(0.)})
		} else if !dry && had {
			delete(was.Dry, name)
			acts = append(acts, updraft.Act{Do: updraft.WaterFlow, Of: name, To: &before})
		}
	}
	for _, name := range p.Plan.inside {
		if ac := f.Enclosures[name].AC; ac != was.AC[name] {
			was.AC[name] = ac
			verb := updraft.DeviceOff
			if ac {
				verb = updraft.DeviceOn
			}
			do(verb, p.Plan.device(name))
		}
	}
	return acts
}

// gives has a feed give power, if there is any before it.
func (p *Plant) gives(feed string) []updraft.Act {
	acts := []updraft.Act{{Do: updraft.FeedOn, Of: feed}}
	if p.Plan.guarded[feed] {
		acts = append(acts, updraft.Act{Do: updraft.BreakerClose, Of: feed})
	}
	return acts
}

// leads is the acts by which the site takes over what the plant did, of facts that the plant went by. It requires p.mu.
func (p *Plant) leads(f facts.State) (acts []facts.Act) {
	live, pumping := p.live(p.is.Plant), p.pumping(p.is.Plant)
	for _, name := range sorted(f.Feeds) {
		if on := live[name]; on != f.Feeds[name].On {
			acts = append(acts, facts.Act{Feed: &facts.FeedAct{Feed: name, On: on}, Plant: true})
		}
	}
	for _, name := range sorted(p.Plan.loops) {
		if on := pumping[name]; on != (f.Loops[name].State == facts.LoopOK) {
			state := facts.LoopLost
			if on {
				state = facts.LoopOK
			}
			acts = append(acts, facts.Act{Loop: &facts.LoopAct{Loop: name, State: state}, Plant: true})
		}
	}
	return acts
}

// powerless says of what somebody switches on whether that is in vain, so that the site need not try it on the machines. It is of
// the plant after one step, and needs no lock.
func (p *Plant) powerless(s updraft.State, f facts.State) facts.Powerless {
	after := func(acts []updraft.Act) updraft.State {
		next, err := p.Plan.model.Act(s, acts...)
		if err != nil {
			return s // it has none of these, and so is as it is
		}
		return next
	}
	return func(a facts.Act) bool {
		if a.Feed != nil {
			return !p.live(after(p.gives(a.Feed.Feed)))[a.Feed.Feed]
		}
		name := a.Loop.Loop
		l, is := p.Plan.loops[name]
		if !is {
			return false
		}
		acts := []updraft.Act{{Do: updraft.PumpsRun, Of: name, To: new(float64(l.running))}}
		for i := range l.pumps {
			if l.has(i, f) {
				acts = append(acts, updraft.Act{Do: updraft.PumpOn, Of: fmt.Sprintf("%s/%d", name, i+1)})
			}
		}
		return !p.pumping(after(acts))[name]
	}
}

// told is what the machines say that they do. One whose node does not answer, or gives what is no number, goes on as it was told
// last, but for one that has no power: that needs no node to say.
func (p *Plant) told(s updraft.State, read map[string]facts.Reading) updraft.Told {
	all, live := updraft.Told{}, p.live(s)
	for _, m := range p.Plan.machines {
		says, answers := read[m.enclosure]
		if !answers && m.powered(live) > 0 {
			continue
		}
		if out, is := m.out(says, live, *s.Devices[p.Plan.devices[m.enclosure]].Told); is {
			all[m.device] = out
		}
	}
	return all
}

// out is what crosses the edge of a machine, within what a model can bear, by what its node answers. What has no value there is
// not drawn or given off, as of a machine that is off. Only its coolant paths let pass what they did: a cold plate stays open.
func (m *machine) out(read facts.Reading, live map[string]bool, was edge.Out) (out edge.Out, is bool) {
	is = true
	getOr := func(key string, without, least, most float64) float64 {
		text, says := read[key]
		if !says {
			return without
		}
		x, err := strconv.ParseFloat(text, 64)
		if err != nil || x != x {
			is = false
		}
		return min(max(x, least), most)
	}
	get := func(key string, least, most float64) float64 { return getOr(key, 0, least, most) }
	out = edge.Out{Feeds: make([]float64, len(m.sources)), Coolant: make([]edge.Branch, len(m.is.Coolant))}
	powered := m.powered(live)
	for _, d := range m.draw() {
		watts := get(d.key, 0, mostWatts)
		if i := slices.Index(m.sources, d.source); i >= 0 {
			out.Feeds[i] += watts
			continue
		}
		for i, source := range m.sources {
			if live[source] {
				out.Feeds[i] += watts / float64(powered)
			}
		}
	}
	out.Exhaust = get(quantity(m.is.Tells[physics.Exhaust]), -mostWatts, mostWatts)
	if signal := m.is.Tells[physics.Shed]; signal != "" {
		out.Shed = get(quantity(signal), -mostWatts, mostWatts)
	}
	if signal := m.is.Tells[physics.Speed]; signal != "" {
		out.Speed = get(quantity(signal), 0, 1)
	} else if powered > 0 {
		out.Speed = 1
	}
	for i, c := range m.is.Coolant {
		out.Coolant[i] = edge.Branch{Heat: get(quantity(c.Tells[physics.Heat]), -mostWatts, mostWatts),
			Passes: getOr(quantity(c.Tells[physics.Passes]), was.Coolant[i].Passes*litres, 0, mostFlow) / litres}
	}
	return out, is
}

// powered is how many of the cords of a machine have power.
func (m *machine) powered(live map[string]bool) (n int) {
	for _, source := range m.sources {
		if live[source] {
			n++
		}
	}
	return n
}

// How far an input may be from what the plant has before its node is told again. A model follows such a step in the inlet, and a
// site at rest is to come to rest. Both are invented.
const (
	nearC    = 0.2
	nearFlow = 0.01
)

// inputs is what comes to each machine in the next step, by what it was read to say.
func (p *Plant) inputs(s updraft.State, read map[string]facts.Reading) map[string][]reconcile.Input {
	all := make(map[string][]reconcile.Input, len(p.Plan.machines))
	for _, m := range p.Plan.machines {
		in := p.Plan.model.Next(s, p.Plan.devices[m.enclosure])
		var to []reconcile.Input
		temperature := func(signal string, c float64) {
			if signal != "" {
				to = append(to, reconcile.Input{Signal: signal, Value: c, Near: nearC})
			}
		}
		flow := func(signal string, of edge.Stream, unit float64) {
			if signal != "" && of.Told {
				to = append(to, reconcile.Input{Signal: signal, Value: of.Flow * unit, Part: nearFlow})
			}
		}
		temperature(m.is.Air.Inlet, in.Air.Temperature)
		temperature(m.is.Air.Sensor, in.Air.Sensor)
		flow(m.is.Air.Flow, in.Air.Stream, perMinute)
		for i, c := range m.is.Coolant {
			temperature(c.Inlet, in.Coolant[i].Temperature)
			flow(c.Flow, in.Coolant[i].Stream, litres)
		}
		if m.capped {
			if cap, is := m.holds(read[m.enclosure], p.Plan.model.Cap(s, p.Plan.devices[m.enclosure])); is {
				to = append(to, cap)
			}
		}
		all[m.enclosure] = to
	}
	return all
}

// holds is what each part under the cap of a machine may draw, for all of it to draw no more than so many watts: what the rest of
// it leaves, in equal parts, as they share one cap. What has no value draws nothing and gets no share, as one without power.
// There is none to tell while no part has one, or for a text that is no number.
func (m *machine) holds(read facts.Reading, watts float64) (in reconcile.Input, is bool) {
	in = reconcile.Input{Signal: m.cap.Signal, None: math.IsInf(watts, 1)}
	if in.None {
		return in, true
	}
	is = true
	sum := func(key string) (of float64, has bool) {
		text, has := read[key]
		if !has {
			return 0, false
		}
		of, err := strconv.ParseFloat(text, 64)
		if err != nil || !(math.Abs(of) <= mostWatts) {
			is = false
		}
		return of, true
	}
	var all, parts, draw float64
	for _, d := range m.draw() {
		of, _ := sum(d.key)
		all += of
	}
	for _, key := range m.cap.Parts {
		if of, has := sum(key); has {
			parts++
			draw += of
		}
	}
	rest := max(0, all-draw) // all may lack a value itself
	in.Value = max(0, math.Floor((watts-rest)/parts))
	return in, is && parts > 0
}

// tell has the log know what happened, at its own instant. It requires p.mu.
func (p *Plant) tell(now time.Time, all []updraft.Event) {
	ends := p.Plan.model.Seconds(p.is.Plant)
	for _, e := range all {
		of := events.Event{At: now.Add(-time.Duration((ends - e.At) * float64(time.Second))), Kind: events.Plant,
			Key: string(e.What), Value: e.Of}
		if enclosure, is := p.Plan.named[e.Of]; is {
			of.Enclosure, of.Value = enclosure, enclosure
		}
		p.Log.Append(of)
	}
}

// Act is something that somebody does to the plant.
type Act struct {
	Do string   `json:"do" doc:"What is done, as 'airHandler/off'."`
	Of string   `json:"of" doc:"What it is done to, as 'hall/unit-1', by the names of the plant file and of the site."`
	To *float64 `json:"to,omitempty" doc:"The number that some take."`
}

// Do does an act. What follows from it comes with the next step.
func (p *Plant) Do(a Act) error {
	acts, err := p.Plan.acts(a)
	if err != nil {
		return err
	}
	if err := p.act(a, acts); err != nil {
		return err
	}
	p.Keeper.Store()
	return nil
}

func (p *Plant) act(a Act, acts []updraft.Act) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	s, err := p.Plan.model.Act(p.is.Plant, acts...)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAct, err)
	}
	p.is.Plant = s
	e := events.Event{At: p.Time.Now(), Kind: events.PlantAct, Key: a.Do, Value: a.Of}
	if a.To != nil {
		e.Value += " " + strconv.FormatFloat(*a.To, 'g', -1, 64)
	}
	p.Log.Append(e)
	return nil
}

// acts is an act as updraft has it, one for each name that it is done to. It refuses one whose answer is not the plant's.
func (p *Plan) acts(a Act) ([]updraft.Act, error) {
	names, err := updraft.Expand(a.Of)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAct, err)
	}
	acts := make([]updraft.Act, len(names))
	// What is done to a device is done to an enclosure. Any other verb names what the plant file has, though an enclosure may be
	// called so too.
	device := slices.ContainsFunc(updraft.Verbs(), func(h updraft.Help) bool {
		return h.Do == updraft.Verb(a.Do) && strings.HasPrefix(h.Of, "a device")
	})
	for i, name := range names {
		acts[i] = updraft.Act{Do: updraft.Verb(a.Do), Of: name, To: a.To}
		_, bus := p.site.Buses[name]
		enclosure, rest := p.enclosure(name)
		switch of := acts[i].Do; {
		case bus && (of == updraft.FeedOff || of == updraft.FeedOn):
			return nil, fmt.Errorf("%w: %s", ErrBus, name)
		case !device, enclosure == "": // updraft says so where there is no such act or thing
		case !slices.Contains(p.inside, enclosure):
			return nil, fmt.Errorf("%w: %s", ErrOutside, enclosure)
		case of == updraft.DeviceOff || of == updraft.DeviceOn:
			return nil, fmt.Errorf("%w: %s", ErrEnclosure, enclosure)
		default:
			acts[i].Of = p.device(enclosure) + rest
		}
	}
	return acts, nil
}

// enclosure is the one that a name begins with, by its own or by that which updraft has for it, and what comes after that.
func (p *Plan) enclosure(name string) (enclosure, rest string) {
	for i := len(name); i > 0; i = strings.LastIndex(name[:i], "/") {
		if _, is := p.site.Enclosures[name[:i]]; is {
			return name[:i], name[i:]
		}
		if enclosure, is := p.named[name[:i]]; is {
			return enclosure, name[i:]
		}
	}
	return "", ""
}

// Status is what goes on in the plant, and how far that is to be trusted.
type Status struct {
	At     time.Time `json:"at" doc:"The site time that the plant is worked out up to."`
	Late   bool      `json:"late" doc:"Whether its last step came late, so that the machines were told late."`
	Stands bool      `json:"stands" doc:"Whether it stands still, as its last step could not be worked out."`
	// Plant is updraft's own, whole, with all that it marks.
	Plant    updraft.Status       `json:"plant" doc:"What goes on in it, in the form that updraft gives it."`
	From     map[updraft.From]int `json:"from" doc:"How many of its numbers come from where."`
	Invented []updraft.Filled     `json:"invented,omitempty" doc:"The numbers that were left out, and so are invented."`
}

// Status is the plant's now.
func (p *Plant) Status() Status {
	p.mu.Lock()
	s, out := p.is.Plant, p.out
	st := Status{At: p.at, Late: p.late, Stands: p.wrong != nil}
	p.mu.Unlock()
	var err error
	if st.Plant, err = p.Plan.model.Status(s, out); err != nil {
		panic(err) // s and out are always of one step of this model, or of its rest
	}
	of := make(map[string]*updraft.DeviceStatus, len(st.Plant.Devices))
	for name, d := range st.Plant.Devices {
		of[cmp.Or(p.Plan.named[name], name)] = d
	}
	st.Plant.Devices = of
	st.From, st.Invented = p.Plan.Sources()
	return st
}

// Doubts is why what the machines are told may not be what the plant would have, in fixed words.
func (p *Plant) Doubts() (why []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.late {
		why = append(why, events.PlantLate)
	}
	if p.wrong != nil {
		why = append(why, events.PlantStands)
	}
	return why
}

// Sources is how many numbers of the plant come from where, and those that were left out: updraft's, and the depth of the aisles.
func (p *Plan) Sources() (from map[updraft.From]int, invented []updraft.Filled) {
	invented = append(p.model.Filled(), p.open...)
	slices.SortFunc(invented, func(a, b updraft.Filled) int { return strings.Compare(a.Place, b.Place) })
	return p.model.Origins(), invented
}

// device is the name of an enclosure in the model.
func (p *Plan) device(enclosure string) string { return p.model.Devices()[p.devices[enclosure]] }

// Devices is how many machines say themselves what they do, and how many updraft works out.
func (p *Plan) Devices() (outside, inside int) { return len(p.machines), len(p.inside) }

// Idle is the kinds of devices of the plant file that no enclosure is of.
func (p *Plan) Idle() []string { return p.idle }

// Loose is the feeds of the site that the plant file leaves out, though it has others. They have power whatever happens in the
// plant.
func (p *Plan) Loose() []string { return p.loose }

// Paired says which circuit of each kind hangs on which loop, where a loop serves one of several.
func (p *Plan) Paired() []string { return counted(p.paired) }

// Uncooled says which loops serve enclosures that have no circuit, and so take no heat from them.
func (p *Plan) Uncooled() []string { return counted(p.uncooled) }

// counted is each text with its number.
func counted(all map[string]int) (texts []string) {
	for _, text := range sorted(all) {
		texts = append(texts, fmt.Sprintf("%s (enclosures: %d)", text, all[text]))
	}
	return texts
}

// Unmoving is the fans of its kinds that stand in no stream of air, by their places.
func (p *Plan) Unmoving() []string { return p.model.Unmoving() }

// Save is a snapshot.Plant's.
func (p *Plant) Save() json.RawMessage {
	p.mu.Lock()
	defer p.mu.Unlock()
	return marshal(p.is)
}

func marshal(is any) json.RawMessage {
	saved, err := json.Marshal(is)
	if err != nil {
		panic(err) // updraft lets no number into a state that JSON lacks
	}
	return saved
}

// Suits is a snapshot.Plant's.
func (p *Plant) Suits(saved json.RawMessage) bool {
	_, _, err := p.read(saved)
	return err == nil
}

func (p *Plant) read(saved json.RawMessage) (s state, out updraft.Output, err error) {
	if err := json.Unmarshal(saved, &s); err != nil {
		return s, out, err
	}
	if !s.Seen.whole() {
		return s, out, errState
	}
	_, out, err = p.Plan.model.Step(s.Plant, nil, brief)
	return s, out, err
}

// Become is a snapshot.Plant's. The plant goes on from the site's time of now.
func (p *Plant) Become(saved json.RawMessage) (undo func()) {
	s, out, err := p.read(saved)
	p.mu.Lock()
	defer p.mu.Unlock()
	was, had := p.is, p.out
	if err == nil {
		p.become(s, out)
	}
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.become(was, had)
	}
}

// become requires p.mu.
func (p *Plant) become(s state, out updraft.Output) {
	p.is, p.out, p.at, p.late = s, out, p.Time.Now(), false
	p.again()
}
