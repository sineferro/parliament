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
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/roost/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/facts"
	"github.com/sineferro/parliament/internal/loopback"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/site"
	"github.com/sineferro/parliament/snapshot"
)

const patience = 20 * time.Second // only so that what never comes fails

// siteTime is moved on by the test. Once it is bad, the first who asks for it panics.
type siteTime struct {
	*clock.Driven
	bad atomic.Bool
}

func (s *siteTime) Now() time.Time {
	if s.bad.CompareAndSwap(true, false) {
		panic("a clock")
	}
	return s.Driven.Now()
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
	dir, err := os.MkdirTemp("", "fab") // a socket's path has little room
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l := &lab{T: t, dir: dir, base: clock.Real(), log: events.New(1000), changed: make(chan struct{}), bmcs: map[string]BMC{},
		time: &siteTime{Driven: clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))}}
	l.cables = reconcile.Cables{Enclosures: map[string]reconcile.Powered{}, Links: []facts.LinkState{
		{A: "host-1/eth0", B: "leaf-1/swp1", Up: true}, {A: "host-2/eth0", B: "leaf-1/swp2", Up: true},
		{A: "host-1/hca0", B: "leaf-1/p1", Up: true}, {A: "host-2/hca0", B: "leaf-1/p2", Up: true}}}
	for _, name := range []string{"host-1", "host-2", "leaf-1", "alone"} {
		l.cables.Enclosures[name] = reconcile.Powered{On: true, Incarnation: 1}
	}
	l.Networks = l.open(config, dir)
	return l
}

// labSite has the cables of newLab.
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
  leaf-1: {kind: leaf, at: r1}
links:
  - {a: "host-{1..2}/eth0", b: "leaf-1/swp{1..2}", path: "e{1..2}"}
  - {a: "host-{1..2}/hca0", b: "leaf-1/p{1..2}", path: "i{1..2}"}
`

func parsed(t *testing.T, config, dir string) *Config {
	t.Helper()
	text := "apiVersion: parliament/v0\nkind: Networks\n" + strings.ReplaceAll(config, "DIR", dir)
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
	n, err := Open(l.Context(), parsed(l.T, config, dir), l.site(filepath.Join(dir, "networks")))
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
		evs, next, _ := l.log.After(after, 1)
		if len(evs) == 1 && evs[0].Kind == kind && evs[0].Key == key && (value == "" || evs[0].Value == value) {
			return next
		}
		if after = next; len(evs) == 0 && l.log.Wait(ctx, after) != nil {
			all, _, _ := l.log.After(0, 1000)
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
	evs, _, _ := l.log.After(seq, 100)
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
	evs, _, _ = l.log.After(l.log.Last()-1, 1)
	if evs[0].ActID != 0 || evs[0].Value != "off" {
		t.Errorf("the last event is %+v", evs[0])
	}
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
	if evs, _, _ := l.log.After(0, 1000); slices.ContainsFunc(evs, func(e events.Event) bool { return e.Value == Failed }) {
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
		if failed == "" && l.log.Wait(ctx, next) != nil {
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
	for again := range 3 {
		l.must(l.time.BlockUntil(1, patience))
		l.time.Advance(defaultRestart)
		for {
			s, changed := l.all["tapped"].Status()
			if s.Failures == again+2 {
				break
			}
			select {
			case <-changed:
			case <-time.After(patience):
				t.Fatalf("it is not started again: %+v", s)
			}
		}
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
	if evs, _, _ := l.log.After(seq, 100); len(evs) > 0 {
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
	if evs, _, _ := l.log.After(seq-1, 1); !strings.Contains(evs[0].Error, "another process has the socket") ||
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

func TestASnapshotHasTheFaults(t *testing.T) {
	l := newLab(t, both)
	stopped := []reconcile.Fault{{Kind: "switch-stop", Of: "leaf-1"}}
	down := []reconcile.Fault{{Kind: "api-down"}}
	l.Start()
	l.until(0, events.Network, "lan", Up)
	l.until(0, events.Network, "nvl", Up)
	l.must(l.act("switch-stop", "leaf-1", true))
	saved := l.Save()
	if s := saved["lan"]; s.Kind != Ethernet || s.State != "" || !slices.Equal(s.Faults, stopped) {
		t.Errorf("a snapshot has %+v", s)
	}
	if s := saved["nvl"]; s.Kind != NVLink || !strings.Contains(s.State, "nvlink/leaf-1") || s.Faults != nil {
		t.Errorf("a snapshot has %+v", s)
	}
	l.must(l.act("switch-stop", "leaf-1", false))
	l.must(l.on("nvl", "api-down", "", true))
	l.Refail(t.Context(), saved)
	if all := l.Status(); !slices.Equal(all["lan"].Faults, stopped) || len(all["nvl"].Faults) != 0 {
		t.Errorf("after the restore there are %+v", all)
	}

	// The power that a fault needs comes back with the restore.
	l.power("leaf-1", false)
	l.until(0, events.NetworkFault, "lan/switch-stop/leaf-1", "off")
	l.power("leaf-1", true)
	l.Refail(t.Context(), map[string]snapshot.Network{"nvl": {Faults: down}, "lan": saved["lan"]})
	if all := l.Status(); !slices.Equal(all["lan"].Faults, stopped) || !slices.Equal(all["nvl"].Faults, down) {
		t.Errorf("after the restore with power there are %+v", all)
	}
}

// A network that is not up has the faults of a snapshot once it is, and a snapshot that is taken before that has them too.
func TestFaultsAreOwedUntilItIsUp(t *testing.T) {
	l := newLab(t, lan)
	saved := map[string]snapshot.Network{"lan": {Kind: Ethernet, Faults: []reconcile.Fault{{Kind: "switch-stop", Of: "leaf-1"}}}}
	l.Refail(t.Context(), saved)
	if got := l.Save(); !reflect.DeepEqual(got, saved) {
		t.Errorf("a snapshot has %+v, want %+v", got, saved)
	}
	l.Start()
	l.until(l.until(0, events.Network, "lan", Up), events.NetworkFault, "lan/switch-stop/leaf-1", "on")

	other := newLab(t, lan)
	other.Refail(t.Context(), saved)
	other.must(other.act("switch-stop", "leaf-1", false))
	if got := other.Save()["lan"]; got.Faults != nil {
		t.Errorf("mended before it is there, it is still owed: %+v", got)
	}
}

func TestBecome(t *testing.T) {
	l := newLab(t, both)
	first := l.Save()
	other := newLab(t, both).Save() // another domain of the same name
	if first["nvl"].State == other["nvl"].State {
		t.Fatal("two domains are the same")
	}
	undo, err := l.Become(t.Context(), other)
	l.must(err)
	if got := l.Save(); got["nvl"].State != other["nvl"].State {
		t.Errorf("it is %s", got["nvl"].State)
	}
	undo()
	if got := l.Save(); !reflect.DeepEqual(got, first) {
		t.Errorf("undone it is %+v", got)
	}
	bad := map[string]snapshot.Network{"nvl": {Kind: NVLink, State: strings.ReplaceAll(other["nvl"].State, "leaf-1", "leaf-2")}}
	if _, err := l.Become(t.Context(), bad); err == nil || !reflect.DeepEqual(l.Save(), first) {
		t.Errorf("the state of another domain: %v", err)
	}
	pair := newLab(t, "networks: {a: {nvlink: {primary: host-1}}, b: {nvlink: {primary: leaf-1}}}")
	was := pair.Save()
	bad = map[string]snapshot.Network{"b": bad["nvl"], "a": {Kind: NVLink,
		State: newLab(t, "networks: {a: {nvlink: {primary: host-1}}}").Save()["a"].State}}
	if _, err := pair.Become(t.Context(), bad); err == nil || !reflect.DeepEqual(pair.Save(), was) {
		t.Errorf("one of two refused its state, and there are %+v, %v", pair.Save(), err)
	}
}

func TestSuits(t *testing.T) {
	l := newLab(t, lan)
	act := func(network string) []reconcile.Left {
		return []reconcile.Left{{}, {Network: &reconcile.FaultAct{Network: network, Fault: reconcile.Fault{Kind: "api-down"}}}}
	}
	for name, c := range map[string]struct {
		all     map[string]snapshot.Network
		waiting []reconcile.Left
		want    bool
	}{
		"none":                          {nil, nil, true},
		"the same":                      {map[string]snapshot.Network{"lan": {Kind: Ethernet}}, act("lan"), true},
		"of another kind":               {map[string]snapshot.Network{"lan": {Kind: NVLink}}, nil, false},
		"another":                       {map[string]snapshot.Network{"wan": {Kind: Ethernet}}, nil, false},
		"a state that it does not take": {map[string]snapshot.Network{"lan": {Kind: Ethernet, State: "{}"}}, nil, false},
		"an act on one that is not":     {nil, act("wan"), false},
	} {
		if got := l.Suits(c.all, c.waiting); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// ticks has the clock go on for a restore of the network lan, until the test calls what it gives. It goes on only while the
// network's follower waits for it, so no time passes over a fault that is being made. Refailed is closed when the restore ends.
func ticks(t *testing.T, base *clock.Driven, n *Networks, refailed <-chan struct{}) (stop func()) {
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	tick := func() {
		timers := 2 // the restore's, and the follower's
		select {
		case <-refailed:
			timers = 1
		default:
		}
		if base.BlockUntil(timers, 10*time.Millisecond) != nil {
			return
		}
		i := n.all["lan"]
		if i.act(ctx) != nil {
			return
		}
		defer i.acted()
		if base.Waiters() >= timers {
			base.Advance(again)
		}
	}
	wg.Go(func() {
		for ctx.Err() == nil {
			tick()
		}
	})
	return func() { cancel(); wg.Wait() }
}

// The power that a restore changed may reach a network only after its faults did, and ends them.
func TestAFaultIsMadeAgainOverLatePower(t *testing.T) {
	l := newLab(t, lan)
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	l.base = base
	n := l.open(lan, l.dir)
	n.Start()
	l.until(0, events.Network, "lan", Up)
	over := make(chan struct{})
	go func() {
		defer close(over)
		n.Refail(t.Context(), map[string]snapshot.Network{"lan": {
			Faults: []reconcile.Fault{{Kind: "switch-stop", Of: "leaf-1"}}}})
	}()
	const fault = "lan/switch-stop/leaf-1"
	seq := l.until(0, events.NetworkFault, fault, "on")
	l.power("leaf-1", false)
	seq = l.until(seq, events.NetworkFault, fault, "off")
	l.power("leaf-1", true)
	l.reach(l.host("1"), l.host("2"), true) // so the network has seen it, and the time that the restore waits is not over before
	defer ticks(t, base, n, over)()
	l.until(seq, events.NetworkFault, fault, "on")
	<-over
}

// Phases that follow on each other before anybody looks are each told of, as of when they were.
func TestEveryPhaseIsLogged(t *testing.T) {
	l := newLab(t, lan)
	n := l.open(lan, l.dir)
	i := n.all["lan"]
	first := l.time.Now()
	i.hear(network.Status{Phase: network.Starting}, first)
	i.hear(network.Status{Phase: network.Up}, first.Add(time.Second))
	l.must(i.act(t.Context()))
	n.look(i, 0)
	i.acted()
	evs, _, _ := l.log.After(0, 10)
	if len(evs) != 2 || evs[0].Value != Starting || evs[1].Value != Up || !evs[0].At.Equal(first) ||
		!evs[1].At.Equal(first.Add(time.Second)) {
		t.Errorf("logged were %+v", evs)
	}
}

// A restore over another takes the place of what that waits for.
func TestARestoreEndsTheWaitOfTheOneBefore(t *testing.T) {
	l := newLab(t, lan)
	l.base = clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)) // no limit is ever reached
	n := l.open(lan, l.dir)
	n.Start()
	l.until(0, events.Network, "lan", Up)
	never := map[string]snapshot.Network{"lan": {Faults: []reconcile.Fault{{Kind: "switch-stop", Of: "leaf-9"}}}}
	i := n.all["lan"]
	first := make(chan struct{})
	go func() { defer close(first); n.Refail(t.Context(), never) }()
	for owes := false; !owes; {
		n.mu.Lock()
		owes = i.debt != nil
		n.mu.Unlock()
		runtime.Gosched()
	}
	n.Refail(t.Context(), nil)
	select {
	case <-first:
	case <-time.After(20 * time.Second):
		t.Error("the restore before it waits on")
	}
}

// A fault that a network cannot have is given up after a while, and those beside it are made.
func TestAFaultOfASnapshotIsGivenUp(t *testing.T) {
	l := newLab(t, lan)
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	l.base = base
	n := l.open(lan, l.dir)
	n.Start()
	l.until(0, events.Network, "lan", Up)
	over := make(chan struct{})
	go func() {
		defer close(over)
		n.Refail(t.Context(), map[string]snapshot.Network{"lan": {Faults: []reconcile.Fault{
			{Kind: "switch-stop", Of: "leaf-9"}, {Kind: "switch-stop", Of: "leaf-1"}}}})
	}()
	from := base.Now()
	defer ticks(t, base, n, over)()
	l.until(0, events.NetworkRefused, "lan/switch-stop/leaf-9", reconcile.NoSwitch)
	if took := base.Now().Sub(from); took < giveUp {
		t.Errorf("it was given up after %v", took)
	}
	<-over
	if got := n.Save()["lan"].Faults; !slices.Equal(got, []reconcile.Fault{{Kind: "switch-stop", Of: "leaf-1"}}) {
		t.Errorf("the faults are %+v", got)
	}
}

// Whoever waits for a network that is busy lets go in time.
func TestAnActGivesUpAsItsContextEnds(t *testing.T) {
	l := newLab(t, lan)
	l.Start()
	l.until(0, events.Network, "lan", Up)
	l.must(l.all["lan"].act(t.Context()))
	defer l.all["lan"].acted()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stop := reconcile.FaultAct{Network: "lan", Fault: reconcile.Fault{Kind: "switch-stop", Of: "leaf-1"}, On: true}
	if err := l.Do(ctx, stop, 7); !errors.Is(err, context.Canceled) {
		t.Errorf("an act gives %v", err)
	}
	if err := l.Restart(ctx, "lan"); err != nil {
		t.Errorf("a restart of one that is up gives %v", err)
	}
	l.Refail(ctx, map[string]snapshot.Network{"lan": {Faults: []reconcile.Fault{stop.Fault}}})
	if got := l.Save()["lan"].Faults; !slices.Equal(got, []reconcile.Fault{stop.Fault}) {
		t.Errorf("a restore whose caller gave up leaves it with %+v", got)
	}
}

// A fault that a snapshot does not have stays where the network does not mend it, and that is told.
func TestAFaultThatARestoreDoesNotMend(t *testing.T) {
	for name, hinder := range map[string]func(*inside) (release func()){
		"the network is busy": func(i *inside) func() { i.acting <- struct{}{}; return i.acted },
		"it does not end":     func(i *inside) func() { i.telling.Lock(); return i.telling.Unlock },
	} {
		t.Run(name, func(t *testing.T) {
			l := newLab(t, lan)
			base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
			l.base = base
			n := l.open(lan, l.dir)
			n.Start()
			l.until(0, events.Network, "lan", Up)
			l.must(n.Do(t.Context(), reconcile.FaultAct{Network: "lan",
				Fault: reconcile.Fault{Kind: "switch-stop", Of: "leaf-1"}, On: true}, 7))
			release, over := hinder(n.all["lan"]), make(chan struct{})
			go func() { defer close(over); n.Refail(t.Context(), nil) }()
			l.must(base.BlockUntil(1, patience))
			base.Advance(refailIn)
			l.until(0, events.NetworkRefused, "lan/switch-stop/leaf-1", reconcile.NoAnswer)
			release()
			<-over
		})
	}
}

// What a restore owes has its whole time, though the one before it was about to be given up.
func TestARestoreBeginsTheTimeAnew(t *testing.T) {
	l := newLab(t, lan)
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	l.base = base
	n := l.open(lan, l.dir)
	n.Start()
	l.until(0, events.Network, "lan", Up)
	i := n.all["lan"]
	owe := func(of string) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel() // it is owed all the same
		n.Refail(ctx, map[string]snapshot.Network{"lan": {Faults: []reconcile.Fault{{Kind: "switch-stop", Of: of}}}})
	}
	owe("leaf-8")
	l.must(base.BlockUntil(1, patience)) // it was tried for
	l.must(i.act(t.Context()))
	base.Advance(giveUp)
	owe("leaf-9")
	i.acted()
	from, over := base.Now(), make(chan struct{})
	close(over)
	defer ticks(t, base, n, over)()
	l.until(0, events.NetworkRefused, "lan/switch-stop/leaf-9", reconcile.NoSwitch)
	if took := base.Now().Sub(from); took < giveUp {
		t.Errorf("it was given up after %v", took)
	}
}

// A network that hangs does not have a snapshot save another while that may change, nor wait for each that hangs in turn.
func TestANetworkThatHangsIsSavedUnheldAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := newLab(t, `networks:
  a: {nvlink: {primary: host-1}}
  b: {nvlink: {primary: host-2}}
  c: {nvlink: {primary: leaf-1}}`)
		changes := func(name string) bool {
			ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
			defer cancel()
			let, err := n.all[name].Hold(ctx)
			if err == nil {
				let()
			}
			return err == nil
		}
		for _, name := range []string{"a", "b"} {
			release, err := n.all[name].Hold(t.Context())
			n.must(err)
			defer release()
		}
		for range 20 { // one that is asked for with a context that has ended is held now and then
			from := time.Now()
			release := n.hold()
			if took := time.Since(from); took != holding {
				t.Errorf("two that hang take %v, want %v", took, holding)
			}
			if changes("c") {
				t.Error("one that is free changes while it is saved")
			}
			release()
			if !changes("c") {
				t.Error("it is held after that")
			}
		}
	})
}

// A round of the faults that is under way as another restore comes leaves alone what that one owes.
func TestARestoreDuringARoundOfTheOneBefore(t *testing.T) {
	l := newLab(t, lan)
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	l.base = base
	n := l.open(lan, l.dir)
	n.Start()
	l.until(0, events.Network, "lan", Up)
	i := n.all["lan"]
	l.must(i.act(t.Context())) // so the test does the round, and not the network's follower
	defer i.acted()
	owe := func(of string) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel() // it is owed all the same
		n.owe(ctx, i, []reconcile.Fault{{Kind: "switch-stop", Of: of}})
	}
	owe("leaf-1")
	i.telling.Lock() // which a fault that is made waits for
	owes := make(chan bool, 1)
	go func() { owes <- n.pay(t.Context(), i) }()
	err := base.BlockUntil(1, patience)
	owe("leaf-9")
	during := len(owes) == 0
	i.telling.Unlock()
	l.must(err)
	if again := <-owes; !again || !during {
		t.Errorf("the round was under way: %v, and there is another: %v", during, again)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	want := []owed{{Fault: fabric.Fault{Kind: "switch-stop", Of: "leaf-9"}}}
	if i.debt == nil || !reflect.DeepEqual(i.debt.faults, want) {
		t.Errorf("it owes %+v, want %+v", i.debt, want)
	}
}

// A snapshot waits for a change that a client has under way, and not for ever.
func TestSaveWaitsForAChange(t *testing.T) {
	l := newLab(t, lan)
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	l.base = base
	n := l.open(both, t.TempDir())
	release, err := n.all["nvl"].Hold(t.Context())
	l.must(err)
	for _, end := range []func(){func() { base.Advance(holding) }, release} {
		saved := make(chan map[string]snapshot.Network, 1)
		go func() { saved <- n.Save() }()
		l.must(base.BlockUntil(1, patience))
		if len(saved) != 0 {
			t.Error("it does not wait")
		}
		end()
		if got := <-saved; !strings.Contains(got["nvl"].State, "nvlink/leaf-1") {
			t.Errorf("it is %+v", got)
		}
	}
	let, err := n.all["nvl"].Hold(t.Context())
	l.must(err) // a snapshot lets go of it
	let()
}
