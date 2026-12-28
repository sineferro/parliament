// SPDX-License-Identifier: BSD-3-Clause

// Package fabrics runs networks of flightpath inside, over the cables and the power that a site has: Ethernet, InfiniBand and
// NVLink. One that fails is told of, and ends neither the site nor another.
package fabrics

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
	"github.com/sineferro/flightpath/nmxc/gpuid"
	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/timeout"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
)

// The kinds of a network.
const (
	Ethernet   = "ethernet"
	Infiniband = "infiniband"
	NVLink     = "nvlink"
)

// The phases of a network.
const (
	Down     = string(network.Down)
	Starting = string(network.Starting)
	Up       = string(network.Up)
	Failed   = string(network.Failed)
)

// Faults is every kind of a fault, Reasons every word for why a network failed, and Verdicts every one on a Period.
var (
	Faults   = texts(fabric.Kinds)
	Reasons  = texts(network.Reasons)
	Verdicts = texts(fabric.Verdicts)
)

// Why a network is not started again.
var (
	ErrNotEnded   = errors.New("fabrics: what the network ran has not ended yet")
	ErrNotStarted = errors.New("fabrics: the network failed again")
)

func texts[T ~string](all []T) (words []string) {
	for _, word := range all {
		words = append(words, string(word))
	}
	return words
}

// All of these are of the base clock.
const (
	closing  = 30 * time.Second // what a network has to end
	refailIn = 5 * time.Second  // how long a restore waits for the faults of a network that is up, and what a round of them has
	holding  = time.Second      // what a change of a network that is being written has to end before a snapshot
	again    = 100 * time.Millisecond
	giveUp   = time.Minute // after that a fault of a snapshot is not tried for any more
)

// Time is the site's.
type Time interface {
	Now() time.Time
	Until(ctx context.Context, at time.Time) error
}

// BMC is where the ids of an enclosure's GPUs are read, by Redfish.
type BMC struct{ Redfish, User, Password string }

// Site is what the networks are given.
type Site struct {
	// Cables is the site's, and a channel that is closed once they may be others.
	Cables func() (reconcile.Cables, <-chan struct{})
	BMC    func(enclosure string) (BMC, bool)
	Time   Time
	Base   clock.Clock // the wall's, of this package's own limits
	Log    *events.Log
	Logger *slog.Logger
	Dir    string // of these networks alone, with a directory for each
	// Name and Version are the program's, for whoever asks a network.
	Name, Version string
}

// Status is a network as it is now.
type Status struct {
	Kind     string            `json:"kind" doc:"What it is."`
	Phase    string            `json:"phase" doc:"Where it is in its life."`
	Reason   string            `json:"reason,omitempty" doc:"Why it failed, in one that is 'failed': a fixed word."`
	Error    string            `json:"error,omitempty" doc:"The same for people. It is no fixed text. Left out for a token that may only read."` //nolint:lll // a tag is one line
	Failures int               `json:"failures" doc:"How often it failed in this run. One more for the same reason is no event."`
	Trouble  string            `json:"trouble,omitempty" doc:"What went wrong by itself and is tried again, for people. Left out for a token that may only read."` //nolint:lll // a tag is one line
	Faults   []reconcile.Fault `json:"faults" doc:"The faults that somebody made and that are there."`

	NMXC        string            `json:"nmxc,omitempty" doc:"The address of NMX-C, host:port."`
	UFM         string            `json:"ufm,omitempty" doc:"The address of UFM's API, host:port."`
	Listen      string            `json:"listen,omitempty" doc:"The UDP address for hosts' ports on other computers."`
	Neighbours  string            `json:"neighbours,omitempty" doc:"The file of what each switch hears by LLDP."`
	Environment map[string]string `json:"environment,omitempty" doc:"What a diagnostic program needs, as iblinkinfo."`
	GUIDs       map[string]string `json:"guids,omitempty" doc:"The GUID of each port of a card that sends data."`
}

// Networks is those of a site. It is safe for concurrent use.
type Networks struct {
	site Site
	all  map[string]*inside

	feeding sync.Mutex         // of the boards
	stop    context.CancelFunc // of the clocks

	mu sync.Mutex // what each was told as, with the log, and what it owes
}

type inside struct {
	name, kind string
	*network.Network
	more   func(*Status)
	period func(context.Context) (fabric.Period, error) // nil where cables can have no limit

	of configured
	// Networks.feeding is held.
	board *fabric.Board // the cables of this network alone
	shown fabric.State

	telling sync.Mutex // of news alone
	news    []heard    // those that the log was not told of, in order

	acting chan struct{} // held by an act and by who tells of what changed, so that this is told of as the act's
	stir   chan struct{}

	// Networks.mu is held.
	told network.Status
	debt *debt // nil for none
}

// heard is what a network was from an instant on.
type heard struct {
	network.Status
	at time.Time
}

// act waits until nobody else acts on the network, or until ctx ends. After it comes acted.
func (i *inside) act(ctx context.Context) error {
	select {
	case i.acting <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (i *inside) acted() { <-i.acting }

// Open has networks that Start runs. The error is of one that can never run as it is configured, or of an address or a directory
// that another program has.
func Open(ctx context.Context, c *Config, s Site) (*Networks, error) {
	n := &Networks{site: s, all: map[string]*inside{}}
	cables, _ := s.Cables()
	clocks, stop := context.WithCancel(context.WithoutCancel(ctx))
	n.stop = stop
	for _, name := range sortedKeys(c.networks) {
		i := &inside{name: name, acting: make(chan struct{}, 1), stir: make(chan struct{}, 1),
			told: network.Status{Phase: network.Down}, more: func(*Status) {}, of: c.networks[name]}
		i.shown = i.of.stateOf(cables)
		i.board = fabric.NewBoard(i.shown)
		given := network.Site{Source: i.board, Log: s.Logger.With("network", name), Clock: siteClock{clocks, s.Time},
			RestartAfter: c.restart, Told: func(is network.Status) { i.hear(is, s.Time.Now()) }}
		if err := n.open(ctx, i, given); err != nil {
			return nil, errors.Join(errors.New("the network "+name+" cannot run"), err, n.close())
		}
		n.all[name] = i
	}
	return n, nil
}

func (n *Networks) open(ctx context.Context, i *inside, s network.Site) error {
	c := i.of
	dir := filepath.Join(n.site.Dir, i.name)
	switch {
	case c.ethernet != nil:
		of := *c.ethernet
		of.Dir = dir
		e, err := ether.New(s, of)
		if err != nil {
			return err
		}
		i.kind, i.Network = Ethernet, e.Network
		i.more = func(st *Status) { st.Neighbours, st.Listen = e.Neighbours(), e.Listen() }
	case c.infiniband != nil:
		of := *c.infiniband
		of.Dir = dir
		e, err := ib.Open(ctx, s, of)
		if err != nil {
			return err
		}
		i.kind, i.Network, i.period = Infiniband, e.Network, e.Period
		guids := e.GUIDs()
		i.more = func(st *Status) { st.UFM, st.Environment, st.GUIDs = e.UFM(), e.Environment(), guids }
	default:
		of := *c.nvlink
		of.Dir, of.Name, of.Version, of.BMC = dir, n.site.Name, n.site.Version, n.bmc
		e, err := nvlink.Open(ctx, s, of)
		if err != nil {
			return err
		}
		i.kind, i.Network = NVLink, e.Network
		i.more = func(st *Status) { st.NMXC = e.NMXC() }
	}
	return nil
}

// bmc is where NVLink has the ids of GPUs from: they are read from the BMC's Redfish. The site says nothing of them itself.
func (n *Networks) bmc(enclosure string) (gpuid.BMC, error) {
	b, known := n.site.BMC(enclosure)
	if !known {
		return gpuid.BMC{}, gpuid.ErrNoBMC
	}
	return gpuid.BMC(b), nil
}

// Run has the networks see the site as it is, and tells of them, until ctx ends. Then it closes them. It is called once.
func (n *Networks) Run(ctx context.Context) {
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			_, changed := n.site.Cables()
			n.feed()
			select {
			case <-changed:
			case <-ctx.Done():
				return
			}
		}
	})
	for _, i := range n.all {
		wg.Go(func() { n.follow(ctx, i) })
	}
	wg.Wait()
	if err := n.close(); err != nil {
		n.site.Logger.Error("a network did not end in time", "error", err)
	}
}

// Start has them run.
func (n *Networks) Start() {
	for _, i := range n.all {
		if err := i.Start(); err != nil { // it was closed, as the site has ended
			return
		}
	}
}

func (n *Networks) close() error {
	defer n.stop()
	ctx, cancel := timeout.With(context.Background(), n.site.Base, closing)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, len(n.all))
	for at, i := range slices.Collect(maps.Values(n.all)) {
		wg.Go(func() { errs[at] = i.Close(ctx) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// feed shows the networks the cables and the power of now.
func (n *Networks) feed() {
	n.feeding.Lock()
	defer n.feeding.Unlock()
	cables, _ := n.site.Cables()
	for _, i := range n.all {
		if state := i.of.stateOf(cables); !sameState(state, i.shown) {
			i.shown = state
			i.board.Set(state)
		}
	}
}

// follow tells of a network, starting with what it is, and has it pay what it owes.
func (n *Networks) follow(ctx context.Context, i *inside) {
	for {
		_, changed := i.Status()
		if i.act(ctx) != nil {
			return
		}
		n.look(i, 0)
		owes := n.pay(ctx, i)
		n.look(i, 0)
		i.acted()
		var retry <-chan time.Time
		stop := func() bool { return false }
		if owes {
			t := n.site.Base.NewTimer(again)
			retry, stop = t.C(), t.Stop
		}
		select {
		case <-changed:
		case <-retry:
		case <-i.stir:
		case <-ctx.Done():
			stop()
			return
		}
		stop()
	}
}

// hear is a network.Site's Told. The network waits for it, so look tells the log later.
func (i *inside) hear(s network.Status, at time.Time) {
	i.telling.Lock()
	defer i.telling.Unlock()
	i.news = append(i.news, heard{s, at})
}

// look tells the log of what changed in a network since it was last told of, by the act of that number. It requires i.act.
func (n *Networks) look(i *inside, act int) {
	i.telling.Lock()
	news := i.news
	i.news = nil
	i.telling.Unlock()
	for _, is := range news {
		n.tell(i, is, act)
	}
}

// tell tells the log of what is new in a status of a network.
func (n *Networks) tell(i *inside, news heard, act int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	was := i.told
	is, failed := news.After(was)
	i.told = is
	var evs []events.Event
	add := func(e events.Event) {
		e.At = news.at
		evs = append(evs, e)
	}
	fault := func(f fabric.Fault, value string) {
		add(events.Event{Kind: events.NetworkFault, Key: faultOf(f).Key(i.name), Value: value, ActID: act})
	}
	for _, f := range was.Faults {
		if !slices.Contains(is.Faults, f) {
			fault(f, "off")
		}
	}
	if failed {
		add(events.Event{Kind: events.NetworkFailed, Key: i.name, Value: string(is.Reason), Error: text(is.Err)})
	}
	if is.Phase != network.Failed && (failed || is.Phase != was.Phase) {
		add(events.Event{Kind: events.Network, Key: i.name, Value: string(is.Phase)})
	}
	if trouble := text(is.Trouble); trouble != text(was.Trouble) {
		value := "on"
		if trouble == "" {
			value = "off"
		}
		add(events.Event{Kind: events.NetworkTrouble, Key: i.name, Value: value, Error: trouble})
	}
	for _, f := range is.Faults {
		if !slices.Contains(was.Faults, f) {
			fault(f, "on")
		}
	}
	if evs != nil {
		n.site.Log.Append(evs...)
	}
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func faultOf(f fabric.Fault) reconcile.Fault { return reconcile.Fault{Kind: string(f.Kind), Of: f.Of} }

// Status is every network as the log was last told of it, by name.
func (n *Networks) Status() map[string]Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	all := map[string]Status{}
	for name, i := range n.all {
		s := Status{Kind: i.kind, Phase: string(i.told.Phase), Failures: i.told.Failures, Trouble: text(i.told.Trouble),
			Faults: []reconcile.Fault{}}
		if i.told.Phase == network.Failed {
			s.Reason, s.Error = string(i.told.Reason), text(i.told.Err)
		}
		for _, f := range i.told.Faults {
			s.Faults = append(s.Faults, faultOf(f))
		}
		i.more(&s)
		all[name] = s
	}
	return all
}

// Restart has a network that failed run again, and is over once it is up.
func (n *Networks) Restart(ctx context.Context, name string) error {
	i := n.all[name]
	if i == nil {
		return reconcile.ErrUnknown
	}
	err := i.StartAndWait(ctx)
	if i.act(ctx) == nil { // else follow tells of it
		n.look(i, 0)
		i.acted()
	}
	switch err {
	case network.ErrEnding:
		return ErrNotEnded
	case network.ErrFailed:
		return ErrNotStarted
	}
	return err
}

// Knows is a reconcile.Networks'.
func (n *Networks) Knows(a reconcile.FaultAct) error {
	if n.all[a.Network] == nil {
		return reconcile.ErrUnknown
	}
	if !slices.Contains(Faults, a.Kind) {
		return reconcile.ErrFault
	}
	return nil
}

// LeavesMoved is a reconcile.Networks'. A fabric of InfiniBand or NVLink has the cables that it began with.
func (n *Networks) LeavesMoved(l site.Link) bool {
	for _, i := range n.all {
		if i.kind != Ethernet && i.of.has(end(l.A)) && i.of.has(end(l.B)) {
			return true
		}
	}
	return false
}

// refusals is the word for each error of a network that did not do an act.
var refusals = map[error]string{
	network.ErrDown: reconcile.NetworkDown, network.ErrClosed: reconcile.NetworkDown, network.ErrEnding: reconcile.NetworkDown,
	fabric.ErrKind: reconcile.NoFault, fabric.ErrNoManager: reconcile.NoManager, fabric.ErrNoPartition: reconcile.NoPartition,
	fabric.ErrNoSwitch: reconcile.NoSwitch, fabric.ErrNoAPI: reconcile.NoAPI,
}

func refused(err error) error {
	for of, word := range refusals {
		if errors.Is(err, of) {
			return &reconcile.FaultError{Reason: word}
		}
	}
	return err
}

// Do is a reconcile.Networks'.
func (n *Networks) Do(ctx context.Context, a reconcile.FaultAct, id int) error {
	i := n.all[a.Network]
	if i == nil {
		return reconcile.ErrUnknown
	}
	f := fabric.Fault{Kind: fabric.Kind(a.Kind), Of: a.Of}
	if err := i.act(ctx); err != nil {
		return err
	}
	defer i.acted()
	n.look(i, 0)
	defer n.look(i, id)
	if a.On {
		return refused(i.Fail(ctx, f))
	}
	owed := n.forgive(i, f)
	if err := i.Mend(ctx, f); err != nil && !owed {
		return refused(err)
	}
	return nil
}
