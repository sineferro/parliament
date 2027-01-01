// SPDX-License-Identifier: BSD-3-Clause

package facts

import (
	"cmp"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/site"
)

// What is wrong with an act or a reading. Either changes nothing then.
var (
	ErrAct     = errors.New("facts: an act changes exactly one fact")
	ErrUnknown = errors.New("facts: the site has nothing of that name")
	ErrValue   = errors.New("facts: not a value that the fact can have")
	ErrTaken   = errors.New("facts: the port has the plug of a link's first end, which never moves")
)

// Model is the shared facts of a site and what follows from them, settled but for what Read leaves to Settle. It reads the site
// and never changes it.
// It is not safe for concurrent use.
type Model struct {
	site  *site.Site
	keys  map[string][]string
	paths map[string]bool     // whether each is out
	takes map[string][]string // by feed and bus, the enclosures that may take power from it, sorted
	gives map[string][]string // by enclosure, the buses that it feeds, sorted
	cools map[string][]string // by enclosure, the loops that serve it
	at    map[string]int      // where in facts each of the site's own is
	holds map[string][]string // by enclosure, those in it that are told of its PERST, sorted
	slots map[string][]slot   // by enclosure, where it is in takes
	perst map[string]int      // where in facts the PERST of each of these is
	index map[string]int      // where in the site's order each link is, by name

	// What acts and readings set. What is not in them is as at the start.
	off, broken, out map[string]bool // off is by somebody's word, and so is loops
	loops, leaks     map[string]string
	dark, dry        map[string]bool // the feeds and loops that the plant has without power, whatever somebody's word is
	asked            map[string]int  // by the key of a feed or a loop, how often somebody said how it is to be
	vain             Powerless
	readings         map[string]Reading
	gone             map[string]bool // the enclosures whose node left or stopped answering
	outdated         map[string]bool // those whose reading is of before their AC fell
	loss             map[string]float64
	delay            map[string]duration.Duration
	cables           []site.Link     // the site's, each with the port that its plug is in or on its way to as its B end
	moving           map[string]int  // the moves of each link's plug that no PluggedAct ended
	far              map[string]bool // Told's Far, of a part of a site

	// What follows.
	links  map[string][]int // by enclosure, where in cables those are that end at it, in their order
	in     map[site.End]int // by an end without its width, where in cables the one in that port is
	ac, up map[string]bool
	cause  map[string]string // why an enclosure has no power at the ports that go by its kind's Powered, "" where it has
	lies   []lie             // of each cable, in the site's order
	facts  []Change
	stale  bool // Settle has something to do
	graph  *Graph

	touched map[string]bool   // Touched's
	shown   []LinkState       // Links', nil once it may be other
	words   *Words            // Words', likewise
	tallies map[string]*tally // by feed and bus, what is taken from it
}

// lie is what the nodes at the ends of a cable are to hold of it. The link is up where it is neither out nor dark.
type lie struct {
	site.Link
	out, dark bool // it leads nowhere, and an end of it has no power
}

// Change is a fact's new value, in fixed words, named as an event names it.
type Change struct {
	Enclosure string // "" for the site's own
	Key       string
	Value     string
	Cable     // a link's
}

// The keys of a Change. Those of the site's own end in a slash and the name; a link's name is its A end, as tray-1/nv0.
const (
	KeyFeed     = "feed/"       // on, off
	KeyFeedOver = "feed-over/"  // true, false
	KeyBus      = "bus/"        // up, down
	KeyBroken   = "bus-broken/" // true, false
	KeyBusOver  = "bus-over/"   // true, false
	KeyLoop     = "loop/"       // a state of a loop
	KeyPath     = "path/"       // in, out
	KeyLink     = "link/"       // up, down
	KeyLeakAt   = "leak/"       // a size, at a place that is no enclosure
	KeyLeak     = "leak"        // a size, at an enclosure
	KeyPosition = "position"    // in, out
	KeyAC       = "ac"          // on, off
	KeyACBy     = "ac/"         // on, off, at one external feed of an enclosure's hardware, by its name
	KeyPerst    = "perst"       // asserted, released, unknown, of an enclosure that is told of it
)

// New is the model of a site with every feed on, every cable and enclosure in, nothing broken or leaking, and nothing read yet.
func New(s *site.Site) *Model {
	m := &Model{
		site: s, keys: map[string][]string{}, paths: map[string]bool{},
		takes: map[string][]string{}, gives: map[string][]string{}, cools: map[string][]string{},
		at: map[string]int{}, holds: map[string][]string{}, perst: map[string]int{}, index: map[string]int{},
		off: map[string]bool{}, broken: map[string]bool{}, out: map[string]bool{},
		dark: map[string]bool{}, dry: map[string]bool{}, asked: map[string]int{},
		loops: map[string]string{}, leaks: map[string]string{}, readings: map[string]Reading{}, gone: map[string]bool{},
		outdated: map[string]bool{},
		loss:     map[string]float64{}, delay: map[string]duration.Duration{}, cables: slices.Clone(s.Links),
		moving: map[string]int{}, touched: map[string]bool{}, slots: map[string][]slot{},
	}
	for name, e := range s.Enclosures {
		k := s.Kinds[e.Kind]
		m.keys[name] = k.Keys()
	}
	for i, l := range s.Links {
		m.paths[PathOf(l)] = false
		m.index[nameOf(l)] = i
	}
	m.cabled()
	for _, name := range sorted(s.Enclosures) {
		for _, source := range s.Enclosures[name].From {
			m.takes[source] = append(m.takes[source], name)
		}
		if s.TellsPerst(name) {
			in := s.Enclosures[name].In
			m.holds[in] = append(m.holds[in], name)
		}
	}
	for source, takers := range m.takes {
		for i, name := range takers {
			m.slots[name] = append(m.slots[name], slot{source, i})
		}
	}
	for _, name := range sorted(s.Buses) {
		for _, source := range s.Buses[name].From {
			m.gives[source] = append(m.gives[source], name)
		}
	}
	for _, name := range sorted(s.Loops) {
		for _, served := range s.Loops[name].Serves {
			m.cools[served] = append(m.cools[served], name)
		}
	}
	m.tallies = m.tallied()
	m.lies = make([]lie, len(m.cables))
	m.settle()
	clear(m.touched)
	for i, f := range m.facts {
		if f.Enclosure == "" {
			m.at[f.Key] = i
		} else if f.Key == KeyPerst {
			m.perst[f.Enclosure] = i
		}
	}
	return m
}

// cabled works out what ends where, once a plug is in another port. A Graph has what was so before.
func (m *Model) cabled() {
	m.links, m.in = map[string][]int{}, make(map[site.End]int, 2*len(m.cables))
	for i, l := range m.cables {
		a, b := l.A.Enclosure, l.B.Enclosure
		m.in[site.End{Enclosure: a, Component: l.A.Component}] = i
		m.in[site.End{Enclosure: b, Component: l.B.Component}] = i
		m.links[a] = append(m.links[a], i)
		if b != a {
			m.links[b] = append(m.links[b], i)
		}
	}
}

// Peer is the enclosure at the other end of the cable in a port, "" where there is none in it.
func (m *Model) Peer(enclosure, component string) string {
	i, is := m.in[site.End{Enclosure: enclosure, Component: component}]
	if !is {
		return ""
	}
	if l := m.cables[i]; l.A.Enclosure == enclosure && l.A.Component == component {
		return l.B.Enclosure
	}
	return m.cables[i].A.Enclosure
}

// Ends is the enclosures at the ends of a link that the site has, as its plug is now.
func (m *Model) Ends(link string) []string {
	l := m.cables[m.index[link]]
	return []string{l.A.Enclosure, l.B.Enclosure}
}

// Keys is the machine keys that each enclosure's readings are to hold, sorted.
func (m *Model) Keys() map[string][]string {
	keys := make(map[string][]string, len(m.keys))
	for name, k := range m.keys {
		keys[name] = slices.Clone(k)
	}
	return keys
}

// Apply does an act and gives every fact that it changed: its own first, then what followed. An act that repeats what holds
// changes none.
func (m *Model) Apply(a Act) ([]Change, error) {
	if err := m.set(a); err != nil {
		return nil, err
	}
	return m.settle(), nil
}

// Check gives the error that Apply would, and does nothing. But for that of a PluggedAct it is a matter of the site alone.
func (m *Model) Check(a Act) error {
	_, err := m.check(a)
	return err
}

// Read takes what was last read of an enclosure's node, in place of what was read before, and gives every fact that this changed.
// Where its AC fell, that may be of before it did until Confirm.
// Where the enclosure delivers and did not, or the other way, it gives none: Settle does, for all such readings since the last.
func (m *Model) Read(enclosure string, r Reading) ([]Change, error) {
	delivered := m.saysDelivers(enclosure)
	if err := m.read(enclosure, r); err != nil {
		return nil, err
	}
	if m.saysDelivers(enclosure) != delivered {
		m.stale = true
		return nil, nil
	}
	return m.settleOne(enclosure), nil
}

// Outdated says whether what was read of an enclosure last may be of before its AC fell. It then releases nobody from reset, and
// no port is ready by it. A bus goes by it all the same: with a feed all that hangs on it has its power back at one instant, and
// for a node that is gone there would never be a bus again.
func (m *Model) Outdated(enclosure string) bool { return m.outdated[enclosure] }

// Confirm says that what was read of an enclosure last is of after its AC fell, and gives every fact that this changed.
func (m *Model) Confirm(enclosure string) []Change {
	if !m.outdated[enclosure] {
		return nil
	}
	delete(m.outdated, enclosure)
	return m.settleOne(enclosure)
}

// Settle gives every fact that changed by the readings that Read left to it. It is work for the whole site, which many readings
// have in common, as where a feed goes off and each of its shelves says so. Until then all else is as before them.
func (m *Model) Settle() []Change {
	if !m.stale {
		return nil
	}
	return m.settle()
}

func (m *Model) read(enclosure string, r Reading) error {
	if _, ok := m.site.Enclosures[enclosure]; !ok {
		return ErrUnknown
	}
	kept := Reading{}
	for _, k := range m.keys[enclosure] {
		if text, ok := r[k]; ok {
			kept[k] = text
		}
	}
	m.readings[enclosure] = kept
	delete(m.gone, enclosure)
	m.count(enclosure)
	return nil
}

// Drop says that an enclosure's node is gone, and gives every fact that this changed. Until it is read again its links are down
// and its load is not known. Whether it delivers is as it said last: the end of a simulator is no news of the hardware.
func (m *Model) Drop(enclosure string) ([]Change, error) {
	if _, ok := m.site.Enclosures[enclosure]; !ok {
		return nil, ErrUnknown
	}
	m.gone[enclosure] = true
	m.count(enclosure)
	return m.settleOne(enclosure), nil
}

// Touched is the enclosures whose Want may be another since the last call, sorted. A link that is down for another cause than
// before gives no Change, and yet its ends are to hold something else.
func (m *Model) Touched() []string {
	maps.DeleteFunc(m.touched, func(name string, _ bool) bool { return !m.has(name) }) // the far end of a part's link
	all := sorted(m.touched)
	clear(m.touched)
	return all
}

// Want is what an enclosure's node should be made to hold. Touched says when it may be another.
func (m *Model) Want(enclosure string) Want {
	w := Want{AC: m.ac[enclosure], Feeds: m.feeds(enclosure), Ports: map[string]Port{}, Conditions: map[string]string{}}
	for _, detector := range m.kind(enclosure).Leaks {
		w.Conditions[detector] = health(m.leak(enclosure))
	}
	for _, component := range m.kind(enclosure).Flows {
		w.Conditions[component] = word(m.flows(enclosure), "ok", "critical")
	}
	if m.site.TellsPerst(enclosure) {
		if perst := m.perstAt(enclosure); perst != PerstUnknown {
			w.Perst = perst
		}
	}
	for port := range m.kind(enclosure).Ports {
		w.Ports[port] = Port{Out: true}
	}
	for _, i := range m.links[enclosure] {
		lies := m.lies[i]
		for _, end := range []site.End{lies.A, lies.B} {
			if end.Enclosure != enclosure {
				continue
			}
			is := Port{Out: lies.out, Dark: lies.dark}
			if lies.up() {
				is.Width = end.Width
			}
			w.Ports[end.Component] = is
		}
	}
	return w
}

func (m *Model) set(a Act) error {
	do, err := m.check(a)
	if err == nil {
		do()
	}
	return err
}

// check gives what does an act, where nothing is wrong with it.
func (m *Model) check(a Act) (do func(), err error) {
	n := 0
	for _, is := range []bool{a.Feed != nil, a.Bus != nil, a.Loop != nil, a.Path != nil, a.Leak != nil, a.Enclosure != nil,
		a.Link != nil, a.Plugged != nil} {
		if is {
			n++
		}
	}
	if n != 1 || a.Plant && a.Feed == nil && a.Loop == nil {
		return nil, ErrAct
	}
	switch {
	case a.Feed != nil:
		if _, ok := m.site.Feeds[a.Feed.Feed]; !ok {
			return nil, ErrUnknown
		}
		return func() { m.switched(*a.Feed, a.Plant) }, nil
	case a.Bus != nil:
		return mark(m.broken, m.site.Buses, a.Bus.Bus, a.Bus.Broken)
	case a.Path != nil:
		return mark(m.paths, m.paths, a.Path.Path, a.Path.Out)
	case a.Enclosure != nil:
		return mark(m.out, m.site.Enclosures, a.Enclosure.Enclosure, a.Enclosure.Out)
	case a.Link != nil:
		return m.checkLink(*a.Link)
	case a.Plugged != nil:
		return m.plugged(a.Plugged.Links)
	case a.Loop != nil:
		if _, ok := m.site.Loops[a.Loop.Loop]; !ok {
			return nil, ErrUnknown
		}
		if !slices.Contains([]string{LoopOK, LoopLost, LoopIsolated}, a.Loop.State) {
			return nil, ErrValue
		}
		return func() { m.looped(*a.Loop, a.Plant) }, nil
	default:
		_, enclosure := m.site.Enclosures[a.Leak.Place]
		if _, place := m.site.Places[a.Leak.Place]; !enclosure && !place {
			return nil, ErrUnknown
		}
		if !slices.Contains([]string{LeakNone, LeakSmall, LeakLarge}, a.Leak.Size) {
			return nil, ErrValue
		}
		return func() { m.leaks[a.Leak.Place] = a.Leak.Size }, nil
	}
}

// Words is what somebody said of every feed and loop, apart from what State has them as. Its maps are handed out again until
// something changes, and nobody changes them.
func (m *Model) Words() Words {
	if m.words != nil {
		return *m.words
	}
	w := Words{Feeds: map[string]Word{}, Loops: map[string]Word{}}
	for name := range m.site.Feeds {
		w.Feeds[name] = Word{m.asked[KeyFeed+name], !m.off[name] && m.dark[name]}
	}
	for name := range m.site.Loops {
		w.Loops[name] = Word{m.asked[KeyLoop+name], m.wanted(name) == LoopOK && m.dry[name]}
	}
	m.words = &w
	return w
}

// Powerless has an act that switches on what p says it of leave that without power, until the plant gives another.
func (m *Model) Powerless(p Powerless) { m.vain = p }

func (m *Model) inVain(a Act) bool { return m.vain != nil && m.vain(a) }

// switched and looped do an act of somebody's, or of the plant's, whose own word leaves what somebody switched off as it is.
func (m *Model) switched(a FeedAct, plant bool) {
	if !plant {
		m.asked[KeyFeed+a.Feed]++
		m.off[a.Feed], m.dark[a.Feed] = !a.On, a.On && m.inVain(Act{Feed: &a})
		return
	}
	if m.dark[a.Feed] = !a.On; a.On {
		m.off[a.Feed] = false
	}
}

func (m *Model) looped(a LoopAct, plant bool) {
	ok := a.State == LoopOK
	if !plant {
		m.asked[KeyLoop+a.Loop]++
		m.loops[a.Loop], m.dry[a.Loop] = a.State, ok && m.inVain(Act{Loop: &a})
		return
	}
	if m.dry[a.Loop] = !ok; ok {
		m.loops[a.Loop] = LoopOK
	}
}

func (m *Model) checkLink(a LinkAct) (do func(), err error) {
	i, ok := m.index[a.Link]
	switch {
	case a.To != nil && (a.Loss != nil || a.Delay != nil), a.To == nil && (a.Loss != nil) == (a.Delay != nil):
		return nil, ErrAct
	case !ok:
		return nil, ErrUnknown
	case a.To != nil:
		port, err := m.port(*a.To, m.cables[i].B)
		return func() { m.move(i, port, m.Moves(Act{Link: &a})) }, err
	case a.Loss != nil && !(*a.Loss >= 0 && *a.Loss <= 1),
		a.Delay != nil && (a.Delay.Duration < 0 || a.Delay.Duration > MaxDelay):
		return nil, ErrValue
	case a.Loss != nil:
		return func() { put(m.loss, a.Link, *a.Loss) }, nil
	}
	return func() { put(m.delay, a.Link, *a.Delay) }, nil
}

// put has no entry for a zero, so that a cable in order is in no map.
func put[V float64 | duration.Duration](of map[string]V, link string, v V) {
	if of[link] = v; v == *new(V) {
		delete(of, link)
	}
}

// move takes out the plugs of moved, of which the first is that of the link at i and goes into port.
func (m *Model) move(i int, port site.End, moved []string) {
	m.cables = slices.Clone(m.cables) // a Graph has those before
	if len(moved) > 1 {
		other := &m.cables[m.index[moved[1]]].B
		other.Enclosure, other.Component = m.cables[i].B.Enclosure, m.cables[i].B.Component
	}
	m.cables[i].B = port
	for _, name := range moved {
		m.moving[name]++
	}
	m.cabled()
}

// port is a port by its text, as sw-1/p0, for the plug of a B end, which keeps the width of its cable and goes into a port
// that is as wide as its own. That another plug may be in it is no matter, but for one of an A end: that never moves.
func (m *Model) port(text string, plug site.End) (site.End, error) {
	enclosure, component, _ := strings.Cut(text, "/")
	is := m.kind(enclosure).Ports[component]
	switch _, a := m.index[text]; {
	case is == 0:
		return site.End{}, ErrUnknown
	case a:
		return site.End{}, ErrTaken
	case is != m.kind(plug.Enclosure).Ports[plug.Component]:
		return site.End{}, ErrValue
	}
	return site.End{Enclosure: enclosure, Component: component, Width: plug.Width}, nil
}

// Moves is the links whose plugs an act that Apply takes will have out: that of the move and one that it changes places with.
func (m *Model) Moves(a Act) []string {
	if a.Link == nil || a.Link.To == nil {
		return nil
	}
	link, to := a.Link.Link, *a.Link.To
	switch i := slices.IndexFunc(m.cables, func(l site.Link) bool { return textOf(l.B) == to }); i {
	case -1:
		return []string{link}
	case m.index[link]:
		return nil
	default:
		return []string{link, nameOf(m.cables[i])}
	}
}

func (m *Model) plugged(links []string) (do func(), err error) {
	for _, link := range links {
		if m.moving[link] == 0 {
			return nil, ErrValue
		}
	}
	return func() {
		for _, link := range links {
			if m.moving[link]--; m.moving[link] <= 0 {
				delete(m.moving, link)
			}
		}
	}, nil
}

func mark[T any](marks map[string]bool, known map[string]T, name string, v bool) (do func(), err error) {
	if _, ok := known[name]; !ok {
		return nil, ErrUnknown
	}
	return func() { marks[name] = v }, nil
}

// lieOf is how a cable lies, given what keeps it down.
func lieOf(l site.Link, why []Cause) lie {
	is := lie{Link: l}
	for _, cause := range why {
		if cause.Enclosure == "" {
			is.out = true
		} else {
			is.dark = true
		}
	}
	return is
}

func (l lie) up() bool { return !l.out && !l.dark }

// lay works out how the cable at a place in the site's order lies, and touches the ends that it has and had where that is new.
func (m *Model) lay(i int) lie {
	why := m.why(m.cables[i])
	if m.shown != nil && !slices.Equal(why, m.shown[i].Why) {
		m.shown = nil
	}
	was, is := m.lies[i], lieOf(m.cables[i], why)
	if is != was {
		for _, end := range []site.End{was.A, was.B, is.A, is.B} {
			m.touched[end.Enclosure] = true
		}
		m.lies[i] = is
	}
	return is
}

// settle works out what follows and gives what is new in it.
func (m *Model) settle() []Change {
	// It starts from no power at all: a ring of enclosures and buses would else go on when nothing feeds it.
	had := m.ac
	m.ac, m.up, m.stale, m.graph = map[string]bool{}, map[string]bool{}, false, nil
	m.shown, m.words = nil, nil
	for again := true; again; {
		again = false
		for name, e := range m.site.Enclosures {
			if !m.ac[name] && !m.isOut(name) && (len(e.From) == 0 || enough(e.From, e.Need, m.supplies)) {
				m.ac[name], again = true, true
			}
		}
		for name, b := range m.site.Buses {
			if !m.up[name] && !m.broken[name] && enough(b.From, b.Need, m.delivers) {
				m.up[name], again = true, true
			}
		}
	}
	for name := range m.site.Enclosures {
		if had[name] && !m.ac[name] {
			m.outdated[name] = true
		}
	}
	m.tally()
	m.cause = make(map[string]string, len(m.site.Enclosures))
	for name := range m.site.Enclosures {
		m.cause[name] = m.powerless(name, m.kind(name).Powered)
	}
	before := m.facts
	m.facts = m.list()
	var changes []Change
	for i := range before {
		if m.facts[i] != before[i] {
			changes = append(changes, m.facts[i])
		}
	}
	for _, c := range changes {
		if c.Enclosure != "" {
			m.touched[c.Enclosure] = true
		} else if loop, is := strings.CutPrefix(c.Key, KeyLoop); is {
			for _, name := range m.site.Loops[loop].Serves {
				m.touched[name] = true
			}
		}
	}
	return changes
}

// settleOne is settle after a reading, a Confirm or the loss of an enclosure that delivers as before. So no other gains or loses
// power, and only its own links, the PERST of what is in it and what its sources are drawn can change. A large site has hundreds
// of such readings in a second.
func (m *Model) settleOne(enclosure string) []Change {
	m.graph = nil
	m.cause[enclosure] = m.powerless(enclosure, m.kind(enclosure).Powered)
	now := map[int]string{}
	for _, i := range m.links[enclosure] {
		now[m.at[KeyLink+nameOf(m.cables[i])]] = word(m.lay(i).up(), "up", "down")
	}
	for _, name := range m.holds[enclosure] {
		now[m.perst[name]] = m.perstAt(name)
	}
	for _, name := range m.site.Enclosures[enclosure].From {
		if f, ok := m.site.Feeds[name]; ok {
			now[m.at[KeyFeedOver+name]] = word(m.draw(name).over(f.Capacity), "true", "false")
		} else {
			now[m.at[KeyBusOver+name]] = word(m.draw(name).over(m.site.Buses[name].Capacity), "true", "false")
		}
	}
	var changes []Change
	for _, i := range slices.Sorted(maps.Keys(now)) {
		if m.facts[i].Value != now[i] {
			m.facts[i].Value = now[i]
			changes = append(changes, m.facts[i])
			if name := m.facts[i].Enclosure; name != "" {
				m.touched[name] = true
			}
		}
	}
	return changes
}

// list is every fact in a fixed order, those that acts set before those that follow.
func (m *Model) list() []Change {
	var all []Change
	own := func(key, name, value string) { all = append(all, Change{Key: key + name, Value: value}) }
	feeds, buses, enclosures := sorted(m.site.Feeds), sorted(m.site.Buses), sorted(m.site.Enclosures)

	for _, name := range feeds {
		own(KeyFeed, name, word(m.on(name), "on", "off"))
	}
	for _, name := range buses {
		own(KeyBroken, name, word(m.broken[name], "true", "false"))
	}
	for _, name := range sorted(m.site.Loops) {
		own(KeyLoop, name, m.loop(name))
	}
	for _, name := range sorted(m.paths) {
		own(KeyPath, name, word(m.paths[name], "out", "in"))
	}
	for _, name := range sorted(m.site.Places) {
		own(KeyLeakAt, name, m.leak(name))
	}
	for _, name := range enclosures {
		all = append(all, Change{Enclosure: name, Key: KeyLeak, Value: m.leak(name)},
			Change{Enclosure: name, Key: KeyPosition, Value: word(m.isOut(name), "out", "in")})
	}

	for _, name := range buses {
		own(KeyBus, name, word(m.up[name], "up", "down"))
	}
	for _, name := range enclosures {
		all = append(all, Change{Enclosure: name, Key: KeyAC, Value: word(m.ac[name], "on", "off")})
		by := m.feeds(name)
		for _, feed := range sorted(by) {
			all = append(all, Change{Enclosure: name, Key: KeyACBy + feed, Value: word(by[feed], "on", "off")})
		}
		if m.site.TellsPerst(name) {
			all = append(all, Change{Enclosure: name, Key: KeyPerst, Value: m.perstAt(name)})
		}
	}
	for i, l := range m.cables {
		all = append(all, Change{Key: KeyLink + nameOf(l), Value: word(m.lay(i).up(), "up", "down"), Cable: m.cable(i)})
	}
	for _, name := range feeds {
		own(KeyFeedOver, name, word(m.draw(name).over(m.site.Feeds[name].Capacity), "true", "false"))
	}
	for _, name := range buses {
		own(KeyBusOver, name, word(m.draw(name).over(m.site.Buses[name].Capacity), "true", "false"))
	}
	return all
}

func enough(from []string, need int, delivers func(string) bool) bool {
	n := 0
	for _, name := range from {
		if delivers(name) {
			n++
		}
	}
	return n >= need
}

// isOut says whether an enclosure is out of its position, by itself or with the one that it sits in.
func (m *Model) isOut(name string) bool { return m.out[name] || m.out[m.site.Enclosures[name].In] }

// supplies says whether a feed or a bus gives power.
func (m *Model) supplies(name string) bool {
	if _, ok := m.site.Feeds[name]; ok {
		return m.on(name)
	}
	return m.up[name]
}

func (m *Model) on(feed string) bool { return !m.off[feed] && !m.dark[feed] }

// feeds says of each external feed of an enclosure's hardware whether it has power, nil where the site does not tell them apart.
func (m *Model) feeds(name string) map[string]bool {
	by := m.site.Enclosures[name].By
	if by == nil {
		return nil
	}
	has := make(map[string]bool, len(by))
	for feed, source := range by {
		has[feed] = m.ac[name] && m.supplies(source)
	}
	return has
}

// delivers says whether an enclosure gives power to a bus.
func (m *Model) delivers(name string) bool { return m.ac[name] && m.saysDelivers(name) }

// saysDelivers says whether an enclosure would deliver with AC, as far as it was read.
func (m *Model) saysDelivers(name string) bool {
	r, read := m.readings[name]
	return !read || r.matches(m.kind(name).Delivers)
}

// perstAt is what the enclosure that one sits in does with PERST. As for a bus, the end of a simulator is no news of the
// hardware, so one whose node is gone does what it said last, unless its AC fell since: it began anew then, and holds PERST until
// it is read to let go.
func (m *Model) perstAt(name string) string {
	in := m.site.Enclosures[name].In
	r, read := m.readings[in]
	switch {
	case !m.ac[in]:
		return PerstAsserted
	case !read:
		return PerstUnknown
	case m.outdated[in]:
		return PerstAsserted
	}
	return word(r.matches(m.kind(in).ReleasesPerst), PerstReleased, PerstAsserted)
}

// matches says whether one of the states holds, as it does where there are none.
func (r Reading) matches(states site.States) bool {
	return len(states) == 0 || slices.ContainsFunc(states, r.holds)
}

func (r Reading) holds(texts map[string]string) bool {
	for key, want := range texts {
		if text, ok := r[key]; !ok || text != want {
			return false
		}
	}
	return true
}

func (m *Model) kind(enclosure string) site.Kind {
	return m.site.Kinds[m.site.Enclosures[enclosure].Kind]
}

func (m *Model) loop(name string) string {
	if is := m.wanted(name); is != LoopOK || !m.dry[name] {
		return is
	}
	return LoopLost
}

func (m *Model) wanted(loop string) string { return cmp.Or(m.loops[loop], LoopOK) }

// flows says whether every loop that serves an enclosure has coolant for it.
func (m *Model) flows(enclosure string) bool {
	return !slices.ContainsFunc(m.cools[enclosure], func(loop string) bool { return m.loop(loop) != LoopOK })
}

func (m *Model) leak(at string) string { return cmp.Or(m.leaks[at], LeakNone) }

func health(leak string) string {
	switch leak {
	case LeakSmall:
		return "warning"
	case LeakLarge:
		return "critical"
	}
	return "ok"
}

func nameOf(l site.Link) string { return textOf(l.A) }

func textOf(end site.End) string { return end.Enclosure + "/" + end.Component }

// PathOf is the name of a link's path, which is that of the link for a cable by itself.
func PathOf(l site.Link) string { return cmp.Or(l.Path, nameOf(l)) }

func word(is bool, yes, no string) string {
	if is {
		return yes
	}
	return no
}

func sorted[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }
