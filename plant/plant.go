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

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/updraft/edge"
	updraft "github.com/sineferro/updraft/plant"
	"github.com/sineferro/updraft/plant/fromroost"
	"github.com/sineferro/updraft/plantapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/internal/each"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

const (
	// stepTime is how much site time a step takes, unless the site runs so fast that its nodes are not read that often.
	stepTime = time.Second
	// lateSteps is how many of these pass before a step is late, and mostSteps how many one makes up for. The rest is left out.
	lateSteps, mostSteps = 3, 60

	startsAt = 22 // C, of a plant that comes to no rest

	mostWatts = 1e9  // of a part of a machine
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

	Beside *beside.Place // where an updraft is that works the plant out, nil for this process
	Base   clock.Clock   // the wall's, for the limits of what that is asked

	// Restoring says whether the site is to become a snapshot, from before Become until all is done. nil is for never.
	Restoring func() bool
	dial      func() (simulator, error) // nil to ask Beside
}

// Plant steps the plant of a site by the site's time. It is safe for concurrent use.
type Plant struct {
	Config

	has    updraft.Names
	inside *embedded // nil for an updraft beside the site

	turn    beside.Turn      // held by who asks the simulator for more than how it is, and with it all to mu
	now     plantapi.Stepped // what the plant is like for the machines and the site, by what was heard last
	seen    seen
	stale   bool           // somebody did something since, so that other feeds may have power
	done    []plantapi.Act // that
	vain    map[string]bool
	vainOf  string             // what vain is of
	late    map[string]awaited // by `feed NAME` and `loop NAME`
	link    link
	mu      sync.Mutex    // never held over a call to the simulator
	sim     simulator     // nil while nothing is known. Who changes it has the turn too
	at      time.Time     // site time of the last step
	paced   time.Duration // how much site time a step was to take as of the last one
	isLate  bool
	runs    bool               // since Run
	wrong   error              // of the last step, which left the plant as it was
	again   context.CancelFunc // has Run look at the time anew
	last    memory
	shown   plantapi.Plant // as of the last look at it
	unknown string         // the word for why nothing is known, "" where it is
	old     bool           // a part of an updraft beside the site is lost
	broken  error          // the simulator may be anything, and is to be told all anew
}

// memory is what the plant can be made again by.
type memory struct {
	instant  *instant       // of one in this process
	snapshot []byte         // of one beside, nil for none
	acts     []plantapi.Act // what somebody did since the snapshot, each thing once
	run      string
	seen     seen
}

// saved is a memory in a snapshot, and with Has in what is kept.
type saved struct {
	Plant  json.RawMessage `json:"plant,omitempty"`  // of a plant in the process
	Beside []byte          `json:"beside,omitempty"` // of an updraft beside the site, which alone reads it
	Acts   []plantapi.Act  `json:"acts,omitempty"`
	Run    string          `json:"run,omitempty"`
	Seen   seen            `json:"seen"`
	Has    *updraft.Names  `json:"has,omitempty"`
}

func (m memory) saved() saved {
	s := saved{Beside: m.snapshot, Acts: m.acts, Run: m.run, Seen: m.seen}
	if m.instant != nil {
		s.Plant = marshal(m.instant.is)
	}
	return s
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
	ErrAct     = errors.New("plant: it cannot be done")
	ErrOutside = errors.New("plant: the enclosure's own node says what it does")
	// The site has these, and the plant follows it.
	ErrBus       = errors.New("plant: the site says whether a bus is up")
	ErrEnclosure = errors.New("plant: the site says whether an enclosure has power")
)

// ErrAway is an updraft beside the site not being known to be there.
var ErrAway = snapshot.ErrAway

// ErrRestoring is an act while the site is to become a snapshot, which has the plant of before or of that.
var ErrRestoring = errors.New("plant: the site is to become a snapshot")

var errState = errors.New("plant: the state lacks what the site was")

// New is the plant of a site that goes on from what was kept, or else begins at rest. Then none of the machines is there yet that
// have nodes to say what they do. An updraft beside the site that is not there is no error, and is waited for a moment.
func New(ctx context.Context, c Config) (*Plant, error) {
	p := &Plant{Config: c, turn: beside.NewTurn(), at: c.Time.Now(), again: func() {}, has: c.Plan.names(),
		late: map[string]awaited{}}
	now := c.Keeper.Edge()
	p.seen = p.beginning(now)
	if c.Beside != nil {
		return p, p.outside(ctx)
	}
	s, out, _, err := c.Plan.begins()
	if err != nil {
		return nil, err
	}
	p.inside = &embedded{plan: c.Plan, instant: instant{c.Plan.model, s, out}}
	p.sim = p.inside
	if c.Kept != nil {
		if err := p.goOn(c.Kept, now.Words); err != nil {
			return nil, err
		}
	}
	p.hear(0)
	return p, nil
}

// beginning is what a plant at rest went by, for a site that is as edge has it.
func (p *Plant) beginning(now reconcile.Edge) seen {
	s := seen{Feeds: map[string]int{}, Loops: map[string]int{}, Buses: map[string]bool{}, AC: map[string]bool{},
		Pumps: map[string]bool{}, Dry: map[string]float64{}}
	for name := range p.Plan.site.Buses {
		s.Buses[name] = true
	}
	for _, name := range p.Plan.inside {
		s.AC[name] = true
	}
	for name, f := range now.Facts.Feeds {
		if !f.On && !now.Words.Feeds[name].ByPlant {
			s.Feeds[name] = -1 // a count that no feed has, so that the first step takes in that somebody switched it off
		}
	}
	return s
}

// hear has what is known be as a plant in this process is, after a step or something else. It requires the turn.
func (p *Plant) hear(number uint64) {
	i := p.inside.now()
	w := i.would()
	p.now = plantapi.Stepped{Number: number, Outside: i.outside(), Feeds: w.Feeds, Pumps: w.Pumps}
	p.recall()
}

// recall has the memory of a plant in this process be as it is. It requires the turn.
func (p *Plant) recall() {
	if p.inside == nil {
		return
	}
	i := p.inside.now()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = memory{instant: &i, seen: p.seen}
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

// Run steps the plant from the site's time of now on, until ctx ends. An updraft beside the site is held on to, and told all anew
// where it was lost. It is called once.
func (p *Plant) Run(ctx context.Context) {
	p.mu.Lock()
	p.at, p.runs = p.Time.Now(), true
	p.mu.Unlock()
	if p.Beside == nil {
		p.steps(ctx) //nolint:errcheck // it ends with ctx
		return
	}
	beside.Keep(ctx, p.Base, p.session, p.lose)
}

// steps is over once ctx ends or nothing is known of the plant any more, and says why.
func (p *Plant) steps(ctx context.Context) error {
	for ctx.Err() == nil {
		p.mu.Lock()
		until, cancel := context.WithCancel(ctx)
		p.again = cancel
		last, broken := p.at, p.broken
		p.mu.Unlock()
		if broken != nil {
			cancel()
			return broken
		}
		until, enough := p.limited(until, beating)
		err := p.Time.UntilBy(until, func(scale float64) time.Time { return last.Add(every(scale)) })
		enough()
		cancel()
		switch {
		case err == nil:
			err = p.step(ctx)
		case errors.Is(err, context.DeadlineExceeded):
			err = p.beat(ctx)
		default:
			err = nil
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Old is the doubt of a plant of which a part stands on what it last was, as that part of the updraft beside the site is lost.
const Old = "plant-old"

// hears finds out whether that is so, which no step says. It requires the turn.
func (p *Plant) hears(ctx context.Context) {
	if p.Beside == nil {
		return
	}
	ctx, cancel := p.limited(ctx, showing)
	defer cancel()
	is, err := p.sim.Status(ctx)
	if err != nil {
		return // who steps it finds that too
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.old = len(is.LostPods) > 0
}

// every is how much site time a step takes at a scale.
func every(scale float64) time.Duration {
	return max(stepTime, time.Duration(scale*float64(reconcile.DefaultPace.Every)))
}

// limited is a context for what the simulator is asked. One in this process has no limit, as it does not wait.
func (p *Plant) limited(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	if p.Beside == nil {
		return ctx, func() {}
	}
	return clock.WithTimeout(ctx, p.Base, most)
}

// progress is a step on its way.
type progress struct {
	body  plantapi.Step
	seen  seen
	at    time.Time
	paced time.Duration
}

// step has the plant go on until now, and tells the machines and the site what came of it. The error is why nothing is known of
// the plant any more.
func (p *Plant) step(ctx context.Context) error {
	if err := p.take(ctx); err != nil {
		return err
	}
	turn, acts, happened, err := p.advance(ctx)
	if err == nil {
		p.hears(ctx)
	}
	p.turn.Give()
	if err != nil {
		return err
	}
	if len(acts) > 0 {
		// The next step has all that did not come of it, and that is still so. A node that does not take it is the keeper's to
		// tell of.
		if p.Keeper.ActIf(turn, acts...) == nil {
			return nil // that has the site kept
		}
	}
	if happened {
		p.Keeper.Store()
	}
	return nil
}

// advance gives what the site is to do for what came of the step, and of which turn of its facts that is. It requires the turn.
func (p *Plant) advance(ctx context.Context) (turn uint64, acts []facts.Act, happened bool, err error) {
	ctx, cancel := p.limited(ctx, answering)
	defer cancel()
	now, pace := p.Time.Now(), every(p.Time.Scale())
	p.mu.Lock()
	// By the scale that it began with, if that was higher.
	longest := max(pace, p.paced)
	passed := now.Sub(p.at)
	p.mu.Unlock()
	if passed <= 0 {
		return 0, nil, false, nil
	}
	// After the look at the time: that stands from Become until the site is restored, so this has the facts that go with p.seen.
	edge := p.Keeper.Edge()
	p.lateBy(now, passed, passed >= lateSteps*longest)
	s := progress{seen: p.seen.clone(), at: now, paced: pace,
		body: plantapi.Step{Number: p.now.Number + 1, Seconds: min(passed, mostSteps*longest).Seconds()}}
	if err := p.after(ctx, &s, edge); reasonOf(err) == invalid {
		p.stands(now, pace, said(err))
		return 0, nil, false, nil
	} else if err != nil {
		return 0, nil, false, err
	}
	happened = len(p.now.Events) > 0
	if err := p.remember(ctx, happened || len(s.body.Acts) > 0); err != nil {
		return 0, nil, false, err
	}
	// With the turn, so that none comes of a plant that Become has replaced.
	p.Keeper.Give(p.inputs(edge.Read), p.powerless(ctx, edge.Facts, happened || len(s.body.Acts) > 0))
	return edge.Turn, p.leads(edge.Facts), happened, nil
}

// lateBy tells once that steps come late, and once that they do no more.
func (p *Plant) lateBy(now time.Time, by time.Duration, late bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if late != p.isLate {
		e := events.Event{At: now, Kind: events.PlantLate, Value: "off"}
		if late {
			e.Value = events.Measured(by).String()
		}
		p.Log.Append(e)
	}
	p.isLate = late
}

// behind says whether the last step was late, or the next one is. It requires p.mu.
func (p *Plant) behind() bool {
	return p.isLate || p.Beside != nil && p.runs && p.Time.Now().Sub(p.at) >= lateSteps*max(every(p.Time.Scale()), p.paced)
}

// stands has the plant stay as it was, as the step until now cannot be worked out.
func (p *Plant) stands(now time.Time, pace time.Duration, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.wrong == nil {
		p.Logger.Error("the plant stands still", "error", err)
		p.Log.Append(events.Event{At: now, Kind: events.PlantStands, Error: err.Error()})
	}
	p.at, p.paced, p.wrong = now, pace, err
}

// after does a step, by what the nodes and the site say now. It requires the turn.
func (p *Plant) after(ctx context.Context, s *progress, e reconcile.Edge) (err error) {
	if s.body.Acts, err = p.follows(ctx, s.seen, e); err != nil {
		return err
	}
	now := p.now
	would := plantapi.Would{Feeds: now.Feeds, Pumps: now.Pumps}
	if p.stale || len(s.body.Acts) > 0 {
		if would, err = p.sim.WhatIf(ctx, s.body.Acts...); err != nil {
			return err
		}
	}
	s.body.Told = p.told(would.Feeds, e.Read)
	p.link.pending = s
	a, err := p.sim.Step(ctx, s.body)
	if reasonOf(err) == invalid {
		p.link.pending = nil
	}
	if err == nil {
		p.took(s, a)
		p.await(s, now, would)
	}
	return err
}

// awaited is what is to come of an act that came to nothing yet.
type awaited struct {
	goes  bool // the feed or the loop
	until time.Time
}

// goings is which feeds and loops go.
func goings(feeds map[string]bool, pumps map[string]int) map[string]bool {
	all := make(map[string]bool, len(feeds)+len(pumps))
	for name, live := range feeds {
		all["feed "+name] = live
	}
	for name, n := range pumps {
		all["loop "+name] = n > 0
	}
	return all
}

// await has the site not take over that a feed or a loop is as it was before the site's own word on it, where the simulator said
// that it would be another: what comes of an act may come late. It requires the turn.
func (p *Plant) await(s *progress, was plantapi.Stepped, would plantapi.Would) {
	if p.Beside == nil || len(s.body.Acts)+len(p.late) == 0 {
		return // one in this process has done them by now
	}
	is := goings(p.now.Feeds, p.now.Pumps)
	for name, a := range p.late {
		if is[name] == a.goes || s.at.After(a.until) {
			delete(p.late, name)
		}
	}
	if len(s.body.Acts) == 0 {
		return
	}
	before, then := goings(was.Feeds, was.Pumps), goings(would.Feeds, would.Pumps)
	for name, goes := range then {
		_, of, _ := strings.Cut(name, " ")
		happened := slices.ContainsFunc(p.now.Events, func(e updraft.Event) bool { return e.Of == of })
		if is[name] != goes && is[name] == before[name] && !happened {
			p.late[name] = awaited{goes, s.at.Add(awaiting)}
		}
	}
}

// took has all be as after a step. It requires the turn.
func (p *Plant) took(s *progress, a plantapi.Stepped) {
	p.now, p.seen, p.stale, p.done = a, s.seen, false, nil
	p.link.pending, p.link.sent = nil, &s.body
	p.recall()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.at, p.paced, p.wrong = s.at, s.paced, nil
	p.tell(s.at, a.Events, a.Seconds)
}

// follows is what the plant is to do for what somebody did to the site since was, which it brings up to date. It requires the
// turn.
func (p *Plant) follows(ctx context.Context, was seen, e reconcile.Edge) (acts []plantapi.Act, err error) {
	f, words := e.Facts, e.Words
	do := func(verb updraft.Verb, of string) { acts = append(acts, plantapi.Act{Do: string(verb), Of: of}) }
	to := func(verb updraft.Verb, of string, x float64) {
		acts = append(acts, plantapi.Act{Do: string(verb), Of: of, To: &x})
	}
	is := sync.OnceValues(func() (plantapi.Plant, error) { return p.sim.Plant(ctx) }) // as few steps need it
	power := func(name string, on bool) {
		if !on {
			do(updraft.FeedOff, name)
			return
		}
		do(updraft.FeedOn, name)
		if p.Plan.guarded[name] { // which does nothing to one that is closed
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
	for _, name := range sorted(p.Plan.loops) {
		l, w := p.Plan.loops[name], words.Loops[name]
		stopped := f.Loops[name].State != facts.LoopOK && !w.ByPlant
		again := w.Asked != was.Loops[name] && !stopped
		was.Loops[name] = w.Asked
		if again {
			now, err := is()
			if err != nil {
				return nil, err
			}
			if now.Wanted[name] == 0 {
				to(updraft.PumpsRun, name, float64(l.running))
			}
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
			now, err := is()
			if err != nil {
				return nil, err
			}
			was.Dry[name] = p.water(now, name)
			to(updraft.WaterFlow, name, 0)
		} else if !dry && had {
			delete(was.Dry, name)
			to(updraft.WaterFlow, name, before)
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
	return acts, nil
}

// water is the l/min that come to a loop whose water is a number, or that somebody has said since the last step are to come.
func (p *Plant) water(now plantapi.Plant, of string) float64 {
	for _, a := range slices.Backward(p.done) {
		if a.Do == string(updraft.WaterFlow) && a.Of == of {
			return *a.To
		}
	}
	if l := now.Plant.Loops[of]; l != nil && l.Far != nil {
		return math.Round(l.Far.Flow*1e6) / 1e6 // as it went to m3/s and back
	}
	return 0
}

// gives has a feed give power, if there is any before it.
func (p *Plan) gives(feed string) []plantapi.Act {
	acts := []plantapi.Act{{Do: string(updraft.FeedOn), Of: feed}}
	if p.guarded[feed] {
		acts = append(acts, plantapi.Act{Do: string(updraft.BreakerClose), Of: feed})
	}
	return acts
}

// leads is the acts by which the site takes over what the plant did, of facts that the plant went by. It requires the
// turn.
func (p *Plant) leads(f facts.State) (acts []facts.Act) {
	waits := func(name string) bool { _, is := p.late[name]; return is }
	for _, name := range sorted(f.Feeds) {
		if on := p.now.Feeds[name]; on != f.Feeds[name].On && !waits("feed "+name) {
			acts = append(acts, facts.Act{Feed: &facts.FeedAct{Feed: name, On: on}, Plant: true})
		}
	}
	for _, name := range sorted(p.Plan.loops) {
		if on := p.now.Pumps[name] > 0; on != (f.Loops[name].State == facts.LoopOK) && !waits("loop "+name) {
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
// the plant after one step, and the site asks it under a lock. So an updraft beside the site is asked at once of all that is
// dark, if something happened or other things are dark than before. It requires the turn.
func (p *Plant) powerless(ctx context.Context, f facts.State, happened bool) facts.Powerless {
	if p.inside != nil {
		i := p.inside.now()
		return func(a facts.Act) bool {
			return p.Plan.vain(a, f, i.whatIf)
		}
	}
	dark, of := map[string]facts.Act{}, ""
	for _, name := range sorted(f.Feeds) {
		if !p.now.Feeds[name] {
			dark["feed "+name] = facts.Act{Feed: &facts.FeedAct{Feed: name, On: true}}
			of += name + "\n"
		}
	}
	for _, name := range sorted(p.Plan.loops) {
		if p.now.Pumps[name] == 0 {
			a := facts.Act{Loop: &facts.LoopAct{Loop: name, State: facts.LoopOK}}
			dark["loop "+name] = a
			of += fmt.Sprintln(p.Plan.starts(a, f))
		}
	}
	if happened || p.vain == nil || of != p.vainOf {
		p.vainOf = of
		p.vain = each.In(dark, atOnce, func(_ string, a facts.Act) bool {
			return p.Plan.vain(a, f, func(acts ...plantapi.Act) (plantapi.Would, error) { return p.sim.WhatIf(ctx, acts...) })
		})
	}
	vain := p.vain
	return func(a facts.Act) bool {
		if a.Feed != nil {
			return vain["feed "+a.Feed.Feed]
		}
		return vain["loop "+a.Loop.Loop]
	}
}

// starts is what has a feed or a loop go again.
func (p *Plan) starts(a facts.Act, f facts.State) []plantapi.Act {
	if a.Feed != nil {
		return p.gives(a.Feed.Feed)
	}
	name := a.Loop.Loop
	l := p.loops[name]
	acts := []plantapi.Act{{Do: string(updraft.PumpsRun), Of: name, To: new(float64(l.running))}}
	for i := range l.pumps {
		if l.has(i, f) {
			acts = append(acts, plantapi.Act{Do: string(updraft.PumpOn), Of: fmt.Sprintf("%s/%d", name, i+1)})
		}
	}
	return acts
}

// vain says whether a feed or a loop would not go though it is to.
func (p *Plan) vain(a facts.Act, f facts.State, would func(...plantapi.Act) (plantapi.Would, error)) bool {
	if a.Loop != nil {
		if _, is := p.loops[a.Loop.Loop]; !is {
			return false
		}
	}
	w, err := would(p.starts(a, f)...)
	if err != nil && reasonOf(err) == invalid {
		w, err = would() // it has none of these, and so is as it is
	}
	if err != nil {
		return false // the site tries it, and the next step has the error too
	}
	if a.Feed != nil {
		return !w.Feeds[a.Feed.Feed]
	}
	return w.Pumps[a.Loop.Loop] == 0
}

// told is what the machines say that they do. One whose node does not answer, or gives what is no number, goes on as it was told
// last, but for one that has no power: that needs no node to say.
func (p *Plant) told(live map[string]bool, read map[string]facts.Reading) map[string]plantapi.Out {
	all := map[string]plantapi.Out{}
	for _, m := range p.Plan.machines {
		says, answers := read[m.enclosure]
		if !answers && m.powered(live) > 0 {
			continue
		}
		if out, is := m.out(says, live, p.now.Told[m.device].Edge()); is {
			all[m.device] = plantapi.OutOf(out)
		}
	}
	return all
}

// out is what crosses the edge of a machine, within what a model can bear, by what its node answers. A cord that is on what
// another is on takes no share of what is split.
func (m *machine) out(read facts.Reading, live map[string]bool, was edge.Out) (out edge.Out, is bool) {
	is = true
	on := make([]bool, len(m.cords))
	for i, source := range m.cords {
		on[i] = live[source] && slices.Index(m.cords, source) == i
	}
	out = m.edge.Out(m.reader(read, &is, math.Inf(1)), on, was)
	return out, is
}

// reader gives the numbers of what a node answers. A text that is no number, or one further from 0 than most, clears is.
func (m *machine) reader(read facts.Reading, is *bool, most float64) func(signal string) (float64, bool) {
	return func(signal string) (float64, bool) {
		text, says := read[m.key(signal)]
		if !says {
			return 0, false
		}
		x, err := strconv.ParseFloat(text, 64)
		if err != nil || !(math.Abs(x) <= most) {
			*is = false
		}
		if x != x {
			return 0, false
		}
		return x, true
	}
}

// powered is how many of the cords of a machine have power.
func (m *machine) powered(live map[string]bool) (n int) {
	for i, source := range m.cords {
		if live[source] && slices.Index(m.cords, source) == i {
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
func (p *Plant) inputs(read map[string]facts.Reading) map[string][]reconcile.Input {
	all := make(map[string][]reconcile.Input, len(p.Plan.machines))
	for _, m := range p.Plan.machines {
		var to []reconcile.Input
		m.edge.In(p.now.Next[m.device].Edge(), func(signal string, value float64) {
			in := reconcile.Input{Signal: signal, Value: value, Near: nearC}
			if m.flows[signal] {
				in.Near, in.Part = 0, nearFlow
			}
			to = append(to, in)
		})
		if m.capped {
			watts, is := p.now.Caps[m.device]
			if !is {
				watts = math.Inf(1)
			}
			if cap, is := m.holds(read[m.enclosure], watts); is {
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
	drawn := m.all.Out(m.reader(read, &is, mostWatts), []bool{true}, edge.Out{})
	var parts, draw float64
	for _, key := range m.cap.Parts {
		text, has := read[key]
		if !has {
			continue
		}
		of, err := strconv.ParseFloat(text, 64)
		if err != nil || !(math.Abs(of) <= mostWatts) {
			is = false
		}
		parts++
		draw += of
	}
	rest := max(0, drawn.Feeds[0]-draw) // all may lack a value itself
	in.Value = max(0, math.Floor((watts-rest)/parts))
	return in, is && parts > 0
}

// tell has the log know what happened, at its own instant, in a step that ended now and at so many seconds of the plant.
func (p *Plant) tell(now time.Time, all []updraft.Event, ends float64) {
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
	Of string   `json:"of" doc:"What it is done to, as 'hall/unit-1', by the names of the plant and of the site."`
	To *float64 `json:"to,omitempty" doc:"The number that some take."`
}

// Do does an act. What follows from it comes with the next step.
func (p *Plant) Do(ctx context.Context, a Act) error {
	acts, err := p.Plan.acts(a)
	if err != nil {
		return err
	}
	ctx, cancel := p.limited(ctx, answering)
	defer cancel()
	if err := p.turn.Take(ctx); err != nil {
		return errors.Join(ErrAway, err)
	}
	// It is carried through although the caller goes away, as a part of it may be done by then.
	whole, enough := p.limited(context.WithoutCancel(ctx), answering)
	defer enough()
	err = p.act(whole, a, acts)
	p.turn.Give()
	if err != nil {
		return err
	}
	p.Keeper.Store()
	return nil
}

// act requires the turn.
func (p *Plant) act(ctx context.Context, a Act, acts []plantapi.Act) error {
	if p.Restoring != nil && p.Restoring() { // with the turn, so that Become has all that came before
		return ErrRestoring
	}
	if p.sim == nil {
		return ErrAway
	}
	_, err := p.sim.WhatIf(ctx, acts...) // so that all are done or none
	for i, one := range acts {
		if err != nil {
			break
		}
		if _, err = p.sim.Do(ctx, one); err != nil && (i > 0 || reasonOf(err) == "") {
			p.breaks(err) // some of it may be done
		}
	}
	if reasonOf(err) == invalid {
		return fmt.Errorf("%w: %w", ErrAct, said(err))
	} else if err != nil {
		return errors.Join(ErrAway, err)
	}
	p.stale, p.done, p.link.unsaved = true, append(p.done, acts...), true
	p.recall()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.inside == nil {
		p.last.acts = lastOf(append(slices.Clone(p.last.acts), acts...))
	}
	e := events.Event{At: p.Time.Now(), Kind: events.PlantAct, Key: a.Do, Value: a.Of}
	if a.To != nil {
		e.Value += " " + strconv.FormatFloat(*a.To, 'g', -1, 64)
	}
	p.Log.Append(e)
	return nil
}

// acts is an act as updraft has it, one for each name that it is done to. It refuses one whose answer is not the plant's.
func (p *Plan) acts(a Act) ([]plantapi.Act, error) {
	names, err := updraft.Expand(a.Of)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAct, err)
	}
	acts := make([]plantapi.Act, len(names))
	// What is done to a device is done to an enclosure. Any other verb names what the plant has, though an enclosure may be
	// called so too.
	device := slices.ContainsFunc(updraft.Verbs(), func(h updraft.Help) bool {
		return h.Do == updraft.Verb(a.Do) && strings.HasPrefix(h.Of, "a device")
	})
	for i, name := range names {
		acts[i] = plantapi.Act{Do: a.Do, Of: name, To: a.To}
		_, bus := p.site.Buses[name]
		enclosure, rest := p.enclosure(name)
		switch of := updraft.Verb(a.Do); {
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
	// Unknown and Old are of an updraft beside the site.
	Unknown string         `json:"unknown,omitempty" doc:"Why nothing is heard of the updraft beside the site, as a fixed word. The plant and what the machines are told is then as it was at 'at'. Left out while it is heard."` //nolint:lll // a tag is one line
	Old     []plantapi.Old `json:"old,omitempty" doc:"What of it is as it was earlier, as a part of updraft does not answer."`
	// Plant is updraft's own, whole, with all that it marks.
	Plant    updraft.Status       `json:"plant" doc:"What goes on in it, in the form that updraft gives it."`
	From     map[updraft.From]int `json:"from" doc:"How many of its numbers come from where."`
	Invented []updraft.Filled     `json:"invented,omitempty" doc:"The numbers that were left out, and so are invented."`
}

// Status is the plant's now. Of an updraft beside the site that does not answer it is as it was last seen.
func (p *Plant) Status() Status {
	p.mu.Lock()
	sim := p.sim
	st := Status{At: p.at, Late: p.behind(), Stands: p.wrong != nil, Unknown: p.unknown}
	p.mu.Unlock()
	if sim != nil {
		ctx, cancel := p.limited(context.Background(), showing)
		defer cancel()
		p.look(ctx, sim)
	}
	p.mu.Lock()
	st.Plant, st.Old = p.shown.Plant, p.shown.Old
	p.mu.Unlock()
	st.From, st.Invented = p.Plan.Sources()
	return st
}

// look has what is shown be as the plant is.
func (p *Plant) look(ctx context.Context, sim simulator) {
	ctx, cancel := p.limited(ctx, answering)
	defer cancel()
	is, err := sim.Plant(ctx)
	if err != nil {
		return // who steps it finds that too
	}
	p.show(is)
}

func (p *Plant) show(is plantapi.Plant) {
	of := make(map[string]*updraft.DeviceStatus, len(is.Plant.Devices))
	for name, d := range is.Plant.Devices {
		of[cmp.Or(p.Plan.named[name], name)] = d
	}
	is.Plant.Devices = of
	for i, one := range is.Old {
		is.Old[i].Things = p.Plan.things(one.Things)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.shown = is
}

// things has the enclosures for devices, as `enclosure t1-tray-1`.
func (p *Plan) things(of []string) []string {
	all := slices.Clone(of)
	for i, thing := range all {
		if device, is := strings.CutPrefix(thing, "device "); is && p.named[device] != "" {
			all[i] = "enclosure " + p.named[device]
		}
	}
	return all
}

// Doubts is why what the machines are told may not be what the plant would have, in fixed words.
func (p *Plant) Doubts() (why []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.behind() {
		why = append(why, events.PlantLate)
	}
	if p.wrong != nil {
		why = append(why, events.PlantStands)
	}
	if p.unknown != "" {
		why = append(why, events.PlantUnknown)
	} else if p.old {
		why = append(why, Old)
	}
	return why
}

// Sources is how many numbers of the plant come from where, and those that were left out.
func (p *Plan) Sources() (from map[updraft.From]int, invented []updraft.Filled) {
	invented = slices.Clone(p.filled)
	slices.SortFunc(invented, func(a, b updraft.Filled) int { return strings.Compare(a.Place, b.Place) })
	return p.model.Origins(), invented
}

// device is the name of an enclosure in the model.
func (p *Plan) device(enclosure string) string { return p.listed[p.devices[enclosure]] }

// Devices is how many machines say themselves what they do, and how many updraft works out.
func (p *Plan) Devices() (outside, inside int) { return len(p.machines), len(p.inside) }

// Loose is the feeds of the site that the plant leaves out, though it has others. They have power whatever happens in the
// plant.
func (p *Plan) Loose() []string { return p.loose }

// Paired says which circuit of each kind hangs on which loop, where a loop serves one of several.
func (p *Plan) Paired() []fromroost.Counted { return p.paired }

// Uncooled says which loops serve enclosures that have no circuit, and so take no heat from them.
func (p *Plan) Uncooled() []fromroost.Counted { return p.uncooled }

// Replaced says whether the plant's file says itself what stands where, which the site's then replaces.
func (p *Plan) Replaced() bool { return p.stands }

// Unmoving is the fans of its kinds that stand in no stream of air, by their places.
func (p *Plan) Unmoving() []string { return p.model.Unmoving() }

// Save is a snapshot.Plant's.
func (p *Plant) Save(ctx context.Context) ([]byte, error) {
	if err := p.take(ctx); err != nil {
		return nil, errors.Join(ErrAway, err)
	}
	defer p.turn.Give()
	return p.save(ctx)
}

// save requires the turn.
func (p *Plant) save(ctx context.Context) ([]byte, error) {
	if p.sim == nil {
		return nil, ErrAway
	}
	if p.inside == nil {
		t, err := p.sim.Snapshot(ctx)
		if err != nil {
			return nil, away(err)
		}
		return marshal(saved{Beside: t.Snapshot, Seen: p.seen}), nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return marshal(p.last.saved()), nil
}

// away is ErrAway for what is no refusal.
func away(err error) error {
	if err != nil && reasonOf(err) == "" {
		return errors.Join(ErrAway, err)
	}
	return err
}

// Suits is a snapshot.Plant's.
func (p *Plant) Suits(ctx context.Context, state []byte) error {
	p.mu.Lock()
	sim := p.sim
	p.mu.Unlock()
	if sim == nil {
		return ErrAway
	}
	own, _, err := p.read(state)
	if err != nil {
		return err
	}
	ctx, cancel := p.limited(ctx, answering)
	defer cancel()
	return away(sim.Check(ctx, own))
}

// read gives what the simulator has of a state, if that is one of its kind.
func (p *Plant) read(state []byte) (own []byte, was seen, err error) {
	var s saved
	if err := json.Unmarshal(state, &s); err != nil {
		return nil, was, err
	}
	own = s.Beside
	if p.inside != nil {
		own = s.Plant
	}
	if own == nil || !s.Seen.whole() {
		return nil, was, errState
	}
	return own, s.Seen, nil
}

// Become is a snapshot.Plant's. The plant goes on from the site's time of now.
func (p *Plant) Become(ctx context.Context, state []byte) (undo func(context.Context), err error) {
	if err := p.take(ctx); err != nil {
		return nil, errors.Join(ErrAway, err)
	}
	defer p.turn.Give()
	was, err := p.save(ctx)
	if err != nil {
		return nil, err
	}
	if err := p.become(ctx, state); err != nil {
		if errors.Is(err, ErrAway) { // it may have become that
			p.owe(was)
		}
		return nil, err
	}
	return func(ctx context.Context) {
		if p.turn.Take(ctx) != nil {
			// Whoever has it gives up in time, and this is the next. Until then nothing of the plant goes on.
			go func() {
				p.turn.Take(context.WithoutCancel(ctx)) //nolint:errcheck // that does not end
				defer p.turn.Give()
				p.owe(was)
			}()
			return
		}
		defer p.turn.Give()
		if err := p.become(ctx, was); err != nil {
			p.Logger.Error("the plant is not as before the restore that failed", "error", err)
			p.owe(was)
		}
	}, nil
}

// owe has an updraft be told a state once it is back. It requires the turn.
func (p *Plant) owe(state []byte) {
	own, was, err := p.read(state)
	if err != nil || p.inside != nil {
		return
	}
	p.mu.Lock()
	p.last = memory{snapshot: own, seen: was}
	p.mu.Unlock()
	p.link.run = "" // as one that is there already has the plant of the restore
	p.breaks(beside.ErrRestarted)
}

// become requires the turn.
func (p *Plant) become(ctx context.Context, state []byte) error {
	own, was, err := p.read(state)
	if err != nil {
		return err
	}
	if p.sim == nil {
		return ErrAway
	}
	if err := p.sim.Restore(ctx, own); err != nil {
		if reasonOf(err) == "" {
			p.breaks(err) // it may have done it, and the plant is to be what it was
		}
		return away(err)
	}
	p.seen, p.stale, p.done, p.link.pending = was, false, nil, nil
	clear(p.late)
	if p.inside != nil {
		p.hear(0)
	} else if err := p.learn(ctx, p.sim, p.now.Number); err != nil {
		p.breaks(err)
		return away(err)
	} else {
		p.mu.Lock()
		p.last = memory{snapshot: own, seen: was, run: p.link.run}
		p.mu.Unlock()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.at, p.isLate = p.Time.Now(), false
	p.again()
	return nil
}
