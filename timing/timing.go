// SPDX-License-Identifier: BSD-3-Clause

// Package timing is the site's time over its nodes: one scale for all of them, and acts that they do at one instant.
package timing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/each"
	"github.com/sineferro/parliament/site"
)

var (
	// ErrScale is a scale that no site goes at.
	ErrScale = errors.New("timing: a scale is 0, or from 0.001 to 60")
	// ErrNotJoined is an enclosure that has not joined, or has left. It is a nodeapi.ErrNoAnswer too.
	ErrNotJoined = fmt.Errorf("timing: the enclosure has not joined: %w", nodeapi.ErrNoAnswer)
)

// RefusedError is a node that refused a change of the site's scale.
type RefusedError struct {
	Enclosure string
	Refusal   *nodeapi.Refusal
}

func (e *RefusedError) Error() string { return "timing: " + e.Enclosure + ": " + e.Refusal.Error() }

func (e *RefusedError) Unwrap() error { return e.Refusal }

// All of these are of the base clock.
const (
	tries     = 5                    // the readings of a node's clock of which the best counts
	steadied  = 3                    // the looks in a row at which a node was as it should be, before one reading will do
	patience  = 2 * time.Second      // how long a node has to answer one request, or to do an act once it is due
	settling  = tries * patience     // what a Join or a Check has in all
	poll      = 5 * time.Millisecond // between the first two looks at whether a node did an act that is due
	maxPoll   = 80 * float64(time.Millisecond)
	grace     = 100 * time.Millisecond // how long after its due time an act is still in time: a loaded machine takes that
	minLead   = 100 * time.Millisecond // what a loaded machine takes to reach many nodes
	maxLead   = 250 * time.Millisecond // so that one slow node does not hold back what the others do
	maxSend   = time.Second            // what sending many acts to one node may add to that
	leadTrips = 3                      // the lead in round trips
	atOnce    = 8                      // the acts that are being sent to one node
)

// Timing is the site's time over its nodes. It is safe for concurrent use.
//
// Site time is in UTC. It is counted from the base clock alone, so no node moves it, and it never goes back. A node's clock is
// never set: how far it is off is kept, with the history of it.
//
// SetScale waits for the acts that Together has under way, and for each Join and Check, and those that come after it wait for
// SetScale. An act whose instant is further off than the longest Lead is not under way: Together holds it and sends it
// when its time is near, so SetScale does not wait for it, no node's schedule holds it over a change of scale, and the instant is
// met at whatever scale the site then goes. Now, Scale, Lead and Site wait for nothing.
type Timing struct {
	base   clock.Clock
	origin time.Time
	tell   func(events.Event)
	parts  Parts // nil for a site that has none

	mu       sync.Mutex
	course   course
	least    time.Time // the time does not go back before it, as Follow says
	members  map[string]*member
	far      float64 // what it takes to reach the slowest member that answers, unless stale
	stale    bool
	found    map[string]found
	busy     int  // the calls under way that no change of scale may cross
	changing bool // a change of scale is under way, or waits for busy to be 0
	moved    chan struct{}
}

// member is a node that joined. All but sem is held under Timing.mu.
type member struct {
	enclosure string
	sem       chan struct{} // held by the one Join or Check that is under way
	api       nodeapi.Node
	seed      string
	given     []float64      // the scales that it may be at by our doing
	kept      *float64       // the scale that it did not take though it said so, as was told
	trips     [tries]float64 // the round trips of its last readings
	trip      float64        // the longest of them
	next      int            // where in trips the next goes
	steady    int            // the looks in a row, up to steadied, that found it as it should be
	lost      bool
	asked     []time.Time // the instants of the last acts for its schedule, by its clock
	history
}

// Found is the scale that a run of a node was at before it joined.
type Found struct {
	Seed  string  `json:"seed"`
	Scale float64 `json:"scale"`
}

// found is a Found for as long as nothing else is its enclosure's. api is nil until the node joins.
type found struct {
	Found
	api nodeapi.Node
}

// New is a site without nodes, whose time starts at start, or at the base clock's now for a zero one, and goes at scale. tell
// is called from several goroutines, and may call Timing.
func New(base clock.Clock, start time.Time, scale float64, tell func(events.Event)) *Timing {
	origin := base.Now()
	if start.IsZero() {
		start = origin
	}
	return &Timing{base: base, origin: origin, tell: tell, course: course{{site: start.Round(0).UTC(), scale: scale}},
		members: map[string]*member{}, far: float64(minLead), found: map[string]found{}, moved: make(chan struct{})}
}

func (t *Timing) now() float64 { return float64(t.base.Now().Sub(t.origin)) }

// Now is site time.
func (t *Timing) Now() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return maxTime(t.course.site(t.now()), t.least)
}

// Scale is how fast site time goes, 0 while it stands. While a pause ends it is the smallest scale there is, by which the nodes
// are told.
func (t *Timing) Scale() float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scale()
}

func (t *Timing) scale() float64 {
	now := t.now()
	for _, s := range slices.Backward(t.course) {
		if s.base <= now {
			return s.scale
		}
	}
	return t.course[0].scale
}

// Lead is the site time that Together needs ahead of an instant: three times the longest round trip last measured to a node
// that answers, but at least 100 ms and at most 250 ms of the base clock, and what it takes to send that many acts to one node,
// at most 1 s. A node too slow for that is late.
func (t *Timing) Lead(acts int) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return time.Duration(t.ahead(acts) * t.scale())
}

// ahead is Lead by the base clock.
func (t *Timing) ahead(acts int) float64 {
	reach := t.reach()
	return min(reach, float64(maxLead)) + min(reach/leadTrips*float64(max(acts-1, 0))/atOnce, float64(maxSend))
}

// reach is what it takes to reach the slowest node. It goes over them only once the slowest is no longer what it was.
func (t *Timing) reach() float64 {
	if t.stale {
		t.far, t.stale = float64(minLead), false
		for _, m := range t.members {
			t.far = max(t.far, m.needs())
		}
	}
	return t.far
}

// needs is what it takes to reach m, which counts for nothing while it does not answer.
func (m *member) needs() float64 {
	if m.lost {
		return 0
	}
	return leadTrips * m.trip
}

// weighed takes in what it takes to reach m now, which was was before. It requires t.mu.
func (t *Timing) weighed(m *member, was float64) {
	if t.members[m.enclosure] != m {
		return
	}
	switch is := m.needs(); {
	case is >= t.far:
		t.far = is
	case was >= t.far && is < was:
		t.stale = true
	}
}

// Site is the site time of an instant of a node's clock, by what held then, and how far that may be off to either side. It
// holds back to the node's Join, or over the last 500 changes of its scale where there were more. Both are zero for an
// enclosure that has not joined.
func (t *Timing) Site(enclosure string, at time.Time) (site time.Time, within time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	m := t.members[enclosure]
	if m == nil {
		return time.Time{}, 0
	}
	return t.course.within(m.base(at))
}

// Join brings a node to the site's scale and takes its offset. It is to be called again after a new run of the node, whose
// clock is another one, or a new life. Where it fails, an enclosure that had not joined still has not, and one that had is asked
// through n from then on. A node that says that it took the scale and did not is told as events.Refused, once for each scale, and
// joins all the same.
func (t *Timing) Join(ctx context.Context, enclosure string, n nodeapi.Node) error {
	return nodeapi.Tell(ctx, t.base, settling, func(ctx context.Context) error { return t.join(ctx, enclosure, n) })
}

func (t *Timing) join(ctx context.Context, enclosure string, n nodeapi.Node) error {
	if err := t.enter(ctx); err != nil {
		return err
	}
	defer t.leave()
	t.mu.Lock()
	m := t.members[enclosure]
	if m == nil {
		m = &member{enclosure: enclosure, sem: make(chan struct{}, 1)}
	}
	t.mu.Unlock()
	if err := m.lock(ctx); err != nil {
		return err
	}
	defer m.unlock()
	t.mu.Lock()
	m.api, m.steady = n, 0
	t.mu.Unlock()
	if err := t.settle(ctx, m); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.members[enclosure] = m
	t.weighed(m, 0)
	return nil
}

// Leave forgets a node and its history. The node goes on as it is.
func (t *Timing) Leave(enclosure string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if m := t.members[enclosure]; m != nil && m.needs() >= t.far {
		t.stale = true
	}
	delete(t.members, enclosure)
}

// Found is, by enclosure, the scales that GiveBack has yet to set.
func (t *Timing) Found() map[string]Found {
	t.mu.Lock()
	defer t.mu.Unlock()
	all := map[string]Found{}
	for name, f := range t.found {
		all[name] = f.Found
	}
	return all
}

// Remember has GiveBack go by what the Found of an earlier Timing gave, for a node that is still in the same run when it joins.
func (t *Timing) Remember(all map[string]Found) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for name, f := range all {
		t.found[name] = found{Found: f}
	}
}

// GiveBack sets the node that joined last for an enclosure to the scale at which it was found then, whether or not it left. It is
// for a node that goes on without the site, once nothing else is under way for it.
func (t *Timing) GiveBack(ctx context.Context, enclosure string) error {
	t.mu.Lock()
	f := t.found[enclosure]
	t.mu.Unlock()
	if f.api == nil {
		return nil
	}
	m := &member{api: f.api}
	c, err := nodeapi.Ask(ctx, t.base, patience, t.node(m).Clock)
	if err == nil && c.Scale != f.Scale {
		err = t.do(ctx, m, ScaleAct(f.Scale))
	}
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.found, enclosure) // it may be changed from now on, and is that when it joins again
	return nil
}

// Check reads a node's clock afresh. A node at another scale than the site's is put right, and unless it missed a change of
// SetScale or is a new run, that is told as events.ForeignScale. While SetScale is under way it does nothing and returns at once,
// as that reads each clock itself, and may take long. A node that has been as it should be for a few looks is read once, until
// it is not, and another five times.
func (t *Timing) Check(ctx context.Context, enclosure string) error {
	t.mu.Lock()
	if t.changing {
		t.mu.Unlock()
		return nil
	}
	t.busy++
	m := t.members[enclosure]
	t.mu.Unlock()
	defer t.leave()
	if m == nil {
		return ErrNotJoined
	}
	if err := m.lock(ctx); err != nil {
		return err
	}
	defer m.unlock()
	err := nodeapi.Tell(ctx, t.base, settling, func(ctx context.Context) error {
		if ok, err := t.glance(ctx, m); ok || err != nil {
			return err
		}
		return t.settle(ctx, m)
	})
	if err != nil {
		t.unsteady(m)
	}
	if ctx.Err() == nil {
		t.reached(m, err)
	}
	return err
}

// SetScale changes the scale of the site and of every node at one instant; 0 pauses. It first asks every node, and where one
// refuses, as one with a guest does, nothing changes and the error holds a RefusedError of each. From then on the change is
// carried through, even where ctx ends. A node that it does not reach is told as events.Missed, or as events.Refused where it
// refuses after all, and holds up neither the site nor the others: the next Join or Check puts it right.
func (t *Timing) SetScale(ctx context.Context, scale float64) error {
	if scale != 0 && !(scale >= site.MinScale && scale <= site.MaxScale) {
		return ErrScale
	}
	if err := t.exclude(ctx); err != nil {
		return err
	}
	defer t.include()
	old := t.Scale()
	if scale == old {
		return nil
	}

	all := t.joined()
	var others []error // of the parts
	var wg sync.WaitGroup
	if t.parts != nil {
		wg.Go(func() { others = t.parts.Check(ctx) })
	}
	errs := each.Of(all, len(all), func(m *member) error { return t.would(ctx, m, old) })
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := errors.Join(append(refusals(all, errs), others...)...); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	turning := t.answering(all, errs, scale)
	if old == 0 {
		// Nothing falls due while the clocks stand, so they creep first: what the nodes differ by then is next to nothing.
		t.turnSite(t.now(), site.MinScale)
		turning = t.answering(turning, each.Of(turning, len(turning), func(m *member) error { return t.settle(ctx, m) }), scale)
	}
	t.mu.Lock()
	at := t.now() + t.reach()
	if t.parts != nil {
		at = max(at, t.now()+float64(t.parts.Lead()))
	}
	t.mu.Unlock()
	t.turnSite(at, scale)
	t.answering(turning, each.Of(turning, len(turning), func(m *member) error { return t.turnNode(ctx, m, at, scale) }), scale)
	return t.sleep(ctx, at)
}

// exclude waits until no change of scale and nothing that none may cross is under way, and holds both off until include.
func (t *Timing) exclude(ctx context.Context) error {
	if err := t.await(ctx, func() (bool, float64) {
		free := !t.changing
		t.changing = true
		return free, 0
	}); err != nil {
		return err
	}
	if err := t.await(ctx, func() (bool, float64) { return t.busy == 0, 0 }); err != nil {
		t.include()
		return err
	}
	return nil
}

func (t *Timing) include() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.changing = false
	t.signal()
}

// would asks a node whether it takes a change of scale: it refuses the scale that it has where it would refuse any.
func (t *Timing) would(ctx context.Context, m *member, scale float64) error {
	if err := t.settle(ctx, m); err != nil {
		return err
	}
	return t.do(ctx, m, ScaleAct(scale))
}

func refusals(all []*member, errs []error) (no []error) {
	for i, m := range all {
		if refusal := new(nodeapi.Refusal); errors.As(errs[i], &refusal) {
			no = append(no, &RefusedError{m.enclosure, refusal})
		}
	}
	return no
}

// answering is those of ms that had no error. It tells of the others, which do not turn to scale.
func (t *Timing) answering(ms []*member, errs []error, scale float64) []*member {
	var ok []*member
	for i, m := range ms {
		t.reached(m, errs[i])
		if errs[i] == nil {
			ok = append(ok, m)
			continue
		}
		kind := events.Missed
		if no := new(nodeapi.Refusal); errors.As(errs[i], &no) {
			kind = events.Refused
		}
		t.told(m, kind, setScale, scale)
	}
	return ok
}

func (t *Timing) turnSite(b, scale float64) {
	t.mu.Lock()
	t.course = t.course.turn(b, scale)
	t.signal() // for Until
	t.mu.Unlock()
	if t.parts != nil {
		t.parts.Go(t.Line())
	}
}

// turnNode has the node change its scale when the base clock reads b, and takes its offset after that. A node that did not do
// it in time is put right.
func (t *Timing) turnNode(ctx context.Context, m *member, b, scale float64) error {
	t.mu.Lock()
	m.given = append(m.given, scale)
	l := *m.last()
	m.turn(l.node(b), b, scale) // for what is read of the node before its schedule is
	t.mu.Unlock()
	t.unsteady(m)
	d := t.hand(ctx, m, l, b, []nodeapi.Act{ScaleAct(scale)})[0]
	t.mu.Lock()
	m.unturn()
	if d.entry.State == nodeapi.Fired {
		m.turn(d.entry.At, b, scale)
		m.seen = *m.last()
	}
	t.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	return t.settle(ctx, m)
}

// glance looks at a steady node by one reading. ok is false where the node is not steady, or the reading is not as it was to be,
// which only settle can make out.
func (t *Timing) glance(ctx context.Context, m *member) (ok bool, err error) {
	t.mu.Lock()
	steady := m.steady == steadied
	t.mu.Unlock()
	if !steady {
		return false, nil
	}
	r, err := t.read(ctx, m, 1)
	if err != nil {
		return false, err
	}
	if scale := t.Scale(); r.scale != scale || !t.fits(m, r) {
		t.unsteady(m)
		return false, nil
	}
	return true, nil
}

func (t *Timing) unsteady(m *member) {
	t.mu.Lock()
	defer t.mu.Unlock()
	m.steady = 0
}

// settle reads the node's clock and, where its scale is not the site's, sets that and reads again.
func (t *Timing) settle(ctx context.Context, m *member) error {
	r, err := t.read(ctx, m, tries)
	if err != nil {
		return err
	}
	scale := t.Scale()
	if t.fits(m, r) && r.scale == scale {
		t.settled(m, scale)
		t.mu.Lock()
		defer t.mu.Unlock()
		m.steady = min(m.steady+1, steadied)
		return nil
	}
	t.unsteady(m)
	st, err := nodeapi.Ask(ctx, t.base, patience, t.node(m).Status)
	if err != nil {
		return err
	}
	t.mu.Lock()
	if st.Seed != m.seed {
		// What the new run did up to now, it did at the scale that it is found at.
		m.seed, m.given, m.kept, m.history = st.Seed, []float64{r.scale}, nil, history{}
		m.saw(r)
		f := t.found[m.enclosure]
		if f.api = m.api; f.Seed != st.Seed {
			f.Found = Found{st.Seed, r.scale}
		}
		t.found[m.enclosure] = f
	}
	foreign := !slices.Contains(m.given, r.scale)
	t.mu.Unlock()
	if foreign {
		t.told(m, events.ForeignScale, "", r.scale)
	}
	if r.scale != scale {
		t.mu.Lock()
		if !slices.Contains(m.given, scale) { // before it is told, as its answer may be lost
			m.given = append(m.given, scale)
		}
		t.mu.Unlock()
		if err := t.do(ctx, m, ScaleAct(scale)); err != nil {
			return err
		}
		if r, err = t.read(ctx, m, tries); err != nil {
			return err
		}
	}
	t.mu.Lock()
	if !m.fits(r) {
		m.saw(r)
	}
	t.mu.Unlock()
	if r.scale != scale {
		t.ignored(m, r.scale, scale)
		return nil
	}
	t.settled(m, scale)
	return nil
}

// ignored is for a node that said that it took a scale and is at another, which it may be at from then on.
func (t *Timing) ignored(m *member, is, scale float64) {
	t.mu.Lock()
	again := m.kept != nil && *m.kept == scale
	m.given, m.kept = []float64{is, scale}, &scale
	t.mu.Unlock()
	if !again {
		t.told(m, events.Refused, setScale, scale)
	}
}

func (t *Timing) settled(m *member, scale float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	m.given, m.kept = []float64{scale}, nil
}

func (t *Timing) fits(m *member, r line) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return m.fits(r)
}

// read is the best of some readings of the node's clock, which is the one with the shortest round trip.
func (t *Timing) read(ctx context.Context, m *member, readings int) (line, error) {
	var best line
	var trips [tries]float64
	for i := range readings {
		lo := t.now()
		c, err := nodeapi.Ask(ctx, t.base, patience, t.node(m).Clock)
		hi := t.now()
		if err != nil {
			return line{}, err
		}
		trips[i] = hi - lo
		if c.Scale > 0 {
			// The instant that the node gives is of whole nanoseconds of its own.
			lo, hi = lo-1/c.Scale, hi+1/c.Scale
		}
		if i == 0 || c.Scale != best.scale || hi-lo < best.hi-best.lo {
			best = line{at: c.Now, lo: lo, hi: hi, scale: c.Scale}
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	was := m.needs()
	defer t.weighed(m, was)
	for _, trip := range trips[:readings] {
		m.trips[m.next], m.next = trip, (m.next+1)%tries
	}
	m.trip, m.lost = slices.Max(m.trips[:]), false
	return best, nil
}

// setScale is the act that sets a node's scale, and the key of an event about one that did not come to pass.
const setScale = "clock-scale"

// ScaleAct is the act that sets a node's scale.
func ScaleAct(scale float64) nodeapi.Act {
	return nodeapi.Act{Name: setScale, Body: struct {
		Scale float64 `json:"scale"`
	}{scale}}
}

func (t *Timing) do(ctx context.Context, m *member, a nodeapi.Act) error {
	n := t.node(m)
	return nodeapi.Tell(ctx, t.base, patience, func(ctx context.Context) error { return n.Do(ctx, a) })
}

// node is what m is asked through now: a new run of a node has another.
func (t *Timing) node(m *member) nodeapi.Node {
	t.mu.Lock()
	defer t.mu.Unlock()
	return m.api
}

// reached notes where err is that the node gave no answer.
func (t *Timing) reached(m *member, err error) {
	if errors.Is(err, nodeapi.ErrNoAnswer) {
		t.mu.Lock()
		defer t.mu.Unlock()
		was := m.needs()
		m.lost = true
		t.weighed(m, was)
	}
}

func (t *Timing) told(m *member, kind, key string, scale float64) {
	t.tell(events.Event{At: t.Now(), Kind: kind, Enclosure: m.enclosure, Key: key, Value: strconv.FormatFloat(scale, 'g', -1,
		64)})
}

func (m *member) lock(ctx context.Context) error {
	select {
	case m.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *member) unlock() { <-m.sem }

// enter waits until no change of scale is under way, and holds off the next until leave.
func (t *Timing) enter(ctx context.Context) error {
	return t.await(ctx, func() (bool, float64) {
		if t.changing {
			return false, 0
		}
		t.busy++
		return true, 0
	})
}

func (t *Timing) leave() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.busy--
	t.signal()
}

func (t *Timing) signal() {
	close(t.moved)
	t.moved = make(chan struct{})
}

// Until waits for an instant of site time, however the scale changes meanwhile, and for as long as the site stands before it.
func (t *Timing) Until(ctx context.Context, at time.Time) error {
	return t.UntilBy(ctx, func(float64) time.Time { return at })
}

// UntilBy is Until for an instant that goes by the scale. It is asked for anew as that changes, under a lock of Timing.
func (t *Timing) UntilBy(ctx context.Context, at func(scale float64) time.Time) error {
	return t.await(ctx, func() (bool, float64) {
		at, now := at(t.scale()), t.now()
		if !t.course.site(now).Before(at) {
			return true, 0
		}
		wake := t.course.base(at)
		if turn := t.course[len(t.course)-1].base; turn > now { // a node that hangs has SetScale say much later that it came
			wake = min(wake, turn)
		}
		return false, wake
	})
}

// OtherScale waits until the site goes at another scale than was.
func (t *Timing) OtherScale(ctx context.Context, was float64) error {
	return t.await(ctx, func() (bool, float64) {
		if t.scale() != was {
			return true, 0
		}
		if turn := t.course[len(t.course)-1].base; turn > t.now() {
			return false, turn
		}
		return false, 0
	})
}

func (t *Timing) sleep(ctx context.Context, b float64) error {
	return t.await(ctx, func() (bool, float64) { return t.now() >= b, b })
}

// await returns once try is true, or with the context's error. It tries again when busy, changing or the course change, and
// when the base clock reads wake, where that is not 0. try runs under t.mu.
func (t *Timing) await(ctx context.Context, try func() (ok bool, wake float64)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		t.mu.Lock()
		ok, wake := try()
		moved := t.moved
		t.mu.Unlock()
		if ok {
			return nil
		}
		var woken <-chan time.Time
		stop := func() bool { return false }
		if wake != 0 {
			timer := t.base.NewTimer(time.Duration(min(math.Ceil(wake-t.now()), float64(time.Hour))))
			woken, stop = timer.C(), timer.Stop
		}
		select {
		case <-woken:
		case <-moved:
		case <-ctx.Done():
		}
		stop()
	}
}
