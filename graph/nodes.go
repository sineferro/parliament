// SPDX-License-Identifier: BSD-3-Clause

package graph

import (
	"context"
	"strings"

	"github.com/sineferro/libhootl/api/gqlguard"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/site"
)

// The types of the schema, each a name and the question that came by it. Their methods are its fields.
type (
	place     struct{ of }
	kind      struct{ of }
	enclosure struct{ of }
	loop      struct {
		of
		position
	}
	feed struct {
		of
		position
		supply
	}
	bus struct {
		of
		position
		supply
	}
	path    struct{ of }
	network struct{ of }
	port    struct {
		q   *question
		end site.End // without its width
	}
	link struct {
		q *question
		i int // in the site's order
	}
)

// of is a part of the site that has a name.
type of struct {
	q    *question
	name string
}

func (o of) Name() string { return o.q.Text(o.name) }

type position struct {
	q  *question
	at site.Position
}

func (p position) Place() *place { return one(p.q, p.q.site.Places, p.at.Place, p.q.place) }
func (p position) Unit() *int32  { return whole(p.at.Unit) }
func (p position) Slot() *string { return p.q.text(p.at.Slot) }

type supply struct {
	q  *question
	is facts.Supply
}

func (s supply) Capacity() *float64 { return or(s.is.Capacity) }
func (s supply) Drawn() float64     { return s.is.Drawn }
func (s supply) Over() bool         { return s.is.Over }
func (s supply) Unread() []string {
	if !s.q.Visit(len(s.is.Unread)) {
		return nil
	}
	for _, name := range s.is.Unread {
		s.q.Text(name)
	}
	return s.is.Unread
}

func (q *question) place(name string) *place         { return &place{of{q, name}} }
func (q *question) kind(name string) *kind           { return &kind{of{q, name}} }
func (q *question) enclosure(name string) *enclosure { return &enclosure{of{q, name}} }
func (q *question) path(name string) *path           { return &path{of{q, name}} }
func (q *question) network(name string) *network     { return &network{of{q, name}} }
func (q *question) link(i int) *link                 { return &link{q, i} }
func (q *question) port(end site.End) *port {
	return &port{q, site.End{Enclosure: end.Enclosure, Component: end.Component}}
}
func (q *question) loop(name string) *loop {
	return &loop{of{q, name}, position{q, q.site.Loops[name].At}}
}
func (q *question) feed(name string) *feed {
	return &feed{of{q, name}, position{q, q.site.Feeds[name].At}, supply{q, q.facts.Feeds[name].Supply}}
}
func (q *question) bus(name string) *bus {
	return &bus{of{q, name}, position{q, q.site.Buses[name].At}, supply{q, q.facts.Buses[name].Supply}}
}

// one is the part of a name, nil where the site has none.
func one[A, B any](q *question, all map[string]A, name string, as func(string) *B) *B {
	if _, is := all[name]; !is || !q.Visit(1) {
		return nil
	}
	return as(name)
}

func list[A, B any](q *question, all []A, as func(A) *B) []*B {
	if !q.Visit(len(all)) {
		return nil
	}
	are := make([]*B, len(all))
	for i, a := range all {
		are[i] = as(a)
	}
	return are
}

type root struct{}

type byName struct{ Name string }

func in(ctx context.Context) *question { return gqlguard.About[*question](ctx) }

func (*root) Places(ctx context.Context) []*place {
	return list(in(ctx), in(ctx).places, in(ctx).place)
}
func (*root) Place(ctx context.Context, a byName) *place {
	return one(in(ctx), in(ctx).site.Places, a.Name, in(ctx).place)
}
func (*root) Kinds(ctx context.Context) []*kind { return list(in(ctx), in(ctx).kinds, in(ctx).kind) }
func (*root) Kind(ctx context.Context, a byName) *kind {
	return one(in(ctx), in(ctx).site.Kinds, a.Name, in(ctx).kind)
}
func (*root) Feeds(ctx context.Context) []*feed { return list(in(ctx), in(ctx).feeds, in(ctx).feed) }
func (*root) Feed(ctx context.Context, a byName) *feed {
	return one(in(ctx), in(ctx).site.Feeds, a.Name, in(ctx).feed)
}
func (*root) Buses(ctx context.Context) []*bus { return list(in(ctx), in(ctx).buses, in(ctx).bus) }
func (*root) Bus(ctx context.Context, a byName) *bus {
	return one(in(ctx), in(ctx).site.Buses, a.Name, in(ctx).bus)
}
func (*root) Loops(ctx context.Context) []*loop { return list(in(ctx), in(ctx).loops, in(ctx).loop) }
func (*root) Loop(ctx context.Context, a byName) *loop {
	return one(in(ctx), in(ctx).site.Loops, a.Name, in(ctx).loop)
}
func (*root) Paths(ctx context.Context) []*path { return list(in(ctx), in(ctx).paths, in(ctx).path) }
func (*root) Path(ctx context.Context, a byName) *path {
	return one(in(ctx), in(ctx).along, a.Name, in(ctx).path)
}
func (*root) Networks(ctx context.Context) []*network {
	return list(in(ctx), in(ctx).networks, in(ctx).network)
}
func (*root) Network(ctx context.Context, a byName) *network {
	return one(in(ctx), in(ctx).site.Networks, a.Name, in(ctx).network)
}
func (*root) Enclosures(ctx context.Context) []*enclosure {
	return list(in(ctx), in(ctx).enclosures, in(ctx).enclosure)
}
func (*root) Enclosure(ctx context.Context, a byName) *enclosure {
	return one(in(ctx), in(ctx).site.Enclosures, a.Name, in(ctx).enclosure)
}
func (*root) Links(ctx context.Context) []*link {
	q := in(ctx)
	if !q.Visit(len(q.site.Links)) {
		return nil
	}
	all := make([]*link, len(q.site.Links))
	for i := range all {
		all[i] = q.link(i)
	}
	return all
}
func (*root) Link(ctx context.Context, a struct{ A string }) *link {
	q := in(ctx)
	name, component, _ := strings.Cut(a.A, "/")
	i, is := q.facts.In[site.End{Enclosure: name, Component: component}]
	if !is || nameOf(q.facts.Cables[i].A) != a.A || !q.Visit(1) {
		return nil
	}
	return q.link(i)
}

func (p *place) Kind() string { return p.q.Text(p.q.site.Places[p.name].Kind) }
func (p *place) In() *place {
	return one(p.q, p.q.site.Places, p.q.site.Places[p.name].In, p.q.place)
}
func (p *place) Layout() *string          { return p.q.text(p.q.site.Places[p.name].Layout) }
func (p *place) Row() *string             { return p.q.text(p.q.site.Places[p.name].Row) }
func (p *place) Number() *int32           { return whole(p.q.site.Places[p.name].Number) }
func (p *place) Places() []*place         { return list(p.q, p.q.at[p.name].places, p.q.place) }
func (p *place) Feeds() []*feed           { return list(p.q, p.q.at[p.name].feeds, p.q.feed) }
func (p *place) Buses() []*bus            { return list(p.q, p.q.at[p.name].buses, p.q.bus) }
func (p *place) Loops() []*loop           { return list(p.q, p.q.at[p.name].loops, p.q.loop) }
func (p *place) DoorCooledBy() *loop      { return one(p.q, p.q.site.Loops, p.q.doors[p.name], p.q.loop) }
func (p *place) Enclosures() []*enclosure { return list(p.q, p.q.at[p.name].enclosures, p.q.enclosure) }
func (p *place) Leak() string             { return p.q.leak(p.name) }

func (q *question) leak(at string) string {
	if size, is := q.facts.Leaks[at]; is {
		return q.Text(size)
	}
	return q.Text(facts.LeakNone)
}

func (k *kind) Platform() string         { return k.q.Text(k.q.site.Kinds[k.name].Platform) }
func (k *kind) Bundle() *string          { return k.q.text(k.q.site.Kinds[k.name].Bundle) }
func (k *kind) Passes() *bool            { return k.q.site.Kinds[k.name].Passes }
func (k *kind) Enclosures() []*enclosure { return list(k.q, k.q.are[k.name], k.q.enclosure) }

func (f *feed) On() bool { return f.of.q.facts.Feeds[f.name].On }
func (f *feed) Powers() []*enclosure {
	return list(f.of.q, f.of.q.facts.Takes[f.name], f.of.q.enclosure)
}

func (b *bus) Up() bool     { return b.of.q.facts.Buses[b.name].Up }
func (b *bus) Broken() bool { return b.of.q.facts.Buses[b.name].Broken }
func (b *bus) From() []*enclosure {
	return list(b.of.q, b.of.q.site.Buses[b.name].From, b.of.q.enclosure)
}
func (b *bus) Need() int32 { return int32(b.of.q.site.Buses[b.name].Need) } //nolint:gosec // as whole
func (b *bus) Powers() []*enclosure {
	return list(b.of.q, b.of.q.facts.Takes[b.name], b.of.q.enclosure)
}
func (b *bus) Shares() []*share {
	q, shares := b.of.q, b.of.q.facts.Buses[b.name].Shares
	return list(q, sorted(shares), func(name string) *share { return &share{q, name, shares[name]} })
}

type share struct {
	q     *question
	name  string
	watts float64
}

func (s *share) Watts() float64        { return s.watts }
func (s *share) Enclosure() *enclosure { return one(s.q, s.q.site.Enclosures, s.name, s.q.enclosure) }

type source struct {
	feed *feed
	bus  *bus
}

func (s *source) ToFeed() (*feed, bool) { return s.feed, s.feed != nil }
func (s *source) ToBus() (*bus, bool)   { return s.bus, s.bus != nil }

func (l *loop) State() string { return l.of.q.Text(l.of.q.facts.Loops[l.name].State) }
func (l *loop) Serves() []*enclosure {
	return list(l.of.q, l.of.q.site.Loops[l.name].Serves, l.of.q.enclosure)
}
func (l *loop) Manifolds() []string {
	all := l.of.q.site.Loops[l.name].Manifolds
	names := make([]string, len(all))
	if !l.of.q.Visit(len(all)) {
		return nil
	}
	for i, m := range all {
		names[i] = l.of.q.Text(m.String())
	}
	return names
}
func (l *loop) Doors() []*place { return list(l.of.q, l.of.q.site.Loops[l.name].Doors, l.of.q.place) }
func (l *loop) From() []*enclosure {
	return list(l.of.q, l.of.q.site.Loops[l.name].From, l.of.q.enclosure)
}
func (l *loop) Need() *int32 { return whole(l.of.q.site.Loops[l.name].Need) }

func (e *enclosure) is() site.Enclosure  { return e.q.site.Enclosures[e.name] }
func (e *enclosure) Kind() string        { return e.q.Text(e.is().Kind) }
func (e *enclosure) OfKind() *kind       { return one(e.q, e.q.site.Kinds, e.is().Kind, e.q.kind) }
func (e *enclosure) Place() *place       { return position{e.q, e.is().At}.Place() }
func (e *enclosure) Unit() *int32        { return whole(e.is().At.Unit) }
func (e *enclosure) Slot() *string       { return e.q.text(e.is().At.Slot) }
func (e *enclosure) In() *enclosure      { return one(e.q, e.q.site.Enclosures, e.is().In, e.q.enclosure) }
func (e *enclosure) Circulates() []*loop { return list(e.q, e.q.rounds[e.name], e.q.loop) }
func (e *enclosure) Holds() []*enclosure { return list(e.q, e.q.holds[e.name], e.q.enclosure) }
func (e *enclosure) Ac() bool            { return e.q.facts.Enclosures[e.name].AC }
func (e *enclosure) Out() bool           { return e.q.facts.Enclosures[e.name].Out }
func (e *enclosure) Leak() string        { return e.q.leak(e.name) }
func (e *enclosure) Perst() *string      { return e.q.text(e.q.facts.Enclosures[e.name].Perst) }
func (e *enclosure) Need() *int32 {
	if len(e.is().From) == 0 {
		return nil
	}
	return whole(e.is().Need)
}
func (e *enclosure) FedBy() []*source {
	return list(e.q, e.is().From, e.q.source)
}
func (q *question) source(name string) *source {
	if _, is := q.site.Feeds[name]; is {
		return &source{feed: q.feed(name)}
	}
	return &source{bus: q.bus(name)}
}
func (e *enclosure) Inlets() []*inlet {
	return list(e.q, sorted(e.is().By), func(feed string) *inlet { return &inlet{e, feed} })
}
func (e *enclosure) Delivers() []*bus  { return list(e.q, e.q.facts.Gives[e.name], e.q.bus) }
func (e *enclosure) CooledBy() []*loop { return list(e.q, e.q.facts.Cools[e.name], e.q.loop) }
func (e *enclosure) Ports() []*port {
	return list(e.q, e.q.ports[e.is().Kind], func(component string) *port {
		return &port{e.q, site.End{Enclosure: e.name, Component: component}}
	})
}
func (e *enclosure) Links(a struct{ Network *string }) []*link {
	all := e.q.facts.At[e.name]
	if a.Network != nil {
		var of []int
		for _, i := range all {
			if e.q.networkA[i] == *a.Network {
				of = append(of, i)
			}
		}
		if !e.q.Visit(len(all) - len(of)) { // those too were looked at
			return nil
		}
		all = of
	}
	return list(e.q, all, e.q.link)
}
func (e *enclosure) Level() *int32  { return whole(e.is().Level) }
func (e *enclosure) Group() *string { return e.q.text(e.is().Group) }
func (e *enclosure) Attached() bool { return e.is().Attach != "" }
func (e *enclosure) Vm() bool       { return e.is().VM != "" }
func (e *enclosure) Bmcs() []*bmc {
	return list(e.q, e.q.bmcs()[e.name], func(b fleet.BMC) *bmc { return &bmc{e.q, b} })
}

type inlet struct {
	of   *enclosure
	name string
}

func (i *inlet) Name() string  { return i.of.q.Text(i.name) }
func (i *inlet) On() bool      { return i.of.q.facts.Enclosures[i.of.name].Feeds[i.name] }
func (i *inlet) From() *source { return i.of.q.source(i.of.is().By[i.name]) }

type bmc struct {
	q  *question
	is fleet.BMC
}

func (b *bmc) Redfish() string { return b.q.Text(b.is.Redfish) }
func (b *bmc) Ipmi() *string   { return b.q.text(b.is.IPMI) }
func (b *bmc) User() *string   { return b.q.text(b.is.User) }
func (b *bmc) Macs() []*mac {
	return list(b.q, b.is.MACs, func(m fleet.MAC) *mac { return &mac{b.q, m} })
}

type mac struct {
	q  *question
	is fleet.MAC
}

func (m *mac) Role() string { return m.q.Text(m.is.Role) }
func (m *mac) Path() string { return m.q.Text(m.is.Path) }
func (m *mac) Mac() string  { return m.q.Text(m.is.MAC) }

func (p *port) kind() site.Kind { return p.q.site.Kinds[p.q.site.Enclosures[p.end.Enclosure].Kind] }
func (p *port) in() site.Port   { return p.kind().Network[p.end.Component] } // zero for one that is of none
func (p *port) Name() string    { return p.q.Text(nameOf(p.end)) }
func (p *port) Enclosure() *enclosure {
	return one(p.q, p.q.site.Enclosures, p.end.Enclosure, p.q.enclosure)
}
func (p *port) Width() int32        { return int32(p.kind().Ports[p.end.Component]) } //nolint:gosec // as whole
func (p *port) Network() *network   { return one(p.q, p.q.site.Networks, p.in().Network, p.q.network) }
func (p *port) Technology() *string { return p.q.text(p.in().Technology) }
func (p *port) Joins() *string      { return p.q.text(string(p.in().Joins)) }
func (p *port) Rail() *string       { return p.q.text(p.in().RailText()) }
func (p *port) Plane() *int32       { return whole(p.in().Plane) }
func (p *port) Number() *int32      { return whole(p.in().Number) }
func (p *port) Device() *string     { return p.q.text(p.in().Device) }
func (p *port) Link() *link {
	i, is := p.q.facts.In[p.end]
	if !is || !p.q.Visit(1) {
		return nil
	}
	return p.q.link(i)
}

func (l *link) is() facts.LinkState { return l.q.facts.Links[l.i] }
func (l *link) A() string           { return l.q.Text(l.is().A) }
func (l *link) B() string           { return l.q.Text(l.is().B) }
func (l *link) To() *string         { return l.q.text(l.is().To) }
func (l *link) Ends() []*port {
	c := l.q.facts.Cables[l.i]
	return list(l.q, []site.End{c.A, c.B}, l.q.port)
}
func (l *link) Path() string      { return l.q.Text(l.is().Path) }
func (l *link) Through() *path    { return one(l.q, l.q.along, l.is().Path, l.q.path) }
func (l *link) Network() *network { return one(l.q, l.q.site.Networks, l.q.networkA[l.i], l.q.network) }
func (l *link) Width() *int32     { return whole(l.q.site.Links[l.i].Width) }
func (l *link) Up() bool          { return l.is().Up }
func (l *link) Loss() float64     { return l.is().Loss }
func (l *link) Delay() string     { return l.q.Text(l.is().Delay.String()) }
func (l *link) Why() []*cause {
	return list(l.q, l.is().Why, func(c facts.Cause) *cause { return &cause{l.q, c} })
}

type cause struct {
	q  *question
	is facts.Cause
}

func (c *cause) Enclosure() *string { return c.q.text(c.is.Enclosure) }
func (c *cause) Cause() string      { return c.q.Text(c.is.Cause) }

func (p *path) Out() bool      { return p.q.facts.Paths[p.name].Out }
func (p *path) Links() []*link { return list(p.q, p.q.along[p.name], p.q.link) }

func (n *network) is() site.Network             { return n.q.site.Networks[n.name] }
func (n *network) Technology() string           { return n.q.Text(n.is().Technology) }
func (n *network) Shape() *string               { return n.q.text(string(n.is().Shape)) }
func (n *network) Blocking() *string            { return n.q.text(site.Ratio(n.is().Blocking)) }
func (n *network) Throughput() *string          { return n.q.text(site.Part(n.is().Throughput)) }
func (n *network) Rails() *int32                { return whole(n.is().Rails) }
func (n *network) DeviationAcceptedBy() *string { return n.q.text(n.is().AcceptedBy) }
func (n *network) Links() []*link               { return list(n.q, n.q.linksOf[n.name], n.q.link) }
func (n *network) Tolerance() *tolerance {
	if n.is().Tolerance == (site.Tolerance{}) {
		return nil
	}
	return &tolerance{n.q, n.is().Tolerance}
}
func (n *network) Ports() []*port {
	var ends []site.End
	for _, j := range n.q.joined[n.name] {
		for _, enclosure := range n.q.are[j.kind] {
			ends = append(ends, site.End{Enclosure: enclosure, Component: j.component})
		}
	}
	return list(n.q, ends, n.q.port)
}

type tolerance struct {
	q  *question
	is site.Tolerance
}

func (t *tolerance) Blocking() *string   { return t.q.text(site.Ratio(t.is.Blocking)) }
func (t *tolerance) Throughput() *string { return t.q.text(site.Part(t.is.Throughput)) }
func (t *tolerance) Cables() *int32      { return whole(t.is.Cables) }
