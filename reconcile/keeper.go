// SPDX-License-Identifier: BSD-3-Clause

// Package reconcile keeps every node of a site as the shared facts say, and the facts as the nodes say.
//
// Keeper has the model of the facts. Out of it follow the targets: what each key of each node should hold. A target becomes
// another by an act of somebody (act.go) or by what a node was read to hold (model.go), and then its node is due to be told:
//
//   - together with all others, at one instant that is far enough ahead for each of them: Run lets go of the acts whose instant
//     nears, and of what follows from readings, and timing has the nodes do them.
//   - alone, by the node's own goroutine after a read (read.go, repair.go): what a node that is new has yet to be told, what it
//     missed, and what somebody changed there behind the site's back.
//
// What is under way for one key of one node is an errand (errand.go), which goes through these:
//
//	holds its target -> due together -> on its way -> landed    -> holds its target
//	                                 -> due alone  -> said done -> holds its target, or is stuck
//	                                               -> no reply  -> is told again
//	                                               -> said no
//
// A node that is told directly may refuse, which stands until its run, life or target is another, or say that it did what it then
// does not hold: it is stuck, and is left alone until the key changes. While an act is on its way, or landed too late for the
// last read to show it, the key is unseen, and nobody judges it.
//
// A node is joining until it is first read, then joined, and lost while it does not answer or does not take the token. Each has
// one goroutine from when it joins until it leaves, and the next node of the enclosure waits for that to end.
//
// The gate (gate.go) says what must not go on at once: two acts of one instant, an act and a change of scale, and anything at all
// and a Hold. What is kept for the next run (kept.go) is saved before a node is told of an act. A site comes to rest where each
// of its nodes is calm: its last read left nothing to do.
package reconcile

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/timing"
)

// Timing is the site's time over its nodes, as far as a Keeper needs it. Only Join, Check, SetScale and Together may wait for a
// node, and Until waits for its instant. Site is zero for a node that has not joined, as one that refused to.
type Timing interface {
	Join(ctx context.Context, enclosure string, n nodeapi.Node) error
	Check(ctx context.Context, enclosure string) error
	Leave(enclosure string)
	Now() time.Time
	Scale() float64
	SetScale(ctx context.Context, scale float64) error
	Site(enclosure string, at time.Time) (site time.Time, within time.Duration)
	Together(ctx context.Context, at time.Time, acts map[string][]nodeapi.Act) []timing.Result
	Lead(acts int) time.Duration
	Until(ctx context.Context, at time.Time) error
	Found() map[string]timing.Found
}

// Pace is how often a node is read while there is something to do there, and how long one may not answer before it is lost.
// It is lost up to 10 s later than that where a look at its clock was under way. Both are of the base clock, and zero is for
// DefaultPace's. A program has that one, and only tests another.
type Pace struct{ Every, Limit time.Duration }

// DefaultPace is the Pace of a site that asks for none.
var DefaultPace = Pace{Every: 100 * time.Millisecond, Limit: 5 * time.Second}

// Why a Join or a Cancel came to nothing. What is wrong with an act is one of the errors of facts.
var (
	ErrUnknown = errors.New("reconcile: the site has no such enclosure")
	// ErrNoFeed is an enclosure that is to be pulled, and whose kind, or that of one in it, names no feed: its node would keep
	// its AC.
	ErrNoFeed = errors.New("reconcile: the kind of the enclosure names no feed")
	ErrLeft   = errors.New("reconcile: the node left before it was read")
	ErrLost   = errors.New("reconcile: the node did not answer")
	ErrEnded  = errors.New("reconcile: the site no longer runs")
	ErrNoAct  = errors.New("reconcile: there was no such act")
	ErrOver   = errors.New("reconcile: the act does not wait any more, or is the end of a move")
	// ErrOtherPart is a plug that is to go to a port of another part of the site.
	ErrOtherPart = errors.New("reconcile: the port is of another part of the site")
)

// Keeper owns the model of a site's facts and follows its nodes. It is safe for concurrent use.
type Keeper struct {
	// What New and Inside give it. None of it changes once it runs.
	site     *site.Site
	timing   Timing
	log      *events.Log
	base     clock.Clock
	pace     Pace
	networks Networks            // nil for none
	keys     map[string][]string // by enclosure, the keys that the model reads
	sources  map[string][]string // by the key of a bus, the enclosures that it needs, by enclosure those that its
	// buses need, and by the key of what a feed or bus gives those that give to it and take from it
	standIns map[string][]string   // State's
	cards    map[string][]occupant // by enclosure, those that are parts of it
	edges    map[string][]string   // by enclosure, the keys that tell the site's plant what it does, none without a plant
	most     int                   // the acts for all keys of the enclosure that takes most of them, where its node refused none

	// How its goroutines wake each other.
	ended chan struct{} // closed once Run is over
	stir  chan struct{} // Run has something new to look at
	dirt  chan struct{} // what is kept may have changed
	moved chan struct{} // what a node should hold may have changed by what did not come from it

	// mu guards all that follows, and the nodes in it. It is never held over a call to a node, to a network or to save. What the
	// keeper tells the log of a change it tells under mu, so that the order of the log is that of the changes.
	mu sync.Mutex

	model    *facts.Model
	inputs   map[string][]Input           // Give's
	turn     uint64                       // Edge's
	wants    map[string]map[string]target // by enclosure and machine key, what follows from the model
	powerAt  map[string]instant           // by enclosure, when its power, delivery or hold of PERST last changed
	told     map[fact]instant             // when each fact that the log was told of last changed
	news     map[string]instant           // by enclosure, the readings that settleReadings has yet to follow
	cabled   chan struct{}                // closed and replaced where Cables may be others
	refusers map[*node]bool               // those that refused something, for the lead. It forgets them as it finds none in them

	// What Edge and Cables gave last.
	edge    map[string]facts.Reading
	powered map[string]Powered

	nodes    map[string]*node
	last     map[string]*node     // the last to join, whether or not it left
	hardware map[string]*hardware // by enclosure that is a part of another, once it said a serial number
	starting []*node              // Run has yet to follow them
	changed  []changed            // Run has yet to have the nodes told
	over     bool                 // Run does neither any more

	gate    gate
	waiting queue
	begun   []Waiting         // those that have a number and are under way. A snapshot and the next run would do them twice
	lastID  int               // of an act that waits or did
	unsent  bool              // an errand is due together
	parting bool              // the nodes are being given their parts of a snapshot
	half    map[string]string // what is wrong with each node that a restore did not reach, for which all are only read, or nil
	lines   lines

	above *above                  // of a site that is cut into parts, nil for any other
	below *below                  // of a part of one, nil for any other
	turns []func(context.Context) // what brings the nodes of a part to each line that it was told

	troubles troubles

	save     func(Kept) error // Keep's, nil for none
	unkept   bool             // the last save failed
	saves    []time.Duration  // how long each of the lastSaves took, by the base clock
	cutShort bool             // what a node made of an act is not known, as the site ended

	beside uint64 // how often Store was asked for

	storing      chan struct{} // held by the one save under way. It is taken before mu, never after it
	stored       Kept          // the last, under storing
	storedBeside uint64        // what beside was then, under storing
}

// New is the keeper of a site with no node yet. The model is the keeper's from now on.
func New(s *site.Site, m *facts.Model, t Timing, log *events.Log, base clock.Clock, pace Pace) *Keeper {
	pace = Pace{cmp.Or(pace.Every, DefaultPace.Every), cmp.Or(pace.Limit, DefaultPace.Limit)}
	k := &Keeper{site: s, timing: t, log: log, base: base, pace: pace, keys: m.Keys(), sources: map[string][]string{},
		standIns: standIns(s, nil), cards: cardsOf(s), edges: edgesOf(s),
		ended: make(chan struct{}), stir: make(chan struct{}, 1), dirt: make(chan struct{}, 1), moved: make(chan struct{}, 1),
		storing: make(chan struct{}, 1),
		model:   m, wants: map[string]map[string]target{}, powerAt: map[string]instant{},
		told: map[fact]instant{}, news: map[string]instant{}, cabled: make(chan struct{}),
		refusers: map[*node]bool{}, edge: map[string]facts.Reading{}, powered: map[string]Powered{},
		nodes: map[string]*node{}, last: map[string]*node{}, hardware: map[string]*hardware{}, troubles: newTroubles(),
		lines: lines{last: map[string]<-chan struct{}{}}}
	k.gate.eased = sync.NewCond(&k.mu)
	k.waiting.changed = func() {
		poke(k.stir)
		poke(k.dirt)
		k.gate.eased.Broadcast()
	}
	log.OnDoubt(func() { poke(k.dirt) })
	for name, b := range s.Buses {
		k.sources[facts.KeyBus+name] = b.From
		k.sources[facts.KeyBusOver+name] = slices.Clone(b.From)
	}
	for name, e := range s.Enclosures {
		for _, from := range e.From {
			k.sources[name] = append(k.sources[name], k.sources[facts.KeyBus+from]...)
			over := facts.KeyFeedOver + from
			if _, is := s.Buses[from]; is {
				over = facts.KeyBusOver + from
			}
			k.sources[over] = append(k.sources[over], name)
		}
		k.wants[name] = k.targets(name)
		var all []order
		for _, key := range inOrder(k.wants[name]) {
			all = append(all, order{key: key, target: k.wants[name][key]})
		}
		acts := len(groups(all, nil))
		if s.TellsPerst(name) {
			acts++ // which is no target yet
		}
		k.most = max(k.most, acts)
	}
	return k
}

// Run follows the nodes and does the acts that wait, until ctx ends. It is called once, and when it returns no goroutine of the
// keeper is left.
func (k *Keeper) Run(ctx context.Context) {
	var wg sync.WaitGroup
	defer close(k.ended)
	defer wg.Wait()
	tell := func(all []changed) {
		for _, c := range all {
			wg.Go(func() {
				k.together(ctx, c.at, c.all, nil)
				k.wordOver(c.word)
			})
		}
	}
	defer func() {
		k.mu.Lock()
		k.over = true
		left := k.changed
		k.mu.Unlock()
		tell(left) // which gives them up
	}()
	turned := make(chan struct{}) // once the nodes go by all lines that came before
	close(turned)
	wg.Go(func() { k.storeChanges(ctx) })
	wg.Go(func() { k.watchMoves(ctx) })
	for ctx.Err() == nil {
		k.mu.Lock()
		starting, changed, turns := k.starting, k.changed, k.turns
		k.starting, k.changed, k.turns = nil, nil, nil
		k.mu.Unlock()
		if len(turns) > 0 {
			before := turned
			after := make(chan struct{})
			turned = after
			wg.Go(func() {
				defer close(after)
				<-before
				for _, turn := range turns {
					turn(ctx)
				}
			})
		}
		tell(changed)
		for _, n := range starting {
			wg.Go(func() { k.follow(ctx, n) })
		}
		at, all, acts, wait := k.ripe()
		if wait >= 0 {
			k.sleep(ctx, wait, k.stir)
			continue
		}
		// The facts have changed here and in order. Only what the nodes are told may overlap.
		wg.Go(func() { k.together(ctx, at, all, onFacts(acts)) })
		for _, w := range acts {
			switch {
			case w.Network != nil:
				k.mu.Lock()
				turn := k.lineUp(w.Network.Network)
				k.mu.Unlock()
				wg.Go(func() { _ = k.doFault(ctx, w, turn) }) // an event tells why not
			case w.Operator != nil:
				wg.Go(func() { k.doOperator(ctx, at, w, false) })
			}
		}
	}
}

// sleep returns after d of the base clock, 0 for never, or when woken, which it says, or ctx ends.
func (k *Keeper) sleep(ctx context.Context, d time.Duration, wake <-chan struct{}) (woken bool) {
	var over <-chan time.Time
	if d > 0 {
		t := k.base.NewTimer(d)
		defer t.Stop()
		over = t.C()
	}
	select {
	case <-over:
	case <-wake:
		return true
	case <-ctx.Done():
	}
	return false
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
