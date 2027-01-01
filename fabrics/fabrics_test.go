// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/testing/isolate"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/loopback"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

const patience = 20 * time.Second // only so that what never comes fails

// siteTime is moved on by the test. Once it is bad, the first network that asks for it panics.
type siteTime struct {
	*clock.Driven
	bad  atomic.Bool
	fast atomic.Bool
}

func (s *siteTime) Now() time.Time {
	if s.bad.Load() && strings.Contains(string(debug.Stack()), "sineferro/flightpath/") && s.bad.CompareAndSwap(true, false) {
		panic("a clock")
	}
	return s.Driven.Now()
}

func (s *siteTime) Scale() float64 {
	if s.fast.Load() {
		return 60
	}
	return 1
}

func (s *siteTime) OtherScale(ctx context.Context, _ float64) error {
	<-ctx.Done()
	return ctx.Err()
}

func (s *siteTime) Until(ctx context.Context, at time.Time) error {
	select {
	case <-s.After(at.Sub(s.Driven.Now())):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type lab struct {
	*testing.T
	*Networks
	time *siteTime
	base clock.Clock
	log  *events.Log
	dir  string
	bmcs map[string]BMC

	mu      sync.Mutex
	cables  reconcile.Cables
	changed chan struct{}
}

// newLab has two hosts at a leaf, each with a cable of Ethernet and one of InfiniBand, and the networks of a file, in which DIR
// is its directory.
func newLab(t *testing.T, config string) *lab {
	t.Helper()
	l := bareLab(t)
	l.Networks = l.open(config, l.dir)
	return l
}

// bareLab has nothing that runs networks.
func bareLab(t *testing.T) *lab {
	t.Helper()
	dir := isolate.SocketDir(t)
	l := &lab{T: t, dir: dir, base: clock.Real(), log: events.New(1000), changed: make(chan struct{}), bmcs: map[string]BMC{},
		time: &siteTime{Driven: clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))}}
	l.cables = reconcile.Cables{Enclosures: map[string]reconcile.Powered{}, Links: []facts.LinkState{
		{A: "host-1/eth0", B: "leaf-1/swp1", Up: true}, {A: "host-2/eth0", B: "leaf-1/swp2", Up: true},
		{A: "host-1/hca0", B: "leaf-1/p1", Up: true}, {A: "host-2/hca0", B: "leaf-1/p2", Up: true}}}
	for _, name := range []string{"host-1", "host-2", "leaf-1", "leaf-2", "alone"} {
		l.cables.Enclosures[name] = reconcile.Powered{On: true, Incarnation: 1}
	}
	return l
}

// inner is what runs the networks in this process.
func inner(n *Networks) *embedded {
	sim, _ := n.simulator()
	return sim.(*embedded)
}

// labSite has the cables of newLab. leaf-2 is a spare that has none.
const labSite = `apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
networks: {lan: {technology: Ethernet 25}, ib: {technology: NDR}}
kinds:
  host: {platform: host, ports: {eth0: 1, hca0: 4}, network: {eth0: {of: lan}, hca0: {of: ib}}}
  leaf:
    platform: leaf
    ports: {"swp{1..2}": 1, "p{1..2}": 4}
    network: {"swp{1..2}": {of: lan, joins: any}, "p{1..2}": {of: ib, joins: any}}
enclosures:
  "host-{1..2}": {kind: host, at: r1}
  "leaf-{1..2}": {kind: leaf, at: r1}
links:
  - {a: "host-{1..2}/eth0", b: "leaf-1/swp{1..2}", path: "e{1..2}"}
  - {a: "host-{1..2}/hca0", b: "leaf-1/p{1..2}", path: "i{1..2}"}
`

func parsed(t *testing.T, config, dir string) *Config {
	t.Helper()
	text := "apiVersion: parliament/v0\nkind: Simulators\n" + strings.ReplaceAll(config, "DIR", dir)
	c, err := parse(strings.NewReader(text), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := site.Read(strings.NewReader(labSite))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(sortedKeys(c.networks), func(name string) bool { return s.Networks[name].Technology == "" }) {
		if err := c.fit(s, "the site"); err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Several networks are on the same cables here, or NVLink on those of others, which no site says.
	for name, n := range c.networks {
		n.has = func(e fabric.End) bool {
			return (e.Port == "hca0" || strings.HasPrefix(e.Port, "p")) == (n.infiniband != nil) || n.nvlink != nil
		}
		n.stands = func(string) bool { return false }
		n.adapter = func(e fabric.End) bool { return e.Enclosure != "leaf-1" }
		if n.infiniband != nil {
			n.infiniband.Speed = "NDR"
		}
		c.networks[name] = n
	}
	return c
}

func (l *lab) site(dir string) Site {
	return Site{Cables: func() (reconcile.Cables, <-chan struct{}) {
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.cables, l.changed
	}, BMC: func(name string) (BMC, bool) { b, is := l.bmcs[name]; return b, is },
		Time: l.time, Base: l.base, Log: l.log, Logger: slog.New(slog.DiscardHandler), Dir: dir}
}

func (l *lab) open(config, dir string) *Networks {
	l.Helper()
	return l.run(parsed(l.T, config, dir), dir)
}

func (l *lab) run(c *Config, dir string) *Networks {
	l.Helper()
	n, err := Open(l.Context(), c, l.site(filepath.Join(dir, "networks")))
	if err != nil {
		l.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { defer close(over); n.Run(ctx) }()
	l.Cleanup(func() { cancel(); <-over })
	return n
}

// set has other cables or power from now on.
func (l *lab) set(change func(*reconcile.Cables)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	next := reconcile.Cables{Links: slices.Clone(l.cables.Links), Enclosures: map[string]reconcile.Powered{}}
	for name, e := range l.cables.Enclosures {
		next.Enclosures[name] = e
	}
	change(&next)
	l.cables = next
	close(l.changed)
	l.changed = make(chan struct{})
}

func (l *lab) power(name string, on bool) {
	l.set(func(c *reconcile.Cables) {
		c.Enclosures[name] = reconcile.Powered{On: on, Incarnation: 1}
		for i, link := range c.Links {
			a, _, _ := strings.Cut(link.A, "/")
			b, _, _ := strings.Cut(link.B, "/")
			c.Links[i].Up = c.Enclosures[a].On && c.Enclosures[b].On
		}
	})
}

// until reads on from an event until there is one such, and gives its number.
func (l *lab) until(after uint64, kind, key, value string) uint64 {
	l.Helper()
	ctx, cancel := context.WithTimeout(l.Context(), patience)
	defer cancel()
	for {
		is := l.log.After(after, 1)
		evs, next := is.Events, is.Next
		if len(evs) == 1 && evs[0].Kind == kind && evs[0].Key == key && (value == "" || evs[0].Value == value) {
			return next
		}
		if after = next; len(evs) == 0 && len(l.log.Follow(ctx, after, 1).Events) == 0 {
			all := l.log.After(0, 1000).Events
			l.Fatalf("there was no %s %s %s among %+v", kind, key, value, all)
		}
	}
}

// restart is one of now, as a network is told to have failed a moment before it can start again.
func (l *lab) restart(name string) error {
	ctx, cancel := context.WithTimeout(l.Context(), patience)
	defer cancel()
	for {
		if err := l.Restart(ctx, name); err != ErrNotEnded {
			return err
		}
	}
}

func (l *lab) act(kind, of string, on bool) error {
	return l.on("lan", kind, of, on)
}

func (l *lab) on(network, kind, of string, on bool) error {
	ctx, cancel := context.WithTimeout(l.Context(), patience)
	defer cancel()
	return l.Do(ctx, reconcile.FaultAct{Network: network, Fault: reconcile.Fault{Kind: kind, Of: of}, On: on}, 7)
}

func (l *lab) must(err error) {
	l.Helper()
	if err != nil {
		l.Fatal(err)
	}
}

// refused fails unless an act came to nothing for that reason.
func (l *lab) refused(err error, reason string) {
	l.Helper()
	if no := new(reconcile.FaultError); !errors.As(err, &no) || no.Reason != reason {
		l.Errorf("it is refused with %v, want %s", err, reason)
	}
}

const lan = `networks: {lan: {ethernet: {sockets: ["host-%n/eth0=DIR/%n"]}}}`

// host is a program with a pair of sockets, as QEMU is.
type host struct {
	*net.UnixConn
	to *net.UnixAddr
}

func (l *lab) host(number string) host {
	l.Helper()
	path := filepath.Join(l.dir, number)
	c, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path + ".vm", Net: "unixgram"})
	l.must(err)
	l.Cleanup(func() { c.Close() })
	return host{c, &net.UnixAddr{Name: path + ".sw", Net: "unixgram"}}
}

var sent byte

// reach waits until a broadcast arrives, or until none does.
func (l *lab) reach(from, to host, want bool) {
	l.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); {
		sent++
		frame := append([]byte("\xff\xff\xff\xff\xff\xff\x52\x54\x00\x00\x00\x01\x88\xb5"), sent)
		_, err := from.WriteToUnix(frame, from.to)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ECONNREFUSED) {
			err = nil // a port without a link is closed
		}
		l.must(err)
		to.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		got, buffer := false, make([]byte, 2048)
		for !got && err == nil {
			var n int
			n, err = to.Read(buffer)
			got = err == nil && string(buffer[:n]) == string(frame) // else it is LLDP
		}
		if got == want {
			return
		}
	}
	l.Errorf("a frame gets through: %v", !want)
}

func TestFramesGoAsTheSiteIs(t *testing.T) {
	l := newLab(t, lan)
	if s := l.Status()["lan"]; s.Kind != Ethernet || s.Phase != Down {
		t.Errorf("before the start it is %+v", s)
	}
	l.refused(l.act("switch-stop", "leaf-1", true), reconcile.NetworkDown)
	l.Start()
	seq := l.until(l.until(0, events.Network, "lan", Starting), events.Network, "lan", Up)
	one, two := l.host("1"), l.host("2")
	l.reach(one, two, true)
	l.set(func(c *reconcile.Cables) { c.Links[1].Up = false })
	l.reach(one, two, false)
	l.set(func(c *reconcile.Cables) { c.Links[1].Up = true })
	l.reach(one, two, true)

	for range 2 {
		l.must(l.act("switch-stop", "leaf-1", true))
	}
	l.reach(one, two, false)
	if s := l.Status()["lan"]; !slices.Equal(s.Faults, []reconcile.Fault{{Kind: "switch-stop", Of: "leaf-1"}}) {
		t.Errorf("the faults are %+v", s.Faults)
	}
	for range 2 {
		l.must(l.act("switch-stop", "leaf-1", false))
	}
	l.reach(one, two, true)
	evs := l.log.After(seq, 100).Events
	want := []events.Event{{Kind: events.NetworkFault, Key: "lan/switch-stop/leaf-1", Value: "on", ActID: 7},
		{Kind: events.NetworkFault, Key: "lan/switch-stop/leaf-1", Value: "off", ActID: 7}}
	for i := range evs {
		evs[i].Seq, evs[i].At = 0, time.Time{}
	}
	if !reflect.DeepEqual(evs, want) {
		t.Errorf("the log has %+v, want %+v", evs, want)
	}
	l.refused(l.act("switch-stop", "leaf-2", true), reconcile.NoSwitch)
	l.refused(l.act("manager-crash", "", true), reconcile.NoFault)

	l.must(l.act("switch-stop", "leaf-1", true))
	since := l.log.Last()
	l.power("leaf-1", false) // ends it, by no act
	l.until(since, events.NetworkFault, "lan/switch-stop/leaf-1", "off")
	evs = l.log.After(l.log.Last()-1, 1).Events
	if evs[0].ActID != 0 || evs[0].Value != "off" {
		t.Errorf("the last event is %+v", evs[0])
	}
}

// A plug may be moved to a switch that no cable is meant for, whose power counts from then on.
func TestAPlugInASpareSwitch(t *testing.T) {
	l := newLab(t, lan)
	l.Start()
	l.until(0, events.Network, "lan", Up)
	one, two := l.host("1"), l.host("2")
	to := func(one, two string) {
		l.set(func(c *reconcile.Cables) { c.Links[0].To, c.Links[1].To = one, two })
	}
	to("leaf-2/swp1", "leaf-2/swp2")
	l.reach(one, two, true)
	spare := func(on bool) {
		l.set(func(c *reconcile.Cables) { c.Enclosures["leaf-2"] = reconcile.Powered{On: on, Incarnation: 1} })
	}
	spare(false)
	l.reach(one, two, false)
	spare(true)
	l.reach(one, two, true)
	to("leaf-2/swp1", "")
	l.reach(one, two, false)
	to("", "")
	l.reach(one, two, true)
	sim, err := l.simulator()
	l.must(err)
	if is, err := sim.Status(t.Context()); err != nil || len(is.Facts.Links) != 2 {
		t.Errorf("there are cables of nothing: %+v, %v", is.Facts.Links, err)
	}
}

// A hold that was over before the networks were let go leaves a snapshot that is of no one instant.
func TestAHoldThatEndsTooSoon(t *testing.T) {
	a := newAlone(t, lan)
	a.now = &forgetful{a.embedded}
	if _, err := a.Save(t.Context()); reasonOf(err) != driven.NotHeld {
		t.Errorf("a snapshot gives %v", err)
	}
}

// A snapshot that is given up lets the networks go all the same, once they say that they are held.
func TestASnapshotThatIsGivenUp(t *testing.T) {
	a := newAlone(t, lan)
	s := &slowToHold{a.embedded, make(chan struct{}), make(chan struct{}), make(chan error, 1)}
	a.now = s
	ctx, cancel := context.WithCancel(t.Context())
	saved := make(chan error, 1)
	go func() { _, err := a.Save(ctx); saved <- err }()
	<-s.asked
	cancel()
	if err := <-saved; !errors.Is(err, snapshot.ErrAway) {
		t.Errorf("it gives %v", err)
	}
	close(s.goes)
	a.must(<-s.released)
}

// slowToHold holds the networks once goes is closed.
type slowToHold struct {
	simulator
	asked    chan struct{}
	goes     chan struct{}
	released chan error
}

func (s *slowToHold) Hold(ctx context.Context) (fabricapi.Hold, error) {
	close(s.asked)
	<-s.goes
	return s.simulator.Hold(ctx)
}

func (s *slowToHold) Release(ctx context.Context, hold string) error {
	err := s.simulator.Release(ctx, hold)
	s.released <- err
	return err
}

// forgetful has each hold be over by the time that it is asked for a snapshot.
type forgetful struct{ simulator }

func (f *forgetful) Snapshot(ctx context.Context, hold string) (fabricapi.Snapshot, error) {
	s, err := f.simulator.Snapshot(ctx, hold)
	return s, errors.Join(err, f.Release(ctx, hold))
}

func TestKnows(t *testing.T) {
	l := newLab(t, lan)
	for _, c := range []struct {
		network, kind string
		want          error
	}{{"lan", "api-down", nil}, {"wan", "api-down", reconcile.ErrUnknown}, {"lan", "fire", reconcile.ErrFault}} {
		if err := l.Knows(reconcile.FaultAct{Network: c.network, Fault: reconcile.Fault{Kind: c.kind}}); err != c.want {
			t.Errorf("%s %s: %v, want %v", c.network, c.kind, err, c.want)
		}
	}
}

// A tap that is not there fails the network that needs it, and one that panics the network where it did.
func TestANetworkFailsAlone(t *testing.T) {
	l := newLab(t, `networks:
  lan: {ethernet: {sockets: ["host-%n/eth0=DIR/%n"]}}
  other: {ethernet: {sockets: ["host-%n/eth0=DIR/o%n"]}}
  tapped: {ethernet: {taps: ["host-%n/eth0=no-such-%n"]}}`)
	l.Start()
	l.until(0, events.NetworkFailed, "tapped", "not-started")
	if s := l.Status()["tapped"]; s.Phase != Failed || s.Reason != "not-started" || s.Error == "" || s.Failures != 1 {
		t.Errorf("without its taps it is %+v", s)
	}
	if evs := l.log.After(0, 1000).Events; slices.ContainsFunc(evs, func(e events.Event) bool { return e.Value == Failed }) {
		t.Errorf("a failure is told of twice: %+v", evs)
	}
	l.until(0, events.Network, "lan", Up)
	seq := l.until(0, events.Network, "other", Up)

	// The two that are up look at the time once a second. A pause before a start is of the site's time too.
	l.must(l.time.BlockUntil(3, patience))
	l.time.bad.Store(true)
	l.time.Advance(time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	failed := ""
	for next := max(seq, l.log.Last()); failed == ""; {
		all := l.Status()
		for _, name := range []string{"lan", "other"} {
			if all[name].Phase == Failed {
				failed = name
			}
		}
		if failed == "" && len(l.log.Follow(ctx, next, 1).Events) == 0 {
			t.Fatal("no network failed")
		}
		next = l.log.Last()
	}
	stays := map[string]string{"lan": "other", "other": "lan"}[failed]
	all := l.Status()
	if all[failed].Reason != "panic" || all[stays].Phase != Up {
		t.Errorf("%s panicked, and there are %+v", failed, all)
	}
	since := l.log.Last()
	l.must(l.time.BlockUntil(3, patience))
	l.time.Advance(defaultRestart)
	l.until(since, events.Network, failed, Up)
	if doubts, _ := l.log.Doubts(); !slices.Equal(doubts, []string{"network-failed"}) {
		t.Errorf("the run is doubted for %v", doubts)
	}
}

// One that is started again and again without its tap is told of once, and is failed for as long.
func TestAFailureIsToldOnce(t *testing.T) {
	l := newLab(t, `networks:
  tapped: {ethernet: {taps: ["host-%n/eth0=no-such-%n"]}}`)
	l.Start()
	seq := l.until(0, events.NetworkFailed, "tapped", "not-started")
	// It waits again after each start that fails, and also where the run before has not quite ended, so that there is none yet.
	for failed := func() int { s, _ := inner(l.Networks).all["tapped"].Status(); return s.Failures }; failed() < 4; {
		l.must(l.time.BlockUntil(1, patience))
		l.time.Advance(defaultRestart)
	}
	if s := l.Status()["tapped"]; s.Phase != Failed || s.Reason != "not-started" || s.Error == "" {
		t.Errorf("it is %+v", s)
	}
	for _, want := range []struct {
		name string
		err  error
	}{{"tapped", ErrNotStarted}, {"nothing", reconcile.ErrUnknown}} {
		if err := l.restart(want.name); err != want.err {
			t.Errorf("a restart of %s: %v, want %v", want.name, err, want.err)
		}
	}
	if evs := l.log.After(seq, 100).Events; len(evs) > 0 {
		t.Errorf("it is told of again: %+v", evs)
	}
}

func TestTroubleIsTold(t *testing.T) {
	l := newLab(t, lan)
	l.Start()
	seq := l.until(0, events.Network, "lan", Up)
	one, two := l.host("1"), l.host("2")
	plug := func(in bool) { l.set(func(c *reconcile.Cables) { c.Links[1].Up = in }) }
	plug(false)
	l.reach(one, two, false)
	taken, err := net.ListenUnixgram("unixgram", two.to)
	l.must(err)
	defer taken.Close()
	plug(true)
	seq = l.until(seq, events.NetworkTrouble, "lan", "on")
	if evs := l.log.After(seq-1, 1).Events; !strings.Contains(evs[0].Error, "another process has the socket") ||
		l.Status()["lan"].Trouble != evs[0].Error {
		t.Errorf("it is told of as %+v, and is %+v", evs[0], l.Status()["lan"])
	}
	plug(false)
	l.until(seq, events.NetworkTrouble, "lan", "off")
}

func TestARestartByHand(t *testing.T) {
	l := newLab(t, "restart: 0s\n"+lan)
	busy := l.host("1") // its socket is another's, and only .sw is the network's
	at, err := net.ListenUnixgram("unixgram", busy.to)
	l.must(err)
	l.Start()
	seq := l.until(0, events.NetworkFailed, "lan", "not-started")
	l.must(at.Close())
	l.must(os.RemoveAll(busy.to.Name))
	l.must(l.restart("lan"))
	if s := l.Status()["lan"]; s.Phase != Up || s.Reason != "" || s.Error != "" {
		t.Errorf("restarted it is %+v", s)
	}
	l.until(seq, events.Network, "lan", Up)
}

func TestWhatCannotRunIsRefused(t *testing.T) {
	l := newLab(t, lan)
	dir := t.TempDir()
	config := `networks:
  a: {nvlink: {primary: host-1}}
  nvl: {nvlink: {primary: nobody}}`
	if _, err := Open(t.Context(), parsed(t, config, dir), l.site(dir)); err == nil ||
		!strings.Contains(err.Error(), "the network nvl cannot run") {
		t.Error(err)
	}
	// What the one beside it had is free again.
	n, err := Open(t.Context(), parsed(t, "networks: {a: {nvlink: {primary: host-1}}}", dir), l.site(dir))
	if err != nil {
		t.Fatal(err)
	}
	n.close()
}

// A flightpath beside the site has no spare that none of its cables is for, and one in this process has each.
func TestReaches(t *testing.T) {
	inside, outside, never := newLab(t, lan), fakeLab(t, false), fakedBy(t, gone)
	for _, c := range []struct {
		what       string
		link, port string
		outside    bool
	}{
		{"another port of its switch", "host-1/eth0", "leaf-1/swp9", true},
		{"a spare", "host-1/eth0", "leaf-2/swp1", false},
		{"a port of no network that it runs", "host-1/eth0", "leaf-2/p1", true},
		{"a cable that it does not run", "host-1/hca0", "leaf-2/swp1", true},
	} {
		if !inside.Reaches(c.link, c.port) || !never.Reaches(c.link, c.port) || outside.Reaches(c.link, c.port) != c.outside {
			t.Errorf("%s: in this process %v, before it was heard of %v, beside %v", c.what, inside.Reaches(c.link, c.port),
				never.Reaches(c.link, c.port), outside.Reaches(c.link, c.port))
		}
	}
}

func TestLeavesMoved(t *testing.T) {
	link := func(port, other string) site.Link {
		return site.Link{A: site.End{Enclosure: "host-1", Component: port}, B: site.End{Enclosure: "leaf-1", Component: other}}
	}
	for _, c := range []struct {
		config string
		link   site.Link
		want   bool
	}{
		{lan, link("eth0", "swp1"), false},
		{both, link("eth0", "swp1"), true},
		{lan, link("hca0", "p1"), false},
	} {
		if got := newLab(t, c.config).LeavesMoved(c.link); got != c.want {
			t.Errorf("%s: %+v gives %t", c.config, c.link, got)
		}
	}
}

var both = `networks:
  lan: {ethernet: {sockets: ["host-%n/eth0=DIR/%n"]}}
  nvl: {nvlink: {primary: leaf-1, nmxc: {listen: "` + loopback.Own() + `:0"}}}`
