// SPDX-License-Identifier: BSD-3-Clause

// Package parts holds on to the parts of a site that other programs run: it says to each what it is to go by, in order and each
// thing once, and has the keeper of the site hear what happens there.
//
// What is said has a number, and so has what is heard. A part that began anew, or was not heard of for a while, is told all anew,
// and so is one after the site began anew. Nothing hangs on what it was told before.
package parts

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/timing"
)

// Program is a part as its API has it. Its errors are those of package client.
type Program interface {
	// Tell says a word. One that is said again with the same number does nothing.
	Tell(ctx context.Context, w reconcile.Word) error
	// News is what happened since a mark. If nothing did it waits for that, but no longer than wait, and not if told is not what
	// the last Report had.
	News(ctx context.Context, since reconcile.Mark, told uint64, wait time.Duration) (reconcile.Report, error)
	// Check is timing.Parts' Check for the nodes of the part.
	Check(ctx context.Context) ([]error, error)
	// Node is Part's Node, Know Keeper.KnowFor and Give Keeper.GiveFor.
	Know(ctx context.Context, o reconcile.Operator) (reconcile.Known, error)
	Node(ctx context.Context, c NodeCall) (NodeAnswer, error)
	Give(ctx context.Context, g reconcile.Given) (reconcile.GivenOutcome, error)
	// Stand is Part's.
	Stand(ctx context.Context, s reconcile.Stand) (reconcile.Stood, error)
	// Start has the node of an enclosure run, and Records says how each is reached.
	Start(ctx context.Context, enclosure string) error
	Records(ctx context.Context) ([]fleet.Record, error)
	// Clocks is what the API of the part says of its controllers' clocks, for a reader as such may be told.
	Clocks(ctx context.Context, reader bool) (json.RawMessage, error)
}

const (
	held   = time.Second            // how long a question is held, so that a part which is gone is missed soon after
	pause  = 100 * time.Millisecond // before something is tried again that got no answer
	losing = 3                      // the questions in a row without an answer after which a part is lost
	trip   = 50 * time.Millisecond  // what a word takes to a part and through it, as a loaded machine has it
	apart  = trip / 2               // how far off the clock of a part's computer may be, so that a word has the rest of that
)

// Parts is the parts of one site. It is a reconcile.Parts and a timing.Parts.
type Parts struct {
	base  clock.Clock
	limit time.Duration // how long a part has to answer
	all   map[string]*session

	mu   sync.Mutex // of line, and held while it is said
	line timing.Line

	// Reached is called once Records has something else. It is for before Run.
	Reached func()
}

// session is what goes on with one part.
type session struct {
	name    string
	program Program
	wake    chan struct{}

	mu      sync.Mutex
	open    bool          // what is said is for it
	met     bool          // and it was told all anew, so that it is waited for
	lost    chan struct{} // closed as it is not met any more
	words   []*word       // that are not told yet, in their order
	told    []*word       // whose nodes may not be
	steps   beside.Steps
	lead    time.Duration
	records []fleet.Record
	settled chan struct{} // closed once the nodes of the part are up
	once    sync.Once
}

type word struct {
	reconcile.Word
	over chan struct{}
}

// end is for one that nobody is to wait for any more. It requires the lock of its session.
func (w *word) end() {
	select {
	case <-w.over:
	default:
		close(w.over)
	}
}

// New is for the programs of parts, by name. Each has limit to answer.
func New(base clock.Clock, limit time.Duration, programs map[string]Program) *Parts {
	p := &Parts{base: base, limit: limit, all: map[string]*session{}, Reached: func() {}}
	for name, program := range programs {
		p.all[name] = &session{name: name, program: program, wake: make(chan struct{}, 1), settled: make(chan struct{})}
	}
	return p
}

// Run holds on to the parts for a keeper that is cut into them, until ctx ends.
func (p *Parts) Run(ctx context.Context, keeper *reconcile.Keeper) {
	var wg sync.WaitGroup
	for _, s := range p.all {
		wg.Go(func() {
			beside.Keep(ctx, p.base, func(ctx context.Context) error { return p.hold(ctx, keeper, s) }, func(err error) {
				s.close()
				keeper.Lose(s.name, beside.Why(err), err)
			})
			s.close()
		})
	}
	wg.Wait()
}

// Settled waits until each part was heard, and its nodes are up as far as they come up. It gives the names of those that it
// waits for no more, as nothing is heard of them after beside.Arriving.
func (p *Parts) Settled(ctx context.Context) (away []string) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	for name, s := range p.all {
		wg.Go(func() {
			if !s.settles(ctx, p.base) {
				mu.Lock()
				defer mu.Unlock()
				away = append(away, name)
			}
		})
	}
	wg.Wait()
	slices.Sort(away)
	return away
}

func (s *session) settles(ctx context.Context, base clock.Clock) bool {
	for {
		t := base.NewTimer(beside.Arriving)
		select {
		case <-t.C():
			if !s.isMet() { // else its nodes are still on their way
				return false
			}
			continue
		case <-s.settled:
		case <-ctx.Done():
		}
		t.Stop()
		return true
	}
}

// Say is that of reconcile.Parts.
func (p *Parts) Say(part string, w reconcile.Word) <-chan struct{} { return p.all[part].say(w) }

// Go is that of timing.Parts.
func (p *Parts) Go(l timing.Line) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.line = l
	for _, s := range p.all {
		s.say(reconcile.Word{Line: &l})
	}
}

// Lead is that of both.
func (p *Parts) Lead() (lead time.Duration) {
	for _, s := range p.all {
		s.mu.Lock()
		if s.met {
			lead = max(lead, s.lead+trip)
		}
		s.mu.Unlock()
	}
	return lead
}

// Check is that of timing.Parts.
func (p *Parts) Check(ctx context.Context) (all []error) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, s := range p.all {
		ctx, done, err := s.within(ctx)
		if err != nil {
			continue
		}
		wg.Go(func() {
			defer done()
			no, _ := s.program.Check(ctx) // one that does not answer is lost soon, and told the time when it is back
			mu.Lock()
			defer mu.Unlock()
			all = append(all, no...)
		})
	}
	wg.Wait()
	return all
}

// Know is that of reconcile.Parts.
func (p *Parts) Know(ctx context.Context, part string, o reconcile.Operator) (reconcile.Known, error) {
	ctx, done, err := p.all[part].within(ctx)
	if err != nil {
		return reconcile.Known{}, err
	}
	defer done()
	return p.all[part].program.Know(ctx, o)
}

// Give is that of reconcile.Parts.
func (p *Parts) Give(ctx context.Context, part string, g reconcile.Given) (reconcile.GivenOutcome, error) {
	ctx, done, err := p.all[part].within(ctx)
	if err != nil {
		return reconcile.GivenOutcome{}, err
	}
	defer done()
	return p.all[part].program.Give(ctx, g)
}

// Stand is that of reconcile.Parts.
func (p *Parts) Stand(ctx context.Context, part string, s reconcile.Stand) (reconcile.Stood, error) {
	to := p.all[part]
	ctx, done, err := to.within(ctx)
	if err != nil {
		return reconcile.Stood{}, err
	}
	defer done()
	select {
	case <-to.heard():
	case <-ctx.Done():
		return reconcile.Stood{}, client.ErrNoAnswer
	}
	return to.program.Stand(ctx, s)
}

// heard is closed once the nodes of the part were told of all that was said so far.
func (s *session) heard() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, all := range [][]*word{s.words, s.told} {
		if len(all) > 0 {
			return all[len(all)-1].over
		}
	}
	none := make(chan struct{})
	close(none)
	return none
}

func (s *session) isMet() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.met
}

// within is ctx for a question to the part, as nobody waits for one that is lost.
func (s *session) within(ctx context.Context) (context.Context, context.CancelFunc, error) {
	s.mu.Lock()
	met, lost := s.met, s.lost
	s.mu.Unlock()
	if !met {
		return nil, nil, fmt.Errorf("%w: its part is lost", nodeapi.ErrNoAnswer)
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		select {
		case <-lost:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel, nil
}

func (s *session) say(w reconcile.Word) <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	is := &word{w, make(chan struct{})}
	if !s.met {
		close(is.over)
	}
	if !s.open {
		return is.over
	}
	s.words = append(s.words, is)
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return is.over
}

// close gives up all that was said and not told.
func (s *session) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.met {
		close(s.lost)
	}
	s.open, s.met = false, false
	for _, all := range [][]*word{s.told, s.words} {
		for _, w := range all {
			w.end()
		}
	}
	s.told, s.words = nil, nil
}

// hold is a session of beside.Keep.
func (p *Parts) hold(ctx context.Context, keeper *reconcile.Keeper, s *session) error {
	p.mu.Lock()
	line := p.line
	s.mu.Lock()
	s.open = true
	s.mu.Unlock()
	p.mu.Unlock()
	// Lines that were said since are in the words, and each says all by itself.
	var first reconcile.Word // which has Anew
	keeper.Meet(s.name, func(w reconcile.Word) {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, w := range s.words { // of before this, which has all that they say but for the time
			if w.Line != nil {
				line = *w.Line
			}
		}
		s.words = nil
		first = w
	})
	first.Line = &line
	err := p.ask(ctx, func(ctx context.Context) error {
		return s.steps.Begin(func(number uint64) error {
			first.Number = number
			return s.program.Tell(ctx, first)
		})
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.met, s.lost = true, make(chan struct{})
	s.mu.Unlock()
	return beside.Together(ctx, func(ctx context.Context) error { return p.tell(ctx, s) },
		func(ctx context.Context) error { return p.hear(ctx, keeper, s, first.Anew.Site) })
}

// ask tries a request until there is an answer, or there was none a few times, or for long.
func (p *Parts) ask(ctx context.Context, request func(context.Context) error) error {
	for n, from := 1, p.base.Now(); ; n++ {
		limited, cancel := clock.WithTimeout(ctx, p.base, p.limit)
		err := request(limited)
		cancel()
		if err == nil || ctx.Err() != nil || !errors.Is(err, client.ErrNoAnswer) || n == losing ||
			p.base.Now().Sub(from) >= p.limit {
			return err
		}
		if err := clock.Wait(ctx, p.base, pause); err != nil {
			return err
		}
	}
}

func (p *Parts) tell(ctx context.Context, s *session) error {
	for {
		s.mu.Lock()
		var next *word
		if len(s.words) > 0 {
			next, s.words = s.words[0], s.words[1:]
			s.told = append(s.told, next)
		}
		s.mu.Unlock()
		if next == nil {
			select {
			case <-s.wake:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err := p.ask(ctx, func(ctx context.Context) error {
			return s.steps.Send(func(number uint64) error {
				w := next.Word
				w.Number = number
				if err := s.program.Tell(ctx, w); err != nil {
					return err
				}
				s.mu.Lock()
				next.Number = number
				s.mu.Unlock()
				return nil
			})
		})
		if err != nil {
			return err
		}
	}
}

// hear is for the run of the site that the part was told of.
func (p *Parts) hear(ctx context.Context, keeper *reconcile.Keeper, s *session, site string) error {
	told, run := uint64(0), ""
	for {
		var r reconcile.Report
		wait := held
		if run == "" {
			wait = 0
		}
		var from, to time.Time
		err := p.ask(ctx, func(ctx context.Context) (err error) {
			from = p.base.Now()
			r, err = s.program.News(ctx, keeper.Mark(s.name), told, wait)
			to = p.base.Now()
			return err
		})
		if err := cmp.Or(err, ctx.Err()); err != nil {
			return err
		}
		if run != "" && r.Next.Run != run {
			return beside.ErrRestarted
		}
		if r.Site != site {
			return &client.Refusal{Reason: beside.OtherParent}
		}
		if by, known := offBy(from, to, r.Clock, r.Held.Duration); known {
			keeper.ClockOff(s.name, by)
		}
		told, run = r.Told, r.Next.Run
		s.mu.Lock()
		if r.Lead.Duration > 0 {
			s.lead = r.Lead.Duration
		}
		s.mu.Unlock()
		keeper.Hear(s.name, r)
		s.isTold(told)
		if !r.More {
			if err := p.ask(ctx, func(ctx context.Context) error { return s.read(ctx, r.Machines, p.Reached) }); err != nil {
				return err
			}
			if r.Next.Up {
				s.once.Do(func() { close(s.settled) })
			}
		}
	}
}

// offBy is how far the clock of a part's computer is ahead, 0 for near enough, by what it said between from and to, after it had
// the question for so long. What the way took says how well that is known. Where it does not tell, or where the clock is at the
// edge, all stays as it was.
func offBy(from, to, said time.Time, held time.Duration) (by time.Duration, known bool) {
	said = said.Round(0) // as the clock has it, and not what has passed
	least, most := said.Sub(to.Round(0)), said.Add(-held).Sub(from.Round(0))
	switch {
	case least > apart:
		return least, true
	case most < -apart:
		return most, true
	}
	return 0, least > -apart/2 && most < apart/2
}

// read reads how the enclosures are reached, where that is not known or some began another run.
func (s *session) read(ctx context.Context, changed map[string]reconcile.Machine, reached func()) error {
	s.mu.Lock()
	same := s.records != nil && !slices.ContainsFunc(s.records, func(r fleet.Record) bool {
		m, is := changed[r.Name]
		return is && m.Is.Incarnation != r.Incarnation
	})
	s.mu.Unlock()
	if same {
		return nil
	}
	records, err := s.program.Records(ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.records = append([]fleet.Record{}, records...)
	s.mu.Unlock()
	reached()
	return nil
}

// Records is how the enclosures of all parts are reached, as far as the parts said so.
func (p *Parts) Records() (all []fleet.Record) {
	for _, s := range p.all {
		s.mu.Lock()
		all = append(all, s.records...)
		s.mu.Unlock()
	}
	return all
}

// Clocks is that of each part, by its name, nil for one that does not answer.
func (p *Parts) Clocks(ctx context.Context, reader bool) map[string]json.RawMessage {
	var mu sync.Mutex
	var wg sync.WaitGroup
	all := map[string]json.RawMessage{}
	for name, s := range p.all {
		wg.Go(func() {
			var is json.RawMessage
			if ctx, done, err := s.within(ctx); err == nil {
				is, _ = s.program.Clocks(ctx, reader)
				done()
			}
			mu.Lock()
			defer mu.Unlock()
			all[name] = is
		})
	}
	wg.Wait()
	return all
}

// ErrLost is a part of which nothing is heard, or nothing any more.
var ErrLost = errors.New("parts: nothing is heard of the part")

// Start has the node of an enclosure of a part run.
func (p *Parts) Start(ctx context.Context, part, enclosure string) error {
	within, done, err := p.all[part].within(ctx)
	if err != nil {
		return ErrLost
	}
	defer done()
	if err = p.all[part].program.Start(within, enclosure); errors.Is(err, client.ErrNoAnswer) {
		return ErrLost
	}
	return err
}

// isTold is for the words up to a number.
func (s *session) isTold(number uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.told) > 0 && s.told[0].Number != 0 && s.told[0].Number <= number {
		s.told[0].end()
		s.told = s.told[1:]
	}
}
