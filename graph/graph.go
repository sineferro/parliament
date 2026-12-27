// SPDX-License-Identifier: BSD-3-Clause

// Package graph answers questions in GraphQL about a site: what hangs on what, and how it is now. It holds no fact. A question
// walks the graph that package facts keeps, and beside it the names of the site file from the side that facts has no use for.
package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"

	"github.com/graph-gophers/graphql-go"
	wrong "github.com/graph-gophers/graphql-go/errors"
	"github.com/graph-gophers/graphql-go/trace/noop"

	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/site"
)

// The limits of a question.
const (
	// maxDepth lets the question pass by which clients read a schema, which has 15.
	maxDepth = 16
	// maxVisits is of parts of the site, each as often as the question comes by it.
	maxVisits = 30_000
	// maxFields is what a question names, with its fragments written out wherever they are used.
	maxFields = 1000
	// maxDefinitions is of operations and fragments. The library looks at what a fragment has again for each operation that comes
	// to it, and only then counts anything.
	maxDefinitions = 16
	// maxName is of bytes, and longer than any name of the schema or of a client's making.
	maxName = 255
	// freeNames is how many colons a question has for nothing. Each may give a field another name, by which it is answered once
	// more, at every part that has it. So with each so many of them a visit counts for one more. With the some 25 fields that a
	// part has at most, no visit that is counted answers more than some 40, but for lists of names, whose names count as visits.
	freeNames = 16
	// freeLetters is how many letters names have for nothing beyond the usualName first ones of each. They are in the answer at
	// every part, so with each so many of them too a visit counts for one more.
	freeLetters = 64
	usualName   = 20
	// maxTold is how many mistakes of a question are told.
	maxTold = 10
)

// Why a question is not answered.
var (
	ErrDeep = errors.New("graph: the question goes too deep")
	ErrMuch = errors.New("graph: the question visits too much")
)

// Mistakes is a question that is none of the schema's.
type Mistakes []Mistake

func (Mistakes) Error() string { return "graph: the question does not fit the schema" }

// Mistake is one, in the form that GraphQL has for it.
type Mistake struct {
	Message   string     `json:"message" doc:"What is wrong, for people. It may be another text in the next release."`
	Locations []Location `json:"locations,omitempty" doc:"Where in the question."`
}

// Location is a place in a question, from 1.
type Location struct {
	Line   int `json:"line" doc:"The line, from 1."`
	Column int `json:"column" doc:"The column, from 1."`
}

// Graph answers questions about one site. It is safe for concurrent use.
type Graph struct {
	site    *site.Site
	now     func() (*facts.Graph, uint64)
	records func() []fleet.Record
	schema  *graphql.Schema

	places, kinds, feeds, buses, loops, paths, enclosures, networks []string // sorted

	at       map[string]*sits    // by place
	holds    map[string][]string // by enclosure, those that sit in it
	are      map[string][]string // by kind, its enclosures
	ports    map[string][]string // by kind, sorted
	along    map[string][]int    // by path, where in the site's order its links are
	linksOf  map[string][]int    // by network, the same
	joined   map[string][]joint  // by network, sorted
	networkA []string            // of the A end of each link, "" for none
}

// joint is a port that every enclosure of a kind has in a network.
type joint struct{ kind, component string }

// sits is what is at a place.
type sits struct{ places, feeds, buses, loops, enclosures []string }

// New is the graph of a site, whose facts now gives, with the number of the newest event in them. records is what the inventory
// holds. It panics where the schema and the types here do not fit together.
func New(s *site.Site, now func() (*facts.Graph, uint64), records func() []fleet.Record) *Graph {
	g := &Graph{site: s, now: now, records: records,
		places: sorted(s.Places), kinds: sorted(s.Kinds), feeds: sorted(s.Feeds), buses: sorted(s.Buses), loops: sorted(s.Loops),
		enclosures: sorted(s.Enclosures), networks: sorted(s.Networks),
		at: map[string]*sits{}, holds: map[string][]string{}, are: map[string][]string{}, ports: map[string][]string{},
		along: map[string][]int{}, linksOf: map[string][]int{}, joined: map[string][]joint{},
		networkA: make([]string, len(s.Links))}
	for _, name := range g.places {
		g.at[name] = new(sits)
	}
	// What a program made may be at no place, and a file never is.
	add := func(place string, to func(*sits) *[]string, name string) {
		if at := g.at[place]; at != nil {
			all := to(at)
			*all = append(*all, name)
		}
	}
	for _, name := range g.places {
		add(s.Places[name].In, func(at *sits) *[]string { return &at.places }, name)
	}
	for _, name := range g.feeds {
		add(s.Feeds[name].At.Place, func(at *sits) *[]string { return &at.feeds }, name)
	}
	for _, name := range g.buses {
		add(s.Buses[name].At.Place, func(at *sits) *[]string { return &at.buses }, name)
	}
	for _, name := range g.loops {
		add(s.Loops[name].At.Place, func(at *sits) *[]string { return &at.loops }, name)
	}
	for _, name := range g.enclosures {
		e := s.Enclosures[name]
		add(e.At.Place, func(at *sits) *[]string { return &at.enclosures }, name)
		g.are[e.Kind] = append(g.are[e.Kind], name)
		if e.In != "" {
			g.holds[e.In] = append(g.holds[e.In], name)
		}
	}
	for _, name := range g.kinds {
		k := s.Kinds[name]
		g.ports[name] = sorted(k.Ports)
		for _, component := range g.ports[name] {
			if network := k.Network[component].Network; network != "" && g.are[name] != nil {
				g.joined[network] = append(g.joined[network], joint{name, component})
			}
		}
	}
	for i, l := range s.Links {
		path := facts.PathOf(l)
		g.along[path] = append(g.along[path], i)
		if network := s.Kinds[s.Enclosures[l.A.Enclosure].Kind].Network[l.A.Component].Network; network != "" {
			g.networkA[i] = network
			g.linksOf[network] = append(g.linksOf[network], i)
		}
	}
	g.paths = sorted(g.along)
	g.schema = graphql.MustParseSchema(Schema(), &root{}, graphql.UseStringDescriptions(), graphql.MaxDepth(maxDepth),
		graphql.MaxSelections(maxFields), graphql.DisableFieldSelections(), graphql.Tracer(counting{}),
		graphql.MaxParallelism(1), // the walk waits for nothing, and shares the processors with what keeps the site's time
		graphql.Logger(quiet{}), graphql.PanicHandler(quiet{}))
	return g
}

func sorted[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

// question is one that is being answered.
type question struct {
	*Graph
	facts  *facts.Graph
	bmcs   func() map[string][]fleet.BMC
	each   int64 // what a visit counts
	left   atomic.Int64
	refuse context.CancelCauseFunc
}

type asked struct{}

// Ask answers a question, all of it of one moment, and gives the number of the newest event then. operation is the one to answer
// of several, "" for the only one. Its errors are Mistakes, ErrDeep, ErrMuch and that of ctx, and any other is a fault here.
func (g *Graph) Ask(ctx context.Context, text, operation string, variables map[string]any) (json.RawMessage, uint64, error) {
	if definitions(text) > maxDefinitions || dear(text, variables) {
		return nil, 0, ErrMuch
	}
	ctx, refuse := context.WithCancelCause(ctx)
	defer refuse(nil)
	q, seq := g.question(text, refuse)
	answer := g.exec(context.WithValue(ctx, asked{}, q), text, operation, variables)
	if err := context.Cause(ctx); err != nil {
		return nil, 0, err
	}
	if err := why(answer.Errors); err != nil {
		return nil, 0, err
	}
	return answer.Data, seq, nil
}

// exec has the library answer. It panics for some texts that are no GraphQL, as one with an escape that Go does not know. A panic
// of a type here does not come this way: quiet takes it.
func (g *Graph) exec(ctx context.Context, text, operation string, variables map[string]any) (answer *graphql.Response) {
	defer func() {
		if recover() != nil {
			answer = &graphql.Response{Errors: []*wrong.QueryError{wrong.Errorf("the question cannot be read")}}
		}
	}()
	return g.schema.Exec(ctx, text, operation, variables)
}

func (g *Graph) question(text string, refuse context.CancelCauseFunc) (*question, uint64) {
	now, seq := g.now()
	q := &question{Graph: g, facts: now, refuse: refuse, each: weight(text),
		bmcs: sync.OnceValue(func() map[string][]fleet.BMC {
			all := map[string][]fleet.BMC{}
			for _, r := range g.records() {
				all[r.Name] = r.BMCs
			}
			return all
		})}
	q.left.Store(maxVisits)
	return q, seq
}

// aside is what of a question is not its structure: texts and comments. For the library a text that a quote follows at once opens
// a block, whatever is in it.
var aside = regexp.MustCompile(`"(?:[^"\\\n]|\\.)*"(?:"(?s:\\"""|.)*?(?:"""|\z))?|#[^\r\n]*`)

// definitions is how many operations and fragments a question has: the braces that nothing is around.
func definitions(text string) int {
	n, depth := 0, 0
	for _, r := range aside.ReplaceAllString(text, " ") {
		switch r {
		case '{', '(', '[':
			if r == '{' && depth == 0 {
				n++
			}
			depth++
		case '}', ')', ']':
			depth--
		}
	}
	return n
}

// dear is whether the library would take long to check a question, which nothing stops once it has begun, not even that the
// client leaves. For each operation it looks at each use of a variable or a fragment and at each list, of a type too, and for
// each of those at what is in the variables. It writes long names into the mistakes that it finds, again for each.
func dear(text string, variables map[string]any) bool {
	bare := aside.ReplaceAllString(text, " ")
	for name := range names(bare) {
		if len(name) > maxName {
			return true
		}
	}
	uses := strings.Count(bare, "$") + strings.Count(bare, "...")
	looks := uses + strings.Count(bare, "[")
	return looks*definitions(text) > maxFields ||
		looks*values(variables)+uses*strings.Count(text, `"`)/2 > maxVisits
}

// values is how many values v is, with those within it.
func values(v any) int {
	n := 1
	switch v := v.(type) {
	case []any:
		for _, in := range v {
			n += values(in)
		}
	case map[string]any:
		for _, in := range v {
			n += values(in)
		}
	}
	return n
}

// names is the names and the numbers of a text.
func names(text string) iter.Seq[string] {
	return strings.FieldsFuncSeq(text, func(r rune) bool {
		return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// weight is what a visit counts in a question.
func weight(text string) int64 {
	long := 0
	for name := range names(text) {
		long += max(0, len(name)-usualName)
	}
	return 1 + int64(strings.Count(text, ":")/freeNames+long/freeLetters)
}

// why is the error for those of an answer.
func why(errs []*wrong.QueryError) error {
	var all Mistakes
	for _, e := range errs {
		switch {
		case e.Rule == "MaxDepthExceeded":
			return ErrDeep
		case e.Rule == "OverlapValidationLimitExceeded", errors.Is(e.Err, graphql.ErrTooManySelections):
			return ErrMuch
		case errors.As(e.Err, new(fault)):
			return e.Err
		}
		if e.Message == "graphql-ws protocol header is missing" { // which is of another way to ask
			e.Message = "no subscriptions are offered by the schema"
		}
		m := Mistake{Message: e.Message}
		for _, at := range e.Locations {
			m.Locations = append(m.Locations, Location(at))
		}
		if all = append(all, m); len(all) == maxTold {
			break
		}
	}
	if all == nil {
		return nil
	}
	return all
}

// visit counts n parts of the site, and says whether the question may have them. Once it may not, nothing more is answered.
func (q *question) visit(n int) bool {
	if q.left.Add(-q.each*int64(n)) >= 0 {
		return true
	}
	q.refuse(ErrMuch)
	return false
}

// counting counts the fields that are asked of the schema itself, which no type here gives.
type counting struct{ noop.Tracer }

func (c counting) TraceField(ctx context.Context, _, of, _ string, _ bool, _ map[string]any) (context.Context,
	func(*wrong.QueryError)) {
	if strings.HasPrefix(of, "__") {
		ctx.Value(asked{}).(*question).visit(1)
	}
	return ctx, func(*wrong.QueryError) {}
}

// fault is a panic of a resolver.
type fault struct{ of any }

func (f fault) Error() string { return fmt.Sprintf("graph: %v", f.of) }

// quiet leaves it to the caller of Ask to tell of a panic.
type quiet struct{}

func (quiet) LogPanic(context.Context, any) {}
func (quiet) MakePanicError(_ context.Context, of any) *wrong.QueryError {
	return &wrong.QueryError{Err: fault{of}}
}

func or[T comparable](v T) *T {
	if v == *new(T) {
		return nil
	}
	return &v
}

func whole(n int) *int32 { return or(int32(n)) } //nolint:gosec // the site file bounds each

func nameOf(end site.End) string { return end.Enclosure + "/" + end.Component }
