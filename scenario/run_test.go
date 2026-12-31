// SPDX-License-Identifier: BSD-3-Clause

package scenario

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/tyto/nodeapi"
	"github.com/sineferro/tyto/nodeapi/fake"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/parliament/events"
)

// holds checks a key of a node's machine.
func (d *demo) holds(name, key, want string) {
	d.t.Helper()
	m, err := d.nodes[name].Machine(d.t.Context())
	if got := m.State[key].Text; err != nil || got != want {
		d.t.Errorf("%s has %s %q (%v), want %q", name, key, got, err, want)
	}
}

func TestScenarios(t *testing.T) {
	for name, least := range map[string]time.Duration{"cold-start": 120 * time.Second, "wrong-order": 120 * time.Second} {
		t.Run(name, func(t *testing.T) {
			text, err := os.ReadFile("testdata/" + name + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			d := newDemo(t)
			d.takes = 20 * time.Millisecond
			if err := d.run(string(text)); err != nil {
				t.Fatal(err)
			}
			for _, n := range []string{"tray-1", "tray-2", "sw-1"} {
				d.holds(n, fake.HostPower, "on")
			}
			d.holds("tray-2", "nv0.link-width", "2")
			if took := d.now().Sub(epoch); took < least {
				t.Errorf("it took %v of site time, less than the %v that AC was off and the BMCs took", took, least)
			}
		})
	}
}

// failing is steps that are run on a new site, and the Failure that ends the run.
type failing struct {
	name        string
	step        int
	err         error
	wanted, had string
	prepare     func(*demo)
	rows        []string
}

func (c failing) check(t *testing.T) {
	d := newDemo(t)
	if c.prepare != nil {
		c.prepare(d)
	}
	err := d.run(steps(c.rows...))
	var f *Failure
	if !errors.As(err, &f) {
		t.Fatalf("got %v, want a failure", err)
	}
	if f.Step != c.step || !errors.Is(err, c.err) || f.Wanted != c.wanted || f.Had != c.had {
		t.Errorf("got step %d: %v\nwant step %d: %v: wanted %s, had %s", f.Step, err, c.step, c.err, c.wanted, c.had)
	}
}

func TestStepsFail(t *testing.T) {
	const ok = "facts-path: {path: cartridge-1, out: false}"
	dark := []string{"{name: off, facts-feed: {feed: \"whip-{1..2}\", on: false}}"}
	cases := []failing{
		{"an act that is refused", 1, ErrRefused, "facts-feed whip-9 done", "invalid", nil,
			[]string{ok, "facts-feed: {feed: whip-9, on: false}"}},
		{"a fault where no network runs", 0, ErrRefused, "networks-fault leaf-1 done", "invalid", nil,
			[]string{"networks-fault: {network: lan, kind: switch-stop, of: leaf-1, on: true}"}},
		{"a fault that the network refuses at its instant", 0, ErrRefused, "networks-fault leaf-3 done", "no-switch",
			func(d *demo) { d.switches = []string{"leaf-1", "leaf-2"} },
			[]string{`networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..4}", on: true}`}},
		{"a fault of which the events are lost", 0, ErrCannotTell, "every event since the act", "some lost",
			func(d *demo) { d.switches, d.drop = []string{"leaf-1", "leaf-2"}, 1<<40 },
			[]string{`networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..2}", on: true}`}},
		{"an act refused for another reason", 0, ErrRefused, "facts-feed whip-9 refused: past", "invalid", nil,
			[]string{"facts-feed: {feed: whip-9, on: false, expect: {refused: past}}"}},
		{"an act that should be refused", 0, ErrUnmet, "facts-feed whip-1 refused: past", "it done", nil,
			[]string{"facts-feed: {feed: whip-1, on: false, expect: {refused: past}}"}},
		{"one refused of several", 0, ErrRefused, "facts-feed whip-3 done", "invalid", nil,
			[]string{`facts-feed: {feed: "whip-{2..3}", on: false}`}},
		{"a node's refusal", 0, ErrRefused, "tray-1: machine-button done", "invalid", nil,
			[]string{`operator: {enclosure: "tray-{1..2}", act: machine-button, body: {computer: x}}`}},
		{"a node that should refuse", 0, ErrUnmet, "tray-1: machine-button refused: invalid", "it done", nil,
			[]string{`operator: {enclosure: tray-1, act: machine-button, body: {computer: host}, expect: {refused: invalid}}`}},
		{"an act that no node has", 0, ErrRefused, "tray-1: bang done", "no-act", nil,
			[]string{"operator: {enclosure: tray-1, act: bang}"}},
		{"what the site does itself", 0, ErrRefused, "machine-ac-loss done", "site-holds at tray-1: facts/enclosure", nil,
			[]string{"operator: {enclosure: tray-1, act: machine-ac-loss, body: {feed: feed-a}}"}},
		{"what another enclosure holds", 0, ErrRefused, "machine-choose done", "held-by-another at tray-1, held by sw-1", nil,
			[]string{"operator: {enclosure: tray-1, act: machine-choose, body: {component: slot}}"}},
		{"what the site does itself, for another reason", 0, ErrRefused, "machine-ac-loss refused: invalid", "site-holds", nil,
			[]string{"operator: {enclosure: tray-1, act: machine-ac-loss, body: {feed: feed-a}, expect: {refused: invalid}}"}},
		{"a node with no answer", 0, ErrNoAnswer, "tray-1: bang done", "no-answer", func(d *demo) { d.nodes["tray-1"].Silence() },
			[]string{"operator: {enclosure: tray-1, act: bang}"}},
		{"another value in an answer", 0, ErrUnmet, `tray-1: GET /redfish/v1/Systems/host: /PowerState is "Off"`, "another value",
			nil,
			[]string{"request: {enclosure: tray-1, path: /redfish/v1/Systems/host, expect: {at: {/PowerState: \"Off\"}}}"}},
		{"no value in an answer", 0, ErrUnmet, `tray-1: GET /redfish/v1/Systems/host: /Links/1 is "a"`, "no such member", nil,
			[]string{"request: {enclosure: tray-1, path: /redfish/v1/Systems/host, expect: {at: {/Links/1: a}}}"}},
		{"a padded index in an answer", 0, ErrUnmet, `tray-1: GET /redfish/v1/Systems/host: /Links/00 is "a"`, "no such member",
			nil,
			[]string{"request: {enclosure: tray-1, path: /redfish/v1/Systems/host, expect: {at: {/Links/00: a}}}"}},
		{"another status", 0, ErrUnmet, "tray-1: GET /nowhere: a status of 2xx", "404", nil,
			[]string{"request: {enclosure: tray-1, path: /nowhere, expect: {at: {/error: x}}}"}},
		{"a status of 3xx", 0, ErrUnmet, "tray-1: GET /redfish/v1/elsewhere: a status of 2xx", "304", nil,
			[]string{"request: {enclosure: tray-1, path: /redfish/v1/elsewhere, expect: {at: {/error: x}}}"}},
		{"not the status asked for", 0, ErrUnmet, "tray-1: GET /redfish/v1: status 404", "200", nil,
			[]string{"request: {enclosure: tray-1, path: /redfish/v1, expect: {status: 404}}"}},
		{"a request that nobody answers", 1, ErrNoAnswer, "tray-1: GET /redfish/v1: a status of 2xx", "none", nil,
			append(dark, "request: {enclosure: tray-1, path: /redfish/v1}")},
		{"an answer where none should come", 0, ErrUnmet, "tray-1: no answer", "status 200", nil,
			[]string{`no-answer: {enclosure: "tray-{1..2}"}`}},
		{"a scale that a node refuses", 0, ErrRefused, "scale 60",
			"scale-refused at sw-1: host-vm-clock, sw-2: host-vm-clock", nil,
			[]string{"clock-scale: {scale: 60}"}},
		{"a name that the site lacks, before any step", 1, ErrName, "tray-3", "no such enclosure", func(d *demo) {
			d.t.Cleanup(func() {
				if len(d.acted) != 0 {
					d.t.Error("a step was done first")
				}
			})
		},
			[]string{"facts-feed: {feed: whip-1, on: false}", "no-answer: {enclosure: tray-3}"}},
		{"a dark BMC that nobody knows, before any step", 1, ErrNoBMC, "the address of tray-1", "none", nowhere,
			[]string{"facts-feed: {feed: whip-1, on: false}", "no-answer: {enclosure: tray-1}"}},
		{"a dark BMC at a wrong address, before any step", 1, ErrNoAnswer, "tray-1: an answer before the first step", "none",
			func(d *demo) {
				e := d.cfg.Enclosures["tray-1"]
				e.Redfish, e.Typed = "127.0.0.1:1", true
				d.cfg.Enclosures["tray-1"] = e
				d.t.Cleanup(func() {
					if len(d.acted) != 0 {
						d.t.Error("a step was done first")
					}
				})
			},
			[]string{"facts-feed: {feed: whip-1, on: false}", "no-answer: {enclosure: tray-1}"}},
		{"a request of a BMC that nobody knows", 0, ErrNoBMC, "the address of tray-1", "none", nowhere,
			[]string{"wait: {limit: 1s, request: {enclosure: tray-1, path: /redfish/v1}}"}},
		{"a request that needs a login that nobody knows", 0, ErrUnmet, "tray-1: GET /redfish/v1/Systems/host: a status of 2xx",
			"401", stranger, []string{"request: {enclosure: tray-1, path: /redfish/v1/Systems/host}"}},
		{"a run that is not valid", -1, ErrValidity, "valid", `["lost"]`, func(d *demo) { d.why = []string{"lost"} },
			[]string{ok}},
	}
	for _, c := range cases {
		t.Run(c.name, c.check)
	}
}

// nowhere has nobody know where the BMC of tray-1 is, and stranger how to log in there.
func nowhere(d *demo) {
	e := d.cfg.Enclosures["tray-1"]
	e.Redfish = ""
	d.cfg.Enclosures["tray-1"] = e
}

func stranger(d *demo) {
	e := d.cfg.Enclosures["tray-1"]
	e.User, e.Password = "", ""
	d.cfg.Enclosures["tray-1"] = e
}

// Without a login a request bears none, so that what a BMC tells anybody can be asked for.
func TestRequestWithoutALogin(t *testing.T) {
	r := &run{cfg: Config{Clock: clock.Real(), Enclosures: map[string]Enclosure{}}}
	bmc := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if login, has := r.Header["Authorization"]; has {
			t.Errorf("it bears %q", login)
		}
	}))
	defer bmc.Close()
	r.cfg.HTTP = bmc.Client()
	r.cfg.Enclosures["a"] = Enclosure{Redfish: bmc.Listener.Addr().String()}
	if err := (request{enclosures: []string{"a"}, method: "GET", path: "/redfish/v1"}).do(t.Context(), r); err != nil {
		t.Error(err)
	}
}

// bmcAt has the BMC of tray-1 at another address.
func (d *demo) bmcAt(address string) {
	e := d.cfg.Enclosures["tray-1"]
	e.Redfish = address
	d.cfg.Enclosures["tray-1"] = e
}

// The login and the body are for the BMC alone, and a redirect is an answer as any other.
func TestARedirectIsNotFollowed(t *testing.T) {
	d := newDemo(t)
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("it was followed, with the login %q", r.Header["Authorization"])
	}))
	defer other.Close()
	bmc := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	defer bmc.Close()
	d.bmcAt(bmc.Listener.Addr().String())
	err := d.run(steps("request: {enclosure: tray-1, method: POST, path: /x, body: {Password: x}, expect: {status: 307}}"))
	if err != nil {
		t.Error(err)
	}
	var f *Failure
	if err := d.run(steps("no-answer: {enclosure: tray-1}")); !errors.As(err, &f) || f.Err != ErrUnmet || f.Had != "status 307" {
		t.Errorf("a BMC that answers with a redirect is taken for a dark one: %v", err)
	}
}

// Parliament's address may be of something else, which is not to get the token sent on.
func TestParliamentsAnswers(t *testing.T) {
	for _, c := range []struct {
		name, had string
		err       error
		says      http.HandlerFunc
	}{
		{"a redirect", "none", ErrNoAnswer, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v0/clock" {
				http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
				return
			}
			t.Error("it was followed")
			io.WriteString(w, "{}")
		}},
		{"one of the largest site", "", nil, func(w http.ResponseWriter, _ *http.Request) {
			w.Write(append(bytes.Repeat([]byte(" "), 32<<20), "{}"...))
		}},
		{"one without end", "more than 64 MiB", ErrTooBig, func(w http.ResponseWriter, r *http.Request) {
			for r.Context().Err() == nil {
				w.Write(make([]byte, 1<<20))
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			api := httptest.NewServer(c.says)
			defer api.Close()
			client, err := dial(Config{Address: api.Listener.Addr().String(), Token: token, Clock: clock.Real()})
			if err != nil {
				t.Fatal(err)
			}
			err = client.get(t.Context(), "clock", nil, &struct{}{})
			var f *Failure
			if !errors.Is(err, c.err) || c.err != nil && (!errors.As(err, &f) || f.Had != c.had) {
				t.Errorf("got %v, want %v, had %s", err, c.err, c.had)
			}
		})
	}
}

// A BMC that is broken is none that is dark.
func TestNonsenseIsNoSilence(t *testing.T) {
	for _, c := range []struct {
		name string
		says func(net.Conn)
	}{
		{"text in place of TLS", func(c net.Conn) { io.WriteString(c, "a line of text\n") }},
		{"text in place of HTTP", func(c net.Conn) {
			own := httptest.NewUnstartedServer(nil)
			own.StartTLS()
			defer own.Close()
			io.WriteString(tls.Server(c, own.TLS), "a line of text\n")
		}},
		{"an end without a word", func(c net.Conn) { c.Read(make([]byte, 1024)) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDemo(t)
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				for {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					c.says(conn)
					// What is left unread would have the end be a reset.
					conn.(*net.TCPConn).CloseWrite()
					io.Copy(io.Discard, conn)
					conn.Close()
				}
			}()
			d.bmcAt(l.Addr().String())
			if err := d.run(steps("no-answer: {enclosure: tray-1}")); !errors.Is(err, ErrUnclear) {
				t.Errorf("got %v, want %v", err, ErrUnclear)
			}
		})
	}
}

// A BMC without power on the network of who asks is a host that cannot be reached, or is down. A network that cannot be
// reached is the asker's own fault.
func TestDarkByTheNetwork(t *testing.T) {
	for errno, want := range map[syscall.Errno]error{
		syscall.EHOSTUNREACH: nil, syscall.EHOSTDOWN: nil, syscall.ENETUNREACH: ErrUnclear,
	} {
		d := newDemo(t)
		fails := func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", errno)}
		}
		d.cfg.HTTP = &http.Client{Transport: &http.Transport{DialContext: fails}}
		if err := d.run(steps("no-answer: {enclosure: tray-1}")); !errors.Is(err, want) {
			t.Errorf("%v gave %v, want %v", errno, err, want)
		}
	}
}

func TestDark(t *testing.T) {
	d := newDemo(t)
	d.bmcAt("127.0.0.1:1") // a port that was free a moment ago may be another server's by now
	if err := d.run(steps("no-answer: {enclosure: tray-1}")); err != nil {
		t.Errorf("a connection that is refused: %v", err)
	}

	d = newDemo(t)
	asked := make(chan struct{})
	bmc := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(asked)
		<-r.Context().Done()
		panic(http.ErrAbortHandler) // to return would send a status, which may come before the asker has closed
	}))
	defer bmc.Close()
	d.bmcAt(bmc.Listener.Addr().String())
	ended := make(chan error)
	go func() { ended <- d.run(steps("no-answer: {enclosure: tray-1}")) }()
	<-asked
	d.clock.Advance(bmcTime)
	if err := <-ended; err != nil {
		t.Errorf("one that hangs: %v", err)
	}
}

// last is a step that always fails, so that what came before it is known to have been done and to have held.
const last = "clock-scale: {scale: 60}"

func TestStepsHold(t *testing.T) {
	cases := []struct{ name, row, fact string }{
		{"a refusal that is expected", "facts-feed: {feed: whip-9, on: false, expect: {refused: invalid}}", ""},
		{"a refusal by each of several", `facts-feed: {feed: "whip-{8..9}", on: false, expect: {refused: invalid}}`, ""},
		{"a node's refusal that is expected",
			`operator: {enclosure: "tray-{1..2}", act: machine-button, body: {computer: x}, expect: {refused: invalid}}`, ""},
		{"an act that the nodes lack", `operator: {enclosure: "tray-{1..2}", act: bang, expect: {refused: no-act}}`, ""},
		{"an act that the site does itself",
			"operator: {enclosure: sw-1, act: machine-ac-loss, body: {feed: feed-a}, expect: {refused: site-holds}}", ""},
		{"no answer that is expected", "operator: {enclosure: shelf-2, act: bang, expect: {refused: no-answer}}", ""},
		{"an act on nodes", `operator: {enclosure: "tray-{1..2}", act: machine-button, body: {computer: host}}`,
			"tray-2 machine-button "},
		{"values of every type", "request: {enclosure: tray-1, path: /redfish/v1/Systems/host, " +
			`expect: {status: 200, at: {/PowerState: "On", /Memory/Total~1GiB: 960, /Links/0: a, /AssetTag: null}}}`, ""},
		{"faults of a network", `networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..2}", on: true}`, ""},
		{"either end of a link", "wait: {limit: 1s, links: {tray-1/nv0: up, sw-1/p1: up}}", ""},
		{"a leak", "facts-leak: {place: tray-1, size: small}", "tray-1 leak small"},
		{"several leaks", `facts-leak: {place: "tray-{1..2}", size: small}`, "tray-2 leak small"},
		{"a bus", "facts-bus: {bus: busbar, broken: true}", " bus/busbar down"},
		{"an enclosure", "facts-enclosure: {enclosure: sw-1, out: true}", "sw-1 position out"},
		{"a path", "facts-path: {path: cartridge-1, out: true}", " path/cartridge-1 out"},
		{"a cable's loss", `facts-link: {link: "tray-{1..2}/nv0", loss: 0.5}`, " link/tray-2/nv0 up loss 0.5"},
		{"a cable's delay", "facts-link: {link: tray-1/nv0, delay: 5ms}", " link/tray-1/nv0 up delay 5ms"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDemo(t)
			d.switches = []string{"leaf-1", "leaf-2"}
			d.nodes["shelf-2"].Silence()
			var f *Failure
			if err := d.run(steps(c.row, last)); !errors.As(err, &f) || f.Step != 1 {
				t.Errorf("got %v, want only the last step to fail", err)
			}
			var facts []string
			evs := d.log.After(0, 1000).Events
			for _, e := range evs {
				fact := e.Enclosure + " " + e.Key + " " + e.Value
				if e.Loss != 0 {
					fact += fmt.Sprint(" loss ", e.Loss)
				}
				if e.Delay.Duration != 0 {
					fact += fmt.Sprint(" delay ", e.Delay)
				}
				facts = append(facts, fact)
			}
			if c.fact != "" && !slices.Contains(facts, c.fact) {
				t.Errorf("the facts that changed are %q, want %q among them", facts, c.fact)
			}
		})
	}
}

func TestRedfishWrites(t *testing.T) {
	d := newDemo(t)
	err := d.run(steps(`request: {enclosure: "tray-{1..2}", method: POST, ` +
		`path: /redfish/v1/Systems/host/Actions/ComputerSystem.Reset, body: {ResetType: ForceOff}, expect: {status: 204}}`))
	if err != nil {
		t.Fatal(err)
	}
	d.holds("tray-1", fake.HostPower, "off")
	d.holds("tray-2", fake.HostPower, "off")
}

// TestSeveralActsAreOneInstant also has the step end only once they are done.
func TestSeveralActsAreOneInstant(t *testing.T) {
	for _, c := range []struct {
		name  string
		scale float64
		row   string
		at    time.Duration // where it is known
		// Time that passes between two requests tells one instant from two acts that are each done now.
		takes time.Duration
	}{
		{"now", 10, `facts-feed: {feed: "whip-{1..2}", on: false}`, 0, 5 * time.Millisecond},
		{"paused", 0, `facts-feed: {feed: "whip-{1..2}", on: false}`, 0, 5 * time.Millisecond},
		{"leaks", 10, `facts-leak: {place: "tray-{1..2}", size: small}`, 0, 5 * time.Millisecond},
		{"later", 1, `facts-feed: {feed: "whip-{1..2}", on: false, after: 30s}`, 30 * time.Second, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDemo(t)
			d.setScale(c.scale)
			d.takes = c.takes
			if err := d.run(steps(c.row)); err != nil {
				t.Fatal(err)
			}
			if c.at != 0 {
				if len(d.waiting) != 2 || !d.waiting[0].At.Equal(epoch.Add(c.at)) || !d.waiting[1].At.Equal(d.waiting[0].At) {
					t.Errorf("waiting are %+v, want both at %v", d.waiting, c.at)
				}
				return
			}
			var off []time.Time
			evs := d.log.After(0, 1000).Events
			for _, e := range evs {
				if strings.HasPrefix(e.Key, "feed/whip-") || e.Key == "leak" {
					off = append(off, e.At)
				}
			}
			if len(off) != 2 || !off[0].Equal(off[1]) {
				t.Errorf("the feeds went off at %v, want one instant for both", off)
			}
		})
	}
}

// Parliament needs more time for all of them than is left until the instant that is tried first.
func TestManyActsAreOneInstantHoweverSlow(t *testing.T) {
	d := newDemo(t)
	d.takes = 10 * time.Millisecond
	for i := range 90 {
		d.switches = append(d.switches, fmt.Sprint("leaf-", i))
	}
	if err := d.run(steps(`networks-fault: {network: lan, kind: switch-stop, of: "leaf-{0..89}", on: true}`)); err != nil {
		t.Fatal(err)
	}
	of := map[string]bool{}
	for _, w := range d.made {
		of[w.Fault.Of] = true
		if !w.At.Equal(d.made[0].At) {
			t.Errorf("%s was at %v and not at %v", w.Fault.Of, w.At, d.made[0].At)
		}
	}
	if len(d.made) != 90 || len(of) != 90 {
		t.Errorf("there were %d faults of %d switches, want one of each of 90", len(d.made), len(of))
	}
}

// late has the add of that number, from 1, reach parliament late.
func late(number int, by time.Duration) func(*demo) {
	return func(d *demo) {
		d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/schedule/add") {
				if number--; number == 0 {
					d.clock.Advance(by)
				}
			}
			return false
		}
	}
}

// What parliament refuses as past was not done, so a later instant is tried.
func TestActsThatComeAfterTheirInstantAreAskedForAnew(t *testing.T) {
	d := newDemo(t)
	late(1, 700*time.Millisecond)(d)
	if err := d.run(steps(`facts-leak: {place: "tray-{1..2}", size: small}`)); err != nil {
		t.Fatal(err)
	}
	var at []time.Time
	evs := d.log.After(0, 1000).Events
	for _, e := range evs {
		if e.Key == "leak" {
			at = append(at, e.At)
		}
	}
	if len(at) != 2 || !at[0].Equal(at[1]) {
		t.Errorf("the leaks were at %v, want one instant for both", at)
	}
}

// Parliament does an act that comes within the lead at once, and so after the instant of the others.
func TestActsOfTwoInstantsFail(t *testing.T) {
	d := newDemo(t)
	late(2, 550*time.Millisecond)(d)
	err := d.run(steps(`facts-leak: {place: "tray-{1..2}", size: small}`))
	var f *Failure
	if !errors.As(err, &f) || f.Err != ErrInstant || f.Had != "it done" {
		t.Errorf("got %v, want %v", err, ErrInstant)
	}
	if len(d.waiting) != 0 {
		t.Errorf("there still waits %+v", d.waiting)
	}
}

// A network may take its time from the instant on until it gives up.
func TestAnActMayTakeLong(t *testing.T) {
	d := newDemo(t)
	d.switches, d.lingers = []string{"leaf-1", "leaf-2"}, 15*time.Second
	if err := d.run(steps(`networks-fault: {network: lan, kind: switch-stop, of: "leaf-{1..2}", on: true}`)); err != nil {
		t.Error(err)
	}
}

// Several acts that are to be refused have no instant to name, as the refusal may be of that.
func TestSeveralRefusedActsNameNoInstant(t *testing.T) {
	d := newDemo(t)
	bodies := make(chan string, 2)
	d.intercept = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodPost {
			return false
		}
		text, _ := io.ReadAll(r.Body)
		bodies <- string(text)
		answer(w, 400, map[string]any{"reason": "invalid"})
		return true
	}
	if err := d.run(steps(`facts-feed: {feed: "whip-{8..9}", on: false, expect: {refused: invalid}}`)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if text := <-bodies; strings.Contains(text, `"at"`) {
			t.Errorf("an act was asked for with %s", text)
		}
	}
}

func TestOneActLater(t *testing.T) {
	d := newDemo(t)
	if err := d.run(steps("facts-feed: {feed: whip-1, on: false, after: 30s}")); err != nil {
		t.Fatal(err)
	}
	if len(d.waiting) != 1 || !d.waiting[0].At.Equal(epoch.Add(30*time.Second)) {
		t.Errorf("waiting is %+v, want one at 30 s", d.waiting)
	}
}

func TestWaitsEnd(t *testing.T) {
	const wait = `wait: {limit: 1h, status: {/facts/feeds/whip-1/on: false}}`
	const on, isOn = "/facts/feeds/whip-1/on is false", "true"
	cases := []failing{
		{"at the limit", 1, ErrLimit, on, isOn, nil,
			[]string{"clock-scale: {scale: 10}", `wait: {limit: 1m, status: {/facts/feeds/whip-1/on: false}}`}},
		{"with a member that is not there", 0, ErrLimit, `/facts/leaks/r1 is "small"`, "no such member", nil,
			[]string{"wait: {limit: 1s, status: {/facts/leaks/r1: small}}"}},
		{"with a value that is no scalar", 0, ErrLimit, `/facts/feeds is "small"`, "an object", nil,
			[]string{"wait: {limit: 1s, status: {/facts/feeds: small}}"}},
		{"with a link down", 1, ErrLimit, "link tray-1/nv0 up", "it down: sw-1 no-power", nil,
			[]string{"operator: {enclosure: sw-1, act: machine-button, body: {computer: host}}",
				`wait: {limit: 1s, links: {"tray-{1..2}/nv0": up}}`}},
		{"with a link that is not there", 0, ErrLimit, "link a/b down", "no such link", nil,
			[]string{"wait: {limit: 1s, links: {a/b: down}}"}},
		{"with another text in a machine", 0, ErrLimit, `tray-1: host.power is "off"`, "another text", nil,
			[]string{`wait: {limit: 1s, machine: {enclosure: "tray-{1..2}", keys: {host.power: "off"}}}`}},
		{"with a key that cannot be read", 0, ErrLimit, `tray-1: q is "x"`, "it cannot be read",
			func(d *demo) { d.nodes["tray-1"].Set("q", nodeapi.Value{Text: "x", Validity: "stale"}) },
			[]string{`wait: {limit: 1s, machine: {enclosure: tray-1, keys: {q: x}}}`}},
		{"with a key that is not there", 0, ErrLimit, `tray-1: q is "x"`, "no such key", nil,
			[]string{`wait: {limit: 1s, machine: {enclosure: tray-1, keys: {q: x}}}`}},
		{"with a node that is silent", 0, ErrLimit, "tray-1: its machine", "no-answer",
			func(d *demo) { d.nodes["tray-1"].Silence() },
			[]string{`wait: {limit: 1s, machine: {enclosure: tray-1, keys: {q: x}}}`}},
		{"with a BMC that is dark", 1, ErrLimit, "tray-1: GET /redfish/v1: a status of 2xx", "none", nil,
			[]string{"facts-enclosure: {enclosure: tray-1, out: true}",
				"wait: {limit: 1s, request: {enclosure: tray-1, path: /redfish/v1}}"}},
		{"in a pause", 1, ErrPaused, on, isOn, nil,
			[]string{"clock-scale: {scale: 0}", wait}},
		{"at somebody else's scale", 1, ErrScale, "scale 10", "scale 1", onWait(func(d *demo) { d.setScale(1) }),
			[]string{"clock-scale: {scale: 10}", wait}},
		{"when time stands and the scale says otherwise", 1, ErrScale, "1m40s of site time in 10s", "0s",
			onWait(func(d *demo) { d.setScale(10); d.goes = 0 }),
			[]string{"clock-scale: {scale: 10}", wait}},
		{"when time goes too fast", 1, ErrScale, "10s of site time in 10s", "50s",
			onWait(func(d *demo) { d.setScale(1); d.goes = 5 }),
			[]string{"clock-scale: {scale: 1}", wait}},
		{"when parliament fails", 0, ErrNoAnswer, "GET clock", "none", onWait(func(d *demo) {
			d.intercept = func(w http.ResponseWriter, _ *http.Request) bool { w.WriteHeader(502); return true }
		}),
			[]string{wait}},
	}
	for _, c := range cases {
		t.Run(c.name, c.check)
	}
}

// onWait has f done when the status is first asked for, which is when a wait looks.
func onWait(f func(*demo)) func(*demo) {
	return func(d *demo) {
		d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/status") {
				d.intercept = nil
				f(d)
			}
			return false
		}
	}
}

// TestTimeStopsLater has the site's time stop long after a wait began: what went before must not make up for it.
func TestTimeStopsLater(t *testing.T) {
	d := newDemo(t)
	stop := d.clock.AfterFunc(time.Minute, func() { d.setScale(1); d.goes = 0 })
	defer stop.Stop()
	err := d.run(steps("wait: {limit: 1h, status: {/facts/feeds/whip-1/on: false}}"))
	if took := d.clock.Now().Sub(epoch); !errors.Is(err, ErrScale) || took > 90*time.Second {
		t.Errorf("got %v after %v, want %v soon after 1m", err, took, ErrScale)
	}
}

// TestHangingAnswers has a server take a request and say nothing.
func TestHangingAnswers(t *testing.T) {
	for _, c := range []struct {
		name, row, wanted string
		limit             time.Duration
	}{
		{"parliament", "facts-path: {path: cartridge-1, out: true}", "facts-path cartridge-1 done", 30 * time.Second},
		{"a BMC", "request: {enclosure: tray-1, path: /x}", "tray-1: GET /x: a status of 2xx", 10 * time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDemo(t)
			came := make(chan struct{})
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			go func() {
				if conn, err := l.Accept(); err == nil {
					close(came)
					io.Copy(io.Discard, conn)
					conn.Close()
				}
			}()
			if c.name == "parliament" {
				d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
					if r.Method == http.MethodGet {
						return false
					}
					close(came)
					io.Copy(io.Discard, r.Body)
					<-r.Context().Done()
					return true
				}
			} else {
				e := d.cfg.Enclosures["tray-1"]
				e.Redfish = l.Addr().String()
				d.cfg.Enclosures["tray-1"] = e
			}
			ended := make(chan error)
			go func() { ended <- d.run(steps(c.row)) }()
			<-came
			d.clock.Advance(c.limit)
			var f *Failure
			if err := <-ended; !errors.As(err, &f) || !errors.Is(err, ErrNoAnswer) || f.Wanted != c.wanted {
				t.Errorf("got %v, want %v for %s", err, ErrNoAnswer, c.wanted)
			}
		})
	}
}

// TestUntrustedCertificate holds that a certificate that the client refuses is never taken for a node that is dark.
func TestUntrustedCertificate(t *testing.T) {
	d := newDemo(t)
	d.cfg.HTTP = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	if err := d.run(steps("no-answer: {enclosure: tray-1}")); !errors.Is(err, ErrCertificate) {
		t.Errorf("got %v, want %v", err, ErrCertificate)
	}
}

func TestValidity(t *testing.T) {
	const text = head + "valid: false\nsteps: [{clock-scale: {scale: 1}}]"
	d := newDemo(t)
	if err := d.run(text); !errors.Is(err, ErrValidity) {
		t.Errorf("a valid run gave %v, want %v", err, ErrValidity)
	}
	d.why = []string{"lost"}
	if err := d.run(text); err != nil {
		t.Errorf("a run that is not valid, as expected, gave %v", err)
	}
}

func TestAddresses(t *testing.T) {
	d := newDemo(t)
	addr := d.cfg.Address
	for _, bad := range []string{"", "localhost", "unix:run/p"} {
		d.cfg.Address = bad
		if err := d.run(steps("clock-scale: {scale: 1}")); !errors.Is(err, ErrAddress) {
			t.Errorf("%q gave %v, want %v", bad, err, ErrAddress)
		}
	}
	path := filepath.Join(t.TempDir(), "p")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(d.serve)}
	go srv.Serve(l)
	defer srv.Close()
	d.cfg.Address = "unix:" + path
	if err := d.run(steps("clock-scale: {scale: 1}")); err != nil {
		t.Errorf("over a unix socket: %v", err)
	}
	d.cfg.Address, d.cfg.Token = addr, "another"
	if err := d.run(steps("clock-scale: {scale: 1}")); !errors.Is(err, ErrRefused) {
		t.Errorf("another token gave %v, want %v", err, ErrRefused)
	}
}

func TestCancelled(t *testing.T) {
	d := newDemo(t)
	ctx, cancel := context.WithCancel(t.Context())
	onWait(func(*demo) { cancel() })(d)
	s, err := Read(strings.NewReader(steps("wait: {limit: 1h, status: {/a: 1}}")))
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, s, d.cfg); err != context.Canceled {
		t.Errorf("got %v, want %v", err, context.Canceled)
	}
}

func TestFailureNamesItsStep(t *testing.T) {
	err := newDemo(t).run(steps("clock-scale: {scale: 1}",
		"{name: dark, no-answer: {enclosure: tray-1}}", "clock-scale: {scale: 60}"))
	const want = "scenario: step 1 (dark): it is not as wanted: wanted tray-1: no answer, had status 200"
	if err == nil || err.Error() != want {
		t.Errorf("got  %v\nwant %s", err, want)
	}
}

// TestEvents puts events in the list while the first step is done, and compares what the second makes of them.
func TestEvents(t *testing.T) {
	at := func(ms int, within time.Duration, kind, enclosure, value string) events.Event {
		return events.Event{At: epoch.Add(time.Duration(ms) * time.Millisecond), Within: duration.Of(within),
			Kind: kind, Enclosure: enclosure, Key: "k",
			Value: value}
	}
	const ms = time.Millisecond
	const order = "order: [{kind: change, enclosure: a, key: k, value: x}, {kind: change, enclosure: \"b-{1..2}\", key: k}]"
	const together = "tolerance: 10ms, together: [{kind: change, enclosure: a}, {kind: change, enclosure: \"b-{1..2}\"}]"
	a, b1, b2 := at(0, ms, "change", "a", "x"), at(10, ms, "change", "b-1", "x"), at(20, ms, "change", "b-2", "x")
	cases := []struct {
		name, check string
		events      []events.Event
		want        error // nil for a check that holds
	}{
		{"in order", order, []events.Event{a, b1, b2}, nil},
		{"in order, learnt in another", order, []events.Event{b2, b1, a}, nil},
		{"the first of each counts", order, []events.Event{a, b1, b2, at(50, ms, "change", "a", "x")}, nil},
		{"another value does not count", order, []events.Event{at(50, ms, "change", "a", "y"), a, b1, b2}, nil},
		{"another kind does not count", order, []events.Event{at(50, ms, "late", "a", "x"), a, b1, b2}, nil},
		{"the wrong order", order, []events.Event{a, b1, at(-5, ms, "change", "b-2", "x")}, ErrOrder},
		{"one instant is no order", order, []events.Event{at(0, 0, "change", "a", "x"), at(0, 0, "change", "b-1", "x"), b2},
			ErrOrder},
		{"an order that cannot be told, as the second may have been long before", order,
			[]events.Event{at(5, ms, "change", "a", "x"), at(4, 2*ms, "change", "b-1", "x"), b2}, ErrCannotTell},
		{"an order that cannot be told", order, []events.Event{a, at(2, ms, "change", "b-1", "x"), b2}, ErrCannotTell},
		{"a wrong one beside one that cannot be told", order,
			[]events.Event{a, at(1, ms, "change", "b-1", "x"), at(-5, ms, "change", "b-2", "x")}, ErrOrder},
		{"one that did not occur", order, []events.Event{a, b1}, ErrLimit},
		{"changes that were lost", order, []events.Event{a, at(5, 0, "gap", "b-2", ""), b1, b2}, ErrCannotTell},
		{"changes lost after", order, []events.Event{a, b1, b2, at(5, 0, "gap", "b-2", "")}, nil},
		{"together", together, []events.Event{a, at(4, ms, "change", "b-1", "x"), at(8, ms, "change", "b-2", "x")}, nil},
		{"alone within its own tolerance", together,
			[]events.Event{at(0, 9*ms, "change", "a", "x"), at(0, 0, "change", "b-1", ""), at(0, 0, "change", "b-2", "")}, nil},
		{"apart", together, []events.Event{a, b1, b2}, ErrApart},
		{"perhaps together, by margins alone", together, []events.Event{at(0, 5*ms, "change", "a", "x"),
			at(12, 5*ms, "change", "b-1", "x"), at(12, 5*ms, "change", "b-2", "x")}, ErrCannotTell},
		{"perhaps together", together, []events.Event{a, at(4, ms, "change", "b-1", "x"), at(9, ms, "change", "b-2", "x")},
			ErrCannotTell},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := newDemo(t)
			// These are before the step that the check names, and never count.
			d.log.Append(at(99, 0, "change", "a", "x"), at(-99, 0, "change", "b-1", "x"), at(-99, 0, "change", "b-2", "x"))
			d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
				if strings.HasSuffix(r.URL.Path, "/facts/leak") {
					d.log.Append(c.events...)
				}
				return false
			}
			err := d.run(steps("{name: act, facts-leak: {place: r1, size: small}}",
				fmt.Sprintf("changes: {since: act, limit: 1s, %s}",
					c.check), last))
			step, want := 1, c.want
			if want == nil {
				step, want = 2, ErrRefused
			}
			var f *Failure
			if !errors.As(err, &f) || f.Step != step || f.Err != want {
				t.Errorf("got %v, want step %d to fail with %v", err, step, want)
			}
		})
	}
}

func TestEventsInManyPages(t *testing.T) {
	d := newDemo(t)
	d.log = events.New(10000)
	lost := func(enclosure string, n int) {
		for range n {
			d.log.Append(events.Event{At: epoch, Kind: events.Lost, Enclosure: enclosure})
		}
	}
	lost("a", 2500)
	d.intercept = func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/facts/leak") {
			lost("other", 2500)
			lost("b", 1)
		}
		return false
	}
	check := func(row string) error {
		return d.run(steps("{name: act, facts-leak: {place: r1, size: small}}",
			"changes: {since: act, tolerance: 1s, together: [{kind: lost, enclosure: b}, {kind: lost, enclosure: "+row+"}]}"))
	}
	if err := check("other"); err != nil {
		t.Errorf("events on the last page: %v", err)
	}
	if err := check("a"); !errors.Is(err, ErrLimit) {
		t.Errorf("an event before the step gave %v, want %v", err, ErrLimit)
	}
	d.drop = 1 << 40
	if err := check("other"); !errors.Is(err, ErrCannotTell) {
		t.Errorf("a list with a hole gave %v, want %v", err, ErrCannotTell)
	}
}

// TestEventsLearntLate has the last event come only while the check waits.
func TestEventsLearntLate(t *testing.T) {
	d := newDemo(t)
	d.clock.AfterFunc(5*time.Second, func() {
		d.log.Append(events.Event{At: epoch.Add(time.Second), Kind: events.Lost,
			Enclosure: "a"})
	})
	const check = "{since: act, %s order: [{kind: fact, key: leak/r1}, {kind: lost, enclosure: a}]}"
	if err := d.run(steps("{name: act, facts-leak: {place: r1, size: small}}",
		"changes: "+fmt.Sprintf(check, ""))); !errors.Is(err,
		ErrLimit) {
		t.Errorf("without a limit: %v, want %v", err, ErrLimit)
	}
	if err := d.run(steps("{name: act, facts-leak: {place: r1, size: large}}",
		"changes: "+fmt.Sprintf(check, "limit: 1m,"))); err != nil {
		t.Errorf("with a limit: %v", err)
	}
}

func TestAPlugIsMoved(t *testing.T) {
	d := newDemo(t)
	if err := d.run(steps("{name: swap, facts-link: {link: tray-1/nv0, to: sw-1/p1}}",
		`wait: {limit: 1ms, links: {"tray-{1..2}/nv0": down}}`,
		`wait: {limit: 3s, links: {"tray-{1..2}/nv0": up}}`,
		"wait: {limit: 1ms, status: {/facts/links/0/to: sw-1/p1, /facts/links/1/to: sw-1/p0}}",
		`changes: {since: swap, tolerance: 1s, together: [{kind: fact, key: "link/tray-{1..2}/nv0", value: up}]}`)); err != nil {
		t.Error(err)
	}
}
