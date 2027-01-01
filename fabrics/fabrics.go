// SPDX-License-Identifier: BSD-3-Clause

// Package fabrics has networks run over the cables and the power of a site: Ethernet, InfiniBand and NVLink. They run in this
// process, or in a flightpath beside it, and but for Open nothing here knows which. What runs them owns what a link is and why.
// The site owns what was pulled, moved and switched, and tells all of that at once whenever it changes. A network that fails is
// told of, and ends neither the site nor another, and nor does a flightpath that is gone.
package fabrics

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

// The kinds of a network.
const (
	Ethernet   = "ethernet"
	Infiniband = "infiniband"
	NVLink     = "nvlink"
)

// The phases of a network. Unknown is one of which nothing is heard.
const (
	Down     = string(network.Down)
	Starting = string(network.Starting)
	Up       = string(network.Up)
	Failed   = string(network.Failed)
	Unknown  = "unknown"
)

// Faults is every kind of a fault, Reasons every word for why a network failed or is unknown, and Verdicts every one on a Period.
var (
	Faults   = texts(fabric.Kinds)
	Reasons  = slices.Concat(texts(network.Reasons), beside.Words)
	Verdicts = texts(fabric.Verdicts)
)

func texts[T ~string](all []T) (words []string) {
	for _, word := range all {
		words = append(words, string(word))
	}
	return words
}

// All of these are of the base clock.
const (
	answering = 5 * time.Second  // what a call has that waits for no network
	settling  = time.Minute      // what the facts have, as each network may take its time, and a hold has them wait
	starting  = time.Minute      // what a network has to start
	holds     = 30 * time.Second // what a hold has to come to be, as one that came after all has to be let go
	listening = 30 * time.Second // how long a question for changes is held
	beating   = 3 * time.Second  // between two lines of time, by which a simulator knows that the site is there
	closing   = 30 * time.Second // what a network has to end
	pausing   = time.Second      // after a start that was refused, and left the network down
)

// Time is the site's.
type Time interface {
	Now() time.Time
	Until(ctx context.Context, at time.Time) error
	Scale() float64
	// OtherScale waits until the scale is another than was.
	OtherScale(ctx context.Context, was float64) error
}

// BMC is where the ids of an enclosure's GPUs are read, by Redfish.
type BMC = fabricapi.BMC

// Site is what the networks are given.
type Site struct {
	// Cables is the site's, and a channel that is closed once they may be others.
	Cables func() (reconcile.Cables, <-chan struct{})
	BMC    func(enclosure string) (BMC, bool)
	Time   Time
	Base   clock.Clock // the wall's, of this package's own limits
	Log    *events.Log
	Logger *slog.Logger
	Dir    string // of the networks in this process alone, with a directory for each
	// Name and Version are the program's, for whoever asks a network.
	Name, Version string
}

// Status is a network as it is now.
type Status struct {
	Kind     string            `json:"kind" doc:"What it is."`
	Phase    string            `json:"phase" doc:"Where it is in its life. Of one that is 'unknown' the faults and the failures are the last that were heard of."`     //nolint:lll // a tag is one line
	Reason   string            `json:"reason,omitempty" doc:"Why it failed, in one that is 'failed', or why nothing is heard of one that is 'unknown': a fixed word."` //nolint:lll // a tag is one line
	Error    string            `json:"error,omitempty" doc:"The same for people. It is no fixed text. Left out for a token that may only read."`                       //nolint:lll // a tag is one line
	Failures int               `json:"failures" doc:"How often it failed in this run. One more for the same reason is no event."`
	Trouble  string            `json:"trouble,omitempty" doc:"What went wrong by itself and is tried again, for people. Left out for a token that may only read."` //nolint:lll // a tag is one line
	Faults   []reconcile.Fault `json:"faults" doc:"The faults that somebody made and that are there."`

	// By the kind, as flightpath has it.
	fabricapi.At
}

func statusOf(n fabricapi.Network) Status {
	s := Status{Kind: n.Kind, Phase: string(n.Phase), Reason: string(n.Reason), Error: n.Error, Failures: n.Failures,
		Trouble: n.Trouble, Faults: []reconcile.Fault{}, At: n.At}
	for _, f := range n.Faults {
		s.Faults = append(s.Faults, faultOf(f))
	}
	return s
}

func faultOf(f fabric.Fault) reconcile.Fault { return reconcile.Fault{Kind: string(f.Kind), Of: f.Of} }

// Networks is those of a site. It is safe for concurrent use.
type Networks struct {
	site    Site
	restart time.Duration // 0 for never
	moved   []pair        // the networks that do not follow a plug
	nets    []configured
	dial    func() (simulator, error) // for each session
	close   func() error
	begun   chan struct{} // closed once they are to run
	met     simulator     // by Open, for the first session, nil for none

	sending beside.Turn // and with it all to mu
	steps   beside.Steps
	wiring  *wiring // with mu too where it is set
	sent    fabricapi.FactsState
	bmcs    map[string]known

	reading beside.Turn // held by who tells the log, and with it what follows
	run     string
	next    uint64 // the last event that the log was told of

	mu      sync.Mutex      // never held over a call to the simulator
	now     simulator       // nil while nothing is known
	during  context.Context // the session's
	is      map[string]Status
	changed chan struct{}  // closed once is may be another
	acts    map[string]act // by the key of the fault
	untimed string         // why the networks do not go by the site's time, "" where they do
}

// pair says whether both ends of a cable are in a network.
type pair func(a, b fabric.End) bool

// act is one whose event has yet to come.
type act struct {
	id int
	on bool
}

// known is the BMC of a run of an enclosure's node.
type known struct {
	BMC
	incarnation int
}

// Open has networks that Start runs. The error is of one in this process that can never run as it is configured, or of an address
// or a directory that another program has. A flightpath beside it that is not there is no error, and is waited for a moment.
func Open(ctx context.Context, c *Config, s Site) (*Networks, error) {
	n := &Networks{site: s, restart: c.restart, begun: make(chan struct{}), during: context.Background(),
		sending: beside.NewTurn(), reading: beside.NewTurn(), bmcs: map[string]known{}, is: map[string]Status{},
		changed: make(chan struct{}), acts: map[string]act{}}
	for _, name := range sortedKeys(c.networks) {
		of := c.networks[name]
		n.nets = append(n.nets, of)
		n.is[name] = Status{Kind: of.kind, Phase: Unknown, Faults: []reconcile.Fault{}}
		if of.kind != Ethernet {
			n.moved = append(n.moved, of.joins)
		}
	}
	if c.beside != nil {
		n.close = func() error { return nil }
		n.dial = func() (simulator, error) {
			at, err := c.beside.Read(c.dir, c.insecure)
			if err != nil {
				return nil, err
			}
			return fabricapi.Dial(at.Address, at.Token, at.TLS)
		}
	} else {
		e, err := embed(ctx, c, s)
		if err != nil {
			return nil, err
		}
		n.dial, n.close = func() (simulator, error) { return e, nil }, e.close
	}
	// So that the site has them from its start, where they can be had.
	if sim, err := n.meet(ctx); err == nil {
		n.met = sim
	} else {
		n.lose(err)
	}
	return n, nil
}

// limited is a context for one call.
func (n *Networks) limited(ctx context.Context, most time.Duration) (context.Context, context.CancelFunc) {
	return clock.WithTimeout(ctx, n.site.Base, most)
}

func ask[T any](ctx context.Context, n *Networks, most time.Duration, call func(context.Context) (T, error)) (T, error) {
	ctx, cancel := n.limited(ctx, most)
	defer cancel()
	return call(ctx)
}

func (n *Networks) tell(ctx context.Context, most time.Duration, call func(context.Context) error) error {
	ctx, cancel := n.limited(ctx, most)
	defer cancel()
	return call(ctx)
}

// Run holds on to what runs the networks, and tells of them, until ctx ends. Then it closes those in this process. It is called
// once.
func (n *Networks) Run(ctx context.Context) {
	beside.Keep(ctx, n.site.Base, n.session, n.lose)
	if err := n.close(); err != nil {
		n.site.Logger.Error("a network did not end in time", "error", err)
	}
}

// Start has them run, each again and again until it is up.
func (n *Networks) Start() { close(n.begun) }

// Await waits for some time until it is known how the networks are.
func (n *Networks) Await(ctx context.Context) {
	ctx, cancel := n.limited(ctx, beside.Arriving)
	defer cancel()
	for {
		n.mu.Lock()
		now, changed := n.now, n.changed
		n.mu.Unlock()
		if now != nil {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// session is from where the simulator was told all, until nothing is known of it.
func (n *Networks) session(ctx context.Context) error {
	sim := n.met
	if n.met = nil; sim == nil {
		var err error
		if sim, err = n.meet(ctx); err != nil {
			return err
		}
	}
	defer sim.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	n.mu.Lock()
	n.during = ctx
	n.mu.Unlock()
	return beside.Together(ctx,
		func(ctx context.Context) error { return n.feed(ctx, sim) },
		func(ctx context.Context) error { return n.beat(ctx, sim) },
		func(ctx context.Context) error { return n.follow(ctx, sim) },
		func(ctx context.Context) error { return n.revive(ctx, sim) })
}

// meet tells a simulator all anew, and has the log and the status be as it is.
func (n *Networks) meet(ctx context.Context) (simulator, error) {
	sim, err := n.dial()
	if err != nil {
		return nil, err
	}
	if err := n.greet(ctx, sim); err != nil {
		sim.Close()
		return nil, err
	}
	return sim, nil
}

func (n *Networks) greet(ctx context.Context, sim simulator) error {
	is, err := ask(ctx, n, answering, sim.Status)
	if err != nil {
		return err
	}
	if is.Part != "" {
		return fmt.Errorf("the flightpath is a part of a split one, run with --part: %w", no(beside.Split))
	}
	if err := n.sending.Take(ctx); err != nil {
		return err
	}
	n.wire(is)
	n.sending.Give()
	if err := n.sendLine(ctx, sim, new(beside.Steps)); err != nil {
		return err
	}
	if err := n.send(ctx, sim, true); err != nil {
		return err
	}
	if err := n.reading.Take(ctx); err != nil {
		return err
	}
	defer n.reading.Give()
	n.run = is.Run // of before it was told all, so that one that began anew since is found to have
	if is, err = ask(ctx, n, answering, sim.Status); err != nil {
		return err
	}
	n.become(sim, is)
	return nil
}

// wire learns which of the site's cables and enclosures a simulator has. One that has others refuses the facts. It requires
// n.sending.
func (n *Networks) wire(is fabricapi.Status) {
	w := &wiring{links: map[[2]string]bool{}}
	run := map[int]bool{} // which of the site's networks the simulator has cables of
	for _, l := range is.Facts.Links {
		w.links[[2]string{l.A, l.B}] = true
	}
	cables, _ := n.site.Cables()
	gpus := map[string]bool{}
	for _, l := range cables.Links {
		if !w.links[[2]string{l.A, l.B}] {
			continue
		}
		a, b := endOf(l.A), endOf(l.B)
		for i, of := range n.nets {
			if !of.joins(a, b) {
				continue
			}
			run[i] = true
			for _, e := range []fabric.End{a, b} {
				if of.kind == NVLink && of.adapter(e) { // no other login is flightpath's to know
					gpus[e.Enclosure] = true
				}
			}
		}
	}
	w.enclosures, w.gpus = sortedKeys(is.Enclosures), sortedKeys(gpus)
	w.isPort = func(e fabric.End) bool {
		for i := range run {
			if n.nets[i].has(e) {
				return true
			}
		}
		return false
	}
	n.mu.Lock()
	n.wiring = w
	n.mu.Unlock()
}

// send tells the simulator all facts at once, if they are others than it was told last, or anew.
func (n *Networks) send(ctx context.Context, sim simulator, anew bool) error {
	if err := n.sending.Take(ctx); err != nil {
		return err
	}
	defer n.sending.Give()
	cables, _ := n.site.Cables()
	state := n.wiring.factsOf(cables)
	if bmcs := n.bmcsOf(cables); bmcs != nil {
		state.NVLink = &fabricapi.FactsNVLink{BMCs: bmcs}
	}
	if !anew && sameFacts(state, n.sent) {
		return nil
	}
	by := n.steps.Send
	if anew {
		by = n.steps.Begin
	}
	if err := by(func(number uint64) error {
		_, err := ask(ctx, n, settling, func(ctx context.Context) (fabricapi.Set, error) {
			return sim.SetFacts(ctx, fabricapi.SetFacts{Number: number, State: state})
		})
		return err
	}); err != nil {
		return err
	}
	n.sent = state
	return nil
}

// bmcsOf looks up a BMC once for each run of a node, which may have it elsewhere. It requires n.sending.
func (n *Networks) bmcsOf(c reconcile.Cables) map[string]BMC {
	var all map[string]BMC
	for _, name := range n.wiring.gpus {
		had, is := n.bmcs[name]
		if at := c.Enclosures[name].Incarnation; !is || had.incarnation != at {
			b, known := n.site.BMC(name)
			if !known {
				delete(n.bmcs, name)
				continue
			}
			had.BMC, had.incarnation = b, at
			n.bmcs[name] = had
		}
		if all == nil {
			all = map[string]BMC{}
		}
		all[name] = had.BMC
	}
	return all
}

func (n *Networks) feed(ctx context.Context, sim simulator) error {
	for {
		_, changed := n.site.Cables()
		if err := n.send(ctx, sim, false); err != nil {
			return err
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// sendLine says how the time goes from now on. A simulator may refuse a scale, and its networks run on all the same.
func (n *Networks) sendLine(ctx context.Context, sim simulator, steps *beside.Steps) error {
	err := steps.Begin(func(number uint64) error {
		_, err := ask(ctx, n, answering, func(ctx context.Context) (fabricapi.Clock, error) {
			return sim.SetLine(ctx, fabricapi.Line{Number: number, Epoch: n.site.Base.Now(), Site: n.site.Time.Now(),
				Scale: n.site.Time.Scale()})
		})
		return err
	})
	if word := reasonOf(err); err != nil && (word == "" || word == driven.OutOfStep || word == driven.Free) {
		return err
	}
	n.timed(err)
	return nil
}

// timed has every network be in trouble while the simulator does not take the site's time.
func (n *Networks) timed(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	was := n.untimed
	if n.untimed = ""; err != nil {
		n.untimed = "it does not go by the site's time: " + err.Error()
	}
	if n.untimed == was || n.now == nil {
		return
	}
	n.is = maps.Clone(n.is)
	for _, name := range sortedKeys(n.is) {
		if is := n.is[name]; is.Trouble == was {
			is.Trouble = n.untimed
			n.is[name] = is
			n.site.Log.Append(events.Event{At: n.site.Time.Now(), Kind: events.NetworkTrouble, Key: name,
				Value: onOff(n.untimed != ""), Error: n.untimed})
		}
	}
	n.stir()
}

// beat sends a line at each change of the scale, and now and then, as the clocks of two computers drift apart.
func (n *Networks) beat(ctx context.Context, sim simulator) error {
	steps := new(beside.Steps)
	for {
		scale := n.site.Time.Scale()
		if err := n.sendLine(ctx, sim, steps); err != nil {
			return err
		}
		if err := n.tell(ctx, beating, func(ctx context.Context) error {
			return n.site.Time.OtherScale(ctx, scale)
		}); err != nil && ctx.Err() != nil {
			return err
		}
	}
}

// follow has the log told of what changes.
func (n *Networks) follow(ctx context.Context, sim simulator) error {
	for {
		if err := n.look(ctx, sim); err != nil {
			return err
		}
		if err := n.reading.Take(ctx); err != nil {
			return err
		}
		after := n.next
		n.reading.Give()
		if _, err := ask(ctx, n, listening+answering, func(ctx context.Context) (eventlog.Changes[fabricapi.Event], error) {
			return sim.Changes(ctx, after, listening)
		}); err != nil {
			return err
		}
	}
}

// look tells the log of all that has happened by now.
func (n *Networks) look(ctx context.Context, sim simulator) error {
	if err := n.reading.Take(ctx); err != nil {
		return err
	}
	defer n.reading.Give()
	for {
		c, err := ask(ctx, n, answering, func(ctx context.Context) (eventlog.Changes[fabricapi.Event], error) {
			return sim.Changes(ctx, n.next, 0)
		})
		switch {
		case err != nil:
			return err
		case c.Run != n.run:
			return beside.ErrRestarted
		case c.Whole && len(c.Events) == 0:
			return nil
		case c.Whole && !slices.ContainsFunc(c.Events, isOfNetwork):
			n.next = c.Next
			continue
		}
		is, err := ask(ctx, n, answering, sim.Status) // after the changes, so that it has them
		switch {
		case err != nil:
			return err
		case is.Run != n.run:
			return beside.ErrRestarted
		case !c.Whole:
			n.become(sim, is)
		default:
			n.heard(is, c)
		}
	}
}

func isOfNetwork(e fabricapi.Event) bool {
	return slices.Contains([]string{events.Network, events.NetworkFailed, events.NetworkTrouble, events.NetworkFault,
		events.NetworkRefused}, e.Kind)
}

// heard has the status be as it is after changes, and tells the log of these. It requires n.reading.
func (n *Networks) heard(is fabricapi.Status, c eventlog.Changes[fabricapi.Event]) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.set(is)
	n.next = c.Next
	var evs []events.Event
	for _, e := range c.Events {
		if isOfNetwork(e) {
			evs = append(evs, events.Event{At: e.At, Kind: e.Kind, Key: e.Key, Value: e.Value, Error: e.Error, ActID: n.actOf(e)})
		}
	}
	n.site.Log.Append(evs...)
}

// actOf is the number of the act that made a fault come or go. It requires n.mu.
func (n *Networks) actOf(e fabricapi.Event) int {
	a, is := n.acts[e.Key]
	if !is || e.Kind != events.NetworkFault || e.Value != onOff(a.on) {
		return 0
	}
	delete(n.acts, e.Key)
	return a.id
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// set requires n.mu.
func (n *Networks) set(is fabricapi.Status) {
	n.is = map[string]Status{}
	for name, of := range is.Networks {
		s := statusOf(of)
		s.Trouble = cmp.Or(s.Trouble, n.untimed)
		n.is[name] = s
	}
	n.stir()
}

// stir requires n.mu.
func (n *Networks) stir() {
	close(n.changed)
	n.changed = make(chan struct{})
}

// become has all be as a simulator is, and tells the log of what is another than the last that was known. It requires n.reading.
func (n *Networks) become(sim simulator, is fabricapi.Status) {
	n.mu.Lock()
	defer n.mu.Unlock()
	was := n.is
	n.set(is)
	n.now, n.next = sim, is.Seq
	clear(n.acts)
	var evs []events.Event
	add := func(e events.Event) {
		e.At = n.site.Time.Now()
		evs = append(evs, e)
	}
	for _, name := range sortedKeys(n.is) {
		old, of := was[name], n.is[name]
		for _, f := range old.Faults {
			if !slices.Contains(of.Faults, f) {
				add(events.Event{Kind: events.NetworkFault, Key: f.Key(name), Value: onOff(false)})
			}
		}
		if of.Phase == Failed && (old.Phase != Failed || old.Reason != of.Reason) {
			add(events.Event{Kind: events.NetworkFailed, Key: name, Value: of.Reason, Error: of.Error})
		} else if of.Phase != old.Phase && (of.Phase != Down || old.Phase != Unknown) {
			add(events.Event{Kind: events.Network, Key: name, Value: of.Phase})
		}
		if of.Trouble != old.Trouble {
			add(events.Event{Kind: events.NetworkTrouble, Key: name, Value: onOff(of.Trouble != ""), Error: of.Trouble})
		}
		for _, f := range of.Faults {
			if !slices.Contains(old.Faults, f) {
				add(events.Event{Kind: events.NetworkFault, Key: f.Key(name), Value: onOff(true)})
			}
		}
	}
	n.site.Log.Append(evs...)
}

// lose has every network be unknown, and tells of it once while the reason is the same.
func (n *Networks) lose(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	why, new := beside.Why(err), n.now != nil
	n.now, n.is = nil, maps.Clone(n.is)
	for name, is := range n.is {
		new = new || is.Reason != why
		is.Phase, is.Reason, is.Error, is.Trouble = Unknown, why, err.Error(), ""
		n.is[name] = is
	}
	n.stir()
	if new {
		n.site.Log.Append(events.Event{At: n.site.Time.Now(), Kind: events.NetworkUnknown, Value: why, Error: err.Error()})
		n.site.Logger.Warn("nothing is known of the networks, and what runs them is asked until it is", "why", why, "error", err)
	}
}

// revive has each network that is down run, and one that failed run again after a pause.
func (n *Networks) revive(ctx context.Context, sim simulator) error {
	select {
	case <-n.begun:
	case <-ctx.Done():
		return ctx.Err()
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	over, busy := make(chan string), map[string]bool{}
	for {
		n.mu.Lock()
		is, changed := n.is, n.changed
		n.mu.Unlock()
		for name, of := range is {
			failed := of.Phase == Failed && n.restart > 0
			if busy[name] || !failed && of.Phase != Down {
				continue
			}
			busy[name] = true
			wg.Go(func() {
				if !failed || n.site.Time.Until(ctx, n.site.Time.Now().Add(n.restart)) == nil {
					if n.startAgain(ctx, sim, name) != nil && !failed {
						clock.Wait(ctx, n.site.Base, pausing) //nolint:errcheck // what follows looks at ctx too
					}
				}
				select {
				case over <- name:
				case <-ctx.Done():
				}
			})
		}
		select {
		case <-changed:
		case name := <-over:
			delete(busy, name)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// startAgain is over once the status has what came of it.
func (n *Networks) startAgain(ctx context.Context, sim simulator, name string) error {
	if s := n.Status()[name].Phase; s != Failed && s != Down { // somebody started it meanwhile
		return nil
	}
	err := n.tell(ctx, starting, func(ctx context.Context) error { return sim.Start(ctx, name) })
	if err != nil {
		n.site.Logger.Debug("a network did not start", "network", name, "error", err)
	}
	n.look(ctx, sim) //nolint:errcheck // follow has the error too
	if err != nil {
		n.refresh(ctx, sim)
	}
	return err
}

// refresh has the status have what no event tells, as one more failure for the same reason.
func (n *Networks) refresh(ctx context.Context, sim simulator) {
	if n.reading.Take(ctx) != nil {
		return
	}
	defer n.reading.Give()
	is, err := ask(ctx, n, answering, sim.Status)
	if err != nil || is.Run != n.run || is.Seq != n.next { // an event is on its way, and the status with it
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.now == sim {
		n.set(is)
	}
}

// Status is every network as the log was last told of it, by name.
func (n *Networks) Status() map[string]Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return maps.Clone(n.is)
}

// ErrNoAnswer is what runs the networks not being known to be there.
var ErrNoAnswer = snapshot.ErrAway

// simulator is that of now.
func (n *Networks) simulator() (simulator, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.now == nil {
		return nil, ErrNoAnswer
	}
	return n.now, nil
}

// asked gives an error of a simulator as this package's callers know it.
func asked(err error) error {
	switch word := reasonOf(err); word {
	case "":
	case invalid:
		return reconcile.ErrUnknown
	case notEnded:
		return ErrNotEnded
	case notStarted:
		return ErrNotStarted
	case noLimit:
		return ErrNoLimit
	case reconcile.NetworkDown:
		return ErrDown
	}
	return errors.Join(ErrNoAnswer, err)
}

// Restart has a network that failed run again, and is over once it is up.
func (n *Networks) Restart(ctx context.Context, name string) error {
	sim, err := n.named(name)
	if err != nil {
		return err
	}
	err = n.tell(ctx, starting, func(ctx context.Context) error { return sim.Start(ctx, name) })
	n.look(ctx, sim) //nolint:errcheck // follow has the error too
	if err != nil {
		return asked(err)
	}
	return nil
}

// Period ends the period of a network and begins the next. The first is from when the network came up.
func (n *Networks) Period(ctx context.Context, name string) (Period, error) {
	sim, err := n.named(name)
	if err != nil {
		return Period{}, err
	}
	p, err := ask(ctx, n, answering, func(ctx context.Context) (Period, error) { return sim.Period(ctx, name) })
	if err != nil {
		return Period{}, asked(err)
	}
	return p, nil
}

// named is the simulator for a call on a network.
func (n *Networks) named(name string) (simulator, error) {
	if _, is := n.Status()[name]; !is {
		return nil, reconcile.ErrUnknown
	}
	return n.simulator()
}

// Knows is a reconcile.Networks'.
func (n *Networks) Knows(a reconcile.FaultAct) error {
	if _, is := n.Status()[a.Network]; !is {
		return reconcile.ErrUnknown
	}
	if !slices.Contains(Faults, a.Kind) {
		return reconcile.ErrFault
	}
	return nil
}

// LeavesMoved is a reconcile.Networks'. A fabric of InfiniBand or NVLink has the cables that it began with.
func (n *Networks) LeavesMoved(l site.Link) bool {
	return slices.ContainsFunc(n.moved, func(both pair) bool { return both(end(l.A), end(l.B)) })
}

// Reaches is a reconcile.Networks'. A flightpath beside the site has only the switches and hosts that its cables are for. Before
// it was heard of first nobody knows which those are, and a plug that is moved to another is out.
func (n *Networks) Reaches(link, port string) bool {
	n.mu.Lock()
	w := n.wiring
	n.mu.Unlock()
	to := endOf(port)
	return w == nil || !w.hasLink(link) || !w.isPort(to) || w.has(to.Enclosure)
}

// Do is a reconcile.Networks'.
func (n *Networks) Do(ctx context.Context, a reconcile.FaultAct, id int) error {
	sim, err := n.named(a.Network)
	if err != nil {
		return err
	}
	key := a.Key(a.Network)
	has := func() bool { return slices.Contains(n.Status()[a.Network].Faults, a.Fault) }
	forget := func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.acts, key)
	}
	if has() != a.On { // else no event comes of it
		n.mu.Lock()
		n.acts[key] = act{id, a.On}
		n.mu.Unlock()
	}
	err = sim.Fault(ctx, fabricapi.FaultAct{Network: a.Network, On: a.On,
		Fault: fabric.Fault{Kind: fabric.Kind(a.Kind), Of: a.Of}})
	if err != nil {
		forget()
		if word := reasonOf(err); slices.Contains(faultWords, word) {
			return &reconcile.FaultError{Reason: word}
		}
		return err
	}
	n.look(ctx, sim) //nolint:errcheck // follow has the error too, and the act was done
	if has() == a.On {
		forget()
	}
	return nil
}
