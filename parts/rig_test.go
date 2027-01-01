// SPDX-License-Identifier: BSD-3-Clause

package parts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// three is three racks of a shelf, its bus and two trays, with a cable between the trays of each, and from each rack to the next.
func three() *site.Site {
	s := &site.Site{
		Scale: 1, Places: map[string]site.Place{}, Buses: map[string]site.Bus{}, Enclosures: map[string]site.Enclosure{},
		Kinds: map[string]site.Kind{
			"tray": {Feed: "feed-a", Powered: site.States{{fake.HostPower: "on"}}, Load: "load",
				Ports: map[string]int{"nv0": 2, "nv1": 2, "nv2": 2}},
			"shelf": {Delivers: site.States{{fake.NodePower: "main"}}, Feed: "feed-a"},
		},
		Feeds: map[string]site.Feed{"whip-1": {}, "whip-2": {}, "whip-3": {}},
	}
	end := func(tray, port string) site.End { return site.End{Enclosure: tray, Component: port, Width: 2} }
	for i := range 3 {
		n := fmt.Sprint(i + 1)
		at := site.Position{Place: "r" + n}
		s.Places[at.Place] = site.Place{Kind: "rack"}
		s.Buses["bar-"+n] = site.Bus{From: []string{"shelf-" + n}, Need: 1}
		s.Enclosures["shelf-"+n] = site.Enclosure{Kind: "shelf", At: at, From: []string{"whip-" + n}, Need: 1}
		for _, tray := range []string{"a-", "b-"} {
			s.Enclosures[tray+n] = site.Enclosure{Kind: "tray", At: at, From: []string{"bar-" + n}, Need: 1}
		}
		s.Links = append(s.Links, site.Link{A: end("a-"+n, "nv0"), B: end("b-"+n, "nv0"), Path: "cartridge-" + n})
		if i < 2 {
			s.Links = append(s.Links, site.Link{A: end("b-"+n, "nv1"), B: end(fmt.Sprintf("a-%d", i+2), "nv1")})
		}
	}
	return s
}

func node(s *site.Site, name string) *fake.Node {
	c := fake.Config{Feed: "feed-a", Seed: "seed-" + name}
	if s.Enclosures[name].Kind == "tray" {
		c.Inputs, c.Load, c.Links = []string{"inlet"}, "load", map[string]int{"nv0": 2, "nv1": 2, "nv2": 2}
	}
	return fake.New(clock.Real(), c)
}

// place is one keeper with what it needs, as one program has it.
type place struct {
	site   *site.Site
	keeper *reconcile.Keeper
	timing *timing.Timing
	log    *events.Log
	part   *Part // nil for the site itself
	end    func()
}

// world is a site that runs, whole or in parts.
type world struct {
	*testing.T
	place
	nodes map[string]*fake.Node
	cut   *site.Parts
	parts *Parts
	to    map[string]*wire
}

// wire is a Program whose part is in this process. What goes over it goes as JSON.
type wire struct {
	mu   sync.Mutex
	to   *place // nil for one that is gone
	hang bool
	lose int // the answers that are lost of the next words
	tell []reconcile.Word

	hangAt string            // the method of a node, or "scale", with which it begins to hang
	before map[string]func() // what Stand calls before the part does one of these, once
	slow   chan struct{}     // what News gives waits for it, nil for not at all

	refuse []error // what Check gives beside what the part says

	ahead time.Duration // the clock of the computer that the part begins on
}

// off is the clock of another computer.
type off struct {
	clock.Clock
	by time.Duration
}

func (o off) Now() time.Time { return o.Clock.Now().Add(o.by) }

func (w *wire) at(ctx context.Context) (*place, error) {
	w.mu.Lock()
	to, hang := w.to, w.hang
	w.mu.Unlock()
	if hang {
		<-ctx.Done()
		return nil, fmt.Errorf("%w: it hangs", client.ErrNoAnswer)
	}
	if to == nil {
		return nil, fmt.Errorf("%w: it is gone", client.ErrNoAnswer)
	}
	return to, nil
}

func sent[T any](v T) (got T) {
	text, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(text, &got)
	}
	if err != nil {
		panic(err)
	}
	return got
}

func (w *wire) Tell(ctx context.Context, word reconcile.Word) error {
	to, err := w.at(ctx)
	if err != nil {
		return err
	}
	err = to.part.Tell(sent(word))
	if wrong, is := errors.AsType[driven.WrongNumber](err); is {
		return &client.Refusal{Reason: driven.OutOfStep, Expected: wrong.Expected}
	}
	for no, reason := range map[error]string{ErrOtherParent: beside.OtherParent, reconcile.ErrOtherFiles: beside.OtherFiles} {
		if errors.Is(err, no) {
			return &client.Refusal{Reason: reason}
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tell = append(w.tell, word)
	if w.lose > 0 {
		w.lose--
		return client.ErrNoAnswer
	}
	return err
}

func (w *wire) News(ctx context.Context, since reconcile.Mark, told uint64, wait time.Duration) (reconcile.Report, error) {
	to, err := w.at(ctx)
	if err != nil {
		return reconcile.Report{}, err
	}
	r := sent(to.part.News(ctx, since, told, wait))
	w.mu.Lock()
	slow := w.slow
	w.mu.Unlock()
	if slow != nil {
		<-slow
	}
	_, err = w.at(ctx)
	return r, err
}

func (w *wire) Node(ctx context.Context, c NodeCall) (NodeAnswer, error) {
	if c.Method == w.hangAt {
		w.stands(true)
	}
	to, err := w.at(ctx)
	if err != nil {
		return NodeAnswer{}, err
	}
	return sent(to.part.Node(ctx, sent(c))), nil
}

func (w *wire) Know(ctx context.Context, o reconcile.Operator) (reconcile.Known, error) {
	to, err := w.at(ctx)
	if err != nil {
		return reconcile.Known{}, err
	}
	return sent(to.part.Know(ctx, sent(o))), nil
}

// on has do called before the part is asked to do a Stand.
func (w *wire) on(what string, do func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.before = map[string]func(){what: do}
}

// drop ends the program of the part without waiting for what it does.
func (w *wire) drop() {
	w.mu.Lock()
	to := w.to
	w.to = nil
	w.mu.Unlock()
	to.end()
}

func (w *wire) Stand(ctx context.Context, s reconcile.Stand) (reconcile.Stood, error) {
	w.mu.Lock()
	do := w.before[s.Do]
	delete(w.before, s.Do)
	w.mu.Unlock()
	type stood struct {
		reconcile.Stood
		err error
	}
	is := make(chan stood, 1)
	go func() {
		if do != nil {
			do()
		}
		to, err := w.at(ctx)
		if err != nil {
			is <- stood{err: err}
			return
		}
		is <- stood{sent(to.part.Stand(ctx, sent(s))), nil}
	}()
	select {
	case is := <-is:
		return is.Stood, is.err
	case <-ctx.Done(): // and the part may do it later
		return reconcile.Stood{}, client.ErrNoAnswer
	}
}

func (w *wire) Start(ctx context.Context, _ string) error { _, err := w.at(ctx); return err }

func (w *wire) Clocks(context.Context, bool) (json.RawMessage, error) { return nil, nil }

func (w *wire) Records(ctx context.Context) ([]fleet.Record, error) {
	to, err := w.at(ctx)
	if err != nil {
		return nil, err
	}
	var all []fleet.Record
	for name := range to.site.Enclosures {
		all = append(all, fleet.Record{Name: name, Incarnation: 1})
	}
	return all, nil
}

func (w *wire) Give(ctx context.Context, g reconcile.Given) (reconcile.GivenOutcome, error) {
	to, err := w.at(ctx)
	if err != nil {
		return reconcile.GivenOutcome{}, err
	}
	return sent(to.part.Give(ctx, sent(g))), nil
}

func (w *wire) Check(ctx context.Context) (all []error, err error) {
	if w.hangAt == "scale" {
		w.stands(true)
	}
	to, err := w.at(ctx)
	if err != nil {
		return nil, err
	}
	no, err := to.part.Check(ctx)
	all = slices.Clone(w.refuse)
	for _, no := range no {
		all = append(all, no)
	}
	return all, err
}

func (w *world) begin(s *site.Site, base clock.Clock, run func(context.Context, *place), change func(*place)) *place {
	log := events.New(100_000)
	t := timing.New(base, s.Start, s.Scale, func(e events.Event) { log.Append(e) })
	p := &place{site: s, timing: t, log: log, keeper: reconcile.New(s, facts.New(s), t, log, base, reconcile.Pace{})}
	change(p)
	ctx, cancel := context.WithCancel(w.Context())
	var wg sync.WaitGroup
	wg.Go(func() { p.keeper.Run(ctx) })
	wg.Go(func() { run(ctx, p) })
	p.end = func() { cancel(); wg.Wait() }
	return p
}

// join has the nodes of a place join it.
func (w *world) join(ctx context.Context, p *place) {
	var all []reconcile.Newcomer
	for _, name := range slices.Sorted(maps.Keys(p.site.Enclosures)) {
		all = append(all, reconcile.Newcomer{Enclosure: name, API: nodeapi.Node(w.nodes[name]), Incarnation: 1})
	}
	if len(all) > 0 {
		_ = p.keeper.Join(ctx, all...)
	}
}

// beginPart runs the program of a part, which waits for the site.
func (w *world) beginPart(name string) {
	to := w.to[name]
	base := off{clock.Real(), to.ahead}
	p := w.begin(w.cut.Site(name), base, func(ctx context.Context, p *place) {
		if p.part.Begun(ctx) == nil {
			w.join(ctx, p)
			p.part.Up()
		}
	}, func(p *place) { p.part = NewPart(base, p.keeper, p.timing) })
	to.mu.Lock()
	to.to = p
	to.mu.Unlock()
}

// kill ends the program of a part. Its nodes go on.
func (w *world) kill(name string) { w.to[name].drop() }

// beginSite runs the program of the site above the parts.
func (w *world) beginSite() {
	programs := map[string]Program{}
	for _, name := range w.cut.Names() {
		programs[name] = w.to[name]
	}
	w.parts = New(clock.Real(), 5*time.Second, programs)
	w.place = *w.begin(three(), clock.Real(), func(ctx context.Context, p *place) {
		w.join(ctx, &place{site: w.cut.Site(""), keeper: p.keeper})
		w.parts.Run(ctx, p.keeper)
	}, func(p *place) {
		if len(programs) > 0 {
			p.keeper.Cut(w.cut, w.parts)
			p.timing.Cut(w.parts)
		}
	})
}

// another is a site over the same parts as w, which has nodes of its own if any part has not all.
func (w *world) another() *world {
	is := &world{T: w.T, nodes: w.nodes, cut: w.cut, to: map[string]*wire{}}
	for name, to := range w.to {
		is.to[name] = &wire{to: to.to}
	}
	is.beginSite()
	return is
}

func (w *world) rest(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

// run gives test a site at rest, which is cut by parts.
func run(t *testing.T, parts map[string][]string, test func(*world)) {
	t.Helper()
	runWithout(t, parts, "", test)
}

// runWithout is run with a part that did not begin.
func runWithout(t *testing.T, parts map[string][]string, late string, test func(*world)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		s := three()
		cut, err := s.Cut(parts)
		if err != nil {
			t.Fatal(err)
		}
		w := &world{T: t, nodes: map[string]*fake.Node{}, cut: cut, to: map[string]*wire{}}
		for name := range s.Enclosures {
			w.nodes[name] = node(s, name)
		}
		for _, name := range cut.Names() {
			w.to[name] = &wire{}
		}
		w.beginSite()
		for name := range parts {
			if name != late {
				w.beginPart(name)
			}
		}
		w.rest(5 * time.Second)
		test(w)
		for name := range parts {
			if w.to[name].to != nil {
				w.kill(name)
			}
		}
		w.end()
	})
}
