// SPDX-License-Identifier: BSD-3-Clause

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"time"

	"github.com/sineferro/roost/platform/statekey"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/timing"
)

// minTries is how many reads in a row fail before a node is lost, however long they took: a pause of this process is not one of
// the node.
const minTries = 3

// checkEvery is how often a node's clock is read afresh, in the base clock's time.
const checkEvery = time.Second

// Exited is the value of Lost for a node whose process ended.
const Exited = "exited"

// node is one that joined, from then until it leaves or another takes its place. Its goroutine, follow, alone reads it, writes
// what a read gives, and tells it anything outside of Together. Keeper.mu guards all but what never changes.
type node struct {
	// What it joined with.
	enclosure   string
	api         nodeapi.Node
	incarnation int
	asked       bool            // Newcomer's
	follows     map[string]bool // the machine keys that are of interest
	numbered    map[string]bool // the parts whose numbers all are too
	silent      map[string]bool // those of them whose changes are not told of
	acKeys      []string        // the keys of its targets for AC, one for each of its feeds

	// Its goroutine.
	ctx    context.Context // ends as it leaves or is replaced
	end    context.CancelFunc
	before *node // the one that the enclosure had, whose goroutine ends first
	ended  chan struct{}
	joined chan struct{} // closed once it was read and asked to do what differs, or is lost before that
	missed error         // ErrLost for the second, from then on
	wake   chan struct{}

	// What the last read gave. known is that there was one.
	known    bool
	seed     string
	life     int
	seq      uint64
	last     time.Time                // when the change of that number was, by the node's clock, zero where that is unknown
	state    map[string]nodeapi.Value // of the keys that it follows
	pages    int                      // how many full ones it gave in a row
	lastRead time.Time                // site time
	mark     string                   // of the last read's answer
	unlisted bool                     // the last read was of all of it, and listed no change to know its run by again
	rtt      time.Duration            // how long that took, which the goroutine alone has
	modelled facts.Reading            // what the model was last given of it
	held     facts.Reading            // modelled as it is saved, nil until a save asks. Nobody changes it
	hardware int                      // Powered's

	// Its reads by their number, from 1.
	reads   uint64 // begun
	shownBy uint64 // the last that state is by
	calm    uint64 // the last that left nothing to do, 0 where something was due to the node since

	// Reads that fail.
	failure      error     // of the last read, nil where that was answered
	lost         bool      // it has not answered for so long that nothing of it counts any more
	tries        int       // failed since the last that did not
	tokenDenied  bool      // the last failed for the token
	tokenRefused bool      // it is lost for that
	answeredAt   time.Time // by the base clock
	refused      int       // in a row, of those, that found nothing at its address
	refusedAt    time.Time // by the base clock, the first of them

	// What it is told.
	errands   map[string]*errand // by key
	fed       map[string]string  // what it said last of each feed, where it has several, since it began. It shows none of it
	begins    int                // how often that was forgotten
	alone     map[string]bool    // the keys that it refused in this run and life. Each is an act of its own, as one fails for all
	contested bool               // somebody else has other targets for it
	slots     map[string]*slot   // by part, those of its cards
	given     []given            // to the card that it is itself, in their order, and not read yet
	gave      uint64             // the read that was under way when the last act that may have done so was over
	awaits    bool               // as it was last read, a card of it was yet to be read
	acts      int                // under way, those of its own API too. While there are any its failures are not judged

	// The acts of its own API that begin another life, which is then no failure.
	levels  int    // under way
	leveled uint64 // the read that was under way when the last of them was over, which may not show it
}

// of says whether a machine key is of interest.
func (n *node) of(key string) bool {
	if n.follows[key] || len(n.numbered) == 0 {
		return n.follows[key]
	}
	part, _, _ := statekey.Key(key).Identity()
	return n.numbered[part]
}

// is gives its state as an Enclosure's. It requires Keeper.mu.
func (n *node) is() string {
	switch {
	case n.lost && n.tokenRefused:
		return TokenRefused
	case n.lost:
		return Lost
	case n.known:
		return Joined
	}
	return Joining
}

// joinOver says how its joining ended, of which only the first counts.
func (n *node) joinOver(err error) {
	select {
	case <-n.joined:
	default:
		n.missed = err
		close(n.joined)
	}
}

// Newcomer is a node that joins, as the given run of an enclosure's.
type Newcomer struct {
	Enclosure   string
	API         nodeapi.Node
	Incarnation int
	Asked       bool // an operator asked for the run, who knows then that it is another
}

// Join has the keeper follow nodes, each in place of the one that its enclosure had. Those that are to be up together join in one
// call: a link is left alone until both of its ends that join were read, and a node is not done until the cards in it that
// join were. It returns once each node was read and asked to do what differs, whatever it made of that, for which Run must go, or
// with ErrLost or ErrLeft for those that were not, or with ctx's error. The nodes have joined with any of these.
func (k *Keeper) Join(ctx context.Context, all ...Newcomer) error {
	read, err := k.Add(all...)
	if err != nil {
		return err
	}
	return read(ctx)
}

// Add is Join for who cannot wait yet: that is what read does.
func (k *Keeper) Add(all ...Newcomer) (read func(context.Context) error, err error) {
	for _, c := range all {
		if _, ok := k.site.Enclosures[c.Enclosure]; !ok {
			return nil, ErrUnknown
		}
	}
	nodes := make([]*node, len(all))
	k.mu.Lock()
	for i, c := range all {
		nodes[i] = k.enroll(c)
	}
	if k.above.cut() {
		k.above.begun = true
	}
	k.mu.Unlock()
	poke(k.stir)
	return func(ctx context.Context) error { return k.awaitRead(ctx, nodes) }, nil
}

// Await returns once the node of an enclosure was read, as Join does, and gives ErrLost for one that does not answer by now.
func (k *Keeper) Await(ctx context.Context, enclosure string) error {
	k.mu.Lock()
	n := k.nodes[enclosure]
	k.mu.Unlock()
	if n == nil {
		return ErrLeft
	}
	if err := k.awaitRead(ctx, []*node{n}); err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if n.is() != Joined {
		return ErrLost
	}
	return nil
}

// awaitRead returns once each node was read, or will not be.
func (k *Keeper) awaitRead(ctx context.Context, nodes []*node) error {
	var errs []error
	for _, n := range nodes {
		select {
		case <-n.joined:
			errs = append(errs, n.missed)
		case <-ctx.Done():
			return ctx.Err()
		case <-n.ctx.Done():
			errs = append(errs, ErrLeft)
		case <-k.ended:
			return ErrEnded
		}
	}
	return errors.Join(errs...)
}

// enroll requires k.mu.
func (k *Keeper) enroll(c Newcomer) *node {
	n := &node{enclosure: c.Enclosure, api: c.API, incarnation: c.Incarnation, asked: c.Asked, follows: map[string]bool{},
		numbered: map[string]bool{}, silent: map[string]bool{},
		ended: make(chan struct{}), joined: make(chan struct{}), wake: make(chan struct{}, 1),
		state: map[string]nodeapi.Value{}, answeredAt: k.base.Now(),
		errands: map[string]*errand{}, fed: map[string]string{}, alone: map[string]bool{}}
	n.ctx, n.end = context.WithCancel(context.Background())
	n.follows[k.bmcOutKey(c.Enclosure)], n.silent[k.bmcOutKey(c.Enclosure)] = true, true
	for _, key := range k.keys[c.Enclosure] {
		n.follows[key] = true
		delete(n.silent, key)
	}
	for key, t := range k.wants[c.Enclosure] {
		n.follows[key] = true
		if t.of == ofAC {
			n.acKeys = append(n.acKeys, key)
			n.follows[keyPower] = true
		}
		for _, other := range t.beside() {
			n.follows[other] = true
			n.silent[other] = true
		}
	}
	for _, held := range k.cards[c.Enclosure] {
		n.numbered[held.part] = true
		n.follows[absentKey(held.part)], n.silent[absentKey(held.part)] = true, true
	}
	if part := k.cardPart(c.Enclosure); part != "" {
		n.numbered[part] = true
	}
	for _, key := range []string{k.shareKey(c.Enclosure), k.perstKey(c.Enclosure)} {
		if key != "" {
			n.follows[key] = true
		}
	}
	k.followEdge(n)
	if n.before = k.last[c.Enclosure]; n.before != nil {
		n.before.end()
	}
	k.nodes[c.Enclosure], k.last[c.Enclosure] = n, n
	k.below.changed(c.Enclosure)
	k.starting = append(k.starting, n)
	return n
}

// Leave has the keeper forget an enclosure's node. Of what was read of it, whether it delivers stands.
func (k *Keeper) Leave(enclosure string) {
	now := k.timing.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	n := k.nodes[enclosure]
	if n == nil {
		return
	}
	n.end()
	delete(k.nodes, enclosure)
	k.below.changed(enclosure)
	k.drop(enclosure, now)
}

// follow is a node's goroutine: it reads the node when that says that something happened, when woken, and at the keeper's pace
// while there is something to do, until the node leaves or ctx ends.
func (k *Keeper) follow(ctx context.Context, n *node) {
	defer close(n.ended)
	if n.before != nil {
		<-n.before.ended // or its Leave would undo this one's Join
		n.before = nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(n.ctx, cancel)()
	defer k.timing.Leave(n.enclosure)
	checked := k.base.Now()
	for ctx.Err() == nil {
		if !k.enter() {
			k.sleep(ctx, k.pace.Every, n.wake)
			continue
		}
		more := k.pass(ctx, n)
		k.passed()
		if !more {
			k.checkClock(ctx, n, &checked)
			if !k.sleep(ctx, k.pace.Every, n.wake) {
				k.rest(ctx, n, &checked)
			}
		}
	}
}

// checkClock has timing look at a node's clock where that is due.
func (k *Keeper) checkClock(ctx context.Context, n *node, checked *time.Time) {
	if now := k.base.Now(); now.Sub(*checked) >= checkEvery && !k.failing(n) {
		*checked = now
		// What it finds it tells itself, and a node that gave no answer gives the next read none either.
		if err := k.timing.Check(ctx, n.enclosure); errors.Is(err, timing.ErrNotJoined) {
			_ = k.timing.Join(ctx, n.enclosure, n.api) // it refused the scale, and may take it by now
		}
	}
}

// pass reads the node once and tells it what differs. more says that the node has more to give at once.
func (k *Keeper) pass(ctx context.Context, n *node) (more bool) {
	k.mu.Lock()
	n.reads++
	k.mu.Unlock()
	r, err := k.look(ctx, n)
	if err == nil {
		orders := k.take(n, r)
		if r.more() {
			return true
		}
		k.carryOut(ctx, n, orders)
	}
	switch {
	case ctx.Err() != nil:
	case err != nil:
		k.unanswered(n, err)
	case !n.awaits:
		n.joinOver(nil)
	}
	return false
}

// failing says whether a node is on its way to be lost. A look at its clock would hold up the reads that say so.
func (k *Keeper) failing(n *node) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return n.tries > 0 && !n.lost
}

// limit is how long a node has for one request: it is not to take up all the time that it has.
func (k *Keeper) limit() time.Duration { return k.pace.Limit / minTries }

// refused says whether the system found nothing at a node's address, which it says at once: the port is closed, or the unix
// socket is gone or nobody listens at it.
func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT)
}

// unanswered makes a node lost that has not answered for as long as the pace has it. One that had joined and is refused three
// times in a row has ended, and one that refuses the token has answered: neither needs such time.
func (k *Keeper) unanswered(n *node, err error) {
	now, base := k.timing.Now(), k.base.Now()
	k.mu.Lock()
	defer k.mu.Unlock()
	n.failure = err
	if denied := errors.Is(err, nodeapi.ErrToken); denied != n.tokenDenied {
		n.tokenDenied, n.tries = denied, 0
	}
	if n.tokenDenied {
		n.answeredAt = base
	}
	n.tries++
	switch {
	case !refused(err):
		n.refused = 0
	case n.refused == 0:
		n.refused, n.refusedAt = 1, base
	default:
		n.refused++
	}
	// Over two paces at the least, however often it was woken: one that is being restarted has that long to be back.
	gone := n.known && n.refused >= minTries && base.Sub(n.refusedAt) >= (minTries-1)*k.pace.Every
	known := n.lost && n.tokenRefused == n.tokenDenied
	early := !gone && (n.tries < minTries || !n.tokenDenied && base.Sub(n.answeredAt) < k.pace.Limit)
	if known || early || k.nodes[n.enclosure] != n {
		return
	}
	k.below.changed(n.enclosure)
	e := events.Event{At: now, Kind: events.Lost, Enclosure: n.enclosure}
	if n.tokenDenied {
		e.Value = TokenRefused
	}
	k.log.Append(e)
	was := n.lost
	n.lost, n.tokenRefused = true, n.tokenDenied
	n.joinOver(fmt.Errorf("%w: %s: %w", ErrLost, n.enclosure, err))
	if !was {
		k.drop(n.enclosure, now)
	}
}
