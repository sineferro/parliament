// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/network/ib"
	"github.com/sineferro/flightpath/network/nvlink"
	"github.com/sineferro/flightpath/nmxc/gpuid"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
)

// embedded is the simulator in this process: the networks of flightpath's library over cables that it holds, and by the site's
// own clock. No message between it and the site is ever lost, so the numbers of these are not looked at.
type embedded struct {
	site   Site
	cables *fabric.Cables
	spares []fabric.Link
	all    map[string]*inside
	log    *eventlog.Log[fabricapi.Event]
	stop   context.CancelFunc // of the clocks, and of who pays what is owed
	paying sync.WaitGroup

	holds *driven.Holds

	mu   sync.Mutex // what each was told as, with the log, and what it owes. Nobody asks a network for anything under it
	bmcs map[string]BMC
}

type inside struct {
	name, kind string
	*network.Network
	more   func(*fabricapi.At)
	period func(context.Context) (fabric.Period, error) // nil where cables can have no limit

	acting beside.Turn   // held by an act, so that what a restore owes is not made after it was mended
	stir   chan struct{} // has one where the network owes something else

	// embedded.mu is held.
	told network.Status
	debt *debt // nil for none
}

// keptEvents is more than happens between two looks at the changes.
const keptEvents = 10_000

// embed opens the networks of this process.
func embed(ctx context.Context, c *Config, s Site) (*embedded, error) {
	clocks, stop := context.WithCancel(context.WithoutCancel(ctx))
	e := &embedded{site: s, all: map[string]*inside{}, stop: stop,
		log: eventlog.New(keptEvents, func(e *fabricapi.Event, seq uint64) { e.Seq = seq })}
	e.holds = driven.NewHolds(e.log.Run(), s.Base, s.Time, holdLasts)
	cables, _ := s.Cables()
	var links []fabric.Link
	for _, l := range cables.Links {
		is := fabric.Link{A: endOf(l.A), B: endOf(l.B), Up: true}
		if slices.ContainsFunc(slices.Collect(maps.Values(c.networks)),
			func(of configured) bool { return of.joins(is.A, is.B) }) {
			links = append(links, is)
		}
	}
	e.spares = sparesOf(cables, c.networks)
	links = append(links, e.spares...)
	var err error
	if e.cables, err = fabric.NewCables(links); err != nil {
		stop()
		return nil, err
	}
	for _, name := range sortedKeys(c.networks) {
		of := c.networks[name]
		i := &inside{name: name, kind: of.kind, acting: beside.NewTurn(), stir: make(chan struct{}, 1),
			told: network.Status{Phase: network.Down}, more: func(*fabricapi.At) {}}
		source := e.cables.Part(fabric.Portion{Cable: func(l fabric.Link) bool { return of.joins(l.A, l.B) }, Port: of.has,
			Follows: of.kind == Ethernet})
		given := network.Site{Source: source, Log: s.Logger.With("network", name), Clock: siteClock{clocks, s.Time},
			Told: func(is network.Status) { e.hear(i, is) }}
		if err := e.open(ctx, i, of, given); err != nil {
			return nil, errors.Join(errors.New("the network "+name+" cannot run"), err, e.close())
		}
		e.all[name] = i
	}
	for _, i := range e.all {
		e.paying.Go(func() { e.follow(clocks, i) })
	}
	return e, nil
}

// sparesOf has a cable that is out for each enclosure with a port of a network and no cable of its own, so that a plug can be
// moved there: fabric.Cables knows those enclosures alone that its cables are at. Its ports have no names, so no network has it.
func sparesOf(c reconcile.Cables, networks map[string]configured) (all []fabric.Link) {
	cabled := map[string]bool{}
	for _, l := range c.Links {
		a, b := endOf(l.A), endOf(l.B)
		if slices.ContainsFunc(slices.Collect(maps.Values(networks)), func(of configured) bool { return of.joins(a, b) }) {
			cabled[a.Enclosure], cabled[b.Enclosure] = true, true
		}
	}
	for _, name := range sortedKeys(c.Enclosures) {
		if !cabled[name] && slices.ContainsFunc(slices.Collect(maps.Values(networks)),
			func(of configured) bool { return of.stands(name) }) {
			all = append(all, fabric.Link{A: fabric.End{Enclosure: name}, B: fabric.End{Enclosure: name, Port: "-"}})
		}
	}
	return all
}

func (e *embedded) open(ctx context.Context, i *inside, c configured, s network.Site) error {
	dir := filepath.Join(e.site.Dir, i.name)
	switch i.kind {
	case Ethernet:
		of := *c.ethernet
		of.Dir = dir
		n, err := ether.New(s, of)
		if err != nil {
			return err
		}
		i.Network = n.Network
		i.more = func(at *fabricapi.At) {
			at.Ethernet = &fabricapi.AtEthernet{Listen: n.Listen(), Neighbours: n.Neighbours()}
		}
	case Infiniband:
		of := *c.infiniband
		of.Dir = dir
		n, err := ib.Open(ctx, s, of)
		if err != nil {
			return err
		}
		i.Network, i.period = n.Network, n.Period
		guids := n.GUIDs()
		i.more = func(at *fabricapi.At) {
			at.InfiniBand = &fabricapi.AtInfiniBand{Environment: n.Environment(), GUIDs: guids, UFM: n.UFM()}
		}
	default:
		of := *c.nvlink
		of.Dir, of.Name, of.Version, of.BMC = dir, e.site.Name, e.site.Version, e.bmc
		n, err := nvlink.Open(ctx, s, of)
		if err != nil {
			return err
		}
		i.Network = n.Network
		i.more = func(at *fabricapi.At) { at.NVLink = &fabricapi.AtNVLink{NMXC: n.NMXC()} }
	}
	return nil
}

// bmc is where NVLink has the ids of GPUs from: they are read from the BMC's Redfish. The site says nothing of them itself.
func (e *embedded) bmc(enclosure string) (gpuid.BMC, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, known := e.bmcs[enclosure]
	if !known {
		return gpuid.BMC{}, gpuid.ErrNoBMC
	}
	return gpuid.BMC(b), nil
}

func (e *embedded) close() error {
	e.stop()
	e.holds.End()
	e.paying.Wait()
	ctx, cancel := clock.WithTimeout(context.Background(), e.site.Base, closing)
	defer cancel()
	var wg sync.WaitGroup
	errs := make([]error, len(e.all))
	for at, i := range slices.Collect(maps.Values(e.all)) {
		wg.Go(func() { errs[at] = i.Close(ctx) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Close is a simulator's. The networks go on until close, whatever session of the site's is over.
func (e *embedded) Close() {}

// hear is a network.Site's Told. The network waits for it, and has its lock meanwhile.
func (e *embedded) hear(i *inside, now network.Status) {
	at := e.site.Time.Now()
	e.mu.Lock()
	defer e.mu.Unlock()
	was := i.told
	is, failed := now.After(was)
	i.told = is
	var evs []fabricapi.Event
	add := func(kind, key, value, text string) {
		evs = append(evs, fabricapi.Event{At: at, Kind: kind, Key: key, Value: value, Error: text})
	}
	for _, f := range was.Faults {
		if !slices.Contains(is.Faults, f) {
			add(events.NetworkFault, faultOf(f).Key(i.name), onOff(false), "")
		}
	}
	if failed {
		add(events.NetworkFailed, i.name, string(is.Reason), text(is.Err))
	}
	if is.Phase != network.Failed && (failed || is.Phase != was.Phase) {
		add(events.Network, i.name, string(is.Phase), "")
	}
	if trouble := text(is.Trouble); trouble != text(was.Trouble) {
		add(events.NetworkTrouble, i.name, onOff(trouble != ""), trouble)
	}
	for _, f := range is.Faults {
		if !slices.Contains(was.Faults, f) {
			add(events.NetworkFault, faultOf(f).Key(i.name), onOff(true), "")
		}
	}
	e.log.Append(evs...)
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Status is a simulator's. Of the cables it has the ends and whether they are up, and not why.
func (e *embedded) Status(context.Context) (fabricapi.Status, error) {
	has, _ := e.cables.State()
	s := fabricapi.Status{Run: e.log.Run(), Mode: driven.Driven, Scale: e.site.Time.Scale()}
	s.Networks = map[string]fabricapi.Network{}
	for _, l := range has.Links {
		if l.A.Port == "" {
			continue // of a spare
		}
		s.Facts.Links = append(s.Facts.Links, fabricapi.Link{A: textOf(l.A), B: textOf(l.B), Up: l.Up})
	}
	s.Enclosures = make(map[string]fabricapi.Enclosure, len(has.Enclosures))
	for name, of := range has.Enclosures {
		s.Enclosures[name] = fabricapi.Enclosure{Powered: of.Powered, Life: of.Run.Life}
	}
	e.mu.Lock()
	s.Now, s.Seq = e.site.Time.Now(), e.log.Last()
	for name, i := range e.all {
		n := fabricapi.Network{Kind: i.kind, Phase: i.told.Phase, Failures: i.told.Failures, Trouble: text(i.told.Trouble),
			Faults: slices.Clone(i.told.Faults)}
		if n.Phase == network.Failed {
			n.Reason, n.Error = i.told.Reason, text(i.told.Err)
		}
		s.Networks[name] = n
	}
	e.mu.Unlock()
	for name, n := range s.Networks {
		e.all[name].more(&n.At)
		s.Networks[name] = n
	}
	return s, nil
}

// Changes is a simulator's.
func (e *embedded) Changes(ctx context.Context, after uint64, wait time.Duration) (eventlog.Changes[fabricapi.Event], error) {
	const most = 1000
	if wait == 0 {
		return e.log.After(after, most), nil
	}
	ctx, cancel := clock.WithTimeout(ctx, e.site.Base, wait)
	defer cancel()
	return e.log.Follow(ctx, after, most), nil
}

// SetFacts is a simulator's. The networks follow the cables in their own time.
func (e *embedded) SetFacts(_ context.Context, f fabricapi.SetFacts) (fabricapi.Set, error) {
	links := make([]fabric.Link, len(f.State.Links), len(f.State.Links)+len(e.spares))
	for at, l := range f.State.Links {
		links[at] = fabric.Link{A: endOf(l.A), B: endOf(l.B), To: endOf(l.To), Up: !l.Out, Loss: l.Loss, Delay: l.Delay.Duration}
	}
	links = append(links, e.spares...)
	enclosures := make(map[string]fabric.Enclosure, len(f.State.Enclosures))
	for name, of := range f.State.Enclosures {
		enclosures[name] = fabric.Enclosure{Powered: of.Powered,
			Run: fabric.Run{Incarnation: of.Incarnation, Life: of.Life, Hardware: of.Hardware}}
	}
	e.mu.Lock()
	e.bmcs = nil
	if f.State.NVLink != nil {
		e.bmcs = f.State.NVLink.BMCs // before a network sees the run that they are of
	}
	e.mu.Unlock()
	return fabricapi.Set{Number: f.Number}, refusal(e.cables.Set(links, enclosures))
}

// SetLine is a simulator's. This one goes by the clock that the lines are of.
func (e *embedded) SetLine(context.Context, fabricapi.Line) (fabricapi.Clock, error) {
	return fabricapi.Clock{Now: e.site.Time.Now(), Scale: e.site.Time.Scale()}, nil
}

func (e *embedded) named(name string) (*inside, error) {
	if i := e.all[name]; i != nil {
		return i, nil
	}
	return nil, no(invalid)
}

// Start is a simulator's.
func (e *embedded) Start(ctx context.Context, name string) error {
	i, err := e.named(name)
	if err != nil {
		return err
	}
	return refusal(i.StartAndWait(ctx))
}

// Period is a simulator's.
func (e *embedded) Period(ctx context.Context, name string) (Period, error) {
	i, err := e.named(name)
	if err != nil {
		return Period{}, err
	}
	if i.period == nil {
		return Period{}, no(noLimit)
	}
	of, err := i.period(ctx)
	if err != nil {
		return Period{}, refusal(err)
	}
	p := Period{Seconds: of.Seconds, Verdict: of.Verdict, Spoiled: of.Spoiled, Because: of.Because, Cables: []Carried{}}
	for _, port := range of.CannotWait {
		p.CannotWait = append(p.CannotWait, textOf(port))
	}
	for _, c := range of.Cables {
		p.Cables = append(p.Cables, Carried{From: textOf(c.From), To: textOf(c.To), Limit: c.Limit, Bytes: c.Bytes,
			Packets: c.Packets, Share: c.Share, Waited: c.Waited, Lost: c.Lost})
	}
	return p, nil
}

// Fault is a simulator's. One that a restore still owes is mended by not being made any more.
func (e *embedded) Fault(ctx context.Context, a fabricapi.FaultAct) error {
	i, err := e.named(a.Network)
	if err != nil {
		return err
	}
	if err := i.acting.Take(ctx); err != nil {
		return err
	}
	defer i.acting.Give()
	if a.On {
		return refusal(i.Fail(ctx, a.Fault))
	}
	owed := e.forgive(i, a.Fault)
	if err := i.Mend(ctx, a.Fault); err != nil && !owed {
		return refusal(err)
	}
	return nil
}

// Snapshot is a simulator's. Without a hold's ID it may be of no one instant.
func (e *embedded) Snapshot(_ context.Context, hold string) (s fabricapi.Snapshot, err error) {
	take := func() error {
		s.Snapshot, err = json.Marshal(e.save())
		return err
	}
	if hold == "" {
		return s, take()
	}
	return s, refusal(e.holds.While(hold, take))
}

// read gives what Snapshot wrote, if these networks can have it.
func (e *embedded) read(snapshot []byte) (map[string]saved, error) {
	var all map[string]saved
	if jsonv2.Unmarshal(snapshot, &all, json.DefaultOptionsV1(), jsonv2.RejectUnknownMembers(true)) != nil {
		return nil, no(notSnapshot)
	}
	for name, s := range all {
		switch i := e.all[name]; {
		case i == nil, i.kind != s.Kind:
			return nil, no(otherSite)
		case i.Check([]byte(s.State)) != nil:
			return nil, no(notSnapshot)
		}
	}
	return all, nil
}

// CheckRestore is a simulator's.
func (e *embedded) CheckRestore(_ context.Context, snapshot []byte) error {
	_, err := e.read(snapshot)
	return err
}

// Restore is a simulator's. A network that the snapshot does not have keeps its state, and is left without faults.
func (e *embedded) Restore(ctx context.Context, snapshot []byte) ([]string, error) {
	all, err := e.read(snapshot)
	if err != nil {
		return nil, err
	}
	if err := e.become(ctx, all); err != nil {
		return nil, err
	}
	e.refail(ctx, all)
	return nil, nil
}
