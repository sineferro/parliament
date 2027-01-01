// SPDX-License-Identifier: BSD-3-Clause

// Package serve runs a site: its nodes, the keeper of its facts, its time, and the operator API over them.
package serve

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/endpoint"
	"github.com/sineferro/libhootl/cli/exitcode"
	"github.com/sineferro/libhootl/files/reread"
	"github.com/sineferro/libhootl/files/secret"
	"github.com/sineferro/tyto/nodeapi"

	"github.com/sineferro/parliament/api"
	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/fabrics"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/fleet"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/parts"
	"github.com/sineferro/parliament/plant"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
	"github.com/sineferro/parliament/timing"
)

// How many events are kept: what keptCycles of all power going off and on again write, within these bounds.
const (
	minKept    = 100_000
	maxKept    = 2_000_000
	keptCycles = 4
)

const restartPause = time.Second // so that a node which cannot stay up is not started without end at full speed

// Config is a site to run. Fleet's Tokens and Logins come from AttachTokens, and its InsecureFiles and Log are those here.
type Config struct {
	Fleet         fleet.Config
	SiteFile      string // the whole path of the one file that the run directory is of, "" for any
	Listen        string // the operator API's address, IP:PORT of loopback or unix:/path, with Cert IP:PORT of any
	Cert, Key     string // the files of the operator API's certificate, "" for plain HTTP
	ClientCA      string // the file of the CA that signs the clients' certificates, "" where they need none
	TokenFile     string // the operator API's token, made where there is none, "" for one in the run directory
	ReadTokenFile string // the file of the tokens that may only read, "" for none
	AttachTokens  string // the file of the attached nodes' tokens and logins, "" for none

	InsecureFiles bool // these files, the key and the accounts are taken though others than their owner can read them

	LostAfter time.Duration // how long a node may give no answer before it is lost, 0 for DefaultLostAfter

	Restart bool   // a node that ends by itself is started again
	From    string // the file of a snapshot that the site is to become before it is ready, "" for none
	Keep    bool   // the run directory keeps what the site is, and the next run with this goes on from it, but for From
	Fresh   bool   // and this one does not
	Log     *slog.Logger

	GraphQL bool // the operator API answers questions in it

	Networks *fabrics.Config // those that run inside, nil for none
	Plant    *plant.Plan     // what works out the power and the heat of the site, nil for none
	Updraft  *beside.Place   // where an updraft runs that does so, nil for this process
	Version  string          // of the program, for whoever asks a network

	// Parts is those of the site that other programs run. Fleet then has the enclosures of none, and Whole all.
	Parts *fabrics.Parts
	Whole *site.Site
	Part  bool // the site is a part of another, which has to drive it

	Tyto string // the version of Fleet.Tyto, for the snapshots, "" where it is not known
}

// The times that Config.LostAfter may be. A node has a third of it for each of three requests, and one at rest holds a question
// for a fifth of it: less than the least leaves too little for a large machine to answer in, and more than the most holds a
// question longer than a node takes.
const (
	LeastLostAfter   = 2 * time.Second
	DefaultLostAfter = 5 * time.Second
	MostLostAfter    = 5 * nodeapi.MaxWait
)

// Ready is where a running site is reached.
type Ready struct {
	endpoint.Ready
	Inventory string `json:"inventory"`

	Nodes map[string]Node `json:"-"`
}

// Node is how an enclosure's node is reached. Of the BMC of one that is attached there is what the user told, if anything.
type Node struct {
	API nodeapi.Node
	BMC fleet.BMC
}

// NotUp is the code of a site that did not come up, though nothing is wrong with what it was given, that ended by itself, or that
// ended without its last state kept.
const NotUp exitcode.Code = 10

// ErrUnkept is a site that ended without what it was then in its run directory. That still has what was there before.
var ErrUnkept = errors.New("serve: the run directory does not have what the site was at its end")

// Run runs a site until ctx ends, which is no error, and then stops all that it started. It calls ready once every node was read,
// or did not answer. Its errors have the codes of a program.
func Run(ctx context.Context, cfg Config, ready func(Ready)) error {
	starts := false
	return coded(run(ctx, cfg, func() { starts = true }, ready), starts)
}

// coded gives the error of a run its code. starts says that every node was started.
func coded(err error, starts bool) error {
	_, not := errors.AsType[*fleet.StartError](err)
	no, is := errors.AsType[*snapshot.Error](err)
	switch {
	case is && no.OfFile(): // some of which only the nodes can tell
		return exitcode.Usage.Of(err)
	case errors.Is(err, secret.ErrOpen):
		return exitcode.Refused.Of(fmt.Errorf("%w, or give --insecure-files", err))
	case slices.ContainsFunc([]error{ErrOtherSite, snapshot.ErrKeptOther, snapshot.ErrKeptRoost, fleet.ErrOpenDir},
		func(e error) bool { return errors.Is(err, e) }):
		return exitcode.Refused.Of(err)
	case starts || not:
		return NotUp.Of(err)
	}
	return exitcode.Usage.Of(err)
}

// fromFile names the file of a snapshot that the site did not become.
func fromFile(path string, err error) error {
	if _, is := errors.AsType[*snapshot.Error](err); is {
		return fmt.Errorf("%s: %w", path, err)
	}
	return err
}

// run calls starts once every node that it starts is up.
func run(ctx context.Context, cfg Config, starts func(), ready func(Ready)) error {
	dir, err := fleet.Claim(ctx, cfg.Fleet.Clock, cfg.Fleet.Dir)
	if err != nil && ctx.Err() != nil {
		return nil
	} else if err != nil {
		return err
	}
	defer dir.Close() // the last of all, as the next run reads what this one writes until then
	if cfg.SiteFile != "" {
		if err := remember(cfg.Fleet.Dir, cfg.SiteFile); err != nil {
			return err
		}
	}
	at, err := endpoint.Open(endpoint.Config{Address: cfg.Listen,
		TokenFile:     cmp.Or(cfg.TokenFile, filepath.Join(cfg.Fleet.Dir, "token")), // no enclosure's file is without a suffix
		ReadTokenFile: cfg.ReadTokenFile, Cert: cfg.Cert, Key: cfg.Key, ClientCA: cfg.ClientCA, InsecureFiles: cfg.InsecureFiles,
		Log: cfg.Log})
	if err != nil {
		return err
	}
	defer at.Close()
	var attachedReaders *reread.Value[map[string]string]
	if cfg.AttachTokens != "" {
		cfg.Fleet.Tokens, _, cfg.Fleet.Logins, err = attachTokens(cfg.AttachTokens, cfg.InsecureFiles, cfg.Fleet.Site)
		if err != nil {
			return err
		}
		attachedReaders, err = reread.New(func() (map[string]string, error) {
			_, readers, _, err := attachTokens(cfg.AttachTokens, cfg.InsecureFiles, cfg.Fleet.Site)
			return readers, err
		}, stays(cfg.Log, "the attached nodes' tokens that may only read"))
		if err != nil {
			return err
		}
	}
	if cfg.Fleet.Accounts != "" {
		if _, err := (secret.Files{TakeOpen: cfg.InsecureFiles}).Read(cfg.Fleet.Accounts, maxSecret); err != nil {
			return err
		}
		cfg.Fleet.InsecureFiles = cfg.InsecureFiles
	}
	of, err := snapshot.OfSite(cfg.whole(), cfg.Fleet.Name, cfg.Fleet.Accounts)
	if err != nil {
		return err
	}
	var from *snapshot.Snapshot
	if cfg.From != "" {
		if from, err = snapshot.Read(cfg.From, of, cfg.whole()); err != nil {
			return fromFile(cfg.From, err)
		}
	}
	kept, err := keptIn(cfg.Fleet.Dir, of, cfg.Fresh)
	if err != nil {
		return err
	}
	var last *reconcile.Kept
	if kept.last != nil && cfg.Keep && !cfg.Fresh && from == nil {
		if last, err = kept.last.For(of, cfg.whole()); err != nil {
			return kept.refused(err)
		}
	}
	var unkept error
	cfg.Fleet.Log = cfg.Log
	err = dir.Run(ctx, cfg.Fleet, func(f *fleet.Fleet) error {
		starts()
		s := newSite(f, cfg, of)
		s.attachedReaders = attachedReaders
		if kept.last != nil {
			s.timing.Remember(kept.last.Found)
		}
		if last != nil {
			if err := s.resume(*last); err != nil {
				return err
			}
		}
		if err := kept.begin(last == nil); err != nil {
			return err
		}
		if err := s.inside(ctx, kept.networks); err != nil {
			return err
		}
		if err := s.heated(ctx, kept, last != nil); err != nil {
			return err
		}
		startKeeping := func() {
			if cfg.Keep {
				s.keeper.Keep(func(k reconcile.Kept) error {
					var plant json.RawMessage
					if s.plant != nil {
						plant = s.plant.Keep()
					}
					return s.tellUnkept(kept.save(k, plant))
				})
			}
		}
		became := func() {}
		if from != nil {
			became = s.snapshots.Becoming()
		}
		if from == nil { // else the file has the last run's until the site is the snapshot's
			startKeeping()
		}
		defer func() {
			s.giveBack(slices.Collect(maps.Keys(s.turns))...) // before the last save, which has whom that did not reach
			s.keeper.End()
			if s.unkept != nil {
				unkept = fmt.Errorf("%w: %w", ErrUnkept, s.unkept)
			}
		}()
		ctx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		defer wg.Wait()
		defer cancel()
		if cfg.Restart {
			retries := make(chan string) // as a request may outlive what waits for wg
			s.retry = func(name string) {
				select {
				case retries <- name:
				case <-ctx.Done():
				}
			}
			wg.Go(func() {
				for {
					select {
					case name := <-retries:
						ctx := s.trying(ctx, name)
						wg.Go(func() { s.again(ctx, name) })
					case <-ctx.Done():
						return
					}
				}
			})
		}
		wg.Go(func() { s.keeper.Run(ctx) })
		wg.Go(func() { s.watch(ctx) })
		if s.parts != nil {
			wg.Go(func() { s.parts.Run(ctx, s.keeper) })
		}
		if s.networks != nil {
			wg.Go(func() { s.networks.Run(ctx) })
		}
		if cfg.AttachTokens != "" {
			wg.Go(func() { s.refusals(ctx) })
		}

		served := make(chan error, 1)
		wg.Go(func() {
			served <- at.Serve(ctx, api.New(ctx, api.Config{Name: cfg.Fleet.Name, ForReader: s.forReader,
				Keeper: s.keeper, Timing: s.timing, Log: s.log, Site: s.snapshots,
				Plan: cfg.whole(), Records: s.records, Part: s.part, Parts: s.parts, Cut: s.cfg.cutInto(),
				BMCClocks: s.clocks, Start: s.asked, Clock: cfg.Fleet.Clock,
				Errors:   slog.NewLogLogger(cfg.Log.Handler(), slog.LevelError).Writer(),
				Networks: s.shown, StartNetwork: s.startNetwork, Period: s.period, Plant: s.plant,
				GraphQL: cfg.GraphQL}, at.Tokens()))
		})
		all, err := s.dial(slices.Collect(maps.Keys(s.turns))...)
		if err != nil {
			return err
		}
		if s.part != nil {
			s.met(ctx)
		}
		// The site runs on without one that it did not read.
		if err := s.keeper.Join(ctx, all...); errors.Is(err, nodeapi.ErrTooOld) {
			return err
		}
		if s.part != nil {
			s.part.Up()
		}
		if s.parts != nil {
			s.met(ctx)
		}
		if from != nil {
			s.await(ctx)
			if err := s.snapshots.Restore(ctx, from); err != nil {
				return fromFile(cfg.From, err)
			}
			startKeeping()
			became()
		}
		if s.networks != nil {
			s.networks.Start()
		}
		if s.plant != nil {
			wg.Go(func() { s.plant.Run(ctx) }) // now that the nodes were read, or it would take the hall to be empty
		}
		seen := s.log.Last()
		wg.Go(func() { s.tell(ctx, seen) })
		if ctx.Err() == nil {
			read := s.keeper.State().Enclosures
			for _, name := range slices.Sorted(maps.Keys(read)) {
				if state := read[name].State; state != reconcile.Joined {
					s.warn("a node was not read", name, "state", state, "error", s.keeper.Failure(name))
				}
				for _, what := range read[name].Failed {
					s.warn(wentWrong, name, "what", what)
				}
			}
			nodes := map[string]Node{}
			for _, r := range s.records() {
				var n Node
				if part := s.partOf(r.Name); part != "" {
					n.API = s.parts.Node(part, r.Name)
				} else if n.API, err = s.client(r.Name); err != nil {
					return err
				}
				if len(r.BMCs) > 0 {
					n.BMC = r.BMCs[0]
				}
				nodes[r.Name] = n
			}
			ready(Ready{Ready: at.Ready(), Inventory: f.Inventory(), Nodes: nodes})
		}
		return <-served
	})
	if ctx.Err() != nil {
		err = nil
	}
	return cmp.Or(err, unkept)
}

// await waits for what runs the networks and the plant, which may have been started together with the site. Where it does not
// come the restore says so.
func (s *running) await(ctx context.Context) {
	var both sync.WaitGroup
	defer both.Wait()
	if s.networks != nil {
		both.Go(func() { s.networks.Await(ctx) })
	}
	if s.plant != nil {
		both.Go(func() { s.plant.Await(ctx) })
	}
}

// stays tells that what a file has is no longer what goes by it.
func stays(log *slog.Logger, what string) func(error) {
	return func(err error) { log.Error(what+" stay as they were", "error", err) }
}

type running struct {
	fleet     *fleet.Fleet
	cfg       Config
	log       *events.Log
	timing    *timing.Timing
	keeper    *reconcile.Keeper
	snapshots *snapshot.Site
	networks  *fabrics.Networks      // nil for none
	plant     *plant.Plant           // nil for none
	parts     *parts.Parts           // nil for a site that is not cut
	part      *parts.Part            // nil for a site that is no part
	turns     map[string]*sync.Mutex // one end or restart of an enclosure's node at a time

	attachedReaders *reread.Value[map[string]string] // the tokens of the attached nodes that may only read, by enclosure

	mu    sync.Mutex
	tries map[string]context.CancelFunc // by enclosure, ends the last of its again

	retry func(enclosure string) // begins again, for a node that parliament itself ended. It is nil without Config.Restart

	unkept error // of the last time that what the site is was kept, which the keeper does one at a time
}

// logSize is how many events the log of a site keeps.
func logSize(s *site.Site) int {
	// A feed and a bus are a fact each, an enclosure's AC and a link are one too and are keys of their nodes besides.
	things := len(s.Feeds) + len(s.Buses) + 3*len(s.Links)
	for name, e := range s.Enclosures {
		k := s.Kinds[e.Kind]
		things += 2 + len(k.Keys()) + len(e.By)
		if k.Share != "" {
			things++
		}
		if e.Part != "" {
			things += 2 // its serial number, at its own node and at that of what it sits in
		}
		if s.TellsPerst(name) {
			things += 2 // a fact and a key
		}
	}
	// Each goes off and on, and the third is for what is late or changes once more on the way.
	return min(max(minKept, keptCycles*3*things), maxKept)
}

func newSite(f *fleet.Fleet, cfg Config, of snapshot.Of) *running {
	site, base := cfg.whole(), cfg.Fleet.Clock
	site.Name = cfg.Fleet.Name // for the Digest, by which a part and its site know each other
	s := &running{fleet: f, cfg: cfg, log: events.New(logSize(site)), turns: map[string]*sync.Mutex{},
		tries: map[string]context.CancelFunc{}}
	s.timing = timing.New(base, site.Start, site.Scale, func(e events.Event) { s.log.Append(e) })
	s.keeper = reconcile.New(site, facts.New(site), s.timing, s.log, base, reconcile.Pace{Limit: cfg.LostAfter})
	s.snapshots = snapshot.New(snapshot.Config{Of: of, Plan: site, Keeper: s.keeper, Timing: s.timing, Log: s.log, Clock: base,
		End: s.end, Tyto: cfg.Tyto})
	s.cut()
	for name := range cfg.Fleet.Site.Enclosures {
		s.turns[name] = new(sync.Mutex)
	}
	return s
}

// inside opens the networks that run inside, over the cables as they are, with their files in dir.
func (s *running) inside(ctx context.Context, dir string) error {
	if s.cfg.Networks == nil {
		return nil
	}
	var err error
	s.networks, err = fabrics.Open(ctx, s.cfg.Networks, fabrics.Site{Cables: s.keeper.Cables, BMC: s.bmc, Time: s.timing,
		Base: s.cfg.Fleet.Clock, Log: s.log, Logger: s.cfg.Log, Dir: dir, Name: "parliament", Version: s.cfg.Version})
	if err != nil {
		return err
	}
	s.keeper.Inside(s.networks)
	s.snapshots.Networks = s.networks
	return nil
}

// heated has the plant go on from what was kept where the site does, and else begin at rest.
func (s *running) heated(ctx context.Context, k *kept, goesOn bool) (err error) {
	if s.cfg.Plant == nil {
		return nil
	}
	c := plant.Config{Plan: s.cfg.Plant, Keeper: s.keeper, Time: s.timing, Log: s.log, Logger: s.cfg.Log,
		Beside: s.cfg.Updraft, Base: s.cfg.Fleet.Clock, Restoring: s.snapshots.Restoring}
	if goesOn {
		if c.Kept = k.last.Plant; c.Kept == nil {
			s.cfg.Log.Info("the plant begins at rest, as the last run kept nothing of one")
		}
	}
	if s.plant, err = plant.New(ctx, c); errors.Is(err, plant.ErrKept) {
		return k.refused(snapshot.ErrKeptVersion)
	} else if err != nil {
		return err
	}
	s.snapshots.Plant = s.plant
	return nil
}

// shown is the networks that run inside, for the API.
func (s *running) shown() map[string]fabrics.Status {
	if s.networks == nil {
		return map[string]fabrics.Status{}
	}
	return s.networks.Status()
}

func (s *running) startNetwork(ctx context.Context, name string) error {
	if s.networks == nil {
		return reconcile.ErrUnknown
	}
	return s.networks.Restart(ctx, name)
}

func (s *running) period(ctx context.Context, name string) (fabrics.Period, error) {
	if s.networks == nil {
		return fabrics.Period{}, reconcile.ErrUnknown
	}
	return s.networks.Period(ctx, name)
}

// bmc is where an enclosure's BMC is, as the inventory has it.
func (s *running) bmc(enclosure string) (fabrics.BMC, bool) {
	for _, r := range s.records() {
		if r.Name == enclosure && len(r.BMCs) > 0 {
			return fabrics.BMC{Redfish: r.BMCs[0].Redfish, User: r.BMCs[0].User, Password: r.BMCs[0].Password}, true
		}
	}
	return fabrics.BMC{}, false
}

// resume has the site go on from what the last run kept, and says what of that is not as it was.
func (s *running) resume(k reconcile.Kept) error {
	if err := s.keeper.Resume(k); err != nil {
		return err
	}
	doubts, _ := s.log.Doubts()
	s.cfg.Log.Info("the site goes on from what the run directory kept", "why", doubts)
	for _, w := range k.Waiting {
		if e, is := w.Entry(); is { // its body may have a password, and is in the event alone
			s.cfg.Log.Warn("an act that waited will not be done", "id", e.ID, "act", e.Act, "due", e.Due)
		}
	}
	return nil
}

// tellUnkept tells of an err of keeping what the site is, once while it stays the same.
func (s *running) tellUnkept(err error) error {
	if err != nil && (s.unkept == nil || err.Error() != s.unkept.Error()) {
		s.cfg.Log.Error("what the site is was not kept, and is tried for until it is", "error", err)
	}
	s.unkept = err
	return err
}

// dial is the nodes of enclosures as they run now. An error is an address that no node can have.
func (s *running) dial(names ...string) ([]reconcile.Newcomer, error) {
	var all []reconcile.Newcomer
	for _, name := range names {
		c, err := s.client(name)
		if err != nil {
			return nil, err
		}
		all = append(all, reconcile.Newcomer{Enclosure: name, API: c, Incarnation: s.fleet.Node(name).Incarnation})
	}
	return all, nil
}

// client speaks to the node of an enclosure, by the token that the fleet has for it at each request.
func (s *running) client(name string) (*nodeapi.Client, error) {
	c, err := nodeapi.Dial(s.fleet.Node(name).Operator, func() string { return s.fleet.Node(name).Token })
	if err != nil {
		return nil, err
	}
	c.Reader = func(ctx context.Context) string {
		if s.cfg.Fleet.Site.Enclosures[name].Attach != "" {
			return s.readersIn(ctx)[name]
		}
		return s.fleet.Node(name).ReadToken
	}
	return c, nil
}

// readersKey marks, in the context of a request, what gives the tokens of attachedReaders as they are for all of it.
type readersKey struct{}

// forReader has a request read the file of the attached nodes' tokens once, however many nodes it is of, and only if it needs one
// of them.
func (s *running) forReader(ctx context.Context) context.Context {
	return context.WithValue(ctx, readersKey{}, sync.OnceValue(s.attachedReaders.Now))
}

func (s *running) readersIn(ctx context.Context) map[string]string {
	if once, is := ctx.Value(readersKey{}).(func() map[string]string); is {
		return once()
	}
	return s.attachedReaders.Now()
}

// clocks asks the node of an enclosure for its controllers' clocks, for a reader by the token for that.
func (s *running) clocks(ctx context.Context, name string, reader bool) ([]nodeapi.ControllerClock, error) {
	c, err := s.client(name)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if reader {
		return c.ControllerClocksAsReader(ctx)
	}
	return c.ControllerClocks(ctx)
}

// watch sees to each node that ends by itself, until ctx ends.
func (s *running) watch(ctx context.Context) {
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		select {
		case e := <-s.fleet.Exits():
			ctx := s.trying(ctx, e.Enclosure)
			wg.Go(func() {
				s.exited(e)
				if s.cfg.Restart {
					s.again(ctx, e.Enclosure)
				}
			})
		case <-ctx.Done():
			return
		}
	}
}

const wentWrong = "something went wrong in a node"

// warn tells of a node, and where to look on: the address of one that is attached, and the log of any other.
func (s *running) warn(text, enclosure string, more ...any) {
	where := []any{"log", fleet.LogFile(s.cfg.Fleet.Dir, enclosure)}
	if part := s.partOf(enclosure); part != "" {
		where = []any{"part", part}
	} else if to := s.cfg.Fleet.Site.Enclosures[enclosure].Attach; to != "" {
		where = []any{"address", to}
	}
	s.cfg.Log.Warn(text, slices.Concat([]any{"enclosure", enclosure}, more, where)...)
}

// tell warns of what comes to nodes after event number seq, until ctx ends.
func (s *running) tell(ctx context.Context, seq uint64) {
	for ctx.Err() == nil {
		is := s.log.Follow(ctx, seq, 1000)
		for _, e := range is.Events {
			switch {
			case e.Kind == events.Lost && e.Value == "": // whoever sees to the others tells of them
				s.warn("a node does not answer", e.Enclosure, "error", s.keeper.Failure(e.Enclosure))
			case e.Kind == events.NodeFailed:
				s.warn(wentWrong, e.Enclosure, "what", e.Key)
			case e.Kind == events.PartUnknown:
				s.cfg.Log.Warn("a part of the site does not answer", "part", e.Key, "why", e.Value, "error", e.Error)
			case e.Kind == events.PartBack:
				s.cfg.Log.Info("a part of the site answers again", "part", e.Key)
			case e.Kind == events.Contested:
				s.warn("a node is changed back again and again, as where another parliament has it too", e.Enclosure,
					"key", e.Key)
			}
		}
		seq = is.Next
	}
}

func (s *running) exited(e fleet.Exit) {
	s.cfg.Log.Warn("a node ended", "enclosure", e.Enclosure, "incarnation", e.Incarnation, "code", e.Code)
	turn := s.turns[e.Enclosure]
	turn.Lock()
	defer turn.Unlock()
	now := s.timing.Now()
	// A restart that was quicker than this has another node there, which joins in place of the one that ended.
	if s.fleet.Node(e.Enclosure).Incarnation == e.Incarnation {
		s.keeper.Leave(e.Enclosure)
	}
	s.log.Append(events.Event{At: now, Kind: events.Lost, Enclosure: e.Enclosure,
		Source: events.Source{Incarnation: e.Incarnation}, Value: reconcile.Exited})
}

// trying is a context for again, which ends too where a restore leaves the enclosure without a node.
func (s *running) trying(ctx context.Context, name string) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if last := s.tries[name]; last != nil {
		last()
	}
	s.tries[name] = cancel
	return ctx
}

// again starts a node that ended until it is up, a pause before each try. Somebody else may have started it meanwhile.
func (s *running) again(ctx context.Context, name string) {
	for told := ""; ; {
		pause := s.cfg.Fleet.Clock.NewTimer(restartPause)
		select {
		case <-pause.C():
		case <-ctx.Done():
			pause.Stop()
			return
		}
		err := s.restart(ctx, name, false)
		if err == nil || ctx.Err() != nil || errors.Is(err, fleet.ErrNotExited) {
			return
		}
		if err.Error() != told {
			told = err.Error()
			s.cfg.Log.Error("a node was not started again, and is tried for until it is", "enclosure", name, "error", err)
		}
	}
}

// restart gives an enclosure whose node ended or hangs another run of it. asked is that an operator did.
func (s *running) restart(ctx context.Context, name string, asked bool) error {
	_, read, err := s.start(ctx, name, asked)
	if err != nil {
		return err
	}
	_ = read(ctx) // the site runs on without one that it did not read
	return nil
}

// asked is restart for the API, whose answer has a word alone. There is nothing to do for a node that runs and answers.
func (s *running) asked(ctx context.Context, name string) error {
	if part := s.partOf(name); part != "" {
		return s.parts.Start(ctx, part, name)
	}
	err := s.restart(ctx, name, true)
	if errors.Is(err, fleet.ErrNotExited) && s.keeper.Await(ctx, name) == nil {
		return nil
	}
	if err != nil && ctx.Err() == nil && !errors.Is(err, fleet.ErrNotExited) {
		s.cfg.Log.Error("a node did not start", "enclosure", name, "error", err)
	}
	return err
}

// end is a snapshot.Config's End. A start that is under way is over before that, and its node has joined, so it is ended too.
func (s *running) end(names []string, restore func() bool) {
	names = slices.DeleteFunc(names, func(name string) bool { return s.partOf(name) != "" }) // that sees to them
	for _, name := range names {
		s.turns[name].Lock()
		defer s.turns[name].Unlock()
	}
	if !restore() {
		return
	}
	s.mu.Lock()
	for _, name := range names {
		if last := s.tries[name]; last != nil {
			last()
		}
	}
	s.mu.Unlock()
	for _, name := range names {
		s.fleet.Stop(name)
	}
	s.giveBack(names...)
}

// giveBack has the nodes of enclosures that are attached go on as they did before they joined. It takes no context, as they are
// to where the site's has ended.
func (s *running) giveBack(names ...string) {
	var wg sync.WaitGroup
	for _, name := range names {
		if s.cfg.Fleet.Site.Enclosures[name].Attach == "" {
			continue
		}
		wg.Go(func() {
			if err := s.timing.GiveBack(context.Background(), name); err != nil {
				s.cfg.Log.Warn("an attached node was not given back its scale", "enclosure", name, "error", err)
			}
		})
	}
	wg.Wait()
}

// start gives the run that it started, which joins, and what waits until the keeper read it. A node that is lost is ended before
// that, as it may hang for good.
func (s *running) start(ctx context.Context, name string, asked bool) (run int, read func(context.Context) error, err error) {
	turn := s.turns[name]
	turn.Lock()
	defer turn.Unlock()
	if ctx.Err() != nil {
		return 0, nil, ctx.Err()
	}
	was := s.fleet.Node(name).Incarnation
	_, not := s.keeper.Nodes()
	lost := not[name] == reconcile.Lost
	if lost {
		s.fleet.Stop(name)
	}
	if err := s.fleet.Restart(ctx, name); err != nil {
		if s.fleet.Node(name).Incarnation != was || lost && !errors.Is(err, fleet.ErrNotExited) {
			s.keeper.Leave(name) // or it would wait on for a run that is over
			if lost && s.retry != nil {
				s.retry(name)
			}
		}
		return 0, nil, err
	}
	n, err := s.dial(name)
	if err != nil {
		return 0, nil, err
	}
	n[0].Asked = asked
	read, err = s.keeper.Add(n...)
	return n[0].Incarnation, read, err
}
