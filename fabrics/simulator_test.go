// SPDX-License-Identifier: BSD-3-Clause

package fabrics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/fabricapi/fake"
	"github.com/sineferro/libhootl/api/client"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/parliament/events"
	"github.com/sineferro/parliament/internal/beside"
	"github.com/sineferro/parliament/reconcile"
	"github.com/sineferro/parliament/snapshot"
)

// flightpathEnv names the program of a flightpath, for the tests with a real one beside the site.
const flightpathEnv = "PARLIAMENT_FLIGHTPATH"

// form is one that runs a network over the two cables of Ethernet of a lab.
type form struct {
	network   string // as it calls it
	fault     reconcile.Fault
	snapshots bool
	open      func(*testing.T) *lab
}

var forms = map[string]form{
	"embedded": {"lan", reconcile.Fault{Kind: "switch-stop", Of: "leaf-1"}, true, func(t *testing.T) *lab {
		return newLab(t, lan)
	}},
	"a flightpath beside": {"lan", reconcile.Fault{Kind: "switch-stop", Of: "leaf-1"}, true, func(t *testing.T) *lab {
		program := os.Getenv(flightpathEnv)
		if program == "" {
			t.Skip(flightpathEnv + " names no flightpath")
		}
		l := bareLab(t)
		address, token := l.serve(program)
		l.Networks = l.run(l.besides(address, token), l.dir)
		return l
	}},
	"the fake": {fake.Network, reconcile.Fault{Kind: "api-down"}, true, func(t *testing.T) *lab {
		return fakeLab(t, false).lab
	}},
	"a strange fake": {fake.Network, reconcile.Fault{Kind: "api-down"}, false, func(t *testing.T) *lab {
		return fakeLab(t, true).lab
	}},
}

const theToken = "a-token-of-the-test-that-is-long-enough"

// besides is the networks' file for a flightpath beside the site.
func (l *lab) besides(address, token string) *Config {
	l.Helper()
	l.must(os.WriteFile(filepath.Join(l.dir, "token"), []byte(token), 0o600))
	return parsed(l.T, "restart: 0s\nflightpath: {address: '"+address+"', tokenFile: token}", l.dir)
}

// labLAN is the cables of Ethernet in labSite, as flightpath has a network.
const labLAN = `apiVersion: flightpath/v0
kind: Network
technology: Ethernet 25
lanes: 1
shape: fat-tree
blocking: "1:1"
adapters: [{plane: 1}]
hosts: {"host-{1..2}": {}}
switches: {leaf-1: {level: 1, plane: 1, ports: 64, hosts: 64}}
cables: [{a: "host-{1..2}/eth0", b: "leaf-1/swp{1..2}"}]
`

// serve runs a real flightpath, and gives its address and its token.
func (l *lab) serve(program string) (address, token string) {
	l.Helper()
	file, dir, socket := filepath.Join(l.dir, "lan.yaml"), filepath.Join(l.dir, "fp"), filepath.Join(l.dir, "fp.sock")
	l.must(os.WriteFile(file, []byte(labLAN), 0o600))
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, program, "serve", file, "--driven", "--listen", "unix:"+socket, "--dir", dir)
	var said strings.Builder
	cmd.Stderr, cmd.WaitDelay = &said, patience
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	out, err := cmd.StdoutPipe()
	l.must(err)
	l.must(cmd.Start())
	l.Cleanup(func() { cancel(); cmd.Wait() })
	if n, _ := out.Read(make([]byte, 1)); n == 0 { // it prints a line once it serves
		cmd.Wait()
		l.Fatalf("flightpath does not serve: %s", said.String())
	}
	go io.Copy(io.Discard, out)
	b, err := os.ReadFile(filepath.Join(dir, "token"))
	l.must(err)
	return "unix:" + socket, strings.TrimSpace(string(b))
}

// faked is a lab with the fake of flightpath beside it, which can be taken away.
type faked struct {
	*lab
	server *httptest.Server

	mu sync.Mutex
	is http.Handler
}

// clock20 is the wall's, twenty times as fast, so that limits that are for people are short.
func clock20() clock.Clock {
	c := clock.NewScaled(nil)
	c.SetScale(20)
	return c
}

func newFake(t *testing.T, strange, driven bool, cables ...[2]string) http.Handler {
	t.Helper()
	s, err := fake.New(fake.Config{Driven: driven, Strange: strange, Cables: cables})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var lanCables = [][2]string{{"host-1/eth0", "leaf-1/swp1"}, {"host-2/eth0", "leaf-1/swp2"}}

func fakeLab(t *testing.T, strange bool) *faked {
	return fakedBy(t, newFake(t, strange, true, lanCables...))
}

func fakedBy(t *testing.T, is http.Handler) *faked {
	t.Helper()
	f := &faked{lab: bareLab(t), is: is}
	f.base = clock20()
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		is := f.is
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+theToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if q := r.URL.Query(); q.Get("wait") != "" && q.Get("wait") != "0s" { // which is of the wall's time
			q.Set("wait", "1s")
			r.URL.RawQuery = q.Encode()
		}
		is.ServeHTTP(w, r)
	}))
	t.Cleanup(f.server.Close)
	f.Networks = f.run(f.besides(f.server.URL, theToken), f.dir)
	return f
}

// become has another handler answer from now on.
func (f *faked) become(is http.Handler) {
	f.mu.Lock()
	f.is = is
	f.mu.Unlock()
	f.server.CloseClientConnections()
}

// gone ends the connection, as nobody is there.
var gone = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })

// eventually looks at every change of the networks until something is so.
func (l *lab) eventually(what string, is func() bool) {
	l.Helper()
	ctx, cancel := context.WithTimeout(l.Context(), patience)
	defer cancel()
	for {
		l.Networks.mu.Lock()
		changed := l.Networks.changed
		l.Networks.mu.Unlock()
		if is() {
			return
		}
		select {
		case <-changed:
		case <-time.After(10 * time.Millisecond): // what the simulator alone knows
		case <-ctx.Done():
			l.Fatalf("never %s: %+v", what, l.Status())
		}
	}
}

// down is whether what runs the networks has a cable down.
func (l *lab) down(a string) bool {
	sim, err := l.simulator()
	if err != nil {
		return false
	}
	is, err := sim.Status(l.Context())
	if err != nil {
		return false
	}
	return slices.ContainsFunc(is.Facts.Links, func(l fabricapi.Link) bool { return l.A == a && !l.Up })
}

func (l *lab) pull(at int, out bool) {
	l.set(func(c *reconcile.Cables) {
		c.Links[at].Up, c.Links[at].Why = !out, nil
		if out {
			c.Links[at].Why = pulled
		}
	})
}

// One table for every form of what runs the networks, as nothing else here may depend on which it is.
func TestEveryFormRunsTheNetworks(t *testing.T) {
	for name, f := range forms {
		t.Run(name, func(t *testing.T) {
			l := f.open(t)
			l.Start()
			if f.snapshots { // the strange one never says that it is up
				l.eventually("up", func() bool { return l.Status()[f.network].Phase == Up })
			}
			if l.Status()[f.network].Phase == Unknown {
				t.Fatalf("it is %+v", l.Status())
			}

			l.pull(1, true)
			l.eventually("down", func() bool { return l.down("host-2/eth0") })
			l.pull(1, false)
			l.eventually("up again", func() bool { return !l.down("host-2/eth0") })

			since := l.log.Last()
			has := func() []reconcile.Fault { return l.Status()[f.network].Faults }
			l.must(l.on(f.network, f.fault.Kind, f.fault.Of, true))
			next := l.until(since, events.NetworkFault, f.fault.Key(f.network), "on")
			if e := l.log.After(next-1, 1).Events[0]; e.ActID != 7 {
				t.Errorf("the event is %+v", e)
			}
			if !slices.Equal(has(), []reconcile.Fault{f.fault}) {
				t.Errorf("the faults are %+v", has())
			}
			l.refused(l.on(f.network, "partition-lost", "0x1", true), reconcile.NoFault)

			part, err := l.Save(t.Context())
			if !f.snapshots {
				if err == nil || errors.Is(err, snapshot.ErrAway) {
					t.Errorf("a snapshot that is refused gives %v", err)
				}
			} else if err != nil {
				t.Errorf("a snapshot gives %v", err)
			}
			l.must(l.on(f.network, f.fault.Kind, f.fault.Of, false))
			l.until(next, events.NetworkFault, f.fault.Key(f.network), "off")
			if f.snapshots {
				l.must(l.Suits(t.Context(), part, nil))
				l.must(l.Become(t.Context(), part))
				l.eventually("as the snapshot", func() bool { return slices.Equal(has(), []reconcile.Fault{f.fault}) })
				l.must(l.Become(t.Context(), nil))
				l.eventually("without faults", func() bool { return len(has()) == 0 })
			}
			if err := l.Suits(t.Context(), []byte("no snapshot"), nil); err == nil || errors.Is(err, snapshot.ErrAway) {
				t.Errorf("what is no snapshot suits: %v", err)
			}
			left := []reconcile.Left{{}, {Network: &reconcile.FaultAct{Network: "wan", Fault: reconcile.Fault{Kind: "api-down"}}}}
			if err := l.Suits(t.Context(), nil, left); err != reconcile.ErrUnknown {
				t.Errorf("an act on a network that is not there suits: %v", err)
			}
		})
	}
}

// What is beside the site may go at any time. The site goes on, says why it does not know, and tells it all anew.
func TestAFlightpathThatIsLost(t *testing.T) {
	hangs := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) // else nobody hears that the client is gone
		<-r.Context().Done()
	})
	for name, c := range map[string]struct {
		is  func(*testing.T) http.Handler
		why string
	}{
		"gone":  {func(*testing.T) http.Handler { return gone }, beside.NoAnswer},
		"hangs": {func(*testing.T) http.Handler { return hangs }, beside.NoAnswer},
		"free":  {func(t *testing.T) http.Handler { return newFake(t, false, false, lanCables...) }, beside.Free},
		"a part of a split one": {func(t *testing.T) http.Handler {
			s, err := fake.New(fake.Config{Driven: true, Part: "spine", Cables: lanCables})
			if err != nil {
				t.Fatal(err)
			}
			return s
		}, beside.Split},
		"other site": {func(t *testing.T) http.Handler { return newFake(t, false, true, [2]string{"a/1", "b/1"}) },
			beside.OtherSite},
		"refuses": {func(*testing.T) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `{"reason": "moonlight"}`)
			})
		}, beside.Refused},
	} {
		t.Run(name, func(t *testing.T) {
			f := fakeLab(t, false)
			f.Start()
			f.must(f.on(fake.Network, "api-down", "", true))
			seq := f.log.Last()
			f.become(c.is(t))
			f.eventually("unknown", func() bool {
				s := f.Status()[fake.Network]
				return s.Phase == Unknown && s.Reason == c.why && s.Error != "" && len(s.Faults) == 1
			})
			f.until(seq, events.NetworkUnknown, "", "")
			if err := f.on(fake.Network, "api-down", "", false); err != ErrNoAnswer {
				t.Errorf("an act gives %v", err)
			}
			if _, err := f.Save(t.Context()); err != snapshot.ErrAway {
				t.Errorf("a snapshot gives %v", err)
			}
			if err := f.Suits(t.Context(), nil, nil); err != snapshot.ErrAway {
				t.Errorf("a restore gives %v", err)
			}
			f.pull(1, true) // while nobody hears of it
			seq = f.log.Last()

			f.become(newFake(t, false, true, lanCables...)) // another run, which has lost the fault
			f.until(seq, events.NetworkFault, fake.Network+"/api-down", "off")
			f.eventually("up, with the cable out", func() bool {
				return f.Status()[fake.Network].Phase == Up && f.down("host-2/eth0")
			})
			if doubts, _ := f.log.Doubts(); !slices.Contains(doubts, events.NetworkUnknown) {
				t.Errorf("the run is doubted for %q", doubts)
			}
		})
	}
}

// Another who tells the flightpath something has the numbers be wrong, and the site's facts win.
func TestOutOfStep(t *testing.T) {
	f := fakeLab(t, false)
	other, err := fabricapi.Dial(f.server.URL, func() string { return theToken }, nil)
	f.must(err)
	_, err = other.SetFacts(t.Context(), fabricapi.SetFacts{Number: 99})
	no, is := errors.AsType[*client.Refusal](err)
	if !is {
		t.Fatal(err)
	}
	state := f.sent
	state.Links = slices.Clone(state.Links)
	state.Links[0].Out = true
	_, err = other.SetFacts(t.Context(), fabricapi.SetFacts{Number: no.Expected, State: state})
	f.must(err)
	f.pull(1, true)
	f.until(0, events.NetworkUnknown, "", beside.OutOfStep)
	f.eventually("as the site is", func() bool { return f.down("host-2/eth0") && !f.down("host-1/eth0") })
}

// A flightpath that is not there as the site starts is waited for.
func TestAFlightpathThatComesLate(t *testing.T) {
	f := fakedBy(t, gone)
	if s := f.Status()["lan"]; s.Phase != Unknown || s.Reason != beside.NoAnswer || s.Kind != Ethernet {
		t.Errorf("before it is there it is %+v", f.Status())
	}
	f.Start()
	f.become(newFake(t, false, true, lanCables...))
	f.eventually("up", func() bool { return f.Status()[fake.Network].Phase == Up })
}

// Each reason is told once, however often it is asked again meanwhile.
func TestEachReasonIsToldOnce(t *testing.T) {
	f := fakedBy(t, gone)
	f.become(newFake(t, false, false, lanCables...))
	next := f.until(0, events.NetworkUnknown, "", beside.Free)
	if evs := f.log.After(0, 100).Events; next != 2 || evs[0].Value != beside.NoAnswer {
		t.Errorf("it is told of as %+v", evs)
	}
}

// One that began anew between two questions, with no connection lost, knows nothing of the site.
func TestAFlightpathThatBeganAnew(t *testing.T) {
	f := fakeLab(t, false) // where nothing has happened, so the numbers of both are the same
	is := newFake(t, false, true, lanCables...)
	f.mu.Lock()
	f.is = is
	f.mu.Unlock()
	f.until(0, events.NetworkUnknown, "", beside.OutOfStep)
	f.pull(1, true)
	f.eventually("down", func() bool { return f.down("host-2/eth0") })
}

// recording is a simulator that notes what it is asked.
type recording struct {
	simulator
	asked []string
}

func (r *recording) SetFacts(ctx context.Context, s fabricapi.SetFacts) (fabricapi.Set, error) {
	r.asked = append(r.asked, "facts")
	return r.simulator.SetFacts(ctx, s)
}

func (r *recording) Hold(ctx context.Context) (fabricapi.Hold, error) {
	r.asked = append(r.asked, "hold")
	return r.simulator.Hold(ctx)
}

func (r *recording) Release(ctx context.Context, hold string) error {
	r.asked = append(r.asked, "release")
	return r.simulator.Release(ctx, hold)
}

func (r *recording) Snapshot(ctx context.Context, hold string) (fabricapi.Snapshot, error) {
	r.asked = append(r.asked, "snapshot")
	return r.simulator.Snapshot(ctx, hold)
}

func (r *recording) Restore(ctx context.Context, b []byte) ([]string, error) {
	r.asked = append(r.asked, "restore")
	return r.simulator.Restore(ctx, b)
}

// The facts are sent where they changed, and before whatever goes by them.
func TestWhatIsAskedInWhichOrder(t *testing.T) {
	a := newAlone(t, lan)
	r := &recording{simulator: a.embedded}
	a.now = r
	check := func(what string, want ...string) {
		t.Helper()
		if !slices.Equal(r.asked, want) {
			t.Errorf("%s it is asked for %q, want %q", what, r.asked, want)
		}
		r.asked = nil
	}
	a.set(func(c *reconcile.Cables) { c.Links[3].Loss = .5 })
	a.must(a.send(t.Context(), r, false))
	check("after a change of a cable that it does not have")
	a.pull(1, true)
	part, err := a.Save(t.Context())
	a.must(err)
	check("for a snapshot", "facts", "hold", "snapshot", "release")
	a.pull(1, false)
	a.must(a.Become(t.Context(), part))
	check("for a restore", "facts", "restore")
}

// refusing is a simulator whose network stays down, as its start is refused.
type refusing struct {
	simulator
	starts chan struct{}
}

func (r *refusing) Start(context.Context, string) error {
	r.starts <- struct{}{}
	return no("moonlight")
}

// A start that is refused is asked for again after a pause, and not at once.
func TestAStartThatIsRefused(t *testing.T) {
	a := newAlone(t, lan)
	r := &refusing{a.embedded, make(chan struct{}, 9)}
	a.Networks.Start()
	ctx, cancel := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { defer close(over); a.revive(ctx, r) }()
	<-r.starts
	from := a.base.Now()
	for len(r.starts) == 0 {
		a.must(a.base.BlockUntil(1, patience)) // the pause, or the limit of a question
		a.base.Advance(pausing / 10)
	}
	if took := a.base.Now().Sub(from); took < pausing {
		t.Errorf("it was asked again after %v", took)
	}
	cancel()
	<-over
}

// A simulator may refuse the site's time. Its networks go on, and each says so.
func TestATimeThatIsRefused(t *testing.T) {
	f := fakeLab(t, true)
	for _, fast := range []bool{true, false} {
		f.time.fast.Store(fast)
		f.until(0, events.NetworkTrouble, fake.Network, onOff(fast))
		if s := f.Status()[fake.Network]; (s.Trouble != "") != fast || s.Phase == Unknown {
			t.Errorf("at another scale, %v, it is %+v", fast, s)
		}
	}
}

// The site is a snapshot by the time that its networks are to be, so where they are not that is told.
func TestNetworksThatDoNotBecomeASnapshot(t *testing.T) {
	f := fakeLab(t, false)
	part, err := f.Save(t.Context())
	f.must(err)
	f.become(gone)
	if f.Become(t.Context(), part) == nil {
		t.Error("nothing says so")
	}
	f.until(0, events.NetworkUnknown, "", snapshot.HalfRestored)
}

// hanging is a simulator that takes facts only once goes is closed.
type hanging struct {
	simulator
	in   chan struct{}
	goes chan struct{}
}

func (h *hanging) SetFacts(ctx context.Context, f fabricapi.SetFacts) (fabricapi.Set, error) {
	h.in <- struct{}{}
	select {
	case <-h.goes:
		return h.simulator.SetFacts(ctx, f)
	case <-ctx.Done():
		return fabricapi.Set{}, ctx.Err()
	}
}

// Facts that hang hold up neither a snapshot nor a restore for longer than these have, and come all the same.
func TestFactsThatHang(t *testing.T) {
	for name, call := range map[string]func(*alone, context.Context) error{
		"before a snapshot": func(a *alone, ctx context.Context) error { return a.Ready(ctx) },
		"in a restore":      func(a *alone, ctx context.Context) error { return a.Become(ctx, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			a := newAlone(t, lan)
			h := &hanging{a.embedded, make(chan struct{}, 1), make(chan struct{})}
			a.now = h
			a.pull(1, true)
			ctx, cancel := context.WithCancel(t.Context())
			over := make(chan error, 1)
			go func() { over <- call(a, ctx) }()
			<-h.in
			cancel()
			if err := <-over; !errors.Is(err, context.Canceled) {
				t.Errorf("it gives %v", err)
			}
			close(h.goes)
			a.must(a.send(t.Context(), h, false)) // after that one, and has nothing more to say
			if len(h.in) > 0 {
				t.Error("the facts are told twice")
			}
		})
	}
}
