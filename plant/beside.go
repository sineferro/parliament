// SPDX-License-Identifier: BSD-3-Clause

package plant

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	updraft "github.com/sineferro/updraft/plant"
	"github.com/sineferro/updraft/plantapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/beside"
)

// All of these are of the base clock, and of an updraft beside the site.
const (
	// What a step has, with all that is asked for it, and an act. A pod that hangs holds up an updraft for twice its
	// --pod-timeout, 5 s by default, before it counts as lost, and this is longer, so that the updraft does not too.
	answering = 15 * time.Second
	showing   = time.Second      // what it has to say how the plant is, for who asks. Else that is shown as it was last seen
	loading   = time.Minute      // what it has to take a plant
	beating   = 3 * time.Second  // after which it hears that the site is there, if no step is due
	keeping   = 30 * time.Second // between two of its snapshots by which the plant is made again, if nothing happens
	awaiting  = 30 * time.Second // of the site, in which an act comes to what the updraft said that it would
	atOnce    = 32               // what it is asked at the same time
)

// mostBeside is the devices of a plant whose snapshot an updraft beside the site can give: it has some 900 bytes for each.
const mostBeside = plantapi.MaxAnswer >> 10

// FitsBeside says whether an updraft beside the site can have the plant.
func (p *Plan) FitsBeside() error {
	if n := len(p.listed); n > mostBeside {
		return fmt.Errorf("%w: it has %d devices, and an updraft beside the site takes %d: leave updraft out of the file of "+
			"--simulators, and the plant is worked out in the process", ErrPlant, n, mostBeside)
	}
	return nil
}

// link is what was said to an updraft beside the site.
type link struct {
	first   *saved         // what the last run kept, until the first session
	run     string         // of the updraft, "" for none that has the plant
	sent    *plantapi.Step // the last one
	pending *progress      // the one whose answer did not come
	unsaved bool
	savedAt time.Time
}

// outside has the plant be that of the updraft beside the site, if it is there.
func (p *Plant) outside(ctx context.Context) error {
	if p.dial == nil {
		p.dial = func() (simulator, error) {
			at, err := p.Beside.Access()
			if err != nil {
				return nil, err
			}
			return plantapi.Dial(at.Address, at.Token, at.TLS)
		}
	}
	// What is shown until something is heard.
	is, _, err := p.Plan.Begins()
	if err != nil {
		return err
	}
	p.show(plantapi.Plant{Plant: is})
	p.last = memory{seen: p.seen}
	if p.Kept != nil {
		k, err := readKept(p.Kept)
		if err != nil {
			return err
		}
		if k.Beside == nil && k.Plant != nil {
			p.Logger.Info("the plant begins at rest, as the last run had it in its own process")
		} else {
			p.link.first = &k
			p.last = memory{snapshot: k.Beside, acts: k.Acts, run: k.Run, seen: k.Seen}
			p.last.seen.behind(p.Keeper.Edge().Words)
		}
	}
	if err := p.meet(ctx); err != nil {
		p.lose(err)
	}
	return nil
}

// session is from where the updraft has the plant, until nothing is known of it.
func (p *Plant) session(ctx context.Context) error {
	if p.sim == nil { // else New has met it
		if err := p.meet(ctx); err != nil {
			return err
		}
	}
	sim := p.sim
	defer sim.Close()
	err := p.steps(ctx)
	if ctx.Err() != nil { // so that the next run goes on from here
		ctx, cancel := p.limited(context.WithoutCancel(ctx), answering)
		defer cancel()
		if p.take(ctx) == nil {
			p.remember(ctx, true) //nolint:errcheck // it has what it had before, then
			p.turn.Give()
		}
	}
	return err
}

// Await waits until an updraft beside the site has the plant, for some time. It is for before Run.
func (p *Plant) Await(ctx context.Context) {
	if p.Beside == nil {
		return
	}
	ctx, there := p.limited(ctx, beside.Arriving)
	defer there()
	beside.Keep(ctx, p.Base, func(ctx context.Context) (err error) {
		if sim := p.sim; sim == nil {
			err = p.meet(ctx)
		} else if err = p.beat(ctx); err != nil {
			sim.Close()
		}
		if err == nil {
			there()
		}
		return err
	}, p.lose)
}

// meet has an updraft have the plant as it was last known. One that only did not answer for a while has it, and a step that it
// may have done is asked for again, which it then answers as before. Any other is told all anew.
func (p *Plant) meet(ctx context.Context) error {
	if err := p.turn.Take(ctx); err != nil {
		return err
	}
	defer p.turn.Give()
	sim, err := p.dial()
	if err != nil {
		return err
	}
	err = p.greet(ctx, sim)
	if err != nil {
		sim.Close()
		return err
	}
	p.mu.Lock()
	p.sim, p.unknown, p.broken = sim, "", nil
	p.mu.Unlock()
	return nil
}

// greet requires the turn.
func (p *Plant) greet(ctx context.Context, sim simulator) error {
	status := func() (plantapi.Status, error) {
		ctx, cancel := p.limited(ctx, answering)
		defer cancel()
		return sim.Status(ctx)
	}
	is, err := status()
	if err != nil {
		return err
	}
	if is.Mode != plantapi.Driven {
		return &plantapi.Refusal{Reason: driven.Free}
	}
	l := &p.link
	if is.Run == l.run && (is.Step == p.now.Number || l.pending != nil && is.Step == l.pending.body.Number) {
		if err := p.resume(ctx, sim); reasonOf(err) != driven.OutOfStep {
			return err
		}
	}
	limited, cancel := p.limited(ctx, loading)
	defer cancel()
	if err := p.entrust(limited, sim, is.Run); err != nil {
		return err
	}
	if is, err = status(); err != nil {
		return err
	}
	if err := p.learn(limited, sim, is.Step); err != nil {
		return err
	}
	p.stale, p.done, p.vain = false, nil, nil
	clear(p.late)
	l.run, l.first, l.pending, l.sent, l.unsaved = is.Run, nil, nil, nil, true
	return nil
}

// resume has the step done whose answer did not come, if there is one. It requires the turn.
func (p *Plant) resume(ctx context.Context, sim simulator) error {
	l := &p.link
	if l.pending == nil {
		return nil
	}
	ctx, cancel := p.limited(ctx, answering)
	defer cancel()
	a, err := sim.Step(ctx, l.pending.body)
	if err == nil {
		p.took(l.pending, a)
	} else if reasonOf(err) == invalid {
		l.pending, err = nil, nil
	}
	return err
}

// entrust gives an updraft the plant, as it was. The one that has gone on since the last run of parliament keeps what it has.
func (p *Plant) entrust(ctx context.Context, sim simulator, run string) error {
	p.mu.Lock()
	m := p.last
	p.mu.Unlock()
	if p.link.first != nil && m.run == run {
		c, err := sim.Load(ctx, plantapi.Load{Plant: p.Plan.resolved})
		if err != nil {
			return err
		}
		if c.Carried {
			return p.carried(ctx, sim, c, m.seen)
		}
	}
	if _, err := sim.Load(ctx, plantapi.Load{Plant: p.Plan.resolved, Anew: true}); err != nil {
		return err
	}
	p.seen = p.beginning(p.Keeper.Edge())
	if m.snapshot != nil {
		err := sim.Restore(ctx, m.snapshot)
		switch {
		case reasonOf(err) != "":
			p.Logger.Warn("the plant begins at rest, as updraft does not take what it was", "error", err)
		case err != nil:
			return err
		default:
			p.seen = m.seen.clone()
		}
	}
	for _, a := range m.acts {
		if _, err := sim.Do(ctx, a); reasonOf(err) != "" {
			p.Logger.Warn("what was done to the plant is not done again, as updraft refuses it", "do", a.Do, "of", a.Of)
		} else if err != nil {
			return err
		}
	}
	return nil
}

// carried takes in which things of a plant go on. Where its file has changed the site has its say of the buses and the AC
// anew, so all are up and have AC until it has had it.
func (p *Plant) carried(ctx context.Context, sim simulator, c plantapi.Loaded, was seen) error {
	if len(c.New)+len(c.Gone)+len(c.Other) == 0 {
		p.seen = was.clone()
		return nil
	}
	rest := map[string]bool{}
	for _, of := range slices.Concat(c.New, c.Other) {
		rest[strings.TrimPrefix(of, "loop ")] = true
	}
	p.seen = p.beginning(p.Keeper.Edge())
	p.seen = p.sees(was.clone(), rest)
	p.tellChanged(updraft.Carried{New: p.Plan.things(c.New), Gone: p.Plan.things(c.Gone), Other: p.Plan.things(c.Other)})
	var acts []plantapi.Act
	for _, name := range sorted(p.Plan.site.Buses) {
		acts = append(acts, plantapi.Act{Do: string(updraft.FeedOn), Of: name})
	}
	for _, name := range p.Plan.inside {
		acts = append(acts, plantapi.Act{Do: string(updraft.DeviceOn), Of: p.Plan.device(name)})
	}
	for _, a := range acts {
		if _, err := sim.Do(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// learn asks for what a step would have said. It requires the turn.
func (p *Plant) learn(ctx context.Context, sim simulator, number uint64) error {
	is, err := sim.Plant(ctx)
	if err != nil {
		return err
	}
	would, err := sim.WhatIf(ctx)
	if err != nil {
		return err
	}
	p.now = plantapi.Stepped{Number: number, Outside: is.Outside, Feeds: would.Feeds, Pumps: would.Pumps}
	p.show(is)
	return nil
}

// lose has nothing be known of the plant, and tells of it once while the reason is the same. The machines keep what they
// were told last.
func (p *Plant) lose(err error) {
	p.turn.Take(context.Background()) //nolint:errcheck // that does not end
	defer p.turn.Give()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.broken != nil {
		p.link.run = ""
	}
	if reasonOf(err) == noPlant {
		err = fmt.Errorf("%w: %w", beside.ErrRestarted, err)
	}
	why := beside.Why(err)
	is := why != p.unknown
	p.sim, p.unknown = nil, why
	if is {
		if cause := said(err); cause != err {
			err = fmt.Errorf("%w: %w", err, cause)
		}
		p.Log.Append(events.Event{At: p.Time.Now(), Kind: events.PlantUnknown, Value: why, Error: err.Error()})
		p.Logger.Warn("nothing is known of the plant, and the updraft that works it out is asked until it is", "why", why,
			"error", err)
	}
}

// breaks has the plant be told all anew, as it was last known.
func (p *Plant) breaks(err error) {
	if p.inside != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.broken = err
	p.again()
}

// take is the turn for who goes on with the plant as it is. That is not the site's while it has to be told anew.
func (p *Plant) take(ctx context.Context) error {
	if err := p.turn.Take(ctx); err != nil {
		return err
	}
	p.mu.Lock()
	broken := p.broken
	p.mu.Unlock()
	if broken != nil {
		p.turn.Give()
	}
	return broken
}

// beat has the updraft know that the site is there, and finds out whether it is there itself, while no step is due.
func (p *Plant) beat(ctx context.Context) error {
	if err := p.take(ctx); err != nil {
		return err
	}
	defer p.turn.Give()
	ctx, cancel := p.limited(ctx, answering)
	defer cancel()
	if p.link.sent != nil {
		_, err := p.sim.Step(ctx, *p.link.sent)
		if err == nil {
			p.hears(ctx)
		}
		return err
	}
	is, err := p.sim.Status(ctx)
	if err == nil && is.Run != p.link.run {
		return beside.ErrRestarted
	}
	return err
}

// remember has the memory of a plant beside the site be as it is, if that is due or has to be. It requires the turn.
func (p *Plant) remember(ctx context.Context, now bool) error {
	l := &p.link
	if p.inside != nil || p.sim == nil || !now && !l.unsaved && p.Base.Now().Sub(l.savedAt) < keeping {
		return nil
	}
	t, err := p.sim.Snapshot(ctx)
	if err != nil && reasonOf(err) == "" {
		return err
	}
	l.unsaved, l.savedAt = false, p.Base.Now()
	p.look(ctx, p.sim) // which is what there is to show once it is lost
	if err != nil {    // one that gives none is told again what was done
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last = memory{snapshot: t.Snapshot, seen: p.seen, run: l.run}
	return nil
}

// lastOf leaves out what another act of the same kind on the same thing came after.
func lastOf(acts []plantapi.Act) []plantapi.Act {
	var all []plantapi.Act
	for i, a := range acts {
		if !slices.ContainsFunc(acts[i+1:], func(b plantapi.Act) bool { return a.Do == b.Do && a.Of == b.Of }) {
			all = append(all, a)
		}
	}
	return all
}
