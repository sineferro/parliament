// SPDX-License-Identifier: BSD-3-Clause

package network

import (
	"bufio"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"maps"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/flightpath/topology/report"
	"github.com/sineferro/flightpath/topology/routes"
	"github.com/sineferro/flightpath/topology/words"

	"github.com/sineferro/parliament/site"
)

// The files that tell of the routes of a fabric, by the programs that write them. The last three may be missing.
const (
	TopologyFile = "ibnetdiscover.txt"
	TablesFile   = "opensm-lfts.dump"
	LanesFile    = "opensm-sl2vl.dump"
	PathsFile    = "saquery.txt"
	ManagerFile  = "opensm.txt" // lines of OpenSM's options and log
)

const (
	bisections = 200
	seed       = 1
	maxLog     = 1 << 30
)

// ErrRanks is an order of ranks that is none of the fabric's.
var ErrRanks = errors.New("no order of ranks")

// Routes is what the routes of a fabric make of its cables.
type Routes struct {
	APIVersion string        `json:"apiVersion"`
	Kind       string        `json:"kind"`
	Adapters   int           `json:"adapterPorts"`
	Switches   int           `json:"switches"`
	Cables     int           `json:"cables"`
	Unit       string        `json:"unit"` // of rates
	Engine     Engine        `json:"engine"`
	Missing    *Compared     `json:"missing"` // the site's cables, and those that the fabric has not; null without a site
	Extra      *Compared     `json:"extra"`   // the fabric's cables, and those that the site has not
	Faults     []RouteFault  `json:"faults"`
	Order      string        `json:"order"` // of the ranks
	Seed       uint64        `json:"seed"`  // of the permutation and the halves
	Ranks      []RailRanks   `json:"ranks"`
	Patterns   []Pattern     `json:"patterns"`
	Bisection  RandomHalves  `json:"effectiveBisection"`
	Deadlock   RouteDeadlock `json:"deadlock"`
	NotTold    []string      `json:"notTold"`
}

// Compared is cables of one side that are held against the other.
type Compared struct {
	Cables   int            `json:"cables"`
	Compared int            `json:"compared"`
	Differ   []report.Cable `json:"differ"`
	Untold   []string       `json:"untold"` // enclosures, nodes and ports by which the rest could not be compared
}

// Engine is OpenSM's routing engine, "" for not told.
type Engine struct {
	Ran   string `json:"ran,omitempty"`
	Asked string `json:"asked,omitempty"` // as in routing_engine
}

// RouteFault is one thing that is wrong with ways, and the first of them.
type RouteFault struct {
	Why   routes.Why `json:"why"`
	Pairs int        `json:"pairs"`
	From  string     `json:"from"` // a switch
	To    string     `json:"to"`
	At    string     `json:"at"`
}

// RailRanks is how many ranks are on a rail, or on all of them for a fabric without.
type RailRanks struct {
	Rail  string `json:"rail,omitempty"`
	Ranks int    `json:"ranks"`
}

// Pattern is what the routes keep of the rate that the adapters' cables alone would allow, with all rails at once.
type Pattern struct {
	Name    string   `json:"name"`
	Detail  string   `json:"detail"`
	Kept    *big.Rat `json:"kept,omitempty"` // of the worst round, or of all flows at once for all-to-all
	Worst   *big.Rat `json:"keptByWorstFlow,omitempty"`
	OfIdeal *big.Rat `json:"atMostOfIdeal,omitempty"` // of what ideal routing keeps, where that is below 1
	InStep  *big.Rat `json:"inStep,omitempty"`        // over all rounds, each after the other, where there are several
	Fullest *Fullest `json:"fullest,omitempty"`
	Rails   []Kept   `json:"rails"`          // none if there is but one
	None    NoRoute  `json:"none,omitempty"` // why there is no figure
}

// Kept is that of one rail alone.
type Kept struct {
	Rail  string   `json:"rail"`
	Kept  *big.Rat `json:"kept"`
	Worst *big.Rat `json:"keptByWorstFlow,omitempty"`
}

// Fullest is the cable between switches that leaves each of its flows least, the first by name, and whose they are.
type Fullest struct {
	Cable report.Cable `json:"cable"`           // in the direction of the flows
	Alike int          `json:"others,omitzero"` // how many others leave as little
	Flows int64        `json:"flows"`
	Share *big.Rat     `json:"share"`
	From  []string     `json:"from"`
	To    []string     `json:"to"`
}

// RandomHalves is the effective bisection bandwidth, as a part of what the adapters could send.
type RandomHalves struct {
	Mean   *big.Rat `json:"mean,omitempty"`
	Least  *big.Rat `json:"least,omitempty"`
	Halves int      `json:"halves"`
	Rails  []Kept   `json:"rails"` // the mean of each
	None   NoRoute  `json:"none,omitempty"`
}

// RouteDeadlock is the shortest cycle of cables whose buffers can wait for each other, if there is one.
type RouteDeadlock struct {
	Cycle   []Lane   `json:"cycle"`
	Replies bool     `json:"onlyWithReplies,omitzero"`
	Drawn   bool     `json:"drawn,omitzero"` // it takes levels that dfsssp may draw, and those in the files may be others
	NoTable []string `json:"noTable"`        // switches in it whose SL2VL table is not told, so that it may be none
	None    NoRoute  `json:"none,omitempty"` // why it cannot be told
}

// NoRoute is a fixed word for why the routes give no figure or no answer.
type NoRoute string

const (
	Adaptive NoRoute = "adaptive" // the engine is none of which a way is known to be fixed
	NoWay    NoRoute = "no-way"
	TooLarge NoRoute = "too-large"
	FewRanks NoRoute = "few-ranks"
	NotTold  NoRoute = "not-told" // the service levels, or a row of an SL2VL table
)

// Lane is a virtual lane of a cable, in the direction from A to B.
type Lane struct {
	report.Cable
	VL int `json:"vl"`
}

// Met says whether every way arrives, none can deadlock, and the engine is the one that was asked for, as far as that is told.
func (r *Routes) Met() bool {
	arrives := !slices.ContainsFunc(r.Faults, func(f RouteFault) bool { return f.Why != routes.Detour })
	return arrives && r.Deadlock.Cycle == nil && r.Deadlock.None == "" && r.Engine.asAsked()
}

func (e Engine) asAsked() bool {
	first, _, _ := strings.Cut(e.Asked, ",")
	return e.Asked == "" || e.Ran == strings.TrimSpace(first)
}

// fixed is what OpenSM 3.3.24 has for routing_engine. Each gives a pair one way, or takes no part in it.
var fixed = []string{"minhop", "updn", "dnup", "file", "ftree", "lash", "dor", "torus-2QoS", "nue", "dfsssp", "sssp",
	"no_fallback", ""}

// adaptive is the engine by which no figure holds, "" if they do: it ran, or may have if that is not told, and is none that is
// known.
func (e Engine) adaptive() string {
	for name := range strings.SplitSeq(cmp.Or(e.Ran, e.Asked), ",") {
		if name = strings.TrimSpace(name); !slices.Contains(fixed, name) {
			return name
		}
	}
	return ""
}

type routed struct {
	Routes
	names
	net    *routes.Network
	orders [][]int
}

// OfRoutes reports on the files in dir. The names are those of the site, or without one those that the nodes give themselves.
// ranks has a host or an adapter's port on each line, or is nil for all, host by host.
func OfRoutes(dir fs.FS, s *site.Site, ranks io.Reader) (*Routes, error) {
	r := &routed{Routes: Routes{APIVersion: "parliament/v0", Kind: "RoutesReport", Order: "host by host", Unit: "Gb/s",
		Seed: seed}}
	p, err := r.read(dir)
	if err != nil {
		return nil, err
	}
	if r.net, err = routes.New(p); err != nil {
		return nil, err
	}
	r.Adapters, r.Switches, r.Cables = len(p.Terminals), len(p.Switches), len(p.Cables)
	for _, x := range words.Merged(r.name(p, s)) {
		r.NotTold = append(r.NotTold, fmt.Sprintf("%s (%d): %s", x.Why, len(x.Names), words.Some(x.Names)))
	}
	if s != nil {
		r.Missing, r.Extra = r.compare(p, s)
	}
	if err := r.rank(p, s, ranks); err != nil {
		return nil, err
	}
	r.faults()
	if err := r.patterns(); err != nil {
		return nil, err
	}
	if err := r.deadlock(); err != nil {
		return nil, err
	}
	if r.Engine.adaptive() != "" {
		r.Bisection, r.Deadlock = RandomHalves{Halves: bisections, None: Adaptive}, RouteDeadlock{None: Adaptive}
		for i, p := range r.Patterns {
			r.Patterns[i] = Pattern{Name: p.Name, Detail: p.Detail, None: Adaptive}
		}
	}
	return &r.Routes, nil
}

func (r *routed) read(dir fs.FS) (p routes.Parts, err error) {
	open := func(name string, read func(io.Reader) error) error {
		f, err := dir.Open(name)
		if err != nil {
			return err
		}
		defer f.Close()
		return read(f)
	}
	if err = open(TopologyFile, func(f io.Reader) (err error) { p, err = routes.ReadTopology(f); return err }); err != nil {
		return p, err
	}
	if err = open(TablesFile, func(f io.Reader) error { return routes.ReadTables(f, &p) }); err != nil {
		return p, err
	}
	var first []uint8
	for _, optional := range []struct {
		file, without string
		read          func(io.Reader) error
	}{
		{LanesFile, "whether OpenSM sets SL2VL tables", func(f io.Reader) error { return routes.ReadLanes(f, &p) }},
		{PathsFile, "service levels", func(f io.Reader) error { return routes.ReadPaths(f, &p) }},
		{ManagerFile, "the routing engine", func(f io.Reader) (err error) { r.Engine, first, err = readManager(f); return err }},
	} {
		if err := open(optional.file, optional.read); errors.Is(err, fs.ErrNotExist) {
			if optional.file == PathsFile && p.SL == nil {
				continue // without SL2VL tables all levels have one lane
			}
			r.NotTold = append(r.NotTold, optional.without+", as there is no "+optional.file)
		} else if err != nil {
			return p, err
		}
	}
	if told := p.SL; told != nil && first != nil {
		r.Deadlock.Drawn = true
		p.SL = func(slid, dlid uint16) (uint8, bool) {
			sl, known := told(slid, dlid)
			return first[sl], known
		}
	}
	return p, nil
}

var (
	askedLine = regexp.MustCompile(`^routing_engine\s+([\w-]+(?:\s*,\s*[\w-]+)*)\s*$`)
	ranLine   = regexp.MustCompile(`: (\S+) tables configured on all switches\s*$`)
	laneLine  = regexp.MustCompile(`:\s+(\d+)\. lane: (\d+)\s*$`)
)

// readManager finds the engines that were asked for and that ran last. dfsssp spreads what one lane could hold over a range of
// levels, and draws one for each that asks for a path: first is the first of its range for each level.
func readManager(in io.Reader) (e Engine, first []uint8, err error) {
	rest := &io.LimitedReader{R: in, N: maxLog}
	var counts []string
	all := bufio.NewScanner(rest)
	for all.Scan() {
		line := all.Text()
		if m := askedLine.FindStringSubmatch(line); m != nil {
			e.Asked = m[1]
		} else if m := ranLine.FindStringSubmatch(line); m != nil {
			e.Ran = m[1]
		} else if strings.Contains(line, "aths per VL (before balancing)") {
			first = nil
		} else if strings.Contains(line, "#paths per VL (after balancing)") {
			counts, first = nil, slices.Repeat([]uint8{0}, 16)
		} else if m := laneLine.FindStringSubmatch(line); m != nil && first != nil {
			lane, err := strconv.Atoi(m[1])
			if err != nil || lane != len(counts) || lane >= len(first) {
				return e, nil, fmt.Errorf("%s: %w", ManagerFile, routes.ErrRead)
			}
			if counts = append(counts, m[2]); lane > 0 {
				first[lane] = uint8(lane) // #nosec G115 -- within 16
				if m[2] == counts[lane-1] {
					first[lane] = first[lane-1]
				}
			}
		}
	}
	if rest.N <= 0 {
		return e, nil, fmt.Errorf("%s: %w", ManagerFile, routes.ErrSize)
	}
	if err := all.Err(); err != nil {
		return e, nil, fmt.Errorf("%s: %w", ManagerFile, err)
	}
	if e.Ran != "dfsssp" {
		first = nil
	}
	return e, first, nil
}

func (r *routed) rank(p routes.Parts, s *site.Site, ranks io.Reader) error {
	of := map[string]int{}
	var all []string
	for i, t := range p.Terminals {
		all, of[r.label[t.Name]] = append(all, r.label[t.Name]), i
	}
	all = words.Natural(all)
	if ranks != nil {
		listed, err := pick(all, ranks)
		if err != nil {
			return err
		}
		all, r.Order = listed, "as listed"
	}
	by, untold := map[int][]int{}, []string(nil)
	for _, name := range all {
		rail := 0
		if s != nil {
			box, port, _ := strings.Cut(name, "/")
			if rail = s.Kinds[s.Enclosures[box].Kind].Network[port].Rail; rail == 0 {
				untold = append(untold, name)
			}
		}
		by[rail] = append(by[rail], of[name])
	}
	for _, rail := range slices.Sorted(maps.Keys(by)) {
		name := map[int]string{site.NoRail: "no rail", 0: "an untold rail"}[rail]
		if rail > 0 {
			name = fmt.Sprint("rail ", rail)
		} else if len(by) == 1 {
			name = ""
		}
		r.orders, r.Ranks = append(r.orders, by[rail]), append(r.Ranks, RailRanks{name, len(by[rail])})
	}
	if len(untold) > 0 {
		r.NotTold = append(r.NotTold, fmt.Sprintf("the rails (%d): %s", len(untold), words.Some(untold)))
	}
	return nil
}

// pick has the names that each line stands for: one, or all of a host.
func pick(all []string, ranks io.Reader) (listed []string, err error) {
	seen := map[string]bool{}
	in := bufio.NewScanner(ranks)
	number := 1
	for ; in.Scan(); number++ {
		line := strings.TrimSpace(in.Text())
		if line == "" {
			continue
		}
		known := false
		for _, name := range all {
			if host, _, _ := strings.Cut(name, "/"); name == line || host == line {
				if known = true; seen[name] {
					return nil, fmt.Errorf("%w: line %d: %s is there twice", ErrRanks, number, name)
				}
				seen[name], listed = true, append(listed, name)
			}
		}
		if !known {
			return nil, fmt.Errorf("%w: line %d: the fabric has no %q", ErrRanks, number, line)
		}
	}
	if err := in.Err(); err != nil {
		return nil, fmt.Errorf("%w: line %d: %w", ErrRanks, number, err)
	}
	return listed, nil
}

func (r *routed) faults() {
	for f := range r.net.Faults() {
		i := slices.IndexFunc(r.Faults, func(x RouteFault) bool { return x.Why == f.Why })
		if i < 0 {
			i = len(r.Faults)
			at := r.label[f.At.Node]
			if f.At.Port != routes.NoPort {
				at = r.end(f.At)
			}
			r.Faults = append(r.Faults, RouteFault{f.Why, 0, r.label[f.From], r.label[f.To], at})
		}
		r.Faults[i].Pairs += f.Terminals
	}
}

func (r *routed) patterns() error {
	most := 0
	for _, o := range r.orders {
		most = max(most, len(o))
	}
	side := int(math.Sqrt(float64(most)))
	for side > 1 && most%side != 0 {
		side--
	}
	grid := []int{max(1, side), most / max(1, side)}
	for _, x := range []struct {
		name, detail string
		of           routes.Pattern
		atOnce       bool
	}{
		{"all-to-all", "linear shift, all rounds at once", routes.Shift(most), true},
		{"allreduce by ring", "each to the next rank", routes.Ring(most), false},
		{"allreduce by doubling", "recursive doubling", routes.RecursiveDoubling(most), false},
		{"nearest neighbour", fmt.Sprintf("both ways in a grid of %d x %d", grid[0], grid[1]), routes.Neighbours(grid...), false},
		{"random permutation", fmt.Sprint("seed ", seed), routes.Permutation(most, seed), false},
	} {
		p := Pattern{Name: x.name, Detail: x.detail}
		if err := r.lay(&p, x.of, x.atOnce); err != nil {
			if p.None = noFigure(err); p.None == "" {
				return err
			}
		}
		r.Patterns = append(r.Patterns, p)
	}
	r.Bisection.Halves = bisections
	b, err := r.net.EffectiveBisection(slices.Concat(r.orders...), bisections, seed)
	if r.Bisection.None = noFigure(err); err != nil && r.Bisection.None == "" {
		return err
	} else if err != nil {
		return nil
	}
	r.Bisection.Mean, r.Bisection.Least = b.Effective.Mean, b.Effective.Least
	for i, order := range r.orders {
		if len(r.orders) < 2 || len(order) < 2 {
			continue
		}
		if b, err = r.net.EffectiveBisection(order, bisections, seed); err != nil {
			return err
		}
		r.Bisection.Rails = append(r.Bisection.Rails, Kept{Rail: r.Ranks[i].Rail, Kept: b.Effective.Mean})
	}
	return nil
}

// noFigure is why a figure is missing from a report that is right without it.
func noFigure(err error) NoRoute {
	switch {
	case errors.Is(err, routes.ErrNoWay):
		return NoWay
	case errors.Is(err, routes.ErrSize):
		return TooLarge
	case errors.Is(err, routes.ErrInput):
		return FewRanks
	}
	return ""
}

func (r *routed) lay(p *Pattern, of routes.Pattern, atOnce bool) error {
	flows, round, kept, worst, err := r.worst(of, atOnce, r.orders...)
	if err != nil {
		return err
	}
	if kept == nil {
		p.None = noFigure(routes.ErrInput)
		return nil
	}
	p.Kept, p.Worst = kept, worst
	if atOnce || round > 0 {
		if p.InStep, err = r.net.InStep(routes.Rounds(of, r.orders...)); err != nil {
			return err
		}
	}
	if round > 0 && kept.Cmp(big.NewRat(1, 1)) < 0 {
		p.Detail += fmt.Sprintf(", round %d the worst", round)
	}
	load, err := r.net.Load(flows)
	if err != nil {
		return err
	}
	if most := load.OfIdeal(); most != nil && most.Cmp(big.NewRat(1, 1)) < 0 {
		p.OfIdeal = most
	}
	full, share := map[string]routes.Use{}, (*big.Rat)(nil) // those that leave the least, by name
	for _, u := range load.Worst(math.MaxInt) {
		if r.adapter[u.From.Node] || r.adapter[u.To.Node] {
			continue
		}
		if share = cmp.Or(share, u.Share); u.Share.Cmp(share) > 0 {
			break
		}
		full[r.cable(u.Channel).String()] = u
	}
	if len(full) > 0 {
		first := words.Keys(full)[0]
		u, from, to := full[first], map[string]bool{}, map[string]bool{}
		for f := range r.net.Through(u.Channel, flows) {
			from[r.terminals[f.From]], to[r.terminals[f.To]] = true, true
		}
		p.Fullest = &Fullest{r.cable(u.Channel), len(full) - 1, u.Flows, share, words.Keys(from), words.Keys(to)}
	}
	if len(r.orders) < 2 {
		return nil
	}
	for i, order := range r.orders {
		_, _, kept, worst, err := r.worst(of, atOnce, order)
		if err != nil {
			return err
		}
		p.Rails = append(p.Rails, Kept{r.Ranks[i].Rail, kept, worst})
	}
	return nil
}

// worst is the round that keeps the least, by its worst flow where several keep as much, and its number from 1 where there are
// several. With atOnce all rounds are one.
func (r *routed) worst(of routes.Pattern, atOnce bool, orders ...[]int) (flows iter.Seq[routes.Flow], number int,
	kept, worst *big.Rat, err error) {
	rounds := func(yield func(iter.Seq[routes.Flow]) bool) {
		if atOnce {
			yield(routes.Sum(routes.Rounds(of, orders...)))
			return
		}
		for round := range routes.Rounds(of, orders...) {
			if !yield(slices.Values(round)) {
				return
			}
		}
	}
	i := 0
	for round := range rounds {
		i++
		load, err := r.net.Load(round)
		if err != nil {
			return nil, 0, nil, nil, err
		}
		k := load.Kept()
		if k == nil {
			continue
		}
		w, err := r.net.KeptByWorst(round)
		if err != nil {
			return nil, 0, nil, nil, err
		}
		if kept == nil || cmp.Or(k.Cmp(kept), w.Cmp(worst)) < 0 {
			flows, number, kept, worst = round, i, k, w
		}
	}
	if i < 2 {
		number = 0
	}
	return flows, number, kept, worst, nil
}

func (r *routed) deadlock() error {
	c, err := r.net.Deadlock()
	switch d := &r.Deadlock; {
	case errors.Is(err, routes.ErrNotTold):
		d.None = NotTold
	case errors.Is(err, routes.ErrSize):
		d.None = noFigure(err)
	case err != nil:
		return err
	case c == nil:
		d.Drawn = false
	default:
		d.Replies = c.Replies
		for _, l := range c.Lanes {
			d.Cycle = append(d.Cycle, Lane{r.cable(l.Channel), l.VL})
		}
		for _, s := range c.NoTable {
			d.NoTable = append(d.NoTable, r.label[s])
		}
	}
	return nil
}
