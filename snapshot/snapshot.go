// SPDX-License-Identifier: BSD-3-Clause

// Package snapshot takes the state of a whole site, nodes and shared facts, and makes a site that state again. The changes
// of its scale are here too, as they need the site to themselves as well.
package snapshot

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/each"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// All of these are of the base clock.
const (
	patience  = 5 * time.Second // how long a node has to answer one request
	nudgeWait = time.Second     // how long a node has for its first restore before its clock is moved on
	moreLead  = time.Second / 4 // how much earlier the nodes are told of a second snapshot. It doubles with each after that
)

const (
	takes  = 4  // how often the nodes take one at most, for none to be late. Timing would tell of a fifth no earlier
	gives  = 3  // how often a node is given its snapshot at most, for its clock not to have moved since
	atOnce = 32 // the nodes that are asked at the same time
)

// nudge moves a node's clock on. A restore waits for the requests that the node has under way, and one that the node answers
// after a delay never ends in a pause.
var nudge = nodeapi.Act{Name: "clock-advance", Body: map[string]string{"by": "1m"}}

// Config is a site that runs.
type Config struct {
	Of     Of
	Plan   *site.Site
	Keeper *reconcile.Keeper
	Timing *timing.Timing
	Log    *events.Log
	Clock  clock.Clock
	// End runs restore, which has the keeper forget the nodes of enclosures, and where that is true ends them. No node of these
	// starts or joins meanwhile.
	End func(enclosures []string, restore func() bool)

	Networks Networks // that run inside, nil for none
	Plant    Plant    // that works out the power and the heat of the site, nil for none

	Tyto string // the version of the program that the nodes of the plan are started with, "" where it is not known
}

// Site takes and restores the snapshots of a site that runs, one at a time. The scale is changed here too, as both need
// it to themselves.
type Site struct {
	Config
	turn   chan struct{} // held by who does one of these, and what guards the next two
	scale  float64       // the site's before the last restore
	stands bool          // that restore left it standing

	becoming atomic.Int32 // the calls of Becoming that are not over
}

// New is the snapshots of a site.
func New(c Config) *Site {
	if c.Networks == nil {
		c.Networks = none{}
	}
	if c.Plant == nil {
		c.Plant = bare{}
	}
	return &Site{Config: c, turn: make(chan struct{}, 1)}
}

// Read is Read for this site.
func (s *Site) Read(path string) (*Snapshot, error) { return Read(path, s.Of, s.Plan) }

// begin waits for the turn, which the caller gives back.
func (s *Site) begin(ctx context.Context) error {
	select {
	case s.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// whole is begin for what a half restored site refuses.
func (s *Site) whole(ctx context.Context) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	if half := s.Keeper.Half(); half != nil {
		<-s.turn
		return &Error{Reason: HalfRestored, Enclosures: half}
	}
	return nil
}

// SetScale changes the scale of the site as its Keeper does. A half restored site stands until it is whole.
func (s *Site) SetScale(ctx context.Context, scale float64) error {
	if err := s.whole(ctx); err != nil {
		return err
	}
	defer func() { <-s.turn }()
	err := s.setScale(ctx, scale)
	s.stands = s.stands && err != nil
	return err
}

func (s *Site) setScale(ctx context.Context, scale float64) error {
	err := s.Keeper.SetScale(ctx, scale)
	var all interface{ Unwrap() []error }
	if !errors.As(err, &all) {
		return err
	}
	not := map[string]string{}
	for _, err := range all.Unwrap() {
		if no := new(timing.RefusedError); errors.As(err, &no) {
			not[no.Enclosure] = word(no.Refusal)
		}
	}
	return &Error{Reason: ScaleRefused, Enclosures: not}
}

// Take gives the site's snapshot, which all nodes take at one instant. The site goes on meanwhile. Where nodes were late, all
// take another: a busy machine is late now and then, and one that takes long to reach always is until it is told early enough.
func (s *Site) Take(ctx context.Context) (*Snapshot, error) {
	if err := s.whole(ctx); err != nil {
		return nil, err
	}
	defer func() { <-s.turn }()
	if err := s.takes(ctx); err != nil {
		return nil, err
	}
	more := time.Duration(0)
	for range takes - 1 {
		snap, err := s.take(ctx, more)
		if no := new(Error); !errors.As(err, &no) || !no.late() {
			return snap, err
		}
		more = max(moreLead, 2*more)
	}
	return s.take(ctx, more)
}

// take has the nodes take their snapshots once, and tells them so much earlier than of an act.
func (s *Site) take(ctx context.Context, more time.Duration) (*Snapshot, error) {
	// Another run of parliament may have had an attached node take one too.
	taken := rand.Text()
	var networks, plant []byte
	unsaved, uncooled := ErrAway, ErrAway // until they say
	allowed := s.allowance()
	var unready error
	allowed.spend(ctx, func(ctx context.Context) { unready = s.Networks.Ready(ctx) })
	if unready != nil && ctx.Err() == nil {
		return nil, unsavedFor(unready, NetworkUnknown)
	}
	var step uint64
	var doubts []string
	act := nodeapi.Act{Name: nodeapi.SnapshotTake, Body: map[string]string{"name": taken}}
	shot, err := s.Keeper.Snapshot(ctx, act, more, allowed.left,
		func(ctx context.Context) {
			step = s.Log.Last()
			allowed.spend(ctx, func(ctx context.Context) {
				var both sync.WaitGroup
				both.Go(func() { networks, unsaved = s.Networks.Save(ctx) })
				both.Go(func() { plant, uncooled = s.Plant.Save(ctx) })
				both.Wait()
			})
			doubts, _ = s.Log.Doubts()
		})
	if err != nil {
		return nil, err
	}
	if len(shot.Not) > 0 {
		return nil, &Error{Reason: NotJoined, Enclosures: shot.Not}
	}
	if unsaved != nil {
		return nil, unsavedFor(unsaved, NetworkUnknown)
	} else if uncooled != nil {
		return nil, unsavedFor(uncooled, PlantUnknown)
	}
	not := map[string]string{}
	for _, r := range shot.Results {
		if r.Err != nil {
			not[r.Enclosure] = word(r.Err)
		} else if r.Late > 0 {
			not[r.Enclosure] = string(errLate)
		}
	}
	if len(not) > 0 {
		return nil, &Error{Reason: NoSnapshot, Enclosures: not}
	}
	// What went wrong up to the instant may be told of only since, and what was accepted since is in the snapshot all the same.
	since, _ := s.Log.Doubts()
	doubts = append(append([]string{}, doubts...), since...)
	slices.Sort(doubts)
	snap := &Snapshot{Of: s.Of, Site: shot.Saved, Step: step, Doubts: slices.Compact(doubts),
		At: shot.At, Seq: shot.Seq}
	if networks != nil {
		snap.Fabric = &Part{Step: step, State: networks}
	}
	if plant != nil {
		snap.Heat = &Part{Step: step, State: plant}
	}
	snap.Nodes, err = ofEach(ctx, NoSnapshot, shot.Nodes, func(name string, n nodeapi.Node) (Node, error) {
		body, err := nodeapi.Ask(ctx, s.Clock, patience, func(ctx context.Context) (json.RawMessage, error) {
			return n.Taken(ctx, taken)
		})
		if err != nil {
			return Node{}, err
		}
		status, err := nodeapi.Ask(ctx, s.Clock, patience, n.Status)
		is := Node{Roost: status.Roost, Captures: status.Captures, Snapshot: body}
		if s.Plan.Enclosures[name].Attach == "" {
			is.Tyto = s.Tyto
		}
		return is, err
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

// unsavedFor is why the networks or the plant gave nothing. unknown is the word for those of it that do not answer.
func unsavedFor(err error, unknown string) *Error {
	if errors.Is(err, ErrAway) {
		return &Error{Reason: unknown}
	}
	return &Error{Reason: NoSnapshot, Note: err.Error()}
}

// takes says whether the site can take a snapshot that is whole, and that it could become again.
func (s *Site) takes(ctx context.Context) error {
	nodes, err := s.joined()
	if err != nil {
		return err
	}
	scale := s.Timing.Scale()
	if _, err := ofEach(ctx, ScaleRefused, nodes, func(_ string, n nodeapi.Node) (struct{}, error) {
		// A restore pauses the site. A node refuses the scale that it has where it would refuse any.
		err := nodeapi.Tell(ctx, s.Clock, patience, func(ctx context.Context) error { return n.Do(ctx, timing.ScaleAct(scale)) })
		if no := new(nodeapi.Refusal); !errors.As(err, &no) {
			err = nil // the snapshot itself shows a node that does not answer
		}
		return struct{}{}, err
	}); err != nil {
		return err
	}
	_, err = ofEach(ctx, ActScheduled, nodes, func(name string, n nodeapi.Node) (struct{}, error) {
		all, err := nodeapi.Ask(ctx, s.Clock, patience, n.Entries)
		if err == nil && s.foreign(ctx, name, n, all) {
			return struct{}{}, errPending // a node's snapshot would lose it
		}
		return struct{}{}, nil
	})
	return err
}

// across is a node that a part of the site has, and whose clock and schedule that part alone keeps.
type across interface {
	Foreign(ctx context.Context) (bool, error)
	Check(ctx context.Context) error
}

func (s *Site) foreign(ctx context.Context, name string, n nodeapi.Node, all []nodeapi.Entry) bool {
	if its, is := n.(across); is {
		not, err := nodeapi.Ask(ctx, s.Clock, patience, its.Foreign)
		return not && err == nil
	}
	return s.Timing.Foreign(name, all)
}

func (s *Site) check(ctx context.Context, name string, n nodeapi.Node) error {
	if its, is := n.(across); is {
		return its.Check(ctx)
	}
	return s.Timing.Check(ctx, name)
}

// joined is the nodes of all enclosures but those that have none.
func (s *Site) joined() (map[string]nodeapi.Node, error) {
	nodes, not := s.Keeper.Nodes()
	if len(not) > 0 {
		return nil, &Error{Reason: NotJoined, Enclosures: not}
	}
	return nodes, nil
}

// survey finds the nodes that have no snapshot to give, as those take none either, before anything is changed.
func (s *Site) survey(ctx context.Context, nodes map[string]nodeapi.Node) (map[string]nodeapi.Status, error) {
	return ofEach(ctx, NoSnapshot, nodes, func(_ string, n nodeapi.Node) (nodeapi.Status, error) {
		if _, err := nodeapi.Ask(ctx, s.Clock, patience, n.Snapshot); err != nil {
			return nodeapi.Status{}, err
		}
		return nodeapi.Ask(ctx, s.Clock, patience, n.Status)
	})
}

func pending(e nodeapi.Entry) bool { return e.State == nodeapi.Pending }

// Restore makes the site what it was at a snapshot that Read gave, and has it go on at the scale that it has now. What it was
// asked for since and has not come is forgotten. Where it does not reach every node the site is half restored: it stands, nothing
// is told to its nodes, and another Restore is all that ends that. Where the networks do not become what they were, the site goes
// on all the same, and the error says so.
func (s *Site) Restore(ctx context.Context, snap *Snapshot) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	defer func() { <-s.turn }()
	defer s.Becoming()()
	begun := s.Log.Last()
	nodes, err := s.joined()
	if err != nil {
		return err
	}
	networks, plant := snap.Fabric.state(), snap.Heat.state()
	allowed := s.allowance()
	allowed.spend(ctx, func(ctx context.Context) { err = s.Networks.Suits(ctx, networks, snap.Site.Waiting) })
	switch {
	case errors.Is(err, ErrAway):
		return &Error{Reason: NetworkUnknown}
	case errors.Is(err, ErrDown):
		return &Error{Reason: NetworkDown}
	case err != nil:
		return &Error{Reason: OtherNetworks}
	}
	allowed.spend(ctx, func(ctx context.Context) { err = s.Plant.Suits(ctx, plant) })
	switch {
	case errors.Is(err, ErrAway):
		return &Error{Reason: PlantUnknown}
	case err != nil:
		return &Error{Reason: OtherPlant}
	}
	if err := s.suits(ctx, snap, nodes); err != nil {
		return err
	}
	half := s.Keeper.Half()
	if !s.stands {
		s.scale = s.Timing.Scale()
	}
	if err := s.setScale(ctx, 0); err != nil {
		return err
	}
	s.stands = true
	resume := context.WithoutCancel(ctx) // the site is not to stand because its caller gave up
	// Before the Hold, as the nodes are read and told for as long as an updraft hangs. The plant makes no step while the site
	// stands.
	var back func(context.Context)
	allowed.spend(ctx, func(ctx context.Context) { back, err = s.Plant.Become(ctx, plant) })
	if err != nil {
		err = &Error{Reason: PlantUnknown}
		if half == nil {
			return cmp.Or(err, s.goOn(resume))
		}
		return err
	}
	s.Keeper.Hold()
	touched := false
	allowed.spend(ctx, func(ctx context.Context) { err = notReached(s.Keeper.HoldParts(ctx)) })
	if err == nil {
		touched, err = s.become(ctx, allowed, snap, begun, nodes)
	}
	not := &Error{Enclosures: map[string]string{}} // for a site that ended meanwhile
	if err == nil {
		var unlike error
		allowed.spend(resume, func(ctx context.Context) { unlike = s.Networks.Become(ctx, networks) })
		if err = s.goOn(resume); errors.As(err, &not) {
			not.Reason = SiteStands
		} else if err == nil && unlike != nil {
			err = &Error{Reason: NetworksNotRestored}
		}
		return err
	}
	errors.As(err, &not)
	if touched {
		half = not.Enclosures
	}
	s.Keeper.Release(half)
	if !touched {
		allowed.spend(resume, back)
	}
	if half == nil {
		return cmp.Or(err, s.goOn(resume))
	}
	not.Reason = HalfRestored
	return err
}

// notReached is for the enclosures of parts that did not hold, nil for none.
func notReached(enclosures []string) error {
	if len(enclosures) == 0 {
		return nil
	}
	no := &Error{Reason: NotRestored, Enclosures: map[string]string{}}
	for _, name := range enclosures {
		no.Enclosures[name] = string(errNoAnswer)
	}
	return no
}

// goOn has the site go on after a restore, at the scale that it had.
func (s *Site) goOn(ctx context.Context) error {
	err := s.setScale(ctx, s.scale)
	s.stands = err != nil
	return err
}

// suits says whether the nodes that there are can take a snapshot, as far as that can be known before one is changed.
func (s *Site) suits(ctx context.Context, snap *Snapshot, nodes map[string]nodeapi.Node) error {
	not := map[string]string{}
	for name := range snap.Nodes {
		if nodes[name] == nil {
			not[name] = reconcile.Absent
		}
	}
	if len(not) > 0 {
		return &Error{Reason: NotJoined, Enclosures: not}
	}
	statuses, err := s.survey(ctx, nodes)
	if err != nil {
		return err
	}
	for name, n := range snap.Nodes {
		is := statuses[name]
		other := is.Roost != n.Roost
		for capture, digest := range n.Captures {
			// A node lists those that it has served so far.
			has, ok := is.Captures[capture]
			other = other || ok && has != digest
		}
		if other {
			not[name] = string(errOther)
		}
	}
	if len(not) > 0 {
		return &Error{Reason: OtherRoost, Enclosures: not}
	}
	own := maps.Clone(nodes)
	maps.DeleteFunc(own, func(name string, _ nodeapi.Node) bool { _, ok := snap.Nodes[name]; return !ok })
	_, err = ofEach(ctx, NotRestored, own, func(name string, n nodeapi.Node) (struct{}, error) {
		return struct{}{}, nodeapi.Tell(ctx, s.Clock, patience, func(ctx context.Context) error {
			return n.Restorable(ctx, snap.Nodes[name].Snapshot)
		})
	})
	if no := new(Error); errors.As(err, &no) {
		no.Note = s.versions(snap, no.Enclosures)
	}
	return err
}

// versions says by which tyto a snapshot was taken, where one of enclosures has that, as a tyto may refuse what another took.
func (s *Site) versions(snap *Snapshot, enclosures map[string]string) string {
	for _, name := range slices.Sorted(maps.Keys(enclosures)) {
		its := snap.Nodes[name].Tyto
		if its == "" {
			continue
		}
		note := "the snapshot is of tyto " + its
		if s.Tyto != "" && s.Tyto != its {
			note += ", and the nodes run " + s.Tyto
		}
		return note
	}
	return ""
}

// become has every node and then the keeper take what a snapshot has of them. touched is that a node may have changed.
func (s *Site) become(ctx context.Context, allowed *allowance, snap *Snapshot, begun uint64, nodes map[string]nodeapi.Node,
) (touched bool, err error) {
	given := maps.Clone(nodes)
	maps.DeleteFunc(given, func(name string, _ nodeapi.Node) bool { _, ok := snap.Nodes[name]; return !ok })
	// One that missed the pause would run on from its snapshot.
	if _, err := ofEach(ctx, NotRestored, given, func(name string, n nodeapi.Node) (struct{}, error) {
		return struct{}{}, s.check(ctx, name, n)
	}); err != nil {
		return false, err
	}
	s.Keeper.Part()
	var mu sync.Mutex
	restored, err := ofEach(ctx, NotRestored, given, func(name string, n nodeapi.Node) (reconcile.Restored, error) {
		r, was, err := s.give(ctx, n, snap.Nodes[name])
		mu.Lock()
		defer mu.Unlock()
		touched = touched || was
		return r, err
	})
	if err != nil {
		return touched, err
	}
	s.End(slices.Sorted(maps.Keys(snap.Site.Facts.Gone)), func() bool {
		changed := s.Keeper.Restore(snap.Site, snap.Doubts, begun, restored)
		if changed != "" {
			err = &Error{Reason: HalfRestored, Enclosures: map[string]string{changed: string(errMoved)}}
		}
		return changed == ""
	})
	if err == nil {
		allowed.spend(context.WithoutCancel(ctx), func(ctx context.Context) {
			if not := s.Keeper.RestoreParts(ctx, snap.Site, restored); not != nil {
				err = &Error{Reason: HalfRestored, Enclosures: not}
			}
		})
	}
	return true, err
}

// give has a node take its snapshot, and gives the node as it was read after that. A tool may act on it in between. touched is
// that the node did not just refuse.
func (s *Site) give(ctx context.Context, n nodeapi.Node, saved Node) (r reconcile.Restored, touched bool, err error) {
	wait := nudgeWait
	for range gives {
		nudged, err := s.put(ctx, n, saved.Snapshot, wait)
		no := new(nodeapi.Refusal)
		touched = touched || nudged || !errors.As(err, &no)
		if err != nil {
			return r, touched, err
		}
		if nudged {
			// The clock may have moved after the restore, and set something off. What the node waited for is over, and if it was
			// only slow it needs the time.
			wait = patience - nudgeWait
			continue
		}
		if err := s.unschedule(ctx, n); err != nil {
			return r, touched, err
		}
		m, err := nodeapi.Ask(ctx, s.Clock, patience, n.Machine)
		if err != nil {
			return r, touched, err
		}
		// Asked after the machine, the seed vouches for it: a run that is over does not come back.
		status, err := nodeapi.Ask(ctx, s.Clock, patience, n.Status)
		if err != nil {
			return r, touched, err
		}
		return reconcile.Restored{Seed: status.Seed, Machine: m}, touched, nil
	}
	return r, touched, errMoved
}

// put makes one restore of a node, with a nudge each time that it waited so long for it, and says whether there was any. None is
// under way any more when it returns.
func (s *Site) put(ctx context.Context, n nodeapi.Node, snapshot json.RawMessage, wait time.Duration) (nudged bool, err error) {
	over := make(chan struct{})
	var late error
	var wg sync.WaitGroup
	wg.Go(func() {
		for late == nil {
			t := s.Clock.NewTimer(wait)
			select {
			case <-t.C():
				nudged = true
				late = nodeapi.Tell(ctx, s.Clock, patience, func(ctx context.Context) error { return n.Do(ctx, nudge) })
			case <-over:
				t.Stop()
				return
			}
		}
	})
	err = nodeapi.Tell(ctx, s.Clock, patience, func(ctx context.Context) error { return n.Restore(ctx, snapshot) })
	close(over)
	wg.Wait()
	return nudged, cmp.Or(err, late)
}

// unschedule takes back what a node still has to do. A restore leaves that, and it is of a time that has not been.
func (s *Site) unschedule(ctx context.Context, n nodeapi.Node) error {
	all, err := nodeapi.Ask(ctx, s.Clock, patience, n.Entries)
	for _, e := range all {
		if !pending(e) {
			continue
		}
		err = nodeapi.Tell(ctx, s.Clock, patience, func(ctx context.Context) error { return n.Cancel(ctx, e.ID) })
		if no := new(nodeapi.Refusal); errors.As(err, &no) {
			err = nil // somebody else took it back
		}
		if err != nil {
			break
		}
	}
	return err
}

// ofEach is what f gives for each node, many at once. The error is an Error of reason with the word for each that failed, or
// ctx's.
func ofEach[T any](ctx context.Context, reason string, nodes map[string]nodeapi.Node, f func(string, nodeapi.Node) (T, error),
) (map[string]T, error) {
	type gave struct {
		v   T
		err error
	}
	all, not := map[string]T{}, map[string]string{}
	for name, g := range each.In(nodes, atOnce, func(name string, n nodeapi.Node) gave {
		v, err := f(name, n)
		return gave{v, err}
	}) {
		if all[name] = g.v; g.err != nil {
			not[name] = word(g.err)
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(not) > 0 {
		return nil, &Error{Reason: reason, Enclosures: not}
	}
	return all, nil
}
